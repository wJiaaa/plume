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
	empty, hasFooter                         bool
	selectedID, selectedSess                 string
	selectedSt                               domain.TaskState
	promptLen, resultLen, errLen, yieldCount int
	activityLen                              int
}

// BuildPanelBody 渲染右侧子 Agent 面板：顶栏锚点与名单 Popover 常驻于高频 revSig 之外，
// 正文 ChildPane 仅随选中任务或结构状态变化重建，杜绝每秒闪白抖动与无效重挂载。
func (p *Plugin) BuildPanelBody(pal theme.Palette, m locales.Messages, req stateplugins.PanelBodyReq) {
	if !p.enabled.Load() {
		return
	}
	revSig, msg := p.mountUISignal(), bundleFor(m)
	hdrKey := fmt.Sprintf("subagents-hdr-%d-%s", req.TabID, req.SessionID)
	menuOpenSig := menuSigFor(p.ui.headerMenuSigs, p.ui.headerMenuOpen, hdrKey)
	anchor := anchorElemFor(p.ui.headerAnchors, hdrKey)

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

	hasTasksMemo := ui.NewMemo(func() bool { _ = watchRev(); return len(listTasks()) > 0 })
	hasMultiMemo := ui.NewMemo(func() bool { _ = watchRev(); return len(listTasks()) > 1 })

	ui.Column().Key(fmt.Sprintf("subagents-panel-%d-%s", req.TabID, req.SessionID)).Style(
		s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Background(pal.Shell), s.Overflow(s.Clip),
	).Children(func() {
		ui.Show(hasTasksMemo.Get, func() {
			p.buildCompactPanelHeaderLive(pal, msg, req, hdrKey, watchRev, listTasks, menuOpenSig, anchor)
		})
		ui.DynamicOn(func() panelBodyKey {
			_ = watchRev()
			tasks := listTasks()
			if len(tasks) == 0 {
				return panelBodyKey{empty: true}
			}
			sel := p.resolveSelectedTask(req.SessionID, tasks)
			metrics := p.taskMetrics(sel, uiNow())
			hasOut := strings.TrimSpace(sel.ResultText) != "" || len(sel.Yielded) > 0 || len(sel.YieldWarnings) > 0 || strings.TrimSpace(sel.Error) != ""
			needWB := !sel.IsProviderNative() && !sel.State.IsActive() && (metrics.Incomplete || sel.State == domain.TaskFailed || sel.State == domain.TaskStopped)
			return panelBodyKey{
				selectedID: sel.ID, selectedSess: sel.SessionID, selectedSt: sel.State,
				hasFooter: hasOut || needWB, promptLen: len(sel.Prompt), resultLen: len(sel.ResultText),
				errLen: len(sel.Error), yieldCount: len(sel.Yielded) + len(sel.YieldWarnings),
				activityLen: len(sel.ActivityLog) + len(sel.CurrentActivity),
			}
		}, func(bk panelBodyKey) {
			if p.enabled.Load() {
				p.buildPanelBodyFlow(pal, msg, req, bk)
			}
		})
	})

	ui.Show(func() bool { return menuOpenSig.Get() && hasMultiMemo.Get() }, func() {
		popW := float32(300)
		if req.PanelW > 0 {
			popW = min(float32(348), max(float32(240), req.PanelW-20))
		}
		p.buildRosterPopoverLive(pal, msg, hdrKey+"-popover", *anchor, overlay.PlacementBottom, popW, req.SessionID, revSig, func() []domain.TaskRecord { return orderRosterTasks(listTasks()) }, func() string {
			if tasks := listTasks(); len(tasks) > 0 {
				return p.resolveSelectedTask(req.SessionID, tasks).ID
			}
			return ""
		}, req.CWD, func() { p.ui.setHeaderMenuOpen(hdrKey, false) })
	})
}

