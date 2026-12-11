// coordinator_test.go 验证 delivery.Coordinator 的统一装配、跨组件会话清理、轮次来源编排及并发幂等 Close 行为。
package delivery

import (
	"fmt"
	"sync"
	"testing"
	"time"
)

func TestCoordinatorInitSharedLedgerAndClock(t *testing.T) {
	now := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	clk := func() time.Time { return now }

	coord := NewCoordinator(CoordinatorOptions{Clock: clk})
	defer coord.Close()

	if coord.IsClosed() {
		t.Fatal("新建 Coordinator 不应处于已关闭状态")
	}
	if coord.Hub() == nil || coord.Causes() == nil || coord.Ledger() == nil || coord.SpawnedReports() == nil || coord.ChildTasks() == nil {
		t.Fatal("Coordinator 五个协作子组件均应完成非空初始化")
	}

	// 验证 Hub 与 Coordinator 共享同一份 LetterLedger：停止会话时保信应自动写回 Ledger。
	letter := PeerLetter{
		ID:            "let-shared-1",
		FromSessionID: "sess-a",
		ToSessionID:   "sess-b",
		Text:          "请协助核对接口契约",
	}
	rec := coord.Ledger().Record(letter, LetterQueued)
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
	coord.RecordHumanTurnStart("sess-main")
	cause, ok := coord.Causes().Current("sess-main")
	if !ok || !cause.IsHuman() {
		t.Fatalf("RecordHumanTurnStart 应记录 CauseHuman，got=(%v,%v)", cause, ok)
	}

	// 预设非人类来源时，EnsureTurnCauseForStart 不应将其提权覆盖为 CauseHuman。
	coord.Causes().SetCause("sess-peer", TurnCause{By: CausePeer, SourceID: "sess-a"})
	coord.EnsureTurnCauseForStart("sess-peer")
	if cur, ok := coord.Causes().Current("sess-peer"); !ok || cur.By != CausePeer {
		t.Fatalf("EnsureTurnCauseForStart 不得覆盖已设置的非人类来源，got=(%v,%v)", cur, ok)
	}

	// 人类插话升格与自有任务等待继承验证。
	coord.Causes().MarkWaitingOwnWork("sess-peer")
	coord.PromoteHumanSteer("sess-peer")
	coord.FinishTurn("sess-peer")
	inherited := coord.ConsumeBackgroundWakeCause("sess-peer", TurnCause{})
	if !inherited.IsHuman() {
		t.Fatalf("人类插话升格后的等待态应在自有后台唤醒时继承 CauseHuman，got=%v", inherited)
	}
}

func TestCoordinatorSessionLifecycleAndPendingSummary(t *testing.T) {
	coord := NewCoordinator(CoordinatorOptions{})
	defer coord.Close()

	coord.ChildTasks().Enqueue(ChildTask{
		ID:       "task-1",
		ParentID: "parent-1",
		ChildID:  "child-1",
		Title:    "运行单元测试",
		Status:   ChildTaskRunning,
	})
	coord.ChildTasks().Enqueue(ChildTask{
		ID:       "task-2",
		ParentID: "parent-1",
		ChildID:  "child-2",
		Title:    "生成构建报告",
		Status:   ChildTaskQueued,
	})
	coord.SpawnedReports().RegisterSibling("parent-1", "child-1", "worker-1")
	coord.SpawnedReports().Linger(LingeringReport{
		OriginID:  "parent-1",
		SpawnedID: "child-1",
		Title:     "延迟报告",
		Body:      "正文",
	})
	coord.Causes().SetCause("parent-1", TurnCause{By: CauseHuman})
	coord.Ledger().Record(PeerLetter{
		ID:            "let-del-1",
		FromSessionID: "peer-1",
		ToSessionID:   "parent-1",
		Text:          "待结清来信",
	}, LetterQueued)

	// 验证 PendingSummary 直接满足 guard.PendingWaiters 签名。
	cnt, summary := coord.PendingSummary("parent-1")
	if cnt != 2 || summary == "" {
		t.Fatalf("PendingSummary 应返回 2 条未终结子任务，got=(%d,%q)", cnt, summary)
	}

	// 验证 OnSessionStopped 取消父会话未终结子任务。
	cancelled := coord.OnSessionStopped("parent-1")
	if len(cancelled) != 2 {
		t.Fatalf("OnSessionStopped 应批量取消 2 条未终结子任务，got=%d", len(cancelled))
	}
	if cntAfter, _ := coord.PendingSummary("parent-1"); cntAfter != 0 {
		t.Fatalf("停止后未终结子任务应归零，got=%d", cntAfter)
	}

	// 验证 OnSessionDeleted 跨全部 5 个组件联动清理。
	closedReceipts := coord.OnSessionDeleted("parent-1")
	if len(closedReceipts) != 1 || closedReceipts[0].Fate != LetterClosed || closedReceipts[0].Reason != "session_deleted" {
		t.Fatalf("OnSessionDeleted 应结清未读来信为 session_deleted，got=%+v", closedReceipts)
	}
	if _, ok := coord.Causes().Current("parent-1"); ok {
		t.Fatal("OnSessionDeleted 应清理 TurnCauses")
	}
	if len(coord.ChildTasks().ListForParent("parent-1")) != 0 {
		t.Fatal("OnSessionDeleted 应清理 ChildTasks")
	}
	if coord.SpawnedReports().HasLinger("child-1") || len(coord.SpawnedReports().SiblingWaitState("parent-1").Active) != 0 {
		t.Fatal("OnSessionDeleted 应清理 SpawnedReports 的兄弟与 Linger 记录")
	}
}

func TestCoordinatorOnSessionArchived(t *testing.T) {
	coord := NewCoordinator(CoordinatorOptions{})
	defer coord.Close()

	coord.Ledger().Record(PeerLetter{
		ID:            "let-arch-1",
		FromSessionID: "peer-1",
		ToSessionID:   "sess-arch",
		Text:          "归档前未读来信",
	}, LetterQueued)

	closed := coord.OnSessionArchived("sess-arch")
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
			coord.RecordHumanTurnStart(sid)
			coord.Hub().EnqueueReport(ReportItem{
				ID:        fmt.Sprintf("rep-%d", idx),
				SessionID: sid,
				Title:     "并发回报",
				Summary:   "ok",
			})
			coord.Ledger().Record(PeerLetter{
				ID:            fmt.Sprintf("let-%d", idx),
				FromSessionID: "sender",
				ToSessionID:   sid,
				Text:          "hi",
			}, LetterQueued)
			coord.ChildTasks().Enqueue(ChildTask{
				ID:       fmt.Sprintf("ct-%d", idx),
				ParentID: sid,
				ChildID:  fmt.Sprintf("child-%d", idx),
				Title:    "子任务",
			})
			_, _ = coord.PendingSummary(sid)
			coord.OnSessionStopped(sid)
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
	coord.RecordHumanTurnStart("after-close")
	coord.SetHubCallbacks(CollabHubCallbacks{OnWake: func(string, ReadyKind) {}})

	var nilCoord *Coordinator
	nilCoord.Close()
	nilCoord.RecordHumanTurnStart("x")
	nilCoord.OnSessionStopped("x")
	nilCoord.OnSessionArchived("x")
	nilCoord.OnSessionDeleted("x")
	if !nilCoord.IsClosed() {
		t.Fatal("nil Coordinator 应报告已关闭")
	}
	if cnt, summary := nilCoord.PendingSummary("x"); cnt != 0 || summary != "" {
		t.Fatalf("nil Coordinator PendingSummary 应返回零值，got=(%d,%q)", cnt, summary)
	}
}
