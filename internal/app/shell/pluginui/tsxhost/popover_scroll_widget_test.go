// popover_scroll_widget_test.go 回归验证 PlumeScrollView（followBottom 与 onScroll）及
// PlumePopover（分组、勾选 keepOpen、普通项选后关闭与手势授信、Escape 关闭与 .d.ts 导出）。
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
)

func TestPlumeScrollViewFollowBottomAndOnScroll(t *testing.T) {
	src := `
import { Box, Column, For, Row, Text, createSignal } from "mygo/ui"
import { PlumeButton, PlumeScrollView } from "mygo/go"

export default function ScrollFollowDemo() {
  const [count, setCount] = createSignal(20)
  const [follow, setFollow] = createSignal(true)
  const [scrollY, setScrollY] = createSignal(0)
  const [scrollSeq, setScrollSeq] = createSignal(0)
  const [lastEv, setLastEv] = createSignal("none")

  const rows = () => {
    const out: number[] = []
    for (let i = 1; i <= count(); i++) {
      out.push(i)
    }
    return out
  }

  return (
    <Column style={{ width: "fill", height: "fill", padding: 8, gap: 6 }}>
      <Row style={{ width: "fill", gap: 6 }}>
        <PlumeButton text="Append Rows" size="xs" onClick={() => setCount(count() + 5)} />
        <PlumeButton text="Resume Follow" size="xs" onClick={() => setFollow(true)} />
        <PlumeButton
          text="Jump Top"
          size="xs"
          onClick={() => {
            setFollow(false)
            setScrollY(0)
            setScrollSeq(scrollSeq() + 1)
          }}
        />
      </Row>
      <Text>{() => "follow=" + String(follow()) + "|ev=" + lastEv()}</Text>
      <PlumeScrollView
        key="trace-scroll"
        label="Trace Scroll"
        followBottom={() => follow()}
        scrollToY={() => scrollY()}
        scrollSeq={() => scrollSeq()}
        style={{ width: "fill", grow: 1, minHeight: 0 }}
        onScroll={(ev: any) => {
          setLastEv(
            "dx=" + String(Math.round(ev.dx)) +
            ",dy=" + String(Math.round(ev.dy)) +
            ",y=" + String(Math.round(ev.y)) +
            ",maxY=" + String(Math.round(ev.maxY))
          )
          if (ev.dy < 0) {
            setFollow(false)
          }
        }}
      >
        <Column style={{ width: "fill", gap: 4 }}>
          <For each={rows}>
            {(n: number) => (
              <Box label={"Row " + String(n)} style={{ width: "fill", height: 28, padding: 4 }}>
                <Text>{"Row " + String(n)}</Text>
              </Box>
            )}
          </For>
        </Column>
      </PlumeScrollView>
    </Column>
  )
}
`
	uiDir, assets := writeStagedTSXFixture(t, map[string]string{"ScrollFollowDemo.tsx": src})
	ctrl := New(Host{
		Lifecycle: SurfaceLifecycleHost{
			StagedUIAssets: func(pluginID string) (string, string, []pluginapi.AssetDigest, bool) {
				return uiDir, "gen-scroll", assets, pluginID == "com.example.trace"
			},
			MountUI: func(_ context.Context, _ string, _ pluginapi.UIMountRequest) (json.RawMessage, string, error) {
				return nil, "inst-scroll", nil
			},
			OnError: func(_ string, err error) {
				t.Errorf("unexpected tsx runtime error: %v", err)
			},
			Locale: func() string { return "en" },
		},
	})
	defer ctrl.Close()

	spec := MountSpec{
		PluginID:   "com.example.trace",
		Origin:     "local",
		Generation: "gen-scroll",
		SurfaceID:  "scroll-surface-1",
		SlotID:     "page",
		SlotKind:   pluginapi.UISlotPage,
		UISlot:     uischema.SlotPage,
		Entry:      "ui/ScrollFollowDemo.tsx",
	}

	tt := mountInteractionTestSurface(t, ctrl, spec, 420, 280)
	defer tt.Close()
	tt.Frame()
	tt.Frame()

	scrollRect, ok := tt.Find("Trace Scroll")
	if !ok || scrollRect.H <= 0 {
		t.Fatalf("expected Trace Scroll viewport bounds, ok=%v rect=%+v", ok, scrollRect)
	}
	row1Rect, ok1 := tt.Find("Row 1")
	row20Rect, ok20 := tt.Find("Row 20")
	if !ok1 || !ok20 {
		t.Fatalf("expected Row 1 and Row 20 present, ok1=%v ok20=%v", ok1, ok20)
	}
	if row1Rect.Y >= scrollRect.Y {
		t.Fatalf("expected followBottom to scroll past Row 1: row1=%+v scroll=%+v", row1Rect, scrollRect)
	}
	if row20Rect.Y+row20Rect.H > scrollRect.Y+scrollRect.H+2 {
		t.Fatalf("expected Row 20 pinned at bottom: row20=%+v scroll=%+v", row20Rect, scrollRect)
	}

	// 追加新行时保持自动贴底。
	if err := tt.Click("Append Rows"); err != nil {
		t.Fatalf("click Append Rows: %v", err)
	}
	tt.Frame()
	tt.Frame()
	row25Rect, ok25 := tt.Find("Row 25")
	if !ok25 {
		t.Fatal("expected Row 25 after append")
	}
	if row25Rect.Y+row25Rect.H > scrollRect.Y+scrollRect.H+2 {
		t.Fatalf("expected Row 25 pinned at bottom while followBottom=true: row25=%+v scroll=%+v", row25Rect, scrollRect)
	}

	// 向上滚轮输入（dy < 0）触发 onScroll({ dx, dy, y, maxY }) 并由插件取消跟底。
	center := ui.Point{X: scrollRect.X + scrollRect.W/2, Y: scrollRect.Y + scrollRect.H/2}
	tt.Wheel(center, 0, -60, true, 0)
	tt.Frame()
	tt.Frame()

	if !tt.HasText("follow=false|ev=dx=0,dy=-60,") {
		t.Fatalf("expected onScroll with dy=-60 to disable followBottom, texts=%v", tt.Texts())
	}
	var foundValidMetrics bool
	for _, txt := range tt.Texts() {
		if strings.HasPrefix(txt, "follow=false|ev=dx=0,dy=-60,y=") && !strings.Contains(txt, ",maxY=0") && !strings.Contains(txt, ",y=0,") {
			foundValidMetrics = true
			break
		}
	}
	if !foundValidMetrics {
		t.Fatalf("expected positive y and maxY in onScroll payload, texts=%v", tt.Texts())
	}

	// 取消跟底后继续追加新行，不应被强行拉回底部。
	if err := tt.Click("Append Rows"); err != nil {
		t.Fatalf("click Append Rows while paused: %v", err)
	}
	tt.Frame()
	tt.Frame()
	row30Rect, ok30 := tt.Find("Row 30")
	if !ok30 {
		t.Fatal("expected Row 30 after second append")
	}
	if row30Rect.Y < scrollRect.Y+scrollRect.H-2 {
		t.Fatalf("expected Row 30 to remain below viewport when followBottom=false: row30=%+v scroll=%+v", row30Rect, scrollRect)
	}

	// 重新开启 followBottom 后立刻贴回最新底部。
	if err := tt.Click("Resume Follow"); err != nil {
		t.Fatalf("click Resume Follow: %v", err)
	}
	tt.Frame()
	tt.Frame()
	row30After, ok30After := tt.Find("Row 30")
	if !ok30After || row30After.Y+row30After.H > scrollRect.Y+scrollRect.H+2 {
		t.Fatalf("expected Row 30 pinned at bottom after resuming followBottom: row30=%+v scroll=%+v", row30After, scrollRect)
	}

	// 通过 scrollToY + scrollSeq 程序化定位回到顶部。
	if err := tt.Click("Jump Top"); err != nil {
		t.Fatalf("click Jump Top: %v", err)
	}
	tt.Frame()
	tt.Frame()
	row1After, ok1After := tt.Find("Row 1")
	if !ok1After || row1After.Y < scrollRect.Y-2 || row1After.Y > scrollRect.Y+20 {
		t.Fatalf("expected Row 1 back at viewport top after Jump Top: row1=%+v scroll=%+v", row1After, scrollRect)
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("unexpected untracked signal reads: %v", u)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("unexpected static effects: %v", se)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Fatalf("unexpected owned writes: %v", ow)
	}
}

