// tab_sleep.go 定义内置浏览器后台标签保活上限与空闲休眠时长常量，
// 并提供无状态、确定性的后台休眠筛选与最早到期时刻计算函数 SelectSleepingTabs。
package browserdata

import (
	"slices"
	"strings"
	"sync/atomic"
	"time"
)

const (
	// MaxHiddenBrowserTabs 限制全应用非屏幕可见的普通后台浏览器标签同时保活的硬上限。
	MaxHiddenBrowserTabs = 5
	// BrowserTabIdleTTL 限制后台非可见浏览器标签的最长空闲保活时长，到期后自动释放 WebView 进程。
	BrowserTabIdleTTL = 20 * time.Minute
)

// SleepTabKey 唯一标识一条归属某会话池的浏览器标签。
type SleepTabKey struct {
	SessionID string
	TabID     string
}

// SleepTabCandidate 描述一条当前可参与后台休眠淘汰的已加载标签元数据。
type SleepTabCandidate struct {
	SessionID  string
	TabID      string
	LastSeenAt time.Time
	TouchSeq   int64
}

// SelectSleepingTabs 按「保留最近使用的 maxHidden 个后台标签 + 超过 idleTTL 自动休眠」双规则，
// 返回本次应立即休眠释放的标签列表，以及剩余保活标签中最早到期的时间点（零值表示无需定时唤醒）。
func SelectSleepingTabs(
	candidates []SleepTabCandidate,
	maxHidden int,
	idleTTL time.Duration,
	now time.Time,
) (toSleep []SleepTabKey, nextDue time.Time) {
	if len(candidates) == 0 {
		return nil, time.Time{}
	}
	ordered := slices.Clone(candidates)
	slices.SortStableFunc(ordered, compareSleepTabCandidateDesc)

	for i, c := range ordered {
		overCap := maxHidden >= 0 && i >= maxHidden
		var due time.Time
		expired := false
		if idleTTL > 0 && !c.LastSeenAt.IsZero() {
			due = c.LastSeenAt.Add(idleTTL)
			expired = !now.Before(due)
		}
		if overCap || expired {
			toSleep = append(toSleep, SleepTabKey{SessionID: c.SessionID, TabID: c.TabID})
			continue
		}
		if !due.IsZero() && (nextDue.IsZero() || due.Before(nextDue)) {
			nextDue = due
		}
	}
	return toSleep, nextDue
}

func compareSleepTabCandidateDesc(a, b SleepTabCandidate) int {
	if a.LastSeenAt.After(b.LastSeenAt) {
		return -1
	}
	if a.LastSeenAt.Before(b.LastSeenAt) {
		return 1
	}
	if a.TouchSeq > b.TouchSeq {
		return -1
	}
	if a.TouchSeq < b.TouchSeq {
		return 1
	}
	if cmp := strings.Compare(a.SessionID, b.SessionID); cmp != 0 {
		return cmp
	}
	return strings.Compare(a.TabID, b.TabID)
}

// SleepSessionCandidate 描述一个具备已加载标签的后台会话淘汰候选。
type SleepSessionCandidate struct {
	SessionID string
	TouchSeq  int64
}

// SelectExcessSessions 按最近使用序保留最多 maxWarm 个后台会话，返回超出上限应卸载的会话 ID 列表。
func SelectExcessSessions(candidates []SleepSessionCandidate, maxWarm int) []string {
	if maxWarm < 0 || len(candidates) <= maxWarm {
		return nil
	}
	ordered := slices.Clone(candidates)
	slices.SortFunc(ordered, func(a, b SleepSessionCandidate) int {
		if a.TouchSeq > b.TouchSeq {
			return -1
		}
		if a.TouchSeq < b.TouchSeq {
			return 1
		}
		return strings.Compare(a.SessionID, b.SessionID)
	})
	excess := make([]string, 0, len(ordered)-maxWarm)
	for _, c := range ordered[maxWarm:] {
		excess = append(excess, c.SessionID)
	}
	return excess
}

type deadlineTimerEntry struct {
	deadline time.Time
	timer    *time.Timer
}

// DeadlineTimer 提供零互斥锁、按最早到期时间合并的单次定时唤醒器，适用于后台标签空闲休眠零空转调度。
type DeadlineTimer struct {
	closed atomic.Bool
	cur    atomic.Pointer[deadlineTimerEntry]
}

// Schedule 将单次唤醒排在 due 时刻；若已有更早或同时间的定时器则复用，due 为零值时取消当前定时器。
func (d *DeadlineTimer) Schedule(due, now time.Time, onFire func()) {
	if d == nil || d.closed.Load() || due.IsZero() || onFire == nil {
		d.Cancel()
		return
	}
	if cur := d.cur.Load(); cur != nil && !cur.deadline.After(due) {
		return
	}
	delay := max(due.Sub(now), time.Millisecond)
	entry := &deadlineTimerEntry{deadline: due}
	t := time.AfterFunc(delay, func() {
		d.cur.CompareAndSwap(entry, nil)
		if !d.closed.Load() {
			onFire()
		}
	})
	entry.timer = t
	for {
		cur := d.cur.Load()
		if d.closed.Load() || (cur != nil && !cur.deadline.After(due)) {
			t.Stop()
			return
		}
		if d.cur.CompareAndSwap(cur, entry) {
			if cur != nil && cur.timer != nil {
				cur.timer.Stop()
			}
			return
		}
	}
}

// Cancel 立即停止并清空当前排队的单次定时器。
func (d *DeadlineTimer) Cancel() {
	if d == nil {
		return
	}
	if old := d.cur.Swap(nil); old != nil && old.timer != nil {
		old.timer.Stop()
	}
}

// Close 永久关闭定时器并停止尚未触发的回调，防止宿主管控对象退出后迟到唤醒。
func (d *DeadlineTimer) Close() {
	if d == nil {
		return
	}
	d.closed.Store(true)
	d.Cancel()
}
