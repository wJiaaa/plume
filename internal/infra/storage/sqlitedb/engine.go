// engine.go 实现 sqlitedb.Engine 的打开初始化、RW+RO 双句柄并发读写分离、
// 事务批量提交、WAL 体积阈值自动截断与安全关库生命周期管理。
package sqlitedb

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/plugins/sqlite"
)

const (
	// DefaultWALCheckpointThresholdBytes 是默认的 WAL 自动 TRUNCATE 体积阈值（16 MiB）。
	DefaultWALCheckpointThresholdBytes int64 = 16 << 20
	// DefaultBusyTimeout 是默认的 SQLite 锁等待超时时间（5 秒）。
	DefaultBusyTimeout = 5 * time.Second
)

var (
	// ErrClosed 在引擎已关闭后继续发起读写、事务或热备操作时返回。
	ErrClosed = errors.New("sqlitedb: engine is closed")
	// ErrInvalidConfig 在 Open 收到非法配置（空路径、乱序迁移步骤等）时返回。
	ErrInvalidConfig = errors.New("sqlitedb: invalid config")
)

// 导出底层纯 Go SQLite 驱动的核心类型别名，使业务包只需依赖 sqlitedb 即可完整执行查询、
// 批量事务与错误码判定，彻底消除业务包对 github.com/egoist/mygo/plugins/sqlite 的直接导入。
type (
	DB        = sqlite.DB
	Tx        = sqlite.Tx
	Statement = sqlite.Statement
	Result    = sqlite.Result
	Rows      = sqlite.Rows
	Error     = sqlite.Error
)

// Config 配置单个 sqlitedb.Engine 实例的路径、Schema 规格与 WAL 调优参数。
type Config struct {
	// Path 指定磁盘数据库路径，或内存库标识（":memory:" / "file::memory:..."）。
	Path string
	// Schema 声明最新基线 DDL、目标版本号与历史旧库迁移步骤。
	Schema SchemaSpec
	// BusyTimeout 为等待锁释放的最大时长；零值默认 DefaultBusyTimeout（5s）。
	BusyTimeout time.Duration
	// WALCheckpointThresholdBytes 为写提交后触发 PRAGMA wal_checkpoint(TRUNCATE) 的 -wal 文件体积阈值；
	// 零值默认 DefaultWALCheckpointThresholdBytes（16 MiB），负值禁用自动截断。
	WALCheckpointThresholdBytes int64
	// WALCheckInterval 控制每隔多少次写提交探测一次 -wal 体积；<= 1 表示每次写提交后均轻量探测。
	WALCheckInterval uint64
	// JournalSizeLimitBytes 为 PRAGMA journal_size_limit 上限；零值默认 16 MiB，负值跳过设置。
	JournalSizeLimitBytes int64
	// AutoVacuumIncremental 为 true 时在全新空库初始化阶段启用 PRAGMA auto_vacuum = INCREMENTAL。
	AutoVacuumIncremental bool
	// ExtraPragmas 为可选附加连接级 PRAGMA，在标准 PRAGMA 之后依次执行。
	ExtraPragmas []string
}

// Engine 封装单个 SQLite 数据库的 RW+RO 双句柄并发引擎与完整生命周期。
// 所有导出方法均可在任意 goroutine 中安全并发调用：
//   - QueryRO / QueryRowsRO / QueryRowRO 仅持 lifeMu.RLock，在磁盘库上经独立 ro 句柄与写操作 100% 并行；
//   - ExecWrite / Tx / Backup / CheckpointTruncate 持 lifeMu.RLock + writeMu.Lock，保证写路径串行化；
//   - Close 持 lifeMu.Lock + writeMu.Lock，排空并关闭读写双句柄，支持安全重复调用。
type Engine struct {
	lifeMu            sync.RWMutex
	writeMu           sync.Mutex
	rw                *sqlite.DB
	ro                *sqlite.DB
	roOwned           bool
	path              string
	inMemory          bool
	schemaVersion     int
	walThresholdBytes atomic.Int64
	walCheckInterval  uint64
	writeOps          atomic.Uint64
	walCheckPending   atomic.Bool
	closed            bool
}

