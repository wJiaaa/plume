// Package browser 实现 plume.browser（内置浏览器，CanDisable: false）的 L3 原生桌面插件适配器：
// 挂载 a.Bus.OpenURL 分流、5 个 browser_* 工具与内置技能、右侧多标签面板、快捷键、设置页与会话清理。
// plugin.go 定义 Plugin 主结构体、Manifest、生命周期 Activate/Deactivate、OpenURL 挂接与事件订阅。
package browser

import (
	"context"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/core/agent"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/web/browser"
	"plume/internal/ui/tokens/icons"
)

const browserPluginPriority = 40

var (
	_ stateplugins.BuiltinPlugin              = (*Plugin)(nil)
	_ stateplugins.Prioritized                = (*Plugin)(nil)
	_ stateplugins.AgentContributor           = (*Plugin)(nil)
	_ stateplugins.PanelTabContributor        = (*Plugin)(nil)
	_ stateplugins.PanelTabMetaProvider       = (*Plugin)(nil)
	_ stateplugins.CommandContributor         = (*Plugin)(nil)
	_ stateplugins.SettingsContributor        = (*Plugin)(nil)
	_ stateplugins.SettingsOverlayContributor = (*Plugin)(nil)
	_ stateplugins.SessionEventSubscriber     = (*Plugin)(nil)
)

// Plugin 是 plume.browser 内置插件的 L3 原生宿主适配器（不可停用）。
type Plugin struct {
	app      *state.App
	settings *domain.SettingsStore
	driver   *MyGoDriver
	mgr      *domain.Manager
	syncer   *domain.ChromeSyncer
	tools    []agent.Tool
	hooks    []agent.Hook
	batchSC  *domain.BatchShortCircuit

	mu             sync.RWMutex
	host           stateplugins.HostContext
	runCtx         context.Context
	runCancel      context.CancelFunc
	enabled        atomic.Bool
	fallbackOpenFn func(rawURL, sessionID string, forceExternal bool) error
	wiredOpenURLFn func(rawURL, sessionID string, forceExternal bool) error
	openURLWired   bool

	uiMu             sync.Mutex
	addrDrafts       map[string]string // sessionID -> 地址栏输入草稿
	addrFocused      map[string]bool
	pendingNewTab    map[string]bool // sessionID -> ⌘T/+ 新建标签待回车以 newTab=true 打开
	addrHandles      map[string]*ui.Handle
	emptyAddrHandles map[string]*ui.Handle
	popoutState      map[int]bool // tabID -> 上一帧是否独立窗（变化时卸载该会话句柄按新工厂重建）
	viewportMenuOpen bool
	viewportAnchor   ui.Handle
	inspectActive    bool
	inspectCard      *InspectCapture
	inspectSession   string
	settingsUI       browserSettingsUIState
}

// New 构造绑定指定共享应用内核的 plume.browser 插件实例。
func New(a *state.App) *Plugin {
	dataDir := ""
	if a != nil {
		dataDir = a.DataDir
	}
	st := domain.NewSettingsStore(dataDir)
	p := &Plugin{
		app:              a,
		settings:         st,
		addrDrafts:       map[string]string{},
		addrFocused:      map[string]bool{},
		pendingNewTab:    map[string]bool{},
		addrHandles:      map[string]*ui.Handle{},
		emptyAddrHandles: map[string]*ui.Handle{},
		popoutState:      map[int]bool{},
	}
	p.driver = NewMyGoDriver(a, p.openBackgroundTab, p.requestRepaint)
	p.mgr = domain.NewManager(p.driver, st)
	p.mgr.SetOnChange(p.requestRepaint)
	p.mgr.SetRevokeCallbacks(RevokeLocalHTMLByTab, RevokeLocalHTMLBySession, RevokeAllLocalHTML)
	p.driver.SetApprovedOriginChecker(p.mgr.IsOriginApproved)
	p.syncer = domain.NewChromeSyncer(nil, p.driver)
	p.syncer.SetOnStatus(func(domain.ChromeSyncStatus) { p.requestRepaint() })
	p.tools, p.batchSC = domain.NewTools(p.mgr, domain.ToolOptions{
		DataDir:      dataDir,
		OnPageOpened: p.onAgentOpenedPage,
	})
	p.hooks = []agent.Hook{
		domain.NewSkillPromptHook(),
		domain.NewBatchResetHook(p.batchSC),
	}
	return p
}

// Manager 返回底层纯领域标签页管理器（供测试与集成核验）。
func (p *Plugin) Manager() *domain.Manager { return p.mgr }

// SettingsStore 返回浏览器持久化配置存储。
func (p *Plugin) SettingsStore() *domain.SettingsStore { return p.settings }

