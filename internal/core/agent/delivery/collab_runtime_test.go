// collab_runtime_test.go 验证 CauseTracker、LetterLedger、SpawnedReportTracker、TaskLedger 与 CollabHub 的核心不变量与并发安全。
package delivery

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"plume/internal/core/session"
)

type fakeTimer struct {
	clock   *fakeClock
	fireAt  time.Time
	fn      func()
	stopped bool
	fired   bool
}

func (ft *fakeTimer) Stop() bool {
	ft.clock.mu.Lock()
	defer ft.clock.mu.Unlock()
	if ft.stopped || ft.fired {
		return false
	}
	ft.stopped = true
	return true
}

type fakeClock struct {
	mu     sync.Mutex
	now    time.Time
	timers []*fakeTimer
}

func newFakeClock(start time.Time) *fakeClock {
	return &fakeClock{now: start}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) AfterFunc(d time.Duration, fn func()) Timer {
	c.mu.Lock()
	defer c.mu.Unlock()
	ft := &fakeTimer{clock: c, fireAt: c.now.Add(d), fn: fn}
	c.timers = append(c.timers, ft)
	return ft
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	var due []*fakeTimer
	for _, ft := range c.timers {
		if !ft.stopped && !ft.fired && !ft.fireAt.After(c.now) {
			ft.fired = true
			due = append(due, ft)
		}
	}
	c.mu.Unlock()
	for _, ft := range due {
		ft.fn()
	}
}

func TestCauseTrackerBindingPromotionSnapshotAndStaleFinishGuard(t *testing.T) {
	ct := NewCauseTracker()
	if ct.CanAutoSpawn("s1") {
		t.Fatal("未设置来源时不得允许自动派生")
	}

	// 空 By 归一化为 CauseRuntime，绝不默认放行 CauseHuman。
	gotZero := ct.Begin("s1", "t0", TurnCause{})
	if gotZero.By != CauseRuntime || ct.CanAutoSpawn("s1") {
		t.Fatalf("零值 TurnCause 必须归一化为 CauseRuntime：got=%+v can=%v", gotZero, ct.CanAutoSpawn("s1"))
	}

	for _, kind := range []TurnCauseKind{CauseLaunch, CausePeer, CauseReport, CauseRuntime} {
		ct.Begin("s1", "t-"+string(kind), TurnCause{By: kind, SourceID: "src", Chain: "c1"})
		if ct.CanAutoSpawn("s1") {
			t.Fatalf("来源 %s 不得允许自动派生", kind)
		}
	}

	// NoteRead 记录已读来信并按 LetterID 去重；PromoteHuman 仅升格因果并保留 turnID 与 ReadLetters。
	ct.Begin("s1", "t-peer", TurnCause{By: CausePeer, SourceID: "p1", Chain: "c1"})
	ct.NoteRead("s1",
		session.RecordPeerLetter{LetterID: "L1", FromSessionID: "p1", FromLabel: "Alpha"},
		session.RecordPeerLetter{LetterID: "L1", FromSessionID: "p1", FromLabel: "Alpha"},
		session.RecordPeerLetter{LetterID: "L2", FromSessionID: "p2", FromLabel: "Beta"},
	)
	ct.PromoteHuman("s1")
	if !ct.CanAutoSpawn("s1") {
		t.Fatal("PromoteHuman 后应允许自动派生")
	}
	snap, ok := ct.CurrentSnapshot("s1")
	if !ok || snap.TurnID != "t-peer" || !snap.Cause.IsHuman() || len(snap.ReadLetters) != 2 || !snap.HasReadFrom("p1") || !snap.HasReadFrom("p2") {
		t.Fatalf("CurrentSnapshot 异常：ok=%v snap=%+v", ok, snap)
	}

	// 滞后旧 turnID 调 Finish 绝不得摘除当前新轮。
	if _, staleOK := ct.Finish("s1", "t-old"); staleOK {
		t.Fatal("不匹配的旧 turnID 不得摘除当前活跃轮次")
	}
	if !ct.CanAutoSpawn("s1") {
		t.Fatal("被拒的旧 Finish 不得破坏当前活跃状态")
	}

	// 精确匹配 (s1, t-peer) 原子摘除并返回快照，随后空闲期间禁止自动派生。
	popped, poppedOK := ct.Finish("s1", "t-peer")
	if !poppedOK || popped.TurnID != "t-peer" || len(popped.ReadLetters) != 2 {
		t.Fatalf("Finish 应原子返回完整快照：ok=%v snap=%+v", poppedOK, popped)
	}
	if ct.CanAutoSpawn("s1") {
		t.Fatal("Finish 之后空闲期间不得视为可自动派生")
	}
	if _, againOK := ct.Finish("s1", "t-peer"); againOK {
		t.Fatal("同一轮次重复 Finish 必须幂等返回 false")
	}

	// Clear 之后绝不回退为 human。
	ct.Begin("s1", "t-human", TurnCause{By: CauseHuman})
	ct.Clear("s1")
	if ct.CanAutoSpawn("s1") {
		t.Fatal("Clear 后不得视为 CauseHuman")
	}
}

