// Package review 实现 plume.review 代码审阅内置插件的 L3 原生 MyGo UI 贡献、偏好持久化与宿主联动。
// 本包严禁反向导入 plume/internal/app/shell，亦严禁直引 internal/plugin/host 或 pkg/pluginsdk。
//
// plugin.go 定义插件主结构体、清单声明、Activate/Deactivate 生命周期、偏好读写、AgentContributor 与 SessionEventSubscriber。
package review

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/core/agent"
	"plume/internal/core/commands"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	reviewdomain "plume/internal/plugin/builtin/collab/review"
	"plume/internal/ui/tokens/icons"
)

const reviewPluginPriority = 40

var (
	_ stateplugins.BuiltinPlugin          = (*Plugin)(nil)
	_ stateplugins.Prioritized            = (*Plugin)(nil)
	_ stateplugins.AgentContributor       = (*Plugin)(nil)
	_ stateplugins.CommandContributor     = (*Plugin)(nil)
	_ stateplugins.SlashCommandExecutor   = (*Plugin)(nil)
	_ stateplugins.ChatCardContributor    = (*Plugin)(nil)
	_ stateplugins.SettingsContributor    = (*Plugin)(nil)
	_ stateplugins.SessionEventSubscriber = (*Plugin)(nil)
)

// Settings 持久化 plume.review 的专属偏好配置。
type Settings struct {
	DefaultEffort reviewdomain.Effort `json:"defaultEffort"`
}

// Host 定义代码审阅插件对主壳层的显式回调依赖。
type Host struct {
	OpenFilePreview               func(c *ui.Context, path string)
	SendMessageToViewWithDelivery func(v *state.SessionView, allowCreate bool, raw string, atts []state.PendingAttachment, qs []state.DraftQuote, deliver commands.Delivery, later bool)
	SubmitComposer                func(raw string, later bool, setText func(string))
}

func (h *Host) orEmpty() *Host {
	if h == nil {
		return &Host{}
	}
	return h
}

// Plugin 是 plume.review 代码审阅内置插件的 L3 原生宿主适配器。
type Plugin struct {
	app                *state.App
	shellHost          *Host
	briefTool          *reviewdomain.BriefTool
	mu                 sync.RWMutex
	host               stateplugins.HostContext
	defaultEffort      reviewdomain.Effort
	lastBriefBySession map[string]reviewdomain.BriefDetails
	enabled            atomic.Bool
}

// New 构造绑定指定应用状态内核的代码审阅内置插件实例。
func New(a *state.App, h *Host) *Plugin {
	p := &Plugin{
		app:                a,
		shellHost:          h.orEmpty(),
		briefTool:          reviewdomain.NewBriefTool(),
		defaultEffort:      reviewdomain.DefaultEffort,
		lastBriefBySession: map[string]reviewdomain.BriefDetails{},
	}
	if a != nil {
		var cfg Settings
		if a.Prefs.LoadPluginSettings(reviewdomain.PluginID, &cfg) == nil && cfg.DefaultEffort != "" {
			p.defaultEffort = reviewdomain.NormalizeEffort(string(cfg.DefaultEffort))
		}
	}
	return p
}

// Manifest 声明 plume.review 的保留 ID、双语展示文案、工作流分类、图标与热停用元数据。
func (p *Plugin) Manifest() stateplugins.BuiltinManifest {
	return stateplugins.BuiltinManifest{
		ID:             reviewdomain.PluginID,
		Version:        "1.0.0",
		Name:           func(m locales.Messages) string { return textForMessages(m).PluginName },
		Desc:           func(m locales.Messages) string { return textForMessages(m).PluginDesc },
		Category:       stateplugins.CategoryWorkflow,
		Icon:           icons.FileSearch,
		DefaultEnabled: true,
		CanDisable:     true,
		SoftDeps:       []string{"plume.subagents"},
		Capabilities:   []string{"agent.tools", "commands.slash", "commands.cmdk", "chat.cards", "settings"},
	}
}

// Priority 返回代码审阅插件的确定性贡献派发优先级。
func (p *Plugin) Priority() int {
	return reviewPluginPriority
}

// Activate 激活代码审阅插件并从插件偏好存储恢复默认审阅力度。
func (p *Plugin) Activate(ctx stateplugins.HostContext) error {
	loaded := reviewdomain.DefaultEffort
	var cfg Settings
	if ctx != nil && ctx.Prefs() != nil {
		if err := ctx.Prefs().Load(&cfg); err == nil && cfg.DefaultEffort != "" {
			loaded = reviewdomain.NormalizeEffort(string(cfg.DefaultEffort))
		}
	} else if p.app != nil {
		if err := p.app.Prefs.LoadPluginSettings(reviewdomain.PluginID, &cfg); err == nil && cfg.DefaultEffort != "" {
			loaded = reviewdomain.NormalizeEffort(string(cfg.DefaultEffort))
		}
	}

	p.mu.Lock()
	p.host = ctx
	p.defaultEffort = loaded
	p.mu.Unlock()
	p.enabled.Store(true)
	return nil
}

