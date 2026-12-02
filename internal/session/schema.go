// schema.go 定义 sessions.db 版本常量、建表迁移与 PRAGMA user_version 安全校验（库版本高于当前代码时绝不改库）。
package session

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/egoist/mygo/plugins/sqlite"

	"plume/internal/llm"
	"plume/internal/locales"
)

// CurrentSchemaVersion 是当前 Plume 支持的 sessions.db 最高 schema 版本。
const CurrentSchemaVersion = 2

// ErrSchemaTooNew 在磁盘上的 sessions.db 版本高于 CurrentSchemaVersion 时返回，提示用户升级而不修改数据库文件。
var ErrSchemaTooNew = errors.New("session schema version is newer than supported")

// mygo 的 sqlite 一次只执行一条语句，所以按条列。
var setup = []string{
	"PRAGMA foreign_keys = ON",
	"PRAGMA journal_mode = WAL",
	"PRAGMA busy_timeout = 5000",
	`CREATE TABLE IF NOT EXISTS sessions (
		id TEXT PRIMARY KEY,
		updated_at INTEGER NOT NULL,
		summary TEXT NOT NULL,
		context TEXT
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
}

// Open 打开 path 的会话库并执行 PRAGMA user_version 校验；若库版本高于当前代码支持上限，立即关闭且不写入任何变更。
func Open(ctx context.Context, path string) (*Store, error) {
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

	for _, statement := range setup {
		// PRAGMA journal_mode 会返回一行，Execute 不收返回行的语句，统一用 Query。
		if _, err := db.Query(ctx, statement); err != nil {
			_ = db.Close()
			return nil, locales.Wrap(locales.SessionErrInitDB(path, err.Error()), err)
		}
	}
	store := &Store{db: db, path: path}
	if curVer < CurrentSchemaVersion {
		if err := store.backfillMediaRefs(ctx); err != nil {
			_ = db.Close()
			return nil, locales.Wrap(locales.SessionErrInitDB(path, err.Error()), err)
		}
		if _, err := db.Query(ctx, fmt.Sprintf("PRAGMA user_version = %d", CurrentSchemaVersion)); err != nil {
			_ = db.Close()
			return nil, locales.Wrap(locales.SessionErrInitDB(path, err.Error()), err)
		}
	}
	return store, nil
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