// Manifest 声明 plume.browser 为不可停用（CanDisable: false）的内置工作区核心插件。
func (p *Plugin) Manifest() stateplugins.BuiltinManifest {
	return stateplugins.BuiltinManifest{
		ID:             domain.PluginID,
		Version:        "1.0.0",
		Name:           func(m locales.Messages) string { return m.BrowserPluginName() },
		Desc:           func(m locales.Messages) string { return m.BrowserPluginDesc() },
		Category:       stateplugins.CategoryWorkspace,
		Icon:           icons.Compass,
		DefaultEnabled: true,
		CanDisable:     false,
		Capabilities:   []string{"agent.tools", "agent.hooks", "panel.tabs", "commands", "settings"},
	}
}

// Priority 返回确定性贡献派发顺序。
func (p *Plugin) Priority() int { return browserPluginPriority }

// Activate 激活内置浏览器：创建插件独立运行上下文、加载配置、启动可选 Chrome Cookie 同步、注册工具与钩子并挂接 OpenURL 分流。
func (p *Plugin) Activate(ctx stateplugins.HostContext) error {
	baseCtx := context.Background()
	if ctx != nil && ctx.Context() != nil {
		baseCtx = ctx.Context()
	} else if p.app != nil && p.app.LifeCtx != nil {
		baseCtx = p.app.LifeCtx
	}
	runCtx, runCancel := context.WithCancel(baseCtx)

	p.mu.Lock()
	oldCancel := p.runCancel
	p.host = ctx
	p.runCtx = runCtx
	p.runCancel = runCancel
	p.mu.Unlock()
	if oldCancel != nil {
		oldCancel()
	}

	if ctx != nil && strings.TrimSpace(ctx.DataDir()) != "" && p.settings.Path() == "" {
		p.settings = domain.NewSettingsStore(ctx.DataDir())
	}
	_ = p.settings.Reload()
	cur := p.settings.Get()

	if ctx != nil {
		for _, tl := range p.tools {
			ctx.RegisterAgentTool(tl)
		}
		for _, hk := range p.hooks {
			ctx.RegisterAgentHook(hk)
		}
	}
	p.enabled.Store(true)
	p.WireOpenURL()

	if cur.ChromeCookieSync {
		go func() {
			if !p.enabled.Load() || runCtx.Err() != nil {
				return
			}
			_ = p.syncer.Configure(runCtx, true, cur.ChromeProfile)
		}()
	}
	return nil
}

// Deactivate 停用并立即取消插件运行上下文、释放后台同步协程、吊销全部本地令牌与关闭 WebView 句柄。
func (p *Plugin) Deactivate(_ context.Context) error {
	p.enabled.Store(false)
	p.mu.Lock()
	cancel := p.runCancel
	p.runCancel = nil
	p.host = nil
	if p.app != nil && p.openURLWired && p.fallbackOpenFn != nil {
		if p.wiredOpenURLFn == nil || p.app.Bus.OpenURL == nil ||
			reflect.ValueOf(p.app.Bus.OpenURL).Pointer() == reflect.ValueOf(p.wiredOpenURLFn).Pointer() {
			p.app.Bus.OpenURL = p.fallbackOpenFn
		}
		p.openURLWired = false
		p.wiredOpenURLFn = nil
	}
	p.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	p.syncer.Stop()
	p.mgr.CloseAll()
	RevokeAllLocalHTML()
	p.driver.Close()
	return nil
}

