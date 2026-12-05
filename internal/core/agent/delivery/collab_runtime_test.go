package delivery

import (
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"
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

func TestCauseTrackerPermissionsPromotionWaitingAndClear(t *testing.T) {
	ct := NewCauseTracker()
	if ct.CanAutoSpawn("s1") {
		t.Fatal("未设置来源时不得允许自动派生")
	}

	for _, kind := range []TurnCauseKind{CauseSteward, CauseLaunch, CausePeer, CauseReport, CauseRuntime} {
		ct.SetCause("s1", TurnCause{By: kind, SourceID: "src"})
		if ct.CanAutoSpawn("s1") {
			t.Fatalf("来源 %s 不得允许自动派生", kind)
		}
	}

	// 仅 CauseHuman 允许自动派生；PromoteHuman 在步间升格为 human。
	ct.SetCause("s1", TurnCause{By: CausePeer, SourceID: "p1"})
	ct.MarkWaitingOwnWork("s1")
	ct.PromoteHuman("s1")
	if !ct.CanAutoSpawn("s1") {
		t.Fatal("PromoteHuman 后应允许自动派生")
	}

	// 轮次结束后等待自有后台任务返回，收到 CausePeer 不得借用 CauseHuman 提权。
	ct.FinishTurn("s1")
	if ct.CanAutoSpawn("s1") {
		t.Fatal("FinishTurn 空闲期间不得视为可自动派生")
	}
	peerWake := ct.ConsumeForWake("s1", TurnCause{By: CausePeer, SourceID: "p2"})
	if peerWake.By != CausePeer || ct.CanAutoSpawn("s1") {
		t.Fatalf("同级来信唤醒不得继承 human 权限：got=%+v can=%v", peerWake, ct.CanAutoSpawn("s1"))
	}

	// 自有后台回报到达时沿用保存的 CauseHuman。
	reportWake := ct.ConsumeForWake("s1", TurnCause{By: CauseReport})
	if reportWake.By != CauseHuman || !ct.CanAutoSpawn("s1") {
		t.Fatalf("自有后台任务返回应继承原 CauseHuman：got=%+v can=%v", reportWake, ct.CanAutoSpawn("s1"))
	}

	// 模拟重启/Clear 丢失记录：绝不回退为 human。
	ct.MarkWaitingOwnWork("s1")
	ct.Clear("s1")
	afterRestart := ct.ConsumeForWake("s1", TurnCause{})
	if afterRestart.By != CauseRuntime || ct.CanAutoSpawn("s1") {
		t.Fatalf("Clear 后恢复不得视为 human：got=%+v", afterRestart)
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

	ledger.Record(PeerLetter{ID: "L1", FromSessionID: "a", FromLabel: "Alpha", ToSessionID: "b", Text: "hi"}, LetterQueued)
	if _, ok := ledger.SetFate("L1", LetterRead, ""); !ok {
		t.Fatal("SetFate(LetterRead) 应成功")
	}
	rec, ok := ledger.MarkReplied("L1", "L2")
	if !ok || rec.Fate != LetterReplied || rec.ReplyLetterID != "L2" {
		t.Fatalf("MarkReplied 异常：ok=%v rec=%+v", ok, rec)
	}
	if list := ledger.ListForSession("b"); len(list) != 1 || list[0].Letter.ID != "L1" {
		t.Fatalf("ListForSession 异常：%+v", list)
	}

	// 写入超过 FatesKept(500) 条记录，验证严格保留最新 500 条并淘汰最早条目。
	for i := 1; i <= FatesKept+20; i++ {
		ledger.Record(PeerLetter{
			ID:            fmt.Sprintf("cap-%04d", i),
			FromSessionID: "a",
			ToSessionID:   "c",
			Text:          "msg",
		}, LetterQueued)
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

func TestSpawnedReportsFormattingWakeRulesLingerAndSiblings(t *testing.T) {
	clk := newFakeClock(time.Date(2026, 12, 5, 11, 0, 0, 0, time.UTC))
	tr := NewSpawnedReportTracker()
	tr.SetClock(clk.Now)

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

	// Linger：本轮未归子任务暂挂，等 Bus 空闲后静默补交且 Wake 强制为 false。
	bus := NewBus()
	endTurn := bus.BeginTurn("child-1")
	deliveredCh := make(chan LingeringReport, 1)
	tr.LingerUntilIdle(bus, LingeringReport{
		OriginID:  "origin-1",
		SpawnedID: "child-1",
		Title:     "后台构建",
		Body:      "构建完成",
		Wake:      true, // 应被强制覆写为 false
	}, func(rep LingeringReport) {
		deliveredCh <- rep
	})
	if !tr.HasLinger("child-1") {
		t.Fatal("运行中应暂挂 Linger 报告")
	}
	endTurn()
	select {
	case rep := <-deliveredCh:
		if rep.Wake || rep.Body != "构建完成" {
			t.Fatalf("Linger 空闲补交必须 Wake=false 且保留正文：%+v", rep)
		}
	default:
		t.Fatal("EndTurn 后应同步触发 Linger 补交回调")
	}

	// 兄弟聚批等待状态、卡审批点名尾注与 SpawnedWaitMax 超时。
	tr.RegisterSibling("origin-1", "sib-a", "前端构建")
	tr.RegisterSibling("origin-1", "sib-b", "接口联调")
	tr.RegisterSibling("origin-1", "sib-c", "数据库迁移")

	st1 := tr.MarkSiblingFinished("sib-a")
	if !st1.ShouldWait || len(st1.Active) != 2 || st1.ApprovalTail != "" {
		t.Fatalf("尚有 2 个活跃兄弟时应继续等待聚批：%+v", st1)
	}

	tr.SetSiblingWaitingApproval("sib-b", true)
	tr.SetSiblingWaitingApproval("sib-c", true)
	st2 := tr.SiblingWaitState("origin-1")
	if st2.ShouldWait || !strings.Contains(st2.ApprovalTail, "接口联调") || !strings.Contains(st2.ApprovalTail, "数据库迁移") {
		t.Fatalf("剩余兄弟全卡审批时不得阻塞，且应输出点名尾注：%+v", st2)
	}

	// 解除 sib-b 审批后推进 60s 触发 SpawnedWaitMax 超时放行。
	tr.SetSiblingWaitingApproval("sib-b", false)
	if !tr.SiblingWaitState("origin-1").ShouldWait {
		t.Fatal("sib-b 恢复活跃且未超时前应继续等待")
	}
	clk.Advance(SpawnedWaitMax)
	stTimeout := tr.SiblingWaitState("origin-1")
	if !stTimeout.TimedOut || stTimeout.ShouldWait {
		t.Fatalf("超过 SpawnedWaitMax(60s) 后应超时不再等待：%+v", stTimeout)
	}
}

func TestChildTaskTrackerLifecycleAndParentStop(t *testing.T) {
	tr := NewChildTaskTracker()
	tr.Enqueue(ChildTask{ID: "t1", ParentID: "p1", ChildID: "c1", Title: "写测试"})
	tr.Enqueue(ChildTask{ID: "t2", ParentID: "p1", ChildID: "c2", Title: "跑编译"})
	tr.Enqueue(ChildTask{ID: "t3", ParentID: "p1", ChildID: "c3", Title: "已完结"})
	tr.Enqueue(ChildTask{ID: "t4", ParentID: "p2", ChildID: "c4", Title: "他父任务"})

	if _, ok := tr.MarkRunning("t1"); !ok {
		t.Fatal("t1 应成功切为 running")
	}
	if _, ok := tr.Complete("t3"); !ok {
		t.Fatal("t3 应成功完成")
	}
	if cnt, sum := tr.PendingSummary("p1"); cnt != 2 || !strings.Contains(sum, "写测试") {
		t.Fatalf("PendingSummary 应返回 2 个在途任务：cnt=%d sum=%q", cnt, sum)
	}

	cancelled := tr.CancelByParentStop("p1")
	if len(cancelled) != 2 {
		t.Fatalf("CancelByParentStop 应取消 p1 下 2 条未终结任务，got=%d", len(cancelled))
	}
	if got, _ := tr.Get("t1"); got.Status != ChildTaskCancelled || got.CancelledBy != "parent_stop" {
		t.Fatalf("t1 应标记为 parent_stop 取消：%+v", got)
	}
	if _, ok := tr.MarkRunning("t1"); ok {
		t.Fatal("已取消任务不得被 MarkRunning 复活")
	}
	if got, _ := tr.Get("t3"); got.Status != ChildTaskDone {
		t.Fatalf("已完成的 t3 不得被覆写为取消：%+v", got)
	}
	if got, _ := tr.Get("t4"); got.Status != ChildTaskQueued {
		t.Fatalf("其他父会话任务 t4 不得受影响：%+v", got)
	}
	if len(tr.ListForChild("c1")) != 1 || len(tr.ListForParent("p1")) != 3 {
		t.Fatal("ListForChild / ListForParent 返回数量异常")
	}

	tr.ForgetSession("p1")
	if len(tr.ListForParent("p1")) != 0 || len(tr.ListForParent("p2")) != 1 {
		t.Fatal("ForgetSession 应仅清理 p1 关联任务")
	}
}

func TestCollabHubCoalescePriorityAutoWakeLimitAndCancelModes(t *testing.T) {
	clk := newFakeClock(time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC))
	ledger := NewLetterLedger()
	ledger.SetClock(clk.Now)

	var (
		mu        sync.Mutex
		wakes     []ReadyKind
		limitHits int
		closedIDs []string
	)
	hub := NewCollabHub(CollabHubOptions{
		Window:    BackgroundCoalesceWindow,
		Clock:     clk.Now,
		AfterFunc: clk.AfterFunc,
		Ledger:    ledger,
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
		OnLetterClosed: func(_ string, ls []PeerLetter) {
			mu.Lock()
			for _, l := range ls {
				closedIDs = append(closedIDs, l.ID)
			}
			mu.Unlock()
		},
	})
	defer hub.Close()

	// 1. 三档优先级 400ms 聚批：按 Spawned -> Letter -> Other 逆序入队，消费时按 Other > Letter > Spawned 排序。
	hub.EnqueueSpawnedReport(SpawnedReportItem{ID: "sp1", OriginID: "s1", SpawnedID: "child-sp", Title: "研究", Body: "结论", Wake: true})
	l0 := PeerLetter{ID: "L0", FromSessionID: "peer1", FromLabel: "Peer1", ToSessionID: "s1", Text: "请同步"}
	ledger.Record(l0, LetterQueued)
	hub.EnqueueLetter(l0)
	hub.EnqueueReport(ReportItem{ID: "r1", SessionID: "s1", ChildID: "sub1", Title: "构建", Summary: "成功"})

	clk.Advance(399 * time.Millisecond)
	if hub.ReadyCount("s1") != 0 {
		t.Fatal("400ms 窗口未到前不应刷出聚批")
	}
	clk.Advance(1 * time.Millisecond)
	batch, ok := hub.ConsumeBoundary("s1", false, nil, false)
	if !ok || len(batch.Items) != 3 {
		t.Fatalf("应一次性聚批 3 条项：ok=%v len=%d", ok, len(batch.Items))
	}
	if batch.Items[0].Kind != ReadyOther || batch.Items[1].Kind != ReadyLetter || batch.Items[2].Kind != ReadySpawned {
		t.Fatalf("三档优先级排序错误：%+v", batch.Items)
	}
	if !strings.Contains(batch.Text, DeliveredHeader) || !strings.Contains(batch.Text, PeerLetterLead) {
		t.Fatalf("合成批次应同时携带 DeliveredHeader 与 PeerLetterLead：%q", batch.Text)
	}
	if rec, _ := ledger.Get("L0"); rec.Fate != LetterRead {
		t.Fatalf("已消费来信在账本中应更新为 LetterRead，got=%s", rec.Fate)
	}

	// 2. 10 -> 11 自动唤醒熔断，且仅触发一次 OnAutoWakeLimitHit；ReadyOther 无视上限；人类介入后清零。
	for i := 1; i <= AutoWakeLimit; i++ {
		ltr := PeerLetter{ID: fmt.Sprintf("auto-%d", i), FromSessionID: "peer1", ToSessionID: "s1", Text: fmt.Sprintf("ping %d", i)}
		ledger.Record(ltr, LetterQueued)
		hub.EnqueueLetter(ltr)
		clk.Advance(BackgroundCoalesceWindow)
		if _, consumed := hub.ConsumeBoundary("s1", true, nil, false); !consumed {
			t.Fatalf("第 %d 轮自动唤醒应成功", i)
		}
	}
	if hub.AutoWakeCount("s1") != AutoWakeLimit {
		t.Fatalf("连续自动唤醒计数应为 %d，got=%d", AutoWakeLimit, hub.AutoWakeCount("s1"))
	}

	// 第 11、12 轮强行进 held，且 OnAutoWakeLimitHit 只触发 1 次。
	for i := 11; i <= 12; i++ {
		ltr := PeerLetter{ID: fmt.Sprintf("auto-%d", i), FromSessionID: "peer1", ToSessionID: "s1", Text: fmt.Sprintf("ping %d", i)}
		ledger.Record(ltr, LetterQueued)
		hub.EnqueueLetter(ltr)
		clk.Advance(BackgroundCoalesceWindow)
	}
	if hub.HeldCount("s1") != 2 || hub.ReadyCount("s1") != 0 {
		t.Fatalf("第 11/12 轮来信应全部进入 held：held=%d ready=%d", hub.HeldCount("s1"), hub.ReadyCount("s1"))
	}
	mu.Lock()
	hits := limitHits
	mu.Unlock()
	if hits != 1 {
		t.Fatalf("触达自动唤醒上限后应仅发 1 次通知，got=%d", hits)
	}
	if rec, _ := ledger.Get("auto-11"); rec.Fate != LetterHeld {
		t.Fatalf("被限流暂存的来信状态应为 LetterHeld，got=%s", rec.Fate)
	}

	// ReadyOther 无视自动唤醒上限，照常唤醒并消费。
	hub.EnqueueReport(ReportItem{ID: "r-own", SessionID: "s1", ChildID: "sub2", Summary: "自有子任务完成"})
	clk.Advance(BackgroundCoalesceWindow)
	ownBatch, ok := hub.ConsumeBoundary("s1", true, nil, false)
	if !ok || !ownBatch.HasOther || ownBatch.HasLetter {
		t.Fatalf("ReadyOther 应绕过自动唤醒上限正常消费：ok=%v batch=%+v", ok, ownBatch)
	}

	// 人类发消息清零计数后恢复自动唤醒。
	hub.RecordHumanTurn("s1")
	if hub.AutoWakeCount("s1") != 0 {
		t.Fatalf("RecordHumanTurn 后计数应清零，got=%d", hub.AutoWakeCount("s1"))
	}
	hub.DrainHeld("s1")
	hub.EnqueueLetter(PeerLetter{ID: "after-human", FromSessionID: "peer1", ToSessionID: "s1", Text: "resume"})
	clk.Advance(BackgroundCoalesceWindow)
	if _, ok := hub.ConsumeBoundary("s1", true, nil, false); !ok {
		t.Fatal("人类清零后自动唤醒应恢复")
	}

	// 3. CancelStopped 丢弃 ReadyOther 但保留 ReadyLetter/ReadySpawned 至 held；CancelClosed 全清并结清为 LetterClosed。
	lStop := PeerLetter{ID: "L-stop", FromSessionID: "peer1", ToSessionID: "s2", Text: "keep me"}
	ledger.Record(lStop, LetterQueued)
	hub.EnqueueReport(ReportItem{ID: "r-drop", SessionID: "s2", ChildID: "c-drop", Summary: "drop me"})
	hub.EnqueueLetter(lStop)
	hub.EnqueueSpawnedReport(SpawnedReportItem{ID: "sp-keep", OriginID: "s2", SpawnedID: "c-sp", Title: "保留", Body: "不丢", Wake: true})

	hub.SetStopped("s2", true)
	if hub.HeldCount("s2") != 2 || hub.ReadyCount("s2") != 0 {
		t.Fatalf("CancelStopped 应丢弃 ReadyOther 并保留来信与派生汇报至 held：held=%d ready=%d", hub.HeldCount("s2"), hub.ReadyCount("s2"))
	}
	if rec, _ := ledger.Get("L-stop"); rec.Fate != LetterHeld {
		t.Fatalf("停止保信后账本应更新为 LetterHeld，got=%s", rec.Fate)
	}

	hub.CancelSession("s2", CancelClosed)
	if hub.HeldCount("s2") != 0 {
		t.Fatalf("CancelClosed 应清空 held，got=%d", hub.HeldCount("s2"))
	}
	if rec, _ := ledger.Get("L-stop"); rec.Fate != LetterClosed {
		t.Fatalf("CancelClosed 应将未读信结清为 LetterClosed，got=%s", rec.Fate)
	}
	mu.Lock()
	gotClosed := append([]string(nil), closedIDs...)
	mu.Unlock()
	if len(gotClosed) != 1 || gotClosed[0] != "L-stop" {
		t.Fatalf("OnLetterClosed 应收到 L-stop，got=%v", gotClosed)
	}
}

func TestCollabHubConsumeBoundaryRevalidationAndAbortRestore(t *testing.T) {
	clk := newFakeClock(time.Date(2026, 12, 5, 13, 0, 0, 0, time.UTC))
	ledger := NewLetterLedger()
	hub := NewCollabHub(CollabHubOptions{
		Window:    BackgroundCoalesceWindow,
		Clock:     clk.Now,
		AfterFunc: clk.AfterFunc,
		Ledger:    ledger,
	})
	defer hub.Close()

	// 场景 A：validate 钩子剔除 1 项 + 钩子执行期间并发 InvalidateItem 作废另 1 项 -> 二次校验仅放行有效项。
	lKeep := PeerLetter{ID: "L-keep", FromSessionID: "p", ToSessionID: "s1", Text: "valid"}
	lVoid := PeerLetter{ID: "L-void", FromSessionID: "p", ToSessionID: "s1", Text: "invalidated mid-hook"}
	ledger.Record(lKeep, LetterQueued)
	ledger.Record(lVoid, LetterQueued)
	hub.EnqueueReport(ReportItem{ID: "r-pruned", SessionID: "s1", ChildID: "c1", Summary: "hook drops me"})
	hub.EnqueueLetter(lKeep)
	hub.EnqueueLetter(lVoid)
	clk.Advance(BackgroundCoalesceWindow)

	batch, ok := hub.ConsumeBoundary("s1", false, func(b Batch) Batch {
		// 模拟钩子剔除 r-pruned，同时外部并发作废 L-void。
		hub.InvalidateItem("s1", "L-void")
		var kept []ReadyItem
		for _, it := range b.Items {
			if it.Kind != ReadyOther {
				kept = append(kept, it)
			}
		}
		b.Items = kept
		return b
	}, true)
	if !ok || len(batch.Items) != 1 || batch.Items[0].Letter.ID != "L-keep" {
		t.Fatalf("二次校验应仅保留 L-keep：ok=%v batch=%+v", ok, batch)
	}
	if strings.Contains(batch.Text, DeliveredHeader) || !strings.Contains(batch.Text, PeerLetterLead) {
		t.Fatalf("剔除 ReadyOther 后应重建抬头，仅保留 PeerLetterLead：%q", batch.Text)
	}

	// 场景 B：本轮后续中止时调用 RestoreHeld 放回 held，零丢信。
	hub.RestoreHeld("s1", batch)
	if hub.HeldCount("s1") != 1 {
		t.Fatalf("RestoreHeld 后 held 计数应为 1，got=%d", hub.HeldCount("s1"))
	}
	if rec, _ := ledger.Get("L-keep"); rec.Fate != LetterHeld {
		t.Fatalf("RestoreHeld 后账本应回退为 LetterHeld，got=%s", rec.Fate)
	}
	drained := hub.DrainHeld("s1")
	if len(drained.Items) != 1 || drained.Items[0].Letter.ID != "L-keep" {
		t.Fatalf("DrainHeld 应完整取回 L-keep：%+v", drained)
	}

	// 场景 C：validate 钩子执行期间会话被停止，onAbortRestore=true 自动保信回 held。
	lMidStop := PeerLetter{ID: "L-midstop", FromSessionID: "p", ToSessionID: "s3", Text: "do not lose"}
	ledger.Record(lMidStop, LetterQueued)
	hub.EnqueueReport(ReportItem{ID: "r-midstop", SessionID: "s3", ChildID: "c3", Summary: "drop on stop"})
	hub.EnqueueLetter(lMidStop)
	clk.Advance(BackgroundCoalesceWindow)

	if _, ok := hub.ConsumeBoundary("s3", true, func(b Batch) Batch {
		hub.SetStopped("s3", true)
		return b
	}, true); ok {
		t.Fatal("钩子期间会话停止时 ConsumeBoundary 应返回 false")
	}
	if hub.HeldCount("s3") != 1 {
		t.Fatalf("钩子期间停止且 onAbortRestore=true 应将 L-midstop 保回 held 并丢弃 ReadyOther，got held=%d", hub.HeldCount("s3"))
	}
}

func TestCollabRuntimeConcurrentSafety(t *testing.T) {
	clk := newFakeClock(time.Date(2026, 12, 5, 14, 0, 0, 0, time.UTC))
	ledger := NewLetterLedger()
	causes := NewCauseTracker()
	tasks := NewChildTaskTracker()
	reports := NewSpawnedReportTracker()
	hub := NewCollabHub(CollabHubOptions{
		Window:    BackgroundCoalesceWindow,
		Clock:     clk.Now,
		AfterFunc: clk.AfterFunc,
		Ledger:    ledger,
	})
	defer hub.Close()

	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			sid := fmt.Sprintf("sess-%d", id%3)
			for i := 0; i < 20; i++ {
				causes.SetCause(sid, TurnCause{By: CauseHuman})
				causes.MarkWaitingOwnWork(sid)
				causes.ConsumeForWake(sid, TurnCause{By: CauseReport})

				tid := fmt.Sprintf("task-%d-%d", id, i)
				tasks.Enqueue(ChildTask{ID: tid, ParentID: sid, ChildID: "c", Title: "work"})
				tasks.MarkRunning(tid)
				tasks.Complete(tid)

				lid := fmt.Sprintf("ltr-%d-%d", id, i)
				ltr := PeerLetter{ID: lid, FromSessionID: "other", ToSessionID: sid, Text: "hello"}
				ledger.Record(ltr, LetterQueued)
				hub.EnqueueLetter(ltr)
				reports.RegisterSibling(sid, tid, tid)
				reports.MarkSiblingFinished(tid)
				clk.Advance(BackgroundCoalesceWindow)
				if b, ok := hub.ConsumeBoundary(sid, false, nil, true); ok {
					hub.RestoreHeld(sid, b)
				}
				hub.DrainHeld(sid)
			}
		}(g)
	}
	wg.Wait()
}
