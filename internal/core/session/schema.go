// schema.go 定义 sessions.db Schema v9 声明式 BaselineDDL、历史全阶梯 Migrations（v1→v9）、
// 基于 L0 sqlitedb.Engine 的安全打开入口及版本校验。
package session

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"plume/internal/core/llm"
	"plume/internal/infra/locales"
	"plume/internal/infra/storage/sqlitedb"
)

// CurrentSchemaVersion 是当前 Plume 支持的 sessions.db 最高 schema 版本（v9：受控运行遥测旁路记录表 trace_events）。
const CurrentSchemaVersion = 9

// ErrSchemaTooNew 在磁盘上的 sessions.db 版本高于 CurrentSchemaVersion 时返回，提示用户升级而不修改数据库文件。
var ErrSchemaTooNew = sqlitedb.ErrSchemaTooNew

// sessionBaselineDDL 包含 Schema v8 的全部最新表与全部索引，保证新空库一步建齐、零历史迁移依赖（结清 SD-5）。
var sessionBaselineDDL = []string{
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
		scope TEXT NOT NULL,
		object_id TEXT NOT NULL,
		mime TEXT NOT NULL DEFAULT '',
		created_at INTEGER NOT NULL DEFAULT 0,
		PRIMARY KEY (scope, object_id)
	)`,
	`CREATE INDEX IF NOT EXISTS idx_media_refs_object ON media_refs(object_id)`,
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
	`CREATE INDEX IF NOT EXISTS idx_media_refs_scope_time ON media_refs(scope, created_at DESC, object_id ASC)`,
	// 以下新增辅助索引固定追加在末尾，保持 0..15 历史迁移位置索引不变；
	// idx_sessions_updated 升序建于 updated_at（隐含 rowid ASC），逆扫即可零临时排序满足 ORDER BY updated_at DESC, rowid DESC。
	`CREATE INDEX IF NOT EXISTS idx_queue_session_seq ON queue(session_id, seq)`,
	`CREATE INDEX IF NOT EXISTS idx_sessions_updated ON sessions(updated_at)`,
	// 以下 v8 通用媒体元数据与血缘表及索引固定追加在末尾，保持 0..17 历史位置索引不变。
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
	// 以下 v9 运行遥测旁路元数据表及索引固定追加在末尾，保持 0..23 历史位置索引不变。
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

var sessionSecondaryIndexDDL = sessionBaselineDDL[16:18]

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
		},
	}
}

// Open 打开 path 的会话库并执行 PRAGMA user_version 校验、升级前热备份、建表迁移与崩溃草稿恢复；
// 若库版本高于当前代码支持上限，立即关闭且不写入任何变更。
func Open(ctx context.Context, path string) (*Store, error) {
	return openStore(ctx, path, true)
}

func openStore(ctx context.Context, path string, runRecovery bool) (*Store, error) {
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
			return nil, fmt.Errorf("%s: %w", locales.SessionSchemaTooNew(0, CurrentSchemaVersion), err)
		}
		return nil, locales.Wrap(locales.SessionErrOpenDB(path, err.Error()), err)
	}
	// 对存量 v8 或由历史版本升上来的库幂等补齐辅助索引，不改动历史迁移链与 CurrentSchemaVersion。
	if err := eng.ExecWrite(ctx, func(rw *sqlitedb.DB) error {
		return execMigrationDDL(ctx, rw, sessionSecondaryIndexDDL)
	}); err != nil {
		_ = eng.Close()
		return nil, locales.Wrap(locales.SessionErrInitDB(path, err.Error()), err)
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

func execMigrationDDL(ctx context.Context, rw *sqlitedb.DB, stmts []string) error {
	for _, stmt := range stmts {
		if _, err := rw.Query(ctx, stmt); err != nil {
			return err
		}
	}
	return nil
}

func migrateToV2(ctx context.Context, rw *sqlitedb.DB) error {
	ddl := []string{
		`CREATE TABLE IF NOT EXISTS sessions (
			id TEXT PRIMARY KEY,
			updated_at INTEGER NOT NULL,
			summary TEXT NOT NULL,
			context TEXT
		)`,
		sessionBaselineDDL[4], // records
		sessionBaselineDDL[5], // queue
		`CREATE TABLE IF NOT EXISTS media_refs (
			session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
			media_path TEXT NOT NULL,
			PRIMARY KEY (session_id, media_path)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_media_refs_path ON media_refs(media_path)`,
	}
	return execMigrationDDL(ctx, rw, ddl)
}

func migrateToV3(ctx context.Context, rw *sqlitedb.DB) error {
	ddl := []string{
		sessionBaselineDDL[8],  // drafts
		sessionBaselineDDL[9],  // draft_chunks
		sessionBaselineDDL[10], // spend
		sessionBaselineDDL[11], // idx_spend_session_id
		sessionBaselineDDL[12], // idx_spend_ts
	}
	return execMigrationDDL(ctx, rw, ddl)
}

func migrateToV4(ctx context.Context, rw *sqlitedb.DB) error {
	hasParent, err := sqlitedb.TableHasColumn(ctx, rw, "sessions", "parent_id")
	if err != nil {
		return err
	}
	if !hasParent {
		if _, err := rw.Query(ctx, "ALTER TABLE sessions ADD COLUMN parent_id TEXT NOT NULL DEFAULT ''"); err != nil {
			return err
		}
	}
	if _, err := rw.Query(ctx, "CREATE INDEX IF NOT EXISTS idx_sessions_parent ON sessions(parent_id)"); err != nil {
		return err
	}
	return backfillParentIDs(ctx, rw)
}

func migrateToV5(ctx context.Context, rw *sqlitedb.DB) error {
	ddl := []string{
		sessionBaselineDDL[13], // native_ui_states
		sessionBaselineDDL[14], // idx_native_ui_states_session
	}
	return execMigrationDDL(ctx, rw, ddl)
}

func migrateV5ToV6(ctx context.Context, rw *sqlitedb.DB) error {
	// 兜底确保非 sessions 表在任意旧库路径下齐全（media_refs 由 v7 统一重建）。
	if err := execMigrationDDL(ctx, rw, []string{
		sessionBaselineDDL[4],  // records
		sessionBaselineDDL[5],  // queue
		sessionBaselineDDL[8],  // drafts
		sessionBaselineDDL[9],  // draft_chunks
		sessionBaselineDDL[10], // spend
		sessionBaselineDDL[11], // idx_spend_session_id
		sessionBaselineDDL[12], // idx_spend_ts
		sessionBaselineDDL[13], // native_ui_states
		sessionBaselineDDL[14], // idx_native_ui_states_session
	}); err != nil {
		return err
	}
	cols := []struct {
		name string
		ddl  string
	}{
		{"parent_id", "ALTER TABLE sessions ADD COLUMN parent_id TEXT NOT NULL DEFAULT ''"},
		{"project_id", "ALTER TABLE sessions ADD COLUMN project_id TEXT NOT NULL DEFAULT ''"},
		{"owner", "ALTER TABLE sessions ADD COLUMN owner TEXT NOT NULL DEFAULT ''"},
		{"archived", "ALTER TABLE sessions ADD COLUMN archived INTEGER NOT NULL DEFAULT 0"},
		{"pinned", "ALTER TABLE sessions ADD COLUMN pinned INTEGER NOT NULL DEFAULT 0"},
	}
	for _, col := range cols {
		has, err := sqlitedb.TableHasColumn(ctx, rw, "sessions", col.name)
		if err != nil {
			return err
		}
		if !has {
			if _, err := rw.Query(ctx, col.ddl); err != nil {
				return err
			}
		}
	}
	indexes := []string{
		`CREATE INDEX IF NOT EXISTS idx_sessions_parent ON sessions(parent_id)`,
		`CREATE INDEX IF NOT EXISTS idx_sessions_list ON sessions(archived, pinned DESC, updated_at DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_sessions_project ON sessions(project_id, updated_at DESC)`,
	}
	if err := execMigrationDDL(ctx, rw, indexes); err != nil {
		return err
	}
	return backfillSessionProjections(ctx, rw)
}

func migrateV6ToV7(ctx context.Context, rw *sqlitedb.DB) error {
	ddl := []string{
		`DROP TABLE IF EXISTS media_refs`,
		sessionBaselineDDL[6],  // media_refs (v7: scope, object_id, mime, created_at)
		sessionBaselineDDL[7],  // idx_media_refs_object
		sessionBaselineDDL[15], // idx_media_refs_scope_time
	}
	return execMigrationDDL(ctx, rw, ddl)
}

func migrateV7ToV8(ctx context.Context, rw *sqlitedb.DB) error {
	return execMigrationDDL(ctx, rw, sessionBaselineDDL[18:24])
}

func migrateV8ToV9(ctx context.Context, rw *sqlitedb.DB) error {
	return execMigrationDDL(ctx, rw, sessionBaselineDDL[24:])
}

func backfillParentIDs(ctx context.Context, rw *sqlitedb.DB) error {
	const batchSize = 500
	var lastRowID int64
	for {
		rows, err := rw.Query(ctx, "SELECT rowid, id, summary, parent_id FROM sessions WHERE rowid > ? ORDER BY rowid LIMIT ?", lastRowID, batchSize)
		if err != nil {
			return err
		}
		if len(rows.Values) == 0 {
			return nil
		}
		var stmts []sqlitedb.Statement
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
				stmts = append(stmts, sqlitedb.Statement{
					SQL:  "UPDATE sessions SET parent_id = ? WHERE id = ?",
					Args: []any{want, id},
				})
			}
		}
		if len(stmts) > 0 {
			if _, err := rw.Transaction(ctx, stmts); err != nil {
				return err
			}
		}
		if len(rows.Values) < batchSize {
			return nil
		}
	}
}

func backfillSessionProjections(ctx context.Context, rw *sqlitedb.DB) error {
	const batchSize = 500
	var lastRowID int64
	for {
		rows, err := rw.Query(
			ctx,
			"SELECT rowid, id, summary, parent_id, project_id, owner, archived, pinned FROM sessions WHERE rowid > ? ORDER BY rowid LIMIT ?",
			lastRowID, batchSize,
		)
		if err != nil {
			return err
		}
		if len(rows.Values) == 0 {
			return nil
		}
		var stmts []sqlitedb.Statement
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
			wantParent := storedParentID(sum)
			wantProject := storedProjectID(sum)
			wantOwner := storedOwner(sum)
			wantArchived := boolToInt(sum.Archived)
			wantPinned := boolToInt(sum.Pinned)
			if wantParent == row.String(3) &&
				wantProject == row.String(4) &&
				wantOwner == row.String(5) &&
				wantArchived == row.Int(6) &&
				wantPinned == row.Int(7) {
				continue
			}
			stmts = append(stmts, sqlitedb.Statement{
				SQL:  "UPDATE sessions SET parent_id = ?, project_id = ?, owner = ?, archived = ?, pinned = ? WHERE id = ?",
				Args: []any{wantParent, wantProject, wantOwner, wantArchived, wantPinned, id},
			})
		}
		if len(stmts) > 0 {
			if _, err := rw.Transaction(ctx, stmts); err != nil {
				return err
			}
		}
		if len(rows.Values) < batchSize {
			return nil
		}
	}
}

// titleOf 取第一行的前 40 个字。
// deriveInitialTitle 从首条真实用户消息推导初始会话标题：
// 因为输入框与气泡用【标签】承载内联图片/附件芯片，所以推导标题前须先剥离该消息自身的芯片标记，
// 避免侧栏与顶栏标题直接泄出【图片 1】等内部占位文本；剥离后无正文再回退附件名或图片占位文案。
func deriveInitialTitle(msg llm.Message) string {
	text := stripInlineChipMarkers(msg.SpokenText(), msg.Images(), msg.Attachments)
	if title := titleOf(text); title != "" {
		return title
	}
	if len(msg.Attachments) > 0 {
		if title := titleOf(msg.Attachments[0].Name); title != "" {
			return title
		}
	}
	if len(msg.Images()) > 0 {
		return locales.ChatImageMessageFallback()
	}
	return ""
}

func stripInlineChipMarkers(text string, images []llm.Content, attachments []llm.FileAttachment) string {
	if text == "" || (len(images) == 0 && len(attachments) == 0) {
		return text
	}
	zhImg := locales.In("zh-Hans").FileKindImage()
	enImg := locales.In("en").FileKindImage()
	out := text
	stripLabel := func(lbl string) {
		if t := strings.TrimSpace(lbl); t != "" {
			out = strings.ReplaceAll(out, "【"+t+"】", "")
		}
	}
	for idx, img := range images {
		stripLabel(img.Label)
		n := strconv.Itoa(idx + 1)
		stripLabel(zhImg + " " + n)
		stripLabel(enImg + " " + n)
	}
	for _, att := range attachments {
		stripLabel(att.Label)
		stripLabel(att.Name)
	}
	return strings.TrimSpace(out)
}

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
