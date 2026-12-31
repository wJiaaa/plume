// task_ledger_test.go 验证 TaskLedger 版本隔离、不可变快照缓存、sqlitedb 持久化与启动收敛、
// ResolveTask 优先级、锁外回调与生命周期级联清理、外部引擎原生子任务直写及三层纯值轮次归属逻辑。
package delivery

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"plume/internal/infra/storage/sqlitedb"
)

func TestTaskLedgerVersionIsolationAndSnapshotCache(t *testing.T) {
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	ledger := NewTaskLedger()
	ledger.SetClock(func() time.Time { return now })

	if err := ledger.Upsert(TaskRecord{
		ID: "t-a1", ParentSessionID: "parent-a", ChildSessionID: "child-a1",
		Origin: TaskOriginLocal, Agent: "explore", State: TaskRunning,
	}); err != nil {
		t.Fatalf("Upsert t-a1 failed: %v", err)
	}
	if err := ledger.Upsert(TaskRecord{
		ID: "t-b1", ParentSessionID: "parent-b", ChildSessionID: "child-b1",
		Origin: TaskOriginSidechat, Agent: "review", State: TaskQueued,
	}); err != nil {
		t.Fatalf("Upsert t-b1 failed: %v", err)
	}

	verGlobalBefore := ledger.Version()
	verABefore := ledger.ParentVersion("parent-a")
	verBBefore := ledger.ParentVersion("parent-b")
	snapB1 := ledger.ListForParent("parent-b")
	if len(snapB1) != 1 || cap(snapB1) != len(snapB1) {
		t.Fatalf("unexpected parent-b snapshot: len=%d cap=%d", len(snapB1), cap(snapB1))
	}

	// 修改 parent-a 不应使 parent-b 的版本号或不可变快照缓存失效。
	now = now.Add(time.Second)
	if err := ledger.UpsertMemory(TaskRecord{
		ID: "t-a1", ParentSessionID: "parent-a", ChildSessionID: "child-a1",
		Origin: TaskOriginLocal, Agent: "explore", State: TaskRunning, CurrentActivity: "reading files",
	}); err != nil {
		t.Fatalf("UpsertMemory t-a1 failed: %v", err)
	}

	if ledger.Version() != verGlobalBefore+1 {
		t.Fatalf("global version did not increment: got=%d want=%d", ledger.Version(), verGlobalBefore+1)
	}
	if ledger.ParentVersion("parent-a") != verABefore+1 {
		t.Fatalf("parent-a version did not increment: got=%d want=%d", ledger.ParentVersion("parent-a"), verABefore+1)
	}
	if ledger.ParentVersion("parent-b") != verBBefore {
		t.Fatalf("unrelated parent-b version changed: got=%d want=%d", ledger.ParentVersion("parent-b"), verBBefore)
	}

	snapB2 := ledger.ListForParent("parent-b")
	if len(snapB2) != 1 || &snapB1[0] != &snapB2[0] {
		t.Fatal("unrelated parent-b snapshot cache should be reused without rebuild")
	}

	all1 := ledger.ListAll()
	all2 := ledger.ListAll()
	if len(all1) != 2 || &all1[0] != &all2[0] {
		t.Fatal("ListAll should reuse cached snapshot when ledger is unchanged")
	}
}

