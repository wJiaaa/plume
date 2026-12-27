//go:build e2e

// pixel_outline_gpu_e2e_test.go 核对窗内像素狐狸的勾边与杂色格。
package foxintro

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"testing"
)

func outlineSceneConfig(isLight bool) SceneConfig {
	cfg := storySceneConfig(isLight)
	cfg.FoxScale = 1.0
	return cfg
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

// maxLoneCreamCells 是允许的孤立米白格数：牙尖和两侧嘴角本来就只有一格。
const maxLoneCreamCells = 4

// TestPixelOutlineAndDespeckleGPU 验证爪子叠在头、耳朵、身体前时有深橙勾边，且除牙尖、嘴角外没有米白杂色格。
func TestPixelOutlineAndDespeckleGPU(t *testing.T) {
	times := []float64{10.2, 10.7, 11.2, 11.3, 11.45, 11.55}
	const (
		dt    = 1.0 / 60.0
		cropW = 1040
		cropH = 560
		zoom  = 4
	)

	cfg := outlineSceneConfig(true)
	sc := NewScene(cfg)
	homeBmp := buildSyntheticHomeUI(true)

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

	imgs, _, err := renderPipelineBatchGPU(cfg.CanvasW, cfg.CanvasH, frames, parts, homeBmp)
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

	// 数值检验：使用真实 px 掩码定位窗口内狐狸像素格，孤立米白格不超过五官自带的数量，且爪前叠压存在深橙勾边格。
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
		t.Logf("[t=%.2fs] 深橙勾边格=%d 孤立米白杂色格=%d", times[i], outlineCount, isolatedCream)
		if isolatedCream > maxLoneCreamCells {
			t.Errorf("t=%.2fs 有 %d 颗孤立米白杂色格", times[i], isolatedCream)
		}
		if times[i] >= 11.45 && outlineCount < 40 {
			t.Errorf("t=%.2fs 爪子叠压像素勾边过少：%d", times[i], outlineCount)
		}
	}
}

func absDiffU8(a, b uint8) int {
	if a > b {
		return int(a - b)
	}
	return int(b - a)
}
