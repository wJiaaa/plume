// schema.go 定义 sessions.db Schema v10 声明式 BaselineDDL、历史全阶梯 Migrations（v1→v10）、
// 基于 L0 sqlitedb.Engine 的安全打开入口及版本校验。
package session

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"plume/internal/core/llm"
	"plume/internal/infra/locales"
	"plume/internal/infra/storage/sqlitedb"
)

// CurrentSchemaVersion 是当前 Plume 支持的 sessions.db 最高 schema 版本（v10：消息全文检索 FTS5 trigram 虚表 records_fts）。
const CurrentSchemaVersion = 10

// ErrSchemaTooNew 在磁盘上的 sessions.db 版本高于 CurrentSchemaVersion 时返回，提示用户升级而不修改数据库文件。
var ErrSchemaTooNew = sqlitedb.ErrSchemaTooNew

// 命名核心表与索引 DDL 常量供 sessionCoreDDL 与历史迁移共享，彻底消除迁移逻辑对数组下标的脆弱依赖。
const (
	ddlRecordsTable = `CREATE TABLE IF NOT EXISTS records (
		id INTEGER PRIMARY KEY,
		session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
		seq INTEGER NOT NULL,
		body TEXT NOT NULL,
		UNIQUE (session_id, seq)
	)`
	ddlQueueTable = `CREATE TABLE IF NOT EXISTS queue (
		id TEXT PRIMARY KEY,
		session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
		seq INTEGER NOT NULL,
		body TEXT NOT NULL,
		created_at INTEGER NOT NULL
	)`
	ddlMediaRefsTable = `CREATE TABLE IF NOT EXISTS media_refs (
		scope TEXT NOT NULL,
		object_id TEXT NOT NULL,
		mime TEXT NOT NULL DEFAULT '',
		created_at INTEGER NOT NULL DEFAULT 0,
		PRIMARY KEY (scope, object_id)
	)`
	ddlMediaRefsObjectIdx = `CREATE INDEX IF NOT EXISTS idx_media_refs_object ON media_refs(object_id)`
	ddlDraftsTable        = `CREATE TABLE IF NOT EXISTS drafts (
		session_id TEXT PRIMARY KEY REFERENCES sessions(id) ON DELETE CASCADE,
		head TEXT NOT NULL,
		updated_at INTEGER NOT NULL
	)`
	ddlDraftChunksTable = `CREATE TABLE IF NOT EXISTS draft_chunks (
		session_id TEXT NOT NULL REFERENCES drafts(session_id) ON DELETE CASCADE,
		n INTEGER NOT NULL,
		body TEXT NOT NULL,
		PRIMARY KEY (session_id, n)
	)`
	// spend 账本表故意不设外键约束：删除会话或撤回消息时保留完整历史费用与用量记录。
	ddlSpendTable = `CREATE TABLE IF NOT EXISTS spend (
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
	)`
	ddlSpendSessionIdx     = `CREATE INDEX IF NOT EXISTS idx_spend_session_id ON spend(session_id)`
	ddlSpendTsIdx          = `CREATE INDEX IF NOT EXISTS idx_spend_ts ON spend(ts)`
	ddlNativeUIStatesTable = `CREATE TABLE IF NOT EXISTS native_ui_states (
		session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
		block_key TEXT NOT NULL,
		state_json TEXT NOT NULL,
		updated_at INTEGER NOT NULL,
		PRIMARY KEY (session_id, block_key)
	)`
	ddlNativeUIStatesSessionIdx = `CREATE INDEX IF NOT EXISTS idx_native_ui_states_session ON native_ui_states(session_id, updated_at DESC)`
	ddlMediaRefsScopeTimeIdx    = `CREATE INDEX IF NOT EXISTS idx_media_refs_scope_time ON media_refs(scope, created_at DESC, object_id ASC)`
)

// sessionV7MediaRefsDDL 定义 Schema v7 重建 media_refs 表及其全部索引的独立 DDL 切片。
var sessionV7MediaRefsDDL = []string{
	ddlMediaRefsTable,
	ddlMediaRefsObjectIdx,
	ddlMediaRefsScopeTimeIdx,
}