func TestTaskLedgerPersistenceAndUpsertMemory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tasks", "tasks.db")
	ledger, err := OpenTaskLedger(path)
	if err != nil {
		t.Fatalf("OpenTaskLedger failed: %v", err)
	}
	t.Cleanup(func() { _ = ledger.Close() })
	base := time.Date(2026, 12, 13, 13, 0, 0, 0, time.UTC)
	ledger.SetClock(func() time.Time { return base })

	reported := true
	orig := TaskRecord{
		ID:              "sa-persist-1",
		ParentSessionID: "sess-1",
		ChildSessionID:  "child-1",
		ToolCallID:      "tc-1",
		Owner:           "plume.subagents",
		Origin:          TaskOriginLocal,
		Agent:           "plan",
		Description:     "Design storage",
		Prompt:          "Draft schema",
		CWD:             "/workspace/demo",
		Model:           "gpt-5.4",
		Thinking:        "high",
		PinModel:        true,
		State:           TaskDone,
		StopReason:      TaskStopDone,
		Yielded:         json.RawMessage(`{"ok":true}`),
		YieldWarnings:   []string{"warn-1"},
		Resumable:       true,
		Reported:        &reported,
		ResumedCount:    2,
		Provider:        "codex",
		NativeID:        "thr-1",
		NativeTurnID:    "turn-1",
		CurrentActivity: "step 1",
		ToolCallCount:   4,
		ActivityLog:     []string{"step 1"},
		StartedAt:       base.UnixMilli(),
	}
	if err := ledger.Upsert(orig); err != nil {
		t.Fatalf("Upsert failed: %v", err)
	}

	// UpsertMemory 仅更新内存，不触发磁盘写入。
	memUpdate := orig.Clone()
	memUpdate.CurrentActivity = "step 2 in memory"
	memUpdate.ActivityLog = append(memUpdate.ActivityLog, "step 2 in memory")
	if err := ledger.UpsertMemory(memUpdate); err != nil {
		t.Fatalf("UpsertMemory failed: %v", err)
	}
	inMem, ok := ledger.Get(orig.ID)
	if !ok || inMem.CurrentActivity != "step 2 in memory" {
		t.Fatalf("UpsertMemory should update memory state, got=%+v ok=%v", inMem, ok)
	}

	reopenedBeforeFlush, err := OpenTaskLedger(path)
	if err != nil {
		t.Fatalf("reopen before flush failed: %v", err)
	}
	diskRec, ok := reopenedBeforeFlush.Get(orig.ID)
	_ = reopenedBeforeFlush.Close()
	if !ok || diskRec.CurrentActivity != "step 1" || len(diskRec.ActivityLog) != 1 {
		t.Fatalf("UpsertMemory must not flush to disk, got=%+v ok=%v", diskRec, ok)
	}

	// 正式 Upsert 落盘后重开，所有字段均无损恢复。
	memUpdate.ResultText = "all good"
	if err := ledger.Upsert(memUpdate); err != nil {
		t.Fatalf("final Upsert failed: %v", err)
	}
	if err := ledger.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}

	reopened, err := OpenTaskLedger(path)
	if err != nil {
		t.Fatalf("reopen failed: %v", err)
	}
	t.Cleanup(func() { _ = reopened.Close() })
	loaded, ok := reopened.Get(orig.ID)
	var yieldedObj map[string]bool
	if err := json.Unmarshal(loaded.Yielded, &yieldedObj); err != nil {
		t.Fatalf("unmarshal yielded failed: %v", err)
	}
	if !ok || loaded.State != TaskDone || loaded.ResultText != "all good" || !loaded.PinModel ||
		loaded.ResumedCount != 2 || len(loaded.ActivityLog) != 2 || !yieldedObj["ok"] {
		t.Fatalf("loaded record mismatch: ok=%v rec=%+v", ok, loaded)
	}

	// 损坏的 SQLite 文件应返回明确错误。
	badPath := filepath.Join(t.TempDir(), "broken.db")
	if err := os.WriteFile(badPath, []byte("not a sqlite database"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenTaskLedger(badPath); err == nil {
		t.Fatal("OpenTaskLedger should fail on malformed sqlite file")
	}
}

func TestTaskLedgerStartupReconcileDeltaFlushAndPruneOrphans(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tasks.db")
	ledger, err := OpenTaskLedger(path)
	if err != nil {
		t.Fatalf("OpenTaskLedger failed: %v", err)
	}

	// 1. 写入一条本地运行中任务 + 一条已删父会话孤儿任务 + 一条外部原生仅经历 delta 的活跃任务。
	if err := ledger.Upsert(TaskRecord{
		ID: "local-active", ParentSessionID: "parent-alive", ChildSessionID: "child-1",
		Origin: TaskOriginLocal, Agent: "explore", State: TaskRunning, Resumable: true,
		CurrentActivity: "reading code",
	}); err != nil {
		t.Fatalf("Upsert local-active failed: %v", err)
	}
	if err := ledger.Upsert(TaskRecord{
		ID: "orphan-done", ParentSessionID: "parent-gone", ChildSessionID: "child-gone",
		Origin: TaskOriginLocal, Agent: "review", State: TaskDone, StopReason: TaskStopDone,
	}); err != nil {
		t.Fatalf("Upsert orphan-done failed: %v", err)
	}
	nativeRec, ok := ledger.ApplyEngineEvent(EngineTaskEvent{
		ParentSessionID: "parent-alive",
		TurnID:          "turn-native",
		Kind:            "tool_start",
		ToolCallID:      "call-native-delta",
		Provider:        "codex",
		ToolInput:       json.RawMessage(`{"agent":"coder","description":"Fix bug","prompt":"Fix the race"}`),
	})
	if !ok {
		t.Fatal("expected native tool_start to register task")
	}
	_, ok = ledger.ApplyEngineEvent(EngineTaskEvent{
		ParentSessionID: "parent-alive",
		TurnID:          "turn-native",
		Kind:            "tool_output_delta",
		ToolCallID:      "call-native-delta",
		Provider:        "codex",
		ToolOutput:      "Scanning files\nRunning go test\n",
	})
	if !ok {
		t.Fatal("expected native tool_output_delta to append activity")
	}
	// Close 必须排空标脏的增量活动日志后再关库。
	if err := ledger.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}

	// 2. 模拟进程重启：活跃任务须统一收敛为 stopped/interrupted，且保留本地 Resumable 与外部原生 ActivityLog。
	reopened, err := OpenTaskLedger(path)
	if err != nil {
		t.Fatalf("reopen failed: %v", err)
	}
	t.Cleanup(func() { _ = reopened.Close() })

	gotLocal, ok := reopened.Get("local-active")
	if !ok || gotLocal.State != TaskStopped || gotLocal.StopReason != TaskStopInterrupted ||
		!gotLocal.Resumable || gotLocal.CurrentActivity != "" || gotLocal.IsReported() {
		t.Fatalf("local active task reconcile mismatch: ok=%v rec=%+v", ok, gotLocal)
	}
	gotNative, ok := reopened.Get(nativeRec.ID)
	if !ok || gotNative.State != TaskStopped || gotNative.StopReason != TaskStopInterrupted ||
		gotNative.Resumable || gotNative.CurrentActivity != "" || len(gotNative.ActivityLog) != 2 ||
		gotNative.ActivityLog[1] != "Running go test" {
		t.Fatalf("native active task reconcile/activity mismatch: ok=%v rec=%+v", ok, gotNative)
	}

	// 3. PruneOrphans 清除已删父/子会话孤儿任务并同步落库（存活集合包含父与子会话，provider_native 空子会话保留）。
	if pruned := reopened.PruneOrphans(map[string]bool{"parent-alive": true, "child-1": true}); pruned != 1 {
		t.Fatalf("expected 1 orphan pruned, got %d", pruned)
	}
	if _, exists := reopened.Get("orphan-done"); exists {
		t.Fatal("orphan-done should be removed from memory")
	}
	if err := reopened.Close(); err != nil {
		t.Fatalf("second Close failed: %v", err)
	}

	third, err := OpenTaskLedger(path)
	if err != nil {
		t.Fatalf("third open failed: %v", err)
	}
	t.Cleanup(func() { _ = third.Close() })
	if _, exists := third.Get("orphan-done"); exists {
		t.Fatal("orphan-done should remain deleted on disk after restart")
	}
	if got := third.ListForParent("parent-alive"); len(got) != 2 {
		t.Fatalf("expected 2 live parent tasks to survive prune, got %d", len(got))
	}
}

