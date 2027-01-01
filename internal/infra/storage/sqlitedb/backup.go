// backup.go 实现 SQLite 原子热备（优先 VACUUM INTO，兼容 mygo authorizer 拒绝时的
// WAL 刷盘校验磁盘快照与通用逻辑快照回退）、源库覆写保护及 WAL 体积自适应截断。
package sqlitedb

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo/plugins/sqlite"

	"plume/internal/infra/storage/atomicfile"
)

const (
	privateFileMode os.FileMode = 0o600
	backupRandBytes             = 6
)

// ErrBackupOverwriteSource 表示热备目标路径命中了正在使用的源数据库或其 WAL/SHM/Journal 伴随文件。
var ErrBackupOverwriteSource = errors.New("sqlitedb: backup destination conflicts with source database")

// IsForeignKeyError 报告错误是否为 SQLite 外键约束失败（主码 19 / 扩展码 787）。
func IsForeignKeyError(err error) bool {
	if err == nil {
		return false
	}
	var sqlErr *sqlite.Error
	if errors.As(err, &sqlErr) && (sqlErr.ExtendedCode == 787 || sqlErr.Code == 19 && strings.Contains(strings.ToLower(sqlErr.Message), "foreign key")) {
		return true
	}
	return strings.Contains(strings.ToLower(err.Error()), "foreign key constraint failed")
}

// ReclaimAfterDelete 在已持写锁的回调中为磁盘库分批回收空闲页并截断 WAL（内存库安全空操作）。
func ReclaimAfterDelete(ctx context.Context, rw *sqlite.DB, dbPath string) {
	if rw == nil || isInMemoryPath(dbPath) {
		return
	}
	// 限制单次回收 256 页，防止删除大体积会话时长时间占住 writeMu 阻塞并发写者；回收失败不覆写删除结果。
	_, _ = rw.Query(ctx, "PRAGMA incremental_vacuum(256)")
	_, _ = rw.Query(ctx, "PRAGMA wal_checkpoint(TRUNCATE)")
}

// VacuumIntoBackup 为已打开的 SQLite 连接 rw 生成 0600 权限的独立单文件原子热备到 backupPath。
// 优先执行原生 VACUUM INTO；若底层驱动启用了 authorizer 拒绝 VACUUM INTO（如 mygo/plugins/sqlite），
// 则自动在确认 PRAGMA wal_checkpoint(TRUNCATE) 完成后执行磁盘副本切 DELETE 单文件快照，
// 若仍存在阻塞只读连接或源库为内存库，则透明降级为基于 sqlite_master 的完整逻辑快照导出。
//
// 并发与失败原子性：
//   - 调用方须确保调用期间无并发写者（经 Engine.Backup 或迁移流程内部调用已持 writeMu）；
//   - 先写同目录唯一临时文件并赋予 0600 权限，再通过 atomicfile.RenameWithRetry 替换目标路径；
//   - 任何阶段失败或 ctx 取消时自动清理所有临时伴随文件，不留下半成品垃圾文件。
func VacuumIntoBackup(ctx context.Context, rw *sqlite.DB, backupPath string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if rw == nil {
		return errors.New("sqlitedb: nil database handle for backup")
	}
	dst := strings.TrimSpace(backupPath)
	if dst == "" {
		return errors.New("sqlitedb: backup path is empty")
	}
	dst = filepath.Clean(dst)

	srcPath, err := mainDatabasePath(ctx, rw)
	if err != nil {
		return fmt.Errorf("sqlitedb: resolve source database path: %w", err)
	}
	if err := protectSourceDatabase(srcPath, dst); err != nil {
		return err
	}
	if err := atomicfile.EnsurePrivateDir(filepath.Dir(dst)); err != nil {
		return fmt.Errorf("sqlitedb: create backup dir: %w", err)
	}

	tmpPath, err := nextBackupTempPath(dst, "vacuum")
	if err != nil {
		return err
	}
	cleanup := func() { removeSQLiteTempFiles(tmpPath) }

	_, err = rw.Query(ctx, "VACUUM INTO ?", tmpPath)
	if err == nil {
		if cerr := os.Chmod(tmpPath, privateFileMode); cerr != nil {
			cleanup()
			return fmt.Errorf("sqlitedb: chmod backup file: %w", cerr)
		}
		if rerr := atomicfile.RenameWithRetry(tmpPath, dst); rerr != nil {
			cleanup()
			return fmt.Errorf("sqlitedb: commit backup file: %w", rerr)
		}
		return nil
	}
	cleanup()
	if !isSQLiteAuthDenied(err) {
		return fmt.Errorf("sqlitedb: vacuum into backup: %w", err)
	}

	if isInMemoryPath(srcPath) {
		return exportLogicalSnapshot(ctx, rw, dst)
	}
	return snapshotDiskDatabaseAtomic(ctx, rw, srcPath, dst)
}

