// panel.go 实现 plume.subagents 的 PanelTabContributor（右侧「子 Agent / Subagents」面板，快捷键 ⌥⌘U）：
// 面板规格声明、顶部头像叠放切换任务、任务元信息头、内嵌 childchat.ChildPane 与审批认领清理。
package subagents

import (
	"fmt"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/shell/builtin/childchat"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/collab/subagents"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func panelPaneID(tabID int) string {
	return fmt.Sprintf("subagents-tab-%d", tabID)
}

// PanelSpecs 声明右侧「子 Agent / Subagents」单实例面板规格。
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
		Icon:         icons.Layers,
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

// BuildPanelBody 渲染显式绑定到 req.SessionID 的子 Agent 面板（头像切换、来源卡、结构化回报、ChildPane 与草稿续跑条）。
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
		if len(tasks) == 0 {
			feedback.EmptyState(c, pal, feedback.EmptySpec{
				Key:      fmt.Sprintf("subagents-panel-empty-%d", req.TabID),
				Icon:     icons.Layers,
				Title:    msg.EmptyTitle,
				Subtitle: msg.EmptySubtitle,
			})
			return
		}

		selected := p.resolveSelectedTask(req.SessionID, tasks)
		avatars := p.avatarMapFor(req.CWD)
		selectedAvatar := avatarFor(avatars, selected.Agent)
		waiting := p.hasPendingApproval(selected.SessionID)

		// 1. 顶部头像叠放切换条。
		p.buildAvatarSwitcher(c, pal, req.SessionID, tasks, selected.ID, avatars)

		// 2. 选中任务元信息头、可折叠来源卡与结构化汇报作为 ChildPane 顶部插槽；宽屏展开时按 ChatMaxWidth 居中收束。
		headerSlot := func(hc *ui.Context, hp theme.Palette) {
			metrics := p.taskMetrics(selected, hc.Now())
			ui.Row(hc.Key(fmt.Sprintf("subagents-detail-hdr-%d-%s", req.TabID, selected.ID))).FillWidth().Justify(ui.Center).
				BorderWidth(0, 0, 1, 0).BorderColor(hp.LineSoft).Children(func() {
				col := ui.Column(hc).Grow(1).MinWidth(0).Padding(theme.Space8, theme.Space10).Gap(theme.Space8)
				if p.app != nil {
					col.MaxWidth(p.app.ChatMaxWidth())
				}
				col.Children(func() {
					p.buildTaskMetaRow(hc, hp, msg, selected, selectedAvatar, waiting, metrics)
					p.buildCollapsibleSourceCard(hc, hp, msg, req.TabID, selected)
					p.buildFinalReportCard(hc, hp, msg, req.TabID, selected, metrics)
				})
			})
		}

		// 3. 未完成任务在底部提供「接着跑 / 重新派发」草稿按钮（严格仅写草稿，绝不自动发送）。
		var aboveSlot func(ac *ui.Context, ap theme.Palette)
		if selected.State == domain.TaskStopped || selected.State == domain.TaskFailed {
			aboveSlot = func(ac *ui.Context, ap theme.Palette) {
				p.buildIncompleteActionBar(ac, ap, msg, req.SessionID, selected)
			}
		}

		if p.app != nil && p.childPane != nil && selected.SessionID != "" {
			p.childPane.Build(p.app, c, pal, childchat.Options{
				PaneID:            panelPaneID(req.TabID),
				SessionID:         selected.SessionID,
				Width:             req.PanelW,
				ReadOnly:          !selected.State.IsActive(),
				Popout:            req.Popout,
				HeaderSlot:        headerSlot,
				AboveComposerSlot: aboveSlot,
				ClaimApprovals:    false,
			})
		} else {
			headerSlot(c, pal)
			if aboveSlot != nil {
				aboveSlot(c, pal)
			}
		}
	})
}

