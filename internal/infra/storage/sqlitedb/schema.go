// schema.go 定义声明式 SchemaSpec / MigrationStep、未来高版本零写拒开探测、
// 新空库 BaselineDDL 一步初始化、旧库热备后逐阶迁移及表结构查询辅助。
package sqlitedb

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/egoist/mygo/plugins/sqlite"
)

// ErrSchemaTooNew 在磁盘数据库的 PRAGMA user_version 高于 SchemaSpec.CurrentVersion 时返回；
// 打开流程会在未写入任何磁盘变更前立即关闭连接，避免老版本破坏新版本数据库结构。
var ErrSchemaTooNew = errors.New("sqlitedb: schema version is newer than supported")

// SchemaTooNewError 携带磁盘实际 PRAGMA user_version 与当前支持上限，并经 Unwrap 兼容 ErrSchemaTooNew。
type SchemaTooNewError struct {
	DiskVersion      int
	SupportedVersion int
}

// Error 返回包含磁盘版本与支持上限的可读错误描述。
func (e *SchemaTooNewError) Error() string {
	return fmt.Sprintf("sqlitedb: disk schema v%d > supported v%d: %s", e.DiskVersion, e.SupportedVersion, ErrSchemaTooNew.Error())
}

// Unwrap 使 errors.Is(err, ErrSchemaTooNew) 对 SchemaTooNewError 恒成立。
func (e *SchemaTooNewError) Unwrap() error {
	return ErrSchemaTooNew
}

var sqliteFileHeader = []byte("SQLite format 3\x00")

// SchemaSpec 声明式定义单个 SQLite 数据库的完整最新基线结构与历史版本升级阶梯。
// BaselineDDL 与 Migrations 彻底解耦：全新空库仅执行 BaselineDDL，历史旧库先热备再按序执行 Migrations。
type SchemaSpec struct {
	// CurrentVersion 是当前代码支持的最高 PRAGMA user_version（0 表示不启用版本管理）。
	CurrentVersion int
	// BaselineDDL 包含最新版本的全部 CREATE TABLE / CREATE INDEX 语句（新空库一步建齐，零迁移依赖）。
	BaselineDDL []string
	// Migrations 按 ToVersion 严格升序排列；仅对已有历史数据的旧库执行 ToVersion > diskVersion 的步骤。
	Migrations []MigrationStep
}

// MigrationStep 表示将历史旧库升级到 ToVersion 的单阶迁移逻辑。
type MigrationStep struct {
	// ToVersion 是本步迁移完成后的目标 PRAGMA user_version。
	ToVersion int
	// Apply 在引擎持写锁、已完成升级前热备并开启单阶 BEGIN IMMEDIATE 事务的上下文中执行升级；
	// 返回 nil 后引擎在同一事务内自动推进 user_version 并提交，任一错误或取消均完整回滚本阶变更。
	Apply func(ctx context.Context, tx *sqlite.Tx) error
}

// TableHasColumn 检查指定表是否已包含 column 列（列名大小写不敏感），供读写连接句柄安全做表结构探测。
func TableHasColumn(ctx context.Context, db *sqlite.DB, table, column string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if db == nil {
		return false, errors.New("sqlitedb: nil database handle")
	}
	rows, err := db.Query(ctx, fmt.Sprintf("PRAGMA table_info(%s)", quoteIdent(table)))
	if err != nil {
		return false, err
	}
	return rowsHaveColumn(rows.Values, column), nil
}

// TableHasColumnTx 在活跃 SQLite 事务内检查指定表是否已包含 column 列（列名大小写不敏感），
// 供 MigrationStep.Apply 事务内安全做幂等列扩展，避免事务回调持有连接门锁期间误调 *sqlite.DB 导致死锁。
func TableHasColumnTx(ctx context.Context, tx *sqlite.Tx, table, column string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if tx == nil {
		return false, errors.New("sqlitedb: nil transaction handle")
	}
	rows, err := tx.Query(fmt.Sprintf("PRAGMA table_info(%s)", quoteIdent(table)))
	if err != nil {
		return false, err
	}
	return rowsHaveColumn(rows.Values, column), nil
}

