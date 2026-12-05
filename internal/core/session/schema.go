// schema.go 定义 sessions.db 版本常量、建表迁移、升级前 VACUUM INTO 热备与 PRAGMA user_version 安全校验。
package session

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/egoist/mygo/plugins/sqlite"

	"plume/internal/core/llm"
	"plume/internal/infra/locales"
)

// CurrentSchemaVersion 是当前 Plume 支持的 sessions.db 最高 schema 版本。
const CurrentSchemaVersion = 5

// ErrSchemaTooNew 在磁盘上的 sessions.db 版本高于 CurrentSchemaVersion 时返回，提示用户升级而不修改数据库文件。
var ErrSchemaTooNew = errors.New("session schema version is newer than supported")

// mygo 的 sqlite 一次只执行一条语句，所以按条列。
var setup = []string{
	"PRAGMA auto_vacuum = INCREMENTAL",
	"PRAGMA foreign_keys = ON",
	"PRAGMA journal_mode = WAL",
	"PRAGMA synchronous = NORMAL",
	"PRAGMA journal_size_limit = 16777216",
	"PRAGMA busy_timeout = 5000",
	`CREATE TABLE IF NOT EXISTS sessions (
		id TEXT PRIMARY KEY,
		updated_at INTEGER NOT NULL,
		summary TEXT NOT NULL,
		context TEXT,
		parent_id TEXT NOT NULL DEFAULT ''
	)`,
	`CREATE TABLE IF NOT EXISTS records (
		id INTEGER PRIMARY KEY,
		session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
		seq INTEGER NOT NULL,
		body TEXT NOT NULL,
		UNIQUE (session_id, seq)
	)`,
	`CREATE TABLE IF NOT EXISTS queue (
		id TEXT PRIMARY KEY,
		session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
		seq INTEGER NOT NULL,
		body TEXT NOT NULL,
		created_at INTEGER NOT NULL
	)`,
	`CREATE TABLE IF NOT EXISTS media_refs (
		session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
		media_path TEXT NOT NULL,
		PRIMARY KEY (session_id, media_path)
	)`,
	`CREATE INDEX IF NOT EXISTS idx_media_refs_path ON media_refs(media_path)`,
	`CREATE TABLE IF NOT EXISTS drafts (
		session_id TEXT PRIMARY KEY REFERENCES sessions(id) ON DELETE CASCADE,
		head TEXT NOT NULL,
		updated_at INTEGER NOT NULL
	)`,
	`CREATE TABLE IF NOT EXISTS draft_chunks (
		session_id TEXT NOT NULL REFERENCES drafts(session_id) ON DELETE CASCADE,
		n INTEGER NOT NULL,
		body TEXT NOT NULL,
		PRIMARY KEY (session_id, n)
	)`,
	// spend 账本表故意不设外键约束：删除会话或撤回消息时保留完整历史费用与用量记录。
	`CREATE TABLE IF NOT EXISTS spend (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		session_id TEXT,
		ts INTEGER NOT NULL,
		provider TEXT NOT NULL,
		model TEXT NOT NULL,
		input INTEGER NOT NULL,
		output INTEGER NOT NULL,
		cache_read INTEGER NOT NULL,
		cache_write INTEGER NOT NULL,
		cost REAL NOT NULL,
		priced INTEGER NOT NULL,
		attempt_output INTEGER NOT NULL,
		stream_ms INTEGER,
		first_token_ms INTEGER,
		duration_ms INTEGER,
		thinking_ms INTEGER,
		prompt INTEGER,
		part_system REAL,
		part_instructions REAL,
		part_skills REAL,
		part_tool_defs REAL,
		part_user REAL,
		part_injected REAL,
		part_assistant REAL,
		part_tool_results REAL,
		part_output_thinking REAL,
		part_output_reply REAL,
		turns INTEGER,
		tools INTEGER,
		tool_errors INTEGER,
		tool_ms INTEGER,
		miss_tokens INTEGER,
		miss_cost REAL,
		miss_cause TEXT
	)`,
	`CREATE INDEX IF NOT EXISTS idx_spend_session_id ON spend(session_id)`,
	`CREATE INDEX IF NOT EXISTS idx_spend_ts ON spend(ts)`,
	`CREATE TABLE IF NOT EXISTS native_ui_states (
		session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
		block_key TEXT NOT NULL,
		state_json TEXT NOT NULL,
		updated_at INTEGER NOT NULL,
		PRIMARY KEY (session_id, block_key)
	)`,
	`CREATE INDEX IF NOT EXISTS idx_native_ui_states_session ON native_ui_states(session_id, updated_at DESC)`,
}

