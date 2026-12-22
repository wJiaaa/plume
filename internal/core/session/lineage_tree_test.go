// lineage_tree_test.go 验证 schema v3->v4 迁移回填、正交子会话与顶层派生语义、CreateWithOptions 拦截、DeleteTree 与并发竞态。
package session

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"

	"github.com/egoist/mygo/plugins/sqlite"

	"plume/internal/core/llm"
	"plume/internal/infra/storage/sqlitedb"
)

func TestSummaryOrthogonalSemantics(t *testing.T) {
	top := Summary{ID: "top-1"}
	if top.IsChild() || top.IsSubsession() || top.SessionKind() != SessionKindTop || top.ParentID() != "" || top.SpawnOriginID() != "" {
		t.Fatalf("顶层会话语义异常：%+v", top)
	}

	child := Summary{ID: "child-1", ParentSessionID: "top-1", Owner: "plume.subagents"}
	if !child.IsChild() || !child.IsSubsession() || child.SessionKind() != SessionKindChild || child.ParentID() != "top-1" {
		t.Fatalf("真子会话语义异常：%+v", child)
	}

	standalone := Summary{ID: "stand-1", Owner: "com.example.ops"}
	if standalone.IsChild() || standalone.IsSubsession() || standalone.SessionKind() != SessionKindStandalone {
		t.Fatalf("独立插件会话语义异常：%+v", standalone)
	}

	spawnedNew := Summary{
		ID: "spawn-1",
		SpawnedFromMeta: &SpawnedFromInfo{
			SessionID:  "top-1",
			ToolCallID: "call-1",
			Name:       "reviewer",
			ReportBack: true,
		},
		Steward:  "steward-a",
		PinModel: true,
	}
	if spawnedNew.IsChild() || spawnedNew.IsSubsession() || spawnedNew.SessionKind() != SessionKindTop {
		t.Fatalf("顶层 SpawnedFromMeta 会话不得误判为子会话：%+v", spawnedNew)
	}
	if spawnedNew.SpawnOriginID() != "top-1" || spawnedNew.ParentID() != "top-1" {
		t.Fatalf("SpawnOriginID/ParentID 异常：origin=%q parent=%q", spawnedNew.SpawnOriginID(), spawnedNew.ParentID())
	}

	var spawnedLegacy Summary
	if err := json.Unmarshal([]byte(`{"id":"spawn-legacy","spawnedFrom":"top-1"}`), &spawnedLegacy); err != nil {
		t.Fatalf("反序列化旧版顶层 spawnedFrom 字符串失败：%v", err)
	}
	if spawnedLegacy.IsChild() || spawnedLegacy.IsSubsession() || spawnedLegacy.SessionKind() != SessionKindTop ||
		spawnedLegacy.SpawnedFromMeta == nil || spawnedLegacy.SpawnedFromMeta.SessionID != "top-1" ||
		spawnedLegacy.SpawnOriginID() != "top-1" || spawnedLegacy.ParentID() != "top-1" {
		t.Fatalf("旧版顶层 spawnedFrom 字符串边界折算异常：%+v", spawnedLegacy)
	}

	forked := Summary{ID: "fork-1", ForkedFrom: "top-1"}
	if forked.IsChild() || forked.IsSubsession() || forked.SessionKind() != SessionKindTop || forked.ParentID() != "top-1" {
		t.Fatalf("ForkedFrom 会话语义异常：%+v", forked)
	}

	// 校验 Spawn Name 正则。
	for _, good := range []string{"a", "worker-1", "a12345678901234567890123"} {
		if !IsValidSpawnName(good) {
			t.Fatalf("合法 Spawn Name 被拒：%q", good)
		}
	}
	for _, bad := range []string{"", " ", "-bad", "Bad", "bad_name", "bad name", "a123456789012345678901234"} {
		if IsValidSpawnName(bad) {
			t.Fatalf("非法 Spawn Name 未拦截：%q", bad)
		}
	}
}

