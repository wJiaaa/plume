// sync_dispatch.go 封装外部工具与供应商同步状态 toolSyncState、宿主目录变更后的原子内存对账窗口、
// 跨进程 providerOps / tools.sync 调度、服务重启/自启队列以及运行时的四步排空关闭协调。
package pluginruntime

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	pluginhost "plume/internal/plugin/host"
	"plume/internal/plugin/runtime/agentbridge"
	"plume/internal/plugin/runtime/extproviders"
)

const (
	maxDeletedSnapCacheItems = 256
	maxCallbackEventIDBytes  = 128
	serviceRestartTimeout    = 15 * time.Second
)

// toolSyncState 封装外部工具、动态/外部 MCP、模型供应商注册中心与后台串行 providerOps 同步队列及锁边界。
type toolSyncState struct {
	// toolsSyncMu 串行化 tools.sync、实例停止静态工具恢复与目录工具同步；
	// 严格遵循单向锁序 catalog.toggleMu -> catalog.syncMu -> toolsSyncMu -> leases.mu -> catalog.mu -> toolSync.mu -> br.mu，
	// 持锁期间绝不调用 rt.host.*。
	toolsSyncMu sync.Mutex

	mu                 sync.RWMutex
	agentBridge        *agentbridge.Bridge
	hookAdapter        *agentbridge.HookAdapter
	providerHub        *extproviders.ProviderHub
	dynamicToolGen     map[string]uint64
	dynamicToolSeq     map[string]uint64
	dynamicToolDefs    map[string][]pluginapi.ToolDef
	syncedToolGen      map[string]uint64
	manifestTools      map[string]manifestToolsSnapshot
	dynamicMCP         map[string]map[string]dynamicMCPEntry
	externalMCP        map[string]externalMCPEntry
	hostServices       HostServices
	providerOpsQueue   []deferredProviderOpsBatch
	providerOpsRunning bool
	providerOpsClosed  bool
	providerOpsWG      sync.WaitGroup
}

func (s *toolSyncState) stopProviderOps() {
	s.mu.Lock()
	s.providerOpsClosed = true
	s.providerOpsQueue = nil
	s.mu.Unlock()
}

func (s *toolSyncState) waitProviderOps() {
	s.providerOpsWG.Wait()
}

type manifestToolsSnapshot struct {
	generation string
	defs       []pluginapi.ToolDef
}

func cloneRuntimeToolDefs(defs []pluginapi.ToolDef) []pluginapi.ToolDef {
	if len(defs) == 0 {
		return nil
	}
	out := make([]pluginapi.ToolDef, len(defs))
	for i, d := range defs {
		cp := d
		cp.Aliases = slices.Clone(d.Aliases)
		if len(d.InputSchema) > 0 {
			cp.InputSchema = append([]byte(nil), d.InputSchema...)
		}
		out[i] = cp
	}
	return out
}

// boundedCallbackEventID 构造满足 128 字节上限的确定性业务幂等 EventID：
// 未超限时保留可读拼接键，超限时折叠为 prefix + ":sha256:" + 32 位十六进制摘要，确保跨重启恒定一致。
func boundedCallbackEventID(prefix string, parts ...string) string {
	raw := prefix + ":" + strings.Join(parts, ":")
	if len(raw) <= maxCallbackEventIDBytes {
		return raw
	}
	h := sha256.New()
	_, _ = h.Write([]byte(prefix))
	for _, p := range parts {
		_, _ = h.Write([]byte{0})
		_, _ = h.Write([]byte(p))
	}
	return prefix + ":sha256:" + hex.EncodeToString(h.Sum(nil)[:16])
}

type deferredProviderOpsBatch struct {
	hub *extproviders.ProviderHub
	ops []syncProviderOp
}

// syncAfterHostUpdate 在同一目录压制窗口内完成宿主目录变更与内存活跃集提交，
// 防止异步拉起的 onStartup 插件在 PhaseStarting 广播时误判漂移并重入 provider.list 自锁。
func (rt *Runtime) syncAfterHostUpdate(fn func() error) error {
	var plan syncDispatchPlan
	if err := rt.withHostCatalogSuppressed(true, func() error {
		if err := fn(); err != nil {
			return err
		}
		plan, _, _ = rt.commitSubsystemsState("", "")
		return nil
	}); err != nil {
		return err
	}
	rt.dispatchSyncPlan(plan)
	return nil
}

