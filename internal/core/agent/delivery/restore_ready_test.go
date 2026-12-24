// restore_ready_test.go 验证 CollabHub.Restore 在 toHeld=false（放回 ready 队首）与停止态转入 held 时的语义与不重复唤醒保证。
package delivery

import (
	"sync/atomic"
	"testing"
	"time"
)

func TestCollabHubRestoreReady(t *testing.T) {
	clk := newFakeClock(time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC))
	ledger := NewLetterLedger()
	ledger.SetClock(clk.Now)

	var wakes atomic.Int32
	hub := NewCollabHub(CollabHubOptions{
		Window:    10 * time.Millisecond,
		Clock:     clk.Now,
		AfterFunc: clk.AfterFunc,
		Ledger:    ledger,
		OnWake: func(string, ReadyKind) {
			wakes.Add(1)
		},
	})
	defer hub.Close()

	// 1. 正常未停会话：ClaimStep 后 Restore(toHeld=false) 应放回 ready 队首且不触发新的 OnWake。
	hub.EnqueueReport(ReportItem{ID: "sa-1", SessionID: "s1", ChildID: "c1", Title: "@explore", Summary: "done"})
	clk.Advance(10 * time.Millisecond)
	if wakes.Load() != 1 || hub.ReadyCount("s1") != 1 {
		t.Fatalf("expected 1 wake and 1 ready item, got wakes=%d ready=%d", wakes.Load(), hub.ReadyCount("s1"))
	}
	batch, ok := hub.Claim("s1", ClaimStep, InboundPolicyModeParity, "auto")
	if !ok || batch.Empty() {
		t.Fatal("expected Claim(ClaimStep) to pop ready item")
	}
	hub.Restore(batch, false, "steer_rejected")
	if hub.ReadyCount("s1") != 1 {
		t.Fatalf("expected item restored to ready queue, got ready=%d", hub.ReadyCount("s1"))
	}
	if wakes.Load() != 1 {
		t.Fatalf("Restore(toHeld=false) must not re-fire OnWake (got=%d)", wakes.Load())
	}
	again, ok := hub.Claim("s1", ClaimTurnEnd, InboundPolicyModeParity, "auto")
	if !ok || len(again.Items) != 1 || again.Items[0].Report.ID != "sa-1" {
		t.Fatalf("unexpected re-claimed batch: ok=%v items=%+v", ok, again.Items)
	}

	// 2. 已停止会话：Restore 应丢弃 ReadyOther 并把同级来信转入 held 且更新账本为 LetterHeld。
	ltr := PeerLetter{ID: "let-1", FromSessionID: "peer", FromMode: "auto", ToSessionID: "s2", Text: "hello"}
	if _, err := ledger.Record(ltr, LetterQueued, ""); err != nil {
		t.Fatal(err)
	}
	hub.SetStopped("s2", true)
	hub.Restore(Batch{
		SessionID: "s2",
		Items: []ReadyItem{
			{Kind: ReadyOther, Report: &ReportItem{ID: "sa-drop", SessionID: "s2", Summary: "drop"}},
			{Kind: ReadyLetter, Letter: &ltr},
		},
	}, false, "")
	if hub.ReadyCount("s2") != 0 {
		t.Fatalf("stopped session should keep ready=0, got %d", hub.ReadyCount("s2"))
	}
	if rec, _ := ledger.Get("let-1"); rec.Fate != LetterHeld || rec.Reason != "session_stopped" {
		t.Fatalf("stopped Restore should mark letter LetterHeld(session_stopped), got %+v", rec)
	}
	drained, ok := hub.Claim("s2", ClaimTurnStart, InboundPolicyModeParity, "auto")
	if !ok || len(drained.Items) != 1 || drained.Items[0].Letter.ID != "let-1" {
		t.Fatalf("ClaimTurnStart should recover held letter only, got ok=%v items=%+v", ok, drained.Items)
	}
}
