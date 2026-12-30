// tab_sleep_test.go 覆盖内置浏览器后台标签休眠筛选、跨会话裁剪与无锁单次到期定时器的行为与竞态安全。
package browserdata

import (
	"sync/atomic"
	"testing"
	"time"
)

func TestSelectSleepingTabsEnforcesMaxHiddenAndIdleTTL(t *testing.T) {
	base := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	cands := []SleepTabCandidate{
		{SessionID: "s1", TabID: "t1", LastSeenAt: base.Add(-25 * time.Minute), TouchSeq: 1},
		{SessionID: "s1", TabID: "t2", LastSeenAt: base.Add(-15 * time.Minute), TouchSeq: 2},
		{SessionID: "s1", TabID: "t3", LastSeenAt: base.Add(-10 * time.Minute), TouchSeq: 3},
		{SessionID: "s1", TabID: "t4", LastSeenAt: base.Add(-8 * time.Minute), TouchSeq: 4},
		{SessionID: "s1", TabID: "t5", LastSeenAt: base.Add(-5 * time.Minute), TouchSeq: 5},
		{SessionID: "s1", TabID: "t6", LastSeenAt: base.Add(-2 * time.Minute), TouchSeq: 6},
		{SessionID: "s1", TabID: "t7", LastSeenAt: base.Add(-1 * time.Minute), TouchSeq: 7},
	}

	toSleep, nextDue := SelectSleepingTabs(cands, MaxHiddenBrowserTabs, BrowserTabIdleTTL, base)
	if len(toSleep) != 2 {
		t.Fatalf("期望淘汰 2 个最旧/超时标签，实际 %+v", toSleep)
	}
	gotIDs := map[string]bool{}
	for _, k := range toSleep {
		gotIDs[k.TabID] = true
	}
	if !gotIDs["t1"] || !gotIDs["t2"] {
		t.Fatalf("应淘汰 t1（超 20m 且超 5 槽）与 t2（超 5 槽），实际 %+v", toSleep)
	}
	wantDue := base.Add(-10 * time.Minute).Add(BrowserTabIdleTTL)
	if !nextDue.Equal(wantDue) {
		t.Fatalf("nextDue = %v, want %v", nextDue, wantDue)
	}

	// 推进到 12 分钟后，t3/t4 达到 20 分钟超时，即使总数 <= 5 也必须全部休眠。
	later := base.Add(12 * time.Minute)
	toSleep2, nextDue2 := SelectSleepingTabs(cands[2:], MaxHiddenBrowserTabs, BrowserTabIdleTTL, later)
	if len(toSleep2) != 2 {
		t.Fatalf("期望超时淘汰 t3/t4，实际 %+v", toSleep2)
	}
	wantDue2 := base.Add(-5 * time.Minute).Add(BrowserTabIdleTTL)
	if !nextDue2.Equal(wantDue2) {
		t.Fatalf("nextDue2 = %v, want %v", nextDue2, wantDue2)
	}
}

func TestSelectExcessSessionsKeepsNewestWarmSessions(t *testing.T) {
	cands := []SleepSessionCandidate{
		{SessionID: "s-old", TouchSeq: 1},
		{SessionID: "s-mid", TouchSeq: 5},
		{SessionID: "s-new", TouchSeq: 9},
		{SessionID: "s-top", TouchSeq: 12},
	}
	excess := SelectExcessSessions(cands, 3)
	if len(excess) != 1 || excess[0] != "s-old" {
		t.Fatalf("SelectExcessSessions = %v, want [s-old]", excess)
	}
}

func TestDeadlineTimerCoalescesAndStopsOnClose(t *testing.T) {
	var dt DeadlineTimer
	defer dt.Close()

	var fired atomic.Int32
	done := make(chan struct{}, 2)
	now := time.Now()

	// 先排较晚到期，再排更早到期，应由更早的定时器触发。
	dt.Schedule(now.Add(5*time.Second), now, func() {
		fired.Add(100)
	})
	dt.Schedule(now.Add(20*time.Millisecond), now, func() {
		fired.Add(1)
		done <- struct{}{}
	})

	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("DeadlineTimer 未在较早到期时间触发")
	}
	if got := fired.Load(); got != 1 {
		t.Fatalf("fired = %d, want 1", got)
	}

	// Close 后重新排程不得再触发回调。
	dt.Close()
	dt.Schedule(time.Now().Add(10*time.Millisecond), time.Now(), func() {
		fired.Add(10)
	})
	time.Sleep(40 * time.Millisecond)
	if got := fired.Load(); got != 1 {
		t.Fatalf("Close 后不应触发回调，fired = %d", got)
	}
}
