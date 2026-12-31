// report_settlement_test.go 验证有账本保底的任务结果：停止后保留、去重、崩溃后补送不重复、续跑不串，以及自动开轮上限。
package delivery

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"plume/internal/core/session"
)

func finishedTask(id, parentID string, finishedAt int64) TaskRecord {
	return TaskRecord{
		ID: id, ParentSessionID: parentID, ChildSessionID: "child-" + id, ToolCallID: "call-" + id,
		Agent: "explore", Description: "看 " + id, State: TaskDone, ResultText: "ok",
		PendingReportID: NewTaskReportID(id), CreatedAt: finishedAt, UpdatedAt: finishedAt, FinishedAt: finishedAt,
	}
}

func reportOf(rec TaskRecord) ReportItem {
	return ReportItem{
		ID: rec.PendingReportID, TaskID: rec.ID, ToolCallID: rec.ToolCallID, SessionID: rec.ParentSessionID, ChildID: rec.ChildSessionID,
		Title: rec.Description, Summary: `<subagent_result id="` + rec.ID + `">` + rec.ResultText + `</subagent_result>`,
		Kind: "subagent", Agent: rec.Agent, Status: string(rec.State),
	}
}

func newReportCoordinator(t *testing.T, tasks *TaskLedger, cb CollabHubCallbacks) (*Coordinator, *fakeClock) {
	t.Helper()
	clk := newFakeClock(time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC))
	coord := NewCoordinator(CoordinatorOptions{Tasks: tasks, Hub: CollabHubOptions{Clock: clk.Now, AfterFunc: clk.AfterFunc}})
	coord.SetHubCallbacks(cb)
	t.Cleanup(coord.Close)
	return coord, clk
}

func claimText(t *testing.T, hub *CollabHub, sid string, mode ClaimMode) (Batch, string) {
	t.Helper()
	batch, _ := hub.Claim(sid, mode, InboundPolicyModeParity, "auto")
	return batch, batch.Text
}

func TestTaskReportSurvivesStopAndWaitsForPerson(t *testing.T) {
	wakes := 0
	coord, clk := newReportCoordinator(t, NewTaskLedger(), CollabHubCallbacks{OnWake: func(string, ReadyKind) { wakes++ }})
	hub := coord.Hub()
	ready, merging, late := finishedTask("ready", "p", 1), finishedTask("merging", "p", 2), finishedTask("late", "p", 3)
	for _, rec := range []TaskRecord{ready, merging, late} {
		upsertTask(t, coord.Tasks(), rec)
	}
	hub.EnqueueReport(reportOf(ready))
	clk.Advance(BackgroundCoalesceWindow)
	hub.EnqueueReport(reportOf(merging))
	coord.OnSessionStopped("p")
	hub.EnqueueReport(reportOf(late))
	clk.Advance(BackgroundCoalesceWindow)
	if wakes != 1 || hub.ReadyCount("p") != 0 {
		t.Fatalf("停止后不应再唤醒：wakes=%d ready=%d", wakes, hub.ReadyCount("p"))
	}
	if _, text := claimText(t, hub, "p", ClaimWake); text != "" {
		t.Fatalf("停止后不应领到结果：%q", text)
	}

	coord.BeginTurn("p", "t1", TurnCause{By: CauseHuman})
	batch, text := claimText(t, hub, "p", ClaimTurnStart)
	last := -1
	for _, rec := range []TaskRecord{ready, merging, late} {
		pos := strings.Index(text, `id="`+rec.ID+`"`)
		if pos <= last {
			t.Fatalf("用户再开口时三条结果应按顺序都在：%q", text)
		}
		last = pos
	}
	hub.Ack(batch)
	if left := coord.Tasks().PendingReports("p"); len(left) != 0 {
		t.Fatalf("写进会话后应全部结清：%+v", left)
	}
}

