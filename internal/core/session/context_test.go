// context_test.go 验证 sessions.context 列的并发原子更新（-race）与崩溃遗留 running 压缩记录结算。
package session

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"plume/internal/core/llm"
	"plume/internal/infra/storage/sqlitedb"
)

func TestStoreUpdateContextConcurrentRace(t *testing.T) {
	ctx := context.Background()
	st, err := Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	s, err := st.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}

	const workers = 8
	var wg sync.WaitGroup
	errCh := make(chan error, workers*3)
	for i := 0; i < workers; i++ {
		idx := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			runID := fmt.Sprintf("run-%d", idx)
			if err := st.UpdateContext(ctx, s.ID, func(cur *ContextRecord) {
				cur.Runs = append(cur.Runs, CompactionRun{ID: runID, Status: "done", AfterSeq: idx})
			}); err != nil {
				errCh <- err
			}
			if err := st.UpdateContext(ctx, s.ID, func(cur *ContextRecord) {
				cur.Withheld = append(cur.Withheld, fmt.Sprintf("tu-%d", idx))
			}); err != nil {
				errCh <- err
			}
			if idx == 0 {
				if err := st.UpdateContext(ctx, s.ID, func(cur *ContextRecord) {
					cur.Estimate = &ContextEstimate{SystemPrompt: 500, Messages: 1200}
				}); err != nil {
					errCh <- err
				}
			}
		}()
	}
	wg.Wait()
	close(errCh)
	for e := range errCh {
		t.Fatalf("并发 UpdateContext 不应报错: %v", e)
	}

	got, err := st.Context(ctx, s.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Runs) != workers {
		t.Fatalf("并发追加 Runs 应完整保留 %d 条不丢失，got=%d", workers, len(got.Runs))
	}
	if len(got.Withheld) != workers {
		t.Fatalf("并发追加 Withheld 应完整保留 %d 条不丢失，got=%d", workers, len(got.Withheld))
	}
	if got.Estimate == nil || got.Estimate.SystemPrompt != 500 || got.Estimate.Messages != 1200 {
		t.Fatalf("并发写入 Estimate 应完整保留，got=%+v", got.Estimate)
	}
}

func TestStoreSettleStaleCompactionRuns(t *testing.T) {
	ctx := context.Background()
	st, err := Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	s, err := st.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	err = st.UpdateContext(ctx, s.ID, func(cur *ContextRecord) {
		cur.Runs = []CompactionRun{
			{ID: "done-1", Status: "done", AfterSeq: 2},
			{ID: "stale-running", Status: "running", AfterSeq: 5},
		}
	})
	if err != nil {
		t.Fatal(err)
	}

	if err := st.SettleStaleCompactionRuns(ctx); err != nil {
		t.Fatalf("SettleStaleCompactionRuns 失败: %v", err)
	}
	got, err := st.Context(ctx, s.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Runs) != 2 || got.Runs[0].Status != "done" || got.Runs[1].Status != "cancelled" {
		t.Fatalf("遗留 running 应转为 cancelled 且保留已完成项，got=%+v", got.Runs)
	}
}