func (p *Plugin) buildAvatarSwitcher(
	c *ui.Context,
	pal theme.Palette,
	parentID string,
	tasks []domain.TaskRecord,
	selectedID string,
	avatars map[string]display.Avatar,
) {
	ui.Row(c.Key("subagents-switcher")).FillWidth().Padding(theme.Space8, theme.Space10).
		Gap(theme.Space6).AlignItems(ui.Center).Wrap().
		BorderWidth(0, 0, 1, 0).BorderColor(pal.LineSoft).Children(func() {
		for _, task := range tasks {
			t := task
			av := avatarFor(avatars, t.Agent)
			col := display.AvatarColorUI(av.Color)
			active := t.ID == selectedID
			waiting, waitDetail := p.pendingApprovalDetail(t.SessionID)

			bg := pal.Card
			borderCol := pal.LineSoft
			if active {
				bg = pal.CardHover
				borderCol = col
			}
			pill := ui.ButtonBase(c.Key("subagents-tab-pill-"+t.ID)).Height(theme.HeightMD).
				Padding(0, theme.Space8, 0, theme.Space6).Radius(pal.RBtn).
				AlignItems(ui.Center).Cursor(ui.CursorPointer).
				Label(fmt.Sprintf("@%s %s", t.Agent, t.Description))
			if waiting && waitDetail != "" {
				pill.Tooltip(waitDetail)
			}
			if pill.Hovered() && !active {
				bg = pal.CardHover
			}
			pal.Hover(pill.Background(bg).Border(1, borderCol))
			pill.Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
					buildRoleAvatar(c, av, taskAvatarMood(t.State, waiting), 18)
					ui.Text(c, "@"+t.Agent).FontSize(theme.FontCaption).FontWeight(theme.WeightMedium).
						TextColor(pal.Ink).SingleLine()
					ui.Box(c).Size(6, 6).Radius(3).Background(statusDotColor(t.State, waiting, pal)).Shrink(0)
				})
			})
			pill.OnClick(func() {
				p.selectedTask[parentID] = t.ID
				c.Invalidate()
			})
		}
	})
}

func (p *Plugin) buildTaskMetaRow(
	c *ui.Context,
	pal theme.Palette,
	msg msgBundle,
	t domain.TaskRecord,
	av display.Avatar,
	waiting bool,
	metrics domain.TaskMetrics,
) {
	ui.Row(c.Key("subagents-meta-" + t.ID)).FillWidth().AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
		buildRoleAvatar(c, av, taskAvatarMood(t.State, waiting), 22)
		ui.Column(c).Grow(1).MinWidth(0).Gap(theme.Space2).Children(func() {
			ui.Text(c, t.Description).FontSize(theme.FontSmall).FontWeight(theme.WeightSemibold).
				TextColor(pal.Ink).SingleLine()
			metaSub := "@" + t.Agent
			if t.Model != "" {
				metaSub += " · " + t.Model
			}
			if t.Thinking != "" {
				metaSub += " · " + msg.thinkingLabel(t.Thinking)
			}
			if summary := domain.FormatTaskMetricsSummary(metrics, msg.en); summary != "" {
				metaSub += " · " + summary
			}
			ui.Text(c, metaSub).FontSize(theme.FontLabel).TextColor(pal.InkFaint).SingleLine()
		})
		statusText := msg.statusLabel(t.State)
		if waiting {
			statusText = msg.StatusWaitingApproval
		} else if metrics.Reconnecting {
			statusText = msg.ReconnectingLabel
		}
		display.Badge(c, pal, display.BadgeSpec{
			Key:  "subagents-status-" + t.ID,
			Text: statusText,
			Tone: taskStatusTone(t.State, waiting || metrics.Reconnecting),
			Dot:  true,
		})
		if t.State.IsActive() {
			action.IconButton(c, pal, action.IconSpec{
				Key:        "subagents-stop-" + t.ID,
				Icon:       icons.Stop,
				Label:      msg.StopBtn,
				Tooltip:    msg.StopBtn,
				Size:       theme.HeightSM,
				IconSize:   11,
				Tone:       action.IconToneDangerHover,
				ShrinkZero: true,
				OnClick: func() {
					_, _ = p.Registry().StopTask("", t.ID)
					c.Invalidate()
				},
			})
		}
	})
}

func (p *Plugin) resolveSelectedTask(parentID string, tasks []domain.TaskRecord) domain.TaskRecord {
	selID := p.selectedTask[parentID]
	for _, t := range tasks {
		if t.ID == selID {
			return t
		}
	}
	for i := len(tasks) - 1; i >= 0; i-- {
		if tasks[i].State.IsActive() {
			return tasks[i]
		}
	}
	return tasks[len(tasks)-1]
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

func buildRoleAvatar(c *ui.Context, av display.Avatar, mood display.AvatarMood, size float32) {
	display.AgentAvatar(c, av, size, mood)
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

func statusDotColor(st domain.TaskState, waiting bool, pal theme.Palette) ui.Color {
	if waiting {
		return pal.Warning
	}
	switch st {
	case domain.TaskRunning:
		return pal.Accent
	case domain.TaskDone:
		return pal.Ok
	case domain.TaskFailed:
		return pal.Danger
	case domain.TaskQueued:
		return pal.Warning
	default:
		return pal.InkFaint
	}
}
