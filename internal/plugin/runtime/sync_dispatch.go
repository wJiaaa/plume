// sync_dispatch.go 负责宿主目录变更后的原子内存对账窗口与回调触发的跨进程 providerOps 后台串行调度，防止在 startDone 或写锁内同步重入自锁。
package pluginruntime

import (
	"slices"

	"plume/internal/plugin/runtime/extproviders"
)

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
	if rt.baseCtx != nil && rt.baseCtx.Err() != nil {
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

func (rt *Runtime) clearDeferredProviderOpsQueue() {
	rt.mu.Lock()
	rt.providerOpsQueue = nil
	rt.mu.Unlock()
}
