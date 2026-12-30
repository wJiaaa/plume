// agent_runtime_hubs.go 定义后台运行时域的 DataHub、CollabHub 与 ExtensionHub 子域句柄，以及 Runtime 派发委托、后台任务追踪与串行写库入口。
package state

import (
	"context"
	"log"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/agent/guard"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/agent/runtime/bgjobs"
	mcpstore "plume/internal/core/agent/runtime/mcp/store"
	"plume/internal/core/agent/runtime/telemetry"
	"plume/internal/core/agent/runtime/wakeups"
	toolsext "plume/internal/core/agent/tools/ext"
	"plume/internal/core/commands/market"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace/filechanges"
	corescripts "plume/internal/core/workspace/project/scripts"
	"plume/internal/core/workspace/scratch"
	"plume/internal/infra/storage/actor"
	storageprefs "plume/internal/infra/storage/prefs"
)

// DataHub 集中持有数据目录、会话存储、持久化设置库及全部串行落盘写队列（构造期一次建齐）。
type DataHub struct {
	DataDir       string
	Store         *session.Store
	NativeUIDiags *agent.NativeUIDiagnostics
	PrefsWriter   *storageprefs.Writer
	DBWriter      *actor.SerialQueue
	ProjectWriter *actor.SerialQueue
	GroupWriter   *actor.SerialQueue
	AlwaysAllow   *agent.AlwaysAllowStore
	PromptPresets *prompt.PresetStore
	ScratchMgr    *scratch.Manager
	FileChanges   *filechanges.Manager
	MediaGC       *actor.LatestWorker[map[string]bool]
}

// FlushDB 阻塞等待此前提交至 DBWriter 的全部串行写库任务执行完毕。
func (d *DataHub) FlushDB() {
	if d != nil && d.DBWriter != nil {
		d.DBWriter.Flush()
	}
}

// TriggerMediaGC 将最新活跃草稿媒体保留集合提交给防抖单工作协程执行孤儿媒体清理。
func (d *DataHub) TriggerMediaGC(keep map[string]bool) {
	if d != nil && d.MediaGC != nil {
		d.MediaGC.Trigger(keep)
	}
}

// Close 按依赖逆序排空并关闭 MediaGC、串行写队列（DB/Project/Prefs）与会话草稿落盘队列。
func (d *DataHub) Close() {
	if d == nil {
		return
	}
	if d.MediaGC != nil {
		d.MediaGC.Close()
	}
	if d.DBWriter != nil {
		d.DBWriter.Close()
	}
	if d.ProjectWriter != nil {
		d.ProjectWriter.Close()
	}
	if d.GroupWriter != nil {
		d.GroupWriter.Close()
	}
	if d.PrefsWriter != nil {
		d.PrefsWriter.Close()
	}
	if d.Store != nil {
		flushCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		if err := d.Store.FlushAllDrafts(flushCtx); err != nil {
			log.Printf("plume: flush session drafts failed: %v", err)
		}
		cancel()
	}
}

// CollabHub 收口多智能体协作协调器（嵌入 L1 *delivery.Coordinator）、防死循环流控守卫与审批认领表。
type CollabHub struct {
	*delivery.Coordinator
	PeerPacer      *guard.PeerPacer
	Waiters        guard.PendingWaiters
	ApprovalClaims *statewf.ApprovalClaims
}

// NewCollabHub 创建并装配完整的协作子域句柄，dataDir 非空时打开基于 sqlitedb 的持久化 tasks.db 与 letters.db，
// 数据库打开失败时记录日志并安全降级回纯内存账本，并在启动时将重启保信来信无唤醒装入 held 队列。
func NewCollabHub(dataDir string) *CollabHub {
	var (
		tasks       *delivery.TaskLedger
		letters     *delivery.LetterLedger
		heldLetters []delivery.PeerLetter
	)
	if dir := filepath.Clean(dataDir); dataDir != "" && dir != "." {
		dbPath := filepath.Join(dir, "tasks.db")
		opened, err := delivery.OpenTaskLedger(dbPath)
		if err != nil {
			log.Printf("plume: open tasks.db (%q) failed, fallback to memory ledger: %v", dbPath, err)
		} else {
			tasks = opened
		}
		openedLetters, held, err := delivery.OpenLetterLedger(dir)
		if err != nil {
			log.Printf("plume: open letters.db in %q failed, fallback to memory ledger: %v", dir, err)
		} else {
			letters = openedLetters
			heldLetters = held
		}
	}
	coord := delivery.NewCoordinator(delivery.CoordinatorOptions{
		Tasks: tasks,
		Hub: delivery.CollabHubOptions{
			Ledger: letters,
		},
	})
	if len(heldLetters) > 0 && coord.Hub() != nil {
		coord.Hub().Rehydrate(heldLetters)
	}
	return &CollabHub{
		Coordinator:    coord,
		PeerPacer:      guard.NewPeerPacer(),
		Waiters:        coord,
		ApprovalClaims: statewf.NewApprovalClaims(),
	}
}

