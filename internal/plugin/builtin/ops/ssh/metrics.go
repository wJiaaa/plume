// metrics.go 实现每 5 秒一次的远端 CPU/内存/磁盘/网速监控采集与失焦暂停机制（失焦时零网络发包）。
package sshops

import (
	"context"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// MetricsInterval 为资源监控采集周期（5 秒）。
const MetricsInterval = 5 * time.Second

// MetricsProbeCommand 是单次采样远端 Linux 主机 CPU/内存/磁盘/网卡累计字节的只读命令。
const MetricsProbeCommand = `sh -c 'echo __CPU__; head -n 1 /proc/stat 2>/dev/null; echo __MEM__; grep -E "^(MemTotal|MemAvailable|MemFree|Buffers|Cached):" /proc/meminfo 2>/dev/null; echo __DISK__; df -Pk / 2>/dev/null | tail -n 1; echo __NET__; tail -n +3 /proc/net/dev 2>/dev/null'`

type rawSample struct {
	cpuIdle, cpuTotal uint64
	netRx, netTx      uint64
	at                time.Time
}

// MetricsExecutor 抽象远端采样执行器，便于生产接 *LiveSession、测试注入探针统计发包次数。
type MetricsExecutor interface {
	SessionID() string
	Sample(ctx context.Context, cmd string) (string, error)
}

type liveMetricsTarget struct {
	ls *LiveSession
}

func (t liveMetricsTarget) SessionID() string { return t.ls.ID }
func (t liveMetricsTarget) IsConnected() bool { return t.ls != nil && t.ls.Snapshot().Connected }
func (t liveMetricsTarget) Sample(ctx context.Context, cmd string) (string, error) {
	out := t.ls.Exec(ctx, cmd, 16*1024)
	if out.Err != nil {
		return "", out.Err
	}
	return out.Output, nil
}

// NewLiveMetricsTarget 将活跃 SSH 会话适配为监控采样目标。
func NewLiveMetricsTarget(ls *LiveSession) MetricsExecutor {
	return liveMetricsTarget{ls: ls}
}

// MetricsPoller 按 5 秒间隔轮询当前活跃连接的资源指标；当窗口失焦或离开 SSH 页时立即暂停不发包。
type MetricsPoller struct {
	interval time.Duration
	active   atomic.Bool
	onUpdate func(sessionID string, snap MetricsSnapshot)

	mu          sync.Mutex
	target      MetricsExecutor
	activeProbe func() bool
	prev        map[string]rawSample
	cancel      context.CancelFunc
	done        chan struct{}
}

// NewMetricsPoller 创建可按焦点暂停的 5s 资源监控轮询器。
func NewMetricsPoller(interval time.Duration, onUpdate func(sessionID string, snap MetricsSnapshot)) *MetricsPoller {
	if interval <= 0 {
		interval = MetricsInterval
	}
	return &MetricsPoller{
		interval: interval,
		onUpdate: onUpdate,
		prev:     map[string]rawSample{},
	}
}

// SetActive 设置监控轮询是否处于聚焦活跃态（false 时完全暂停发包）。
func (m *MetricsPoller) SetActive(active bool) {
	m.active.Store(active)
}

// SetActiveProbe 注入实时活跃探针回调；每次采样与状态查询时实时评估，返回 false 时零发包暂停。
func (m *MetricsPoller) SetActiveProbe(fn func() bool) {
	m.mu.Lock()
	m.activeProbe = fn
	m.mu.Unlock()
}

// IsActive 返回当前是否允许发送监控采样包。
func (m *MetricsPoller) IsActive() bool {
	if !m.active.Load() {
		return false
	}
	m.mu.Lock()
	probe := m.activeProbe
	m.mu.Unlock()
	if probe != nil && !probe() {
		return false
	}
	return true
}

// SetTarget 切换当前需要采集的活跃会话目标（传 nil 表示无活跃连接）。
func (m *MetricsPoller) SetTarget(target MetricsExecutor) {
	m.mu.Lock()
	m.target = target
	m.mu.Unlock()
}

// ForgetSession 清理已断开或关闭会话的历史采样基线，并在其为当前监控目标时同步清零。
func (m *MetricsPoller) ForgetSession(sessionID string) {
	if sessionID == "" {
		return
	}
	m.mu.Lock()
	delete(m.prev, sessionID)
	if m.target != nil && m.target.SessionID() == sessionID {
		m.target = nil
	}
	m.mu.Unlock()
}

// Start 启动绑定生命周期 ctx 的后台周期采样协程。
func (m *MetricsPoller) Start(ctx context.Context) {
	m.mu.Lock()
	if m.cancel != nil {
		m.mu.Unlock()
		return
	}
	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	m.cancel = cancel
	m.done = done
	m.mu.Unlock()

	go func() {
		defer close(done)
		ticker := time.NewTicker(m.interval)
		defer ticker.Stop()
		for {
			select {
			case <-runCtx.Done():
				return
			case <-ticker.C:
				m.PollOnce(runCtx)
			}
		}
	}()
}

// Stop 取消后台协程并等待其退出。
func (m *MetricsPoller) Stop() {
	m.mu.Lock()
	cancel := m.cancel
	done := m.done
	m.cancel = nil
	m.done = nil
	m.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if done != nil {
		<-done
	}
}

// PollOnce 执行单次采样；若未聚焦/离页（!IsActive）、无目标或目标已断开则零发包直接返回。
func (m *MetricsPoller) PollOnce(ctx context.Context) bool {
	if !m.IsActive() {
		return false
	}
	m.mu.Lock()
	target := m.target
	m.mu.Unlock()
	if target == nil {
		return false
	}
	if alive, ok := target.(interface{ IsConnected() bool }); ok && !alive.IsConnected() {
		m.ForgetSession(target.SessionID())
		return false
	}
	sampleCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()

	raw, err := target.Sample(sampleCtx, MetricsProbeCommand)
	sid := target.SessionID()
	now := time.Now()
	if err != nil {
		if m.onUpdate != nil {
			m.onUpdate(sid, MetricsSnapshot{UpdatedAt: now.UnixMilli(), Err: err.Error()})
		}
		return true
	}

	m.mu.Lock()
	prev, hasPrev := m.prev[sid]
	snap, nextRaw := ParseMetricsOutput(raw, prev, hasPrev, now)
	if m.target != nil && m.target.SessionID() == sid {
		m.prev[sid] = nextRaw
	}
	m.mu.Unlock()

	if m.onUpdate != nil {
		m.onUpdate(sid, snap)
	}
	return true
}

// ParseMetricsOutput 解析单次采样脚本输出并结合前帧差值计算 CPU% 与网卡上下行速率（B/s）。
func ParseMetricsOutput(raw string, prev rawSample, hasPrev bool, now time.Time) (MetricsSnapshot, rawSample) {
	snap := MetricsSnapshot{UpdatedAt: now.UnixMilli()}
	cur := rawSample{at: now}

	var section string
	memKB := map[string]uint64{}
	for _, line := range strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n") {
		trim := strings.TrimSpace(line)
		if trim == "" {
			continue
		}
		switch trim {
		case "__CPU__", "__MEM__", "__DISK__", "__NET__":
			section = trim
			continue
		}
		switch section {
		case "__CPU__":
			if strings.HasPrefix(trim, "cpu ") {
				fields := strings.Fields(trim)[1:]
				var vals []uint64
				for _, f := range fields {
					v, _ := strconv.ParseUint(f, 10, 64)
					vals = append(vals, v)
					cur.cpuTotal += v
				}
				if len(vals) >= 4 {
					cur.cpuIdle = vals[3]
					if len(vals) >= 5 {
						cur.cpuIdle += vals[4] // iowait
					}
				}
			}
		case "__MEM__":
			parts := strings.Fields(trim)
			if len(parts) >= 2 {
				key := strings.TrimSuffix(parts[0], ":")
				v, _ := strconv.ParseUint(parts[1], 10, 64)
				memKB[key] = v
			}
		case "__DISK__":
			parts := strings.Fields(trim)
			if len(parts) >= 4 {
				totKB, _ := strconv.ParseUint(parts[1], 10, 64)
				usedKB, _ := strconv.ParseUint(parts[2], 10, 64)
				snap.DiskTotalBytes = totKB * 1024
				snap.DiskUsedBytes = usedKB * 1024
			}
		case "__NET__":
			colon := strings.IndexByte(trim, ':')
			if colon < 0 {
				continue
			}
			iface := strings.TrimSpace(trim[:colon])
			if iface == "" || iface == "lo" {
				continue
			}
			fields := strings.Fields(trim[colon+1:])
			if len(fields) >= 9 {
				rx, _ := strconv.ParseUint(fields[0], 10, 64)
				tx, _ := strconv.ParseUint(fields[8], 10, 64)
				cur.netRx += rx
				cur.netTx += tx
			}
		}
	}

	if total := memKB["MemTotal"]; total > 0 {
		snap.MemTotalBytes = total * 1024
		avail := memKB["MemAvailable"]
		if avail == 0 {
			avail = memKB["MemFree"] + memKB["Buffers"] + memKB["Cached"]
		}
		if total > avail {
			snap.MemUsedBytes = (total - avail) * 1024
		}
	}
	if hasPrev && cur.cpuTotal > prev.cpuTotal {
		dTotal := cur.cpuTotal - prev.cpuTotal
		dIdle := uint64(0)
		if cur.cpuIdle > prev.cpuIdle {
			dIdle = cur.cpuIdle - prev.cpuIdle
		}
		if dTotal > 0 && dTotal >= dIdle {
			snap.CPUPercent = float64(dTotal-dIdle) * 100.0 / float64(dTotal)
		}
	}
	if hasPrev {
		dt := now.Sub(prev.at).Seconds()
		if dt > 0.05 {
			if cur.netRx >= prev.netRx {
				snap.NetRxBps = float64(cur.netRx-prev.netRx) / dt
			}
			if cur.netTx >= prev.netTx {
				snap.NetTxBps = float64(cur.netTx-prev.netTx) / dt
			}
		}
	}
	return snap, cur
}
