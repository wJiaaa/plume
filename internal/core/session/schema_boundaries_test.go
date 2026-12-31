// schema_boundaries_test.go 覆盖版本 0 三种边界、未来版本 ErrSchemaTooNew 与未 checkpoint WAL 探测/升级边界。
package session

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/plugins/sqlite"

	"plume/internal/core/llm"
	"plume/internal/infra/storage/sqlitedb"
)

func TestSchemaVersionZeroThreeBoundaries(t *testing.T) {
	ctx := context.Background()

	t.Run("fresh empty file initializes to v5", func(t *testing.T) {
		p := filepath.Join(t.TempDir(), "empty.db")
		if err := os.WriteFile(p, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		st, err := Open(ctx, p)
		if err != nil {
			t.Fatalf("空文件初始化失败：%v", err)
		}
		defer func() { _ = st.Close() }()
		assertSchemaEqualsCurrent(t, "v0-empty", inspectSchemaSnapshot(t, ctx, st))
		if _, err := os.Stat(p + ".v0.bak"); !os.IsNotExist(err) {
			t.Fatalf("全新空库不应生成 .v0.bak")
		}
	})

	t.Run("existing business tables with user_version 0 migrate without losing rows", func(t *testing.T) {
		p := filepath.Join(t.TempDir(), "v0-business.db")
		execSQLStatements(t, ctx, p, []string{
			`CREATE TABLE sessions (id TEXT PRIMARY KEY, updated_at INTEGER NOT NULL, summary TEXT NOT NULL, context TEXT)`,
			`CREATE TABLE records (id INTEGER PRIMARY KEY, session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE, seq INTEGER NOT NULL, body TEXT NOT NULL, UNIQUE (session_id, seq))`,
			`INSERT INTO sessions (id, updated_at, summary) VALUES ('v0-root', 1000, '{"id":"v0-root","title":"早期v0会话","createdAt":1000,"updatedAt":1000}')`,
			`INSERT INTO records (session_id, seq, body) VALUES ('v0-root', 0, '{"role":"user","content":[{"type":"text","text":"v0历史内容"},{"type":"image","path":"v0-pic.png"}]}')`,
			"PRAGMA user_version = 0",
		})
		st, err := Open(ctx, p)
		if err != nil {
			t.Fatalf("v0 已有业务表打开失败：%v", err)
		}
		defer func() { _ = st.Close() }()
		assertSchemaEqualsCurrent(t, "v0-business", inspectSchemaSnapshot(t, ctx, st))
		recs, err := st.Records(ctx, "v0-root")
		if err != nil || len(recs) != 1 || recs[0].Message.Text() != "v0历史内容" {
			t.Fatalf("v0 业务表记录丢失或损坏：%+v err=%v", recs, err)
		}
		refs, err := st.ReferencedMediaPaths(ctx)
		if err != nil || len(refs) != 0 {
			t.Fatalf("v7 升级不应回填历史旧路径 media_refs：%+v err=%v", refs, err)
		}
		if err := st.Append(ctx, "v0-root", llm.Message{
			Role:    llm.RoleUser,
			Content: []llm.Content{{Type: "image", Path: "v7-new-pic.png", MediaType: "image/png"}},
		}); err != nil {
			t.Fatalf("v7 升级后追加新媒体记录失败：%v", err)
		}
		refsAfter, err := st.ReferencedMediaPaths(ctx)
		if err != nil || !refsAfter["v7-new-pic.png"] {
			t.Fatalf("v7 升级后新写入记录未登记 media_refs：%+v err=%v", refsAfter, err)
		}
	})

	t.Run("non-SQLite non-empty foreign file fails without overwriting", func(t *testing.T) {
		p := filepath.Join(t.TempDir(), "foreign-text.db")
		payload := []byte("NOT-A-SQLITE-FILE: user important notes that must never be clobbered\n")
		if err := os.WriteFile(p, payload, 0o600); err != nil {
			t.Fatal(err)
		}
		beforeHash, beforeSize := fileSHA256AndSize(t, p)

		st, err := Open(ctx, p)
		if err == nil {
			_ = st.Close()
			t.Fatal("打开非 SQLite 异构文件必须返回错误")
		}
		afterHash, afterSize := fileSHA256AndSize(t, p)
		if afterHash != beforeHash || afterSize != beforeSize {
			t.Fatalf("非 SQLite 文件遭到修改：before=(%d,%x) after=(%d,%x)", beforeSize, beforeHash[:6], afterSize, afterHash[:6])
		}
	})

	t.Run("heterogeneous SQLite without sessions table preserves foreign table", func(t *testing.T) {
		// 记录并验证现行边界：当文件是合法 SQLite（user_version=0）且仅有外部表时，
		// Open 不会清空外部表，但会在同库中叠加创建 Plume 表并推进 user_version=5。
		// 这证实：若将来考虑“拒开旧库”，不能以缺少 sessions 表推定文件可覆盖或删除。
		p := filepath.Join(t.TempDir(), "foreign-sqlite.db")
		execSQLStatements(t, ctx, p, []string{
			`CREATE TABLE foreign_notes (id INTEGER PRIMARY KEY, body TEXT NOT NULL)`,
			`INSERT INTO foreign_notes (id, body) VALUES (1, 'external-data-keep')`,
			"PRAGMA user_version = 0",
		})
		st, err := Open(ctx, p)
		if err != nil {
			t.Fatalf("异构 SQLite 打开行为变化：%v", err)
		}
		defer func() { _ = st.Close() }()
		rows, err := st.eng.QueryRowsRO(ctx, "SELECT body FROM foreign_notes WHERE id = 1")
		if err != nil || len(rows.Values) != 1 || rows.Values[0][0] != "external-data-keep" {
			t.Fatalf("异构 SQLite 中的原有业务表数据不得被覆盖丢失：rows=%+v err=%v", rows, err)
		}
	})
}

func TestFutureVersionAndUncheckpointedWALProbeBoundary(t *testing.T) {
	ctx := context.Background()

	t.Run("future schema version returns ErrSchemaTooNew with byte-identical main file", func(t *testing.T) {
		p := filepath.Join(t.TempDir(), "future-v9.db")
		execSQLStatements(t, ctx, p, []string{
			"PRAGMA journal_mode = DELETE",
			`CREATE TABLE sessions (id TEXT PRIMARY KEY, updated_at INTEGER NOT NULL, summary TEXT NOT NULL)`,
			`INSERT INTO sessions (id, updated_at, summary) VALUES ('s-fut', 1000, '{"id":"s-fut"}')`,
			fmt.Sprintf("PRAGMA user_version = %d", CurrentSchemaVersion+4),
		})
		beforeHash, beforeSize := fileSHA256AndSize(t, p)

		st, err := Open(ctx, p)
		if !errors.Is(err, ErrSchemaTooNew) {
			if st != nil {
				_ = st.Close()
			}
			t.Fatalf("未来版本必须返回 ErrSchemaTooNew，got=%v", err)
		}
		afterHash, afterSize := fileSHA256AndSize(t, p)
		if afterHash != beforeHash || afterSize != beforeSize {
			t.Fatalf("未来版本拒开后主库文件发生字节变化：before=(%d,%x) after=(%d,%x)", beforeSize, beforeHash[:6], afterSize, afterHash[:6])
		}
	})

	t.Run("uncheckpointed WAL v3 probe side-effect and upgrade recovery fidelity", func(t *testing.T) {
		dir := t.TempDir()
		livePath := filepath.Join(dir, "live-v3.db")
		liveDB, err := sqlite.Open(ctx, livePath, sqlite.OpenOptions{})
		if err != nil {
			t.Fatal(err)
		}
		// 构造 v3 库并在关闭自动 checkpoint 的 WAL 连接中提交新记录，使记录停留在 -wal 中尚未刷回主库。
		for _, stmt := range []string{
			"PRAGMA foreign_keys = ON",
			"PRAGMA journal_mode = WAL",
			"PRAGMA wal_autocheckpoint = 0",
			`CREATE TABLE sessions (id TEXT PRIMARY KEY, updated_at INTEGER NOT NULL, summary TEXT NOT NULL, context TEXT)`,
			`CREATE TABLE records (id INTEGER PRIMARY KEY, session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE, seq INTEGER NOT NULL, body TEXT NOT NULL, UNIQUE (session_id, seq))`,
			`CREATE TABLE queue (id TEXT PRIMARY KEY, session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE, seq INTEGER NOT NULL, body TEXT NOT NULL, created_at INTEGER NOT NULL)`,
			`CREATE TABLE media_refs (session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE, media_path TEXT NOT NULL, PRIMARY KEY (session_id, media_path))`,
			`CREATE TABLE drafts (session_id TEXT PRIMARY KEY REFERENCES sessions(id) ON DELETE CASCADE, head TEXT NOT NULL, updated_at INTEGER NOT NULL)`,
			`CREATE TABLE draft_chunks (session_id TEXT NOT NULL REFERENCES drafts(session_id) ON DELETE CASCADE, n INTEGER NOT NULL, body TEXT NOT NULL, PRIMARY KEY (session_id, n))`,
			"PRAGMA user_version = 3",
		} {
			if _, err := liveDB.Query(ctx, stmt); err != nil {
				_ = liveDB.Close()
				t.Fatalf("构造 v3 基线失败 (%s)：%v", stmt, err)
			}
		}
		if _, err := liveDB.Query(ctx, "PRAGMA wal_checkpoint(TRUNCATE)"); err != nil {
			_ = liveDB.Close()
			t.Fatal(err)
		}
		bigText := strings.Repeat("WAL已提交未落主库记录-", 80)
		msgJSON, _ := json.Marshal(llm.Message{
			Role:    llm.RoleUser,
			Content: []llm.Content{{Type: "text", Text: bigText}},
		})
		if _, err := liveDB.Transaction(ctx, []sqlite.Statement{
			{SQL: `INSERT INTO sessions (id, updated_at, summary) VALUES ('wal-root', 2000, '{"id":"wal-root","title":"WAL主会话","createdAt":2000,"updatedAt":2000}')`},
			{SQL: `INSERT INTO sessions (id, updated_at, summary) VALUES ('wal-child', 2100, '{"id":"wal-child","title":"WAL真子","parentId":"wal-root","owner":"plume.subagents","createdAt":2100,"updatedAt":2100}')`},
			{SQL: `INSERT INTO records (session_id, seq, body) VALUES ('wal-root', 0, ?)`, Args: []any{string(msgJSON)}},
		}); err != nil {
			_ = liveDB.Close()
			t.Fatalf("写入 WAL 事务失败：%v", err)
		}

		walInfo, err := os.Stat(livePath + "-wal")
		if err != nil || walInfo.Size() == 0 {
			_ = liveDB.Close()
			t.Fatalf("预期存在非空 -wal 文件，got info=%v err=%v", walInfo, err)
		}

		cloneSnapshot := func(name string) string {
			dst := filepath.Join(dir, name)
			for _, suf := range []string{"", "-wal", "-shm"} {
				raw, rerr := os.ReadFile(livePath + suf)
				if rerr != nil {
					if suf == "" {
						t.Fatalf("读取主库失败：%v", rerr)
					}
					continue
				}
				if werr := os.WriteFile(dst+suf, raw, 0o600); werr != nil {
					t.Fatalf("写入副本 %s%s 失败：%v", dst, suf, werr)
				}
			}
			return dst
		}
		probeCopy := cloneSnapshot("probe-v3.db")
		upgradeCopy := cloneSnapshot("upgrade-v3.db")
		_ = liveDB.Close()

		// 分支 A：复现仅以默认 OpenOptions{} 探测 PRAGMA user_version 并关闭后的磁盘状态变化与数据完整性。
		beforeHash, beforeSize := fileSHA256AndSize(t, probeCopy)
		_, walBeforeErr := os.Stat(probeCopy + "-wal")
		probeDB, err := sqlite.Open(ctx, probeCopy, sqlite.OpenOptions{})
		if err != nil {
			t.Fatalf("探测打开失败：%v", err)
		}
		verRows, err := probeDB.Query(ctx, "PRAGMA user_version")
		if err != nil || len(verRows.Values) == 0 || sqlitedb.RowOf(verRows.Values[0]).Int(0) != 3 {
			_ = probeDB.Close()
			t.Fatalf("探测应读到 user_version=3，got=%+v err=%v", verRows, err)
		}
		if err := probeDB.Close(); err != nil {
			t.Fatal(err)
		}
		afterHash, afterSize := fileSHA256AndSize(t, probeCopy)
		_, walAfterErr := os.Stat(probeCopy + "-wal")
		_, shmAfterErr := os.Stat(probeCopy + "-shm")
		t.Logf("WAL probe observation: size %d -> %d, hashChanged=%v, walBeforeExists=%v, walAfterExists=%v, shmAfterExists=%v",
			beforeSize, afterSize, afterHash != beforeHash, walBeforeErr == nil, walAfterErr == nil, shmAfterErr == nil)

		verifyProbe, err := sqlite.Open(ctx, probeCopy, sqlite.OpenOptions{})
		if err != nil {
			t.Fatal(err)
		}
		recRows, err := verifyProbe.Query(ctx, "SELECT body FROM records WHERE session_id = 'wal-root' AND seq = 0")
		_ = verifyProbe.Close()
		if err != nil || len(recRows.Values) != 1 || !strings.Contains(fmt.Sprint(recRows.Values[0][0]), bigText) {
			t.Fatalf("探测关闭后 WAL 已提交记录应无损可读：rows=%+v err=%v", recRows, err)
		}

		// 分支 B：正式 Open() 升级未 checkpoint WAL 的 v3 副本 -> .v3.bak 热备与升级后 v5 库均完整保留 WAL 记录与父索引。
		upgraded, err := Open(ctx, upgradeCopy)
		if err != nil {
			t.Fatalf("正式升级带未 checkpoint WAL 的 v3 库失败：%v", err)
		}
		defer func() { _ = upgraded.Close() }()
		assertSchemaEqualsCurrent(t, "wal-v3-upgraded", inspectSchemaSnapshot(t, ctx, upgraded))
		recs, err := upgraded.Records(ctx, "wal-root")
		if err != nil || len(recs) != 1 || recs[0].Message.Text() != bigText {
			t.Fatalf("升级后主库丢失 WAL 已提交消息：%+v err=%v", recs, err)
		}
		kids, err := upgraded.ListChildren(ctx, "wal-root")
		if err != nil || len(kids) != 1 || kids[0].ID != "wal-child" {
			t.Fatalf("升级后未按 WAL 中的真子会话回填 parent_id：%+v err=%v", kids, err)
		}
		bakPath := upgradeCopy + ".v3.bak"
		bakDB, err := sqlite.Open(ctx, bakPath, sqlite.OpenOptions{})
		if err != nil {
			t.Fatalf("打开 .v3.bak 热备失败：%v", err)
		}
		bakRows, err := bakDB.Query(ctx, "SELECT body FROM records WHERE session_id = 'wal-root' AND seq = 0")
		_ = bakDB.Close()
		if err != nil || len(bakRows.Values) != 1 || !strings.Contains(fmt.Sprint(bakRows.Values[0][0]), bigText) {
			t.Fatalf(".v3.bak 热备必须包含 WAL 中已提交记录：rows=%+v err=%v", bakRows, err)
		}
	})
}

func TestVersionedMigrationDDLDecoupledFromBaselineTail(t *testing.T) {
	// 验证版本独立 DDL 切片与 BaselineDDL 精确拼接一致，确保各版本迁移不依赖开放式尾部切片。
	if len(sessionCoreDDL) != 16 || len(sessionSecondaryIndexDDL) != 2 || len(sessionV8DDL) != 6 || len(sessionV9DDL) != 3 || len(sessionV10DDL) != 1 {
		t.Fatalf("unexpected DDL segment lengths: core=%d sec=%d v8=%d v9=%d v10=%d",
			len(sessionCoreDDL), len(sessionSecondaryIndexDDL), len(sessionV8DDL), len(sessionV9DDL), len(sessionV10DDL))
	}
	wantTotal := len(sessionCoreDDL) + len(sessionSecondaryIndexDDL) + len(sessionV8DDL) + len(sessionV9DDL) + len(sessionV10DDL)
	if len(sessionBaselineDDL) != wantTotal {
		t.Fatalf("sessionBaselineDDL len=%d want=%d", len(sessionBaselineDDL), wantTotal)
	}

	// 模拟未来版本向 sessionBaselineDDL 末尾追加 v10 表，验证 migrateV8ToV9 仍只执行 sessionV9DDL，绝不静默多建 v10 表。
	origBaseline := sessionBaselineDDL
	sessionBaselineDDL = append(append([]string(nil), origBaseline...), `CREATE TABLE IF NOT EXISTS future_v10_probe (id INTEGER PRIMARY KEY)`)
	t.Cleanup(func() { sessionBaselineDDL = origBaseline })

	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "v8-isolated-migrate.db")
	v8Stmts := append([]string(nil), origBaseline[:24]...)
	execSQLStatements(t, ctx, dbPath, v8Stmts)

	rw, err := sqlite.Open(ctx, dbPath, sqlite.OpenOptions{})
	if err != nil {
		t.Fatalf("open v8 fixture: %v", err)
	}
	defer func() { _ = rw.Close() }()
	if err := rw.TransactionFunc(ctx, func(tx *sqlite.Tx) error {
		return migrateV8ToV9(ctx, tx)
	}); err != nil {
		t.Fatalf("migrateV8ToV9 failed: %v", err)
	}
	rows, err := rw.Query(ctx, "SELECT name FROM sqlite_master WHERE type = 'table' AND name IN ('trace_events', 'future_v10_probe') ORDER BY name")
	if err != nil {
		t.Fatalf("query sqlite_master: %v", err)
	}
	if len(rows.Values) != 1 || sqlitedb.RowOf(rows.Values[0]).String(0) != "trace_events" {
		t.Fatalf("migrateV8ToV9 must create only trace_events even when baseline tail grows, got=%+v", rows.Values)
	}

	// 验证 migrateV6ToV7 也彻底与 sessionBaselineDDL 顺序解耦：即便清空 sessionBaselineDDL，仍按独立命名常量重建 v7 media_refs 与索引。
	sessionBaselineDDL = nil
	v6Path := filepath.Join(t.TempDir(), "v6-isolated-migrate.db")
	v6RW, err := sqlite.Open(ctx, v6Path, sqlite.OpenOptions{})
	if err != nil {
		t.Fatalf("open v6 fixture: %v", err)
	}
	defer func() { _ = v6RW.Close() }()
	if _, err := v6RW.Query(ctx, `CREATE TABLE media_refs (session_id TEXT, media_path TEXT)`); err != nil {
		t.Fatalf("seed legacy media_refs: %v", err)
	}
	if err := v6RW.TransactionFunc(ctx, func(tx *sqlite.Tx) error {
		return migrateV6ToV7(ctx, tx)
	}); err != nil {
		t.Fatalf("migrateV6ToV7 failed when sessionBaselineDDL is cleared: %v", err)
	}
	var hasScope bool
	err = v6RW.TransactionFunc(ctx, func(tx *sqlite.Tx) error {
		var cerr error
		hasScope, cerr = sqlitedb.TableHasColumnTx(ctx, tx, "media_refs", "scope")
		return cerr
	})
	if err != nil || !hasScope {
		t.Fatalf("expected v7 media_refs(scope) after migrateV6ToV7, hasScope=%v err=%v", hasScope, err)
	}
	idxRows, err := v6RW.Query(ctx, "SELECT name FROM sqlite_master WHERE type = 'index' AND tbl_name = 'media_refs' AND name LIKE 'idx_media_refs_%' ORDER BY name")
	if err != nil || len(idxRows.Values) != 2 {
		t.Fatalf("expected 2 v7 media_refs indexes, rows=%+v err=%v", idxRows, err)
	}
}

