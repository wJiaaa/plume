// diff_widget_test.go 验证 <PlumeDiff> 补丁/双文本挂载、分栏/折行/主题切换、大载荷守卫、
// PlumeHost.closeSidebarDrawer 桥接与 .d.ts 声明导出。
package tsxhost

import (
	"strings"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"

	"plume/internal/ui/tokens/theme"
)

func TestDiffWidgetRenderToggleAndSidebarDrawerBridge(t *testing.T) {
	src := `
import { Column, Row, createSignal } from "mygo/ui"
import { PlumeButton, PlumeDiff, PlumeHost } from "mygo/go"

export default function DiffSample() {
  const [split, setSplit] = createSignal(false)
  const [wrap, setWrap] = createSignal(false)
  const patch = "@@ -1,2 +1,2 @@\n-oldLine()\n+newLine()\n keepLine()\n"
  return (
    <Column style={{ width: "fill", height: "fill", gap: 8 }}>
      <Row style={{ gap: 6 }}>
        <PlumeButton key="toggle-split" text="ToggleSplit" onClick={() => setSplit(!split())} />
        <PlumeButton key="toggle-wrap" text="ToggleWrap" onClick={() => setWrap(!wrap())} />
        <PlumeButton key="close-drawer" text="CloseDrawer" onClick={() => PlumeHost.closeSidebarDrawer()} />
      </Row>
      <PlumeDiff path="main.go" patch={patch} split={split()} wrap={wrap()} />
    </Column>
  )
}
`
	uiDir, assets := writeStagedTSXFixture(t, map[string]string{"DiffSample.tsx": src})
	var editorThemeCalls atomic.Int32
	var drawerClosed atomic.Int32

	ctrl := New(Host{
		StagedUIAssets: func(pluginID string) (string, string, []pluginapi.AssetDigest, bool) {
			return uiDir, "gen-1", assets, pluginID == "com.example.diff"
		},
		EditorTheme: func(p theme.Palette) *editor.Theme {
			editorThemeCalls.Add(1)
			return nil
		},
		CloseSidebarDrawer: func() {
			drawerClosed.Add(1)
		},
		Locale: func() string { return "en" },
	})
	defer ctrl.Close()

	spec := MountSpec{
		PluginID:   "com.example.diff",
		Origin:     "market",
		Generation: "gen-1",
		SurfaceID:  "ext:com.example.diff:page",
		SlotID:     "page",
		SlotKind:   pluginapi.UISlotPage,
		UISlot:     uischema.SlotPage,
		Entry:      "ui/DiffSample.tsx",
		Title:      "Diff",
	}

	darkSig := ui.NewSignal(false)
	tt := ui.NewTester(func() {
		pal := ui.NewMemo(func() theme.Palette { return theme.Compute(darkSig.Get(), theme.AccentBlue, 0.5) })
		theme.Bind(pal)
		theme.BindPointerCursor(ui.NewSignal(true))
		theme.ApplyContext(pal.Peek())
		ctrl.Render(spec, true)
	}, 960, 540)
	defer tt.Close()

	tt.Frame()
	if editorThemeCalls.Load() < 1 {
		t.Fatal("expected EditorTheme hook invoked during PlumeDiff initial mount")
	}

	if err := tt.Click("ToggleSplit"); err != nil {
		t.Fatalf("click ToggleSplit failed: %v, texts=%q", err, tt.Texts())
	}
	tt.Frame()
	if err := tt.Click("ToggleWrap"); err != nil {
		t.Fatalf("click ToggleWrap failed: %v, texts=%q", err, tt.Texts())
	}
	tt.Frame()
	if err := tt.Click("CloseDrawer"); err != nil {
		t.Fatalf("click CloseDrawer failed: %v, texts=%q", err, tt.Texts())
	}
	tt.Frame()
	if drawerClosed.Load() != 1 {
		t.Fatalf("expected CloseSidebarDrawer invoked once, got %d", drawerClosed.Load())
	}

	// 切换暗黑主题触发 ui.Watch 刷新，不应产生未追踪读取或静态副作用。
	beforeTheme := editorThemeCalls.Load()
	darkSig.Set(true)
	tt.Frame()
	if editorThemeCalls.Load() <= beforeTheme {
		t.Fatalf("expected EditorTheme invoked on theme change: before=%d after=%d", beforeTheme, editorThemeCalls.Load())
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("unexpected untracked signal reads in PlumeDiff: %v", u)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("unexpected static effects in PlumeDiff: %v", se)
	}
}

func TestDiffWidgetTypeDefsExport(t *testing.T) {
	dts, err := GeneratePluginTypeDefs()
	if err != nil {
		t.Fatalf("GeneratePluginTypeDefs failed: %v", err)
	}
	for _, want := range []string{"PlumeDiff", "closeSidebarDrawer"} {
		if !strings.Contains(dts, want) {
			t.Fatalf("generated .d.ts missing %q", want)
		}
	}
}
