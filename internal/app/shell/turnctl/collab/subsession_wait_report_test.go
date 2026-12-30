// subsession_wait_report_test.go 验证 Service.Report 汇总 SessionReportSnapshot（含脱敏与 600B 截断）
// 以及 Service.Wait 在无 TaskLedger 记录时经 DeliveryBus.OnIdle 阻塞等待并返回最新会话快照。
package collab

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"plume/internal/core/agent/delivery"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/infra/storage/sqlitedb"
)

func TestSubsessionReportPopulatesSessionSnapshotAndRedactsStopError(t *testing.T) {
	ctx := context.Background()
	store := newCollabTestStore(t)
	a, rt, _ := newCollabTestApp(t, store)
	svc := New(Deps{App: a, Runtime: rt, Store: store})
	t.Cleanup(svc.Close)

	sum, err := store.CreateWithOptions(ctx, session.CreateOptions{
		Owner: "plume.bots",
		Title: "调研助手",
	})
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	for _, msg := range []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "检查日志"}}},
		{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "已完成核查"}}, StopReason: llm.StopDone},
	} {
		if err := store.Append(ctx, sum.ID, msg); err != nil {
			t.Fatalf("append message: %v", err)
		}
	}
	secret := "sk-proj-abc1234567890XYZ987654321"
	longStopErr := "401 Unauthorized: OPENAI_API_KEY=" + secret + " " + strings.Repeat("排查日志", 260)
	if err := store.SaveContext(ctx, sum.ID, session.ContextRecord{
		PlanMode: true,
		Stop:     &session.TurnStop{Reason: session.StopReasonError, Error: longStopErr},
	}); err != nil {
		t.Fatalf("save context: %v", err)
	}

	// 运行中：Status 必须实时反映 running 且 Running=true。
	endTurn := rt.Agent.DeliveryBus().BeginTurn(sum.ID)
	runningRes, err := svc.Report(ctx, ReportRequest{SessionID: sum.ID})
	if err != nil {
		t.Fatalf("Report(running) failed: %v", err)
	}
	snap := runningRes.SessionReport
	if snap == nil {
		t.Fatal("Report must populate SessionReport")
	}
	if snap.SessionID != sum.ID || snap.Title != "调研助手" || !snap.PlanMode {
		t.Fatalf("unexpected metadata snapshot: %+v", snap)
	}
	if snap.Status != string(delivery.StateRunning) || !snap.Running {
		t.Fatalf("running session snapshot mismatch: %+v", snap)
	}
	if snap.MessageCount != 2 || snap.LastReply != "已完成核查" || runningRes.ResultText != "已完成核查" {
		t.Fatalf("message count or reply mismatch: snap=%+v res=%+v", snap, runningRes)
	}
	if snap.StopReason != string(session.StopReasonError) || strings.Contains(snap.StopError, secret) {
		t.Fatalf("stop error must be redacted: %+v", snap)
	}
	const truncSuffix = "... [truncated]"
	if !strings.HasSuffix(snap.StopError, truncSuffix) ||
		len(strings.TrimSuffix(snap.StopError, truncSuffix)) > maxStopErrorBytes ||
		!utf8.ValidString(snap.StopError) {
		t.Fatalf("stop error must be valid UTF-8 clipped to <= %d bytes + suffix: len=%d val=%q",
			maxStopErrorBytes, len(snap.StopError), snap.StopError)
	}

	// 回合结束：回归 idle 且 Running=false。
	endTurn()
	idleRes, err := svc.Report(ctx, ReportRequest{SessionID: sum.ID})
	if err != nil {
		t.Fatalf("Report(idle) failed: %v", err)
	}
	if idleRes.SessionReport == nil || idleRes.SessionReport.Status != string(delivery.StateIdle) || idleRes.SessionReport.Running {
		t.Fatalf("idle snapshot mismatch: %+v", idleRes.SessionReport)
	}

	// 无 TaskLedger 记录且会话不存在时返回 ErrNotFound。
	if _, err := svc.Report(ctx, ReportRequest{SessionID: "missing-session-id"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing session without task must return ErrNotFound, got=%v", err)
	}

	// 有 TaskLedger 记录但子会话缺失时仍保留任务快照返回。
	if _, _, err := svc.RegisterTask(ctx, "plume.subagents", delivery.TaskRecord{
		ID:              "task-orphan-child",
		ParentSessionID: "parent-1",
		ChildSessionID:  "missing-child-session",
		State:           delivery.TaskDone,
		ResultText:      "task-only result",
	}); err != nil {
		t.Fatalf("register task: %v", err)
	}
	taskRes, err := svc.Report(ctx, ReportRequest{TaskID: "task-orphan-child"})
	if err != nil {
		t.Fatalf("Report with TaskRecord must tolerate missing child session: %v", err)
	}
	if taskRes.Task == nil || taskRes.ResultText != "task-only result" || taskRes.SessionReport != nil {
		t.Fatalf("unexpected task-only report: %+v", taskRes)
	}
}