func TestLetterLedgerLifecycleAndEvictionCap(t *testing.T) {
	clk := newFakeClock(time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC))
	ledger := NewLetterLedger()
	ledger.SetClock(clk.Now)

	var mu sync.Mutex
	var events []LetterFate
	ledger.SetOnChange(func(r LetterReceipt) {
		mu.Lock()
		events = append(events, r.Fate)
		mu.Unlock()
	})

	if _, err := ledger.Record(PeerLetter{ID: "L1", FromSessionID: "a", FromLabel: "Alpha", ToSessionID: "b", Text: "hi"}, LetterQueued, ""); err != nil {
		t.Fatal(err)
	}
	if _, ok := ledger.Transition("L1", LetterRead, ""); !ok {
		t.Fatal("Transition(LetterRead) 应成功")
	}
	rec, ok := ledger.MarkReplied("L1", "L2")
	if !ok || rec.Fate != LetterReplied || rec.ReplyLetterID != "L2" {
		t.Fatalf("MarkReplied 异常：ok=%v rec=%+v", ok, rec)
	}
	if list := ledger.ListForSession("b"); len(list) != 1 || list[0].Letter.ID != "L1" {
		t.Fatalf("ListForSession 异常：%+v", list)
	}

	// 写入超过 FatesKept(500) 条终态记录，验证严格保留最新 500 条并淘汰最早条目。
	for i := 1; i <= FatesKept+20; i++ {
		if _, err := ledger.Record(PeerLetter{
			ID:            fmt.Sprintf("cap-%04d", i),
			FromSessionID: "a",
			ToSessionID:   "c",
			Text:          "msg",
		}, LetterRefused, "refused_by_policy"); err != nil {
			t.Fatalf("Record #%d 失败：%v", i, err)
		}
	}
	if ledger.Len() != FatesKept {
		t.Fatalf("账本条数应严格截断在 %d，got=%d", FatesKept, ledger.Len())
	}
	if _, exists := ledger.Get("L1"); exists {
		t.Fatal("最早的 L1 应已被淘汰")
	}
	if _, exists := ledger.Get("cap-0020"); exists {
		t.Fatal("cap-0020 应已被淘汰")
	}
	if _, exists := ledger.Get("cap-0021"); !exists {
		t.Fatal("cap-0021 应保留在最近 500 条中")
	}
	if _, exists := ledger.Get(fmt.Sprintf("cap-%04d", FatesKept+20)); !exists {
		t.Fatal("最新一条记录应保留")
	}
	mu.Lock()
	evCount := len(events)
	mu.Unlock()
	if evCount < FatesKept+20 {
		t.Fatalf("状态变更回调触发次数异常：got=%d", evCount)
	}
}