// sessionCoreDDL 定义 Schema v1–v7 核心表与基础索引（保持 0..15 位置索引以兼容现有测试夹具）。
var sessionCoreDDL = []string{
	`CREATE TABLE IF NOT EXISTS sessions (
		id TEXT PRIMARY KEY,
		updated_at INTEGER NOT NULL,
		summary TEXT NOT NULL,
		context TEXT,
		parent_id TEXT NOT NULL DEFAULT '',
		project_id TEXT NOT NULL DEFAULT '',
		owner TEXT NOT NULL DEFAULT '',
		archived INTEGER NOT NULL DEFAULT 0,
		pinned INTEGER NOT NULL DEFAULT 0
	)`,
	`CREATE INDEX IF NOT EXISTS idx_sessions_parent ON sessions(parent_id)`,
	`CREATE INDEX IF NOT EXISTS idx_sessions_list ON sessions(archived, pinned DESC, updated_at DESC)`,
	`CREATE INDEX IF NOT EXISTS idx_sessions_project ON sessions(project_id, updated_at DESC)`,
	ddlRecordsTable,
	ddlQueueTable,
	ddlMediaRefsTable,
	ddlMediaRefsObjectIdx,
	ddlDraftsTable,
	ddlDraftChunksTable,
	ddlSpendTable,
	ddlSpendSessionIdx,
	ddlSpendTsIdx,
	ddlNativeUIStatesTable,
	ddlNativeUIStatesSessionIdx,
	ddlMediaRefsScopeTimeIdx,
}

// sessionSecondaryIndexDDL 定义供存量库幂等补齐的辅助索引（idx_sessions_updated 升序建于 updated_at，
// 隐含 rowid ASC，逆扫即可零临时排序满足 ORDER BY updated_at DESC, rowid DESC）。
var sessionSecondaryIndexDDL = []string{
	`CREATE INDEX IF NOT EXISTS idx_queue_session_seq ON queue(session_id, seq)`,
	`CREATE INDEX IF NOT EXISTS idx_sessions_updated ON sessions(updated_at)`,
}

// sessionV8DDL 定义 Schema v8 独立新增的通用媒体元数据与血缘表及索引，供 migrateV7ToV8 与 BaselineDDL 共享。
var sessionV8DDL = []string{
	`CREATE TABLE IF NOT EXISTS media_assets (
		object_id    TEXT PRIMARY KEY,
		scope        TEXT NOT NULL DEFAULT '',
		kind         TEXT NOT NULL DEFAULT '',
		source       TEXT NOT NULL DEFAULT '',
		mime         TEXT NOT NULL DEFAULT '',
		width        INTEGER NOT NULL DEFAULT 0,
		height       INTEGER NOT NULL DEFAULT 0,
		size         INTEGER NOT NULL DEFAULT 0,
		session_id   TEXT NOT NULL DEFAULT '',
		call_id      TEXT NOT NULL DEFAULT '',
		title        TEXT NOT NULL DEFAULT '',
		prompt       TEXT NOT NULL DEFAULT '',
		model        TEXT NOT NULL DEFAULT '',
		aspect_ratio TEXT NOT NULL DEFAULT '',
		batch_index  INTEGER NOT NULL DEFAULT 0,
		extra_json   TEXT NOT NULL DEFAULT '',
		created_at   INTEGER NOT NULL DEFAULT 0,
		updated_at   INTEGER NOT NULL DEFAULT 0
	)`,
	`CREATE INDEX IF NOT EXISTS idx_media_assets_created ON media_assets(created_at DESC, object_id ASC)`,
	`CREATE INDEX IF NOT EXISTS idx_media_assets_scope_created ON media_assets(scope, created_at DESC, object_id ASC)`,
	`CREATE INDEX IF NOT EXISTS idx_media_assets_session ON media_assets(session_id, created_at DESC)`,
	`CREATE TABLE IF NOT EXISTS media_lineage (
		parent_id  TEXT NOT NULL,
		child_id   TEXT NOT NULL,
		relation   TEXT NOT NULL DEFAULT 'edit',
		created_at INTEGER NOT NULL DEFAULT 0,
		PRIMARY KEY (parent_id, child_id, relation),
		CHECK (parent_id != child_id)
	)`,
	`CREATE INDEX IF NOT EXISTS idx_media_lineage_child ON media_lineage(child_id)`,
}

