// single_file_and_schema_test.go 验证单文件 WAL 关库保护、checkpointComplete 闭失败判定与 SchemaSpec 迁移版本一致性。
package sqlitedb

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/plugins/sqlite"
)

func TestCheckpointCompleteRequiresFullResultRow(t *testing.T) {
	cases := []struct {
		name string
		rows [][]any
		want bool
	}{
		{name: "nil rows fail closed", rows: nil, want: false},
		{name: "empty rows fail closed", rows: [][]any{}, want: false},
		{name: "short row fail closed", rows: [][]any{{int64(0), int64(0)}}, want: false},
		{name: "busy checkpoint fails", rows: [][]any{{int64(1), int64(4), int64(4)}}, want: false},
		{name: "partial checkpoint fails", rows: [][]any{{int64(0), int64(4), int64(2)}}, want: false},
		{name: "complete wal checkpoint succeeds", rows: [][]any{{int64(0), int64(4), int64(4)}}, want: true},
		{name: "non-wal mode sentinel succeeds", rows: [][]any{{int64(0), int64(-1), int64(-1)}}, want: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := checkpointComplete(tc.rows); got != tc.want {
				t.Fatalf("checkpointComplete(%v) = %v, want %v", tc.rows, got, tc.want)
			}
		})
	}
}

func TestCloseAsSingleFilePreservesWALWhenCheckpointBlocked(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "blocked-single.db")

	eng, err := Open(ctx, Config{
		Path:                        dbPath,
		BusyTimeout:                 40 * time.Millisecond,
		WALCheckpointThresholdBytes: -1,
		ExtraPragmas:                []string{"PRAGMA wal_autocheckpoint = 0"},
		Schema: SchemaSpec{
			CurrentVersion: 1,
			BaselineDDL:    []string{`CREATE TABLE notes (id INTEGER PRIMARY KEY, body TEXT NOT NULL)`},
		},
	})
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	if _, err := eng.Tx(ctx, []sqlite.Statement{{
		SQL:  `INSERT INTO notes(id, body) VALUES (1, 'initial')`,
		Args: nil,
	}}); err != nil {
		t.Fatalf("seed row 1 failed: %v", err)
	}

	// 写入只存在于 -wal 中的第二行，随后由另一连接持住事务阻塞 WAL TRUNCATE checkpoint。
	if _, err := eng.Tx(ctx, []sqlite.Statement{{
		SQL:  `INSERT INTO notes(id, body) VALUES (2, 'wal-only-committed-row')`,
		Args: nil,
	}}); err != nil {
		_ = eng.Close()
		t.Fatalf("insert row 2 failed: %v", err)
	}
	walInfo, err := os.Stat(dbPath + "-wal")
	if err != nil || walInfo.Size() == 0 {
		_ = eng.Close()
		t.Fatalf("expected non-empty -wal before CloseAsSingleFile, info=%v err=%v", walInfo, err)
	}

	blocker, err := sqlite.Open(ctx, dbPath, sqlite.OpenOptions{BusyTimeout: 40 * time.Millisecond})
	if err != nil {
		_ = eng.Close()
		t.Fatalf("open blocking connection failed: %v", err)
	}
	holding := make(chan struct{})
	release := make(chan struct{})
	blockerDone := make(chan error, 1)
	go func() {
		blockerDone <- blocker.TransactionFunc(ctx, func(tx *sqlite.Tx) error {
			if _, qerr := tx.Query("SELECT COUNT(*) FROM notes"); qerr != nil {
				return qerr
			}
			close(holding)
			<-release
			return nil
		})
	}()
	<-holding

	closeErr := eng.CloseAsSingleFile(ctx)
	// 必须在释放最后一个 SQLite 连接（blocker）之前核查 -wal：正常关闭最后一个连接会由 SQLite 自动刷盘清理 -wal。
	_, walStatWhileBlocked := os.Stat(dbPath + "-wal")
	close(release)
	blockerErr := <-blockerDone
	_ = blocker.Close()
	if blockerErr != nil {
		t.Fatalf("blocking transaction failed unexpectedly: %v", blockerErr)
	}
	if closeErr == nil {
		t.Fatal("CloseAsSingleFile must return an error when WAL checkpoint is blocked by an active connection")
	}
	if walStatWhileBlocked != nil {
		t.Fatalf("CloseAsSingleFile must NOT delete -wal when checkpoint fails: %v", walStatWhileBlocked)
	}

	// 重开数据库，确认未 checkpoint 的第二行完整可读。

	reopened, err := Open(ctx, Config{
		Path: dbPath,
		Schema: SchemaSpec{
			CurrentVersion: 1,
			BaselineDDL:    []string{`CREATE TABLE notes (id INTEGER PRIMARY KEY, body TEXT NOT NULL)`},
		},
	})
	if err != nil {
		t.Fatalf("reopen after failed CloseAsSingleFile failed: %v", err)
	}
	row, ok, err := reopened.QueryRowRO(ctx, `SELECT body FROM notes WHERE id = 2`)
	if err != nil || !ok || row.String(0) != "wal-only-committed-row" {
		_ = reopened.Close()
		t.Fatalf("uncheckpointed WAL row lost: ok=%v err=%v row=%v", ok, err, row)
	}

	// 无阻塞读连接时 CloseAsSingleFile 正常切回 DELETE 模式并清理 -wal/-shm。
	if err := reopened.CloseAsSingleFile(ctx); err != nil {
		t.Fatalf("clean CloseAsSingleFile failed: %v", err)
	}
	for _, suf := range []string{"-wal", "-shm"} {
		if _, statErr := os.Stat(dbPath + suf); !os.IsNotExist(statErr) {
			t.Fatalf("expected %s removed after clean CloseAsSingleFile, stat err=%v", dbPath+suf, statErr)
		}
	}
	verifyDB, err := sqlite.Open(ctx, dbPath, sqlite.OpenOptions{ReadOnly: true})
	if err != nil {
		t.Fatalf("open single-file db failed: %v", err)
	}
	defer func() { _ = verifyDB.Close() }()
	jmRows, err := verifyDB.Query(ctx, "PRAGMA journal_mode")
	if err != nil || len(jmRows.Values) == 0 || !strings.EqualFold(RowOf(jmRows.Values[0]).String(0), "delete") {
		t.Fatalf("single-file journal_mode = %+v err=%v, want delete", jmRows.Values, err)
	}
	cntRows, err := verifyDB.Query(ctx, "SELECT COUNT(*) FROM notes")
	if err != nil || len(cntRows.Values) == 0 || RowOf(cntRows.Values[0]).Int(0) != 2 {
		t.Fatalf("single-file row count mismatch: rows=%+v err=%v", cntRows.Values, err)
	}
}

