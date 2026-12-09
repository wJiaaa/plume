// agent_runtime.go 定义后台并发运行时域 Runtime 与主线程工作流/诊断/扩展界面状态 AgentRuntimeState。
package state

import (
	"context"
	"log"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	envreg "plume/internal/app/state/environment/registry"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/prefs"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/agent/guard"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/agent/runtime/bgjobs"
	corediag "plume/internal/core/agent/runtime/diagnostics"
	"plume/internal/core/agent/runtime/wakeups"
	toolsext "plume/internal/core/agent/tools/ext"
	"plume/internal/core/commands/market"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace"
	"plume/internal/core/workspace/filechanges"
	corescripts "plume/internal/core/workspace/project/scripts"
	"plume/internal/core/workspace/scratch"
	"plume/internal/infra/storage/actor"
	storageprefs "plume/internal/infra/storage/prefs"
)

// WorkspaceScope / PersonalizationPrefs / RailNav* 转发自底层契约包，便于垂直业务域统一经 state 引用。
type WorkspaceScope = workspace.Scope
type PersonalizationPrefs = prefs.PersonalizationPrefs
type RailNavSlot = stateplugins.RailNavSlot
type RailNavPlacement = stateplugins.RailNavPlacement

const (
	RailNavSlotTopBar       = stateplugins.RailNavSlotTopBar
	RailNavSlotShortcutList = stateplugins.RailNavSlotShortcutList

	RailNavPlacementAny          = stateplugins.RailNavPlacementAny
	RailNavPlacementTopBar       = stateplugins.RailNavPlacementTopBar
	RailNavPlacementShortcutList = stateplugins.RailNavPlacementShortcutList
)

var NormalizedRailNavPlacement, EffectiveRailNavDefaultSlot = stateplugins.NormalizedRailNavPlacement, stateplugins.EffectiveRailNavDefaultSlot

// RuntimeConfig 是主线程单向发布给后台协程的只读配置快照，作为两域之间唯一的运行期热读配置通道。
type RuntimeConfig struct{ RetryPolicy llm.RetryPolicy }

// RuntimeOptions 描述 NewRuntime 构造期所需的持久化存储与回调配置。
type RuntimeOptions struct {
	DataDir         string
	Store           *session.Store
	Dispatch        func(fn func())
	TrashItem       func(string) error
	OnPrefsWriteErr func(error)
	InitialConfig   RuntimeConfig
}

// Runtime 是后台并发执行域的唯一宿主句柄。
// 所有并发服务与串行落盘器在 NewRuntime 构造期一次性就绪且指针拓扑不可变；
// 后台协程仅持有 *Runtime 与主线程拍好的值快照，回写 UI 状态必须经 Dispatch 回到主线程。
type Runtime struct {
	DataDir       string
	LifeCtx       context.Context
	LifeCancel    context.CancelFunc
	Store         *session.Store
	Agent         *agent.Kernel
	AlwaysAllow   *agent.AlwaysAllowStore
	PrefsWriter   *storageprefs.Writer
	DBWriter      *actor.SerialQueue
	ProjectWriter *actor.SerialQueue
	MediaGC       *actor.LatestWorker[map[string]bool]

	PromptPresets  *prompt.PresetStore
	ScratchMgr     *scratch.Manager
	FileChanges    *filechanges.Manager
	ApprovalClaims *statewf.ApprovalClaims
	CollabHub      *delivery.CollabHub
	TurnCauses     *delivery.CauseTracker
	LetterLedger   *delivery.LetterLedger
	SpawnedReports *delivery.SpawnedReportTracker
	ChildTasks     *delivery.ChildTaskTracker
	PeerPacer      *guard.PeerPacer
	Waiters        guard.PendingWaiters
	Plugins        *stateplugins.Registry

	// Phase 5/6 后台运行时引擎（主线程初始化后只读指针）
	BgJobs             *bgjobs.Manager
	Wakeups            *wakeups.Manager
	Diagnostics        *corediag.Store
	Scripts            *corescripts.Store
	WorktreeInit       corescripts.WorktreeInitRunner
	TermExec           bgjobs.TerminalExecutor
	EnvRegistry        *envreg.Registry
	ExtBundle          *toolsext.Bundle
	MarketClient       *market.Client
	MarketStore        *market.Store
	MarketAutoUpdater  *market.AutoUpdater
	IsStewardActiveFn  func() bool
	OnSessionTruncated func(sessionID string)
	OnSessionForked    func(sourceSessionID, forkedSessionID string)
	dispatchMu         sync.Mutex
	dispatch           func(fn func())
	pendingDispatch    []func()
	asyncUI            bool
	dispatchClosed     bool
	closedCh           chan struct{}
	config             atomic.Pointer[RuntimeConfig]
	currentSessionID   atomic.Value
	turnWG             sync.WaitGroup
	closeOnce          sync.Once
}

const maxPendingStartupDispatches = 256