func TestTaskLedgerResolveTaskPriorityAndLookups(t *testing.T) {
	ledger := NewTaskLedger()
	_ = ledger.Upsert(TaskRecord{
		ID: "shared-key", ParentSessionID: "p1", ChildSessionID: "child-1",
		ToolCallID: "tc-1", Agent: "explore", State: TaskDone,
	})
	_ = ledger.Upsert(TaskRecord{
		ID: "task-child-hit", ParentSessionID: "p1", ChildSessionID: "match-2",
		ToolCallID: "shared-key", Agent: "review", State: TaskRunning,
	})
	_ = ledger.Upsert(TaskRecord{
		ID: "task-tc-hit", ParentSessionID: "p1", ChildSessionID: "",
		ToolCallID: "match-2", Agent: "match-3", State: TaskRunning, Origin: TaskOriginProviderNative,
	})
	_ = ledger.Upsert(TaskRecord{
		ID: "task-agent-done", ParentSessionID: "p1", Agent: "verify", State: TaskDone,
	})
	_ = ledger.Upsert(TaskRecord{
		ID: "task-agent-active", ParentSessionID: "p1", Agent: "verify", State: TaskRunning,
	})
	_ = ledger.Upsert(TaskRecord{
		ID: "task-agent-done-newer", ParentSessionID: "p1", Agent: "verify", State: TaskDone,
	})
	_ = ledger.Upsert(TaskRecord{
		ID: "task-other-parent", ParentSessionID: "p2", ChildSessionID: "child-other", Agent: "verify", State: TaskRunning,
	})

	// 空 ChildSessionID 绝不命中原生任务。
	if _, ok := ledger.FindBySession(""); ok {
		t.Fatal("FindBySession(\"\") must return false even when provider_native tasks have empty ChildSessionID")
	}
	if rec, ok := ledger.FindBySession("child-1"); !ok || rec.ID != "shared-key" {
		t.Fatalf("FindBySession(child-1) mismatch: ok=%v rec=%+v", ok, rec)
	}
	if rec, ok := ledger.FindByToolCall("p1", "match-2"); !ok || rec.ID != "task-tc-hit" {
		t.Fatalf("FindByToolCall mismatch: ok=%v rec=%+v", ok, rec)
	}

	// TaskID > ToolCallID
	if rec, ok := ledger.ResolveTask("p1", "shared-key"); !ok || rec.ID != "shared-key" {
		t.Fatalf("TaskID priority failed: ok=%v rec=%+v", ok, rec)
	}
	// ChildSessionID > ToolCallID
	if rec, ok := ledger.ResolveTask("p1", "match-2"); !ok || rec.ID != "task-child-hit" {
		t.Fatalf("ChildSessionID priority failed: ok=%v rec=%+v", ok, rec)
	}
	// ToolCallID > Agent
	_ = ledger.Upsert(TaskRecord{
		ID: "task-tc-over-agent", ParentSessionID: "p1", ToolCallID: "match-3", Agent: "other", State: TaskDone,
	})
	if rec, ok := ledger.ResolveTask("p1", "match-3"); !ok || rec.ID != "task-tc-over-agent" {
		t.Fatalf("ToolCallID priority failed: ok=%v rec=%+v", ok, rec)
	}
	// Agent 支持 @ 前缀、忽略大小写，且活跃任务优先于较新终态任务。
	if rec, ok := ledger.ResolveTask("p1", "@VERIFY"); !ok || rec.ID != "task-agent-active" {
		t.Fatalf("Agent active-first lookup failed: ok=%v rec=%+v", ok, rec)
	}
	// 父会话隔离。
	if _, ok := ledger.ResolveTask("p1", "child-other"); ok {
		t.Fatal("ResolveTask must respect parentID isolation")
	}
}

func TestTaskLedgerCallbacksOutsideLockAndLifecycleCascade(t *testing.T) {
	now := time.Date(2026, 12, 13, 14, 0, 0, 0, time.UTC)
	ledger := NewTaskLedger()
	ledger.SetClock(func() time.Time { return now })

	var notifiedParents []string
	var unsub func()
	unsub = ledger.Subscribe(func(parentID string) {
		// 严格锁外回调验证：回调内直接重入读方法和退订不死锁。
		_ = ledger.ListForParent(parentID)
		_ = ledger.ParentVersion(parentID)
		notifiedParents = append(notifiedParents, parentID)
	})
	defer unsub()

	_ = ledger.Upsert(TaskRecord{ID: "t1", ParentSessionID: "p1", ChildSessionID: "c1", State: TaskRunning})
	_ = ledger.Upsert(TaskRecord{ID: "t2", ParentSessionID: "p1", ChildSessionID: "c2", State: TaskQueued})
	_ = ledger.Upsert(TaskRecord{ID: "t3", ParentSessionID: "p1", ChildSessionID: "c3", State: TaskDone, StopReason: TaskStopDone})
	_ = ledger.Upsert(TaskRecord{ID: "t4", ParentSessionID: "p2", ChildSessionID: "c4", State: TaskRunning})

	// OnSessionTruncated 仅取消 p1 下活跃任务，StopReason="parent_truncated"。
	truncated := ledger.OnSessionTruncated("p1")
	if len(truncated) != 2 {
		t.Fatalf("OnSessionTruncated expected 2 cancelled tasks, got truncated=%d", len(truncated))
	}
	for _, rec := range truncated {
		if rec.State != TaskStopped || rec.StopReason != "parent_truncated" || rec.IsReported() {
			t.Fatalf("unexpected truncated task state: %+v", rec)
		}
	}
	if rec, _ := ledger.Get("t3"); rec.State != TaskDone {
		t.Fatalf("completed task t3 must stay done, got=%+v", rec)
	}
	if rec, _ := ledger.Get("t4"); rec.State != TaskRunning {
		t.Fatalf("other parent task t4 must stay running, got=%+v", rec)
	}

	// MarkStopping 标记运行中任务为停止中，并经流式 UpsertMemory 保持不被覆盖，最终经 Cancel/BeginResume 复位。
	markedRec, marked := ledger.MarkStopping("t4", TaskStopParentStopped)
	if !marked || !markedRec.Stopping || markedRec.State != TaskRunning || markedRec.StopReason != TaskStopParentStopped {
		t.Fatalf("MarkStopping mismatch: marked=%v rec=%+v", marked, markedRec)
	}
	_ = ledger.UpsertMemory(TaskRecord{ID: "t4", ParentSessionID: "p2", ChildSessionID: "c4", State: TaskRunning, CurrentActivity: "late delta"})
	if afterDelta, ok := ledger.Get("t4"); !ok || !afterDelta.Stopping || afterDelta.StopReason != TaskStopParentStopped {
		t.Fatalf("late UpsertMemory must preserve Stopping state: ok=%v rec=%+v", ok, afterDelta)
	}
	stoppedRec, stoppedOK := ledger.Cancel("t4", TaskStopParentStopped)
	if !stoppedOK || stoppedRec.State != TaskStopped || stoppedRec.Stopping || stoppedRec.StopReason != TaskStopParentStopped || stoppedRec.IsReported() {
		t.Fatalf("Cancel after MarkStopping mismatch: ok=%v rec=%+v", stoppedOK, stoppedRec)
	}
	resumedRec, resumedOK := ledger.BeginResume("t4", "resume prompt")
	if !resumedOK || resumedRec.State != TaskRunning || resumedRec.Stopping || resumedRec.StopReason != "" {
		t.Fatalf("BeginResume must clear Stopping and StopReason: ok=%v rec=%+v", resumedOK, resumedRec)
	}

	// OnSessionDeleted 彻底删除父/子关联记录并返回被标停快照。
	_ = ledger.Upsert(TaskRecord{ID: "t5", ParentSessionID: "p3", ChildSessionID: "c-del", State: TaskRunning})
	_ = ledger.Upsert(TaskRecord{ID: "t6", ParentSessionID: "c-del", ChildSessionID: "gc-1", State: TaskQueued})
	removed := ledger.OnSessionDeleted("c-del")
	if len(removed) != 2 {
		t.Fatalf("OnSessionDeleted expected 2 removed tasks, got removed=%d", len(removed))
	}
	if _, ok := ledger.Get("t5"); ok {
		t.Fatal("child-linked task t5 should be deleted")
	}
	if _, ok := ledger.Get("t6"); ok {
		t.Fatal("parent-linked task t6 should be deleted")
	}

	// 退订后不再收到通知。
	beforeCount := len(notifiedParents)
	unsub()
	unsub() // 幂等验证
	_ = ledger.Upsert(TaskRecord{ID: "t7", ParentSessionID: "p9", State: TaskQueued})
	if len(notifiedParents) != beforeCount {
		t.Fatalf("unsubscribed listener should not be called: before=%d after=%d", beforeCount, len(notifiedParents))
	}
}

