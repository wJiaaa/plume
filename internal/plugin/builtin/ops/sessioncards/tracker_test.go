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
