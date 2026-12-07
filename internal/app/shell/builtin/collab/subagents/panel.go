// panel.go 实现 plume.subagents 的 PanelTabContributor（右侧「子 Agent / Subagents」面板，快捷键 ⌥⌘U）：
// 单行紧凑顶栏（单任务头像/多任务 AvatarPile + 向下名单 Popover + 停止）、内嵌 SteerMode ChildPane 与流内简报/报告尾。
package subagents

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/shell/builtin/childchat"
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

// BuildPanelBody 渲染右侧子 Agent 面板（单行 Header + 名单浮层 + 流内 TaskBrief / Report / WayBack + 底部 SteerMode 输入框）。
func (p *Plugin) BuildPanelBody(pal theme.Palette, m locales.Messages, req stateplugins.PanelBodyReq) {
	if !p.enabled.Load() {
		return
	}
	revSig := p.mountUISignal()
	ui.Column().Key(fmt.Sprintf("subagents-panel-%d-%s", req.TabID, req.SessionID)).Style(
		s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Background(pal.Shell), s.Overflow(s.Clip),
	).Children(func() {
		ui.DynamicOn(func() [3]uint64 {
			var pRev, plRev uint64
			if p.app != nil {
				pRev, plRev = p.app.Signals.Watch(kit.DomainPanel), p.app.Signals.Watch(kit.DomainPlugins)
			}
			return [3]uint64{revSig.Get(), pRev, plRev}
		}, func([3]uint64) {
			if !p.enabled.Load() {
				return
			}
			p.buildPanelBodyContent(pal, m, req)
		})
	})
}

func (p *Plugin) buildPanelBodyContent(pal theme.Palette, m locales.Messages, req stateplugins.PanelBodyReq) {
	msg := bundleFor(m)
	tasks := p.Registry().Store().ListTasks(req.SessionID)

	if strings.TrimSpace(req.SessionID) == "" || len(tasks) == 0 {
		emptyTitle, emptySub := msg.EmptyTitle, msg.EmptySubtitle
		if strings.TrimSpace(req.SessionID) == "" {
			emptyTitle, emptySub = msg.NoSessionTitle, ""
		}
		emptyView := func(ep theme.Palette) {
			ui.Column().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
				feedback.EmptyState(ep, feedback.EmptySpec{
					Key: fmt.Sprintf("subagents-panel-empty-%d", req.TabID), Icon: icons.Bot, Title: emptyTitle, Subtitle: emptySub,
				})
			})
		}
		if p.app != nil && p.childPane != nil {
			p.childPane.Build(p.app, pal, childchat.Options{
				PaneID: panelPaneID(req.TabID), Width: req.PanelW, Popout: req.Popout,
				SteerMode: true, ComposerDisabled: true, Placeholder: msg.SteerPlaceholderEmpty, EmptySlot: emptyView,
			})
		} else {
			emptyView(pal)
		}
		return
	}

	selected := p.resolveSelectedTask(req.SessionID, tasks)
	avatars := p.avatarMapFor(req.CWD)
	waiting := p.hasPendingApproval(selected.SessionID)
	metrics := p.taskMetrics(selected, uiNow())
	p.buildCompactPanelHeader(pal, msg, req, tasks, selected, avatars, waiting, metrics)

	canSteer := selected.State == domain.TaskRunning
	placeholder := msg.SteerPlaceholderFinished
	switch selected.State {
	case domain.TaskRunning:
		placeholder = msg.SteerPlaceholderRunning
	case domain.TaskQueued:
		placeholder = msg.SteerPlaceholderQueued
	}
	hasOutput := strings.TrimSpace(selected.ResultText) != "" || len(selected.Yielded) > 0 ||
		len(selected.YieldWarnings) > 0 || strings.TrimSpace(selected.Error) != ""
	needWayBack := !selected.State.IsActive() && (metrics.Incomplete || selected.State == domain.TaskFailed || selected.State == domain.TaskStopped)
	hasFooter := hasOutput || needWayBack

	renderBrief := func(bp theme.Palette, prompt string, msgID int, _ float32) bool {
		text := strings.TrimSpace(prompt)
		if text == "" {
			text = strings.TrimSpace(selected.Prompt)
		}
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
		if strings.TrimSpace(selected.Prompt) == "" && !selected.State.IsActive() && !hasFooter {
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
					if hasFooter {
						p.buildTurnReportAndWayBack(ep, msg, req.TabID, req.SessionID, selected, metrics)
					}
				})
			})
		})
	}

	if p.app != nil && p.childPane != nil && selected.SessionID != "" {
		p.childPane.Build(p.app, pal, childchat.Options{
			PaneID: panelPaneID(req.TabID), SessionID: selected.SessionID, Width: req.PanelW, Popout: req.Popout,
			SteerMode: true, ComposerDisabled: !canSteer, ReadOnlyModelBadge: true, ModelBadgeTip: msg.ModelBadgeTip,
			Placeholder: placeholder, EmptySlot: emptySlot,
			RenderFirstUserMsg: renderBrief, RenderTurnFooter: renderFooter,
			FilterReplyText: func(_ int, isLastReply bool, text string) string {
				if isLastReply && domain.ReportMatchesProse(selected, text) {
					return ""
				}
				return text
			},
		})
	} else {
		emptySlot(pal)
	}
}