// OnSessionStopped 在会话停止时委托协作协调器取消子任务并保持来信安全投递语义。
func (c *CollabHub) OnSessionStopped(sessionID string) {
	if c == nil || sessionID == "" || c.Coordinator == nil {
		return
	}
	c.Coordinator.OnSessionStopped(sessionID)
}

// OnSessionArchived 在会话归档时结清协作中枢投递与来信账本。
func (c *CollabHub) OnSessionArchived(sessionID string) {
	if c == nil || sessionID == "" || c.Coordinator == nil {
		return
	}
	c.Coordinator.OnSessionArchived(sessionID)
}

// OnSessionDeleted 在会话永久删除时清理全部协作组件、审批认领与流控计数。
func (c *CollabHub) OnSessionDeleted(sessionID string) {
	if c == nil || sessionID == "" {
		return
	}
	if c.Coordinator != nil {
		c.Coordinator.OnSessionDeleted(sessionID)
	}
	if c.PeerPacer != nil {
		c.PeerPacer.ForgetSession(sessionID)
	}
	if c.ApprovalClaims != nil {
		c.ApprovalClaims.ForgetSession(sessionID)
	}
}

// Close 幂等关停内嵌协作协调器。
func (c *CollabHub) Close() {
	if c != nil && c.Coordinator != nil {
		c.Coordinator.Close()
	}
}

// PluginSkillSource 描述一个已启用外部插件向技能加载器提供的静态/数据目录技能来源摘要。
type PluginSkillSource struct {
	ID          string
	Label       string
	Description string
	Root        string
}

// ExtensionHub 聚合后台任务、定时唤醒、仓库脚本/工作树、扩展包与插件市场句柄。
type ExtensionHub struct {
	PluginMCPDirs       func() []mcpstore.PluginDir
	PluginSkillSources  func() []PluginSkillSource
	DynamicMCPServers   func() []mcpstore.ServerConfig
	ExternalMCPOffers   func() []mcpstore.ServerOffer
	BgJobs              *bgjobs.Manager
	Wakeups             *wakeups.Manager
	Scripts             *corescripts.Store
	WorktreeInit        corescripts.WorktreeInitRunner
	TermExec            bgjobs.TerminalExecutor
	ExtBundle           *toolsext.Bundle
	MarketManager       *market.Manager
	MarketStore         *market.Store
	MarketAutoUpdater   *market.AutoUpdater
	stewardActiveFn     atomic.Pointer[func() bool]
	telemetryObserver   atomic.Pointer[telemetry.Observer]
	sessionTruncatedPub atomic.Pointer[func(ctx context.Context, sessionID string, cutoffMs int64)]
	OnSessionTruncated  func(sessionID string)
	OnSessionForked     func(sourceSessionID, forkedSessionID string)
	ShutdownPlugins     func(ctx context.Context) error
}

// SetTelemetryObserver 原子替换插件运行时的受控遥测观察器，并返回旧观察器以便 LIFO 幂等解绑。
func (e *ExtensionHub) SetTelemetryObserver(obs telemetry.Observer) telemetry.Observer {
	if e == nil {
		return nil
	}
	var next *telemetry.Observer
	if obs != nil {
		cp := obs
		next = &cp
	}
	prev := e.telemetryObserver.Swap(next)
	if prev == nil {
		return nil
	}
	return *prev
}

// LazyTelemetryObserver 返回绑定当前 ExtensionHub 的无锁延迟遥测观察器，
// 使先于插件运行时初始化的 Agent、Hooks 与外置引擎在插件就绪后自动生效且零空指针。
func (e *ExtensionHub) LazyTelemetryObserver() telemetry.Observer {
	if e == nil {
		return nil
	}
	return extensionTelemetryObserver{hub: e}
}

type extensionTelemetryObserver struct {
	hub *ExtensionHub
}

func (o extensionTelemetryObserver) load() telemetry.Observer {
	if o.hub == nil {
		return nil
	}
	if ptr := o.hub.telemetryObserver.Load(); ptr != nil {
		return *ptr
	}
	return nil
}

func (o extensionTelemetryObserver) Enabled() bool {
	obs := o.load()
	return obs != nil && obs.Enabled()
}

func (o extensionTelemetryObserver) Record(ev telemetry.Event) {
	if obs := o.load(); obs != nil {
		obs.Record(ev)
	}
}

func (o extensionTelemetryObserver) RecordHookTrace(sessionID, callID, requestID string, trace telemetry.HookTrace) {
	if obs := o.load(); obs != nil {
		obs.RecordHookTrace(sessionID, callID, requestID, trace)
	}
}

