// panel.go 实现 plume.subagents 的 PanelTabContributor（右侧「子 Agent / Subagents」面板，快捷键 ⌥⌘U）：
// 单行紧凑顶栏（单任务头像/多任务 AvatarPile + 向下名单 Popover + 停止）、内嵌 SteerMode ChildPane 与流内简报/报告尾。
package subagents

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/shell/builtin/childchat"
	"plume/internal/app/shell/builtin/collab/subagents/nativeview"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/collab/subagents"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func panelPaneID(tabID int) string { return fmt.Sprintf("subagents-tab-%d", tabID) }

// PanelSpecs 声明右侧「子 Agent / Subagents」单实例面板规格（使用 Bot 图标，对齐 Electron）。
func (p *Plugin) PanelSpecs(m locales.Messages) []stateplugins.PluginPanelSpec {
	if !p.enabled.Load() {
		return nil
	}
	msg := bundleFor(m)
	desc := msg.PanelDesc
	if p.app != nil {
		if waitTip := p.waitingApprovalSummary(p.app.ActiveSessionID(), msg); waitTip != "" {
			desc = waitTip
		}
	}
	return []stateplugins.PluginPanelSpec{{
		Kind: domain.PanelKind, Title: msg.PanelTitle, Description: desc, Icon: icons.Bot,
		ShortcutHint: panelShortcutHint(), TailKey: ui.KeyU, Multiple: false, Order: 30,
		Available: func(ctx stateplugins.PanelAvailabilityContext) bool { return ctx.Session },
	}}
}

// CleanupPanelTab 在关闭子 Agent 标签页时释放对应 ChildPane 审批认领与窗格状态。
func (p *Plugin) CleanupPanelTab(tabID int, kind string) {
	if kind != domain.PanelKind {
		return
	}
	if p.childPane != nil {
		p.childPane.Release(panelPaneID(tabID))
	}
	if p.app != nil && p.app.ActiveSessionID() != "" {
		p.manualClosed[p.app.ActiveSessionID()] = true
	}
}

// PanelConsumesEscape 子 Agent 面板无模态拦截，交由宿主默认 Escape 路由。
func (p *Plugin) PanelConsumesEscape(_ int, _ string) bool { return false }

type panelBodyKey struct {
	empty                    bool
	selectedID, selectedSess string
	selectedSt               domain.TaskState
}
type taskOutputKey struct {
	promptLen, resultLen, errLen, yieldCount, activityLen int
	state                                                 domain.TaskState
	reported                                              bool
}

func taskOutputKeyFor(t domain.TaskRecord) taskOutputKey {
	return taskOutputKey{len(t.Prompt), len(t.ResultText), len(t.Error), len(t.Yielded) + len(t.YieldWarnings), len(t.ActivityLog) + len(t.CurrentActivity), t.State, t.IsReported()}
}