func (p *Plugin) buildHeaderSubtitle(pal theme.Palette, msg msgBundle, selected domain.TaskRecord, waiting bool, metrics domain.TaskMetrics) {
	statusCol := pal.InkFaint
	if selected.State == domain.TaskFailed {
		statusCol = pal.Danger
	} else if waiting {
		statusCol = pal.Accent
	}
	tickSig := mountSecondTicker(selected.State == domain.TaskRunning)
	var liveAct string
	if selected.State == domain.TaskRunning && !waiting && !metrics.Reconnecting {
		liveAct = p.liveTaskActivity(selected, msg)
	}
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space6)).Children(func() {
		ui.Text("@"+selected.Agent).Style(s.Font("monospace"), s.FontSize(theme.FontLabel), s.TextColor(pal.InkFaint), s.SingleLine(true), s.NoShrink(true))
		stStyle := []s.Attr{s.FontSize(theme.FontLabel), s.FontFeatures("tnum"), s.TextColor(statusCol), s.SingleLine(true), s.NoShrink(true)}
		if selected.State == domain.TaskRunning {
			ui.Text(func() string {
				_ = tickSig.Get()
				return msg.taskCardStatus(selected.State, waiting, true, p.taskMetrics(selected, uiNow()))
			}).Style(stStyle...)
		} else {
			ui.Text(msg.taskCardStatus(selected.State, waiting, true, metrics)).Style(stStyle...)
		}
		if liveAct != "" {
			ui.Text(liveAct).Style(s.FontSize(theme.FontLabel), s.TextColor(pal.InkFaint), s.SingleLine(true), s.Shrink(1), s.MinWidth(0))
		}
	})
}