func TestStoreDemoteSteeredOrderForkRemapAndAtomicRejectOnTruncate(t *testing.T) {
	ctx := context.Background()
	st, err := Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	s, err := st.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}

	// 1. 多条 Steered 洗白顺序：moveToTail=false 保持 [S1, S2, N1]，moveToTail=true 精确变为 [N1, S1, S2]。
	_, _ = st.PushSteered(ctx, s.ID, QueueItem{ID: "S1", Text: "插话1"})
	_, _ = st.PushSteered(ctx, s.ID, QueueItem{ID: "S2", Text: "插话2"})
	_, _ = st.Enqueue(ctx, s.ID, QueueItem{ID: "N1", Text: "普通1"})

	if err := st.DemoteSteered(ctx, s.ID, false); err != nil {
		t.Fatal(err)
	}
	qHead, err := st.ListQueue(ctx, s.ID)
	if err != nil || len(qHead) != 3 || qHead[0].ID != "S1" || qHead[1].ID != "S2" || qHead[2].ID != "N1" || qHead[0].Steered || qHead[1].Steered {
		t.Fatalf("moveToTail=false 应保原序 [S1, S2, N1] 且全部洗白，got=%+v err=%v", qHead, err)
	}

	_ = st.PromoteQueueItem(ctx, s.ID, "S1", true)
	_ = st.PromoteQueueItem(ctx, s.ID, "S2", true)
	if err := st.DemoteSteered(ctx, s.ID, true); err != nil {
		t.Fatal(err)
	}
	qTail, err := st.ListQueue(ctx, s.ID)
	if err != nil || len(qTail) != 3 || qTail[0].ID != "N1" || qTail[1].ID != "S1" || qTail[2].ID != "S2" || qTail[1].Steered || qTail[2].Steered {
		t.Fatalf("moveToTail=true 应保原序移至队尾 [N1, S1, S2] 且全部洗白，got=%+v err=%v", qTail, err)
	}

	// 2. 非连续真实 Record.Seq 经 Fork 重编号后，CompactionRun.AfterSeq 精确重映射到新序号 0..N-1。
	seq0, _ := st.AppendReturningSeq(ctx, s.ID, llm.Message{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "m0"}}, Timestamp: 100})
	seq1, _ := st.AppendReturningSeq(ctx, s.ID, llm.Message{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "m1"}}, Timestamp: 200})
	_, _ = st.AppendReturningSeq(ctx, s.ID, llm.Message{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "m2"}}, Timestamp: 300})
	// 人为制造非 0 起步跳号（删除 seq0 或增大 seq），模拟真实数据库 seq != 切片下标。
	if err := st.eng.ExecWrite(ctx, func(rw *sqlitedb.DB) error {
		_, err := rw.Execute(ctx, "UPDATE records SET seq = seq + 5 WHERE session_id = ?", s.ID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	_ = st.UpdateContext(ctx, s.ID, func(cur *ContextRecord) {
		cur.Runs = []CompactionRun{{ID: "run-remap", Status: "done", AfterSeq: seq1 + 5, AfterStamp: 200}}
	})
	forked, err := st.Fork(ctx, s.ID, seq1+5)
	if err != nil {
		t.Fatal(err)
	}
	fCtx, err := st.Context(ctx, forked.ID)
	if err != nil || len(fCtx.Runs) != 1 || fCtx.Runs[0].AfterSeq != 1 {
		t.Fatalf("Fork 重编号后 AfterSeq 应由 %d 精确重映射为 1，got=%+v err=%v", seq1+5, fCtx.Runs, err)
	}
	_ = seq0

	// 3. AppendCompactionAtomic 在并发 TruncateFrom 截断历史后拒绝过期压缩结果脏写。
	if _, err := st.TruncateFrom(ctx, forked.ID, 1); err != nil {
		t.Fatal(err)
	}
	applied, err := st.AppendCompactionAtomic(ctx, forked.ID, 0, 0,
		CompactionEntry{At: 999, KeptFrom: 1, KeptStamp: 200},
		CompactionRun{ID: "stale-idle", Status: "done", AfterSeq: 0},
		&ContextEstimate{Messages: 100},
	)
	if err != nil || applied {
		t.Fatalf("会话已被截断后 AppendCompactionAtomic 必须原子拒绝过期压缩结果，applied=%v err=%v", applied, err)
	}
}

func TestContextEstimateWindowTokensPersistence(t *testing.T) {
	ctx := context.Background()
	st, err := Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	s, err := st.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}

	// 零值时应省略 windowTokens 字段，保持向后兼容。
	zeroRaw, err := json.Marshal(ContextEstimate{Messages: 320})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(zeroRaw), "windowTokens") {
		t.Fatalf("WindowTokens 为 0 时应由 omitempty 省略，got=%s", zeroRaw)
	}

	// 正整数窗口上限应准确落盘并读回。
	if err := st.UpdateContext(ctx, s.ID, func(cur *ContextRecord) {
		cur.Estimate = &ContextEstimate{Messages: 4096, WindowTokens: 1048576}
	}); err != nil {
		t.Fatal(err)
	}
	got, err := st.Context(ctx, s.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Estimate == nil || got.Estimate.Messages != 4096 || got.Estimate.WindowTokens != 1048576 {
		t.Fatalf("WindowTokens 落盘读回不匹配，got=%+v", got.Estimate)
	}
}
