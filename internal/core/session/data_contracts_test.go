// data_contracts_test.go 覆盖四类会话谱系、全版本 schema/索引一致性与历史字段往返契约。
package session

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/plugins/sqlite"

	"plume/internal/core/llm"
	"plume/internal/infra/storage/sqlitedb"
)

type schemaSnapshot struct {
	version        int
	tables         []string
	indexes        []string
	hasParentCol   bool
	hasProjectCol  bool
	hasOwnerCol    bool
	hasArchivedCol bool
	hasPinnedCol   bool
}

var (
	expectedSchemaTables = []string{
		"draft_chunks",
		"drafts",
		"media_assets",
		"media_lineage",
		"media_refs",
		"native_ui_states",
		"queue",
		"records",
		"sessions",
		"spend",
		"trace_events",
	}
	expectedSchemaIndexes = []string{
		"idx_media_assets_created",
		"idx_media_assets_scope_created",
		"idx_media_assets_session",
		"idx_media_lineage_child",
		"idx_media_refs_object",
		"idx_media_refs_scope_time",
		"idx_native_ui_states_session",
		"idx_queue_session_seq",
		"idx_sessions_list",
		"idx_sessions_parent",
		"idx_sessions_project",
		"idx_sessions_updated",
		"idx_spend_session_id",
		"idx_spend_ts",
		"idx_trace_events_session_rec",
		"idx_trace_events_session_seq",
	}
)

func inspectSchemaSnapshot(t *testing.T, ctx context.Context, st *Store) schemaSnapshot {
	t.Helper()
	ver, err := st.SchemaVersion(ctx)
	if err != nil {
		t.Fatalf("读取 SchemaVersion 失败：%v", err)
	}
	tblRows, err := st.eng.QueryRowsRO(ctx, "SELECT name FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%' ORDER BY name")
	if err != nil {
		t.Fatalf("查询表清单失败：%v", err)
	}
	var tables []string
	for _, r := range tblRows.Values {
		if name := sqlitedb.RowOf(r).String(0); name != "" {
			tables = append(tables, name)
		}
	}
	idxRows, err := st.eng.QueryRowsRO(ctx, "SELECT name FROM sqlite_master WHERE type='index' AND sql IS NOT NULL ORDER BY name")
	if err != nil {
		t.Fatalf("查询显式索引失败：%v", err)
	}
	var indexes []string
	for _, r := range idxRows.Values {
		if name := sqlitedb.RowOf(r).String(0); name != "" {
			indexes = append(indexes, name)
		}
	}
	var hasParent, hasProject, hasOwner, hasArchived, hasPinned bool
	err = st.eng.QueryRO(ctx, func(ro *sqlitedb.DB) error {
		var cerr error
		if hasParent, cerr = sqlitedb.TableHasColumn(ctx, ro, "sessions", "parent_id"); cerr != nil {
			return cerr
		}
		if hasProject, cerr = sqlitedb.TableHasColumn(ctx, ro, "sessions", "project_id"); cerr != nil {
			return cerr
		}
		if hasOwner, cerr = sqlitedb.TableHasColumn(ctx, ro, "sessions", "owner"); cerr != nil {
			return cerr
		}
		if hasArchived, cerr = sqlitedb.TableHasColumn(ctx, ro, "sessions", "archived"); cerr != nil {
			return cerr
		}
		hasPinned, cerr = sqlitedb.TableHasColumn(ctx, ro, "sessions", "pinned")
		return cerr
	})
	if err != nil {
		t.Fatalf("检查 sessions 投影列失败：%v", err)
	}
	return schemaSnapshot{
		version:        ver,
		tables:         tables,
		indexes:        indexes,
		hasParentCol:   hasParent,
		hasProjectCol:  hasProject,
		hasOwnerCol:    hasOwner,
		hasArchivedCol: hasArchived,
		hasPinnedCol:   hasPinned,
	}
}

func assertSchemaEqualsCurrent(t *testing.T, label string, got schemaSnapshot) {
	t.Helper()
	if got.version != CurrentSchemaVersion {
		t.Fatalf("[%s] user_version = %d, want %d", label, got.version, CurrentSchemaVersion)
	}
	if !got.hasParentCol || !got.hasProjectCol || !got.hasOwnerCol || !got.hasArchivedCol || !got.hasPinnedCol {
		t.Fatalf("[%s] 缺少 sessions v6 关系投影列：%+v", label, got)
	}
	if !slices.Equal(got.tables, expectedSchemaTables) {
		t.Fatalf("[%s] 表集合不一致：\ngot =%v\nwant=%v", label, got.tables, expectedSchemaTables)
	}
	if !slices.Equal(got.indexes, expectedSchemaIndexes) {
		t.Fatalf("[%s] 显式索引集合不一致：\ngot =%v\nwant=%v", label, got.indexes, expectedSchemaIndexes)
	}
}

