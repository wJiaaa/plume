// sync_dispatch.go 负责宿主目录变更后的原子内存对账窗口与回调触发的跨进程 providerOps 后台串行调度，防止在 startDone 或写锁内同步重入自锁。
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
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/plugin/runtime/capext"
	"plume/internal/plugin/runtime/extproviders"
)

const (
	maxDeletedSnapCacheItems = 256
	maxCallbackEventIDBytes  = 128
	serviceRestartTimeout    = 15 * time.Second
)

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
	rt.mu.Lock()
	if rt.closing.Load() || (rt.baseCtx != nil && rt.baseCtx.Err() != nil) {
		rt.mu.Unlock()
		return
	}
	rt.providerOpsQueue = append(rt.providerOpsQueue, deferredProviderOpsBatch{
		hub: ph,
		ops: slices.Clone(ops),
	})
	shouldStart := !rt.providerOpsRunning
	if shouldStart {
		rt.providerOpsRunning = true
		rt.providerOpsWG.Add(1)
	}
	rt.mu.Unlock()
	if shouldStart {
		go rt.runDeferredProviderOpsWorker()
	}
}

func (rt *Runtime) runDeferredProviderOpsWorker() {
	defer rt.providerOpsWG.Done()
	for {
		rt.mu.Lock()
		if len(rt.providerOpsQueue) == 0 || (rt.baseCtx != nil && rt.baseCtx.Err() != nil) {
			rt.providerOpsQueue = nil
			rt.providerOpsRunning = false
			rt.mu.Unlock()
			return
		}
		batch := rt.providerOpsQueue[0]
		rt.providerOpsQueue = rt.providerOpsQueue[1:]
		rt.mu.Unlock()
		rt.flushProviderOps(batch.hub, batch.ops)
	}
}

func (rt *Runtime) runClose(ctx context.Context) error {
	if rt == nil || rt.host == nil {
		return nil
	}
	rt.closeMu.Lock()
	if rt.closeStarted {
		done := rt.closeDone
		rt.closeMu.Unlock()
		if ctx == nil {
			<-done
			return rt.closeErr
		}
		select {
		case <-done:
			return rt.closeErr
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	rt.closeStarted = true
	done := make(chan struct{})
	rt.closeDone = done
	rt.closeMu.Unlock()

	defer close(done)

	// 1. 停止新闹钟触发、普通事件入队、后台归属唤醒与自动重启/供应商队列。
	rt.mu.Lock()
	rt.closing.Store(true)
	barrier1 := rt.clearAutoStartQueueLocked()
	rt.providerOpsQueue = nil
	rt.mu.Unlock()
	if barrier1 != nil {
		barrier1()
	}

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
			EventID: fmt.Sprintf("quit-%d", rt.hookSeq.Add(1)),
		})
		quitCancel()
	}

	// 3. 取消 baseCtx、关闭闹钟与实时缓冲，并等待所有后台协程排空。
	rt.mu.Lock()
	if rt.baseCancel != nil {
		rt.baseCancel()
	}
	barrier3 := rt.clearAutoStartQueueLocked()
	rt.providerOpsQueue = nil
	rt.mu.Unlock()
	if barrier3 != nil {
		barrier3()
	}

	if rt.alarms != nil {
		rt.alarms.Close()
	}
	if rt.liveHub != nil {
		rt.liveHub.Close()
	}
	rt.hookWG.Wait()
	rt.stateSyncWG.Wait()
	rt.providerOpsWG.Wait()
	rt.serviceLifecycleWG.Wait()

	// 4. 关闭宿主子进程（OpShutdown → 插件本地 OnShutdown）、回收租约与内部子系统。
	err := rt.host.Close(ctx)
	rt.closeAllLeases()
	rt.closeSubsystems()
	rt.closeErr = err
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

