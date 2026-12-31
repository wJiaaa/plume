// coordinator_test.go 验证 delivery.Coordinator 的统一装配、跨组件会话清理、轮次来源编排及并发幂等 Close 行为。
package delivery

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"
)

func upsertTask(t *testing.T, ledger *TaskLedger, rec TaskRecord) {
	t.Helper()
	if err := ledger.Upsert(rec); err != nil {
		t.Fatal(err)
	}
}

func TestCoordinatorInitSharedLedgerAndClock(t *testing.T) {
	now := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	clk := func() time.Time { return now }

	coord := NewCoordinator(CoordinatorOptions{Clock: clk})
	defer coord.Close()

	if coord.IsClosed() {
		t.Fatal("新建 Coordinator 不应处于已关闭状态")
	}
	if coord.Hub() == nil || coord.Causes() == nil || coord.Ledger() == nil || coord.SpawnedReports() == nil || coord.Tasks() == nil {
		t.Fatal("Coordinator 五个协作子组件均应完成非空初始化")
	}

	// 验证 Hub 与 Coordinator 共享同一份 LetterLedger：停止会话时保信应自动写回 Ledger。
	letter := PeerLetter{
		ID:            "let-shared-1",
		FromSessionID: "sess-a",
		ToSessionID:   "sess-b",
		Text:          "请协助核对接口契约",
	}
	rec, err := coord.Ledger().Record(letter, LetterQueued, "")
	if err != nil {
		t.Fatal(err)
	}
	if !rec.UpdatedAt.Equal(now) {
		t.Fatalf("统一时钟应注入 Ledger，got=%v want=%v", rec.UpdatedAt, now)
	}

	coord.Hub().EnqueueLetter(letter)
	coord.OnSessionStopped("sess-b")

	got, ok := coord.Ledger().Get(letter.ID)
	if !ok || got.Fate != LetterHeld {
		t.Fatalf("停止会话后 Hub 应将共享 Ledger 中的信件更新为 LetterHeld，got=(%v,%v)", got.Fate, ok)
	}
}

func TestCoordinatorTurnCauseAndHumanPromotion(t *testing.T) {
	coord := NewCoordinator(CoordinatorOptions{})
	defer coord.Close()

	// 先将目标会话置为停止态，再由人类发送启动新一轮应解除停止并设为 CauseHuman。
	coord.OnSessionStopped("sess-main")
	coord.BeginTurn("sess-main", "turn-1", TurnCause{By: CauseHuman})
	cause, ok := coord.Causes().Current("sess-main")
	if !ok || !cause.IsHuman() || !coord.Causes().CanAutoSpawn("sess-main") {
		t.Fatalf("BeginTurn(CauseHuman) 应记录人类来源并允许自动派生，got=(%v,%v)", cause, ok)
	}

	// 非人类来源与空来源绝不得提权为 CauseHuman。
	coord.BeginTurn("sess-peer", "turn-p1", TurnCause{By: CausePeer, SourceID: "sess-a"})
	if coord.Causes().CanAutoSpawn("sess-peer") {
		t.Fatal("CausePeer 不得允许自动派生")
	}
	coord.BeginTurn("sess-empty", "turn-e1", TurnCause{})
	if cur, ok := coord.Causes().Current("sess-empty"); !ok || cur.By != CauseRuntime || coord.Causes().CanAutoSpawn("sess-empty") {
		t.Fatalf("空 TurnCause 必须归一化为 CauseRuntime，got=(%v,%v)", cur, ok)
	}

	// 人类插话升格与精确 FinishTurn 清理验证。
	coord.PromoteHumanSteer("sess-peer")
	if !coord.Causes().CanAutoSpawn("sess-peer") {
		t.Fatal("PromoteHumanSteer 后应升格为 CauseHuman")
	}
	res := coord.FinishTurn(context.Background(), FinishedTurn{
		SessionID: "sess-peer",
		TurnID:    "turn-p1",
		Outcome:   "done",
	})
	if !res.HadSnapshot || !res.Snapshot.Cause.IsHuman() {
		t.Fatalf("FinishTurn 应原子返回活跃快照，got=%+v", res)
	}
	if coord.Causes().CanAutoSpawn("sess-peer") {
		t.Fatal("FinishTurn 后不应残留自动派生权限")
	}
}

