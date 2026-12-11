// Package nativeui 实现 plume.native-ui 内置插件的 L3 原生宿主适配与热启停生命周期。
// 启用时提供 ui_help 工具、:followup 提示词规则、诊断回传钩子与 ```ui 原生界面渲染能力；
// 热停用时立即触发重绘，使 ```ui 退回源码块、:followup[...] 原样显示。
package nativeui

import (
	"context"
	"strings"
	"sync/atomic"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/core/agent"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/ops/nativeui"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const nativeUIPluginPriority = 45

var (
	_ stateplugins.BuiltinPlugin          = (*Plugin)(nil)
	_ stateplugins.Prioritized            = (*Plugin)(nil)
	_ stateplugins.AgentContributor       = (*Plugin)(nil)
	_ stateplugins.SessionEventSubscriber = (*Plugin)(nil)
	_ stateplugins.SettingsContributor    = (*Plugin)(nil)
)

type nativeUIHostRef struct {
	host stateplugins.HostContext
}

// Plugin 是 plume.native-ui 内置插件的桌面宿主适配器。
type Plugin struct {
	app      *state.App
	helpTool *domain.HelpTool
	diags    *domain.DiagnosticStore
	hook     agent.Hook
	host     atomic.Pointer[nativeUIHostRef]
	enabled  atomic.Bool
}

// New 构造绑定指定应用状态内核的 plume.native-ui 内置插件实例。
func New(a *state.App) *Plugin {
	diags := domain.NewDiagnosticStore()
	return &Plugin{
		app:      a,
		helpTool: domain.NewHelpTool(),
		diags:    diags,
		hook:     domain.NewHook(diags),
	}
}

// Manifest 声明 plume.native-ui 的插件元数据，支持运行期热停用。
func (p *Plugin) Manifest() stateplugins.BuiltinManifest {
	return stateplugins.BuiltinManifest{
		ID:             domain.PluginID,
		Version:        "1.0.0",
		Name:           func(m locales.Messages) string { return m.RichUiPluginName() },
		Desc:           func(m locales.Messages) string { return m.RichUiPluginDesc() },
		Category:       stateplugins.CategoryExtension,
		Icon:           icons.Sparkles,
		DefaultEnabled: true,
		CanDisable:     true,
		Capabilities:   []string{"agent.tools", "agent.hooks", "markdown.nativeui", "composer.followup"},
	}
}

// Priority 返回确定性派发优先级。
func (p *Plugin) Priority() int { return nativeUIPluginPriority }

// Activate 激活插件并通知界面重绘。
func (p *Plugin) Activate(ctx stateplugins.HostContext) error {
	p.host.Store(&nativeUIHostRef{host: ctx})
	p.enabled.Store(true)
	if ctx != nil {
		ctx.RequestRepaint()
	}
	return nil
}

// Deactivate 热停用插件：清空诊断并立即重绘，使 ```ui 退源码、:followup 原样显示。
func (p *Plugin) Deactivate(_ context.Context) error {
	p.enabled.Store(false)
	p.diags.ClearAll()
	if old := p.host.Swap(nil); old != nil && old.host != nil {
		old.host.RequestRepaint()
	}
	return nil
}

// Diagnostics 返回插件诊断存储（供集成测试断言）。
func (p *Plugin) Diagnostics() *domain.DiagnosticStore { return p.diags }

// RecordDiagnostic 在插件启用期间记录一条原生界面块诊断（供壳层经显式 Host 回调接入）。
func (p *Plugin) RecordDiagnostic(sessionID, blockKey, message string) {
	if p != nil && p.enabled.Load() && p.diags != nil {
		p.diags.Record(sessionID, blockKey, message)
	}
}

// AgentTools 贡献顶层只读工具 ui_help。
func (p *Plugin) AgentTools() []agent.Tool {
	return []agent.Tool{p.helpTool}
}

// AgentHooks 贡献静态提示词规则与下轮坏块诊断注入钩子。
func (p *Plugin) AgentHooks() []agent.Hook {
	return []agent.Hook{p.hook}
}

// AllowToolForSession 仅在插件启用且为顶层会话时暴露 ui_help。
func (p *Plugin) AllowToolForSession(sessionID string, toolName string) bool {
	if toolName != domain.HelpToolName {
		return true
	}
	if !p.enabled.Load() {
		return false
	}
	return p.isTopLevelSession(sessionID)
}

// OnSessionEvent 响应会话删除事件，清理对应会话的诊断与持久化原生界面块状态。
func (p *Plugin) OnSessionEvent(ev stateplugins.SessionEvent) {
	if ev.SessionID == "" {
		return
	}
	if ev.Kind == stateplugins.EventSessionDeleted {
		p.diags.Clear(ev.SessionID)
		if p.app != nil && p.app.RT != nil && p.app.RT.Data != nil && p.app.RT.Data.Store != nil {
			sid := ev.SessionID
			store := p.app.RT.Data.Store
			p.app.RT.Spawn(func() { _ = store.ClearNativeUIStates(context.Background(), sid) })
		}
	}
}

// BuildSettingsBody 在「设置 › 插件 › 原生界面块与下一步建议」展示能力摘要。
func (p *Plugin) BuildSettingsBody(m locales.Messages) {
	c := ui.Current()
	r := theme.Reader()
	msgOf := func() locales.Messages {
		if c != nil {
			return locales.In(c.Locale())
		}
		return m
	}
	ui.Column().Key("nativeui-settings").Style(s.Width(s.Fill), s.Gap(theme.Space6)).Children(func() {
		ui.Text(func() string {
			return msgOf().RichUiSettingsSummary()
		}).Style(
			s.FontSize(theme.FontSmall), s.LineHeight(1.5),
			s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })),
		)
		ui.Text(func() string {
			return msgOf().RichUiSettingsLimits()
		}).Style(
			s.FontSize(theme.FontCaption), s.LineHeight(1.45),
			s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })),
		)
	})
}

func (p *Plugin) isTopLevelSession(sessionID string) bool {
	sid := strings.TrimSpace(sessionID)
	if sid == "" || p.app == nil {
		return true
	}
	var (
		s  session.Summary
		ok bool
	)
	if p.app.RT != nil && p.app.RT.Data != nil && p.app.RT.Data.Store != nil {
		if got, err := p.app.RT.Data.Store.Get(context.Background(), sid); err == nil {
			s, ok = got, true
		}
	} else if p.app.RT == nil || !p.app.RT.HasDispatch() {
		s, ok = p.app.FindSession(sid)
	}
	if !ok {
		return true
	}
	if s.IsChild() || s.IsSubsession() {
		return false
	}
	return s.SessionKind() == session.SessionKindTop
}
