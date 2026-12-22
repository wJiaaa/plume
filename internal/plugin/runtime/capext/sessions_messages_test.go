// sessions_messages_test.go 验证 sessions.read/messages 的字节预算分页、head/tail 对称翻页、
// 权威 1-based seq、compact 视图投影、单条超大消息三阶段渐进瘦身以及 sessions.read/list 字节预算分页。
package capext

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/plugin/runtime/capimpl"
)

func assertSessCapabilityResultValid(t *testing.T, data json.RawMessage) {
	t.Helper()
	wire, err := json.Marshal(pluginapi.CapabilityResult{Data: data})
	if err != nil {
		t.Fatalf("marshal CapabilityResult: %v", err)
	}
	res, err := pluginapi.DecodeCapabilityResult(wire)
	if err != nil {
		t.Fatalf("pluginapi.DecodeCapabilityResult failed (dataBytes=%d): %v", len(data), err)
	}
	if len(res.Data) == 0 {
		t.Fatal("DecodeCapabilityResult returned empty data")
	}
}

type testSequencedMessage struct {
	Seq int `json:"seq"`
	llm.Message
}

type testMessagesPageResp struct {
	SessionID  string            `json:"sessionId"`
	Messages   []json.RawMessage `json:"messages"`
	Total      int               `json:"total"`
	Limit      int               `json:"limit"`
	Offset     int               `json:"offset"`
	NextOffset int               `json:"nextOffset"`
	HasMore    bool              `json:"hasMore"`
}

func decodeTestMessagesPage(t *testing.T, raw json.RawMessage) (testMessagesPageResp, []testSequencedMessage) {
	t.Helper()
	assertSessCapabilityResultValid(t, raw)
	var page testMessagesPageResp
	if err := json.Unmarshal(raw, &page); err != nil {
		t.Fatalf("unmarshal messages page: %v", err)
	}
	out := make([]testSequencedMessage, 0, len(page.Messages))
	for i, item := range page.Messages {
		var m testSequencedMessage
		if err := json.Unmarshal(item, &m); err != nil {
			t.Fatalf("unmarshal message[%d]: %v (%s)", i, err, string(item))
		}
		out = append(out, m)
	}
	return page, out
}

