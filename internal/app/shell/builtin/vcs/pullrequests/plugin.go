// Package pullrequests 实现 plume.pull-requests 多平台拉取请求内置插件的 L3 原生 MyGo UI、宿主贡献与设置页。
// 本包严禁反向导入 plume/internal/app/shell，亦严禁直引 internal/plugin/host 或 pkg/pluginsdk。
//
// plugin.go 定义 Plugin 结构体、运行态 UI 缓存、Manifest/Activate/Deactivate 生命周期与会话事件订阅。
package pullrequests

import (
	"context"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	s "github.com/egoist/mygo/style"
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
	"plume/internal/ui/tokens/theme"
)

const (
	pluginPriority        = 35
	railPageOrder         = 25
	defaultListPaneWidth  = float32(300)
	minListPaneWidth      = float32(240)
	maxListPaneWidth      = float32(520)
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
	bodySig    *ui.Signal[string]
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
	baseURLSig  *ui.Signal[string]
	tokenSig    *ui.Signal[string]
	labelSig    *ui.Signal[string]
	platOpenSig *ui.Signal[bool]
	platAnchor  ui.Element
	urlEl       ui.Element
	tokenEl     ui.Element
	labelEl     ui.Element
}

// Host 定义多平台拉取请求内置插件对主壳层的显式回调依赖。
type Host struct {
	NewChatInProject func(projectID string)
	OpenURL          func(rawURL, sessionID string, forceExternal bool) error
	PlumeEditorTheme func(pal theme.Palette, bg s.Color) *editor.Theme
}

func (h *Host) orEmpty() *Host {
	if h == nil {
		return &Host{}
	}
	return h
}

type prTestOverrides struct {
	clientFactory domain.ClientFactory
	transport     http.RoundTripper
	clock         func() time.Time
}

type prServiceBundle struct {
	service  *domain.Service
	readTool *domain.ReadPRTool
}

type prLifecycle struct {
	host      stateplugins.HostContext
	runCtx    context.Context
	runCancel context.CancelFunc
	loopDone  chan struct{}
}

// Plugin 是 plume.pull-requests 多平台拉取请求内置插件的 L3 原生宿主适配器。
type Plugin struct {
	app       *state.App
	shellHost *Host
	dataDir   string

	life           atomic.Pointer[prLifecycle]
	svc            atomic.Pointer[prServiceBundle]
	overrides      atomic.Pointer[prTestOverrides]
	enabled        atomic.Bool
	pageVisible    atomic.Bool
	refreshing     atomic.Bool
	lastNetworkErr atomic.Bool

	// 以下均为 UI 主线程独占状态（零锁）。
	wasFocused, expanded, narrowInDetail, summaryOpen, checksOpen, activityOpen, diffSplit, diffWrap, acctMenuOpen, inBuild bool
	lastVisibleAt                                                                                                           time.Time
	highlightUntil                                                                                                          map[string]time.Time
	pageRev, settingsRev                                                                                                    *ui.Signal[uint64]
	filterQuerySig                                                                                                          *ui.Signal[string]
	listWidth                                                                                                               float32
	listResizer                                                                                                             layout.EdgeResizerState
	listScroll, detailScroll, codeScroll                                                                                    *ui.ScrollState
	listFilter, detailTab, filterAccount, filterQuery, selectedKey, detailOpenedKey, settingsErr                            string
	acctMenuAnchor, searchEl                                                                                                ui.Element
	groupCollapsed                                                                                                          map[forge.PRGroup]bool
	details                                                                                                                 map[string]*detailCacheEntry
	detailGen                                                                                                               int
	activityItemExp, diffOpenFiles, avatarAsked                                                                             map[string]bool
	diffStates                                                                                                              map[string]*editor.DiffState
	avatarBitmaps                                                                                                           map[string]*ui.Bitmap
	draftsByPR                                                                                                              map[string]*prReviewDraft
	pendingConfirm                                                                                                          *domain.ReviewSubmission
	envRepoCache                                                                                                            map[string]*envRepoCacheEntry
	accountEditor                                                                                                           *accountEditorState
	deleteTarget                                                                                                            *domain.AccountView
}

// New 构造绑定指定应用状态内核的多平台拉取请求内置插件。
func New(a *state.App, h *Host) *Plugin {
	dataDir := ""
	if a != nil {
		if a.RT != nil && strings.TrimSpace(a.RT.DataDir) != "" {
			dataDir = strings.TrimSpace(a.RT.DataDir)
		} else {
			dataDir = strings.TrimSpace(a.DataDir)
		}
	}
	return &Plugin{
		app: a, shellHost: h.orEmpty(), dataDir: dataDir,
		pageRev: ui.NewSignal[uint64](0), settingsRev: ui.NewSignal[uint64](0), filterQuerySig: ui.NewSignal(""),
		listWidth: defaultListPaneWidth, listFilter: "all", detailTab: "summary",
		highlightUntil: map[string]time.Time{}, groupCollapsed: map[forge.PRGroup]bool{},
		details: map[string]*detailCacheEntry{}, summaryOpen: true,
		activityItemExp: map[string]bool{}, diffOpenFiles: map[string]bool{},
		diffStates: map[string]*editor.DiffState{}, diffWrap: true,
		avatarBitmaps: map[string]*ui.Bitmap{}, avatarAsked: map[string]bool{},
		draftsByPR: map[string]*prReviewDraft{}, envRepoCache: map[string]*envRepoCacheEntry{},
	}
}