// sessionV9DDL 定义 Schema v9 独立新增的运行遥测旁路元数据表及索引，供 migrateV8ToV9 与 BaselineDDL 共享，
// 与后续版本追加到 BaselineDDL 的表结构彻底解耦。
var sessionV9DDL = []string{
	`CREATE TABLE IF NOT EXISTS trace_events (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
		seq INTEGER NOT NULL,
		turn INTEGER NOT NULL DEFAULT 0,
		record_seq INTEGER NOT NULL DEFAULT -1,
		at INTEGER NOT NULL,
		engine_id TEXT NOT NULL DEFAULT '',
		source TEXT NOT NULL,
		status TEXT NOT NULL DEFAULT '',
		call_id TEXT NOT NULL DEFAULT '',
		request_id TEXT NOT NULL DEFAULT '',
		body TEXT NOT NULL,
		UNIQUE (session_id, seq)
	)`,
	`CREATE INDEX IF NOT EXISTS idx_trace_events_session_seq ON trace_events(session_id, seq)`,
	`CREATE INDEX IF NOT EXISTS idx_trace_events_session_rec ON trace_events(session_id, record_seq)`,
}

// sessionV10DDL 定义 Schema v10 独立新增的 FTS5 trigram 全文检索虚表，rowid 与 records.id 严格对齐。
var sessionV10DDL = []string{
	`CREATE VIRTUAL TABLE IF NOT EXISTS records_fts USING fts5(
		text,
		tokenize='trigram'
	)`,
}

// sessionBaselineDDL 包含 Schema v10 的全部最新表与全部索引，保证新空库一步建齐、零历史迁移依赖。
var sessionBaselineDDL = slices.Concat(
	sessionCoreDDL,
	sessionSecondaryIndexDDL,
	sessionV8DDL,
	sessionV9DDL,
	sessionV10DDL,
)

func sessionSchemaSpec() sqlitedb.SchemaSpec {
	return sqlitedb.SchemaSpec{
		CurrentVersion: CurrentSchemaVersion,
		BaselineDDL:    sessionBaselineDDL,
		Migrations: []sqlitedb.MigrationStep{
			{ToVersion: 2, Apply: migrateToV2},
			{ToVersion: 3, Apply: migrateToV3},
			{ToVersion: 4, Apply: migrateToV4},
			{ToVersion: 5, Apply: migrateToV5},
			{ToVersion: 6, Apply: migrateV5ToV6},
			{ToVersion: 7, Apply: migrateV6ToV7},
			{ToVersion: 8, Apply: migrateV7ToV8},
			{ToVersion: 9, Apply: migrateV8ToV9},
			{ToVersion: 10, Apply: migrateV9ToV10},
		},
	}
}

// Open 打开 path 的会话库并执行 PRAGMA user_version 校验、升级前热备份、建表迁移与崩溃草稿恢复；
// 若库版本高于当前代码支持上限，立即关闭且不写入任何变更。
func Open(ctx context.Context, path string) (*Store, error) {
	return openStore(ctx, path, true)
}

