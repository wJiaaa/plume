// trace_events_test.go 验证 sessions.db v9 旁路遥测表迁移、去重落盘、合并投影、截断、分叉与级联删除。
package session

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"plume/internal/core/llm"
	"plume/internal/infra/storage/sqlitedb"
)

func TestTraceEventsSchemaMigrationFromV8PreservesRecords(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "v8-to-v9.db")

	// 构造真实 v8 库（含 sessions/records 等前 24 条 DDL 与存量记录），验证升至 v9 无损保留且可写入 trace_events。
	stmts := make([]string, 0, 26)
	stmts = append(stmts, sessionBaselineDDL[:24]...)
	stmts = append(stmts, "PRAGMA user_version = 8")
	execSQLStatements(t, ctx, dbPath, stmts)

	seedMsg, err := marshalRecordBody(Record{
		Message: llm.Message{
			Role:      llm.RoleUser,
			Content:   []llm.Content{{Type: "text", Text: "legacy prompt"}},
			Timestamp: 1700000001000,
		},
	})
	if err != nil {
		t.Fatalf("marshalRecordBody: %v", err)
	}
	seedSum, err := json.Marshal(Summary{
		ID:           "s-legacy",
		Title:        "legacy",
		MessageCount: 1,
		CreatedAt:    1700000001000,
		UpdatedAt:    1700000001000,
	})
	if err != nil {
		t.Fatalf("marshal summary: %v", err)
	}
	execSQLStatements(t, ctx, dbPath, []string{
		`INSERT INTO sessions (id, updated_at, summary) VALUES ('s-legacy', 1700000001000, '` + string(seedSum) + `')`,
		`INSERT INTO records (session_id, seq, body) VALUES ('s-legacy', 0, '` + string(seedMsg) + `')`,
	})

	store, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("Open v8 db failed: %v", err)
	}
	defer func() { _ = store.Close() }()

	var ver int
	if err := store.eng.QueryRO(ctx, func(ro *sqlitedb.DB) error {
		rows, qErr := ro.Query(ctx, "PRAGMA user_version")
		if qErr != nil {
			return qErr
		}
		ver = sqlitedb.RowOf(rows.Values[0]).Int(0)
		return nil
	}); err != nil {
		t.Fatalf("read user_version: %v", err)
	}
	if ver != CurrentSchemaVersion {
		t.Fatalf("expected schema version %d, got %d", CurrentSchemaVersion, ver)
	}

	recs, err := store.Records(ctx, "s-legacy")
	if err != nil || len(recs) != 1 || recs[0].Message.Text() != "legacy prompt" {
		t.Fatalf("v8 records not preserved: len=%d err=%v", len(recs), err)
	}

	seq, stored, err := store.AppendTraceEvent(ctx, TraceEvent{
		SessionID: "s-legacy",
		EngineID:  "plume.default-harness",
		At:        1700000001500,
		Turn:      1,
		Source:    "lifecycle",
		Status:    "done",
		Summary:   "turn end: done",
	})
	if err != nil || !stored || seq != 1 {
		t.Fatalf("AppendTraceEvent after migration failed: seq=%d stored=%v err=%v", seq, stored, err)
	}

	entries, engineID, err := store.ProjectSessionTrace(ctx, "s-legacy")
	if err != nil {
		t.Fatalf("ProjectSessionTrace: %v", err)
	}
	if engineID != "plume.default-harness" || len(entries) != 2 {
		t.Fatalf("unexpected migrated projection: engine=%q entries=%+v", engineID, entries)
	}
	if entries[0].Source != "user" || entries[1].Source != "lifecycle" {
		t.Fatalf("unexpected migrated order: %+v", entries)
	}
}