// NewRuntime 一次性创建并初始化全部后台并发服务、协作中枢与串行落盘队列。
func NewRuntime(opts RuntimeOptions) *Runtime {
	lifeCtx, lifeCancel := context.WithCancel(context.Background())
	ledger := delivery.NewLetterLedger()
	childTasks := delivery.NewChildTaskTracker()

	r := &Runtime{
		DataDir:        opts.DataDir,
		LifeCtx:        lifeCtx,
		LifeCancel:     lifeCancel,
		Store:          opts.Store,
		AlwaysAllow:    agent.NewAlwaysAllowStore(opts.DataDir),
		PrefsWriter:    storageprefs.NewWriter(opts.DataDir, opts.OnPrefsWriteErr),
		DBWriter:       actor.NewSerialQueue(),
		ProjectWriter:  actor.NewSerialQueue(),
		PromptPresets:  prompt.NewPresetStore(opts.DataDir, opts.TrashItem),
		ScratchMgr:     scratch.NewManager(opts.DataDir),
		FileChanges:    filechanges.NewManager(opts.DataDir),
		ApprovalClaims: statewf.NewApprovalClaims(),
		TurnCauses:     delivery.NewCauseTracker(),
		LetterLedger:   ledger,
		SpawnedReports: delivery.NewSpawnedReportTracker(),
		ChildTasks:     childTasks,
		CollabHub:      delivery.NewCollabHub(delivery.CollabHubOptions{Ledger: ledger}),
		PeerPacer:      guard.NewPeerPacer(),
		Waiters:        childTasks,
		dispatch:       opts.Dispatch,
		asyncUI:        opts.Dispatch != nil,
		closedCh:       make(chan struct{}),
	}
	if opts.Store != nil && opts.DataDir != "" {
		store := opts.Store
		mediaDir := filepath.Join(opts.DataDir, "session-media")
		r.MediaGC = actor.NewLatestWorker[map[string]bool](func(keep map[string]bool) {
			if _, err := store.GarbageCollectMedia(context.Background(), mediaDir, keep); err != nil {
				log.Printf("plume: media gc failed: %v", err)
			}
		})
	}
	cfg := opts.InitialConfig
	if cfg.RetryPolicy == (llm.RetryPolicy{}) {
		cfg.RetryPolicy = llm.DefaultRetryPolicy()
	}
	r.PublishConfig(cfg)
	return r
}

// ExpectAsyncDispatch 声明当前 Runtime 处于生产异步 UI 生命周期：
// 在 BindDispatch 绑定真窗口前，PostUI 与 CallUI 均进入启动 FIFO 缓冲，绝不在后台线程内联执行。
func (r *Runtime) ExpectAsyncDispatch() {
	if r == nil {
		return
	}
	r.dispatchMu.Lock()
	if !r.dispatchClosed {
		r.asyncUI = true
	}
	r.dispatchMu.Unlock()
}

// BindDispatch 绑定（或解绑）主线程 UI 调度函数；首次绑定非空调度器时按 FIFO 冲刷启动期缓冲回调。
func (r *Runtime) BindDispatch(fn func(fn func())) {
	if r == nil {
		return
	}
	r.dispatchMu.Lock()
	if r.dispatchClosed {
		r.dispatchMu.Unlock()
		return
	}
	r.dispatch = fn
	if fn != nil {
		r.asyncUI = true
	}
	var queued []func()
	if fn != nil && len(r.pendingDispatch) > 0 {
		queued = r.pendingDispatch
		r.pendingDispatch = nil
	}
	r.dispatchMu.Unlock()
	for _, cb := range queued {
		fn(cb)
	}
}

// HasDispatch 报告当前是否已绑定活跃的 UI 主线程调度器且 Runtime 尚未关停。
func (r *Runtime) HasDispatch() bool {
	if r == nil {
		return false
	}
	r.dispatchMu.Lock()
	ok := !r.dispatchClosed && r.dispatch != nil
	r.dispatchMu.Unlock()
	return ok
}

// DispatchFn 在已绑定主线程调度器时返回 r.Dispatch，未绑定（如无头单测）时返回 nil 供调用方走同步内联路径。
func (r *Runtime) DispatchFn() func(func()) {
	if !r.HasDispatch() {
		return nil
	}
	return r.Dispatch
}

func (r *Runtime) enqueuePendingLocked(fn func()) {
	if len(r.pendingDispatch) >= maxPendingStartupDispatches {
		copy(r.pendingDispatch, r.pendingDispatch[1:])
		r.pendingDispatch[len(r.pendingDispatch)-1] = fn
		return
	}
	r.pendingDispatch = append(r.pendingDispatch, fn)
}