func rowsHaveColumn(rows [][]any, column string) bool {
	for _, r := range rows {
		if strings.EqualFold(RowOf(r).String(1), column) {
			return true
		}
	}
	return false
}

func validateSchemaSpec(spec SchemaSpec) error {
	if spec.CurrentVersion < 0 {
		return fmt.Errorf("%w: negative CurrentVersion %d", ErrInvalidConfig, spec.CurrentVersion)
	}
	prev := 0
	for i, step := range spec.Migrations {
		if step.ToVersion <= 0 {
			return fmt.Errorf("%w: migration[%d] ToVersion must be positive (%d)", ErrInvalidConfig, i, step.ToVersion)
		}
		if step.ToVersion <= prev {
			return fmt.Errorf("%w: migration[%d] ToVersion %d is not strictly increasing after %d", ErrInvalidConfig, i, step.ToVersion, prev)
		}
		if spec.CurrentVersion > 0 && step.ToVersion > spec.CurrentVersion {
			return fmt.Errorf("%w: migration[%d] ToVersion %d exceeds CurrentVersion %d", ErrInvalidConfig, i, step.ToVersion, spec.CurrentVersion)
		}
		if step.Apply == nil {
			return fmt.Errorf("%w: migration[%d] (v%d) Apply is nil", ErrInvalidConfig, i, step.ToVersion)
		}
		prev = step.ToVersion
	}
	if spec.CurrentVersion > 0 && len(spec.Migrations) > 0 && prev != spec.CurrentVersion {
		return fmt.Errorf(
			"%w: last migration ToVersion %d does not match CurrentVersion %d",
			ErrInvalidConfig, prev, spec.CurrentVersion,
		)
	}
	return nil
}

// preflightExistingDiskDB 在不打开写连接、不改写磁盘任何字节的前提下，
// 拒绝非 SQLite 异构文件及高于 CurrentVersion 的未来版本数据库。
func preflightExistingDiskDB(ctx context.Context, path string, currentVersion int, busyTimeout time.Duration) error {
	info, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("sqlitedb: stat database file: %w", err)
	}
	if info.IsDir() {
		return fmt.Errorf("%w: path is a directory: %s", ErrInvalidConfig, path)
	}
	if info.Size() == 0 {
		return nil
	}
	validHeader, err := hasSQLiteHeader(path)
	if err != nil {
		return fmt.Errorf("sqlitedb: inspect database header: %w", err)
	}
	if !validHeader {
		return fmt.Errorf("sqlitedb: file is not a SQLite database: %s", path)
	}
	if currentVersion <= 0 {
		return nil
	}

	ro, err := sqlite.Open(ctx, path, sqlite.OpenOptions{ReadOnly: true, BusyTimeout: busyTimeout})
	if err != nil {
		// 仅当存在孤立 WAL 文件导致只读打开受限时，跳过预检并交由写连接在任何写 PRAGMA 前再检 user_version。
		return nil
	}
	defer func() { _ = ro.Close() }()

	diskVer, err := readUserVersion(ctx, ro)
	if err != nil {
		return fmt.Errorf("sqlitedb: read schema version: %w", err)
	}
	if diskVer > currentVersion {
		return &SchemaTooNewError{DiskVersion: diskVer, SupportedVersion: currentVersion}
	}
	return nil
}

func hasSQLiteHeader(path string) (bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer func() { _ = f.Close() }()

	var hdr [16]byte
	n, err := io.ReadFull(f, hdr[:])
	if err != nil {
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return false, nil
		}
		return false, err
	}
	return n == len(sqliteFileHeader) && bytes.Equal(hdr[:], sqliteFileHeader), nil
}

func readUserVersion(ctx context.Context, db *sqlite.DB) (int, error) {
	rows, err := db.Query(ctx, "PRAGMA user_version")
	if err != nil {
		return 0, err
	}
	if len(rows.Values) == 0 {
		return 0, nil
	}
	return RowOf(rows.Values[0]).Int(0), nil
}