func TestCoordinatorSessionLifecycleAndPendingSummary(t *testing.T) {
	coord := NewCoordinator(CoordinatorOptions{})
	defer coord.Close()

	upsertTask(t, coord.Tasks(), TaskRecord{
		ID:              "task-1",
		ParentSessionID: "parent-1",
		ChildSessionID:  "child-1",
		Description:     "运行单元测试",
		State:           TaskRunning,
	})
	upsertTask(t, coord.Tasks(), TaskRecord{
		ID:              "task-2",
		ParentSessionID: "parent-1",
		ChildSessionID:  "child-2",
		Description:     "生成构建报告",
		State:           TaskQueued,
	})
	coord.SpawnedReports().RegisterSibling("parent-1", "child-1", "worker-1")
	coord.SpawnedReports().CarryWake("child-1")
	coord.BeginTurn("parent-1", "t-1", TurnCause{By: CauseHuman})
	_, _ = coord.Ledger().Record(PeerLetter{
		ID:            "let-del-1",
		FromSessionID: "peer-1",
		ToSessionID:   "parent-1",
		Text:          "待结清来信",
	}, LetterQueued, "")

	// 验证 PendingSummary 直接满足 guard.PendingWaiters 签名。
	cnt, summary := coord.PendingSummary("parent-1")
	if cnt != 2 || summary == "" {
		t.Fatalf("PendingSummary 应返回 2 条未终结子任务，got=(%d,%q)", cnt, summary)
	}

	// 验证 OnSessionStopped 仅暂停 CollabHub 自动唤醒，不越权抢先改写 L3 托管子任务终态。
	coord.OnSessionStopped("parent-1")
	if cntAfter, _ := coord.PendingSummary("parent-1"); cntAfter != 2 {
		t.Fatalf("L1 OnSessionStopped 不应绕过执行层伪造 TaskStopped，got=%d", cntAfter)
	}
	// 执行层发出取消后标记 Stopping，PendingSummary 立即不再把停止中任务视为等待中。
	if _, ok := coord.Tasks().MarkStopping("task-1", TaskStopParentStopped); !ok {
		t.Fatal("MarkStopping(task-1) 应成功标记运行中任务为停止中")
	}
	if cntAfterStop, _ := coord.PendingSummary("parent-1"); cntAfterStop != 1 {
		t.Fatalf("停止中任务不应继续计入 PendingSummary，期望 1，实际=%d", cntAfterStop)
	}

	// 验证 OnSessionDeleted 跨全部协作组件联动清理。
	closedReceipts := coord.OnSessionDeleted("parent-1")
	if len(closedReceipts) != 1 || closedReceipts[0].Fate != LetterClosed || closedReceipts[0].Reason != "session_deleted" {
		t.Fatalf("OnSessionDeleted 应结清未读来信为 session_deleted，got=%+v", closedReceipts)
	}
	if _, ok := coord.Causes().Current("parent-1"); ok {
		t.Fatal("OnSessionDeleted 应清理 TurnCauses")
	}
	if len(coord.Tasks().ListForParent("parent-1")) != 0 {
		t.Fatal("OnSessionDeleted 应清理 TaskLedger")
	}
	if len(coord.SpawnedReports().SiblingWaitState(context.Background(), "parent-1").Active) != 0 {
		t.Fatal("OnSessionDeleted 应清理 SpawnedReports 的兄弟记录")
	}
}

func TestCoordinatorOnSessionArchived(t *testing.T) {
	coord := NewCoordinator(CoordinatorOptions{})
	defer coord.Close()

	_, _ = coord.Ledger().Record(PeerLetter{
		ID:            "let-arch-1",
		FromSessionID: "peer-1",
		ToSessionID:   "sess-arch",
		Text:          "归档前未读来信",
	}, LetterQueued, "")

	upsertTask(t, coord.Tasks(), TaskRecord{ID: "arch", ParentSessionID: "sess-arch", State: TaskRunning})
	closed := coord.OnSessionArchived("sess-arch")
	if rec, ok := coord.Tasks().Get("arch"); !ok || rec.State != TaskRunning {
		t.Fatalf("L1 OnSessionArchived 不应越权改写 L3 托管子任务状态，got=%+v", rec)
	}
	if len(closed) != 1 || closed[0].Fate != LetterClosed || closed[0].Reason != "session_archived" {
		t.Fatalf("OnSessionArchived 应按 session_archived 结清未读来信，got=%+v", closed)
	}
}