// Open 打开或初始化指定配置的 SQLite 数据库，依次执行未来版本零写预检、
// 目录 0700 / 文件 0600 权限保障、旧库升级前热备、标准 WAL PRAGMA、Schema 初始化/迁移，
// 并为磁盘库打开独立 WAL 只读连接 ro。任一步骤失败均自动关闭已打开连接并返回错误。
func Open(ctx context.Context, cfg Config) (*Engine, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	rawPath := strings.TrimSpace(cfg.Path)
	if rawPath == "" {
		return nil, fmt.Errorf("%w: path is empty", ErrInvalidConfig)
	}
	if err := validateSchemaSpec(cfg.Schema); err != nil {
		return nil, err
	}

	inMem := isInMemoryPath(rawPath)
	cleanPath := rawPath
	if !inMem {
		cleanPath = filepath.Clean(rawPath)
	}
	cfg.Path = cleanPath
	busyTimeout := effectiveBusyTimeout(cfg.BusyTimeout)

	if !inMem {
		if err := ensurePrivateDir(filepath.Dir(cleanPath)); err != nil {
			return nil, fmt.Errorf("sqlitedb: create parent dir: %w", err)
		}
		if err := preflightExistingDiskDB(ctx, cleanPath, cfg.Schema.CurrentVersion, busyTimeout); err != nil {
			return nil, err
		}
	}

	rw, err := sqlite.Open(ctx, cleanPath, sqlite.OpenOptions{BusyTimeout: busyTimeout})
	if err != nil {
		return nil, fmt.Errorf("sqlitedb: open rw connection: %w", err)
	}

	ver, err := initOrMigrateSchema(ctx, rw, cfg, inMem)
	if err != nil {
		_ = rw.Close()
		return nil, err
	}

	ro := rw
	roOwned := false
	if !inMem {
		if err := tightenPrivateFilePermissions(cleanPath); err != nil {
			_ = rw.Close()
			return nil, err
		}
		roConn, roErr := openReadOnlyHandle(ctx, cleanPath, busyTimeout)
		if roErr != nil {
			_ = rw.Close()
			return nil, roErr
		}
		ro = roConn
		roOwned = true
	}

	threshold := cfg.WALCheckpointThresholdBytes
	if threshold == 0 {
		threshold = DefaultWALCheckpointThresholdBytes
	}
	interval := cfg.WALCheckInterval
	if interval == 0 {
		interval = 1
	}

	eng := &Engine{
		rw:               rw,
		ro:               ro,
		roOwned:          roOwned,
		path:             cleanPath,
		inMemory:         inMem,
		schemaVersion:    ver,
		walCheckInterval: interval,
	}
	eng.walThresholdBytes.Store(threshold)
	return eng, nil
}

// Path 返回当前打开的数据库路径（或内存库标识）。
func (e *Engine) Path() string {
	if e == nil {
		return ""
	}
	return e.path
}

// SchemaVersion 返回打开并完成迁移后的当前数据库 schema 版本号。
func (e *Engine) SchemaVersion() int {
	if e == nil {
		return 0
	}
	return e.schemaVersion
}

// HasSeparateReadOnly 报告当前引擎是否已为磁盘库启用独立的只读 WAL 连接句柄。
func (e *Engine) HasSeparateReadOnly() bool {
	if e == nil {
		return false
	}
	e.lifeMu.RLock()
	defer e.lifeMu.RUnlock()
	return !e.closed && e.roOwned && e.ro != nil && e.ro != e.rw
}

// ReadSchemaVersion 实时查询数据库的 PRAGMA user_version。
func (e *Engine) ReadSchemaVersion(ctx context.Context) (int, error) {
	var ver int
	err := e.QueryRO(ctx, func(ro *sqlite.DB) error {
		v, rerr := readUserVersion(ctx, ro)
		if rerr != nil {
			return rerr
		}
		ver = v
		return nil
	})
	return ver, err
}

