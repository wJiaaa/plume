// contributors.go 实现 plume.subagents 的 MentionContributor（@<agent>）、EnvironmentSectionContributor（place=output, order=20）
// 与 CommandContributor（⌥⌘U + Cmd+K），以及子任务实时活跃状态、窗格隔离锚点与 0→>0 自动展开状态机。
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
			ID: "subagent-" + role.Name, InsertText: "@" + role.Name + " ",
			Title: "@" + role.Name, Subtitle: desc,
			Category: msg.MentionCategory, Icon: roleIcon(role.Name), Priority: 10 + i,
		})
	}
	return out
}

// EnvironmentSections 在顶层会话环境卡片的 output 区贡献 order=20 的子智能体分区（对齐 Electron SubagentsEnvironmentSection）。
func (p *Plugin) EnvironmentSections(req stateplugins.EnvironmentSectionReq, m locales.Messages) []environment.SectionSnapshot {
	if !p.enabled.Load() || req.IsChild || strings.TrimSpace(req.SessionID) == "" {
		return nil
	}
	tasks := p.Registry().Store().ListTasks(req.SessionID)
	msg := bundleFor(nil, m)
	running, queued := 0, 0
	for _, t := range tasks {
		if t.State == domain.TaskRunning {
			running++
		} else if t.State == domain.TaskQueued {
			queued++
		}
	}
	avatars := p.avatarMapFor(req.CWD)
	sid := req.SessionID
	tasksSnap := orderRosterTasks(tasks)

	return []environment.SectionSnapshot{{
		ID:         environment.SectionID(domain.PanelKind),
		Place:      environment.PlaceOutput,
		Order:      20,
		Label:      msg.EnvSectionTitle,
		ShowCount:  false,
		ItemCount:  len(tasksSnap),
		HasContent: len(tasksSnap) > 0,
		Running:    running > 0 || queued > 0,
		Attention:  msg.envAttention(running, queued),
		Render: func(c *ui.Context, pal theme.Palette) {
			now := c.Now()
			if running > 0 {
				c.After(time.Second)
			}
			ui.Column(c.Key("env-subagents-" + sid)).FillWidth().Gap(theme.Space2).Children(func() {
				for _, item := range tasksSnap {
					t := item
					waiting := p.hasPendingApproval(t.SessionID)
					metrics := p.taskMetrics(t, now)
					desc := strings.TrimSpace(t.Description)
					if desc == "" {
						desc = msg.DefaultTaskTitle
					}

					row := ui.Row(c.Key("env-subagent-wrap-" + t.ID)).FillWidth().Height(theme.HeightMD).
						AlignItems(ui.Center).Gap(theme.Space4)
					row.Children(func() {
						btn := ui.ButtonBase(c.Key("env-subagent-row-"+t.ID)).Grow(1).MinWidth(0).FillHeight().
							Padding(0, theme.Space6).Radius(pal.RSM).AlignItems(ui.Center).
							Cursor(ui.CursorPointer).Label("@" + t.Agent + " " + desc).Tooltip("@" + t.Agent)
						bg := ui.Transparent
						if btn.Hovered() {
							bg = pal.CardHover
						}
						pal.Hover(btn.Background(bg))
						btn.Children(func() {
							ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
								display.AgentAvatar(c, avatarFor(avatars, t.Agent), 16, taskAvatarMood(t.State, waiting))
								ui.Text(c, desc).FontSize(theme.FontLabel).TextColor(pal.Ink).SingleLine().Grow(1).MinWidth(0)
								rightText := msg.statusLabel(t.State)
								rightCol := pal.InkFaint
								if waiting {
									rightText = msg.StatusWaitingApproval
									rightCol = pal.Accent
								} else if t.State == domain.TaskFailed {
									rightCol = pal.Danger
								}
								if t.State == domain.TaskRunning {
									if clock := msg.formatClockElapsed(metrics.Elapsed); clock != "" {
										rightText += " · " + clock
									}
								}
								ui.Text(c, rightText).FontSize(theme.FontMicro).FontFeatures("tnum").
									TextColor(rightCol).SingleLine().Shrink(0)
							})
						})
						btn.OnClick(func() {
							p.OpenPanelForTask(c, sid, t.ID)
						})

						if t.State.IsActive() && !t.IsProviderNative() {
							tid := t.ID
							stopping := p.ui.stoppingTasks[tid]
							stopBtn := ui.ButtonBase(c.Key("env-subagent-stop-"+tid)).Height(theme.HeightXS).Padding(0, theme.Space6).
								Radius(pal.RSM).AlignItems(ui.Center).Shrink(0).
								Label(msg.StopBtn).Tooltip(msg.StopTaskTip).Disabled(stopping)
							fg := pal.InkFaint
							if !stopping {
								stopBtn.Cursor(ui.CursorPointer)
								if stopBtn.Hovered() {
									stopBtn.Background(pal.Danger.Alpha(0.10))
									fg = pal.Danger
								}
								pal.Hover(stopBtn)
								stopBtn.OnClick(func() {
									p.ui.stoppingTasks[tid] = true
									_, _ = p.Registry().StopTask("", tid)
									c.Invalidate()
								})
							}
							stopBtn.Children(func() {
								ui.Text(c, msg.StopBtn).FontSize(theme.FontLabel).TextColor(fg).SingleLine()
							})
						} else {
							delete(p.ui.stoppingTasks, t.ID)
						}
					})
				}
			})
		},
	}}
}

