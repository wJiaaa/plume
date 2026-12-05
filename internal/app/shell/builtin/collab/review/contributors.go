// contributors.go 实现 plume.review 的 CommandContributor、SlashCommandExecutor 与 SettingsContributor 扩展契约。
package review

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/core/agent"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/commands"
	"plume/internal/infra/locales"
	reviewdomain "plume/internal/plugin/builtin/collab/review"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

var effortOrder = []reviewdomain.Effort{
	reviewdomain.EffortLow,
	reviewdomain.EffortMedium,
	reviewdomain.EffortHigh,
}

// --- CommandContributor ---

// SlashCommands 注册 `/review` 斜杠命令条目；插件停用时返回 nil。
func (p *Plugin) SlashCommands(m locales.Messages) []commands.Entry {
	if !p.enabled.Load() {
		return nil
	}
	t := textForMessages(m)
	return []commands.Entry{{
		Name:         "review",
		Description:  t.SlashDesc,
		ArgumentHint: t.SlashArgHint,
		Source:       reviewdomain.PluginID,
	}}
}

// CmdKEntries 向 Cmd+K 命令面板注册「代码审阅 / Code Review」快捷入口。
func (p *Plugin) CmdKEntries(sessionID string, m locales.Messages) []stateplugins.PluginCmdKEntry {
	if !p.enabled.Load() {
		return nil
	}
	t := textForMessages(m)
	group := strings.TrimSpace(m.CmdKGroupAction())
	if group == "" {
		group = t.CmdKGroupFallback
	}
	sid := strings.TrimSpace(sessionID)
	eff := p.DefaultEffort()
	return []stateplugins.PluginCmdKEntry{{
		ID:       "review-start",
		Group:    group,
		Title:    t.CmdKTitle,
		Subtitle: fmt.Sprintf("/review · %s", effortLabel(t, eff)),
		Keywords: []string{"review", "code review", "pr", "diff", "audit", "审阅", "代码审阅", "评审"},
		Icon:     icons.FileSearch,
		Run: func(_ *ui.Context) {
			p.ExecuteSlashCommand(sid, "review", "")
		},
	}}
}

// HandleGlobalShortcut 代码审阅不占用全局快捷键。
func (p *Plugin) HandleGlobalShortcut(_ *ui.Context, _ string) bool {
	return false
}

// --- SlashCommandExecutor ---

// ExecuteSlashCommand 拦截并执行 `/review [目标] [--effort low|medium|high] [--comment]`，
// 动态查询当前会话可用的 delegate 工具生成编排提示词并投递到目标会话。
func (p *Plugin) ExecuteSlashCommand(sessionID, name, args string) bool {
	if !p.enabled.Load() {
		return false
	}
	cmd := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(name), "/"))
	if cmd != "review" {
		return false
	}

	t := textForApp(p.app)
	req, err := reviewdomain.ParseCommand(args, p.DefaultEffort())
	if err != nil {
		p.notifyToast(t.InvalidArgsPrefix+err.Error(), true)
		return true
	}

	targetSID := p.resolveTargetSessionID(sessionID)
	role := p.sessionRoleFor(targetSID)
	metas := p.sessionToolMetas(targetSID)
	scratchDir := p.sessionScratchDir(targetSID)
	plan := reviewdomain.PlanReview(reviewdomain.PromptOptions{
		Request:     req,
		Tools:       metas,
		ScratchDir:  scratchDir,
		SessionRole: role,
	})
	if plan.Blocked {
		notice := plan.Notice
		switch plan.Reason {
		case reviewdomain.BlockReasonNoDelegate:
			notice = t.DelegateRequiredNotice
		case reviewdomain.BlockReasonSubagentSession:
			notice = t.SubagentSessionRejected
		}
		p.notifyToast(notice, true)
		return true
	}

	if !p.deliverReviewPrompt(targetSID, plan.Prompt) {
		p.notifyToast(t.DispatchFailedText, true)
	}
	return true
}

func (p *Plugin) sessionRoleFor(sessionID string) reviewdomain.SessionRole {
	sid := strings.TrimSpace(sessionID)
	if sid == "" || p.app == nil {
		return reviewdomain.SessionRoleMain
	}
	s, ok := p.app.FindSession(sid)
	if !ok {
		return reviewdomain.SessionRoleMain
	}
	if !s.IsChild() && strings.TrimSpace(s.ParentSessionID) == "" {
		return reviewdomain.SessionRoleMain
	}
	if s.Owner == "plume.side-chat" || strings.EqualFold(strings.TrimSpace(s.Kind), "sidechat") {
		return reviewdomain.SessionRoleSideChat
	}
	return reviewdomain.SessionRoleSubagent
}