func TestValidateSchemaSpecRejectsMigrationVersionMismatch(t *testing.T) {
	ctx := context.Background()
	noop := func(context.Context, *sqlite.Tx) error { return nil }

	_, err := Open(ctx, Config{
		Path: filepath.Join(t.TempDir(), "mismatch.db"),
		Schema: SchemaSpec{
			CurrentVersion: 4,
			BaselineDDL:    []string{`CREATE TABLE t (id INTEGER PRIMARY KEY)`},
			Migrations: []MigrationStep{
				{ToVersion: 2, Apply: noop},
				{ToVersion: 3, Apply: noop},
			},
		},
	})
	if !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("expected ErrInvalidConfig when last migration ToVersion != CurrentVersion, got %v", err)
	}

	// 末步 ToVersion == CurrentVersion 与无迁移基线库均合法。
	okEng, err := Open(ctx, Config{
		Path: ":memory:",
		Schema: SchemaSpec{
			CurrentVersion: 3,
			BaselineDDL:    []string{`CREATE TABLE t (id INTEGER PRIMARY KEY)`},
			Migrations: []MigrationStep{
				{ToVersion: 2, Apply: noop},
				{ToVersion: 3, Apply: noop},
			},
		},
	})
	if err != nil {
		t.Fatalf("matching last migration ToVersion should succeed: %v", err)
	}
	_ = okEng.Close()

	// 校验 SchemaTooNewError 透传真实磁盘版本号且满足 errors.Is(..., ErrSchemaTooNew)。
	futurePath := filepath.Join(t.TempDir(), "future-ver.db")
	seedRawSQLite(t, ctx, futurePath, []string{
		"PRAGMA journal_mode = DELETE",
		"PRAGMA user_version = 12",
	})
	_, err = Open(ctx, Config{
		Path: futurePath,
		Schema: SchemaSpec{
			CurrentVersion: 5,
			BaselineDDL:    []string{`CREATE TABLE t (id INTEGER PRIMARY KEY)`},
		},
	})
	if !errors.Is(err, ErrSchemaTooNew) {
		t.Fatalf("expected ErrSchemaTooNew, got %v", err)
	}
	var tooNew *SchemaTooNewError
	if !errors.As(err, &tooNew) || tooNew.DiskVersion != 12 || tooNew.SupportedVersion != 5 {
		t.Fatalf("expected SchemaTooNewError(12, 5), got %+v (err=%v)", tooNew, err)
	}
}