func TestSessionMessagesTailSeqCompactAndValidation(t *testing.T) {
	ctx := context.Background()
	store, err := session.Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatalf("session.Open: %v", err)
	}
	defer store.Close()

	router := capimpl.New(capimpl.Config{})
	registerSessionHandlers(router, Deps{Store: store})
	caller := testSessCaller("com.example.messages")

	sum, err := store.CreateWithOptions(ctx, session.CreateOptions{Title: "Tail & Compact"})
	if err != nil {
		t.Fatalf("CreateWithOptions: %v", err)
	}
	sid := sum.ID

	// 非法 start / view 枚举必须返回 CodeInvalidArgument。
	for _, bad := range []map[string]any{
		{"sessionId": sid, "start": "middle"},
		{"sessionId": sid, "view": "brief"},
		{"sessionId": sid, "limit": -1},
		{"sessionId": sid, "offset": -1},
	} {
		_, err := invokeSess(t, router, caller, pluginapi.CapSessionsRead, "messages", "", bad)
		assertSessErrCode(t, err, pluginapi.CodeInvalidArgument)
	}

	// 追加 7 条消息，验证 start="tail" 倒向翻页始终按时间正序返回且 1-based seq 精确。
	for i := 1; i <= 7; i++ {
		if err := store.Append(ctx, sid, llm.Message{
			Role:      llm.RoleUser,
			Content:   []llm.Content{{Type: "text", Text: fmt.Sprintf("msg-%d", i)}},
			Timestamp: int64(1000 + i),
		}); err != nil {
			t.Fatalf("Append msg %d: %v", i, err)
		}
	}

	raw1, err := invokeSess(t, router, caller, pluginapi.CapSessionsRead, "messages", "", map[string]any{
		"sessionId": sid, "start": pluginapi.SessionMessagesStartTail, "offset": 0, "limit": 3,
	})
	if err != nil {
		t.Fatalf("tail page 1: %v", err)
	}
	p1, m1 := decodeTestMessagesPage(t, raw1)
	if p1.Total != 7 || p1.Offset != 0 || p1.NextOffset != 3 || !p1.HasMore || len(m1) != 3 {
		t.Fatalf("unexpected tail page 1 meta: %+v", p1)
	}
	if m1[0].Seq != 5 || m1[1].Seq != 6 || m1[2].Seq != 7 || m1[0].Text() != "msg-5" || m1[2].Text() != "msg-7" {
		t.Fatalf("tail page 1 order/seq mismatch: %+v", m1)
	}

	raw2, err := invokeSess(t, router, caller, pluginapi.CapSessionsRead, "messages", "", map[string]any{
		"sessionId": sid, "start": pluginapi.SessionMessagesStartTail, "offset": p1.NextOffset, "limit": 3,
	})
	if err != nil {
		t.Fatalf("tail page 2: %v", err)
	}
	p2, m2 := decodeTestMessagesPage(t, raw2)
	if p2.NextOffset != 6 || !p2.HasMore || len(m2) != 3 || m2[0].Seq != 2 || m2[1].Seq != 3 || m2[2].Seq != 4 {
		t.Fatalf("unexpected tail page 2: meta=%+v msgs=%+v", p2, m2)
	}

	raw3, err := invokeSess(t, router, caller, pluginapi.CapSessionsRead, "messages", "", map[string]any{
		"sessionId": sid, "start": pluginapi.SessionMessagesStartTail, "offset": p2.NextOffset, "limit": 3,
	})
	if err != nil {
		t.Fatalf("tail page 3: %v", err)
	}
	p3, m3 := decodeTestMessagesPage(t, raw3)
	if p3.NextOffset != 7 || p3.HasMore || len(m3) != 1 || m3[0].Seq != 1 || m3[0].Text() != "msg-1" {
		t.Fatalf("unexpected tail page 3: meta=%+v msgs=%+v", p3, m3)
	}

	rawEmpty, err := invokeSess(t, router, caller, pluginapi.CapSessionsRead, "messages", "", map[string]any{
		"sessionId": sid, "start": pluginapi.SessionMessagesStartTail, "offset": 10, "limit": 3,
	})
	if err != nil {
		t.Fatalf("tail past-end page: %v", err)
	}
	pEmpty, _ := decodeTestMessagesPage(t, rawEmpty)
	if len(pEmpty.Messages) != 0 || pEmpty.HasMore || pEmpty.NextOffset != 10 {
		t.Fatalf("unexpected tail empty page: %+v", pEmpty)
	}

	// 验证 view="compact" 剥离重型字段并保留正文、工具摘要与合法 JSON tool_use.input。
	richSum, err := store.CreateWithOptions(ctx, session.CreateOptions{Title: "Compact View"})
	if err != nil {
		t.Fatalf("CreateWithOptions rich: %v", err)
	}
	fullText := strings.Repeat("正文保留", 400)
	longToolInput := json.RawMessage(fmt.Sprintf(`{"path":"pkg/a.go","payload":"%s"}`, strings.Repeat("i", 1600)))
	longToolResult := strings.Repeat("r", 1800)
	if err := store.Append(ctx, richSum.ID, llm.Message{
		Role:        llm.RoleAssistant,
		DisplayText: "手打展示正文",
		Synthetic:   true,
		Timestamp:   20261222,
		Content: []llm.Content{
			{Type: "thinking", Thinking: "THINK_SENTINEL", Signature: "SIG_SENTINEL", EncryptedContent: "ENC_SENTINEL"},
			{Type: "image", MediaType: "image/png", Data: "IMG_DATA_SENTINEL"},
			{Type: "text", Text: fullText},
			{Type: "tool_use", ID: "tu-small", Name: "read_file", Input: json.RawMessage(`{"path":"a.go"}`), RawInput: "RAW_INPUT_SENTINEL"},
			{Type: "tool_use", ID: "tu-big", Name: "write_file", Input: longToolInput, RawInput: "RAW_INPUT_BIG_SENTINEL"},
			{
				Type: "tool_result", ToolUseID: "tu-big", Name: "write_file",
				Result: longToolResult, IsError: true, Status: "stopped",
				Summary: "updated pkg/a.go", DiffPath: "pkg/a.go",
				DiffOld: "DIFF_OLD_SENTINEL", DiffNew: "DIFF_NEW_SENTINEL",
				Images:  []llm.Content{{Type: "image", MediaType: "image/png", Data: "NESTED_IMG_SENTINEL"}},
				Details: json.RawMessage(`{"secret":"DETAILS_SENTINEL"}`),
				Changes: &llm.FileChangeRef{IDs: []string{"chg-1"}, Paths: []string{"pkg/a.go"}},
			},
		},
	}); err != nil {
		t.Fatalf("Append rich: %v", err)
	}

	compactRaw, err := invokeSess(t, router, caller, pluginapi.CapSessionsRead, "messages", "", map[string]any{
		"sessionId": richSum.ID, "view": pluginapi.SessionMessagesViewCompact,
	})
	if err != nil {
		t.Fatalf("compact messages: %v", err)
	}
	rawStr := string(compactRaw)
	for _, forbidden := range []string{
		"THINK_SENTINEL", "SIG_SENTINEL", "ENC_SENTINEL", "IMG_DATA_SENTINEL",
		"RAW_INPUT_SENTINEL", "RAW_INPUT_BIG_SENTINEL", "DIFF_OLD_SENTINEL",
		"DIFF_NEW_SENTINEL", "NESTED_IMG_SENTINEL", "DETAILS_SENTINEL",
		`"diffOld"`, `"diffNew"`, `"thinking"`, `"signature"`, `"encryptedContent"`, `"rawInput"`, `"details"`,
	} {
		if strings.Contains(rawStr, forbidden) {
			t.Fatalf("compact view leaked %q in response", forbidden)
		}
	}
	_, compactMsgs := decodeTestMessagesPage(t, compactRaw)
	if len(compactMsgs) != 1 {
		t.Fatalf("expected 1 compact message, got %d", len(compactMsgs))
	}
	cm := compactMsgs[0]
	if cm.Seq != 1 || !cm.Synthetic || cm.DisplayText != "手打展示正文" || cm.Timestamp != 20261222 || cm.Text() != fullText {
		t.Fatalf("compact message header/text mismatch: seq=%d syn=%v display=%q textLen=%d", cm.Seq, cm.Synthetic, cm.DisplayText, len(cm.Text()))
	}
	if len(cm.Content) != 4 {
		t.Fatalf("expected 4 kept blocks (1 text + 2 tool_use + 1 tool_result), got %d", len(cm.Content))
	}
	if string(cm.Content[1].Input) != `{"path":"a.go"}` {
		t.Fatalf("short tool_use.input should remain intact: %s", cm.Content[1].Input)
	}
	bigInput := cm.Content[2].Input
	if !json.Valid(bigInput) || utf8.RuneCount(bigInput) > sessCompactToolPreviewRunes {
		t.Fatalf("truncated tool_use.input must be valid JSON <= %d runes: valid=%v runes=%d", sessCompactToolPreviewRunes, json.Valid(bigInput), utf8.RuneCount(bigInput))
	}
	var bigInputStr string
	if err := json.Unmarshal(bigInput, &bigInputStr); err != nil || bigInputStr == "" || utf8.RuneCountInString(bigInputStr) > sessCompactToolPreviewRunes {
		t.Fatalf("oversized tool_use.input should encode as valid JSON string <= %d runes: err=%v len=%d", sessCompactToolPreviewRunes, err, utf8.RuneCountInString(bigInputStr))
	}
	tr := cm.Content[3]
	if tr.ToolUseID != "tu-big" || tr.Name != "write_file" || !tr.IsError || tr.Status != "stopped" ||
		tr.Summary != "updated pkg/a.go" || tr.DiffPath != "pkg/a.go" ||
		tr.Changes == nil || len(tr.Changes.Paths) != 1 || tr.Changes.Paths[0] != "pkg/a.go" ||
		utf8.RuneCountInString(tr.Result) > sessCompactToolPreviewRunes {
		t.Fatalf("compact tool_result mismatch: %+v", tr)
	}
}

