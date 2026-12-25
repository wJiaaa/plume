// golden_upgrade_test.go 覆盖历史语料黄金回归：v1/v5 旧库升级至当前 Schema 并保留 spawnedFromMeta 规范字段，
// 以及流式思考草稿单轨编解码往返与空思考防误吞 Text 校验。
package session

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	"plume/internal/core/llm"
	"plume/internal/infra/storage/sqlitedb"
)

func TestGoldenSessionDBUpgradeV1ToCurrent(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()

	// 1. 构造真实 v1 旧库（含完整 spawnedFromMeta 顶层派生会话与 submit_plan 历史工具结果记录）。
	v1Path := filepath.Join(tmp, "golden-v1.db")
	execSQLStatements(t, ctx, v1Path, []string{
		`CREATE TABLE sessions (id TEXT PRIMARY KEY, updated_at INTEGER NOT NULL, summary TEXT NOT NULL, context TEXT)`,
		`CREATE TABLE records (id INTEGER PRIMARY KEY, session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE, seq INTEGER NOT NULL, body TEXT NOT NULL, UNIQUE (session_id, seq))`,
		`INSERT INTO sessions (id, updated_at, summary) VALUES ('s-root', 1000, '{"id":"s-root","title":"历史根会话","projectId":"proj-1","createdAt":1000,"updatedAt":1000}')`,
		`INSERT INTO sessions (id, updated_at, summary) VALUES ('s-meta-spawn', 1200, '{"id":"s-meta-spawn","title":"完整派生元信息","projectId":"proj-1","spawnedFromMeta":{"sessionId":"s-root","toolCallId":"call-42","name":"audit","reportBack":true},"createdAt":1080,"updatedAt":1200}')`,
		`INSERT INTO records (session_id, seq, body) VALUES ('s-root', 0, '{"role":"assistant","content":[{"type":"tool_result","id":"c-plan","name":"submit_plan","result":"{\"title\":\"历史计划\",\"plan\":\"1. 完成步骤一\",\"status\":\"approved\"}"}]}')`,
		`PRAGMA user_version = 1`,
	})

	st, err := Open(ctx, v1Path)
	if err != nil {
		t.Fatalf("v1 黄金旧库升级失败：%v", err)
	}
	defer func() { _ = st.Close() }()

	if ver, err := st.SchemaVersion(ctx); err != nil || ver != CurrentSchemaVersion {
		t.Fatalf("期望升级后版本=%d，实际=%d err=%v", CurrentSchemaVersion, ver, err)
	}

	metaSpawn, err := st.Get(ctx, "s-meta-spawn")
	if err != nil {
		t.Fatalf("读取完整派生会话失败：%v", err)
	}
	if metaSpawn.IsChild() || metaSpawn.SessionKind() != SessionKindTop {
		t.Fatalf("顶层派生会话不应被误判为子会话：%+v", metaSpawn)
	}
	if metaSpawn.SpawnedFromMeta == nil || metaSpawn.SpawnedFromMeta.SessionID != "s-root" ||
		metaSpawn.SpawnedFromMeta.ToolCallID != "call-42" || metaSpawn.SpawnedFromMeta.Name != "audit" ||
		!metaSpawn.SpawnedFromMeta.ReportBack {
		t.Fatalf("升级后 SpawnedFromMeta 异常：%+v", metaSpawn.SpawnedFromMeta)
	}

	// 触发一次摘要写回，确认落盘 JSON 保留单一 spawnedFromMeta 规范字段。
	if _, err := st.Rename(ctx, "s-meta-spawn", "已升级派生会话"); err != nil {
		t.Fatalf("重命名写回失败：%v", err)
	}
	rawRow, found, err := st.eng.QueryRowRO(ctx, `SELECT summary FROM sessions WHERE id = ?`, "s-meta-spawn")
	if err != nil || !found || len(rawRow) == 0 {
		t.Fatalf("读取写回后原始 summary 失败：found=%v err=%v", found, err)
	}
	var rawMap map[string]any
	if err := json.Unmarshal([]byte(sqlitedb.RowOf(rawRow).String(0)), &rawMap); err != nil {
		t.Fatalf("写回后 summary JSON 无效：%v", err)
	}
	if _, hasMeta := rawMap["spawnedFromMeta"]; !hasMeta {
		t.Fatalf("写回后 summary 必须保留 spawnedFromMeta：%v", rawMap)
	}

	// 2. 构造真实 v5 旧库，确认 v5 升级至当前版本后无损保留派生元信息。
	v5Path := filepath.Join(tmp, "golden-v5.db")
	v5Stmts := []string{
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
		sessionBaselineDDL[13],
		sessionBaselineDDL[14],
		`INSERT INTO sessions (id, updated_at, summary, parent_id) VALUES ('v5-root', 2000, '{"id":"v5-root","title":"V5主会话","createdAt":2000,"updatedAt":2000}', '')`,
		`INSERT INTO sessions (id, updated_at, summary, parent_id) VALUES ('v5-spawn', 2100, '{"id":"v5-spawn","title":"V5派生","spawnedFromMeta":{"sessionId":"v5-root"},"createdAt":2050,"updatedAt":2100}', '')`,
		`PRAGMA user_version = 5`,
	}
	execSQLStatements(t, ctx, v5Path, v5Stmts)

	stV5, err := Open(ctx, v5Path)
	if err != nil {
		t.Fatalf("v5 黄金旧库升级失败：%v", err)
	}
	defer func() { _ = stV5.Close() }()

	v5Spawn, err := stV5.Get(ctx, "v5-spawn")
	if err != nil {
		t.Fatalf("读取 v5 派生会话失败：%v", err)
	}
	if v5Spawn.SpawnedFromMeta == nil || v5Spawn.SpawnedFromMeta.SessionID != "v5-root" || v5Spawn.SpawnOriginID() != "v5-root" {
		t.Fatalf("v5 升级后 SpawnedFromMeta 异常：%+v", v5Spawn)
	}
}