// Open 打开 path 的会话库并执行 PRAGMA user_version 校验、升级前热备份、建表迁移与崩溃草稿恢复；
// 若库版本高于当前代码支持上限，立即关闭且不写入任何变更。
func Open(ctx context.Context, path string) (*Store, error) {
	return openStore(ctx, path, true)
}

func openStore(ctx context.Context, path string, runRecovery bool) (*Store, error) {
	db, err := sqlite.Open(ctx, path, sqlite.OpenOptions{})
	if err != nil {
		return nil, locales.Wrap(locales.SessionErrOpenDB(path, err.Error()), err)
	}
	// 先设置纯连接级 busy_timeout（不修改磁盘库文件），避免短暂锁竞争直接触发致命启动退出。
	_, _ = db.Query(ctx, "PRAGMA busy_timeout = 5000")
	verRows, err := db.Query(ctx, "PRAGMA user_version")
	if err != nil {
		_ = db.Close()
		return nil, locales.Wrap(locales.SessionErrOpenDB(path, err.Error()), err)
	}
	curVer := 0
	if len(verRows.Values) > 0 && len(verRows.Values[0]) > 0 {
		curVer = asInt(verRows.Values[0][0])
	}
	if curVer > CurrentSchemaVersion {
		_ = db.Close()
		return nil, fmt.Errorf("%s: %w", locales.SessionSchemaTooNew(curVer, CurrentSchemaVersion), ErrSchemaTooNew)
	}

	// 仅对真实磁盘上已有旧版本库在变更结构前做 VACUUM INTO 热备份，防迁移中途断电或异常损库。
	if curVer > 0 && curVer < CurrentSchemaVersion && !isInMemorySQLitePath(path) {
		if _, serr := os.Stat(path); serr == nil {
			if berr := backupBeforeUpgrade(ctx, db, path, curVer); berr != nil {
				_ = db.Close()
				return nil, locales.Wrap(locales.SessionErrInitDB(path, berr.Error()), berr)
			}
		}
	}

	for _, statement := range setup {
		// PRAGMA journal_mode 等会返回一行，Execute 不收返回行的语句，统一用 Query。
		if _, err := db.Query(ctx, statement); err != nil {
			_ = db.Close()
			return nil, locales.Wrap(locales.SessionErrInitDB(path, err.Error()), err)
		}
	}
	store := &Store{
		db:                db,
		path:              path,
		drafts:            newDraftManager(),
		walThresholdBytes: WALCheckpointThresholdBytes,
	}
	if curVer < CurrentSchemaVersion {
		if curVer < 2 {
			if err := store.backfillMediaRefs(ctx); err != nil {
				_ = db.Close()
				return nil, locales.Wrap(locales.SessionErrInitDB(path, err.Error()), err)
			}
		}
		if curVer < 4 {
			if err := store.migrateToV4(ctx); err != nil {
				_ = db.Close()
				return nil, locales.Wrap(locales.SessionErrInitDB(path, err.Error()), err)
			}
		}
		if _, err := db.Query(ctx, fmt.Sprintf("PRAGMA user_version = %d", CurrentSchemaVersion)); err != nil {
			_ = db.Close()
			return nil, locales.Wrap(locales.SessionErrInitDB(path, err.Error()), err)
		}
	}
	if runRecovery {
		if err := store.recoverDrafts(ctx); err != nil {
			_ = db.Close()
			return nil, locales.Wrap(locales.SessionErrInitDB(path, err.Error()), err)
		}
	}
	return store, nil
}

func isInMemorySQLitePath(path string) bool {
	p := strings.TrimSpace(path)
	return p == "" || p == ":memory:" || strings.HasPrefix(p, "file::memory:")
}

func backupBeforeUpgrade(ctx context.Context, db *sqlite.DB, dbPath string, fromVer int) error {
	dst := fmt.Sprintf("%s.v%d.bak", dbPath, fromVer)
	if _, err := os.Stat(dst); err == nil {
		dst = fmt.Sprintf("%s.v%d-%d.bak", dbPath, fromVer, time.Now().UnixMilli())
	}
	return vacuumIntoAtomic(ctx, db, dbPath, dst)
}

// SchemaVersion 返回当前打开的数据库 PRAGMA user_version。
func (s *Store) SchemaVersion(ctx context.Context) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.Query(ctx, "PRAGMA user_version")
	if err != nil {
		return 0, err
	}
	if len(rows.Values) == 0 || len(rows.Values[0]) == 0 {
		return 0, nil
	}
	return asInt(rows.Values[0][0]), nil
}

