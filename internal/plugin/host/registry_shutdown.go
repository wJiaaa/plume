// 宿主幂等关停回收、清理错误汇总与运行时状态/统计观测接口。
package pluginhost

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
)

// Close 拒绝所有新请求，取消全部在途启动，关闭 UI 合批器；
// 所有首次、并发或重复调用均共享等待同一后台全量清理（涵盖活跃实例、在途启动、退役实例及 Refresh 摘表收尾中的实例），
// 仅当全部进程名额归零且清理完成后才返回 nil；调用方 ctx 或 CloseBudget 先耗尽时必须返回错误，绝不提前返回 nil。
func (h *Host) Close(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	waitCtx, cancel := context.WithTimeout(ctx, h.cfg.CloseBudget)
	defer cancel()

	doneCh := h.startCloseOnce()

	// 若清理此前已彻底完成，直接确定性核对归零并返回 nil。
	select {
	case <-doneCh:
		return h.verifyCloseSettled()
	default:
	}

	select {
	case <-doneCh:
		return h.verifyCloseSettled()
	case <-waitCtx.Done():
		return fmt.Errorf("plugin host close exceeded budget: %w", waitCtx.Err())
	}
}

func (h *Host) verifyCloseSettled() error {
	h.mu.RLock()
	rem := h.reservedProcs
	closeErr := h.closeErr
	h.mu.RUnlock()
	if rem != 0 {
		remErr := fmt.Errorf("plugin host close finished with %d outstanding process reservations", rem)
		if closeErr != nil {
			return errors.Join(closeErr, remErr)
		}
		return remErr
	}
	return closeErr
}

func (h *Host) recordCloseCleanupErr(err error) {
	if err == nil {
		return
	}
	h.mu.Lock()
	h.closeErrs = append(h.closeErrs, err)
	h.mu.Unlock()
}

func (h *Host) startCloseOnce() <-chan struct{} {
	h.mu.Lock()
	if h.closeStarted {
		doneCh := h.closeDone
		h.mu.Unlock()
		return doneCh
	}
	h.closed.Store(true)
	h.closeStarted = true
	doneCh := make(chan struct{})
	h.closeDone = doneCh

	instSet := make(map[*runningInstance]struct{}, len(h.allInsts))
	var (
		startCancels []context.CancelFunc
		builtins     []*builtinEntry
	)
	for _, ps := range h.pendingStarts {
		startCancels = append(startCancels, ps.cancel)
	}
	for inst := range h.allInsts {
		instSet[inst] = struct{}{}
	}
	for _, ep := range h.externals {
		ep.mu.Lock()
		if ep.startCancel != nil {
			startCancels = append(startCancels, ep.startCancel)
			ep.clearStartingLocked()
		}
		if ep.activeInst != nil {
			instSet[ep.activeInst] = struct{}{}
			ep.activeInst = nil
		}
		for _, ri := range ep.retired {
			instSet[ri] = struct{}{}
		}
		ep.retired = nil
		ep.state = StateStopping
		ep.mu.Unlock()
	}
	for _, b := range h.builtins {
		builtins = append(builtins, b)
	}
	insts := make([]*runningInstance, 0, len(instSet))
	for inst := range instSet {
		insts = append(insts, inst)
	}
	h.mu.Unlock()

	// 在释放 L1 锁 h.mu 之后再清零并派发 Steward 回调，彻底杜绝回调重入 Host 方法引发自锁或 ABBA 死锁。
	if h.steward != nil {
		h.steward.clear()
	}

	go h.runCloseOnce(doneCh, insts, startCancels, builtins)
	return doneCh
}