func TestDraftThinkingBlockSingleTrackRoundTrip(t *testing.T) {
	// 1. 单元测试：filterDraftBlocks 单轨读取 Thinking，空 Thinking 绝不误吞无关 Text。
	blocks := filterDraftBlocks([]llm.Content{
		{Type: "thinking", Thinking: "先分析调用链"},
		{Type: "thinking", Thinking: "", Text: "must-not-leak-into-thinking"},
		{Type: "text", Text: "最终答复"},
	})
	if len(blocks) != 3 {
		t.Fatalf("期望 3 个草稿块，实际=%+v", blocks)
	}
	if blocks[0].Type != "thinking" || blocks[0].Text != "先分析调用链" {
		t.Fatalf("正常思考块提取异常：%+v", blocks[0])
	}
	if blocks[1].Type != "thinking" || blocks[1].Text != "" {
		t.Fatalf("空思考块严禁回退吞入 Text 字段：%+v", blocks[1])
	}
	if blocks[2].Type != "text" || blocks[2].Text != "最终答复" {
		t.Fatalf("文本块提取异常：%+v", blocks[2])
	}

	// 2. 端到端往返：增量流式写草稿（含思考增量与空思考带 Text）+ 崩溃重启恢复。
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "draft-thinking.db")
	st, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatal(err)
	}
	sum, err := st.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}

	head := DraftHead{Model: "claude-sonnet-4", Provider: "anthropic", Timestamp: 12345}
	st.UpdateDraft(ctx, sum.ID, head, []llm.Content{
		{Type: "thinking", Thinking: "第一步：定位边界"},
		{Type: "thinking", Thinking: "", Text: "leaked-text"},
	})
	st.UpdateDraft(ctx, sum.ID, head, []llm.Content{
		{Type: "thinking", Thinking: "第一步：定位边界；第二步：单轨收口"},
		{Type: "thinking", Thinking: "", Text: "leaked-text"},
		{Type: "text", Text: "已完成重构。"},
	})
	// 关闭库会自动将活跃草稿刷入 drafts/draft_chunks，模拟未落正式记录即退出。
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("重开会话库恢复草稿失败：%v", err)
	}
	defer func() { _ = reopened.Close() }()

	recs, err := reopened.Records(ctx, sum.ID)
	if err != nil || len(recs) != 1 {
		t.Fatalf("期望恢复 1 条草稿消息，实际 len=%d err=%v", len(recs), err)
	}
	content := recs[0].Message.Content
	if len(content) != 2 {
		t.Fatalf("期望仅恢复 1 个思考块 + 1 个正文块（空思考块不应生成），实际=%+v", content)
	}
	if content[0].Type != "thinking" || content[0].Thinking != "第一步：定位边界；第二步：单轨收口" || content[0].Text != "" {
		t.Fatalf("恢复后的思考块内容或字段归属异常：%+v", content[0])
	}
	if content[1].Type != "text" || content[1].Text != "已完成重构。" {
		t.Fatalf("恢复后的正文块异常：%+v", content[1])
	}
}
