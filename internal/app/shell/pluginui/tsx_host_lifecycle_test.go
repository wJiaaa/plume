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

	"plume/internal/app/shell/pluginui/htmlhost"
	stateplugins "plume/internal/app/state/extensions/plugins"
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
		theme.Bind(pal, markdownstyle.Attach(markdownstyle.StaticReader(markdownstyle.DefaultProfile())))
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			adapter.BuildPanelBody(stateplugins.PanelBodyReq{Kind: panelKey, TabID: 1, Shown: true})
			ui.Show(showTab2.Get, func() {
				adapter.BuildPanelBody(stateplugins.PanelBodyReq{Kind: panelKey, TabID: 2, Shown: true})
			})
			adapter.BuildPanelTabOverlay()
		})
	}, 640, 480)
	defer tt.Close()

	// 等待后台 MountUI 完成。
	tab1SID := htmlhost.PanelSurfaceID(panelKey, 1, true)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if _, gen, _, ok := mgr.ActiveSurfaceIdentity(tab1SID); ok && gen == "inst-gen-1" {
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
	tab2SID := htmlhost.PanelSurfaceID(panelKey, 2, true)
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
	if clearedAll := adapter.CleanupPlugin(pluginID, htmlhost.UnmountAllMountSeq); !clearedAll {
		t.Fatal("unbounded CleanupPlugin must clear remaining TSX surfaces")
	}
	if adapter.IsAnyPluginSurfaceAlive(pluginID, "gen-1", tab2SID) {
		t.Fatalf("tab2 %q must be unmounted after unbounded CleanupPlugin", tab2SID)
	}
}