func hasUserTables(ctx context.Context, db *sqlite.DB) (bool, error) {
	rows, err := db.Query(ctx, "SELECT 1 FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%' LIMIT 1")
	if err != nil {
		return false, err
	}
	return len(rows.Values) > 0, nil
}

func initOrMigrateSchema(ctx context.Context, rw *sqlite.DB, cfg Config, inMemory bool) (int, error) {
	diskVer, err := readUserVersion(ctx, rw)
	if err != nil {
		return 0, fmt.Errorf("sqlitedb: read user_version: %w", err)
	}
	spec := cfg.Schema
	if spec.CurrentVersion > 0 && diskVer > spec.CurrentVersion {
		return 0, &SchemaTooNewError{DiskVersion: diskVer, SupportedVersion: spec.CurrentVersion}
	}

	userTables, err := hasUserTables(ctx, rw)
	if err != nil {
		return 0, fmt.Errorf("sqlitedb: inspect existing tables: %w", err)
	}

	isEmptyFresh := diskVer == 0 && !userTables
	needsUpgrade := spec.CurrentVersion > 0 && !isEmptyFresh && diskVer < spec.CurrentVersion

	// 历史旧库在执行任何结构变更 PRAGMA 或 DDL 之前，先做原子热备，保障失败可无损回退。
	if needsUpgrade && !inMemory {
		if _, err := backupBeforeUpgrade(ctx, rw, cfg.Path, diskVer); err != nil {
			return 0, fmt.Errorf("sqlitedb: backup before upgrade from v%d: %w", diskVer, err)
		}
	}

	if err := applyStandardPragmas(ctx, rw, cfg, pragmaTargetState{inMemory: inMemory, isEmptyFresh: isEmptyFresh}); err != nil {
		return 0, err
	}

	if spec.CurrentVersion == 0 {
		if isEmptyFresh && len(spec.BaselineDDL) > 0 {
			if err := applyBaselineInTx(ctx, rw, spec.BaselineDDL, 0, "sqlitedb: apply baseline ddl"); err != nil {
				return 0, err
			}
		}
		return diskVer, nil
	}

	if isEmptyFresh {
		if err := applyBaselineInTx(ctx, rw, spec.BaselineDDL, spec.CurrentVersion, "sqlitedb: apply baseline ddl"); err != nil {
			return 0, err
		}
		return spec.CurrentVersion, nil
	}

	if !needsUpgrade {
		return diskVer, nil
	}

	curVer := diskVer
	appliedSteps := 0
	for _, step := range spec.Migrations {
		if step.ToVersion <= curVer {
			continue
		}
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		if err := applyMigrationStepInTx(ctx, rw, step); err != nil {
			return 0, err
		}
		curVer = step.ToVersion
		appliedSteps++
	}

	// 若旧库存在无关外部表且无匹配迁移步骤（如单版本库首次初始化），在同一事务内原子补跑幂等 BaselineDDL 并推进版本。
	var fallbackDDL []string
	if appliedSteps == 0 && len(spec.BaselineDDL) > 0 {
		fallbackDDL = spec.BaselineDDL
	}
	targetVer := 0
	if curVer < spec.CurrentVersion {
		targetVer = spec.CurrentVersion
	}
	if len(fallbackDDL) > 0 || targetVer > 0 {
		if err := applyBaselineInTx(ctx, rw, fallbackDDL, targetVer, "sqlitedb: apply baseline ddl on existing db"); err != nil {
			return 0, err
		}
		if targetVer > 0 {
			curVer = targetVer
		}
	}
	return curVer, nil
}

// applyBaselineInTx 在单个 BEGIN IMMEDIATE 事务内原子执行基线 DDL 并按需推进 PRAGMA user_version，
// 消除新库或无迁移旧库建表中途失败后留下“user_version=0 但已含半成品表”的破损重启陷阱。
func applyBaselineInTx(ctx context.Context, rw *sqlite.DB, ddl []string, targetVersion int, ddlErrPrefix string) error {
	return rw.TransactionFunc(ctx, func(tx *sqlite.Tx) error {
		if len(ddl) > 0 {
			if err := execStatementsTx(ctx, tx, ddl); err != nil {
				return fmt.Errorf("%s: %w", ddlErrPrefix, err)
			}
		}
		if targetVersion > 0 {
			return writeUserVersionTx(tx, targetVersion)
		}
		return nil
	})
}