func TestTaskLedgerApplyEngineEventAndFinishTurn(t *testing.T) {
	path := filepath.Join(t.TempDir(), "native.db")
	ledger, err := OpenTaskLedger(path)
	if err != nil {
		t.Fatalf("OpenTaskLedger failed: %v", err)
	}
	t.Cleanup(func() { _ = ledger.Close() })
	now := time.Date(2026, 12, 13, 15, 0, 0, 0, time.UTC)
	ledger.SetClock(func() time.Time { return now })

	var events atomic.Int32
	ledger.Subscribe(func(string) { events.Add(1) })

	startInput, _ := json.Marshal(map[string]any{
		"provider":       "codex",
		"childSessionId": "thr-native-1",
		"agent":          "explorer",
		"description":    "Scan delivery ledger",
		"prompt":         "Inspect files",
		"model":          "gpt-5.4",
		"status":         "running",
		"activity":       "Reading task_ledger.go",
		"toolCalls":      1,
	})
	rec, ok := ledger.ApplyEngineEvent(EngineTaskEvent{
		ParentSessionID: "sess-p1",
		TurnID:          "turn-1",
		Kind:            "tool_start",
		ToolCallID:      "call-sub-1",
		ToolInput:       startInput,
	})
	if !ok || !rec.IsProviderNative() || rec.Origin != TaskOriginProviderNative || rec.ChildSessionID != "" || rec.Resumable {
		t.Fatalf("unexpected native task start: ok=%v rec=%+v", ok, rec)
	}
	if !strings.HasPrefix(rec.ID, "ns-") || rec.ID != EngineNativeTaskID("sess-p1", "call-sub-1", "thr-native-1") {
		t.Fatalf("unexpected deterministic native task ID: %q", rec.ID)
	}

	// 高频 delta：验证 120 行上限与去重，且内存直写不刷盘。
	var lines []string
	for i := 0; i < 150; i++ {
		lines = append(lines, fmt.Sprintf("step %03d", i))
	}
	rec, ok = ledger.ApplyEngineEvent(EngineTaskEvent{
		ParentSessionID: "sess-p1",
		TurnID:          "turn-1",
		Kind:            "tool_output_delta",
		ToolCallID:      "call-sub-1",
		ToolOutput:      strings.Join(lines, "\n") + "\nstep 149\n",
	})
	if !ok || len(rec.ActivityLog) != maxEngineActivityLines || rec.ActivityLog[0] != "step 030" ||
		rec.ActivityLog[len(rec.ActivityLog)-1] != "step 149" || rec.CurrentActivity != "step 149" {
		t.Fatalf("bounded activity log mismatch: len=%d first=%q last=%q cur=%q",
			len(rec.ActivityLog), rec.ActivityLog[0], rec.ActivityLog[len(rec.ActivityLog)-1], rec.CurrentActivity)
	}

	// 字节上限（32 KiB）校验。
	bigChunk := strings.Repeat(strings.Repeat("x", 1024)+"\n", 40)
	bigRec, ok := ledger.ApplyEngineEvent(EngineTaskEvent{
		ParentSessionID: "sess-p1",
		TurnID:          "turn-2",
		Kind:            "tool_output_delta",
		ToolCallID:      "call-sub-big",
		ToolInput:       json.RawMessage(`{"provider":"acp","label":"Big Worker"}`),
		ToolOutput:      bigChunk,
	})
	if !ok || bigRec.Agent != "big-worker" {
		t.Fatalf("unexpected big worker task: ok=%v rec=%+v", ok, bigRec)
	}
	totalBytes := 0
	for _, l := range bigRec.ActivityLog {
		totalBytes += len(l) + 1
	}
	if totalBytes > maxEngineActivityBytes {
		t.Fatalf("activity log exceeded 32KiB cap: %d", totalBytes)
	}

	// 另一条 turn-1 终态完成并落盘。
	doneInput, _ := json.Marshal(map[string]any{"provider": "codex", "toolCalls": 5, "status": "completed"})
	rec, ok = ledger.ApplyEngineEvent(EngineTaskEvent{
		ParentSessionID: "sess-p1",
		TurnID:          "turn-1",
		Kind:            "tool_done",
		ToolCallID:      "call-sub-1",
		ToolInput:       doneInput,
		ToolOutput:      "Done inspecting ledger.",
	})
	if !ok || rec.State != TaskDone || !rec.IsReported() || rec.ToolCallCount != 5 || rec.ResultText != "Done inspecting ledger." {
		t.Fatalf("unexpected done record: %+v", rec)
	}

	// FinishEngineTurn 不匹配 turnID 不误关，匹配 turn-2 且 aborted=true 应收敛为 stopped/aborted。
	if n := ledger.FinishEngineTurn("sess-p1", "other-turn", true); n != 0 {
		t.Fatalf("other turn should finish 0 tasks, got %d", n)
	}
	if n := ledger.FinishEngineTurn("sess-p1", "turn-2", true); n != 1 {
		t.Fatalf("turn-2 should abort 1 active native task, got %d", n)
	}
	abortedRec, _ := ledger.Get(bigRec.ID)
	if abortedRec.State != TaskStopped || abortedRec.StopReason != TaskStopAborted || abortedRec.IsReported() || abortedRec.CurrentActivity != "" {
		t.Fatalf("unexpected aborted turn record: %+v", abortedRec)
	}

	// 重新从磁盘打开应完整保留两条记录终态。
	if err := ledger.Close(); err != nil {
		t.Fatalf("close native ledger failed: %v", err)
	}
	reopened, err := OpenTaskLedger(path)
	if err != nil {
		t.Fatalf("reopen native ledger failed: %v", err)
	}
	t.Cleanup(func() { _ = reopened.Close() })
	if got := reopened.ListForParent("sess-p1"); len(got) != 2 {
		t.Fatalf("expected 2 persisted native tasks, got %d", len(got))
	}
	if events.Load() < 4 {
		t.Fatalf("expected subscriber notifications >= 4, got %d", events.Load())
	}
}

