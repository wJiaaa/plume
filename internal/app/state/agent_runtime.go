// agent_runtime.go 定义后台并发运行时域 Runtime、UIDispatcher 跨线程安全派发与四步优雅关停序。
package state

import (
	"context"
	"log"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"plume/internal/core/agent"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace/filechanges"
	"plume/internal/core/workspace/scratch"
	"plume/internal/infra/storage/actor"
	storageprefs "plume/internal/infra/storage/prefs"
)

// RuntimeConfig 是主线程单向发布给后台协程的只读配置快照，作为两域之间唯一的运行期热读配置通道。
type RuntimeConfig struct {
	RetryPolicy              llm.RetryPolicy
	pluginEnabled            map[string]bool
	pluginExternalMCPGranted map[string]bool
	pluginToolsPinned        map[string]bool
	nativeUIDisabled         bool
	spawnOffersDisabled      bool
	spawnDismissedIDs        []string
	sideChatDefaultModel     string
	imageModel               string
}

// IsPluginEnabled 查询配置快照中指定插件的显式启停状态；未显式记录时回退到 defaultEnabled。
func (c RuntimeConfig) IsPluginEnabled(id string, defaultEnabled bool) bool {
	if enabled, ok := c.pluginEnabled[strings.TrimSpace(id)]; ok {
		return enabled
	}
	return defaultEnabled
}

// IsPluginExternalMCPGranted 查询配置快照中指定插件是否已持久化外部托管 MCP 显式授权。
func (c RuntimeConfig) IsPluginExternalMCPGranted(id string) bool {
	return c.pluginExternalMCPGranted[strings.TrimSpace(id)]
}

// IsPluginToolsPinned 查询配置快照中指定外部插件是否已开启工具常驻直曝。
func (c RuntimeConfig) IsPluginToolsPinned(id string) bool {
	return c.pluginToolsPinned[strings.TrimSpace(id)]
}

// IsSpawnOffersEnabled 查询配置快照中是否启用「另开会话前先问我」（零值缺省开启）。
func (c RuntimeConfig) IsSpawnOffersEnabled() bool {
	return !c.spawnOffersDisabled
}

// SpawnDismissedProposalIDs 返回配置快照中已忽略建议卡 ID 列表的独立拷贝，防止调用方篡改快照。
func (c RuntimeConfig) SpawnDismissedProposalIDs() []string {
	return slices.Clone(c.spawnDismissedIDs)
}

// SideChatDefaultModel 返回配置快照中的侧边聊天默认模型 ID（空串表示跟随当前主会话）。
func (c RuntimeConfig) SideChatDefaultModel() string {
	return c.sideChatDefaultModel
}

// ImageModel 返回配置快照中的全局默认生图模型 ID（空串表示未显式指定）。
func (c RuntimeConfig) ImageModel() string {
	return c.imageModel
}

// RuntimeOptions 描述 NewRuntime 构造期所需的持久化存储与回调配置。
type RuntimeOptions struct {
	DataDir         string
	Store           *session.Store
	Dispatch        func(fn func())
	TrashItem       func(string) error
	OnPrefsWriteErr func(error)
	InitialConfig   RuntimeConfig
}

// PopoutFocusTracker 无锁追踪当前处于聚焦状态的独立弹出窗口集合，供后台协程与跨线程安全查询（零 Mutex）。
type PopoutFocusTracker struct {
	focused sync.Map
	count   atomic.Int32
}

// SetFocused 幂等更新指定独立窗口句柄的聚焦状态并维护原子计数。
func (t *PopoutFocusTracker) SetFocused(key any, focused bool) {
	if t == nil || key == nil {
		return
	}
	if focused {
		if _, loaded := t.focused.LoadOrStore(key, struct{}{}); !loaded {
			t.count.Add(1)
		}
		return
	}
	if _, loaded := t.focused.LoadAndDelete(key); loaded {
		t.count.Add(-1)
	}
}

