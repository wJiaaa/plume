// rose_test.go 验证三叶玫瑰曲线 r = cos 3θ 几何闭合性、减弱动效冻结与无头帧渲染稳定性。
package thinking

import (
	"bytes"
	"math"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestRoseCurveGeometryAndReducedMotion(t *testing.T) {
	x0, y0 := roseShaderPt(0)
	xPi, yPi := roseShaderPt(math.Pi)
	if math.Abs(float64(x0-xPi)) > 1e-4 || math.Abs(float64(y0-yPi)) > 1e-4 {
		t.Fatalf("三叶玫瑰在 [0, π] 应闭合: start=(%v,%v) end=(%v,%v)", x0, y0, xPi, yPi)
	}

	elapsedSig := ui.NewSignal(0.35)
	reducedSig := ui.NewSignal(false)
	scratch := &RoseScratch{}
	tt := ui.NewTester(func() {
		box := ui.Box().Style(s.Width(24), s.Height(24), s.Background(s.RGB(255, 255, 255)))
		box.Draw(func(p *ui.Painter, r ui.Rect) {
			PaintRoseFrame(p, r, elapsedSig.Peek(), s.RGB(20, 20, 20), reducedSig.Peek(), scratch)
		})
		ui.Watch(func() struct {
			e float64
			r bool
		} {
			return struct {
				e float64
				r bool
			}{e: elapsedSig.Get(), r: reducedSig.Get()}
		}, func(_, _ struct {
			e float64
			r bool
		}) {
			if box.Valid() {
				box.Repaint()
			}
		})
	}, 40, 40)
	defer tt.Close()

	tt.Frame()
	frameA := append([]byte(nil), tt.Image().Pix...)
	if scratch.raster.rgba == nil {
		t.Fatal("软件后端应绘制三叶玫瑰帧")
	}

	// 动态模式下随 elapsed 推进应呈现不同拖尾帧。
	elapsedSig.Set(1.25)
	tt.Frame()
	frameB := append([]byte(nil), tt.Image().Pix...)
	if bytes.Equal(frameA, frameB) {
		t.Fatal("动态三叶玫瑰随时间推进应更新拖尾像素")
	}

	// 减弱动效模式下应冻结在静态代表帧，不随 elapsed 变化。
	reducedSig.Set(true)
	elapsedSig.Set(0.35)
	tt.Frame()
	reducedA := append([]byte(nil), tt.Image().Pix...)
	elapsedSig.Set(2.15)
	tt.Frame()
	reducedB := append([]byte(nil), tt.Image().Pix...)
	if !bytes.Equal(reducedA, reducedB) {
		t.Fatal("减弱动效模式下三叶玫瑰应冻结静态帧，不应随 elapsed 变化")
	}
}

func TestDrawWaitIndicatorRoseHeadlessRender(t *testing.T) {
	tt := ui.NewTester(func() {
		ui.Box().Style(s.Padding(12), s.Background(s.RGB(255, 255, 255))).Children(func() {
			DrawWaitIndicator(
				"test-rose-wait",
				"rose",
				func() string { return "Thinking" },
				13,
				func() s.Color { return s.RGB(20, 20, 20) },
				func() s.Color { return s.RGBA(20, 20, 20, 0.52) },
				func() float32 { return 0 },
				func() bool { return false },
			)
		})
	}, 240, 80)
	defer tt.Close()

	tt.Advance(200 * time.Millisecond)
	if len(tt.Untracked()) > 0 {
		t.Fatalf("存在未追踪信号读取: %v", tt.Untracked())
	}
	if len(tt.StaticEffects()) > 0 {
		t.Fatalf("存在静态 Effect: %v", tt.StaticEffects())
	}
}

func TestRoseSoftwareRasterScratchReuseAndReducedMode(t *testing.T) {
	scratch := &RoseScratch{}
	reducedSig := ui.NewSignal(false)
	tt := ui.NewTester(func() {
		ui.Box().Style(s.Width(24), s.Height(24), s.Background(s.RGB(255, 255, 255))).Draw(func(p *ui.Painter, r ui.Rect) {
			PaintRoseFrame(p, r, 0.8, s.RGB(20, 20, 20), reducedSig.Peek(), scratch)
		})
	}, 40, 40)
	defer tt.Close()

	tt.Frame()
	firstRGBA := scratch.raster.rgba
	firstBmp := scratch.raster.bmp
	if firstRGBA == nil || firstBmp == nil {
		t.Fatal("软件后端应通过原生光栅化器分配可复用 RGBA 与 Bitmap 缓冲")
	}

	reducedSig.Set(true)
	tt.Frame()
	if scratch.raster.rgba != firstRGBA || scratch.raster.bmp != firstBmp {
		t.Fatal("同尺寸连续帧应复用 RGBA 与 Bitmap 缓冲而非反复分配")
	}
}