func TestGroupTasksByRoundThreeTierRules(t *testing.T) {
	if got := GroupTasksByRound(nil, nil); got != nil {
		t.Fatalf("empty tasks must return nil, got %+v", got)
	}
	rounds := []TaskRoundWindow{
		{RoundIdx: 0, ToolCallIDs: []string{"tc-r0"}, StartMs: 1000, EndMs: 2000},
		{RoundIdx: 1, StartMs: 2000, EndMs: 3000},
		{RoundIdx: 2, ToolCallIDs: []string{"tc-r2"}, StartMs: 3000, EndMs: 0},
	}
	tasks := []TaskRecord{
		{ID: "by-call-r0", ToolCallID: "tc-r0", CreatedAt: 3500, State: TaskDone},    // 第一层：ToolCallID 优先于时间窗
		{ID: "by-time-r1", CreatedAt: 2500, State: TaskDone},                         // 第二层：CreatedAt 落入第 1 轮
		{ID: "by-start-r0", StartedAt: 500, State: TaskDone},                         // 第二层：早于首轮归首轮
		{ID: "orphan-done", State: TaskDone},                                         // 第三层：历史孤立归首轮
		{ID: "orphan-active", State: TaskRunning},                                    // 第三层：活跃孤立归末轮
		{ID: "by-call-r2", ToolCallID: "tc-r2", CreatedAt: 3100, State: TaskRunning}, // 第一层：归末轮
	}

	// 无回合窗口时全归入 RoundIdx=-1。
	noRounds := GroupTasksByRound(tasks[:2], nil)
	if len(noRounds) != 1 || noRounds[0].RoundIdx != -1 || len(noRounds[0].TaskIDs) != 2 {
		t.Fatalf("unexpected no-round grouping: %+v", noRounds)
	}

	groups := GroupTasksByRound(tasks, rounds)
	if len(groups) != 3 {
		t.Fatalf("expected 3 round groups, got %+v", groups)
	}
	if groups[0].RoundIdx != 0 || groups[0].GroupKey != "r0" || strings.Join(groups[0].TaskIDs, ",") != "by-call-r0,by-start-r0,orphan-done" {
		t.Fatalf("round 0 mismatch: %+v", groups[0])
	}
	if groups[1].RoundIdx != 1 || groups[1].GroupKey != "r1" || strings.Join(groups[1].TaskIDs, ",") != "by-time-r1" {
		t.Fatalf("round 1 mismatch: %+v", groups[1])
	}
	if groups[2].RoundIdx != 2 || groups[2].GroupKey != "r2" || strings.Join(groups[2].TaskIDs, ",") != "orphan-active,by-call-r2" {
		t.Fatalf("round 2 mismatch: %+v", groups[2])
	}
}

func TestTaskLedgerConcurrentAccess(t *testing.T) {
	ledger := NewTaskLedger()
	var subCalls atomic.Int64
	unsub := ledger.Subscribe(func(parentID string) {
		subCalls.Add(1)
		_ = ledger.ListForParent(parentID)
	})
	defer unsub()

	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			pid := fmt.Sprintf("p-%d", idx%3)
			tid := fmt.Sprintf("t-%d", idx)
			_ = ledger.UpsertMemory(TaskRecord{
				ID: tid, ParentSessionID: pid, Agent: "explore", State: TaskRunning,
			})
			_, _ = ledger.ApplyEngineEvent(EngineTaskEvent{
				ParentSessionID: pid,
				TurnID:          fmt.Sprintf("turn-%d", idx),
				Kind:            "tool_output_delta",
				ToolCallID:      fmt.Sprintf("call-%d", idx),
				ToolOutput:      "working\n",
			})
			_ = ledger.ListForParent(pid)
			_ = ledger.ListAll()
			_, _ = ledger.ResolveTask(pid, tid)
			_, _ = ledger.Cancel(tid, TaskStopAborted)
			_ = ledger.FinishEngineTurn(pid, fmt.Sprintf("turn-%d", idx), false)
		}(i)
	}
	wg.Wait()

	if subCalls.Load() == 0 {
		t.Fatal("expected concurrent subscriber callbacks")
	}
}

