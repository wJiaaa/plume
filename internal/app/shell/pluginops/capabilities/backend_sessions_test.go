package capabilities

import (
	"context"
	"strings"
	"testing"

	"plume/internal/core/session"
)

// 会话汇报带上最近一轮怎么结束的，错误原文脱敏后再交给插件。
func TestReportSessionCarriesLastTurnStop(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	store := openTestSessionStore(t, dir)
	sum, err := store.CreateWithOptions(ctx, session.CreateOptions{Owner: "plume.bots"})
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	backend := NewBackend(BackendDeps{Store: store, DataDir: dir})
	report := func() map[string]any {
		t.Helper()
		rep, err := backend.ReportSession(ctx, sum.ID)
		if err != nil {
			t.Fatalf("report: %v", err)
		}
		return rep.(map[string]any)
	}
	if _, ok := report()["stopReason"]; ok {
		t.Fatal("还没跑过的会话不应带结束原因")
	}
	secret := "sk-proj-abc1234567890XYZ987654321"
	stop := &session.TurnStop{Reason: session.StopReasonError, Error: "401 Unauthorized: OPENAI_API_KEY=" + secret}
	if err := store.SetTurnStop(ctx, sum.ID, stop); err != nil {
		t.Fatalf("set stop: %v", err)
	}
	got := report()
	msg, _ := got["stopError"].(string)
	if got["stopReason"] != "error" || !strings.Contains(msg, "401 Unauthorized") || strings.Contains(msg, secret) {
		t.Fatalf("结束原因不对或没有脱敏：%v", got)
	}
}