// SetTestOverrides 仅供自动化测试注入 mock 平台工厂、Transport 或虚拟时钟。
func (p *Plugin) SetTestOverrides(factory domain.ClientFactory, rt http.RoundTripper, clock func() time.Time) {
	p.overrides.Store(&prTestOverrides{
		clientFactory: factory,
		transport:     rt,
		clock:         clock,
	})
}

func (p *Plugin) loadOverrides() prTestOverrides {
	if ov := p.overrides.Load(); ov != nil {
		return *ov
	}
	return prTestOverrides{}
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
	ov := p.loadOverrides()

	var v *vault.Vault
	if dataDir != "" {
		v = vault.New(dataDir)
	}
	svc, err := domain.NewService(domain.ServiceOptions{
		DataDir:       dataDir,
		Vault:         v,
		ClientFactory: ov.clientFactory,
		Transport:     ov.transport,
		Clock:         ov.clock,
	})
	if err != nil {
		return err
	}

	baseCtx := context.Background()
	if ctx != nil && ctx.Context() != nil {
		baseCtx = ctx.Context()
	} else if p.app != nil && p.app.RT != nil && p.app.RT.LifeCtx != nil {
		baseCtx = p.app.RT.LifeCtx
	}
	runCtx, cancel := context.WithCancel(baseCtx)
	done := make(chan struct{})

	p.svc.Store(&prServiceBundle{
		service:  svc,
		readTool: domain.NewReadPRTool(svc),
	})
	old := p.life.Swap(&prLifecycle{
		host:      ctx,
		runCtx:    runCtx,
		runCancel: cancel,
		loopDone:  done,
	})

	if old != nil {
		if old.runCancel != nil {
			old.runCancel()
		}
		if old.loopDone != nil {
			<-old.loopDone
		}
	}

	p.enabled.Store(true)
	p.syncPageVisibleFromUI()
	go p.runRefreshLoop(runCtx, done)

	// 激活后若已有已启用账号，在后台异步触发首次拉取（无头测试未绑定异步调度器时不抢占）。
	if p.app != nil && p.app.RT != nil && p.app.RT.HasDispatch() && len(svc.Store().List()) > 0 {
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

	old := p.life.Swap(nil)
	var host stateplugins.HostContext
	if old != nil {
		host = old.host
		if old.runCancel != nil {
			old.runCancel()
		}
		if old.loopDone != nil {
			if ctx != nil {
				select {
				case <-old.loopDone:
				case <-ctx.Done():
				}
			} else {
				<-old.loopDone
			}
		}
	}

	p.acctMenuOpen = false
	p.pendingConfirm = nil
	p.accountEditor = nil
	p.deleteTarget = nil
	p.settingsErr = ""
	clear(p.envRepoCache)
	p.bumpAll()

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
	if b := p.svc.Load(); b != nil && b.service != nil {
		return b.service
	}
	ov := p.loadOverrides()
	dir := p.resolveDataDir(nil)
	var v *vault.Vault
	if dir != "" {
		v = vault.New(dir)
	}
	loaded, err := domain.NewService(domain.ServiceOptions{
		DataDir:       dir,
		Vault:         v,
		ClientFactory: ov.clientFactory,
		Transport:     ov.transport,
		Clock:         ov.clock,
	})
	if err != nil {
		return nil
	}
	bundle := &prServiceBundle{
		service:  loaded,
		readTool: domain.NewReadPRTool(loaded),
	}
	if p.svc.CompareAndSwap(nil, bundle) {
		return loaded
	}
	if cur := p.svc.Load(); cur != nil {
		return cur.service
	}
	return nil
}

// OnSessionEvent 响应工作区切换事件，失效环境卡片对应目录的 origin/分支缓存。
func (p *Plugin) OnSessionEvent(ev stateplugins.SessionEvent) {
	if !p.enabled.Load() {
		return
	}
	if ev.Kind == stateplugins.EventWorkspaceChanged || ev.Kind == stateplugins.EventSessionOpened {
		if cwd := strings.TrimSpace(ev.CWD); cwd != "" {
			delete(p.envRepoCache, cwd)
		} else {
			clear(p.envRepoCache)
		}
	}
}