// BuildPanelBody 渲染右侧子 Agent 面板：顶栏锚点与名单 Popover 常驻于高频 revSig 之外，
// 正文 ChildPane 仅随选中任务或任务状态切换重建，流式活动与回报增量原地更新。
func (p *Plugin) BuildPanelBody(m locales.Messages, req stateplugins.PanelBodyReq) {
	if !p.enabled.Load() {
		return
	}
	r, readMsg, revSig := theme.Reader(), readBundleForUI(currentUIContext(), m), p.mountUISignal()
	hdrKey := fmt.Sprintf("subagents-hdr-%d-%s", req.TabID, req.SessionID)
	menuOpenSig, anchor := menuSigFor(p.ui.headerMenuSigs, p.ui.headerMenuOpen, hdrKey), anchorElemFor(p.ui.headerAnchors, hdrKey)

	watchRev := func() [3]uint64 {
		var pRev, plRev uint64
		if p.app != nil {
			pRev, plRev = p.app.Signals.Watch(kit.DomainPanel), p.app.Signals.Watch(kit.DomainPlugins)
		}
		return [3]uint64{revSig.Get(), pRev, plRev}
	}
	listTasks := func() []domain.TaskRecord {
		if !p.enabled.Load() || strings.TrimSpace(req.SessionID) == "" {
			return nil
		}
		return p.Registry().Store().ListTasks(req.SessionID)
	}
	syncHeaderMenu := func() {
		if len(listTasks()) <= 1 && (p.ui.headerMenuOpen[hdrKey] || menuOpenSig.Peek()) {
			p.ui.setHeaderMenuOpen(hdrKey, false)
		}
	}
	syncHeaderMenu()
	ui.Watch(watchRev, func(_, _ [3]uint64) { syncHeaderMenu() })

	ui.Column().Key(fmt.Sprintf("subagents-panel-%d-%s", req.TabID, req.SessionID)).Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Background(palShell(r)), s.Overflow(s.Clip)).Children(func() {
		ui.Show(ui.NewMemo(func() bool { _ = watchRev(); return len(listTasks()) > 0 }).Get, func() {
			p.buildCompactPanelHeaderLive(r, readMsg, req, hdrKey, watchRev, listTasks, menuOpenSig, anchor)
		})
		ui.DynamicOn(func() panelBodyKey {
			_ = watchRev()
			if tasks := listTasks(); len(tasks) > 0 {
				sel := p.resolveSelectedTask(req.SessionID, tasks)
				return panelBodyKey{selectedID: sel.ID, selectedSess: sel.SessionID, selectedSt: sel.State}
			}
			return panelBodyKey{empty: true}
		}, func(bk panelBodyKey) {
			if p.enabled.Load() {
				p.buildPanelBodyFlow(r, readMsg, req, bk, watchRev, listTasks)
			}
		})
	})

	hasMultiMemo := ui.NewMemo(func() bool { _ = watchRev(); return len(listTasks()) > 1 })
	ui.Show(func() bool { return menuOpenSig.Get() && hasMultiMemo.Get() }, func() {
		popW := float32(300)
		if req.PanelW > 0 {
			popW = min(float32(348), max(float32(240), req.PanelW-20))
		}
		p.buildRosterPopoverLive(r, readMsg, hdrKey+"-popover", *anchor, overlay.PlacementBottom, popW, req.SessionID, revSig,
			func() []domain.TaskRecord { return orderRosterTasks(listTasks()) }, func() string {
				if tasks := listTasks(); len(tasks) > 0 {
					return p.resolveSelectedTask(req.SessionID, tasks).ID
				}
				return ""
			}, req.CWD, func() { p.ui.setHeaderMenuOpen(hdrKey, false) })
	})
}

