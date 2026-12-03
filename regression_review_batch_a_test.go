// regression_review_batch_a_test.go 覆盖批次 A 修复的崩溃、草稿同步、模态锁死与 Anthropic Provider 透传回归。
package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"plume/internal/llm"
)

func TestEmptyModelsThinkingMenuNoPanic(t *testing.T) {
	h := newHarness(t)
	h.app.models = nil
	h.app.modelIdx = 0
	h.app.thinkingMenuOpen = true

	if m := h.app.currentComposerModel(0); m.id != "" {
		t.Fatalf("空模型列表应返回零值 composerModel，实际 %+v", m)
	}
	h.tester.Frame()
	if h.app.thinkingMenuOpen {
		t.Fatal("空模型列表渲染思考菜单时应自动关闭 thinkingMenuOpen 防止越界")
	}
}

func TestSessionPopoutCloseDoesNotClobberMainDraft(t *testing.T) {
	h := newHarness(t)
	sid := "s-draft-guard"
	h.app.currentID = sid
	h.app.input = "主窗口正在写的草稿"
	h.app.attachments = []pendingAttachment{{name: "spec.png"}}
	h.app.quotes = []draftQuote{{id: "q1", text: "引用片段"}}

	// 模拟独立窗打开时捕获了旧空文本，且用户并未在独立窗内编辑，随后主窗写了新草稿、独立窗关闭。
	sw := &sessionPopoutWindow{
		sessionID:  sid,
		input:      "",
		inputDirty: false,
	}
	h.app.sessionWindows[sid] = sw
	h.app.closeSessionWindow(sid)
	if h.app.input != "主窗口正在写的草稿" {
		t.Fatalf("未编辑的独立窗关闭不应覆写主窗草稿，实际 %q", h.app.input)
	}

	// 一旦在独立窗确实编辑了文本，同步应保留主窗的附件与引用。
	sw.input = "独立窗修改后的草稿"
	sw.inputDirty = true
	h.app.syncSessionWindowDraft(sw)
	if h.app.input != "独立窗修改后的草稿" {
		t.Fatalf("独立窗编辑应同步到主窗，实际 %q", h.app.input)
	}
	d := h.app.drafts[sid]
	if len(d.attachments) != 1 || len(d.quotes) != 1 {
		t.Fatalf("独立窗同步草稿不应丢失主窗附件或引用：atts=%d quotes=%d", len(d.attachments), len(d.quotes))
	}
}

func TestClosedSettingsDoesNotLockMainModalBackdrop(t *testing.T) {
	h := newHarness(t)
	h.app.settingsOpen = false
	h.app.settingsModels.openFetchModal("custom", []string{"m1"})
	if h.app.hasModalBackdropOpen() {
		t.Fatal("设置页已关闭时，遗留的模型设置子弹窗不应锁死主窗口 hasModalBackdropOpen")
	}
	h.app.settingsOpen = true
	if !h.app.hasModalBackdropOpen() {
		t.Fatal("设置页打开且有子模态时 hasModalBackdropOpen 应为 true")
	}
}

func TestAnthropicProviderIDPropagated(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"usage\":{\"input_tokens\":10}}}\n\n")
		fmt.Fprint(w, "event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n")
		fmt.Fprint(w, "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"hi\"}}\n\n")
		fmt.Fprint(w, "event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"output_tokens\":2}}\n\n")
		fmt.Fprint(w, "event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
	}))
	defer srv.Close()

	c := llm.NewProviderClient(llm.ProviderConfig{
		ID:      "my-relay",
		API:     llm.APIAnthropicMessages,
		BaseURL: srv.URL,
		APIKey:  "sk-test",
	}, "claude-sonnet-4-5", 4096, srv.Client())
	msg, err := c.Stream(context.Background(), []llm.Message{{
		Role:    llm.RoleUser,
		Content: []llm.Content{{Type: "text", Text: "ping"}},
	}}, func(string) {})
	if err != nil {
		t.Fatalf("Anthropic 流请求失败: %v", err)
	}
	if msg.Provider != "my-relay" {
		t.Fatalf("Anthropic 自定义中转商应保留真实 Provider ID，got=%q want=%q", msg.Provider, "my-relay")
	}
}