func TestTraceEventsAppendDedupeAndProjectionOrdering(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()

	sess, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}

	// 1. records 已有正文来源绝不重复写入 trace_events。
	for _, skippedSrc := range []string{"user", "context", "thinking", "assistant", "tool-call", "tool-result"} {
		seq, stored, aErr := store.AppendTraceEvent(ctx, TraceEvent{
			SessionID: sess.ID,
			At:        1700000000100,
			Source:    skippedSrc,
			Summary:   "should skip",
		})
		if aErr != nil || stored || seq != 0 {
			t.Fatalf("source %q must not persist in trace_events: seq=%d stored=%v err=%v", skippedSrc, seq, stored, aErr)
		}
	}

	// 2. 构建多步回合（含工具调用、审批、钩子、插话与第 2 轮无 trace_events 的旧式回放合成）。
	u0Seq, err := store.AppendReturningSeq(ctx, sess.ID, llm.Message{
		Role:      llm.RoleUser,
		Content:   []llm.Content{{Type: "text", Text: "inspect repo"}},
		Timestamp: 1700000001000,
	})
	if err != nil || u0Seq != 0 {
		t.Fatalf("append u0: seq=%d err=%v", u0Seq, err)
	}
	if _, stored, err := store.AppendTraceEvent(ctx, TraceEvent{
		SessionID: sess.ID, EngineID: "plume.default-harness", At: 1700000001000,
		Turn: 1, RecordSeq: &u0Seq, Source: "lifecycle", Status: "running", Summary: "turn start",
	}); err != nil || !stored {
		t.Fatalf("append turn start: stored=%v err=%v", stored, err)
	}

	a1Seq, err := store.AppendReturningSeq(ctx, sess.ID, llm.Message{
		Role:       llm.RoleAssistant,
		Provider:   "anthropic",
		Model:      "claude-test",
		StartedAt:  1700000001100,
		FinishedAt: 1700000001500,
		Timestamp:  1700000001500,
		StopReason: llm.StopToolUse,
		Usage:      &llm.Usage{Input: 100, Output: 40},
		Content: []llm.Content{
			{Type: "thinking", Thinking: "need to read file"},
			{Type: "tool_use", ID: "call-1", Name: "read", Input: json.RawMessage(`{"path":"a.go"}`)},
		},
	})
	if err != nil || a1Seq != 1 {
		t.Fatalf("append a1: seq=%d err=%v", a1Seq, err)
	}
	if _, stored, err := store.AppendTraceEvent(ctx, TraceEvent{
		SessionID: sess.ID, EngineID: "plume.default-harness", At: 1700000001100,
		Turn: 1, RecordSeq: &a1Seq, Source: "system", Status: "done",
		Summary: "system prompt", Input: "SYS_PROMPT_V1", RequestID: "turn1-s1",
	}); err != nil || !stored {
		t.Fatalf("append system v1: stored=%v err=%v", stored, err)
	}
	// 相同 system prompt 连续写入必须自动去重。
	if _, stored, err := store.AppendTraceEvent(ctx, TraceEvent{
		SessionID: sess.ID, EngineID: "plume.default-harness", At: 1700000001105,
		Turn: 1, RecordSeq: &a1Seq, Source: "system", Status: "done",
		Summary: "system prompt", Input: "SYS_PROMPT_V1", RequestID: "turn1-s1",
	}); err != nil || stored {
		t.Fatalf("duplicate system prompt must be skipped: stored=%v err=%v", stored, err)
	}
	if _, stored, err := store.AppendTraceEvent(ctx, TraceEvent{
		SessionID: sess.ID, EngineID: "plume.default-harness", At: 1700000001500,
		Turn: 1, RecordSeq: &a1Seq, Source: "request", Status: "done",
		Summary: "request step 1 -> tool_use", RequestID: "turn1-s1",
		Provider: "anthropic", Model: "claude-test",
		StartedAt: 1700000001100, FinishedAt: 1700000001500, DurationMs: 400,
		Usage:   &TraceUsage{Input: 100, Output: 40, CostUSD: 0.012},
		Request: &TraceRequestMeta{MessageCount: 1, ToolCount: 2, ToolNames: []string{"read", "bash"}, StopReason: "tool_use"},
	}); err != nil || !stored {
		t.Fatalf("append request step 1: stored=%v err=%v", stored, err)
	}
	if _, stored, err := store.AppendTraceEvent(ctx, TraceEvent{
		SessionID: sess.ID, EngineID: "plume.default-harness", At: 1700000001550,
		Turn: 1, RecordSeq: &a1Seq, Source: "approval", Status: "done",
		Summary: "approval read: approved", ToolName: "read", CallID: "call-1",
	}); err != nil || !stored {
		t.Fatalf("append approval: stored=%v err=%v", stored, err)
	}

	if _, err := store.AppendReturningSeq(ctx, sess.ID, llm.Message{
		Role:      llm.RoleUser,
		Timestamp: 1700000001900,
		Content: []llm.Content{{
			Type: "tool_result", ToolUseID: "call-1", Name: "read", Result: "package main",
			Summary: "read ok", StartedAt: 1700000001600, DurationMs: 250,
		}},
	}); err != nil {
		t.Fatalf("append tool_result: %v", err)
	}

	// 同轮插话（Steered）绝不得把 Turn 拆成第 2 轮。
	if _, err := store.AppendReturningSeq(ctx, sess.ID, llm.Message{
		Role:      llm.RoleUser,
		Steered:   true,
		Timestamp: 1700000002000,
		Content:   []llm.Content{{Type: "text", Text: "also check tests"}},
	}); err != nil {
		t.Fatalf("append steered: %v", err)
	}

	a2Seq, err := store.AppendReturningSeq(ctx, sess.ID, llm.Message{
		Role:       llm.RoleAssistant,
		Provider:   "anthropic",
		Model:      "claude-test",
		StartedAt:  1700000002100,
		FinishedAt: 1700000002600,
		Timestamp:  1700000002600,
		StopReason: llm.StopDone,
		Usage:      &llm.Usage{Input: 220, Output: 55},
		Content:    []llm.Content{{Type: "text", Text: "all checked"}},
	})
	if err != nil {
		t.Fatalf("append a2: %v", err)
	}
	if _, stored, err := store.AppendTraceEvent(ctx, TraceEvent{
		SessionID: sess.ID, EngineID: "plume.default-harness", At: 1700000002600,
		Turn: 1, RecordSeq: &a2Seq, Source: "request", Status: "done",
		Summary: "request step 2 -> end_turn", RequestID: "turn1-s2",
		Usage: &TraceUsage{Input: 220, Output: 55, CostUSD: 0.02},
	}); err != nil || !stored {
		t.Fatalf("append request step 2: stored=%v err=%v", stored, err)
	}
	if _, stored, err := store.AppendTraceEvent(ctx, TraceEvent{
		SessionID: sess.ID, EngineID: "plume.default-harness", At: 1700000002650,
		Turn: 1, Source: "lifecycle", Status: "done", Summary: "turn end: done",
	}); err != nil || !stored {
		t.Fatalf("append turn end: stored=%v err=%v", stored, err)
	}

	entries, engineID, err := store.ProjectSessionTrace(ctx, sess.ID)
	if err != nil {
		t.Fatalf("ProjectSessionTrace: %v", err)
	}
	if engineID != "plume.default-harness" {
		t.Fatalf("unexpected engineID=%q", engineID)
	}

	wantSources := []string{
		"lifecycle", "user",
		"system", "request", "thinking", "tool-call", "approval",
		"tool-result", "user",
		"request", "assistant", "lifecycle",
	}
	if len(entries) != len(wantSources) {
		t.Fatalf("projected entry count mismatch: got=%d want=%d entries=%+v", len(entries), len(wantSources), entries)
	}
	for i, want := range wantSources {
		if entries[i].Source != want {
			t.Fatalf("entry[%d].Source = %q, want %q", i, entries[i].Source, want)
		}
		if entries[i].Seq != int64(i+1) {
			t.Fatalf("entry[%d].Seq = %d, want %d", i, entries[i].Seq, i+1)
		}
		if entries[i].Turn != 1 {
			t.Fatalf("entry[%d] (%s) must stay in Turn 1 despite Steered, got Turn=%d", i, entries[i].Source, entries[i].Turn)
		}
	}

	// 验证 thinking/tool-call 继承 step 1 RequestID、tool-call 应用精确 StartedAt/DurationMs、assistant 不重复挂载 Usage。
	if entries[4].RequestID != "turn1-s1" {
		t.Fatalf("thinking must inherit RequestID=turn1-s1, got %q", entries[4].RequestID)
	}
	toolCall := entries[5]
	if toolCall.RequestID != "turn1-s1" || toolCall.StartedAt != 1700000001600 || toolCall.DurationMs != 250 || toolCall.Status != "done" {
		t.Fatalf("tool-call timing/link mismatch: %+v", toolCall)
	}
	if entries[10].Usage != nil {
		t.Fatalf("assistant entry must not duplicate request Usage: %+v", entries[10].Usage)
	}
}

