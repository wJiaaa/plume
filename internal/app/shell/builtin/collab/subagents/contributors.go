// contributors.go 实现 plume.subagents 的 MentionContributor（@<agent>）、EnvironmentSectionContributor（order 20）、
// CommandContributor（⌥⌘U + Cmd+K）与 SettingsContributor（角色启停、模型/思考档位配置与 Markdown 定义摘要）。
package subagents

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/environment"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/core/commands"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/collab/subagents"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

var thinkingCycleOrder = []string{"", "off", "low", "medium", "high"}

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
	roleMap := p.roleMapFor(req.CWD)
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
							buildRoleAvatarDot(c, pal, roleMap[t.Agent], t.Agent, 16)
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

// --- SettingsContributor ---

// BuildSettingsBody 在「设置 › 插件 › 子 Agent」渲染全部角色启停、模型/思考档位配置及用户/项目 Markdown 摘要。
func (p *Plugin) BuildSettingsBody(c *ui.Context, pal theme.Palette, m locales.Messages) {
	if c == nil {
		return
	}
	msg := bundleFor(c, m)
	cwd := ""
	if p.app != nil {
		cwd = p.app.CurrentSessionCWD()
	}
	reg := p.Registry()
	roles, summary := reg.RolesFor(cwd)
	st := reg.Store()

	ui.Column(c.Key("subagents-settings")).FillWidth().Gap(theme.Space10).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
			ui.Text(c, msg.SettingsHeader).FontSize(theme.FontSmall).FontWeight(theme.WeightSemibold).
				TextColor(pal.Ink).Grow(1).MinWidth(0)
			display.Badge(c, pal, display.BadgeSpec{
				Key:  "subagents-settings-count",
				Text: fmt.Sprintf("%d", len(roles)),
				Tone: display.BadgeNeutral,
			})
		})

		ui.Column(c.Key("subagents-settings-roles")).FillWidth().Gap(theme.Space6).Children(func() {
			for _, roleSpec := range roles {
				role := roleSpec
				p.buildSettingsRoleRow(c, pal, msg, st, role)
			}
		})

		// 用户/项目 Markdown 角色定义路径与数量摘要。
		ui.Column(c.Key("subagents-settings-md-summary")).FillWidth().Gap(theme.Space2).
			Padding(theme.Space8, 0, 0, 0).BorderWidth(1, 0, 0, 0).BorderColor(pal.LineSoft).Children(func() {
			ui.Text(c, fmt.Sprintf(msg.SettingsMarkdownHint, summary.UserCount, summary.WorkspaceCount)).
				FontSize(theme.FontLabel).TextColor(pal.InkMuted)
			if summary.WorkspaceDir != "" {
				ui.Text(c, summary.WorkspaceDir).Font("monospace").FontSize(theme.FontMicro).TextColor(pal.InkFaint)
			}
		})
	})
}

func (p *Plugin) buildSettingsRoleRow(
	c *ui.Context,
	pal theme.Palette,
	msg msgBundle,
	st *domain.Store,
	role domain.RoleSpec,
) {
	disabled := st.IsDisabled(role.Name)
	ch, _ := st.Choice(role.Name)
	curModel := ch.Model
	if curModel == "" {
		curModel = role.Model
	}
	curThinking := ch.Thinking
	if curThinking == "" {
		curThinking = role.Thinking
	}

	ui.Column(c.Key("subagents-role-card-"+role.Name)).FillWidth().
		Padding(theme.Space8, theme.Space10).Gap(theme.Space6).
		Radius(pal.RBtn).Background(pal.Card).Border(1, pal.LineSoft).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
			buildRoleAvatarDot(c, pal, role, role.Name, 20)
			ui.Column(c).Grow(1).MinWidth(0).Gap(theme.Space2).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
					ui.Text(c, "@"+role.Name).FontSize(theme.FontSmall).FontWeight(theme.WeightMedium).
						TextColor(pal.Ink).SingleLine()
					display.Badge(c, pal, display.BadgeSpec{
						Text:     msg.sourceLabel(role.Source),
						Tone:     display.BadgeNeutral,
						FontSize: theme.FontMicro,
					})
				})
				ui.Text(c, msg.roleDesc(role)).FontSize(theme.FontLabel).TextColor(pal.InkMuted).SingleLine()
			})
			form.Switch(c, pal, "subagents-role-sw-"+role.Name, "@"+role.Name, !disabled, pal.Reduced, func(on bool) {
				_ = st.SetDisabled(role.Name, !on)
				c.Invalidate()
			})
		})

		// 模型覆盖与思考档位行内切换按钮。
		ui.Row(c.Key("subagents-role-cfg-" + role.Name)).FillWidth().AlignItems(ui.Center).Gap(theme.Space8).Wrap().Children(func() {
			modelText := msg.SettingsInheritModel
			if curModel != "" {
				modelText = curModel
			}
			action.Button(c, pal, action.ButtonSpec{
				Key:      "subagents-role-model-" + role.Name,
				Label:    msg.SettingsModelLabel + ": " + modelText,
				Tone:     action.ToneOutline,
				Size:     action.SizeXS,
				Disabled: disabled,
				OnClick: func() {
					next := p.nextModelID(ch.Model)
					_ = st.SetChoice(domain.AgentChoice{Agent: role.Name, Model: next, Thinking: ch.Thinking})
					c.Invalidate()
				},
			})
			action.Button(c, pal, action.ButtonSpec{
				Key:      "subagents-role-think-" + role.Name,
				Label:    msg.SettingsThinkingLabel + ": " + msg.thinkingLabel(curThinking),
				Tone:     action.ToneOutline,
				Size:     action.SizeXS,
				Disabled: disabled,
				OnClick: func() {
					next := nextThinkingEffort(ch.Thinking)
					_ = st.SetChoice(domain.AgentChoice{Agent: role.Name, Model: ch.Model, Thinking: next})
					c.Invalidate()
				},
			})
		})
	})
}

func (p *Plugin) nextModelID(cur string) string {
	if p.app == nil || len(p.app.Models) == 0 {
		return ""
	}
	if cur == "" {
		return p.app.Models[0].Id
	}
	for i, m := range p.app.Models {
		if m.Id == cur {
			if i+1 < len(p.app.Models) {
				return p.app.Models[i+1].Id
			}
			return ""
		}
	}
	return ""
}

func nextThinkingEffort(cur string) string {
	norm := strings.ToLower(strings.TrimSpace(cur))
	for i, v := range thinkingCycleOrder {
		if v == norm {
			return thinkingCycleOrder[(i+1)%len(thinkingCycleOrder)]
		}
	}
	return thinkingCycleOrder[1]
}