func TestSpawnedReportsFormattingWakeRulesAndApprovalProbeSiblings(t *testing.T) {
	clk := newFakeClock(time.Date(2026, 12, 5, 11, 0, 0, 0, time.UTC))
	waiting := map[string]bool{}
	var waitMu sync.Mutex
	tr := NewSpawnedReportTracker()
	tr.SetClock(clk.Now)
	tr.SetAfterFunc(clk.AfterFunc)
	tr.SetApprovalProbe(func(_ context.Context, ids []string) map[string]bool {
		waitMu.Lock()
		defer waitMu.Unlock()
		out := make(map[string]bool, len(ids))
		for _, id := range ids {
			if waiting[id] {
				out[id] = true
			}
		}
		return out
	})
	defer tr.Close()

	// Unicode 400 字符截断并包入 <session-report>。
	longZH := strings.Repeat("测", ReportMaxChars+50)
	formatted := FormatReport("子会话\n标题", longZH)
	if !strings.HasPrefix(formatted, "<session-report title=\"子会话 标题\">\n") || !strings.HasSuffix(formatted, "\n</session-report>") {
		t.Fatalf("报告标签格式异常：%q", formatted[:64])
	}
	inner := strings.TrimSuffix(strings.TrimPrefix(formatted, "<session-report title=\"子会话 标题\">\n"), "\n</session-report>")
	if utf8.RuneCountInString(inner) != ReportMaxChars {
		t.Fatalf("报告正文应截取前 %d 个 Unicode 字符，got=%d", ReportMaxChars, utf8.RuneCountInString(inner))
	}

	// ShouldWakeOrigin 判定矩阵。
	if !ShouldWakeOrigin(TurnCause{By: CauseLaunch}, false, "done") {
		t.Fatal("CauseLaunch + done 应唤醒来源")
	}
	if ShouldWakeOrigin(TurnCause{By: CauseLaunch}, false, "error") {
		t.Fatal("非 done 不得唤醒来源")
	}
	if !ShouldWakeOrigin(TurnCause{By: CausePeer}, true, "done") {
		t.Fatal("本轮读过来处信 + done 应唤醒来源")
	}
	if ShouldWakeOrigin(TurnCause{By: CausePeer}, false, "done") {
		t.Fatal("未读来处信的同级轮次不得唤醒来源")
	}
	if ShouldWakeOrigin(TurnCause{By: CauseHuman}, false, "done") {
		t.Fatal("人类直接在派生会话发话且未读来处信时不得唤醒来源")
	}

	// 兄弟聚批等待状态、实时 ApprovalProbe 判定与 SpawnedWaitMax 超时。
	ctx := context.Background()
	tr.RegisterSibling("origin-1", "sib-a", "前端构建")
	tr.RegisterSibling("origin-1", "sib-b", "接口联调")
	tr.RegisterSibling("origin-1", "sib-c", "数据库迁移")

	st1 := tr.MarkSiblingFinished(ctx, "sib-a")
	if !st1.ShouldWait || len(st1.Active) != 2 || len(st1.WaitingApproval) != 0 {
		t.Fatalf("尚有 2 个活跃兄弟时应继续等待聚批：%+v", st1)
	}

	waitMu.Lock()
	waiting["sib-b"] = true
	waiting["sib-c"] = true
	waitMu.Unlock()
	st2 := tr.SiblingWaitState(ctx, "origin-1")
	if st2.ShouldWait || len(st2.WaitingApproval) != 2 {
		t.Fatalf("剩余兄弟全卡审批时不得阻塞：%+v", st2)
	}
	tail := FormatReportTail(waitingLabelsFromStatus(st2))
	if !strings.Contains(tail, "接口联调") || !strings.Contains(tail, "数据库迁移") || !strings.Contains(tail, "不要停它") {
		t.Fatalf("FormatReportTail 应点名卡审兄弟并包含禁干涉指令：%q", tail)
	}

	// 解除 sib-b 审批后推进 60s 触发 SpawnedWaitMax 超时放行。
	waitMu.Lock()
	waiting["sib-b"] = false
	waitMu.Unlock()
	if !tr.SiblingWaitState(ctx, "origin-1").ShouldWait {
		t.Fatal("sib-b 恢复活跃且未超时前应继续等待")
	}
	clk.Advance(SpawnedWaitMax)
	stTimeout := tr.SiblingWaitState(ctx, "origin-1")
	if !stTimeout.TimedOut || stTimeout.ShouldWait {
		t.Fatalf("超过 SpawnedWaitMax(60s) 后应超时不再等待：%+v", stTimeout)
	}
}

