// contributors.go 实现 plume.subagents 的 MentionContributor（@<agent>）、EnvironmentSectionContributor（order 20）
// 与 CommandContributor（⌥⌘U + Cmd+K）。
package subagents

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/environment"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/core/commands"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/collab/subagents"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// --- MentionContributor ---

// MentionItems 向输入框 @ 提及自动补全贡献所有启用中的子智能体角色（@general / @explore / @review 等）。
func (p *Plugin) MentionItems(req stateplugins.MentionQuery, m locales.Messages) []stateplugins.MentionItem {
	if !p.enabled.Load() {
		return nil
	}
	msg := bundleFor(nil, m)
	roles := p.Registry().EnabledRolesFor(req.CWD)
	q := strings.ToLower(strings.TrimSpace(req.Query))
	out := make([]stateplugins.MentionItem, 0, len(roles))
	for i, role := range roles {
		desc := msg.roleDesc(role)
		if q != "" {
			match := strings.Contains(strings.ToLower(role.Name), q) ||
				strings.Contains(strings.ToLower(role.Label), q) ||
				strings.Contains(strings.ToLower(desc), q)
			if !match {
				continue
			}
		}
		out = append(out, stateplugins.MentionItem{
			ID:         "subagent-" + role.Name,
			InsertText: "@" + role.Name + " ",
			Title:      "@" + role.Name,
			Subtitle:   desc,
			Category:   msg.MentionCategory,
			Icon:       roleIcon(role.Name),
			Priority:   10 + i,
		})
	}
	return out
}

// --- EnvironmentSectionContributor ---

// EnvironmentSections 在顶层会话右上角环境卡片贡献 order=20 的 subagents 分区，并在子会话待审批时上报 Attention。
func (p *Plugin) EnvironmentSections(req stateplugins.EnvironmentSectionReq, m locales.Messages) []environment.SectionSnapshot {
	if !p.enabled.Load() || req.IsChild || strings.TrimSpace(req.SessionID) == "" {
		return nil
	}
	tasks := p.Registry().Store().ListTasks(req.SessionID)
	msg := bundleFor(nil, m)
	running := false
	attention := ""
	for _, t := range tasks {
		if t.State.IsActive() {
			running = true
		}
		if attention == "" && p.hasPendingApproval(t.SessionID) {
			attention = msg.EnvAttentionApproval
		}
	}
	avatars := p.avatarMapFor(req.CWD)
	sid := req.SessionID
	tasksSnap := append([]domain.TaskRecord(nil), tasks...)

	return []environment.SectionSnapshot{{
		ID:         environment.SectionID(domain.PanelKind),
		Place:      environment.PlaceBackground,
		Order:      20,
		Label:      msg.EnvSectionTitle,
		ShowCount:  true,
		ItemCount:  len(tasksSnap),
		HasContent: len(tasksSnap) > 0,
		Running:    running,
		Attention:  attention,
		Render: func(c *ui.Context, pal theme.Palette) {
			ui.Column(c.Key("env-subagents-" + sid)).FillWidth().Gap(theme.Space4).Children(func() {
				for _, item := range tasksSnap {
					t := item
					waiting := p.hasPendingApproval(t.SessionID)
					btn := ui.ButtonBase(c.Key("env-subagent-row-"+t.ID)).FillWidth().Height(theme.HeightMD).
						Padding(0, theme.Space6).Radius(pal.RSM).AlignItems(ui.Center).
						Cursor(ui.CursorPointer).Label("@" + t.Agent + " " + t.Description)
					bg := ui.Transparent
					if btn.Hovered() {
						bg = pal.CardHover
					}
					pal.Hover(btn.Background(bg))
					btn.Children(func() {
						ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
							buildRoleAvatar(c, avatarFor(avatars, t.Agent), taskAvatarMood(t.State, waiting), 16)
							ui.Text(c, "@"+t.Agent).FontSize(theme.FontLabel).FontWeight(theme.WeightMedium).
								TextColor(pal.Ink).SingleLine()
							ui.Text(c, t.Description).FontSize(theme.FontLabel).TextColor(pal.InkMuted).
								SingleLine().Grow(1).MinWidth(0)
							lbl := msg.statusLabel(t.State)
							if waiting {
								lbl = msg.StatusWaitingApproval
							}
							display.Badge(c, pal, display.BadgeSpec{
								Text:     lbl,
								Tone:     taskStatusTone(t.State, waiting),
								Dot:      true,
								FontSize: theme.FontMicro,
							})
						})
					})
					btn.OnClick(func() {
						p.OpenPanelForTask(c, sid, t.ID)
					})
				}
			})
		},
	}}
}

// --- CommandContributor ---