func snapshotDiskDatabaseAtomic(ctx context.Context, rw *sqlite.DB, srcPath, dstPath string) error {
	fullyCheckpointed, err := waitTruncateCheckpoint(ctx, rw, 4)
	if err != nil {
		return err
	}
	if !fullyCheckpointed {
		return exportLogicalSnapshot(ctx, rw, dstPath)
	}

	tmpPath, err := nextBackupTempPath(dstPath, "snap")
	if err != nil {
		return err
	}
	cleanup := func() { removeSQLiteTempFiles(tmpPath) }

	if err := copyFileAtomicPrivate(srcPath, tmpPath); err != nil {
		cleanup()
		return fmt.Errorf("sqlitedb: copy source database for backup: %w", err)
	}
	if err := convertSnapshotToSingleFile(ctx, tmpPath); err != nil {
		cleanup()
		return err
	}
	if err := os.Chmod(tmpPath, privateFileMode); err != nil {
		cleanup()
		return fmt.Errorf("sqlitedb: chmod snapshot backup: %w", err)
	}
	if err := atomicfile.RenameWithRetry(tmpPath, dstPath); err != nil {
		cleanup()
		return fmt.Errorf("sqlitedb: rename snapshot backup: %w", err)
	}
	return nil
}

func waitTruncateCheckpoint(ctx context.Context, rw *sqlite.DB, attempts int) (bool, error) {
	for i := 0; i < attempts; i++ {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		rows, err := rw.Query(ctx, "PRAGMA wal_checkpoint(TRUNCATE)")
		if err != nil {
			return false, fmt.Errorf("sqlitedb: wal checkpoint before backup: %w", err)
		}
		if checkpointComplete(rows.Values) {
			return true, nil
		}
		if i+1 < attempts {
			timer := time.NewTimer(time.Duration(i+1) * 15 * time.Millisecond)
			select {
			case <-ctx.Done():
				timer.Stop()
				return false, ctx.Err()
			case <-timer.C:
			}
		}
	}
	return false, nil
}

func convertSnapshotToSingleFile(ctx context.Context, dbPath string) error {
	snapDB, err := sqlite.Open(ctx, dbPath, sqlite.OpenOptions{BusyTimeout: DefaultBusyTimeout})
	if err != nil {
		return fmt.Errorf("sqlitedb: open backup snapshot: %w", err)
	}
	if _, err := snapDB.Query(ctx, "PRAGMA journal_mode = DELETE"); err != nil {
		_ = snapDB.Close()
		return fmt.Errorf("sqlitedb: switch backup journal_mode: %w", err)
	}
	if err := snapDB.Close(); err != nil {
		return fmt.Errorf("sqlitedb: close backup snapshot: %w", err)
	}
	_ = os.Remove(dbPath + "-wal")
	_ = os.Remove(dbPath + "-shm")
	return nil
}

// exportLogicalSnapshot 通过读取源库 sqlite_master 元数据、user_version 与全表数据，
// 生成完整可读的单文件逻辑热备（用于内存库或存在长期只读事务阻塞 WAL checkpoint 的场景）。
func exportLogicalSnapshot(ctx context.Context, src *sqlite.DB, dstPath string) error {
	tmpPath, err := nextBackupTempPath(dstPath, "logical")
	if err != nil {
		return err
	}
	cleanup := func() { removeSQLiteTempFiles(tmpPath) }

	dstDB, err := sqlite.Open(ctx, tmpPath, sqlite.OpenOptions{BusyTimeout: DefaultBusyTimeout})
	if err != nil {
		cleanup()
		return fmt.Errorf("sqlitedb: open logical backup db: %w", err)
	}
	closeDst := func() error {
		if dstDB == nil {
			return nil
		}
		cerr := dstDB.Close()
		dstDB = nil
		return cerr
	}
	defer func() {
		if dstDB != nil {
			_ = dstDB.Close()
		}
	}()

	if _, err := dstDB.Query(ctx, "PRAGMA foreign_keys = OFF"); err != nil {
		cleanup()
		return fmt.Errorf("sqlitedb: disable fk on logical backup: %w", err)
	}
	if err := copyLogicalObjectsAndData(ctx, src, dstDB); err != nil {
		_ = closeDst()
		cleanup()
		return err
	}
	if _, err := dstDB.Query(ctx, "PRAGMA journal_mode = DELETE"); err != nil {
		_ = closeDst()
		cleanup()
		return fmt.Errorf("sqlitedb: finalize logical backup journal_mode: %w", err)
	}
	if err := closeDst(); err != nil {
		cleanup()
		return fmt.Errorf("sqlitedb: close logical backup db: %w", err)
	}
	_ = os.Remove(tmpPath + "-wal")
	_ = os.Remove(tmpPath + "-shm")
	if err := os.Chmod(tmpPath, privateFileMode); err != nil {
		cleanup()
		return fmt.Errorf("sqlitedb: chmod logical backup: %w", err)
	}
	if err := atomicfile.RenameWithRetry(tmpPath, dstPath); err != nil {
		cleanup()
		return fmt.Errorf("sqlitedb: commit logical backup: %w", err)
	}
	return nil
}

