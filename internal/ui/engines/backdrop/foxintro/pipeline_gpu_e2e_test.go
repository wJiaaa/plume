//go:build e2e

// pipeline_gpu_e2e_test.go 验证整段合成管线输出画面的透明度、外部界面贴图与光尘。
package foxintro

import (
	"context"
	"image"
	"image/color"
	"math"
	"testing"

	"github.com/egoist/mygo/plugins/render"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// TestPipelineAlphaTransparency 验证 0.1 秒窗口以外全透明；5.0 秒左上角透明度约 0.34（而非 1.0）。
func TestPipelineAlphaTransparency(t *testing.T) {
	sc := NewScene(SceneConfig{
		CanvasW:      2940,
		CanvasH:      1846,
		Scale:        2,
		Ground:       0,
		StartWindow:  [4]float64{536, 88, 1867, 1158},
		TargetWindow: [4]float64{290, 190, 2360, 1464},
		Radius:       16,
		FoxScale:     1,
	})
	for sc.Time() < 0.1-1e-9 {
		sc.Step(1.0 / 60.0)
	}
	f01 := sc.Frame()
	for sc.Time() < 5.0-1e-9 {
		sc.Step(1.0 / 60.0)
	}
	f50 := sc.Frame()

	imgs, rendererName, err := renderPipelineBatchGPU(2940, 1846, []FramePasses{f01, f50}, nil, nil)
	if err != nil {
		t.Skipf("当前环境无可用 GPU，跳过透明度验证：%v", err)
	}
	t.Logf("透明度校验后端：%s", rendererName)

	// 0.1 秒：避开窗口本体及其柔和投影长尾（shA = 0.5*exp(-sh/46)，约 460px 外降至 < 1/255），
	// 其余画布区域全部像素透明度必须为 0（真正全透明，无黑底残留）。
	img01 := imgs[0]
	win := f01.CompSc.Win
	nonZeroFar := 0
	var maxFarAlpha uint8
	for y := 0; y < 1846; y += 2 {
		for x := 0; x < 2940; x += 2 {
			dx := 0.0
			if float32(x) < win[0] {
				dx = float64(win[0] - float32(x))
			} else if float32(x) > win[0]+win[2] {
				dx = float64(float32(x) - (win[0] + win[2]))
			}
			dy := 0.0
			if float32(y) < win[1] {
				dy = float64(win[1] - float32(y))
			} else if float32(y) > win[1]+win[3]+52 {
				dy = float64(float32(y) - (win[1] + win[3] + 52))
			}
			if math.Hypot(dx, dy) < 460 {
				continue
			}
			a := img01.Pix[img01.PixOffset(x, y)+3]
			if a > maxFarAlpha {
				maxFarAlpha = a
			}
			if a > 1 {
				nonZeroFar++
			}
		}
	}
	corners := [][2]int{{8, 8}, {2930, 8}, {8, 1838}, {2930, 1838}}
	for _, c := range corners {
		off := img01.PixOffset(c[0], c[1])
		t.Logf("0.1s 角落 (%d,%d) RGBA=(%d,%d,%d,%d)", c[0], c[1],
			img01.Pix[off], img01.Pix[off+1], img01.Pix[off+2], img01.Pix[off+3])
		if img01.Pix[off+3] != 0 {
			t.Fatalf("0.1 秒远角 (%d,%d) 必须全透明，got alpha=%d", c[0], c[1], img01.Pix[off+3])
		}
	}
	t.Logf("0.1s 窗口投影外（>460px）maxAlpha=%d/255 nonZero=%d", maxFarAlpha, nonZeroFar)
	if nonZeroFar > 0 {
		t.Fatalf("0.1 秒窗口投影以外应全透明，检测到 %d 个非透明采样点（maxAlpha=%d）", nonZeroFar, maxFarAlpha)
	}

	// 核查未传 uiBitmap 时 5.0s 窗口左上角红灯位保持空白玻璃，不硬编码红黄绿灯。
	win50 := f50.CompSc.Win
	dotX := int(win50[0] + 24.0*win50[2]/1180.0)
	dotY := int(win50[1] + 24.0*win50[3]/732.0)
	dotOff := imgs[1].PixOffset(dotX, dotY)
	if int(imgs[1].Pix[dotOff])-int(imgs[1].Pix[dotOff+2]) > 30 {
		t.Fatalf("未传 uiBitmap 时窗口左上角应为空白玻璃，got RGB=(%d,%d,%d)",
			imgs[1].Pix[dotOff], imgs[1].Pix[dotOff+1], imgs[1].Pix[dotOff+2])
	}

	// 5.0 秒：左上角（y >= 0.09*H 即 y=200，smoothstep 已达 1.0，远离窗口和狐狸）透明度应约 0.34，绝非 1.0。
	img50 := imgs[1]
	aSample := float64(img50.Pix[img50.PixOffset(16, 200)+3]) / 255.0
	t.Logf("5.0s 左上角 (16,200) alpha=%.4f (期望约 0.34)", aSample)
	if math.Abs(aSample-0.34) > 0.03 {
		t.Fatalf("5.0 秒左上角透明度偏差过大：got %.4f，期望约 0.34", aSample)
	}
	// 同时核查顶边渐变起点 (16, 10) 接近全透明，说明没有实心黑底。
	aTop := float64(img50.Pix[img50.PixOffset(16, 10)+3]) / 255.0
	t.Logf("5.0s 顶边 (16,10) alpha=%.4f (期望接近 0)", aTop)
	if aTop > 0.05 {
		t.Fatalf("5.0 秒顶边 (16,10) 应接近透明，got %.4f", aTop)
	}

	// 验证非空光尘粒子（窗外光尘 + 窗内像素块）与外部 uiBitmap 路径可正常渲染且产生可见像素。
	testParts := []Particle{
		{X: 220, Y: 420, Age: 0.5, Life: 2.0, Size: 5.0, Color: [3]float32{1, 0.84, 0.6}, Kind: 0, Alpha: 0.9},
		{X: float64(win[0] + 200), Y: float64(1846 - (win[1] + 200)), Age: 0.3, Life: 1.5, Size: 10.0, Color: [3]float32{0.96, 0.54, 0.23}, Kind: 2, Alpha: 0.9},
	}
	ptImgs, _, err := renderPipelineBatchGPU(2940, 1846, []FramePasses{f50}, [][]Particle{testParts}, buildTestTrafficLightUI())
	if err != nil {
		t.Fatalf("带粒子与外部 UI 贴图渲染失败：%v", err)
	}
	// 外部 UI 贴图生效后，红灯中心 R 通道应明显高于 B 通道。
	uDotOff := ptImgs[0].PixOffset(dotX, dotY)
	if int(ptImgs[0].Pix[uDotOff])-int(ptImgs[0].Pix[uDotOff+2]) < 40 {
		t.Fatalf("传入 uiBitmap 后窗口左上角红灯未显现：RGB=(%d,%d,%d)",
			ptImgs[0].Pix[uDotOff], ptImgs[0].Pix[uDotOff+1], ptImgs[0].Pix[uDotOff+2])
	}
	// 窗外光尘位置应明显变亮。
	pOff0 := img50.PixOffset(220, 1846-420)
	pOff1 := ptImgs[0].PixOffset(220, 1846-420)
	if ptImgs[0].Pix[pOff1] <= img50.Pix[pOff0]+10 {
		t.Fatalf("窗外光尘未在画面上叠加发光：beforeR=%d afterR=%d", img50.Pix[pOff0], ptImgs[0].Pix[pOff1])
	}
}

// buildTestTrafficLightUI 构造仅含窗口左上角三颗 macOS 交通灯的最小外部 UI 测试位图，
// 供 28 时刻比对对齐参考图 comp.glsl 中 tl.x<84 && tl.y<38 的红黄绿灯采样。
func buildTestTrafficLightUI() *ui.Bitmap {
	const w, h = 1180, 732
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	// 低饱和暗底，确保仅高饱和三色圆点通过 sat 阈值混合。
	bg := color.RGBA{R: 30, G: 32, B: 43, A: 255}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, bg)
		}
	}
	dots := []struct {
		cx float64
		c  color.RGBA
	}{
		{24, color.RGBA{R: 0xFF, G: 0x6B, B: 0x62, A: 255}},
		{45, color.RGBA{R: 0xFF, G: 0xC0, B: 0x44, A: 255}},
		{66, color.RGBA{R: 0x35, G: 0xC7, B: 0x59, A: 255}},
	}
	const (
		cy = 24.0
		r  = 6.4
	)
	for _, d := range dots {
		for y := 14; y <= 34; y++ {
			for x := int(d.cx) - 10; x <= int(d.cx)+10; x++ {
				dist := math.Hypot(float64(x)+0.5-d.cx, float64(y)+0.5-cy)
				cov := clamp64(r+0.5-dist, 0, 1)
				if cov <= 0 {
					continue
				}
				img.SetRGBA(x, y, color.RGBA{
					R: uint8(math.Round(lerp64(float64(bg.R), float64(d.c.R), cov))),
					G: uint8(math.Round(lerp64(float64(bg.G), float64(d.c.G), cov))),
					B: uint8(math.Round(lerp64(float64(bg.B), float64(d.c.B), cov))),
					A: 255,
				})
			}
		}
	}
	return ui.NewBitmap(img)
}

