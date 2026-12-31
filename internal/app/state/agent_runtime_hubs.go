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

	projectSaveBlockedErr atomic.Pointer[error]
	groupSaveBlockedErr   atomic.Pointer[error]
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

// OnSessionStopped 在会话停止时委托协作协调器暂停该会话自动唤醒并保持来信安全投递语义。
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
	pluginMCPDirs       atomic.Pointer[func() []mcpstore.PluginDir]
	pluginSkillSources  atomic.Pointer[func() []PluginSkillSource]
	dynamicMCPServers   atomic.Pointer[func() []mcpstore.ServerConfig]
	externalMCPOffers   atomic.Pointer[func() []mcpstore.ServerOffer]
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

func swapAtomicSlot[T any](slot *atomic.Pointer[T], val T, nonNil bool) T {
	var next *T
	if nonNil {
		cp := val
		next = &cp
	}
	if prev := slot.Swap(next); prev != nil {
		return *prev
	}
	var zero T
	return zero
}

func loadAtomicSlot[T any](slot *atomic.Pointer[T]) T {
	if ptr := slot.Load(); ptr != nil {
		return *ptr
	}
	var zero T
	return zero
}

// SetPluginMCPDirs 原子替换外部插件 MCP 目录快照回调并返回旧回调，供绑定与 LIFO 解绑无锁协同。
func (e *ExtensionHub) SetPluginMCPDirs(fn func() []mcpstore.PluginDir) func() []mcpstore.PluginDir {
	if e == nil {
		return nil
	}
	return swapAtomicSlot(&e.pluginMCPDirs, fn, fn != nil)
}

// PluginMCPDirs 线程安全地读取外部插件 MCP 目录快照回调。
func (e *ExtensionHub) PluginMCPDirs() func() []mcpstore.PluginDir {
	if e == nil {
		return nil
	}
	return loadAtomicSlot(&e.pluginMCPDirs)
}

// SetPluginSkillSources 原子替换外部插件技能目录快照回调并返回旧回调。
func (e *ExtensionHub) SetPluginSkillSources(fn func() []PluginSkillSource) func() []PluginSkillSource {
	if e == nil {
		return nil
	}
	return swapAtomicSlot(&e.pluginSkillSources, fn, fn != nil)
}

// PluginSkillSources 线程安全地读取外部插件技能目录快照回调。
func (e *ExtensionHub) PluginSkillSources() func() []PluginSkillSource {
	if e == nil {
		return nil
	}
	return loadAtomicSlot(&e.pluginSkillSources)
}

// SetDynamicMCPServers 原子替换插件动态 MCP 服务快照回调并返回旧回调。
func (e *ExtensionHub) SetDynamicMCPServers(fn func() []mcpstore.ServerConfig) func() []mcpstore.ServerConfig {
	if e == nil {
		return nil
	}
	return swapAtomicSlot(&e.dynamicMCPServers, fn, fn != nil)
}

// DynamicMCPServers 线程安全地读取插件动态 MCP 服务快照回调。
func (e *ExtensionHub) DynamicMCPServers() func() []mcpstore.ServerConfig {
	if e == nil {
		return nil
	}
	return loadAtomicSlot(&e.dynamicMCPServers)
}

// SetExternalMCPOffers 原子替换插件外部托管 MCP Offer 快照回调并返回旧回调。
func (e *ExtensionHub) SetExternalMCPOffers(fn func() []mcpstore.ServerOffer) func() []mcpstore.ServerOffer {
	if e == nil {
		return nil
	}
	return swapAtomicSlot(&e.externalMCPOffers, fn, fn != nil)
}

// ExternalMCPOffers 线程安全地读取插件外部托管 MCP Offer 快照回调。
func (e *ExtensionHub) ExternalMCPOffers() func() []mcpstore.ServerOffer {
	if e == nil {
		return nil
	}
	return loadAtomicSlot(&e.externalMCPOffers)
}

// SetTelemetryObserver 原子替换插件运行时的受控遥测观察器，并返回旧观察器以便 LIFO 幂等解绑。
func (e *ExtensionHub) SetTelemetryObserver(obs telemetry.Observer) telemetry.Observer {
	if e == nil {
		return nil
	}
	return swapAtomicSlot(&e.telemetryObserver, obs, obs != nil)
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
	return swapAtomicSlot(&e.sessionTruncatedPub, fn, fn != nil)
}