func copyLogicalObjectsAndData(ctx context.Context, src, dst *sqlite.DB) error {
	userVer, err := readUserVersion(ctx, src)
	if err != nil {
		return err
	}
	tables, err := src.Query(ctx, `
		SELECT name, sql FROM sqlite_master
		WHERE type = 'table' AND name NOT LIKE 'sqlite_%' AND sql IS NOT NULL
		ORDER BY rowid ASC
	`)
	if err != nil {
		return fmt.Errorf("sqlitedb: list tables for logical backup: %w", err)
	}
	virtualTables := make(map[string]bool)
	for _, r := range tables.Values {
		row := RowOf(r)
		if isVirtualTableDDL(row.String(1)) {
			virtualTables[row.String(0)] = true
		}
	}
	for _, r := range tables.Values {
		row := RowOf(r)
		tableName := row.String(0)
		ddl := row.String(1)
		if strings.TrimSpace(ddl) == "" || isFTSShadowTable(tableName, virtualTables) {
			continue
		}
		if _, err := dst.Query(ctx, ddl); err != nil {
			return fmt.Errorf("sqlitedb: recreate table %s: %w", tableName, err)
		}
	}
	for _, r := range tables.Values {
		tableName := RowOf(r).String(0)
		if isFTSShadowTable(tableName, virtualTables) {
			continue
		}
		if err := copyTableRows(ctx, src, dst, tableName, virtualTables[tableName]); err != nil {
			return err
		}
	}
	if err := copySQLiteSequence(ctx, src, dst); err != nil {
		return err
	}
	extras, err := src.Query(ctx, `
		SELECT type, name, sql FROM sqlite_master
		WHERE type IN ('index', 'trigger', 'view') AND name NOT LIKE 'sqlite_%' AND sql IS NOT NULL
		ORDER BY CASE type WHEN 'index' THEN 1 WHEN 'view' THEN 2 ELSE 3 END, rowid ASC
	`)
	if err != nil {
		return fmt.Errorf("sqlitedb: list schema objects for logical backup: %w", err)
	}
	for _, r := range extras.Values {
		row := RowOf(r)
		ddl := row.String(2)
		if strings.TrimSpace(ddl) == "" {
			continue
		}
		if _, err := dst.Query(ctx, ddl); err != nil {
			return fmt.Errorf("sqlitedb: recreate %s %s: %w", row.String(0), row.String(1), err)
		}
	}
	if userVer > 0 {
		if _, err := dst.Query(ctx, fmt.Sprintf("PRAGMA user_version = %d", userVer)); err != nil {
			return fmt.Errorf("sqlitedb: set user_version on logical backup: %w", err)
		}
	}
	return nil
}

func isVirtualTableDDL(ddl string) bool {
	fields := strings.Fields(strings.ToUpper(ddl))
	return len(fields) >= 3 && fields[0] == "CREATE" && fields[1] == "VIRTUAL" && fields[2] == "TABLE"
}

// isFTSShadowTable 识别 SQLite FTS 虚拟表自动生成的影子表，避免逻辑快照重复建表冲突或破坏内部索引。
func isFTSShadowTable(name string, virtualTables map[string]bool) bool {
	for vt := range virtualTables {
		if !strings.HasPrefix(name, vt+"_") {
			continue
		}
		switch name[len(vt)+1:] {
		case "data", "idx", "content", "docsize", "config", "segments", "segdir", "stat":
			return true
		}
	}
	return false
}

