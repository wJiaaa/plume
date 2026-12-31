//go:build darwin

package chromesync

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"plume/internal/infra/storage/sqlitedb"
)

const testCookiesDDL = `CREATE TABLE cookies (
	host_key TEXT NOT NULL, name TEXT NOT NULL, path TEXT NOT NULL, value TEXT NOT NULL,
	encrypted_value BLOB NOT NULL, expires_utc INTEGER NOT NULL, is_secure INTEGER NOT NULL,
	is_httponly INTEGER NOT NULL, samesite INTEGER NOT NULL, top_frame_site_key TEXT NOT NULL DEFAULT ''
)`

// writeTestCookieDB 在 dir 下生成只含指定名字的 Chrome Cookie 库；密文为空时写明文。
func writeTestCookieDB(t *testing.T, path string, enc []byte, names ...string) {
	t.Helper()
	ctx := context.Background()
	eng, err := sqlitedb.Open(ctx, sqlitedb.Config{
		Path: path, Schema: sqlitedb.SchemaSpec{BaselineDDL: []string{testCookiesDDL}},
	})
	if err != nil {
		t.Fatal(err)
	}
	err = eng.ExecWrite(ctx, func(rw *sqlitedb.DB) error {
		for _, name := range names {
			value := "plain"
			if enc != nil {
				value = ""
			}
			if _, e := rw.Execute(ctx, `INSERT INTO cookies VALUES ('.example.com', ?, '/', ?, ?, 0, 1, 1, 1, '')`, name, value, enc); e != nil {
				return e
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := eng.CloseAsSingleFile(ctx); err != nil {
		t.Fatal(err)
	}
}

func newTestChromeRoot(t *testing.T) (root, dbPath string) {
	t.Helper()
	root = t.TempDir()
	netDir := filepath.Join(root, "Default", "Network")
	if err := os.MkdirAll(netDir, 0o700); err != nil {
		t.Fatal(err)
	}
	return root, filepath.Join(netDir, "Cookies")
}

func cookieNames(cookies []SyncCookie) string {
	names := make([]string, 0, len(cookies))
	for _, c := range cookies {
		names = append(names, c.Name)
	}
	return strings.Join(names, ",")
}

func TestReadCookiesRecopiesWhenSourceChangesMidway(t *testing.T) {
	root, dbPath := newTestChromeRoot(t)
	writeTestCookieDB(t, dbPath, nil, "old")
	nextDB := filepath.Join(t.TempDir(), "Cookies")
	writeTestCookieDB(t, nextDB, nil, "old", "new")

	copies := 0
	reader := &darwinChromeReader{dataDir: root, copyFile: func(src, dst string) error {
		if err := copyFileReadOnly(src, dst); err != nil {
			return err
		}
		if src == dbPath {
			copies++
			if copies == 1 {
				// 第一次拷完主库时 Chrome 又写了一笔，这份副本不能用。
				return copyFileReadOnly(nextDB, dbPath)
			}
		}
		return nil
	}}
	cookies, err := reader.ReadCookies(context.Background(), "Default")
	if err != nil {
		t.Fatal(err)
	}
	if got := cookieNames(cookies); got != "old,new" || copies != 2 {
		t.Fatalf("源文件中途变化应重拷一次并读到新内容，got %q，拷贝 %d 次", got, copies)
	}
}

func TestUnstableSnapshotNeverDeletesLogins(t *testing.T) {
	root, dbPath := newTestChromeRoot(t)
	writeTestCookieDB(t, dbPath, nil, "sid")
	sink := &selectiveSink{}
	reader := &darwinChromeReader{dataDir: root}
	syncer := NewChromeSyncer(reader, sink)
	syncer.mutate(func(next *chromeSyncState) { next.profile = "Default" })
	if err := syncer.SyncOnce(context.Background()); err != nil || len(sink.saved) != 1 {
		t.Fatalf("首次同步失败：err=%v saved=%d", err, len(sink.saved))
	}

	emptyDB := filepath.Join(t.TempDir(), "Cookies")
	writeTestCookieDB(t, emptyDB, nil)
	copies := 0
	reader.copyFile = func(src, dst string) error {
		if src != dbPath {
			return copyFileReadOnly(src, dst)
		}
		copies++
		if err := copyFileReadOnly(emptyDB, dst); err != nil {
			return err
		}
		// 每次拷贝期间源都在变，拿到的始终是残缺副本。
		return os.WriteFile(dbPath, []byte(fmt.Sprintf("busy-%d", copies)), 0o600)
	}
	if err := syncer.SyncOnce(context.Background()); err == nil {
		t.Fatal("源文件一直在变时应报错，留给下一轮重试")
	}
	if copies != 3 {
		t.Fatalf("最多拷 3 次，got %d", copies)
	}
	if len(sink.saved) != 1 {
		t.Fatal("残缺副本不得删掉已同步的登录")
	}
}

func TestUndecryptableCookieKeepsExistingLogin(t *testing.T) {
	root, dbPath := newTestChromeRoot(t)
	goodKey := []byte("0123456789abcdef")
	writeTestCookieDB(t, dbPath, encryptTestChromeCookie(t, goodKey, ".example.com", "secret", true), "sid")
	key := goodKey
	sink := &selectiveSink{}
	reader := &darwinChromeReader{dataDir: root, keyLoader: func(context.Context) ([]byte, error) { return key, nil }}
	syncer := NewChromeSyncer(reader, sink)
	syncer.mutate(func(next *chromeSyncState) { next.profile = "Default" })
	if err := syncer.SyncOnce(context.Background()); err != nil || len(sink.saved) != 1 {
		t.Fatalf("首次同步失败：err=%v saved=%d", err, len(sink.saved))
	}

	key = []byte("fedcba9876543210")
	syncer.reader = &darwinChromeReader{dataDir: root, keyLoader: reader.keyLoader}
	if err := syncer.SyncOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, c := range sink.saved {
		if c.Value != "secret" {
			t.Fatal("解不开的条目不得覆盖已有登录")
		}
	}
	if len(sink.saved) != 1 {
		t.Fatal("条目还在、只是解不开，不得当成已退出而删除")
	}
}

func TestReadCookiesRollsBackUnfinishedTransaction(t *testing.T) {
	root, dbPath := newTestChromeRoot(t)
	names := make([]string, 4000)
	for i := range names {
		names[i] = fmt.Sprintf("n%d", i)
	}
	writeTestCookieDB(t, dbPath, nil, names...)
	ctx := context.Background()
	chrome, err := sqlitedb.Open(ctx, sqlitedb.Config{Path: dbPath})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = chrome.Close() }()
	errRollback := errors.New("rollback")
	err = chrome.ExecWrite(ctx, func(rw *sqlitedb.DB) error {
		// 回滚日志模式加极小的页缓存，让没提交的改动提前落进主库文件。
		for _, stmt := range []string{"PRAGMA journal_mode = DELETE", "PRAGMA cache_size = 1"} {
			if _, e := rw.Query(ctx, stmt); e != nil {
				return e
			}
		}
		return rw.TransactionFunc(ctx, func(tx *sqlitedb.Tx) error {
			if _, e := tx.Execute("UPDATE cookies SET value = 'dirty'"); e != nil {
				return e
			}
			if raw, e := os.ReadFile(dbPath); e != nil || !bytes.Contains(raw, []byte("dirty")) {
				return fmt.Errorf("夹具没有把未提交的改动写进主库：%v", e)
			}
			cookies, readErr := (&darwinChromeReader{dataDir: root}).ReadCookies(ctx, "Default")
			if readErr != nil {
				t.Errorf("读取失败：%v", readErr)
			}
			dirty := slices.ContainsFunc(cookies, func(c SyncCookie) bool { return c.Value != "plain" })
			if dirty || len(cookies) != len(names) {
				t.Errorf("没提交的事务应回滚，只剩原来的登录：共 %d 条，混进未提交内容 %v", len(cookies), dirty)
			}
			return errRollback
		})
	})
	if !errors.Is(err, errRollback) {
		t.Fatal(err)
	}
}