func openStore(ctx context.Context, path string, runRecovery bool) (*Store, error) {
	isFresh := isFreshSQLitePath(path)
	eng, err := sqlitedb.Open(ctx, sqlitedb.Config{
		Path:                        path,
		Schema:                      sessionSchemaSpec(),
		WALCheckpointThresholdBytes: WALCheckpointThresholdBytes,
		WALCheckInterval:            16,
		JournalSizeLimitBytes:       WALCheckpointThresholdBytes,
		AutoVacuumIncremental:       true,
	})
	if err != nil {
		if errors.Is(err, ErrSchemaTooNew) {
			gotVer := 0
			var tooNew *sqlitedb.SchemaTooNewError
			if errors.As(err, &tooNew) {
				gotVer = tooNew.DiskVersion
			}
			return nil, fmt.Errorf("%s: %w", locales.SessionSchemaTooNew(gotVer, CurrentSchemaVersion), err)
		}
		return nil, locales.Wrap(locales.SessionErrOpenDB(path, err.Error()), err)
	}
	// 全新空库已由 sessionBaselineDDL 一步建齐全部索引，仅对缺少辅助索引的存量升级库执行幂等补齐事务。
	if !isFresh {
		ok, ierr := hasSecondaryIndexes(ctx, eng)
		if ierr != nil {
			_ = eng.Close()
			return nil, locales.Wrap(locales.SessionErrInitDB(path, ierr.Error()), ierr)
		}
		if !ok {
			if err := eng.ExecWrite(ctx, func(rw *sqlitedb.DB) error {
				return rw.TransactionFunc(ctx, func(tx *sqlitedb.Tx) error {
					return execMigrationDDL(ctx, tx, sessionSecondaryIndexDDL)
				})
			}); err != nil {
				_ = eng.Close()
				return nil, locales.Wrap(locales.SessionErrInitDB(path, err.Error()), err)
			}
		}
	}
	store := &Store{
		eng:    eng,
		path:   eng.Path(),
		drafts: newDraftManager(),
	}
	if runRecovery {
		if err := store.recoverDrafts(ctx); err != nil {
			_ = eng.Close()
			return nil, locales.Wrap(locales.SessionErrInitDB(path, err.Error()), err)
		}
	}
	return store, nil
}

// SchemaVersion 返回当前打开的数据库 PRAGMA user_version。
func (s *Store) SchemaVersion(ctx context.Context) (int, error) {
	if s == nil || s.eng == nil {
		return 0, sqlitedb.ErrClosed
	}
	return s.eng.ReadSchemaVersion(ctx)
}

func isFreshSQLitePath(path string) bool {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" || strings.HasPrefix(trimmed, ":") {
		return true
	}
	info, err := os.Stat(trimmed)
	return errors.Is(err, os.ErrNotExist) || (err == nil && info.Size() == 0)
}

func hasSecondaryIndexes(ctx context.Context, eng *sqlitedb.Engine) (bool, error) {
	row, found, err := eng.QueryRowRO(ctx, "SELECT COUNT(*) FROM sqlite_master WHERE type = 'index' AND name IN ('idx_queue_session_seq', 'idx_sessions_updated')")
	if err != nil {
		return false, err
	}
	return found && sqlitedb.RowOf(row).Int(0) >= len(sessionSecondaryIndexDDL), nil
}

func execMigrationDDL(ctx context.Context, tx *sqlitedb.Tx, stmts []string) error {
	for _, stmt := range stmts {
		if err := ctx.Err(); err != nil {
			return err
		}
		if _, err := tx.Query(stmt); err != nil {
			return err
		}
	}
	return nil
}

func migrateToV2(ctx context.Context, tx *sqlitedb.Tx) error {
	ddl := []string{
		`CREATE TABLE IF NOT EXISTS sessions (
			id TEXT PRIMARY KEY,
			updated_at INTEGER NOT NULL,
			summary TEXT NOT NULL,
			context TEXT
		)`,
		ddlRecordsTable,
		ddlQueueTable,
		`CREATE TABLE IF NOT EXISTS media_refs (
			session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
			media_path TEXT NOT NULL,
			PRIMARY KEY (session_id, media_path)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_media_refs_path ON media_refs(media_path)`,
	}
	return execMigrationDDL(ctx, tx, ddl)
}

func migrateToV3(ctx context.Context, tx *sqlitedb.Tx) error {
	ddl := []string{
		ddlDraftsTable,
		ddlDraftChunksTable,
		ddlSpendTable,
		ddlSpendSessionIdx,
		ddlSpendTsIdx,
	}
	return execMigrationDDL(ctx, tx, ddl)
}

func migrateToV4(ctx context.Context, tx *sqlitedb.Tx) error {
	hasParent, err := sqlitedb.TableHasColumnTx(ctx, tx, "sessions", "parent_id")
	if err != nil {
		return err
	}
	if !hasParent {
		if _, err := tx.Query("ALTER TABLE sessions ADD COLUMN parent_id TEXT NOT NULL DEFAULT ''"); err != nil {
			return err
		}
	}
	if _, err := tx.Query("CREATE INDEX IF NOT EXISTS idx_sessions_parent ON sessions(parent_id)"); err != nil {
		return err
	}
	return backfillParentIDs(ctx, tx)
}