func TestTaskLedgerReviewRegressions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tasks.db")
	ledger, err := OpenTaskLedger(path)
	if err != nil {
		t.Fatalf("OpenTaskLedger failed: %v", err)
	}

	// 1. P1-7: 同状态 tool_start 补充 prompt/model/nativeID/description 必须标脏并在 Close 后落盘。
	ledger.ApplyEngineEvent(EngineTaskEvent{
		ParentSessionID: "p-alive",
		TurnID:          "turn-1",
		Kind:            "tool_use_start",
		ToolCallID:      "eng-call-1",
		Provider:        "codex",
	})
	enrichInput, _ := json.Marshal(map[string]any{
		"childThreadId": "thr-enriched",
		"description":   "Deep Audit",
		"prompt":        "Inspect task ledger",
		"model":         "gpt-5.4",
	})
	ledger.ApplyEngineEvent(EngineTaskEvent{
		ParentSessionID: "p-alive",
		TurnID:          "turn-1",
		Kind:            "tool_start",
		ToolCallID:      "eng-call-1",
		Provider:        "codex",
		ToolInput:       enrichInput,
	})

	// 2. P2-7: 另一回合复用回合内合成编号 eng-call-1 不得覆盖上一回合历史。
	ledger.ApplyEngineEvent(EngineTaskEvent{
		ParentSessionID: "p-alive",
		TurnID:          "turn-2",
		Kind:            "tool_use_start",
		ToolCallID:      "eng-call-1",
		Provider:        "codex",
		ToolInput:       json.RawMessage(`{"description":"Second Turn Task"}`),
	})

	// 3. 写入指向将删子会话的任务与父会话回退待撤回任务。
	if err := ledger.Upsert(TaskRecord{
		ID: "t-dead-child", ParentSessionID: "p-alive", ChildSessionID: "c-deleted",
		ToolCallID: "tc-keep", State: TaskDone,
	}); err != nil {
		t.Fatal(err)
	}
	if err := ledger.Upsert(TaskRecord{
		ID: "t-trunc-done", ParentSessionID: "p-alive", ChildSessionID: "c-alive",
		ToolCallID: "tc-retract", State: TaskDone,
	}); err != nil {
		t.Fatal(err)
	}

	if err := ledger.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}

	// 4. P2-5: Close 后拒绝后续写入，防止静默仅内存成功。
	if err := ledger.Upsert(TaskRecord{ID: "after-close", ParentSessionID: "p-alive", State: TaskRunning}); err != ErrTaskLedgerClosed {
		t.Fatalf("expected ErrTaskLedgerClosed after Close, got %v", err)
	}
	if _, ok := ledger.ApplyEngineEvent(EngineTaskEvent{
		ParentSessionID: "p-alive", TurnID: "turn-3", Kind: "tool_use_start", ToolCallID: "call-late",
	}); ok {
		t.Fatal("ApplyEngineEvent after Close must return false")
	}

	// 5. 重开验证 P1-7 元数据完整落盘与 P2-7 两条 eng-call-1 共存。
	reopened, err := OpenTaskLedger(path)
	if err != nil {
		t.Fatalf("reopen failed: %v", err)
	}
	t.Cleanup(func() { _ = reopened.Close() })

	list := reopened.ListForParent("p-alive")
	if len(list) != 4 {
		t.Fatalf("expected 4 tasks after reopen (2 distinct eng-call-1 + 2 local), got %d: %+v", len(list), list)
	}
	var sawEnriched, sawSecondTurn bool
	for _, r := range list {
		if r.NativeTurnID == "turn-1" && r.NativeID == "thr-enriched" && r.Description == "Deep Audit" && r.Prompt == "Inspect task ledger" && r.Model == "gpt-5.4" {
			sawEnriched = true
		}
		if r.NativeTurnID == "turn-2" && r.Description == "Second Turn Task" {
			sawSecondTurn = true
		}
	}
	if !sawEnriched || !sawSecondTurn {
		t.Fatalf("missing enriched turn-1 or distinct turn-2 task: %+v", list)
	}

	// 6. P2-4 + P1-5: 启动后新建会话任务不受 PruneOrphans 误删；已删子会话任务被清理；provider_native（空子会话）保留。
	if err := reopened.Upsert(TaskRecord{
		ID: "t-post-start", ParentSessionID: "p-new-after-start", ChildSessionID: "c-new-after-start", State: TaskRunning,
	}); err != nil {
		t.Fatal(err)
	}
	pruned := reopened.PruneOrphans(map[string]bool{"p-alive": true, "c-alive": true})
	if pruned != 1 {
		t.Fatalf("expected only t-dead-child pruned, got %d", pruned)
	}
	if _, ok := reopened.Get("t-dead-child"); ok {
		t.Fatal("t-dead-child pointing to deleted child session must be pruned")
	}
	if _, ok := reopened.Get("t-post-start"); !ok {
		t.Fatal("post-startup task must NOT be pruned by startup orphan sweep")
	}

	// 7. P1-4: PruneTruncatedToolCalls 清除已撤回回合的已完结任务并同步删库。
	removed := reopened.PruneTruncatedToolCalls("p-alive", []string{"tc-retract"})
	if len(removed) != 1 || removed[0].ID != "t-trunc-done" {
		t.Fatalf("expected t-trunc-done removed by PruneTruncatedToolCalls, got %+v", removed)
	}
	if _, ok := reopened.Get("t-trunc-done"); ok {
		t.Fatal("t-trunc-done must be deleted from memory")
	}

	// 8. P1-8 + P1-5: 模拟删表触发瞬时 SQLite 写入/删除失败 -> 恢复建表后 FlushPending 对账补写与补删成功；
	// 若直至 Close 仍失败则 Close 必须返回错误而非吞错。
	if _, err := reopened.eng.Tx(context.Background(), []sqlitedb.Statement{{SQL: `DROP TABLE tasks`}}); err != nil {
		t.Fatalf("drop tasks table for fault injection: %v", err)
	}
	reopened.Cancel("t-post-start", TaskStopAborted)
	reopened.OnSessionDeleted("p-new-after-start")
	if err := reopened.FlushPending(); err == nil {
		t.Fatal("FlushPending must report error while table is missing")
	}
	// 重建表后 FlushPending 应把待删与脏记录彻底对账清空且不再报错。
	var ddlStmts []sqlitedb.Statement
	for _, ddl := range taskLedgerSchemaSpec.BaselineDDL {
		ddlStmts = append(ddlStmts, sqlitedb.Statement{SQL: ddl})
	}
	if _, err := reopened.eng.Tx(context.Background(), ddlStmts); err != nil {
		t.Fatalf("recreate tasks table: %v", err)
	}
	if err := reopened.FlushPending(); err != nil {
		t.Fatalf("FlushPending should reconcile cleanly after DB recovers: %v", err)
	}
	// 再破坏一次表并触发脏标，验证 Close() 不吞刷盘错。
	if _, err := reopened.eng.Tx(context.Background(), []sqlitedb.Statement{{SQL: `DROP TABLE tasks`}}); err != nil {
		t.Fatal(err)
	}
	reopened.ApplyEngineEvent(EngineTaskEvent{
		ParentSessionID: "p-alive", TurnID: "turn-4", Kind: "tool_use_start", ToolCallID: "call-fail-close",
	})
	if err := reopened.Close(); err == nil {
		t.Fatal("Close must surface pending flush error rather than swallowing it")
	}
}