// applyMigrationStepInTx 将单阶迁移逻辑与 PRAGMA user_version 推进合并进同一 BEGIN IMMEDIATE 事务；
// 任一语句失败、上下文取消或提交失败均由驱动原子回滚本阶 DDL/DML 与版本号。
func applyMigrationStepInTx(ctx context.Context, rw *sqlite.DB, step MigrationStep) error {
	return rw.TransactionFunc(ctx, func(tx *sqlite.Tx) error {
		if err := step.Apply(ctx, tx); err != nil {
			return fmt.Errorf("sqlitedb: migrate to v%d: %w", step.ToVersion, err)
		}
		return writeUserVersionTx(tx, step.ToVersion)
	})
}

type pragmaTargetState struct {
	inMemory     bool
	isEmptyFresh bool
}

func applyStandardPragmas(ctx context.Context, rw *sqlite.DB, cfg Config, target pragmaTargetState) error {
	var pragmas []string
	if cfg.AutoVacuumIncremental && target.isEmptyFresh {
		pragmas = append(pragmas, "PRAGMA auto_vacuum = INCREMENTAL")
	}
	pragmas = append(pragmas, "PRAGMA foreign_keys = ON")
	if !target.inMemory {
		pragmas = append(pragmas, "PRAGMA journal_mode = WAL")
	}
	pragmas = append(pragmas, "PRAGMA synchronous = NORMAL")
	pragmas = append(pragmas, fmt.Sprintf("PRAGMA busy_timeout = %d", effectiveBusyTimeout(cfg.BusyTimeout).Milliseconds()))
	pragmas = append(pragmas, "PRAGMA temp_store = MEMORY")
	if !target.inMemory {
		limit := cfg.JournalSizeLimitBytes
		if limit == 0 {
			limit = DefaultWALCheckpointThresholdBytes
		}
		if limit > 0 {
			pragmas = append(pragmas, fmt.Sprintf("PRAGMA journal_size_limit = %d", limit))
		}
	}
	pragmas = append(pragmas, cfg.ExtraPragmas...)

	if err := execStatements(ctx, rw, pragmas); err != nil {
		return fmt.Errorf("sqlitedb: apply pragmas: %w", err)
	}
	return nil
}

func writeUserVersionTx(tx *sqlite.Tx, version int) error {
	if _, err := tx.Query(fmt.Sprintf("PRAGMA user_version = %d", version)); err != nil {
		return fmt.Errorf("sqlitedb: set user_version=%d: %w", version, err)
	}
	return nil
}

func execStatements(ctx context.Context, rw *sqlite.DB, stmts []string) error {
	for _, stmt := range stmts {
		trimmed := strings.TrimSpace(stmt)
		if trimmed == "" {
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		// PRAGMA journal_mode 等语句会返回行结果，统一使用 Query 避免 Execute 拒绝返回行。
		if _, err := rw.Query(ctx, trimmed); err != nil {
			return fmt.Errorf("execute %q: %w", abbreviateSQL(trimmed), err)
		}
	}
	return nil
}

func execStatementsTx(ctx context.Context, tx *sqlite.Tx, stmts []string) error {
	for _, stmt := range stmts {
		trimmed := strings.TrimSpace(stmt)
		if trimmed == "" {
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		// 统一使用 Query 以兼容可能返回结果行的 DDL/PRAGMA 语句。
		if _, err := tx.Query(trimmed); err != nil {
			return fmt.Errorf("execute %q: %w", abbreviateSQL(trimmed), err)
		}
	}
	return nil
}

func abbreviateSQL(sql string) string {
	oneLine := strings.Join(strings.Fields(sql), " ")
	if len(oneLine) <= 96 {
		return oneLine
	}
	return oneLine[:96] + "..."
}