func (h *Host) runCloseOnce(
	doneCh chan struct{},
	insts []*runningInstance,
	startCancels []context.CancelFunc,
	builtins []*builtinEntry,
) {
	defer close(doneCh)

	for _, cfn := range startCancels {
		cfn()
	}
	if h.uiBatch != nil {
		h.uiBatch.Close()
	}
	for _, b := range builtins {
		b.stop()
	}

	grace := h.cfg.ShutdownGrace
	if half := h.cfg.CloseBudget / 2; half < grace {
		grace = half
	}
	if grace < 0 {
		grace = 0
	}

	seenInsts := make(map[*runningInstance]struct{}, len(insts))
	var wg sync.WaitGroup
	for _, inst := range insts {
		seenInsts[inst] = struct{}{}
		wg.Add(1)
		go func(ri *runningInstance) {
			defer wg.Done()
			var timer *time.Timer
			if grace > 0 {
				timer = time.AfterFunc(grace, func() {
					ri.forceKill()
				})
			} else {
				ri.forceKill()
			}
			_ = ri.terminate(grace > 0, grace)
			if timer != nil {
				timer.Stop()
			}
			ri.reportCloseCleanupErr()
		}(inst)
	}

	wg.Wait()
	h.startWG.Wait()
	for _, b := range builtins {
		<-b.doneCh
	}

	// 兜底强杀在途启动尾声新登记的实例，并严格等待全部全局进程名额（含 Refresh 摘表中的退役实例 Wait）归零。
	for {
		h.mu.Lock()
		rem := h.reservedProcs
		zeroCh := h.zeroProcsCh
		var leftover []*runningInstance
		for inst := range h.allInsts {
			leftover = append(leftover, inst)
		}
		h.mu.Unlock()

		for _, ri := range leftover {
			seenInsts[ri] = struct{}{}
			ri.forceKill()
			_ = ri.terminate(false, 0)
			ri.reportCloseCleanupErr()
		}
		if rem == 0 || zeroCh == nil {
			break
		}
		<-zeroCh
	}

	// 在发布 doneCh 前再次汇总所有涉及实例的实际清理错误，确保首次、并发与重复 Close 看到同一共享结果。
	for ri := range seenInsts {
		ri.reportCloseCleanupErr()
	}
	h.mu.Lock()
	h.closeErr = errors.Join(h.closeErrs...)
	h.mu.Unlock()
}

// Stats 返回宿主非敏感观测统计。
func (h *Host) Stats() HostStats {
	return HostStats{
		LaunchAttempts: h.launchAttempts.Load(),
		RunningProcs:   h.countRunningProcesses(),
		DroppedHooks:   h.droppedHooks.Load(),
		DeniedCaps:     h.deniedCaps.Load(),
		DroppedUI:      h.droppedUI.Load(),
		Restarts:       h.totalRestarts.Load(),
	}
}

// RunningPID 返回指定外部插件当前存活子进程的 PID（无运行实例时返回 0, false）。
func (h *Host) RunningPID(pluginID string) (int, bool) {
	h.mu.RLock()
	ep := h.externals[pluginID]
	h.mu.RUnlock()
	if ep == nil {
		return 0, false
	}
	ep.mu.Lock()
	defer ep.mu.Unlock()
	if ep.activeInst == nil {
		return 0, false
	}
	return ep.activeInst.pid, true
}

// InstanceGeneration 返回指定插件当前活跃运行实例的唯一实例代际（无运行实例时返回 "", false）。
func (h *Host) InstanceGeneration(pluginID string) (string, bool) {
	h.mu.RLock()
	b := h.builtins[pluginID]
	ep := h.externals[pluginID]
	h.mu.RUnlock()
	if b != nil {
		return b.instanceGen, true
	}
	if ep == nil {
		return "", false
	}
	ep.mu.Lock()
	defer ep.mu.Unlock()
	if ep.activeInst == nil {
		return "", false
	}
	return ep.activeInst.instanceGen, true
}

// State 返回指定外部插件当前所处状态机节点。
func (h *Host) State(pluginID string) (RuntimeState, bool) {
	h.mu.RLock()
	ep := h.externals[pluginID]
	h.mu.RUnlock()
	if ep == nil {
		return "", false
	}
	ep.mu.Lock()
	defer ep.mu.Unlock()
	if open, _ := ep.breaker.isOpen(h.clock.Now()); open {
		return StateOpenCircuit, true
	}
	return ep.state, true
}

func (h *Host) countRunningProcesses() int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.reservedProcs
}
