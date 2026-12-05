// cards.go 实现 plume.subagents 的 ChatCardContributor（对话内 TaskCard 与 agentDelivery 送回行）
// 以及 ComposerAboveContributor（主输入框上方 AgentsBar 运行/排队状态条）。
package subagents

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/collab/subagents"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type cardTaskMeta struct {
	TaskID      string `json:"taskId"`
	SessionID   string `json:"sessionId"`
	Agent       string `json:"agent"`
	Description string `json:"description"`
	State       string `json:"state"`
}

// --- ChatCardContributor ---

// MatchToolCard 声明接管对话流内 task 与 stop_subagent 工具调用卡片的自绘。
func (p *Plugin) MatchToolCard(req stateplugins.ToolCardReq) bool {
	if !p.enabled.Load() {
		return false
	}
	return req.ToolName == "task" || req.ToolName == "stop_subagent"
}

// BuildToolCard 在对话流内渲染扁平克制的 TaskCard（展示角色头像、任务描述、实时状态、停止与打开面板联动）。
func (p *Plugin) BuildToolCard(c *ui.Context, pal theme.Palette, m locales.Messages, req stateplugins.ToolCardReq) {
	if !p.enabled.Load() || c == nil {
		return
	}
	msg := bundleFor(c, m)
	meta := parseCardMeta(req)
	liveTask, hasLive := p.lookupTaskForCard(req.SessionID, req.CallID, meta.TaskID)
	if hasLive {
		meta.TaskID = liveTask.ID
		meta.SessionID = liveTask.SessionID
		meta.Agent = liveTask.Agent
		meta.Description = liveTask.Description
		meta.State = string(liveTask.State)
	}
	if meta.Agent == "" {
		meta.Agent = "general"
	}
	if meta.Description == "" {
		meta.Description = strings.TrimSpace(req.Summary)
	}

	avatars := p.avatarMapFor(p.sessionCWD(req.SessionID))
	av := avatarFor(avatars, meta.Agent)
	st := domain.TaskState(meta.State)
	if st == "" {
		if req.IsError {
			st = domain.TaskFailed
		} else if req.Pending || !req.Done {
			st = domain.TaskRunning
		} else {
			st = domain.TaskDone
		}
	}
	waiting := meta.SessionID != "" && p.hasPendingApproval(meta.SessionID)
	var metrics domain.TaskMetrics
	if hasLive {
		metrics = p.taskMetrics(liveTask, c.Now())
	}

	panePfx := ""
	if pid := strings.TrimSpace(req.PaneID); pid != "" {
		panePfx = pid + "-"
	}
	cardKey := "subagents-toolcard-" + panePfx + req.CallID
	if req.CallID == "" {
		cardKey = "subagents-toolcard-" + panePfx + meta.TaskID
	}

	// 外层为平级 Row，主点击区与停止按钮严格分离，杜绝点击停止穿透触发打开子 Agent 面板。
	shell := ui.Row(c.Key(cardKey)).FillWidth().Radius(pal.RCard).AlignItems(ui.Center).
		Background(pal.Card).Border(1, pal.LineSoft).Padding(theme.Space4, theme.Space6).Gap(theme.Space6)
	shell.Children(func() {
		openBtn := ui.ButtonBase(c.Key(cardKey+"-open")).Grow(1).MinWidth(0).
			Padding(theme.Space4, theme.Space4).Radius(pal.RSM).AlignItems(ui.Center).Cursor(ui.CursorPointer).
			Label(fmt.Sprintf("@%s %s", meta.Agent, meta.Description))
		bg := ui.Transparent
		if openBtn.Hovered() {
			bg = pal.CardHover
		}
		pal.Hover(openBtn.Background(bg))
		openBtn.Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
				buildRoleAvatar(c, av, taskAvatarMood(st, waiting), 22)
				ui.Column(c).Grow(1).MinWidth(0).Gap(theme.Space2).Children(func() {
					title := meta.Description
					if req.ToolName == "stop_subagent" && title == "" {
						title = msg.StoppedActionTitle
					}
					ui.Text(c, title).FontSize(theme.FontSmall).FontWeight(theme.WeightMedium).
						TextColor(pal.Ink).SingleLine()
					sub := "@" + meta.Agent
					if meta.TaskID != "" {
						sub += " · " + meta.TaskID
					}
					if hasLive {
						if summary := domain.FormatTaskMetricsSummary(metrics, msg.en); summary != "" {
							sub += " · " + summary
						}
						if metrics.Incomplete {
							sub += " · " + msg.IncompleteReportBadge
						}
					}
					ui.Text(c, sub).FontSize(theme.FontLabel).TextColor(pal.InkFaint).SingleLine()
				})

				statusLabel := msg.statusLabel(st)
				if waiting {
					statusLabel = msg.StatusWaitingApproval
				} else if metrics.Reconnecting {
					statusLabel = msg.ReconnectingLabel
				}
				display.Badge(c, pal, display.BadgeSpec{
					Key:  cardKey + "-status",
					Text: statusLabel,
					Tone: taskStatusTone(st, waiting || metrics.Reconnecting),
					Dot:  true,
				})
				ui.Icon(c, icons.Chevron).Size(12, 12).TextColor(pal.InkFaint).Shrink(0)
			})
		})
		openBtn.OnClick(func() {
			p.OpenPanelForTask(c, req.SessionID, meta.TaskID)
		})

		if st.IsActive() && meta.TaskID != "" {
			tid := meta.TaskID
			action.IconButton(c, pal, action.IconSpec{
				Key:        cardKey + "-stop",
				Icon:       icons.Stop,
				Label:      msg.StopBtn,
				Tooltip:    msg.StopBtn,
				Size:       theme.HeightXS,
				IconSize:   10,
				Tone:       action.IconToneDangerHover,
				ShrinkZero: true,
				OnClick: func() {
					_, _ = p.Registry().StopTask("", tid)
					c.Invalidate()
				},
			})
		}
	})
}

