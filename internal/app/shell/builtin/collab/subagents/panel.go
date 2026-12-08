// panel.go 实现 plume.subagents 的 PanelTabContributor（右侧「子 Agent / Subagents」面板，快捷键 ⌥⌘U）：
// 单行紧凑顶栏（单任务头像/多任务 AvatarPile + 向下名单 Popover + 停止）、内嵌 SteerMode ChildPane 与流内简报/报告尾。
package subagents

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/shell/builtin/childchat"
	"plume/internal/app/shell/builtin/collab/subagents/nativeview"
	stateplugins "plume/internal/app/state/extensions/plugins"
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
	msg := bundleFor(nil, m)
	desc := msg.PanelDesc
	if p.app != nil {
		if waitTip := p.waitingApprovalSummary(p.app.ActiveSessionID(), msg); waitTip != "" {
			desc = waitTip
		}
	}
	return []stateplugins.PluginPanelSpec{{
		Kind:         domain.PanelKind,
		Title:        msg.PanelTitle,
		Description:  desc,
		Icon:         icons.Bot,
		ShortcutHint: panelShortcutHint(),
		TailKey:      ui.KeyU,
		Multiple:     false,
		Order:        30,
		Available:    func(ctx stateplugins.PanelAvailabilityContext) bool { return ctx.Session },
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
	if p.app != nil {
		if sid := p.app.ActiveSessionID(); sid != "" {
			p.manualClosed[sid] = true
		}
	}
}

// PanelConsumesEscape 子 Agent 面板无模态拦截，交由宿主默认 Escape 路由。
func (p *Plugin) PanelConsumesEscape(_ *ui.Context, _ int, _ string) bool { return false }

// BuildPanelBody 渲染右侧子 Agent 面板（单行 Header + 名单浮层 + 流内 TaskBrief / Report / WayBack + 底部 SteerMode 输入框）。
func (p *Plugin) BuildPanelBody(c *ui.Context, pal theme.Palette, m locales.Messages, req stateplugins.PanelBodyReq) {
	if !p.enabled.Load() || c == nil {
		return
	}
	reg := p.Registry()
	msg := bundleFor(c, m)
	tasks := reg.Store().ListTasks(req.SessionID)

	root := ui.Column(c.Key(fmt.Sprintf("subagents-panel-%d-%s", req.TabID, req.SessionID))).
		Grow(1).MinHeight(0).FillWidth().Background(pal.Shell).Clip()
	root.Children(func() {
		if strings.TrimSpace(req.SessionID) == "" || len(tasks) == 0 {
			emptyTitle, emptySub := msg.EmptyTitle, msg.EmptySubtitle
			if strings.TrimSpace(req.SessionID) == "" {
				emptyTitle, emptySub = msg.NoSessionTitle, ""
			}
			emptyView := func(ec *ui.Context, ep theme.Palette) {
				ui.Column(ec).Grow(1).MinHeight(0).FillWidth().Center().Children(func() {
					feedback.EmptyState(ec, ep, feedback.EmptySpec{
						Key: fmt.Sprintf("subagents-panel-empty-%d", req.TabID), Icon: icons.Bot,
						Title: emptyTitle, Subtitle: emptySub,
					})
				})
			}
			if p.app != nil && p.childPane != nil {
				p.childPane.Build(p.app, c, pal, childchat.Options{
					PaneID: panelPaneID(req.TabID), SessionID: "", Width: req.PanelW, Popout: req.Popout,
					SteerMode: true, ComposerDisabled: true, ReadOnlyModelBadge: false,
					Placeholder: msg.SteerPlaceholderEmpty, EmptySlot: emptyView,
				})
			} else {
				emptyView(c, pal)
			}
			return
		}

		selected := p.resolveSelectedTask(req.SessionID, tasks)
		avatars := p.avatarMapFor(req.CWD)
		waiting := p.hasPendingApproval(selected.SessionID)
		metrics := p.taskMetrics(selected, c.Now())
		if selected.State == domain.TaskRunning {
			c.After(time.Second)
		}

		// 1. 单行紧凑顶栏（单任务头像 / 多任务 AvatarPile + 向下 RosterMenu Popover + 停止）。
		p.buildCompactPanelHeader(c, pal, msg, req, tasks, selected, avatars, waiting, metrics)

		// 2. 子会话消息流：仅宿主托管 TaskRunning 允许插话（原生只读、queued 与终态均禁用），空消息时提供可滚动 EmptySlot。
		isNative := selected.IsProviderNative()
		canSteer := selected.State == domain.TaskRunning && !isNative
		placeholder := msg.SteerPlaceholderFinished
		switch {
		case isNative:
			placeholder = nativeview.ComposerPlaceholder(msg.en, selected.Provider)
		case selected.State == domain.TaskRunning:
			placeholder = msg.SteerPlaceholderRunning
		case selected.State == domain.TaskQueued:
			placeholder = msg.SteerPlaceholderQueued
		}
		hasOutput := strings.TrimSpace(selected.ResultText) != "" || len(selected.Yielded) > 0 ||
			len(selected.YieldWarnings) > 0 || strings.TrimSpace(selected.Error) != ""
		needWayBack := !isNative && !selected.State.IsActive() && (metrics.Incomplete || selected.State == domain.TaskFailed || selected.State == domain.TaskStopped)
		hasFooter := hasOutput || needWayBack
		renderBrief := func(bc *ui.Context, bp theme.Palette, prompt string, msgID int, _ float32) bool {
			text := strings.TrimSpace(prompt)
			if text == "" {
				text = strings.TrimSpace(selected.Prompt)
			}
			if text == "" {
				return false
			}
			p.buildTaskBrief(bc, bp, msg, fmt.Sprintf("%d-%s-%d", req.TabID, selected.ID, msgID), text)
			return true
		}
		var renderFooter func(fc *ui.Context, fp theme.Palette, maxW float32)
		if hasFooter {
			renderFooter = func(fc *ui.Context, fp theme.Palette, _ float32) {
				p.buildTurnReportAndWayBack(fc, fp, msg, req.TabID, req.SessionID, selected, metrics)
			}
		}
		emptyKey := fmt.Sprintf("subagents-empty-flow-%d-%s", req.TabID, selected.ID)
		emptySlot := func(ec *ui.Context, ep theme.Palette) {
			if strings.TrimSpace(selected.Prompt) == "" && !selected.State.IsActive() && !hasFooter && !nativeview.HasBodyContent(selected) {
				ui.Column(ec).Grow(1).MinHeight(0).FillWidth().Center().Children(func() {
					feedback.EmptyState(ec, ep, feedback.EmptySpec{Key: emptyKey + "-noout", Icon: icons.Bot, Title: msg.NoOutputTitle})
				})
				return
			}
			ui.Column(ec.Key(emptyKey + "-wrap")).Grow(1).MinHeight(0).FillWidth().Children(func() {
				layout.NativeScroll(ec, ep, emptyKey+"-scroll", p.ui.emptyScrollFor(emptyKey), layout.NativeScrollOptions{}, func() {
					ui.Column(ec.Key(emptyKey)).FillWidth().Padding(theme.Space12, theme.Space16).Gap(theme.Space10).Children(func() {
						if strings.TrimSpace(selected.Prompt) != "" {
							p.buildTaskBrief(ec, ep, msg, fmt.Sprintf("%d-%s-empty", req.TabID, selected.ID), selected.Prompt)
						}
						if isNative {
							nativeview.BuildActivityCard(ec, ep, emptyKey+"-act", selected, msg.en)
						}
						if hasFooter {
							p.buildTurnReportAndWayBack(ec, ep, msg, req.TabID, req.SessionID, selected, metrics)
						}
					})
				})
			})
		}
		if p.app != nil && p.childPane != nil && (selected.SessionID != "" || isNative) {
			p.childPane.Build(p.app, c, pal, childchat.Options{
				PaneID: panelPaneID(req.TabID), SessionID: selected.SessionID, Width: req.PanelW, Popout: req.Popout,
				SteerMode: true, ComposerDisabled: !canSteer, ReadOnlyModelBadge: !isNative, ModelBadgeTip: msg.ModelBadgeTip,
				Placeholder: placeholder, EmptySlot: emptySlot,
				RenderFirstUserMsg: renderBrief, RenderTurnFooter: renderFooter,
				FilterReplyText: func(_ int, isLastReply bool, text string) string {
					if isLastReply && domain.ReportMatchesProse(selected, text) {
						return ""
					}
					return text
				},
				ClaimApprovals: false,
			})
		} else {
			emptySlot(c, pal)
		}
	})
}

func (p *Plugin) buildHeaderSubtitle(c *ui.Context, pal theme.Palette, msg msgBundle, selected domain.TaskRecord, waiting bool, metrics domain.TaskMetrics) {
	statusCol := pal.InkFaint
	if selected.State == domain.TaskFailed {
		statusCol = pal.Danger
	} else if waiting {
		statusCol = pal.Accent
	}
	statusText := msg.taskCardStatus(selected.State, waiting, true, metrics)
	var liveAct string
	if selected.State == domain.TaskRunning && !waiting && !metrics.Reconnecting {
		liveAct = p.liveTaskActivity(selected, msg)
	}
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
		ui.Text(c, "@"+selected.Agent).Font("monospace").FontSize(theme.FontLabel).TextColor(pal.InkFaint).SingleLine().Shrink(0)
		ui.Text(c, statusText).FontSize(theme.FontLabel).FontFeatures("tnum").TextColor(statusCol).SingleLine().Shrink(0)
		if liveAct != "" {
			ui.Text(c, liveAct).FontSize(theme.FontLabel).TextColor(pal.InkFaint).SingleLine().Shrink(1).MinWidth(0)
		}
	})
}