func TestTaskLedgerApplyEngineEventEmptyStartUpgradeAndStatusCoalesce(t *testing.T) {
	ledger := NewTaskLedger()
	now := time.Date(2026, 12, 22, 17, 30, 0, 0, time.UTC)
	ledger.SetClock(func() time.Time { return now })

	// 1. 首条空入参 tool_use_start 带宿主内部注册键 eng-com-plumeai-antigravity 时，不得将其暴露为 rec.Agent。
	rec, ok := ledger.ApplyEngineEvent(EngineTaskEvent{
		ParentSessionID: "sess-agy",
		TurnID:          "turn-1",
		Kind:            "tool_use_start",
		ToolCallID:      "subagent-d7daf9d7",
		Provider:        "eng-com-plumeai-antigravity",
	})
	if !ok || rec.Agent != "subagent" || rec.Description != "Subagent" || rec.Provider != "eng-com-plumeai-antigravity" {
		t.Fatalf("empty tool_use_start should avoid eng-* agent leak: ok=%v rec=%+v", ok, rec)
	}

	// 2. 紧随其后的 tool_start 带来真实 provider、childId 与 label：必须正确升级 Agent、NativeID 与 Description。
	rec, ok = ledger.ApplyEngineEvent(EngineTaskEvent{
		ParentSessionID: "sess-agy",
		TurnID:          "turn-1",
		Kind:            "tool_start",
		ToolCallID:      "subagent-d7daf9d7",
		Provider:        "eng-com-plumeai-antigravity",
		ToolInput:       json.RawMessage(`{"childId":"d7daf9d7-1234","label":"Subagent d7daf9d7","provider":"antigravity","toolCalls":1}`),
	})
	if !ok || rec.Provider != "antigravity" || rec.Agent != "antigravity" || rec.NativeID != "d7daf9d7-1234" || rec.Description != "Subagent d7daf9d7" {
		t.Fatalf("tool_start must upgrade provider/agent/nativeId/description from placeholder: ok=%v rec=%+v", ok, rec)
	}

	// 3. 关联到真实派发元数据后应升级为角色名、任务标题与简报；后续占位 label 绝不可回退覆写。
	rec, ok = ledger.ApplyEngineEvent(EngineTaskEvent{
		ParentSessionID: "sess-agy",
		TurnID:          "turn-1",
		Kind:            "tool_start",
		ToolCallID:      "subagent-d7daf9d7",
		ToolInput:       json.RawMessage(`{"childId":"d7daf9d7-1234","provider":"antigravity","agent":"业务规则复核","description":"审查业务规则与场景对照","prompt":"核查全部边界"}`),
	})
	if !ok || rec.Agent != "业务规则复核" || rec.Description != "审查业务规则与场景对照" || rec.Prompt != "核查全部边界" {
		t.Fatalf("enriched metadata upgrade failed: ok=%v rec=%+v", ok, rec)
	}
	rec, ok = ledger.ApplyEngineEvent(EngineTaskEvent{
		ParentSessionID: "sess-agy",
		TurnID:          "turn-1",
		Kind:            "tool_start",
		ToolCallID:      "subagent-d7daf9d7",
		ToolInput:       json.RawMessage(`{"childId":"d7daf9d7-1234","provider":"antigravity","label":"Subagent d7daf9d7","toolCalls":3}`),
	})
	if !ok || rec.Description != "审查业务规则与场景对照" || rec.Agent != "业务规则复核" || rec.ToolCallCount != 3 {
		t.Fatalf("placeholder label must not regress real description/agent: ok=%v rec=%+v", ok, rec)
	}

	// 4. 3 条命令各经历 pending -> in_progress -> completed（共 9 行原始中继），必须原地收敛为 3 条且 CurrentActivity 剥离状态标签。
	rawLines := strings.Join([]string{
		"[pending] git rev-parse HEAD",
		"[in_progress] git rev-parse HEAD",
		"[completed] git rev-parse HEAD",
		"[pending] git grep -n progress",
		"[in_progress] git grep -n progress",
		"[completed] git grep -n progress",
		"[pending] git show HEAD:opsx.mjs",
		"[in_progress] git show HEAD:opsx.mjs",
		"[completed] git show HEAD:opsx.mjs",
	}, "\n") + "\n"
	rec, ok = ledger.ApplyEngineEvent(EngineTaskEvent{
		ParentSessionID: "sess-agy",
		TurnID:          "turn-1",
		Kind:            "tool_output_delta",
		ToolCallID:      "subagent-d7daf9d7",
		ToolOutput:      rawLines,
	})
	if !ok || len(rec.ActivityLog) != 3 {
		t.Fatalf("expected 9 status-transition lines coalesced into 3 steps, got len=%d log=%q", len(rec.ActivityLog), rec.ActivityLog)
	}
	if rec.ActivityLog[2] != "[completed] git show HEAD:opsx.mjs" || rec.CurrentActivity != "git show HEAD:opsx.mjs" {
		t.Fatalf("expected clean CurrentActivity without [completed] prefix, got log=%q cur=%q", rec.ActivityLog, rec.CurrentActivity)
	}
}

func TestTaskLedgerAppendQueuedPromptAndBeginResume(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tasks.db")
	ledger, err := OpenTaskLedger(path)
	if err != nil {
		t.Fatalf("OpenTaskLedger failed: %v", err)
	}
	t.Cleanup(func() { _ = ledger.Close() })

	now := time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)
	ledger.SetClock(func() time.Time { return now })

	var notified []string
	unsub := ledger.Subscribe(func(parentID string) {
		notified = append(notified, parentID)
	})
	defer unsub()

	// 1. AppendQueuedPrompt 仅对 TaskQueued 生效并持久化。
	if err := ledger.Upsert(TaskRecord{
		ID: "task-q", ParentSessionID: "parent-1", ChildSessionID: "child-q",
		Origin: TaskOriginLocal, Agent: "explore", State: TaskQueued, Prompt: "inspect auth",
	}); err != nil {
		t.Fatalf("Upsert queued failed: %v", err)
	}
	notified = nil
	now = now.Add(time.Second)
	appended, ok := ledger.AppendQueuedPrompt("task-q", "also check token refresh")
	if !ok || appended.Prompt != "inspect auth\n\nalso check token refresh" || appended.State != TaskQueued {
		t.Fatalf("AppendQueuedPrompt failed: ok=%v rec=%+v", ok, appended)
	}
	if len(notified) != 1 || notified[0] != "parent-1" {
		t.Fatalf("AppendQueuedPrompt must notify subscriber: %v", notified)
	}
	if _, ok := ledger.AppendQueuedPrompt("task-q", "   "); ok {
		t.Fatal("AppendQueuedPrompt must reject blank extra")
	}

	// 验证磁盘已同步更新 Prompt。
	rawRows, err := ledger.eng.QueryRowsRO(context.Background(), `SELECT payload FROM tasks WHERE id = ?`, "task-q")
	if err != nil || len(rawRows.Values) != 1 {
		t.Fatalf("query persisted queued task failed: err=%v rows=%d", err, len(rawRows.Values))
	}
	var diskQueued TaskRecord
	if err := json.Unmarshal([]byte(sqlitedb.RowOf(rawRows.Values[0]).String(0)), &diskQueued); err != nil {
		t.Fatal(err)
	}
	if diskQueued.Prompt != "inspect auth\n\nalso check token refresh" {
		t.Fatalf("AppendQueuedPrompt did not persist prompt: %+v", diskQueued)
	}

	// 2. BeginResume 拒绝活跃态（queued/running），仅对终态生效并清空旧产物。
	if _, ok := ledger.BeginResume("task-q", "should fail"); ok {
		t.Fatal("BeginResume must reject TaskQueued")
	}
	reportedTrue := true
	if err := ledger.Upsert(TaskRecord{
		ID: "task-done", ParentSessionID: "parent-1", ChildSessionID: "child-1",
		Origin: TaskOriginLocal, Agent: "review", State: TaskDone,
		StopReason: TaskStopDone, Error: "old err", ResultText: "old result",
		Yielded: json.RawMessage(`{"old":1}`), YieldWarnings: []string{"old-warn"},
		CurrentActivity: "old step", Reported: &reportedTrue, ResumedCount: 1,
		StartedAt: now.UnixMilli(), FinishedAt: now.UnixMilli(),
	}); err != nil {
		t.Fatalf("Upsert done task failed: %v", err)
	}
	if _, ok := ledger.AppendQueuedPrompt("task-done", "nope"); ok {
		t.Fatal("AppendQueuedPrompt must reject terminal task")
	}

	notified = nil
	now = now.Add(2 * time.Second)
	resumed, ok := ledger.BeginResume("task-done", "follow-up question")
	if !ok {
		t.Fatalf("BeginResume must succeed for terminal task")
	}
	if resumed.State != TaskRunning || resumed.Prompt != "follow-up question" ||
		resumed.StopReason != "" || resumed.Error != "" || resumed.ResultText != "" ||
		len(resumed.Yielded) != 0 || len(resumed.YieldWarnings) != 0 ||
		resumed.CurrentActivity != "" || resumed.FinishedAt != 0 ||
		resumed.IsReported() || resumed.ResumedCount != 1 {
		t.Fatalf("BeginResume did not atomically reset terminal fields: %+v", resumed)
	}
	if len(notified) != 1 || notified[0] != "parent-1" {
		t.Fatalf("BeginResume must notify subscriber: %v", notified)
	}
	if _, ok := ledger.BeginResume("task-done", "already running"); ok {
		t.Fatal("BeginResume must reject already-running task")
	}
	if _, ok := ledger.AppendQueuedPrompt("task-done", "nope running"); ok {
		t.Fatal("AppendQueuedPrompt must reject TaskRunning")
	}

	rawDone, err := ledger.eng.QueryRowsRO(context.Background(), `SELECT state, payload FROM tasks WHERE id = ?`, "task-done")
	if err != nil || len(rawDone.Values) != 1 {
		t.Fatalf("query persisted resumed task failed: err=%v rows=%d", err, len(rawDone.Values))
	}
	row := sqlitedb.RowOf(rawDone.Values[0])
	if row.String(0) != string(TaskRunning) {
		t.Fatalf("persisted state must be running, got %q", row.String(0))
	}
	var diskResumed TaskRecord
	if err := json.Unmarshal([]byte(row.String(1)), &diskResumed); err != nil {
		t.Fatal(err)
	}
	if diskResumed.ResultText != "" || len(diskResumed.Yielded) != 0 || diskResumed.Error != "" || diskResumed.FinishedAt != 0 || diskResumed.IsReported() {
		t.Fatalf("persisted resumed record still contains stale fields: %+v", diskResumed)
	}
}