func TestMigrationRollbackOnErrorPreservesSchemaAndVersion(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "atomic-migrate.db")

	seedRawSQLite(t, ctx, dbPath, []string{
		`CREATE TABLE notes (id INTEGER PRIMARY KEY, body TEXT NOT NULL)`,
		`INSERT INTO notes(id, body) VALUES (1, 'v1-body')`,
		`PRAGMA user_version = 1`,
	})

	failV3 := true
	cfg := Config{
		Path: dbPath,
		Schema: SchemaSpec{
			CurrentVersion: 3,
			BaselineDDL: []string{
				`CREATE TABLE notes (id INTEGER PRIMARY KEY, body TEXT NOT NULL, tag TEXT NOT NULL DEFAULT '', score INTEGER NOT NULL DEFAULT 0)`,
				`CREATE TABLE audit_log (id INTEGER PRIMARY KEY, note_id INTEGER NOT NULL)`,
			},
			Migrations: []MigrationStep{
				{
					ToVersion: 2,
					Apply: func(ctx context.Context, tx *sqlite.Tx) error {
						if _, err := tx.Execute(`ALTER TABLE notes ADD COLUMN tag TEXT NOT NULL DEFAULT 'v2-tag'`); err != nil {
							return err
						}
						return nil
					},
				},
				{
					ToVersion: 3,
					Apply: func(ctx context.Context, tx *sqlite.Tx) error {
						if _, err := tx.Execute(`CREATE TABLE audit_log (id INTEGER PRIMARY KEY, note_id INTEGER NOT NULL)`); err != nil {
							return err
						}
						if _, err := tx.Execute(`ALTER TABLE notes ADD COLUMN score INTEGER NOT NULL DEFAULT 7`); err != nil {
							return err
						}
						if _, err := tx.Execute(`UPDATE notes SET body = 'v3-partial' WHERE id = 1`); err != nil {
							return err
						}
						if failV3 {
							_, err := tx.Execute(`CREATE TABLE broken_ddl (id INVALID SYNTAX ???)`)
							return err
						}
						return nil
					},
				},
			},
		},
	}

	if eng, err := Open(ctx, cfg); err == nil {
		_ = eng.Close()
		t.Fatal("expected v3 migration failure")
	}

	// 验证磁盘状态精确停留在已提交的 v2，v3 中途创建的表、新增列、行改写及版本号均完整回滚。
	probe, err := sqlite.Open(ctx, dbPath, sqlite.OpenOptions{ReadOnly: true})
	if err != nil {
		t.Fatalf("open db after failed v3 migration: %v", err)
	}
	ver, err := readUserVersion(ctx, probe)
	if err != nil || ver != 2 {
		_ = probe.Close()
		t.Fatalf("user_version after failed v3 = %d err=%v, want 2", ver, err)
	}
	var hasTag, hasScore bool
	err = probe.TransactionFunc(ctx, func(tx *sqlite.Tx) error {
		var cerr error
		if hasTag, cerr = TableHasColumnTx(ctx, tx, "notes", "tag"); cerr != nil {
			return cerr
		}
		hasScore, cerr = TableHasColumnTx(ctx, tx, "notes", "score")
		return cerr
	})
	if err != nil || !hasTag {
		_ = probe.Close()
		t.Fatalf("v2 column tag must remain committed: hasTag=%v err=%v", hasTag, err)
	}
	if hasScore {
		_ = probe.Close()
		t.Fatalf("v3 column score must be rolled back: hasScore=%v err=%v", hasScore, err)
	}
	auditRows, err := probe.Query(ctx, `SELECT name FROM sqlite_master WHERE type = 'table' AND name = 'audit_log'`)
	if err != nil || len(auditRows.Values) != 0 {
		_ = probe.Close()
		t.Fatalf("v3 table audit_log must be rolled back: rows=%+v err=%v", auditRows.Values, err)
	}
	bodyRows, err := probe.Query(ctx, `SELECT body, tag FROM notes WHERE id = 1`)
	_ = probe.Close()
	if err != nil || len(bodyRows.Values) != 1 || RowOf(bodyRows.Values[0]).String(0) != "v1-body" || RowOf(bodyRows.Values[0]).String(1) != "v2-tag" {
		t.Fatalf("v3 partial row mutation must be rolled back: rows=%+v err=%v", bodyRows.Values, err)
	}

	// 修复 v3 后重试 Open，应从 v2 续跑 v3 并完整收敛至 v3。
	failV3 = false
	eng, err := Open(ctx, cfg)
	if err != nil {
		t.Fatalf("retry migration v2->v3 failed: %v", err)
	}
	defer func() { _ = eng.Close() }()
	if eng.SchemaVersion() != 3 {
		t.Fatalf("SchemaVersion() = %d, want 3", eng.SchemaVersion())
	}
	row, ok, err := eng.QueryRowRO(ctx, `SELECT body, tag, score FROM notes WHERE id = 1`)
	if err != nil || !ok || row.String(0) != "v3-partial" || row.String(1) != "v2-tag" || row.Int(2) != 7 {
		t.Fatalf("retried v3 row mismatch: ok=%v err=%v row=%v", ok, err, row)
	}
}