func (p *Plugin) buildPanelBodyFlow(
	r ui.Reader[theme.Palette], readMsg func() msgBundle, req stateplugins.PanelBodyReq,
	bk panelBodyKey, watchRev func() [3]uint64, listTasks func() []domain.TaskRecord,
) {
	msg := ui.Untrack(readMsg)
	if bk.empty {
		noSess := strings.TrimSpace(req.SessionID) == ""
		emptyView := func() {
			ui.Column().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
				feedback.EmptyState(feedback.EmptySpec{Key: fmt.Sprintf("subagents-panel-empty-%d", req.TabID), Icon: icons.Bot, Title: chooseStr(noSess, msg.NoSessionTitle, msg.EmptyTitle), Subtitle: chooseStr(noSess, "", msg.EmptySubtitle)})
			})
		}
		if p.app != nil && p.childPane != nil {
			p.childPane.Build(p.app, childchat.Options{PaneID: panelPaneID(req.TabID), Width: req.PanelW, Popout: req.Popout, SteerMode: true, ComposerDisabled: true, Placeholder: msg.SteerPlaceholderEmpty, EmptySlot: emptyView})
			return
		}
		emptyView()
		return
	}
	tasks := listTasks()
	if len(tasks) == 0 {
		return
	}
	selected := p.resolveSelectedTask(req.SessionID, tasks)
	selID, isNative := selected.ID, selected.IsProviderNative()
	liveSelected := func() domain.TaskRecord {
		if t, ok := p.Registry().Store().GetTask(selID); ok {
			return t
		}
		return selected
	}
	placeholder := chooseStr(isNative, nativeview.ComposerPlaceholder(msg.en, selected.Provider),
		chooseStr(selected.State == domain.TaskRunning, msg.SteerPlaceholderRunning, chooseStr(selected.State == domain.TaskQueued, msg.SteerPlaceholderQueued, msg.SteerPlaceholderFinished)))
	emptyKey := fmt.Sprintf("subagents-empty-flow-%d-%s", req.TabID, selID)
	emptySlot := func() {
		ui.Column().Key(emptyKey+"-wrap").Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
			layout.NativeScroll(emptyKey+"-scroll", p.ui.emptyScrollFor(emptyKey), layout.NativeScrollOptions{ReducedFn: p.reducedReader(r)}, func() {
				ui.DynamicOn(func() taskOutputKey { _ = watchRev(); return taskOutputKeyFor(liveSelected()) }, func(taskOutputKey) {
					cur := liveSelected()
					metrics := p.taskMetrics(cur, uiNow())
					hasOut := strings.TrimSpace(cur.ResultText) != "" || len(cur.Yielded) > 0 || len(cur.YieldWarnings) > 0 || strings.TrimSpace(cur.Error) != ""
					needWB := !cur.IsProviderNative() && !cur.State.IsActive() && (metrics.Incomplete || cur.State == domain.TaskFailed || cur.State == domain.TaskStopped)
					if strings.TrimSpace(cur.Prompt) == "" && !cur.State.IsActive() && !hasOut && !needWB && !nativeview.HasBodyContent(cur) {
						ui.Column().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
							feedback.EmptyState(feedback.EmptySpec{Key: emptyKey + "-noout", Icon: icons.Bot, Title: ui.Untrack(readMsg).NoOutputTitle})
						})
						return
					}
					ui.Column().Key(emptyKey).Style(s.Width(s.Fill), s.Padding(theme.Space12, theme.Space16), s.Gap(theme.Space10)).Children(func() {
						if strings.TrimSpace(cur.Prompt) != "" {
							p.buildTaskBrief(ui.Untrack(readMsg), fmt.Sprintf("%d-%s-empty", req.TabID, cur.ID), cur.Prompt)
						}
						if isNative {
							nativeview.BuildActivityCard(emptyKey+"-act", cur, ui.Untrack(readMsg).en)
						}
						if hasOut || needWB {
							p.buildTurnReportAndWayBack(r, readMsg, req.TabID, req.SessionID, cur, metrics)
						}
					})
				})
			})
		})
	}
	if p.app != nil && p.childPane != nil && (selected.SessionID != "" || isNative) {
		p.childPane.Build(p.app, childchat.Options{
			PaneID: panelPaneID(req.TabID), SessionID: selected.SessionID, Width: req.PanelW, Popout: req.Popout,
			SteerMode: true, ComposerDisabled: selected.State != domain.TaskRunning || isNative, ReadOnlyModelBadge: !isNative, ModelBadgeTip: msg.ModelBadgeTip,
			Placeholder: placeholder, EmptySlot: emptySlot,
			RenderFirstUserMsg: func(prompt string, msgID int, _ float32) bool {
				text := chooseStr(strings.TrimSpace(prompt) != "", strings.TrimSpace(prompt), strings.TrimSpace(liveSelected().Prompt))
				if text == "" {
					return false
				}
				p.buildTaskBrief(ui.Untrack(readMsg), fmt.Sprintf("%d-%s-%d", req.TabID, selID, msgID), text)
				return true
			},
			RenderTurnFooter: func(_ float32) {
				ui.DynamicOn(func() taskOutputKey { _ = watchRev(); return taskOutputKeyFor(liveSelected()) }, func(taskOutputKey) {
					cur := liveSelected()
					p.buildTurnReportAndWayBack(r, readMsg, req.TabID, req.SessionID, cur, p.taskMetrics(cur, uiNow()))
				})
			},
			FilterReplyText: func(_ int, isLastReply bool, text string) string {
				return chooseStr(isLastReply && domain.ReportMatchesProse(liveSelected(), text), "", text)
			},
		})
		return
	}
	emptySlot()
}

func (p *Plugin) buildHeaderSubtitle(r ui.Reader[theme.Palette], readMsg func() msgBundle, watchRev func() [3]uint64, selected domain.TaskRecord, waiting bool, metrics domain.TaskMetrics) {
	statusCol := theme.ColorOf(r, func(cur theme.Palette) s.Color {
		return rosterStatusColor(cur, selected.State == domain.TaskFailed, waiting)
	})
	tickSig := mountSecondTicker(selected.State == domain.TaskRunning)
	liveActFn := func() string {
		if selected.State != domain.TaskRunning || waiting || metrics.Reconnecting {
			return ""
		}
		_ = watchRev()
		if latest, ok := p.Registry().Store().GetTask(selected.ID); ok {
			return p.liveTaskActivity(latest, readMsg())
		}
		return p.liveTaskActivity(selected, readMsg())
	}
	ui.Row().Style(s.Width(s.Fill), s.MinWidth(0), s.Align(s.Center), s.Gap(theme.Space6), s.Overflow(s.Clip)).Children(func() {
		ui.Text("@"+selected.Agent).Style(s.Font("monospace"), s.FontSize(theme.FontLabel), s.TextColor(palFaint(r)), s.SingleLine(true), s.NoShrink(true))
		ui.Text(func() string {
			m := metrics
			if selected.State == domain.TaskRunning {
				_ = tickSig.Get()
				m = p.taskMetrics(selected, uiNow())
			}
			return readMsg().taskCardStatus(selected.State, waiting, true, m)
		}).Style(s.FontSize(theme.FontLabel), s.FontFeatures("tnum"), s.TextColor(statusCol), s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0))
		ui.Show(func() bool { return liveActFn() != "" }, func() {
			ui.Text(liveActFn).Style(s.FontSize(theme.FontLabel), s.TextColor(palFaint(r)), s.SingleLine(true), s.Ellipsis("…"), s.Shrink(2), s.MinWidth(0))
		})
	})
}