func TestTaskLedgerEventDrivenFlushAndRetryBackoff(t *testing.T) {
	base := 1500 * time.Millisecond
	capBackoff := 15 * time.Second
	if got := nextTaskFlushBackoff(0, base, capBackoff); got != base {
		t.Fatalf("first backoff = %v, want %v", got, base)
	}
	if got := nextTaskFlushBackoff(base, base, capBackoff); got != 3*time.Second {
		t.Fatalf("second backoff = %v, want 3s", got)
	}
	if got := nextTaskFlushBackoff(10*time.Second, base, capBackoff); got != capBackoff {
		t.Fatalf("capped backoff = %v, want %v", got, capBackoff)
	}

	waitCond := func(desc string, timeout time.Duration, pred func() bool) {
		t.Helper()
		deadline := time.Now().Add(timeout)
		tick := time.NewTicker(5 * time.Millisecond)
		defer tick.Stop()
		for !pred() {
			if time.Now().After(deadline) {
				t.Fatalf("timed out waiting for %s", desc)
			}
			<-tick.C
		}
	}

	path := filepath.Join(t.TempDir(), "tasks.db")
	ledger, err := openTaskLedgerWithFlushInterval(path, 20*time.Millisecond)
	if err != nil {
		t.Fatalf("openTaskLedgerWithFlushInterval failed: %v", err)
	}
	t.Cleanup(func() { _ = ledger.Close() })

	if ledger.hasPendingFlush() {
		t.Fatal("fresh ledger must not report pending flush")
	}

	// 1. 增量输出标脏后无需手动 FlushPending，后台事件驱动 worker 应在防抖窗内自动落盘并归零。
	started, ok := ledger.ApplyEngineEvent(EngineTaskEvent{
		ParentSessionID: "parent-auto",
		TurnID:          "turn-1",
		Kind:            "tool_start",
		ToolCallID:      "call-auto",
	})
	if !ok || started.ID == "" {
		t.Fatal("ApplyEngineEvent tool_start should succeed")
	}
	if _, ok := ledger.ApplyEngineEvent(EngineTaskEvent{
		ParentSessionID: "parent-auto",
		TurnID:          "turn-1",
		Kind:            "tool_output_delta",
		ToolCallID:      "call-auto",
		ToolOutput:      "step 1\n",
	}); !ok {
		t.Fatal("ApplyEngineEvent delta should succeed")
	}
	if !ledger.hasPendingFlush() {
		t.Fatal("delta event must mark task dirty before background flush")
	}
	waitCond("dirty delta flushed automatically", time.Second, func() bool {
		return !ledger.hasPendingFlush()
	})
	rows, err := ledger.eng.QueryRowsRO(context.Background(), `SELECT payload FROM tasks WHERE id = ?`, started.ID)
	if err != nil || len(rows.Values) != 1 || !strings.Contains(sqlitedb.RowOf(rows.Values[0]).String(0), "step 1") {
		t.Fatalf("delta should be persisted to sqlite automatically: err=%v rows=%d", err, len(rows.Values))
	}

	// 2. 删除遇瞬时表缺失失败后入队待删，恢复建表无需额外新写操作，退避重试应自动清零。
	if _, err := ledger.eng.Tx(context.Background(), []sqlitedb.Statement{{SQL: `DROP TABLE tasks`}}); err != nil {
		t.Fatalf("drop tasks table failed: %v", err)
	}
	ledger.OnSessionDeleted("parent-auto")
	if !ledger.hasPendingFlush() {
		t.Fatal("failed session delete must keep pending flush queued")
	}
	var ddlStmts []sqlitedb.Statement
	for _, ddl := range taskLedgerSchemaSpec.BaselineDDL {
		ddlStmts = append(ddlStmts, sqlitedb.Statement{SQL: ddl})
	}
	if _, err := ledger.eng.Tx(context.Background(), ddlStmts); err != nil {
		t.Fatalf("recreate tasks table failed: %v", err)
	}
	waitCond("failed delete reconciled by retry backoff", 2*time.Second, func() bool {
		return !ledger.hasPendingFlush()
	})
	if err := ledger.Close(); err != nil {
		t.Fatalf("Close after clean reconcile failed: %v", err)
	}
}
