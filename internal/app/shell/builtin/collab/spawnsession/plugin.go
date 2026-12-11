// plugin.go 定义 plume.spawn-session 的 L3 原生插件主结构体、Manifest、生命周期 Activate/Deactivate、
// AgentContributor 与 SessionEventSubscriber（在 turn.finished 触发 400 字自动汇报与延迟归档）。
package spawnsession

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/modelpicker"
	"plume/internal/core/agent"
	"plume/internal/core/llm"
	corescripts "plume/internal/core/workspace/project/scripts"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/collab/spawnsession"
	"plume/internal/ui/tokens/icons"
)

const spawnPluginPriority = 30

var (
	_ stateplugins.BuiltinPlugin                 = (*Plugin)(nil)
	_ stateplugins.Prioritized                   = (*Plugin)(nil)
	_ stateplugins.AgentContributor              = (*Plugin)(nil)
	_ stateplugins.ChatCardContributor           = (*Plugin)(nil)
	_ stateplugins.RequestCardContributor        = (*Plugin)(nil)
	_ stateplugins.RequestCardCleanupContributor = (*Plugin)(nil)
	_ stateplugins.ComposerAboveContributor      = (*Plugin)(nil)
	_ stateplugins.EnvironmentSectionContributor = (*Plugin)(nil)
	_ stateplugins.GeneralSettingsContributor    = (*Plugin)(nil)
	_ stateplugins.CommandContributor            = (*Plugin)(nil)
	_ stateplugins.SessionEventSubscriber        = (*Plugin)(nil)
)

type pluginPrefs struct {
	Offers    *bool    `json:"offers,omitempty"`
	Dismissed []string `json:"dismissed,omitempty"`
}

type cardDraftState struct {
	initialized    bool
	useWorktree    bool
	modelID        string
	thinkingEffort string
	effortPicker   bool
	effortAnchor   ui.Element
	mp             modelpicker.State
	starting       bool
	errText        string
	rev            *ui.Signal[uint64]
}

func (d *cardDraftState) ensureRev() *ui.Signal[uint64] {
	if d.rev == nil {
		d.rev = ui.NewSignal[uint64](0)
	}
	return d.rev
}

func (d *cardDraftState) bump() {
	if d != nil && d.rev != nil {
		d.rev.Update(func(v uint64) uint64 { return v + 1 })
	}
}

// Host 定义派生会话插件对主壳层的显式回调依赖。
type Host struct {
	ModelForSession    func(sessionID string) (state.ComposerModel, bool)
	OpenSession        func(sessionID string)
	RunWorktreeInit    func(ctx context.Context, req corescripts.WorktreeInitRequest) (corescripts.WorktreeInitOutcome, error)
	SetSessionArchived func(sessionID string, archived bool)
	StartTurn          func(v *state.SessionView, text string, images []llm.Content, isContinue bool, model state.ComposerModel, fileRefs ...llm.FileAttachment)
}

func (h *Host) orEmpty() *Host {
	if h == nil {
		return &Host{}
	}
	return h
}

// Plugin 是 plume.spawn-session 内置插件的 L3 原生宿主适配器。
type Plugin struct {
	app       *state.App
	shellHost *Host
	svc       *domain.Service
	tools     []agent.Tool
	hooks     []agent.Hook

	mu            sync.RWMutex
	host          stateplugins.HostContext
	uiMounts      kit.UIMountHub
	clock         func() time.Time
	enabled       atomic.Bool
	offersEnabled atomic.Bool
	prefsSeq      atomic.Uint64

	cardOpts         map[string]*cardDraftState
	offerOpts        map[string]*cardDraftState
	collapsedOfferID string
}

// New 构造绑定指定共享应用内核的 plume.spawn-session 插件实例。
func New(a *state.App, h *Host) *Plugin {
	p := &Plugin{
		app:       a,
		shellHost: h.orEmpty(),
		clock:     time.Now,
		cardOpts:  map[string]*cardDraftState{},
		offerOpts: map[string]*cardDraftState{},
	}
	p.offersEnabled.Store(true)
	p.svc = domain.NewService(&hostAdapter{p: p}, nil, func(_ []string) {
		p.persistPrefs()
	})
	p.tools = domain.NewTools(p.svc)
	p.hooks = []agent.Hook{domain.NewPromptHook(p.svc)}
	return p
}