func TestManagedChildrenLifecycleAndParentStop(t *testing.T) {
	coord := NewCoordinator(CoordinatorOptions{})
	t.Cleanup(coord.Close)
	tr := coord.Tasks()
	first := TaskRecord{ID: "t1", ParentSessionID: "p1", ChildSessionID: "c1", Description: "写测试"}
	third := TaskRecord{ID: "t3", ParentSessionID: "p1", ChildSessionID: "c3", Description: "已完结"}
	upsertTask(t, tr, first)
	upsertTask(t, tr, TaskRecord{ID: "t2", ParentSessionID: "p1", ChildSessionID: "c2", Description: "跑编译"})
	upsertTask(t, tr, third)
	upsertTask(t, tr, TaskRecord{ID: "t4", ParentSessionID: "p2", ChildSessionID: "c4", Description: "他父任务"})

	first.State = TaskRunning
	upsertTask(t, tr, first)
	if got, ok := tr.Get(first.ID); !ok || got.State != TaskRunning {
		t.Fatal("t1 应成功切为 running")
	}
	third.State = TaskDone
	upsertTask(t, tr, third)
	if got, ok := tr.Get(third.ID); !ok || got.State != TaskDone {
		t.Fatal("t3 应成功完成")
	}
	if cnt, sum := tr.PendingSummary("p1"); cnt != 2 || !strings.Contains(sum, "写测试") {
		t.Fatalf("PendingSummary 应返回 2 个在途任务：cnt=%d sum=%q", cnt, sum)
	}

	// L1 OnSessionStopped 仅暂停父会话自动唤醒，不越权抢先改写 L3 托管子任务终态。
	coord.OnSessionStopped("p1")
	if got, _ := tr.Get("t1"); got.State != TaskRunning {
		t.Fatalf("L1 OnSessionStopped 不应越权改写运行中任务：%+v", got)
	}

	cancelled := tr.CancelForParent("p1", TaskStopParentStopped)
	if len(cancelled) != 2 {
		t.Fatalf("CancelForParent 应取消 p1 下 2 条未终结任务，got=%d", len(cancelled))
	}
	if got, _ := tr.Get("t1"); got.State != TaskStopped || got.StopReason != TaskStopParentStopped {
		t.Fatalf("t1 应标记为 parent_stopped 取消：%+v", got)
	}
	if err := tr.UpsertMemory(first); err == nil {
		t.Fatal("迟到的流式更新不得复活已取消任务")
	}
	if err := tr.Upsert(first); err == nil {
		t.Fatal("迟到的运行态更新不得复活已取消任务")
	}
	if got, ok := tr.Get(first.ID); !ok || got.State != TaskStopped {
		t.Fatalf("迟到更新破坏了取消记录：%+v", got)
	}
	if got, _ := tr.Get("t3"); got.State != TaskDone {
		t.Fatalf("已完成的 t3 不得被覆写为取消：%+v", got)
	}
	if got, _ := tr.Get("t4"); got.State != TaskQueued {
		t.Fatalf("其他父会话任务 t4 不得受影响：%+v", got)
	}
	if got, ok := tr.FindBySession("c1"); !ok || got.ID != first.ID || len(tr.ListForParent("p1")) != 3 {
		t.Fatal("FindBySession / ListForParent 返回数量异常")
	}

	coord.ForgetSession("p1", "")
	if len(tr.ListForParent("p1")) != 0 || len(tr.ListForParent("p2")) != 1 {
		t.Fatal("ForgetSession 应仅清理 p1 关联任务")
	}
}