func TestTSXRequestCardResolveAndGestureRevocation(t *testing.T) {
	var resolvedReqID, resolvedDecision, resolvedPayload atomic.Value
	mgr, rt, _ := newTestHarness(t, func(cfg *htmlhost.ManagerConfig) {
		cfg.ResolveRequestFn = func(_ context.Context, _, _, reqID, decision string, payload json.RawMessage) (json.RawMessage, error) {
			resolvedReqID.Store(reqID)
			resolvedDecision.Store(decision)
			resolvedPayload.Store(string(payload))
			return json.RawMessage(`{"accepted":true}`), nil
		}
	})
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
	_, instGen, mountSeq, ok := mgr.ActiveSurfaceIdentity(reqSID)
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
	for i := 0; i < htmlhost.MaxGesturesPerWindow; i++ {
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

func TestTSXOverlayGuardsForSettingsPageAndPanel(t *testing.T) {
	mgr, rt, _ := newTestHarness(t)
	const pluginID = "com.acme.tsx-ov"
	settingsSrc := `
import { Column, Text, createSignal } from "mygo/ui"
import { PlumeButton, PlumeDialog } from "mygo/go"
export default function SettingsOv() {
  const [open, setOpen] = createSignal(false)
  return (
    <Column style={{ width: "fill", gap: 4 }}>
      <PlumeButton text="OpenSettingsDlg" onClick={() => setOpen(true)} />
      <PlumeDialog open={open()} title="SetDlg" cancelLabel="CancelSet" onClose={() => setOpen(false)}>
        <Text>SettingsDlgBody</Text>
      </PlumeDialog>
    </Column>
  )
}
`
	pageSrc := `
import { Column, createSignal } from "mygo/ui"
import { PlumeButton, PlumeConfirmDialog } from "mygo/go"
export default function PageOv() {
  const [open, setOpen] = createSignal(false)
  return (
    <Column style={{ width: "fill", gap: 4 }}>
      <PlumeButton text="OpenPageConfirm" onClick={() => setOpen(true)} />
      <PlumeConfirmDialog open={open()} title="PageConfirm" cancelLabel="CancelPage" confirmLabel="OK" onCancel={() => setOpen(false)} onConfirm={() => setOpen(false)} />
    </Column>
  )
}
`
	panelSrc := `
import { Column, Text, createSignal } from "mygo/ui"
import { PlumeButton, PlumeDialog } from "mygo/go"
export default function PanelOv() {
  const [open, setOpen] = createSignal(false)
  return (
    <Column style={{ width: "fill", gap: 4 }}>
      <PlumeButton text="OpenPanelDlg" onClick={() => setOpen(true)} />
      <PlumeDialog open={open()} title="PanelDlg" cancelLabel="CancelPanel" onClose={() => setOpen(false)}>
        <Text>PanelDlgBody</Text>
      </PlumeDialog>
    </Column>
  )
}
`
	uiDir := filepath.Join(t.TempDir(), "ui")
	if err := os.MkdirAll(uiDir, 0o755); err != nil {
		t.Fatalf("mkdir ui: %v", err)
	}
	files := map[string]string{
		"Settings.tsx": settingsSrc,
		"Page.tsx":     pageSrc,
		"Panel.tsx":    panelSrc,
	}
	var assets []pluginapi.AssetDigest
	for name, content := range files {
		raw := []byte(content)
		if err := os.WriteFile(filepath.Join(uiDir, name), raw, 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
		sum := sha256.Sum256(raw)
		assets = append(assets, pluginapi.AssetDigest{Path: "ui/" + name, SHA256: hex.EncodeToString(sum[:]), Size: int64(len(raw))})
	}
	rt.mu.Lock()
	rt.staged[pluginID] = stagedFixture{dir: uiDir, gen: "gen-1", assets: assets}
	rt.mu.Unlock()

	pageID := externalSlotKey(pluginID, "main-page")
	panelKey := externalSlotKey(pluginID, "main-panel")
	catalog := []ExternalSlotEntry{
		{
			PluginID: pluginID, DisplayName: "Ov", Generation: "gen-1", Origin: "local",
			Slot: pluginapi.UISlotDecl{Kind: pluginapi.UISlotSettings, ID: "cfg", Title: "Cfg", Presentation: pluginapi.PresentationTSX, Entry: "ui/Settings.tsx"},
		},
		{
			PluginID: pluginID, DisplayName: "Ov", Generation: "gen-1", Origin: "local",
			Slot: pluginapi.UISlotDecl{Kind: pluginapi.UISlotPage, ID: "main-page", Title: "Page", Presentation: pluginapi.PresentationTSX, Entry: "ui/Page.tsx"},
		},
		{
			PluginID: pluginID, DisplayName: "Ov", Generation: "gen-1", Origin: "local",
			Slot: pluginapi.UISlotDecl{Kind: pluginapi.UISlotPanel, ID: "main-panel", Title: "Panel", Presentation: pluginapi.PresentationTSX, Entry: "ui/Panel.tsx"},
		},
	}
	adapter := NewExternalUIAdapter(ExternalUIAdapterConfig{
		Manager: mgr, Surfaces: pluginsurface.NewState(nil), CatalogFn: func() []ExternalSlotEntry { return catalog },
	})
	defer adapter.CloseTSXHost()

	tt := ui.NewTester(func() {
		pal := ui.NewMemo(func() theme.Palette { return theme.Compute(false, theme.AccentBlue, 0.5) })
		theme.Bind(pal)
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			adapter.BuildPluginSettingsBody(pluginID)
			adapter.BuildRailPage(pageID, 400, 140)
			adapter.BuildPanelBody(stateplugins.PanelBodyReq{Kind: panelKey, TabID: 3, Shown: true})
		})
	}, 640, 520)
	defer tt.Close()

	// 1. Settings TSX PlumeDialog -> HasSettingsChildOverlay true/false
	if adapter.HasSettingsChildOverlay(pluginID) {
		t.Fatal("HasSettingsChildOverlay should start false")
	}
	if err := tt.Click("OpenSettingsDlg"); err != nil {
		t.Fatalf("click OpenSettingsDlg: %v", err)
	}
	tt.Frame()
	if !adapter.HasSettingsChildOverlay(pluginID) || !adapter.HasSettingsChildOverlay("") {
		t.Fatal("HasSettingsChildOverlay must be true while TSX PlumeDialog is open")
	}
	if err := tt.Click("CancelSet"); err != nil {
		t.Fatalf("click CancelSet: %v", err)
	}
	tt.Frame()
	if adapter.HasSettingsChildOverlay(pluginID) {
		t.Fatal("HasSettingsChildOverlay must reset to false after PlumeDialog closes")
	}

	// 2. Panel TSX PlumeDialog -> PanelConsumesEscape true/false
	if adapter.PanelConsumesEscape(3, panelKey) {
		t.Fatal("PanelConsumesEscape should start false")
	}
	if err := tt.Click("OpenPanelDlg"); err != nil {
		t.Fatalf("click OpenPanelDlg: %v", err)
	}
	tt.Frame()
	if !adapter.PanelConsumesEscape(3, panelKey) {
		t.Fatal("PanelConsumesEscape must be true while TSX panel PlumeDialog is open")
	}
	if err := tt.Click("CancelPanel"); err != nil {
		t.Fatalf("click CancelPanel: %v", err)
	}
	tt.Frame()
	if adapter.PanelConsumesEscape(3, panelKey) {
		t.Fatal("PanelConsumesEscape must reset to false after panel dialog closes")
	}

	// 3. Page TSX PlumeConfirmDialog -> HasRailPageOverlay true，表面卸载后自动归零
	if adapter.HasRailPageOverlay(pageID) {
		t.Fatal("HasRailPageOverlay should start false")
	}
	if err := tt.Click("OpenPageConfirm"); err != nil {
		t.Fatalf("click OpenPageConfirm: %v", err)
	}
	tt.Frame()
	if !adapter.HasRailPageOverlay(pageID) {
		t.Fatal("HasRailPageOverlay must be true while TSX PlumeConfirmDialog is open")
	}
	adapter.CleanupPlugin(pluginID, htmlhost.UnmountAllMountSeq)
	if adapter.HasRailPageOverlay(pageID) {
		t.Fatal("HasRailPageOverlay must reset to false when plugin is cleaned up")
	}
}

func TestTSXExternalLinksNoGestureLeakAndLinkOpenerRouting(t *testing.T) {
	var hostActions []uischema.HostAction
	type extCall struct {
		url, sid string
	}
	var extCalls []extCall
	mgr, rt, _ := newTestHarness(t, func(cfg *htmlhost.ManagerConfig) {
		cfg.SessionIDFn = func() string { return "sess-link-1" }
		cfg.HostActionFn = func(_ context.Context, _ string, act uischema.HostAction) (json.RawMessage, error) {
			if err := act.Validate(); err != nil {
				return nil, err
			}
			hostActions = append(hostActions, act)
			return json.RawMessage(`{"ok":true}`), nil
		}
		cfg.OpenExternalFn = func(_ context.Context, rawURL, sessionID string) error {
			extCalls = append(extCalls, extCall{url: rawURL, sid: sessionID})
			return nil
		}
	})
	var openerURL atomic.Value
	rt.rpcFn = func(_ string, req pluginapi.UIRPCRequest) (pluginapi.UIRPCResponse, error) {
		if req.Method == "link.open" {
			var body struct {
				URL           string `json:"url"`
				ForceExternal bool   `json:"forceExternal"`
			}
			_ = json.Unmarshal(req.Args, &body)
			if !body.ForceExternal {
				openerURL.Store(body.URL)
				return pluginapi.UIRPCResponse{Result: json.RawMessage(`{"handled":true}`)}, nil
			}
		}
		return pluginapi.UIRPCResponse{Result: json.RawMessage(`{}`)}, nil
	}

	const pluginID = "com.acme.tsx-links"
	src := `
import { Column, Text, createSignal } from "mygo/ui"
import { PlumeHost, PlumeButton, PlumeMarkdown } from "mygo/go"
export default function LinkPanel() {
  const [done, setDone] = createSignal("idle")
  const openExt = async () => {
    await PlumeHost.openExternal("https://example.com/ext")
    setDone("ext-ok")
  }
  return (
    <Column style={{ width: "fill", gap: 6 }}>
      <Text>{() => done()}</Text>
      <PlumeButton text="OpenExtBtn" onClick={() => { void openExt() }} />
      <PlumeMarkdown source="[InAppMD](https://example.com/inapp)" />
    </Column>
  )
}
`
	stageTSXSourceFixture(t, rt, pluginID, "gen-1", "LinkPanel.tsx", src)
	panelKey := externalSlotKey(pluginID, "main")
	catalog := []ExternalSlotEntry{
		{
			PluginID: pluginID, DisplayName: "Link Panel", Generation: "gen-1", Origin: "local",
			Slot: pluginapi.UISlotDecl{Kind: pluginapi.UISlotPanel, ID: "main", Title: "Links", Presentation: pluginapi.PresentationTSX, Entry: "ui/LinkPanel.tsx"},
		},
		{
			PluginID: "com.acme.browser", DisplayName: "Browser", Generation: "gen-b", Origin: "local",
			Slot: pluginapi.UISlotDecl{Kind: pluginapi.UISlotLinkOpener, ID: "opener", Title: "Opener"},
		},
	}
	adapter := NewExternalUIAdapter(ExternalUIAdapterConfig{
		Manager: mgr, Surfaces: pluginsurface.NewState(nil), CatalogFn: func() []ExternalSlotEntry { return catalog },
	})
	defer adapter.CloseTSXHost()

	tt := ui.NewTester(func() {
		pal := ui.NewMemo(func() theme.Palette { return theme.Compute(false, theme.AccentBlue, 0.5) })
		theme.Bind(pal, markdownstyle.Attach(markdownstyle.StaticReader(markdownstyle.DefaultProfile())))
		adapter.BuildPanelBody(stateplugins.PanelBodyReq{Kind: panelKey, TabID: 1, Shown: true, SessionID: "sess-link-1"})
	}, 520, 320)
	defer tt.Close()

	// 1. PlumeHost.openExternal 直走受控 OpenExternalFn，既不绕道需要跨进程手势令牌的 HostAction，也不向手势表泄漏未消费令牌。
	if err := tt.Click("OpenExtBtn"); err != nil {
		t.Fatalf("click OpenExtBtn: %v", err)
	}
	waitForTestText(t, tt, "ext-ok")
	if len(extCalls) != 1 || extCalls[0].url != "https://example.com/ext" || extCalls[0].sid != "sess-link-1" {
		t.Fatalf("unexpected extCalls: %+v", extCalls)
	}
	if len(hostActions) != 0 {
		t.Fatalf("direct UI openExternal must not route through HostAction, got %+v", hostActions)
	}
	if leakedGestures := mgr.PendingGestureCount(); leakedGestures != 0 {
		t.Fatalf("openExternal leaked %d unconsumed gesture tokens", leakedGestures)
	}

	// 2. PlumeMarkdown 链接优先走内置浏览器 link_opener（forceExternal=false），且不泄漏手势表。
	a, ok := tt.AccessByRole(ui.RoleLink, "InAppMD")
	if !ok {
		t.Fatalf("missing InAppMD link in texts %q", tt.Texts())
	}
	tt.ClickAt(ui.Point{X: a.Bounds.X + a.Bounds.W/2, Y: a.Bounds.Y + a.Bounds.H/2})
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if got, _ := openerURL.Load().(string); got == "https://example.com/inapp" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got, _ := openerURL.Load().(string); got != "https://example.com/inapp" {
		t.Fatalf("expected PlumeMarkdown link routed to link_opener, got %q", got)
	}
	if len(extCalls) != 1 || len(hostActions) != 0 {
		t.Fatalf("link_opener-handled markdown click must not also trigger external open: extCalls=%+v hostActions=%+v", extCalls, hostActions)
	}
	if leakedGestures := mgr.PendingGestureCount(); leakedGestures != 0 {
		t.Fatalf("markdown link click leaked %d gesture tokens", leakedGestures)
	}
}

func TestTSXModalAndPageReceiveSessionID(t *testing.T) {
	mgr, rt, _ := newTestHarness(t, func(cfg *htmlhost.ManagerConfig) {
		cfg.SessionIDFn = func() string { return "sess-live-42" }
	})
	const pluginID = "com.acme.tsx-sess"
	src := `
import { Column, Text } from "mygo/ui"
import { PlumeHost, useSignal } from "mygo/go"
export default function SessView() {
  const info = PlumeHost.info()
  const [sid] = useSignal<string>("sessionId")
  return (
    <Column style={{ width: "fill", gap: 4 }}>
      <Text>{() => info.slot + ":info=" + info.sessionId + "|sig=" + sid()}</Text>
    </Column>
  )
}
`
	stageTSXSourceFixture(t, rt, pluginID, "gen-1", "SessView.tsx", src)
	pageID := externalSlotKey(pluginID, "main-page")
	catalog := []ExternalSlotEntry{
		{
			PluginID: pluginID, DisplayName: "Sess", Generation: "gen-1", Origin: "local",
			Slot: pluginapi.UISlotDecl{Kind: pluginapi.UISlotModal, ID: "pick", Title: "Pick", Presentation: pluginapi.PresentationTSX, Entry: "ui/SessView.tsx"},
		},
		{
			PluginID: pluginID, DisplayName: "Sess", Generation: "gen-1", Origin: "local",
			Slot: pluginapi.UISlotDecl{Kind: pluginapi.UISlotPage, ID: "main-page", Title: "Page", Presentation: pluginapi.PresentationTSX, Entry: "ui/SessView.tsx"},
		},
	}
	adapter := NewExternalUIAdapter(ExternalUIAdapterConfig{
		Manager: mgr, Surfaces: pluginsurface.NewState(nil), CatalogFn: func() []ExternalSlotEntry { return catalog },
	})
	defer adapter.CloseTSXHost()
	adapter.BindNativeSlots(NativeSlotsHooks{
		IsGenerationAlive: func(pid, _ string) bool { return pid == pluginID },
		ReduceMotion:      func() bool { return true },
	})
	if !adapter.OpenNativeModal(pluginID, "pick") {
		t.Fatal("OpenNativeModal failed")
	}

	tt := ui.NewTester(func() {
		pal := ui.NewMemo(func() theme.Palette { return theme.Compute(false, theme.AccentBlue, 0.5) })
		theme.Bind(pal)
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			adapter.BuildRailPage(pageID, 400, 140)
			adapter.BuildNativeSlotOverlays()
		})
	}, 640, 480)
	defer tt.Close()

	waitForTestText(t, tt, "page:info=sess-live-42|sig=sess-live-42")
	waitForTestText(t, tt, "modal:info=sess-live-42|sig=sess-live-42")
}