func migrateToV5(ctx context.Context, tx *sqlitedb.Tx) error {
	ddl := []string{
		ddlNativeUIStatesTable,
		ddlNativeUIStatesSessionIdx,
	}
	return execMigrationDDL(ctx, tx, ddl)
}

func migrateV5ToV6(ctx context.Context, tx *sqlitedb.Tx) error {
	// 早期存量 v3 库可能尚未包含 spend 表与索引（跳过 migrateToV3），这里保留 spend 幂等补建；
	// 其余 v2/v3/v4/v5 表与 parent_id 列/索引/回填均已由前置迁移完成。
	if err := execMigrationDDL(ctx, tx, []string{
		ddlSpendTable,
		ddlSpendSessionIdx,
		ddlSpendTsIdx,
	}); err != nil {
		return err
	}
	cols := []struct {
		name string
		ddl  string
	}{
		{"project_id", "ALTER TABLE sessions ADD COLUMN project_id TEXT NOT NULL DEFAULT ''"},
		{"owner", "ALTER TABLE sessions ADD COLUMN owner TEXT NOT NULL DEFAULT ''"},
		{"archived", "ALTER TABLE sessions ADD COLUMN archived INTEGER NOT NULL DEFAULT 0"},
		{"pinned", "ALTER TABLE sessions ADD COLUMN pinned INTEGER NOT NULL DEFAULT 0"},
	}
	for _, col := range cols {
		has, err := sqlitedb.TableHasColumnTx(ctx, tx, "sessions", col.name)
		if err != nil {
			return err
		}
		if !has {
			if _, err := tx.Query(col.ddl); err != nil {
				return err
			}
		}
	}
	indexes := []string{
		`CREATE INDEX IF NOT EXISTS idx_sessions_list ON sessions(archived, pinned DESC, updated_at DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_sessions_project ON sessions(project_id, updated_at DESC)`,
	}
	if err := execMigrationDDL(ctx, tx, indexes); err != nil {
		return err
	}
	return backfillSessionProjections(ctx, tx)
}

func migrateV6ToV7(ctx context.Context, tx *sqlitedb.Tx) error {
	ddl := append([]string{`DROP TABLE IF EXISTS media_refs`}, sessionV7MediaRefsDDL...)
	return execMigrationDDL(ctx, tx, ddl)
}

func migrateV7ToV8(ctx context.Context, tx *sqlitedb.Tx) error {
	return execMigrationDDL(ctx, tx, sessionV8DDL)
}

func migrateV8ToV9(ctx context.Context, tx *sqlitedb.Tx) error {
	return execMigrationDDL(ctx, tx, sessionV9DDL)
}

func migrateV9ToV10(ctx context.Context, tx *sqlitedb.Tx) error {
	if err := execMigrationDDL(ctx, tx, sessionV10DDL); err != nil {
		return err
	}
	return backfillRecordsFTS(ctx, tx)
}

func backfillRecordsFTS(ctx context.Context, tx *sqlitedb.Tx) error {
	const batchSize = 500
	var lastID int64
	recallCallsBySession := make(map[string]map[string]bool)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		rows, err := tx.Query("SELECT id, session_id, body FROM records WHERE id > ? ORDER BY id LIMIT ?", lastID, batchSize)
		if err != nil {
			return err
		}
		if len(rows.Values) == 0 {
			return nil
		}
		for _, r := range rows.Values {
			row := sqlitedb.RowOf(r)
			nextID := row.Int64(0)
			if nextID <= lastID {
				return fmt.Errorf("invalid id progression during records_fts backfill: %d <= %d", nextID, lastID)
			}
			lastID = nextID
			sid := row.String(1)
			var stored storedRecordBody
			if json.Unmarshal([]byte(row.String(2)), &stored) != nil {
				continue
			}
			normalizeHistoricalRecordToolNames(&stored.Message)
			recordRecallToolUseIDs(recallCallsBySession, sid, stored.Message)
			text := extractSearchableRecordText(stored.Message, recallCallsBySession[sid])
			if text == "" {
				continue
			}
			if _, err := tx.Execute("INSERT OR REPLACE INTO records_fts (rowid, text) VALUES (?, ?)", nextID, text); err != nil {
				return err
			}
		}
		if len(rows.Values) < batchSize {
			return nil
		}
	}
}

