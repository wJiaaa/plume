// backup.go 实现源库覆写保护、VACUUM INTO 优先与 MyGo SQLite authorizer 降级热备快照逻辑。
package session

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo/plugins/sqlite"

	"plume/internal/infra/locales"
)

// ErrExportOverwriteSource 表示导出目标路径命中正在使用的源数据库或其 WAL/SHM/Journal 文件。
var ErrExportOverwriteSource = errors.New("session: export destination conflicts with source database")

func vacuumIntoAtomic(ctx context.Context, db *sqlite.DB, srcPath, dstPath string) error {
	if err := protectSourceDB(srcPath, dstPath); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dstPath), 0o700); err != nil {
		return err
	}
	tmpPath := dstPath + ".vacuum-" + newID()[:8] + ".tmp"
	cleanup := func() {
		for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
			_ = os.Remove(tmpPath + suffix)
		}
	}
	_, err := db.Query(ctx, "VACUUM INTO ?", tmpPath)
	if err == nil {
		if cerr := os.Chmod(tmpPath, 0o600); cerr != nil {
			cleanup()
			return cerr
		}
		if rerr := renameFileWithRetry(tmpPath, dstPath); rerr != nil {
			cleanup()
			return rerr
		}
		return nil
	}
	if !isSQLiteAuthDenied(err) {
		cleanup()
		return locales.Wrap(locales.SessionErrWriteExportDB(err.Error()), err)
	}
	cleanup()

	// mygo/plugins/sqlite 默认启用 SQLite authorizer 拒绝 VACUUM INTO：
	// 在已持 Store.mu 无并发写者的前提下，先验证 TRUNCATE checkpoint 完整刷盘，若并发读阻塞则安全降级为 SQL 事务快照。
	if isInMemorySQLitePath(srcPath) {
		return exportMemoryDBFallback(ctx, db, dstPath)
	}
	return snapshotDiskDBAtomic(ctx, db, srcPath, dstPath)
}

func isSQLiteAuthDenied(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "authorization denied") || strings.Contains(msg, "code 23")
}

func snapshotDiskDBAtomic(ctx context.Context, db *sqlite.DB, srcPath, dstPath string) error {
	// 严格校验 PRAGMA wal_checkpoint(TRUNCATE) 返回的 (busy, log, checkpointed)，绝不裸拷未刷完 WAL 的主库。
	fullyCheckpointed := false
	for attempt := 0; attempt < 4; attempt++ {
		rows, err := db.Query(ctx, "PRAGMA wal_checkpoint(TRUNCATE)")
		if err != nil {
			return locales.Wrap(locales.SessionErrWriteExportDB(err.Error()), err)
		}
		if checkpointComplete(rows.Values) {
			fullyCheckpointed = true
			break
		}
		if attempt+1 < 4 {
			time.Sleep(time.Duration(attempt+1) * 15 * time.Millisecond)
		}
	}
	if !fullyCheckpointed {
		return exportMemoryDBFallback(ctx, db, dstPath)
	}
	tmpPath := dstPath + ".snap-" + newID()[:8] + ".tmp"
	cleanup := func() {
		for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
			_ = os.Remove(tmpPath + suffix)
		}
	}
	if err := copyFileAtomicMode(srcPath, tmpPath, 0o600); err != nil {
		cleanup()
		return locales.Wrap(locales.SessionErrWriteExportDB(err.Error()), err)
	}
	// 打开副本切换为 DELETE journal 单文件模式，确保独立移动后无需伴随 -wal/-shm 文件。
	snapDB, err := sqlite.Open(ctx, tmpPath, sqlite.OpenOptions{})
	if err != nil {
		cleanup()
		return locales.Wrap(locales.SessionErrWriteExportDB(err.Error()), err)
	}
	if _, err := snapDB.Query(ctx, "PRAGMA journal_mode = DELETE"); err != nil {
		_ = snapDB.Close()
		cleanup()
		return locales.Wrap(locales.SessionErrWriteExportDB(err.Error()), err)
	}
	if err := snapDB.Close(); err != nil {
		cleanup()
		return err
	}
	_ = os.Remove(tmpPath + "-wal")
	_ = os.Remove(tmpPath + "-shm")
	if err := os.Chmod(tmpPath, 0o600); err != nil {
		cleanup()
		return err
	}
	if err := renameFileWithRetry(tmpPath, dstPath); err != nil {
		cleanup()
		return err
	}
	return nil
}

