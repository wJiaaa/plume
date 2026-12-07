// Package sessioncards 提供 plume.session-status-cards 内置插件的纯 Go 领域层：
// 包含插件标识、偏好设置模型、协程安全的会话回合计时跟踪器与耗时格式化纯函数（零 GUI 依赖）。
package sessioncards

import (
	"fmt"
	"sync"
	"time"
)

// PluginID 是会话状态卡片内置插件的全局唯一标识。
const PluginID = "plume.session-status-cards"

// Settings 存储会话状态卡片插件的可持久化偏好。
type Settings struct {
	ShowTimer       *bool `json:"showTimer,omitempty"`
	ClearDoneOnView *bool `json:"clearDoneOnView,omitempty"`
}

// BoolPtr 返回指向布尔值副本的指针。
func BoolPtr(v bool) *bool { return &v }

// EffectiveShowTimer 返回是否显示运行与完成耗时计时胶囊（默认开启）。
func (s Settings) EffectiveShowTimer() bool {
	if s.ShowTimer == nil {
		return true
	}
	return *s.ShowTimer
}

// EffectiveClearDoneOnView 返回查看已完成会话后是否清除绿色完成卡片（默认开启）。
func (s Settings) EffectiveClearDoneOnView() bool {
	if s.ClearDoneOnView == nil {
		return true
	}
	return *s.ClearDoneOnView
}

// TimingSnapshot 是单条会话当前计时状态的只读快照。
type TimingSnapshot struct {
	Running      bool
	StartedAt    time.Time
	FinishedAt   time.Time
	LastDuration time.Duration
	HasDuration  bool
	Outcome      string
	Acknowledged bool
}

// Tracker 并发安全地跟踪各会话的回合起止时间、完成耗时与已查看标记。
type Tracker struct {
	mu      sync.Mutex
	entries map[string]*TimingSnapshot
}

// NewTracker 创建空的会话计时跟踪器。
func NewTracker() *Tracker {
	return &Tracker{entries: map[string]*TimingSnapshot{}}
}

// MarkTurnStarted 记录指定会话新一轮运行开始时刻。
func (t *Tracker) MarkTurnStarted(sessionID string, ts time.Time) {
	if t == nil || sessionID == "" {
		return
	}
	if ts.IsZero() {
		ts = time.Now()
	}
	t.mu.Lock()
	if t.entries == nil {
		t.entries = map[string]*TimingSnapshot{}
	}
	t.entries[sessionID] = &TimingSnapshot{
		Running:   true,
		StartedAt: ts,
	}
	t.mu.Unlock()
}

// MarkTurnFinished 结算指定会话本轮运行的耗时与终态结果。
func (t *Tracker) MarkTurnFinished(sessionID, outcome string, ts time.Time) {
	if t == nil || sessionID == "" {
		return
	}
	if ts.IsZero() {
		ts = time.Now()
	}
	t.mu.Lock()
	if t.entries == nil {
		t.entries = map[string]*TimingSnapshot{}
	}
	entry := t.entries[sessionID]
	if entry == nil {
		entry = &TimingSnapshot{}
		t.entries[sessionID] = entry
	}
	entry.Running = false
	entry.FinishedAt = ts
	entry.Outcome = outcome
	if !entry.StartedAt.IsZero() {
		d := ts.Sub(entry.StartedAt)
		if d < 0 {
			d = 0
		}
		entry.LastDuration = d
		entry.HasDuration = true
	}
	entry.Acknowledged = outcome == "cancelled"
	t.mu.Unlock()
}

// MarkOpened 在用户打开会话时标记已完成态为已查看，返回状态是否变化。
func (t *Tracker) MarkOpened(sessionID string) bool {
	if t == nil || sessionID == "" {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if entry := t.entries[sessionID]; entry != nil && !entry.Running && !entry.Acknowledged {
		entry.Acknowledged = true
		return true
	}
	return false
}

// Delete 移除已删除会话的计时缓存，返回是否存在旧记录。
func (t *Tracker) Delete(sessionID string) bool {
	if t == nil || sessionID == "" {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if _, ok := t.entries[sessionID]; ok {
		delete(t.entries, sessionID)
		return true
	}
	return false
}

// Snapshot 返回目标会话当前计时快照副本。
func (t *Tracker) Snapshot(sessionID string) (TimingSnapshot, bool) {
	if t == nil || sessionID == "" {
		return TimingSnapshot{}, false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	entry, ok := t.entries[sessionID]
	if !ok || entry == nil {
		return TimingSnapshot{}, false
	}
	return *entry, true
}

// EnsureRunningStart 返回运行中会话的起点时刻；若尚未登记（如中途热启用插件），以 fallbackStart 初始化并缓存。
func (t *Tracker) EnsureRunningStart(sessionID string, fallbackStart time.Time) time.Time {
	if t == nil || sessionID == "" {
		return fallbackStart
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.entries == nil {
		t.entries = map[string]*TimingSnapshot{}
	}
	entry := t.entries[sessionID]
	if entry != nil && entry.Running && !entry.StartedAt.IsZero() {
		return entry.StartedAt
	}
	if entry == nil {
		entry = &TimingSnapshot{}
		t.entries[sessionID] = entry
	}
	entry.Running = true
	entry.StartedAt = fallbackStart
	return fallbackStart
}

// FormatElapsed 将非负时长格式化为 MM:SS（满 1 小时起使用 H:MM:SS）。
func FormatElapsed(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	totalSec := int(d / time.Second)
	h := totalSec / 3600
	m := (totalSec % 3600) / 60
	s := totalSec % 60
	if h > 0 {
		return fmt.Sprintf("%d:%02d:%02d", h, m, s)
	}
	return fmt.Sprintf("%02d:%02d", m, s)
}
