// tsx_host_lifecycle_test.go 验证外部 TSX 槽位与 pluginui.Manager 的完整闭环：
// 面板关闭守卫（panel.beforeClose + closeConfirmed）、request_card 裁决与防跨请求拦截、
// CleanupPlugin(cutoffMountSeq) 快切围栏，以及 TSX 手势限频与卸载吊销。
package pluginui

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"

	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/infra/locales"
	"plume/internal/ui/engines/pluginsurface"
	"plume/internal/ui/tokens/markdownstyle"
	"plume/internal/ui/tokens/theme"
)

func stageTSXSourceFixture(t *testing.T, rt *fakeRuntime, pluginID, gen, entryName, src string) {
	t.Helper()
	uiDir := filepath.Join(t.TempDir(), "ui")
	if err := os.MkdirAll(uiDir, 0o755); err != nil {
		t.Fatalf("mkdir ui: %v", err)
	}
	raw := []byte(src)
	if err := os.WriteFile(filepath.Join(uiDir, entryName), raw, 0o600); err != nil {
		t.Fatalf("write %s: %v", entryName, err)
	}
	sum := sha256.Sum256(raw)
	rt.mu.Lock()
	rt.staged[pluginID] = stagedFixture{
		dir: uiDir,
		gen: gen,
		assets: []pluginapi.AssetDigest{
			{Path: "ui/" + entryName, SHA256: hex.EncodeToString(sum[:]), Size: int64(len(raw))},
		},
	}
	rt.mu.Unlock()
}

func TestTSXPanelBeforeCloseGuardAndCleanupCutoffFence(t *testing.T) {
	mgr, rt, _ := newTestHarness(t)
	var beforeClosePhase atomic.Value
	var confirmedCount atomic.Int32
	rt.mountFn = func(_ context.Context, _ string, _ pluginapi.UIMountRequest) (json.RawMessage, string, error) {
		return nil, "inst-gen-1", nil
	}
	rt.rpcFn = func(_ string, req pluginapi.UIRPCRequest) (pluginapi.UIRPCResponse, error) {
		if req.Method == "panel.beforeClose" {
			var body map[string]any
			_ = json.Unmarshal(req.Args, &body)
			phase, _ := body["phase"].(string)
			beforeClosePhase.Store(phase)
			if phase == "check" {
				return pluginapi.UIRPCResponse{
					Result: json.RawMessage(`{"preventClose":true,"title":"Unsaved TSX","message":"Discard?","confirmLabel":"Confirm Close"}`),
				}, nil
			}
			confirmedCount.Add(1)
			return pluginapi.UIRPCResponse{Result: json.RawMessage(`{"ok":true}`)}, nil
		}
		return pluginapi.UIRPCResponse{Result: json.RawMessage(`{}`)}, nil
	}

	const pluginID = "com.acme.tsx-guard"
	src := `
import { Column, Text, createSignal } from "mygo/ui"
import { onEvent } from "mygo/go"
export default function Panel() {
  const [closedEv, setClosedEv] = createSignal("open")
  onEvent("closeConfirmed", () => setClosedEv("confirmed"))
  return <Column><Text>{() => closedEv()}</Text></Column>
}
`
	stageTSXSourceFixture(t, rt, pluginID, "gen-1", "Panel.tsx", src)
	panelKey := externalSlotKey(pluginID, "main")
	catalog := []ExternalSlotEntry{
		{
			PluginID: pluginID, DisplayName: "TSX Guard", Generation: "gen-1", Origin: "local",
			Slot: pluginapi.UISlotDecl{
				Kind: pluginapi.UISlotPanel, ID: "main", Title: "TSX Guard",
				Presentation: pluginapi.PresentationTSX, Entry: "ui/Panel.tsx", MultiInstance: true,
			},
		},
	}
	adapter := NewExternalUIAdapter(ExternalUIAdapterConfig{
		Manager:   mgr,
		Surfaces:  pluginsurface.NewState(nil),
		CatalogFn: func() []ExternalSlotEntry { return catalog },
	})
	defer adapter.CloseTSXHost()

	showTab2 := ui.NewSignal(false)
	tt := ui.NewTester(func() {
		pal := ui.NewMemo(func() theme.Palette { return theme.Compute(false, theme.AccentBlue, 0.5) })
		theme.Bind(pal)
		markdownstyle.Bind(markdownstyle.StaticReader(markdownstyle.DefaultProfile()))
		theme.ApplyContext(pal.Peek())
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			adapter.BuildPanelBody(locales.Messages{}, stateplugins.PanelBodyReq{Kind: panelKey, TabID: 1, Shown: true})
			ui.Show(showTab2.Get, func() {
				adapter.BuildPanelBody(locales.Messages{}, stateplugins.PanelBodyReq{Kind: panelKey, TabID: 2, Shown: true})
			})
			adapter.BuildPanelTabOverlay(locales.Messages{})
		})
	}, 640, 480)
	defer tt.Close()

	// 等待后台 MountUI 完成。
	tab1SID := panelSurfaceID(panelKey, 1, true)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if _, gen, _, _, ok := mgr.ActiveSurfaceIdentity(tab1SID); ok && gen == "inst-gen-1" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	// 1. InterceptClosePanelTab 必须拦截 TSX 面板关闭并触发 panel.beforeClose。
	var closeCallbackCount atomic.Int32
	if !adapter.InterceptClosePanelTab(1, panelKey, func() { closeCallbackCount.Add(1) }) {
		t.Fatal("InterceptClosePanelTab must intercept TSX panel with preventClose=true")
	}
	if got, _ := beforeClosePhase.Load().(string); got != "check" {
		t.Fatalf("expected panel.beforeClose check phase, got %q", got)
	}
	tt.Frame()
	if !tt.HasText("Unsaved TSX") {
		t.Fatalf("expected close confirmation overlay for TSX panel; texts=%q", tt.Texts())
	}

	// 确认关闭后应触发 confirm RPC、向 TSX 推送 closeConfirmed 并回调 confirmClose。
	if err := tt.Click("Confirm Close"); err != nil {
		t.Fatalf("click close confirm: %v", err)
	}
	waitForTestText(t, tt, "confirmed")
	if confirmedCount.Load() != 1 || closeCallbackCount.Load() != 1 {
		t.Fatalf("expected confirm RPC=1 and confirmClose=1, got %d/%d", confirmedCount.Load(), closeCallbackCount.Load())
	}

	// 2. 快切代际围栏：采样 tab1 的 cutoff 后新开 tab2，CleanupPlugin(cutoff) 只清 tab1 不误杀 tab2。
	cutoff := mgr.CurrentMountSeq()
	showTab2.Set(true)
	tt.Frame()
	tab2SID := panelSurfaceID(panelKey, 2, true)
	if !adapter.IsAnyPluginSurfaceAlive(pluginID, "gen-1", tab2SID) {
		t.Fatalf("expected tab2 TSX surface %q alive", tab2SID)
	}
	if clearedAll := adapter.CleanupPlugin(pluginID, cutoff); clearedAll {
		t.Fatal("CleanupPlugin(cutoff) must return false while newer TSX tab2 survives")
	}
	if adapter.IsAnyPluginSurfaceAlive(pluginID, "gen-1", tab1SID) {
		t.Fatalf("old TSX surface %q <= cutoff must be unmounted", tab1SID)
	}
	if !adapter.IsAnyPluginSurfaceAlive(pluginID, "gen-1", tab2SID) {
		t.Fatalf("newer TSX surface %q > cutoff must survive", tab2SID)
	}
	if clearedAll := adapter.CleanupPlugin(pluginID, UnmountAllMountSeq); !clearedAll {
		t.Fatal("unbounded CleanupPlugin must clear remaining TSX surfaces")
	}
	if adapter.IsAnyPluginSurfaceAlive(pluginID, "gen-1", tab2SID) {
		t.Fatalf("tab2 %q must be unmounted after unbounded CleanupPlugin", tab2SID)
	}
}