// SetWALCheckpointThresholdBytes 动态更新写提交后自动触发 WAL TRUNCATE 的字节阈值（<= 0 禁用自动截断）。
func (e *Engine) SetWALCheckpointThresholdBytes(bytes int64) {
	if e == nil {
		return
	}
	e.walThresholdBytes.Store(bytes)
	if bytes > 0 {
		e.walCheckPending.Store(true)
	}
}

// ProtectSourcePath 校验导出或热备目标路径是否命中当前数据库或其 -wal/-shm/-journal 伴随文件。
func (e *Engine) ProtectSourcePath(dstPath string) error {
	if e == nil {
		return nil
	}
	return protectSourceDatabase(e.path, dstPath)
}

// QueryRO 使用独立只读 WAL 句柄执行只读回调 fn，不获取 writeMu，
// 允许任意数量并发读查询与写事务并行执行；内存库透明回退复用 rw。
func (e *Engine) QueryRO(ctx context.Context, fn func(ro *sqlite.DB) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if e == nil {
		return ErrClosed
	}
	if fn == nil {
		return errors.New("sqlitedb: nil QueryRO callback")
	}

	e.lifeMu.RLock()
	defer e.lifeMu.RUnlock()
	if e.closed || e.ro == nil {
		return ErrClosed
	}
	return fn(e.ro)
}

// QueryRowsRO 是经只读句柄执行单条只读 SQL 并返回全部结果行的便捷方法。
func (e *Engine) QueryRowsRO(ctx context.Context, sql string, args ...any) (sqlite.Rows, error) {
	var out sqlite.Rows
	err := e.QueryRO(ctx, func(ro *sqlite.DB) error {
		rows, qerr := ro.Query(ctx, sql, args...)
		if qerr != nil {
			return qerr
		}
		out = rows
		return nil
	})
	return out, err
}

// QueryRowRO 是经只读句柄读取首行结果的便捷方法；未命中任何行时返回 (nil, false, nil)。
func (e *Engine) QueryRowRO(ctx context.Context, sql string, args ...any) (Row, bool, error) {
	rows, err := e.QueryRowsRO(ctx, sql, args...)
	if err != nil {
		return nil, false, err
	}
	if len(rows.Values) == 0 {
		return nil, false, nil
	}
	return RowOf(rows.Values[0]), true, nil
}

// ExecWrite 在写锁保护下执行写入回调 fn，支持自由组合读取校验、单条写与 rw.Transaction 原子批提交；
// 回调成功返回后自动按配置周期轻量探测 -wal 体积并在超阈时执行 TRUNCATE checkpoint。
func (e *Engine) ExecWrite(ctx context.Context, fn func(rw *sqlite.DB) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if e == nil {
		return ErrClosed
	}
	if fn == nil {
		return errors.New("sqlitedb: nil ExecWrite callback")
	}

	e.lifeMu.RLock()
	defer e.lifeMu.RUnlock()
	e.writeMu.Lock()
	defer e.writeMu.Unlock()
	if e.closed || e.rw == nil {
		return ErrClosed
	}
	if err := fn(e.rw); err != nil {
		return err
	}
	e.afterWriteLocked(ctx)
	return nil
}

// Tx 在写锁保护下以 BEGIN IMMEDIATE / COMMIT / ROLLBACK 语义原子执行一组参数化语句。
// 任一语句失败或 ctx 取消均自动回滚全部变更；提交成功后自动探测 WAL 体积阈值。
func (e *Engine) Tx(ctx context.Context, stmts []sqlite.Statement) ([]sqlite.Result, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if e == nil {
		return nil, ErrClosed
	}

	e.lifeMu.RLock()
	defer e.lifeMu.RUnlock()
	e.writeMu.Lock()
	defer e.writeMu.Unlock()
	if e.closed || e.rw == nil {
		return nil, ErrClosed
	}
	results, err := e.rw.Transaction(ctx, stmts)
	if err != nil {
		return nil, err
	}
	e.afterWriteLocked(ctx)
	return results, nil
}