// HasFocused 无锁报告当前是否存在任意聚焦中的独立弹出窗口。
func (t *PopoutFocusTracker) HasFocused() bool {
	return t != nil && t.count.Load() > 0
}

type pendingDispatch struct {
	fn, onDrop func()
}

// UIDispatcher 独占管理后台协程向 UI 主线程的安全派发、启动 FIFO 缓冲、停机唤醒与独立窗聚焦追踪。
// 内部仅持有一把短临界区互斥锁 dispatchMu，严禁在持锁状态下调用外部回调函数。
type UIDispatcher struct {
	PopoutFocus *PopoutFocusTracker

	lifeCtx    context.Context
	dispatchMu sync.Mutex
	dispatch   func(fn func())
	pending    []pendingDispatch
	asyncUI    bool
	closed     bool
	closedCh   chan struct{}
}

const maxPendingStartupDispatches = 256

// NewUIDispatcher 构造 UI 主线程派发子句柄并初始化独立的 PopoutFocus 追踪器。
func NewUIDispatcher(lifeCtx context.Context, dispatch func(fn func())) *UIDispatcher {
	return &UIDispatcher{
		PopoutFocus: &PopoutFocusTracker{},
		lifeCtx:     lifeCtx,
		dispatch:    dispatch,
		asyncUI:     dispatch != nil,
		closedCh:    make(chan struct{}),
	}
}

// ExpectAsyncDispatch 声明当前生命周期处于生产异步 UI 模式：
// 在 BindDispatch 绑定真窗口前，PostUI 与 CallUI 均进入启动 FIFO 缓冲，绝不在后台线程内联执行。
func (u *UIDispatcher) ExpectAsyncDispatch() {
	if u == nil {
		return
	}
	u.dispatchMu.Lock()
	if !u.closed {
		u.asyncUI = true
	}
	u.dispatchMu.Unlock()
}

// BindDispatch 绑定（或解绑）主线程 UI 调度函数；首次绑定非空调度器时按 FIFO 冲刷启动期缓冲回调。
func (u *UIDispatcher) BindDispatch(fn func(fn func())) {
	if u == nil {
		return
	}
	u.dispatchMu.Lock()
	if u.closed {
		u.dispatchMu.Unlock()
		return
	}
	u.dispatch = fn
	if fn != nil {
		u.asyncUI = true
	}
	var queued []pendingDispatch
	if fn != nil && len(u.pending) > 0 {
		queued = u.pending
		u.pending = nil
	}
	u.dispatchMu.Unlock()
	for _, item := range queued {
		fn(item.fn)
	}
}

// HasDispatch 报告当前是否已绑定活跃的 UI 主线程调度器且尚未关停。
func (u *UIDispatcher) HasDispatch() bool {
	if u == nil {
		return false
	}
	u.dispatchMu.Lock()
	ok := !u.closed && u.dispatch != nil
	u.dispatchMu.Unlock()
	return ok
}

// IsAsyncUI 报告当前生命周期是否处于异步 UI 模式（包括 ExpectAsyncDispatch 启动期与 Close 关停后）。
// 仅未启用异步调度的无头单测返回 false，供调用方区分“可安全同步内联”与“禁止后台内联写 UI 状态”。
func (u *UIDispatcher) IsAsyncUI() bool {
	if u == nil {
		return false
	}
	u.dispatchMu.Lock()
	ok := u.asyncUI || u.dispatch != nil
	u.dispatchMu.Unlock()
	return ok
}

// AcceptsDispatch 报告当前是否处于未关停的异步 UI 派发态（已绑定主窗或启动 FIFO 缓冲期）。
func (u *UIDispatcher) AcceptsDispatch() bool {
	if u == nil {
		return false
	}
	u.dispatchMu.Lock()
	ok := !u.closed && (u.asyncUI || u.dispatch != nil)
	u.dispatchMu.Unlock()
	return ok
}

// DispatchFn 在已绑定主线程调度器时返回 u.Dispatch，未绑定（如无头单测）时返回 nil。
func (u *UIDispatcher) DispatchFn() func(func()) {
	if !u.HasDispatch() {
		return nil
	}
	return u.Dispatch
}