func TestCollabHubCoalescePriorityAutoWakeLimitAndCancelModes(t *testing.T) {
	clk := newFakeClock(time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC))
	ledger := NewLetterLedger()
	ledger.SetClock(clk.Now)
	causes := NewCauseTracker()

	var (
		mu        sync.Mutex
		wakes     []ReadyKind
		limitHits int
	)
	hub := NewCollabHub(CollabHubOptions{
		Window:    BackgroundCoalesceWindow,
		Clock:     clk.Now,
		AfterFunc: clk.AfterFunc,
		Ledger:    ledger,
		Causes:    causes,
		OnWake: func(_ string, kind ReadyKind) {
			mu.Lock()
			wakes = append(wakes, kind)
			mu.Unlock()
		},
		OnAutoWakeLimitHit: func(string) {
			mu.Lock()
			limitHits++
			mu.Unlock()
		},
	})
	defer hub.Close()

	// 1. 三档优先级 400ms 聚批：按 Spawned -> Letter -> Other 逆序入队，Claim 时按 Other > Letter > Spawned 排序；
	// Claim 绝不提前标 LetterRead，仅 Ack 后标 LetterRead 并记入 CauseTracker.NoteRead。
	causes.Begin("s1", "turn-1", TurnCause{By: CauseHuman})
	hub.EnqueueSpawnedReport(SpawnedReportItem{ID: "sp1", OriginID: "s1", SpawnedID: "child-sp", Title: "研究", Body: "结论", Wake: true})
	l0 := PeerLetter{ID: "L0", FromSessionID: "peer1", FromLabel: "Peer1", FromMode: "auto", ToSessionID: "s1", Text: "请同步"}
	if _, err := ledger.Record(l0, LetterQueued, ""); err != nil {
		t.Fatal(err)
	}
	hub.EnqueueLetter(l0)
	hub.EnqueueReport(ReportItem{ID: "r1", SessionID: "s1", ChildID: "sub1", Title: "构建", Summary: "成功"})

	clk.Advance(399 * time.Millisecond)
	if hub.ReadyCount("s1") != 0 {
		t.Fatal("400ms 窗口未到前不应刷出聚批")
	}
	clk.Advance(1 * time.Millisecond)
	batch, ok := hub.Claim("s1", ClaimStep, InboundPolicyModeParity, "auto")
	if !ok || len(batch.Items) != 3 {
		t.Fatalf("应一次性聚批 3 条项：ok=%v len=%d", ok, len(batch.Items))
	}
	if batch.Items[0].Kind != ReadyOther || batch.Items[1].Kind != ReadyLetter || batch.Items[2].Kind != ReadySpawned {
		t.Fatalf("三档优先级排序错误：%+v", batch.Items)
	}
	if !strings.Contains(batch.Text, DeliveredHeader) || !strings.Contains(batch.Text, PeerLetterLead) {
		t.Fatalf("合成批次应同时携带 DeliveredHeader 与 PeerLetterLead：%q", batch.Text)
	}
	if rec, _ := ledger.Get("L0"); rec.Fate != LetterQueued {
		t.Fatalf("Claim 未 Ack 前账本必须仍为 LetterQueued，got=%s", rec.Fate)
	}
	hub.Ack(batch)
	if rec, _ := ledger.Get("L0"); rec.Fate != LetterRead {
		t.Fatalf("Ack 后账本应更新为 LetterRead，got=%s", rec.Fate)
	}
	if snap, _ := causes.CurrentSnapshot("s1"); !snap.HasReadFrom("peer1") {
		t.Fatalf("Ack 后 CauseTracker 应记录已读 peer1：%+v", snap)
	}

	// 2. 10 -> 11 因果链自动唤醒熔断，且仅触发一次 OnAutoWakeLimitHit；ReadyOther 无视上限；人类新链恢复。
	chain1 := NewChainID()
	for i := 1; i <= AutoWakeLimit; i++ {
		ltr := PeerLetter{ID: fmt.Sprintf("auto-%d", i), FromSessionID: "peer1", FromMode: "auto", ToSessionID: "s1", Text: fmt.Sprintf("ping %d", i), Chain: chain1}
		if _, err := ledger.Record(ltr, LetterQueued, ""); err != nil {
			t.Fatal(err)
		}
		hub.EnqueueLetter(ltr)
		clk.Advance(BackgroundCoalesceWindow)
		claimed, consumed := hub.Claim("s1", ClaimWake, InboundPolicyModeParity, "auto")
		if !consumed {
			t.Fatalf("第 %d 轮自动唤醒应成功", i)
		}
		hub.Ack(claimed)
	}

	// 第 11、12 轮强行进 held(chain_quota)，且 OnAutoWakeLimitHit 只触发 1 次。
	for i := 11; i <= 12; i++ {
		ltr := PeerLetter{ID: fmt.Sprintf("auto-%d", i), FromSessionID: "peer1", FromMode: "auto", ToSessionID: "s1", Text: fmt.Sprintf("ping %d", i), Chain: chain1}
		if _, err := ledger.Record(ltr, LetterQueued, ""); err != nil {
			t.Fatal(err)
		}
		hub.EnqueueLetter(ltr)
		clk.Advance(BackgroundCoalesceWindow)
	}
	if hub.ReadyCount("s1") != 0 {
		t.Fatalf("第 11/12 轮来信应全部进入 held 而非 ready：ready=%d", hub.ReadyCount("s1"))
	}
	mu.Lock()
	hits := limitHits
	mu.Unlock()
	if hits != 1 {
		t.Fatalf("触达自动唤醒上限后应仅发 1 次通知，got=%d", hits)
	}
	if rec, _ := ledger.Get("auto-11"); rec.Fate != LetterHeld || rec.Reason != "chain_quota" {
		t.Fatalf("被链限流暂存的来信状态应为 LetterHeld(chain_quota)，got=%+v", rec)
	}

	// ReadyOther 无视因果链自动唤醒上限，照常唤醒并消费。
	hub.EnqueueReport(ReportItem{ID: "r-own", SessionID: "s1", ChildID: "sub2", Summary: "自有子任务完成"})
	clk.Advance(BackgroundCoalesceWindow)
	ownBatch, ok := hub.Claim("s1", ClaimTurnEnd, InboundPolicyModeParity, "auto")
	if !ok || !ownBatch.HasOther || ownBatch.HasLetter {
		t.Fatalf("ReadyOther 应绕过自动唤醒上限正常消费：ok=%v batch=%+v", ok, ownBatch)
	}

	// 人类发言签发新因果链后，轮首 ClaimTurnStart 取出 held，新链自动唤醒恢复。
	humanCause := causes.Begin("s1", "turn-human-new", TurnCause{By: CauseHuman})
	if humanCause.Chain == "" || humanCause.Chain == chain1 {
		t.Fatalf("人类轮必须签发新的因果链令牌：got=%q old=%q", humanCause.Chain, chain1)
	}
	heldBatch, ok := hub.Claim("s1", ClaimTurnStart, InboundPolicyModeParity, "auto")
	if !ok || len(heldBatch.Items) != 2 {
		t.Fatalf("ClaimTurnStart 应取出全部 2 条 held 来信：ok=%v len=%d", ok, len(heldBatch.Items))
	}
	hub.Ack(heldBatch)
	hub.EnqueueLetter(PeerLetter{ID: "after-human", FromSessionID: "peer1", FromMode: "auto", ToSessionID: "s1", Text: "resume", Chain: humanCause.Chain})
	clk.Advance(BackgroundCoalesceWindow)
	if _, ok := hub.Claim("s1", ClaimWake, InboundPolicyModeParity, "auto"); !ok {
		t.Fatal("新因果链下自动唤醒应恢复")
	}

	// 3. CancelStopped 丢弃 ReadyOther 但保留 ReadyLetter/ReadySpawned 至 held；CancelClosed 全清并结清为 LetterClosed。
	lStop := PeerLetter{ID: "L-stop", FromSessionID: "peer1", FromMode: "auto", ToSessionID: "s2", Text: "keep me"}
	if _, err := ledger.Record(lStop, LetterQueued, ""); err != nil {
		t.Fatal(err)
	}
	hub.EnqueueReport(ReportItem{ID: "r-drop", SessionID: "s2", ChildID: "c-drop", Summary: "drop me"})
	hub.EnqueueLetter(lStop)
	hub.EnqueueSpawnedReport(SpawnedReportItem{ID: "sp-keep", OriginID: "s2", SpawnedID: "c-sp", Title: "保留", Body: "不丢", Wake: true})

	hub.SetStopped("s2", true)
	if hub.ReadyCount("s2") != 0 {
		t.Fatalf("CancelStopped 后 ready 应归零，got=%d", hub.ReadyCount("s2"))
	}
	if rec, _ := ledger.Get("L-stop"); rec.Fate != LetterHeld {
		t.Fatalf("停止保信后账本应更新为 LetterHeld，got=%s", rec.Fate)
	}

	hub.CancelSession("s2", CancelClosed)
	if _, stillHas := hub.Claim("s2", ClaimTurnStart, InboundPolicyModeParity, "auto"); stillHas {
		t.Fatal("CancelClosed 后不应残留任何 held 项")
	}
	if rec, _ := ledger.Get("L-stop"); rec.Fate != LetterClosed {
		t.Fatalf("CancelClosed 应将未读信结清为 LetterClosed，got=%s", rec.Fate)
	}
}