// SetSessionTruncatedPublisher 原子替换会话截断事件广播回调，并返回旧回调以便 LIFO 幂等解绑。
func (e *ExtensionHub) SetSessionTruncatedPublisher(
	fn func(ctx context.Context, sessionID string, cutoffMs int64),
) func(ctx context.Context, sessionID string, cutoffMs int64) {
	if e == nil {
		return nil
	}
	var next *func(ctx context.Context, sessionID string, cutoffMs int64)
	if fn != nil {
		cp := fn
		next = &cp
	}
	prev := e.sessionTruncatedPub.Swap(next)
	if prev == nil {
		return nil
	}
	return *prev
}

// PublishSessionTruncated 线程安全地向已绑定插件运行时广播 session.truncated 生命周期事件。
func (e *ExtensionHub) PublishSessionTruncated(ctx context.Context, sessionID string, cutoffMs int64) {
	if e == nil {
		return
	}
	if ptr := e.sessionTruncatedPub.Load(); ptr != nil && *ptr != nil {
		(*ptr)(ctx, sessionID, cutoffMs)
	}
}

// SetStewardActiveFn 原子替换插件运行时的全局 Steward 激活探针，并返回旧回调以便幂等解绑恢复。
func (e *ExtensionHub) SetStewardActiveFn(fn func() bool) func() bool {
	if e == nil {
		return nil
	}
	var next *func() bool
	if fn != nil {
		cp := fn
		next = &cp
	}
	prev := e.stewardActiveFn.Swap(next)
	if prev == nil {
		return nil
	}
	return *prev
}

// HasStewardActiveFn 线程安全地报告当前是否已绑定实时插件 Steward 激活探针。
func (e *ExtensionHub) HasStewardActiveFn() bool {
	return e != nil && e.stewardActiveFn.Load() != nil
}

// IsStewardActive 线程安全地读取插件运行时的全局 Steward 激活态（无锁原子读）。
func (e *ExtensionHub) IsStewardActive() bool {
	if e == nil {
		return false
	}
	if ptr := e.stewardActiveFn.Load(); ptr != nil && *ptr != nil {
		return (*ptr)()
	}
	return false
}

// Close 按序关停外部/内置插件宿主进程树、后台任务、定时唤醒及扩展子系统。
func (e *ExtensionHub) Close(ctx context.Context) {
	if e == nil {
		return
	}
	if e.ShutdownPlugins != nil {
		if err := e.ShutdownPlugins(ctx); err != nil {
			log.Printf("plume: shutdown plugins warning: %v", err)
		}
	}
	if e.BgJobs != nil {
		e.BgJobs.CloseAll()
	}
	if e.Wakeups != nil {
		e.Wakeups.Close()
	}
	if e.ExtBundle != nil {
		// 即使 ShutdownPlugins 耗尽外层预算，也为 MCP/IdleSummarizer 收尾分配独立保底超时。
		bundleCtx := ctx
		var bundleCancel context.CancelFunc
		if bundleCtx == nil || bundleCtx.Err() != nil {
			bundleCtx, bundleCancel = context.WithTimeout(context.Background(), 1500*time.Millisecond)
		} else if dl, ok := bundleCtx.Deadline(); !ok || time.Until(dl) < 1500*time.Millisecond {
			bundleCtx, bundleCancel = context.WithTimeout(context.Background(), 1500*time.Millisecond)
		}
		if bundleCancel != nil {
			defer bundleCancel()
		}
		if err := e.ExtBundle.Close(bundleCtx); err != nil {
			log.Printf("plume: close ext bundle warning: %v", err)
		}
	}
}

// OnClose 注册资源解绑动作并返回注销函数。关停资源前同步执行，关停后的注册立即执行。
func (r *Runtime) OnClose(fn func()) func() {
	if fn == nil {
		return func() {}
	}
	if r == nil {
		fn()
		return func() {}
	}
	u := r.ensureUI()
	u.dispatchMu.Lock()
	if r.closing {
		u.dispatchMu.Unlock()
		fn()
		return func() {}
	}
	callback := &runtimeCloseCallback{fn: fn}
	r.closeCallbacks = append(r.closeCallbacks, callback)
	u.dispatchMu.Unlock()
	return func() {
		u.dispatchMu.Lock()
		callback.fn = nil
		r.closeCallbacks = slices.DeleteFunc(r.closeCallbacks, func(item *runtimeCloseCallback) bool { return item == callback })
		u.dispatchMu.Unlock()
	}
}

