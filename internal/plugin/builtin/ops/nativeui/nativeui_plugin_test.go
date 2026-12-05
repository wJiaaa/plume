package nativeui

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"plume/internal/core/agent"
	toolsext "plume/internal/core/agent/tools/ext"
	"plume/internal/core/llm"
)

func TestHelpToolEmbeddedDocAndTopics(t *testing.T) {
	tool := NewHelpTool()
	if !tool.ReadOnly() || !tool.TopLevelOnly() {
		t.Fatal("ui_help must be ReadOnly and TopLevelOnly")
	}
	full := tool.Execute(context.Background(), nil, nil)
	if full.IsError || !strings.Contains(full.Content, "Max") && !strings.Contains(full.Content, "4000") {
		t.Fatalf("unexpected full ui_help content: %q", full.Content)
	}
	if !strings.Contains(full.Content, ":followup[") || !strings.Contains(full.Content, "<Slider") {
		t.Fatalf("ui_help doc missing followup or Slider syntax")
	}
	limits := tool.Execute(context.Background(), nil, json.RawMessage(`{"topic":"limits"}`))
	if !strings.Contains(limits.Content, "4000") || !strings.Contains(limits.Content, "500") {
		t.Fatalf("limits topic missing hard limits: %q", limits.Content)
	}
}

func TestDiagnosticStoreCap8AndBeforeModelCopyIsolation(t *testing.T) {
	ds := NewDiagnosticStore()
	for i := 0; i < 12; i++ {
		ds.Record("sess-1", fmt.Sprintf("blk-%d", i), fmt.Sprintf("err %d", i))
	}
	if got := ds.PeekCount("sess-1"); got != MaxDiagnosticsPerSession {
		t.Fatalf("diagnostic cap = %d, want %d", got, MaxDiagnosticsPerSession)
	}
	// 同一块相同错误去重不重复累加
	ds.Record("sess-1", "blk-11", "err 11")
	if got := ds.PeekCount("sess-1"); got != MaxDiagnosticsPerSession {
		t.Fatalf("duplicate diagnostic should be ignored, got %d", got)
	}

	hook := NewHook(ds)
	orig := []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "请重画表格"}}},
	}
	ctx := toolsext.WithSessionID(context.Background(), "sess-1")
	out := hook.BeforeModel(ctx, orig)

	// 1. 请求副本附加了最近 8 条诊断（blk-4..blk-11），不含已淘汰的 blk-0
	if len(out[0].Content) != 2 {
		t.Fatalf("expected diagnostics appended to user message copy, len=%d", len(out[0].Content))
	}
	diagText := out[0].Content[1].Text
	if !strings.Contains(diagText, "<native-ui-diagnostics>") || !strings.Contains(diagText, "blk-11") || strings.Contains(diagText, "blk-0") {
		t.Fatalf("unexpected diagnostic payload:\n%s", diagText)
	}
	// 2. 原历史转录切片必须 100% 未被修改（转录不可见！）
	if len(orig[0].Content) != 1 {
		t.Fatalf("original transcript history was mutated! len=%d", len(orig[0].Content))
	}
	// 3. 消费后清空，避免下轮重复附加
	if got := ds.PeekCount("sess-1"); got != 0 {
		t.Fatalf("diagnostics should be drained after BeforeModel, remaining=%d", got)
	}

	// 4. 静态提示词仅注入顶层会话，子会话跳过
	if secs := hook.PromptHook.StaticPromptSections(agent.PromptHookContext{IsChild: false}); len(secs) != 1 {
		t.Fatalf("expected 1 static prompt section for top-level session, got %d", len(secs))
	}
	if secs := hook.PromptHook.StaticPromptSections(agent.PromptHookContext{IsChild: true}); len(secs) != 0 {
		t.Fatalf("expected 0 prompt sections for child session, got %d", len(secs))
	}
}
