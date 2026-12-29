// draft_test.go 验证生成中只占一行且零视口零 RPC，以及检查过程和没能发布的网页不在对话里留下任何内容。
package preview

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/infra/locales"
	"plume/internal/ui/engines/pluginsurface"
)

func TestBuildCardStreamingDraftZeroViewportAndZeroRPC(t *testing.T) {
	viewportCalls := 0
	rpcCalls := 0

	view := pluginsurface.View{
		PluginID:  "plume.preview",
		SlotID:    "preview-card",
		SurfaceID: "ext:plume.preview:preview-card:call-stream",
		SessionID: "sess-stream",
		PaneID:    "main",
		InitialContext: mustJSON(t, map[string]any{
			"paneId":    "main",
			"sessionId": "sess-stream",
			"callId":    "call-stream",
			"toolName":  "preview",
			"partial":   `{"title":"Live Plot","html":"<script>evil()</script><style>.x{color:red}</style><h2>Draft Chart</h2><script>unclosed()`,
			"pending":   true,
			"done":      false,
		}),
		Call: func(_ string, _ json.RawMessage, _ func(json.RawMessage, error)) {
			rpcCalls++
		},
	}
	deps := Deps{
		BuildViewport: func(_ string) { viewportCalls++ },
	}

	tt, _ := newThemedTester(600, 400, false, func() {
		BuildCard(view, deps)
	})
	tt.Frame()
	assertCleanReactive(t, tt)

	if viewportCalls != 0 {
		t.Fatalf("流式草稿阶段严禁挂载任何网页视口实例，实际调用 %d 次", viewportCalls)
	}
	if rpcCalls != 0 {
		t.Fatalf("流式草稿阶段不应发起 web_surface RPC，实际调用 %d 次", rpcCalls)
	}

	want := locales.In("zh-Hans").RichUiStreaming()
	if got := strings.Join(tt.Texts(), "|"); got != want {
		t.Fatalf("生成中只应显示一行 %q，不露标题、源码或徽标，实际=%q", want, got)
	}
	tt.SetLocale("en")
	tt.Frame()
	assertCleanReactive(t, tt)
	if got, want := strings.Join(tt.Texts(), "|"), locales.In("en").RichUiStreaming(); got != want {
		t.Fatalf("切英文后应显示 %q，实际=%q", want, got)
	}
}

func TestBuildCardHidesChecksAndUnpublishedPages(t *testing.T) {
	viewportCalls := 0
	rpcCalls := 0
	deps := Deps{
		BuildViewport: func(_ string) { viewportCalls++ },
	}
	rpc := newMockPreviewRPC(pluginapi.WebSurfaceStateResponse{Mode: "preview"})

	checkPassView := pluginsurface.View{
		PluginID: "plume.preview", SlotID: "preview-card", SessionID: "sess-chk", PaneID: "main",
		InitialContext: mustJSON(t, map[string]any{
			"callId": "call-chk-ok", "done": true,
			"details": map[string]any{
				"snapshotId": "snap-chk-1",
				"title":      "Check Passed Widget",
				"check":      true,
				"checkedOk":  true,
			},
		}),
		Call: func(m string, a json.RawMessage, d func(json.RawMessage, error)) {
			rpcCalls++
			rpc.call(m, a, d)
		},
	}

	checkFailView := pluginsurface.View{
		PluginID: "plume.preview", SlotID: "preview-card", SessionID: "sess-chk", PaneID: "main",
		InitialContext: mustJSON(t, map[string]any{
			"callId": "call-chk-fail", "done": true, "isError": true,
			"details": map[string]any{
				"snapshotId":    "snap-chk-2",
				"title":         "Broken Widget",
				"check":         true,
				"checkedOk":     false,
				"exceptions":    []string{"ReferenceError: x is not defined", "TypeError: null"},
				"consoleErrors": []string{"err-3", "err-4", "err-5-should-truncate"},
			},
		}),
		Call: func(m string, a json.RawMessage, d func(json.RawMessage, error)) {
			rpcCalls++
			rpc.call(m, a, d)
		},
	}

	fallbackView := pluginsurface.View{
		PluginID: "plume.preview", SlotID: "preview-card", SessionID: "sess-chk", PaneID: "main",
		InitialContext: mustJSON(t, map[string]any{
			"callId":  "call-fb",
			"done":    true,
			"isError": true,
			"summary": "Blocked publish: unchecked snapshot",
			"details": map[string]any{
				"title": "Blocked Preview",
			},
		}),
	}

	tt, _ := newThemedTester(620, 520, false, func() {
		BuildCard(checkPassView, deps)
		BuildCard(checkFailView, deps)
		BuildCard(fallbackView, deps)
	})
	tt.Frame()
	assertCleanReactive(t, tt)

	if viewportCalls != 0 || rpcCalls != 0 {
		t.Fatalf("预检卡与错误回退卡不得挂载视口或发起 RPC：vp=%d rpc=%d", viewportCalls, rpcCalls)
	}

	if texts := tt.Texts(); len(texts) != 0 {
		t.Fatalf("检查结果与失败原因只给模型看，对话里不应出现任何文字：%v", texts)
	}
}