func (r *Runtime) releaseCloseCallbacks() {
	u := r.ensureUI()
	u.dispatchMu.Lock()
	r.closing = true
	callbacks := r.closeCallbacks
	r.closeCallbacks = nil
	u.dispatchMu.Unlock()
	for _, callback := range callbacks {
		u.dispatchMu.Lock()
		fn := callback.fn
		callback.fn = nil
		u.dispatchMu.Unlock()
		if fn != nil {
			fn()
		}
	}
}

// PublishConfig 向后台协程单向发布最新的只读运行时配置快照。
func (r *Runtime) PublishConfig(cfg RuntimeConfig) {
	if r == nil {
		return
	}
	snap := cfg
	r.config.Store(&snap)
}

// Config 读取最近一次由主线程发布的运行时只读配置快照。
func (r *Runtime) Config() RuntimeConfig {
	if r != nil {
		if p := r.config.Load(); p != nil {
			return *p
		}
	}
	return RuntimeConfig{RetryPolicy: llm.DefaultRetryPolicy()}
}

// RetryPolicy 返回当前生效的全局重试策略快照。
func (r *Runtime) RetryPolicy() llm.RetryPolicy {
	return r.Config().RetryPolicy
}

func (r *Runtime) setCurrentSessionID(id string) {
	if r == nil {
		return
	}
	r.currentSessionID.Store(id)
}

// CurrentSessionID 无锁读取最近一次由主线程发布的当前活跃会话 ID；未设置或零值 Runtime 返回空串。
func (r *Runtime) CurrentSessionID() string {
	if r == nil {
		return ""
	}
	if v, ok := r.currentSessionID.Load().(string); ok {
		return v
	}
	return ""
}

// Spawn 在受 Runtime 生命周期追踪的后台协程中执行 fn。
func (r *Runtime) Spawn(fn func()) {
	if r == nil || fn == nil {
		return
	}
	r.turnWG.Add(1)
	go func() {
		defer r.turnWG.Done()
		fn()
	}()
}

// TrackTurn 手动登记一个后台任务生命周期并返回幂等结束回调。
func (r *Runtime) TrackTurn() func() {
	if r == nil {
		return func() {}
	}
	r.turnWG.Add(1)
	var once sync.Once
	return func() { once.Do(r.turnWG.Done) }
}

// WaitTurns 阻塞等待全部经 Spawn/TrackTurn 登记的在途后台任务完成。
func (r *Runtime) WaitTurns() {
	if r != nil {
		r.turnWG.Wait()
	}
}

// SubmitSessionWrite 在 DBWriter 上串行写库，结果仅交回主线程。无头调用在 FIFO 排空后由调用方同步收尾。
func SubmitSessionWrite[T any](r *Runtime, write func() (T, error), finish func(T, error)) bool {
	asyncUI := r != nil && r.IsAsyncUI()
	acceptsDispatch := r != nil && r.AcceptsDispatch()
	if r == nil || r.Data == nil || r.Data.DBWriter == nil {
		if asyncUI {
			return false
		}
		finish(write())
		return true
	}
	if acceptsDispatch {
		return r.Data.DBWriter.Submit(func() {
			result, err := write()
			r.Dispatch(func() { finish(result, err) })
		})
	}
	// 异步 UI 生命周期已关停时严禁回退同步写库并内联改写 UI 状态。
	if asyncUI {
		return false
	}
	var result T
	var err error
	if !r.Data.DBWriter.Submit(func() { result, err = write() }) {
		return false
	}
	r.FlushDB()
	finish(result, err)
	return true
}

// FlushDB 阻塞等待此前提交至 Data.DBWriter 的全部串行写库任务执行完毕。
func (r *Runtime) FlushDB() {
	if r != nil && r.Data != nil {
		r.Data.FlushDB()
	}
}

// TriggerMediaGC 将最新活跃草稿媒体保留集合提交给防抖单工作协程执行孤儿媒体清理。
func (r *Runtime) TriggerMediaGC(keep map[string]bool) {
	if r != nil && r.Data != nil {
		r.Data.TriggerMediaGC(keep)
	}
}

// OnSessionStopped 在会话被用户停止时同步通知协作中枢与子任务追踪器（零锁委托）。
func (r *Runtime) OnSessionStopped(sessionID string) {
	if r != nil && r.Collab != nil {
		r.Collab.OnSessionStopped(sessionID)
	}
}

// OnSessionArchived 在会话归档时结清协作中枢投递与来信账本（零锁委托）。
func (r *Runtime) OnSessionArchived(sessionID string) {
	if r != nil && r.Collab != nil {
		r.Collab.OnSessionArchived(sessionID)
	}
}

// OnSessionDeleted 在会话永久删除时清理全部协作、审批认领与流控运行态（零锁委托）。
func (r *Runtime) OnSessionDeleted(sessionID string) {
	if r != nil && r.Collab != nil {
		r.Collab.OnSessionDeleted(sessionID)
	}
}
