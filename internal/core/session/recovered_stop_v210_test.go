// recovered_stop_v210_test.go 验证重启恢复记录的只读查询 PeekRecoveredStopFailures 与按 turnID 精准清除 ClearRecoveredStopFailure。
package session

import (
	"context"
	"path/filepath"
	"testing"
)

func TestPeekAndClearRecoveredStopFailuresByTurnID(t *testing.T) {
	ctx := context.Background()
	st, err := Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	s, err := st.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.UpdateContext(ctx, s.ID, func(cur *ContextRecord) {
		cur.PendingStopFailure = &RecoveredStopFailure{
			SessionID:  s.ID,
			TurnID:     "turn-crash-1",
			CWD:        "/ws/demo",
			Permission: "ask",
		}
	}); err != nil {
		t.Fatal(err)
	}

	// 1. Peek 为纯只读查询：连续读取两次均完整保留记录。
	p1, err := st.PeekRecoveredStopFailures(ctx)
	if err != nil || len(p1) != 1 || p1[0].SessionID != s.ID || p1[0].TurnID != "turn-crash-1" {
		t.Fatalf("first Peek unexpected: %+v err=%v", p1, err)
	}
	p2, err := st.PeekRecoveredStopFailures(ctx)
	if err != nil || len(p2) != 1 {
		t.Fatalf("Peek must not delete pending record: %+v err=%v", p2, err)
	}

	// 2. turnID 不匹配时拒绝清除，防止误清更新的崩溃记录。
	if err := st.ClearRecoveredStopFailure(ctx, s.ID, "turn-other"); err != nil {
		t.Fatal(err)
	}
	p3, err := st.PeekRecoveredStopFailures(ctx)
	if err != nil || len(p3) != 1 {
		t.Fatalf("mismatched turnID must not clear pending record: %+v err=%v", p3, err)
	}

	// 3. 精确匹配 (sessionID, turnID) 后彻底清除。
	if err := st.ClearRecoveredStopFailure(ctx, s.ID, "turn-crash-1"); err != nil {
		t.Fatal(err)
	}
	p4, err := st.PeekRecoveredStopFailures(ctx)
	if err != nil || len(p4) != 0 {
		t.Fatalf("matching turnID must clear pending record: %+v err=%v", p4, err)
	}
}