func copySQLiteSequence(ctx context.Context, src, dst *sqlite.DB) error {
	srcHas, err := hasTable(ctx, src, "sqlite_sequence")
	if err != nil {
		return fmt.Errorf("sqlitedb: check source sqlite_sequence: %w", err)
	}
	if !srcHas {
		return nil
	}
	dstHas, err := hasTable(ctx, dst, "sqlite_sequence")
	if err != nil {
		return fmt.Errorf("sqlitedb: check backup sqlite_sequence: %w", err)
	}
	if !dstHas {
		return nil
	}
	seqRows, err := src.Query(ctx, `SELECT name, seq FROM sqlite_sequence`)
	if err != nil {
		return fmt.Errorf("sqlitedb: read sqlite_sequence for backup: %w", err)
	}
	stmts := make([]sqlite.Statement, 0, len(seqRows.Values)+1)
	// 先清掉 copyTableRows 写入期间自动推算出的序列值，再按源库高水位原样还原，避免删除尾行后备份库的自增主键回退。
	stmts = append(stmts, sqlite.Statement{SQL: `DELETE FROM sqlite_sequence`})
	for _, r := range seqRows.Values {
		row := RowOf(r)
		stmts = append(stmts, sqlite.Statement{
			SQL:  `INSERT INTO sqlite_sequence (name, seq) VALUES (?, ?)`,
			Args: []any{row.String(0), row.Int64(1)},
		})
	}
	if _, err := dst.Transaction(ctx, stmts); err != nil {
		return fmt.Errorf("sqlitedb: write sqlite_sequence into backup: %w", err)
	}
	return nil
}

func hasTable(ctx context.Context, db *sqlite.DB, tableName string) (bool, error) {
	rows, err := db.Query(ctx, `SELECT 1 FROM sqlite_master WHERE type = 'table' AND name = ? LIMIT 1`, tableName)
	if err != nil {
		return false, err
	}
	return len(rows.Values) > 0, nil
}

func copyTableRows(ctx context.Context, src, dst *sqlite.DB, tableName string, includeRowID bool) error {
	const batchSize = 250
	quotedTable := quoteIdent(tableName)
	useKeyset := true
	hasCursor := false
	var lastRowID int64
	offset := 0
	var insertSQL string

	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		var (
			rows sqlite.Rows
			err  error
		)
		if useKeyset {
			cursorExpr := "_rowid_ AS __plume_backup_rowid"
			orderCol := "_rowid_"
			if includeRowID {
				// FTS5 虚表依赖显式 rowid 与主表主键对齐，逻辑复制必须显式携带 rowid。
				cursorExpr = "rowid"
				orderCol = "rowid"
			}
			query := fmt.Sprintf("SELECT %s, * FROM %s", cursorExpr, quotedTable)
			var args []any
			if hasCursor {
				query += fmt.Sprintf(" WHERE %s > ?", orderCol)
				args = append(args, lastRowID)
			}
			query += fmt.Sprintf(" ORDER BY %s ASC LIMIT ?", orderCol)
			args = append(args, batchSize)
			rows, err = src.Query(ctx, query, args...)
			if err != nil && !includeRowID && !hasCursor && isMissingRowIDError(err) {
				// WITHOUT ROWID 表无隐式 _rowid_，退回分页 LIMIT/OFFSET 流式读取，仍避免整表驻留内存。
				useKeyset = false
				continue
			}
		} else {
			query := fmt.Sprintf("SELECT * FROM %s LIMIT ? OFFSET ?", quotedTable)
			rows, err = src.Query(ctx, query, batchSize, offset)
		}
		if err != nil {
			return fmt.Errorf("sqlitedb: read table %s for backup: %w", tableName, err)
		}
		if len(rows.Values) == 0 || len(rows.Columns) == 0 {
			return nil
		}

		colStart := 0
		if useKeyset && !includeRowID {
			colStart = 1
		}
		targetCols := rows.Columns[colStart:]
		if insertSQL == "" {
			if len(targetCols) == 0 {
				return nil
			}
			quotedCols := make([]string, len(targetCols))
			placeholders := make([]string, len(targetCols))
			for i, col := range targetCols {
				quotedCols[i] = quoteIdent(col)
				placeholders[i] = "?"
			}
			insertSQL = fmt.Sprintf(
				"INSERT INTO %s (%s) VALUES (%s)",
				quotedTable,
				strings.Join(quotedCols, ", "),
				strings.Join(placeholders, ", "),
			)
		}

		stmts := make([]sqlite.Statement, 0, len(rows.Values))
		for _, vals := range rows.Values {
			args := make([]any, len(targetCols))
			copy(args, vals[colStart:])
			stmts = append(stmts, sqlite.Statement{SQL: insertSQL, Args: args})
		}
		if _, err := dst.Transaction(ctx, stmts); err != nil {
			return fmt.Errorf("sqlitedb: write table %s into backup: %w", tableName, err)
		}
		if useKeyset {
			lastRowID = RowOf(rows.Values[len(rows.Values)-1]).Int64(0)
			hasCursor = true
		} else {
			offset += len(rows.Values)
		}
		if len(rows.Values) < batchSize {
			return nil
		}
	}
}