func (p *Plugin) buildPanelBodyFlow(pal theme.Palette, msg msgBundle, req stateplugins.PanelBodyReq, bk panelBodyKey) {
	if bk.empty {
		emptyTitle, emptySub := chooseStr(strings.TrimSpace(req.SessionID) == "", msg.NoSessionTitle, msg.EmptyTitle), chooseStr(strings.TrimSpace(req.SessionID) == "", "", msg.EmptySubtitle)
		emptyView := func(ep theme.Palette) {
			ui.Column().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
				feedback.EmptyState(ep, feedback.EmptySpec{Key: fmt.Sprintf("subagents-panel-empty-%d", req.TabID), Icon: icons.Bot, Title: emptyTitle, Subtitle: emptySub})
			})
		}
		if p.app != nil && p.childPane != nil {
			p.childPane.Build(p.app, pal, childchat.Options{PaneID: panelPaneID(req.TabID), Width: req.PanelW, Popout: req.Popout, SteerMode: true, ComposerDisabled: true, Placeholder: msg.SteerPlaceholderEmpty, EmptySlot: emptyView})
		} else {
			emptyView(pal)
		}
		return
	}
	tasks := p.Registry().Store().ListTasks(req.SessionID)
	if len(tasks) == 0 {
		return
	}
	selected := p.resolveSelectedTask(req.SessionID, tasks)
	isNative := selected.IsProviderNative()
	metrics, canSteer, hasFooter := p.taskMetrics(selected, uiNow()), selected.State == domain.TaskRunning && !isNative, bk.hasFooter
	placeholder := chooseStr(isNative, nativeview.ComposerPlaceholder(msg.en, selected.Provider),
		chooseStr(selected.State == domain.TaskRunning, msg.SteerPlaceholderRunning,
			chooseStr(selected.State == domain.TaskQueued, msg.SteerPlaceholderQueued, msg.SteerPlaceholderFinished)))
	renderBrief := func(bp theme.Palette, prompt string, msgID int, _ float32) bool {
		text := chooseStr(strings.TrimSpace(prompt) != "", strings.TrimSpace(prompt), strings.TrimSpace(selected.Prompt))
		if text == "" {
			return false
		}
		p.buildTaskBrief(bp, msg, fmt.Sprintf("%d-%s-%d", req.TabID, selected.ID, msgID), text)
		return true
	}
	var renderFooter func(fp theme.Palette, maxW float32)
	if hasFooter {
		renderFooter = func(fp theme.Palette, _ float32) {
			p.buildTurnReportAndWayBack(fp, msg, req.TabID, req.SessionID, selected, metrics)
		}
	}
	emptyKey := fmt.Sprintf("subagents-empty-flow-%d-%s", req.TabID, selected.ID)
	emptySlot := func(ep theme.Palette) {
		if strings.TrimSpace(selected.Prompt) == "" && !selected.State.IsActive() && !hasFooter && !nativeview.HasBodyContent(selected) {
			ui.Column().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
				feedback.EmptyState(ep, feedback.EmptySpec{Key: emptyKey + "-noout", Icon: icons.Bot, Title: msg.NoOutputTitle})
			})
			return
		}
		ui.Column().Key(emptyKey+"-wrap").Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
			layout.NativeScroll(ep, emptyKey+"-scroll", p.ui.emptyScrollFor(emptyKey), layout.NativeScrollOptions{}, func() {
				ui.Column().Key(emptyKey).Style(s.Width(s.Fill), s.Padding(theme.Space12, theme.Space16), s.Gap(theme.Space10)).Children(func() {
					if strings.TrimSpace(selected.Prompt) != "" {
						p.buildTaskBrief(ep, msg, fmt.Sprintf("%d-%s-empty", req.TabID, selected.ID), selected.Prompt)
					}
					if isNative {
						nativeview.BuildActivityCard(ep, emptyKey+"-act", selected, msg.en)
					}
					if hasFooter {
						p.buildTurnReportAndWayBack(ep, msg, req.TabID, req.SessionID, selected, metrics)
					}
				})
			})
		})
	}
	if p.app != nil && p.childPane != nil && (selected.SessionID != "" || isNative) {
		p.childPane.Build(p.app, pal, childchat.Options{
			PaneID: panelPaneID(req.TabID), SessionID: selected.SessionID, Width: req.PanelW, Popout: req.Popout,
			SteerMode: true, ComposerDisabled: !canSteer, ReadOnlyModelBadge: !isNative, ModelBadgeTip: msg.ModelBadgeTip,
			Placeholder: placeholder, EmptySlot: emptySlot, RenderFirstUserMsg: renderBrief, RenderTurnFooter: renderFooter,
			FilterReplyText: func(_ int, isLastReply bool, text string) string {
				return chooseStr(isLastReply && domain.ReportMatchesProse(selected, text), "", text)
			},
		})
	} else {
		emptySlot(pal)
	}
}