func (p *Plugin) resolveTargetSessionID(sessionID string) string {
	if sid := strings.TrimSpace(sessionID); sid != "" {
		return sid
	}
	if p.app == nil {
		return ""
	}
	return strings.TrimSpace(p.app.ActiveSessionID())
}

func (p *Plugin) sessionToolMetas(sessionID string) []prompt.ToolMeta {
	if p.app == nil || p.app.Agent == nil || p.app.Agent.Registry() == nil {
		return nil
	}
	var filter agent.SessionToolFilter
	if p.app.AgentRuntime.Plugins != nil {
		filter = p.app.AgentRuntime.Plugins.SessionToolFilter()
	}
	return p.app.Agent.Registry().ToolMetasForSession(sessionID, p.isTopLevelSession(sessionID), filter)
}

func (p *Plugin) sessionScratchDir(sessionID string) string {
	if p.app == nil || p.app.AgentRuntime.ScratchMgr == nil || strings.TrimSpace(sessionID) == "" {
		return ""
	}
	dir, err := p.app.AgentRuntime.ScratchMgr.SessionDir(sessionID)
	if err != nil {
		return ""
	}
	return dir
}

func (p *Plugin) deliverReviewPrompt(sessionID, promptText string) bool {
	if p.app == nil || strings.TrimSpace(promptText) == "" {
		return false
	}
	var view *state.SessionView
	if sessionID != "" && p.app.Views != nil {
		view = p.app.Views[sessionID]
	}
	if view == nil {
		view = p.app.CurrentView()
	}
	if p.app.Bus.SendMessageToViewWithDelivery != nil {
		p.app.Bus.SendMessageToViewWithDelivery(view, true, promptText, nil, nil, commands.DeliveryDefault, false)
		return true
	}
	if p.app.Bus.SubmitComposer != nil {
		p.app.Bus.SubmitComposer(promptText, false, nil)
		return true
	}
	return false
}

// --- SettingsContributor ---

// BuildSettingsBody 在「设置 › 插件 › 代码审阅」渲染默认审阅力度三档切换、当前力度说明与命令提示。
func (p *Plugin) BuildSettingsBody(c *ui.Context, pal theme.Palette, m locales.Messages) {
	if c == nil {
		return
	}
	t := textForUI(c, m)
	cur := p.DefaultEffort()
	selected := effortIndex(cur)
	reduced := pal.Reduced || (p.app != nil && p.app.ReduceMotion(c))

	labels := []string{
		t.EffortLow,
		t.EffortMedium,
		t.EffortHigh,
	}

	ui.Column(c.Key("review-settings")).FillWidth().Gap(theme.Space12).Children(func() {
		// 1. 默认审阅力度切换行（low / medium / high）。
		ui.Row(c.Key("review-settings-effort")).FillWidth().AlignItems(ui.Center).Gap(theme.Space10).Wrap().Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(theme.Space8).Grow(1).MinWidth(0).Children(func() {
				ui.Text(c, t.EffortLabel).FontSize(theme.FontSmall).FontWeight(theme.WeightMedium).TextColor(pal.Ink)
				display.Badge(c, pal, display.BadgeSpec{
					Key:  "review-effort-badge",
					Text: effortLabel(t, cur),
					Tone: display.BadgeNeutral,
				})
			})

			if form.Segmented(c, pal, "review-effort-seg", &selected, labels, true, reduced) {
				if selected >= 0 && selected < len(effortOrder) {
					_ = p.SetDefaultEffort(effortOrder[selected])
				}
			}
		})

		// 2. 当前力度说明 + 命令用法提示。
		ui.Column(c.Key("review-settings-desc")).FillWidth().Gap(theme.Space6).
			Padding(theme.Space8, 0, 0, 0).BorderWidth(1, 0, 0, 0).BorderColor(pal.LineSoft).Children(func() {
			ui.Text(c, effortDesc(t, cur)).FontSize(theme.FontLabel).LineHeight(1.45).TextColor(pal.InkMuted)
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space8).Wrap().Children(func() {
				ui.Text(c, t.UsageLabel).FontSize(theme.FontLabel).FontWeight(theme.WeightMedium).TextColor(pal.InkFaint).SingleLine()
				ui.Box(c).Height(theme.HeightXS).Padding(0, theme.Space6).Radius(pal.RXS).
					Background(pal.Card).Border(1, pal.LineSoft).Center().Shrink(0).Children(func() {
					ui.Text(c, t.UsageHint).Font("monospace").FontSize(theme.FontMicro).TextColor(pal.Ink).SingleLine()
				})
			})
		})
	})
}

func effortIndex(eff reviewdomain.Effort) int {
	switch reviewdomain.NormalizeEffort(string(eff)) {
	case reviewdomain.EffortLow:
		return 0
	case reviewdomain.EffortHigh:
		return 2
	default:
		return 1
	}
}
