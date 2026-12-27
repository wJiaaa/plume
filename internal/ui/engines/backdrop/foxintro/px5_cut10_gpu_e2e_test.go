//go:build e2e

// px5_cut10_gpu_e2e_test.go 为 px-5-cut10（防穿模、像素勾边、指头与五官边缘抗锯齿）导出全量真机 GPU 验收对比图并执行数值断言。
package foxintro

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"math"
	"os"
	"path/filepath"
	"testing"
)

func cut10ShotsDir(t *testing.T) string {
	t.Helper()
	dir := filepath.Join("..", "..", "..", "..", "..", "notes", "agy", "shots", "px-5-cut10")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("创建截图目录失败：%v", err)
	}
	return dir
}

func cut10SceneConfig(isLight bool) SceneConfig {
	cfg := storySceneConfig(isLight)
	cfg.FoxScale = 1.0
	return cfg
}

func cropRGBA(src *image.RGBA, rect image.Rectangle) *image.RGBA {
	w, h := rect.Dx(), rect.Dy()
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	b := src.Bounds()
	for y := 0; y < h; y++ {
		sy := rect.Min.Y + y
		if sy < b.Min.Y || sy >= b.Max.Y {
			continue
		}
		for x := 0; x < w; x++ {
			sx := rect.Min.X + x
			if sx < b.Min.X || sx >= b.Max.X {
				continue
			}
			out.SetRGBA(x, y, src.RGBAAt(sx, sy))
		}
	}
	return out
}

func nearestZoomRGBA(src *image.RGBA, rect image.Rectangle, zoom int) *image.RGBA {
	if zoom <= 1 {
		zoom = 1
	}
	w, h := rect.Dx(), rect.Dy()
	out := image.NewRGBA(image.Rect(0, 0, w*zoom, h*zoom))
	b := src.Bounds()
	for y := 0; y < h; y++ {
		sy := rect.Min.Y + y
		if sy < b.Min.Y || sy >= b.Max.Y {
			continue
		}
		for x := 0; x < w; x++ {
			sx := rect.Min.X + x
			if sx < b.Min.X || sx >= b.Max.X {
				continue
			}
			c := src.RGBAAt(sx, sy)
			for dy := 0; dy < zoom; dy++ {
				for dx := 0; dx < zoom; dx++ {
					out.SetRGBA(x*zoom+dx, y*zoom+dy, c)
				}
			}
		}
	}
	return out
}

func stitchLabeledGrid(tiles []*image.RGBA, labels []string, cols int, pad int, bg color.RGBA) *image.RGBA {
	if len(tiles) == 0 {
		return image.NewRGBA(image.Rect(0, 0, 1, 1))
	}
	tw := tiles[0].Bounds().Dx()
	th := tiles[0].Bounds().Dy()
	rows := (len(tiles) + cols - 1) / cols
	w := cols*tw + (cols+1)*pad
	h := rows*th + (rows+1)*pad
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(out, out.Bounds(), &image.Uniform{C: bg}, image.Point{}, draw.Src)
	for i, tile := range tiles {
		r := i / cols
		c := i % cols
		x0 := pad + c*(tw+pad)
		y0 := pad + r*(th+pad)
		draw.Draw(out, image.Rect(x0, y0, x0+tw, y0+th), tile, image.Point{}, draw.Src)
		if i < len(labels) {
			drawStoryLabel(out, x0+8, y0+8, labels[i])
		}
	}
	return out
}