// CmdKEntries 向 Cmd+K 快速命令面板注册开关子 Agent 面板与停止全部运行中子任务动作。
func (p *Plugin) CmdKEntries(sessionID string, m locales.Messages) []stateplugins.PluginCmdKEntry {
	if !p.enabled.Load() || strings.TrimSpace(sessionID) == "" {
		return nil
	}
	msg := bundleFor(nil, m)
	entries := []stateplugins.PluginCmdKEntry{{
		ID:       "subagents-toggle-panel",
		Group:    m.CmdKGroupAction(),
		Title:    msg.CmdOpenPanel,
		Subtitle: panelShortcutHint(),
		Keywords: []string{"subagents", "agents", "panel", "子 Agent", "子智能体", "面板"},
		Icon:     icons.Layers,
		Run:      func(c *ui.Context) { p.TogglePanel(c) },
	}}
	if cnt, _ := p.Registry().PendingSummary(sessionID); cnt > 0 {
		sid := sessionID
		entries = append(entries, stateplugins.PluginCmdKEntry{
			ID:       "subagents-stop-all",
			Group:    m.CmdKGroupAction(),
			Title:    msg.CmdStopAll,
			Subtitle: fmt.Sprintf("%d", cnt),
			Keywords: []string{"subagents", "stop", "cancel", "停止", "子 Agent"},
			Icon:     icons.Stop,
			Run:      func(_ *ui.Context) { p.Registry().OnParentStopped(sid) },
		})
	}
	return entries
}

// SlashCommands 子智能体使用 @<agent> 提及与 ⌥⌘U 面板，不注册额外斜杠命令。
func (p *Plugin) SlashCommands(_ locales.Messages) []commands.Entry { return nil }

// HandleGlobalShortcut 响应 ⌥⌘U（Windows/Linux 为 Ctrl+Alt+U）快捷开关子 Agent 面板。
func (p *Plugin) HandleGlobalShortcut(c *ui.Context, activeSessionID string) bool {
	if !p.enabled.Load() || c == nil {
		return false
	}
	if c.Shortcut(ui.Cmd|ui.Alt, ui.KeyU) {
		if strings.TrimSpace(activeSessionID) == "" && (p.app == nil || p.app.FindPanelTabByKind(domain.PanelKind) == nil) {
			return false
		}
		p.TogglePanel(c)
		return true
	}
	return false
}

// PanelTabMeta 在当前会话存在等待审批的子智能体时点亮面板标签等待圆点。
func (p *Plugin) PanelTabMeta(_ int, kind string, m locales.Messages) (stateplugins.PanelTabMeta, bool) {
	if !p.enabled.Load() || kind != domain.PanelKind {
		return stateplugins.PanelTabMeta{}, false
	}
	msg := bundleFor(nil, m)
	parentID := ""
	if p.app != nil {
		parentID = p.app.ActiveSessionID()
	}
	waiting := p.waitingApprovalSummary(parentID, msg)
	return stateplugins.PanelTabMeta{
		Title:  msg.PanelTitle,
		Unread: waiting != "",
	}, true
}

// pendingApprovalDetail 返回目标子会话是否存在待审批项及其可读说明。
func (p *Plugin) pendingApprovalDetail(sessionID string) (bool, string) {
	sid := strings.TrimSpace(sessionID)
	if p.app == nil || sid == "" {
		return false, ""
	}
	for _, pa := range p.app.Overlays.Approvals {
		if pa != nil && pa.Req.SessionID == sid {
			detail := strings.TrimSpace(pa.Req.Title)
			if detail == "" {
				detail = strings.TrimSpace(pa.Req.ToolName)
			}
			return true, detail
		}
	}
	if p.hasPendingApproval(sid) {
		return true, ""
	}
	return false, ""
}

// waitingApprovalSummary 汇总指定父会话下正在等待审批的子智能体悬停说明。
func (p *Plugin) waitingApprovalSummary(parentID string, msg msgBundle) string {
	reg := p.Registry()
	if reg == nil || strings.TrimSpace(parentID) == "" {
		return ""
	}
	var items []string
	for _, t := range reg.Store().ListTasks(parentID) {
		if !t.State.IsActive() {
			continue
		}
		if waiting, detail := p.pendingApprovalDetail(t.SessionID); waiting {
			label := "@" + t.Agent
			if detail != "" {
				label += " (" + detail + ")"
			}
			items = append(items, label)
		}
	}
	if len(items) == 0 {
		return ""
	}
	return msg.StatusWaitingApproval + ": " + strings.Join(items, ", ")
}

// taskMetrics 聚合单个子任务的耗时、工具调用数、重连态与未完成回报标记。
func (p *Plugin) taskMetrics(t domain.TaskRecord, now time.Time) domain.TaskMetrics {
	toolCalls := 0
	reconnecting := false
	reconnectNote := ""
	if p.app != nil && t.SessionID != "" {
		if v := p.app.Views[t.SessionID]; v != nil {
			for _, msg := range v.Messages {
				if msg == nil {
					continue
				}
				toolCalls += len(msg.ToolCalls)
				if msg.Retry != nil {
					reconnecting = true
					if msg.Retry.Attempt > 0 {
						reconnectNote = fmt.Sprintf("重试 #%d", msg.Retry.Attempt)
					}
				}
			}
		}
	}
	if now.IsZero() {
		now = time.Now()
	}
	return domain.ComputeTaskMetrics(t, now, toolCalls, reconnecting, reconnectNote)
}
