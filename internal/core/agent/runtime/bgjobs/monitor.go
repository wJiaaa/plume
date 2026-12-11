// monitor.go 实现后台 monitor 工具的流式行清洗、1s/10s 分批送达、4000 字尾窗、100~1000 事件上限与 10min~1h 空闲自停。
package bgjobs

import (
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"plume/internal/infra/redact"
)

// MonitorGatherDelay 等常量定义后台监视器输出聚批延迟、最小投递间隔与单次字符限额。
const (
	MonitorGatherDelay        = 1 * time.Second
	MonitorMinInterval        = 10 * time.Second
	MonitorDeliveryMaxChars   = 4_000
	MonitorLineMaxChars       = 1_000
	MonitorPartialMaxChars    = 4_096
	MonitorDefaultMaxEvents   = 100
	MonitorMinMaxEvents       = 1
	MonitorMaxMaxEvents       = 1_000
	MonitorDefaultIdleTimeout = 10 * time.Minute
	MonitorMinIdleTimeout     = 1 * time.Second
	MonitorMaxIdleTimeout     = 1 * time.Hour
)

// MonitorConfig 定义单个 monitor 监视任务的参数与可测试时钟注入。
type MonitorConfig struct {
	JobID       string
	Command     string
	LogPath     string
	MaxEvents   int
	IdleTimeout time.Duration
	GatherDelay time.Duration
	MinInterval time.Duration
	OnBatch     func(payload string)
	OnSelfStop  func(reason string)
}

// ClampMonitorLimits 将 max_events 与 idle_timeout 钳位到规范允许区间。
func ClampMonitorLimits(maxEvents int, idleTimeout time.Duration) (int, time.Duration) {
	if maxEvents <= 0 {
		maxEvents = MonitorDefaultMaxEvents
	}
	if maxEvents < MonitorMinMaxEvents {
		maxEvents = MonitorMinMaxEvents
	}
	if maxEvents > MonitorMaxMaxEvents {
		maxEvents = MonitorMaxMaxEvents
	}
	if idleTimeout <= 0 {
		idleTimeout = MonitorDefaultIdleTimeout
	}
	if idleTimeout < MonitorMinIdleTimeout {
		idleTimeout = MonitorMinIdleTimeout
	}
	if idleTimeout > MonitorMaxIdleTimeout {
		idleTimeout = MonitorMaxIdleTimeout
	}
	return maxEvents, idleTimeout
}

// CleanMonitorLine 按旧版 monitor-lines.ts 规范清洗单行：
// 1. 截断最后一个非尾部 \r 之前被覆写的进度条内容；
// 2. 剥离 CSI/OSC/ESC ANSI 转义序列与非法控制字符；
// 3. 按 1000 字符上限截断补 …。
func CleanMonitorLine(raw string) string {
	if raw == "" {
		return ""
	}
	s := raw
	if len(s) >= 2 {
		if idx := strings.LastIndexByte(s[:len(s)-1], '\r'); idx >= 0 {
			s = s[idx+1:]
		}
	}
	s = ansiStripRe.ReplaceAllString(s, "")
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < 0x20 && c != '\t' {
			continue
		}
		if c == 0x7f {
			continue
		}
		b.WriteByte(c)
	}
	cleaned := strings.TrimRight(b.String(), " \t\r")
	if runes := []rune(cleaned); len(runes) > MonitorLineMaxChars {
		cleaned = string(runes[:MonitorLineMaxChars-1]) + "…"
	}
	return cleaned
}

// CleanMonitorTail 对自然退出时的末尾输出应用与流式监视完全一致的行清洗和 4000 字尾窗截断。
func CleanMonitorTail(raw string) string {
	raw = strings.ReplaceAll(raw, "\r\n", "\n")
	lines := strings.Split(raw, "\n")
	var cleaned []string
	for _, l := range lines {
		if c := CleanMonitorLine(l); c != "" {
			cleaned = append(cleaned, c)
		}
	}
	kept, dropped := trimTailLines(cleaned, MonitorDeliveryMaxChars)
	out := strings.Join(kept, "\n")
	if dropped > 0 {
		out = fmt.Sprintf("[%d earlier lines omitted]\n%s", dropped, out)
	}
	return redact.Text(out)
}

type monitorRunner struct {
	cfg         MonitorConfig
	mu          sync.Mutex
	partial     string
	pending     []string
	sentEvents  int
	lastSentAt  time.Time
	lastEventAt time.Time
	selfStopped bool
	closed      bool
	stopCh      chan struct{}
	wakeCh      chan struct{}
	doneCh      chan struct{}
}

func newMonitorRunner(cfg MonitorConfig) *monitorRunner {
	cfg.MaxEvents, cfg.IdleTimeout = ClampMonitorLimits(cfg.MaxEvents, cfg.IdleTimeout)
	if cfg.GatherDelay <= 0 {
		cfg.GatherDelay = MonitorGatherDelay
	}
	if cfg.MinInterval <= 0 {
		cfg.MinInterval = MonitorMinInterval
	}
	now := time.Now()
	m := &monitorRunner{
		cfg:         cfg,
		lastEventAt: now,
		stopCh:      make(chan struct{}),
		wakeCh:      make(chan struct{}, 1),
		doneCh:      make(chan struct{}),
	}
	go m.loop()
	return m
}