func (p *Plugin) buildHeaderSubtitle(pal theme.Palette, msg msgBundle, selected domain.TaskRecord, waiting bool, metrics domain.TaskMetrics) {
	statusCol := chooseColor(selected.State == domain.TaskFailed, pal.Danger, chooseColor(waiting, pal.Accent, pal.InkFaint))
	tickSig, liveAct := mountSecondTicker(selected.State == domain.TaskRunning), ""
	if selected.State == domain.TaskRunning && !waiting && !metrics.Reconnecting {
		liveAct = p.liveTaskActivity(selected, msg)
	}
	ui.Row().Style(s.Width(s.Fill), s.MinWidth(0), s.Align(s.Center), s.Gap(theme.Space6), s.Overflow(s.Clip)).Children(func() {
		ui.Text("@"+selected.Agent).Style(s.Font("monospace"), s.FontSize(theme.FontLabel), s.TextColor(pal.InkFaint), s.SingleLine(true), s.NoShrink(true))
		stStyle := []s.Attr{s.FontSize(theme.FontLabel), s.FontFeatures("tnum"), s.TextColor(statusCol), s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0)}
		if selected.State == domain.TaskRunning {
			ui.Text(func() string {
				_ = tickSig.Get()
				return msg.taskCardStatus(selected.State, waiting, true, p.taskMetrics(selected, uiNow()))
			}).Style(stStyle...)
		} else {
			ui.Text(msg.taskCardStatus(selected.State, waiting, true, metrics)).Style(stStyle...)
		}
		if liveAct != "" {
			ui.Text(liveAct).Style(s.FontSize(theme.FontLabel), s.TextColor(pal.InkFaint), s.SingleLine(true), s.Ellipsis("…"), s.Shrink(2), s.MinWidth(0))
		}
	})
}

func (p *Plugin) buildCompactPanelHeaderLive(
	pal theme.Palette, msg msgBundle, req stateplugins.PanelBodyReq, hdrKey string,
	watchRev func() [3]uint64, listTasks func() []domain.TaskRecord, menuOpenSig *ui.Signal[bool], anchor *ui.Element,
) {
	triggerHover := ui.NewSignal(false)
	ui.Row().Key(hdrKey).Style(
		s.Width(s.Fill), s.Padding(theme.Space6, theme.Space10, theme.Space6, theme.Space6),
		s.Gap(theme.Space6), s.Align(s.Center), s.BorderWidth(0, 0, 1, 0), s.BorderColor(pal.Line),
	).Children(func() {
		ui.Box().Key(hdrKey+"-anchor").Style(s.Grow(1), s.MinWidth(0)).Ref(anchor).Children(func() {
			ui.DynamicOn(func() string {
				_ = watchRev()
				tasks := listTasks()
				if len(tasks) == 0 {
					return ""
				}
				sel := p.resolveSelectedTask(req.SessionID, tasks)
				var sb strings.Builder
				fmt.Fprintf(&sb, "%d|%s|%s|%s|%v|%s", len(tasks), sel.ID, sel.State, sel.Description, p.hasPendingApproval(sel.SessionID), p.liveTaskActivity(sel, msg))
				for _, t := range orderRosterTasks(tasks) {
					fmt.Fprintf(&sb, ";%s:%s:%v", t.ID, t.State, p.hasPendingApproval(t.SessionID))
				}
				return sb.String()
			}, func(sig string) {
				if sig == "" {
					return
				}
				tasks := listTasks()
				if len(tasks) == 0 {
					return
				}
				selected, avatars := p.resolveSelectedTask(req.SessionID, tasks), p.avatarMapFor(req.CWD)
				waiting, metrics := p.hasPendingApproval(selected.SessionID), p.taskMetrics(selected, uiNow())
				desc := chooseStr(strings.TrimSpace(selected.Description) != "", strings.TrimSpace(selected.Description), msg.DefaultTaskTitle)
				if len(tasks) == 1 {
					singleRow := ui.Row().Key(hdrKey+"-single").Style(s.Width(s.Fill), s.MinWidth(0), s.Padding(theme.Space2, theme.Space4), s.Align(s.Center), s.Gap(theme.Space8))
					singleRow.OnHover(func(in bool) { triggerHover.Set(in) })
					singleRow.Children(func() {
						display.AgentAvatarAnimated(hdrKey+"-av", p.taskAvatar(req.SessionID, selected.ID, selected.Agent, avatars), 22, taskAvatarMood(selected.State, waiting), pal, triggerHover)
						ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
							ui.Text(desc).Style(s.FontSize(theme.FontSmall), s.TextColor(pal.Ink), s.SingleLine(true), s.Ellipsis("…"))
							p.buildHeaderSubtitle(pal, msg, selected, waiting, metrics)
						})
					})
					return
				}
				ordered := orderRosterTasks(tasks)
				// 头部头像叠堆与主区 AgentsBar 统计口径统一：存在活跃任务时仅计活跃任务，并缩小叠堆省出标题宽度。
				pileTasks := make([]domain.TaskRecord, 0, len(ordered))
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
				pileItems := make([]display.AvatarPileItem, 0, len(pileTasks))
				for _, t := range pileTasks {
					pileItems = append(pileItems, display.AvatarPileItem{ID: t.ID, Avatar: p.taskAvatar(req.SessionID, t.ID, t.Agent, avatars), Mood: taskAvatarMood(t.State, p.hasPendingApproval(t.SessionID))})
				}
				trigger := ui.ButtonBase().Key(hdrKey+"-trigger").Style(s.Width(s.Fill), s.MinWidth(0), s.Padding(theme.Space4, theme.Space6), s.Radius(pal.RBtn), s.Align(s.Center), s.Cursor(s.CursorPointer), s.Background(s.Transparent), s.Hover(s.Background(pal.CardHover)), s.When(menuOpenSig, s.Background(pal.CardHover))).Label(fmt.Sprintf("@%s %s", selected.Agent, desc)).Expanded(menuOpenSig)
				pal.Hover(trigger)
				trigger.OnHover(triggerHover.Set)
				trigger.Children(func() {
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
						display.AvatarPile(pal, display.AvatarPileOptions{
							Key: hdrKey + "-pile", Items: pileItems, FocusID: selected.ID, Size: 22, Max: 2, Surface: pal.Shell,
							ExpandedFunc: func() bool { return triggerHover.Get() || menuOpenSig.Get() }, Reduced: pal.Reduced,
						})
						ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
							ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space4)).Children(func() {
								ui.Text(desc).Style(s.FontSize(theme.FontSmall), s.TextColor(pal.Ink), s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0))
								buildRotateChevron(hdrKey+"-caret", menuOpenSig, pal)
							})
							p.buildHeaderSubtitle(pal, msg, selected, waiting, metrics)
						})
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
				action.IconButton(pal, action.IconSpec{
					Key: "subagents-stop-" + stopTID, Icon: icons.CircleStop, Label: msg.StopBtn, Tooltip: msg.StopTaskTip,
					Size: theme.HeightSM, IconSize: 15, Tone: action.IconToneDangerHover, ShrinkZero: true,
					OnClick: func() { _, _ = p.Registry().StopTask("", stopTID); p.bumpUI(kit.DomainPanel, kit.DomainPlugins) },
				})
			}
		})
	})
}