func isMissingRowIDError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "no such column: _rowid_") || strings.Contains(msg, "no such column: rowid")
}

func quoteIdent(ident string) string {
	return `"` + strings.ReplaceAll(ident, `"`, `""`) + `"`
}

func mainDatabasePath(ctx context.Context, rw *sqlite.DB) (string, error) {
	rows, err := rw.Query(ctx, "PRAGMA database_list")
	if err != nil {
		return "", err
	}
	for _, r := range rows.Values {
		row := RowOf(r)
		if row.String(1) == "main" {
			return row.String(2), nil
		}
	}
	return "", nil
}

func backupBeforeUpgrade(ctx context.Context, rw *sqlite.DB, dbPath string, fromVersion int) (string, error) {
	dst := fmt.Sprintf("%s.v%d.bak", dbPath, fromVersion)
	if _, err := os.Stat(dst); err == nil {
		dst = fmt.Sprintf("%s.v%d-%d.bak", dbPath, fromVersion, time.Now().UnixMilli())
	}
	if err := VacuumIntoBackup(ctx, rw, dst); err != nil {
		return "", err
	}
	return dst, nil
}

func maybeCheckpointWALLocked(ctx context.Context, rw *sqlite.DB, dbPath string, threshold int64) (bool, error) {
	if rw == nil || isInMemoryPath(dbPath) || threshold <= 0 {
		return false, nil
	}
	info, err := os.Stat(dbPath + "-wal")
	if err != nil || info.Size() < threshold {
		return false, nil
	}
	if _, err := rw.Query(ctx, "PRAGMA wal_checkpoint(TRUNCATE)"); err != nil {
		return false, fmt.Errorf("sqlitedb: auto wal checkpoint: %w", err)
	}
	return true, nil
}

func checkpointComplete(rows [][]any) bool {
	// PRAGMA wal_checkpoint(TRUNCATE) 正常必返回 (busy, log, checkpointed) 三列；空行或短行按未完成 fail-closed 处理。
	if len(rows) == 0 || len(rows[0]) < 3 {
		return false
	}
	row := RowOf(rows[0])
	busy := row.Int(0)
	logFrames := row.Int(1)
	checkpointed := row.Int(2)
	return busy == 0 && (logFrames <= 0 || checkpointed >= logFrames)
}

func isSQLiteAuthDenied(err error) bool {
	if err == nil {
		return false
	}
	var sqlErr *sqlite.Error
	if errors.As(err, &sqlErr) && sqlErr.Code == 23 {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "authorization denied") || strings.Contains(msg, "code 23")
}

func copyFileAtomicPrivate(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()

	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, privateFileMode)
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

func nextBackupTempPath(dstPath, tag string) (string, error) {
	var raw [backupRandBytes]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", fmt.Errorf("sqlitedb: generate backup temp path: %w", err)
	}
	return fmt.Sprintf("%s.%s-%s.tmp", dstPath, tag, hex.EncodeToString(raw[:])), nil
}

func removeSQLiteTempFiles(basePath string) {
	for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
		_ = os.Remove(basePath + suffix)
	}
}

func protectSourceDatabase(srcPath, dstPath string) error {
	if isInMemoryPath(srcPath) {
		return nil
	}
	dstCanon := canonicalPath(dstPath)
	dstInfo, dstErr := os.Stat(dstPath)
	for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
		cand := srcPath + suffix
		if samePathFold(canonicalPath(cand), dstCanon) {
			return fmt.Errorf("%w: %s", ErrBackupOverwriteSource, dstPath)
		}
		if dstErr == nil {
			if srcInfo, err := os.Stat(cand); err == nil && os.SameFile(srcInfo, dstInfo) {
				return fmt.Errorf("%w: %s", ErrBackupOverwriteSource, dstPath)
			}
		}
	}
	return nil
}

func canonicalPath(p string) string {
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