// Closed 返回在 UIDispatcher.Close 关停时关闭的只读通道；未初始化时返回 nil。
func (u *UIDispatcher) Closed() <-chan struct{} {
	if u == nil {
		return nil
	}
	return u.closedCh
}

func (u *UIDispatcher) enqueuePendingLocked(item pendingDispatch) func() {
	if len(u.pending) >= maxPendingStartupDispatches {
		evicted := u.pending[0]
		copy(u.pending, u.pending[1:])
		u.pending[len(u.pending)-1] = item
		return evicted.onDrop
	}
	u.pending = append(u.pending, item)
	return nil
}

func (u *UIDispatcher) dispatchOrBuffer(fn func(), allowInline bool) {
	u.dispatchMu.Lock()
	if u.closed {
		u.dispatchMu.Unlock()
		return
	}
	d := u.dispatch
	if d == nil {
		if !allowInline || u.asyncUI {
			onDrop := u.enqueuePendingLocked(pendingDispatch{fn: fn})
			u.dispatchMu.Unlock()
			if onDrop != nil {
				onDrop()
			}
			return
		}
		u.dispatchMu.Unlock()
		fn()
		return
	}
	u.dispatchMu.Unlock()
	d(fn)
}

// Dispatch 将回调安全投递至 UI 主线程执行：启动未绑定时入 FIFO 缓冲，关停后安全忽略。
func (u *UIDispatcher) Dispatch(fn func()) {
	if u == nil || fn == nil {
		return
	}
	u.dispatchOrBuffer(fn, false)
}

// PostUI 将回调投递至 UI 主线程执行：异步模式下绝不在后台线程内联执行；未启用异步调度的无头单测可同步内联。
func (u *UIDispatcher) PostUI(fn func()) {
	if fn == nil {
		return
	}
	if u == nil {
		fn()
		return
	}
	u.dispatchOrBuffer(fn, true)
}

// CallUI 供后台协程在 UI 主线程同步执行 fn 并等待完成；若 ctx、lifeCtx 取消或派发器关闭则立即返回 false 且保证 fn 永不迟发执行。
func (u *UIDispatcher) CallUI(ctx context.Context, fn func()) bool {
	if u == nil {
		return callUIInline(ctx, nil, fn)
	}
	return u.callUIWithLife(ctx, u.lifeCtx, fn)
}

func callUIInline(ctx, lifeCtx context.Context, fn func()) bool {
	if fn == nil || (ctx != nil && ctx.Err() != nil) || (lifeCtx != nil && lifeCtx.Err() != nil) {
		return false
	}
	fn()
	return true
}

