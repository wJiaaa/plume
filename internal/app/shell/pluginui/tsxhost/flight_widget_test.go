// flight_widget_test.go 回归验证 tsxhost 注册的 PlumeImageFlight 通用共享元素飞图组件：
//  1. 矩形字符串解析覆盖 el.bounds() JSON、短键 JSON 与 CSV 简写及非法值防御；
//  2. 真实 TSX 视图通过 ref + el.bounds() 驱动 open/close 飞行、fallbackRef→主图无缝渐进热切换与 onSettled 回调；
//  3. 飞行期间真实像素轨迹随时间单调移动，落定后卸载画布（0fps 零残留），支持 ReduceMotion 瞬切与零 StaticEffects/Untracked；
//  4. GeneratePluginTypeDefs() 自动导出 PlumeImageFlight 完整强类型 props（含 onSettled 与 fallbackRef）。
package tsxhost

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"

	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

func makeTSXFlightTestBitmap(t *testing.T, w, h int, col color.RGBA) *ui.Bitmap {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, col)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	src, err := ui.DecodeImage(buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	bmp, ok := src.(*ui.Bitmap)
	if !ok {
		t.Fatalf("expected *ui.Bitmap, got %T", src)
	}
	return bmp
}

func countFlightColorPixels(img *image.RGBA, match func(color.RGBA) bool) (rect image.Rectangle, count int) {
	if img == nil {
		return image.Rectangle{}, 0
	}
	b := img.Bounds()
	minX, minY := b.Max.X, b.Max.Y
	maxX, maxY := b.Min.X, b.Min.Y
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if match(img.RGBAAt(x, y)) {
				count++
				if x < minX {
					minX = x
				}
				if y < minY {
					minY = y
				}
				if x+1 > maxX {
					maxX = x + 1
				}
				if y+1 > maxY {
					maxY = y + 1
				}
			}
		}
	}
	if count == 0 {
		return image.Rectangle{}, 0
	}
	return image.Rect(minX, minY, maxX, maxY), count
}

func isFlightRed(c color.RGBA) bool {
	return c.R >= 180 && c.G <= 95 && c.B <= 95
}

func isFlightBlue(c color.RGBA) bool {
	return c.B >= 180 && c.R <= 95 && c.G <= 115
}

func TestParseFlightRectStringFormats(t *testing.T) {
	r, rad, ok := parseFlightRectString(`{"x":12,"y":34,"width":120,"height":90,"radius":10}`)
	if !ok || r != (ui.Rect{X: 12, Y: 34, W: 120, H: 90}) || rad != 10 {
		t.Fatalf("解析 el.bounds() JSON 失败：rect=%+v rad=%.1f ok=%v", r, rad, ok)
	}

	r, rad, ok = parseFlightRectString(`{"x":5,"y":6,"w":80,"h":60}`)
	if !ok || r != (ui.Rect{X: 5, Y: 6, W: 80, H: 60}) || rad != 0 {
		t.Fatalf("解析短键 JSON 失败：rect=%+v rad=%.1f ok=%v", r, rad, ok)
	}

	r, rad, ok = parseFlightRectString("20, 40, 160, 120, 14")
	if !ok || r != (ui.Rect{X: 20, Y: 40, W: 160, H: 120}) || rad != 14 {
		t.Fatalf("解析 CSV 矩形失败：rect=%+v rad=%.1f ok=%v", r, rad, ok)
	}

	for _, bad := range []string{"", "   ", "[object Object]", "{bad", "1,2,3", "1,2,x,4"} {
		if _, _, ok := parseFlightRectString(bad); ok {
			t.Fatalf("非法矩形字符串 %q 不应解析成功", bad)
		}
	}
}