// MatchDeliveryRow 声明接管来自 plume.subagents 的后台回报投递行渲染。
func (p *Plugin) MatchDeliveryRow(req stateplugins.DeliveryRowReq) bool {
	if !p.enabled.Load() {
		return false
	}
	kind := strings.ToLower(strings.TrimSpace(req.DeliveryKind))
	return kind == domain.PluginID || kind == "subagent" || strings.HasPrefix(kind, "plume.subagents")
}

// BuildDeliveryRow 渲染紧凑可点击送回行「消息来自 @agent · 描述 ›」，点击打开子 Agent 面板并定位任务。
func (p *Plugin) BuildDeliveryRow(c *ui.Context, pal theme.Palette, m locales.Messages, req stateplugins.DeliveryRowReq) {
	if !p.enabled.Load() || c == nil {
		return
	}
	msg := bundleFor(c, m)
	var meta cardTaskMeta
	if len(req.Details) > 0 {
		_ = json.Unmarshal(req.Details, &meta)
	}
	if task, ok := p.lookupTaskForDelivery(req, meta.TaskID); ok {
		meta.TaskID = task.ID
		meta.SessionID = task.SessionID
		meta.Agent = task.Agent
		meta.Description = task.Description
		meta.State = string(task.State)
	}
	if meta.Agent == "" {
		meta.Agent = "general"
	}
	desc := strings.TrimSpace(meta.Description)
	if desc == "" {
		desc = strings.TrimSpace(req.Summary)
	}
	headline := fmt.Sprintf(msg.DeliveryPrefix, meta.Agent, desc)

	avatars := p.avatarMapFor(p.sessionCWD(req.SessionID))
	av := avatarFor(avatars, meta.Agent)
	st := domain.TaskState(meta.State)
	if st == "" {
		st = domain.TaskDone
	}

	rowKey := fmt.Sprintf("subagents-deliv-%s-%s-%d-%s", strings.TrimSpace(req.PaneID), req.SessionID, req.MessageSeq, meta.TaskID)
	btn := ui.ButtonBase(c.Key(rowKey)).FillWidth().Height(theme.HeightDefault).
		Padding(0, theme.Space10).Radius(pal.RBtn).AlignItems(ui.Center).
		Cursor(ui.CursorPointer).Label(headline)
	bg := pal.Card
	if btn.Hovered() {
		bg = pal.CardHover
	}
	pal.Hover(btn.Background(bg).Border(1, pal.LineSoft))
	btn.Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
			buildRoleAvatar(c, av, taskAvatarMood(st, false), 18)
			ui.Text(c, headline).FontSize(theme.FontCaption).FontWeight(theme.WeightMedium).
				TextColor(pal.Ink).SingleLine().Grow(1).MinWidth(0)
			ui.Box(c).Size(6, 6).Radius(3).Background(statusDotColor(st, false, pal)).Shrink(0)
			ui.Icon(c, icons.Chevron).Size(12, 12).TextColor(pal.InkMuted).Shrink(0)
		})
	})
	btn.OnClick(func() {
		p.OpenPanelForTask(c, req.SessionID, meta.TaskID)
	})
}

// --- ComposerAboveContributor ---

