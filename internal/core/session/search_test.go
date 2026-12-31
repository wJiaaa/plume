package session

import (
	"context"
	"encoding/json"
	"math"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"plume/internal/core/llm"
)

func TestSearchFTS5LifecycleAndQueries(t *testing.T) {
	ctx := context.Background()
	st, err := Open(ctx, filepath.Join(t.TempDir(), "search.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	s1, err := st.CreateWithOptions(ctx, CreateOptions{Title: "架构评审会话"})
	if err != nil {
		t.Fatal(err)
	}
	s2, err := st.CreateWithOptions(ctx, CreateOptions{Title: "普通会话"})
	if err != nil {
		t.Fatal(err)
	}
	archived, err := st.CreateWithOptions(ctx, CreateOptions{Title: "已归档会话"})
	if err != nil {
		t.Fatal(err)
	}
	child, err := st.CreateWithOptions(ctx, CreateOptions{ParentID: s1.ID, Owner: "plume.subagents", Title: "隐藏子会话"})
	if err != nil {
		t.Fatal(err)
	}

	seq0, err := st.AppendReturningSeq(ctx, s1.ID, llm.Message{
		Role:    llm.RoleUser,
		Content: []llm.Content{{Type: "text", Text: `排查 "compaction" 引擎的 C++ 错误码 E_STREAM_9042`}},
	})
	if err != nil {
		t.Fatal(err)
	}
	seq1, err := st.AppendReturningSeq(ctx, s1.ID, llm.Message{
		Role:    llm.RoleAssistant,
		Content: []llm.Content{{Type: "text", Text: "修复了 go 编译器缓存失效问题与重试退避"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Append(ctx, s2.ID, llm.Message{
		Role:    llm.RoleUser,
		Content: []llm.Content{{Type: "text", Text: "另一条会话提到 E_STREAM_9042 与数据库连接池"}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.Append(ctx, archived.ID, llm.Message{
		Role:    llm.RoleUser,
		Content: []llm.Content{{Type: "text", Text: "归档里的 E_STREAM_9042 不应出现在跨会话搜索"}},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SetArchived(ctx, archived.ID, true); err != nil {
		t.Fatal(err)
	}
	if err := st.Append(ctx, child.ID, llm.Message{
		Role:    llm.RoleUser,
		Content: []llm.Content{{Type: "text", Text: "子会话里的 E_STREAM_9042 不应出现在跨会话搜索"}},
	}); err != nil {
		t.Fatal(err)
	}

	// 1. Trigram 长词 + 含引号/特殊字符 + 混合短词 AND 查询。
	hits, err := st.SearchSessionRecordsBefore(ctx, s1.ID, `"compaction" C++ E_STREAM_9042`, math.MaxInt, 5)
	if err != nil || len(hits) != 1 || hits[0].Seq != seq0 {
		t.Fatalf("trigram 特殊字符查询失败：hits=%+v err=%v", hits, err)
	}

	// 2. 纯 1–2 字符中文/英文短词查询（绕开 trigram 3 字门槛仍须命中）。
	shortHits, err := st.SearchSessionRecordsBefore(ctx, s1.ID, "go 退避", math.MaxInt, 5)
	if err != nil || len(shortHits) != 1 || shortHits[0].Seq != seq1 {
		t.Fatalf("2 字符短词查询失败：hits=%+v err=%v", shortHits, err)
	}

	// 3. 跨会话搜索只返回未归档顶层会话且按会话去重。
	allHits, _, err := st.SearchAllSessions(ctx, "E_STREAM_9042", 10, nil)
	if err != nil || len(allHits) != 2 {
		t.Fatalf("跨会话搜索应命中 2 个顶层未归档会话，got=%+v err=%v", allHits, err)
	}
	for _, h := range allHits {
		if h.SessionID == archived.ID || h.SessionID == child.ID {
			t.Fatalf("跨会话搜索不应返回归档或子会话：%q", h.SessionID)
		}
	}

	// 4. UpdateRecord 必须同步替换 FTS 索引，旧词消失、新词可查。
	if err := st.UpdateRecord(ctx, s1.ID, seq1, llm.Message{
		Role:    llm.RoleAssistant,
		Content: []llm.Content{{Type: "text", Text: "已改写为全新的 UNIQUE_UPDATED_PHRASE"}},
	}); err != nil {
		t.Fatal(err)
	}
	if oldHits, err := st.SearchSessionRecordsBefore(ctx, s1.ID, "编译器缓存失效", math.MaxInt, 5); err != nil || len(oldHits) != 0 {
		t.Fatalf("UpdateRecord 后旧词不应再命中：hits=%+v err=%v", oldHits, err)
	}
	if newHits, err := st.SearchSessionRecordsBefore(ctx, s1.ID, "UNIQUE_UPDATED_PHRASE", math.MaxInt, 5); err != nil || len(newHits) != 1 {
		t.Fatalf("UpdateRecord 后新词应可命中：hits=%+v err=%v", newHits, err)
	}

	// 5. Fork 必须为新会话建齐 FTS 索引。
	forked, err := st.Fork(ctx, s1.ID, seq1)
	if err != nil {
		t.Fatal(err)
	}
	if fHits, err := st.SearchSessionRecordsBefore(ctx, forked.ID, "UNIQUE_UPDATED_PHRASE", math.MaxInt, 5); err != nil || len(fHits) != 1 {
		t.Fatalf("Fork 后的新会话应保留全文检索索引：hits=%+v err=%v", fHits, err)
	}

	// 6. TruncateFrom 必须清除被截断消息的 FTS 索引。
	if _, err := st.TruncateFrom(ctx, s1.ID, seq1); err != nil {
		t.Fatal(err)
	}
	if tHits, err := st.SearchSessionRecordsBefore(ctx, s1.ID, "UNIQUE_UPDATED_PHRASE", math.MaxInt, 5); err != nil || len(tHits) != 0 {
		t.Fatalf("TruncateFrom 后被删消息不应残留 FTS 命中：hits=%+v err=%v", tHits, err)
	}

	// 7. Delete / DeleteTree 必须清除被删会话全部 FTS 索引（无孤儿行）。
	if err := st.Delete(ctx, forked.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DeleteTree(ctx, s1.ID); err != nil {
		t.Fatal(err)
	}
	if err := st.Delete(ctx, s2.ID); err != nil {
		t.Fatal(err)
	}
	if remHits, _, err := st.SearchAllSessions(ctx, "E_STREAM_9042", 10, nil); err != nil || len(remHits) != 0 {
		t.Fatalf("删会话后不应残留跨会话 FTS 命中：hits=%+v err=%v", remHits, err)
	}
	rows, err := st.eng.QueryRowsRO(ctx, "SELECT COUNT(*) FROM records_fts WHERE rowid NOT IN (SELECT id FROM records)")
	if err != nil {
		t.Fatal(err)
	}
	if orphan := rows.Values[0][0]; orphan != int64(0) {
		t.Fatalf("records_fts 存在孤儿索引行：%v", orphan)
	}
}

func TestMigrateV9ToV10BackfillsRecordsFTS(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "v9_upgrade.db")

	// 构造真实 Schema v9 库并写入一条历史消息（无 records_fts 表）。
	v9DDL := append([]string{}, sessionCoreDDL...)
	v9DDL = append(v9DDL, sessionSecondaryIndexDDL...)
	v9DDL = append(v9DDL, sessionV8DDL...)
	v9DDL = append(v9DDL, sessionV9DDL...)
	v9DDL = append(v9DDL, "PRAGMA user_version = 9")
	execSQLStatements(t, ctx, dbPath, v9DDL)

	sumJSON, _ := json.Marshal(Summary{ID: "legacy-s1", Title: "历史会话", UpdatedAt: 1000, MessageCount: 1})
	recJSON, _ := marshalRecordBody(Record{
		Seq: 0,
		Message: llm.Message{
			Role:    llm.RoleUser,
			Content: []llm.Content{{Type: "text", Text: "来自 Schema v9 的历史排障记录 V9_LEGACY_KEY"}},
		},
	})
	execSQLStatements(t, ctx, dbPath, []string{
		"INSERT INTO sessions (id, updated_at, summary, parent_id, project_id, owner, archived, pinned) VALUES ('legacy-s1', 1000, '" + strings.ReplaceAll(string(sumJSON), "'", "''") + "', '', '', '', 0, 0)",
		"INSERT INTO records (session_id, seq, body) VALUES ('legacy-s1', 0, '" + strings.ReplaceAll(string(recJSON), "'", "''") + "')",
	})

	st, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("v9 -> v10 升级失败：%v", err)
	}
	defer func() { _ = st.Close() }()

	if ver, err := st.SchemaVersion(ctx); err != nil || ver != CurrentSchemaVersion {
		t.Fatalf("升级后版本应为 %d，got=%d err=%v", CurrentSchemaVersion, ver, err)
	}
	hits, _, err := st.SearchAllSessions(ctx, "V9_LEGACY_KEY", 5, nil)
	if err != nil || len(hits) != 1 || hits[0].SessionID != "legacy-s1" {
		t.Fatalf("v9 历史消息回填后应可经 FTS5 命中：hits=%+v err=%v", hits, err)
	}
}

func TestSearchCrossSessionDedupBeforeLimitRoleAndUnicodeShortTerms(t *testing.T) {
	ctx := context.Background()
	st, err := Open(ctx, filepath.Join(t.TempDir(), "search_edge.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	older, err := st.CreateWithOptions(ctx, CreateOptions{Title: "早期会话"})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Append(ctx, older.ID, llm.Message{
		Role:    llm.RoleUser,
		Content: []llm.Content{{Type: "text", Text: "早期排查 shared_err 与 go 以及 über 参数"}},
	}); err != nil {
		t.Fatal(err)
	}

	noisy, err := st.CreateWithOptions(ctx, CreateOptions{Title: "高频噪音会话"})
	if err != nil {
		t.Fatal(err)
	}
	// 单一最新会话写入 70 条含 shared_err 的消息，绝不能挤掉 older 会话。
	for i := 0; i < 70; i++ {
		if err := st.Append(ctx, noisy.ID, llm.Message{
			Role:    llm.RoleAssistant,
			Content: []llm.Content{{Type: "text", Text: "高频日志 shared_err 重复记录"}},
		}); err != nil {
			t.Fatal(err)
		}
	}

	allHits, _, err := st.SearchAllSessions(ctx, "shared_err", 8, nil)
	if err != nil || len(allHits) != 2 {
		t.Fatalf("高频单会话不应挤掉其他匹配会话，got=%+v err=%v", allHits, err)
	}
	if allHits[0].Role == "" || allHits[1].Role == "" {
		t.Fatalf("SearchAllSessions 必须填充 Role，got=%+v", allHits)
	}

	// 混合长短词在长会话中分页不应截断漏召。
	if err := st.Append(ctx, older.ID, llm.Message{
		Role:    llm.RoleAssistant,
		Content: []llm.Content{{Type: "text", Text: "保留这条不含短词的 shared_err"}},
	}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 70; i++ {
		if err := st.Append(ctx, older.ID, llm.Message{
			Role:    llm.RoleAssistant,
			Content: []llm.Content{{Type: "text", Text: "后续大量 shared_err 日志不含短词"}},
		}); err != nil {
			t.Fatal(err)
		}
	}
	mixedHits, err := st.SearchSessionRecordsBefore(ctx, older.ID, "shared_err go", math.MaxInt, 5)
	if err != nil || len(mixedHits) != 1 || mixedHits[0].Seq != 0 {
		t.Fatalf("混合长短词分页检索不应漏召早期 seq=0：got=%+v err=%v", mixedHits, err)
	}

	// 非 ASCII 大小写短词 "Üb" 必须命中 "über"，含 NUL 字节查询不得触发 FTS5 语法错。
	uniHits, _, err := st.SearchAllSessions(ctx, "Üb", 5, nil)
	if err != nil || len(uniHits) != 1 || uniHits[0].SessionID != older.ID {
		t.Fatalf("非 ASCII 短词大小写折叠应命中 older：got=%+v err=%v", uniHits, err)
	}
	if _, _, err := st.SearchAllSessions(ctx, "shared\x00_err", 5, nil); err != nil {
		t.Fatalf("含 NUL 字节的查询不应报错：%v", err)
	}

	// 空 terms 守卫。
	if _, ok := MatchAllSearchTerms("hello", nil); ok {
		t.Fatal("空 terms 不应命中")
	}
}

func TestMigrateV9ToV10ExcludesLegacyRecallEchoes(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "v9_recall_echo.db")

	v9DDL := append([]string{}, sessionCoreDDL...)
	v9DDL = append(v9DDL, sessionSecondaryIndexDDL...)
	v9DDL = append(v9DDL, sessionV8DDL...)
	v9DDL = append(v9DDL, sessionV9DDL...)
	v9DDL = append(v9DDL, "PRAGMA user_version = 9")
	execSQLStatements(t, ctx, dbPath, v9DDL)

	sumJSON, _ := json.Marshal(Summary{ID: "legacy-echo", Title: "回声测试", UpdatedAt: 1000, MessageCount: 3})
	r0, _ := marshalRecordBody(Record{
		Seq: 0,
		Message: llm.Message{
			Role:    llm.RoleUser,
			Content: []llm.Content{{Type: "text", Text: "真实记录 ECHO_MARKER_77"}},
		},
	})
	r1, _ := marshalRecordBody(Record{
		Seq: 1,
		Message: llm.Message{
			Role:    llm.RoleAssistant,
			Content: []llm.Content{{Type: "tool_use", ID: "old-rc-1", Name: "mcp__plume__recall", Input: json.RawMessage(`{"query":"ECHO_MARKER_77"}`)}},
		},
	})
	r2, _ := marshalRecordBody(Record{
		Seq: 2,
		Message: llm.Message{
			Role:    llm.RoleUser,
			Content: []llm.Content{{Type: "tool_result", ToolUseID: "old-rc-1", Name: "", Result: "旧无名回声 ECHO_MARKER_77"}},
		},
	})
	esc := func(b []byte) string { return strings.ReplaceAll(string(b), "'", "''") }
	execSQLStatements(t, ctx, dbPath, []string{
		"INSERT INTO sessions (id, updated_at, summary, parent_id, project_id, owner, archived, pinned) VALUES ('legacy-echo', 1000, '" + esc(sumJSON) + "', '', '', '', 0, 0)",
		"INSERT INTO records (session_id, seq, body) VALUES ('legacy-echo', 0, '" + esc(r0) + "')",
		"INSERT INTO records (session_id, seq, body) VALUES ('legacy-echo', 1, '" + esc(r1) + "')",
		"INSERT INTO records (session_id, seq, body) VALUES ('legacy-echo', 2, '" + esc(r2) + "')",
	})

	st, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("open migrated db: %v", err)
	}
	defer func() { _ = st.Close() }()

	hits, err := st.SearchSessionRecordsBefore(ctx, "legacy-echo", "ECHO_MARKER_77", math.MaxInt, 10)
	if err != nil || len(hits) != 1 || hits[0].Seq != 0 {
		t.Fatalf("迁移回填必须排除 mcp__plume__recall 与关联无名 tool_result 回声，got=%+v err=%v", hits, err)
	}
}

func TestStoreSanitizesInvalidUTF8OnRecordsFTSTraceAndMedia(t *testing.T) {
	ctx := context.Background()
	st, err := Open(ctx, filepath.Join(t.TempDir(), "utf8_boundary.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	sess, err := st.CreateWithOptions(ctx, CreateOptions{Title: "编码边界会话"})
	if err != nil {
		t.Fatal(err)
	}

	// 构造真实腰斩 3 字节中文字符的非法 UTF-8 串（总字节 < 4096 且 rune 数 < 4096），
	// 验证 records + records_fts 事务、UpdateRecord、检索查询、trace_events 与 media_assets 均不报错。
	badResult := "spec/tech/mygo-runtime.md:27: 探针禁\xe7\xa6\nUNIQUE_UTF8_TOKEN_88"
	if utf8.ValidString(badResult) {
		t.Fatal("测试夹具本身应包含非法 UTF-8 字节")
	}

	seq, err := st.AppendReturningSeq(ctx, sess.ID, llm.Message{
		Role: llm.RoleUser,
		Content: []llm.Content{{
			Type:      "tool_result",
			ToolUseID: "call-bad-utf8",
			Name:      "bash",
			Result:    badResult,
		}},
	})
	if err != nil {
		t.Fatalf("含非法 UTF-8 的 tool_result 写入不应失败：%v", err)
	}
	if err := st.UpdateRecord(ctx, sess.ID, seq, llm.Message{
		Role: llm.RoleUser,
		Content: []llm.Content{{
			Type:      "tool_result",
			ToolUseID: "call-bad-utf8",
			Name:      "bash",
			Result:    badResult + "\nUPDATED_UTF8_TOKEN_99",
		}},
	}); err != nil {
		t.Fatalf("UpdateRecord 写入含非法 UTF-8 消息不应失败：%v", err)
	}

	hits, err := st.SearchSessionRecordsBefore(ctx, sess.ID, "UPDATED_UTF8_TOKEN_99", math.MaxInt, 5)
	if err != nil || len(hits) != 1 || hits[0].Seq != seq {
		t.Fatalf("FTS 索引应可检索清洗后的有效词元：hits=%+v err=%v", hits, err)
	}
	if _, err := st.SearchSessionRecordsBefore(ctx, sess.ID, "探针\xe7\xa6", math.MaxInt, 5); err != nil {
		t.Fatalf("含非法 UTF-8 的单会话检索词不应触发 SQLite 报错：%v", err)
	}
	if _, _, err := st.SearchAllSessions(ctx, "探针\xe7\xa6", 5, nil); err != nil {
		t.Fatalf("含非法 UTF-8 的跨会话检索词不应触发 SQLite 报错：%v", err)
	}

	if _, _, err := st.AppendTraceEvent(ctx, TraceEvent{
		SessionID: sess.ID,
		Source:    "tool-call",
		Status:    "done\xe7\xa6",
		EngineID:  "engine\xe7\xa6",
		CallID:    "call-\xe7\xa6",
		RequestID: "req-\xe7\xa6",
		Summary:   "摘要\xe7\xa6",
	}); err != nil {
		t.Fatalf("AppendTraceEvent 写入含非法 UTF-8 元数据不应失败：%v", err)
	}

	if err := st.UpsertMediaAsset(ctx, MediaAsset{
		ObjectID:  "obj_utf8_test_01",
		Scope:     MediaScopeImageGen,
		Kind:      "image",
		Source:    "gen",
		MIME:      "image/png",
		SessionID: sess.ID,
		Title:     "标题\xe7\xa6",
		Prompt:    "提示词\xe7\xa6",
	}, nil); err != nil {
		t.Fatalf("UpsertMediaAsset 写入含非法 UTF-8 自由文本不应失败：%v", err)
	}
}

func TestLiveRecallUnnamedToolResultExcludedFromFTS(t *testing.T) {
	ctx := context.Background()
	st, err := Open(ctx, filepath.Join(t.TempDir(), "live_recall.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	sess, err := st.CreateWithOptions(ctx, CreateOptions{Title: "实时 recall 过滤"})
	if err != nil {
		t.Fatal(err)
	}
	seqOrigin, err := st.AppendReturningSeq(ctx, sess.ID, llm.Message{
		Role:    llm.RoleUser,
		Content: []llm.Content{{Type: "text", Text: "真实历史 LIVE_RECALL_TOKEN_42"}},
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1. 批量写入（同批包含 recall tool_use 与空 Name tool_result）。
	if _, err := st.AppendRecords(ctx, sess.ID, []Record{
		{Message: llm.Message{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "tool_use", ID: "rc-batch", Name: "recall", Input: json.RawMessage(`{"query":"LIVE_RECALL_TOKEN_42"}`)}}}},
		{Message: llm.Message{Role: llm.RoleUser, Content: []llm.Content{{Type: "tool_result", ToolUseID: "rc-batch", Name: "", Result: "批量回声 LIVE_RECALL_TOKEN_42"}}}},
	}); err != nil {
		t.Fatal(err)
	}

	// 2. 分两次单条写入 + UpdateRecord 原位更新空 Name recall tool_result。
	if err := st.Append(ctx, sess.ID, llm.Message{
		Role:    llm.RoleAssistant,
		Content: []llm.Content{{Type: "tool_use", ID: "rc-single", Name: "recall", Input: json.RawMessage(`{"query":"LIVE_RECALL_TOKEN_42"}`)}},
	}); err != nil {
		t.Fatal(err)
	}
	seqRes, err := st.AppendReturningSeq(ctx, sess.ID, llm.Message{
		Role:    llm.RoleUser,
		Content: []llm.Content{{Type: "tool_result", ToolUseID: "rc-single", Name: "", Result: "单条回声 LIVE_RECALL_TOKEN_42"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.UpdateRecord(ctx, sess.ID, seqRes, llm.Message{
		Role:    llm.RoleUser,
		Content: []llm.Content{{Type: "tool_result", ToolUseID: "rc-single", Name: "", Result: "更新后回声 LIVE_RECALL_TOKEN_42"}},
	}); err != nil {
		t.Fatal(err)
	}

	// 普通非 recall 工具的无名 tool_result 仍正常写入索引。
	if err := st.Append(ctx, sess.ID, llm.Message{
		Role:    llm.RoleAssistant,
		Content: []llm.Content{{Type: "tool_use", ID: "bash-1", Name: "bash", Input: json.RawMessage(`{"cmd":"echo"}`)}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.Append(ctx, sess.ID, llm.Message{
		Role:    llm.RoleUser,
		Content: []llm.Content{{Type: "tool_result", ToolUseID: "bash-1", Name: "", Result: "NORMAL_TOOL_OUTPUT_99"}},
	}); err != nil {
		t.Fatal(err)
	}

	hits, err := st.SearchSessionRecordsBefore(ctx, sess.ID, "LIVE_RECALL_TOKEN_42", math.MaxInt, 10)
	if err != nil || len(hits) != 1 || hits[0].Seq != seqOrigin {
		t.Fatalf("实时写入与更新的空 Name recall tool_result 不得写入 FTS5，got=%+v err=%v", hits, err)
	}
	normHits, err := st.SearchSessionRecordsBefore(ctx, sess.ID, "NORMAL_TOOL_OUTPUT_99", math.MaxInt, 10)
	if err != nil || len(normHits) != 1 {
		t.Fatalf("普通工具结果应继续可检索，got=%+v err=%v", normHits, err)
	}

	// Fork 同样不得把空 Name recall tool_result 写入新会话 FTS5。
	forked, err := st.Fork(ctx, sess.ID, seqRes)
	if err != nil {
		t.Fatal(err)
	}
	forkHits, err := st.SearchSessionRecordsBefore(ctx, forked.ID, "LIVE_RECALL_TOKEN_42", math.MaxInt, 10)
	if err != nil || len(forkHits) != 1 || forkHits[0].Seq != seqOrigin {
		t.Fatalf("Fork 后不应将空 Name recall tool_result 写入 FTS5，got=%+v err=%v", forkHits, err)
	}
}

func TestSearchShortTermsScansRecentSessionsFirst(t *testing.T) {
	ctx := context.Background()
	st, err := Open(ctx, filepath.Join(t.TempDir(), "search_scan.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	seed := func(title string, count, matchSeq int) string {
		t.Helper()
		sess, err := st.CreateWithOptions(ctx, CreateOptions{Title: title})
		if err != nil {
			t.Fatal(err)
		}
		recs := make([]Record, count)
		for i := range recs {
			text := "普通内容"
			if i == matchSeq {
				text = "这里提到了甘特图"
			}
			recs[i] = Record{Message: llm.Message{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: text}}}}
		}
		if _, err := st.AppendRecords(ctx, sess.ID, recs); err != nil {
			t.Fatal(err)
		}
		return sess.ID
	}
	// 长会话要分几段扫，唯一一条命中在最早那段。
	oldest, long, newest := seed("最早", 3, 1), seed("长会话", searchScanBatch*2+10, 5), seed("最近", 3, 0)

	ids := func(hits []SessionMessageHit) []string {
		var out []string
		for _, h := range hits {
			out = append(out, h.SessionID)
		}
		return out
	}
	var progress [][]string
	hits, complete, err := st.SearchAllSessions(ctx, "甘特", 8, func(h []SessionMessageHit) { progress = append(progress, ids(h)) })
	if err != nil || !complete || !slices.Equal(ids(hits), []string{newest, long, oldest}) || hits[1].Seq != 5 {
		t.Fatalf("应按最近活跃返回三个会话，实际=%+v complete=%v err=%v", hits, complete, err)
	}
	if len(progress) != 3 || !slices.Equal(progress[0], []string{newest}) || !slices.Equal(progress[1], []string{newest, long}) {
		t.Fatalf("先搜到的应先交出来，实际=%v", progress)
	}

	// 搜到一半到时间：保留已经找到的，并说明没搜完。
	dctx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()
	hits, complete, err = st.SearchAllSessions(dctx, "甘特", 8, func([]SessionMessageHit) { <-dctx.Done() })
	if err != nil || complete || !slices.Equal(ids(hits), []string{newest}) {
		t.Fatalf("超时应返回已找到的部分，实际=%+v complete=%v err=%v", hits, complete, err)
	}

	canceled, stop := context.WithCancel(ctx)
	stop()
	if _, complete, err = st.SearchAllSessions(canceled, "甘特", 8, nil); err == nil || complete {
		t.Fatalf("主动取消不算搜完，complete=%v err=%v", complete, err)
	}
}