func TestSessionLineageTraversal(t *testing.T) {
	sessions := []Summary{
		{ID: "root", ForkedFrom: "fork"},
		{ID: "child", Owner: "worker", ParentSessionID: "root"},
		{ID: "spawn", SpawnedFromMeta: &SpawnedFromInfo{SessionID: "root"}},
		{ID: "fork", ForkedFrom: "child"},
		{ID: "fork", ForkedFrom: "child"},
		{ID: "standalone", Owner: "worker"},
	}
	if got := DescendantIDs(sessions, "root"); !slices.Equal(got, []string{"child", "fork", "spawn"}) {
		t.Fatalf("后代顺序、去重或环处理错误：%v", got)
	}
	if got := DescendantIDs(sessions, ""); len(got) != 0 {
		t.Fatalf("空根不应命中任何会话：%v", got)
	}
	lookup := func(id string) (Summary, bool) {
		for _, item := range sessions {
			if item.ID == id {
				return item, true
			}
		}
		return Summary{}, false
	}
	if parent, found := sessions[1].TopLevelAncestor(lookup); !found || parent.ID != "root" {
		t.Fatalf("应停在最近的顶层会话：%+v", parent)
	}
	sessions[0].Owner = "worker"
	sessions[0].ParentSessionID = "child"
	for _, item := range []Summary{sessions[1], sessions[5], {ID: "lost", ParentSessionID: "missing"}} {
		if parent, found := item.TopLevelAncestor(lookup); found {
			t.Fatalf("%s 不应解析出顶层祖先：%+v", item.ID, parent)
		}
	}
}

