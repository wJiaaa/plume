// records_batch_test.go 验证会话追加与截断在单 SQLite 事务中的提交、失败回滚与重试。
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

func TestStoreAppendRecordsAtomicCommitAndMetadata(t *testing.T) {
	ctx := context.Background()
	st, err := Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	sum, err := st.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}

	// 空切片无副作用且返回 (-1, nil)。
	if seq, err := st.AppendRecords(ctx, sum.ID, nil); err != nil || seq != -1 {
		t.Fatalf("empty AppendRecords expected (-1, nil), got (%d, %v)", seq, err)
	}

	// 先落一条用户消息（seq=0），再批量原子写入中断的 Assistant(tool_use) + 合成 interrupted User(tool_result)。
	userSeq, err := st.AppendRecord(ctx, sum.ID, Record{
		Message: llm.Message{
			Role:    llm.RoleUser,
			Content: []llm.Content{{Type: "text", Text: "run build"}},
		},
	})
	if err != nil || userSeq != 0 {
		t.Fatalf("AppendRecord user failed: seq=%d err=%v", userSeq, err)
	}

	assistantRec := Record{
		FromPlugin: "eng-alpha",
		Message: llm.Message{
			Role:     llm.RoleAssistant,
			Provider: "eng-alpha",
			Content: []llm.Content{
				{Type: "text", Text: "running"},
				{Type: "tool_use", ID: "call-1", Name: "bash", Input: json.RawMessage(`{"command":"sleep 10"}`)},
			},
			StopReason: llm.StopAborted,
		},
	}
	toolRec := Record{
		FromPlugin: "eng-alpha",
		Message: llm.Message{
			Role: llm.RoleUser,
			Content: []llm.Content{{
				Type:      "tool_result",
				ToolUseID: "call-1",
				Name:      "bash",
				Result:    "Tool execution was interrupted.",
				IsError:   true,
				Status:    "stopped",
				Summary:   "interrupted",
			}},
		},
	}

	firstSeq, err := st.AppendRecords(ctx, sum.ID, []Record{assistantRec, toolRec})
	if err != nil {
		t.Fatalf("AppendRecords failed: %v", err)
	}
	if firstSeq != 1 {
		t.Fatalf("expected firstSeq=1, got %d", firstSeq)
	}

	recs, err := st.Records(ctx, sum.ID)
	if err != nil || len(recs) != 3 {
		t.Fatalf("expected 3 records, got len=%d err=%v", len(recs), err)
	}
	if recs[1].Seq != 1 || recs[1].FromPlugin != "eng-alpha" || recs[1].Message.Role != llm.RoleAssistant {
		t.Fatalf("unexpected assistant record: %+v", recs[1])
	}
	if recs[2].Seq != 2 || recs[2].FromPlugin != "eng-alpha" || recs[2].Message.Role != llm.RoleUser {
		t.Fatalf("unexpected tool_result record: %+v", recs[2])
	}
	gotSum, err := st.Get(ctx, sum.ID)
	if err != nil {
		t.Fatal(err)
	}
	if gotSum.MessageCount != 3 || gotSum.Title != "run build" || gotSum.UpdatedAt < sum.UpdatedAt {
		t.Fatalf("unexpected summary after AppendRecords: %+v", gotSum)
	}
}