func TestPlumeImageFlightTSXOpenCloseFallbackAndProgressiveSwap(t *testing.T) {
	src := `
import { Box, Column, Row, Text, createSignal } from "mygo/ui"
import { PlumeButton, PlumeImageFlight } from "mygo/go"

export default function SharedFlightDemo() {
  const [phase, setPhase] = createSignal("")
  const [flightKey, setFlightKey] = createSignal("item-1")
  const [mediaRef, setMediaRef] = createSignal("")
  const [fallbackRef, setFallbackRef] = createSignal("")
  const [fromRect, setFromRect] = createSignal("")
  const [toRect, setToRect] = createSignal("")
  const [status, setStatus] = createSignal("idle")

  let sourceEl: any = null
  let targetEl: any = null
  let settledCount = 0

  const startOpen = () => {
    const sb = sourceEl ? sourceEl.bounds() : null
    const tb = targetEl ? targetEl.bounds() : null
    if (!sb || !tb) return
    setFromRect(JSON.stringify(sb))
    setToRect(JSON.stringify(tb))
    setMediaRef("asset://primary-1")
    setFallbackRef("asset://preview-1")
    setFlightKey("open-" + (settledCount + 1))
    setPhase("open")
  }

  const startClose = () => {
    const sb = sourceEl ? sourceEl.bounds() : null
    const tb = targetEl ? targetEl.bounds() : null
    if (!sb || !tb) return
    setFromRect(JSON.stringify(tb))
    setToRect(JSON.stringify(sb))
    setMediaRef("asset://primary-1")
    setFallbackRef("asset://preview-1")
    setFlightKey("close-" + (settledCount + 1))
    setPhase("close")
  }

  return (
    <Column style={{ width: "fill", height: "fill", padding: 16, gap: 12 }}>
      <Row style={{ width: "fill", gap: 8, align: "center" }}>
        <PlumeButton text="Open Flight" tone="card" size="sm" onClick={startOpen} />
        <PlumeButton text="Close Flight" tone="card" size="sm" onClick={startClose} />
        <Text>{() => status()}</Text>
      </Row>
      <Row style={{ width: "fill", height: 420, gap: 40, align: "start" }}>
        <Box
          ref={(el: any) => { sourceEl = el }}
          style={{ width: 100, height: 80 }}
        />
        <Box
          ref={(el: any) => { targetEl = el }}
          style={{ width: 400, height: 300 }}
        />
      </Row>
      <PlumeImageFlight
        key="shared-flight-layer"
        phase={phase()}
        flightKey={flightKey()}
        mediaRef={mediaRef()}
        fallbackRef={fallbackRef()}
        from={fromRect()}
        to={toRect()}
        fromRadius={10}
        toRadius={16}
        overlay={true}
        zIndex={6}
        onSettled={(p: string) => {
          settledCount += 1
          setStatus("settled:" + p + ":" + settledCount)
        }}
      />
    </Column>
  )
}
`
	uiDir, assets := writeStagedTSXFixture(t, map[string]string{"SharedFlightDemo.tsx": src})
	previewBlue := makeTSXFlightTestBitmap(t, 120, 90, color.RGBA{R: 45, G: 85, B: 225, A: 255})
	primaryRed := makeTSXFlightTestBitmap(t, 240, 180, color.RGBA{R: 225, G: 55, B: 55, A: 255})

	var seq atomic.Uint64
	var primaryReady atomic.Bool
	imageRevSig := ui.NewSignal[uint64](0)
	reducedSig := ui.NewSignal(false)
	localeSig := ui.NewSignal("en")

	ctrl := New(Host{
		StagedUIAssets: func(pluginID string) (string, string, []pluginapi.AssetDigest, bool) {
			return uiDir, "gen-1", assets, pluginID == "com.acme.flight-demo"
		},
		AllocateMountSeq: func() uint64 { return seq.Add(1) },
		MountUI: func(_ context.Context, _ string, _ pluginapi.UIMountRequest) (json.RawMessage, string, error) {
			return nil, "inst-1", nil
		},
		ResolveImageRef: func(pluginID, ref string) (*ui.Bitmap, bool) {
			if pluginID != "com.acme.flight-demo" {
				return nil, false
			}
			switch ref {
			case "asset://primary-1":
				if primaryReady.Load() {
					return primaryRed, true
				}
				return nil, false
			case "asset://preview-1":
				return previewBlue, true
			default:
				return nil, false
			}
		},
		ImageReadyRev: imageRevSig.Get,
		Locale:        localeSig.Get,
	})
	defer ctrl.Close()

	spec := MountSpec{
		PluginID:   "com.acme.flight-demo",
		Origin:     "local",
		Generation: "gen-1",
		SurfaceID:  "ext:com.acme.flight-demo:main",
		SlotID:     "main",
		SlotKind:   pluginapi.UISlotModal,
		UISlot:     uischema.SlotModal,
		Entry:      "ui/SharedFlightDemo.tsx",
		Title:      "Flight Demo",
	}

	tt := ui.NewTester(func() {
		pal := ui.NewMemo(func() theme.Palette { return theme.Compute(false, theme.AccentBlue, 0.5) })
		theme.Bind(pal)
		theme.BindPointerCursor(ui.NewSignal(true))
		theme.ApplyContext(pal.Peek())
		motion.Bind(ui.NewMemo(func() motion.Profile {
			if reducedSig.Get() {
				return motion.Profile{Reduced: true}
			}
			return motion.DefaultProfile()
		}))
		ctrl.Render(spec, true)
	}, 860, 560)
	defer tt.Close()

	// 1. 初始空闲态：零红/蓝飞行像素。
	tt.Frame()
	if _, rCnt := countFlightColorPixels(tt.Image(), isFlightRed); rCnt != 0 {
		t.Fatalf("空闲态不应绘制主图飞行像素，got=%d", rCnt)
	}
	if _, bCnt := countFlightColorPixels(tt.Image(), isFlightBlue); bCnt != 0 {
		t.Fatalf("空闲态不应绘制兜底图飞行像素，got=%d", bCnt)
	}

	// 2. 点击 Open Flight：主图尚未就绪，应立即用 fallbackRef（蓝色预览图）起飞零白闪。
	if err := tt.Click("Open Flight"); err != nil {
		t.Fatalf("click Open Flight: %v", err)
	}
	tt.Frame()
	fallbackBox, fallbackCnt := countFlightColorPixels(tt.Image(), isFlightBlue)
	if fallbackCnt == 0 || fallbackBox.Dx() < 95 || fallbackBox.Dx() >= 390 {
		t.Fatalf("主图未就绪时应由 fallbackRef 立即起飞：box=%v cnt=%d", fallbackBox, fallbackCnt)
	}

	// 中途主图解码完成：ImageReadyRev 递增后无缝热替换为红色主图并继续向目标推进。
	primaryReady.Store(true)
	imageRevSig.Set(1)
	tt.Advance(32 * time.Millisecond)
	tt.Frame()
	midRedBox, midRedCnt := countFlightColorPixels(tt.Image(), isFlightRed)
	if midRedCnt == 0 || midRedBox.Dx() <= fallbackBox.Dx() || midRedBox.Min.X <= fallbackBox.Min.X || midRedBox.Dx() > 405 {
		t.Fatalf("主图就绪后应中途无缝切换为主图并继续向右放大：fallback=%v midRed=%v cnt=%d", fallbackBox, midRedBox, midRedCnt)
	}

	// 推进至 320ms 落定：onSettled("open") 回传 TSX，且画布自动卸载（0fps 零残留）。
	tt.Advance(320 * time.Millisecond)
	tt.Frame()
	tt.Frame()
	if !tt.HasText("settled:open:1") {
		t.Fatalf("展开结束后应触发 TSX onSettled(\"open\")，texts=%q", tt.Texts())
	}
	if _, afterOpenCnt := countFlightColorPixels(tt.Image(), isFlightRed); afterOpenCnt != 0 {
		t.Fatalf("展开落定后应卸载覆盖层画布，got red pixels=%d", afterOpenCnt)
	}

	// 3. 点击 Close Flight：从目标缩回起点，结束后触发 onSettled("close") 并卸载画布。
	if err := tt.Click("Close Flight"); err != nil {
		t.Fatalf("click Close Flight: %v", err)
	}
	tt.Frame()
	tt.Advance(130 * time.Millisecond)
	tt.Frame()
	closeMidBox, closeMidCnt := countFlightColorPixels(tt.Image(), isFlightRed)
	if closeMidCnt == 0 || closeMidBox.Dx() <= 110 || closeMidBox.Dx() >= 390 {
		t.Fatalf("回飞中段像素应向起点收拢：box=%v cnt=%d", closeMidBox, closeMidCnt)
	}
	tt.Advance(180 * time.Millisecond)
	tt.Frame()
	tt.Frame()
	if !tt.HasText("settled:close:2") {
		t.Fatalf("回飞结束后应触发 TSX onSettled(\"close\")，texts=%q", tt.Texts())
	}
	if _, afterCloseCnt := countFlightColorPixels(tt.Image(), isFlightRed); afterCloseCnt != 0 {
		t.Fatalf("回飞结束后应卸载覆盖层画布，got red pixels=%d", afterCloseCnt)
	}

	// 4. 开启 ReduceMotion：点击 Open Flight 应瞬切落定，不绘制飞行帧且仍回调 onSettled("open")。
	reducedSig.Set(true)
	tt.Frame()
	if err := tt.Click("Open Flight"); err != nil {
		t.Fatalf("click Open Flight (reduced): %v", err)
	}
	tt.Frame()
	tt.Frame()
	if _, reducedCnt := countFlightColorPixels(tt.Image(), isFlightRed); reducedCnt != 0 {
		t.Fatalf("ReduceMotion=true 不应绘制飞行像素，got=%d", reducedCnt)
	}
	if !tt.HasText("settled:open:3") {
		t.Fatalf("ReduceMotion=true 应瞬切回调 onSettled(\"open\")，texts=%q", tt.Texts())
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("unexpected untracked signal reads: %v", u)
	}
	if w := tt.OwnedWrites(); len(w) > 0 {
		t.Fatalf("unexpected owned writes: %v", w)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("unexpected static effects: %v", se)
	}
}

func TestPlumeImageFlightTypeDefsExported(t *testing.T) {
	dts, err := GeneratePluginTypeDefs()
	if err != nil {
		t.Fatalf("GeneratePluginTypeDefs failed: %v", err)
	}
	for _, needle := range []string{
		"export function PlumeImageFlight",
		"fallbackRef?:",
		"clipViewport?:",
		"onSettled?:",
		"from?:",
		"to?:",
	} {
		if !strings.Contains(dts, needle) {
			t.Fatalf("generated .d.ts missing %q\n%s", needle, dts)
		}
	}
}