func TestTSXRequestCardResolveAndGestureRevocation(t *testing.T) {
	mgr, rt, _ := newTestHarness(t)
	var resolvedReqID, resolvedDecision, resolvedPayload atomic.Value
	mgr.cfg.ResolveRequestFn = func(_ context.Context, _, _, reqID, decision string, payload json.RawMessage) (json.RawMessage, error) {
		resolvedReqID.Store(reqID)
		resolvedDecision.Store(decision)
		resolvedPayload.Store(string(payload))
		return json.RawMessage(`{"accepted":true}`), nil
	}
	rt.mountFn = func(_ context.Context, _ string, _ pluginapi.UIMountRequest) (json.RawMessage, string, error) {
		return nil, "inst-req-1", nil
	}

	const pluginID = "com.acme.tsx-req"
	src := `
import { Column, Text, createSignal } from "mygo/ui"
import { PlumeHost, PlumeButton } from "mygo/go"
export default function ReqCard() {
  const [state, setState] = createSignal("waiting")
  const approve = async () => {
    const res = await PlumeHost.resolveRequest("req-99", "answer", { choice: "allow" })
    setState("resolved:" + String(res?.accepted))
  }
  const spoofOther = async () => {
    try {
      await PlumeHost.resolveRequest("req-other", "answer", {})
      setState("spoof-allowed")
    } catch {
      setState("spoof-blocked")
    }
  }
  return (
    <Column style={{ width: "fill", gap: 4 }}>
      <Text>{() => state()}</Text>
      <PlumeButton text="ApproveReq" onClick={() => { void approve() }} />
      <PlumeButton text="SpoofReq" onClick={() => { void spoofOther() }} />
    </Column>
  )
}
`
	stageTSXSourceFixture(t, rt, pluginID, "gen-1", "ReqCard.tsx", src)
	catalog := []ExternalSlotEntry{
		{
			PluginID: pluginID, DisplayName: "TSX Req", Generation: "gen-1", Origin: "local",
			Slot: pluginapi.UISlotDecl{
				Kind: pluginapi.UISlotRequestCard, ID: "ask", Title: "Ask Card",
				Presentation: pluginapi.PresentationTSX, Entry: "ui/ReqCard.tsx",
				Tools: []string{"approval"},
			},
		},
	}
	adapter := NewExternalUIAdapter(ExternalUIAdapterConfig{
		Manager:   mgr,
		Surfaces:  pluginsurface.NewState(nil),
		CatalogFn: func() []ExternalSlotEntry { return catalog },
	})
	defer adapter.CloseTSXHost()

	tt := ui.NewTester(func() {
		pal := ui.NewMemo(func() theme.Palette { return theme.Compute(false, theme.AccentBlue, 0.5) })
		theme.Bind(pal)
		theme.ApplyContext(pal.Peek())
		adapter.BuildRequestCard(stateplugins.RequestCardReq{
			SessionID: "sess-1", RequestID: "req-99", Kind: "approval", ToolName: "approval", Title: "Approve",
		})
	}, 520, 300)
	defer tt.Close()

	// 跨请求裁决必须被拦截。
	if err := tt.Click("SpoofReq"); err != nil {
		t.Fatalf("click SpoofReq: %v", err)
	}
	waitForTestText(t, tt, "spoof-blocked")

	// 绑定请求的合法点击裁决应打通 ResolveRequestFn。
	if err := tt.Click("ApproveReq"); err != nil {
		t.Fatalf("click ApproveReq: %v", err)
	}
	waitForTestText(t, tt, "resolved:true")
	if gotID, _ := resolvedReqID.Load().(string); gotID != "req-99" {
		t.Fatalf("unexpected resolved reqID %q", gotID)
	}
	if gotDec, _ := resolvedDecision.Load().(string); gotDec != "answer" {
		t.Fatalf("unexpected resolved decision %q", gotDec)
	}
	if gotPay, _ := resolvedPayload.Load().(string); !strings.Contains(gotPay, `"choice":"allow"`) {
		t.Fatalf("unexpected resolved payload %q", gotPay)
	}

	// 验证 TSX 手势令牌绑定 mountSeq、卸载即吊销、且受 20 次/10s 限频保护。
	reqSID := externalSlotKey(pluginID, "ask") + ":req-99"
	_, instGen, mountSeq, _, ok := mgr.ActiveSurfaceIdentity(reqSID)
	if !ok || mountSeq == 0 {
		t.Fatalf("expected active TSX request_card identity, ok=%v seq=%d", ok, mountSeq)
	}
	tokValid, err := mgr.IssueTSXGesture(pluginID, instGen, reqSID, mountSeq, "req.act", "")
	if err != nil {
		t.Fatalf("IssueTSXGesture failed: %v", err)
	}
	if !mgr.VerifyHostActionGesture(pluginID, instGen, reqSID, string(uischema.HostActionOpenPanel), "panel", tokValid) {
		t.Fatal("VerifyHostActionGesture rejected valid TSX gesture")
	}
	if mgr.VerifyHostActionGesture(pluginID, instGen, reqSID, string(uischema.HostActionOpenPanel), "panel", tokValid) {
		t.Fatal("VerifyHostActionGesture must reject replayed TSX gesture")
	}

	tokRevoked, err := mgr.IssueTSXGesture(pluginID, instGen, reqSID, mountSeq, "req.act", "")
	if err != nil {
		t.Fatalf("second IssueTSXGesture failed: %v", err)
	}
	// 限频测试：继续签发直至触顶 20 次应返回 CodeQuotaExceeded。
	var quotaErr error
	for i := 0; i < maxGesturesPerWindow; i++ {
		if _, gErr := mgr.IssueTSXGesture(pluginID, instGen, reqSID, mountSeq, "req.act", ""); gErr != nil {
			quotaErr = gErr
			break
		}
	}
	var apiErr *pluginapi.Error
	if !errors.As(quotaErr, &apiErr) || apiErr.Code != pluginapi.CodeQuotaExceeded {
		t.Fatalf("expected CodeQuotaExceeded from TSX gesture rate limit, got %v", quotaErr)
	}

	// 卸载请求卡后，尚未消费的手势令牌必须立刻失效。
	adapter.CleanupRequestCard("req-99")
	if mgr.VerifyHostActionGesture(pluginID, instGen, reqSID, string(uischema.HostActionOpenPanel), "panel", tokRevoked) {
		t.Fatal("TSX gesture token must be revoked after surface unmount")
	}
}
