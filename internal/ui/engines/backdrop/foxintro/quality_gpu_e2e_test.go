//go:build e2e

// quality_gpu_e2e_test.go 在真实 GPU 管线下验证三档画质降档前后狐狸与窗口的像素位置不变性，
// 以及 Player 播放驱动在真实 GPU 渲染循环中自动触发两级画布切换。
package foxintro

import (
	"context"
	"fmt"
	"image"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/plugins/render"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type qualityTierSpec struct {
	name     string
	scale    float64
	foxScale float64
}

type renderedBounds struct {
	foxTop    int
	foxLeft   int
	foxRight  int
	winLeft   int
	winRight  int
	winTop    int
	winBottom int
}

// TestPipelineQualityTiersVisualParity 使用同一个 Pipeline 实例，将 2.4s、5.0s、6.6s 三个时刻
// 分别按 (2.0, 0.62)、(2.0, 0.50)、(1.5, 0.50) 三档画到同一块 2940×1846 目标画布上，
// 实测渲染出的狐狸头顶/左右外缘和窗口四边，断言档间偏移 ≤ 2 物理像素（≤ 1 逻辑像素），
// 并保存三档并排对比图到 PLUME_FOX_FULL_SHOTS_DIR。
func TestPipelineQualityTiersVisualParity(t *testing.T) {
	const (
		targetW = 2940
		targetH = 1846
		maxDiff = 2 // 2 个物理像素 = 1 个逻辑像素
	)

	moments := []float64{2.4, 5.0, 6.6}
	tiers := []qualityTierSpec{
		{name: "2.0x/0.62", scale: 2.0, foxScale: 0.62},
		{name: "2.0x/0.50", scale: 2.0, foxScale: 0.50},
		{name: "1.5x/0.50", scale: 1.5, foxScale: 0.50},
	}

	// 按每个时刻准备三档帧参数：同一时刻通过 SetResolution 切档，确保运动状态完全一致。
	frames := make([]FramePasses, 0, len(moments)*len(tiers))
	for _, targetT := range moments {
		sc := NewScene(SceneConfig{
			CanvasW:      targetW,
			CanvasH:      targetH,
			Scale:        2.0,
			Ground:       0,
			StartWindow:  [4]float64{536, 88, 1867, 1158},
			TargetWindow: [4]float64{290, 190, 2360, 1464},
			Radius:       16,
			FoxScale:     0.62,
		})
		for sc.Time() < targetT-1e-9 {
			sc.Step(1.0 / 60.0)
		}
		for _, tier := range tiers {
			cw := int(math.Round(1470.0 * tier.scale))
			ch := int(math.Round(923.0 * tier.scale))
			sc.SetResolution(cw, ch, tier.scale, 0, tier.foxScale)
			frames = append(frames, sc.Frame())
		}
	}

	// 全程复用同一个 Pipeline 实例，依次将三档离屏画布输出到同一块 2940×1846 目标。
	pipe := NewPipeline(targetW, targetH, 0.62)
	pipe.ForcePx = true
	rendered := make([]*image.RGBA, len(frames))
	var rendererName string

	comp := render.Composition{
		Width:      targetW,
		Height:     targetH,
		Scale:      1,
		Frames:     len(frames),
		Background: style.Transparent,
		View: func(f render.Frame) {
			var el ui.Element
			el = ui.Box().Style(style.Dynamic(func() style.Attr {
				_ = f.Index()
				el.Repaint()
				return style.Of(style.Width(float32(targetW)), style.Height(float32(targetH)))
			})).Draw(func(p *ui.Painter, r ui.Rect) {
				idx := f.Index()
				if idx < 0 || idx >= len(frames) {
					return
				}
				pipe.Render(p, r, frames[idx], nil, nil)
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
		rendered[idx] = img
		return nil
	})
	if err != nil {
		if strings.TrimSpace(os.Getenv("PLUME_FOX_REF")) != "" {
			t.Fatalf("三档画质 GPU 渲染失败：%v", err)
		}
		t.Skipf("当前环境无可用 GPU，跳过三档画质画面实测：%v", err)
	}
	t.Logf("三档画质实测后端：%s", rendererName)

	shotsDir := strings.TrimSpace(os.Getenv("PLUME_FOX_FULL_SHOTS_DIR"))

	for mi, targetT := range moments {
		baseIdx := mi * len(tiers)
		var bounds [3]renderedBounds
		var comps [3]*image.RGBA
		for ti, tier := range tiers {
			img := rendered[baseIdx+ti]
			bounds[ti] = measureRenderedBounds(t, img, targetT, tier.name)
			comps[ti], _ = compositeAndDownsamplePremul(img, 4, 128)
			t.Logf("[TIER t=%04.1f %s] fox=(top=%d, left=%d, right=%d) win=(L=%d, R=%d, T=%d, B=%d)",
				targetT, tier.name,
				bounds[ti].foxTop, bounds[ti].foxLeft, bounds[ti].foxRight,
				bounds[ti].winLeft, bounds[ti].winRight, bounds[ti].winTop, bounds[ti].winBottom)
		}

		if shotsDir != "" {
			shotPath := filepath.Join(shotsDir, fmt.Sprintf("tier-%04.1f.png", targetT))
			if err := saveThreeWayStrip(shotPath, comps[0], comps[1], comps[2]); err != nil {
				t.Fatalf("保存三档并排图 %s 失败：%v", shotPath, err)
			}
		}

		base := bounds[0]
		for ti := 1; ti < len(tiers); ti++ {
			cur := bounds[ti]
			checks := []struct {
				label string
				a, b  int
			}{
				{"foxTop", base.foxTop, cur.foxTop},
				{"foxLeft", base.foxLeft, cur.foxLeft},
				{"foxRight", base.foxRight, cur.foxRight},
				{"winLeft", base.winLeft, cur.winLeft},
				{"winRight", base.winRight, cur.winRight},
				{"winTop", base.winTop, cur.winTop},
				{"winBottom", base.winBottom, cur.winBottom},
			}
			for _, c := range checks {
				diff := absInt(c.a - c.b)
				if diff > maxDiff {
					t.Errorf("[TIER t=%04.1f %s vs %s] %s 偏移超限：%d vs %d（差 %d 物理像素 > %d）",
						targetT, tiers[0].name, tiers[ti].name, c.label, c.a, c.b, diff, maxDiff)
				}
			}
		}
	}
}

// TestPlayerLiveDowngradeGPU 在真实 GPU 渲染循环中运行 Player.AdvanceAndRender，
// 验证 0.95s 之后喂入 33.3ms 慢帧时两级降档均真实重建离屏画布并正常输出有效画面。
func TestPlayerLiveDowngradeGPU(t *testing.T) {
	pl := NewPlayer(PlayerConfig{
		LogicalW: 1470,
		LogicalH: 923,
		GroundPt: 0,
	})
	// 前 65 帧（~1.08s）喂 16.6ms 建立基线，之后 120 帧喂 33.3ms 触发两级降档。
	const (
		warmFrames = 65
		slowFrames = 120
		total      = warmFrames + slowFrames
	)
	var (
		sawFoxDrop   bool
		sawScaleDrop bool
		lastNonZero  int
	)

	comp := render.Composition{
		Width:      1470,
		Height:     923,
		Scale:      1,
		Frames:     total,
		Background: style.Transparent,
		View: func(f render.Frame) {
			var el ui.Element
			el = ui.Box().Style(style.Dynamic(func() style.Attr {
				_ = f.Index()
				el.Repaint()
				return style.Of(style.Width(1470), style.Height(923))
			})).Draw(func(p *ui.Painter, r ui.Rect) {
				idx := f.Index()
				frameMS := 16.6
				if idx >= warmFrames {
					frameMS = 33.3
				}
				prevFW, _ := pl.FoxCanvasSize()
				prevCW, _ := pl.CanvasSize()
				if pl.AdvanceAndRender(p, r, frameMS, nil) {
					fw, fh := pl.FoxCanvasSize()
					cw, ch := pl.CanvasSize()
					t.Logf("GPU 驱动帧 %d (t=%.2fs) 降档：main=%dx%d fox=%dx%d",
						idx, pl.Scene().Time(), cw, ch, fw, fh)
					if fw < prevFW {
						sawFoxDrop = true
					}
					if cw < prevCW {
						sawScaleDrop = true
					}
				}
			})
		},
	}

	err := render.Frames(context.Background(), comp, render.Options{
		Renderer: render.GPU,
		Workers:  1,
	}, func(idx int, img *image.RGBA) error {
		if idx == total-1 {
			lastNonZero = countNonTransparent(img)
		}
		return nil
	})
	if err != nil {
		if strings.TrimSpace(os.Getenv("PLUME_FOX_REF")) != "" {
			t.Fatalf("Player GPU 实时降档渲染失败：%v", err)
		}
		t.Skipf("当前环境无可用 GPU，跳过 Player 实时降档渲染验证：%v", err)
	}
	if !sawFoxDrop || !sawScaleDrop {
		t.Fatalf("GPU 驱动下两级降档未全部换画布：foxDrop=%v scaleDrop=%v", sawFoxDrop, sawScaleDrop)
	}
	cw, ch := pl.CanvasSize()
	fw, fh := pl.FoxCanvasSize()
	if cw != 2205 || ch != 1385 || fw != 1103 || fh != 693 {
		t.Fatalf("GPU 驱动降档终态画布尺寸不符：main=%dx%d fox=%dx%d", cw, ch, fw, fh)
	}
	if lastNonZero < 50000 {
		t.Fatalf("降档后输出画面异常空白：非透明像素仅 %d", lastNonZero)
	}
}

func measureRenderedBounds(t *testing.T, img *image.RGBA, moment float64, tier string) renderedBounds {
	t.Helper()
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	res := renderedBounds{
		foxTop:    h,
		foxLeft:   w,
		foxRight:  -1,
		winLeft:   w,
		winRight:  -1,
		winTop:    h,
		winBottom: -1,
	}

	// 1) 窗口四边：窗内 cov=1.0（alpha=255），窗外投影上限 0.50（alpha<=128），
	// 在无圆角与无狐狸遮挡的中段用 alpha >= 200 可精确定位窗口四条边。
	for y := 300; y <= 700; y++ {
		for x := 100; x < w/2; x++ {
			if img.Pix[img.PixOffset(x, y)+3] >= 200 {
				if x < res.winLeft {
					res.winLeft = x
				}
				break
			}
		}
		for x := w - 100; x > w/2; x-- {
			if img.Pix[img.PixOffset(x, y)+3] >= 200 {
				if x > res.winRight {
					res.winRight = x
				}
				break
			}
		}
	}
	for x := 1100; x <= 1800; x++ {
		for y := 10; y < h/2; y++ {
			if img.Pix[img.PixOffset(x, y)+3] >= 200 {
				if y < res.winTop {
					res.winTop = y
				}
				break
			}
		}
	}
	for x := 620; x <= 820; x++ {
		for y := 1000; y < h-10; y++ {
			if img.Pix[img.PixOffset(x, y)+3] < 200 {
				if y-1 > res.winBottom {
					res.winBottom = y - 1
				}
				break
			}
		}
	}

	// 2) 狐狸头顶、左外缘、右外缘：狐狸实体像素满足高不透明度（alpha >= 230）
	// 且呈鲜明暖橙色（R >= 100 && R-B >= 55），可完全排除窗外半透明泛光与底部暖光（swell），
	// 同时按每行/每列至少 3 像素统计实体边界以排除单根孤立毛尖。
	rowHits := make([]int, h)
	colHits := make([]int, w)
	for y := 600; y < h-4; y++ {
		for x := 600; x < w-600; x++ {
			off := img.PixOffset(x, y)
			r := int(img.Pix[off])
			bCh := int(img.Pix[off+2])
			a := int(img.Pix[off+3])
			if a >= 230 && r >= 100 && r-bCh >= 55 {
				rowHits[y]++
				colHits[x]++
			}
		}
	}
	for y := 600; y < h-4; y++ {
		if rowHits[y] >= 3 {
			res.foxTop = y
			break
		}
	}
	for x := 600; x < w-600; x++ {
		if colHits[x] >= 3 {
			res.foxLeft = x
			break
		}
	}
	for x := w - 601; x >= 600; x-- {
		if colHits[x] >= 3 {
			res.foxRight = x
			break
		}
	}

	if res.foxRight < 0 || res.winRight < 0 {
		t.Fatalf("未能测出 [t=%04.1f %s] 的有效边界：%+v", moment, tier, res)
	}
	return res
}

func saveThreeWayStrip(path string, a, b, c *image.RGBA) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	w, h := a.Bounds().Dx(), a.Bounds().Dy()
	out := image.NewRGBA(image.Rect(0, 0, w*3, h))
	srcs := [3]*image.RGBA{a, b, c}
	for i, src := range srcs {
		xOff := i * w
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				so := src.PixOffset(x, y)
				do := out.PixOffset(xOff+x, y)
				copy(out.Pix[do:do+4], src.Pix[so:so+4])
			}
		}
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return png.Encode(f, out)
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// TestPipelineBandingCheck 在 5.0s、8.7s、11.5s 三个时刻截取窗口右下方 300×300 无狐狸阴影/光晕区域，
// 将样片与原生图叠中灰底后同倍数拉高对比度并排输出到 banding-*.png，用于核验 8 位画布去色带效果。
func TestPipelineBandingCheck(t *testing.T) {
	refDir := strings.TrimSpace(os.Getenv("PLUME_FOX_REF"))
	shotsDir := strings.TrimSpace(os.Getenv("PLUME_FOX_FULL_SHOTS_DIR"))
	if refDir == "" || shotsDir == "" {
		t.Skip("未设置 PLUME_FOX_REF 或 PLUME_FOX_FULL_SHOTS_DIR，跳过高对比色带核验图生成")
	}

	keys := []string{"05.0", "08.7", "11.5"}
	targets := []float64{5.0, 8.7, 11.5}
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
	frames := make([]FramePasses, len(keys))
	for i, targetT := range targets {
		for sc.Time() < targetT-1e-9 {
			sc.Step(1.0 / 60.0)
		}
		frames[i] = sc.Frame()
	}

	imgs, _, err := renderPipelineBatchGPU(2940, 1846, frames, nil, buildTestTrafficLightUI())
	if err != nil {
		t.Fatalf("GPU 渲染去色带核验时刻失败：%v", err)
	}

	const (
		cropSize = 300
		gain     = 6.0
	)
	for i, k := range keys {
		refNRGBA, err := loadPNGAsNRGBA(filepath.Join(refDir, k+"-full.png"))
		if err != nil {
			t.Fatalf("读取参考图 %s-full.png 失败：%v", k, err)
		}
		win := frames[i].CompSc.Win
		// 取窗口右下方外侧 300×300（靠近窗口右下角阴影与底部光晕渐变区，完全避开中央狐狸）。
		x0 := int(win[0]+win[2]) - 40
		y0 := int(win[1]+win[3]) - 20
		if x0+cropSize > 2940 {
			x0 = 2940 - cropSize
		}
		if y0+cropSize > 1846 {
			y0 = 1846 - cropSize
		}

		refCrop := compositeCropNRGBA(refNRGBA, x0, y0, cropSize, cropSize, 128)
		natCrop := compositeCropPremul(imgs[i], x0, y0, cropSize, cropSize, 128)
		meanRef := meanRGBOfImage(refCrop)
		refBoost := boostContrast(refCrop, meanRef, gain)
		natBoost := boostContrast(natCrop, meanRef, gain)

		outPath := filepath.Join(shotsDir, "banding-"+k+".png")
		if err := saveTwoWayStrip(outPath, refBoost, natBoost); err != nil {
			t.Fatalf("保存高对比色带对照图 %s 失败：%v", outPath, err)
		}
		t.Logf("[BANDING t=%s] crop=(%d,%d,%dx%d) gain=%.0fx saved=%s", k, x0, y0, cropSize, cropSize, gain, outPath)
	}
}

func compositeCropNRGBA(src *image.NRGBA, x0, y0, w, h int, bg uint8) *image.RGBA {
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	bgF := float64(bg)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			so := src.PixOffset(x0+x, y0+y)
			a := float64(src.Pix[so+3]) / 255.0
			do := out.PixOffset(x, y)
			out.Pix[do+0] = uint8(math.Round(float64(src.Pix[so+0])*a + bgF*(1-a)))
			out.Pix[do+1] = uint8(math.Round(float64(src.Pix[so+1])*a + bgF*(1-a)))
			out.Pix[do+2] = uint8(math.Round(float64(src.Pix[so+2])*a + bgF*(1-a)))
			out.Pix[do+3] = 255
		}
	}
	return out
}

