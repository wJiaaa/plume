// plugin.go 定义内置插件 plume.worktree 的主结构体、Manifest、启停生命周期与 state.Bus 回调装配。
package worktree

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	wt "plume/internal/core/workspace/gitutil/worktree"
	corescripts "plume/internal/core/workspace/project/scripts"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const (
	// PluginID 为内置 Git Worktree 插件的保留标识符（与设置页 SecWorktree 路由绑定）。
	PluginID = "plume.worktree"
	// pluginPriority 控制内置插件派发顺序。
	pluginPriority = 25
)

var (
	_ stateplugins.BuiltinPlugin              = (*Plugin)(nil)
	_ stateplugins.Prioritized                = (*Plugin)(nil)
	_ stateplugins.SettingsContributor        = (*Plugin)(nil)
	_ stateplugins.SettingsOverlayContributor = (*Plugin)(nil)
	_ stateplugins.SessionEventSubscriber     = (*Plugin)(nil)
)

type sessionSnapshot struct {
	Record   wt.SessionRecord
	Probe    wt.ProbeStatus
	ProbedAt time.Time
}

type settingsUIState struct {
	initialized   bool
	rootDraft     string
	keepDraft     string
	rootInput     ui.Handle
	keepInput     ui.Handle
	loadingList   bool
	cleaning      bool
	deleteConfirm *wt.ManagedWorktree
}

type composerUIState struct {
	menuOpen       bool
	menuSessionID  string
	menuSlotKey    string
	menuAnchors    map[string]*ui.Handle
	errorModalSID  string
	errorModalSlot string
	errorModalMsg  string
	busySessionID  string
}

// Plugin 是 plume.worktree 内置插件的 L3 原生宿主适配器。
type Plugin struct {
	app     *state.App
	engine  *wt.Engine
	enabled atomic.Bool

	mu              sync.RWMutex
	host            stateplugins.HostContext
	snaps           map[string]sessionSnapshot
	probing         map[string]bool
	managed         []wt.ManagedWorktree
	cfg             wt.Config
	projEnabledSnap map[string]bool
	projRootSnap    map[string]string
	runInitSnap     func(context.Context, corescripts.WorktreeInitRequest) (corescripts.WorktreeInitOutcome, error)

	uiMu     sync.Mutex
	settings settingsUIState
	composer composerUIState

	revealFn func(path string)
}

// New 构造绑定共享应用内核的 plume.worktree 内置插件实例。
func New(a *state.App) *Plugin {
	dataDir := ""
	if a != nil {
		dataDir = a.DataDir
	}
	eng := wt.NewEngine(dataDir)
	cfg, _ := eng.Config()
	return &Plugin{
		app:             a,
		engine:          eng,
		snaps:           map[string]sessionSnapshot{},
		probing:         map[string]bool{},
		cfg:             cfg,
		projEnabledSnap: map[string]bool{},
		projRootSnap:    map[string]string{},
		composer:        composerUIState{menuAnchors: map[string]*ui.Handle{}},
		revealFn:        func(path string) { mygo.Shell.ShowItemInFolder(path) },
	}
}

// Engine 返回底层纯领域 Worktree 引擎（供测试或派生会话插件直接复用）。
func (p *Plugin) Engine() *wt.Engine {
	return p.engine
}

// IsEnabled 报告插件当前是否处于启用态。
func (p *Plugin) IsEnabled() bool {
	return p.enabled.Load()
}

// Manifest 声明 plume.worktree 的保留 ID、工作区分类与能力元数据。
func (p *Plugin) Manifest() stateplugins.BuiltinManifest {
	return stateplugins.BuiltinManifest{
		ID:             PluginID,
		Version:        "1.0.0",
		Name:           func(m locales.Messages) string { return m.WtPluginName() },
		Desc:           func(m locales.Messages) string { return m.WtPluginDesc() },
		Category:       stateplugins.CategoryWorkspace,
		Icon:           icons.GitFork,
		DefaultEnabled: true,
		CanDisable:     true,
		Capabilities:   []string{"settings", "worktree.lifecycle", "session.events"},
	}
}

// Priority 返回插件贡献顺序。
func (p *Plugin) Priority() int { return pluginPriority }

// Activate 激活插件：加载配置与会话映射、启动后台孤儿清理与按需自动清理。
func (p *Plugin) Activate(ctx stateplugins.HostContext) error {
	p.mu.Lock()
	p.host = ctx
	if ctx != nil && strings.TrimSpace(ctx.DataDir()) != "" && (p.engine == nil || filepath.Clean(p.engine.Store().ConfigPath()) == filepath.Join("worktrees", "worktree.json")) {
		p.engine = wt.NewEngine(ctx.DataDir())
	}
	p.mu.Unlock()

	p.reloadConfigAndRecords()
	p.enabled.Store(true)

	// 主线程先拍会话、项目开关与焦点快照，再启动后台清理与预热，消除后台无锁读 p.app 竞态。
	p.SyncProjectSnapshotsOnUI()
	existingSnap, activeSnap, currentID := p.snapshotStartupOnUI()
	go p.runStartupMaintenance(existingSnap, activeSnap, currentID)
	return nil
}