func (s *Store) backfillMediaRefs(ctx context.Context) error {
	const batchSize = 500
	var lastRowID int64
	for {
		rows, err := s.db.Query(ctx, "SELECT rowid, session_id, body FROM records WHERE rowid > ? ORDER BY rowid LIMIT ?", lastRowID, batchSize)
		if err != nil {
			return err
		}
		if len(rows.Values) == 0 {
			return nil
		}
		var stmts []sqlite.Statement
		for _, row := range rows.Values {
			nextID := asInt64(row[0])
			if nextID <= lastRowID {
				return fmt.Errorf("invalid rowid progression during media_refs backfill: %d <= %d", nextID, lastRowID)
			}
			lastRowID = nextID
			sid, _ := row[1].(string)
			body, _ := row[2].(string)
			if sid == "" || body == "" {
				continue
			}
			var msg llm.Message
			if json.Unmarshal([]byte(body), &msg) != nil {
				continue
			}
			for _, media := range extractMediaPaths(msg) {
				stmts = append(stmts, sqlite.Statement{
					SQL:  "INSERT OR IGNORE INTO media_refs (session_id, media_path) VALUES (?, ?)",
					Args: []any{sid, media},
				})
			}
		}
		if len(stmts) > 0 {
			if _, err := s.db.Transaction(ctx, stmts); err != nil {
				return err
			}
		}
		if len(rows.Values) < batchSize {
			return nil
		}
	}
}

func tableHasColumn(ctx context.Context, db *sqlite.DB, table, column string) (bool, error) {
	rows, err := db.Query(ctx, fmt.Sprintf("PRAGMA table_info(%s)", table))
	if err != nil {
		return false, err
	}
	for _, row := range rows.Values {
		if len(row) > 1 {
			if name, ok := row[1].(string); ok && strings.EqualFold(name, column) {
				return true, nil
			}
		}
	}
	return false, nil
}

func (s *Store) migrateToV4(ctx context.Context) error {
	hasParent, err := tableHasColumn(ctx, s.db, "sessions", "parent_id")
	if err != nil {
		return err
	}
	if !hasParent {
		if _, err := s.db.Query(ctx, "ALTER TABLE sessions ADD COLUMN parent_id TEXT NOT NULL DEFAULT ''"); err != nil {
			return err
		}
	}
	if _, err := s.db.Query(ctx, "CREATE INDEX IF NOT EXISTS idx_sessions_parent ON sessions(parent_id)"); err != nil {
		return err
	}
	return s.backfillParentIDs(ctx)
}

func (s *Store) backfillParentIDs(ctx context.Context) error {
	const batchSize = 500
	var lastRowID int64
	for {
		rows, err := s.db.Query(ctx, "SELECT rowid, id, summary, parent_id FROM sessions WHERE rowid > ? ORDER BY rowid LIMIT ?", lastRowID, batchSize)
		if err != nil {
			return err
		}
		if len(rows.Values) == 0 {
			return nil
		}
		var stmts []sqlite.Statement
		for _, row := range rows.Values {
			nextID := asInt64(row[0])
			if nextID <= lastRowID {
				return fmt.Errorf("invalid rowid progression during parent_id backfill: %d <= %d", nextID, lastRowID)
			}
			lastRowID = nextID
			id, _ := row[1].(string)
			rawSummary, _ := row[2].(string)
			curParent, _ := row[3].(string)
			if id == "" || rawSummary == "" {
				continue
			}
			var sum Summary
			if json.Unmarshal([]byte(rawSummary), &sum) != nil {
				continue
			}
			if want := storedParentID(sum); want != curParent {
				stmts = append(stmts, sqlite.Statement{
					SQL:  "UPDATE sessions SET parent_id = ? WHERE id = ?",
					Args: []any{want, id},
				})
			}
		}
		if len(stmts) > 0 {
			if _, err := s.db.Transaction(ctx, stmts); err != nil {
				return err
			}
		}
		if len(rows.Values) < batchSize {
			return nil
		}
	}
}

// titleOf 取第一行的前 40 个字。
func titleOf(text string) string {
	const limit = 40
	runes := []rune(strings.TrimSpace(text))
	for i, r := range runes {
		if r == '\n' {
			runes = runes[:i]
			break
		}
	}
	if len(runes) > limit {
		return string(runes[:limit]) + "…"
	}
	return string(runes)
}

// newID 生成一个 UUID v4，和旧实现的会话 id 同一种格式。
func newID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}