// Service 返回底层 L1 纯领域服务（供测试与内部联动调用）。
func (p *Plugin) Service() *domain.Service {
	return p.svc
}

// SetClock 注入确定性时钟（用于 7 天过期与耗时格式化测试）。
func (p *Plugin) SetClock(fn func() time.Time) {
	p.mu.Lock()
	if fn == nil {
		p.clock = time.Now
	} else {
		p.clock = fn
	}
	p.mu.Unlock()
}

// Manifest 声明 plume.spawn-session 的保留 ID、协作分类、双语文案与热停用能力。
func (p *Plugin) Manifest() stateplugins.BuiltinManifest {
	return stateplugins.BuiltinManifest{
		ID:             domain.PluginID,
		Version:        "1.0.0",
		Name:           func(m locales.Messages) string { return stringsForMessages(m).pluginName },
		Desc:           func(m locales.Messages) string { return stringsForMessages(m).pluginDesc },
		Category:       stateplugins.CategoryCollaboration,
		Icon:           icons.GitFork,
		DefaultEnabled: true,
		CanDisable:     true,
		Capabilities: []string{
			"agent.tools", "agent.hooks", "chat.cards", "request_card",
			"composer.above", "environment.sections", "settings.general", "commands",
		},
	}
}

// Priority 返回本插件的确定性贡献派发顺序。
func (p *Plugin) Priority() int { return spawnPluginPriority }

// Activate 激活插件：恢复持久化 offers 与 dismissed 配置，确保协作运行时就绪并注册原生工具与提示词钩子。
func (p *Plugin) Activate(ctx stateplugins.HostContext) error {
	p.mu.Lock()
	p.host = ctx
	p.mu.Unlock()

	offers := true
	var dismissed []string
	if ctx != nil && ctx.Prefs() != nil {
		var saved pluginPrefs
		if err := ctx.Prefs().Load(&saved); err == nil {
			if saved.Offers != nil {
				offers = *saved.Offers
			}
			dismissed = saved.Dismissed
		}
	}
	p.offersEnabled.Store(offers)
	p.svc.Dismissed().Load(dismissed)

	if ctx != nil {
		for _, tl := range p.tools {
			ctx.RegisterAgentTool(tl)
		}
		for _, hk := range p.hooks {
			ctx.RegisterAgentHook(hk)
		}
	}
	p.enabled.Store(true)
	return nil
}

// Deactivate 热停用插件：立即隐藏全部卡片/条/环境分区，取消所有挂起的 Offer 并请求重绘。
func (p *Plugin) Deactivate(_ context.Context) error {
	p.enabled.Store(false)
	p.mu.Lock()
	host := p.host
	p.host = nil
	p.mu.Unlock()

	if p.app != nil {
		for _, s := range p.app.Sessions {
			p.svc.CancelOffersForSession(s.ID)
		}
		if p.app.CurrentID != "" {
			p.svc.CancelOffersForSession(p.app.CurrentID)
		}
	}
	clear(p.cardOpts)
	clear(p.offerOpts)
	p.collapsedOfferID = ""

	p.notifyUIMounts()
	if host != nil {
		host.RequestRepaint()
	}
	return nil
}

// OffersEnabled 返回当前「另开会话前先问我」开关状态。
func (p *Plugin) OffersEnabled() bool {
	return p.offersEnabled.Load()
}

// SetOffersEnabled 更新「另开会话前先问我」设置并持久化到插件偏好。
func (p *Plugin) SetOffersEnabled(on bool) {
	p.offersEnabled.Store(on)
	p.persistPrefs()
	p.requestRepaint()
}

func (p *Plugin) persistPrefs() {
	seq := p.prefsSeq.Add(1)
	// dismiss_task / SetOffersEnabled 可能从后台协程并发触发：切回串行 UI 主线程时读取最新快照并按单调序号去旧，杜绝旧快照反覆写新集合。
	p.dispatchUI(func() {
		if p.prefsSeq.Load() != seq {
			return
		}
		p.mu.RLock()
		host := p.host
		p.mu.RUnlock()
		if host == nil || host.Prefs() == nil {
			return
		}
		val := p.offersEnabled.Load()
		dismissed := p.svc.Dismissed().Snapshot()
		_ = host.Prefs().Save(pluginPrefs{Offers: &val, Dismissed: dismissed})
	})
}

