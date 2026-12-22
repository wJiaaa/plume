// page_sidebar_tsx_test.go 验证外部 TSX 插件的 page_sidebar 槽位挂载、内置未注册禁回落及二级弹窗 Escape 守卫。
package pluginui

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"

	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

type stubTSXSidebarRuntime struct {
	uiDir  string
	assets []pluginapi.AssetDigest
}

func (s *stubTSXSidebarRuntime) StagedUIAssets(pluginID string) (string, string, []pluginapi.AssetDigest, bool) {
	if pluginID != "com.example.ops" {
		return "", "", nil, false
	}
	return s.uiDir, "gen-1", s.assets, true
}

func (s *stubTSXSidebarRuntime) MountUI(_ context.Context, _ string, _ pluginapi.UIMountRequest) (json.RawMessage, string, error) {
	return json.RawMessage(`{}`), "inst-1", nil
}

func (s *stubTSXSidebarRuntime) UnmountUI(_ context.Context, _, _ string, _ pluginapi.UIUnmountBody) error {
	return nil
}

func (s *stubTSXSidebarRuntime) InvokeUIRPC(_ context.Context, _, _ string, _ uint64, _ pluginapi.UIRPCRequest) (pluginapi.UIRPCResponse, error) {
	return pluginapi.UIRPCResponse{Result: json.RawMessage(`{}`)}, nil
}

func (s *stubTSXSidebarRuntime) InvokeCapability(_ context.Context, _ string, _ pluginapi.Capability, _, _ string, _ json.RawMessage) (json.RawMessage, error) {
	return json.RawMessage(`{}`), nil
}

func TestBuildRailPageSidebarMountsTSXAndKeepsEscapeGuard(t *testing.T) {
	dir := t.TempDir()
	uiDir := filepath.Join(dir, "ui")
	if err := os.MkdirAll(uiDir, 0o755); err != nil {
		t.Fatalf("mkdir ui: %v", err)
	}
	src := `
import { Column, Text, createSignal } from "mygo/ui"
import { PlumeButton, PlumeDialog } from "mygo/go"

export default function OpsSidebar() {
  const [open, setOpen] = createSignal(false)
  return (
    <Column style={{ width: "fill", padding: 8, gap: 6 }}>
      <Text>TSX Host Tree</Text>
      <PlumeButton text="Add Host" onClick={() => setOpen(true)} />
      <PlumeDialog open={open()} title="New Host" onClose={() => setOpen(false)}>
        <Text>Host Form</Text>
      </PlumeDialog>
    </Column>
  )
}
`
	if err := os.WriteFile(filepath.Join(uiDir, "Sidebar.tsx"), []byte(src), 0o600); err != nil {
		t.Fatalf("write Sidebar.tsx: %v", err)
	}
	sum := sha256.Sum256([]byte(src))
	rt := &stubTSXSidebarRuntime{
		uiDir: uiDir,
		assets: []pluginapi.AssetDigest{
			{Path: "ui/Sidebar.tsx", SHA256: hex.EncodeToString(sum[:]), Size: int64(len(src))},
		},
	}
	mgr := NewManager(ManagerConfig{
		Runtime:     rt,
		SessionIDFn: func() string { return "sess-1" },
	})
	defer mgr.Close()

	adapter := NewExternalUIAdapter(ExternalUIAdapterConfig{
		Manager: mgr,
		CatalogFn: func() []ExternalSlotEntry {
			return []ExternalSlotEntry{
				{
					PluginID: "com.example.ops", Origin: "market", DisplayName: "Ops", Generation: "gen-1",
					Slot: pluginapi.UISlotDecl{Kind: pluginapi.UISlotPage, ID: "ops", Title: "Ops", Presentation: pluginapi.PresentationTSX, Entry: "ui/Sidebar.tsx"},
				},
				{
					PluginID: "com.example.ops", Origin: "market", DisplayName: "Ops", Generation: "gen-1",
					Slot: pluginapi.UISlotDecl{Kind: pluginapi.UISlotPageSidebar, ID: "ops-hosts", Title: "Hosts", PageID: "ops", Presentation: pluginapi.PresentationTSX, Entry: "ui/Sidebar.tsx"},
				},
			}
		},
	})
	defer adapter.CloseTSXHost()

	tt := ui.NewTester(func() {
		pal := ui.NewMemo(func() theme.Palette { return theme.Compute(false, theme.AccentBlue, 0.5) })
		theme.Bind(pal)
		theme.BindPointerCursor(ui.NewSignal(true))
		theme.ApplyContext(pal.Peek())
		adapter.BuildRailPageSidebar(locales.In("en"), stateplugins.PageSidebarReq{
			PageID:    "ext:com.example.ops:ops",
			KeyPrefix: "main-",
			Width:     240,
		})
	}, 400, 500)
	defer tt.Close()

	tt.Frame()
	if !tt.HasText("TSX Host Tree") {
		t.Fatalf("expected TSX page_sidebar rendered, texts=%q", tt.Texts())
	}
	if err := tt.Click("Add Host"); err != nil {
		t.Fatalf("click Add Host: %v", err)
	}
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if adapter.HasRailPageOverlay("ext:com.example.ops:ops") {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !adapter.HasRailPageOverlay("ext:com.example.ops:ops") {
		t.Fatal("expected TSX page_sidebar dialog to activate HasRailPageOverlay escape guard")
	}
}