func recordRecallToolUseIDs(bySession map[string]map[string]bool, sid string, msg llm.Message) {
	for _, c := range msg.Content {
		if c.Type != "tool_use" || c.Name != "recall" || c.ID == "" {
			continue
		}
		set := bySession[sid]
		if set == nil {
			set = make(map[string]bool)
			bySession[sid] = set
		}
		set[c.ID] = true
	}
}

func backfillParentIDs(ctx context.Context, tx *sqlitedb.Tx) error {
	const batchSize = 500
	var lastRowID int64
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		rows, err := tx.Query("SELECT rowid, id, summary, parent_id FROM sessions WHERE rowid > ? ORDER BY rowid LIMIT ?", lastRowID, batchSize)
		if err != nil {
			return err
		}
		if len(rows.Values) == 0 {
			return nil
		}
		for _, r := range rows.Values {
			row := sqlitedb.RowOf(r)
			nextID := row.Int64(0)
			if nextID <= lastRowID {
				return fmt.Errorf("invalid rowid progression during parent_id backfill: %d <= %d", nextID, lastRowID)
			}
			lastRowID = nextID
			id := row.String(1)
			rawSummary := row.String(2)
			curParent := row.String(3)
			if id == "" || rawSummary == "" {
				continue
			}
			var sum Summary
			if json.Unmarshal([]byte(rawSummary), &sum) != nil {
				continue
			}
			if want := storedParentID(sum); want != curParent {
				// 迁移步骤运行在 sqlitedb 外层 BEGIN IMMEDIATE 事务内，直接经 tx 更新避免嵌套事务并保证整阶原子性。
				if _, err := tx.Execute("UPDATE sessions SET parent_id = ? WHERE id = ?", want, id); err != nil {
					return err
				}
			}
		}
		if len(rows.Values) < batchSize {
			return nil
		}
	}
}

func backfillSessionProjections(ctx context.Context, tx *sqlitedb.Tx) error {
	const batchSize = 500
	var lastRowID int64
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		rows, err := tx.Query(
			"SELECT rowid, id, summary, project_id, owner, archived, pinned FROM sessions WHERE rowid > ? ORDER BY rowid LIMIT ?",
			lastRowID, batchSize,
		)
		if err != nil {
			return err
		}
		if len(rows.Values) == 0 {
			return nil
		}
		for _, r := range rows.Values {
			row := sqlitedb.RowOf(r)
			nextID := row.Int64(0)
			if nextID <= lastRowID {
				return fmt.Errorf("invalid rowid progression during v6 projection backfill: %d <= %d", nextID, lastRowID)
			}
			lastRowID = nextID
			id := row.String(1)
			rawSummary := row.String(2)
			if id == "" || rawSummary == "" {
				continue
			}
			var sum Summary
			if json.Unmarshal([]byte(rawSummary), &sum) != nil {
				continue
			}
			wantProject := storedProjectID(sum)
			wantOwner := storedOwner(sum)
			wantArchived := boolToInt(sum.Archived)
			wantPinned := boolToInt(sum.Pinned)
			if wantProject == row.String(3) &&
				wantOwner == row.String(4) &&
				wantArchived == row.Int(5) &&
				wantPinned == row.Int(6) {
				continue
			}
			// 迁移步骤运行在 sqlitedb 外层 BEGIN IMMEDIATE 事务内，直接经 tx 更新避免嵌套事务并保证整阶原子性。
			if _, err := tx.Execute(
				"UPDATE sessions SET project_id = ?, owner = ?, archived = ?, pinned = ? WHERE id = ?",
				wantProject, wantOwner, wantArchived, wantPinned, id,
			); err != nil {
				return err
			}
		}
		if len(rows.Values) < batchSize {
			return nil
		}
	}
}

// newID 生成一个 UUID v4，和旧实现的会话 id 同一种格式。
func newID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}
