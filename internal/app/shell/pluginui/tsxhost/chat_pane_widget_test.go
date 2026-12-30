// chat_pane_widget_test.go 验证 <PlumeChatPane> 响应式 sessionId 绑定、单 paneID 精准释放、
// 跨切换延迟释放守卫、命名插槽与 PlumeHost.sendToChatPane/draftToChatPane 手势校验。
package tsxhost

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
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
      const ok = PlumeHost.sendToChatPane("sess-ops-1", "check disk usage")
      setStatus(ok ? "sent:ok" : "sent:false")
    } catch (e: any) {
      setStatus("sent:err:" + String(e?.message ?? e))
    }
  }
  return (
    <Column style={{ width: "fill", height: "fill", gap: 6 }}>
      <Text>{() => status()}</Text>
      <PlumeButton text="Diagnose" onClick={sendDiag} />
      <PlumeChatPane sessionId="sess-ops-1" placeholder="Ask ops..." claimApprovals />
    </Column>
  )
}
`
	uiDir, assets := writeStagedTSXFixture(t, map[string]string{"AssistantView.tsx": src})
	var built atomic.Int32
	var releasedPane atomic.Int32
	var releasedSurface atomic.Int32
	var gotBound, gotPrompt atomic.Value
	var lastPaneID atomic.Value

	ctrl := New(Host{
		Lifecycle: SurfaceLifecycleHost{
			StagedUIAssets: func(pluginID string) (string, string, []pluginapi.AssetDigest, bool) {
				return uiDir, "gen-1", assets, pluginID == "com.example.ops"
			},
			Locale: func() string { return "en" },
		},
		Chat: ChatEmbedHost{
			BuildChatPane: func(pluginID, _ string, opts ChatPaneOptions) {
				built.Add(1)
				gotBound.Store(pluginID + ":" + opts.SessionID)
				lastPaneID.Store(opts.PaneID)
				ui.Text("Embedded Chat Pane Ready")
			},
			SendChatPanePrompt: func(_, _, sessionID, text string) bool {
				gotPrompt.Store(sessionID + ":" + text)
				return true
			},
			ReleaseChatPane: func(_, _, paneID string) {
				if paneID != "" {
					releasedPane.Add(1)
				}
			},
			ReleaseChatSurface: func(_, _ string) {
				releasedSurface.Add(1)
			},
		},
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
		theme.Bind(pal, theme.AttachPointerCursor(ui.NewSignal(true)))
		ctrl.Render(spec, true)
	}, 640, 360)
	defer tt.Close()

	tt.Frame()
	if built.Load() == 0 || !tt.HasText("Embedded Chat Pane Ready") {
		t.Fatalf("expected PlumeChatPane rendered, built=%d texts=%q", built.Load(), tt.Texts())
	}
	if got, _ := gotBound.Load().(string); got != "com.example.ops:sess-ops-1" {
		t.Fatalf("unexpected BuildChatPane binding: %q", got)
	}
	if pid, _ := lastPaneID.Load().(string); pid == "" {
		t.Fatal("expected unique non-empty PaneID")
	}

	rec := ctrl.surfaces[spec.SurfaceID]
	if _, err := rec.bridge.SendToChatPane("sess-ops-1", "unauthorized"); err == nil || !strings.Contains(err.Error(), "user gesture required") {
		t.Fatalf("expected gesture rejection, got %v", err)
	}
	if _, err := rec.bridge.SendToChatPane("bad/session", "x"); err == nil {
		t.Fatal("expected invalid sessionId rejection")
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
	if got, _ := gotPrompt.Load().(string); got != "sess-ops-1:check disk usage" {
		t.Fatalf("unexpected sent prompt: %q", got)
	}

	ctrl.UnmountSurface(spec.SurfaceID, "page_closed")
	if releasedSurface.Load() == 0 {
		t.Fatal("expected ReleaseChatSurface called on UnmountSurface")
	}
}

func TestChatPaneWidgetDynamicSessionSlotsAndDeferredReleaseGuard(t *testing.T) {
	src := `