func TestSchemaV3ToV4MigrationBackupAndBackfill(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "legacy-v3.db")

	raw, err := sqlite.Open(ctx, dbPath, sqlite.OpenOptions{})
	if err != nil {
		t.Fatalf("打开旧 v3 库失败：%v", err)
	}
	for _, stmt := range []string{
		"PRAGMA foreign_keys = ON",
		"PRAGMA journal_mode = WAL",
		`CREATE TABLE sessions (id TEXT PRIMARY KEY, updated_at INTEGER NOT NULL, summary TEXT NOT NULL, context TEXT)`,
		`CREATE TABLE records (id INTEGER PRIMARY KEY, session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE, seq INTEGER NOT NULL, body TEXT NOT NULL, UNIQUE (session_id, seq))`,
		`CREATE TABLE queue (id TEXT PRIMARY KEY, session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE, seq INTEGER NOT NULL, body TEXT NOT NULL, created_at INTEGER NOT NULL)`,
		`CREATE TABLE media_refs (session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE, media_path TEXT NOT NULL, PRIMARY KEY (session_id, media_path))`,
		`CREATE TABLE drafts (session_id TEXT PRIMARY KEY REFERENCES sessions(id) ON DELETE CASCADE, head TEXT NOT NULL, updated_at INTEGER NOT NULL)`,
		`CREATE TABLE draft_chunks (session_id TEXT NOT NULL REFERENCES drafts(session_id) ON DELETE CASCADE, n INTEGER NOT NULL, body TEXT NOT NULL, PRIMARY KEY (session_id, n))`,
		`INSERT INTO sessions (id, updated_at, summary) VALUES ('root-1', 1000, '{"id":"root-1","title":"根会话","createdAt":1000,"updatedAt":1000}')`,
		`INSERT INTO sessions (id, updated_at, summary) VALUES ('child-1', 1100, '{"id":"child-1","title":"子会话","parentId":"root-1","owner":"plume.subagents","createdAt":1100,"updatedAt":1100}')`,
		`INSERT INTO sessions (id, updated_at, summary) VALUES ('spawn-top', 1200, '{"id":"spawn-top","title":"顶层派生","spawnedFrom":"root-1","createdAt":1200,"updatedAt":1200}')`,
		`INSERT INTO sessions (id, updated_at, summary) VALUES ('fork-top', 1300, '{"id":"fork-top","title":"普通分叉","forkedFrom":"root-1","createdAt":1300,"updatedAt":1300}')`,
		"PRAGMA user_version = 3",
	} {
		if _, err := raw.Query(ctx, stmt); err != nil {
			t.Fatalf("初始化 v3 库失败 (%s)：%v", stmt, err)
		}
	}
	if err := raw.Close(); err != nil {
		t.Fatalf("关闭旧 v3 库失败：%v", err)
	}

	store, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("v3->v4 升级 Open 失败：%v", err)
	}
	defer func() { _ = store.Close() }()

	ver, err := store.SchemaVersion(ctx)
	if err != nil || ver != CurrentSchemaVersion {
		t.Fatalf("升级后 schema 版本应为 %d，got=%d err=%v", CurrentSchemaVersion, ver, err)
	}
	bakPath := dbPath + ".v3.bak"
	if _, err := os.Stat(bakPath); err != nil {
		t.Fatalf("v3 升级前必须自动生成 %s 热备份：%v", bakPath, err)
	}

	// 验证 parent_id 列与 idx_sessions_parent 索引均已创建并准确回填。
	idxRows, err := store.eng.QueryRowsRO(ctx, "SELECT name FROM sqlite_master WHERE type='index' AND name='idx_sessions_parent'")
	if err != nil || len(idxRows.Values) != 1 {
		t.Fatalf("应存在 idx_sessions_parent 索引，rows=%+v err=%v", idxRows, err)
	}

	children, err := store.ListChildren(ctx, "root-1")
	if err != nil {
		t.Fatalf("ListChildren 失败：%v", err)
	}
	childIDs := make([]string, len(children))
	for i, c := range children {
		childIDs[i] = c.ID
	}
	slices.Sort(childIDs)
	if !slices.Equal(childIDs, []string{"child-1"}) {
		t.Fatalf("仅真子会话应回填 parent_id，顶层派生/分叉不得混入：got=%v", childIDs)
	}

	rootOfChild, err := store.RootSessionID(ctx, "child-1")
	if err != nil || rootOfChild != "root-1" {
		t.Fatalf("真子会话应归入顶层 root-1，got=%q err=%v", rootOfChild, err)
	}
	rootOfSpawn, err := store.RootSessionID(ctx, "spawn-top")
	if err != nil || rootOfSpawn != "spawn-top" {
		t.Fatalf("顶层 SpawnedFrom 会话计费归属应为自身，got=%q err=%v", rootOfSpawn, err)
	}
	rootOfFork, err := store.RootSessionID(ctx, "fork-top")
	if err != nil || rootOfFork != "fork-top" {
		t.Fatalf("普通 ForkedFrom 会话计费归属应为自身，got=%q err=%v", rootOfFork, err)
	}
}