func isClosedCh(ch <-chan struct{}) bool {
	if ch == nil {
		return false
	}
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

func (u *UIDispatcher) callUIWithLife(ctx, lifeCtx context.Context, fn func()) bool {
	if u == nil {
		return callUIInline(ctx, lifeCtx, fn)
	}
	if lifeCtx == nil {
		lifeCtx = u.lifeCtx
	}
	if fn == nil || (ctx != nil && ctx.Err() != nil) || (lifeCtx != nil && lifeCtx.Err() != nil) {
		return false
	}
	u.dispatchMu.Lock()
	if u.closed {
		u.dispatchMu.Unlock()
		return false
	}
	d := u.dispatch
	if d == nil && !u.asyncUI {
		u.dispatchMu.Unlock()
		fn()
		return true
	}
	done := make(chan struct{})
	var execState atomic.Int32 // 0=pending, 1=running, 2=canceled/dropped
	wrapped := func() {
		// 因为主线程可能在后台协程从 select 唤醒前就消费该回调，所以执行前必须先核对全部三个中断源，
		// 避免已取消或派发器已关闭的 CallUI 闭包在唤醒窗口内迟发执行。
		if (ctx != nil && ctx.Err() != nil) || (lifeCtx != nil && lifeCtx.Err() != nil) || isClosedCh(u.closedCh) {
			if execState.CompareAndSwap(0, 2) {
				close(done)
			}
			return
		}
		if !execState.CompareAndSwap(0, 1) {
			return
		}
		defer close(done)
		fn()
	}
	// 因为启动队列满额淘汰时 wrapped 永不执行，所以 onDrop 与 wrapped 共享唯一一次 close(done) 权。
	onDrop := func() {
		if execState.CompareAndSwap(0, 2) {
			close(done)
		}
	}
	if d == nil {
		evictedDrop := u.enqueuePendingLocked(pendingDispatch{fn: wrapped, onDrop: onDrop})
		u.dispatchMu.Unlock()
		if evictedDrop != nil {
			evictedDrop()
		}
	} else {
		u.dispatchMu.Unlock()
		d(wrapped)
	}
	var ctxDone, lifeDone <-chan struct{}
	if ctx != nil {
		ctxDone = ctx.Done()
	}
	if lifeCtx != nil {
		lifeDone = lifeCtx.Done()
	}
	select {
	case <-done:
		return execState.Load() == 1
	case <-ctxDone:
	case <-lifeDone:
	case <-u.closedCh:
	}
	if execState.CompareAndSwap(0, 2) {
		return false
	}
	<-done
	return execState.Load() == 1
}

// Close 幂等封闭派发器并立即关闭 closedCh 唤醒全部阻塞中的 CallUI 返回 false。
func (u *UIDispatcher) Close() {
	if u == nil {
		return
	}
	u.dispatchMu.Lock()
	if u.closed {
		u.dispatchMu.Unlock()
		return
	}
	u.closed = true
	u.dispatch = nil
	u.pending = nil
	if u.closedCh != nil {
		close(u.closedCh)
	}
	u.dispatchMu.Unlock()
}

// Runtime 是后台并发执行域的唯一宿主句柄，由 UI、Data、Collab、Ext 四大只读子域句柄组成。
// 所有子域句柄在 NewRuntime 构造期一次性就绪且指针拓扑不可变；后台协程回写 UI 状态必须经 Dispatch 回到主线程。
type Runtime struct {
	UI     *UIDispatcher
	Data   *DataHub
	Collab *CollabHub
	Ext    *ExtensionHub

	LifeCtx    context.Context
	LifeCancel context.CancelFunc
	Agent      *agent.Kernel

	config           atomic.Pointer[RuntimeConfig]
	currentSessionID atomic.Value
	turns            turnTracker
	uiOnce           sync.Once
	closeOnce        sync.Once
	// 关闭回调归 Runtime 所有，与 UI 封闭共用 UI.dispatchMu，回调始终在锁外执行。
	closing        bool
	closeCallbacks []*runtimeCloseCallback
}

type runtimeCloseCallback struct{ fn func() }

func (r *Runtime) ensureUI() *UIDispatcher {
	if r == nil {
		return nil
	}
	if r.UI != nil {
		return r.UI
	}
	r.uiOnce.Do(func() {
		if r.UI == nil {
			r.UI = NewUIDispatcher(r.LifeCtx, nil)
		}
	})
	return r.UI
}

// NewRuntime 一次性创建并初始化 UI 派发器、数据写队列、协作协调器与扩展子域句柄。
func NewRuntime(opts RuntimeOptions) *Runtime {
	lifeCtx, cancelLife := context.WithCancelCause(context.Background())
	lifeCancel := func() { cancelLife(agent.ErrTurnInterrupted) }

	data := &DataHub{
		DataDir:       opts.DataDir,
		Store:         opts.Store,
		NativeUIDiags: agent.NewNativeUIDiagnostics(),
		AlwaysAllow:   agent.NewAlwaysAllowStore(opts.DataDir),
		PrefsWriter:   storageprefs.NewWriter(opts.DataDir, opts.OnPrefsWriteErr),
		DBWriter:      actor.NewSerialQueue(),
		ProjectWriter: actor.NewSerialQueue(),
		GroupWriter:   actor.NewSerialQueue(),
		PromptPresets: prompt.NewPresetStore(opts.DataDir, opts.TrashItem),
		ScratchMgr:    scratch.NewManager(opts.DataDir),
		FileChanges:   filechanges.NewManager(opts.DataDir),
	}
	if opts.Store != nil && opts.DataDir != "" {
		store := opts.Store
		mediaDir := llm.MediaRoot(opts.DataDir)
		data.MediaGC = actor.NewLatestWorker[map[string]bool](func(keep map[string]bool) {
			if _, err := store.GarbageCollectMedia(context.Background(), mediaDir, keep); err != nil {
				log.Printf("plume: media gc failed: %v", err)
			}
		})
	}

	r := &Runtime{
		UI:         NewUIDispatcher(lifeCtx, opts.Dispatch),
		Data:       data,
		Collab:     NewCollabHub(opts.DataDir),
		Ext:        &ExtensionHub{},
		LifeCtx:    lifeCtx,
		LifeCancel: lifeCancel,
	}
	if opts.Store != nil && r.Collab != nil && r.Collab.Coordinator != nil {
		r.Collab.SetStore(opts.Store)
	}
	cfg := opts.InitialConfig
	if cfg.RetryPolicy == (llm.RetryPolicy{}) {
		cfg.RetryPolicy = llm.DefaultRetryPolicy()
	}
	r.PublishConfig(cfg)
	return r
}

// Close 按固定四步优雅关停序幂等回收后台运行时：
//  1. 封闭 UIDispatcher 并唤醒所有阻塞中的 CallUI，随后在锁外同步释放运行时订阅；
//  2. 取消 LifeCtx、执行 onBeforeWait 并限时等待活跃 Turn 协程收敛；
//  3. 执行 onAfterWait，关停 Collab 协作协调器与 Ext 外部/内置插件宿主进程树及后台任务；
//  4. 按依赖逆序排空并关闭 Data 的 MediaGC / DBWriter / ProjectWriter / PrefsWriter / Diagnostics / Sessions 草稿队列。
func (r *Runtime) Close(waitTimeout time.Duration, onBeforeWait func(), onAfterWait func()) {
	if r == nil {
		return
	}
	r.closeOnce.Do(func() {
		// Step 1: 先唤醒全部阻塞 CallUI，再释放订阅，避免解绑等待已停泵的 UI。
		if r.UI != nil {
			r.UI.Close()
		}
		r.releaseCloseCallbacks()

		// Step 2: 封闭新任务登记入口、取消全局生命周期上下文并限时等待在途 Turn 收敛。
		// 因为插件宿主在 Step 3 才关停，所以必须在等待前原子关闭 turnTracker 闸门，防止迟到回调并发 Spawn/TrackTurn 引发竞态。
		r.turns.beginClose()
		if r.LifeCancel != nil {
			r.LifeCancel()
		}
		if onBeforeWait != nil {
			onBeforeWait()
		}
		if waitTimeout <= 0 {
			waitTimeout = 2 * time.Second
		}
		r.turns.wait(waitTimeout)

		// Step 3: 关停协作中枢与外部/内置插件宿主进程树及后台扩展子系统。
		if onAfterWait != nil {
			onAfterWait()
		}
		if r.Collab != nil {
			r.Collab.Close()
		}
		if r.Ext != nil {
			// 为应用退出事件（2s）+ 外部插件关闭预算（4.5s）及扩展收尾留足总预算，避免提前截断 ShutdownGrace=2s。
			shutCtx, shutCancel := context.WithTimeout(context.Background(), 6500*time.Millisecond)
			r.Ext.Close(shutCtx)
			shutCancel()
		}

		// Step 4: 按依赖逆序排空并关闭媒体清理、写盘队列、诊断库与会话草稿队列。
		if r.Data != nil {
			r.Data.Close()
		}
	})
}

// ExpectAsyncDispatch 委托至 UI 派发子句柄，声明生产异步 UI 生命周期。
func (r *Runtime) ExpectAsyncDispatch() {
	if u := r.ensureUI(); u != nil {
		u.ExpectAsyncDispatch()
	}
}

// BindDispatch 委托至 UI 派发子句柄绑定（或解绑）主线程调度函数并 FIFO 回放启动期缓冲回调。
func (r *Runtime) BindDispatch(fn func(fn func())) {
	if u := r.ensureUI(); u != nil {
		u.BindDispatch(fn)
	}
}

// HasDispatch 委托至 UI 派发子句柄报告当前是否已绑定活跃调度器且未关停。
func (r *Runtime) HasDispatch() bool {
	return r != nil && r.UI != nil && r.UI.HasDispatch()
}

// IsAsyncUI 委托至 UI 派发子句柄报告当前是否处于异步 UI 生命周期（含启动缓冲期与关停后）。
func (r *Runtime) IsAsyncUI() bool {
	return r != nil && r.UI != nil && r.UI.IsAsyncUI()
}

// AcceptsDispatch 委托至 UI 派发子句柄报告当前是否可接收异步 UI 派发（已绑定或启动 FIFO 缓冲且未关停）。
func (r *Runtime) AcceptsDispatch() bool {
	return r != nil && r.UI != nil && r.UI.AcceptsDispatch()
}

// DispatchFn 在已绑定主线程调度器时返回 r.Dispatch，未绑定时返回 nil 供无头测试走同步内联路径。
func (r *Runtime) DispatchFn() func(func()) {
	if !r.HasDispatch() {
		return nil
	}
	return r.Dispatch
}

// Dispatch 委托至 UI 派发子句柄将回调投递至 UI 主线程。
func (r *Runtime) Dispatch(fn func()) {
	if u := r.ensureUI(); u != nil {
		u.Dispatch(fn)
	}
}

// PostUI 委托至 UI 派发子句柄安全投递回调；r 为 nil 时同步内联执行以兼容轻量无头单测。
func (r *Runtime) PostUI(fn func()) {
	if fn == nil {
		return
	}
	if r == nil {
		fn()
		return
	}
	r.ensureUI().PostUI(fn)
}

// LifeContext 返回运行时全局生命周期上下文；r 或 r.LifeCtx 为 nil 时回退 context.Background()。
func (r *Runtime) LifeContext() context.Context {
	if r != nil && r.LifeCtx != nil {
		return r.LifeCtx
	}
	return context.Background()
}

// CallUI 委托至 UI 派发子句柄在主线程同步执行 fn，同时实时遵循 r.LifeCtx 取消状态。
func (r *Runtime) CallUI(ctx context.Context, fn func()) bool {
	if r == nil {
		return callUIInline(ctx, nil, fn)
	}
	return r.ensureUI().callUIWithLife(ctx, r.LifeCtx, fn)
}

// BlockProjectSave 在启动加载 projects.json 失败且原文件未隔离时阻断后续写盘。
func (d *DataHub) BlockProjectSave(err error) {
	if d != nil && err != nil {
		d.projectSaveBlockedErr.Store(&err)
	}
}

// ProjectSaveBlockedErr 返回阻断 projects.json 写盘的加载错误，未阻断时返回 nil。
func (d *DataHub) ProjectSaveBlockedErr() error {
	if d != nil {
		if p := d.projectSaveBlockedErr.Load(); p != nil {
			return *p
		}
	}
	return nil
}

// BlockGroupSave 在启动加载 session_groups.json 失败且原文件未隔离时阻断后续写盘。
func (d *DataHub) BlockGroupSave(err error) {
	if d != nil && err != nil {
		d.groupSaveBlockedErr.Store(&err)
	}
}

// GroupSaveBlockedErr 返回阻断 session_groups.json 写盘的加载错误，未阻断时返回 nil。
func (d *DataHub) GroupSaveBlockedErr() error {
	if d != nil {
		if p := d.groupSaveBlockedErr.Load(); p != nil {
			return *p
		}
	}
	return nil
}
