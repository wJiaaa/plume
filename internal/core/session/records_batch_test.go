// records_batch_test.go 验证会话追加与截断在单 SQLite 事务中的提交、失败回滚与重试。
package session

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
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

func TestRecordsTailAndSetPeerInbound(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, filepath.Join(t.TempDir(), "tail.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()

	sum, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for i := range 6 {
		if _, err := store.AppendRecord(ctx, sum.ID, Record{
			Message: llm.Message{
				Role:    llm.RoleUser,
				Content: []llm.Content{{Type: "text", Text: fmt.Sprintf("msg-%d", i)}},
			},
		}); err != nil {
			t.Fatal(err)
		}
	}

	tail, err := store.RecordsTail(ctx, sum.ID, 3)
	if err != nil {
		t.Fatalf("RecordsTail failed: %v", err)
	}
	if len(tail) != 3 || tail[0].Seq != 3 || tail[1].Seq != 4 || tail[2].Seq != 5 {
		t.Fatalf("RecordsTail(3) 应按 seq 升序返回最后 3 条：%+v", tail)
	}
	if empty, err := store.RecordsTail(ctx, sum.ID, 0); err != nil || len(empty) != 0 {
		t.Fatalf("RecordsTail(0) 应返回空切片：len=%d err=%v", len(empty), err)
	}

	updated, err := store.SetPeerInbound(ctx, sum.ID, "hold")
	if err != nil || updated.PeerInbound != "hold" {
		t.Fatalf("SetPeerInbound failed: sum=%+v err=%v", updated, err)
	}
	got, err := store.Get(ctx, sum.ID)
	if err != nil || got.PeerInbound != "hold" {
		t.Fatalf("SetPeerInbound 未持久化：got=%+v err=%v", got, err)
	}
}

func TestPeerGrantsDedupCapAndClearSpawnedFromPreservesForkedFrom(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, filepath.Join(t.TempDir(), "grants.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()

	// 1. 纯函数 AppendPeerGrants：跳过空串、去重保最新顺序、FIFO 32 上限、不篡改输入切片。
	orig := []string{"s-1", "s-2", "s-3"}
	got := AppendPeerGrants(orig, " ", "s-2", "s-4")
	if !slices.Equal(orig, []string{"s-1", "s-2", "s-3"}) {
		t.Fatalf("AppendPeerGrants 不得修改原始切片：%v", orig)
	}
	if !slices.Equal(got, []string{"s-1", "s-3", "s-2", "s-4"}) {
		t.Fatalf("AppendPeerGrants 去重与保鲜顺序异常：%v", got)
	}
	many := make([]string, 0, MaxSessionPeerGrants+5)
	for i := range MaxSessionPeerGrants + 5 {
		many = append(many, fmt.Sprintf("peer-%02d", i))
	}
	capped := AppendPeerGrants(nil, many...)
	if len(capped) != MaxSessionPeerGrants || capped[0] != "peer-05" || capped[MaxSessionPeerGrants-1] != fmt.Sprintf("peer-%02d", MaxSessionPeerGrants+4) {
		t.Fatalf("AppendPeerGrants FIFO 上限异常：len=%d first=%q last=%q", len(capped), capped[0], capped[len(capped)-1])
	}

	// 2. Store.AddPeerGrants：过滤自身与空白、持久化并在无变化时保持 UpdatedAt 不变。
	origin, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	forkBase, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	updated, err := store.AddPeerGrants(ctx, origin.ID, []string{"", origin.ID, "p-a", "p-b", "p-a"})
	if err != nil {
		t.Fatalf("AddPeerGrants failed: %v", err)
	}
	if !slices.Equal(updated.PeerGrants, []string{"p-b", "p-a"}) || updated.UpdatedAt != origin.UpdatedAt {
		t.Fatalf("AddPeerGrants 结果异常：got=%+v wantUpdatedAt=%d", updated, origin.UpdatedAt)
	}
	reloaded, err := store.Get(ctx, origin.ID)
	if err != nil || !slices.Equal(reloaded.PeerGrants, []string{"p-b", "p-a"}) {
		t.Fatalf("AddPeerGrants 未正确持久化：got=%+v err=%v", reloaded, err)
	}

	// 3. Store.ClearSpawnedFrom：清除 SpawnedFromMeta 与旧 JSON spawnedFrom，严格保留 ForkedFrom。
	spawned, err := store.CreateWithOptions(ctx, CreateOptions{
		ForkedFrom: forkBase.ID,
		SpawnedFrom: &SpawnedFromInfo{
			SessionID:  origin.ID,
			ToolCallID: "call-1",
			Name:       "worker-a",
			ReportBack: true,
		},
	})
	if err != nil {
		t.Fatalf("CreateWithOptions failed: %v", err)
	}
	detached, err := store.ClearSpawnedFrom(ctx, spawned.ID)
	if err != nil {
		t.Fatalf("ClearSpawnedFrom failed: %v", err)
	}
	if detached.SpawnedFromMeta != nil || detached.SpawnOriginID() != "" {
		t.Fatalf("ClearSpawnedFrom 未清除 SpawnedFromMeta：%+v", detached)
	}
	if detached.ForkedFrom != forkBase.ID || detached.ParentID() != forkBase.ID {
		t.Fatalf("ClearSpawnedFrom 必须保留 ForkedFrom：got=%+v want=%q", detached, forkBase.ID)
	}
	afterDetach, err := store.Get(ctx, spawned.ID)
	if err != nil || afterDetach.SpawnedFromMeta != nil || afterDetach.ForkedFrom != forkBase.ID {
		t.Fatalf("ClearSpawnedFrom 重读校验失败：got=%+v err=%v", afterDetach, err)
	}
	// 幂等二次调用不得报错。
	if again, err := store.ClearSpawnedFrom(ctx, spawned.ID); err != nil || again.ForkedFrom != forkBase.ID {
		t.Fatalf("ClearSpawnedFrom 幂等调用异常：got=%+v err=%v", again, err)
	}
}

func TestUpdateRecordPreservesAllMetadataAndRejectsCorruptBody(t *testing.T) {
	ctx := context.Background()
	st, err := Open(ctx, filepath.Join(t.TempDir(), "update-meta.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	sum, err := st.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	orig := Record{
		ClientID:   "cid-1",
		Origin:     "child",
		FromPlugin: "plume.side-chat",
		AnsweredBy: "agent-a",
		Delivery:   &RecordDeliveryMeta{Kind: "report", Summary: "ok"},
		Peer:       &RecordPeerMeta{Letters: []RecordPeerLetter{{LetterID: "l-1", FromSessionID: "peer-1"}}},
		TurnContext: &RecordTurnContext{
			PanelContext: "panel-ctx",
		},
		InteractionCard: &RecordInteractionCard{
			CardID:   "choice:s:0",
			Question: "Pick one",
			Options:  []RecordChoiceOption{{OptionID: "opt-0", Label: "A", Send: "choose A"}},
		},
		OutcomeReply: &RecordOutcomeReply{
			CardID:   "choice:prev:0",
			OptionID: "opt-1",
		},
		Message: llm.Message{
			Role:    llm.RoleAssistant,
			Content: []llm.Content{{Type: "text", Text: "v1"}},
		},
	}
	seq, err := st.AppendRecord(ctx, sum.ID, orig)
	if err != nil {
		t.Fatal(err)
	}

	if err := st.UpdateRecord(ctx, sum.ID, seq, llm.Message{
		Role:    llm.RoleAssistant,
		Content: []llm.Content{{Type: "text", Text: "v2"}},
	}); err != nil {
		t.Fatalf("UpdateRecord failed: %v", err)
	}

	recs, err := st.Records(ctx, sum.ID)
	if err != nil || len(recs) != 1 {
		t.Fatalf("read updated record failed: len=%d err=%v", len(recs), err)
	}
	got := recs[0]
	if got.Message.Text() != "v2" || got.ClientID != "cid-1" || got.Origin != "child" ||
		got.FromPlugin != "plume.side-chat" || got.AnsweredBy != "agent-a" ||
		got.Delivery == nil || got.Peer == nil || got.TurnContext == nil {
		t.Fatalf("UpdateRecord lost base collaboration metadata: %+v", got)
	}
	if got.InteractionCard == nil || got.InteractionCard.CardID != "choice:s:0" || len(got.InteractionCard.Options) != 1 {
		t.Fatalf("UpdateRecord wiped InteractionCard: %+v", got.InteractionCard)
	}
	if got.OutcomeReply == nil || got.OutcomeReply.CardID != "choice:prev:0" || got.OutcomeReply.OptionID != "opt-1" {
		t.Fatalf("UpdateRecord wiped OutcomeReply: %+v", got.OutcomeReply)
	}

	// 旧记录 body JSON 损坏时必须报错且保留磁盘原始字节，不得静默覆写。
	const rawCorrupt = "{corrupted-record-json"
	if err := st.eng.ExecWrite(ctx, func(rw *sqlitedb.DB) error {
		_, uerr := rw.Execute(ctx, "UPDATE records SET body = ? WHERE session_id = ? AND seq = ?", rawCorrupt, sum.ID, seq)
		return uerr
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.UpdateRecord(ctx, sum.ID, seq, llm.Message{
		Role:    llm.RoleAssistant,
		Content: []llm.Content{{Type: "text", Text: "v3"}},
	}); err == nil {
		t.Fatal("UpdateRecord must return error on corrupt existing record JSON")
	}
	row, ok, err := st.eng.QueryRowRO(ctx, "SELECT body FROM records WHERE session_id = ? AND seq = ?", sum.ID, seq)
	if err != nil || !ok || row.String(0) != rawCorrupt {
		t.Fatalf("corrupt record body must remain intact after rejected UpdateRecord: ok=%v err=%v body=%q", ok, err, row.String(0))
	}
}
