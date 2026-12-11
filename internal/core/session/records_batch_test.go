// records_batch_test.go 验证 Store.AppendRecords 在单 SQLite 事务内的原子批量提交与中途失败整批回滚。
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