// WireOpenURL 幂等挂接 a.Bus.OpenURL：支持主壳重调 wireBus() 后重新挂载且绝不形成自身递归嵌套。
func (p *Plugin) WireOpenURL() {
	if p == nil || p.app == nil || !p.enabled.Load() {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	cur := p.app.Bus.OpenURL
	if p.wiredOpenURLFn != nil && cur != nil &&
		reflect.ValueOf(cur).Pointer() == reflect.ValueOf(p.wiredOpenURLFn).Pointer() {
		return
	}
	if cur != nil {
		p.fallbackOpenFn = cur
	} else if p.fallbackOpenFn == nil {
		p.fallbackOpenFn = func(rawURL, _ string, _ bool) error {
			if p.app.OpenExternalURL != nil {
				return p.app.OpenExternalURL(rawURL)
			}
			return mygo.Shell.OpenExternal(rawURL)
		}
	}
	wrapped := func(rawURL, sessionID string, forceExternal bool) error {
		return p.handleOpenURL(rawURL, sessionID, forceExternal)
	}
	p.wiredOpenURLFn = wrapped
	p.openURLWired = true
	p.app.Bus.OpenURL = wrapped
}

func (p *Plugin) handleOpenURL(rawURL, sessionID string, forceExternal bool) error {
	// 强制协议白名单：严禁将 file://、smb://、UNC \\host\share、javascript:、data: 等非 http/https 交给 OpenExternal。
	_, isLocalCandidate, err := domain.ValidateOpenURLScheme(rawURL)
	if err != nil {
		return err
	}
	sid := strings.TrimSpace(sessionID)
	if sid == "" && p.app != nil {
		sid = p.app.ActiveSessionID()
	}
	if isLocalCandidate {
		if forceExternal {
			return &domain.SchemeBlockedError{Scheme: "file", RawURL: rawURL}
		}
		return p.OpenURLInPanel(sid, rawURL, true)
	}

	p.mu.RLock()
	fallback := p.fallbackOpenFn
	p.mu.RUnlock()

	st := p.settings.Get()
	if !domain.ShouldRouteExternalLinkInApp(rawURL, st, forceExternal) {
		if fallback != nil {
			return fallback(rawURL, sessionID, forceExternal)
		}
		return mygo.Shell.OpenExternal(rawURL)
	}
	return p.OpenURLInPanel(sid, rawURL, true)
}

// OpenURLInPanel 在指定会话的内置浏览器标签页中打开 URL 或本地 .html，并展开右侧浏览器面板。
func (p *Plugin) OpenURLInPanel(sessionID, rawURL string, newTab bool) error {
	cwd, dataDir := "", ""
	if p.app != nil {
		cwd = p.app.SessionCWD(sessionID)
		dataDir = p.app.DataDir
	}
	target, err := domain.ResolveTarget(rawURL, domain.PolicyOptions{CWD: cwd, DataDir: dataDir})
	if err != nil {
		return err
	}
	_, _, err = p.mgr.OpenTab(p.lifeCtx(), sessionID, target, newTab, false)
	if err != nil {
		return err
	}
	p.ensurePanelOpen(sessionID)
	p.requestRepaint()
	return nil
}

// openBackgroundTab 处理无尺寸 window.open / target=_blank：仅放行 http/https（严禁本地 HTML），
// 且必须以 fromAgent: false 打开，绝不劫持 agentActiveID 或永久置位 turnActive 阻塞 LRU 淘汰。
func (p *Plugin) openBackgroundTab(sessionID, rawURL string) {
	if !p.enabled.Load() {
		return
	}
	target, err := domain.ResolveTarget(rawURL, domain.PolicyOptions{})
	if err != nil || target.Kind != domain.TargetHTTP {
		return
	}
	_, _, _ = p.mgr.OpenTab(p.lifeCtx(), sessionID, target, true, false)
	p.requestRepaint()
}

func (p *Plugin) onAgentOpenedPage(_, _ string) {
	p.requestRepaint()
}

// --- AgentContributor ---

func (p *Plugin) AgentTools() []agent.Tool { return p.tools }
func (p *Plugin) AgentHooks() []agent.Hook { return p.hooks }
func (p *Plugin) AllowToolForSession(_ string, _ string) bool {
	return p.enabled.Load()
}

// --- SessionEventSubscriber ---

func (p *Plugin) OnSessionEvent(ev stateplugins.SessionEvent) {
	if strings.TrimSpace(ev.SessionID) == "" {
		return
	}
	switch ev.Kind {
	case stateplugins.EventTurnStarted:
		p.batchSC.ResetTurn(ev.SessionID, ev.TurnID)
	case stateplugins.EventTurnFinished:
		p.mgr.OnTurnFinished(ev.SessionID)
		p.batchSC.ResetTurn(ev.SessionID, "")
	case stateplugins.EventSessionDeleted:
		p.mgr.OnSessionDeleted(ev.SessionID)
		RevokeLocalHTMLBySession(ev.SessionID)
		p.driver.ClearSessionFactory(ev.SessionID)
		p.uiMu.Lock()
		delete(p.addrDrafts, ev.SessionID)
		delete(p.addrFocused, ev.SessionID)
		delete(p.pendingNewTab, ev.SessionID)
		delete(p.addrHandles, ev.SessionID)
		delete(p.emptyAddrHandles, ev.SessionID)
		p.uiMu.Unlock()
	}
}

func (p *Plugin) lifeCtx() context.Context {
	p.mu.RLock()
	runCtx := p.runCtx
	h := p.host
	p.mu.RUnlock()
	if runCtx != nil {
		return runCtx
	}
	if h != nil && h.Context() != nil {
		return h.Context()
	}
	if p.app != nil && p.app.LifeCtx != nil {
		return p.app.LifeCtx
	}
	return context.Background()
}

func (p *Plugin) requestRepaint() {
	p.mu.RLock()
	h := p.host
	p.mu.RUnlock()
	if h != nil {
		h.RequestRepaint()
		return
	}
	if p.app != nil && p.app.Update != nil {
		p.app.Update(func() {})
	}
}

func (p *Plugin) notifyToast(text string, isErr bool) {
	p.mu.RLock()
	h := p.host
	p.mu.RUnlock()
	if h != nil {
		h.NotifyToast(text, isErr)
		return
	}
	if p.app != nil {
		tp := ""
		if isErr {
			tp = "error"
		}
		p.app.PushToast(ui.Toast{Title: text, Type: tp})
	}
}