func TestBaselineRollbackOnErrorLeavesFreshEmptyDatabase(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "atomic-fresh.db")

	badCfg := Config{
		Path: dbPath,
		Schema: SchemaSpec{
			CurrentVersion: 2,
			BaselineDDL: []string{
				`CREATE TABLE items (id INTEGER PRIMARY KEY, name TEXT NOT NULL)`,
				`CREATE TABLE broken_table (id INVALID SYNTAX ???)`,
			},
			Migrations: []MigrationStep{
				{
					ToVersion: 2,
					Apply: func(ctx context.Context, tx *sqlite.Tx) error {
						return errors.New("fresh db retry must not enter historical migrations")
					},
				},
			},
		},
	}

	if eng, err := Open(ctx, badCfg); err == nil {
		_ = eng.Close()
		t.Fatal("expected broken BaselineDDL to fail")
	}

	probe, err := sqlite.Open(ctx, dbPath, sqlite.OpenOptions{ReadOnly: true})
	if err != nil {
		t.Fatalf("open db after failed baseline: %v", err)
	}
	ver, err := readUserVersion(ctx, probe)
	if err != nil || ver != 0 {
		_ = probe.Close()
		t.Fatalf("user_version after failed baseline = %d err=%v, want 0", ver, err)
	}
	userTables, err := hasUserTables(ctx, probe)
	_ = probe.Close()
	if err != nil || userTables {
		t.Fatalf("failed baseline must leave zero user tables: hasUserTables=%v err=%v", userTables, err)
	}

	// 修复 BaselineDDL 后重开，必须仍识别为全新空库（零 .v0.bak、不走 Migrations）并原子建齐至 v2。
	goodCfg := badCfg
	goodCfg.Schema.BaselineDDL = []string{
		`CREATE TABLE items (id INTEGER PRIMARY KEY, name TEXT NOT NULL)`,
		`CREATE INDEX idx_items_name ON items(name)`,
	}
	eng, err := Open(ctx, goodCfg)
	if err != nil {
		t.Fatalf("reopen with valid BaselineDDL failed: %v", err)
	}
	defer func() { _ = eng.Close() }()
	if eng.SchemaVersion() != 2 {
		t.Fatalf("SchemaVersion() = %d, want 2", eng.SchemaVersion())
	}
	if _, err := os.Stat(dbPath + ".v0.bak"); !os.IsNotExist(err) {
		t.Fatalf("recovered fresh db must not create .v0.bak, stat err=%v", err)
	}
}

