// plugin.go 定义内置插件 plume.worktree 的主结构体、Manifest、启停生命周期与显式 Host 契约。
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
	"plume/internal/core/session"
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
	_ stateplugins.DeleteNoteContributor      = (*Plugin)(nil)
	_ stateplugins.ComposerChipContributor    = (*Plugin)(nil)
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
	rootInput     ui.Element
	keepInput     ui.Element
	rootFocused   bool
	keepFocused   bool
	deleteConfirm *wt.ManagedWorktree
}

type composerMenuNote struct {
	sessionID string
	tone      string // "ok" | "warn"
	text      string
	archive   bool
}

type composerBusyOp struct {
	sessionID string
	kind      string // "merge" | "sync" | "abort"
}

type composerUIState struct {
	menuOpen      bool
	menuSessionID string
	menuSlotKey   string
	menuAnchors   map[string]*ui.Element
	menuNote      *composerMenuNote
	failOpen      bool
	failSessionID string
	failSlotKey   string
	failAnchors   map[string]*ui.Element
}

// Host 定义工作树内置插件对主壳层的显式回调依赖。
type Host struct {
	ApplyComposerDraft    func(sessionID, text string, appendMode bool, attachPaths []string)
	OnWorkspaceChanged    func()
	OpenSession           func(sessionID string)
	RefreshGitStatusFor   func(cwd string, force bool)
	ReplaceSessionSummary func(sum session.Summary)
	RunWorktreeInit       func(ctx context.Context, req corescripts.WorktreeInitRequest) (corescripts.WorktreeInitOutcome, error)
	SetSessionArchived    func(sessionID string, archived bool)
	SubmitComposer        func(raw string, later bool, setText func(string))
}

func (h *Host) orEmpty() *Host {
	if h == nil {
		return &Host{}
	}
	return h
}

type wtHostRef struct {
	host stateplugins.HostContext
}

type wtProjectSnapshots struct {
	enabled map[string]bool
	roots   map[string]string
	runInit func(context.Context, corescripts.WorktreeInitRequest) (corescripts.WorktreeInitOutcome, error)
}

// Plugin 是 plume.worktree 内置插件的 L3 原生宿主适配器。
type Plugin struct {
	app         *state.App
	shellHost   *Host
	engine      *wt.Engine
	enabled     atomic.Bool
	loadingList atomic.Bool
	cleaning    atomic.Bool

	host     atomic.Pointer[wtHostRef]
	snaps    atomic.Pointer[map[string]sessionSnapshot]
	probing  sync.Map // sessionID -> struct{}
	managed  atomic.Pointer[[]wt.ManagedWorktree]
	cfg      atomic.Pointer[wt.Config]
	picks    atomic.Pointer[map[string]bool]
	projSnap atomic.Pointer[wtProjectSnapshots]
	busyOp   atomic.Pointer[composerBusyOp]

	// 以下为 UI 主线程独占状态（零锁）。
	settings    settingsUIState
	composer    composerUIState
	uiMounted   atomic.Bool
	uiRev       *ui.Signal[uint64]
	menuRev     *ui.Signal[uint64]
	overlayRev  *ui.Signal[uint64]
	settingsRev *ui.Signal[uint64]

	revealFn func(path string)
}

// New 构造绑定共享应用内核的 plume.worktree 内置插件实例。
func New(a *state.App, h *Host) *Plugin {
	dataDir := ""
	if a != nil {
		dataDir = a.DataDir
	}
	eng := wt.NewEngine(dataDir)
	cfg, _ := eng.Config()
	sh := h.orEmpty()
	p := &Plugin{
		app:       a,
		shellHost: sh,
		engine:    eng,
		composer: composerUIState{
			menuAnchors: map[string]*ui.Element{},
			failAnchors: map[string]*ui.Element{},
		},
		revealFn: func(path string) { mygo.Shell.ShowItemInFolder(path) },
	}
	cfgCopy := cfg
	p.cfg.Store(&cfgCopy)
	emptySnaps := map[string]sessionSnapshot{}
	p.snaps.Store(&emptySnaps)
	emptyPicks := map[string]bool{}
	p.picks.Store(&emptyPicks)
	p.projSnap.Store(&wtProjectSnapshots{
		enabled: map[string]bool{},
		roots:   map[string]string{},
		runInit: sh.RunWorktreeInit,
	})
	return p
}