func TestCoordinatorConcurrentAccessAndIdempotentClose(t *testing.T) {
	coord := NewCoordinator(CoordinatorOptions{
		Hub: CollabHubOptions{Window: 5 * time.Millisecond},
	})

	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			sid := fmt.Sprintf("sess-conc-%d", idx)
			tid := fmt.Sprintf("turn-conc-%d", idx)
			coord.BeginTurn(sid, tid, TurnCause{By: CauseHuman})
			coord.Hub().EnqueueReport(ReportItem{
				ID:        fmt.Sprintf("rep-%d", idx),
				SessionID: sid,
				Title:     "并发回报",
				Summary:   "ok",
			})
			_, _ = coord.Ledger().Record(PeerLetter{
				ID:            fmt.Sprintf("let-%d", idx),
				FromSessionID: "sender",
				ToSessionID:   sid,
				Text:          "hi",
			}, LetterQueued, "")
			if err := coord.Tasks().Upsert(TaskRecord{
				ID:              fmt.Sprintf("ct-%d", idx),
				ParentSessionID: sid,
				ChildSessionID:  fmt.Sprintf("child-%d", idx),
				Description:     "子任务",
			}); err != nil && err != ErrTaskLedgerClosed {
				t.Error(err)
			}
			_, _ = coord.PendingSummary(sid)
			coord.OnSessionStopped(sid)
			coord.FinishTurn(context.Background(), FinishedTurn{SessionID: sid, TurnID: tid, Outcome: "cancelled"})
			coord.ForgetSession(sid, "")
		}(i)
	}

	// 并发与重复调用 Close 均应幂等且无数据竞态。
	var closeWG sync.WaitGroup
	for range 6 {
		closeWG.Add(1)
		go func() {
			defer closeWG.Done()
			coord.Close()
		}()
	}
	wg.Wait()
	closeWG.Wait()

	if !coord.IsClosed() {
		t.Fatal("Close 后 IsClosed 必须为 true")
	}

	// Close 后再调用生命周期方法和 nil 接收者均应安全无 panic。
	coord.Close()
	coord.BeginTurn("after-close", "t-after", TurnCause{By: CauseHuman})
	coord.SetHubCallbacks(CollabHubCallbacks{OnWake: func(string, ReadyKind) {}})

	var nilCoord *Coordinator
	nilCoord.Close()
	nilCoord.BeginTurn("x", "t-nil", TurnCause{By: CauseHuman})
	nilCoord.FinishTurn(context.Background(), FinishedTurn{SessionID: "x", TurnID: "t-nil"})
	nilCoord.OnSessionTruncated("x")
	nilCoord.OnSessionStopped("x")
	nilCoord.OnSessionArchived("x")
	nilCoord.OnSessionDeleted("x")
	if nilCoord.Tasks() != nil {
		t.Fatal("nil Coordinator Tasks 应返回 nil")
	}
	if !nilCoord.IsClosed() {
		t.Fatal("nil Coordinator 应报告已关闭")
	}
	if cnt, summary := nilCoord.PendingSummary("x"); cnt != 0 || summary != "" {
		t.Fatalf("nil Coordinator PendingSummary 应返回零值，got=(%d,%q)", cnt, summary)
	}
}