func checkpointComplete(rows [][]any) bool {
	if len(rows) == 0 || len(rows[0]) < 3 {
		return true
	}
	busy := asInt(rows[0][0])
	logFrames := asInt(rows[0][1])
	checkpointed := asInt(rows[0][2])
	return busy == 0 && (logFrames <= 0 || checkpointed >= logFrames)
}

func renameFileWithRetry(src, dst string) error {
	attempts := 1
	if runtime.GOOS == "windows" {
		attempts = 8
	}
	var lastErr error
	for i := 0; i < attempts; i++ {
		err := os.Rename(src, dst)
		if err == nil {
			return nil
		}
		lastErr = err
		if i+1 < attempts {
			time.Sleep(time.Duration(i+1) * 20 * time.Millisecond)
		}
	}
	return lastErr
}

func copyFileAtomicMode(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()

	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	if err := out.Sync(); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

func exportMemoryDBFallback(ctx context.Context, db *sqlite.DB, dstPath string) error {
	tmpPath := dstPath + ".mem-" + newID()[:8] + ".tmp"
	cleanup := func() {
		for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
			_ = os.Remove(tmpPath + suffix)
		}
	}
	out, err := openStore(ctx, tmpPath, false)
	if err != nil {
		cleanup()
		return err
	}
	stmts, err := collectMemoryExportStatements(ctx, db)
	if err != nil {
		_ = out.Close()
		cleanup()
		return locales.Wrap(locales.SessionErrWriteExportDB(err.Error()), err)
	}
	if len(stmts) > 0 {
		if _, err := out.db.Transaction(ctx, stmts); err != nil {
			_ = out.Close()
			cleanup()
			return locales.Wrap(locales.SessionErrWriteExportDB(err.Error()), err)
		}
	}
	if _, err := out.db.Query(ctx, "PRAGMA journal_mode = DELETE"); err != nil {
		_ = out.Close()
		cleanup()
		return err
	}
	if err := out.Close(); err != nil {
		cleanup()
		return err
	}
	_ = os.Remove(tmpPath + "-wal")
	_ = os.Remove(tmpPath + "-shm")
	if err := os.Chmod(tmpPath, 0o600); err != nil {
		cleanup()
		return err
	}
	if err := renameFileWithRetry(tmpPath, dstPath); err != nil {
		cleanup()
		return err
	}
	return nil
}