func (p *Plugin) buildCompactPanelHeaderLive(
	r ui.Reader[theme.Palette], readMsg func() msgBundle, req stateplugins.PanelBodyReq, hdrKey string,
	watchRev func() [3]uint64, listTasks func() []domain.TaskRecord, menuOpenSig *ui.Signal[bool], anchor *ui.Element,
) {
	triggerHover := ui.NewSignal(false)
	ui.Row().Key(hdrKey).Style(s.Width(s.Fill), s.Padding(theme.Space6, theme.Space10, theme.Space6, theme.Space6), s.Gap(theme.Space6), s.Align(s.Center), s.BorderWidth(0, 0, 1, 0), s.BorderColor(palLine(r))).Children(func() {
		ui.Box().Key(hdrKey+"-anchor").Style(s.Grow(1), s.MinWidth(0)).Ref(anchor).Children(func() {
			ui.DynamicOn(func() string {
				_ = watchRev()
				tasks := listTasks()
				if len(tasks) == 0 {
					return ""
				}
				sel := p.resolveSelectedTask(req.SessionID, tasks)
				var sb strings.Builder
				fmt.Fprintf(&sb, "%d|%s|%s|%s|%v", len(tasks), sel.ID, sel.State, sel.Description, p.hasPendingApproval(sel.SessionID))
				for _, t := range orderRosterTasks(tasks) {
					fmt.Fprintf(&sb, ";%s:%s:%v", t.ID, t.State, p.hasPendingApproval(t.SessionID))
				}
				return sb.String()
			}, func(sig string) {
				tasks := listTasks()
				if sig == "" || len(tasks) == 0 {
					return
				}
				selected, avatars := p.resolveSelectedTask(req.SessionID, tasks), p.avatarMapFor(req.CWD)
				waiting, metrics := p.hasPendingApproval(selected.SessionID), p.taskMetrics(selected, uiNow())
				descFn := func() string {
					return chooseStr(strings.TrimSpace(selected.Description) != "", strings.TrimSpace(selected.Description), readMsg().DefaultTaskTitle)
				}
				renderTitleCol := func(withCaret bool) {
					ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
						if withCaret {
							ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space4)).Children(func() {
								ui.Text(descFn).Style(s.FontSize(theme.FontSmall), s.TextColor(palInk(r)), s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0))
								buildRotateChevron(hdrKey+"-caret", menuOpenSig, r)
							})
						} else {
							ui.Text(descFn).Style(s.FontSize(theme.FontSmall), s.TextColor(palInk(r)), s.SingleLine(true), s.Ellipsis("…"))
						}
						p.buildHeaderSubtitle(r, readMsg, watchRev, selected, waiting, metrics)
					})
				}
				if len(tasks) == 1 {
					singleRow := ui.Row().Key(hdrKey+"-single").Style(s.Width(s.Fill), s.MinWidth(0), s.Padding(theme.Space2, theme.Space4), s.Align(s.Center), s.Gap(theme.Space8))
					singleRow.OnHover(triggerHover.Set)
					singleRow.Children(func() {
						display.AgentAvatarAnimated(hdrKey+"-av", p.taskAvatar(req.SessionID, selected.ID, selected.Agent, avatars), 22, taskAvatarMood(selected.State, waiting), triggerHover)
						renderTitleCol(false)
					})
					return
				}
				ordered, pileTasks := orderRosterTasks(tasks), []domain.TaskRecord(nil)
				for _, t := range ordered {
					if t.State.IsActive() {
						pileTasks = append(pileTasks, t)
					}
				}
				if len(pileTasks) == 0 {
					pileTasks = ordered
				} else if !selected.State.IsActive() {
					pileTasks = append([]domain.TaskRecord{selected}, pileTasks...)
				}
				trigger := ui.ButtonBase().Key(hdrKey+"-trigger").Style(
					s.Width(s.Fill), s.MinWidth(0), s.Padding(theme.Space4, theme.Space6), s.Align(s.Center), s.Cursor(s.CursorPointer), s.Background(s.Transparent), theme.HoverOf(r),
					theme.StyleOf(r, func(cur theme.Palette) s.Attr {
						return s.Of(s.Radius(cur.RBtn), s.Hover(s.Background(cur.CardHover)), s.When(menuOpenSig, s.Background(cur.CardHover)))
					}),
				).Label(func() string { return fmt.Sprintf("@%s %s", selected.Agent, descFn()) }).Expanded(menuOpenSig)
				trigger.OnHover(triggerHover.Set)
				trigger.Children(func() {
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
						display.AvatarPile(display.AvatarPileOptions{Key: hdrKey + "-pile", Items: p.makeAvatarPileItems(req.SessionID, pileTasks, avatars), FocusID: selected.ID, Size: 22, Max: 2, ExpandedFunc: func() bool { return triggerHover.Get() || menuOpenSig.Get() }, Reduced: p.appReducedStatic()})
						renderTitleCol(true)
					})
				})
				trigger.OnClick(func() { p.ui.setHeaderMenuOpen(hdrKey, !menuOpenSig.Peek()) })
			})
		})
		ui.DynamicOn(func() string {
			_ = watchRev()
			if tasks := listTasks(); len(tasks) > 0 {
				if sel := p.resolveSelectedTask(req.SessionID, tasks); sel.State.IsActive() && !sel.IsProviderNative() {
					return sel.ID
				}
			}
			return ""
		}, func(stopTID string) {
			if stopTID != "" {
				action.IconButton(action.IconSpec{
					Key: "subagents-stop-" + stopTID, Icon: icons.CircleStop, Size: theme.HeightSM, IconSize: 15, Tone: action.IconToneDangerHover, ShrinkZero: true,
					LabelFunc: func() string { return readMsg().StopBtn }, TooltipFunc: func() string { return readMsg().StopTaskTip },
					OnClick: func() { _, _ = p.Registry().StopTask("", stopTID); p.bumpUI(kit.DomainPanel, kit.DomainPlugins) },
				})
			}
		})
	})
}