func TestTraceEventsTruncateForkAndCascadeDelete(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()

	sess, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	neg := -1
	if _, _, err := store.AppendTraceEvent(ctx, TraceEvent{
		SessionID: sess.ID, At: 1700000000900, Turn: 1, RecordSeq: &neg, Source: "hook", Summary: "prompt.submit",
	}); err != nil {
		t.Fatal(err)
	}
	// Turn 1: seq 0 (user), seq 1 (assistant)
	s0, _ := store.AppendReturningSeq(ctx, sess.ID, llm.Message{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "t1"}}, Timestamp: 1700000001000})
	s1, _ := store.AppendReturningSeq(ctx, sess.ID, llm.Message{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "r1"}}, Timestamp: 1700000001200})
	_, _, _ = store.AppendTraceEvent(ctx, TraceEvent{SessionID: sess.ID, At: 1700000001200, Turn: 1, RecordSeq: &s1, Source: "request", Summary: "t1 req"})
	// Turn 2: seq 2 (user), seq 3 (assistant)
	s2, _ := store.AppendReturningSeq(ctx, sess.ID, llm.Message{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "t2"}}, Timestamp: 1700000002000})
	s3, _ := store.AppendReturningSeq(ctx, sess.ID, llm.Message{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "r2"}}, Timestamp: 1700000002200})
	_, _, _ = store.AppendTraceEvent(ctx, TraceEvent{SessionID: sess.ID, At: 1700000002200, Turn: 2, RecordSeq: &s3, Source: "request", Summary: "t2 req"})
	_ = s0
	_ = s2

	// 1. Fork 截至 seq=1 仅复制第 1 轮旁路事件（含 pre-record=-1 与 record_seq=1）。
	forked, err := store.Fork(ctx, sess.ID, 1)
	if err != nil {
		t.Fatalf("Fork: %v", err)
	}
	forkRaw, err := store.ListRawTraceEvents(ctx, forked.ID)
	if err != nil || len(forkRaw) != 2 || forkRaw[1].Summary != "t1 req" {
		t.Fatalf("Fork trace_events mismatch: got=%+v err=%v", forkRaw, err)
	}

	// 2. TruncateFrom(2) 原子删除第 2 轮 records 与 trace_events，同时完整保留第 1 轮。
	if _, err := store.TruncateFrom(ctx, sess.ID, 2); err != nil {
		t.Fatalf("TruncateFrom(2): %v", err)
	}
	afterTrunc, err := store.ListRawTraceEvents(ctx, sess.ID)
	if err != nil || len(afterTrunc) != 2 || afterTrunc[1].Summary != "t1 req" {
		t.Fatalf("TruncateFrom(2) trace_events mismatch: got=%+v err=%v", afterTrunc, err)
	}

	// 3. TruncateFrom(0) 清空整会话全部旁路事件（含 record_seq=-1）。
	if _, err := store.TruncateFrom(ctx, sess.ID, 0); err != nil {
		t.Fatalf("TruncateFrom(0): %v", err)
	}
	afterZero, err := store.ListRawTraceEvents(ctx, sess.ID)
	if err != nil || len(afterZero) != 0 {
		t.Fatalf("TruncateFrom(0) must clear all trace_events, got=%+v err=%v", afterZero, err)
	}

	// 4. Delete 会话经 ON DELETE CASCADE 彻底清理 forked 会话的 trace_events。
	if err := store.Delete(ctx, forked.ID); err != nil {
		t.Fatalf("Delete forked: %v", err)
	}
	var remain int
	if err := store.eng.QueryRO(ctx, func(ro *sqlitedb.DB) error {
		rows, qErr := ro.Query(ctx, "SELECT COUNT(*) FROM trace_events WHERE session_id = ?", forked.ID)
		if qErr != nil {
			return qErr
		}
		remain = sqlitedb.RowOf(rows.Values[0]).Int(0)
		return nil
	}); err != nil {
		t.Fatalf("count trace_events: %v", err)
	}
	if remain != 0 {
		t.Fatalf("session Delete must cascade trace_events, remain=%d", remain)
	}
}

