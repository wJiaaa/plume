package subagents

import (
	"fmt"
	"runtime"
	"strings"
	"sync"
	"testing"
)

func TestStoreListTasksSnapshotReuseAndConcurrentSafety(t *testing.T) {
	st := NewMemoryStore()
	const parentID = "parent-hot"
	// 注入 8 个带大 ActivityLog 与 Yielded 的并发子智能体任务。
	for i := range 8 {
		logs := make([]string, 32)
		for j := range logs {
			logs[j] = fmt.Sprintf("agent-%d step-%02d: %s", i, j, strings.Repeat("activity-detail ", 8))
		}
		if err := st.SaveTaskMemory(TaskRecord{
			ID:              fmt.Sprintf("task-%02d", i),
			ParentID:        parentID,
			SessionID:       fmt.Sprintf("child-%02d", i),
			Agent:           "general",
			Description:     fmt.Sprintf("subagent task %d", i),
			State:           TaskRunning,
			CurrentActivity: "inspecting workspace files",
			ToolCallCount:   i + 1,
			ActivityLog:     logs,
			Yielded:         []byte(`{"summary":"in progress","items":[1,2,3,4,5]}`),
			YieldWarnings:   []string{"warn-1", "warn-2"},
		}); err != nil {
			t.Fatal(err)
		}
	}

	// 1. 先预热 1 次构建缓存快照，随后重复调用 2000 次 ListTasks 必须 0 克隆、0 堆分配。
	first := st.ListTasks(parentID)
	if len(first) != 8 {
		t.Fatalf("expected 8 tasks, got %d", len(first))
	}
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	for range 2000 {
		got := st.ListTasks(parentID)
		if len(got) != 8 {
			t.Fatalf("unexpected len %d", len(got))
		}
	}
	runtime.ReadMemStats(&after)
	allocDelta := after.TotalAlloc - before.TotalAlloc
	t.Logf("2000 次稳态 ListTasks 分配: TotalAlloc=%d bytes (%.2f MB), Mallocs=%d",
		allocDelta, float64(allocDelta)/(1024*1024), after.Mallocs-before.Mallocs)
	if allocDelta > 64*1024 {
		t.Fatalf("无写操作期间重复 ListTasks 应复用不可变快照，实际分配=%d bytes", allocDelta)
	}

	// 2. 验证调用方 append 不会污染缓存底层数组，且写入后 Version 单调递增并刷新快照。
	verBefore := st.Version()
	_ = append(first, TaskRecord{ID: "injected"})
	again := st.ListTasks(parentID)
	if len(again) != 8 || again[0].ID != "task-00" {
		t.Fatalf("cached snapshot mutated by caller append: len=%d", len(again))
	}
	if err := st.SaveTaskMemory(TaskRecord{ID: "task-00", ParentID: parentID, SessionID: "child-00", State: TaskDone}); err != nil {
		t.Fatal(err)
	}
	if st.Version() <= verBefore {
		t.Fatalf("SaveTaskMemory 后版本号应单调递增：before=%d after=%d", verBefore, st.Version())
	}
	if updated := st.ListTasks(parentID); len(updated) != 8 || updated[0].State != TaskDone {
		t.Fatalf("写入后应刷新缓存快照，got=%+v", updated[0].State)
	}
	// 恢复 task-00 为运行态供并发测试继续使用。
	if err := st.SaveTaskMemory(TaskRecord{ID: "task-00", ParentID: parentID, SessionID: "child-00", State: TaskRunning}); err != nil {
		t.Fatal(err)
	}
	// 验证 Reconcile 变更同样失效旧快照。
	verPreRec := st.Version()
	if _, err := st.Reconcile(map[string]bool{parentID: true, "child-00": true}); err != nil {
		t.Fatal(err)
	}
	if st.Version() <= verPreRec || st.ListTasks(parentID)[0].State != TaskStopped {
		t.Fatalf("Reconcile 变更后应递增版本并失效快照：ver=%d->%d state=%s", verPreRec, st.Version(), st.ListTasks(parentID)[0].State)
	}

	// 3. 并发 8 写协程 + 4 读协程压测（配合 -race 0 竞态）。
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			tid := fmt.Sprintf("task-%02d", idx)
			for step := range 50 {
				rec, ok := st.GetTask(tid)
				if !ok {
					t.Errorf("missing task %s", tid)
					return
				}
				rec.ToolCallCount = step + 1
				rec.CurrentActivity = fmt.Sprintf("step %d", step)
				if err := st.SaveTaskMemory(rec); err != nil {
					t.Errorf("SaveTaskMemory: %v", err)
					return
				}
			}
		}(i)
	}
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 200 {
				list := st.ListTasks(parentID)
				if len(list) != 8 {
					t.Errorf("concurrent ListTasks len=%d", len(list))
					return
				}
				all := st.ListTasks("")
				if len(all) != 8 {
					t.Errorf("concurrent ListTasks all len=%d", len(all))
					return
				}
			}
		}()
	}
	wg.Wait()
}