// Deactivate 热停用代码审阅插件：清空宿主上下文与临时简报缓存并触发重绘退场。
func (p *Plugin) Deactivate(_ context.Context) error {
	p.enabled.Store(false)

	p.mu.Lock()
	host := p.host
	p.host = nil
	clear(p.lastBriefBySession)
	p.mu.Unlock()

	if host != nil {
		host.RequestRepaint()
	}
	return nil
}

// DefaultEffort 返回当前生效的默认审阅力度（low / medium / high）。
func (p *Plugin) DefaultEffort() reviewdomain.Effort {
	p.mu.RLock()
	eff := p.defaultEffort
	p.mu.RUnlock()
	return reviewdomain.NormalizeEffort(string(eff))
}

// SetDefaultEffort 更新并持久化默认审阅力度偏好。
func (p *Plugin) SetDefaultEffort(eff reviewdomain.Effort) error {
	norm, ok := reviewdomain.ParseEffort(string(eff))
	if !ok {
		return fmt.Errorf("%w: %q", reviewdomain.ErrInvalidEffort, eff)
	}

	p.mu.Lock()
	p.defaultEffort = norm
	host := p.host
	p.mu.Unlock()

	cfg := Settings{DefaultEffort: norm}
	var saveErr error
	if host != nil && host.Prefs() != nil {
		saveErr = host.Prefs().Save(cfg)
	} else if p.app != nil {
		// 热停用期间 host 已解绑，仍须落盘插件偏好，避免重新启用后读回旧默认审阅力度。
		if saveErr = p.app.Prefs.SavePluginSettings(reviewdomain.PluginID, cfg); saveErr == nil {
			p.app.SavePreferences()
		}
	}

	if host != nil {
		host.RequestRepaint()
	} else if p.app != nil && p.app.RT.HasDispatch() {
		p.app.RT.Dispatch(func() {})
	}
	return saveErr
}

// --- AgentContributor ---

// AgentTools 贡献原生工具 review_brief（顶层会话专用）。
func (p *Plugin) AgentTools() []agent.Tool {
	return []agent.Tool{p.briefTool}
}

// AgentHooks 返回插件挂载的循环钩子（代码审阅由 /review 按需编排，不注入常驻系统提示词段）。
func (p *Plugin) AgentHooks() []agent.Hook {
	return nil
}

// AllowToolForSession 按会话资格过滤 review_brief：仅启用态且目标为顶层会话时放行，绝不干扰其他插件工具。
func (p *Plugin) AllowToolForSession(sessionID string, toolName string) bool {
	if toolName != reviewdomain.BriefToolName {
		return true
	}
	if !p.enabled.Load() {
		return false
	}
	return p.isTopLevelSession(sessionID)
}

// --- SessionEventSubscriber ---

// OnSessionEvent 响应会话删除或归档事件，清理对应会话的临时审阅简报缓存。
func (p *Plugin) OnSessionEvent(ev stateplugins.SessionEvent) {
	if !p.enabled.Load() || ev.SessionID == "" {
		return
	}
	switch ev.Kind {
	case stateplugins.EventSessionDeleted:
		p.forgetSessionBrief(ev.SessionID)
	case stateplugins.EventSessionArchived:
		if ev.Archived {
			p.forgetSessionBrief(ev.SessionID)
		}
	}
}

// LastBrief 返回指定会话最近一次渲染记录的审阅简报摘要（供状态查询与测试验证）。
func (p *Plugin) LastBrief(sessionID string) (reviewdomain.BriefDetails, bool) {
	p.mu.RLock()
	det, ok := p.lastBriefBySession[strings.TrimSpace(sessionID)]
	p.mu.RUnlock()
	return det, ok
}

func (p *Plugin) recordSessionBrief(sessionID string, det reviewdomain.BriefDetails) {
	sid := strings.TrimSpace(sessionID)
	if sid == "" || strings.TrimSpace(det.Path) == "" {
		return
	}
	p.mu.Lock()
	if p.lastBriefBySession == nil {
		p.lastBriefBySession = map[string]reviewdomain.BriefDetails{}
	}
	p.lastBriefBySession[sid] = det
	p.mu.Unlock()
}

func (p *Plugin) forgetSessionBrief(sessionID string) {
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return
	}
	p.mu.Lock()
	delete(p.lastBriefBySession, sid)
	p.mu.Unlock()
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
	if p.app.RT != nil && p.app.RT.Store != nil {
		if found, err := p.app.RT.Store.Get(context.Background(), sid); err == nil {
			s, ok = found, true
		}
	} else if !p.app.RT.HasDispatch() {
		s, ok = p.app.FindSession(sid)
	}
	if !ok {
		return true
	}
	if s.IsChild() || strings.TrimSpace(s.ParentSessionID) != "" {
		return false
	}
	if s.Kind == session.SessionKindChild || s.Kind == session.SessionKindStandalone {
		return false
	}
	return true
}

func (p *Plugin) notifyToast(text string, isError bool) {
	if strings.TrimSpace(text) == "" {
		return
	}
	p.mu.RLock()
	host := p.host
	p.mu.RUnlock()
	if host != nil {
		host.NotifyToast(text, isError)
		return
	}
	if p.app != nil {
		kind := ""
		if isError {
			kind = "error"
		}
		p.app.PushToast(ui.Toast{Title: text, Type: kind})
	}
}
