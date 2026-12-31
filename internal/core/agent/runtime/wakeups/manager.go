// manager.go 实现会话内唤醒与定时轮询的注册、查询、单条删除、按停批量取消、会话遗忘清理与撤回精确清理（每会话上限 10 项）。
package wakeups

import (
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

// MaxWakeupsPerSession 等常量限定每会话唤醒/定时任务条数、提示词长度与延迟区间边界。
const (
	MaxWakeupsPerSession = 10
	MaxPromptChars       = 4_000
	MaxReasonChars       = 200
	MinDelaySeconds      = 60
	MaxDelaySeconds      = 86_400 // 24h
	CronFirstMinOffset   = 60 * time.Second
	CronMaxAge           = 3 * 24 * time.Hour
	DefaultTickInterval  = 60 * time.Second
)

// Kind 区分一次性延迟检查、一次性定时和循环轮询三种唤醒类型。
type Kind string

// KindWakeup、KindCronOnce 与 KindCronRecur 区分延迟唤醒、一次性定时与周期性 Cron 任务。
const (
	KindWakeup    Kind = "wakeup"    // schedule_wakeup 延迟检查
	KindCronOnce  Kind = "cron-once" // cron_create recurring=false
	KindCronRecur Kind = "cron"      // cron_create recurring=true
)

type triggerPhase string

const (
	phaseIdle        triggerPhase = ""
	phaseQueued      triggerPhase = "queued"
	phaseDispatching triggerPhase = "dispatching"
)

// Entry 表示会话中一条待触发的检查/定时/轮询快照。
type Entry struct {
	ID         string
	SessionID  string
	ToolCallID string
	Kind       Kind
	CronExpr   string
	Recurring  bool
	Prompt     string
	Reason     string
	CreatedAt  time.Time
	NextAt     time.Time
	ExpiresAt  time.Time
	Running    bool
	Skipped    int
}

// FireEvent 是调度器触发后交由宿主层投递进会话队列的事件。
type FireEvent struct {
	Entry   Entry
	Payload string
}

// Manager 维护所有顶层会话的内存唤醒项与 60s 墙上时钟扫描器。
type Manager struct {
	fireFn       func(FireEvent) bool
	onChanged    func(sessionID string)
	nowFn        func() time.Time
	tickInterval time.Duration

	mu      sync.Mutex
	nextSeq map[string]int
	items   map[string][]*wakeItem
	dropped map[string]map[string]bool // sessionID -> 已停止/取消的 toolCallID
	stopCh  chan struct{}
	doneCh  chan struct{}
	closed  bool
}

type wakeItem struct {
	entry   Entry
	spec    *CronSpec
	phase   triggerPhase
	skipped int
	retries int
}

// NewManager 创建唤醒调度器并启动后台墙上时钟扫描协程（绑定 stopCh，Close 后零泄漏）。
// fireFn 返回本次投递是否已被宿主受理；返回 false 时循环 Cron 将自动回退至空闲态并累计 skipped。
func NewManager(fireFn func(FireEvent) bool, onChanged func(sessionID string)) *Manager {
	return NewManagerWithClock(fireFn, onChanged, DefaultTickInterval, time.Now)
}

// NewManagerWithClock 允许测试注入缩短 tick 与可控时钟，杜绝 Magic Sleep。
func NewManagerWithClock(fireFn func(FireEvent) bool, onChanged func(sessionID string), tick time.Duration, nowFn func() time.Time) *Manager {
	if tick <= 0 {
		tick = DefaultTickInterval
	}
	if nowFn == nil {
		nowFn = time.Now
	}
	m := &Manager{
		fireFn:       fireFn,
		onChanged:    onChanged,
		nowFn:        nowFn,
		tickInterval: tick,
		nextSeq:      map[string]int{},
		items:        map[string][]*wakeItem{},
		dropped:      map[string]map[string]bool{},
		stopCh:       make(chan struct{}),
		doneCh:       make(chan struct{}),
	}
	go m.loop()
	return m
}

// ScheduleWakeup 注册一条一次性延迟检查（<60s 自动抬升至 60s，>24h 拒绝）。
func (m *Manager) ScheduleWakeup(sessionID, toolCallID string, delaySec int, prompt, reason string) (Entry, bool, error) {
	if err := validateCommon(sessionID, prompt, reason); err != nil {
		return Entry{}, false, err
	}
	if delaySec > MaxDelaySeconds {
		return Entry{}, false, fmt.Errorf("delay_seconds (%d) exceeds 24h (86400s); use a scheduled-tasks plugin for longer schedules", delaySec)
	}
	clamped := false
	if delaySec < MinDelaySeconds {
		delaySec = MinDelaySeconds
		clamped = true
	}

	m.mu.Lock()
	if len(m.items[sessionID]) >= MaxWakeupsPerSession {
		m.mu.Unlock()
		return Entry{}, false, fmt.Errorf("session already has %d pending wakeups/crons (limit %d)", MaxWakeupsPerSession, MaxWakeupsPerSession)
	}
	m.nextSeq[sessionID]++
	id := fmt.Sprintf("wake-%d", m.nextSeq[sessionID])
	now := m.nowFn()
	nextAt := now.Add(time.Duration(delaySec) * time.Second)
	it := &wakeItem{
		entry: Entry{
			ID:         id,
			SessionID:  sessionID,
			ToolCallID: toolCallID,
			Kind:       KindWakeup,
			Prompt:     strings.TrimSpace(prompt),
			Reason:     strings.TrimSpace(reason),
			CreatedAt:  now,
			NextAt:     nextAt,
			ExpiresAt:  nextAt.Add(CronMaxAge),
		},
	}
	m.items[sessionID] = append(m.items[sessionID], it)
	ent := it.entry
	m.mu.Unlock()

	m.notify(sessionID)
	return ent, clamped, nil
}

// CreateCron 注册一条基于 5 字段本地时间 Cron 的单次或循环定时唤醒（3 天自动过期）。
func (m *Manager) CreateCron(sessionID, toolCallID, cronExpr, prompt, reason string, recurring bool) (Entry, error) {
	if err := validateCommon(sessionID, prompt, reason); err != nil {
		return Entry{}, err
	}
	spec, err := ParseCron(cronExpr)
	if err != nil {
		return Entry{}, err
	}
	now := m.nowFn()
	expiresAt := now.Add(CronMaxAge)
	firstAt, ok := spec.Next(now.Add(CronFirstMinOffset), expiresAt)
	if !ok {
		return Entry{}, fmt.Errorf("cron %q has no trigger time within [now+60s, now+3d]", cronExpr)
	}

	m.mu.Lock()
	if len(m.items[sessionID]) >= MaxWakeupsPerSession {
		m.mu.Unlock()
		return Entry{}, fmt.Errorf("session already has %d pending wakeups/crons (limit %d)", MaxWakeupsPerSession, MaxWakeupsPerSession)
	}
	m.nextSeq[sessionID]++
	id := fmt.Sprintf("cron-%d", m.nextSeq[sessionID])
	kind := KindCronOnce
	if recurring {
		kind = KindCronRecur
	}
	it := &wakeItem{
		spec: spec,
		entry: Entry{
			ID:         id,
			SessionID:  sessionID,
			ToolCallID: toolCallID,
			Kind:       kind,
			CronExpr:   spec.Raw,
			Recurring:  recurring,
			Prompt:     strings.TrimSpace(prompt),
			Reason:     strings.TrimSpace(reason),
			CreatedAt:  now,
			NextAt:     firstAt,
			ExpiresAt:  expiresAt,
		},
	}
	m.items[sessionID] = append(m.items[sessionID], it)
	ent := it.entry
	m.mu.Unlock()

	m.notify(sessionID)
	return ent, nil
}

// List 按 NextAt 升序返回指定会话的待触发唤醒列表。
func (m *Manager) List(sessionID string) []Entry {
	m.mu.Lock()
	list := m.items[sessionID]
	out := make([]Entry, 0, len(list))
	for _, it := range list {
		e := it.entry
		e.Running = it.phase != phaseIdle
		e.Skipped = it.skipped
		out = append(out, e)
	}
	m.mu.Unlock()

	sort.Slice(out, func(i, j int) bool {
		if out[i].NextAt.Equal(out[j].NextAt) {
			return out[i].ID < out[j].ID
		}
		return out[i].NextAt.Before(out[j].NextAt)
	})
	return out
}

// Delete 取消并移除一条唤醒项，并记入 dropped[toolCallID] 供转录标「已停止」。
func (m *Manager) Delete(sessionID, id string) (Entry, bool) {
	m.mu.Lock()
	list := m.items[sessionID]
	for i, it := range list {
		if it.entry.ID == id {
			removed := it.entry
			m.items[sessionID] = append(list[:i], list[i+1:]...)
			if removed.ToolCallID != "" {
				if m.dropped[sessionID] == nil {
					m.dropped[sessionID] = map[string]bool{}
				}
				m.dropped[sessionID][removed.ToolCallID] = true
			}
			m.mu.Unlock()
			m.notify(sessionID)
			return removed, true
		}
	}
	m.mu.Unlock()
	return Entry{}, false
}

// IsCallDropped 查询某 toolCallID 对应的唤醒项是否已被人工/工具取消。
func (m *Manager) IsCallDropped(sessionID, toolCallID string) bool {
	if toolCallID == "" {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.dropped[sessionID][toolCallID]
}

// CancelSession 取消指定会话的全部待触发项（用于用户按停或归档，保留 dropped 记录供转录标「已停止」），返回实际取消的数量。
func (m *Manager) CancelSession(sessionID string) int {
	m.mu.Lock()
	list := m.items[sessionID]
	n := len(list)
	if n > 0 {
		if m.dropped[sessionID] == nil {
			m.dropped[sessionID] = map[string]bool{}
		}
		for _, it := range list {
			if it.entry.ToolCallID != "" {
				m.dropped[sessionID][it.entry.ToolCallID] = true
			}
		}
		delete(m.items, sessionID)
	}
	m.mu.Unlock()
	if n > 0 {
		m.notify(sessionID)
	}
	return n
}

// ForgetSession 彻底移除已删除会话的待触发唤醒、取消记录与序号状态（防内存泄漏），返回清理的待触发项数。
func (m *Manager) ForgetSession(sessionID string) int {
	if m == nil {
		return 0
	}
	m.mu.Lock()
	n := len(m.items[sessionID])
	delete(m.items, sessionID)
	delete(m.dropped, sessionID)
	delete(m.nextSeq, sessionID)
	m.mu.Unlock()
	if n > 0 {
		m.notify(sessionID)
	}
	return n
}

// CancelCalls 撤回/编辑重发截断消息时，仅取消被截断轮次创建的唤醒项，保留未截断轮次的唤醒继续生效。
func (m *Manager) CancelCalls(sessionID string, callIDs map[string]bool) int {
	if len(callIDs) == 0 {
		return 0
	}
	m.mu.Lock()
	list := m.items[sessionID]
	kept := list[:0]
	removed := 0
	for _, it := range list {
		if callIDs[it.entry.ToolCallID] {
			removed++
			continue
		}
		kept = append(kept, it)
	}
	if len(kept) == 0 {
		delete(m.items, sessionID)
	} else {
		m.items[sessionID] = kept
	}
	if drop := m.dropped[sessionID]; drop != nil {
		for cid := range callIDs {
			delete(drop, cid)
		}
	}
	m.mu.Unlock()
	if removed > 0 {
		m.notify(sessionID)
	}
	return removed
}

// MarkTurnEnded 通知调度器某条唤醒触发的轮次已结束，解除防叠发锁。
func (m *Manager) MarkTurnEnded(sessionID, wakeupID string) {
	m.mu.Lock()
	for _, it := range m.items[sessionID] {
		if wakeupID == "" || it.entry.ID == wakeupID {
			if it.phase == phaseQueued {
				it.phase = phaseIdle
			}
		}
	}
	m.mu.Unlock()
	m.notify(sessionID)
}

func (m *Manager) notify(sessionID string) {
	if m.onChanged != nil {
		m.onChanged(sessionID)
	}
}

func validateCommon(sessionID, prompt, reason string) error {
	if strings.TrimSpace(sessionID) == "" {
		return fmt.Errorf("missing session id")
	}
	p := strings.TrimSpace(prompt)
	if p == "" {
		return fmt.Errorf("prompt is required")
	}
	if len([]rune(p)) > MaxPromptChars {
		return fmt.Errorf("prompt exceeds %d characters", MaxPromptChars)
	}
	r := strings.TrimSpace(reason)
	if r == "" {
		return fmt.Errorf("reason is required")
	}
	if len([]rune(r)) > MaxReasonChars {
		return fmt.Errorf("reason exceeds %d characters", MaxReasonChars)
	}
	return nil
}