func (p *Plugin) buildCompactPanelHeader(
	c *ui.Context, pal theme.Palette, msg msgBundle,
	req stateplugins.PanelBodyReq, tasks []domain.TaskRecord, selected domain.TaskRecord,
	avatars map[string]display.Avatar, waiting bool, metrics domain.TaskMetrics,
) {
	hdrKey := fmt.Sprintf("subagents-hdr-%d-%s", req.TabID, req.SessionID)
	menuOpen := p.ui.headerMenuOpen[hdrKey]
	if len(tasks) <= 1 && menuOpen {
		p.ui.headerMenuOpen[hdrKey] = false
		menuOpen = false
	}
	desc := strings.TrimSpace(selected.Description)
	if desc == "" {
		desc = msg.DefaultTaskTitle
	}
	anchor := anchorHandleFor(p.ui.headerAnchors, hdrKey)

	hdr := ui.Row(c.Key(hdrKey)).FillWidth().Padding(theme.Space6, theme.Space10, theme.Space6, theme.Space6).
		Gap(theme.Space6).AlignItems(ui.Center).
		BorderWidth(0, 0, 1, 0).BorderColor(pal.Line)
	hdr.Children(func() {
		if len(tasks) == 1 {
			singleRow := ui.Row(c.Key(hdrKey+"-single")).Grow(1).MinWidth(0).Padding(theme.Space2, theme.Space4).
				AlignItems(ui.Center).Gap(theme.Space8)
			singleRow.Children(func() {
				display.AgentAvatarAnimated(c, hdrKey+"-av", avatarFor(avatars, selected.Agent), 22, taskAvatarMood(selected.State, waiting), pal, singleRow.Hovered())
				ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
					ui.Text(c, desc).FontSize(theme.FontSmall).TextColor(pal.Ink).SingleLine()
					p.buildHeaderSubtitle(c, pal, msg, selected, waiting, metrics)
				})
			})
		} else {
			ordered := orderRosterTasks(tasks)
			pileItems := make([]display.AvatarPileItem, 0, len(ordered))
			for _, t := range ordered {
				pileItems = append(pileItems, display.AvatarPileItem{
					ID: t.ID, Avatar: avatarFor(avatars, t.Agent),
					Mood: taskAvatarMood(t.State, p.hasPendingApproval(t.SessionID)),
				})
			}
			trigger := ui.ButtonBase(c.Key(hdrKey+"-trigger")).Grow(1).MinWidth(0).
				Padding(theme.Space4, theme.Space6).Radius(pal.RBtn).
				AlignItems(ui.Center).Cursor(ui.CursorPointer).
				Label(fmt.Sprintf("@%s %s", selected.Agent, desc)).
				Expanded(menuOpen).Bind(anchor)
			bg := ui.Transparent
			if menuOpen || trigger.Hovered() {
				bg = pal.CardHover
			}
			pal.Hover(trigger.Background(bg))
			trigger.Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
					surf := pal.Shell
					if menuOpen || trigger.Hovered() {
						surf = pal.CardHover
					}
					display.AvatarPile(c, pal, display.AvatarPileOptions{
						Key: hdrKey + "-pile", Items: pileItems, FocusID: selected.ID,
						Size: 26, Max: 3, Surface: surf, Expanded: trigger.Hovered() || menuOpen, Reduced: pal.Reduced,
					})
					ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
						ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space4).Children(func() {
							ui.Text(c, desc).FontSize(theme.FontSmall).
								TextColor(pal.Ink).SingleLine().Shrink(1).MinWidth(0)
							deg := float32(0)
							if menuOpen {
								deg = 180
							}
							chev := ui.Icon(c.Key(hdrKey+"-caret"), icons.ChevronDown).Size(12, 12).TextColor(pal.InkFaint).Shrink(0)
							theme.AnimatePoseOrInstant(chev, ui.Pose{Rotate: deg}, ui.Animation{
								Duration: panelChevronDur, Ease: theme.EasePlumeOut,
							}, pal.Reduced)
						})
						p.buildHeaderSubtitle(c, pal, msg, selected, waiting, metrics)
					})
				})
			})
			trigger.OnClick(func() {
				p.ui.headerMenuOpen[hdrKey] = !menuOpen
				c.Invalidate()
			})
		}

		if selected.State.IsActive() && !selected.IsProviderNative() {
			tid := selected.ID
			action.IconButton(c, pal, action.IconSpec{
				Key: "subagents-stop-" + tid, Icon: icons.CircleStop,
				Label: msg.StopBtn, Tooltip: msg.StopTaskTip,
				Size: theme.HeightSM, IconSize: 15, Tone: action.IconToneDangerHover, ShrinkZero: true,
				OnClick: func() {
					_, _ = p.Registry().StopTask("", tid)
					c.Invalidate()
				},
			})
		}
	})

	if menuOpen && len(tasks) > 1 {
		popW := float32(300)
		if req.PanelW > 0 {
			popW = min(float32(348), max(float32(240), req.PanelW-20))
		}
		p.buildRosterPopover(c, pal, msg, hdrKey+"-popover", *anchor, overlay.PlacementBottom, popW, req.SessionID, orderRosterTasks(tasks), selected.ID, avatars, func() {
			p.ui.headerMenuOpen[hdrKey] = false
		})
	}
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
	if waiting || st == domain.TaskQueued {
		return display.AvatarMoodWaiting
	}
	switch st {
	case domain.TaskRunning:
		return display.AvatarMoodWorking
	case domain.TaskDone:
		return display.AvatarMoodDone
	case domain.TaskFailed:
		return display.AvatarMoodFailed
	case domain.TaskStopped:
		return display.AvatarMoodStopped
	}
	return display.AvatarMoodIdle
}

func (p *Plugin) buildWayBackRow(c *ui.Context, pal theme.Palette, msg msgBundle, key, parentID string, t domain.TaskRecord) {
	draftKey := fmt.Sprintf("%s:%d:%d", t.ID, t.ResumedCount, t.FinishedAt)
	drafted := p.ui.wayBackDrafted[draftKey]

	label, icon, draftText := msg.RedispatchBtn, icons.RotateCcw, msg.redispatchDraft(t)
	if t.Resumable {
		label, icon, draftText = msg.ContinueBtn, icons.Play, msg.continueDraft(t)
	}
	if drafted {
		label, icon = msg.DraftedBtn, icons.Check
	}

	ui.Row(c.Key(key)).FillWidth().Justify(ui.Start).Children(func() {
		action.Button(c, pal, action.ButtonSpec{
			Key: key + "-btn", Label: label, Tooltip: msg.WayBackTip,
			Icon: icon, Tone: action.ToneSecondary, Size: action.SizeSM, Disabled: drafted,
			OnClick: func() {
				p.ui.wayBackDrafted[draftKey] = true
				p.DraftInParentComposer(c, parentID, draftText, msg.DraftFilledToast)
			},
		})
	})
}
