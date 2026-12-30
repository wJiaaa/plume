// resizer_widget_test.go 验证 <PlumeResizer> 跨轴窗口绝对坐标拖拽、边界钳制、双击复位、光标反馈与 .d.ts 类型导出。
package tsxhost

import (
	"strings"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"

	"plume/internal/ui/tokens/theme"
)

func TestPlumeResizerHorizontalInvertClampAndDoubleClickReset(t *testing.T) {
	src := `
import { Column, Row, Text, createSignal } from "mygo/ui"
import { PlumeResizer } from "mygo/go"

export default function SplitView() {
  const [rightW, setRightW] = createSignal(300)
  const [committed, setCommitted] = createSignal(0)
  const [dragging, setDragging] = createSignal(false)

  return (
    <Row style={{ width: "fill", height: "fill" }}>
      <Column style={{ grow: 1, height: "fill" }}>
        <Text>{() => "w=" + rightW() + "|c=" + committed() + "|d=" + (dragging() ? "1" : "0")}</Text>
      </Column>
      <Column style={{ width: () => rightW(), height: "fill", noShrink: true }}>
        <PlumeResizer
          key="right-resizer"
          axis="horizontal"
          edge="left"
          invert
          value={() => rightW()}
          min={220}
          max={460}
          defaultSize={300}
          label="Resize Assistant"
          onChange={setRightW}
          onCommit={setCommitted}
          onDragState={setDragging}
        />
        <Text>RightPane</Text>
      </Column>
    </Row>
  )
}
`
	uiDir, assets := writeStagedTSXFixture(t, map[string]string{"SplitView.tsx": src})
	ctrl := New(Host{
		Lifecycle: SurfaceLifecycleHost{
			StagedUIAssets: func(pluginID string) (string, string, []pluginapi.AssetDigest, bool) {
				return uiDir, "gen-1", assets, pluginID == "com.example.ops"
			},
			Locale: func() string { return "en" },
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
		Entry:      "ui/SplitView.tsx",
		Title:      "Split",
	}

	tt := ui.NewTester(func() {
		pal := ui.NewMemo(func() theme.Palette { return theme.Compute(false, theme.AccentBlue, 0.5) })
		theme.Bind(pal, theme.AttachPointerCursor(ui.NewSignal(true)))
		ctrl.Render(spec, true)
	}, 800, 400)
	defer tt.Close()

	tt.Frame()
	if !tt.HasText("w=300|c=0|d=0") {
		t.Fatalf("unexpected initial state: texts=%q", tt.Texts())
	}

	// 右栏起始 x = 800 - 300 = 500，左侧 6px 贴边热区中心位于 x = 502。
	startPt := ui.Point{X: 502, Y: 180}
	tt.MoveTo(startPt)
	tt.Frame()
	if got := tt.Cursor(); got != s.CursorResizeColumn {
		t.Fatalf("expected CursorResizeColumn on hover, got %v", got)
	}

	// 向左拖 80px（invert=true => 宽度增加 80 => 380），松手后触发 onCommit。
	tt.PressButton(startPt, 0, 1)
	tt.Frame()
	if !tt.HasText("w=300|c=0|d=1") {
		t.Fatalf("expected dragging=1 after press, texts=%q", tt.Texts())
	}
	tt.MoveTo(ui.Point{X: 422, Y: 180})
	tt.Frame()
	if !tt.HasText("w=380|c=0|d=1") {
		t.Fatalf("expected live width=380 during drag, texts=%q", tt.Texts())
	}
	// 继续大幅左拖测试 max=460 钳制。
	tt.MoveTo(ui.Point{X: 100, Y: 180})
	tt.Frame()
	if !tt.HasText("w=460|c=0|d=1") {
		t.Fatalf("expected clamped max width=460, texts=%q", tt.Texts())
	}
	tt.ReleaseButton(ui.Point{X: 100, Y: 180}, 0)
	tt.Frame()
	if !tt.HasText("w=460|c=460|d=0") {
		t.Fatalf("expected committed=460 after release, texts=%q", tt.Texts())
	}

	// 双击新的左边缘（x = 800 - 460 + 2 = 342）复位至 defaultSize=300。
	tt.ClickCount(ui.Point{X: 342, Y: 180}, 2)
	tt.Frame()
	if !tt.HasText("w=300|c=300|d=0") {
		t.Fatalf("expected double-click reset to 300, texts=%q", tt.Texts())
	}
}

func TestPlumeResizerVerticalInvertAndTypeDefs(t *testing.T) {
	src := `
import { Column, Text, createSignal } from "mygo/ui"
import { PlumeResizer } from "mygo/go"

export default function DrawerView() {
  const [drawerH, setDrawerH] = createSignal(200)
  const [committed, setCommitted] = createSignal(0)
  return (
    <Column style={{ width: "fill", height: "fill" }}>
      <Column style={{ grow: 1, width: "fill" }}>
        <Text>{() => "h=" + drawerH() + "|c=" + committed()}</Text>
      </Column>
      <Column style={{ width: "fill", height: () => drawerH(), noShrink: true }}>
        <PlumeResizer
          key="bottom-resizer"
          axis="vertical"
          edge="top"
          invert
          value={() => drawerH()}
          min={120}
          max={320}
          defaultSize={200}
          label="Resize Drawer"
          onChange={setDrawerH}
          onCommit={setCommitted}
        />
        <Text>Drawer</Text>
      </Column>
    </Column>
  )
}
`
	uiDir, assets := writeStagedTSXFixture(t, map[string]string{"DrawerView.tsx": src})
	ctrl := New(Host{
		Lifecycle: SurfaceLifecycleHost{
			StagedUIAssets: func(pluginID string) (string, string, []pluginapi.AssetDigest, bool) {
				return uiDir, "gen-1", assets, pluginID == "com.example.ops"
			},
			Locale: func() string { return "en" },
		},
	})
	defer ctrl.Close()

	spec := MountSpec{
		PluginID:   "com.example.ops",
		Origin:     "market",
		Generation: "gen-1",
		SurfaceID:  "ext:com.example.ops:drawer",
		SlotID:     "page",
		SlotKind:   pluginapi.UISlotPage,
		UISlot:     uischema.SlotPage,
		Entry:      "ui/DrawerView.tsx",
		Title:      "Drawer",
	}

	tt := ui.NewTester(func() {
		pal := ui.NewMemo(func() theme.Palette { return theme.Compute(false, theme.AccentBlue, 0.5) })
		theme.Bind(pal, theme.AttachPointerCursor(ui.NewSignal(true)))
		ctrl.Render(spec, true)
	}, 600, 500)
	defer tt.Close()

	tt.Frame()
	// 底栏顶边 y = 500 - 200 = 300，热区位于 y = 302。
	startPt := ui.Point{X: 200, Y: 302}
	tt.MoveTo(startPt)
	tt.Frame()
	if got := tt.Cursor(); got != s.CursorResizeRow {
		t.Fatalf("expected CursorResizeRow on hover, got %v", got)
	}

	// 向上拖 50px（invert=true => 高度增至 250）。
	tt.PressButton(startPt, 0, 1)
	tt.MoveTo(ui.Point{X: 200, Y: 252})
	tt.ReleaseButton(ui.Point{X: 200, Y: 252}, 0)
	tt.Frame()
	if !tt.HasText("h=250|c=250") {
		t.Fatalf("expected vertical resize to 250, texts=%q", tt.Texts())
	}

	dts, err := GeneratePluginTypeDefs()
	if err != nil {
		t.Fatalf("GeneratePluginTypeDefs: %v", err)
	}
	if !strings.Contains(dts, "PlumeResizer") {
		t.Fatalf("expected PlumeResizer exported in generated .d.ts")
	}
}