func TestSessionMessagesByteBudgetGiantSlimmingAndListBudget(t *testing.T) {
	ctx := context.Background()
	store, err := session.Open(ctx, filepath.Join(t.TempDir(), "sessions-budget.db"))
	if err != nil {
		t.Fatalf("session.Open: %v", err)
	}
	defer store.Close()

	router := capimpl.New(capimpl.Config{})
	registerSessionHandlers(router, Deps{Store: store})
	caller := testSessCaller("com.example.budget")

	// 1. 2 MiB 字节预算分页（head 与 tail 双方向均准确分批且零漏读）。
	budgetSess, err := store.CreateWithOptions(ctx, session.CreateOptions{Title: "Byte Budget"})
	if err != nil {
		t.Fatalf("CreateWithOptions budget: %v", err)
	}
	chunk := strings.Repeat("x", 650*1024)
	for i := 1; i <= 5; i++ {
		if err := store.Append(ctx, budgetSess.ID, llm.Message{
			Role:      llm.RoleAssistant,
			Content:   []llm.Content{{Type: "text", Text: fmt.Sprintf("p%d:", i) + chunk}},
			Timestamp: int64(i),
		}); err != nil {
			t.Fatalf("Append budget msg %d: %v", i, err)
		}
	}

	var headSeqs []int
	headPages := 0
	for offset := 0; ; {
		headPages++
		if headPages > 10 {
			t.Fatal("head paging exceeded expected page count")
		}
		raw, err := invokeSess(t, router, caller, pluginapi.CapSessionsRead, "messages", "", map[string]any{
			"sessionId": budgetSess.ID, "start": pluginapi.SessionMessagesStartHead, "offset": offset, "limit": 200,
		})
		if err != nil {
			t.Fatalf("head budget page %d: %v", headPages, err)
		}
		if len(raw) > sessMessagesPageByteBudget {
			t.Fatalf("head page %d exceeded 2 MiB budget: %d", headPages, len(raw))
		}
		page, msgs := decodeTestMessagesPage(t, raw)
		for _, m := range msgs {
			headSeqs = append(headSeqs, m.Seq)
		}
		if !page.HasMore {
			break
		}
		if page.NextOffset <= offset {
			t.Fatalf("head paging stalled: offset=%d nextOffset=%d", offset, page.NextOffset)
		}
		offset = page.NextOffset
	}
	if headPages < 2 || len(headSeqs) != 5 || headSeqs[0] != 1 || headSeqs[4] != 5 {
		t.Fatalf("head byte-budget pagination mismatch: pages=%d seqs=%v", headPages, headSeqs)
	}

	var tailPagesSeqs [][]int
	for offset := 0; ; {
		if len(tailPagesSeqs) > 10 {
			t.Fatal("tail paging exceeded expected page count")
		}
		raw, err := invokeSess(t, router, caller, pluginapi.CapSessionsRead, "messages", "", map[string]any{
			"sessionId": budgetSess.ID, "start": pluginapi.SessionMessagesStartTail, "offset": offset, "limit": 200,
		})
		if err != nil {
			t.Fatalf("tail budget page: %v", err)
		}
		if len(raw) > sessMessagesPageByteBudget {
			t.Fatalf("tail page exceeded 2 MiB budget: %d", len(raw))
		}
		page, msgs := decodeTestMessagesPage(t, raw)
		seqs := make([]int, 0, len(msgs))
		for _, m := range msgs {
			seqs = append(seqs, m.Seq)
		}
		tailPagesSeqs = append(tailPagesSeqs, seqs)
		if !page.HasMore {
			break
		}
		if page.NextOffset <= offset {
			t.Fatalf("tail paging stalled: offset=%d nextOffset=%d", offset, page.NextOffset)
		}
		offset = page.NextOffset
	}
	if len(tailPagesSeqs) < 2 || tailPagesSeqs[0][len(tailPagesSeqs[0])-1] != 5 || tailPagesSeqs[len(tailPagesSeqs)-1][0] != 1 {
		t.Fatalf("tail byte-budget pagination mismatch: %v", tailPagesSeqs)
	}

	// 2. 单条 >2 MiB 超大消息三阶段渐进瘦身，保证无死锁且全部合法解码。
	giantSess, err := store.CreateWithOptions(ctx, session.CreateOptions{Title: "Giant Messages"})
	if err != nil {
		t.Fatalf("CreateWithOptions giant: %v", err)
	}
	giantDiff := strings.Repeat("d", 1300*1024)
	if err := store.Append(ctx, giantSess.ID, llm.Message{
		Role:      llm.RoleAssistant,
		Timestamp: 10,
		Content: []llm.Content{
			{Type: "thinking", Thinking: strings.Repeat("t", 128*1024), Signature: "sig-giant"},
			{Type: "text", Text: "stage1-text-kept"},
			{Type: "tool_result", ToolUseID: "t1", Name: "edit", Result: "stage1-result-kept", DiffOld: giantDiff, DiffNew: giantDiff},
		},
	}); err != nil {
		t.Fatalf("Append giant stage 1: %v", err)
	}
	giantInput := json.RawMessage(fmt.Sprintf(`{"blob":"%s"}`, strings.Repeat("k", 1300*1024)))
	if err := store.Append(ctx, giantSess.ID, llm.Message{
		Role:      llm.RoleAssistant,
		Timestamp: 20,
		Content: []llm.Content{
			{Type: "text", Text: "stage2-text-kept"},
			{Type: "tool_use", ID: "t2", Name: "patch", Input: giantInput},
			{Type: "tool_result", ToolUseID: "t2", Name: "patch", Result: strings.Repeat("o", 1300*1024), Details: json.RawMessage(`{"huge":true}`)},
		},
	}); err != nil {
		t.Fatalf("Append giant stage 2: %v", err)
	}
	if err := store.Append(ctx, giantSess.ID, llm.Message{
		Role:      llm.RoleUser,
		Timestamp: 30,
		Content:   []llm.Content{{Type: "text", Text: strings.Repeat("z", 3*1024*1024)}},
	}); err != nil {
		t.Fatalf("Append giant stage 3: %v", err)
	}

	var drained []testSequencedMessage
	for offset := 0; ; {
		raw, err := invokeSess(t, router, caller, pluginapi.CapSessionsRead, "messages", "", map[string]any{
			"sessionId": giantSess.ID, "offset": offset, "limit": 10, "view": pluginapi.SessionMessagesViewFull,
		})
		if err != nil {
			t.Fatalf("giant messages offset=%d: %v", offset, err)
		}
		if len(raw) > sessMessagesPageByteBudget {
			t.Fatalf("giant page exceeded 2 MiB budget: %d", len(raw))
		}
		page, msgs := decodeTestMessagesPage(t, raw)
		for i, item := range page.Messages {
			if len(item) > sessSingleMessageMaxBytes {
				t.Fatalf("giant message[%d] exceeded single limit: %d > %d", i, len(item), sessSingleMessageMaxBytes)
			}
		}
		drained = append(drained, msgs...)
		if !page.HasMore {
			break
		}
		if page.NextOffset <= offset {
			t.Fatalf("giant paging deadlocked: offset=%d nextOffset=%d", offset, page.NextOffset)
		}
		offset = page.NextOffset
	}
	if len(drained) != 3 || drained[0].Seq != 1 || drained[1].Seq != 2 || drained[2].Seq != 3 {
		t.Fatalf("unexpected giant drained seqs: len=%d", len(drained))
	}
	if drained[0].Text() != "stage1-text-kept" || len(drained[0].Content) < 2 || drained[0].Content[1].DiffOld != "" || drained[0].Content[1].Result != "stage1-result-kept" {
		t.Fatalf("stage 1 slimming mismatch: %+v", drained[0])
	}
	if drained[1].Text() != "stage2-text-kept" || len(drained[1].Content) < 3 || !json.Valid(drained[1].Content[1].Input) ||
		len(drained[1].Content[2].Details) != 0 || utf8.RuneCountInString(drained[1].Content[2].Result) > sessCompactToolPreviewRunes {
		t.Fatalf("stage 2 slimming mismatch: %+v", drained[1])
	}
	if drained[2].Text() == "" || len(drained[2].Text()) >= sessSingleMessageMaxBytes {
		t.Fatalf("stage 3 slimming mismatch: textLen=%d", len(drained[2].Text()))
	}

	// 3. sessions.read/list 2 MiB 字节预算与 nextOffset 翻页闭环。
	listStore, err := session.Open(ctx, filepath.Join(t.TempDir(), "list-budget.db"))
	if err != nil {
		t.Fatalf("session.Open listStore: %v", err)
	}
	defer listStore.Close()
	listRouter := capimpl.New(capimpl.Config{})
	registerSessionHandlers(listRouter, Deps{Store: listStore})

	bigTitle := strings.Repeat("s", 700*1024)
	for i := 0; i < 4; i++ {
		if _, err := listStore.CreateWithOptions(ctx, session.CreateOptions{Title: fmt.Sprintf("L%d-%s", i, bigTitle)}); err != nil {
			t.Fatalf("CreateWithOptions list %d: %v", i, err)
		}
	}
	var seenIDs []string
	listPages := 0
	for offset := 0; ; {
		listPages++
		if listPages > 10 {
			t.Fatal("readList paging exceeded expected page count")
		}
		raw, err := invokeSess(t, listRouter, caller, pluginapi.CapSessionsRead, "list", "", map[string]any{
			"offset": offset, "limit": 200,
		})
		if err != nil {
			t.Fatalf("readList page %d: %v", listPages, err)
		}
		assertSessCapabilityResultValid(t, raw)
		if len(raw) > sessMessagesPageByteBudget {
			t.Fatalf("readList page %d exceeded 2 MiB budget: %d", listPages, len(raw))
		}
		var page struct {
			Sessions   []session.Summary `json:"sessions"`
			Total      int               `json:"total"`
			NextOffset int               `json:"nextOffset"`
			HasMore    bool              `json:"hasMore"`
		}
		if err := json.Unmarshal(raw, &page); err != nil {
			t.Fatalf("unmarshal readList page %d: %v", listPages, err)
		}
		if page.Total != 4 || page.NextOffset != offset+len(page.Sessions) {
			t.Fatalf("readList page %d meta mismatch: %+v", listPages, page)
		}
		for _, s := range page.Sessions {
			seenIDs = append(seenIDs, s.ID)
		}
		if !page.HasMore {
			break
		}
		offset = page.NextOffset
	}
	if listPages < 2 || len(seenIDs) != 4 {
		t.Fatalf("readList byte-budget split mismatch: pages=%d totalCollected=%d", listPages, len(seenIDs))
	}
}