func compositeCropPremul(src *image.RGBA, x0, y0, w, h int, bg uint8) *image.RGBA {
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	bgF := float64(bg)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			so := src.PixOffset(x0+x, y0+y)
			a := float64(src.Pix[so+3]) / 255.0
			do := out.PixOffset(x, y)
			out.Pix[do+0] = uint8(math.Round(clamp64(float64(src.Pix[so+0])+bgF*(1-a), 0, 255)))
			out.Pix[do+1] = uint8(math.Round(clamp64(float64(src.Pix[so+1])+bgF*(1-a), 0, 255)))
			out.Pix[do+2] = uint8(math.Round(clamp64(float64(src.Pix[so+2])+bgF*(1-a), 0, 255)))
			out.Pix[do+3] = 255
		}
	}
	return out
}

func meanRGBOfImage(img *image.RGBA) [3]float64 {
	b := img.Bounds()
	var s [3]float64
	n := float64(b.Dx() * b.Dy())
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			o := img.PixOffset(x, y)
			s[0] += float64(img.Pix[o+0])
			s[1] += float64(img.Pix[o+1])
			s[2] += float64(img.Pix[o+2])
		}
	}
	return [3]float64{s[0] / n, s[1] / n, s[2] / n}
}

func boostContrast(img *image.RGBA, pivot [3]float64, gain float64) *image.RGBA {
	b := img.Bounds()
	out := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	for y := 0; y < b.Dy(); y++ {
		for x := 0; x < b.Dx(); x++ {
			so := img.PixOffset(b.Min.X+x, b.Min.Y+y)
			do := out.PixOffset(x, y)
			for c := 0; c < 3; c++ {
				v := 128.0 + (float64(img.Pix[so+c])-pivot[c])*gain
				out.Pix[do+c] = uint8(math.Round(clamp64(v, 0, 255)))
			}
			out.Pix[do+3] = 255
		}
	}
	return out
}

func saveTwoWayStrip(path string, left, right *image.RGBA) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	w, h := left.Bounds().Dx(), left.Bounds().Dy()
	out := image.NewRGBA(image.Rect(0, 0, w*2+4, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			copy(out.Pix[out.PixOffset(x, y):out.PixOffset(x, y)+4], left.Pix[left.PixOffset(x, y):left.PixOffset(x, y)+4])
			copy(out.Pix[out.PixOffset(w+4+x, y):out.PixOffset(w+4+x, y)+4], right.Pix[right.PixOffset(x, y):right.PixOffset(x, y)+4])
		}
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return png.Encode(f, out)
}