func TestSubsessionWaitFallsBackToDeliveryBusOnIdle(t *testing.T) {
	ctx := context.Background()
	store := newCollabTestStore(t)
	a, rt, _ := newCollabTestApp(t, store)
	svc := New(Deps{App: a, Runtime: rt, Store: store})
	t.Cleanup(svc.Close)

	sum, err := store.CreateWithOptions(ctx, session.CreateOptions{
		Owner: "plume.bots",
		Title: "独立会话",
	})
	if err != nil {
		t.Fatalf("create session: %v", err)
	}

	// 1. 显式传入不存在的 taskId 必须直接返回 ErrNotFound，不得静默退回会话等待。
	if _, err := svc.Wait(ctx, WaitRequest{SessionID: sum.ID, TaskID: "missing-task-id", TimeoutMs: 100}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("explicit missing taskId must return ErrNotFound, got=%v", err)
	}

	// 2. 非 TaskLedger 会话运行中超时时返回 TimedOut=true 且 err=nil。
	endTurn := rt.Agent.DeliveryBus().BeginTurn(sum.ID)
	timeoutRes, err := svc.Wait(ctx, WaitRequest{SessionID: sum.ID, TimeoutMs: 40})
	if err != nil {
		t.Fatalf("Wait timeout should not error: %v", err)
	}
	if !timeoutRes.TimedOut || timeoutRes.SessionID != sum.ID {
		t.Fatalf("expected TimedOut=true for running session, got=%+v", timeoutRes)
	}

	// 3. 异步结束回合后立即被 DeliveryBus.OnIdle 唤醒并返回最新 SessionReportSnapshot。
	go func() {
		time.Sleep(25 * time.Millisecond)
		_ = store.Append(context.Background(), sum.ID, llm.Message{
			Role:       llm.RoleAssistant,
			Content:    []llm.Content{{Type: "text", Text: "第二轮答复"}},
			StopReason: llm.StopDone,
		})
		endTurn()
	}()
	doneRes, err := svc.Wait(ctx, WaitRequest{SessionID: sum.ID, TimeoutMs: 2000})
	if err != nil {
		t.Fatalf("Wait after EndTurn failed: %v", err)
	}
	if doneRes.TimedOut || doneRes.SessionReport == nil {
		t.Fatalf("expected non-timed-out SessionReport, got=%+v", doneRes)
	}
	if doneRes.SessionReport.Status != string(delivery.StateIdle) ||
		doneRes.SessionReport.Running ||
		doneRes.SessionReport.MessageCount != 1 ||
		doneRes.SessionReport.LastReply != "第二轮答复" {
		t.Fatalf("unexpected Wait SessionReport: %+v", doneRes.SessionReport)
	}
}

func TestForkRecordsIntoSessionFailsClosedOnCorruptParentContext(t *testing.T) {
	ctx := context.Background()
	store := newCollabTestStore(t)
	src, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	dst, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Append(ctx, src.ID, llm.Message{
		Role:    llm.RoleUser,
		Content: []llm.Content{{Type: "text", Text: "parent msg"}},
	}); err != nil {
		t.Fatal(err)
	}
	// 经独立连接写入损坏的父会话 context，模拟磁盘/升级损坏。
	rawEng, err := sqlitedb.Open(ctx, sqlitedb.Config{Path: store.Path()})
	if err != nil {
		t.Fatal(err)
	}
	if err := rawEng.ExecWrite(ctx, func(rw *sqlitedb.DB) error {
		_, e := rw.Execute(ctx, `UPDATE sessions SET context = '{"withheld":["tu-1"' WHERE id = ?`, src.ID)
		return e
	}); err != nil {
		_ = rawEng.Close()
		t.Fatal(err)
	}
	_ = rawEng.Close()

	if err := forkRecordsIntoSession(ctx, store, src.ID, dst.ID, 0, ""); err == nil {
		t.Fatal("父会话 context 损坏时 forkRecordsIntoSession 必须报错中止，不得建出丢失上下文约束的子会话")
	}
	if dstRecs, err := store.Records(ctx, dst.ID); err != nil || len(dstRecs) != 0 {
		t.Fatalf("中止后不得向目标子会话写入半成品消息，got=%d err=%v", len(dstRecs), err)
	}
}
