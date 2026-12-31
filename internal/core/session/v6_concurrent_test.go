// v6_concurrent_test.go 覆盖 C1-5 Schema v1→v6 全阶梯迁移（含热备与 4 投影列回填）、
// 写路径投影列实时同步及 C1-6 10 会话并发流式写草稿/追加记录 + 高频无锁 RO 读压测。
package session

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"

	"plume/internal/core/llm"
	"plume/internal/infra/storage/sqlitedb"
)

func TestSchemaV1ThroughV5ToV6MigrationAndProjectionSync(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()

	// 1. 构造真实 v1 旧库（仅含 sessions + records，带 projectId/owner/archived/pinned/parentId 完整历史 JSON），
	// 验证一次 Open 完成 v1→v6 全阶梯迁移、自动生成 .v1.bak 热备、零丢数据并完整回填全部 5 个关系投影列。
	v1Path := filepath.Join(tmp, "v1-full-ladder.db")
	execSQLStatements(t, ctx, v1Path, []string{
		`CREATE TABLE sessions (id TEXT PRIMARY KEY, updated_at INTEGER NOT NULL, summary TEXT NOT NULL, context TEXT)`,
		`CREATE TABLE records (id INTEGER PRIMARY KEY, session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE, seq INTEGER NOT NULL, body TEXT NOT NULL, UNIQUE (session_id, seq))`,
		`INSERT INTO sessions (id, updated_at, summary) VALUES ('s-root', 3000, '{"id":"s-root","title":"主会话","projectId":"proj-alpha","pinned":true,"archived":false,"createdAt":1000,"updatedAt":3000}')`,
		`INSERT INTO sessions (id, updated_at, summary) VALUES ('s-child', 3100, '{"id":"s-child","title":"子代理","parentId":"s-root","owner":"plume.subagents","projectId":"proj-alpha","archived":true,"pinned":true,"createdAt":1100,"updatedAt":3100}')`,
		`INSERT INTO records (session_id, seq, body) VALUES ('s-root', 0, '{"role":"user","content":[{"type":"text","text":"v1历史正文"},{"type":"image","path":"v1-photo.png"}]}')`,
		`PRAGMA user_version = 1`,
	})

	stV1, err := Open(ctx, v1Path)
	if err != nil {
		t.Fatalf("v1 -> v6 全阶梯迁移失败：%v", err)
	}
	defer func() { _ = stV1.Close() }()

	assertSchemaEqualsCurrent(t, "ladder-v1-to-v6", inspectSchemaSnapshot(t, ctx, stV1))
	if _, err := os.Stat(v1Path + ".v1.bak"); err != nil {
		t.Fatalf("v1 升级前应生成 .v1.bak 热备：%v", err)
	}
	if !stV1.eng.HasSeparateReadOnly() {
		t.Fatal("磁盘库应启用独立只读 WAL 连接")
	}

	assertProjectionCols(t, ctx, stV1, "s-root", "", "proj-alpha", "", 0, 1)
	assertProjectionCols(t, ctx, stV1, "s-child", "s-root", "proj-alpha", "plume.subagents", 1, 1)

	recs, err := stV1.Records(ctx, "s-root")
	if err != nil || len(recs) != 1 || recs[0].Message.Text() != "v1历史正文" {
		t.Fatalf("v1 历史记录丢失或损坏：%+v err=%v", recs, err)
	}
	if err := stV1.RecordMediaRef(ctx, "s-root", "v7-photo.png", "image/png"); err != nil {
		t.Fatalf("v7 media_refs 写入失败：%v", err)
	}
	refs, err := stV1.ReferencedMediaPaths(ctx)
	if err != nil || !refs["v7-photo.png"] {
		t.Fatalf("v7 media_refs 读取失败：%+v err=%v", refs, err)
	}

	// 2. 构造真实 v5 旧库（无 v6 4 列与 2 复合索引），验证 migrateV5ToV6 幂等升级、生成 .v5.bak 并精准回填投影列。
	v5Path := filepath.Join(tmp, "v5-upgrade.db")
	v5Stmts := []string{
		`CREATE TABLE sessions (id TEXT PRIMARY KEY, updated_at INTEGER NOT NULL, summary TEXT NOT NULL, context TEXT, parent_id TEXT NOT NULL DEFAULT '')`,
		`CREATE INDEX IF NOT EXISTS idx_sessions_parent ON sessions(parent_id)`,
		sessionBaselineDDL[4],
		sessionBaselineDDL[5],
		sessionBaselineDDL[6],
		sessionBaselineDDL[7],
		sessionBaselineDDL[8],
		sessionBaselineDDL[9],
		sessionBaselineDDL[10],
		sessionBaselineDDL[11],
		sessionBaselineDDL[12],
		sessionBaselineDDL[13],
		sessionBaselineDDL[14],
		`INSERT INTO sessions (id, updated_at, summary, parent_id) VALUES ('s-v5-a', 5000, '{"id":"s-v5-a","title":"V5置顶归档","projectId":"proj-beta","owner":"plume.bots","archived":true,"pinned":true,"createdAt":4000,"updatedAt":5000}', '')`,
		`INSERT INTO sessions (id, updated_at, summary, parent_id) VALUES ('s-v5-b', 5100, '{"id":"s-v5-b","title":"V5活跃","projectId":"proj-beta","createdAt":4100,"updatedAt":5100}', '')`,
		`PRAGMA user_version = 5`,
	}
	execSQLStatements(t, ctx, v5Path, v5Stmts)

	stV5, err := Open(ctx, v5Path)
	if err != nil {
		t.Fatalf("v5 -> v6 迁移失败：%v", err)
	}
	defer func() { _ = stV5.Close() }()

	assertSchemaEqualsCurrent(t, "migrated-v5-to-v6", inspectSchemaSnapshot(t, ctx, stV5))
	if _, err := os.Stat(v5Path + ".v5.bak"); err != nil {
		t.Fatalf("v5 升级前应生成 .v5.bak 热备：%v", err)
	}
	assertProjectionCols(t, ctx, stV5, "s-v5-a", "", "proj-beta", "plume.bots", 1, 1)
	assertProjectionCols(t, ctx, stV5, "s-v5-b", "", "proj-beta", "", 0, 0)

	// 3. 验证写路径（CreateWithOptions / MoveToProject / SetPinned / SetArchived / DeleteAllArchived）实时同步 4 个投影列。
	created, err := stV5.CreateWithOptions(ctx, CreateOptions{
		ProjectID: "proj-gamma",
		Owner:     "plume.worker",
		Title:     "实时投影校验",
	})
	if err != nil {
		t.Fatal(err)
	}
	assertProjectionCols(t, ctx, stV5, created.ID, "", "proj-gamma", "plume.worker", 0, 0)

	if _, err := stV5.MoveToProject(ctx, created.ID, "proj-delta", "/tmp/work"); err != nil {
		t.Fatal(err)
	}
	if _, err := stV5.SetPinned(ctx, created.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := stV5.SetArchived(ctx, created.ID, true); err != nil {
		t.Fatal(err)
	}
	assertProjectionCols(t, ctx, stV5, created.ID, "", "proj-delta", "plume.worker", 1, 1)

	deletedArchived, err := stV5.DeleteAllArchived(ctx)
	if err != nil {
		t.Fatalf("DeleteAllArchived 失败：%v", err)
	}
	if len(deletedArchived) != 2 {
		t.Fatalf("应清理 2 条已归档会话，got=%v", deletedArchived)
	}

	// 4. 验证未来版本（CurrentSchemaVersion+1）仍返回 ErrSchemaTooNew 且磁盘零字节改动。
	futureVer := CurrentSchemaVersion + 1
	futurePath := filepath.Join(tmp, fmt.Sprintf("future-v%d.db", futureVer))
	execSQLStatements(t, ctx, futurePath, []string{
		"PRAGMA journal_mode = DELETE",
		`CREATE TABLE sessions (id TEXT PRIMARY KEY, updated_at INTEGER NOT NULL, summary TEXT NOT NULL)`,
		fmt.Sprintf(`PRAGMA user_version = %d`, futureVer),
	})
	beforeHash, beforeSize := fileSHA256AndSize(t, futurePath)
	futStore, err := Open(ctx, futurePath)
	if !errors.Is(err, ErrSchemaTooNew) {
		if futStore != nil {
			_ = futStore.Close()
		}
		t.Fatalf("未来版本必须返回 ErrSchemaTooNew，got=%v", err)
	}
	afterHash, afterSize := fileSHA256AndSize(t, futurePath)
	if afterHash != beforeHash || afterSize != beforeSize {
		t.Fatalf("未来版本库字节发生意外改动")
	}
}

func TestTenSessionsConcurrentDraftWritesAndLockFreeROReads(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "concurrent-10-sessions.db")

	store, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("Open 失败：%v", err)
	}
	defer func() { _ = store.Close() }()

	if !store.eng.HasSeparateReadOnly() {
		t.Fatal("磁盘会话库必须启用独立 WAL 只读句柄")
	}

	const sessionCount = 10
	const turnsPerSession = 12
	sessionIDs := make([]string, sessionCount)
	for i := 0; i < sessionCount; i++ {
		s, err := store.CreateWithOptions(ctx, CreateOptions{
			ProjectID: fmt.Sprintf("proj-%d", i%3),
			Title:     fmt.Sprintf("并发会话-%02d", i),
		})
		if err != nil {
			t.Fatalf("Create session %d: %v", i, err)
		}
		sessionIDs[i] = s.ID
	}

	// 确定性验证：写锁被占用时，List / Get / Records 经独立 RO 句柄立即可读、不被写锁阻塞。
	inWrite := make(chan struct{})
	releaseWrite := make(chan struct{})
	holdErrCh := make(chan error, 1)
	go func() {
		holdErrCh <- store.eng.ExecWrite(ctx, func(rw *sqlitedb.DB) error {
			close(inWrite)
			<-releaseWrite
			return nil
		})
	}()
	<-inWrite
	if list, err := store.List(ctx); err != nil || len(list) != sessionCount {
		close(releaseWrite)
		t.Fatalf("写锁占用期 List 无锁 RO 读失败：len=%d err=%v", len(list), err)
	}
	if _, err := store.Get(ctx, sessionIDs[0]); err != nil {
		close(releaseWrite)
		t.Fatalf("写锁占用期 Get 无锁 RO 读失败：%v", err)
	}
	if _, err := store.Records(ctx, sessionIDs[0]); err != nil {
		close(releaseWrite)
		t.Fatalf("写锁占用期 Records 无锁 RO 读失败：%v", err)
	}
	close(releaseWrite)
	if herr := <-holdErrCh; herr != nil {
		t.Fatalf("hold write lock failed: %v", herr)
	}

	// 10 个并发写协程（流式草稿更新 + 追加正式消息 + 更新属性）与 6 个高频只读协程并发跑满，验证零 SQLITE_BUSY 与零竞态。
	var (
		writersDone atomic.Bool
		readOps     atomic.Int64
		wg          sync.WaitGroup
		readWG      sync.WaitGroup
		errCh       = make(chan error, 64)
	)

	reportErr := func(err error) {
		select {
		case errCh <- err:
		default:
		}
	}

	for r := 0; r < 6; r++ {
		readWG.Add(1)
		go func(readerID int) {
			defer readWG.Done()
			iter := 0
			for !writersDone.Load() || iter < 20 {
				sid := sessionIDs[(readerID+iter)%sessionCount]
				if list, err := store.List(ctx); err != nil || len(list) != sessionCount {
					reportErr(fmt.Errorf("reader %d List failed: len=%d err=%w", readerID, len(list), err))
					return
				}
				if _, err := store.Get(ctx, sid); err != nil {
					reportErr(fmt.Errorf("reader %d Get(%s) failed: %w", readerID, sid, err))
					return
				}
				if _, err := store.Records(ctx, sid); err != nil {
					reportErr(fmt.Errorf("reader %d Records(%s) failed: %w", readerID, sid, err))
					return
				}
				readOps.Add(3)
				iter++
			}
		}(r)
	}

	for i := 0; i < sessionCount; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			sid := sessionIDs[idx]
			head := DraftHead{Model: "gpt-5", Provider: "openai"}
			for step := 0; step < turnsPerSession; step++ {
				if err := store.AppendDraftDelta(ctx, sid, head, "thinking", fmt.Sprintf("s%d-t%d-think", idx, step)); err != nil {
					reportErr(fmt.Errorf("session %d step %d AppendDraftDelta(think-1): %w", idx, step, err))
					return
				}
				if err := store.AppendDraftDelta(ctx, sid, head, "text", fmt.Sprintf("s%d-t%d-chunk-1", idx, step)); err != nil {
					reportErr(fmt.Errorf("session %d step %d AppendDraftDelta(text-1): %w", idx, step, err))
					return
				}
				if err := store.AppendDraftDelta(ctx, sid, head, "thinking", "-more"); err != nil {
					reportErr(fmt.Errorf("session %d step %d AppendDraftDelta(think-2): %w", idx, step, err))
					return
				}
				if err := store.AppendDraftDelta(ctx, sid, head, "text", "-chunk-2"); err != nil {
					reportErr(fmt.Errorf("session %d step %d AppendDraftDelta(text-2): %w", idx, step, err))
					return
				}
				if err := store.FlushDraft(ctx, sid); err != nil {
					reportErr(fmt.Errorf("session %d step %d FlushDraft: %w", idx, step, err))
					return
				}
				if _, err := store.AppendRecords(ctx, sid, []Record{
					{Message: llm.Message{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: fmt.Sprintf("u-%d-%d", idx, step)}}}},
					{Message: llm.Message{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: fmt.Sprintf("a-%d-%d", idx, step)}}}},
				}); err != nil {
					reportErr(fmt.Errorf("session %d step %d AppendRecords: %w", idx, step, err))
					return
				}
			}
		}(i)
	}

	wg.Wait()
	writersDone.Store(true)
	readWG.Wait()
	close(errCh)

	for err := range errCh {
		t.Fatal(err)
	}

	for i, sid := range sessionIDs {
		recs, err := store.Records(ctx, sid)
		if err != nil {
			t.Fatalf("final Records(%d): %v", i, err)
		}
		if len(recs) != turnsPerSession*2 {
			t.Fatalf("session %d records = %d, want %d", i, len(recs), turnsPerSession*2)
		}
	}
	t.Logf("10-session concurrent stress passed: %d lock-free RO reads with 0 SQLITE_BUSY", readOps.Load())
}

func assertProjectionCols(t *testing.T, ctx context.Context, st *Store, id, wantParent, wantProject, wantOwner string, wantArchived, wantPinned int) {
	t.Helper()
	row, ok, err := st.eng.QueryRowRO(
		ctx,
		"SELECT parent_id, project_id, owner, archived, pinned FROM sessions WHERE id = ?",
		id,
	)
	if err != nil || !ok {
		t.Fatalf("查询会话 %s 投影列失败：ok=%v err=%v", id, ok, err)
	}
	if row.String(0) != wantParent ||
		row.String(1) != wantProject ||
		row.String(2) != wantOwner ||
		row.Int(3) != wantArchived ||
		row.Int(4) != wantPinned {
		t.Fatalf(
			"会话 %s 投影列不符：got=(parent=%q,project=%q,owner=%q,archived=%d,pinned=%d) want=(%q,%q,%q,%d,%d)",
			id, row.String(0), row.String(1), row.String(2), row.Int(3), row.Int(4),
			wantParent, wantProject, wantOwner, wantArchived, wantPinned,
		)
	}
}