import { Column, Text, createSignal } from "mygo/ui"
import { PlumeButton, PlumeChatPane, PlumeChatSlot } from "mygo/go"

export default function DynamicAssistant() {
  const [sid, setSid] = createSignal("")
  const [lang, setLang] = createSignal("zh")
  return (
    <Column style={{ width: "fill", height: "fill", gap: 6 }}>
      <PlumeButton text="BindA" onClick={() => setSid("sess-a")} />
      <PlumeButton text="ClearThenBindB" onClick={() => { setSid(""); setSid("sess-b") }} />
      <PlumeButton text="SwitchLang" onClick={() => setLang("en")} />
      <PlumeChatPane
        sessionId={() => sid()}
        placeholder={() => (lang() === "en" ? "Ask ops..." : "向助手提问…")}
        model={() => "gpt-5"}
        modelTip="Pinned by workflow"
        noRequests
        waitingText={() => (lang() === "en" ? "Thinking..." : "处理中…")}
        emptySlot
        aboveComposer
      >
        <PlumeChatSlot name="empty">
          <Text>CustomEmptyBody</Text>
        </PlumeChatSlot>
        <PlumeChatSlot name="aboveComposer">
          <Text>AboveComposerBar</Text>
        </PlumeChatSlot>
      </PlumeChatPane>
    </Column>
  )
}
`
	uiDir, assets := writeStagedTSXFixture(t, map[string]string{"DynamicAssistant.tsx": src})
	var mu sync.Mutex
	var releasedPanes []string
	var lastOpts ChatPaneOptions

	ctrl := New(Host{
		Lifecycle: SurfaceLifecycleHost{
			StagedUIAssets: func(pluginID string) (string, string, []pluginapi.AssetDigest, bool) {
				return uiDir, "gen-1", assets, pluginID == "com.example.ops"
			},
			Locale: func() string { return "zh-Hans" },
		},
		Chat: ChatEmbedHost{
			BuildChatPane: func(_, _ string, opts ChatPaneOptions) {
				mu.Lock()
				lastOpts = opts
				mu.Unlock()
				ui.Column().Children(func() {
					ui.Text(opts.SessionID + "|" + opts.Placeholder + "|" + opts.ModelTip)
					if opts.WaitingText != nil {
						ui.Text("wait:" + opts.WaitingText())
					}
					if opts.EmptySlot != nil {
						opts.EmptySlot()
					}
					if opts.AboveComposerSlot != nil {
						opts.AboveComposerSlot()
					}
				})
			},
			ReleaseChatPane: func(_, _, paneID string) {
				mu.Lock()
				releasedPanes = append(releasedPanes, paneID)
				mu.Unlock()
			},
		},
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
		theme.Bind(pal, theme.AttachPointerCursor(ui.NewSignal(true)))
		ctrl.Render(spec, true)
	}, 640, 420)
	defer tt.Close()

	// 初始 sessionId 为空，挂载期通过 Post 释放一次且不构造窗格。
	tt.Frame()
	tt.Frame()
	if err := tt.Click("BindA"); err != nil {
		t.Fatalf("click BindA: %v", err)
	}
	tt.Frame()
	tt.Frame()

	if !tt.HasText("sess-a|向助手提问…|Pinned by workflow") {
		t.Fatalf("expected sess-a bound with dynamic placeholder and modelTip, texts=%q", tt.Texts())
	}
	if !tt.HasText("CustomEmptyBody") || !tt.HasText("AboveComposerBar") || !tt.HasText("wait:处理中…") {
		t.Fatalf("expected named PlumeChatSlot children and waitingText rendered, texts=%q", tt.Texts())
	}
	mu.Lock()
	snapOpts := lastOpts
	releasedBeforeSwitch := len(releasedPanes)
	mu.Unlock()
	if snapOpts.ClaimApprovals {
		t.Fatal("expected noRequests to disable ClaimApprovals")
	}
	if !snapOpts.ReadOnlyModelBadge || snapOpts.Model == nil || snapOpts.Model() != "gpt-5" {
		t.Fatalf("expected model lock props set, got badge=%v modelFn=%v", snapOpts.ReadOnlyModelBadge, snapOpts.Model != nil)
	}

	// 同帧清空再立刻绑定新会话 sess-b：延迟 Post 守卫不得反手释放刚绑定的 sess-b。
	if err := tt.Click("ClearThenBindB"); err != nil {
		t.Fatalf("click ClearThenBindB: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if !tt.HasText("sess-b|向助手提问…|Pinned by workflow") {
		t.Fatalf("expected sess-b bound after rapid rebind, texts=%q", tt.Texts())
	}
	mu.Lock()
	releasedAfterSwitch := len(releasedPanes)
	mu.Unlock()
	if releasedAfterSwitch != releasedBeforeSwitch {
		t.Fatalf("deferred Post(ReleaseChatPane) must not fire after rapid rebind to valid sess-b: before=%d after=%d", releasedBeforeSwitch, releasedAfterSwitch)
	}

	// 动态切换语言不应触发窗格释放。
	if err := tt.Click("SwitchLang"); err != nil {
		t.Fatalf("click SwitchLang: %v", err)
	}
	tt.Frame()
	if !tt.HasText("sess-b|Ask ops...|Pinned by workflow") || !tt.HasText("wait:Thinking...") {
		t.Fatalf("expected updated placeholder and waitingText, texts=%q", tt.Texts())
	}
	mu.Lock()
	releasedAfterLang := len(releasedPanes)
	mu.Unlock()
	if releasedAfterLang != releasedAfterSwitch {
		t.Fatalf("expected ReleaseChatPane not called on dynamic text change, before=%d after=%d", releasedAfterSwitch, releasedAfterLang)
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
			Interaction: InteractionHost{
				CopyText: func(_ context.Context, _, text string) error {
					copied = text
					return nil
				},
			},
			Chat: ChatEmbedHost{
				SendChatPanePrompt: func(_, _, _, _ string) bool { return false },
			},
		},
	}

	// 无手势时仍必须拒绝，且不能因返回 false 而凭空发放手势。
	if _, err := bridge.SendToChatPane("sess-ssh-1", "ctx"); err == nil {
		t.Fatal("expected gesture error without user interaction")
	}
	if err := bridge.CopyText(context.Background(), "ctx"); err == nil {
		t.Fatal("failed SendToChatPane without gesture must not grant gesture")
	}

	// 单次点击手势下 SendToChatPane 返回 false 时应归还手势，允许同次点击继续降级 copyText 一次。
	rec.markTrustedInput()
	ok, err := bridge.SendToChatPane("sess-ssh-1", "tail-output")
	if err != nil || ok {
		t.Fatalf("expected ok=false err=nil, got ok=%v err=%v", ok, err)
	}
	if err := bridge.CopyText(context.Background(), "tail-output"); err != nil {
		t.Fatalf("expected fallback CopyText to succeed using refunded gesture: %v", err)
	}
	if copied != "tail-output" {
		t.Fatalf("unexpected copied text %q", copied)
	}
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
      const ok = PlumeHost.draftToChatPane("sess-pr-42", "review PR #42")
      setStatus(ok ? "draft:ok" : "draft:false")
    } catch (e: any) {
      setStatus("draft:err:" + String(e?.message ?? e))
    }
  }
  return (
    <Column style={{ width: "fill", height: "fill", gap: 6 }}>
      <Text>{() => status()}</Text>
      <PlumeButton text="DraftReview" onClick={draftReview} />
      <PlumeChatPane sessionId="sess-pr-42" placeholder="Ask PR..." />
    </Column>
  )
}
`
	uiDir, assets := writeStagedTSXFixture(t, map[string]string{"ReviewAssistantView.tsx": src})
	var sendCalls atomic.Int32
	var gotDraft atomic.Value

	ctrl := New(Host{
		Lifecycle: SurfaceLifecycleHost{
			StagedUIAssets: func(pluginID string) (string, string, []pluginapi.AssetDigest, bool) {
				return uiDir, "gen-1", assets, pluginID == "com.example.pr"
			},
			Locale: func() string { return "en" },
		},
		Chat: ChatEmbedHost{
			BuildChatPane: func(_, _ string, _ ChatPaneOptions) {
				ui.Text("PR Chat Pane Ready")
			},
			SendChatPanePrompt: func(_, _, _, _ string) bool {
				sendCalls.Add(1)
				return true
			},
			DraftChatPanePrompt: func(_, _, sessionID, text string) bool {
				gotDraft.Store(sessionID + ":" + text)
				return true
			},
		},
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
		theme.Bind(pal, theme.AttachPointerCursor(ui.NewSignal(true)))
		ctrl.Render(spec, true)
	}, 640, 360)
	defer tt.Close()

	tt.Frame()
	rec := ctrl.surfaces[spec.SurfaceID]
	if _, err := rec.bridge.DraftToChatPane("sess-pr-42", "unauthorized"); err == nil || !strings.Contains(err.Error(), "user gesture required") {
		t.Fatalf("expected gesture rejection for DraftToChatPane, got %v", err)
	}
	if _, err := rec.bridge.DraftToChatPane("bad/sess", "x"); err == nil {
		t.Fatal("expected invalid sessionId rejection for DraftToChatPane")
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
	if got, _ := gotDraft.Load().(string); got != "sess-pr-42:review PR #42" {
		t.Fatalf("unexpected drafted prompt: %q", got)
	}

	// 单次点击手势下 DraftToChatPane 返回 false 时应归还手势，允许同次点击继续重试或降级。
	refundRec := &surfaceRecord{spec: MountSpec{PluginID: "com.example.pr", SurfaceID: "surf-draft-refund"}}
	var retryCalled bool
	refundBridge := &pluginHostBridge{
		rec: refundRec,
		host: &Host{
			Chat: ChatEmbedHost{
				DraftChatPanePrompt: func(_, _, _, _ string) bool {
					if !retryCalled {
						retryCalled = true
						return false
					}
					return true
				},
			},
		},
	}
	refundRec.markTrustedInput()
	if ok, err := refundBridge.DraftToChatPane("sess-pr-42", "prompt"); err != nil || ok {
		t.Fatalf("expected first DraftToChatPane ok=false err=nil, got ok=%v err=%v", ok, err)
	}
	if ok, err := refundBridge.DraftToChatPane("sess-pr-42", "prompt"); err != nil || !ok {
		t.Fatalf("expected retried DraftToChatPane with refunded gesture to succeed, got ok=%v err=%v", ok, err)
	}

	dts, err := GeneratePluginTypeDefs()
	if err != nil {
		t.Fatalf("GeneratePluginTypeDefs: %v", err)
	}
	for _, want := range []string{
		"draftToChatPane", "PlumeChatPane", "PlumeChatSlot", "PlumeRequests", "PlumeTurnTools",
		"PlumeModelSelect", "PlumeAttachmentStrip", "PlumeAttachments", "PlumeVirtualList",
	} {
		if !strings.Contains(dts, want) {
			t.Fatalf("expected GeneratePluginTypeDefs to export %q", want)
		}
	}
	for _, banned := range []string{"scopeKey", "PlumeSlot"} {
		if strings.Contains(dts, banned) {
			t.Fatalf("GeneratePluginTypeDefs must not export removed symbol %q", banned)
		}
	}
}