// TestCut10ClipLightAndDarkGPU 导出第 1 项验收图：
// 1) 6.8s 到 11.9s 每 0.1s 一张 2 倍原生图（clip-light.png、clip-dark.png）；
// 2) 跳跃段 11.15s 到 12.35s 每 1/30s 一张 2 倍原生图（jump-light.png、jump-dark.png）。
func TestCut10ClipLightAndDarkGPU(t *testing.T) {
	shotsDir := cut10ShotsDir(t)
	const (
		dt      = 1.0 / 60.0
		cols    = 6
		gridPad = 4
	)

	themes := []struct {
		name     string
		isLight  bool
		bg       color.RGBA
		clipFile string
		jumpFile string
	}{
		{"light", true, color.RGBA{R: 232, G: 236, B: 244, A: 255}, "clip-light.png", "jump-light.png"},
		{"dark", false, color.RGBA{R: 24, G: 27, B: 34, A: 255}, "clip-dark.png", "jump-dark.png"},
	}

	renderSeries := func(themeName string, isLight bool, bg color.RGBA, times []float64, tileW, tileH int, outFile string) {
		cfg := cut10SceneConfig(isLight)
		sc := NewScene(cfg)
		homeBmp := loadStoryHomeBitmap(t, isLight)

		type snapMeta struct {
			label string
			crop  image.Rectangle
		}
		var frames []FramePasses
		var parts [][]Particle
		var metas []snapMeta

		for _, targetT := range times {
			for sc.Time() < targetT-1e-6 {
				sc.Step(dt)
			}
			fr := sc.Frame()
			frames = append(frames, fr)
			parts = append(parts, sc.Particles())

			orig := sc.Origin()
			scale := sc.FoxScaleValue()
			p := fr.Fox
			if !fr.HasFox {
				p = fr.Px
			}
			yBias := 0.35
			if p.Body > 0.5 {
				yBias = -0.35
			}
			headPxX := orig[0] + float64(p.HP[0])*scale
			headPxY := float64(cfg.CanvasH) - (orig[1] + (float64(p.HP[1])+yBias)*scale)
			x0 := int(math.Round(headPxX - float64(tileW)/2))
			y0 := int(math.Round(headPxY - float64(tileH)/2))
			if x0 < 0 {
				x0 = 0
			}
			if x0+tileW > cfg.CanvasW {
				x0 = cfg.CanvasW - tileW
			}
			if y0 < 0 {
				y0 = 0
			}
			if y0+tileH > cfg.CanvasH {
				y0 = cfg.CanvasH - tileH
			}
			metas = append(metas, snapMeta{
				label: fmt.Sprintf("t=%.2fs", targetT),
				crop:  image.Rect(x0, y0, x0+tileW, y0+tileH),
			})
		}

		imgs, rendererName, err := renderPipelineBatchGPU(cfg.CanvasW, cfg.CanvasH, frames, parts, homeBmp)
		if err != nil {
			t.Fatalf("[%s %s] GPU 渲染失败：%v", themeName, outFile, err)
		}

		tiles := make([]*image.RGBA, 0, len(imgs))
		labels := make([]string, 0, len(imgs))
		for i, img := range imgs {
			comp := compositeOverBackdrop(img, bg)
			tiles = append(tiles, cropRGBA(comp, metas[i].crop))
			labels = append(labels, metas[i].label)
		}

		sheet := stitchLabeledGrid(tiles, labels, cols, gridPad, color.RGBA{R: 48, G: 52, B: 60, A: 255})
		outPath := filepath.Join(shotsDir, outFile)
		savePNGFile(t, outPath, sheet)
		t.Logf("[用例 1.2 %s] 后端=%s 导出 %d 格 -> %s (%dx%d)",
			themeName, rendererName, len(tiles), outPath, sheet.Bounds().Dx(), sheet.Bounds().Dy())
	}

	var clipTimes []float64
	for stepIdx := 0; stepIdx <= 51; stepIdx++ {
		clipTimes = append(clipTimes, 6.8+float64(stepIdx)*0.1)
	}
	var jumpTimes []float64
	for stepIdx := 0; stepIdx <= 36; stepIdx++ {
		jumpTimes = append(jumpTimes, 11.15+float64(stepIdx)/30.0)
	}

	for _, th := range themes {
		renderSeries(th.name, th.isLight, th.bg, clipTimes, 2100, 1080, th.clipFile)
		renderSeries(th.name, th.isLight, th.bg, jumpTimes, 1280, 880, th.jumpFile)
	}
}

func projectWorldToScreen(orig [2]float64, scale float64, canvasH int, pt [3]float32) (float64, float64) {
	// 与 fox 着色器透视投影一致：ro=(0,0,7.5)，z=0 平面上 xy = p.xy * 7.5 / (7.5 - p.z)。
	dz := 7.5 - float64(pt[2])
	if dz < 0.5 {
		dz = 0.5
	}
	proj := 7.5 / dz
	sx := orig[0] + float64(pt[0])*proj*scale
	upY := orig[1] + float64(pt[1])*proj*scale
	return sx, float64(canvasH) - upY
}