func TestCreateWithOptionsValidationAndAtomicity(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, filepath.Join(t.TempDir(), "opts.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()

	root, err := store.CreateWithOptions(ctx, CreateOptions{
		ProjectID:      "proj-1",
		CWD:            "/tmp/repo",
		Title:          "主会话",
		Model:          "claude-sonnet-4",
		ThinkingEffort: "high",
		PinModel:       true,
		Steward:        "steward-main",
	})
	if err != nil {
		t.Fatalf("创建根会话失败：%v", err)
	}
	if !root.PinModel || root.Steward != "steward-main" || root.SessionKind() != SessionKindTop {
		t.Fatalf("根会话元数据不符：%+v", root)
	}

	otherRoot, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}

	// 创建直接真子会话。
	child, err := store.CreateWithOptions(ctx, CreateOptions{
		ProjectID: "proj-1",
		CWD:       "/tmp/repo",
		ParentID:  root.ID,
		Owner:     "subagents",
		Title:     "探索子代理",
	})
	if err != nil {
		t.Fatalf("创建直接子会话失败：%v", err)
	}
	if !child.IsChild() || !child.IsSubsession() || child.SessionKind() != SessionKindChild || child.ParentID() != root.ID {
		t.Fatalf("子会话语义不符：%+v", child)
	}

	// 1. 严禁子套子（ErrNestedChild）。
	if _, err := store.CreateWithOptions(ctx, CreateOptions{
		ParentID: child.ID,
		Owner:    "subagents",
	}); !errors.Is(err, ErrNestedChild) {
		t.Fatalf("子会话下建子会话必须返回 ErrNestedChild，got=%v", err)
	}

	// 2. 非法 Name 拦截（ErrBadSpawnName）。
	if _, err := store.CreateWithOptions(ctx, CreateOptions{
		SpawnedFrom: &SpawnedFromInfo{SessionID: root.ID, Name: "Invalid_Name"},
	}); !errors.Is(err, ErrBadSpawnName) {
		t.Fatalf("非法 Name 必须返回 ErrBadSpawnName，got=%v", err)
	}

	// 3. ReportBack 必须绑定 ToolCallID（ErrReportNeedsCall），除非显式允许。
	if _, err := store.CreateWithOptions(ctx, CreateOptions{
		SpawnedFrom: &SpawnedFromInfo{SessionID: root.ID, Name: "worker-1", ReportBack: true},
	}); !errors.Is(err, ErrReportNeedsCall) {
		t.Fatalf("未绑定 ToolCallID 的 ReportBack 必须返回 ErrReportNeedsCall，got=%v", err)
	}
	if _, err := store.CreateWithOptions(ctx, CreateOptions{
		SpawnedFrom:                &SpawnedFromInfo{SessionID: root.ID, Name: "worker-explicit", ReportBack: true},
		AllowReportWithoutToolCall: true,
	}); err != nil {
		t.Fatalf("显式允许无 ToolCallID 的 ReportBack 应成功，got=%v", err)
	}

	// 4. CallIn 必须是来源会话的直接子会话（ErrBadSpawnCallIn）。
	otherChild, err := store.CreateWithOptions(ctx, CreateOptions{ParentID: otherRoot.ID, Owner: "side-chat"})
	if err != nil {
		t.Fatal(err)
	}
	for _, badCallIn := range []string{"nonexistent-child", otherRoot.ID, otherChild.ID, "   "} {
		if _, err := store.CreateWithOptions(ctx, CreateOptions{
			SpawnedFrom: &SpawnedFromInfo{
				SessionID:  root.ID,
				ToolCallID: "call-1",
				CallIn:     badCallIn,
				Name:       "worker-2",
				ReportBack: true,
			},
		}); !errors.Is(err, ErrBadSpawnCallIn) {
			t.Fatalf("非法 CallIn=%q 必须返回 ErrBadSpawnCallIn，got=%v", badCallIn, err)
		}
	}

	// 合法 CallIn + ReportBack + ToolCallID 应原子成功。
	spawned, err := store.CreateWithOptions(ctx, CreateOptions{
		ProjectID: "proj-1",
		CWD:       "/tmp/repo",
		Title:     "后台独立任务",
		SpawnedFrom: &SpawnedFromInfo{
			SessionID:  root.ID,
			ToolCallID: "call-99",
			CallIn:     child.ID,
			Name:       "worker-ok",
			ReportBack: true,
		},
	})
	if err != nil {
		t.Fatalf("合法 SpawnedFrom 创建失败：%v", err)
	}
	reloaded, err := store.Get(ctx, spawned.ID)
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.IsChild() || reloaded.IsSubsession() || reloaded.SessionKind() != SessionKindTop {
		t.Fatalf("顶层派生会话不得标记为子会话：%+v", reloaded)
	}
	if reloaded.SpawnOriginID() != root.ID || reloaded.SpawnedFromMeta == nil ||
		reloaded.SpawnedFromMeta.CallIn != child.ID || reloaded.SpawnedFromMeta.ToolCallID != "call-99" ||
		reloaded.SpawnedFromMeta.Name != "worker-ok" || !reloaded.SpawnedFromMeta.ReportBack {
		t.Fatalf("SpawnedFromMeta 持久化不完整：%+v", reloaded)
	}

	// 5. 已归档来源会话触发 ErrArchivedSender。
	if _, err := store.SetArchived(ctx, otherRoot.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateWithOptions(ctx, CreateOptions{
		SpawnedFrom: &SpawnedFromInfo{SessionID: otherRoot.ID, Name: "from-arch"},
	}); !errors.Is(err, ErrArchivedSender) {
		t.Fatalf("从已归档会话派生必须返回 ErrArchivedSender，got=%v", err)
	}
	if _, err := store.CreateWithOptions(ctx, CreateOptions{
		ParentID: otherRoot.ID,
		Owner:    "subagents",
	}); !errors.Is(err, ErrArchivedSender) {
		t.Fatalf("在已归档父会话下建子会话必须返回 ErrArchivedSender，got=%v", err)
	}
}

func TestRecordMetadataRoundTripAndBackwardCompat(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	store, err := Open(ctx, filepath.Join(dir, "meta.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()

	s, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// 普通消息与带完整协作元数据的消息混排，验证 100% 兼容既有 JSON。
	if _, err := store.AppendReturningSeq(ctx, s.ID, llm.Message{
		Role:    llm.RoleUser,
		Content: []llm.Content{{Type: "text", Text: "普通问题"}},
	}); err != nil {
		t.Fatal(err)
	}
	seq1, err := store.AppendRecord(ctx, s.ID, Record{
		Message: llm.Message{
			Role:      llm.RoleUser,
			Synthetic: true,
			Content:   []llm.Content{{Type: "text", Text: "来自同级会话的消息"}},
		},
		Origin:     "peer",
		FromPlugin: "plume.sessions",
		AnsweredBy: "steward",
		Delivery: &RecordDeliveryMeta{
			Kind:          "spawned_report",
			SourceSession: "s-src",
			TargetSession: s.ID,
			ToolCallID:    "call-7",
			Status:        "done",
			Summary:       "已完成代码审查",
			Details:       json.RawMessage(`{"ok":true}`),
		},
		Peer: &RecordPeerMeta{
			LetterID:      "ltr-1",
			FromSessionID: "s-src",
			FromLabel:     "reviewer",
			ToSessionID:   s.ID,
			CWD:           "/tmp/repo",
		},
	})
	if err != nil || seq1 != 1 {
		t.Fatalf("AppendRecord 失败：seq=%d err=%v", seq1, err)
	}

	recs, err := store.Records(ctx, s.ID)
	if err != nil || len(recs) != 2 {
		t.Fatalf("Records 失败：len=%d err=%v", len(recs), err)
	}
	if recs[0].Origin != "" || recs[0].Delivery != nil || recs[0].Peer != nil {
		t.Fatalf("普通消息不应携带扩展元数据：%+v", recs[0])
	}
	got := recs[1]
	if got.Origin != "peer" || got.FromPlugin != "plume.sessions" || got.AnsweredBy != "steward" ||
		got.Delivery == nil || got.Delivery.ToolCallID != "call-7" ||
		got.Peer == nil || got.Peer.LetterID != "ltr-1" || got.Peer.FromLabel != "reviewer" {
		t.Fatalf("Record 协作扩展字段回读不符：%+v", got)
	}

	// Fork 与 ExportSessionSQLite 均应完整保留扩展元数据。
	forked, err := store.Fork(ctx, s.ID, 1)
	if err != nil {
		t.Fatal(err)
	}
	forkRecs, err := store.Records(ctx, forked.ID)
	if err != nil || len(forkRecs) != 2 || forkRecs[1].Peer == nil || forkRecs[1].Peer.LetterID != "ltr-1" {
		t.Fatalf("Fork 未保留 Record 协作元数据：%+v err=%v", forkRecs, err)
	}
	exportPath := filepath.Join(dir, "export-meta.db")
	if err := store.ExportSessionSQLite(ctx, s.ID, exportPath); err != nil {
		t.Fatalf("ExportSessionSQLite 失败：%v", err)
	}
	exported, err := Open(ctx, exportPath)
	if err != nil {
		t.Fatalf("重开导出库失败：%v", err)
	}
	defer func() { _ = exported.Close() }()
	expRecs, err := exported.Records(ctx, s.ID)
	if err != nil || len(expRecs) != 2 || expRecs[1].AnsweredBy != "steward" || expRecs[1].Delivery == nil || expRecs[1].Delivery.Kind != "spawned_report" {
		t.Fatalf("ExportSessionSQLite 未保留 Record 协作元数据：%+v err=%v", expRecs, err)
	}
}

func TestDeleteTreeCascadeMediaRefCountKeepSpendAndTreeQueries(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	store, err := Open(ctx, filepath.Join(dir, "tree.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()

	root, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	child1, err := store.CreateWithOptions(ctx, CreateOptions{ParentID: root.ID, Owner: "subagents", Title: "c1"})
	if err != nil {
		t.Fatal(err)
	}
	child2, err := store.CreateWithOptions(ctx, CreateOptions{ParentID: root.ID, Owner: "side-chat", Title: "c2"})
	if err != nil {
		t.Fatal(err)
	}
	spawnedTop, err := store.CreateWithOptions(ctx, CreateOptions{
		SpawnedFrom: &SpawnedFromInfo{SessionID: root.ID, Name: "peer-1"},
		Title:       "独立顶层派生",
	})
	if err != nil {
		t.Fatal(err)
	}
	survivor, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}

	// 核对 ListWithChildren（根在首位）与 ListLiveIDs。
	tree, err := store.ListWithChildren(ctx, root.ID)
	if err != nil || len(tree) != 3 || tree[0].ID != root.ID {
		t.Fatalf("ListWithChildren 异常：%+v err=%v", tree, err)
	}
	liveBefore, err := store.ListLiveIDs(ctx)
	if err != nil || len(liveBefore) != 5 {
		t.Fatalf("ListLiveIDs 应返回 5 个存活会话，got=%v err=%v", liveBefore, err)
	}

	// 写入消息、草稿、队列、媒体引用（含独占图与共享图）与 spend 账本。
	_ = store.Append(ctx, root.ID, llm.Message{
		Role:    llm.RoleUser,
		Content: []llm.Content{{Type: "image", Path: "root-only.png"}, {Type: "image", Path: "shared.png"}},
	})
	_ = store.Append(ctx, child1.ID, llm.Message{
		Role:    llm.RoleUser,
		Content: []llm.Content{{Type: "image", Path: "child-only.png"}},
	})
	_ = store.Append(ctx, survivor.ID, llm.Message{
		Role:    llm.RoleUser,
		Content: []llm.Content{{Type: "image", Path: "shared.png"}},
	})
	_ = store.UpdateDraft(ctx, root.ID, DraftHead{Model: "m"}, []llm.Content{{Type: "text", Text: "draft-root"}})
	_ = store.UpdateDraft(ctx, child2.ID, DraftHead{Model: "m"}, []llm.Content{{Type: "text", Text: "draft-c2"}})
	_, _ = store.Enqueue(ctx, child1.ID, QueueItem{Text: "queued-c1"})
	_, _ = store.RecordSpend(ctx, SpendRecord{SessionID: root.ID, Provider: "p", Model: "m", Input: 100, Output: 50, Cost: 0.01, Priced: true})
	_, _ = store.RecordSpend(ctx, SpendRecord{SessionID: child1.ID, Provider: "p", Model: "m", Input: 60, Output: 20, Cost: 0.005, Priced: true})

	var hookDeleted []string
	store.OnDeleted(func(sid string) {
		hookDeleted = append(hookDeleted, sid)
		// 回调内重入查询不得死锁。
		_, _ = store.ListLiveIDs(ctx)
	})

	deleted, err := store.DeleteTree(ctx, root.ID)
	if err != nil {
		t.Fatalf("DeleteTree 失败：%v", err)
	}
	if len(deleted) != 3 || deleted[0] != root.ID || !slices.Contains(deleted, child1.ID) || !slices.Contains(deleted, child2.ID) {
		t.Fatalf("DeleteTree 返回的已删 ID 列表不符：%v", deleted)
	}
	if !slices.Equal(hookDeleted, deleted) {
		t.Fatalf("OnDeleted 钩子应收到全部已删树节点：got=%v want=%v", hookDeleted, deleted)
	}

	// 顶层派生会话与无关会话必须完整存活。
	liveAfter, err := store.ListLiveIDs(ctx)
	if err != nil || len(liveAfter) != 2 || !slices.Contains(liveAfter, spawnedTop.ID) || !slices.Contains(liveAfter, survivor.ID) {
		t.Fatalf("删树后存活会话集合异常：got=%v err=%v", liveAfter, err)
	}
	// 子表（records/drafts/queue）全部级联清空。
	for _, tbl := range []string{"records", "drafts", "draft_chunks", "queue"} {
		r, qErr := store.eng.QueryRowsRO(ctx, fmt.Sprintf("SELECT COUNT(*) FROM %s WHERE session_id IN (?, ?, ?)", tbl), root.ID, child1.ID, child2.ID)
		if qErr != nil || sqlitedb.RowOf(r.Values[0]).Int(0) != 0 {
			t.Fatalf("表 %s 未级联清空：rows=%+v err=%v", tbl, r, qErr)
		}
	}
	// media_refs 按引用计数释放：独占图移除、共享图保留。
	refs, err := store.ReferencedMediaPaths(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if refs["root-only.png"] || refs["child-only.png"] || !refs["shared.png"] {
		t.Fatalf("media_refs 引用计数释放异常：%+v", refs)
	}
	// spend 账本必须完整保留。
	spends, err := store.QuerySpend(ctx, 0, 0)
	if err != nil || len(spends) != 2 {
		t.Fatalf("DeleteTree 必须保留 spend 账本，got=%d err=%v", len(spends), err)
	}
}

func TestLineageTreeConcurrentRace(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, filepath.Join(t.TempDir(), "race-tree.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()

	const trees = 4
	roots := make([]Summary, trees)
	for i := range trees {
		r, err := store.Create(ctx)
		if err != nil {
			t.Fatal(err)
		}
		roots[i] = r
	}

	var wg sync.WaitGroup
	errCh := make(chan error, 64)
	for i := range trees {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			rid := roots[idx].ID
			for j := range 4 {
				c, err := store.CreateWithOptions(ctx, CreateOptions{
					ParentID: rid,
					Owner:    "subagents",
					Title:    fmt.Sprintf("c-%d-%d", idx, j),
				})
				if err != nil {
					errCh <- err
					return
				}
				if _, err := store.RootSessionID(ctx, c.ID); err != nil {
					errCh <- err
					return
				}
				if _, err := store.ListChildren(ctx, rid); err != nil {
					errCh <- err
					return
				}
				if _, err := store.ListWithChildren(ctx, rid); err != nil {
					errCh <- err
					return
				}
				if _, err := store.ListLiveIDs(ctx); err != nil {
					errCh <- err
					return
				}
			}
			if idx%2 == 0 {
				if _, err := store.DeleteTree(ctx, rid); err != nil {
					errCh <- err
				}
			}
		}(i)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("并发会话树读写/删树出错：%v", err)
	}
}