// Deactivate 热停用插件：关闭浮层与菜单，保留磁盘上的工作树与分支数据。
func (p *Plugin) Deactivate(_ context.Context) error {
	p.enabled.Store(false)
	p.mu.Lock()
	host := p.host
	p.host = nil
	p.mu.Unlock()

	p.ResetSettingsOverlays()
	p.uiMu.Lock()
	p.composer.menuOpen = false
	p.composer.menuSessionID = ""
	p.composer.menuSlotKey = ""
	clear(p.composer.menuAnchors)
	p.composer.errorModalSID = ""
	p.composer.errorModalSlot = ""
	p.composer.errorModalMsg = ""
	p.uiMu.Unlock()

	if host != nil {
		host.RequestRepaint()
	}
	return nil
}

// WireBus 将 Worktree 全生命周期与 Diff 评论发送回调挂入 state.Bus。
func (p *Plugin) WireBus(a *state.App) {
	if a == nil {
		return
	}
	a.Bus.SessionWorktreeMark = p.SessionWorktreeMark
	a.Bus.WorktreeDeleteWarning = p.WorktreeDeleteWarning
	a.Bus.PrepareSessionWorktreeBeforeSend = p.PrepareSessionWorktreeBeforeSend
	a.Bus.RestoreSessionWorktreeIfNeeded = p.RestoreSessionWorktreeIfNeeded
	a.Bus.BuildWorktreeComposerBar = func(c *ui.Context, pal theme.Palette, sid string) {
		p.BuildWorktreeComposerBar(c, pal, sid)
	}
	a.Bus.SendDiffCommentsToAgent = p.SendDiffCommentsToAgent
	p.SyncProjectSnapshotsOnUI()
}

func (p *Plugin) lifeContext() context.Context {
	p.mu.RLock()
	host := p.host
	p.mu.RUnlock()
	if host != nil && host.Context() != nil {
		return host.Context()
	}
	if p.app != nil && p.app.LifeCtx != nil {
		return p.app.LifeCtx
	}
	return context.Background()
}

func (p *Plugin) runUI(fn func()) {
	if p.app != nil && p.app.Update != nil {
		p.app.Update(fn)
		return
	}
	fn()
}

func (p *Plugin) requestRepaint() {
	p.mu.RLock()
	host := p.host
	p.mu.RUnlock()
	if host != nil {
		host.RequestRepaint()
		return
	}
	if p.app != nil && p.app.Update != nil {
		p.app.Update(func() {})
	}
}

func (p *Plugin) pushToast(title, toastType string) {
	p.runUI(func() {
		if p.app != nil {
			p.app.PushToast(ui.Toast{Title: title, Type: toastType})
		}
	})
}

func (p *Plugin) isSessionRunning(sessionID string) bool {
	if p.app == nil || strings.TrimSpace(sessionID) == "" {
		return false
	}
	if v := p.app.Views[sessionID]; v != nil && v.Cancel != nil {
		return true
	}
	return false
}

// readOnUI 将共享 UI 状态采样投递到主线程执行并同步等待结果（受 ctx 与有界超时双重保护），
// 通过互斥锁保证超时/取消返回 false 后迟到的 UI 闭包绝不再执行 fn，彻底消除迟到写 Data Race。
func (p *Plugin) readOnUI(ctx context.Context, fn func()) bool {
	if fn == nil {
		return false
	}
	if p.app == nil || p.app.Update == nil {
		fn()
		return true
	}
	var (
		mu       sync.Mutex
		canceled bool
		ran      bool
	)
	done := make(chan struct{})
	p.app.Update(func() {
		defer close(done)
		mu.Lock()
		defer mu.Unlock()
		if canceled {
			return
		}
		fn()
		ran = true
	})
	timer := time.NewTimer(300 * time.Millisecond)
	defer timer.Stop()
	var ctxDone <-chan struct{}
	if ctx != nil {
		ctxDone = ctx.Done()
	}
	select {
	case <-done:
		return true
	case <-ctxDone:
	case <-timer.C:
	}
	mu.Lock()
	canceled = true
	ok := ran
	mu.Unlock()
	return ok
}

func (p *Plugin) isSessionRunningAsync(ctx context.Context, sessionID string) bool {
	running := false
	ok := p.readOnUI(ctx, func() {
		running = p.isSessionRunning(sessionID)
	})
	if !ok {
		// 主线程采样超时或取消时 fail-closed 返回 true，阻止在未知运行态下执行合并/变基。
		return true
	}
	return running
}

func (p *Plugin) snapshotSessionsOnUI() (existing map[string]bool, active map[string]bool) {
	existing = map[string]bool{}
	active = map[string]bool{}
	if p.app == nil {
		return existing, active
	}
	for _, s := range p.app.Sessions {
		existing[s.ID] = true
		if !s.Archived {
			active[s.ID] = true
		}
	}
	return existing, active
}

func (p *Plugin) snapshotStartupOnUI() (existing map[string]bool, active map[string]bool, currentID string) {
	existing, active = p.snapshotSessionsOnUI()
	if p.app != nil {
		currentID = strings.TrimSpace(p.app.CurrentID)
	}
	return existing, active, currentID
}

func (p *Plugin) menuAnchorForLocked(slotKey string) *ui.Handle {
	if p.composer.menuAnchors == nil {
		p.composer.menuAnchors = map[string]*ui.Handle{}
	}
	h, ok := p.composer.menuAnchors[slotKey]
	if !ok || h == nil {
		h = &ui.Handle{}
		p.composer.menuAnchors[slotKey] = h
	}
	return h
}