func TestTraceProjectPreservesSyntheticContextAtBoundaries(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()

	sess, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	msgs := []llm.Message{
		{Role: llm.RoleUser, Synthetic: true, Content: []llm.Content{{Type: "text", Text: "first synthetic context"}}, Timestamp: 1700001000100},
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "real user"}}, Timestamp: 1700001000200},
		{Role: llm.RoleUser, Synthetic: true, Content: []llm.Content{{Type: "text", Text: "mid synthetic 1"}}, Timestamp: 1700001000300},
		{Role: llm.RoleUser, Synthetic: true, Content: []llm.Content{{Type: "text", Text: "mid synthetic 2"}}, Timestamp: 1700001000400},
		{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "reply"}}, Timestamp: 1700001000500},
		{Role: llm.RoleUser, Synthetic: true, Content: []llm.Content{{Type: "text", Text: "trailing synthetic context"}}, Timestamp: 1700001000600},
	}
	for _, m := range msgs {
		if _, err := store.AppendReturningSeq(ctx, sess.ID, m); err != nil {
			t.Fatalf("append msg: %v", err)
		}
	}

	entries, _, err := store.ProjectSessionTrace(ctx, sess.ID)
	if err != nil {
		t.Fatalf("ProjectSessionTrace: %v", err)
	}
	type wantEntry struct {
		source    string
		recordSeq int
		summary   string
	}
	wantEntries := []wantEntry{
		{source: "context", recordSeq: 0, summary: "first synthetic context"},
		{source: "user", recordSeq: 1, summary: "real user"},
		{source: "context", recordSeq: 2, summary: "mid synthetic 1"},
		{source: "context", recordSeq: 3, summary: "mid synthetic 2"},
		{source: "request", recordSeq: 4},
		{source: "assistant", recordSeq: 4},
		{source: "context", recordSeq: 5, summary: "trailing synthetic context"},
	}
	if len(entries) != len(wantEntries) {
		t.Fatalf("projected count mismatch: got=%d want=%d entries=%+v", len(entries), len(wantEntries), entries)
	}
	for i, want := range wantEntries {
		if entries[i].Source != want.source {
			t.Fatalf("entry[%d].Source = %q, want %q", i, entries[i].Source, want.source)
		}
		if entries[i].RecordSeq == nil || *entries[i].RecordSeq != want.recordSeq {
			t.Fatalf("entry[%d].RecordSeq = %v, want %d", i, entries[i].RecordSeq, want.recordSeq)
		}
		if want.summary != "" && entries[i].Summary != want.summary {
			t.Fatalf("entry[%d].Summary = %q, want %q", i, entries[i].Summary, want.summary)
		}
	}
}