// CheckpointIfNeeded 检测 -wal 文件体积是否达到阈值并在超阈时执行 PRAGMA wal_checkpoint(TRUNCATE)。
func (e *Engine) CheckpointIfNeeded(ctx context.Context) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if e == nil {
		return false, ErrClosed
	}

	e.lifeMu.RLock()
	defer e.lifeMu.RUnlock()
	e.writeMu.Lock()
	defer e.writeMu.Unlock()
	if e.closed || e.rw == nil {
		return false, ErrClosed
	}
	return maybeCheckpointWALLocked(ctx, e.rw, e.path, e.walThresholdBytes.Load())
}

// CheckpointTruncate 在写锁保护下显式执行一次 PRAGMA wal_checkpoint(TRUNCATE)。
func (e *Engine) CheckpointTruncate(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if e == nil {
		return ErrClosed
	}

	e.lifeMu.RLock()
	defer e.lifeMu.RUnlock()
	e.writeMu.Lock()
	defer e.writeMu.Unlock()
	if e.closed || e.rw == nil {
		return ErrClosed
	}
	if e.inMemory {
		return nil
	}
	_, err := e.rw.Query(ctx, "PRAGMA wal_checkpoint(TRUNCATE)")
	return err
}

// Backup 在写锁保护下为当前数据库生成 0600 权限的独立单文件原子热备到 dstPath。
func (e *Engine) Backup(ctx context.Context, dstPath string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if e == nil {
		return ErrClosed
	}

	e.lifeMu.RLock()
	defer e.lifeMu.RUnlock()
	e.writeMu.Lock()
	defer e.writeMu.Unlock()
	if e.closed || e.rw == nil {
		return ErrClosed
	}
	return VacuumIntoBackup(ctx, e.rw, dstPath)
}

// Close 等待在途读写操作结束并关闭只读与写双句柄；可安全重复或并发调用。
func (e *Engine) Close() error {
	if e == nil {
		return nil
	}
	e.lifeMu.Lock()
	defer e.lifeMu.Unlock()
	e.writeMu.Lock()
	defer e.writeMu.Unlock()
	if e.closed {
		return nil
	}
	e.closed = true

	var roErr error
	if e.roOwned && e.ro != nil {
		roErr = e.ro.Close()
	}
	e.ro = nil
	e.roOwned = false

	var rwErr error
	if e.rw != nil {
		rwErr = e.rw.Close()
		e.rw = nil
	}
	return errors.Join(roErr, rwErr)
}

// CloseAsSingleFile 先关闭只读连接以解除 WAL 占位，再将主库切换为 DELETE 单文件日志模式并关闭写连接，
// 供单会话/快照导出场景生成不依赖 -wal/-shm 伴随文件的独立单文件 SQLite 产物。
func (e *Engine) CloseAsSingleFile(ctx context.Context) error {
	if e == nil {
		return nil
	}
	e.lifeMu.Lock()
	defer e.lifeMu.Unlock()
	e.writeMu.Lock()
	defer e.writeMu.Unlock()
	if e.closed {
		return nil
	}
	e.closed = true

	var roErr error
	if e.roOwned && e.ro != nil {
		roErr = e.ro.Close()
	}
	e.ro = nil
	e.roOwned = false

	var finalizeErr error
	checkpointOK := false
	if e.rw != nil && !e.inMemory {
		finalizeErr = finalizeSingleFileWAL(ctx, e.rw)
		checkpointOK = finalizeErr == nil
	}

	var rwErr error
	if e.rw != nil {
		rwErr = e.rw.Close()
		e.rw = nil
	}
	// 仅在 WAL 已完整截断、journal_mode 已切回 DELETE 且写句柄成功关闭后，才安全移除伴随文件，防止误删未刷盘帧。
	if !e.inMemory && e.path != "" && finalizeErr == nil && checkpointOK && rwErr == nil {
		_ = os.Remove(e.path + "-wal")
		_ = os.Remove(e.path + "-shm")
	}
	return errors.Join(roErr, finalizeErr, rwErr)
}

