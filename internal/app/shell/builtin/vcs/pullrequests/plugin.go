// Package pullrequests 实现 plume.pull-requests 多平台拉取请求内置插件的 L3 原生 MyGo UI、宿主贡献与设置页。
// 本包严禁反向导入 plume/internal/app/shell，亦严禁直引 internal/plugin/host 或 pkg/pluginsdk。
//
// plugin.go 定义 Plugin 结构体、运行态 UI 缓存、Manifest/Activate/Deactivate 生命周期与会话事件订阅。
package pullrequests

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/infra/locales"
	"plume/internal/infra/storage/vault"
	domain "plume/internal/plugin/builtin/vcs/pullrequests"
	"plume/internal/plugin/builtin/vcs/pullrequests/forge"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/tokens/icons"
)

const (
	pluginPriority        = 35
	railPageOrder         = 25
	defaultListPaneWidth  = float32(300)
	minListPaneWidth      = float32(240)
	maxListPaneWidth      = float32(460)
	narrowBreakWidth      = float32(760)
	visibleRefreshPeriod  = 45 * time.Second
	staleRefreshThreshold = 45 * time.Second
	rowHighlightDuration  = 3 * time.Second
)

var (
	_ stateplugins.BuiltinPlugin                 = (*Plugin)(nil)
	_ stateplugins.Prioritized                   = (*Plugin)(nil)
	_ stateplugins.RailPageContributor           = (*Plugin)(nil)
	_ stateplugins.RailPageOverlayContributor    = (*Plugin)(nil)
	_ stateplugins.EnvironmentSectionContributor = (*Plugin)(nil)
	_ stateplugins.AgentContributor              = (*Plugin)(nil)
	_ stateplugins.CommandContributor            = (*Plugin)(nil)
	_ stateplugins.SettingsContributor           = (*Plugin)(nil)
	_ stateplugins.SettingsOverlayContributor    = (*Plugin)(nil)
	_ stateplugins.SessionEventSubscriber        = (*Plugin)(nil)
)

type detailCacheEntry struct {
	loading bool
	errText string
	detail  *forge.PRDetail
	gen     int
}

type prReviewDraft struct {
	body       string
	errText    string
	submitting bool
}

type envRepoCacheEntry struct {
	info      domain.RepoHeadInfo
	ok        bool
	checkedAt time.Time
	loading   bool
}

type accountEditorState struct {
	isEdit      bool
	accountID   string
	platform    forge.Platform
	baseURL     string
	token       string
	label       string
	enabled     bool
	verifying   bool
	errText     string
	platOpen    bool
	platAnchor  ui.Handle
	urlHandle   ui.Handle
	tokenHandle ui.Handle
	labelHandle ui.Handle
}

// Plugin 是 plume.pull-requests 多平台拉取请求内置插件的 L3 原生宿主适配器。
type Plugin struct {
	app *state.App

	mu            sync.RWMutex
	host          stateplugins.HostContext
	service       *domain.Service
	readTool      *domain.ReadPRTool
	clientFactory domain.ClientFactory
	transport     http.RoundTripper
	clock         func() time.Time
	runCtx        context.Context
	runCancel     context.CancelFunc
	loopDone      chan struct{}
	enabled       atomic.Bool
	pageVisible   atomic.Bool

	// 页面与刷新交互态（均受 uiMu 保护，保证并发刷新与渲染安全）
	uiMu           sync.Mutex
	refreshing     bool
	wasFocused     bool
	lastNetworkErr bool
	lastVisibleAt  time.Time
	highlightUntil map[string]time.Time

	listWidth      float32
	listResizer    layout.EdgeResizerState
	listScroll     ui.ScrollState
	detailScroll   ui.ScrollState
	filterAccount  string
	filterQuery    string
	acctMenuOpen   bool
	acctMenuAnchor ui.Handle
	searchHandle   ui.Handle

	groupCollapsed map[forge.PRGroup]bool
	selectedKey    string
	narrowInDetail bool
	details        map[string]*detailCacheEntry
	detailGen      int

	summaryOpen   bool
	checksOpen    bool
	activityOpen  bool
	diffOpenFiles map[string]bool
	diffStates    map[string]*editor.DiffState
	diffSplit     bool
	diffWrap      bool

	draftsByPR     map[string]*prReviewDraft
	pendingConfirm *domain.ReviewSubmission

	envRepoCache map[string]*envRepoCacheEntry

	// 设置页子浮层态
	accountEditor *accountEditorState
	deleteTarget  *domain.AccountView
	settingsErr   string
}

// New 构造绑定指定应用状态内核的多平台拉取请求内置插件。
func New(a *state.App) *Plugin {
	return &Plugin{
		app:            a,
		listWidth:      defaultListPaneWidth,
		highlightUntil: map[string]time.Time{},
		groupCollapsed: map[forge.PRGroup]bool{},
		details:        map[string]*detailCacheEntry{},
		summaryOpen:    true,
		checksOpen:     true,
		activityOpen:   true,
		diffOpenFiles:  map[string]bool{},
		diffStates:     map[string]*editor.DiffState{},
		diffWrap:       true,
		draftsByPR:     map[string]*prReviewDraft{},
		envRepoCache:   map[string]*envRepoCacheEntry{},
	}
}

// SetTestOverrides 仅供自动化测试注入 mock 平台工厂、Transport 或虚拟时钟。
func (p *Plugin) SetTestOverrides(factory domain.ClientFactory, rt http.RoundTripper, clock func() time.Time) {
	p.mu.Lock()
	p.clientFactory = factory
	p.transport = rt
	p.clock = clock
	p.mu.Unlock()
}

