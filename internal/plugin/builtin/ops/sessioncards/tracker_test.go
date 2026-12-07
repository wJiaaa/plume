package sessioncards

import (
	"testing"
	"time"
)

func TestTrackerLifecycleAndFormatElapsed(t *testing.T) {
	tr := NewTracker()
	t0 := time.Date(2026, 12, 7, 18, 0, 0, 0, time.UTC)

	tr.MarkTurnStarted("s1", t0)
	snap, ok := tr.Snapshot("s1")
	if !ok || !snap.Running || !snap.StartedAt.Equal(t0) {
		t.Fatalf("unexpected started snapshot: ok=%v snap=%+v", ok, snap)
	}

	tr.MarkTurnFinished("s1", "completed", t0.Add(2*time.Minute+27*time.Second))
	snap, ok = tr.Snapshot("s1")
	if !ok || snap.Running || !snap.HasDuration || snap.LastDuration != 2*time.Minute+27*time.Second || snap.Acknowledged {
		t.Fatalf("unexpected finished snapshot: ok=%v snap=%+v", ok, snap)
	}

	if !tr.MarkOpened("s1") {
		t.Fatal("expected first MarkOpened to mark acknowledged")
	}
	if tr.MarkOpened("s1") {
		t.Fatal("expected second MarkOpened to be no-op")
	}
	if !tr.Delete("s1") {
		t.Fatal("expected Delete to remove s1")
	}
	if _, ok := tr.Snapshot("s1"); ok {
		t.Fatal("expected s1 absent after Delete")
	}

	cases := []struct {
		d    time.Duration
		want string
	}{
		{-5 * time.Second, "00:00"},
		{45 * time.Second, "00:45"},
		{4*time.Minute + 16*time.Second, "04:16"},
		{time.Hour + 2*time.Minute + 3*time.Second, "1:02:03"},
	}
	for _, tc := range cases {
		if got := FormatElapsed(tc.d); got != tc.want {
			t.Fatalf("FormatElapsed(%v)=%q, want %q", tc.d, got, tc.want)
		}
	}
}

func TestTrackerFreezeElapsedAndClearPaused(t *testing.T) {
	tr := NewTracker()
	t0 := time.Date(2026, 12, 7, 18, 0, 0, 0, time.UTC)

	// 1. 运行 1m43s 后进入待审批，计时定格在 01:43，后续时间推进保持冻结。
	tr.MarkTurnStarted("s-wait", t0)
	first := tr.FreezeElapsed("s-wait", t0.Add(time.Minute+43*time.Second), time.Time{})
	if first != time.Minute+43*time.Second {
		t.Fatalf("首次冻结耗时应为 1m43s，实际=%v", first)
	}
	second := tr.FreezeElapsed("s-wait", t0.Add(3*time.Minute), time.Time{})
	if second != first {
		t.Fatalf("待审批持续期间应保持定格耗时 %v，实际=%v", first, second)
	}

	// 2. 批准后离开待审批（ClearPaused），再次审批时按最新已运行耗时重新定格。
	tr.ClearPaused("s-wait")
	snap, ok := tr.Snapshot("s-wait")
	if !ok || snap.Paused {
		t.Fatalf("ClearPaused 后应解除冻结标记，snap=%+v", snap)
	}
	third := tr.FreezeElapsed("s-wait", t0.Add(3*time.Minute+5*time.Second), time.Time{})
	if third != 3*time.Minute+5*time.Second {
		t.Fatalf("二次审批应重新定格为 3m05s，实际=%v", third)
	}

	// 3. 回合完成后自动清空冻结态；中途热启用时使用 fallbackStart 计算冻结耗时。
	tr.MarkTurnFinished("s-wait", "completed", t0.Add(4*time.Minute))
	snap, _ = tr.Snapshot("s-wait")
	if snap.Paused || snap.PausedElapsed != 0 {
		t.Fatalf("回合结束后应清除冻结态，snap=%+v", snap)
	}

	hot := tr.FreezeElapsed("s-hot", t0.Add(2*time.Minute), t0.Add(20*time.Second))
	if hot != time.Minute+40*time.Second {
		t.Fatalf("热启用回退起点应定格为 1m40s，实际=%v", hot)
	}
}