func (p *Plugin) resolveSelectedTask(parentID string, tasks []domain.TaskRecord) domain.TaskRecord {
	selID := p.selectedTask[parentID]
	for _, t := range tasks {
		if t.ID == selID {
			return t
		}
	}
	return orderRosterTasks(tasks)[0]
}

func (p *Plugin) rosterRowMeta(t domain.TaskRecord, msg msgBundle, pal theme.Palette) (desc, elapsed, statusLine, callsText string, statusCol s.Color) {
	desc = chooseStr(strings.TrimSpace(t.Description) != "", strings.TrimSpace(t.Description), msg.DefaultTaskTitle)
	waiting, metrics := p.hasPendingApproval(t.SessionID), p.taskMetrics(t, uiNow())
	stText := chooseStr(waiting, msg.StatusWaitingApproval, chooseStr(metrics.Reconnecting, msg.ReconnectingLabel, msg.statusLabel(t.State)))
	statusLine = "@" + t.Agent + " · " + stText
	statusCol = chooseColor(t.State == domain.TaskFailed, pal.Danger, chooseColor(waiting, pal.Accent, pal.InkFaint))
	if t.State != domain.TaskQueued {
		elapsed = domain.FormatElapsed(metrics.Elapsed)
		callsText = chooseStr(msg.en && metrics.ToolCalls == 1, "1 call", msg.countPhrase(metrics.ToolCalls, "calls", "次调用"))
	}
	return desc, elapsed, statusLine, callsText, statusCol
}

func (p *Plugin) buildWayBackRow(pal theme.Palette, msg msgBundle, key, parentID string, t domain.TaskRecord) {
	draftKey := fmt.Sprintf("%s:%d:%d", t.ID, t.ResumedCount, t.FinishedAt)
	draftedSig := ui.NewSignal(p.ui.wayBackDrafted[draftKey])
	baseLabel, baseIcon, draftText := msg.RedispatchBtn, icons.RotateCcw, msg.redispatchDraft(t)
	if t.Resumable {
		baseLabel, baseIcon, draftText = msg.ContinueBtn, icons.Play, msg.continueDraft(t)
	}
	ui.Row().Key(key).Style(s.Width(s.Fill), s.Justify(s.Start)).Children(func() {
		ui.DynamicOn(draftedSig.Get, func(drafted bool) {
			label, icon := chooseStr(drafted, msg.DraftedBtn, baseLabel), baseIcon
			if drafted {
				icon = icons.Check
			}
			action.Button(pal, action.ButtonSpec{
				Key: key + "-btn", Label: label, Tooltip: msg.WayBackTip, Icon: icon, Tone: action.ToneSecondary, Size: action.SizeSM, Disabled: drafted,
				OnClick: func() {
					p.ui.wayBackDrafted[draftKey] = true
					draftedSig.Set(true)
					p.DraftInParentComposer(parentID, draftText, msg.DraftFilledToast)
				},
			})
		})
	})
}
