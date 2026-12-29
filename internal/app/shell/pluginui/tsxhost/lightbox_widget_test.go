// lightbox_widget_test.go 回归验证 tsxhost 注册的 PlumeLightbox 全窗口原生图片灯箱组件：
//  1. GeneratePluginTypeDefs() 导出 PlumeLightbox 完整强类型 props；
//  2. 打开后通过全窗口 ui.Overlay 渲染原生 0.72 柔灰暗幕（连左侧边栏一同覆盖，不再是 0.92 死黑局部遮罩），
//     并正确驱动 SetSurfaceOverlayOpen 生命周期；
//  3. 顶栏真实 Lucide SVG 图标按钮（标注/复制/另存/关闭）、左下角缩放栏与多图切图回调全部工作，
//     关闭完成后回调 onCloseComplete 且零 Untracked/StaticEffects。
package tsxhost

import (
	"context"
	"encoding/json"
	"image/color"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"

	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func TestPlumeLightboxFullWindowScrimActionsSteppingAndCloseLifecycle(t *testing.T) {
	dts, err := GeneratePluginTypeDefs()
	if err != nil {
		t.Fatalf("GeneratePluginTypeDefs failed: %v", err)
	}
	for _, want := range []string{"PlumeLightbox", "originRect?: string", "onCloseComplete?:", "onIndexChange?:"} {
		if !strings.Contains(dts, want) {
			t.Fatalf("generated .d.ts missing %q", want)
		}
	}

	src := `
import { Box, Text, createSignal } from "mygo/ui"
import { PlumeButton, PlumeLightbox } from "mygo/go"

export default function LightboxDemo() {
  const [open, setOpen] = createSignal(false)
  const [idx, setIdx] = createSignal(0)
  const [copied, setCopied] = createSignal(false)
  const [immClose, setImmClose] = createSignal(false)
  const [log, setLog] = createSignal("idle")
  const [closedDone, setClosedDone] = createSignal(0)

  const itemsJSON = JSON.stringify([
    { mediaRef: "media://_imagegen/one.png", title: "One" },
    { mediaRef: "media://_imagegen/two.png", title: "Two" },
  ])

  return (
    <Box style={{ width: "fill", height: "fill", background: "#ffffff" }}>
      <Text>{() => log() + "|idx=" + idx() + "|done=" + closedDone()}</Text>
      <PlumeButton
        text="OpenLB"
        onClick={() => {
          setImmClose(false)
          setOpen(true)
        }}
      />
      <PlumeLightbox
        key="demo-lb"
        open={open}
        index={idx}
        items={itemsJSON}
        originRect={JSON.stringify({ x: 260, y: 120, width: 120, height: 90 })}
        originRadius={10}
        immediateClose={immClose}
        copied={copied}
        onClose={() => {
          setLog("closed")
          setOpen(false)
        }}
        onCloseComplete={() => setClosedDone((n) => n + 1)}
        onIndexChange={(next: number) => {
          setIdx(next)
          setLog("step:" + next)
        }}
        onCopy={(cur: number) => {
          setCopied(true)
          setLog("copy:" + cur)
        }}
        onSaveAs={(cur: number) => setLog("save:" + cur)}
        onAnnotate={(cur: number) => {
          setImmClose(true)
          setOpen(false)
          setLog("annotate:" + cur)
        }}
      />
    </Box>
  )
}
`
	uiDir, assets := writeStagedTSXFixture(t, map[string]string{"LightboxDemo.tsx": src})
	redBmp := makeTSXFlightTestBitmap(t, 320, 220, color.RGBA{R: 225, G: 55, B: 55, A: 255})
	blueBmp := makeTSXFlightTestBitmap(t, 320, 220, color.RGBA{R: 45, G: 110, B: 230, A: 255})

	var overlayOpen atomic.Bool
	ctrl := New(Host{
		Lifecycle: SurfaceLifecycleHost{
			StagedUIAssets: func(pluginID string) (string, string, []pluginapi.AssetDigest, bool) {
				return uiDir, "gen-1", assets, pluginID == "com.plumeai.lbdemo"
			},
			MountUI: func(_ context.Context, _ string, _ pluginapi.UIMountRequest) (json.RawMessage, string, error) {
				return nil, "inst-1", nil
			},
			SetSurfaceOverlayOpen: func(_ string, open bool) {
				overlayOpen.Store(open)
			},
			Locale: func() string { return "en" },
		},
		Media: MediaHost{
			ResolveImageRef: func(_ string, ref string, _ int) (*ui.Bitmap, bool) {
				switch ref {
				case "media://_imagegen/one.png":
					return redBmp, true
				case "media://_imagegen/two.png":
					return blueBmp, true
				default:
					return nil, false
				}
			},
		},
	})
	defer ctrl.Close()

	spec := MountSpec{
		PluginID:   "com.plumeai.lbdemo",
		Origin:     "local",
		Generation: "gen-1",
		SurfaceID:  "ext:com.plumeai.lbdemo:page",
		SlotID:     "page",
		SlotKind:   pluginapi.UISlotPage,
		UISlot:     uischema.SlotPage,
		Entry:      "ui/LightboxDemo.tsx",
		Title:      "Lightbox Demo",
	}

	// 左侧模拟 180px 亮白侧边栏，右侧挂载 TSX 插件页面：验证 PlumeLightbox 覆盖全窗口而非只盖右侧。
	tt := ui.NewTester(func() {
		pal := ui.NewMemo(func() theme.Palette { return theme.Compute(false, theme.AccentBlue, 0.5) })
		theme.Bind(pal)
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.RGB(255, 255, 255))).Children(func() {
			ui.Box().Key("fake-sidebar").Style(s.Width(180), s.Height(s.Fill), s.Background(s.RGB(255, 255, 255)))
			ui.Column().Style(s.Grow(1), s.Height(s.Fill)).Children(func() {
				ctrl.Render(spec, true)
			})
		})
	}, 900, 600)
	defer tt.Close()

	if overlayOpen.Load() {
		t.Fatal("overlay must stay closed before opening lightbox")
	}

	if err := tt.Click("OpenLB"); err != nil {
		t.Fatalf("click OpenLB: %v", err)
	}
	// 推进超过 320ms 展开动效进入稳态。
	tt.Advance(450 * time.Millisecond)

	if !overlayOpen.Load() {
		t.Fatal("expected SetSurfaceOverlayOpen(true) while lightbox is open")
	}

	// 验证左侧边栏区域（x=40, y=40）已被全窗口 0.72 暗幕覆盖（在纯白底上混色约 RGB 71，远非纯白 255 也不是 0.92 漆黑 20）。
	sidebarPx := tt.Image().RGBAAt(40, 40)
	if sidebarPx.R < 55 || sidebarPx.R > 90 || sidebarPx.G < 55 || sidebarPx.G > 90 || sidebarPx.B < 55 || sidebarPx.B > 90 {
		t.Fatalf("expected full-window 0.72 scrim over white sidebar (~71,71,71), got RGBA(%d,%d,%d,%d)",
			sidebarPx.R, sidebarPx.G, sidebarPx.B, sidebarPx.A)
	}

	enMsgs := locales.In("en")

	// 验证关闭按钮渲染的是真实 × 矢量（按钮中心应有白色交叉像素，而非仅顶边一条横杠）。
	closeBounds, ok := tt.Find(enMsgs.LightboxCloseLabel())
	if !ok {
		t.Fatalf("expected close button %q mounted in topbar", enMsgs.LightboxCloseLabel())
	}
	img := tt.Image()
	cx, cy := int(closeBounds.X+closeBounds.W/2), int(closeBounds.Y+closeBounds.H/2)
	centerWhite := false
	for dy := -2; dy <= 2; dy++ {
		for dx := -2; dx <= 2; dx++ {
			px := img.RGBAAt(cx+dx, cy+dy)
			if px.R >= 180 && px.G >= 180 && px.B >= 180 {
				centerWhite = true
			}
		}
	}
	if !centerWhite {
		t.Fatalf("expected crisp centered X icon inside close button bounds=%+v", closeBounds)
	}

	// 验证多图翻页与缩放栏挂载。
	if !tt.HasText("1 / 2") {
		t.Fatalf("expected pager text 1 / 2, texts=%q", tt.Texts())
	}
	if err := tt.Click(enMsgs.LightboxNext()); err != nil {
		t.Fatalf("click next: %v", err)
	}
	tt.Advance(400 * time.Millisecond)
	if !tt.HasText("2 / 2") {
		t.Fatalf("expected pager text 2 / 2 after stepping, texts=%q", tt.Texts())
	}

	// 验证复制与另存回调按当前索引触发。
	if err := tt.Click(enMsgs.LightboxCopyLabel()); err != nil {
		t.Fatalf("click copy: %v", err)
	}
	tt.Frame()
	if !tt.HasText("copy:1|idx=1|done=0") {
		t.Fatalf("expected copy callback at idx 1, texts=%q", tt.Texts())
	}
	if err := tt.Click(enMsgs.LightboxSaveAsLabel()); err != nil {
		t.Fatalf("click save: %v", err)
	}
	tt.Frame()
	if !tt.HasText("save:1|idx=1|done=0") {
		t.Fatalf("expected save callback at idx 1, texts=%q", tt.Texts())
	}

	// 验证关闭按钮触发单段回飞并在完成后回调 onCloseComplete 与清理 overlay 状态。
	if err := tt.Click(enMsgs.LightboxCloseLabel()); err != nil {
		t.Fatalf("click close: %v", err)
	}
	tt.Advance(400 * time.Millisecond)
	if overlayOpen.Load() {
		t.Fatal("expected SetSurfaceOverlayOpen(false) after closing lightbox")
	}
	if !tt.HasText("closed|idx=1|done=1") {
		t.Fatalf("expected onCloseComplete fired after close flight, texts=%q", tt.Texts())
	}

	// 验证 immediateClose（标注交接）立即关闭并立刻回调 onCloseComplete。
	if err := tt.Click("OpenLB"); err != nil {
		t.Fatalf("re-open OpenLB: %v", err)
	}
	tt.Advance(400 * time.Millisecond)
	if err := tt.Click(enMsgs.AnnotateButton()); err != nil {
		t.Fatalf("click annotate: %v", err)
	}
	tt.Frame()
	if overlayOpen.Load() {
		t.Fatal("expected immediate close to clear overlay state immediately")
	}
	if !tt.HasText("annotate:1|idx=1|done=2") {
		t.Fatalf("expected immediateClose to fire onCloseComplete synchronously, texts=%q", tt.Texts())
	}

	if untracked := tt.Untracked(); len(untracked) > 0 {
		t.Fatalf("unexpected Untracked reads: %v", untracked)
	}
	if staticEff := tt.StaticEffects(); len(staticEff) > 0 {
		t.Fatalf("unexpected StaticEffects: %v", staticEff)
	}
}