func TestTraceEventsCacheAttributionHydrationDedupeAndPrivacyGuard(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()

	sess, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	uSeq, err := store.AppendReturningSeq(ctx, sess.ID, llm.Message{
		Role:      llm.RoleUser,
		Content:   []llm.Content{{Type: "text", Text: "check cache"}},
		Timestamp: 1700002000100,
	})
	if err != nil {
		t.Fatal(err)
	}
	aSeq, err := store.AppendReturningSeq(ctx, sess.ID, llm.Message{
		Role:      llm.RoleAssistant,
		Content:   []llm.Content{{Type: "text", Text: "checked"}},
		Timestamp: 1700002000500,
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = uSeq

	// 1. 通过遥测信封写入 system 归因事件：自动水合为结构化 Attribution、清空 Input 且同指纹去重。
	sysAttr1 := TraceCacheAttribution{
		CacheMetricsAvailable: true,
		SystemHash:            "sys-hash-001",
		ToolsHash:             "tools-hash-001",
		Segments: []SegmentFingerprint{
			{ID: "identity", Layer: SegmentLayerPersona, Category: SegmentCategoryPersona, ContentHash: "id-hash-1", Runes: 42},
			{ID: "memory", Layer: SegmentLayerKnowledge, Category: SegmentCategoryMemory, ContentHash: "mem-hash-1", Runes: 64},
		},
	}
	env1 := MarshalTraceCacheAttribution(sysAttr1)
	if _, stored, err := store.AppendTraceEvent(ctx, TraceEvent{
		SessionID: sess.ID, At: 1700002000200, Turn: 1, RecordSeq: &aSeq,
		Source: "system", Status: "done", Summary: "system prompt (2 segments)", Input: env1, RequestID: "r1",
	}); err != nil || !stored {
		t.Fatalf("first system attribution event failed: stored=%v err=%v", stored, err)
	}
	if _, stored, err := store.AppendTraceEvent(ctx, TraceEvent{
		SessionID: sess.ID, At: 1700002000250, Turn: 1, RecordSeq: &aSeq,
		Source: "system", Status: "done", Summary: "system prompt (2 segments)", Input: env1, RequestID: "r1",
	}); err != nil || stored {
		t.Fatalf("identical system attribution must deduplicate: stored=%v err=%v", stored, err)
	}

	// 2. 隐私撤销导致 SystemHash 与 Segments 变化时必须落盘新事件，且同时传入原始 Input 亦不得落盘明文。
	sysAttr2 := TraceCacheAttribution{
		Cause:                 AttrCausePrivacyRevoked,
		CacheMetricsAvailable: true,
		SystemHash:            "sys-hash-002",
		ToolsHash:             "tools-hash-001",
		FirstDivergedID:       "memory",
		FirstDivergedLayer:    SegmentLayerKnowledge,
		FirstDivergedCategory: SegmentCategoryMemory,
		Segments: []SegmentFingerprint{
			{ID: "identity", Layer: SegmentLayerPersona, Category: SegmentCategoryPersona, ContentHash: "id-hash-1", Runes: 42},
		},
	}
	if _, stored, err := store.AppendTraceEvent(ctx, TraceEvent{
		SessionID: sess.ID, At: 1700002000300, Turn: 1, RecordSeq: &aSeq,
		Source: "system", Status: "done", Summary: "system prompt changed",
		Input:       "RAW_PROMPT_MUST_BE_DROPPED_SECRET_991",
		Attribution: &sysAttr2,
		RequestID:   "r2",
	}); err != nil || !stored {
		t.Fatalf("changed system attribution failed: stored=%v err=%v", stored, err)
	}

	// 3. request 事件经信封透传细粒度归因元数据，并在 ProjectSessionTrace 与 Fork 后完整保留。
	reqAttr := TraceCacheAttribution{
		Cause:                 AttrCausePrivacyRevoked,
		CacheMetricsAvailable: true,
		MissTokens:            2400,
		SystemHash:            "sys-hash-002",
		ToolsHash:             "tools-hash-001",
		FirstDivergedID:       "memory",
		FirstDivergedLayer:    SegmentLayerKnowledge,
		FirstDivergedCategory: SegmentCategoryMemory,
		Segments:              sysAttr2.Segments,
	}
	if _, stored, err := store.AppendTraceEvent(ctx, TraceEvent{
		SessionID: sess.ID, At: 1700002000500, Turn: 1, RecordSeq: &aSeq,
		Source: "request", Status: "done", Summary: "request step 2 [cache:privacy_revoked:memory]",
		Input: MarshalTraceCacheAttribution(reqAttr), RequestID: "r2",
	}); err != nil || !stored {
		t.Fatalf("append request attribution failed: stored=%v err=%v", stored, err)
	}

	// 4. 纵深防御：任何未传结构化 Attribution 的 system 写入一律清空明文 Input，仅记录短哈希指纹防泄露。
	if _, stored, err := store.AppendTraceEvent(ctx, TraceEvent{
		SessionID: sess.ID, At: 1700002000600, Turn: 1, RecordSeq: &aSeq,
		Source: "system", Status: "done", Summary: "unstructured system",
		Input: "header\n<memory>TOP_SECRET_MEMORY_LINE</memory>\n<plume:user-instructions>TOP_SECRET_USER_RULE</plume:user-instructions>\nfooter",
	}); err != nil || !stored {
		t.Fatalf("append unstructured system event failed: stored=%v err=%v", stored, err)
	}

	raw, err := store.ListRawTraceEvents(ctx, sess.ID)
	if err != nil || len(raw) != 4 {
		t.Fatalf("expected 4 trace_events rows (2 system attr + 1 request attr + 1 hash-only system), got=%d err=%v", len(raw), err)
	}
	if raw[0].Input != "" || raw[0].Attribution == nil || raw[0].Attribution.SystemHash != "sys-hash-001" || len(raw[0].Attribution.Segments) != 2 {
		t.Fatalf("system #1 hydration mismatch: %+v", raw[0])
	}
	if raw[1].Input != "" || raw[1].Attribution == nil || raw[1].Attribution.Cause != AttrCausePrivacyRevoked || raw[1].Attribution.FirstDivergedID != "memory" {
		t.Fatalf("system #2 must clear raw Input and preserve privacy_revoked attribution: %+v", raw[1])
	}
	if raw[2].Input != "" || raw[2].Attribution == nil || raw[2].Attribution.MissTokens != 2400 || raw[2].Attribution.ToolsHash != "tools-hash-001" {
		t.Fatalf("request attribution hydration mismatch: %+v", raw[2])
	}
	for _, ev := range raw {
		joined := ev.Summary + "\n" + ev.Detail + "\n" + ev.Input + "\n" + ev.Output
		for _, leak := range []string{"RAW_PROMPT_MUST_BE_DROPPED_SECRET_991", "TOP_SECRET_MEMORY_LINE", "TOP_SECRET_USER_RULE", "header"} {
			if strings.Contains(joined, leak) {
				t.Fatalf("trace_events leaked plaintext %q in %+v", leak, ev)
			}
		}
	}
	if raw[3].Input != "" || raw[3].Attribution == nil || raw[3].Attribution.SystemHash == "" {
		t.Fatalf("system event without structured attribution must drop raw Input and keep hash-only fingerprint: %+v", raw[3])
	}

	projected, _, err := store.ProjectSessionTrace(ctx, sess.ID)
	if err != nil {
		t.Fatalf("ProjectSessionTrace: %v", err)
	}
	foundReqAttr := false
	for _, ev := range projected {
		if ev.Source == "request" && ev.Attribution != nil && ev.Attribution.Cause == AttrCausePrivacyRevoked && ev.Attribution.FirstDivergedID == "memory" {
			foundReqAttr = true
			break
		}
	}
	if !foundReqAttr {
		t.Fatalf("ProjectSessionTrace lost request attribution: %+v", projected)
	}

	forked, err := store.Fork(ctx, sess.ID, aSeq)
	if err != nil {
		t.Fatalf("Fork: %v", err)
	}
	forkRaw, err := store.ListRawTraceEvents(ctx, forked.ID)
	if err != nil || len(forkRaw) != 4 || forkRaw[2].Attribution == nil || forkRaw[2].Attribution.Cause != AttrCausePrivacyRevoked {
		t.Fatalf("Fork did not preserve structured trace attribution: len=%d err=%v", len(forkRaw), err)
	}

	// 5. 含非 ASCII 字符的重复明文 system 写入同样绝不落盘明文且按指纹哈希去重。
	unicodeInput := "İstanbul İİİ prefix <MEMORY>SECRET_TURKISH_MEM</MEMORY> tail"
	if _, stored, err := store.AppendTraceEvent(ctx, TraceEvent{
		SessionID: sess.ID, At: 1700002000700, Turn: 1, RecordSeq: &aSeq,
		Source: "system", Status: "done", Summary: "unicode system",
		Input: unicodeInput,
	}); err != nil || !stored {
		t.Fatalf("append unicode system event failed: stored=%v err=%v", stored, err)
	}
	if _, stored, err := store.AppendTraceEvent(ctx, TraceEvent{
		SessionID: sess.ID, At: 1700002000705, Turn: 1, RecordSeq: &aSeq,
		Source: "system", Status: "done", Summary: "unicode system dup",
		Input: unicodeInput,
	}); err != nil || stored {
		t.Fatalf("duplicate hash-only system event must be deduplicated: stored=%v err=%v", stored, err)
	}
	afterUnicode, err := store.ListRawTraceEvents(ctx, sess.ID)
	if err != nil || len(afterUnicode) != 5 {
		t.Fatalf("expected 5 trace_events rows after unicode dedup test, got=%d err=%v", len(afterUnicode), err)
	}
	if afterUnicode[4].Input != "" || afterUnicode[4].Attribution == nil || afterUnicode[4].Attribution.SystemHash == "" {
		t.Fatalf("unicode system event must persist empty Input and non-empty SystemHash, got=%+v", afterUnicode[4])
	}
}
