// restore_ready_test.go 验证 CollabHub.RestoreReady 在运行中与停止态下的放回策略与不重复唤醒保证。
package delivery

import (
	"sync/atomic"
	"testing"
	"time"
)

func TestCollabHubRestoreReady(t *testing.T) {
	var wakes atomic.Int32
	var heldCount atomic.Int32
	wokeCh := make(chan struct{}, 4)
	hub := NewCollabHub(CollabHubOptions{
		Window: 10 * time.Millisecond,
		OnWake: func(string, ReadyKind) {
			wakes.Add(1)
			select {
			case wokeCh <- struct{}{}:
			default:
			}
		},
		OnLetterHeld: func(_ string, ls []PeerLetter) {
			heldCount.Add(int32(len(ls)))
		},
	})
	defer hub.Close()

	// 1. 正常未停会话：消费后 RestoreReady 应放回 ready 队首且不触发新的 OnWake。
	hub.EnqueueReport(ReportItem{ID: "sa-1", SessionID: "s1", ChildID: "c1", Title: "@explore", Summary: "done"})
	select {
	case <-wokeCh:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for CollabHub OnWake")
	}
	if hub.ReadyCount("s1") != 1 {
		t.Fatalf("expected 1 ready item, got %d", hub.ReadyCount("s1"))
	}
	wakesBefore := wakes.Load()
	batch, ok := hub.ConsumeBoundary("s1", false, nil, true)
	if !ok || batch.Empty() {
		t.Fatal("expected ConsumeBoundary to pop ready item")
	}
	hub.RestoreReady("s1", batch)
	if hub.ReadyCount("s1") != 1 {
		t.Fatalf("expected item restored to ready queue, got ready=%d held=%d", hub.ReadyCount("s1"), hub.HeldCount("s1"))
	}
	if wakes.Load() != wakesBefore {
		t.Fatalf("RestoreReady must not re-fire OnWake (before=%d after=%d)", wakesBefore, wakes.Load())
	}
	again, ok := hub.ConsumeBoundary("s1", true, nil, true)
	if !ok || len(again.Items) != 1 || again.Items[0].Report.ID != "sa-1" {
		t.Fatalf("unexpected re-consumed batch: ok=%v items=%+v", ok, again.Items)
	}

	// 2. 已停止会话：RestoreReady 应丢弃 ReadyOther 并把同级来信转入 held。
	hub.SetStopped("s2", true)
	hub.RestoreReady("s2", Batch{
		SessionID: "s2",
		Items: []ReadyItem{
			{Kind: ReadyOther, Report: &ReportItem{ID: "sa-drop", SessionID: "s2", Summary: "drop"}},
			{Kind: ReadyLetter, Letter: &PeerLetter{ID: "let-1", FromSessionID: "peer", ToSessionID: "s2", Text: "hello"}},
		},
	})
	if hub.ReadyCount("s2") != 0 || hub.HeldCount("s2") != 1 || heldCount.Load() != 1 {
		t.Fatalf("stopped RestoreReady mismatch: ready=%d held=%d heldCb=%d", hub.ReadyCount("s2"), hub.HeldCount("s2"), heldCount.Load())
	}
}