func fileSHA256AndSize(t *testing.T, path string) ([32]byte, int64) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取文件 %s 失败：%v", path, err)
	}
	return sha256.Sum256(raw), int64(len(raw))
}

func execSQLStatements(t *testing.T, ctx context.Context, dbPath string, stmts []string) {
	t.Helper()
	raw, err := sqlite.Open(ctx, dbPath, sqlite.OpenOptions{})
	if err != nil {
		t.Fatalf("打开原始库 %s 失败：%v", dbPath, err)
	}
	for _, stmt := range stmts {
		if _, err := raw.Query(ctx, stmt); err != nil {
			_ = raw.Close()
			t.Fatalf("执行建库语句失败 (%s)：%v", stmt, err)
		}
	}
	if err := raw.Close(); err != nil {
		t.Fatalf("关闭原始库 %s 失败：%v", dbPath, err)
	}
}

func TestFourSessionLineagesSemanticsTreeModelInputAndDeletion(t *testing.T) {
	ctx := context.Background()
	st, err := Open(ctx, filepath.Join(t.TempDir(), "lineage.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	// 1. 验证 ParentID() 严格优先级：真父 ParentSessionID > SpawnedFromMeta.SessionID > ForkedFrom，
	//    同时验证旧 JSON 字符串 "spawnedFrom" 在反序列化边界无损折算为 SpawnedFromMeta。
	var upgradedLegacy Summary
	if err := json.Unmarshal([]byte(`{"id":"s-legacy-spawn","spawnedFrom":"legacy-spawn","forkedFrom":"fork-src"}`), &upgradedLegacy); err != nil {
		t.Fatalf("旧 spawnedFrom JSON 解码失败：%v", err)
	}
	prioCases := []struct {
		name string
		sum  Summary
		want string
	}{
		{
			name: "parent beats spawn and fork",
			sum: Summary{
				ID:              "s-all",
				ParentSessionID: "real-parent",
				Owner:           "plume.subagents",
				SpawnedFromMeta: &SpawnedFromInfo{SessionID: "meta-spawn"},
				ForkedFrom:      "fork-src",
			},
			want: "real-parent",
		},
		{
			name: "spawn meta beats fork",
			sum: Summary{
				ID:              "s-meta",
				SpawnedFromMeta: &SpawnedFromInfo{SessionID: "meta-spawn"},
				ForkedFrom:      "fork-src",
			},
			want: "meta-spawn",
		},
		{
			name: "upgraded legacy json spawn beats fork",
			sum:  upgradedLegacy,
			want: "legacy-spawn",
		},
		{
			name: "fork fallback",
			sum: Summary{
				ID:         "s-fork",
				ForkedFrom: "fork-src",
			},
			want: "fork-src",
		},
	}
	for _, tc := range prioCases {
		if got := tc.sum.ParentID(); got != tc.want {
			t.Fatalf("ParentID() 优先级错误 [%s]：got=%q want=%q", tc.name, got, tc.want)
		}
	}

	// 2. 构造四类真实会话：普通顶层、真子、spawn、fork。
	normalRoot, err := st.CreateWithOptions(ctx, CreateOptions{
		ProjectID:      "proj-t5",
		CWD:            "/tmp/proj-t5",
		Title:          "普通主会话",
		Model:          "anthropic/claude-sonnet-4",
		ThinkingEffort: "high",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AppendReturningSeq(ctx, normalRoot.ID, llm.Message{
		Role:    llm.RoleUser,
		Content: []llm.Content{{Type: "text", Text: "主会话首句"}},
	}); err != nil {
		t.Fatal(err)
	}

	realChild, err := st.CreateWithOptions(ctx, CreateOptions{
		ProjectID: "proj-t5",
		CWD:       "/tmp/proj-t5",
		ParentID:  normalRoot.ID,
		Owner:     "plume.subagents",
		Title:     "真子会话",
	})
	if err != nil {
		t.Fatal(err)
	}

	spawnTop, err := st.CreateWithOptions(ctx, CreateOptions{
		ProjectID: "proj-t5",
		CWD:       "/tmp/proj-t5",
		Title:     "顶层派生会话",
		SpawnedFrom: &SpawnedFromInfo{
			SessionID:  normalRoot.ID,
			ToolCallID: "call-spawn-1",
			Name:       "worker-t5",
			ReportBack: true,
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	forkTop, err := st.Fork(ctx, normalRoot.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if forkTop.ForkedFrom != normalRoot.ID {
		t.Fatalf("Fork 必须写入 ForkedFrom=%q，got=%q", normalRoot.ID, forkTop.ForkedFrom)
	}
	if forkTop.Model != normalRoot.Model || forkTop.ThinkingEffort != normalRoot.ThinkingEffort {
		t.Fatalf("Fork 应继承来源模型与思考档位：got=(%q,%q)", forkTop.Model, forkTop.ThinkingEffort)
	}

	// 3. 核查 SQLite sessions.parent_id 列：只存真父，spawn/fork/普通会话必须为空串。
	wantSQLParent := map[string]string{
		normalRoot.ID: "",
		realChild.ID:  normalRoot.ID,
		spawnTop.ID:   "",
		forkTop.ID:    "",
	}
	rows, err := st.eng.QueryRowsRO(ctx, "SELECT id, parent_id FROM sessions")
	if err != nil {
		t.Fatal(err)
	}
	if len(rows.Values) != 4 {
		t.Fatalf("应有 4 条会话记录，got=%d", len(rows.Values))
	}
	for _, r := range rows.Values {
		id, _ := r[0].(string)
		pid, _ := r[1].(string)
		if want, ok := wantSQLParent[id]; !ok || pid != want {
			t.Fatalf("SQL parent_id 不符：id=%q got=%q want=%q", id, pid, want)
		}
	}

	// 4. 核查四类会话的谱系语义与 RootSessionID / ListChildren 边界。
	if normalRoot.IsChild() || realChild.SessionKind() != SessionKindChild || spawnTop.IsChild() || forkTop.IsChild() {
		t.Fatalf("四类会话真子判定异常：root=%v child=%s spawn=%v fork=%v",
			normalRoot.IsChild(), realChild.SessionKind(), spawnTop.IsChild(), forkTop.IsChild())
	}
	if realChild.ParentID() != normalRoot.ID || spawnTop.ParentID() != normalRoot.ID || forkTop.ParentID() != normalRoot.ID {
		t.Fatalf("三类衍生会话 ParentID() 均应指向来源会话：child=%q spawn=%q fork=%q",
			realChild.ParentID(), spawnTop.ParentID(), forkTop.ParentID())
	}
	children, err := st.ListChildren(ctx, normalRoot.ID)
	if err != nil || len(children) != 1 || children[0].ID != realChild.ID {
		t.Fatalf("ListChildren 只能返回真子会话，got=%+v err=%v", children, err)
	}
	for id, wantRoot := range map[string]string{
		normalRoot.ID: normalRoot.ID,
		realChild.ID:  normalRoot.ID,
		spawnTop.ID:   spawnTop.ID,
		forkTop.ID:    forkTop.ID,
	} {
		gotRoot, rerr := st.RootSessionID(ctx, id)
		if rerr != nil || gotRoot != wantRoot {
			t.Fatalf("RootSessionID(%q) = %q (err=%v), want %q", id, gotRoot, rerr, wantRoot)
		}
	}

	// 5. 模拟上层树归属推导与模型继承链输入（与 sidebar_session_tree.go / session_model_memory.go 契约一致）。
	all, err := st.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	byID := make(map[string]Summary, len(all))
	for _, s := range all {
		byID[s.ID] = s
	}
	resolveInheritedModel := func(sid string) string {
		cur := sid
		for depth := 0; depth < 4; depth++ {
			s, ok := byID[cur]
			if !ok {
				return ""
			}
			if s.Model != "" {
				return s.Model
			}
			pid := s.ParentID()
			if pid == "" || pid == cur {
				return ""
			}
			cur = pid
		}
		return ""
	}
	for _, id := range []string{normalRoot.ID, realChild.ID, spawnTop.ID, forkTop.ID} {
		if got := resolveInheritedModel(id); got != normalRoot.Model {
			t.Fatalf("会话 %q 通过 ParentID() 链推导模型失败：got=%q want=%q", id, got, normalRoot.Model)
		}
	}

	// 6. 验证删除边界：DeleteTree(normalRoot) 仅级联删除 normalRoot 与 realChild，保留 spawnTop/forkTop 与 spend。
	if _, err := st.RecordSpend(ctx, SpendRecord{
		SessionID: normalRoot.ID, Provider: "anthropic", Model: "claude-sonnet-4", Input: 20, Output: 10, Cost: 0.001, Priced: true,
	}); err != nil {
		t.Fatal(err)
	}
	deleted, err := st.DeleteTree(ctx, normalRoot.ID)
	if err != nil {
		t.Fatalf("DeleteTree 失败：%v", err)
	}
	if len(deleted) != 2 || !slices.Contains(deleted, normalRoot.ID) || !slices.Contains(deleted, realChild.ID) {
		t.Fatalf("DeleteTree 删除集合异常：%v", deleted)
	}
	if slices.Contains(deleted, spawnTop.ID) || slices.Contains(deleted, forkTop.ID) {
		t.Fatalf("DeleteTree 不得误删顶层 spawn/fork 会话：%v", deleted)
	}
	reloadedSpawn, err := st.Get(ctx, spawnTop.ID)
	if err != nil || reloadedSpawn.SpawnOriginID() != normalRoot.ID {
		t.Fatalf("删主树后 spawn 会话应完整可读并保留来源 ID：%+v err=%v", reloadedSpawn, err)
	}
	reloadedFork, err := st.Get(ctx, forkTop.ID)
	if err != nil || reloadedFork.ForkedFrom != normalRoot.ID {
		t.Fatalf("删主树后 fork 会话应完整可读并保留 ForkedFrom：%+v err=%v", reloadedFork, err)
	}
	forkRecs, err := st.Records(ctx, forkTop.ID)
	if err != nil || len(forkRecs) != 1 || forkRecs[0].Message.Text() != "主会话首句" {
		t.Fatalf("删主树后 fork 会话消息应独立存活：%+v err=%v", forkRecs, err)
	}
	spends, err := st.QuerySpend(ctx, 0, 0)
	if err != nil || len(spends) != 1 {
		t.Fatalf("删主树后 spend 账本必须完整保留：got=%d err=%v", len(spends), err)
	}
}

func TestSchemaParityFreshExistingV5AndMigratedV1ToV4(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()

	// 1. 全新建库。
	freshPath := filepath.Join(tmp, "fresh.db")
	freshStore, err := Open(ctx, freshPath)
	if err != nil {
		t.Fatalf("全新建库失败：%v", err)
	}
	freshSnap := inspectSchemaSnapshot(t, ctx, freshStore)
	assertSchemaEqualsCurrent(t, "fresh", freshSnap)
	if err := freshStore.Close(); err != nil {
		t.Fatal(err)
	}

	// 2. 已有 v5 库重开（不得生成 .v5.bak，schema 完全一致）。
	reopenedV5, err := Open(ctx, freshPath)
	if err != nil {
		t.Fatalf("重开已有 v5 库失败：%v", err)
	}
	assertSchemaEqualsCurrent(t, "existing-v5", inspectSchemaSnapshot(t, ctx, reopenedV5))
	_ = reopenedV5.Close()
	if _, err := os.Stat(freshPath + ".v5.bak"); !os.IsNotExist(err) {
		t.Fatalf("已有 v5 库重开不应生成 .v5.bak")
	}

	// 3. v1 -> v5（含 media_refs 回填与热备）。
	v1Path := filepath.Join(tmp, "legacy-v1.db")
	execSQLStatements(t, ctx, v1Path, []string{
		"PRAGMA foreign_keys = ON",
		`CREATE TABLE sessions (id TEXT PRIMARY KEY, updated_at INTEGER NOT NULL, summary TEXT NOT NULL, context TEXT)`,
		`CREATE TABLE records (id INTEGER PRIMARY KEY, session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE, seq INTEGER NOT NULL, body TEXT NOT NULL, UNIQUE (session_id, seq))`,
		`CREATE TABLE queue (id TEXT PRIMARY KEY, session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE, seq INTEGER NOT NULL, body TEXT NOT NULL, created_at INTEGER NOT NULL)`,
		`INSERT INTO sessions (id, updated_at, summary) VALUES ('s-v1', 1000, '{"id":"s-v1","title":"V1会话","createdAt":1000,"updatedAt":1000}')`,
		`INSERT INTO records (session_id, seq, body) VALUES ('s-v1', 0, '{"role":"user","content":[{"type":"image","path":"v1-photo.png"}]}')`,
		"PRAGMA user_version = 1",
	})
	stV1, err := Open(ctx, v1Path)
	if err != nil {
		t.Fatalf("v1 迁移失败：%v", err)
	}
	assertSchemaEqualsCurrent(t, "migrated-v1", inspectSchemaSnapshot(t, ctx, stV1))
	// v6->v7 零兼容重建 media_refs，不再回填旧媒体路径；新写入记录正常落入 scope 归属表。
	if err := stV1.RecordMediaRef(ctx, "s-v1", "v7-photo.png", "image/png"); err != nil {
		t.Fatalf("v7 RecordMediaRef 失败：%v", err)
	}
	refsV1, err := stV1.ReferencedMediaPaths(ctx)
	if err != nil || !refsV1["v7-photo.png"] {
		t.Fatalf("v7 media_refs 登记失败：refs=%+v err=%v", refsV1, err)
	}
	_ = stV1.Close()
	if _, err := os.Stat(v1Path + ".v1.bak"); err != nil {
		t.Fatalf("v1 升级前应生成 .v1.bak：%v", err)
	}

	// 4. v2 -> v5。
	v2Path := filepath.Join(tmp, "legacy-v2.db")
	execSQLStatements(t, ctx, v2Path, []string{
		"PRAGMA foreign_keys = ON",
		`CREATE TABLE sessions (id TEXT PRIMARY KEY, updated_at INTEGER NOT NULL, summary TEXT NOT NULL, context TEXT)`,
		`CREATE TABLE records (id INTEGER PRIMARY KEY, session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE, seq INTEGER NOT NULL, body TEXT NOT NULL, UNIQUE (session_id, seq))`,
		`CREATE TABLE queue (id TEXT PRIMARY KEY, session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE, seq INTEGER NOT NULL, body TEXT NOT NULL, created_at INTEGER NOT NULL)`,
		`CREATE TABLE media_refs (session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE, media_path TEXT NOT NULL, PRIMARY KEY (session_id, media_path))`,
		`INSERT INTO sessions (id, updated_at, summary) VALUES ('s-v2', 1000, '{"id":"s-v2","title":"V2会话","createdAt":1000,"updatedAt":1000}')`,
		"PRAGMA user_version = 2",
	})
	stV2, err := Open(ctx, v2Path)
	if err != nil {
		t.Fatalf("v2 迁移失败：%v", err)
	}
	assertSchemaEqualsCurrent(t, "migrated-v2", inspectSchemaSnapshot(t, ctx, stV2))
	_ = stV2.Close()
	if _, err := os.Stat(v2Path + ".v2.bak"); err != nil {
		t.Fatalf("v2 升级前应生成 .v2.bak：%v", err)
	}

	// 5. v3 -> v5。
	v3Path := filepath.Join(tmp, "legacy-v3.db")
	execSQLStatements(t, ctx, v3Path, []string{
		"PRAGMA foreign_keys = ON",
		`CREATE TABLE sessions (id TEXT PRIMARY KEY, updated_at INTEGER NOT NULL, summary TEXT NOT NULL, context TEXT)`,
		`CREATE TABLE records (id INTEGER PRIMARY KEY, session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE, seq INTEGER NOT NULL, body TEXT NOT NULL, UNIQUE (session_id, seq))`,
		`CREATE TABLE queue (id TEXT PRIMARY KEY, session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE, seq INTEGER NOT NULL, body TEXT NOT NULL, created_at INTEGER NOT NULL)`,
		`CREATE TABLE media_refs (session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE, media_path TEXT NOT NULL, PRIMARY KEY (session_id, media_path))`,
		`CREATE TABLE drafts (session_id TEXT PRIMARY KEY REFERENCES sessions(id) ON DELETE CASCADE, head TEXT NOT NULL, updated_at INTEGER NOT NULL)`,
		`CREATE TABLE draft_chunks (session_id TEXT NOT NULL REFERENCES drafts(session_id) ON DELETE CASCADE, n INTEGER NOT NULL, body TEXT NOT NULL, PRIMARY KEY (session_id, n))`,
		`INSERT INTO sessions (id, updated_at, summary) VALUES ('r3', 1000, '{"id":"r3","title":"根","createdAt":1000,"updatedAt":1000}')`,
		`INSERT INTO sessions (id, updated_at, summary) VALUES ('c3', 1100, '{"id":"c3","title":"子","parentId":"r3","owner":"plume.subagents","createdAt":1100,"updatedAt":1100}')`,
		"PRAGMA user_version = 3",
	})
	stV3, err := Open(ctx, v3Path)
	if err != nil {
		t.Fatalf("v3 迁移失败：%v", err)
	}
	assertSchemaEqualsCurrent(t, "migrated-v3", inspectSchemaSnapshot(t, ctx, stV3))
	_ = stV3.Close()
	if _, err := os.Stat(v3Path + ".v3.bak"); err != nil {
		t.Fatalf("v3 升级前应生成 .v3.bak：%v", err)
	}

	// 6. v4 -> v6（v4 已有 parent_id 列与 idx_sessions_parent，尚无 native_ui_states 与 v6 投影列）。
	v4Path := filepath.Join(tmp, "legacy-v4.db")
	v4Stmts := []string{
		`CREATE TABLE sessions (id TEXT PRIMARY KEY, updated_at INTEGER NOT NULL, summary TEXT NOT NULL, context TEXT, parent_id TEXT NOT NULL DEFAULT '')`,
		`CREATE INDEX IF NOT EXISTS idx_sessions_parent ON sessions(parent_id)`,
		sessionBaselineDDL[4],
		sessionBaselineDDL[5],
		sessionBaselineDDL[6],
		sessionBaselineDDL[7],
		sessionBaselineDDL[8],
		sessionBaselineDDL[9],
		sessionBaselineDDL[10],
		sessionBaselineDDL[11],
		sessionBaselineDDL[12],
		`INSERT INTO sessions (id, updated_at, summary, parent_id) VALUES ('s-v4', 1000, '{"id":"s-v4","title":"V4会话","createdAt":1000,"updatedAt":1000}', '')`,
		"PRAGMA user_version = 4",
	}
	execSQLStatements(t, ctx, v4Path, v4Stmts)
	stV4, err := Open(ctx, v4Path)
	if err != nil {
		t.Fatalf("v4 迁移失败：%v", err)
	}
	assertSchemaEqualsCurrent(t, "migrated-v4", inspectSchemaSnapshot(t, ctx, stV4))
	_ = stV4.Close()
	if _, err := os.Stat(v4Path + ".v4.bak"); err != nil {
		t.Fatalf("v4 升级前应生成 .v4.bak：%v", err)
	}
}

func TestLegacyThinkingDraftEncryptedAndSentAttachmentsRoundTrip(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	dbPath := filepath.Join(tmp, "legacy-fields.db")

	// 1. 规范 Thinking 字段思考草稿 -> UpdateDraft 刷盘 -> 崩溃重启 Open 完整恢复为 Thinking 字段（D4 单轨，不回退读取 Text）。
	st1, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatal(err)
	}
	sess, err := st1.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := st1.UpdateDraft(ctx, sess.ID, DraftHead{Model: "claude-sonnet-4", Provider: "anthropic"}, []llm.Content{
		{Type: "thinking", Thinking: "规范 Thinking 字段思考草稿"},
		{Type: "text", Text: "半截正文回复"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := st1.Close(); err != nil {
		t.Fatal(err)
	}

	st2, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st2.Close() }()

	recovered, err := st2.Records(ctx, sess.ID)
	if err != nil || len(recovered) != 1 {
		t.Fatalf("崩溃重启后应恢复 1 条草稿记录，got=%+v err=%v", recovered, err)
	}
	if recovered[0].Message.StopReason != llm.StopAborted ||
		recovered[0].Message.ThinkingText() != "规范 Thinking 字段思考草稿" ||
		recovered[0].Message.Text() != "半截正文回复" {
		t.Fatalf("思考草稿 Thinking 单轨恢复不符：%+v", recovered[0].Message)
	}

	// 2. 标准 "encryptedContent" 持久化消息 -> 读取 -> Fork & SQLite 导出往返不丢。
	stdEncJSON := `{"role":"assistant","content":[{"type":"thinking","thinking":"step","signature":"rs_std","encryptedContent":"enc_std_blob","reasoningField":"responses"},{"type":"text","text":"done"}]}`
	if err := st2.eng.ExecWrite(ctx, func(rw *sqlitedb.DB) error {
		_, err := rw.Execute(ctx, "INSERT INTO records (session_id, seq, body) VALUES (?, ?, ?)", sess.ID, 1, stdEncJSON)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	// 3. 已发送附件（含新版 FileAttachment 与旧版文本围栏 `// 附件：` 格式）。
	if _, err := st2.AppendReturningSeq(ctx, sess.ID, llm.Message{
		Role:        llm.RoleUser,
		DisplayText: "【spec.pdf】请审阅",
		Content: []llm.Content{
			{Type: "text", Text: "```text\n// 附件：legacy-inline.txt\nbody\n```\n\n[Attached file: spec.pdf — contents not included]\n\n【spec.pdf】请审阅"},
		},
		Attachments: []llm.FileAttachment{
			{Name: "spec.pdf", Label: "spec.pdf", Path: "att-spec.pdf", Kind: "pdf", Bodiless: true},
		},
	}); err != nil {
		t.Fatal(err)
	}

	recs, err := st2.Records(ctx, sess.ID)
	if err != nil || len(recs) != 3 {
		t.Fatalf("读取历史消息集合失败：len=%d err=%v", len(recs), err)
	}
	if recs[1].Message.Content[0].EncryptedContent != "enc_std_blob" {
		t.Fatalf("encryptedContent 键名未解码到 EncryptedContent：%+v", recs[1].Message.Content[0])
	}
	if len(recs[2].Message.Attachments) != 1 || recs[2].Message.Attachments[0].Path != "att-spec.pdf" {
		t.Fatalf("已发送附件未完整往返：%+v", recs[2].Message.Attachments)
	}
	// 发往上游模型前 SanitizeHistory 必须剥离 Attachments，不污染线协议。
	sanitized := llm.SanitizeHistory([]llm.Message{recs[2].Message})
	if len(sanitized) != 1 || len(sanitized[0].Attachments) != 0 {
		t.Fatalf("SanitizeHistory 未剥离本地 Attachments：%+v", sanitized)
	}
	// Markdown 导出应识别旧围栏 `// 附件：legacy-inline.txt`。
	md, err := st2.ExportMarkdown(ctx, sess.ID)
	if err != nil || !strings.Contains(md, "legacy-inline.txt") {
		t.Fatalf("ExportMarkdown 未提取旧内联附件名：err=%v md=%q", err, md)
	}
	// Fork + ExportSessionSQLite + 重开全链路验证 encryptedContent 与 Attachments 不丢失。
	forked, err := st2.Fork(ctx, sess.ID, 2)
	if err != nil {
		t.Fatal(err)
	}
	rawBodyRows, err := st2.eng.QueryRowsRO(ctx, "SELECT body FROM records WHERE session_id = ? AND seq = 1", forked.ID)
	if err != nil || len(rawBodyRows.Values) != 1 {
		t.Fatalf("读取 Fork 后记录原文失败：%v", err)
	}
	rawBodyStr, _ := rawBodyRows.Values[0][0].(string)
	if !bytes.Contains([]byte(rawBodyStr), []byte(`"encryptedContent":"enc_std_blob"`)) {
		t.Fatalf("Fork 重写后应保留 encryptedContent：%s", rawBodyStr)
	}
	exportPath := filepath.Join(tmp, "exported-legacy.db")
	if err := st2.ExportSessionSQLite(ctx, forked.ID, exportPath); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(ctx, exportPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reopened.Close() }()
	expRecs, err := reopened.Records(ctx, forked.ID)
	if err != nil || len(expRecs) != 3 {
		t.Fatalf("导出重开后记录数异常：len=%d err=%v", len(expRecs), err)
	}
	if expRecs[1].Message.Content[0].EncryptedContent != "enc_std_blob" {
		t.Fatalf("导出重开后 EncryptedContent 丢失：%+v", expRecs[1].Message.Content[0])
	}
	if len(expRecs[2].Message.Attachments) != 1 || expRecs[2].Message.Attachments[0].Name != "spec.pdf" {
		t.Fatalf("导出重开后 Attachments 丢失：%+v", expRecs[2].Message.Attachments)
	}
	expRefs, err := reopened.ReferencedMediaPaths(ctx)
	if err != nil || !expRefs["att-spec.pdf"] {
		t.Fatalf("导出重开后 media_refs 应保留已发送附件副本引用：%+v err=%v", expRefs, err)
	}
}