// Manifest 声明 plume.pull-requests 的元数据、图标与热停用配置。
func (p *Plugin) Manifest() stateplugins.BuiltinManifest {
	return stateplugins.BuiltinManifest{
		ID:             domain.PluginID,
		Version:        "1.0.0",
		Name:           func(m locales.Messages) string { return m.PrPluginName() },
		Desc:           func(m locales.Messages) string { return m.PrPluginDesc() },
		Category:       stateplugins.CategoryWorkflow,
		Icon:           icons.GitPullRequestArrow,
		DefaultEnabled: true,
		CanDisable:     true,
		Capabilities:   []string{"rail.page", "environment.section", "agent.tools", "commands.cmdk", "settings"},
	}
}

// Priority 返回插件派发优先级。
func (p *Plugin) Priority() int { return pluginPriority }

// Activate 激活拉取请求插件：初始化 Vault 账号服务、注册工具绑定并启动受控 45s 定时刷新循环。
func (p *Plugin) Activate(ctx stateplugins.HostContext) error {
	dataDir := p.resolveDataDir(ctx)
	p.mu.RLock()
	fac, rt, clk := p.clientFactory, p.transport, p.clock
	p.mu.RUnlock()

	var v *vault.Vault
	if dataDir != "" {
		v = vault.New(dataDir)
	}
	svc, err := domain.NewService(domain.ServiceOptions{
		DataDir:       dataDir,
		Vault:         v,
		ClientFactory: fac,
		Transport:     rt,
		Clock:         clk,
	})
	if err != nil {
		return err
	}

	baseCtx := context.Background()
	if ctx != nil && ctx.Context() != nil {
		baseCtx = ctx.Context()
	} else if p.app != nil && p.app.LifeCtx != nil {
		baseCtx = p.app.LifeCtx
	}
	runCtx, cancel := context.WithCancel(baseCtx)
	done := make(chan struct{})

	p.mu.Lock()
	oldCancel := p.runCancel
	oldDone := p.loopDone
	p.host = ctx
	p.service = svc
	p.readTool = domain.NewReadPRTool(svc)
	p.runCtx = runCtx
	p.runCancel = cancel
	p.loopDone = done
	p.mu.Unlock()

	if oldCancel != nil {
		oldCancel()
	}
	if oldDone != nil {
		<-oldDone
	}

	p.enabled.Store(true)
	p.syncPageVisibleFromUI()
	go p.runRefreshLoop(runCtx, done)

	// 激活后若已有已启用账号，在后台异步触发首次拉取（无头测试无 Update 时不抢占）。
	if p.app != nil && p.app.Update != nil && len(svc.Store().List()) > 0 {
		p.triggerRefreshAsync(false)
	}
	if ctx != nil {
		ctx.RequestRepaint()
	}
	return nil
}

// Deactivate 热停用拉取请求插件：取消后台刷新协程并等待完全回收，清理瞬态浮层与缓存。
func (p *Plugin) Deactivate(ctx context.Context) error {
	p.enabled.Store(false)
	p.pageVisible.Store(false)

	p.mu.Lock()
	cancel := p.runCancel
	done := p.loopDone
	host := p.host
	p.runCancel = nil
	p.runCtx = nil
	p.loopDone = nil
	p.host = nil
	p.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if done != nil {
		if ctx != nil {
			select {
			case <-done:
			case <-ctx.Done():
			}
		} else {
			<-done
		}
	}

	p.uiMu.Lock()
	p.acctMenuOpen = false
	p.pendingConfirm = nil
	p.accountEditor = nil
	p.deleteTarget = nil
	p.settingsErr = ""
	clear(p.envRepoCache)
	p.uiMu.Unlock()

	if host != nil {
		host.RequestRepaint()
	}
	return nil
}

// Service 返回当前激活的拉取请求领域服务（未 Activate 时惰性加载）。
func (p *Plugin) Service() *domain.Service {
	if p == nil {
		return nil
	}
	p.mu.RLock()
	svc := p.service
	fac, rt, clk := p.clientFactory, p.transport, p.clock
	p.mu.RUnlock()
	if svc != nil {
		return svc
	}
	dir := p.resolveDataDir(nil)
	var v *vault.Vault
	if dir != "" {
		v = vault.New(dir)
	}
	loaded, err := domain.NewService(domain.ServiceOptions{
		DataDir:       dir,
		Vault:         v,
		ClientFactory: fac,
		Transport:     rt,
		Clock:         clk,
	})
	if err != nil {
		return nil
	}
	p.mu.Lock()
	if p.service == nil {
		p.service = loaded
		p.readTool = domain.NewReadPRTool(loaded)
	}
	svc = p.service
	p.mu.Unlock()
	return svc
}

// OnSessionEvent 响应工作区切换事件，失效环境卡片对应目录的 origin/分支缓存。
func (p *Plugin) OnSessionEvent(ev stateplugins.SessionEvent) {
	if !p.enabled.Load() {
		return
	}
	if ev.Kind == stateplugins.EventWorkspaceChanged || ev.Kind == stateplugins.EventSessionOpened {
		p.uiMu.Lock()
		if cwd := strings.TrimSpace(ev.CWD); cwd != "" {
			delete(p.envRepoCache, cwd)
		} else {
			clear(p.envRepoCache)
		}
		p.uiMu.Unlock()
	}
}