func rosterStatusColor(cur theme.Palette, failed, waiting bool) s.Color {
	return chooseColor(failed, cur.Danger, chooseColor(waiting, cur.Accent, cur.InkFaint))
}
func cardSurfaceStyle(r ui.Reader[theme.Palette], danger bool) s.Attr {
	return theme.StyleOf(r, func(cur theme.Palette) s.Attr {
		return s.Of(s.Radius(cur.RCard), s.Background(cur.Card), s.BorderColor(chooseColor(danger, cur.Danger.Alpha(0.45), cur.LineSoft)))
	})
}
func (p *Plugin) buildWayBackRow(readMsg func() msgBundle, key, parentID string, t domain.TaskRecord) {
	draftKey := fmt.Sprintf("%s:%d:%d", t.ID, t.ResumedCount, t.FinishedAt)
	draftedSig, baseIcon := ui.NewSignal(p.ui.wayBackDrafted[draftKey]), icons.RotateCcw
	if t.Resumable {
		baseIcon = icons.Play
	}
	ui.Row().Key(key).Style(s.Width(s.Fill), s.Justify(s.Start)).Children(func() {
		ui.DynamicOn(draftedSig.Get, func(drafted bool) {
			ic := baseIcon
			if drafted {
				ic = icons.Check
			}
			theme.AttachTooltip(action.Button(action.ButtonSpec{
				Key: key + "-btn", Icon: ic, Tone: action.ToneSecondary, Size: action.SizeSM, Disabled: drafted,
				LabelFunc: func() string {
					msg := readMsg()
					return chooseStr(drafted, msg.DraftedBtn, chooseStr(t.Resumable, msg.ContinueBtn, msg.RedispatchBtn))
				},
				OnClick: func() {
					msg := ui.Untrack(readMsg)
					p.ui.wayBackDrafted[draftKey] = true
					draftedSig.Set(true)
					p.DraftInParentComposer(parentID, chooseStr(t.Resumable, msg.continueDraft(t), msg.redispatchDraft(t)), msg.DraftFilledToast)
				},
			}), func() string { return readMsg().WayBackTip }, theme.TooltipTop)
		})
	})
}