func TestPlumePopoverGroupsCheckboxKeepOpenSelectAndEscape(t *testing.T) {
	src := `
import { Column, Row, Text, createSignal } from "mygo/ui"
import { PlumeHost, PlumeIconButton, PlumePopover } from "mygo/go"

export default function PopoverDemo() {
  const [open, setOpen] = createSignal(false)
  const [showErr, setShowErr] = createSignal(true)
  const [showWarn, setShowWarn] = createSignal(false)
  const [events, setEvents] = createSignal("")
  const [rpcState, setRpcState] = createSignal("idle")

  const appendEvent = (entry: string) => setEvents((prev) => prev ? prev + "," + entry : entry)

  const items = () => JSON.stringify([
    { kind: "header", title: "Levels" },
    { id: "error", title: "Error", subtitle: "Fatal failures", icon: "circle-alert", kind: "checkbox", checked: showErr(), keepOpen: true },
    { id: "warn", title: "Warning", trailingText: "12", kind: "checkbox", checked: showWarn(), keepOpen: true },
    { kind: "separator" },
    { kind: "header", title: "Actions" },
    { id: "disabled-op", title: "Export Disabled", disabled: true },
    { id: "clear", title: "Clear Logs", icon: "trash-2", danger: true },
  ])

  const handleSelect = (id: string) => {
    appendEvent("select:" + id)
    if (id === "error") {
      setShowErr(!showErr())
      return
    }
    if (id === "warn") {
      setShowWarn(!showWarn())
      return
    }
    if (id === "clear") {
      void PlumeHost.rpcWithGesture("trace.clear", { scope: "all" })
        .then((res: any) => setRpcState("rpc:" + String(res?.ok)))
        .catch((e: any) => setRpcState("rpc:err:" + String(e?.message ?? e)))
    }
  }

  return (
    <Column style={{ width: "fill", height: "fill", padding: 12, gap: 8 }}>
      <Text>{() => "open=" + String(open()) + "|err=" + String(showErr()) + "|warn=" + String(showWarn()) + "|rpc=" + rpcState()}</Text>
      <Text>{() => "events=" + events()}</Text>
      <Row style={{ width: "fill", justify: "end" }}>
        <PlumePopover
          key="trace-filter"
          open={() => open()}
          label="Trace Filters"
          placement="bottom"
          align="end"
          width={240}
          maxHeight={280}
          items={() => items()}
          onClose={() => {
            appendEvent("close")
            setOpen(false)
          }}
          onSelect={handleSelect}
        >
          <PlumeIconButton
            key="trace-filter-btn"
            icon="sliders-horizontal"
            label="Open Filter"
            onClick={() => setOpen(!open())}
          />
        </PlumePopover>
      </Row>
    </Column>
  )
}
`
	uiDir, assets := writeStagedTSXFixture(t, map[string]string{"PopoverDemo.tsx": src})
	var overlayOpen atomic.Bool
	var overlayEnters atomic.Int32
	var seq atomic.Uint64

	ctrl := New(Host{
		Lifecycle: SurfaceLifecycleHost{
			StagedUIAssets: func(pluginID string) (string, string, []pluginapi.AssetDigest, bool) {
				return uiDir, "gen-pop", assets, pluginID == "com.example.trace"
			},
			AllocateMountSeq: func() uint64 { return seq.Add(1) },
			MountUI: func(_ context.Context, _ string, _ pluginapi.UIMountRequest) (json.RawMessage, string, error) {
				return nil, "inst-pop", nil
			},
			IssueGesture: func(_, _, _, _, _ string) string { return "tok-pop" },
			InvokeUIRPC: func(_ context.Context, _ string, _ string, _ uint64, req pluginapi.UIRPCRequest) (pluginapi.UIRPCResponse, error) {
				var body struct {
					Token string `json:"gestureToken"`
				}
				_ = json.Unmarshal(req.Args, &body)
				if body.Token == "" {
					return pluginapi.UIRPCResponse{}, context.Canceled
				}
				return pluginapi.UIRPCResponse{Result: json.RawMessage(`{"ok":true}`)}, nil
			},
			SetSurfaceOverlayOpen: func(_ string, open bool) {
				overlayOpen.Store(open)
				if open {
					overlayEnters.Add(1)
				}
			},
			OnError: func(_ string, err error) {
				t.Errorf("unexpected tsx runtime error: %v", err)
			},
			Locale: func() string { return "en" },
		},
	})
	defer ctrl.Close()

	spec := MountSpec{
		PluginID:   "com.example.trace",
		Origin:     "local",
		Generation: "gen-pop",
		SurfaceID:  "pop-surface-1",
		SlotID:     "page",
		SlotKind:   pluginapi.UISlotPage,
		UISlot:     uischema.SlotPage,
		Entry:      "ui/PopoverDemo.tsx",
	}

	tt := mountInteractionTestSurface(t, ctrl, spec, 480, 360)
	defer tt.Close()
	tt.Frame()

	waitText := func(want string) {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			tt.Frame()
			if tt.HasText(want) {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for %q; texts=%v", want, tt.Texts())
	}

	if tt.HasText("Levels") || overlayOpen.Load() {
		t.Fatalf("expected popover initially closed, overlayOpen=%v texts=%v", overlayOpen.Load(), tt.Texts())
	}

	// 1. 点击触发器展开浮层，验证分组标题、副标题、勾选态与 overlay guard。
	if err := tt.Click("Open Filter"); err != nil {
		t.Fatalf("click Open Filter: %v", err)
	}
	tt.Frame()
	tt.Frame()

	for _, want := range []string{"Levels", "Error", "Fatal failures", "Warning", "12", "Actions", "Export Disabled", "Clear Logs"} {
		if !tt.HasText(want) {
			t.Fatalf("expected popover item %q visible, texts=%v", want, tt.Texts())
		}
	}
	if warnRect, ok := tt.Find("Warning"); !ok || warnRect.H > 34 {
		t.Fatalf("expected single-line trailingText menu item height <= 34, ok=%v rect=%+v", ok, warnRect)
	}
	if !overlayOpen.Load() || overlayEnters.Load() != 1 {
		t.Fatalf("expected overlayOpen=true enters=1, got open=%v enters=%d", overlayOpen.Load(), overlayEnters.Load())
	}
	if !tt.Checked("Error") || tt.Checked("Warning") {
		t.Fatalf("expected Error checked=true and Warning checked=false, got err=%v warn=%v", tt.Checked("Error"), tt.Checked("Warning"))
	}

	// 2. 点击 keepOpen checkbox 项：保持浮层展开、不触发 onClose、热更新勾选态且不重入 enterOverlay。
	if err := tt.Click("Warning"); err != nil {
		t.Fatalf("click Warning checkbox: %v", err)
	}
	tt.Frame()
	tt.Frame()

	if !tt.HasText("open=true|err=true|warn=true|rpc=idle") {
		t.Fatalf("expected Warning toggled while popover remains open, texts=%v", tt.Texts())
	}
	if !tt.HasText("events=select:warn") {
		t.Fatalf("expected keepOpen checkbox not to fire onClose, texts=%v", tt.Texts())
	}
	if !tt.Checked("Warning") {
		t.Fatal("expected Warning checked state updated to true after keepOpen toggle")
	}
	if !overlayOpen.Load() || overlayEnters.Load() != 1 {
		t.Fatalf("expected keepOpen toggle not to churn overlay guard, open=%v enters=%d", overlayOpen.Load(), overlayEnters.Load())
	}

	// 3. 点击禁用项不应触发回调或关闭浮层。
	if err := tt.Click("Export Disabled"); err != nil {
		t.Fatalf("click Export Disabled: %v", err)
	}
	tt.Frame()
	if !tt.HasText("events=select:warn") || !overlayOpen.Load() {
		t.Fatalf("disabled item click must be ignored, overlayOpen=%v texts=%v", overlayOpen.Load(), tt.Texts())
	}

	// 4. 点击普通危险项（keepOpen=false）：先回调 onClose 再回调 onSelect，刷新手势让 rpcWithGesture 成功，并退出 overlay。
	if err := tt.Click("Clear Logs"); err != nil {
		t.Fatalf("click Clear Logs: %v", err)
	}
	waitText("open=false|err=true|warn=true|rpc=rpc:true")
	if !tt.HasText("events=select:warn,close,select:clear") {
		t.Fatalf("expected onClose called before onSelect for normal item, texts=%v", tt.Texts())
	}
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if tt.HasText("Clear Logs") {
		t.Fatalf("expected popover closed and removed after normal item selection, texts=%v", tt.Texts())
	}
	if overlayOpen.Load() {
		t.Fatal("expected overlayOpen=false after popover closed")
	}

	// 5. 再次打开后按 Escape 关闭浮层并清理 overlay guard。
	if err := tt.Click("Open Filter"); err != nil {
		t.Fatalf("re-open filter popover: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if !tt.HasText("Clear Logs") || !overlayOpen.Load() {
		t.Fatalf("expected popover re-opened, overlayOpen=%v texts=%v", overlayOpen.Load(), tt.Texts())
	}

	tt.Key(0, ui.KeyEscape)
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if !tt.HasText("events=select:warn,close,select:clear,close") {
		t.Fatalf("expected Escape to trigger onClose, texts=%v", tt.Texts())
	}
	if tt.HasText("Clear Logs") {
		t.Fatalf("expected popover closed after Escape, texts=%v", tt.Texts())
	}
	if overlayOpen.Load() {
		t.Fatal("expected overlayOpen=false after Escape close")
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("unexpected untracked signal reads: %v", u)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("unexpected static effects: %v", se)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Fatalf("unexpected owned writes: %v", ow)
	}
}

func TestPlumePopoverAndScrollViewTypeDefsExported(t *testing.T) {
	dts, err := GeneratePluginTypeDefs()
	if err != nil {
		t.Fatalf("GeneratePluginTypeDefs failed: %v", err)
	}
	for _, needle := range []string{
		"export function PlumePopover",
		"open?:",
		"placement?:",
		"align?:",
		"width?:",
		"maxHeight?:",
		"items?:",
		"onClose?:",
		"onSelect?:",
		"export function PlumeScrollView",
		"followBottom?:",
		"scrollToY?:",
		"scrollSeq?:",
		"onScroll?:",
		"codeBg:",
		"codeFg:",
		"radiusSM:",
		"radiusXS:",
	} {
		if !strings.Contains(dts, needle) {
			t.Fatalf("generated .d.ts missing %q\n%s", needle, dts)
		}
	}
}

func TestPlumeToolbarTextFieldAndScrollSplitNoOverflow(t *testing.T) {
	src := `
import { Box, Column, Row, Text } from "mygo/ui"
import { PlumeIconButton, PlumePopover, PlumeScrollView, PlumeTextField } from "mygo/go"

export default function ToolbarSplitDemo() {
  return (
    <Column style={{ width: "fill", height: "fill" }}>
      <Row style={{ width: "fill", noShrink: true, padding: [6, 8, 6, 8], gap: 4, align: "center" }}>
        <PlumeTextField
          key="tb-search"
          value=""
          label="Search"
          placeholder="Search"
          prefixIcon="search"
          height={28}
          cardBg
          clearable
          style={{ width: "auto", grow: 1, minWidth: 0 }}
        />
        <PlumePopover key="tb-filter" open={false} items="[]" onClose={() => {}}>
          <PlumeIconButton key="tb-filter-btn" icon="list-filter" label="Filter" size={28} iconSize={14} />
        </PlumePopover>
        <PlumeIconButton key="tb-refresh-btn" icon="refresh-cw" label="Refresh" size={28} iconSize={14} />
        <PlumePopover key="tb-export" open={false} items="[]" onClose={() => {}}>
          <PlumeIconButton key="tb-export-btn" icon="download" label="Export" size={28} iconSize={14} />
        </PlumePopover>
      </Row>
      <Row style={{ width: "fill", grow: 1, minWidth: 0, minHeight: 0, align: "stretch" }}>
        <PlumeScrollView key="split-list" style={{ width: "auto", grow: 1, minWidth: 0, height: "fill" }}>
          <Text>ListPane</Text>
        </PlumeScrollView>
        <Box key="split-detail" label="DetailPane" style={{ width: 160, noShrink: true, height: "fill" }}>
          <Text>DetailPane</Text>
        </Box>
      </Row>
    </Column>
  )
}
`
	uiDir, assets := writeStagedTSXFixture(t, map[string]string{"ToolbarSplitDemo.tsx": src})
	var seq atomic.Uint64
	ctrl := New(Host{
		Lifecycle: SurfaceLifecycleHost{
			StagedUIAssets: func(pluginID string) (string, string, []pluginapi.AssetDigest, bool) {
				return uiDir, "gen-tb", assets, pluginID == "com.example.tb"
			},
			AllocateMountSeq: func() uint64 { return seq.Add(1) },
			MountUI: func(_ context.Context, _ string, _ pluginapi.UIMountRequest) (json.RawMessage, string, error) {
				return nil, "inst-tb", nil
			},
			OnError: func(_ string, err error) {
				t.Errorf("unexpected tsx runtime error: %v", err)
			},
			Locale: func() string { return "en" },
		},
	})
	defer ctrl.Close()

	spec := MountSpec{
		PluginID:   "com.example.tb",
		Origin:     "local",
		Generation: "gen-tb",
		SurfaceID:  "tb-surface-1",
		SlotID:     "tb",
		SlotKind:   pluginapi.UISlotPanel,
		UISlot:     uischema.SlotPanel,
		Entry:      "ui/ToolbarSplitDemo.tsx",
	}

	tt := mountInteractionTestSurface(t, ctrl, spec, 420, 300)
	defer tt.Close()

	tt.Frame()
	tt.Frame()

	for _, lbl := range []string{"Filter", "Refresh", "Export"} {
		r, ok := tt.Find(lbl)
		if !ok {
			t.Fatalf("expected toolbar button %q visible", lbl)
		}
		if r.W < 27 || r.W > 29 {
			t.Fatalf("expected toolbar button %q width ~28, got %+v", lbl, r)
		}
		if r.X+r.W > 420.5 {
			t.Fatalf("expected toolbar button %q inside 420px viewport, got %+v", lbl, r)
		}
	}
	searchRect, ok := tt.Find("Search")
	if !ok || searchRect.W < 200 || searchRect.W > 320 {
		t.Fatalf("expected flexible search input width in [200,320], ok=%v rect=%+v", ok, searchRect)
	}
	detailRect, ok := tt.Find("DetailPane")
	if !ok || detailRect.W < 159 || detailRect.X+detailRect.W > 420.5 {
		t.Fatalf("expected split detail pane width=160 inside 420px viewport, ok=%v rect=%+v", ok, detailRect)
	}
}