// Dispatch 将回调安全投递至 UI 主线程执行：
// 若尚处于启动期（未绑定主窗且未关停），先按 FIFO 暂存待 BindDispatch 后回放；关停后安全忽略。
func (r *Runtime) Dispatch(fn func()) {
	if r == nil || fn == nil {
		return
	}
	r.dispatchMu.Lock()
	if r.dispatchClosed {
		r.dispatchMu.Unlock()
		return
	}
	d := r.dispatch
	if d == nil {
		r.enqueuePendingLocked(fn)
		r.dispatchMu.Unlock()
		return
	}
	r.dispatchMu.Unlock()
	d(fn)
}

// PostUI 将回调投递至 UI 主线程执行：
// 生产异步模式（已绑定或已声明 ExpectAsyncDispatch）下绝不在后台线程内联执行（未绑定先入启动缓冲、关停后安全丢弃）；
// 仅在未关停且未启用异步调度的无头单测中同步内联执行。
func (r *Runtime) PostUI(fn func()) {
	if fn == nil {
		return
	}
	if r == nil {
		fn()
		return
	}
	r.dispatchMu.Lock()
	if r.dispatchClosed {
		r.dispatchMu.Unlock()
		return
	}
	d := r.dispatch
	if d == nil {
		if r.asyncUI {
			r.enqueuePendingLocked(fn)
			r.dispatchMu.Unlock()
			return
		}
		r.dispatchMu.Unlock()
		fn()
		return
	}
	r.dispatchMu.Unlock()
	d(fn)
}

// CallUI 供后台协程在 UI 主线程同步执行 fn 并等待结果；仅在未启用异步调度的无头单测中同步内联执行。
// 若在 fn 尚未开始前 ctx 取消、LifeCtx 取消或 Runtime 关停，原子取消并立即返回 false（保证 fn 事后永不执行）；
// 若取消时 fn 已在主线程开始执行，则等待该次短回调完成并返回 true，杜绝调用方与主线程争用栈变量。
// 严禁在 UI 主线程已绑定异步调度器时调用本方法（否则会等待自身事件循环）。
func (r *Runtime) CallUI(ctx context.Context, fn func()) bool {
	if fn == nil {
		return false
	}
	if ctx != nil && ctx.Err() != nil {
		return false
	}
	if r == nil {
		fn()
		return true
	}
	if r.LifeCtx != nil && r.LifeCtx.Err() != nil {
		return false
	}
	r.dispatchMu.Lock()
	if r.dispatchClosed {
		r.dispatchMu.Unlock()
		return false
	}
	d := r.dispatch
	if d == nil && !r.asyncUI {
		r.dispatchMu.Unlock()
		fn()
		return true
	}
	done := make(chan struct{})
	var execState atomic.Int32 // 0=pending, 1=running, 2=canceled
	wrapped := func() {
		if !execState.CompareAndSwap(0, 1) {
			return
		}
		defer close(done)
		fn()
	}
	if d == nil {
		r.enqueuePendingLocked(wrapped)
		r.dispatchMu.Unlock()
	} else {
		r.dispatchMu.Unlock()
		d(wrapped)
	}
	var ctxDone, lifeDone <-chan struct{}
	if ctx != nil {
		ctxDone = ctx.Done()
	}
	if r.LifeCtx != nil {
		lifeDone = r.LifeCtx.Done()
	}
	select {
	case <-done:
		return true
	case <-ctxDone:
	case <-lifeDone:
	case <-r.closedCh:
	}
	if execState.CompareAndSwap(0, 2) {
		return false
	}
	<-done
	return true
}

// Close 幂等关停全部后台服务与串行写盘队列：
// 先解绑 UI 调度器并通知等待方退出，再取消生命周期与排空写盘队列，杜绝停泵后通道型调度器 ABBA 死锁。
func (r *Runtime) Close(waitTimeout time.Duration, onBeforeWait func(), onAfterWait func()) {
	if r == nil {
		return
	}
	r.closeOnce.Do(func() {
		r.dispatchMu.Lock()
		r.dispatchClosed = true
		r.dispatch = nil
		r.pendingDispatch = nil
		if r.closedCh != nil {
			close(r.closedCh)
		}
		r.dispatchMu.Unlock()

		if r.LifeCancel != nil {
			r.LifeCancel()
		}
		if onBeforeWait != nil {
			onBeforeWait()
		}
		if waitTimeout <= 0 {
			waitTimeout = 2 * time.Second
		}
		turnsDone := make(chan struct{})
		go func() {
			r.turnWG.Wait()
			close(turnsDone)
		}()
		select {
		case <-turnsDone:
		case <-time.After(waitTimeout):
		}
		if onAfterWait != nil {
			onAfterWait()
		}
		if r.CollabHub != nil {
			r.CollabHub.Close()
		}
		if r.MediaGC != nil {
			r.MediaGC.Close()
		}
		if r.DBWriter != nil {
			r.DBWriter.Close()
		}
		if r.PrefsWriter != nil {
			r.PrefsWriter.Close()
		}
		if r.ProjectWriter != nil {
			r.ProjectWriter.Close()
		}
	})
}