// syncSubsystemsFromHostCallback 供宿主 onCatalogChanged 回调触发活跃集漂移对账：
// 内存状态、工具注册与停用通知同步生效，跨进程 providerOps 移交后台串行队列，避免持有 startDone 或 Registry.writeMu 时自锁。
func (rt *Runtime) syncSubsystemsFromHostCallback() {
	if rt == nil || rt.host == nil {
		return
	}
	plan, _, _ := rt.commitSubsystemsState("", "")
	ph := plan.deferred.providerHubRef
	providerOps := plan.deferred.providerOps
	plan.deferred.providerOps = nil
	rt.dispatchSyncPlan(plan)
	if ph != nil && len(providerOps) > 0 {
		rt.scheduleDeferredProviderOps(ph, providerOps)
	}
}

func (rt *Runtime) scheduleDeferredProviderOps(ph *extproviders.ProviderHub, ops []syncProviderOp) {
	if rt == nil || ph == nil || len(ops) == 0 {
		return
	}
	rt.toolSync.mu.Lock()
	if rt.toolSync.providerOpsClosed || rt.lifecycle.closing.Load() || rt.IsClosed() {
		rt.toolSync.mu.Unlock()
		return
	}
	rt.toolSync.providerOpsQueue = append(rt.toolSync.providerOpsQueue, deferredProviderOpsBatch{
		hub: ph,
		ops: slices.Clone(ops),
	})
	shouldStart := !rt.toolSync.providerOpsRunning
	if shouldStart {
		rt.toolSync.providerOpsRunning = true
		rt.toolSync.providerOpsWG.Add(1)
	}
	rt.toolSync.mu.Unlock()
	if shouldStart {
		go rt.runDeferredProviderOpsWorker()
	}
}

func (rt *Runtime) runDeferredProviderOpsWorker() {
	defer rt.toolSync.providerOpsWG.Done()
	for {
		rt.toolSync.mu.Lock()
		if len(rt.toolSync.providerOpsQueue) == 0 || rt.toolSync.providerOpsClosed || rt.IsClosed() {
			rt.toolSync.providerOpsQueue = nil
			rt.toolSync.providerOpsRunning = false
			rt.toolSync.mu.Unlock()
			return
		}
		batch := rt.toolSync.providerOpsQueue[0]
		rt.toolSync.providerOpsQueue = rt.toolSync.providerOpsQueue[1:]
		rt.toolSync.mu.Unlock()
		rt.flushProviderOps(batch.hub, batch.ops)
	}
}

// handleToolsSync 响应宿主带单调数值代际与同步序号的 tools.sync 通知：
// 在 toolsSyncMu 串行边界内先校验租约、代际与同代序号，先绑定 PluginLease 再更新 agentBridge，
// 防止迟到旧代际、同代乱序包覆写新工具或同代停止竞态导致动态工具残留。
func (rt *Runtime) handleToolsSync(pluginID string, instanceGen, syncSeq uint64, tools []pluginapi.ToolDef) {
	if rt == nil || instanceGen == 0 {
		return
	}
	pid := strings.TrimSpace(pluginID)
	if pid == "" {
		return
	}
	// 生产路径携带 syncSeq > 0，在获取 toolsSyncMu 之前核验当前宿主活跃实例代际，拒绝已退休旧实例的迟到回调。
	if syncSeq > 0 && rt.host != nil {
		if activeGen, running := rt.host.InstanceGen(pid); !running || activeGen != instanceGen {
			return
		}
	}

	// 严格遵循单向锁序 toolsSyncMu -> leases.mu -> toolSync.mu -> br.mu，持锁期间绝不调用 rt.host.*。
	rt.toolSync.toolsSyncMu.Lock()
	defer rt.toolSync.toolsSyncMu.Unlock()

	if rt.isLeaseRevoked(pid, instanceGen) {
		return
	}

	rt.toolSync.mu.RLock()
	curGen := rt.toolSync.dynamicToolGen[pid]
	curSeq := rt.toolSync.dynamicToolSeq[pid]
	rt.toolSync.mu.RUnlock()
	if instanceGen < curGen || (instanceGen == curGen && syncSeq > 0 && syncSeq <= curSeq) {
		return
	}

	// 先在租约中登记撤销闭包，若目标实例恰好已撤销则直接中止，绝不写入 dynamicToolGen 或 agentBridge。
	if !rt.registerLeaseCleanupUnique(pid, instanceGen, "tools.sync", func() {
		rt.restoreStaticToolsForInstance(pid, instanceGen)
	}) {
		return
	}

	cloned := cloneRuntimeToolDefs(tools)
	rt.toolSync.mu.Lock()
	if rt.toolSync.dynamicToolGen == nil {
		rt.toolSync.dynamicToolGen = make(map[string]uint64)
	}
	if rt.toolSync.dynamicToolSeq == nil {
		rt.toolSync.dynamicToolSeq = make(map[string]uint64)
	}
	if rt.toolSync.dynamicToolDefs == nil {
		rt.toolSync.dynamicToolDefs = make(map[string][]pluginapi.ToolDef)
	}
	rt.toolSync.dynamicToolGen[pid] = instanceGen
	rt.toolSync.dynamicToolSeq[pid] = syncSeq
	rt.toolSync.dynamicToolDefs[pid] = cloned
	br := rt.toolSync.agentBridge
	rt.toolSync.mu.Unlock()

	if br != nil {
		br.SyncPluginTools(pid, cloned)
		rt.syncBridgeInstanceGenLocked(br, pid, instanceGen)
	}
}

