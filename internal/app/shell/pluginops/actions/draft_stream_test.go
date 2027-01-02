package actions

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/wJiaaa/plume/pkg/uischema"

	"plume/internal/app/state"
)

func TestHostStreamingDraftLifecycleAndOwnership(t *testing.T) {
	app, rt, drain := newTestAppWithSerialUI(t, "")
	type call struct {
		target state.DraftTarget
		mode   string
		text   string
	}
	var calls []call
	h := New(Deps{
		App: app,
		RT:  rt,
		ApplyStreamingDraft: func(target state.DraftTarget, mode, text string) bool {
			calls = append(calls, call{target: target, mode: mode, text: text})
			return true
		},
	})
	defer h.Close()

	// 1. preview_begin 签发 streamToken
	raw, err := h.Handle(context.Background(), "ext.voice", uischema.HostAction{
		Kind:         uischema.HostActionDraftInSession,
		Target:       "sess-1",
		GestureToken: "g-1",
		Payload:      map[string]any{"mode": "preview_begin"},
	})
	if err != nil {
		t.Fatalf("preview_begin failed: %v", err)
	}
	var beginRes map[string]any
	if err := json.Unmarshal(raw, &beginRes); err != nil {
		t.Fatalf("decode begin result: %v", err)
	}
	token, _ := beginRes["streamToken"].(string)
	if token == "" {
		t.Fatalf("preview_begin must issue streamToken, got %v", beginRes)
	}

	// 2. 其他插件冒用该 streamToken 必须被拒绝
	if _, err := h.Handle(context.Background(), "ext.other", uischema.HostAction{
		Kind:    uischema.HostActionDraftInSession,
		Payload: map[string]any{"mode": "preview_update", "streamToken": token, "text": "hijack"},
	}); err == nil {
		t.Fatal("跨插件使用 streamToken 必须被拒绝")
	}

	// 3. 合法归属插件持续更新与定稿（保留原始空白）
	if _, err := h.Handle(context.Background(), "ext.voice", uischema.HostAction{
		Kind:    uischema.HostActionDraftInSession,
		Payload: map[string]any{"mode": "preview_update", "streamToken": token, "text": "hello "},
	}); err != nil {
		t.Fatalf("preview_update failed: %v", err)
	}
	if _, err := h.Handle(context.Background(), "ext.voice", uischema.HostAction{
		Kind:    uischema.HostActionDraftInSession,
		Payload: map[string]any{"mode": "preview_commit", "streamToken": token, "text": "hello world!"},
	}); err != nil {
		t.Fatalf("preview_commit failed: %v", err)
	}

	// 4. 定稿后 streamToken 必须立即作废，不可重复使用
	if _, err := h.Handle(context.Background(), "ext.voice", uischema.HostAction{
		Kind:    uischema.HostActionDraftInSession,
		Payload: map[string]any{"mode": "preview_update", "streamToken": token, "text": "stale"},
	}); err == nil {
		t.Fatal("preview_commit 后 streamToken 应失效")
	}

	// 5. 插件停用时自动取消其未闭合流式草稿
	raw2, err := h.Handle(context.Background(), "ext.voice", uischema.HostAction{
		Kind:         uischema.HostActionDraftInSession,
		Target:       "sess-1",
		GestureToken: "g-2",
		Payload:      map[string]any{"mode": "preview_begin"},
	})
	if err != nil {
		t.Fatalf("second preview_begin failed: %v", err)
	}
	var beginRes2 map[string]any
	_ = json.Unmarshal(raw2, &beginRes2)
	tok2, _ := beginRes2["streamToken"].(string)

	h.ClosePluginDraftStreams("ext.voice")
	drain.Run(func() {})

	if _, err := h.Handle(context.Background(), "ext.voice", uischema.HostAction{
		Kind:    uischema.HostActionDraftInSession,
		Payload: map[string]any{"mode": "preview_update", "streamToken": tok2, "text": "after disable"},
	}); err == nil {
		t.Fatal("ClosePluginDraftStreams 后令牌应失效")
	}
	if len(calls) != 5 || calls[1].text != "hello " || calls[2].mode != "preview_commit" || calls[4].mode != "preview_cancel" {
		t.Fatalf("流式草稿回调序列不符: %+v", calls)
	}
}