// lookupTrustedSessionOwner 仅查询持久化可信会话归属（Summary.Owner），绝不回退至创建者或通知发布者。
func (rt *Runtime) lookupTrustedSessionOwner(ctx context.Context, sessionID string) string {
	if rt == nil {
		return ""
	}
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return ""
	}
	rt.mu.RLock()
	fn := rt.sessionOwnerFn
	rt.mu.RUnlock()
	if fn != nil {
		if owner := strings.TrimSpace(fn(ctx, sid)); owner != "" {
			return owner
		}
	}
	return rt.cachedTrustedOwner(sid)
}

func (rt *Runtime) cachedTrustedOwner(sid string) string {
	if v, ok := rt.ownedSessCache.Load(sid); ok {
		if s, okStr := v.(string); okStr {
			return strings.TrimSpace(s)
		}
	}
	return ""
}

func (rt *Runtime) cachedCreatorWakeTarget(sid string) string {
	if v, ok := rt.creatorWakeTargets.Load(sid); ok {
		if s, okStr := v.(string); okStr {
			return strings.TrimSpace(s)
		}
	}
	return ""
}

// resolveWakeTargets 构造纯业务唤醒目标列表（绝不反向授予 sessions.read(scope=owned) 数据读取权限）。
func (rt *Runtime) resolveWakeTargets(ev pluginapi.HookEvent, trustedOwner, extraCreator string) []string {
	sid := strings.TrimSpace(ev.SessionID)
	if sid == "" {
		return nil
	}
	switch ev.Name {
	case pluginapi.EventTurnFinished, pluginapi.EventSessionOpened, pluginapi.EventSessionDeleted:
	default:
		return nil
	}
	var out []string
	addTarget := func(pid string) {
		pid = strings.TrimSpace(pid)
		if pid == "" || slices.Contains(out, pid) {
			return
		}
		out = append(out, pid)
	}
	addTarget(trustedOwner)
	addTarget(extraCreator)
	addTarget(rt.cachedCreatorWakeTarget(sid))
	if rt.notifs != nil && (ev.Name == pluginapi.EventSessionOpened || ev.Name == pluginapi.EventSessionDeleted) {
		for _, pid := range rt.notifs.FindPluginsBySession(sid) {
			addTarget(pid)
		}
	}
	return out
}

func (rt *Runtime) recordDeletedSessionSnapshots(snaps []capext.DeletedSessionSnapshot, deletedIDs []string) {
	if rt == nil {
		return
	}
	recorded := make(map[string]struct{}, len(snaps)+len(deletedIDs))
	storeSnap := func(sid, owner, cwd string) {
		sid = strings.TrimSpace(sid)
		if sid == "" {
			return
		}
		recorded[sid] = struct{}{}
		owner = strings.TrimSpace(owner)
		if owner == "" {
			owner = rt.cachedTrustedOwner(sid)
		}
		wakeCreator := rt.cachedCreatorWakeTarget(sid)
		rt.storeDeletedSnapBounded(sid, deletedSessionCacheEntry{
			owner:       owner,
			cwd:         strings.TrimSpace(cwd),
			wakeCreator: wakeCreator,
		})
		rt.ownedSessCache.Delete(sid)
		rt.creatorWakeTargets.Delete(sid)
		if rt.liveHub != nil {
			rt.liveHub.DeleteSession(sid)
		}
	}
	for _, s := range snaps {
		storeSnap(s.SessionID, s.Owner, s.CWD)
	}
	for _, id := range deletedIDs {
		sid := strings.TrimSpace(id)
		if _, done := recorded[sid]; !done {
			storeSnap(sid, "", "")
		}
	}
}

func (rt *Runtime) storeDeletedSnapBounded(sid string, entry deletedSessionCacheEntry) {
	count := 0
	rt.deletedSnapCache.Range(func(_, _ any) bool {
		count++
		return count < maxDeletedSnapCacheItems
	})
	if count >= maxDeletedSnapCacheItems {
		rt.deletedSnapCache.Range(func(k, _ any) bool {
			rt.deletedSnapCache.Delete(k)
			return false
		})
	}
	rt.deletedSnapCache.Store(sid, entry)
}