func finalizeSingleFileWAL(ctx context.Context, rw *sqlite.DB) error {
	ckptRows, err := rw.Query(ctx, "PRAGMA wal_checkpoint(TRUNCATE)")
	if err != nil {
		return err
	}
	if !checkpointComplete(ckptRows.Values) {
		return errors.New("sqlitedb: wal_checkpoint(TRUNCATE) incomplete during single-file close")
	}
	jmRows, err := rw.Query(ctx, "PRAGMA journal_mode = DELETE")
	if err != nil {
		return err
	}
	gotMode := ""
	if len(jmRows.Values) > 0 {
		gotMode = RowOf(jmRows.Values[0]).String(0)
	}
	if !strings.EqualFold(gotMode, "delete") {
		return fmt.Errorf("sqlitedb: journal_mode remained %q instead of DELETE", gotMode)
	}
	return nil
}

func (e *Engine) afterWriteLocked(ctx context.Context) {
	threshold := e.walThresholdBytes.Load()
	if e.inMemory || threshold <= 0 {
		return
	}
	n := e.writeOps.Add(1)
	forceProbe := e.walCheckPending.Swap(false)
	if !forceProbe && e.walCheckInterval > 1 && n%e.walCheckInterval != 0 {
		return
	}
	// 自动截断仅作空间回收优化，不覆盖已提交写入结果；即便存在活跃长读连接导致延后，下次写入仍会重试。
	_, _ = maybeCheckpointWALLocked(ctx, e.rw, e.path, threshold)
}

func openReadOnlyHandle(ctx context.Context, path string, busyTimeout time.Duration) (*sqlite.DB, error) {
	ro, err := sqlite.Open(ctx, path, sqlite.OpenOptions{
		ReadOnly:    true,
		BusyTimeout: busyTimeout,
	})
	if err != nil {
		return nil, fmt.Errorf("sqlitedb: open ro connection: %w", err)
	}
	for _, stmt := range []string{
		"PRAGMA query_only = ON",
		"PRAGMA temp_store = MEMORY",
	} {
		if _, perr := ro.Query(ctx, stmt); perr != nil {
			_ = ro.Close()
			return nil, fmt.Errorf("sqlitedb: configure ro connection (%s): %w", stmt, perr)
		}
	}
	return ro, nil
}

func effectiveBusyTimeout(d time.Duration) time.Duration {
	if d <= 0 {
		return DefaultBusyTimeout
	}
	return d
}

func isInMemoryPath(path string) bool {
	p := strings.TrimSpace(path)
	return p == "" || p == ":memory:" || strings.HasPrefix(p, "file::memory:")
}

func ensurePrivateDir(dir string) error {
	if dir == "" || dir == "." {
		return nil
	}
	existed := true
	if _, err := os.Stat(dir); errors.Is(err, os.ErrNotExist) {
		existed = false
	}
	if err := os.MkdirAll(dir, privateDirMode); err != nil {
		return err
	}
	if !existed {
		if err := os.Chmod(dir, privateDirMode); err != nil {
			return err
		}
	}
	return nil
}

func tightenPrivateFilePermissions(dbPath string) error {
	if err := os.Chmod(dbPath, privateFileMode); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("sqlitedb: chmod database file: %w", err)
	}
	// 同步收紧可能已创建的 WAL/SHM 伴随文件权限，不存在时安全忽略。
	for _, suffix := range []string{"-wal", "-shm"} {
		_ = os.Chmod(dbPath+suffix, privateFileMode)
	}
	return nil
}