func TestTaskReportIsQueuedOnce(t *testing.T) {
	coord, clk := newReportCoordinator(t, NewTaskLedger(), CollabHubCallbacks{})
	hub := coord.Hub()
	item := reportOf(finishedTask("one", "p", 1))
	count := func(text string) int { return strings.Count(text, `id="one"`) }

	hub.EnqueueReport(item)
	hub.EnqueueReport(item)
	hub.RehydrateReports([]ReportItem{item})
	clk.Advance(BackgroundCoalesceWindow)
	batch, text := claimText(t, hub, "p", ClaimStep)
	if count(text) != 1 {
		t.Fatalf("排队中的同一结果只应有一份：%q", text)
	}
	// 已领取、还没写进会话时补装也不能再多出一份。
	hub.RehydrateReports([]ReportItem{item})
	hub.EnqueueReport(item)
	if _, again := claimText(t, hub, "p", ClaimTurnStart); again != "" {
		t.Fatalf("在途结果不应被重复领取：%q", again)
	}
	hub.Restore(batch, true, "turn_aborted")
	hub.RehydrateReports([]ReportItem{item})
	if _, back := claimText(t, hub, "p", ClaimTurnStart); count(back) != 1 {
		t.Fatalf("归还后应仍只有一份：%q", back)
	}
}

func TestTaskReportFollowsRemovedToolCallAndChild(t *testing.T) {
	coord, _ := newReportCoordinator(t, NewTaskLedger(), CollabHubCallbacks{})
	hub := coord.Hub()
	hub.RehydrateReports([]ReportItem{
		reportOf(finishedTask("undone", "p", 1)), reportOf(finishedTask("deleted", "p", 2)), reportOf(finishedTask("kept", "p", 3)),
	})
	hub.InvalidateItem("p", "call-undone")
	hub.InvalidateChild("p", "child-deleted")
	if _, text := claimText(t, hub, "p", ClaimTurnStart); strings.Count(text, "<subagent_result") != 1 || !strings.Contains(text, `id="kept"`) {
		t.Fatalf("撤回派发或删除子会话后只应留下其余结果：%q", text)
	}
}

func TestWakeCarriesHeldTaskReports(t *testing.T) {
	coord, clk := newReportCoordinator(t, NewTaskLedger(), CollabHubCallbacks{})
	hub := coord.Hub()
	hub.RehydrateReports([]ReportItem{reportOf(finishedTask("before", "p", 1))})
	hub.EnqueueReport(reportOf(finishedTask("after", "p", 2)))
	clk.Advance(BackgroundCoalesceWindow)
	_, text := claimText(t, hub, "p", ClaimWake)
	if a, b := strings.Index(text, `id="before"`), strings.Index(text, `id="after"`); a < 0 || b < a {
		t.Fatalf("新结果唤醒时应把先前扣下的一起带上：%q", text)
	}
}

func TestIdleWakeLimitCoversTaskReports(t *testing.T) {
	hits := 0
	coord, clk := newReportCoordinator(t, NewTaskLedger(), CollabHubCallbacks{OnAutoWakeLimitHit: func(string) { hits++ }})
	hub := coord.Hub()
	deliver := func(i int) string {
		hub.EnqueueReport(reportOf(finishedTask("t"+string(rune('a'+i)), "p", int64(i+1))))
		clk.Advance(BackgroundCoalesceWindow)
		batch, text := claimText(t, hub, "p", ClaimWake)
		hub.Ack(batch)
		return text
	}
	for i := range AutoWakeLimit {
		if deliver(i) == "" {
			t.Fatalf("第 %d 次自动开轮不应被拦", i+1)
		}
	}
	if deliver(AutoWakeLimit) != "" || deliver(AutoWakeLimit+1) != "" || hits != 1 {
		t.Fatalf("没有用户参与时连续自动开轮应停在 %d 次并只提醒一次，hits=%d", AutoWakeLimit, hits)
	}
	coord.BeginTurn("p", "human", TurnCause{By: CauseHuman})
	if _, text := claimText(t, hub, "p", ClaimTurnStart); strings.Count(text, "<subagent_result") != 2 {
		t.Fatalf("用户开口后应收到被拦下的两条结果：%q", text)
	}
	if deliver(AutoWakeLimit+2) == "" {
		t.Fatal("用户开口后应恢复自动开轮")
	}
}

