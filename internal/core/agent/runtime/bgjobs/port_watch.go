// port_watch.go 用一个定时器替所有运行中的后台命令查监听端口：一次系统快照同时核对全部命令，不再各扫各的。
package bgjobs

import (
	"context"
	"time"
)

const (
	portWatchSteadyInterval = 10 * time.Second
	// portWatchMergeWindow 内到期的检查并进同一次快照：快照一次要上百毫秒，先后启动的几个命令不值得各做一次。
	portWatchMergeWindow = 250 * time.Millisecond
)

// needsPortProbeLocked 报告任务是否还要靠监听端口认出它是常驻服务；调用方持有 e.mu。
func (e *jobEntry) needsPortProbeLocked() bool {
	return e.finishedAt == nil && e.kind == KindCommand && !e.standing && e.pid > 0
}

// schedulePortProbeLocked 给新任务排好第一次检查，并保证共用的定时器在跑；调用方持有 m.mu。
func (m *Manager) schedulePortProbeLocked(entry *jobEntry) {
	if entry.kind != KindCommand || len(m.listenProbeDelays) == 0 || m.listenProbeDelays[0] <= 0 {
		return
	}
	entry.probeAt = time.Now().Add(m.listenProbeDelays[0])
	if m.portWatchStop == nil {
		ctx, cancel := context.WithCancel(context.Background())
		m.portWatchStop = cancel
		go m.watchPorts(ctx)
		return
	}
	select {
	case m.portWatchWake <- struct{}{}:
	default:
	}
}

func (m *Manager) nextPortProbeLocked() (at time.Time, pending bool) {
	for _, e := range m.jobs {
		e.mu.Lock()
		waiting := e.needsPortProbeLocked() && !e.probeAt.IsZero()
		e.mu.Unlock()
		if waiting && (!pending || e.probeAt.Before(at)) {
			at, pending = e.probeAt, true
		}
	}
	return at, pending
}

// stopIdlePortWatchLocked 在没有任务要查时停掉定时器，正在进行的系统快照也一并取消；调用方持有 m.mu。
func (m *Manager) stopIdlePortWatchLocked() (stopped bool) {
	if _, pending := m.nextPortProbeLocked(); pending {
		return false
	}
	if m.portWatchStop != nil {
		m.portWatchStop()
		m.portWatchStop = nil
	}
	return true
}

func (m *Manager) watchPorts(ctx context.Context) {
	for {
		m.mu.Lock()
		// 已取消说明这一轮被停掉了，新任务会另起一轮，不能去动它的状态。
		if ctx.Err() != nil || m.stopIdlePortWatchLocked() {
			m.mu.Unlock()
			return
		}
		at, _ := m.nextPortProbeLocked()
		m.mu.Unlock()

		timer := time.NewTimer(time.Until(at))
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-m.portWatchWake:
			timer.Stop()
			continue
		case <-timer.C:
		}
		m.ProbeStanding(ctx, "")
		// 快照期间旧轮次可能已取消并被新任务替换，加锁前后均复检以避免推进新任务的探测步进。
		if ctx.Err() != nil {
			return
		}
		m.mu.Lock()
		if ctx.Err() != nil {
			m.mu.Unlock()
			return
		}
		m.advancePortProbesLocked(time.Now())
		m.mu.Unlock()
	}
}

// advancePortProbesLocked 在一次快照之后给每个任务排下一次。快照对所有任务都有效，
// 所以快到期的算查过了；进入稳定期的一起对齐到同一时刻，之后每 10 秒总共只扫一次。
func (m *Manager) advancePortProbesLocked(now time.Time) {
	for _, e := range m.jobs {
		steady := e.probeStep >= len(m.listenProbeDelays)
		if e.probeAt.IsZero() || (!steady && e.probeAt.After(now.Add(portWatchMergeWindow))) {
			continue
		}
		wait := portWatchSteadyInterval
		if e.probeStep++; e.probeStep < len(m.listenProbeDelays) {
			wait = m.listenProbeDelays[e.probeStep]
		}
		e.probeAt = now.Add(wait)
		if wait <= 0 {
			e.probeAt = time.Time{}
		}
	}
}