func TestCoordinatorLedgerAndOnSessionTruncated(t *testing.T) {
	now := time.Date(2026, 12, 13, 16, 0, 0, 0, time.UTC)
	coord := NewCoordinator(CoordinatorOptions{Clock: func() time.Time { return now }})
	defer coord.Close()

	if coord.Tasks() == nil {
		t.Fatal("Coordinator.Tasks() 不应为 nil")
	}

	// 同一任务重复登记时按 ID 去重；provider_native 排除于 PendingSummary。
	upsertTask(t, coord.Tasks(), TaskRecord{
		ID: "shared-1", ParentSessionID: "p1", ChildSessionID: "c1", Description: "代码检查", State: TaskRunning,
	})
	upsertTask(t, coord.Tasks(), TaskRecord{
		ID: "shared-1", ParentSessionID: "p1", ChildSessionID: "c1",
		Origin: TaskOriginLocal, Agent: "review", Description: "代码检查", State: TaskRunning,
	})
	upsertTask(t, coord.Tasks(), TaskRecord{
		ID: "ledger-only-1", ParentSessionID: "p1", ChildSessionID: "c2",
		Origin: TaskOriginLocal, Agent: "explore", Description: "扫描依赖", State: TaskQueued,
	})
	_, _ = coord.Tasks().ApplyEngineEvent(EngineTaskEvent{
		ParentSessionID: "p1", TurnID: "turn-1", Kind: "tool_start",
		ToolCallID: "native-call-1", ToolInput: []byte(`{"provider":"codex","agent":"researcher"}`),
	})

	if rec, ok := coord.Tasks().Get("ledger-only-1"); !ok || rec.CreatedAt != now.UnixMilli() {
		t.Fatalf("Coordinator 时钟应自动共享给 TaskLedger，got=(%+v,%v)", rec, ok)
	}

	cnt, summary := coord.PendingSummary("p1")
	if cnt != 2 || summary != "@review · 代码检查, @explore · 扫描依赖" {
		t.Fatalf("PendingSummary 应去重且排除 provider_native，期望 2，实际=(%d,%q)", cnt, summary)
	}

	// OnSessionTruncated 级联取消全部活跃任务（含原生任务）。
	truncated := coord.OnSessionTruncated("p1")
	if len(truncated) != 3 {
		t.Fatalf("OnSessionTruncated 应取消全部 3 条活跃任务，got=%d", len(truncated))
	}
	for _, rec := range truncated {
		if rec.StopReason != "parent_truncated" || rec.State != TaskStopped {
			t.Fatalf("truncated task 状态异常: %+v", rec)
		}
	}
	if ct, ok := coord.Tasks().Get("shared-1"); !ok || ct.State != TaskStopped || ct.StopReason != "parent_truncated" {
		t.Fatalf("TaskLedger 应同步级联取消为 parent_truncated，got=(%+v,%v)", ct, ok)
	}
	if cntAfter, _ := coord.PendingSummary("p1"); cntAfter != 0 {
		t.Fatalf("截断后 PendingSummary 应归零，got=%d", cntAfter)
	}

	// 验证 OnSessionDeleted 同步清除 TaskLedger。
	coord.OnSessionDeleted("p1")
	if got := coord.Tasks().ListForParent("p1"); len(got) != 0 {
		t.Fatalf("OnSessionDeleted 应清除 TaskLedger 中父会话关联记录，got=%d", len(got))
	}
}

func TestCoordinatorActiveParentIDs(t *testing.T) {
	coord := NewCoordinator(CoordinatorOptions{})
	t.Cleanup(coord.Close)

	if got := coord.ActiveParentIDs(); len(got) != 0 {
		t.Fatalf("empty coordinator ActiveParentIDs = %v, want empty", got)
	}

	upsertTask(t, coord.Tasks(), TaskRecord{ID: "ct-run", ParentSessionID: "p-child-run", ChildSessionID: "c1", State: TaskRunning})
	upsertTask(t, coord.Tasks(), TaskRecord{ID: "ct-done", ParentSessionID: "p-child-done", ChildSessionID: "c2", State: TaskDone})

	upsertTask(t, coord.Tasks(), TaskRecord{
		ID: "tl-active", ParentSessionID: "p-ledger-active", Origin: TaskOriginLocal, State: TaskQueued,
	})
	upsertTask(t, coord.Tasks(), TaskRecord{
		ID: "tl-native", ParentSessionID: "p-native-only", Origin: TaskOriginProviderNative, State: TaskRunning,
	})
	upsertTask(t, coord.Tasks(), TaskRecord{
		ID: "tl-done", ParentSessionID: "p-ledger-done", Origin: TaskOriginLocal, State: TaskDone,
	})

	got := coord.ActiveParentIDs()
	if _, ok := got["p-child-run"]; !ok {
		t.Fatalf("expected p-child-run in ActiveParentIDs, got %v", got)
	}
	if _, ok := got["p-ledger-active"]; !ok {
		t.Fatalf("expected p-ledger-active in ActiveParentIDs, got %v", got)
	}
	for _, excluded := range []string{"p-child-done", "p-native-only", "p-ledger-done"} {
		if _, ok := got[excluded]; ok {
			t.Fatalf("parent %s should not be active in %v", excluded, got)
		}
	}
}
