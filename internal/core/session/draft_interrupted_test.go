// draft_interrupted_test.go 验证流式草稿崩溃恢复保留 interrupted 终态及可一次认领的通知元数据。
package session

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"plume/internal/core/llm"
	"plume/internal/infra/storage/sqlitedb"
)

func TestDraftRecoveryRecordsInterruptedStop(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "sessions.db")
	store, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	sum, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateDraft(ctx, sum.ID, DraftHead{Model: "test"}, []llm.Content{{Type: "text", Text: "partial response"}}); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	rec, err := reopened.Context(ctx, sum.ID)
	if err != nil {
		t.Fatal(err)
	}
	if rec.Stop == nil || rec.Stop.Reason != StopReasonInterrupted {
		t.Fatalf("崩溃恢复未记录 interrupted：%+v", rec.Stop)
	}
}

func TestRecoveredStopFailureClaimIsAtomic(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	sum, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateContext(ctx, sum.ID, func(rec *ContextRecord) {
		rec.PendingStopFailure = &RecoveredStopFailure{SessionID: sum.ID, TurnID: "recovered-turn"}
	}); err != nil {
		t.Fatal(err)
	}
	type result struct {
		count int
		err   error
	}
	ready := make(chan struct{})
	results := make(chan result, 2)
	for range 2 {
		go func() {
			<-ready
			claimed, err := store.TakeRecoveredStopFailures(ctx)
			results <- result{count: len(claimed), err: err}
		}()
	}
	close(ready)
	total := 0
	for range 2 {
		got := <-results
		if got.err != nil {
			t.Fatal(got.err)
		}
		total += got.count
	}
	if total != 1 {
		t.Fatalf("并发认领次数=%d want=1", total)
	}
}