// Feed 线程安全地向监视器缓冲注入新输出分片并触发聚批投递调度。
func (m *monitorRunner) Feed(chunk string) {
	if chunk == "" {
		return
	}
	m.mu.Lock()
	if m.closed || m.selfStopped {
		m.mu.Unlock()
		return
	}
	m.partial += strings.ReplaceAll(chunk, "\r\n", "\n")
	added := false
	for {
		nl := strings.IndexByte(m.partial, '\n')
		if nl >= 0 {
			line := CleanMonitorLine(m.partial[:nl])
			m.partial = m.partial[nl+1:]
			if line != "" {
				m.pending = append(m.pending, line)
				m.lastEventAt = time.Now()
				added = true
			}
			continue
		}
		if utf8.RuneCountInString(m.partial) >= MonitorPartialMaxChars {
			runes := []rune(m.partial)
			line := CleanMonitorLine(string(runes[:MonitorPartialMaxChars]))
			m.partial = string(runes[MonitorPartialMaxChars:])
			if line != "" {
				m.pending = append(m.pending, line)
				m.lastEventAt = time.Now()
				added = true
			}
			continue
		}
		break
	}
	hitLimit := m.sentEvents+len(m.pending) >= m.cfg.MaxEvents
	m.mu.Unlock()
	if added || hitLimit {
		select {
		case m.wakeCh <- struct{}{}:
		default:
		}
	}
}

// SelfStopped 线程安全地报告监视器是否因触发自停条件而主动结束。
func (m *monitorRunner) SelfStopped() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.selfStopped
}

// Close 并发安全且幂等地停止监视器内部定时器并标记关闭。
func (m *monitorRunner) Close() {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.closed = true
	close(m.stopCh)
	m.mu.Unlock()
	<-m.doneCh
}

func (m *monitorRunner) loop() {
	defer close(m.doneCh)
	var flushTimer *time.Timer
	var flushC <-chan time.Time
	idleTimer := time.NewTimer(m.cfg.IdleTimeout)
	defer func() {
		if flushTimer != nil {
			flushTimer.Stop()
		}
		idleTimer.Stop()
	}()

	resetIdle := func(d time.Duration) {
		if !idleTimer.Stop() {
			select {
			case <-idleTimer.C:
			default:
			}
		}
		idleTimer.Reset(d)
	}

	for {
		select {
		case <-m.stopCh:
			return
		case <-m.wakeCh:
			m.mu.Lock()
			hasPending := len(m.pending) > 0
			hitLimit := m.sentEvents+len(m.pending) >= m.cfg.MaxEvents
			lastSent := m.lastSentAt
			m.mu.Unlock()

			resetIdle(m.cfg.IdleTimeout)
			if hitLimit {
				if flushTimer != nil {
					flushTimer.Stop()
					flushTimer = nil
					flushC = nil
				}
				m.flushAndMaybeStop(fmt.Sprintf("reached max_events limit (%d)", m.cfg.MaxEvents), true)
				return
			}
			if hasPending && flushTimer == nil {
				now := time.Now()
				wait := m.cfg.GatherDelay
				if !lastSent.IsZero() {
					minNext := lastSent.Add(m.cfg.MinInterval)
					if minNext.After(now.Add(wait)) {
						wait = time.Until(minNext)
					}
				}
				flushTimer = time.NewTimer(max(wait, time.Millisecond))
				flushC = flushTimer.C
			}
		case <-flushC:
			flushTimer = nil
			flushC = nil
			if m.flushAndMaybeStop("", false) {
				return
			}
		case <-idleTimer.C:
			m.flushAndMaybeStop(fmt.Sprintf("idle timeout (%s without new output)", m.cfg.IdleTimeout), true)
			return
		}
	}
}

func (m *monitorRunner) flushAndMaybeStop(stopReason string, forceStop bool) bool {
	m.mu.Lock()
	if m.closed || m.selfStopped {
		m.mu.Unlock()
		return true
	}
	if forceStop && strings.TrimSpace(m.partial) != "" {
		if line := CleanMonitorLine(m.partial); line != "" {
			m.pending = append(m.pending, line)
		}
		m.partial = ""
	}
	batch := m.pending
	m.pending = nil
	if len(batch) > 0 {
		m.sentEvents += len(batch)
		m.lastSentAt = time.Now()
	}
	if !forceStop && m.sentEvents >= m.cfg.MaxEvents {
		forceStop = true
		stopReason = fmt.Sprintf("reached max_events limit (%d)", m.cfg.MaxEvents)
	}
	if forceStop {
		m.selfStopped = true
	}
	m.mu.Unlock()

	if len(batch) > 0 || forceStop {
		kept, dropped := trimTailLines(batch, MonitorDeliveryMaxChars)
		var body strings.Builder
		if dropped > 0 {
			fmt.Fprintf(&body, "[%d earlier lines omitted; full log: %s]\n", dropped, m.cfg.LogPath)
		}
		if len(kept) > 0 {
			body.WriteString(strings.Join(kept, "\n"))
		}
		if forceStop {
			if body.Len() > 0 {
				body.WriteString("\n")
			}
			fmt.Fprintf(&body, "[Monitor stopped: %s]", stopReason)
		}
		if m.cfg.OnBatch != nil {
			payload := fmt.Sprintf("<background_monitor id=%q command=%q>\n%s\n</background_monitor>",
				m.cfg.JobID, redact.Text(m.cfg.Command), redact.Text(body.String()))
			m.cfg.OnBatch(payload)
		}
	}
	if forceStop && m.cfg.OnSelfStop != nil {
		// 异步触发强杀，避免调用方在 OnSelfStop 内反向 Close() 产生自死锁。
		go m.cfg.OnSelfStop(stopReason)
	}
	return forceStop
}

func trimTailLines(lines []string, maxChars int) (kept []string, dropped int) {
	if len(lines) == 0 {
		return nil, 0
	}
	total := 0
	start := len(lines)
	for i := len(lines) - 1; i >= 0; i-- {
		need := utf8.RuneCountInString(lines[i])
		if start < len(lines) {
			need++
		}
		if total+need > maxChars && start < len(lines) {
			break
		}
		total += need
		start = i
	}
	return lines[start:], start
}