func (p *Plugin) currentHost() stateplugins.HostContext {
	if ref := p.host.Load(); ref != nil {
		return ref.host
	}
	return nil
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

// SessionDeleteNote 实现 stateplugins.DeleteNoteContributor，在删除会话前探测未提交文件与未合并提交风险。
func (p *Plugin) SessionDeleteNote(sessionID string) (stateplugins.SessionDeleteNote, bool) {
	if p == nil {
		return stateplugins.SessionDeleteNote{}, false
	}
	uncommitted, unmerged, branch, ok := p.WorktreeDeleteWarning(sessionID)
	if !ok {
		return stateplugins.SessionDeleteNote{}, false
	}
	var parts []string
	if len(uncommitted) > 0 {
		parts = append(parts, locales.WtDeleteWarnUncommitted(len(uncommitted)))
	}
	if unmerged > 0 {
		parts = append(parts, locales.WtDeleteWarnUnmerged(branch, unmerged))
	}
	return stateplugins.SessionDeleteNote{
		PluginID:    PluginID,
		Title:       locales.WtDeleteWarnTitle(branch),
		Detail:      strings.Join(parts, " "),
		Branch:      branch,
		Uncommitted: uncommitted,
		Unmerged:    unmerged,
	}, true
}

// BuildComposerChips 实现 stateplugins.ComposerChipContributor，在输入框工具区渲染工作树状态签。
func (p *Plugin) BuildComposerChips(pal theme.Palette, sessionID string) {
	if p == nil {
		return
	}
	p.BuildWorktreeComposerBar(pal, sessionID)
}

// Activate 激活插件：加载配置与会话映射、启动后台孤儿清理与按需自动清理。
func (p *Plugin) Activate(ctx stateplugins.HostContext) error {
	p.host.Store(&wtHostRef{host: ctx})
	if ctx != nil && strings.TrimSpace(ctx.DataDir()) != "" && (p.engine == nil || filepath.Clean(p.engine.Store().ConfigPath()) == filepath.Join("worktrees", "worktree.json")) {
		p.engine = wt.NewEngine(ctx.DataDir())
	}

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
	oldHost := p.host.Swap(nil)

	p.ResetSettingsOverlays()
	p.composer.menuOpen = false
	p.composer.menuSessionID = ""
	p.composer.menuSlotKey = ""
	p.composer.menuNote = nil
	clear(p.composer.menuAnchors)
	p.composer.failOpen = false
	p.composer.failSessionID = ""
	p.composer.failSlotKey = ""
	clear(p.composer.failAnchors)
	emptyPicks := map[string]bool{}
	p.picks.Store(&emptyPicks)

	if oldHost != nil && oldHost.host != nil {
		oldHost.host.RequestRepaint()
	}
	if p.uiMounted.Load() {
		p.notifyAllUI()
	}
	p.uiMounted.Store(false)
	return nil
}

func (p *Plugin) lifeContext() context.Context {
	if host := p.currentHost(); host != nil && host.Context() != nil {
		return host.Context()
	}
	if p.app != nil && p.app.RT != nil && p.app.RT.LifeCtx != nil {
		return p.app.RT.LifeCtx
	}
	return context.Background()
}

func (p *Plugin) runUI(fn func()) {
	if fn == nil {
		return
	}
	if p.app != nil {
		p.app.RT.PostUI(fn)
		return
	}
	fn()
}

func (p *Plugin) requestRepaint() {
	if host := p.currentHost(); host != nil {
		host.RequestRepaint()
	}
	if p.uiMounted.Load() && p.app != nil && p.app.RT != nil && p.app.RT.HasDispatch() {
		p.app.RT.PostUI(p.notifyAllUI)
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

// readOnUI 将共享 UI 状态采样经 Runtime.CallUI 投递到主线程执行并同步等待结果（受 ctx 与 300ms 超时保护），
// 超时/取消返回 false 后由 CallUI 原子状态机保证迟到闭包绝不再执行 fn，消除迟到写 Data Race。
func (p *Plugin) readOnUI(ctx context.Context, fn func()) bool {
	if fn == nil {
		return false
	}
	if p.app == nil {
		fn()
		return true
	}
	base := ctx
	if base == nil {
		base = context.Background()
	}
	tCtx, cancel := context.WithTimeout(base, 300*time.Millisecond)
	defer cancel()
	return p.app.RT.CallUI(tCtx, fn)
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