func TestDraftRecoveryPreservesCorruptSummaryContextAndChunks(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "sessions.db")
	st, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatal(err)
	}

	parent, err := st.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	child, err := st.CreateWithOptions(ctx, CreateOptions{
		Title:     "child",
		ProjectID: "proj-keep",
		ParentID:  parent.ID,
		Owner:     "plugin-owner",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.SetArchived(ctx, child.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SetPinned(ctx, child.ID, true); err != nil {
		t.Fatal(err)
	}

	const corruptSummary = `{"id":"broken-summary`
	const corruptContext = `{"withheld":["tu-secret"`
	const corruptChunk = `[{"i":0,"type":"text","text":"lost`
	if err := st.eng.ExecWrite(ctx, func(rw *sqlitedb.DB) error {
		_, err := rw.Transaction(ctx, []sqlitedb.Statement{
			{SQL: "UPDATE sessions SET summary = ?, context = ? WHERE id = ?", Args: []any{corruptSummary, corruptContext, child.ID}},
			{SQL: "INSERT INTO drafts (session_id, head, updated_at) VALUES (?, ?, ?)", Args: []any{child.ID, `{"model":"m1","timestamp":5000}`, int64(5000)}},
			{SQL: "INSERT INTO draft_chunks (session_id, n, body) VALUES (?, ?, ?)", Args: []any{child.ID, 0, `[{"i":0,"type":"text","text":"partial recovered"}]`}},
			{SQL: "INSERT INTO draft_chunks (session_id, n, body) VALUES (?, ?, ?)", Args: []any{child.ID, 1, corruptChunk}},
		})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	// 第一次重启：恢复健康分片到 records，保留损坏的 summary/关系投影列/context，并将坏分片隔离落盘至库外 0600 备份。
	reopened, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("重开会话库不应被单个损坏草稿阻塞: %v", err)
	}
	recs, err := reopened.Records(ctx, child.ID)
	if err != nil || len(recs) != 1 || recs[0].Message.Text() != "partial recovered" {
		t.Fatalf("健康草稿分片应恢复为 1 条记录，got=%+v err=%v", recs, err)
	}
	if err := reopened.eng.QueryRO(ctx, func(ro *sqlitedb.DB) error {
		sRows, qerr := ro.Query(ctx, "SELECT summary, context, parent_id, project_id, owner, archived, pinned FROM sessions WHERE id = ?", child.ID)
		if qerr != nil {
			return qerr
		}
		sr := sqlitedb.RowOf(sRows.Values[0])
		if sr.String(0) != corruptSummary {
			t.Fatalf("损坏 summary 不得被伪造摘要覆写: got=%q", sr.String(0))
		}
		if sr.String(1) != corruptContext {
			t.Fatalf("损坏 context 不得被覆写清空: got=%q", sr.String(1))
		}
		if sr.String(2) != parent.ID || sr.String(3) != "proj-keep" || sr.String(4) != "plugin-owner" || sr.Int(5) != 1 || sr.Int(6) != 1 {
			t.Fatalf("关系投影列被意外重置: parent=%q proj=%q owner=%q archived=%d pinned=%d", sr.String(2), sr.String(3), sr.String(4), sr.Int(5), sr.Int(6))
		}
		cRows, qerr := ro.Query(ctx, "SELECT COUNT(*) FROM drafts WHERE session_id = ?", child.ID)
		if qerr != nil {
			return qerr
		}
		if sqlitedb.RowOf(cRows.Values[0]).Int(0) != 0 {
			t.Fatal("坏分片库外隔离备份后应清理活跃 drafts 行")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	backupPath := findCorruptDraftBackup(t, tmpDir)
	if runtime.GOOS != "windows" {
		if info, serr := os.Stat(backupPath); serr != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("草稿隔离取证文件权限必须为 0600，got=%o err=%v", info.Mode().Perm(), serr)
		}
	}
	rawBak, err := os.ReadFile(backupPath)
	if err != nil {
		t.Fatal(err)
	}
	var bak corruptDraftBackup
	if err := json.Unmarshal(rawBak, &bak); err != nil {
		t.Fatalf("隔离取证文件应为合法 JSON: %v", err)
	}
	if bak.SessionID != child.ID || len(bak.Chunks) != 1 || bak.Chunks[0].N != 1 || bak.Chunks[0].Body != corruptChunk {
		t.Fatalf("隔离取证内容不匹配: %+v", bak)
	}

	// 继续在该会话写入新一轮流式草稿并清理，库外取证文件绝不可被外键级联擦除。
	if err := reopened.UpdateDraft(ctx, child.ID, DraftHead{Model: "m2"}, []llm.Content{{Type: "text", Text: "next turn"}}); err != nil {
		t.Fatalf("后续新回合 UpdateDraft 失败: %v", err)
	}
	if err := reopened.DropDraft(ctx, child.ID); err != nil {
		t.Fatalf("DropDraft 失败: %v", err)
	}
	if afterBak, err := os.ReadFile(backupPath); err != nil || string(afterBak) != string(rawBak) {
		t.Fatalf("后续新回合写删草稿不得损毁库外取证文件: err=%v", err)
	}
	if err := reopened.Close(); err != nil {
		t.Fatal(err)
	}

	// 第二次重启：不得重复插入 records，取证文件仍完好。
	reopened2, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("第二次重开会话库失败: %v", err)
	}
	defer func() { _ = reopened2.Close() }()
	recs2, err := reopened2.Records(ctx, child.ID)
	if err != nil || len(recs2) != 1 {
		t.Fatalf("二次重启不得重复插入草稿消息，got=%d err=%v", len(recs2), err)
	}
}

func TestDraftRecoveryAllCorruptChunksQuarantinesAndRecordsInterruptedStop(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "sessions.db")
	st, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatal(err)
	}
	sum, err := st.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	const corruptChunk = `[{"i":0,"type":"text","text":"truncated`
	if err := st.eng.ExecWrite(ctx, func(rw *sqlitedb.DB) error {
		_, err := rw.Transaction(ctx, []sqlitedb.Statement{
			{SQL: "INSERT INTO drafts (session_id, head, updated_at) VALUES (?, ?, ?)", Args: []any{sum.ID, `{"turnId":"turn-bad-chunk","model":"m1","timestamp":7000}`, int64(7000)}},
			{SQL: "INSERT INTO draft_chunks (session_id, n, body) VALUES (?, ?, ?)", Args: []any{sum.ID, 0, `[{"i":0,"type":"text","text":"   "}]`}},
			{SQL: "INSERT INTO draft_chunks (session_id, n, body) VALUES (?, ?, ?)", Args: []any{sum.ID, 1, corruptChunk}},
		})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("重开会话库失败: %v", err)
	}
	defer func() { _ = reopened.Close() }()

	// 即使仅剩空白健康分片与坏分片，首次重启也必须隔离取证并写入 interrupted 终态与恢复通知。
	rec, err := reopened.Context(ctx, sum.ID)
	if err != nil {
		t.Fatal(err)
	}
	if rec.Stop == nil || rec.Stop.Reason != StopReasonInterrupted {
		t.Fatalf("全坏分片首启必须记录 StopReasonInterrupted，got=%+v", rec.Stop)
	}
	if rec.PendingStopFailure == nil || rec.PendingStopFailure.TurnID != "turn-bad-chunk" {
		t.Fatalf("全坏分片首启必须写入 PendingStopFailure，got=%+v", rec.PendingStopFailure)
	}
	backupPath := findCorruptDraftBackup(t, tmpDir)
	rawBak, err := os.ReadFile(backupPath)
	if err != nil || !strings.Contains(string(rawBak), "truncated") {
		t.Fatalf("全坏分片必须落盘取证备份: path=%s err=%v", backupPath, err)
	}
}

func findCorruptDraftBackup(t *testing.T, dir string) string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "sessions.db.corrupt-draft-") && strings.HasSuffix(e.Name(), ".bak") {
			return filepath.Join(dir, e.Name())
		}
	}
	t.Fatalf("目录 %s 中未找到 sessions.db.corrupt-draft-*.bak 隔离取证文件", dir)
	return ""
}