// --- AgentContributor ---

// AgentTools 返回 4 个顶层会话原生工具（停用时返回 nil）。
func (p *Plugin) AgentTools() []agent.Tool {
	if !p.enabled.Load() {
		return nil
	}
	return p.tools
}

// AgentHooks 返回派生会话 childSection 系统提示词钩子（停用时返回 nil）。
func (p *Plugin) AgentHooks() []agent.Hook {
	if !p.enabled.Load() {
		return nil
	}
	return p.hooks
}

// AllowToolForSession 仅放行顶层会话调用本插件的 4 个工具；对非本插件工具一律返回 true。
func (p *Plugin) AllowToolForSession(sessionID, toolName string) bool {
	if !isOwnToolName(toolName) {
		return true
	}
	if !p.enabled.Load() {
		return false
	}
	sid := strings.TrimSpace(sessionID)
	if p.app == nil || sid == "" {
		return true
	}
	if p.app.RT != nil && p.app.RT.Data != nil && p.app.RT.Data.Store != nil {
		if sum, err := p.app.RT.Data.Store.Get(context.Background(), sid); err == nil {
			return !sum.IsChild() && !sum.IsSubsession()
		}
		return true
	}
	if !p.app.RT.HasDispatch() {
		if sum, ok := p.app.FindSession(sid); ok {
			return !sum.IsChild() && !sum.IsSubsession()
		}
	}
	return true
}

func isOwnToolName(name string) bool {
	switch name {
	case domain.ToolSpawnSession, domain.ToolHandOffToSession, domain.ToolDismissTask, domain.ToolArchiveSession:
		return true
	default:
		return false
	}
}

// --- SessionEventSubscriber ---

// OnSessionEvent 响应轮次开始/结束与会话删除/归档事件：
// 在 turn.finished 触发 400 字自动汇报回交来源会话/侧边聊天，以及触发 archive_session 延迟归档。
func (p *Plugin) OnSessionEvent(ev stateplugins.SessionEvent) {
	if !p.enabled.Load() || strings.TrimSpace(ev.SessionID) == "" {
		return
	}
	switch ev.Kind {
	case stateplugins.EventTurnStarted:
		p.svc.OnTurnStarted(ev.SessionID)
	case stateplugins.EventTurnFinished:
		ctx := p.lifeContext()
		_, _, _ = p.svc.OnTurnFinished(ctx, ev.SessionID, ev.Outcome)
		p.requestRepaint()
	case stateplugins.EventSessionDeleted:
		p.svc.ForgetSession(ev.SessionID)
		p.clearSessionCardDrafts(ev.SessionID)
	case stateplugins.EventSessionArchived:
		if ev.Archived {
			p.svc.ForgetSession(ev.SessionID)
		}
	}
}

func (p *Plugin) lifeContext() context.Context {
	p.mu.RLock()
	host := p.host
	p.mu.RUnlock()
	if host != nil && host.Context() != nil {
		return host.Context()
	}
	if p.app != nil && p.app.RT.LifeCtx != nil {
		return p.app.RT.LifeCtx
	}
	return context.Background()
}

func (p *Plugin) openSession(sessionID string) {
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return
	}
	p.mu.RLock()
	host := p.host
	p.mu.RUnlock()
	if host != nil {
		host.OpenSession(sid, stateplugins.OpenSessionOptions{Focus: true, MarkRead: true})
		return
	}
	if p.app != nil && p.shellHost.OpenSession != nil {
		p.shellHost.OpenSession(sid)
	}
}

func (p *Plugin) notifyToast(text string, isError bool) {
	p.mu.RLock()
	host := p.host
	p.mu.RUnlock()
	if host != nil {
		host.NotifyToast(text, isError)
	}
}

func (p *Plugin) requestRepaint() {
	p.notifyUIMounts()
	p.mu.RLock()
	host := p.host
	p.mu.RUnlock()
	if host != nil {
		host.RequestRepaint()
		return
	}
	if p.app != nil && p.app.RT.HasDispatch() {
		p.app.RT.Dispatch(func() {})
	}
}

func (p *Plugin) clearSessionCardDrafts(sessionID string) {
	prefix := sessionID + ":"
	for k := range p.cardOpts {
		if strings.HasPrefix(k, prefix) {
			delete(p.cardOpts, k)
		}
	}
}