// TestCut10PixelOutlineAndDespeckleGPU 验证任务 2 用例 2.1：
// 10.2、10.7、11.2、11.3、11.45、11.55s 放大 4 倍，爪子叠在头/耳朵/身体前交界处有 1 格深橙勾边，无孤立米白杂色格。
func TestCut10PixelOutlineAndDespeckleGPU(t *testing.T) {
	shotsDir := cut10ShotsDir(t)
	times := []float64{10.2, 10.7, 11.2, 11.3, 11.45, 11.55}
	const (
		dt    = 1.0 / 60.0
		cropW = 1040
		cropH = 560
		zoom  = 4
	)

	cfg := cut10SceneConfig(true)
	sc := NewScene(cfg)
	homeBmp := loadStoryHomeBitmap(t, true)

	var frames []FramePasses
	var parts [][]Particle
	var crops []image.Rectangle
	var labels []string

	for _, targetT := range times {
		for sc.Time() < targetT-1e-6 {
			sc.Step(dt)
		}
		fr := sc.Frame()
		frames = append(frames, fr)
		parts = append(parts, sc.Particles())

		wn := fr.CompSc.Win
		wbScreenY := float64(wn[1] + wn[3])
		orig := sc.Origin()
		scale := sc.FoxScaleValue()
		p := fr.Px
		if !fr.HasPx {
			p = fr.Fox
		}
		hx, hy := projectWorldToScreen(orig, scale, cfg.CanvasH, p.HP)
		x0 := int(math.Round(hx - float64(cropW)/2))
		y0 := int(math.Round(wbScreenY - float64(cropH) + 80))
		if targetT >= 11.4 {
			y0 = int(math.Round(hy - float64(cropH)*0.20))
		}
		x0 = max(0, min(cfg.CanvasW-cropW, x0))
		y0 = max(0, min(cfg.CanvasH-cropH, y0))
		crops = append(crops, image.Rect(x0, y0, x0+cropW, y0+cropH))
		labels = append(labels, fmt.Sprintf("t=%.2fs 4x", targetT))
	}

	imgs, rendererName, err := renderPipelineBatchGPU(cfg.CanvasW, cfg.CanvasH, frames, parts, homeBmp)
	if err != nil {
		t.Fatalf("GPU 渲染失败：%v", err)
	}
	pxList := make([]Params, len(frames))
	pxEn := make([]bool, len(frames))
	for i, fr := range frames {
		pxList[i] = fr.Px
		pxEn[i] = fr.HasPx
	}
	pxRaws, _, err := renderBatchGPU(128, 128, pxList, pxEn)
	if err != nil {
		t.Fatalf("px 遍渲染失败：%v", err)
	}

	// 数值检验：使用真实 px 掩码定位窗口内狐狸像素格，断言孤立单格米白杂色格数 = 0，且爪前叠压存在深橙勾边格。
	for i, img := range imgs {
		fr := frames[i]
		if !fr.HasPx || pxRaws[i] == nil {
			continue
		}
		cs := float64(fr.CompSc.Grid[2])
		gx0 := float64(fr.CompSc.Grid[0])
		gy0 := float64(fr.CompSc.Grid[1])
		wn := fr.CompSc.Win
		wb := float64(cfg.CanvasH) - float64(wn[1]+wn[3])
		var grid [128][128]color.RGBA
		var valid [128][128]bool
		outlineCount := 0
		for gy := 1; gy < 127; gy++ {
			upY := gy0 + (float64(gy)+0.5)*cs
			if upY < wb+cs*0.5 || upY > float64(cfg.CanvasH)-float64(wn[1]) {
				continue
			}
			sy := cfg.CanvasH - 1 - int(math.Round(upY))
			if sy < 0 || sy >= cfg.CanvasH {
				continue
			}
			for gx := 1; gx < 127; gx++ {
				if pxRaws[i].RGBAAt(gx, 127-gy).A <= 127 {
					continue
				}
				upX := gx0 + (float64(gx)+0.5)*cs
				sx := int(math.Round(upX))
				if sx < int(wn[0]) || sx >= int(wn[0]+wn[2]) {
					continue
				}
				c := img.RGBAAt(sx, sy)
				grid[gy][gx] = c
				valid[gy][gx] = true
				// 深橙勾边色（约 140,48,18 到 215,92,35）
				if c.R >= 120 && c.R <= 220 && c.G >= 35 && c.G <= 98 && c.B <= 45 {
					outlineCount++
				}
			}
		}
		isolatedCream := 0
		for gy := 2; gy < 126; gy++ {
			for gx := 2; gx < 126; gx++ {
				if !valid[gy][gx] {
					continue
				}
				c := grid[gy][gx]
				// 米白/浅米黄格：R>225, G>195, B>155 且不是纯白高光（B<245）
				if !(c.R > 225 && c.G > 195 && c.B > 155 && c.B < 245) {
					continue
				}
				same := 0
				for _, d := range [][2]int{{-1, 0}, {1, 0}, {0, -1}, {0, 1}} {
					ny, nx := gy+d[1], gx+d[0]
					if valid[ny][nx] {
						nc := grid[ny][nx]
						if absDiffU8(nc.R, c.R) < 24 && absDiffU8(nc.G, c.G) < 24 && absDiffU8(nc.B, c.B) < 24 {
							same++
						}
					}
				}
				if same == 0 {
					isolatedCream++
				}
			}
		}
		t.Logf("[用例 2.1 t=%.2fs] 深橙勾边格=%d 孤立米白杂色格=%d", times[i], outlineCount, isolatedCream)
		if isolatedCream > 0 {
			t.Errorf("t=%.2fs 仍存在 %d 颗孤立米白杂色格", times[i], isolatedCream)
		}
		if times[i] >= 11.45 && outlineCount < 40 {
			t.Errorf("t=%.2fs 爪子叠压像素勾边过少：%d", times[i], outlineCount)
		}
	}

	bg := color.RGBA{R: 232, G: 236, B: 244, A: 255}
	tiles := make([]*image.RGBA, 0, len(imgs))
	for i, img := range imgs {
		comp := compositeOverBackdrop(img, bg)
		tiles = append(tiles, nearestZoomRGBA(comp, crops[i], zoom))
	}
	sheet := stitchLabeledGrid(tiles, labels, 2, 8, color.RGBA{R: 48, G: 52, B: 60, A: 255})
	outPath := filepath.Join(shotsDir, "pixel-outline-4x.png")
	savePNGFile(t, outPath, sheet)
	t.Logf("[用例 2.1] 后端=%s 导出 -> %s (%dx%d)", rendererName, outPath, sheet.Bounds().Dx(), sheet.Bounds().Dy())
}