func collectMemoryExportStatements(ctx context.Context, db *sqlite.DB) ([]sqlite.Statement, error) {
	// 先查源库现有表集合，兼容旧 schema（如 v2 升级前热备不含 drafts/spend）安全跳过尚不存在的表。
	tblRows, err := db.Query(ctx, "SELECT name FROM sqlite_master WHERE type = 'table'")
	if err != nil {
		return nil, err
	}
	hasTable := make(map[string]bool, len(tblRows.Values))
	for _, r := range tblRows.Values {
		if name, ok := r[0].(string); ok {
			hasTable[name] = true
		}
	}

	var stmts []sqlite.Statement
	copyTable := func(table, selectSQL, insertSQL string, cols int) error {
		if !hasTable[table] {
			return nil
		}
		rows, err := db.Query(ctx, selectSQL)
		if err != nil {
			return err
		}
		for _, r := range rows.Values {
			if len(r) < cols {
				continue
			}
			args := make([]any, cols)
			copy(args, r[:cols])
			stmts = append(stmts, sqlite.Statement{SQL: insertSQL, Args: args})
		}
		return nil
	}
	if hasTable["sessions"] {
		hasParent, err := tableHasColumn(ctx, db, "sessions", "parent_id")
		if err != nil {
			return nil, err
		}
		if hasParent {
			if err := copyTable("sessions", "SELECT id, updated_at, summary, context, parent_id FROM sessions",
				"INSERT INTO sessions (id, updated_at, summary, context, parent_id) VALUES (?, ?, ?, ?, ?)", 5); err != nil {
				return nil, err
			}
		} else {
			if err := copyTable("sessions", "SELECT id, updated_at, summary, context FROM sessions",
				"INSERT INTO sessions (id, updated_at, summary, context) VALUES (?, ?, ?, ?)", 4); err != nil {
				return nil, err
			}
		}
	}
	if err := copyTable("records", "SELECT session_id, seq, body FROM records",
		"INSERT INTO records (session_id, seq, body) VALUES (?, ?, ?)", 3); err != nil {
		return nil, err
	}
	if err := copyTable("queue", "SELECT id, session_id, seq, body, created_at FROM queue",
		"INSERT INTO queue (id, session_id, seq, body, created_at) VALUES (?, ?, ?, ?, ?)", 5); err != nil {
		return nil, err
	}
	if err := copyTable("media_refs", "SELECT session_id, media_path FROM media_refs",
		"INSERT OR IGNORE INTO media_refs (session_id, media_path) VALUES (?, ?)", 2); err != nil {
		return nil, err
	}
	if err := copyTable("drafts", "SELECT session_id, head, updated_at FROM drafts",
		"INSERT INTO drafts (session_id, head, updated_at) VALUES (?, ?, ?)", 3); err != nil {
		return nil, err
	}
	if err := copyTable("draft_chunks", "SELECT session_id, n, body FROM draft_chunks",
		"INSERT INTO draft_chunks (session_id, n, body) VALUES (?, ?, ?)", 3); err != nil {
		return nil, err
	}
	if err := copyTable("native_ui_states", "SELECT session_id, block_key, state_json, updated_at FROM native_ui_states",
		"INSERT INTO native_ui_states (session_id, block_key, state_json, updated_at) VALUES (?, ?, ?, ?)", 4); err != nil {
		return nil, err
	}
	if hasTable["spend"] {
		spRows, err := db.Query(ctx, "SELECT "+selectSpendColumns+" FROM spend ORDER BY id ASC")
		if err != nil {
			return nil, err
		}
		for _, sp := range scanSpendRows(spRows.Values) {
			stmts = append(stmts, sqlite.Statement{SQL: insertSpendSQL, Args: spendArgs(sp)})
		}
	}
	return stmts, nil
}

func protectSourceDB(srcPath, dstPath string) error {
	if isInMemorySQLitePath(srcPath) {
		return nil
	}
	dstCanon := canonicalCleanPath(dstPath)
	dstInfo, dstErr := os.Stat(dstPath)
	for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
		cand := srcPath + suffix
		candCanon := canonicalCleanPath(cand)
		if samePathFold(candCanon, dstCanon) {
			return fmt.Errorf("%w: %s", ErrExportOverwriteSource, dstPath)
		}
		if dstErr == nil {
			if srcInfo, err := os.Stat(cand); err == nil && os.SameFile(srcInfo, dstInfo) {
				return fmt.Errorf("%w: %s", ErrExportOverwriteSource, dstPath)
			}
		}
	}
	return nil
}

func canonicalCleanPath(p string) string {
	abs, err := filepath.Abs(p)
	if err != nil {
		abs = filepath.Clean(p)
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		return filepath.Clean(resolved)
	}
	parent := filepath.Dir(abs)
	if resolvedParent, err := filepath.EvalSymlinks(parent); err == nil {
		return filepath.Join(resolvedParent, filepath.Base(abs))
	}
	return filepath.Clean(abs)
}

func samePathFold(a, b string) bool {
	if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

type rawNativeUIStateRow struct {
	blockKey  string
	stateJSON string
	updatedAt int64
}

func (s *Store) readRawNativeUIStatesLocked(ctx context.Context, sessionID string) ([]rawNativeUIStateRow, error) {
	rows, err := s.db.Query(ctx, "SELECT block_key, state_json, updated_at FROM native_ui_states WHERE session_id = ? ORDER BY updated_at DESC, rowid DESC", sessionID)
	if err != nil {
		return nil, err
	}
	out := make([]rawNativeUIStateRow, 0, len(rows.Values))
	for _, r := range rows.Values {
		if len(r) < 3 {
			continue
		}
		k, _ := r[0].(string)
		v, _ := r[1].(string)
		if k != "" && v != "" {
			out = append(out, rawNativeUIStateRow{blockKey: k, stateJSON: v, updatedAt: asInt64(r[2])})
		}
	}
	return out, nil
}