func (rt *Runtime) popDeletedSessionSnapshot(sid string) deletedSessionCacheEntry {
	if v, ok := rt.deletedSnapCache.LoadAndDelete(sid); ok {
		if entry, okEntry := v.(deletedSessionCacheEntry); okEntry {
			return entry
		}
	}
	return deletedSessionCacheEntry{}
}

func (rt *Runtime) clearSessionEventCaches(sid string) {
	rt.ownedSessCache.Delete(sid)
	rt.creatorWakeTargets.Delete(sid)
	rt.telemetrySeq.Delete(sid)
}

func (rt *Runtime) scheduleServiceLifecycle(restartOrder []string, triggerAutoStart bool) {
	if rt == nil || rt.host == nil || (len(restartOrder) == 0 && !triggerAutoStart) {
		return
	}
	var pendingBarrier func()
	if triggerAutoStart {
		pendingBarrier = rt.host.BeginAutoStartBarrier()
	}
	rt.mu.Lock()
	if rt.IsClosed() || rt.closing.Load() {
		rt.mu.Unlock()
		if pendingBarrier != nil {
			pendingBarrier()
		}
		return
	}
	if len(restartOrder) > 0 {
		if rt.restartPending == nil {
			rt.restartPending = make(map[string]struct{}, len(restartOrder))
		}
		for _, raw := range restartOrder {
			pid := strings.TrimSpace(raw)
			if pid == "" {
				continue
			}
			if _, dup := rt.restartPending[pid]; dup {
				continue
			}
			rt.restartPending[pid] = struct{}{}
			rt.restartQueue = append(rt.restartQueue, pid)
		}
	}
	var redundantBarrier func()
	if triggerAutoStart {
		rt.needAutoStart = true
		if rt.autoStartBarrier == nil {
			rt.autoStartBarrier = pendingBarrier
		} else {
			redundantBarrier = pendingBarrier
		}
	}
	shouldStartWorker := !rt.restartRunning && (len(rt.restartQueue) > 0 || rt.needAutoStart)
	if shouldStartWorker {
		rt.restartRunning = true
		rt.serviceLifecycleWG.Add(1)
	}
	rt.mu.Unlock()

	if redundantBarrier != nil {
		redundantBarrier()
	}
	if shouldStartWorker {
		go rt.runServiceLifecycleWorker()
	}
}

func (rt *Runtime) runServiceLifecycleWorker() {
	defer rt.serviceLifecycleWG.Done()
	for {
		rt.mu.Lock()
		if rt.IsClosed() {
			barrier := rt.clearAutoStartQueueLocked()
			rt.restartRunning = false
			rt.mu.Unlock()
			if barrier != nil {
				barrier()
			}
			return
		}
		if len(rt.restartQueue) > 0 {
			pid := rt.restartQueue[0]
			rt.restartQueue = rt.restartQueue[1:]
			delete(rt.restartPending, pid)
			rt.mu.Unlock()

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
		if rt.needAutoStart {
			rt.needAutoStart = false
			barrier := rt.autoStartBarrier
			rt.autoStartBarrier = nil
			rt.mu.Unlock()
			rt.host.StartAutoPlugins(rt.workerBaseCtx())
			if barrier != nil {
				barrier()
			}
			continue
		}
		rt.restartRunning = false
		rt.mu.Unlock()
		return
	}
}

func (rt *Runtime) workerBaseCtx() context.Context {
	if rt != nil && rt.baseCtx != nil {
		return rt.baseCtx
	}
	return context.Background()
}

func (rt *Runtime) clearAutoStartQueueLocked() func() {
	rt.restartQueue = nil
	clear(rt.restartPending)
	rt.needAutoStart = false
	barrier := rt.autoStartBarrier
	rt.autoStartBarrier = nil
	return barrier
}

func (rt *Runtime) clearServiceLifecycleQueue() {
	rt.mu.Lock()
	barrier := rt.clearAutoStartQueueLocked()
	rt.mu.Unlock()
	if barrier != nil {
		barrier()
	}
}