func absDiffU8(a, b uint8) int {
	if a > b {
		return int(a - b)
	}
	return int(b - a)
}

// TestCut10ToeAndEdgeGPU 导出任务 3 用例 3.1（toe-light/dark）与用例 3.2（edge.png）。
func TestCut10ToeAndEdgeGPU(t *testing.T) {
	shotsDir := cut10ShotsDir(t)
	const dt = 1.0 / 60.0

	// 1) 用例 3.1：7.3..7.9s 与 8.1..8.45s 每 1/60s 采样，先诊断 7.4/7.5/7.8/8.25s 关键帧并拼出 4x 放大表。
	keyTimes := []float64{7.30, 7.40, 7.50, 7.60, 7.70, 7.80, 7.90, 8.10, 8.20, 8.30, 8.40, 8.45}
	themes := []struct {
		name    string
		isLight bool
		bg      color.RGBA
		outFile string
	}{
		{"light", true, color.RGBA{R: 232, G: 236, B: 244, A: 255}, "toe-light.png"},
		{"dark", false, color.RGBA{R: 24, G: 27, B: 34, A: 255}, "toe-dark.png"},
	}

	for _, th := range themes {
		cfg := cut10SceneConfig(th.isLight)
		sc := NewScene(cfg)
		homeBmp := loadStoryHomeBitmap(t, th.isLight)

		const (
			cropW = 300
			cropH = 260
			zoom  = 4
		)
		var frames []FramePasses
		var parts [][]Particle
		var crops []image.Rectangle
		var labels []string

		for _, targetT := range keyTimes {
			for sc.Time() < targetT-1e-6 {
				sc.Step(dt)
			}
			fr := sc.Frame()
			frames = append(frames, fr)
			parts = append(parts, sc.Particles())
			orig := sc.Origin()
			scale := sc.FoxScaleValue()
			px, py := projectWorldToScreen(orig, scale, cfg.CanvasH, fr.Fox.PP[1])
			x0 := max(0, min(cfg.CanvasW-cropW, int(math.Round(px-float64(cropW)/2))))
			y0 := max(0, min(cfg.CanvasH-cropH, int(math.Round(py-float64(cropH)/2))))
			crops = append(crops, image.Rect(x0, y0, x0+cropW, y0+cropH))
			labels = append(labels, fmt.Sprintf("t=%.2fs 4x", targetT))
			if th.isLight {
				t.Logf("[toe diag] t=%.2f UpA=(%.3f,%.3f) ToeR=(%.3f,%.3f,%.3f) PPR=(%.3f,%.3f,%.3f) PR1_Z=(%.3f,%.3f,%.3f) Rip0=(%.0f,%.0f,%.2f,%.2f) Rip1=(%.0f,%.0f,%.2f,%.2f)",
					sc.Time(), fr.Fox.UpA[0], fr.Fox.UpA[1],
					fr.Fox.Toe[1][0], fr.Fox.Toe[1][1], fr.Fox.Toe[1][2],
					fr.Fox.PP[1][0], fr.Fox.PP[1][1], fr.Fox.PP[1][2],
					fr.Fox.PR[1][2], fr.Fox.PR[1][5], fr.Fox.PR[1][8],
					fr.CompSc.Rip[0], fr.CompSc.Rip[1], fr.CompSc.Rip[2], fr.CompSc.Rip[3],
					fr.CompSc.Rip[4], fr.CompSc.Rip[5], fr.CompSc.Rip[6], fr.CompSc.Rip[7])
			}
		}

		imgs, rendererName, err := renderPipelineBatchGPU(cfg.CanvasW, cfg.CanvasH, frames, parts, homeBmp)
		if err != nil {
			t.Fatalf("[%s toe] GPU 渲染失败：%v", th.name, err)
		}
		tiles := make([]*image.RGBA, 0, len(imgs))
		for i, img := range imgs {
			comp := compositeOverBackdrop(img, th.bg)
			tiles = append(tiles, nearestZoomRGBA(comp, crops[i], zoom))
		}
		sheet := stitchLabeledGrid(tiles, labels, 4, 6, color.RGBA{R: 48, G: 52, B: 60, A: 255})
		outPath := filepath.Join(shotsDir, th.outFile)
		savePNGFile(t, outPath, sheet)
		t.Logf("[用例 3.1 %s] 后端=%s 导出 -> %s (%dx%d)", th.name, rendererName, outPath, sheet.Bounds().Dx(), sheet.Bounds().Dy())
	}

	// 2) 用例 3.2：3.0、5.0、7.0、9.3、9.5 秒五官（眼、鼻、嘴）4 倍放大图 -> edge.png。
	edgeTimes := []float64{3.0, 5.0, 7.0, 9.3, 9.5}
	cfg := cut10SceneConfig(true)
	sc := NewScene(cfg)
	homeBmp := loadStoryHomeBitmap(t, true)
	const (
		eCropW = 540
		eCropH = 380
		eZoom  = 4
	)
	var eFrames []FramePasses
	var eParts [][]Particle
	var eCrops []image.Rectangle
	var eLabels []string
	for _, targetT := range edgeTimes {
		for sc.Time() < targetT-1e-6 {
			sc.Step(dt)
		}
		fr := sc.Frame()
		eFrames = append(eFrames, fr)
		eParts = append(eParts, sc.Particles())
		orig := sc.Origin()
		scale := sc.FoxScaleValue()
		facePt := [3]float32{fr.Fox.HP[0], fr.Fox.HP[1] - 0.10, fr.Fox.HP[2] + 0.90}
		fx, fy := projectWorldToScreen(orig, scale, cfg.CanvasH, facePt)
		x0 := max(0, min(cfg.CanvasW-eCropW, int(math.Round(fx-float64(eCropW)/2))))
		y0 := max(0, min(cfg.CanvasH-eCropH, int(math.Round(fy-float64(eCropH)/2))))
		eCrops = append(eCrops, image.Rect(x0, y0, x0+eCropW, y0+eCropH))
		eLabels = append(eLabels, fmt.Sprintf("t=%.1fs face 4x", targetT))
	}
	eImgs, rendererName, err := renderPipelineBatchGPU(cfg.CanvasW, cfg.CanvasH, eFrames, eParts, homeBmp)
	if err != nil {
		t.Fatalf("[edge] GPU 渲染失败：%v", err)
	}
	bg := color.RGBA{R: 232, G: 236, B: 244, A: 255}
	eTiles := make([]*image.RGBA, 0, len(eImgs))
	for i, img := range eImgs {
		comp := compositeOverBackdrop(img, bg)
		eTiles = append(eTiles, nearestZoomRGBA(comp, eCrops[i], eZoom))
	}
	eSheet := stitchLabeledGrid(eTiles, eLabels, 3, 8, color.RGBA{R: 48, G: 52, B: 60, A: 255})
	eOut := filepath.Join(shotsDir, "edge.png")
	savePNGFile(t, eOut, eSheet)
	t.Logf("[用例 3.2] 后端=%s 导出 -> %s (%dx%d)", rendererName, eOut, eSheet.Bounds().Dx(), eSheet.Bounds().Dy())
}