func TestTSXBlockingModalsSeparatedFromPopoversAcrossSlotsAndWindows(t *testing.T) {
	mgr, rt, _ := newTestHarness(t)
	const pluginID = "com.acme.tsx-modal-sep"

	settingsSrc := `
import { Column, Text, createSignal } from "mygo/ui"
import { PlumeButton, PlumeDialog, PlumePopover } from "mygo/go"
export default function SettingsSep() {
  const [popOpen, setPopOpen] = createSignal(false)
  const [dlgOpen, setDlgOpen] = createSignal(false)
  const items = JSON.stringify([{ id: "one", title: "SetPopItem" }])
  return (
    <Column style={{ width: "fill", gap: 4 }}>
      <PlumePopover open={popOpen()} items={items} onClose={() => setPopOpen(false)} onSelect={() => setPopOpen(false)}>
        <PlumeButton text="OpenSetPop" onClick={() => setPopOpen(true)} />
      </PlumePopover>
      <PlumeButton text="CloseSetPop" onClick={() => setPopOpen(false)} />
      <PlumeButton text="OpenSetModal" onClick={() => setDlgOpen(true)} />
      <PlumeDialog open={dlgOpen()} title="SetBlockingDlg" cancelLabel="CloseSetModal" onClose={() => setDlgOpen(false)}>
        <Text>SettingsBlockingBody</Text>
      </PlumeDialog>
    </Column>
  )
}
`
	pageSrc := `
import { Column, createSignal } from "mygo/ui"
import { PlumeButton, PlumeConfirmDialog, PlumePopover } from "mygo/go"
export default function PageSep() {
  const [popOpen, setPopOpen] = createSignal(false)
  const [cfmOpen, setCfmOpen] = createSignal(false)
  const items = JSON.stringify([{ id: "one", title: "PagePopItem" }])
  return (
    <Column style={{ width: "fill", gap: 4 }}>
      <PlumePopover open={popOpen()} items={items} onClose={() => setPopOpen(false)} onSelect={() => setPopOpen(false)}>
        <PlumeButton text="OpenPagePop" onClick={() => setPopOpen(true)} />
      </PlumePopover>
      <PlumeButton text="ClosePagePop" onClick={() => setPopOpen(false)} />
      <PlumeButton text="OpenPageModal" onClick={() => setCfmOpen(true)} />
      <PlumeConfirmDialog open={cfmOpen()} title="PageConfirmModal" cancelLabel="ClosePageModal" confirmLabel="OK" onCancel={() => setCfmOpen(false)} onConfirm={() => setCfmOpen(false)} />
    </Column>
  )
}
`
	panelSrc := `
import { Column, createSignal } from "mygo/ui"
import { PlumeButton, PlumeConfirmDialog } from "mygo/go"
export default function PopoutPanelSep() {
  const [cfmOpen, setCfmOpen] = createSignal(false)
  return (
    <Column style={{ width: "fill", gap: 4 }}>
      <PlumeButton text="OpenPopoutModal" onClick={() => setCfmOpen(true)} />
      <PlumeConfirmDialog open={cfmOpen()} title="PopoutConfirmModal" cancelLabel="ClosePopoutModal" confirmLabel="OK" onCancel={() => setCfmOpen(false)} onConfirm={() => setCfmOpen(false)} />
    </Column>
  )
}
`
	uiDir := filepath.Join(t.TempDir(), "ui")
	if err := os.MkdirAll(uiDir, 0o755); err != nil {
		t.Fatalf("mkdir ui: %v", err)
	}
	files := map[string]string{
		"Settings.tsx": settingsSrc,
		"Page.tsx":     pageSrc,
		"Panel.tsx":    panelSrc,
	}
	var assets []pluginapi.AssetDigest
	for name, content := range files {
		raw := []byte(content)
		if err := os.WriteFile(filepath.Join(uiDir, name), raw, 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
		sum := sha256.Sum256(raw)
		assets = append(assets, pluginapi.AssetDigest{Path: "ui/" + name, SHA256: hex.EncodeToString(sum[:]), Size: int64(len(raw))})
	}
	rt.mu.Lock()
	rt.staged[pluginID] = stagedFixture{dir: uiDir, gen: "gen-1", assets: assets}
	rt.mu.Unlock()

	pageID := externalSlotKey(pluginID, "main-page")
	panelKey := externalSlotKey(pluginID, "pop-panel")
	catalog := []ExternalSlotEntry{
		{
			PluginID: pluginID, DisplayName: "Sep", Generation: "gen-1", Origin: "local",
			Slot: pluginapi.UISlotDecl{Kind: pluginapi.UISlotSettings, ID: "cfg", Title: "Cfg", Presentation: pluginapi.PresentationTSX, Entry: "ui/Settings.tsx"},
		},
		{
			PluginID: pluginID, DisplayName: "Sep", Generation: "gen-1", Origin: "local",
			Slot: pluginapi.UISlotDecl{Kind: pluginapi.UISlotPage, ID: "main-page", Title: "Page", Presentation: pluginapi.PresentationTSX, Entry: "ui/Page.tsx"},
		},
		{
			PluginID: pluginID, DisplayName: "Sep", Generation: "gen-1", Origin: "local",
			Slot: pluginapi.UISlotDecl{Kind: pluginapi.UISlotPanel, ID: "pop-panel", Title: "Panel", Presentation: pluginapi.PresentationTSX, Entry: "ui/Panel.tsx", MultiInstance: true},
		},
	}
	adapter := NewExternalUIAdapter(ExternalUIAdapterConfig{
		Manager: mgr, Surfaces: pluginsurface.NewState(nil), CatalogFn: func() []ExternalSlotEntry { return catalog },
	})
	defer adapter.CloseTSXHost()

	tt := ui.NewTester(func() {
		pal := ui.NewMemo(func() theme.Palette { return theme.Compute(false, theme.AccentBlue, 0.5) })
		theme.Bind(pal)
		nativeModalMemo := ui.NewMemo(adapter.HasNativeModalOpen)
		settingsModalMemo := ui.NewMemo(func() bool { return adapter.HasSettingsModalOpen(pluginID) })
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Text(func() string {
				if nativeModalMemo.Get() {
					return "native-modal:true"
				}
				return "native-modal:false"
			})
			ui.Text(func() string {
				if settingsModalMemo.Get() {
					return "settings-modal:true"
				}
				return "settings-modal:false"
			})
			adapter.BuildPluginSettingsBody(pluginID)
			adapter.BuildRailPage(pageID, 400, 140)
			adapter.BuildPanelBody(stateplugins.PanelBodyReq{
				Kind:     panelKey,
				TabID:    9,
				WindowID: "popout:panel:9",
				Popout:   true,
				Shown:    true,
			})
		})
	}, 720, 620)
	defer tt.Close()
	tt.Frame()

	// 1. Page TSX Popover：不置位 HasNativeModalOpen，但保留 HasRailPageOverlay Esc 守卫。
	if err := tt.Click("OpenPagePop"); err != nil {
		t.Fatalf("click OpenPagePop: %v", err)
	}
	tt.Frame()
	if !adapter.HasRailPageOverlay(pageID) {
		t.Fatal("TSX Popover in page must keep HasRailPageOverlay true")
	}
	if adapter.HasNativeModalOpen() || !tt.HasText("native-modal:false") {
		t.Fatalf("TSX Popover in page must NOT activate HasNativeModalOpen, texts=%q", tt.Texts())
	}
	if err := tt.Click("PagePopItem"); err != nil {
		t.Fatalf("click PagePopItem to close popover: %v", err)
	}
	tt.Frame()

	// 2. Page TSX PlumeConfirmDialog：响应式置位 HasNativeModalOpen，关闭后复位为 false。
	if err := tt.Click("OpenPageModal"); err != nil {
		t.Fatalf("click OpenPageModal: %v", err)
	}
	tt.Frame()
	if !adapter.HasNativeModalOpen() || !tt.HasText("native-modal:true") {
		t.Fatalf("TSX PlumeConfirmDialog in page must reactively activate HasNativeModalOpen, texts=%q", tt.Texts())
	}
	if err := tt.Click("ClosePageModal"); err != nil {
		t.Fatalf("click ClosePageModal: %v", err)
	}
	tt.Frame()
	if adapter.HasNativeModalOpen() || !tt.HasText("native-modal:false") {
		t.Fatalf("closing page PlumeConfirmDialog must reactively reset HasNativeModalOpen to false, texts=%q", tt.Texts())
	}

	// 3. Settings TSX Popover：HasSettingsChildOverlay=true，但 HasSettingsModalOpen=false 且 HasNativeModalOpen=false。
	if err := tt.Click("OpenSetPop"); err != nil {
		t.Fatalf("click OpenSetPop: %v", err)
	}
	tt.Frame()
	if !adapter.HasSettingsChildOverlay(pluginID) {
		t.Fatal("TSX Popover in SlotSettings must keep HasSettingsChildOverlay true")
	}
	if adapter.HasSettingsModalOpen(pluginID) || !tt.HasText("settings-modal:false") {
		t.Fatalf("TSX Popover in SlotSettings must NOT activate HasSettingsModalOpen, texts=%q", tt.Texts())
	}
	if adapter.HasNativeModalOpen() {
		t.Fatal("TSX Popover in SlotSettings must NOT activate HasNativeModalOpen")
	}
	if err := tt.Click("SetPopItem"); err != nil {
		t.Fatalf("click SetPopItem to close settings popover: %v", err)
	}
	tt.Frame()

	// 4. Settings TSX PlumeDialog：同时置位 HasSettingsChildOverlay 与 HasSettingsModalOpen（响应式），且不误置主窗非设置 HasNativeModalOpen。
	if err := tt.Click("OpenSetModal"); err != nil {
		t.Fatalf("click OpenSetModal: %v", err)
	}
	tt.Frame()
	if !adapter.HasSettingsChildOverlay(pluginID) || !adapter.HasSettingsModalOpen(pluginID) || !adapter.HasSettingsModalOpen("") {
		t.Fatal("TSX PlumeDialog in SlotSettings must activate both HasSettingsChildOverlay and HasSettingsModalOpen")
	}
	if !tt.HasText("settings-modal:true") {
		t.Fatalf("HasSettingsModalOpen memo must reactively flip to true, texts=%q", tt.Texts())
	}
	if adapter.HasNativeModalOpen() {
		t.Fatal("SlotSettings blocking modal belongs to HasSettingsModalOpen, not main-window non-settings HasNativeModalOpen")
	}
	if err := tt.Click("CloseSetModal"); err != nil {
		t.Fatalf("click CloseSetModal: %v", err)
	}
	tt.Frame()
	if adapter.HasSettingsChildOverlay(pluginID) || adapter.HasSettingsModalOpen(pluginID) || !tt.HasText("settings-modal:false") {
		t.Fatalf("closing SlotSettings PlumeDialog must reset both flags reactively, texts=%q", tt.Texts())
	}

	// 5. 弹出窗面板 TSX PlumeConfirmDialog：不得置位主窗口 HasNativeModalOpen。
	if err := tt.Click("OpenPopoutModal"); err != nil {
		t.Fatalf("click OpenPopoutModal: %v", err)
	}
	tt.Frame()
	if adapter.HasNativeModalOpen() || !tt.HasText("native-modal:false") {
		t.Fatalf("popout TSX PlumeConfirmDialog must NOT activate main-window HasNativeModalOpen, texts=%q", tt.Texts())
	}
	if err := tt.Click("ClosePopoutModal"); err != nil {
		t.Fatalf("click ClosePopoutModal: %v", err)
	}
	tt.Frame()

	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("unexpected untracked signal reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Fatalf("unexpected owned writes: %v", ow)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("unexpected static effects: %v", se)
	}
}