// CmdKEntries 向 Cmd+K 快速命令面板注册开关子 Agent 面板与停止全部运行中子任务动作。
func (p *Plugin) CmdKEntries(sessionID string, m locales.Messages) []stateplugins.PluginCmdKEntry {
	if !p.enabled.Load() || strings.TrimSpace(sessionID) == "" {
		return nil
	}
	msg := bundleFor(nil, m)
	entries := []stateplugins.PluginCmdKEntry{{
		ID: "subagents-toggle-panel", Group: m.CmdKGroupAction(),
		Title: msg.CmdOpenPanel, Subtitle: panelShortcutHint(),
		Keywords: []string{"subagents", "agents", "panel", "子 Agent", "子智能体", "面板"},
		Icon:     icons.Bot, Run: func(c *ui.Context) { p.TogglePanel(c) },
	}}
	if cnt, _ := p.Registry().PendingSummary(sessionID); cnt > 0 {
		sid := sessionID
		entries = append(entries, stateplugins.PluginCmdKEntry{
			ID: "subagents-stop-all", Group: m.CmdKGroupAction(),
			Title: msg.CmdStopAll, Subtitle: fmt.Sprintf("%d", cnt),
			Keywords: []string{"subagents", "stop", "cancel", "停止", "子 Agent"},
			Icon:     icons.CircleStop, Run: func(_ *ui.Context) { p.Registry().OnParentStopped(sid) },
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
	return stateplugins.PanelTabMeta{Title: msg.PanelTitle, Unread: waiting != ""}, true
}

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

// liveTaskActivity 提取子会话当前正在执行的工具摘要、待审批或重连提示（供 AgentsBar 与 Header 实时展示）。
func (p *Plugin) liveTaskActivity(t domain.TaskRecord, msg msgBundle) string {
	if t.IsProviderNative() {
		return strings.TrimSpace(t.CurrentActivity)
	}
	if p.app == nil || t.SessionID == "" {
		return ""
	}
	if waiting, detail := p.pendingApprovalDetail(t.SessionID); waiting {
		if detail != "" {
			return msg.StatusWaitingApproval + " · " + detail
		}
		return msg.StatusWaitingApproval
	}
	v := p.app.Views[t.SessionID]
	if v == nil {
		return ""
	}
	for i := len(v.Messages) - 1; i >= 0; i-- {
		m := v.Messages[i]
		if m == nil {
			continue
		}
		if m.Retry != nil {
			return msg.ReconnectingLabel
		}
		for j := len(m.ToolCalls) - 1; j >= 0; j-- {
			tc := m.ToolCalls[j]
			if tc != nil && !tc.Done {
				if desc := strings.TrimSpace(tc.EnsureParsedArgs().Description); desc != "" {
					return desc
				}
				if sum := strings.TrimSpace(tc.Summary); sum != "" {
					return sum
				}
				return tc.Name
			}
		}
	}
	return ""
}

// taskMetrics 聚合单个子任务的耗时、工具调用数、重连态与未完成回报标记。
func (p *Plugin) taskMetrics(t domain.TaskRecord, now time.Time) domain.TaskMetrics {
	toolCalls := 0
	reconnecting := false
	reconnectNote := ""
	if t.IsProviderNative() {
		toolCalls = t.ToolCallCount
	} else if p.app != nil && t.SessionID != "" {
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

type panelUIState struct {
	headerMenuOpen  map[string]bool
	barMenuOpen     map[string]bool
	briefExpanded   map[string]bool
	wayBackDrafted  map[string]bool
	stoppingTasks   map[string]bool
	copiedUntil     map[string]time.Time
	observedParent  map[string]bool
	lastActiveCount map[string]int
	lastBarTasks    map[string][]domain.TaskRecord
	headerAnchors   map[string]*ui.Handle
	barAnchors      map[string]*ui.Handle
	emptyScrolls    map[string]*ui.ScrollState
}

func newPanelUIState() *panelUIState {
	return &panelUIState{
		headerMenuOpen: map[string]bool{}, barMenuOpen: map[string]bool{},
		briefExpanded: map[string]bool{}, wayBackDrafted: map[string]bool{}, stoppingTasks: map[string]bool{},
		copiedUntil: map[string]time.Time{}, observedParent: map[string]bool{},
		lastActiveCount: map[string]int{}, lastBarTasks: map[string][]domain.TaskRecord{},
		headerAnchors: map[string]*ui.Handle{}, barAnchors: map[string]*ui.Handle{},
		emptyScrolls: map[string]*ui.ScrollState{},
	}
}

func anchorHandleFor(m map[string]*ui.Handle, key string) *ui.Handle {
	h := m[key]
	if h == nil {
		h = &ui.Handle{}
		m[key] = h
	}
	return h
}

func (s *panelUIState) emptyScrollFor(key string) *ui.ScrollState {
	st := s.emptyScrolls[key]
	if st == nil {
		st = &ui.ScrollState{}
		s.emptyScrolls[key] = st
	}
	return st
}

// maybeAutoOpenPanel 严格对齐 Electron ui.tsx observed：仅停留在当前会话期间活跃数由 0 → >0 才自动展开一次，
// 首次切入已有活跃子任务的会话绝不抢弹；活跃数归零后允许未来新批次再次自动展开。
func (p *Plugin) maybeAutoOpenPanel(c *ui.Context, parentID string, active []domain.TaskRecord) {
	if p == nil || p.ui == nil || parentID == "" {
		return
	}
	cur := len(active)
	if !p.ui.observedParent[parentID] {
		p.ui.observedParent[parentID] = true
		p.ui.lastActiveCount[parentID] = cur
		return
	}
	prev := p.ui.lastActiveCount[parentID]
	p.ui.lastActiveCount[parentID] = cur
	if cur == 0 {
		delete(p.manualClosed, parentID)
		return
	}
	if prev == 0 && cur > 0 && !p.manualClosed[parentID] && p.app != nil && p.app.ActiveSessionID() == parentID {
		p.OpenPanelForTask(c, parentID, active[0].ID)
	}
}