// BuildComposerAbove 在父会话主输入框上方渲染运行/排队中的 AgentsBar，点击直达子 Agent 面板。
func (p *Plugin) BuildComposerAbove(c *ui.Context, pal theme.Palette, m locales.Messages, req stateplugins.ComposerAboveReq) {
	if !p.enabled.Load() || c == nil || req.IsChild || strings.TrimSpace(req.SessionID) == "" {
		return
	}
	tasks := p.Registry().Store().ListTasks(req.SessionID)
	var active []domain.TaskRecord
	running, queued := 0, 0
	anyWaiting := false
	for _, t := range tasks {
		if !t.State.IsActive() {
			continue
		}
		active = append(active, t)
		if t.State == domain.TaskRunning {
			running++
		} else {
			queued++
		}
		if p.hasPendingApproval(t.SessionID) {
			anyWaiting = true
		}
	}
	if len(active) == 0 {
		return
	}

	msg := bundleFor(c, m)
	avatars := p.avatarMapFor(req.CWD)
	summary := msg.barSummary(running, queued)
	firstTask := active[0]

	barKey := "subagents-agents-bar-" + strings.TrimSpace(req.PaneID) + "-" + req.SessionID
	bar := ui.ButtonBase(c.Key(barKey)).FillWidth().
		Height(theme.HeightForm).Padding(0, theme.Space10).Radius(pal.RBtn).
		AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(summary)
	bg := pal.Card
	if bar.Hovered() {
		bg = pal.CardHover
	}
	borderCol := pal.LineSoft
	if anyWaiting {
		borderCol = pal.Warning.Alpha(0.55)
	}
	pal.Hover(bar.Background(bg).Border(1, borderCol))

	bar.Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(theme.Space4).Shrink(0).Children(func() {
				limit := min(4, len(active))
				for i := 0; i < limit; i++ {
					t := active[i]
					buildRoleAvatar(c, avatarFor(avatars, t.Agent), taskAvatarMood(t.State, p.hasPendingApproval(t.SessionID)), 18)
				}
			})
			ui.Text(c, summary).FontSize(theme.FontCaption).FontWeight(theme.WeightMedium).
				TextColor(pal.Ink).SingleLine().Grow(1).MinWidth(0)
			if anyWaiting {
				display.Badge(c, pal, display.BadgeSpec{
					Key:  barKey + "-wait",
					Text: msg.StatusWaitingApproval,
					Tone: display.BadgeWarning,
					Dot:  true,
				})
			}
			ui.Icon(c, icons.Chevron).Size(13, 13).TextColor(pal.InkMuted).Shrink(0)
		})
	})
	bar.OnClick(func() {
		p.OpenPanelForTask(c, req.SessionID, firstTask.ID)
	})
}

func parseCardMeta(req stateplugins.ToolCardReq) cardTaskMeta {
	var meta cardTaskMeta
	if len(req.Details) > 0 {
		_ = json.Unmarshal(req.Details, &meta)
	}
	if len(req.Input) > 0 {
		var in struct {
			ID           string `json:"id"`
			Description  string `json:"description"`
			SubagentType string `json:"subagent_type"`
			Resume       string `json:"resume"`
		}
		if err := json.Unmarshal(req.Input, &in); err == nil {
			if meta.TaskID == "" {
				if in.ID != "" {
					meta.TaskID = in.ID
				} else if in.Resume != "" {
					meta.TaskID = in.Resume
				}
			}
			if meta.Description == "" {
				meta.Description = in.Description
			}
			if meta.Agent == "" && in.SubagentType != "" {
				meta.Agent = in.SubagentType
			}
		}
	}
	return meta
}

func (p *Plugin) lookupTaskForCard(parentID, callID, taskID string) (domain.TaskRecord, bool) {
	st := p.Registry().Store()
	if taskID != "" {
		if t, ok := st.GetTask(taskID); ok {
			return t, true
		}
	}
	if callID != "" {
		for _, t := range st.ListTasks(parentID) {
			if t.ToolCallID == callID {
				return t, true
			}
		}
	}
	return domain.TaskRecord{}, false
}

func (p *Plugin) lookupTaskForDelivery(req stateplugins.DeliveryRowReq, taskID string) (domain.TaskRecord, bool) {
	st := p.Registry().Store()
	if taskID != "" {
		if t, ok := st.GetTask(taskID); ok {
			return t, true
		}
	}
	if req.SourceSession != "" {
		if t, ok := st.FindBySession(req.SourceSession); ok {
			return t, true
		}
	}
	if req.ToolCallID != "" {
		for _, t := range st.ListTasks(req.SessionID) {
			if t.ToolCallID == req.ToolCallID {
				return t, true
			}
		}
	}
	return domain.TaskRecord{}, false
}

func (p *Plugin) sessionCWD(sessionID string) string {
	if p.app == nil {
		return ""
	}
	return p.app.SessionCWD(sessionID)
}
