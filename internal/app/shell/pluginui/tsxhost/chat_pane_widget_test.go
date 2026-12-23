// chat_pane_widget_test.go 验证 <PlumeChatPane> 渲染、卸载自动释放及 PlumeHost.sendToChatPane 的手势与命名空间校验。
package tsxhost

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"

	"plume/internal/ui/tokens/theme"
)

func TestChatPaneWidgetLifecycleAndSendGesture(t *testing.T) {
	src := `
import { Column, Text, createSignal } from "mygo/ui"
import { PlumeButton, PlumeChatPane, PlumeHost } from "mygo/go"

export default function AssistantView() {
  const [status, setStatus] = createSignal("idle")
  const sendDiag = () => {
    try {
      const ok = PlumeHost.sendToChatPane("ops", "check disk usage")
      setStatus(ok ? "sent:ok" : "sent:false")
    } catch (e: any) {
      setStatus("sent:err:" + String(e?.message ?? e))
    }
  }
  return (
    <Column style={{ width: "fill", height: "fill", gap: 6 }}>
      <Text>{() => status()}</Text>
      <PlumeButton text="Diagnose" onClick={sendDiag} />
      <PlumeChatPane scopeKey="ops" title="Ops AI" placeholder="Ask ops..." claimApprovals />
    </Column>
  )
}
`
	uiDir, assets := writeStagedTSXFixture(t, map[string]string{"AssistantView.tsx": src})
	var built atomic.Int32
	var released atomic.Int32
	var gotScope, gotPrompt atomic.Value

	ctrl := New(Host{
		StagedUIAssets: func(pluginID string) (string, string, []pluginapi.AssetDigest, bool) {
			return uiDir, "gen-1", assets, pluginID == "com.example.ops"
		},
		BuildChatPane: func(pluginID, surfaceID string, opts ChatPaneOptions) {
			built.Add(1)
			gotScope.Store(pluginID + ":" + opts.ScopeKey)
			ui.Text("Embedded Chat Pane Ready")
		},
		SendChatPanePrompt: func(_, _, scopeKey, text string) bool {
			gotPrompt.Store(scopeKey + ":" + text)
			return true
		},
		ReleaseChatPane: func(_, _ string) {
			released.Add(1)
		},
		Locale: func() string { return "en" },
	})
	defer ctrl.Close()

	spec := MountSpec{
		PluginID:       "com.example.ops",
		Origin:         "market",
		Generation:     "gen-1",
		SurfaceID:      "ext:com.example.ops:page",
		SlotID:         "page",
		SlotKind:       pluginapi.UISlotPage,
		UISlot:         uischema.SlotPage,
		Entry:          "ui/AssistantView.tsx",
		Title:          "Ops",
		InitialContext: json.RawMessage(`{}`),
	}

	tt := ui.NewTester(func() {
		pal := ui.NewMemo(func() theme.Palette { return theme.Compute(false, theme.AccentBlue, 0.5) })
		theme.Bind(pal)
		theme.BindPointerCursor(ui.NewSignal(true))
		theme.ApplyContext(pal.Peek())
		ctrl.Render(spec, true)
	}, 640, 360)
	defer tt.Close()

	tt.Frame()
	if built.Load() == 0 || !tt.HasText("Embedded Chat Pane Ready") {
		t.Fatalf("expected PlumeChatPane rendered, built=%d texts=%q", built.Load(), tt.Texts())
	}
	if got, _ := gotScope.Load().(string); got != "com.example.ops:ops" {
		t.Fatalf("unexpected BuildChatPane scope: %q", got)
	}

	rec := ctrl.surfaces[spec.SurfaceID]
	if _, err := rec.bridge.SendToChatPane("ops", "unauthorized"); err == nil || !strings.Contains(err.Error(), "user gesture required") {
		t.Fatalf("expected gesture rejection, got %v", err)
	}
	if _, err := rec.bridge.SendToChatPane("bad/scope", "x"); err == nil {
		t.Fatal("expected invalid scopeKey rejection")
	}

	if err := tt.Click("Diagnose"); err != nil {
		t.Fatalf("click Diagnose: %v", err)
	}
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if tt.HasText("sent:ok") {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !tt.HasText("sent:ok") {
		t.Fatalf("expected sent:ok after clicking Diagnose, texts=%q", tt.Texts())
	}
	if got, _ := gotPrompt.Load().(string); got != "ops:check disk usage" {
		t.Fatalf("unexpected sent prompt: %q", got)
	}

	ctrl.UnmountSurface(spec.SurfaceID, "page_closed")
	if released.Load() == 0 {
		t.Fatal("expected ReleaseChatPane called on UnmountSurface")
	}
}

func TestChatPaneWidgetDynamicTitleAndPlaceholder(t *testing.T) {
	src := `
import { Column, createSignal } from "mygo/ui"
import { PlumeButton, PlumeChatPane } from "mygo/go"

export default function DynamicAssistant() {
  const [lang, setLang] = createSignal("zh")
  return (
    <Column style={{ width: "fill", height: "fill", gap: 6 }}>
      <PlumeButton text="Switch" onClick={() => setLang("en")} />
      <PlumeChatPane
        scopeKey="ops"
        title={() => (lang() === "en" ? "Ops AI" : "运维助手")}
        placeholder={() => (lang() === "en" ? "Ask ops..." : "向运维助手提问…")}
      />
    </Column>
  )
}
`
	uiDir, assets := writeStagedTSXFixture(t, map[string]string{"DynamicAssistant.tsx": src})
	var released atomic.Int32
	var gotTitle, gotPlaceholder atomic.Value

	ctrl := New(Host{
		StagedUIAssets: func(pluginID string) (string, string, []pluginapi.AssetDigest, bool) {
			return uiDir, "gen-1", assets, pluginID == "com.example.ops"
		},
		BuildChatPane: func(_, _ string, opts ChatPaneOptions) {
			gotTitle.Store(opts.Title)
			gotPlaceholder.Store(opts.Placeholder)
			ui.Text(opts.Title + "|" + opts.Placeholder)
		},
		ReleaseChatPane: func(_, _ string) {
			released.Add(1)
		},
		Locale: func() string { return "zh-Hans" },
	})
	defer ctrl.Close()

	spec := MountSpec{
		PluginID:   "com.example.ops",
		Origin:     "market",
		Generation: "gen-1",
		SurfaceID:  "ext:com.example.ops:page",
		SlotID:     "page",
		SlotKind:   pluginapi.UISlotPage,
		UISlot:     uischema.SlotPage,
		Entry:      "ui/DynamicAssistant.tsx",
		Title:      "Ops",
	}

	tt := ui.NewTester(func() {
		pal := ui.NewMemo(func() theme.Palette { return theme.Compute(false, theme.AccentBlue, 0.5) })
		theme.Bind(pal)
		theme.BindPointerCursor(ui.NewSignal(true))
		theme.ApplyContext(pal.Peek())
		ctrl.Render(spec, true)
	}, 640, 360)
	defer tt.Close()

	tt.Frame()
	if got, _ := gotTitle.Load().(string); got != "运维助手" {
		t.Fatalf("expected initial dynamic title=运维助手, got %q", got)
	}
	if got, _ := gotPlaceholder.Load().(string); got != "向运维助手提问…" {
		t.Fatalf("expected initial dynamic placeholder=向运维助手提问…, got %q", got)
	}
	if err := tt.Click("Switch"); err != nil {
		t.Fatalf("click Switch: %v", err)
	}
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if tt.HasText("Ops AI|Ask ops...") {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !tt.HasText("Ops AI|Ask ops...") {
		t.Fatalf("expected updated dynamic title/placeholder, texts=%q", tt.Texts())
	}
	if released.Load() != 0 {
		t.Fatalf("expected ReleaseChatPane NOT called on dynamic text change, got %d", released.Load())
	}
}

func TestSendToChatPaneRefundsGestureWhenDeliveryReturnsFalse(t *testing.T) {
	rec := &surfaceRecord{
		spec: MountSpec{PluginID: "com.plumeai.ssh", SurfaceID: "surf-refund"},
	}
	var copied string
	bridge := &pluginHostBridge{
		rec: rec,
		host: &Host{
			SendChatPanePrompt: func(_, _, _, _ string) bool { return false },
			CopyText: func(_ context.Context, _, text string) error {
				copied = text
				return nil
			},
		},
	}

	// 无手势时仍必须拒绝，且不能因返回 false 而凭空发放手势。
	if _, err := bridge.SendToChatPane("ssh-ops", "ctx"); err == nil {
		t.Fatal("expected gesture error without user interaction")
	}
	if err := bridge.CopyText(context.Background(), "ctx"); err == nil {
		t.Fatal("failed SendToChatPane without gesture must not grant gesture")
	}

	// 单次点击手势下 SendToChatPane 返回 false 时应归还手势，允许同次点击继续降级 copyText 一次。
	rec.markTrustedInput()
	ok, err := bridge.SendToChatPane("ssh-ops", "tail-output")
	if err != nil || ok {
		t.Fatalf("expected ok=false err=nil, got ok=%v err=%v", ok, err)
	}
	if err := bridge.CopyText(context.Background(), "tail-output"); err != nil {
		t.Fatalf("expected fallback CopyText to succeed using refunded gesture: %v", err)
	}
	if copied != "tail-output" {
		t.Fatalf("unexpected copied text %q", copied)
	}
	// 归还的手势已被 copyText 消耗，不能再次复用。
	if err := bridge.CopyText(context.Background(), "second"); err == nil {
		t.Fatal("expected second CopyText after consumed refunded gesture to fail")
	}
}

func TestDraftToChatPaneWidgetGestureRefundAndTypeDefs(t *testing.T) {
	src := `
import { Column, Text, createSignal } from "mygo/ui"
import { PlumeButton, PlumeChatPane, PlumeHost } from "mygo/go"

export default function ReviewAssistantView() {
  const [status, setStatus] = createSignal("idle")
  const draftReview = () => {
    try {
      const ok = PlumeHost.draftToChatPane("pr-review", "review PR #42")
      setStatus(ok ? "draft:ok" : "draft:false")
    } catch (e: any) {
      setStatus("draft:err:" + String(e?.message ?? e))
    }
  }
  return (
    <Column style={{ width: "fill", height: "fill", gap: 6 }}>
      <Text>{() => status()}</Text>
      <PlumeButton text="DraftReview" onClick={draftReview} />
      <PlumeChatPane scopeKey="pr-review" title="PR AI" placeholder="Ask PR..." />
    </Column>
  )
}
`
	uiDir, assets := writeStagedTSXFixture(t, map[string]string{"ReviewAssistantView.tsx": src})
	var sendCalls atomic.Int32
	var gotDraft atomic.Value

	ctrl := New(Host{
		StagedUIAssets: func(pluginID string) (string, string, []pluginapi.AssetDigest, bool) {
			return uiDir, "gen-1", assets, pluginID == "com.example.pr"
		},
		BuildChatPane: func(_, _ string, _ ChatPaneOptions) {
			ui.Text("PR Chat Pane Ready")
		},
		SendChatPanePrompt: func(_, _, _, _ string) bool {
			sendCalls.Add(1)
			return true
		},
		DraftChatPanePrompt: func(_, _, scopeKey, text string) bool {
			gotDraft.Store(scopeKey + ":" + text)
			return true
		},
		Locale: func() string { return "en" },
	})
	defer ctrl.Close()

	spec := MountSpec{
		PluginID:       "com.example.pr",
		Origin:         "market",
		Generation:     "gen-1",
		SurfaceID:      "ext:com.example.pr:page",
		SlotID:         "page",
		SlotKind:       pluginapi.UISlotPage,
		UISlot:         uischema.SlotPage,
		Entry:          "ui/ReviewAssistantView.tsx",
		Title:          "PR",
		InitialContext: json.RawMessage(`{}`),
	}

	tt := ui.NewTester(func() {
		pal := ui.NewMemo(func() theme.Palette { return theme.Compute(false, theme.AccentBlue, 0.5) })
		theme.Bind(pal)
		theme.BindPointerCursor(ui.NewSignal(true))
		theme.ApplyContext(pal.Peek())
		ctrl.Render(spec, true)
	}, 640, 360)
	defer tt.Close()

	tt.Frame()
	rec := ctrl.surfaces[spec.SurfaceID]
	if _, err := rec.bridge.DraftToChatPane("pr-review", "unauthorized"); err == nil || !strings.Contains(err.Error(), "user gesture required") {
		t.Fatalf("expected gesture rejection for DraftToChatPane, got %v", err)
	}
	if _, err := rec.bridge.DraftToChatPane("bad/scope", "x"); err == nil {
		t.Fatal("expected invalid scopeKey rejection for DraftToChatPane")
	}

	if err := tt.Click("DraftReview"); err != nil {
		t.Fatalf("click DraftReview: %v", err)
	}
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if tt.HasText("draft:ok") {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !tt.HasText("draft:ok") {
		t.Fatalf("expected draft:ok after clicking DraftReview, texts=%q", tt.Texts())
	}
	if sendCalls.Load() != 0 {
		t.Fatalf("DraftToChatPane must not invoke SendChatPanePrompt, got %d calls", sendCalls.Load())
	}
	if got, _ := gotDraft.Load().(string); got != "pr-review:review PR #42" {
		t.Fatalf("unexpected drafted prompt: %q", got)
	}

	// 单次点击手势下 DraftToChatPane 返回 false 时应归还手势，允许同次点击继续重试或降级。
	refundRec := &surfaceRecord{spec: MountSpec{PluginID: "com.example.pr", SurfaceID: "surf-draft-refund"}}
	var retryCalled bool
	refundBridge := &pluginHostBridge{
		rec: refundRec,
		host: &Host{
			DraftChatPanePrompt: func(_, _, _, _ string) bool {
				if !retryCalled {
					retryCalled = true
					return false
				}
				return true
			},
		},
	}
	refundRec.markTrustedInput()
	if ok, err := refundBridge.DraftToChatPane("pr-review", "prompt"); err != nil || ok {
		t.Fatalf("expected first DraftToChatPane ok=false err=nil, got ok=%v err=%v", ok, err)
	}
	if ok, err := refundBridge.DraftToChatPane("pr-review", "prompt"); err != nil || !ok {
		t.Fatalf("expected retried DraftToChatPane with refunded gesture to succeed, got ok=%v err=%v", ok, err)
	}

	dts, err := GeneratePluginTypeDefs()
	if err != nil {
		t.Fatalf("GeneratePluginTypeDefs: %v", err)
	}
	if !strings.Contains(dts, "draftToChatPane") {
		t.Fatalf("expected GeneratePluginTypeDefs to export draftToChatPane, got:\n%s", dts)
	}
}