// PublishSessionTruncated 线程安全地向已绑定插件运行时广播 session.truncated 生命周期事件。
func (e *ExtensionHub) PublishSessionTruncated(ctx context.Context, sessionID string, cutoffMs int64) {
	if e == nil {
		return
	}
	if fn := loadAtomicSlot(&e.sessionTruncatedPub); fn != nil {
		fn(ctx, sessionID, cutoffMs)
	}
}

// SetStewardActiveFn 原子替换插件运行时的全局 Steward 激活探针，并返回旧回调以便幂等解绑恢复。
func (e *ExtensionHub) SetStewardActiveFn(fn func() bool) func() bool {
	if e == nil {
		return nil
	}
	return swapAtomicSlot(&e.stewardActiveFn, fn, fn != nil)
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
	if fn := loadAtomicSlot(&e.stewardActiveFn); fn != nil {
		return fn()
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

const turnClosingBit = int64(1) << 62

// turnTracker 使用纯无锁原子计数与按需唤醒通道追踪在途后台任务（零互斥锁、零值可用）：
// 高位 bit 62 记录关停闸门，低 62 位记录活跃任务数，彻底消除 sync.WaitGroup 并发 Add/Wait 复用竞态，
// 并支持重复调用 WaitTurns 与带超时的 Close 排空且超时不泄漏等待协程。
type turnTracker struct {
	state  atomic.Int64
	idleCh atomic.Pointer[chan struct{}]
}

func (t *turnTracker) enter() bool {
	for {
		cur := t.state.Load()
		if cur&turnClosingBit != 0 {
			return false
		}
		if t.state.CompareAndSwap(cur, cur+1) {
			return true
		}
	}
}

func (t *turnTracker) leave() {
	if t.state.Add(-1)&^turnClosingBit == 0 {
		t.wakeIdleWaiters()
	}
}

func (t *turnTracker) beginClose() {
	for {
		cur := t.state.Load()
		if cur&turnClosingBit != 0 {
			return
		}
		if t.state.CompareAndSwap(cur, cur|turnClosingBit) {
			return
		}
	}
}

func (t *turnTracker) wakeIdleWaiters() {
	if chPtr := t.idleCh.Swap(nil); chPtr != nil {
		close(*chPtr)
	}
}

func (t *turnTracker) wait(timeout time.Duration) {
	if t.state.Load()&^turnClosingBit == 0 {
		return
	}
	var timerC <-chan time.Time
	if timeout > 0 {
		timer := time.NewTimer(timeout)
		defer timer.Stop()
		timerC = timer.C
	}
	for t.state.Load()&^turnClosingBit != 0 {
		chPtr := t.idleCh.Load()
		if chPtr == nil {
			fresh := make(chan struct{})
			if t.idleCh.CompareAndSwap(nil, &fresh) {
				chPtr = &fresh
			} else if chPtr = t.idleCh.Load(); chPtr == nil {
				continue
			}
		}
		// 因为 worker 可能在我们安装 chPtr 之前就已归零并 Swap(nil)，所以安装后再复核一次，杜绝唤醒丢失。
		if t.state.Load()&^turnClosingBit == 0 {
			t.wakeIdleWaiters()
			return
		}
		select {
		case <-*chPtr:
		case <-timerC:
			return
		}
	}
}

// TrySpawn 在运行时尚未进入关停阶段时启动受生命周期追踪的后台协程并返回 true；已进入关停阶段时拒绝启动并返回 false。
func (r *Runtime) TrySpawn(fn func()) bool {
	if r == nil || fn == nil || !r.turns.enter() {
		return false
	}
	go func() {
		defer r.turns.leave()
		fn()
	}()
	return true
}

// Spawn 在受 Runtime 生命周期追踪的后台协程中执行 fn；运行时进入关停阶段后安全拒绝新任务。
func (r *Runtime) Spawn(fn func()) {
	r.TrySpawn(fn)
}

// TrackTurn 手动登记一个后台任务生命周期并返回幂等结束回调；运行时已进入关停阶段时返回空操作回调。
func (r *Runtime) TrackTurn() func() {
	if r == nil || !r.turns.enter() {
		return func() {}
	}
	var once sync.Once
	return func() { once.Do(r.turns.leave) }
}

// WaitTurns 阻塞等待全部经 Spawn/TrackTurn 登记的在途后台任务完成。
func (r *Runtime) WaitTurns() {
	if r != nil {
		r.turns.wait(0)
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