func TestPendingReportIsRedeliveredOnceAfterCrash(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	store, err := session.Open(ctx, filepath.Join(dir, "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	parent, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	open := func() *TaskLedger {
		ledger, oErr := OpenTaskLedger(filepath.Join(dir, "tasks.db"))
		if oErr != nil {
			t.Fatal(oErr)
		}
		return ledger
	}
	ledger := open()
	rec := finishedTask("crash", parent.ID, 7)
	upsertTask(t, ledger, rec)
	if err := ledger.Close(); err != nil {
		t.Fatal(err)
	}

	// 写进会话之后、结清之前退出：重启后账本仍是待送，补送时应认出已写过，不再写第二条。
	batch := Batch{SessionID: parent.ID, Items: []ReadyItem{{Kind: ReadyOther, Report: ptrReport(reportOf(rec))}}}
	if _, _, err := InjectBatch(ctx, store, nil, batch, false); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		coord, _ := newReportCoordinator(t, open(), CollabHubCallbacks{})
		for _, pending := range coord.Tasks().PendingReports("") {
			coord.Hub().RehydrateReports([]ReportItem{reportOf(pending)})
		}
		if again, ok := coord.Hub().Claim(parent.ID, ClaimTurnStart, InboundPolicyModeParity, "auto"); ok {
			if _, _, err := InjectBatch(ctx, store, coord.Hub(), again, false); err != nil {
				t.Fatal(err)
			}
		}
		if left := coord.Tasks().PendingReports(""); len(left) != 0 {
			t.Fatalf("补送后应结清：%+v", left)
		}
		coord.Close()
	}
	recs, err := store.Records(ctx, parent.ID)
	if err != nil || len(recs) != 1 {
		t.Fatalf("同一结果只应写进会话一次：%d 条 err=%v", len(recs), err)
	}
}

func ptrReport(item ReportItem) *ReportItem { return &item }

func TestSettlingEarlierRunKeepsNewerResultPending(t *testing.T) {
	ledger := NewTaskLedger()
	first := finishedTask("again", "p", 10)
	upsertTask(t, ledger, first)
	if _, ok := ledger.BeginResume(first.ID, "再看一遍"); !ok {
		t.Fatal("续跑应成功")
	}
	if left := ledger.PendingReports("p"); len(left) != 0 {
		t.Fatalf("续跑中不应有待送结果：%+v", left)
	}
	second := finishedTask("again", "p", 10)
	upsertTask(t, ledger, second)
	if ledger.SettleReport(first.ID, first.PendingReportID) || len(ledger.PendingReports("p")) != 1 {
		t.Fatal("结清前一次结果不应影响新一次")
	}
	if !ledger.SettleReport(second.ID, second.PendingReportID) || len(ledger.PendingReports("p")) != 0 {
		t.Fatal("新一次结果送达后应结清")
	}
}

func TestMixedBatchListsBothReportSources(t *testing.T) {
	task := reportOf(finishedTask("mine", "p", 1))
	task.StopReason = "max_turns"
	batch := Batch{SessionID: "p", Items: []ReadyItem{
		{Kind: ReadyOther, Report: &task},
		{Kind: ReadySpawned, Spawned: &SpawnedReportItem{ID: "rep", OriginID: "p", SpawnedID: "s2", Title: "另开的会话", Body: "结论", Status: "done"}},
	}}
	rec := batch.Record(false, time.UnixMilli(1))
	if rec.Origin != "subagent" || rec.Delivery == nil || rec.Delivery.Kind != "subagent" || rec.Delivery.SourceSession != "child-mine" {
		t.Fatalf("投递元数据不符：%+v", rec)
	}
	var det struct {
		Reports []map[string]any `json:"reports"`
		Spawned []map[string]any `json:"spawned"`
	}
	if err := json.Unmarshal(rec.Delivery.Details, &det); err != nil || len(det.Reports) != 1 || len(det.Spawned) != 1 {
		t.Fatalf("两种来源都应留在投递记录里：%s err=%v", rec.Delivery.Details, err)
	}
	if got := det.Reports[0]; got["taskId"] != "mine" || got["reportId"] != task.ID || got["stopReason"] != "max_turns" || got["description"] != "看 mine" {
		t.Fatalf("任务条目不符：%+v", got)
	}
	if strings.Contains(rec.Message.Text(), "- 看 mine") || !strings.Contains(rec.Message.Text(), "\n<subagent_result") {
		t.Fatalf("任务结果块应独占一行、不重复标题：%q", rec.Message.Text())
	}
}