func renderPipelineBatchGPU(w, h int, frames []FramePasses, parts [][]Particle, uiBmp *ui.Bitmap) ([]*image.RGBA, string, error) {
	out := make([]*image.RGBA, len(frames))
	pipe, err := TryNewPipeline(w, h, 1.0)
	if err != nil {
		return nil, "", err
	}
	var rendererName string

	comp := render.Composition{
		Width:      w,
		Height:     h,
		Scale:      1,
		Frames:     len(frames),
		Background: style.Transparent,
		View: func(f render.Frame) {
			var el ui.Element
			el = ui.Box().Style(style.Dynamic(func() style.Attr {
				_ = f.Index()
				el.Repaint()
				return style.Of(style.Width(float32(w)), style.Height(float32(h)))
			})).Draw(func(p *ui.Painter, r ui.Rect) {
				idx := f.Index()
				if idx < 0 || idx >= len(frames) {
					return
				}
				var ps []Particle
				if idx < len(parts) {
					ps = parts[idx]
				}
				pipe.Render(p, r, frames[idx], ps, uiBmp)
			})
		},
	}

	err := render.Frames(context.Background(), comp, render.Options{
		Renderer: render.GPU,
		Workers:  1,
		Progress: func(pr render.Progress) {
			rendererName = pr.Renderer
		},
	}, func(idx int, img *image.RGBA) error {
		out[idx] = img
		return nil
	})
	return out, rendererName, err
}