func TestExistingDBFallbackBaselineRollbackOnError(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "atomic-fallback.db")

	seedRawSQLite(t, ctx, dbPath, []string{
		`CREATE TABLE foreign_keep (id INTEGER PRIMARY KEY, v TEXT NOT NULL)`,
		`INSERT INTO foreign_keep(id, v) VALUES (1, 'stay')`,
		`PRAGMA user_version = 0`,
	})

	if eng, err := Open(ctx, Config{
		Path: dbPath,
		Schema: SchemaSpec{
			CurrentVersion: 1,
			BaselineDDL: []string{
				`CREATE TABLE IF NOT EXISTS app_items (id INTEGER PRIMARY KEY)`,
				`CREATE TABLE broken_fallback (id INVALID SYNTAX ???)`,
			},
		},
	}); err == nil {
		_ = eng.Close()
		t.Fatal("expected broken fallback BaselineDDL to fail")
	}

	probe, err := sqlite.Open(ctx, dbPath, sqlite.OpenOptions{ReadOnly: true})
	if err != nil {
		t.Fatalf("open db after failed fallback baseline: %v", err)
	}
	defer func() { _ = probe.Close() }()
	ver, err := readUserVersion(ctx, probe)
	if err != nil || ver != 0 {
		t.Fatalf("user_version after failed fallback = %d err=%v, want 0", ver, err)
	}
	appRows, err := probe.Query(ctx, `SELECT name FROM sqlite_master WHERE type = 'table' AND name = 'app_items'`)
	if err != nil || len(appRows.Values) != 0 {
		t.Fatalf("partial fallback table app_items must be rolled back: rows=%+v err=%v", appRows.Values, err)
	}
	keepRows, err := probe.Query(ctx, `SELECT v FROM foreign_keep WHERE id = 1`)
	if err != nil || len(keepRows.Values) != 1 || RowOf(keepRows.Values[0]).String(0) != "stay" {
		t.Fatalf("existing foreign table must remain intact: rows=%+v err=%v", keepRows.Values, err)
	}
}

func TestMigrationCancellationRollsBackDDLAndVersion(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "cancel-migrate.db")

	seedRawSQLite(t, ctx, dbPath, []string{
		`CREATE TABLE notes (id INTEGER PRIMARY KEY, body TEXT NOT NULL)`,
		`PRAGMA user_version = 1`,
	})

	cancelCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	_, err := Open(cancelCtx, Config{
		Path: dbPath,
		Schema: SchemaSpec{
			CurrentVersion: 2,
			BaselineDDL:    []string{`CREATE TABLE notes (id INTEGER PRIMARY KEY, body TEXT NOT NULL)`},
			Migrations: []MigrationStep{
				{
					ToVersion: 2,
					Apply: func(ctx context.Context, tx *sqlite.Tx) error {
						if _, err := tx.Execute(`CREATE TABLE canceled_tbl (id INTEGER PRIMARY KEY)`); err != nil {
							return err
						}
						cancel()
						return nil
					},
				},
			},
		},
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}

	probe, err := sqlite.Open(ctx, dbPath, sqlite.OpenOptions{ReadOnly: true})
	if err != nil {
		t.Fatalf("open db after canceled migration: %v", err)
	}
	defer func() { _ = probe.Close() }()
	ver, err := readUserVersion(ctx, probe)
	if err != nil || ver != 1 {
		t.Fatalf("user_version after canceled migration = %d err=%v, want 1", ver, err)
	}
	tblRows, err := probe.Query(ctx, `SELECT name FROM sqlite_master WHERE type = 'table' AND name = 'canceled_tbl'`)
	if err != nil || len(tblRows.Values) != 0 {
		t.Fatalf("canceled migration table must be rolled back: rows=%+v err=%v", tblRows.Values, err)
	}
}

func TestExportLogicalSnapshotPreservesFTS5VirtualTableAndRowID(t *testing.T) {
	ctx := context.Background()
	eng, err := Open(ctx, Config{
		Path: ":memory:",
		Schema: SchemaSpec{
			CurrentVersion: 1,
			BaselineDDL: []string{
				`CREATE TABLE records (id INTEGER PRIMARY KEY AUTOINCREMENT, body TEXT NOT NULL)`,
				`CREATE VIRTUAL TABLE records_fts USING fts5(text, tokenize='trigram')`,
			},
		},
	})
	if err != nil {
		t.Fatalf("open memory db with fts5: %v", err)
	}
	defer func() { _ = eng.Close() }()

	err = eng.ExecWrite(ctx, func(rw *sqlite.DB) error {
		_, err := rw.Transaction(ctx, []sqlite.Statement{
			{SQL: `INSERT INTO records (id, body) VALUES (42, 'payload')`},
			{SQL: `INSERT INTO records_fts (rowid, text) VALUES (42, 'alpha trigram_backup_ok omega')`},
		})
		return err
	})
	if err != nil {
		t.Fatalf("seed fts5 rows: %v", err)
	}

	backupPath := filepath.Join(t.TempDir(), "logical-fts5-backup.db")
	if err := eng.Backup(ctx, backupPath); err != nil {
		t.Fatalf("logical backup with fts5 failed: %v", err)
	}

	verifyDB, err := sqlite.Open(ctx, backupPath, sqlite.OpenOptions{ReadOnly: true})
	if err != nil {
		t.Fatalf("open backup db: %v", err)
	}
	defer func() { _ = verifyDB.Close() }()

	rows, err := verifyDB.Query(ctx, `SELECT rowid, text FROM records_fts WHERE text MATCH '"trigram_backup_ok"'`)
	if err != nil {
		t.Fatalf("query backup records_fts: %v", err)
	}
	if len(rows.Values) != 1 || RowOf(rows.Values[0]).Int64(0) != 42 {
		t.Fatalf("expected backup records_fts rowid=42, got %+v", rows.Values)
	}
}