func TestSessionV4MigrationRollbackOnBackfillFailure(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "v3-rollback.db")

	execSQLStatements(t, ctx, dbPath, []string{
		`CREATE TABLE sessions (id TEXT PRIMARY KEY, updated_at INTEGER NOT NULL, summary TEXT NOT NULL, context TEXT)`,
		`CREATE TABLE records (id INTEGER PRIMARY KEY, session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE, seq INTEGER NOT NULL, body TEXT NOT NULL, UNIQUE (session_id, seq))`,
		`CREATE TABLE queue (id TEXT PRIMARY KEY, session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE, seq INTEGER NOT NULL, body TEXT NOT NULL, created_at INTEGER NOT NULL)`,
		`CREATE TABLE media_refs (session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE, media_path TEXT NOT NULL, PRIMARY KEY (session_id, media_path))`,
		`CREATE TABLE drafts (session_id TEXT PRIMARY KEY REFERENCES sessions(id) ON DELETE CASCADE, head TEXT NOT NULL, updated_at INTEGER NOT NULL)`,
		`CREATE TABLE draft_chunks (session_id TEXT NOT NULL REFERENCES drafts(session_id) ON DELETE CASCADE, n INTEGER NOT NULL, body TEXT NOT NULL, PRIMARY KEY (session_id, n))`,
		`INSERT INTO sessions (id, updated_at, summary) VALUES ('s-root', 1000, '{"id":"s-root","title":"根会话","createdAt":1000,"updatedAt":1000}')`,
		`INSERT INTO sessions (id, updated_at, summary) VALUES ('s-child-ok', 1100, '{"id":"s-child-ok","title":"正常子会话","parentId":"s-root","owner":"plume.subagents","createdAt":1100,"updatedAt":1100}')`,
		`INSERT INTO sessions (id, updated_at, summary) VALUES ('s-child-fail', 1200, '{"id":"s-child-fail","title":"触发回滚子会话","parentId":"s-root","owner":"plume.subagents","createdAt":1200,"updatedAt":1200}')`,
		`CREATE TRIGGER fail_v4_backfill BEFORE UPDATE ON sessions WHEN NEW.id = 's-child-fail' BEGIN SELECT RAISE(ABORT, 'simulated v4 backfill failure'); END`,
		`PRAGMA user_version = 3`,
	})

	if st, err := Open(ctx, dbPath); err == nil {
		_ = st.Close()
		t.Fatal("expected v4 migration to fail on simulated backfill trigger")
	}

	probe, err := sqlite.Open(ctx, dbPath, sqlite.OpenOptions{ReadOnly: true})
	if err != nil {
		t.Fatalf("open db after failed v4 migration: %v", err)
	}
	verRows, err := probe.Query(ctx, "PRAGMA user_version")
	if err != nil || len(verRows.Values) == 0 || sqlitedb.RowOf(verRows.Values[0]).Int(0) != 3 {
		_ = probe.Close()
		t.Fatalf("user_version after failed v4 = %+v err=%v, want 3", verRows.Values, err)
	}
	var hasParent bool
	err = probe.TransactionFunc(ctx, func(tx *sqlite.Tx) error {
		var cerr error
		hasParent, cerr = sqlitedb.TableHasColumnTx(ctx, tx, "sessions", "parent_id")
		return cerr
	})
	if err != nil || hasParent {
		_ = probe.Close()
		t.Fatalf("ALTER TABLE parent_id must be rolled back on backfill error: hasParent=%v err=%v", hasParent, err)
	}
	idxRows, err := probe.Query(ctx, `SELECT name FROM sqlite_master WHERE type = 'index' AND name = 'idx_sessions_parent'`)
	_ = probe.Close()
	if err != nil || len(idxRows.Values) != 0 {
		t.Fatalf("idx_sessions_parent must be rolled back on backfill error: rows=%+v err=%v", idxRows.Values, err)
	}

	// 移除故障触发器后重试 Open，应完整从 v3 升级至当前版本且两行子会话均完成回填。
	execSQLStatements(t, ctx, dbPath, []string{`DROP TRIGGER fail_v4_backfill`})
	st, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("retry Open after clearing v4 trigger failed: %v", err)
	}
	defer func() { _ = st.Close() }()
	if ver, err := st.SchemaVersion(ctx); err != nil || ver != CurrentSchemaVersion {
		t.Fatalf("retried SchemaVersion = %d err=%v, want %d", ver, err, CurrentSchemaVersion)
	}
	kids, err := st.ListChildren(ctx, "s-root")
	if err != nil || len(kids) != 2 {
		t.Fatalf("expected 2 backfilled child sessions after retry, got=%+v err=%v", kids, err)
	}
}
