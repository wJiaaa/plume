// engine_test.go 验证 sqlitedb 的基线建表与迁移解耦、升级前热备、未来版本零字节保护、
// 目录/文件权限、WAL 自动截断、RW+RO 无锁并发读写及生命周期关闭安全性。
package sqlitedb

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/egoist/mygo/plugins/sqlite"
)

func TestOpenFreshEmptyUsesBaselineWithoutMigrations(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "nested", "fresh.db")

	migrationCalled := false
	eng, err := Open(ctx, Config{
		Path: dbPath,
		Schema: SchemaSpec{
			CurrentVersion: 3,
			BaselineDDL: []string{
				`CREATE TABLE items (id INTEGER PRIMARY KEY, name TEXT NOT NULL, tag TEXT NOT NULL DEFAULT '')`,
				`CREATE INDEX idx_items_tag ON items(tag)`,
			},
			Migrations: []MigrationStep{
				{
					ToVersion: 2,
					Apply: func(ctx context.Context, rw *sqlite.DB) error {
						migrationCalled = true
						return errors.New("fresh empty db must never execute migrations")
					},
				},
				{
					ToVersion: 3,
					Apply: func(ctx context.Context, rw *sqlite.DB) error {
						migrationCalled = true
						return errors.New("fresh empty db must never execute migrations")
					},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("Open fresh db failed: %v", err)
	}
	defer func() { _ = eng.Close() }()

	if migrationCalled {
		t.Fatal("全新空库不应调用历史 Migrations")
	}
	if eng.SchemaVersion() != 3 {
		t.Fatalf("SchemaVersion() = %d, want 3", eng.SchemaVersion())
	}
	if _, err := os.Stat(dbPath + ".v0.bak"); !os.IsNotExist(err) {
		t.Fatalf("全新空库不应生成备份文件，stat err=%v", err)
	}

	// 验证标准 PRAGMA 与索引完整生效。
	row, ok, err := eng.QueryRowRO(ctx, "PRAGMA journal_mode")
	if err != nil || !ok || !strings.EqualFold(row.String(0), "wal") {
		t.Fatalf("journal_mode = %q ok=%v err=%v, want wal", row.String(0), ok, err)
	}
	row, ok, err = eng.QueryRowRO(ctx, "PRAGMA user_version")
	if err != nil || !ok || row.Int(0) != 3 {
		t.Fatalf("user_version = %d ok=%v err=%v, want 3", row.Int(0), ok, err)
	}
	row, ok, err = eng.QueryRowRO(ctx, "SELECT name FROM sqlite_master WHERE type = 'index' AND name = 'idx_items_tag'")
	if err != nil || !ok || row.String(0) != "idx_items_tag" {
		t.Fatalf("baseline index missing: ok=%v err=%v", ok, err)
	}

	if runtime.GOOS != "windows" {
		dirInfo, err := os.Stat(filepath.Dir(dbPath))
		if err != nil {
			t.Fatal(err)
		}
		if perm := dirInfo.Mode().Perm(); perm != 0o700 {
			t.Fatalf("parent dir perm = %04o, want 0700", perm)
		}
		fileInfo, err := os.Stat(dbPath)
		if err != nil {
			t.Fatal(err)
		}
		if perm := fileInfo.Mode().Perm(); perm != 0o600 {
			t.Fatalf("db file perm = %04o, want 0600", perm)
		}
	}
}

func TestOpenMigrateV1ToV3WithBackupAndVerify(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "legacy.db")

	// 预先构建 v1 旧库并落盘。
	seedRawSQLite(t, ctx, dbPath, []string{
		`CREATE TABLE notes (id INTEGER PRIMARY KEY, body TEXT NOT NULL)`,
		`INSERT INTO notes(id, body) VALUES (1, 'from-v1')`,
		`PRAGMA user_version = 1`,
	})

	var order []int
	eng, err := Open(ctx, Config{
		Path: dbPath,
		Schema: SchemaSpec{
			CurrentVersion: 3,
			BaselineDDL: []string{
				`CREATE TABLE notes (id INTEGER PRIMARY KEY, body TEXT NOT NULL, tag TEXT NOT NULL DEFAULT '', pinned INTEGER NOT NULL DEFAULT 0)`,
				`CREATE INDEX idx_notes_pinned ON notes(pinned)`,
			},
			Migrations: []MigrationStep{
				{
					ToVersion: 2,
					Apply: func(ctx context.Context, rw *sqlite.DB) error {
						order = append(order, 2)
						has, err := TableHasColumn(ctx, rw, "notes", "tag")
						if err != nil {
							return err
						}
						if !has {
							if _, err := rw.Execute(ctx, `ALTER TABLE notes ADD COLUMN tag TEXT NOT NULL DEFAULT 'migrated-v2'`); err != nil {
								return err
							}
						}
						return nil
					},
				},
				{
					ToVersion: 3,
					Apply: func(ctx context.Context, rw *sqlite.DB) error {
						order = append(order, 3)
						if _, err := rw.Execute(ctx, `ALTER TABLE notes ADD COLUMN pinned INTEGER NOT NULL DEFAULT 1`); err != nil {
							return err
						}
						_, err := rw.Execute(ctx, `CREATE INDEX IF NOT EXISTS idx_notes_pinned ON notes(pinned)`)
						return err
					},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("migrate v1->v3 failed: %v", err)
	}
	defer func() { _ = eng.Close() }()

	if len(order) != 2 || order[0] != 2 || order[1] != 3 {
		t.Fatalf("migration order = %v, want [2 3]", order)
	}
	if eng.SchemaVersion() != 3 {
		t.Fatalf("SchemaVersion() = %d, want 3", eng.SchemaVersion())
	}

	// 验证升级后的新列与历史数据完整保留。
	row, ok, err := eng.QueryRowRO(ctx, `SELECT body, tag, pinned FROM notes WHERE id = 1`)
	if err != nil || !ok {
		t.Fatalf("query migrated row failed: ok=%v err=%v", ok, err)
	}
	if row.String(0) != "from-v1" || row.String(1) != "migrated-v2" || !row.Bool(2) {
		t.Fatalf("migrated row mismatch: body=%q tag=%q pinned=%v", row.String(0), row.String(1), row.Bool(2))
	}

	// 验证升级前热备 .v1.bak 存在、权限 0600、独立可读且保留升级前 v1 内容。
	bakPath := dbPath + ".v1.bak"
	bakInfo, err := os.Stat(bakPath)
	if err != nil {
		t.Fatalf("expected backup %s: %v", bakPath, err)
	}
	if runtime.GOOS != "windows" && bakInfo.Mode().Perm() != 0o600 {
		t.Fatalf("backup perm = %04o, want 0600", bakInfo.Mode().Perm())
	}

	bakDB, err := sqlite.Open(ctx, bakPath, sqlite.OpenOptions{ReadOnly: true})
	if err != nil {
		t.Fatalf("open backup db failed: %v", err)
	}
	defer func() { _ = bakDB.Close() }()

	verRows, err := bakDB.Query(ctx, "PRAGMA user_version")
	if err != nil || len(verRows.Values) == 0 || RowOf(verRows.Values[0]).Int(0) != 1 {
		t.Fatalf("backup user_version = %+v err=%v, want 1", verRows.Values, err)
	}
	dataRows, err := bakDB.Query(ctx, "SELECT body FROM notes WHERE id = 1")
	if err != nil || len(dataRows.Values) != 1 || RowOf(dataRows.Values[0]).String(0) != "from-v1" {
		t.Fatalf("backup data mismatch: %+v err=%v", dataRows.Values, err)
	}
	hasTag, err := TableHasColumn(ctx, bakDB, "notes", "tag")
	if err != nil || hasTag {
		t.Fatalf("backup must reflect pre-migration v1 schema, hasTag=%v err=%v", hasTag, err)
	}
}

func TestOpenMigrateV0ExistingTables(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "v0-existing.db")

	seedRawSQLite(t, ctx, dbPath, []string{
		`CREATE TABLE notes (id INTEGER PRIMARY KEY, body TEXT NOT NULL)`,
		`INSERT INTO notes(id, body) VALUES (1, 'from-v0')`,
		`PRAGMA user_version = 0`,
	})

	eng, err := Open(ctx, Config{
		Path: dbPath,
		Schema: SchemaSpec{
			CurrentVersion: 2,
			BaselineDDL: []string{
				`CREATE TABLE notes (id INTEGER PRIMARY KEY, body TEXT NOT NULL, extra TEXT NOT NULL DEFAULT '')`,
			},
			Migrations: []MigrationStep{
				{
					ToVersion: 1,
					Apply: func(ctx context.Context, rw *sqlite.DB) error {
						return nil
					},
				},
				{
					ToVersion: 2,
					Apply: func(ctx context.Context, rw *sqlite.DB) error {
						_, err := rw.Execute(ctx, `ALTER TABLE notes ADD COLUMN extra TEXT NOT NULL DEFAULT 'ok'`)
						return err
					},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("migrate v0 existing db failed: %v", err)
	}
	defer func() { _ = eng.Close() }()

	if _, err := os.Stat(dbPath + ".v0.bak"); err != nil {
		t.Fatalf("v0 existing db should create .v0.bak: %v", err)
	}
	row, ok, err := eng.QueryRowRO(ctx, `SELECT body, extra FROM notes WHERE id = 1`)
	if err != nil || !ok || row.String(0) != "from-v0" || row.String(1) != "ok" {
		t.Fatalf("v0 migrated row mismatch: ok=%v err=%v row=%v", ok, err, row)
	}
}

func TestOpenErrSchemaTooNewZeroByteMutation(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "future.db")

	seedRawSQLite(t, ctx, dbPath, []string{
		"PRAGMA journal_mode = DELETE",
		`CREATE TABLE items (id INTEGER PRIMARY KEY, name TEXT NOT NULL)`,
		`INSERT INTO items(id, name) VALUES (1, 'future-data')`,
		`PRAGMA user_version = 9`,
	})

	beforeHash, beforeSize := fileDigest(t, dbPath)

	eng, err := Open(ctx, Config{
		Path: dbPath,
		Schema: SchemaSpec{
			CurrentVersion: 3,
			BaselineDDL:    []string{`CREATE TABLE items (id INTEGER PRIMARY KEY, name TEXT NOT NULL)`},
		},
	})
	if !errors.Is(err, ErrSchemaTooNew) {
		if eng != nil {
			_ = eng.Close()
		}
		t.Fatalf("Open future db err = %v, want ErrSchemaTooNew", err)
	}

	afterHash, afterSize := fileDigest(t, dbPath)
	if afterHash != beforeHash || afterSize != beforeSize {
		t.Fatalf("未来版本库遭到修改: before=(%d,%x) after=(%d,%x)", beforeSize, beforeHash[:6], afterSize, afterHash[:6])
	}
	for _, suffix := range []string{"-wal", "-shm"} {
		if _, err := os.Stat(dbPath + suffix); !os.IsNotExist(err) {
			t.Fatalf("未来版本拒开后不应生成伴随文件 %s", dbPath+suffix)
		}
	}
}

func TestOpenNonSQLiteFileFailsWithoutMutation(t *testing.T) {
	ctx := context.Background()
	badPath := filepath.Join(t.TempDir(), "not-sqlite.db")
	raw := []byte("plain user content that must remain untouched\n")
	if err := os.WriteFile(badPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	beforeHash, beforeSize := fileDigest(t, badPath)

	eng, err := Open(ctx, Config{
		Path: badPath,
		Schema: SchemaSpec{
			CurrentVersion: 1,
			BaselineDDL:    []string{`CREATE TABLE t (id INTEGER PRIMARY KEY)`},
		},
	})
	if err == nil {
		_ = eng.Close()
		t.Fatal("打开非 SQLite 文件必须报错")
	}

	afterHash, afterSize := fileDigest(t, badPath)
	if afterHash != beforeHash || afterSize != beforeSize {
		t.Fatalf("非 SQLite 文件遭到修改")
	}
}

func TestAutoWALTruncateOnThreshold(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "wal-auto.db")

	const threshold int64 = 16 * 1024
	eng, err := Open(ctx, Config{
		Path:                        dbPath,
		WALCheckpointThresholdBytes: threshold,
		// 禁用 SQLite 默认 autocheckpoint，确保由 sqlitedb 的阈值逻辑触发 TRUNCATE。
		ExtraPragmas: []string{"PRAGMA wal_autocheckpoint = 0"},
		Schema: SchemaSpec{
			CurrentVersion: 1,
			BaselineDDL:    []string{`CREATE TABLE blobs (id INTEGER PRIMARY KEY AUTOINCREMENT, body TEXT NOT NULL)`},
		},
	})
	if err != nil {
		t.Fatalf("Open wal test db: %v", err)
	}
	defer func() { _ = eng.Close() }()

	// 单次写入足够大载荷（~64KiB），超过 16KiB 阈值后引擎在写提交末自动执行 TRUNCATE。
	payload := strings.Repeat("plume-wal-payload-", 4096)
	_, err = eng.Tx(ctx, []sqlite.Statement{{
		SQL:  `INSERT INTO blobs(body) VALUES (?)`,
		Args: []any{payload},
	}})
	if err != nil {
		t.Fatalf("Tx insert big payload: %v", err)
	}

	if info, serr := os.Stat(dbPath + "-wal"); serr == nil && info.Size() >= threshold {
		t.Fatalf("期望超过阈值后自动 TRUNCATE，实际 -wal 体积=%d >= %d", info.Size(), threshold)
	}

	row, ok, err := eng.QueryRowRO(ctx, `SELECT length(body) FROM blobs LIMIT 1`)
	if err != nil || !ok || row.Int(0) != len(payload) {
		t.Fatalf("数据校验失败: ok=%v err=%v len=%d", ok, err, row.Int(0))
	}
}

func TestConcurrentQueryRODoesNotBlockOnWriteLock(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "concurrent.db")

	eng, err := Open(ctx, Config{
		Path: dbPath,
		Schema: SchemaSpec{
			CurrentVersion: 1,
			BaselineDDL:    []string{`CREATE TABLE kv (k TEXT PRIMARY KEY, v INTEGER NOT NULL)`},
		},
	})
	if err != nil {
		t.Fatalf("Open concurrent db: %v", err)
	}
	defer func() { _ = eng.Close() }()

	if _, err := eng.Tx(ctx, []sqlite.Statement{{SQL: `INSERT INTO kv(k, v) VALUES ('seed', 100)`}}); err != nil {
		t.Fatalf("seed insert: %v", err)
	}

	// 1. 确定性无锁证明：写协程持有 writeMu 期间，独立 RO 句柄仍可立即完成查询。
	inWrite := make(chan struct{})
	releaseWrite := make(chan struct{})
	writeErrCh := make(chan error, 1)

	go func() {
		writeErrCh <- eng.ExecWrite(ctx, func(rw *sqlite.DB) error {
			close(inWrite)
			<-releaseWrite
			_, err := rw.Execute(ctx, `INSERT INTO kv(k, v) VALUES ('after', 200)`)
			return err
		})
	}()

	<-inWrite
	row, ok, err := eng.QueryRowRO(ctx, `SELECT v FROM kv WHERE k = 'seed'`)
	if err != nil || !ok || row.Int(0) != 100 {
		close(releaseWrite)
		t.Fatalf("写锁占用期间 QueryRO 失败: ok=%v err=%v val=%d", ok, err, row.Int(0))
	}
	close(releaseWrite)
	if werr := <-writeErrCh; werr != nil {
		t.Fatalf("ExecWrite failed: %v", werr)
	}

	// 2. 高并发多 goroutine 读写 -race 压测。
	const writers = 4
	const readers = 8
	const writesPerWorker = 15

	var wg sync.WaitGroup
	errCh := make(chan error, writers+readers)

	for w := 0; w < writers; w++ {
		wg.Add(1)
		go func(workerID int) {
			defer wg.Done()
			for i := 0; i < writesPerWorker; i++ {
				key := fmt.Sprintf("w%d-%d", workerID, i)
				_, err := eng.Tx(ctx, []sqlite.Statement{{
					SQL:  `INSERT INTO kv(k, v) VALUES (?, ?)`,
					Args: []any{key, i},
				}})
				if err != nil {
					errCh <- fmt.Errorf("writer %d iter %d: %w", workerID, i, err)
					return
				}
			}
		}(w)
	}

	for r := 0; r < readers; r++ {
		wg.Add(1)
		go func(readerID int) {
			defer wg.Done()
			for i := 0; i < 30; i++ {
				row, ok, err := eng.QueryRowRO(ctx, `SELECT COUNT(*) FROM kv`)
				if err != nil || !ok || row.Int(0) < 1 {
					errCh <- fmt.Errorf("reader %d iter %d: ok=%v count=%d err=%v", readerID, i, ok, row.Int(0), err)
					return
				}
			}
		}(r)
	}

	wg.Wait()
	close(errCh)
	for e := range errCh {
		t.Fatal(e)
	}

	row, ok, err = eng.QueryRowRO(ctx, `SELECT COUNT(*) FROM kv`)
	wantTotal := 2 + writers*writesPerWorker
	if err != nil || !ok || row.Int(0) != wantTotal {
		t.Fatalf("final count = %d, want %d (ok=%v err=%v)", row.Int(0), wantTotal, ok, err)
	}
}

func TestBackupAndOverwriteProtection(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "main.db")

	eng, err := Open(ctx, Config{
		Path: dbPath,
		Schema: SchemaSpec{
			CurrentVersion: 2,
			BaselineDDL:    []string{`CREATE TABLE logs (id INTEGER PRIMARY KEY, msg TEXT NOT NULL)`},
		},
	})
	if err != nil {
		t.Fatalf("Open main db: %v", err)
	}
	defer func() { _ = eng.Close() }()

	if _, err := eng.Tx(ctx, []sqlite.Statement{{SQL: `INSERT INTO logs(id, msg) VALUES (1, 'hello-backup')`}}); err != nil {
		t.Fatal(err)
	}

	// 禁止覆盖源库或其 WAL 伴随文件。
	for _, badDst := range []string{dbPath, dbPath + "-wal", dbPath + "-shm"} {
		if err := eng.Backup(ctx, badDst); !errors.Is(err, ErrBackupOverwriteSource) {
			t.Fatalf("Backup(%s) err = %v, want ErrBackupOverwriteSource", badDst, err)
		}
	}

	bakPath := filepath.Join(dir, "exports", "snapshot.db")
	if err := eng.Backup(ctx, bakPath); err != nil {
		t.Fatalf("Backup failed: %v", err)
	}

	if runtime.GOOS != "windows" {
		info, err := os.Stat(bakPath)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("backup perm = %04o, want 0600", info.Mode().Perm())
		}
	}

	// 验证热备可独立打开并读取全部数据与版本号，且目标目录无临时文件残留。
	bakDB, err := sqlite.Open(ctx, bakPath, sqlite.OpenOptions{ReadOnly: true})
	if err != nil {
		t.Fatalf("open backup failed: %v", err)
	}
	defer func() { _ = bakDB.Close() }()

	rows, err := bakDB.Query(ctx, `SELECT msg FROM logs WHERE id = 1`)
	if err != nil || len(rows.Values) != 1 || RowOf(rows.Values[0]).String(0) != "hello-backup" {
		t.Fatalf("backup content mismatch: %+v err=%v", rows.Values, err)
	}

	entries, err := os.ReadDir(filepath.Dir(bakPath))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "snapshot.db" {
		t.Fatalf("backup dir should not contain leftover temp files: %v", entries)
	}
}

func TestBackupInMemoryLogicalFallback(t *testing.T) {
	ctx := context.Background()
	eng, err := Open(ctx, Config{
		Path: ":memory:",
		Schema: SchemaSpec{
			CurrentVersion: 4,
			BaselineDDL: []string{
				`CREATE TABLE users (id INTEGER PRIMARY KEY, name TEXT NOT NULL)`,
				`CREATE INDEX idx_users_name ON users(name)`,
			},
		},
	})
	if err != nil {
		t.Fatalf("open memory db: %v", err)
	}
	defer func() { _ = eng.Close() }()

	if _, err := eng.Tx(ctx, []sqlite.Statement{{SQL: `INSERT INTO users(id, name) VALUES (1, 'alice')`}}); err != nil {
		t.Fatal(err)
	}

	bakPath := filepath.Join(t.TempDir(), "mem-backup.db")
	if err := eng.Backup(ctx, bakPath); err != nil {
		t.Fatalf("memory db Backup failed: %v", err)
	}

	bakDB, err := sqlite.Open(ctx, bakPath, sqlite.OpenOptions{ReadOnly: true})
	if err != nil {
		t.Fatalf("open memory backup: %v", err)
	}
	defer func() { _ = bakDB.Close() }()

	ver, err := readUserVersion(ctx, bakDB)
	if err != nil || ver != 4 {
		t.Fatalf("memory backup user_version = %d err=%v, want 4", ver, err)
	}
	rows, err := bakDB.Query(ctx, `SELECT name FROM users WHERE id = 1`)
	if err != nil || len(rows.Values) != 1 || RowOf(rows.Values[0]).String(0) != "alice" {
		t.Fatalf("memory backup data mismatch: %+v err=%v", rows.Values, err)
	}
}

func TestCloseReturnsErrClosedAndRespectsCanceledContext(t *testing.T) {
	ctx := context.Background()
	eng, err := Open(ctx, Config{
		Path: filepath.Join(t.TempDir(), "close.db"),
		Schema: SchemaSpec{
			CurrentVersion: 1,
			BaselineDDL:    []string{`CREATE TABLE t (id INTEGER PRIMARY KEY)`},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if err := eng.QueryRO(canceled, func(ro *sqlite.DB) error { return nil }); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled QueryRO err = %v, want context.Canceled", err)
	}
	if err := eng.ExecWrite(canceled, func(rw *sqlite.DB) error { return nil }); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled ExecWrite err = %v, want context.Canceled", err)
	}

	if err := eng.Close(); err != nil {
		t.Fatalf("first Close: %v", err)
	}
	if err := eng.Close(); err != nil {
		t.Fatalf("second Close should be idempotent: %v", err)
	}

	if err := eng.QueryRO(ctx, func(ro *sqlite.DB) error { return nil }); !errors.Is(err, ErrClosed) {
		t.Fatalf("closed QueryRO err = %v, want ErrClosed", err)
	}
	if _, err := eng.QueryRowsRO(ctx, "SELECT 1"); !errors.Is(err, ErrClosed) {
		t.Fatalf("closed QueryRowsRO err = %v, want ErrClosed", err)
	}
	if _, _, err := eng.QueryRowRO(ctx, "SELECT 1"); !errors.Is(err, ErrClosed) {
		t.Fatalf("closed QueryRowRO err = %v, want ErrClosed", err)
	}
	if err := eng.ExecWrite(ctx, func(rw *sqlite.DB) error { return nil }); !errors.Is(err, ErrClosed) {
		t.Fatalf("closed ExecWrite err = %v, want ErrClosed", err)
	}
	if _, err := eng.Tx(ctx, nil); !errors.Is(err, ErrClosed) {
		t.Fatalf("closed Tx err = %v, want ErrClosed", err)
	}
	if err := eng.Backup(ctx, filepath.Join(t.TempDir(), "x.db")); !errors.Is(err, ErrClosed) {
		t.Fatalf("closed Backup err = %v, want ErrClosed", err)
	}
	if _, err := eng.CheckpointIfNeeded(ctx); !errors.Is(err, ErrClosed) {
		t.Fatalf("closed CheckpointIfNeeded err = %v, want ErrClosed", err)
	}
	if err := eng.CheckpointTruncate(ctx); !errors.Is(err, ErrClosed) {
		t.Fatalf("closed CheckpointTruncate err = %v, want ErrClosed", err)
	}
}

func seedRawSQLite(t *testing.T, ctx context.Context, path string, stmts []string) {
	t.Helper()
	db, err := sqlite.Open(ctx, path, sqlite.OpenOptions{})
	if err != nil {
		t.Fatalf("seed open %s: %v", path, err)
	}
	defer func() { _ = db.Close() }()
	for _, stmt := range stmts {
		if _, err := db.Query(ctx, stmt); err != nil {
			t.Fatalf("seed exec %q: %v", stmt, err)
		}
	}
}

func fileDigest(t *testing.T, path string) ([32]byte, int64) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return sha256.Sum256(raw), int64(len(raw))
}
