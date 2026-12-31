package session

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"plume/internal/core/llm"
	"plume/internal/infra/redact"
)

func TestExportSessionSQLitePreservesContextAndTraceEvents(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	store, err := Open(ctx, filepath.Join(tmp, "sessions.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer store.Close()

	root, err := store.CreateWithOptions(ctx, CreateOptions{ProjectID: "proj-1", CWD: "/home/alice/repo"})
	if err != nil {
		t.Fatalf("create root: %v", err)
	}
	if err := store.SaveContext(ctx, root.ID, ContextRecord{
		Stop: &TurnStop{Reason: StopReasonError, Error: "upstream timeout"},
		Estimate: &ContextEstimate{
			SystemPrompt: 1200,
			Messages:     3400,
			WindowTokens: 200000,
		},
	}); err != nil {
		t.Fatalf("save context: %v", err)
	}
	if err := store.Append(ctx, root.ID, llm.Message{
		Role:      llm.RoleUser,
		Timestamp: 1000,
		Content:   []llm.Content{{Type: "text", Text: "排查构建失败"}},
	}); err != nil {
		t.Fatalf("append user: %v", err)
	}
	if _, stored, err := store.AppendTraceEvent(ctx, TraceEvent{
		SessionID: root.ID,
		At:        1010,
		Turn:      1,
		Source:    "retry",
		Status:    "error",
		Summary:   "HTTP 502 retry #1",
		Detail:    "bad gateway",
	}); err != nil || !stored {
		t.Fatalf("append trace: stored=%v err=%v", stored, err)
	}

	dst := filepath.Join(tmp, "single.db")
	if err := store.ExportSessionSQLite(ctx, root.ID, dst); err != nil {
		t.Fatalf("ExportSessionSQLite: %v", err)
	}
	reopened, err := Open(ctx, dst)
	if err != nil {
		t.Fatalf("reopen single export: %v", err)
	}
	defer reopened.Close()

	gotCtx, err := reopened.Context(ctx, root.ID)
	if err != nil || gotCtx.Stop == nil || gotCtx.Stop.Reason != StopReasonError || gotCtx.Stop.Error != "upstream timeout" {
		t.Fatalf("single export must preserve context: got=%+v err=%v", gotCtx, err)
	}
	traces, err := reopened.ListRawTraceEvents(ctx, root.ID)
	if err != nil || len(traces) != 1 || traces[0].Source != "retry" || traces[0].Summary != "HTTP 502 retry #1" {
		t.Fatalf("single export must preserve trace_events: got=%+v err=%v", traces, err)
	}
}

func TestExportSessionTreeSQLiteIncludesSubagentsSideChatsAndRedacts(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	homeDir := "/home/alice"
	store, err := Open(ctx, filepath.Join(tmp, "sessions.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer store.Close()

	root, err := store.CreateWithOptions(ctx, CreateOptions{
		CWD:   homeDir + "/work/plume",
		Title: "排查 " + homeDir + "/work 报错",
	})
	if err != nil {
		t.Fatalf("create root: %v", err)
	}
	subagent, err := store.CreateWithOptions(ctx, CreateOptions{
		ParentID: root.ID,
		Owner:    "plume.subagents",
		CWD:      homeDir + "/work/plume",
		Title:    "子智能体分析",
	})
	if err != nil {
		t.Fatalf("create subagent: %v", err)
	}
	sidechat, err := store.CreateWithOptions(ctx, CreateOptions{
		ParentID: root.ID,
		Owner:    "plume.side-chat",
		CWD:      homeDir + "/work/plume",
		Title:    "侧边核对",
	})
	if err != nil {
		t.Fatalf("create sidechat: %v", err)
	}
	spawned, err := store.CreateWithOptions(ctx, CreateOptions{
		Title: "派生会话 " + homeDir + "/work/sub",
		SpawnedFrom: &SpawnedFromInfo{
			SessionID: root.ID,
			Name:      "worker-a",
		},
	})
	if err != nil {
		t.Fatalf("create spawned: %v", err)
	}
	unrelated, err := store.CreateWithOptions(ctx, CreateOptions{
		Title: "无关隐私会话",
	})
	if err != nil {
		t.Fatalf("create unrelated: %v", err)
	}

	secretToken := "sk-ant-1234567890abcdefghij"
	if err := store.SaveContext(ctx, root.ID, ContextRecord{
		Stop: &TurnStop{
			Reason: StopReasonError,
			Error:  "failed at " + homeDir + "/work with Authorization: Bearer " + secretToken,
		},
	}); err != nil {
		t.Fatalf("save root context: %v", err)
	}
	if err := store.Append(ctx, root.ID, llm.Message{
		Role:      llm.RoleUser,
		Timestamp: 2000,
		Content: []llm.Content{
			{Type: "text", Text: "检查 " + homeDir + "/.env 里的 token=" + secretToken},
		},
	}); err != nil {
		t.Fatalf("append root user: %v", err)
	}
	if err := store.Append(ctx, subagent.ID, llm.Message{
		Role:      llm.RoleAssistant,
		Timestamp: 2100,
		Content: []llm.Content{
			{
				Type:  "tool_use",
				ID:    "call-sub-1",
				Name:  "bash",
				Input: json.RawMessage(`{"command":"cat /home/alice/.env && curl -H 'Authorization: Bearer ` + secretToken + `' https://example.com"}`),
			},
		},
	}); err != nil {
		t.Fatalf("append subagent msg: %v", err)
	}
	if err := store.Append(ctx, sidechat.ID, llm.Message{
		Role:      llm.RoleUser,
		Timestamp: 2200,
		Content:   []llm.Content{{Type: "text", Text: "侧边排查 " + homeDir + "/logs/debug.log"}},
	}); err != nil {
		t.Fatalf("append sidechat msg: %v", err)
	}
	if _, _, err := store.AppendTraceEvent(ctx, TraceEvent{
		SessionID: subagent.ID,
		At:        2150,
		Turn:      1,
		Source:    "request",
		Status:    "error",
		Summary:   "provider error at " + homeDir,
		Detail:    "api_key=" + secretToken,
	}); err != nil {
		t.Fatalf("append subagent trace: %v", err)
	}
	if err := store.Append(ctx, unrelated.ID, llm.Message{
		Role:      llm.RoleUser,
		Timestamp: 3000,
		Content:   []llm.Content{{Type: "text", Text: "绝不应导出的私有内容"}},
	}); err != nil {
		t.Fatalf("append unrelated: %v", err)
	}

	// 从侧边聊天 ID 发起导出，必须自动归一到根会话并打包完整会话树（主会话 + 子智能体 + 侧边聊天）。
	dst := filepath.Join(tmp, "diag.db")
	res, err := store.ExportSessionTreeSQLite(ctx, sidechat.ID, dst, TreeExportOptions{
		Redact:  true,
		HomeDir: homeDir,
	})
	if err != nil {
		t.Fatalf("ExportSessionTreeSQLite: %v", err)
	}
	if res.RootSessionID != root.ID {
		t.Fatalf("expected root session %q, got %q", root.ID, res.RootSessionID)
	}
	if len(res.Sessions) != 3 {
		t.Fatalf("expected 3 sessions (root + subagent + sidechat), got %d", len(res.Sessions))
	}
	if len(res.RelatedSessions) != 1 || res.RelatedSessions[0].ID != spawned.ID || res.RelatedSessions[0].Relation != "spawned" {
		t.Fatalf("expected 1 spawned related session ref, got %+v", res.RelatedSessions)
	}
	if strings.Contains(res.RelatedSessions[0].Title, homeDir) {
		t.Fatalf("related session title must be anonymized: %q", res.RelatedSessions[0].Title)
	}

	reopened, err := Open(ctx, dst)
	if err != nil {
		t.Fatalf("reopen exported tree db: %v", err)
	}
	defer reopened.Close()

	// 1. 绝不包含无关顶层会话，也不把独立 spawned 会话正文混入树库。
	if _, err := reopened.Get(ctx, unrelated.ID); err == nil {
		t.Fatal("unrelated session must not be exported")
	}
	if _, err := reopened.Get(ctx, spawned.ID); err == nil {
		t.Fatal("top-level spawned session should only be referenced in metadata, not bundled as child")
	}

	// 2. 主会话、子智能体与侧边聊天均存在且外键/parent_id 保持完好，文本与 JSON 全部脱敏。
	gotRoot, err := reopened.Get(ctx, root.ID)
	if err != nil {
		t.Fatalf("reopened root missing: %v", err)
	}
	if gotRoot.CWD != redact.HomePlaceholder+"/work/plume" || strings.Contains(gotRoot.Title, homeDir) {
		t.Fatalf("root summary not anonymized: cwd=%q title=%q", gotRoot.CWD, gotRoot.Title)
	}
	gotRootCtx, err := reopened.Context(ctx, root.ID)
	if err != nil || gotRootCtx.Stop == nil {
		t.Fatalf("reopened root context missing: %+v err=%v", gotRootCtx, err)
	}
	if strings.Contains(gotRootCtx.Stop.Error, secretToken) || strings.Contains(gotRootCtx.Stop.Error, homeDir) {
		t.Fatalf("root context stop error not redacted: %q", gotRootCtx.Stop.Error)
	}

	subRecs, err := reopened.Records(ctx, subagent.ID)
	if err != nil || len(subRecs) != 1 {
		t.Fatalf("subagent records missing: len=%d err=%v", len(subRecs), err)
	}
	subInput := string(subRecs[0].Message.Content[0].Input)
	if strings.Contains(subInput, secretToken) || strings.Contains(subInput, homeDir) {
		t.Fatalf("subagent tool_use input not redacted: %s", subInput)
	}
	if !strings.Contains(subInput, redact.Placeholder) || !strings.Contains(subInput, redact.HomePlaceholder) {
		t.Fatalf("subagent tool_use input missing expected placeholders: %s", subInput)
	}

	subTraces, err := reopened.ListRawTraceEvents(ctx, subagent.ID)
	if err != nil || len(subTraces) != 1 {
		t.Fatalf("subagent trace_events missing: %+v err=%v", subTraces, err)
	}
	if strings.Contains(subTraces[0].Detail, secretToken) || strings.Contains(subTraces[0].Summary, homeDir) {
		t.Fatalf("subagent trace event not redacted: %+v", subTraces[0])
	}

	sideRecs, err := reopened.Records(ctx, sidechat.ID)
	if err != nil || len(sideRecs) != 1 || strings.Contains(sideRecs[0].Message.Text(), homeDir) {
		t.Fatalf("sidechat records not exported or not anonymized: %+v err=%v", sideRecs, err)
	}
	if len(res.Sessions[1].Timeline) == 0 {
		t.Fatal("expected projected timeline on subagent snapshot")
	}
}

func TestExportSessionSQLiteIncludesDescendantChildTreeAndIsolatesSiblings(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	store, err := Open(ctx, filepath.Join(tmp, "sessions.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer store.Close()

	root, err := store.CreateWithOptions(ctx, CreateOptions{Title: "主评审会话"})
	if err != nil {
		t.Fatalf("create root: %v", err)
	}
	sidechat, err := store.CreateWithOptions(ctx, CreateOptions{
		ParentID: root.ID,
		Owner:    "plume.side-chat",
		Title:    "侧聊交接",
	})
	if err != nil {
		t.Fatalf("create sidechat: %v", err)
	}
	subagent, err := store.CreateWithOptions(ctx, CreateOptions{
		ParentID: root.ID,
		Owner:    "plume.subagents",
		Title:    "架构评审子代理",
	})
	if err != nil {
		t.Fatalf("create subagent: %v", err)
	}
	sidechat2, err := store.CreateWithOptions(ctx, CreateOptions{
		ParentID: root.ID,
		Owner:    "plume.side-chat",
		Title:    "侧聊二号标签",
	})
	if err != nil {
		t.Fatalf("create second sidechat: %v", err)
	}
	spawned, err := store.CreateWithOptions(ctx, CreateOptions{
		Title:       "独立派生会话",
		SpawnedFrom: &SpawnedFromInfo{SessionID: root.ID, Name: "spawn-1"},
	})
	if err != nil {
		t.Fatalf("create spawned: %v", err)
	}
	unrelated, err := store.CreateWithOptions(ctx, CreateOptions{Title: "无关顶层会话"})
	if err != nil {
		t.Fatalf("create unrelated: %v", err)
	}

	if err := store.Append(ctx, root.ID, llm.Message{
		Role:      llm.RoleUser,
		Timestamp: 1000,
		Content:   []llm.Content{{Type: "text", Text: "主会话消息"}},
	}); err != nil {
		t.Fatalf("append root: %v", err)
	}
	if err := store.Append(ctx, sidechat.ID, llm.Message{
		Role:      llm.RoleAssistant,
		Timestamp: 1100,
		Content:   []llm.Content{{Type: "text", Text: "侧聊已生成主会话交接任务卡"}},
	}); err != nil {
		t.Fatalf("append sidechat: %v", err)
	}
	if err := store.SaveNativeUIState(ctx, sidechat.ID, "seq:0:idx:0", json.RawMessage(`{"expanded":true}`)); err != nil {
		t.Fatalf("save sidechat native ui state: %v", err)
	}
	if _, err := store.Enqueue(ctx, sidechat.ID, QueueItem{ID: "q-side-1", Text: "排队追问", CreatedAt: 1150}); err != nil {
		t.Fatalf("enqueue sidechat: %v", err)
	}
	if _, err := store.RecordSpend(ctx, SpendRecord{
		SessionID: sidechat.ID, Timestamp: 1160, Provider: "antigravity", Model: "gemini-4-neon", Input: 100, Output: 50,
	}); err != nil {
		t.Fatalf("record sidechat spend: %v", err)
	}
	if _, stored, err := store.AppendTraceEvent(ctx, TraceEvent{
		SessionID: sidechat.ID, At: 1170, Turn: 1, Source: "retry", Status: "ok", Summary: "sidechat trace",
	}); err != nil || !stored {
		t.Fatalf("append sidechat trace: stored=%v err=%v", stored, err)
	}
	if err := store.Append(ctx, subagent.ID, llm.Message{
		Role:      llm.RoleAssistant,
		Timestamp: 1200,
		Content:   []llm.Content{{Type: "text", Text: "子代理评审结论"}},
	}); err != nil {
		t.Fatalf("append subagent: %v", err)
	}
	if err := store.Append(ctx, sidechat2.ID, llm.Message{
		Role:      llm.RoleAssistant,
		Timestamp: 1300,
		Content:   []llm.Content{{Type: "text", Text: "第二侧聊标签输出"}},
	}); err != nil {
		t.Fatalf("append second sidechat: %v", err)
	}

	dst := filepath.Join(tmp, "root-with-children.db")
	if err := store.ExportSessionSQLite(ctx, root.ID, dst); err != nil {
		t.Fatalf("ExportSessionSQLite failed: %v", err)
	}

	reopened, err := Open(ctx, dst)
	if err != nil {
		t.Fatalf("reopen exported db: %v", err)
	}
	defer reopened.Close()

	// 1. 导出库必须包含根会话、多标签侧聊与子代理，并严格排除独立派生与无关会话。
	for _, wantID := range []string{root.ID, sidechat.ID, subagent.ID, sidechat2.ID} {
		if _, err := reopened.Get(ctx, wantID); err != nil {
			t.Fatalf("expected child %s in exported db: %v", wantID, err)
		}
	}
	for _, excludedID := range []string{spawned.ID, unrelated.ID} {
		if _, err := reopened.Get(ctx, excludedID); err == nil {
			t.Fatalf("non-child session %s must not be exported", excludedID)
		}
	}

	// 2. 侧聊子会话的记录、排队、原生 UI 状态、spend 与 trace_events 完整随树导出。
	sideRecs, err := reopened.Records(ctx, sidechat.ID)
	if err != nil || len(sideRecs) != 1 || sideRecs[0].Message.Text() != "侧聊已生成主会话交接任务卡" {
		t.Fatalf("exported sidechat records mismatch: %+v err=%v", sideRecs, err)
	}
	sideQueue, err := reopened.ListQueue(ctx, sidechat.ID)
	if err != nil || len(sideQueue) != 1 || sideQueue[0].ID != "q-side-1" {
		t.Fatalf("exported sidechat queue mismatch: %+v err=%v", sideQueue, err)
	}
	sideUI, err := reopened.LoadNativeUIStates(ctx, sidechat.ID)
	if err != nil || string(sideUI["seq:0:idx:0"]) != `{"expanded":true}` {
		t.Fatalf("exported sidechat native_ui_states mismatch: %+v err=%v", sideUI, err)
	}
	sideTraces, err := reopened.ListRawTraceEvents(ctx, sidechat.ID)
	if err != nil || len(sideTraces) != 1 || sideTraces[0].Summary != "sidechat trace" {
		t.Fatalf("exported sidechat trace_events mismatch: %+v err=%v", sideTraces, err)
	}
	side2Recs, err := reopened.Records(ctx, sidechat2.ID)
	if err != nil || len(side2Recs) != 1 || side2Recs[0].Message.Text() != "第二侧聊标签输出" {
		t.Fatalf("exported second sidechat records mismatch: %+v err=%v", side2Recs, err)
	}
}

func TestDecodeRecordsNormalizesHistoricalPlumeMCPToolNames(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, filepath.Join(t.TempDir(), "legacy.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer store.Close()

	s, err := store.CreateWithOptions(ctx, CreateOptions{Title: "历史兼容"})
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	if err := store.Append(ctx, s.ID, llm.Message{
		Role:      llm.RoleAssistant,
		Timestamp: 1000,
		Content: []llm.Content{
			{Type: "tool_use", ID: "c1", Name: "mcp__plume__task"},
			{Type: "tool_use", ID: "c2", Name: "mcp__plume_direct__spawn_session"},
			{Type: "tool_use", ID: "c3", Name: "mcp_plume_plume_side-chat__dispatch_task_2642be01"},
			{Type: "tool_use", ID: "c4", Name: "plume_side-chat__dispatch_task_2642be01"},
			{Type: "tool_use", ID: "c5", Name: "mcp__github__list_issues"},
		},
	}); err != nil {
		t.Fatalf("append assistant: %v", err)
	}
	if err := store.Append(ctx, s.ID, llm.Message{
		Role:      llm.RoleUser,
		Timestamp: 1010,
		Content: []llm.Content{
			{Type: "tool_result", ToolUseID: "c1", Name: "mcp__plume__task", Result: "ok"},
			{Type: "tool_result", ToolUseID: "c3", Name: "mcp_plume_plume_side-chat__dispatch_task_2642be01", Result: "ok"},
			{Type: "tool_result", ToolUseID: "c5", Name: "mcp__github__list_issues", Result: "[]"},
		},
	}); err != nil {
		t.Fatalf("append tool_result: %v", err)
	}

	recs, err := store.Records(ctx, s.ID)
	if err != nil || len(recs) != 2 {
		t.Fatalf("load records: len=%d err=%v", len(recs), err)
	}
	wantUse := []string{
		"plume.subagents/task",
		"plume.spawn-session/spawn_session",
		"plume.side-chat/dispatch_task",
		"plume.side-chat/dispatch_task",
		"mcp__github__list_issues",
	}
	for i, want := range wantUse {
		if got := recs[0].Message.Content[i].Name; got != want {
			t.Fatalf("tool_use[%d].Name = %q, want %q", i, got, want)
		}
	}
	wantRes := []string{
		"plume.subagents/task",
		"plume.side-chat/dispatch_task",
		"mcp__github__list_issues",
	}
	for i, want := range wantRes {
		if got := recs[1].Message.Content[i].Name; got != want {
			t.Fatalf("tool_result[%d].Name = %q, want %q", i, got, want)
		}
	}
}

func TestExportRedactionPreservesAttributionAndRecordMetadata(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	homeDir := "/home/alice"
	store, err := Open(ctx, filepath.Join(tmp, "sessions.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer store.Close()

	root, err := store.CreateWithOptions(ctx, CreateOptions{Title: "归因与元数据导出"})
	if err != nil {
		t.Fatalf("create root: %v", err)
	}
	if _, err := store.AppendRecord(ctx, root.ID, Record{
		Message: llm.Message{
			Role:      llm.RoleUser,
			Timestamp: 1000,
			Content:   []llm.Content{{Type: "text", Text: "选择方案 A，路径 " + homeDir + "/repo"}},
		},
		TurnContext: &RecordTurnContext{
			PanelContext:        "active file: " + homeDir + "/repo/main.go",
			PromptAppendContext: "extra rule",
			PromptAppendAt:      1001,
		},
		OutcomeReply: &RecordOutcomeReply{CardID: "card-9", OptionID: "opt-a"},
	}); err != nil {
		t.Fatalf("append user record: %v", err)
	}
	if _, err := store.AppendRecord(ctx, root.ID, Record{
		Message: llm.Message{
			Role:      llm.RoleAssistant,
			Timestamp: 1010,
			Content:   []llm.Content{{Type: "text", Text: "请确认方案"}},
		},
		InteractionCard: &RecordInteractionCard{
			CardID:   "card-9",
			Kind:     "choices",
			Question: "请选择 " + homeDir + "/repo 的策略",
			Options:  []RecordChoiceOption{{OptionID: "opt-a", Label: "方案A", Send: "选A", Recommended: true}},
		},
	}); err != nil {
		t.Fatalf("append assistant record: %v", err)
	}
	if _, stored, err := store.AppendTraceEvent(ctx, TraceEvent{
		SessionID: root.ID,
		At:        1020,
		Turn:      1,
		Source:    "request",
		Status:    "ok",
		Summary:   "step 1",
		Attribution: &TraceCacheAttribution{
			Cause:                 AttrCausePromptChanged,
			CacheMetricsAvailable: true,
			MissTokens:            128,
			SystemHash:            "abc123456789",
			FirstDivergedID:       "identity",
			FirstDivergedLayer:    SegmentLayerPersona,
			FirstDivergedCategory: SegmentCategoryPersona,
		},
	}); err != nil || !stored {
		t.Fatalf("append trace with attribution: stored=%v err=%v", stored, err)
	}

	dst := filepath.Join(tmp, "redacted.db")
	res, err := store.ExportSessionTreeSQLite(ctx, root.ID, dst, TreeExportOptions{Redact: true, HomeDir: homeDir})
	if err != nil {
		t.Fatalf("ExportSessionTreeSQLite: %v", err)
	}

	// 1. 导出快照 Timeline（经 decodeRawTraceRows）必须保留 Attribution。
	foundAttr := false
	for _, ev := range res.Sessions[0].Timeline {
		if ev.Source == "request" && ev.Attribution != nil &&
			ev.Attribution.Cause == AttrCausePromptChanged &&
			ev.Attribution.MissTokens == 128 &&
			ev.Attribution.FirstDivergedID == "identity" {
			foundAttr = true
			break
		}
	}
	if !foundAttr {
		t.Fatalf("导出快照 Timeline 丢失 TraceEvent.Attribution：%+v", res.Sessions[0].Timeline)
	}

	// 2. 脱敏后的导出库必须完整保留 TurnContext / InteractionCard / OutcomeReply 且已匿名化家目录。
	reopened, err := Open(ctx, dst)
	if err != nil {
		t.Fatalf("reopen redacted db: %v", err)
	}
	defer reopened.Close()

	recs, err := reopened.Records(ctx, root.ID)
	if err != nil || len(recs) != 2 {
		t.Fatalf("reopened records mismatch: len=%d err=%v", len(recs), err)
	}
	if recs[0].TurnContext == nil || strings.Contains(recs[0].TurnContext.PanelContext, homeDir) || !strings.Contains(recs[0].TurnContext.PanelContext, redact.HomePlaceholder) {
		t.Fatalf("脱敏导出未保留或未匿名化 TurnContext：%+v", recs[0].TurnContext)
	}
	if recs[0].OutcomeReply == nil || recs[0].OutcomeReply.CardID != "card-9" || recs[0].OutcomeReply.OptionID != "opt-a" {
		t.Fatalf("脱敏导出丢失 OutcomeReply：%+v", recs[0].OutcomeReply)
	}
	if recs[1].InteractionCard == nil || recs[1].InteractionCard.CardID != "card-9" || strings.Contains(recs[1].InteractionCard.Question, homeDir) {
		t.Fatalf("脱敏导出丢失或未匿名化 InteractionCard：%+v", recs[1].InteractionCard)
	}
}