func TestStoreAppendRecordsRollsBackEntireBatchOnMidTxFailure(t *testing.T) {
	ctx := context.Background()
	st, err := Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	sum, err := st.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AppendRecord(ctx, sum.ID, Record{
		Message: llm.Message{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "baseline"}}},
	}); err != nil {
		t.Fatal(err)
	}
	beforeSum, err := st.Get(ctx, sum.ID)
	if err != nil {
		t.Fatal(err)
	}

	// 注入 SQLite 触发器：令批量插入的第二条记录（seq=2）必然失败，验证第一条（seq=1）与会话摘要整批回滚。
	if err := st.eng.ExecWrite(ctx, func(rw *sqlitedb.DB) error {
		_, err := rw.Execute(ctx, `
		CREATE TRIGGER fail_second_record
		BEFORE INSERT ON records
		WHEN NEW.seq = 2
		BEGIN
			SELECT RAISE(ABORT, 'injected mid-batch failure');
		END;
	`)
		return err
	}); err != nil {
		t.Fatalf("create trigger failed: %v", err)
	}

	_, err = st.AppendRecords(ctx, sum.ID, []Record{
		{
			FromPlugin: "eng-alpha",
			Message: llm.Message{
				Role:    llm.RoleAssistant,
				Content: []llm.Content{{Type: "tool_use", ID: "call-abort", Name: "bash"}},
			},
		},
		{
			FromPlugin: "eng-alpha",
			Message: llm.Message{
				Role:    llm.RoleUser,
				Content: []llm.Content{{Type: "tool_result", ToolUseID: "call-abort", Name: "bash", IsError: true, Status: "stopped", Summary: "interrupted"}},
			},
		},
	})
	if err == nil || !strings.Contains(err.Error(), "injected mid-batch failure") {
		t.Fatalf("expected injected mid-batch failure error, got %v", err)
	}

	recs, err := st.Records(ctx, sum.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 1 || recs[0].Seq != 0 {
		t.Fatalf("mid-batch failure must roll back first record without leaving orphan tool_use, got %+v", recs)
	}
	afterSum, err := st.Get(ctx, sum.ID)
	if err != nil {
		t.Fatal(err)
	}
	if afterSum.MessageCount != beforeSum.MessageCount || afterSum.UpdatedAt != beforeSum.UpdatedAt {
		t.Fatalf("mid-batch failure must not mutate session summary: before=%+v after=%+v", beforeSum, afterSum)
	}
}

func TestTruncateRollsBackOnMediaFailureAndCanRetry(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	created, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	id := created.ID
	for _, name := range []string{"keep.png", "remove.png"} {
		msg := llm.Message{Role: llm.RoleUser, Content: []llm.Content{{Type: "image", Path: name}}}
		if err := store.Append(ctx, id, msg); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.UpdateContext(ctx, id, func(record *ContextRecord) {
		record.Estimate = &ContextEstimate{Messages: 234}
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateDraft(ctx, id, DraftHead{}, []llm.Content{{Type: "text", Text: "未完成"}}); err != nil {
		t.Fatal(err)
	}
	notifications := 0
	store.OnTruncated(func(string, []string) { notifications++ })
	execute := func(query string) {
		t.Helper()
		if err := store.eng.ExecWrite(ctx, func(database *sqlitedb.DB) error {
			_, err := database.Execute(ctx, query)
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	execute(`CREATE TRIGGER reject_media BEFORE INSERT ON media_refs
		BEGIN SELECT RAISE(ABORT, 'injected media failure'); END`)
	if _, err := store.TruncateFrom(ctx, id, 1); err == nil || !strings.Contains(err.Error(), "injected media failure") {
		t.Fatalf("应命中重建媒体引用的故障：%v", err)
	}
	check := func(count int, expectDraft bool) {
		t.Helper()
		records, err := store.Records(ctx, id)
		if err != nil || len(records) != count {
			t.Errorf("记录数应为 %d，实际 %d，错误 %v", count, len(records), err)
		}
		summary, err := store.Get(ctx, id)
		if err != nil || summary.MessageCount != count {
			t.Errorf("摘要数量应为 %d，实际 %d，错误 %v", count, summary.MessageCount, err)
		}
		paths, err := store.ReferencedMediaPaths(ctx)
		if err != nil || !paths["keep.png"] || paths["remove.png"] != (count == 2) {
			t.Errorf("媒体引用与记录不一致：%v，错误 %v", paths, err)
		}
		rows, err := store.eng.QueryRowsRO(ctx, "SELECT session_id FROM drafts WHERE session_id = ?", id)
		if err != nil || (len(rows.Values) > 0) != expectDraft {
			t.Errorf("草稿应存在=%t，实际行数 %d，错误 %v", expectDraft, len(rows.Values), err)
		}
	}
	check(2, true)
	record, err := store.Context(ctx, id)
	if err != nil || record.Estimate == nil || record.Estimate.Messages != 234 || notifications != 0 {
		t.Errorf("失败时应保留上下文且不发送通知：%+v，次数 %d，错误 %v", record, notifications, err)
	}
	execute("DROP TRIGGER reject_media")
	if _, err := store.TruncateFrom(ctx, id, 1); err != nil {
		t.Fatal(err)
	}
	check(1, false)
	if notifications != 1 {
		t.Fatalf("重试成功应只通知一次，实际 %d", notifications)
	}
}