func TestCollabRuntimeConcurrentSafety(t *testing.T) {
	clk := newFakeClock(time.Date(2026, 12, 5, 14, 0, 0, 0, time.UTC))
	ledger := NewLetterLedger()
	causes := NewCauseTracker()
	tasks := NewTaskLedger()
	reports := NewSpawnedReportTracker()
	reports.SetClock(clk.Now)
	reports.SetAfterFunc(clk.AfterFunc)
	defer reports.Close()
	hub := NewCollabHub(CollabHubOptions{
		Window:    BackgroundCoalesceWindow,
		Clock:     clk.Now,
		AfterFunc: clk.AfterFunc,
		Ledger:    ledger,
		Causes:    causes,
	})
	defer hub.Close()

	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			sid := fmt.Sprintf("sess-%d", id%3)
			for i := 0; i < 20; i++ {
				turnID := fmt.Sprintf("turn-%d-%d", id, i)
				causes.Begin(sid, turnID, TurnCause{By: CauseHuman})
				causes.NoteRead(sid, session.RecordPeerLetter{LetterID: fmt.Sprintf("ltr-%d-%d", id, i), FromSessionID: "other"})
				_, _ = causes.CurrentSnapshot(sid)

				tid := fmt.Sprintf("task-%d-%d", id, i)
				for _, state := range []TaskState{TaskQueued, TaskRunning, TaskDone} {
					rec := TaskRecord{ID: tid, ParentSessionID: sid, ChildSessionID: "c", Description: "work", State: state}
					if err := tasks.Upsert(rec); err != nil {
						t.Error(err)
					}
				}

				lid := fmt.Sprintf("ltr-%d-%d", id, i)
				ltr := PeerLetter{ID: lid, FromSessionID: "other", FromMode: "auto", ToSessionID: sid, Text: "hello"}
				_, _ = ledger.Record(ltr, LetterQueued, "")
				hub.EnqueueLetter(ltr)
				reports.RegisterSibling(sid, tid, tid)
				_ = reports.MarkSiblingFinished(context.Background(), tid)
				clk.Advance(BackgroundCoalesceWindow)
				if b, ok := hub.Claim(sid, ClaimStep, InboundPolicyModeParity, "auto"); ok {
					hub.Restore(b, true, "turn_aborted")
				}
				if b, ok := hub.Claim(sid, ClaimTurnStart, InboundPolicyModeParity, "auto"); ok {
					hub.Ack(b)
				}
				_, _ = causes.Finish(sid, turnID)
			}
		}(g)
	}
	wg.Wait()
}