// TestCut10DiagRawFoxPawGPU 直接渲染裸 fox 遍（不含 comp/ripple/fin）对比有无 armClear 时 7.0/7.4/7.8s 爪子差异。
func TestCut10DiagRawFoxPawGPU(t *testing.T) {
	shotsDir := cut10ShotsDir(t)
	const dt = 1.0 / 60.0
	times := []float64{7.00, 7.40, 7.80}
	const cropW, cropH, zoom = 260, 240, 4
	var foxList []Params
	var enabled []bool
	var crops []image.Rectangle
	var labels []string

	for _, mode := range []struct {
		name      string
		clearPush bool
	}{
		{"with-armClear", true},
		{"no-armClear", false},
	} {
		cfg := cut10SceneConfig(true)
		sc := NewScene(cfg)
		for _, targetT := range times {
			for sc.Time() < targetT-1e-6 {
				sc.Step(dt)
				if !mode.clearPush {
					sc.armClear.reset()
				}
			}
			fr := sc.Frame()
			foxList = append(foxList, fr.Fox)
			enabled = append(enabled, true)
			orig := sc.Origin()
			scale := sc.FoxScaleValue()
			px, py := projectWorldToScreen(orig, scale, cfg.CanvasH, fr.Fox.PP[1])
			x0 := max(0, min(cfg.CanvasW-cropW, int(math.Round(px-float64(cropW)/2))))
			y0 := max(0, min(cfg.CanvasH-cropH, int(math.Round(py-float64(cropH)/2))))
			crops = append(crops, image.Rect(x0, y0, x0+cropW, y0+cropH))
			labels = append(labels, fmt.Sprintf("%s t=%.2fs", mode.name, targetT))
			t.Logf("[%s t=%.2f] Sh1=%v El1=%v PP1=%v UpA=%v Toe1=%v PR1_row2=(%.3f,%.3f,%.3f)",
				mode.name, targetT, fr.Fox.Sh[1], fr.Fox.El[1], fr.Fox.PP[1], fr.Fox.UpA, fr.Fox.Toe[1],
				fr.Fox.PR[1][2], fr.Fox.PR[1][5], fr.Fox.PR[1][8])
		}
	}
	raws, _, err := renderBatchGPU(2940, 1846, foxList, enabled)
	if err != nil {
		t.Fatalf("renderBatchGPU 失败: %v", err)
	}
	var tiles []*image.RGBA
	for i, raw := range raws {
		vis := image.NewRGBA(raw.Bounds())
		for y := 0; y < raw.Bounds().Dy(); y++ {
			for x := 0; x < raw.Bounds().Dx(); x++ {
				px := raw.RGBAAt(x, y)
				c := DecodeHDR(px.R, px.G, px.B)
				tm := ToneMap(c)
				r := uint8(math.Round(math.Pow(float64(clampF32(tm[0], 0, 1)), 1.0/2.2) * 255))
				g := uint8(math.Round(math.Pow(float64(clampF32(tm[1], 0, 1)), 1.0/2.2) * 255))
				b := uint8(math.Round(math.Pow(float64(clampF32(tm[2], 0, 1)), 1.0/2.2) * 255))
				vis.SetRGBA(x, y, color.RGBA{R: r, G: g, B: b, A: 255})
			}
		}
		tiles = append(tiles, nearestZoomRGBA(vis, crops[i], zoom))
	}
	sheet := stitchLabeledGrid(tiles, labels, 3, 6, color.RGBA{R: 48, G: 52, B: 60, A: 255})
	savePNGFile(t, filepath.Join(shotsDir, "diag-raw-fox.png"), sheet)
}