func (p *Plugin) buildCompactPanelHeader(
	pal theme.Palette, msg msgBundle,
	req stateplugins.PanelBodyReq, tasks []domain.TaskRecord, selected domain.TaskRecord,
	avatars map[string]display.Avatar, waiting bool, metrics domain.TaskMetrics,
) {
	hdrKey := fmt.Sprintf("subagents-hdr-%d-%s", req.TabID, req.SessionID)
	if len(tasks) <= 1 && p.ui.headerMenuOpen[hdrKey] {
		p.ui.headerMenuOpen[hdrKey] = false
	}
	menuOpenSig := ui.NewSignal(p.ui.headerMenuOpen[hdrKey])
	desc := strings.TrimSpace(selected.Description)
	if desc == "" {
		desc = msg.DefaultTaskTitle
	}
	anchor := anchorElemFor(p.ui.headerAnchors, hdrKey)

	ui.Row().Key(hdrKey).Style(
		s.Width(s.Fill), s.Padding(theme.Space6, theme.Space10, theme.Space6, theme.Space6),
		s.Gap(theme.Space6), s.Align(s.Center), s.BorderWidth(0, 0, 1, 0), s.BorderColor(pal.Line),
	).Children(func() {
		if len(tasks) == 1 {
			singleHover := ui.NewSignal(false)
			singleRow := ui.Row().Key(hdrKey+"-single").Style(s.Grow(1), s.MinWidth(0), s.Padding(theme.Space2, theme.Space4), s.Align(s.Center), s.Gap(theme.Space8))
			singleRow.OnHover(func(in bool) { singleHover.Set(in) })
			singleRow.Children(func() {
				display.AgentAvatarAnimated(hdrKey+"-av", avatarFor(avatars, selected.Agent), 22, taskAvatarMood(selected.State, waiting), pal, singleHover)
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
					ui.Text(desc).Style(s.FontSize(theme.FontSmall), s.TextColor(pal.Ink), s.SingleLine(true))
					p.buildHeaderSubtitle(pal, msg, selected, waiting, metrics)
				})
			})
		} else {
			ordered := orderRosterTasks(tasks)
			pileItems := make([]display.AvatarPileItem, 0, len(ordered))
			for _, t := range ordered {
				pileItems = append(pileItems, display.AvatarPileItem{
					ID: t.ID, Avatar: avatarFor(avatars, t.Agent), Mood: taskAvatarMood(t.State, p.hasPendingApproval(t.SessionID)),
				})
			}
			triggerHover := ui.NewSignal(false)
			trigger := ui.ButtonBase().Key(hdrKey+"-trigger").Style(
				s.Grow(1), s.MinWidth(0), s.Padding(theme.Space4, theme.Space6), s.Radius(pal.RBtn),
				s.Align(s.Center), s.Cursor(s.CursorPointer), s.Background(s.Transparent),
				s.Hover(s.Background(pal.CardHover)), s.When(menuOpenSig, s.Background(pal.CardHover)),
			).Label(fmt.Sprintf("@%s %s", selected.Agent, desc)).Expanded(menuOpenSig).Ref(anchor)
			pal.Hover(trigger)
			trigger.OnHover(func(in bool) { triggerHover.Set(in) })
			trigger.Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
					display.AvatarPile(pal, display.AvatarPileOptions{
						Key: hdrKey + "-pile", Items: pileItems, FocusID: selected.ID, Size: 26, Max: 3, Surface: pal.Shell,
						ExpandedFunc: func() bool { return triggerHover.Get() || menuOpenSig.Get() }, Reduced: pal.Reduced,
					})
					ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
						ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space4)).Children(func() {
							ui.Text(desc).Style(s.FontSize(theme.FontSmall), s.TextColor(pal.Ink), s.SingleLine(true), s.Shrink(1), s.MinWidth(0))
							rot := theme.AnimateToOrJump(func() float32 {
								if menuOpenSig.Get() {
									return 180
								}
								return 0
							}, ui.Animation{Duration: panelChevronDur, Ease: theme.EasePlumeOut}, func() bool { return pal.Reduced })
							ui.Icon(icons.ChevronDown).Key(hdrKey+"-caret").Style(
								s.Width(12), s.Height(12), s.TextColor(pal.InkFaint), s.NoShrink(true),
								ui.LivePose(func() s.Transform { return s.Transform{Rotate: rot.Get()} }),
							)
						})
						p.buildHeaderSubtitle(pal, msg, selected, waiting, metrics)
					})
				})
			})
			trigger.OnClick(func() {
				next := !menuOpenSig.Peek()
				p.ui.headerMenuOpen[hdrKey] = next
				menuOpenSig.Set(next)
			})
		}

		if selected.State.IsActive() {
			tid := selected.ID
			action.IconButton(pal, action.IconSpec{
				Key: "subagents-stop-" + tid, Icon: icons.CircleStop, Label: msg.StopBtn, Tooltip: msg.StopTaskTip,
				Size: theme.HeightSM, IconSize: 15, Tone: action.IconToneDangerHover, ShrinkZero: true,
				OnClick: func() {
					_, _ = p.Registry().StopTask("", tid)
					p.bumpUI(kit.DomainPanel, kit.DomainPlugins)
				},
			})
		}
	})

	ui.Show(func() bool { return menuOpenSig.Get() && len(tasks) > 1 }, func() {
		popW := float32(300)
		if req.PanelW > 0 {
			popW = min(float32(348), max(float32(240), req.PanelW-20))
		}
		p.buildRosterPopover(pal, msg, hdrKey+"-popover", *anchor, overlay.PlacementBottom, popW, req.SessionID, orderRosterTasks(tasks), selected.ID, avatars, func() {
			p.ui.headerMenuOpen[hdrKey] = false
			menuOpenSig.Set(false)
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

func (p *Plugin) avatarMapFor(cwd string) map[string]display.Avatar {
	reg := p.Registry()
	if reg == nil {
		return nil
	}
	records, _ := reg.Definitions().List(cwd, p.availableToolOptions())
	return avatarMapFromRecords(records)
}

func avatarMapFromRecords(records []domain.AgentRecord) map[string]display.Avatar {
	seeds := make([]display.AvatarSeed, len(records))
	for i, rec := range records {
		seeds[i] = display.AvatarSeed{Name: rec.Definition.Name, Avatar: rec.Definition.Avatar}
	}
	return display.AssignAvatars(seeds, nil)
}

func avatarFor(avatars map[string]display.Avatar, name string) display.Avatar {
	if av, ok := avatars[name]; ok {
		return av
	}
	return display.HashedAvatar(name, nil)
}

func taskAvatarMood(st domain.TaskState, waiting bool) display.AvatarMood {
	if waiting {
		return display.AvatarMoodWaiting
	}
	switch st {
	case domain.TaskQueued:
		return display.AvatarMoodWaiting
	case domain.TaskRunning:
		return display.AvatarMoodWorking
	case domain.TaskDone:
		return display.AvatarMoodDone
	case domain.TaskFailed:
		return display.AvatarMoodFailed
	case domain.TaskStopped:
		return display.AvatarMoodStopped
	default:
		return display.AvatarMoodIdle
	}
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
			label, icon := baseLabel, baseIcon
			if drafted {
				label, icon = msg.DraftedBtn, icons.Check
			}
			action.Button(pal, action.ButtonSpec{
				Key: key + "-btn", Label: label, Tooltip: msg.WayBackTip,
				Icon: icon, Tone: action.ToneSecondary, Size: action.SizeSM, Disabled: drafted,
				OnClick: func() {
					p.ui.wayBackDrafted[draftKey] = true
					draftedSig.Set(true)
					p.DraftInParentComposer(parentID, draftText, msg.DraftFilledToast)
				},
			})
		})
	})
}
