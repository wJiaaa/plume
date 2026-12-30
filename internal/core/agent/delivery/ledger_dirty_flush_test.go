// ledger_dirty_flush_test.go 验证 TaskLedger 异步 SQLite 刷盘 I/O 窗口内到达的并发 delta 不会被误清脏标记。
package delivery

import (
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"plume/internal/infra/storage/sqlitedb"
)

func TestTaskLedgerDirtyDeltaDuringSQLiteFlushPreserved(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tasks.db")
	// 使用长防抖间隔，由测试显式驱动 FlushPending 与 Close，彻底消除调度抖动。
	ledger, err := openTaskLedgerWithFlushInterval(path, time.Hour)
	if err != nil {
		t.Fatalf("openTaskLedgerWithFlushInterval failed: %v", err)
	}
	t.Cleanup(func() { _ = ledger.Close() })

	started, ok := ledger.ApplyEngineEvent(EngineTaskEvent{
		ParentSessionID: "parent-flush",
		TurnID:          "turn-1",
		Kind:            "tool_start",
		ToolCallID:      "call-concurrent-delta",
		Provider:        "codex",
		ToolInput:       json.RawMessage(`{"agent":"coder","description":"Stream work"}`),
	})
	if !ok {
		t.Fatal("initial tool_start event failed")
	}

	// 写入第一条 delta 标脏。
	if _, ok := ledger.ApplyEngineEvent(EngineTaskEvent{
		ParentSessionID: "parent-flush",
		TurnID:          "turn-1",
		Kind:            "tool_output_delta",
		ToolCallID:      "call-concurrent-delta",
		ToolOutput:      "step-1-before-flush\n",
	}); !ok {
		t.Fatal("first delta event failed")
	}
	if !ledger.hasPendingFlush() {
		t.Fatal("expected pending dirty flag after first delta")
	}

	// 在首次刷盘已释放 mu 快照之后、persistUpsertsWriteLocked 写盘之前，并发注入第二条 delta。
	var injectOnce sync.Once
	injected := make(chan struct{})
	ledger.mu.Lock()
	ledger.dirty.beforePersist = func() {
		injectOnce.Do(func() {
			done := make(chan struct{})
			go func() {
				defer close(done)
				if _, ok := ledger.ApplyEngineEvent(EngineTaskEvent{
					ParentSessionID: "parent-flush",
					TurnID:          "turn-1",
					Kind:            "tool_output_delta",
					ToolCallID:      "call-concurrent-delta",
					ToolOutput:      "step-2-during-sqlite-io\n",
				}); !ok {
					t.Errorf("concurrent delta during SQLite flush failed")
				}
			}()
			<-done
			close(injected)
		})
	}
	ledger.mu.Unlock()

	if err := ledger.FlushPending(); err != nil {
		t.Fatalf("first FlushPending failed: %v", err)
	}
	<-injected

	// 首次刷盘只落盘了 step-1 快照，绝不可清除 step-2 的新脏版本号。
	if !ledger.hasPendingFlush() {
		t.Fatal("dirty flag was wiped despite concurrent delta arriving during SQLite flush")
	}

	readDiskActivity := func() []string {
		t.Helper()
		rows, qerr := ledger.eng.QueryRowsRO(context.Background(), `SELECT payload FROM tasks WHERE id = ?`, started.ID)
		if qerr != nil || len(rows.Values) != 1 {
			t.Fatalf("query persisted task failed: err=%v rows=%d", qerr, len(rows.Values))
		}
		var diskRec TaskRecord
		if uerr := json.Unmarshal([]byte(sqlitedb.RowOf(rows.Values[0]).String(0)), &diskRec); uerr != nil {
			t.Fatalf("unmarshal persisted task failed: %v", uerr)
		}
		return diskRec.ActivityLog
	}

	afterFirst := readDiskActivity()
	if slices.Contains(afterFirst, "step-2-during-sqlite-io") {
		t.Fatalf("expected first flush to contain only pre-hook snapshot, got %v", afterFirst)
	}

	// 下一次 FlushPending 必须落盘并发期间到达的 step-2，并在无新增变更后干净清零脏标记。
	if err := ledger.FlushPending(); err != nil {
		t.Fatalf("second FlushPending failed: %v", err)
	}
	if ledger.hasPendingFlush() {
		t.Fatal("expected pending dirty flag cleared after second FlushPending with no new deltas")
	}
	afterSecond := readDiskActivity()
	if !slices.Contains(afterSecond, "step-1-before-flush") || !slices.Contains(afterSecond, "step-2-during-sqlite-io") {
		t.Fatalf("second flush missed concurrent delta: %v", afterSecond)
	}

	// 验证 Close() 同样持久化刷盘后重开无损。
	if err := ledger.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	reopened, err := OpenTaskLedger(path)
	if err != nil {
		t.Fatalf("OpenTaskLedger reopen failed: %v", err)
	}
	defer func() { _ = reopened.Close() }()
	got, ok := reopened.Get(started.ID)
	if !ok || !slices.Contains(got.ActivityLog, "step-2-during-sqlite-io") {
		t.Fatalf("reopened ledger missing concurrent delta: ok=%v log=%v", ok, got.ActivityLog)
	}
}
