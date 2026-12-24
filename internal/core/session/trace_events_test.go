// trace_events_test.go 验证 sessions.db v9 旁路遥测表迁移、去重落盘、合并投影、截断、分叉与级联删除。
package session

import (
	"context"
	"encoding/json"
	"path/filepath"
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