func TestExportLogicalSnapshotPreservesSequenceAndStreamsBatches(t *testing.T) {
	ctx := context.Background()
	eng, err := Open(ctx, Config{
		Path: ":memory:",
		Schema: SchemaSpec{
			CurrentVersion: 1,
			BaselineDDL: []string{
				`CREATE TABLE jobs (id INTEGER PRIMARY KEY AUTOINCREMENT, payload TEXT NOT NULL)`,
				`CREATE TABLE kv (k TEXT PRIMARY KEY, v TEXT NOT NULL) WITHOUT ROWID`,
			},
		},
	})
	if err != nil {
		t.Fatalf("open memory db: %v", err)
	}
	defer func() { _ = eng.Close() }()

	err = eng.ExecWrite(ctx, func(rw *sqlite.DB) error {
		stmts := make([]sqlite.Statement, 0, 525)
		for i := 1; i <= 520; i++ {
			stmts = append(stmts, sqlite.Statement{
				SQL:  `INSERT INTO jobs (payload) VALUES (?)`,
				Args: []any{strings.Repeat("x", 8)},
			})
		}
		// 删除尾部 20 行后，sqlite_sequence 高水位必须仍停留在 520。
		stmts = append(stmts, sqlite.Statement{SQL: `DELETE FROM jobs WHERE id > 500`})
		stmts = append(stmts,
			sqlite.Statement{SQL: `INSERT INTO kv (k, v) VALUES ('alpha', '1')`},
			sqlite.Statement{SQL: `INSERT INTO kv (k, v) VALUES ('beta', '2')`},
		)
		_, txErr := rw.Transaction(ctx, stmts)
		return txErr
	})
	if err != nil {
		t.Fatalf("seed logical snapshot rows: %v", err)
	}

	backupPath := filepath.Join(t.TempDir(), "logical-seq-batch.db")
	if err := eng.Backup(ctx, backupPath); err != nil {
		t.Fatalf("logical backup failed: %v", err)
	}

	restored, err := sqlite.Open(ctx, backupPath, sqlite.OpenOptions{})
	if err != nil {
		t.Fatalf("open backup db: %v", err)
	}
	defer func() { _ = restored.Close() }()

	cntRows, err := restored.Query(ctx, `SELECT COUNT(*) FROM jobs`)
	if err != nil || RowOf(cntRows.Values[0]).Int(0) != 500 {
		t.Fatalf("expected 500 streamed jobs rows, got %+v err=%v", cntRows.Values, err)
	}
	if _, err := restored.Execute(ctx, `INSERT INTO jobs (payload) VALUES ('next')`); err != nil {
		t.Fatalf("insert next job: %v", err)
	}
	nextRow, err := restored.Query(ctx, `SELECT MAX(id) FROM jobs`)
	if err != nil || RowOf(nextRow.Values[0]).Int64(0) != 521 {
		t.Fatalf("expected next autoincrement id=521 from preserved sqlite_sequence, got %+v err=%v", nextRow.Values, err)
	}
	kvRows, err := restored.Query(ctx, `SELECT k, v FROM kv ORDER BY k`)
	if err != nil || len(kvRows.Values) != 2 || RowOf(kvRows.Values[1]).String(0) != "beta" {
		t.Fatalf("WITHOUT ROWID rows mismatch: rows=%+v err=%v", kvRows.Values, err)
	}
}