// syncBridgeInstanceGenLocked 在 toolsSyncMu 保护下将插件实例代际单调同步至 agent.Registry，
// 若外部 instanceGen 高于已同步水位则直接对齐，否则原子递增防止同代二次 tools.sync 或重启后回退。
func (rt *Runtime) syncBridgeInstanceGenLocked(br *agentbridge.Bridge, pid string, instanceGen uint64) {
	if br == nil || pid == "" {
		return
	}
	rt.toolSync.mu.Lock()
	if rt.toolSync.syncedToolGen == nil {
		rt.toolSync.syncedToolGen = make(map[string]uint64)
	}
	cur := rt.toolSync.syncedToolGen[pid]
	if instanceGen > cur {
		rt.toolSync.syncedToolGen[pid] = instanceGen
		rt.toolSync.mu.Unlock()
		br.SetPluginInstanceGen(pid, instanceGen)
		return
	}
	rt.toolSync.mu.Unlock()
	rt.bumpBridgeInstanceGenLocked(br, pid)
}

func (rt *Runtime) bumpBridgeInstanceGenLocked(br *agentbridge.Bridge, pid string) {
	if br == nil || pid == "" {
		return
	}
	next := br.BumpPluginInstanceGen(pid)
	rt.toolSync.mu.Lock()
	if rt.toolSync.syncedToolGen == nil {
		rt.toolSync.syncedToolGen = make(map[string]uint64)
	}
	if next > rt.toolSync.syncedToolGen[pid] {
		rt.toolSync.syncedToolGen[pid] = next
	}
	rt.toolSync.mu.Unlock()
}

func (rt *Runtime) restoreStaticToolsForInstance(pluginID string, stoppedGen uint64) {
	if rt == nil || stoppedGen == 0 {
		return
	}
	pid := strings.TrimSpace(pluginID)
	if pid == "" {
		return
	}

	// 先在锁外查询宿主最新目录快照，严格避免持 toolsSyncMu 时重入 rt.host 内部锁。
	var (
		stillActive   bool
		entryGen      string
		entryToolDefs []pluginapi.ToolDef
	)
	if rt.host != nil {
		cat := rt.host.List()
		for i := range cat.Plugins {
			if cat.Plugins[i].ID == pid {
				p := cat.Plugins[i]
				stillActive = p.Status == pluginhost.StatusEnabled && !p.UserDisabled
				entryGen = p.Generation
				entryToolDefs = p.ToolDefs
				break
			}
		}
	}

	rt.toolSync.toolsSyncMu.Lock()
	defer rt.toolSync.toolsSyncMu.Unlock()

	// 严格遵循单向锁序 toolsSyncMu -> catalog.mu -> toolSync.mu。
	rt.catalog.mu.RLock()
	_, runtimeActive := rt.catalog.activePlugins[pid]
	rt.toolSync.mu.Lock()
	// 仅当当前动态工具归属仍精确等于 stoppedGen 时才执行恢复，绝不误删更新代际已推送的动态工具。
	if rt.toolSync.dynamicToolGen[pid] != stoppedGen {
		rt.toolSync.mu.Unlock()
		rt.catalog.mu.RUnlock()
		return
	}
	delete(rt.toolSync.dynamicToolGen, pid)
	delete(rt.toolSync.dynamicToolSeq, pid)
	delete(rt.toolSync.dynamicToolDefs, pid)
	br := rt.toolSync.agentBridge
	cached, hasCached := rt.toolSync.manifestTools[pid]
	rt.toolSync.mu.Unlock()
	rt.catalog.mu.RUnlock()

	if br == nil {
		return
	}
	if rt.host == nil {
		stillActive = runtimeActive
	}
	if stillActive {
		staticDefs := entryToolDefs
		if hasCached && (rt.host == nil || cached.generation == entryGen) {
			staticDefs = cached.defs
		}
		br.SyncPluginTools(pid, staticDefs)
		return
	}
	br.RemovePluginTools(pid)
}

func (rt *Runtime) runClose(ctx context.Context) error {
	if rt == nil || rt.host == nil {
		return nil
	}
	rt.lifecycle.closeMu.Lock()
	if rt.lifecycle.closeStarted {
		done := rt.lifecycle.closeDone
		rt.lifecycle.closeMu.Unlock()
		if ctx == nil {
			<-done
			return rt.lifecycle.closeErr
		}
		select {
		case <-done:
			return rt.lifecycle.closeErr
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	rt.lifecycle.closeStarted = true
	done := make(chan struct{})
	rt.lifecycle.closeDone = done
	rt.lifecycle.closeMu.Unlock()

	defer close(done)

	// 1. 停止新闹钟触发、普通事件入队、后台归属唤醒与自动重启/供应商队列。
	rt.lifecycle.mu.Lock()
	rt.lifecycle.closing.Store(true)
	barrier1 := rt.clearAutoStartQueueLocked()
	rt.lifecycle.mu.Unlock()
	if barrier1 != nil {
		barrier1()
	}
	rt.toolSync.stopProviderOps()

	rt.host.BeginDrain()
	if rt.alarms != nil {
		rt.alarms.StopTriggering()
	}

	// 2. 对当前已 Ready 实例快照以 2s 预算发送 app.quitting（允许插件在回调内完成 KV 写入，严禁冷启动）。
	if rt.host.HasReadyCallbackSubscribers(pluginapi.CallbackAppQuitting) {
		quitParent := ctx
		if quitParent == nil {
			quitParent = context.Background()
		}
		quitCtx, quitCancel := context.WithTimeout(quitParent, 2*time.Second)
		rt.host.DeliverCallbackToReadyInstances(quitCtx, pluginapi.HostCallbackRequest{
			Name:    pluginapi.CallbackAppQuitting,
			EventID: fmt.Sprintf("quit-%d", rt.lifecycle.hookSeq.Add(1)),
		})
		quitCancel()
	}

	// 3. 取消 baseCtx、关闭闹钟与实时缓冲，并等待所有后台协程排空。
	rt.lifecycle.mu.Lock()
	if rt.lifecycle.baseCancel != nil {
		rt.lifecycle.baseCancel()
	}
	barrier3 := rt.clearAutoStartQueueLocked()
	rt.lifecycle.mu.Unlock()
	if barrier3 != nil {
		barrier3()
	}
	rt.toolSync.stopProviderOps()

	if rt.alarms != nil {
		rt.alarms.Close()
	}
	if rt.liveHub != nil {
		rt.liveHub.Close()
	}
	rt.lifecycle.hookWG.Wait()
	rt.lifecycle.stateSyncWG.Wait()
	rt.toolSync.waitProviderOps()
	rt.lifecycle.serviceLifecycleWG.Wait()

	// 4. 关闭宿主子进程（OpShutdown → 插件本地 OnShutdown）、回收租约与内部子系统。
	err := rt.host.Close(ctx)
	rt.closeAllLeases()
	rt.closeSubsystems()
	rt.lifecycle.closeErr = err
	return err
}

// Alarms 返回宿主级通用持久化闹钟管理器，供能力网关与单测触发时钟核验。
func (rt *Runtime) Alarms() *AlarmManager {
	if rt == nil {
		return nil
	}
	return rt.alarms
}

func (rt *Runtime) isPluginEnabledForAlarm(pluginID string) bool {
	return rt != nil && rt.IsPluginEnabled(pluginID)
}

func (rt *Runtime) firePluginAlarm(ctx context.Context, pluginID string, payload pluginapi.AlarmFiredPayload) error {
	if rt == nil || rt.host == nil {
		return pluginapi.NewError(pluginapi.CodeProcessExited, "plugin host unavailable")
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	cb := pluginapi.HostCallbackRequest{
		Name:    pluginapi.CallbackAlarmFired,
		EventID: boundedCallbackEventID("alarm", pluginID, payload.AlarmID, strconv.FormatInt(payload.ScheduledForUnixMs, 10)),
		Payload: raw,
	}
	if err := rt.host.DeliverCallback(ctx, pluginID, cb); err != nil {
		rt.reportError("alarm:"+pluginID+":"+payload.AlarmID, err)
		return err
	}
	return nil
}

func (rt *Runtime) scheduleServiceLifecycle(restartOrder []string, triggerAutoStart bool) {
	if rt == nil || rt.host == nil || (len(restartOrder) == 0 && !triggerAutoStart) {
		return
	}
	var pendingBarrier func()
	if triggerAutoStart {
		pendingBarrier = rt.host.BeginAutoStartBarrier()
	}
	rt.lifecycle.mu.Lock()
	if rt.IsClosed() || rt.lifecycle.closing.Load() {
		rt.lifecycle.mu.Unlock()
		if pendingBarrier != nil {
			pendingBarrier()
		}
		return
	}
	if len(restartOrder) > 0 {
		if rt.lifecycle.restartPending == nil {
			rt.lifecycle.restartPending = make(map[string]struct{}, len(restartOrder))
		}
		for _, raw := range restartOrder {
			pid := strings.TrimSpace(raw)
			if pid == "" {
				continue
			}
			if _, dup := rt.lifecycle.restartPending[pid]; dup {
				continue
			}
			rt.lifecycle.restartPending[pid] = struct{}{}
			rt.lifecycle.restartQueue = append(rt.lifecycle.restartQueue, pid)
		}
	}
	var redundantBarrier func()
	if triggerAutoStart {
		rt.lifecycle.needAutoStart = true
		if rt.lifecycle.autoStartBarrier == nil {
			rt.lifecycle.autoStartBarrier = pendingBarrier
		} else {
			redundantBarrier = pendingBarrier
		}
	}
	shouldStartWorker := !rt.lifecycle.restartRunning && (len(rt.lifecycle.restartQueue) > 0 || rt.lifecycle.needAutoStart)
	if shouldStartWorker {
		rt.lifecycle.restartRunning = true
		rt.lifecycle.serviceLifecycleWG.Add(1)
	}
	rt.lifecycle.mu.Unlock()

	if redundantBarrier != nil {
		redundantBarrier()
	}
	if shouldStartWorker {
		go rt.runServiceLifecycleWorker()
	}
}

func (rt *Runtime) runServiceLifecycleWorker() {
	defer rt.lifecycle.serviceLifecycleWG.Done()
	for {
		rt.lifecycle.mu.Lock()
		if rt.IsClosed() {
			barrier := rt.clearAutoStartQueueLocked()
			rt.lifecycle.restartRunning = false
			rt.lifecycle.mu.Unlock()
			if barrier != nil {
				barrier()
			}
			return
		}
		if len(rt.lifecycle.restartQueue) > 0 {
			pid := rt.lifecycle.restartQueue[0]
			rt.lifecycle.restartQueue = rt.lifecycle.restartQueue[1:]
			delete(rt.lifecycle.restartPending, pid)
			rt.lifecycle.mu.Unlock()

			parent := rt.workerBaseCtx()
			rctx, cancel := context.WithTimeout(parent, serviceRestartTimeout)
			err := rt.host.RestartPlugin(rctx, pid)
			cancel()
			if err != nil && !rt.IsClosed() {
				var perr *pluginapi.Error
				if !errors.As(err, &perr) || (perr.Code != pluginapi.CodeNotFound && perr.Code != pluginapi.CodeProcessExited) {
					rt.reportError("service-restart:"+pid, err)
				}
			}
			continue
		}
		if rt.lifecycle.needAutoStart {
			rt.lifecycle.needAutoStart = false
			barrier := rt.lifecycle.autoStartBarrier
			rt.lifecycle.autoStartBarrier = nil
			rt.lifecycle.mu.Unlock()
			rt.host.StartAutoPlugins(rt.workerBaseCtx())
			if barrier != nil {
				barrier()
			}
			continue
		}
		rt.lifecycle.restartRunning = false
		rt.lifecycle.mu.Unlock()
		return
	}
}

func (rt *Runtime) workerBaseCtx() context.Context {
	if rt != nil && rt.lifecycle.baseCtx != nil {
		return rt.lifecycle.baseCtx
	}
	return context.Background()
}

func (rt *Runtime) clearAutoStartQueueLocked() func() {
	rt.lifecycle.restartQueue = nil
	clear(rt.lifecycle.restartPending)
	rt.lifecycle.needAutoStart = false
	barrier := rt.lifecycle.autoStartBarrier
	rt.lifecycle.autoStartBarrier = nil
	return barrier
}

func (rt *Runtime) clearServiceLifecycleQueue() {
	rt.lifecycle.mu.Lock()
	barrier := rt.clearAutoStartQueueLocked()
	rt.lifecycle.mu.Unlock()
	if barrier != nil {
		barrier()
	}
}
