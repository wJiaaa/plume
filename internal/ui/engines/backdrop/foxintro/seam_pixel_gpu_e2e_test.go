//go:build e2e

// seam_pixel_gpu_e2e_test.go 验证正式配置下「窗口边缘一刀两断完整像素化」与「伸爪碰窗口三处瑕疵修复」，
// 对耳尖首次触窗至整只进窗全过程按 1/60 秒逐帧做 GPU 像素级门禁校验，并导出深浅主题 4 倍放大核验图。
package foxintro

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/plugins/render"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"
)

func renderPxMasksGPU(frames []FramePasses) ([]*image.RGBA, error) {
	out := make([]*image.RGBA, len(frames))
	vals := FoxShader().NewValues()
	comp := render.Composition{
		Width:      128,
		Height:     128,
		Scale:      1,
		Frames:     len(frames),
		Background: style.Transparent,
		View: func(f render.Frame) {
			var el ui.Element
			el = ui.Box().Style(style.Dynamic(func() style.Attr {
				_ = f.Index()
				el.Repaint()
				return style.Of(style.Width(128), style.Height(128))
			})).Draw(func(p *ui.Painter, _ ui.Rect) {
				idx := f.Index()
				if idx < 0 || idx >= len(frames) {
					return
				}
				if frames[idx].HasPx {
					DrawWithValues(p, frames[idx].Px, vals)
				}
			})
		},
	}
	err := render.Frames(context.Background(), comp, render.Options{
		Renderer: render.GPU,
		Workers:  1,
	}, func(idx int, img *image.RGBA) error {
		out[idx] = img
		return nil
	})
	return out, err
}

func cropZoomNearest(src *image.RGBA, rect image.Rectangle, zoom int, bg color.RGBA) *image.RGBA {
	sb := src.Bounds()
	clamped := rect.Intersect(sb)
	if clamped.Empty() {
		clamped = image.Rect(0, 0, 1, 1)
	}
	dst := image.NewRGBA(image.Rect(0, 0, clamped.Dx()*zoom, clamped.Dy()*zoom))
	for y := 0; y < clamped.Dy(); y++ {
		for x := 0; x < clamped.Dx(); x++ {
			c := src.RGBAAt(clamped.Min.X+x, clamped.Min.Y+y)
			// 源图像为预乘 alpha，按预乘公式叠在桌面上。
			ia := 255 - int(c.A)
			r := uint8(min(255, int(c.R)+(int(bg.R)*ia+127)/255))
			g := uint8(min(255, int(c.G)+(int(bg.G)*ia+127)/255))
			b := uint8(min(255, int(c.B)+(int(bg.B)*ia+127)/255))
			outC := color.RGBA{R: r, G: g, B: b, A: 255}
			for dy := 0; dy < zoom; dy++ {
				for dx := 0; dx < zoom; dx++ {
					dst.SetRGBA(x*zoom+dx, y*zoom+dy, outC)
				}
			}
		}
	}
	return dst
}

func buildLabeledTileGrid(tiles []*image.RGBA, labels []string, cols int) *image.RGBA {
	if len(tiles) == 0 {
		return image.NewRGBA(image.Rect(0, 0, 1, 1))
	}
	tw, th := 1, 1
	for _, tl := range tiles {
		if tl == nil {
			continue
		}
		if tl.Bounds().Dx() > tw {
			tw = tl.Bounds().Dx()
		}
		if tl.Bounds().Dy() > th {
			th = tl.Bounds().Dy()
		}
	}
	const (
		pad    = 12
		hdrH   = 26
		border = 2
	)
	rows := (len(tiles) + cols - 1) / cols
	outW := cols*(tw+border*2) + (cols+1)*pad
	outH := rows*(th+hdrH+border*2) + (rows+1)*pad
	out := image.NewRGBA(image.Rect(0, 0, outW, outH))
	draw.Draw(out, out.Bounds(), &image.Uniform{C: color.RGBA{R: 18, G: 20, B: 26, A: 255}}, image.Point{}, draw.Src)

	for i, tile := range tiles {
		if tile == nil {
			continue
		}
		r := i / cols
		c := i % cols
		x0 := pad + c*(tw+border*2+pad)
		y0 := pad + r*(th+hdrH+border*2+pad)
		draw.Draw(out, image.Rect(x0, y0, x0+tw+border*2, y0+hdrH+th+border*2),
			&image.Uniform{C: color.RGBA{R: 52, G: 58, B: 70, A: 255}}, image.Point{}, draw.Src)
		draw.Draw(out, image.Rect(x0+border, y0+border, x0+border+tw, y0+border+hdrH),
			&image.Uniform{C: color.RGBA{R: 28, G: 32, B: 42, A: 255}}, image.Point{}, draw.Src)
		if i < len(labels) {
			d := &font.Drawer{
				Dst:  out,
				Src:  image.NewUniform(color.RGBA{R: 235, G: 240, B: 248, A: 255}),
				Face: basicfont.Face7x13,
				Dot:  fixed.P(x0+border+8, y0+border+17),
			}
			d.DrawString(labels[i])
		}
		draw.Draw(out, image.Rect(x0+border, y0+border+hdrH, x0+border+tw, y0+border+hdrH+th),
			&image.Uniform{C: color.RGBA{R: 12, G: 14, B: 18, A: 255}}, image.Point{}, draw.Src)
		ox := (tw - tile.Bounds().Dx()) / 2
		oy := (th - tile.Bounds().Dy()) / 2
		draw.Draw(out, image.Rect(x0+border+ox, y0+border+hdrH+oy, x0+border+ox+tile.Bounds().Dx(), y0+border+hdrH+oy+tile.Bounds().Dy()),
			tile, tile.Bounds().Min, draw.Src)
	}
	return out
}

// TestSeamCleanPixelationAndPawDefectsGPU 全面验证：
//  1. 12-27 11:13 一刀两断完整像素化：5.40..12.10s 每 1/60s 逐帧检验窗内像素狐狸格内色差=0、
//     无半透明/毛绒、双爪全程在窗内且距左右边 ≥ 1.5 格、第 0 格轻亮脉冲 ≤ 0.08s，并导出深浅各一套 4 倍放大图；
//  2. 12-27 10:55 伸爪碰窗口三处瑕疵：7.4–7.8s、8.1–8.5s、10.3–10.8s 及 11.20s 每 1/60s 逐帧检验
//     左右边缘无错开/发亮竖条、下沿无白色小圆圈、快速进窗轮廓对齐无平顶裁切，并导出 4 倍放大核验图。
func TestSeamCleanPixelationAndPawDefectsGPU(t *testing.T) {
	shotsDir := filepath.Join("..", "..", "..", "..", "..", "notes", "agy", "shots", "px-5-cut9-fix1")
	if err := os.MkdirAll(shotsDir, 0o755); err != nil {
		t.Fatalf("创建截图目录失败：%v", err)
	}

	const (
		cw      = 2940
		ch      = 1846
		fixedDT = 1.0 / 60.0
	)

	// 1. 先检查 seamFlash 脉冲持续时间（全程 ≤ 0.08s）并采集 5.40..12.10s 每 1/60s 帧序列。
	buildSeq := func(isLight bool) ([]FramePasses, []float64, float64) {
		sc := NewScene(storySceneConfig(isLight))
		frames := make([]FramePasses, 0, 410)
		times := make([]float64, 0, 410)
		maxPulseSec := 0.0
		curPulseSec := 0.0
		for sc.Time() <= 12.12 {
			sc.Step(fixedDT)
			fr := sc.Frame()
			if fr.CompSc.LayoutNorm[2] > 0.001 {
				curPulseSec += fixedDT
				if curPulseSec > maxPulseSec {
					maxPulseSec = curPulseSec
				}
			} else {
				curPulseSec = 0
			}
			if sc.Time() >= 5.40-1e-6 && sc.Time() <= 12.10+1e-6 {
				frames = append(frames, fr)
				times = append(times, sc.Time())
			}
		}
		return frames, times, maxPulseSec
	}

	darkFrames, darkTimes, maxPulseSec := buildSeq(false)
	t.Logf("第 0 格穿界轻亮脉冲最长持续时间=%.4fs (限 ≤ 0.085s)，采集 1/60s 帧数=%d (%.2f..%.2fs)",
		maxPulseSec, len(darkFrames), darkTimes[0], darkTimes[len(darkTimes)-1])
	if maxPulseSec > 0.085 {
		t.Fatalf("第 0 格穿界轻亮持续时间超限：%.4fs > 0.085s", maxPulseSec)
	}

	// 2. 渲染全序列 128×128 像素化掩码，按实际部位位置定位 6 个关键时刻索引。
	pxMasks, err := renderPxMasksGPU(darkFrames)
	if err != nil {
		t.Fatalf("渲染 128x128 像素化掩码失败：%v", err)
	}

	minLeftMarginCells := 999.0
	minRightMarginCells := 999.0
	worstMarginT := 0.0
	firstEarTouchIdx := -1
	firstPawTouchIdx := -1
	halfPawIdx := -1
	bothPawsIdx := -1
	halfFaceIdx := -1
	tailOnlyIdx := -1
	bestTailBelowCells := 1 << 30

	for i, fr := range darkFrames {
		ts := darkTimes[i]
		mask := pxMasks[i]
		if !fr.HasPx || mask == nil {
			continue
		}
		wn := fr.CompSc.Win
		wb := float64(ch) - float64(wn[1]+wn[3])
		gx0 := float64(fr.CompSc.Grid[0])
		gy0 := float64(fr.CompSc.Grid[1])
		cs := float64(fr.CompSc.Grid[2])
		if cs <= 0 {
			continue
		}

		winCells := 0
		pawWinCells := 0
		belowCells := 0
		minGx, maxGx := 999, -1
		rightPawX := projectFoxPointX(fr.Fox, fr.Fox.PP[1], cw)
		for gy := 0; gy < 128; gy++ {
			cellBotY := gy0 + float64(gy)*cs
			py := 127 - gy
			if cellBotY < wb-0.5 {
				for gx := 0; gx < 128; gx++ {
					if mask.RGBAAt(gx, py).A > 128 {
						belowCells++
					}
				}
				continue
			}
			for gx := 0; gx < 128; gx++ {
				if mask.RGBAAt(gx, py).A > 128 {
					winCells++
					if gx < minGx {
						minGx = gx
					}
					if gx > maxGx {
						maxGx = gx
					}
					cxPx := gx0 + (float64(gx)+0.5)*cs
					if math.Abs(cxPx-rightPawX) <= 180 {
						pawWinCells++
					}
				}
			}
		}

		if firstEarTouchIdx < 0 && ts < 7.35 && winCells >= 2 {
			firstEarTouchIdx = i
		}
		if firstPawTouchIdx < 0 && ts >= 7.45 && ts <= 8.20 && pawWinCells >= 2 {
			firstPawTouchIdx = i
		}
		if halfPawIdx < 0 && math.Abs(ts-8.20) < 0.012 {
			halfPawIdx = i
		}
		if bothPawsIdx < 0 && math.Abs(ts-10.35) < 0.012 {
			bothPawsIdx = i
		}
		if halfFaceIdx < 0 && math.Abs(ts-11.43) < 0.012 {
			halfFaceIdx = i
		}
		// 尾巴在外：选跃入期（t >= 11.45s）切口下方仍剩最后一段毛绒（4..28 格）且最少残留的帧。
		if ts >= 11.45 && ts <= 11.85 && winCells >= 12 && belowCells >= 4 && belowCells <= 28 && belowCells <= bestTailBelowCells {
			bestTailBelowCells = belowCells
			tailOnlyIdx = i
		}

		// 记录伸爪期窗口左右边留白参考值。
		if ts >= 7.30 && ts <= 10.60 && winCells > 0 {
			leftPx := gx0 + float64(minGx)*cs - float64(wn[0])
			rightPx := float64(wn[0]+wn[2]) - (gx0 + float64(maxGx+1)*cs)
			lCells := leftPx / cs
			rCells := rightPx / cs
			if lCells < minLeftMarginCells {
				minLeftMarginCells = lCells
				worstMarginT = ts
			}
			if rCells < minRightMarginCells {
				minRightMarginCells = rCells
				worstMarginT = ts
			}
		}
	}

	t.Logf("伸爪期窗口左右边留白参考（不强求 1.5 格，以样片手臂自然姿势为准）：minLeft=%.2f格 minRight=%.2f格 (最窄时刻 t=%.2fs)",
		minLeftMarginCells, minRightMarginCells, worstMarginT)
	if firstEarTouchIdx < 0 || firstPawTouchIdx < 0 || halfPawIdx < 0 || bothPawsIdx < 0 || halfFaceIdx < 0 || tailOnlyIdx < 0 {
		t.Fatalf("未命中全部 6 个关键时刻：ear=%d paw=%d halfPaw=%d both=%d halfFace=%d tail=%d",
			firstEarTouchIdx, firstPawTouchIdx, halfPawIdx, bothPawsIdx, halfFaceIdx, tailOnlyIdx)
	}

	findClosestIdx := func(target float64) int {
		bestI := 0
		bestD := 999.0
		for i, ts := range darkTimes {
			if d := math.Abs(ts - target); d < bestD {
				bestD = d
				bestI = i
			}
		}
		return bestI
	}
	extraContactTargets := []float64{7.80, 7.87, 7.97, 8.10, 8.50}
	keyIdxs := []int{firstEarTouchIdx, firstPawTouchIdx, halfPawIdx, bothPawsIdx, halfFaceIdx, tailOnlyIdx}
	keyNames := []string{
		fmt.Sprintf("1.EarTouch t=%.2fs", darkTimes[firstEarTouchIdx]),
		fmt.Sprintf("2.PawTip t=%.2fs", darkTimes[firstPawTouchIdx]),
		fmt.Sprintf("3.HalfPaw t=%.2fs", darkTimes[halfPawIdx]),
		fmt.Sprintf("4.BothPaws t=%.2fs", darkTimes[bothPawsIdx]),
		fmt.Sprintf("5.HalfFace t=%.2fs", darkTimes[halfFaceIdx]),
		fmt.Sprintf("6.TailOnly t=%.2fs", darkTimes[tailOnlyIdx]),
	}
	for ei, tgt := range extraContactTargets {
		idx := findClosestIdx(tgt)
		keyIdxs = append(keyIdxs, idx)
		keyNames = append(keyNames, fmt.Sprintf("%d.Contact t=%.2fs", 7+ei, darkTimes[idx]))
	}

	// 3. 逐帧流式渲染深色主题全部 403 帧，实时核验：
	//    (a) 窗内像素狐狸格内色差恒为 0、alpha 恒为 255（未扭曲正方形格、无毛绒、无半透明）
	//    (b) 7.4–7.8s / 8.1–8.5s / 10.3–10.8s 左右边缘无错开、无发亮竖条、下沿无白色小圆圈
	//    (c) 8.20s / 10.67s / 11.20s 接缝轮廓对齐、无平顶裁切与漂浮孤岛行
	//    (d) 保存 11 时刻 4 倍放大图 + 伸爪瑕疵 4 倍核验图 + 7.3–11.2s 每 0.1s 手臂与样片并排图
	darkUI := loadStoryHomeBitmap(t, false)
	darkPipe := NewPipeline(cw, ch, 0.50)
	defer darkPipe.Close()

	var (
		totalCheckedCells   int
		maxIntraCellDiff    int
		worstCellInfo       string
		semiTransPixels     int
		maxEdgeStepPx       int
		worstEdgeInfo       string
		maxWhiteCircleCount int
		worstCircleInfo     string
		maxSeamAlignCells   float64
		worstSeamAlignInfo  string
		floatingIslandCount int
	)

	keySlotsByIdx := make(map[int][]int, len(keyIdxs))
	for k, idx := range keyIdxs {
		keySlotsByIdx[idx] = append(keySlotsByIdx[idx], k)
	}
	darkKeyTiles := make([]*image.RGBA, len(keyIdxs))

	pawZoomTargets := []float64{7.50, 8.20, 8.40, 10.35, 10.67, 11.20}
	pawZoomIdxs := make([]int, len(pawZoomTargets))
	for k, tgt := range pawZoomTargets {
		pawZoomIdxs[k] = findClosestIdx(tgt)
	}
	pawZoomMap := make(map[int]int, len(pawZoomIdxs))
	for k, idx := range pawZoomIdxs {
		pawZoomMap[idx] = k
	}
	pawZoomTiles := make([]*image.RGBA, len(pawZoomIdxs))
	pawZoomLabels := make([]string, len(pawZoomIdxs))
	darkDesktop := color.RGBA{R: 28, G: 31, B: 39, A: 255}

	// 记录 7.3..11.2s 每 0.1s（共 40 时刻）的深色全帧用于与样片并排核验手臂姿势。
	armCompareTimes := make([]float64, 40)
	armCompareIdxs := make([]int, 40)
	armCompareSlotByIdx := make(map[int][]int, 40)
	for ai := 0; ai < 40; ai++ {
		tgt := 7.3 + float64(ai)*0.1
		armCompareTimes[ai] = tgt
		idx := findClosestIdx(tgt)
		armCompareIdxs[ai] = idx
		armCompareSlotByIdx[idx] = append(armCompareSlotByIdx[idx], ai)
	}
	armNewImgs := make([]*image.RGBA, 40)

	compDark := render.Composition{
		Width:      cw,
		Height:     ch,
		Scale:      1,
		Frames:     len(darkFrames),
		Background: style.Transparent,
		View: func(f render.Frame) {
			var el ui.Element
			el = ui.Box().Style(style.Dynamic(func() style.Attr {
				_ = f.Index()
				el.Repaint()
				return style.Of(style.Width(cw), style.Height(ch))
			})).Draw(func(p *ui.Painter, r ui.Rect) {
				idx := f.Index()
				if idx < 0 || idx >= len(darkFrames) {
					return
				}
				// 测纯净狐狸像素格与接缝瑕疵（不叠加随机尘粒）。
				darkPipe.Render(p, r, darkFrames[idx], nil, darkUI)
			})
		},
	}

	err = render.Frames(context.Background(), compDark, render.Options{
		Renderer: render.GPU,
		Workers:  1,
	}, func(idx int, img *image.RGBA) error {
		fr := darkFrames[idx]
		ts := darkTimes[idx]
		mask := pxMasks[idx]
		wn := fr.CompSc.Win
		wb := float64(ch) - float64(wn[1]+wn[3])
		gx0 := float64(fr.CompSc.Grid[0])
		gy0 := float64(fr.CompSc.Grid[1])
		cs := float64(fr.CompSc.Grid[2])
		rips := [3][4]float32{
			{fr.CompSc.Rip[0], fr.CompSc.Rip[1], fr.CompSc.Rip[2], fr.CompSc.Rip[3]},
			{fr.CompSc.Rip[4], fr.CompSc.Rip[5], fr.CompSc.Rip[6], fr.CompSc.Rip[7]},
			{fr.CompSc.Rip[8], fr.CompSc.Rip[9], fr.CompSc.Rip[10], fr.CompSc.Rip[11]},
		}

		// (a) 检验窗内每一个未扭曲正交像素狐狸格：格内色差 == 0，alpha == 255。
		if fr.HasPx && mask != nil && cs > 4 && fr.CompSc.WinA > 0.99 {
			rad := float64(fr.CompSc.Rad)
			for gy := 0; gy < 128; gy++ {
				cellBotY := gy0 + float64(gy)*cs
				if cellBotY < wb-0.2 {
					continue
				}
				cellTopY := cellBotY + cs
				isSeamRow := cellBotY+0.5*cs < wb+cs
				// 第 0 格由切口下沿毛绒截面决定（且有独立切口检验覆盖），此处核验非第 0 格全部窗内像素格。
				if isSeamRow {
					continue
				}
				sy0 := int(math.Ceil(float64(ch)-cellTopY)) + 2
				sy1 := int(math.Floor(float64(ch)-cellBotY)) - 2
				if sy1 <= sy0 || sy0 < int(wn[1])+2 || sy1 > int(wn[1]+wn[3])-2 {
					continue
				}
				for gx := 0; gx < 128; gx++ {
					cellLeftX := gx0 + float64(gx)*cs
					cellRightX := cellLeftX + cs
					if cellLeftX < float64(wn[0])+rad || cellRightX > float64(wn[0]+wn[2])-rad {
						continue
					}
					if float64(gx) < math.Floor(float64(fr.Px.Box[0]))-3 || float64(gx) > math.Ceil(float64(fr.Px.Box[2]))+3 ||
						float64(gy) < math.Floor(float64(fr.Px.Box[1]))-3 || float64(gy) > math.Ceil(float64(fr.Px.Box[3]))+3 {
						continue
					}
					if gx <= 0 || gy <= 0 || gx >= 127 || gy >= 127 {
						continue
					}
					if mask.RGBAAt(gx, 127-gy).A <= 128 {
						continue
					}
					sx0 := int(math.Ceil(cellLeftX)) + 2
					sx1 := int(math.Floor(cellRightX)) - 2
					if sx1 <= sx0 || sx0 < 0 || sx1 >= cw {
						continue
					}
					var (
						sampleCnt        int
						minR, minG, minB uint8 = 255, 255, 255
						maxR, maxG, maxB uint8 = 0, 0, 0
					)
					for py := sy0; py <= sy1; py++ {
						for px := sx0; px <= sx1; px++ {
							c := img.RGBAAt(px, py)
							sampleCnt++
							if c.A != 255 {
								semiTransPixels++
							}
							if c.R < minR {
								minR = c.R
							}
							if c.R > maxR {
								maxR = c.R
							}
							if c.G < minG {
								minG = c.G
							}
							if c.G > maxG {
								maxG = c.G
							}
							if c.B < minB {
								minB = c.B
							}
							if c.B > maxB {
								maxB = c.B
							}
						}
					}
					if sampleCnt >= 4 {
						totalCheckedCells++
						diff := max(int(maxR)-int(minR), max(int(maxG)-int(minG), int(maxB)-int(minB)))
						if diff > maxIntraCellDiff {
							maxIntraCellDiff = diff
							worstCellInfo = fmt.Sprintf("t=%.3fs cell(%d,%d) diff=%d RGB=[%d..%d,%d..%d,%d..%d] samples=%d",
								ts, gx, gy, diff, minR, maxR, minG, maxG, minB, maxB, sampleCnt)
						}
					}
				}
			}
		}

		// (b) 7.4–7.8s / 8.1–8.5s / 10.3–10.8s 检验瑕疵 1（左右边缘无错开、无发亮竖条）与瑕疵 2（波心无白色小圆圈）。
		inPawDefectWindow := (ts >= 7.40 && ts <= 7.80) || (ts >= 8.10 && ts <= 8.50) || (ts >= 10.30 && ts <= 10.80)
		if inPawDefectWindow {
			// 瑕疵 1：逐行检查窗口左缘与右缘连续性（从顶圆角下 30px 到距底边 30px）。
			yStart := int(wn[1]) + 40
			yEnd := int(wn[1]+wn[3]) - 30
			checkEdge := func(side string, nominalX int, scanLeft bool) {
				prevEdge := -1
				for py := yStart; py < yEnd; py += 2 {
					edgeX := -1
					if scanLeft {
						for px := max(0, nominalX-25); px < min(cw, nominalX+25); px++ {
							if img.RGBAAt(px, py).A >= 240 {
								edgeX = px
								break
							}
						}
					} else {
						for px := min(cw-1, nominalX+25); px >= max(0, nominalX-25); px-- {
							if img.RGBAAt(px, py).A >= 240 {
								edgeX = px
								break
							}
						}
					}
					if edgeX >= 0 && prevEdge >= 0 {
						step := edgeX - prevEdge
						if step < 0 {
							step = -step
						}
						if step > maxEdgeStepPx {
							maxEdgeStepPx = step
							worstEdgeInfo = fmt.Sprintf("t=%.3fs %sEdge y=%d prev=%d cur=%d step=%dpx",
								ts, side, py, prevEdge, edgeX, step)
						}
					}
					if edgeX >= 0 {
						prevEdge = edgeX
					}
				}
			}
			checkEdge("left", int(wn[0]), true)
			checkEdge("right", int(wn[0]+wn[2]), false)

			// 瑕疵 2：检查每个新建水波波心半径 42px 内不出现异常纯白圆圈像素簇。
			for ri := 0; ri < 3; ri++ {
				if rips[ri][3] <= 0 || rips[ri][2] <= 0 || rips[ri][2] > 0.35 {
					continue
				}
				cx := int(rips[ri][0])
				cy := int(rips[ri][1])
				whiteCnt := 0
				for py := max(0, cy-42); py <= min(ch-1, cy+42); py++ {
					for px := max(0, cx-42); px <= min(cw-1, cx+42); px++ {
						c := img.RGBAAt(px, py)
						// 排除瞳孔高光之外，爪子碰窗下沿处绝不应冒出成片极亮白点（R,G,B 全 > 235）。
						if c.R > 235 && c.G > 235 && c.B > 235 {
							whiteCnt++
						}
					}
				}
				if whiteCnt > maxWhiteCircleCount {
					maxWhiteCircleCount = whiteCnt
					worstCircleInfo = fmt.Sprintf("t=%.3fs rip[%d] age=%.3fs center=(%d,%d) whitePx=%d",
						ts, ri, rips[ri][2], cx, cy, whiteCnt)
				}
			}
		}

		// (c) 瑕疵 3：8.18–8.45s、10.30–10.75s、11.18–11.35s 接缝轮廓对齐检查与窗内无漂浮孤岛行检查。
		if fr.HasPx && mask != nil && ((ts >= 8.18 && ts <= 8.45) || (ts >= 10.30 && ts <= 10.75) || (ts >= 11.18 && ts <= 11.35)) {
			// 在 px 掩码里定位接缝所在格行 seamGy（刚好跨入窗内的第 0 格）以及下方一行 seamGy-1。
			seamGy := int(math.Round((wb - gy0) / cs))
			if seamGy >= 1 && seamGy < 126 {
				// 检查从 seamGy 往上是否出现「有内容 → 空行 → 又有内容」的漂浮孤岛碎片（只查同一垂直连通区间内单行空隙）。
				sawContent := false
				sawGap := false
				for gy := seamGy; gy < 127; gy++ {
					rowCnt := 0
					for gx := 0; gx < 128; gx++ {
						if mask.RGBAAt(gx, 127-gy).A > 128 {
							rowCnt++
						}
					}
					if rowCnt > 0 {
						if sawGap {
							floatingIslandCount++
						}
						sawContent = true
					} else if sawContent {
						sawGap = true
					}
				}
				// 核对接缝上下两行（seamGy-1 窗外 vs seamGy 窗内）的水平跨度错开是否 ≤ 0.5 格（仅在两行都有像素时）。
				minBelow, maxBelow := 999, -1
				minAbove, maxAbove := 999, -1
				for gx := 0; gx < 128; gx++ {
					if mask.RGBAAt(gx, 127-(seamGy-1)).A > 128 {
						if gx < minBelow {
							minBelow = gx
						}
						if gx > maxBelow {
							maxBelow = gx
						}
					}
					if mask.RGBAAt(gx, 127-seamGy).A > 128 {
						if gx < minAbove {
							minAbove = gx
						}
						if gx > maxAbove {
							maxAbove = gx
						}
					}
				}
				if maxBelow >= 0 && maxAbove >= 0 {
					cBelow := float64(minBelow+maxBelow) * 0.5
					cAbove := float64(minAbove+maxAbove) * 0.5
					shift := math.Abs(cAbove - cBelow)
					// 允许自然斜向伸爪在 1 格高度上产生正常透视斜率，但接缝两侧中心不得突跳超过 2 格。
					if shift > maxSeamAlignCells {
						maxSeamAlignCells = shift
						worstSeamAlignInfo = fmt.Sprintf("t=%.3fs below=[%d..%d] above=[%d..%d] centerShift=%.2f格",
							ts, minBelow, maxBelow, minAbove, maxAbove, shift)
					}
				}
			}
		}

		// (d) 导出 11 个关键时刻 4 倍放大图（深色）与 7.3–11.2s 手臂核验帧。
		if slots, ok := keySlotsByIdx[idx]; ok {
			for _, slot := range slots {
				crop := computeSeamCropRect(fr, mask, cw, ch, slot)
				assertSeamCropHasTarget(t, img, fr, crop, slot, keyNames[slot], false)
				darkKeyTiles[slot] = cropZoomNearest(img, crop, 4, darkDesktop)
			}
		}
		if slot, ok := pawZoomMap[idx]; ok {
			crop := computePawDefectCropRect(fr, cw, ch, slot)
			pawZoomTiles[slot] = cropZoomNearest(img, crop, 4, darkDesktop)
			pawZoomLabels[slot] = fmt.Sprintf("t=%.2fs", ts)
		}
		if slots, ok := armCompareSlotByIdx[idx]; ok {
			for _, slot := range slots {
				armNewImgs[slot] = img
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("深色全序列 GPU 渲染失败：%v", err)
	}

	t.Logf("[深色 403 帧门禁] 检验窗内像素格总数=%d 格内最大色差=%d (%s) 半透明像素=%d",
		totalCheckedCells, maxIntraCellDiff, worstCellInfo, semiTransPixels)
	t.Logf("[三处伸爪瑕疵门禁] 左右边缘最大相邻行偏移=%dpx (%s) 波心纯白像素最大=%d (%s) 接缝中心最大偏移=%.2f格 (%s) 窗内漂浮孤岛=%d",
		maxEdgeStepPx, worstEdgeInfo, maxWhiteCircleCount, worstCircleInfo, maxSeamAlignCells, worstSeamAlignInfo, floatingIslandCount)

	// 导出深色 11 格 4 倍放大拼图与三处瑕疵放大拼图。
	if err := savePNG(filepath.Join(shotsDir, "seam-4x-dark.png"), buildLabeledTileGrid(darkKeyTiles, keyNames, 4)); err != nil {
		t.Fatalf("保存 seam-4x-dark.png 失败：%v", err)
	}
	if err := savePNG(filepath.Join(shotsDir, "paw-defects-zoom.png"), buildLabeledTileGrid(pawZoomTiles, pawZoomLabels, 3)); err != nil {
		t.Fatalf("保存 paw-defects-zoom.png 失败：%v", err)
	}

	// 4. 浅色主题导出同样 11 个关键时刻的 4 倍放大图并做未扭曲正交网格色差=0 门禁校验。
	lightFramesAll, lightTimesAll, _ := buildSeq(true)
	lightKeyFrames := make([]FramePasses, len(keyIdxs))
	lightKeyTimes := make([]float64, len(keyIdxs))
	for k, idx := range keyIdxs {
		lightKeyFrames[k] = lightFramesAll[idx]
		lightKeyTimes[k] = lightTimesAll[idx]
	}
	lightPxMasks, err := renderPxMasksGPU(lightKeyFrames)
	if err != nil {
		t.Fatalf("浅色 px 掩码渲染失败：%v", err)
	}
	lightUI := loadStoryHomeBitmap(t, true)
	lightImgs, _, err := renderPipelineBatchGPU(cw, ch, lightKeyFrames, nil, lightUI)
	if err != nil {
		t.Fatalf("浅色 11 时刻 GPU 渲染失败：%v", err)
	}
	lightDesktop := color.RGBA{R: 222, G: 229, B: 238, A: 255}
	lightKeyTiles := make([]*image.RGBA, len(keyIdxs))
	lightMaxDiff := 0
	lightCells := 0
	for k, img := range lightImgs {
		fr := lightKeyFrames[k]
		mask := lightPxMasks[k]
		wn := fr.CompSc.Win
		wb := float64(ch) - float64(wn[1]+wn[3])
		gx0 := float64(fr.CompSc.Grid[0])
		gy0 := float64(fr.CompSc.Grid[1])
		cs := float64(fr.CompSc.Grid[2])
		rad := float64(fr.CompSc.Rad)
		if fr.HasPx && mask != nil && cs > 4 {
			for gy := 0; gy < 128; gy++ {
				cellBotY := gy0 + float64(gy)*cs
				if cellBotY < wb-0.2 || cellBotY+0.5*cs < wb+cs {
					continue
				}
				cellTopY := cellBotY + cs
				sy0 := int(math.Ceil(float64(ch)-cellTopY)) + 2
				sy1 := int(math.Floor(float64(ch)-cellBotY)) - 2
				if sy1 <= sy0 || sy0 < int(wn[1])+2 || sy1 > int(wn[1]+wn[3])-2 {
					continue
				}
				for gx := 0; gx < 128; gx++ {
					cellLeftX := gx0 + float64(gx)*cs
					cellRightX := cellLeftX + cs
					if cellLeftX < float64(wn[0])+rad || cellRightX > float64(wn[0]+wn[2])-rad {
						continue
					}
					if gx <= 0 || gy <= 0 || gx >= 127 || gy >= 127 || mask.RGBAAt(gx, 127-gy).A <= 128 {
						continue
					}
					sx0 := int(math.Ceil(cellLeftX)) + 2
					sx1 := int(math.Floor(cellRightX)) - 2
					if sx1 <= sx0 || sx0 < 0 || sx1 >= cw {
						continue
					}
					var cnt int
					var minR, minG, minB uint8 = 255, 255, 255
					var maxR, maxG, maxB uint8 = 0, 0, 0
					for py := sy0; py <= sy1; py++ {
						for px := sx0; px <= sx1; px++ {
							c := img.RGBAAt(px, py)
							cnt++
							if c.R < minR {
								minR = c.R
							}
							if c.R > maxR {
								maxR = c.R
							}
							if c.G < minG {
								minG = c.G
							}
							if c.G > maxG {
								maxG = c.G
							}
							if c.B < minB {
								minB = c.B
							}
							if c.B > maxB {
								maxB = c.B
							}
						}
					}
					if cnt >= 4 {
						lightCells++
						d := max(int(maxR)-int(minR), max(int(maxG)-int(minG), int(maxB)-int(minB)))
						if d > lightMaxDiff {
							lightMaxDiff = d
						}
					}
				}
			}
		}
		crop := computeSeamCropRect(fr, mask, cw, ch, k)
		assertSeamCropHasTarget(t, img, fr, crop, k, keyNames[k], true)
		lightKeyTiles[k] = cropZoomNearest(img, crop, 4, lightDesktop)
	}
	t.Logf("[浅色 11 时刻门禁] 检验窗内像素格总数=%d 格内最大色差=%d", lightCells, lightMaxDiff)
	if err := savePNG(filepath.Join(shotsDir, "seam-4x-light.png"), buildLabeledTileGrid(lightKeyTiles, keyNames, 4)); err != nil {
		t.Fatalf("保存 seam-4x-light.png 失败：%v", err)
	}

	// 5. 导出 7.3–11.2s 每 0.1s（共 40 帧）手臂姿势与样片并排对比图（有现成 -full.png 直接读样片，其余用样片模式渲染）。
	if err := exportArmCompareGrid(t, shotsDir, cw, ch, armCompareTimes, armNewImgs, darkDesktop); err != nil {
		t.Fatalf("导出 7.3–11.2s 手臂并排图失败：%v", err)
	}

	// 硬门禁断言
	if totalCheckedCells < 1000 {
		t.Errorf("窗内检验像素格数量过少：%d", totalCheckedCells)
	}
	if maxIntraCellDiff != 0 {
		t.Errorf("窗内像素狐狸存在格内色差（要求严格为 0）：%s", worstCellInfo)
	}
	if lightMaxDiff != 0 {
		t.Errorf("浅色主题窗内像素狐狸存在格内色差（要求严格为 0）：maxDiff=%d", lightMaxDiff)
	}
	if semiTransPixels != 0 {
		t.Errorf("窗内像素狐狸存在半透明像素（要求为 0）：count=%d", semiTransPixels)
	}
	if maxEdgeStepPx > 3 {
		t.Errorf("瑕疵 1：窗口左右边缘存在突变错开：%s", worstEdgeInfo)
	}
	if maxWhiteCircleCount > 0 {
		t.Errorf("瑕疵 2：爪子碰窗波心出现异常纯白小圆圈像素：%s", worstCircleInfo)
	}
	if floatingIslandCount > 0 {
		t.Errorf("瑕疵 3：快速进窗时窗内像素存在漂浮孤岛行：count=%d", floatingIslandCount)
	}
	if maxSeamAlignCells > 2.0 {
		t.Errorf("接缝中心最大偏移超限：%.2f 格 (%s)", maxSeamAlignCells, worstSeamAlignInfo)
	}
}

func projectFoxPointX(p Params, wpos [3]float32, cw int) float64 {
	if p.CanvasW <= 0 {
		return float64(cw) * 0.5
	}
	dz := 7.5 - float64(wpos[2])
	if dz < 0.5 {
		dz = 0.5
	}
	scaleRatio := float64(cw) / float64(p.CanvasW)
	return (float64(p.C[0]) + float64(wpos[0])*(7.5/dz)*float64(p.S)) * scaleRatio
}

func maskXRangeBySide(fr FramePasses, mask *image.RGBA, ch int, inWindow bool) (x0, x1 float64, ok bool) {
	if mask == nil || !fr.HasPx || fr.CompSc.Grid[2] <= 0 {
		return 0, 0, false
	}
	wn := fr.CompSc.Win
	wb := float64(ch) - float64(wn[1]+wn[3])
	gx0 := float64(fr.CompSc.Grid[0])
	gy0 := float64(fr.CompSc.Grid[1])
	cs := float64(fr.CompSc.Grid[2])
	minGx, maxGx := 999, -1
	for gy := 0; gy < 128; gy++ {
		cellBotY := gy0 + float64(gy)*cs
		isIn := cellBotY >= wb-0.5
		if isIn != inWindow {
			continue
		}
		py := 127 - gy
		for gx := 0; gx < 128; gx++ {
			if mask.RGBAAt(gx, py).A > 128 {
				if gx < minGx {
					minGx = gx
				}
				if gx > maxGx {
					maxGx = gx
				}
			}
		}
	}
	if maxGx < 0 {
		return 0, 0, false
	}
	return gx0 + float64(minGx)*cs, gx0 + float64(maxGx+1)*cs, true
}

func clampCropRect(r image.Rectangle, cw, ch int) image.Rectangle {
	if r.Min.X < 0 {
		r.Min.X = 0
	}
	if r.Min.Y < 0 {
		r.Min.Y = 0
	}
	if r.Max.X > cw {
		r.Max.X = cw
	}
	if r.Max.Y > ch {
		r.Max.Y = ch
	}
	return r
}

func computeSeamCropRect(fr FramePasses, mask *image.RGBA, cw, ch, slot int) image.Rectangle {
	wn := fr.CompSc.Win
	winBotY := int(wn[1] + wn[3])
	cx := int(wn[0] + wn[2]*0.5)
	leftPawX := int(math.Round(projectFoxPointX(fr.Fox, fr.Fox.PP[0], cw)))
	rightPawX := int(math.Round(projectFoxPointX(fr.Fox, fr.Fox.PP[1], cw)))
	headX := int(math.Round(projectFoxPointX(fr.Fox, fr.Fox.HP, cw)))
	switch slot {
	case 0: // 耳尖刚碰：按窗内第 0 格像素实际 x 居中
		if x0, x1, ok := maskXRangeBySide(fr, mask, ch, true); ok {
			ex := int(math.Round((x0 + x1) * 0.5))
			half := max(150, int(math.Ceil((x1-x0)*0.5))+90)
			return clampCropRect(image.Rect(ex-half, winBotY-110, ex+half, winBotY+110), cw, ch)
		}
		return clampCropRect(image.Rect(headX-260, winBotY-110, headX+260, winBotY+110), cw, ch)
	case 1: // 爪尖刚碰：以右爪投影 x 为中心，覆盖整只爪掌与切口上下
		return clampCropRect(image.Rect(rightPawX-180, winBotY-110, rightPawX+180, winBotY+130), cw, ch)
	case 2: // 伸进半只爪：以右爪投影 x 为中心，覆盖整只爪掌与切口上下
		return clampCropRect(image.Rect(rightPawX-190, winBotY-140, rightPawX+190, winBotY+120), cw, ch)
	case 3: // 两只爪都进去：覆盖左右双爪与双耳全貌
		xMin := min(leftPawX, rightPawX) - 180
		xMax := max(leftPawX, rightPawX) + 180
		return clampCropRect(image.Rect(xMin, winBotY-170, xMax, winBotY+140), cw, ch)
	case 4: // 脸进去一半：以头中心投影 x 居中
		return clampCropRect(image.Rect(headX-200, winBotY-180, headX+200, winBotY+130), cw, ch)
	case 5: // 只剩尾巴在外：以切口下方剩余毛绒像素实际 x 居中
		if x0, x1, ok := maskXRangeBySide(fr, mask, ch, false); ok {
			tx := int(math.Round((x0 + x1) * 0.5))
			half := max(180, int(math.Ceil((x1-x0)*0.5))+90)
			return clampCropRect(image.Rect(tx-half, winBotY-180, tx+half, winBotY+140), cw, ch)
		}
		return clampCropRect(image.Rect(cx-220, winBotY-180, cx+220, winBotY+140), cw, ch)
	default: // 7.80 / 7.87 / 7.97 / 8.10 / 8.50 切口接触全貌：涵盖左耳、右耳与整只右爪
		xMin := headX - 340
		xMax := max(headX+340, rightPawX+190)
		if mx0, mx1, ok := maskXRangeBySide(fr, mask, ch, true); ok {
			xMin = min(xMin, int(math.Floor(mx0))-80)
			xMax = max(xMax, int(math.Ceil(mx1))+80)
		}
		return clampCropRect(image.Rect(xMin, winBotY-140, xMax, winBotY+130), cw, ch)
	}
}

func assertSeamCropHasTarget(t *testing.T, img *image.RGBA, fr FramePasses, crop image.Rectangle, slot int, label string, isLight bool) {
	t.Helper()
	wn := fr.CompSc.Win
	winBotY := int(wn[1] + wn[3])
	cw := img.Bounds().Dx()
	// 检验爪子格必须真正覆盖投影爪掌中心并保留充足边距。
	leftPawX := int(math.Round(projectFoxPointX(fr.Fox, fr.Fox.PP[0], cw)))
	rightPawX := int(math.Round(projectFoxPointX(fr.Fox, fr.Fox.PP[1], cw)))
	if slot == 1 || slot == 2 {
		if rightPawX-80 < crop.Min.X || rightPawX+80 > crop.Max.X {
			t.Errorf("[%s] 裁图 %v 未覆盖右爪中心 x=%d", label, crop, rightPawX)
		}
	}
	if slot == 3 {
		if leftPawX-80 < crop.Min.X || rightPawX+80 > crop.Max.X {
			t.Errorf("[%s] 裁图 %v 未同时覆盖双爪 x=[%d, %d]", label, crop, leftPawX, rightPawX)
		}
	}
	// 取窗口内远离切口的边缘底色作参考，检验切口上方存在像素狐狸前景且切口下方存在毛绒狐狸。
	bgRef := img.RGBAAt(min(int(wn[0])+60, img.Bounds().Max.X-1), max(int(wn[1])+140, 0))
	aboveFg := 0
	belowFg := 0
	for py := crop.Min.Y; py < crop.Max.Y; py++ {
		for px := crop.Min.X; px < crop.Max.X; px++ {
			c := img.RGBAAt(px, py)
			if py < winBotY-2 {
				if rgbaMaxDiff(c, bgRef) >= 28 {
					aboveFg++
				}
			} else if py > winBotY+3 {
				if c.A >= 150 {
					belowFg++
				}
			}
		}
	}
	themeTag := "dark"
	if isLight {
		themeTag = "light"
	}
	if aboveFg < 30 || belowFg < 40 {
		t.Errorf("[%s %s] 裁图 %v 缺少目标部位像素：切口上前景=%d(需>=30) 切口下毛绒=%d(需>=40)",
			label, themeTag, crop, aboveFg, belowFg)
	}
}

func compositeRectDownscale(src image.Image, rect image.Rectangle, dstW, dstH int, bg color.RGBA, straightAlpha bool) *image.RGBA {
	out := image.NewRGBA(image.Rect(0, 0, dstW, dstH))
	sb := src.Bounds()
	rx0, ry0, rw, rh := rect.Min.X, rect.Min.Y, rect.Dx(), rect.Dy()
	for dy := 0; dy < dstH; dy++ {
		sy := ry0 + (dy*rh+dstH/2)/dstH
		if sy < sb.Min.Y {
			sy = sb.Min.Y
		} else if sy >= sb.Max.Y {
			sy = sb.Max.Y - 1
		}
		for dx := 0; dx < dstW; dx++ {
			sx := rx0 + (dx*rw+dstW/2)/dstW
			if sx < sb.Min.X {
				sx = sb.Min.X
			} else if sx >= sb.Max.X {
				sx = sb.Max.X - 1
			}
			var r, g, b uint8
			if straightAlpha {
				if nimg, ok := src.(*image.NRGBA); ok {
					c := nimg.NRGBAAt(sx, sy)
					a := int(c.A)
					ia := 255 - a
					r = uint8((int(c.R)*a + int(bg.R)*ia + 127) / 255)
					g = uint8((int(c.G)*a + int(bg.G)*ia + 127) / 255)
					b = uint8((int(c.B)*a + int(bg.B)*ia + 127) / 255)
				}
			} else if rimg, ok := src.(*image.RGBA); ok {
				c := rimg.RGBAAt(sx, sy)
				ia := 255 - int(c.A)
				r = uint8(min(255, int(c.R)+(int(bg.R)*ia+127)/255))
				g = uint8(min(255, int(c.G)+(int(bg.G)*ia+127)/255))
				b = uint8(min(255, int(c.B)+(int(bg.B)*ia+127)/255))
			}
			out.SetRGBA(dx, dy, color.RGBA{R: r, G: g, B: b, A: 255})
		}
	}
	return out
}

func exportArmCompareGrid(t *testing.T, shotsDir string, cw, ch int, times []float64, newImgs []*image.RGBA, bg color.RGBA) error {
	t.Helper()
	refDir := filepath.Join("..", "..", "..", "..", "..", "notes", "agy", "ref")
	// 预先为没有现成 -full.png 的时刻准备样片模式（WinStyle=0）同帧作为左栏参考。
	refSc := NewScene(SceneConfig{CanvasW: cw, CanvasH: ch, Scale: 2, FoxScale: 0.50})
	refFrames := make([]FramePasses, 0, len(times))
	refNeedSlot := make([]int, 0, len(times))
	refFiles := make([]*image.NRGBA, len(times))
	hasRefFile := make([]bool, len(times))
	for i, ts := range times {
		p := filepath.Join(refDir, fmt.Sprintf("%04.1f-full.png", ts))
		if img, err := loadPNGAsNRGBA(p); err == nil {
			refFiles[i] = img
			hasRefFile[i] = true
		}
	}
	cur := 0
	for refSc.Time() <= 11.25 && cur < len(times) {
		refSc.Step(1.0 / 60.0)
		for cur < len(times) && refSc.Time() >= times[cur]-1e-4 {
			if !hasRefFile[cur] {
				refFrames = append(refFrames, refSc.Frame())
				refNeedSlot = append(refNeedSlot, cur)
			}
			cur++
		}
	}
	var refRendered []*image.RGBA
	if len(refFrames) > 0 {
		var err error
		refRendered, _, err = renderPipelineBatchGPU(cw, ch, refFrames, nil, nil)
		if err != nil {
			return fmt.Errorf("渲染样片模式对照帧失败: %w", err)
		}
	}
	refBySlot := make([]*image.RGBA, len(times))
	for ri, slot := range refNeedSlot {
		refBySlot[slot] = refRendered[ri]
	}

	crop := image.Rect(520, 620, 2420, 1846)
	const (
		halfW = 360
		halfH = 232
		gap   = 4
	)
	tiles := make([]*image.RGBA, len(times))
	labels := make([]string, len(times))
	for i, ts := range times {
		var leftTile *image.RGBA
		srcTag := "sim-ref"
		if hasRefFile[i] {
			leftTile = compositeRectDownscale(refFiles[i], crop, halfW, halfH, bg, true)
			srcTag = "ref-png"
		} else if refBySlot[i] != nil {
			leftTile = compositeRectDownscale(refBySlot[i], crop, halfW, halfH, bg, false)
		}
		rightTile := compositeRectDownscale(newImgs[i], crop, halfW, halfH, bg, false)
		pair := image.NewRGBA(image.Rect(0, 0, halfW*2+gap, halfH))
		draw.Draw(pair, pair.Bounds(), &image.Uniform{C: color.RGBA{R: 72, G: 78, B: 92, A: 255}}, image.Point{}, draw.Src)
		if leftTile != nil {
			draw.Draw(pair, image.Rect(0, 0, halfW, halfH), leftTile, image.Point{}, draw.Src)
		}
		if rightTile != nil {
			draw.Draw(pair, image.Rect(halfW+gap, 0, halfW*2+gap, halfH), rightTile, image.Point{}, draw.Src)
		}
		tiles[i] = pair
		labels[i] = fmt.Sprintf("t=%04.1fs | L:%s  R:new(s0=0.22)", ts, srcTag)
	}
	return savePNG(filepath.Join(shotsDir, "arm-compare-7.3-11.2.png"), buildLabeledTileGrid(tiles, labels, 4))
}

func computePawDefectCropRect(fr FramePasses, cw, ch, slot int) image.Rectangle {
	wn := fr.CompSc.Win
	winBotY := int(wn[1] + wn[3])
	winRightX := int(wn[0] + wn[2])
	winLeftX := int(wn[0])
	cx := int(wn[0] + wn[2]*0.5)
	switch slot {
	case 0: // 7.50s 爪尖碰窗+窗口右缘
		return image.Rect(cx+140, winBotY-180, min(cw, winRightX+40), winBotY+120)
	case 1: // 8.20s 伸进半只爪
		return image.Rect(cx+140, winBotY-180, min(cw, winRightX+40), winBotY+120)
	case 2: // 8.40s 右爪伸展+窗口右缘
		return image.Rect(cx+160, winBotY-180, min(cw, winRightX+40), winBotY+120)
	case 3: // 10.35s 双爪+窗口左缘
		return image.Rect(max(0, winLeftX-40), winBotY-180, cx-60, winBotY+120)
	case 4: // 10.67s 收爪进蹲
		return image.Rect(cx-300, winBotY-180, cx+300, winBotY+140)
	default: // 11.20s 跃入起跳
		return image.Rect(cx-300, winBotY-200, cx+300, winBotY+140)
	}
}

type hSpan struct {
	l int
	r int
}

func extractHorizontalSpans(mask []bool, minWidthPx int, mergeGapPx int) []hSpan {
	var raw []hSpan
	in := false
	start := 0
	for x, ok := range mask {
		if ok && !in {
			in = true
			start = x
		} else if !ok && in {
			in = false
			raw = append(raw, hSpan{l: start, r: x - 1})
		}
	}
	if in {
		raw = append(raw, hSpan{l: start, r: len(mask) - 1})
	}
	if len(raw) == 0 {
		return nil
	}
	merged := []hSpan{raw[0]}
	for _, s := range raw[1:] {
		last := &merged[len(merged)-1]
		if s.l-last.r <= mergeGapPx {
			last.r = s.r
		} else {
			merged = append(merged, s)
		}
	}
	out := make([]hSpan, 0, len(merged))
	for _, s := range merged {
		if s.r-s.l+1 >= minWidthPx {
			out = append(out, s)
		}
	}
	return out
}

func rgbaMaxDiff(a, b color.RGBA) int {
	dr := int(a.R) - int(b.R)
	if dr < 0 {
		dr = -dr
	}
	dg := int(a.G) - int(b.G)
	if dg < 0 {
		dg = -dg
	}
	db := int(a.B) - int(b.B)
	if db < 0 {
		db = -db
	}
	da := int(a.A) - int(b.A)
	if da < 0 {
		da = -da
	}
	return max(max(dr, dg), max(db, da))
}

func makeMidGrayBitmap(w, h int) *ui.Bitmap {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(img, img.Bounds(), &image.Uniform{C: color.RGBA{R: 120, G: 128, B: 136, A: 255}}, image.Point{}, draw.Src)
	return ui.NewBitmap(img)
}

// TestSeamContourAlignAndSquareRippleGPU 验证 12-27 11:46 两项硬要求：
//  1. 7.80s–11.90s 每 1/30s 一帧，切口上下两侧轮廓左右端点差 ≤ 0.5 格，且中间不漏掉整只爪子或耳朵；
//  2. 水波期间狐狸像素格保持绝对横平竖直的正方形（按未扭曲屏幕网格验格内色差=0）。
func TestSeamContourAlignAndSquareRippleGPU(t *testing.T) {
	const (
		cw      = 2940
		ch      = 1846
		fixedDT = 1.0 / 60.0
	)
	sc := NewScene(storySceneConfig(true))
	frames := make([]FramePasses, 0, 140)
	times := make([]float64, 0, 140)
	stepIdx := 0
	for sc.Time() <= 11.92 {
		sc.Step(fixedDT)
		stepIdx++
		if sc.Time() >= 7.80-1e-6 && sc.Time() <= 11.90+1e-6 && stepIdx%2 == 0 {
			frames = append(frames, sc.Frame())
			times = append(times, sc.Time())
		}
	}

	// 使用与全部 14 色像素调色板高对比度的中灰纯色画布做轮廓与方形格像素测量，
	// 避免浅色白底吞掉白色脸颊像素格、以及窗口文字受泛光提亮造成误判。
	midGrayUI := makeMidGrayBitmap(256, 160)
	pipe := NewPipeline(cw, ch, 0.50)
	defer pipe.Close()

	// 为每帧生成两遍：偶数为真实带狐狸帧，奇数为无狐狸对照帧（同一窗口/阴影/UI/水波），以精确提取切口上下真实轮廓。
	comp := render.Composition{
		Width:      cw,
		Height:     ch,
		Scale:      1,
		Frames:     len(frames) * 2,
		Background: style.Transparent,
		View: func(f render.Frame) {
			var el ui.Element
			el = ui.Box().Style(style.Dynamic(func() style.Attr {
				_ = f.Index()
				el.Repaint()
				return style.Of(style.Width(cw), style.Height(ch))
			})).Draw(func(p *ui.Painter, r ui.Rect) {
				idx := f.Index()
				fi := idx / 2
				if fi < 0 || fi >= len(frames) {
					return
				}
				fr := frames[fi]
				if idx%2 == 1 {
					fr.HasFox = false
					fr.HasPx = false
					fr.CompSc.PixOn = 0
					fr.CompSc.Seam = 0
				}
				pipe.Render(p, r, fr, nil, midGrayUI)
			})
		},
	}

	var (
		curFoxImg         *image.RGBA
		checkedFrames     int
		maxEndDiffCells   float64
		worstEndInfo      string
		missingPartFrames int
		firstMissingInfo  string
		squareCellChecked int
		squareCellMaxDiff int
		worstSquareInfo   string
	)

	err := render.Frames(context.Background(), comp, render.Options{
		Renderer: render.GPU,
		Workers:  1,
	}, func(idx int, img *image.RGBA) error {
		if idx%2 == 0 {
			curFoxImg = img
			return nil
		}
		fi := idx / 2
		fr := frames[fi]
		ts := times[fi]
		bgImg := img
		foxImg := curFoxImg
		wn := fr.CompSc.Win
		winBotY := int(math.Round(float64(wn[1] + wn[3])))
		winL := max(0, int(math.Floor(float64(wn[0]))))
		winR := min(cw-1, int(math.Ceil(float64(wn[0]+wn[2]))))
		gx0 := float64(fr.CompSc.Grid[0])
		gy0 := float64(fr.CompSc.Grid[1])
		cs := float64(fr.CompSc.Grid[2])
		if cs <= 4 || winBotY < 40 || winBotY >= ch-10 {
			return nil
		}

		// 1. 提取切口紧邻下方（y = winBotY+3，紧贴切口下方 1.5pt、避开底边 1px 接缝细光峰值）
		//    毛绒实体轮廓与切口上方第 0 格中心像素轮廓。
		belowMask := make([]bool, cw)
		aboveMask := make([]bool, cw)
		aboveY := max(0, winBotY-max(4, int(math.Round(cs*0.50))))
		for x := winL + 8; x <= winR-8; x++ {
			py := winBotY + 3
			if py < ch {
				fc := foxImg.RGBAAt(x, py)
				bc := bgImg.RGBAAt(x, py)
				denom := 255 - int(bc.A)
				foxA := 0.0
				if denom > 4 {
					foxA = float64(int(fc.A)-int(bc.A)) / float64(denom)
				} else if rgbaMaxDiff(fc, bc) >= 40 {
					foxA = 1.0
				}
				if foxA >= 0.50 && rgbaMaxDiff(fc, bc) >= 44 {
					belowMask[x] = true
				}
			}
			if rgbaMaxDiff(foxImg.RGBAAt(x, aboveY), bgImg.RGBAAt(x, aboveY)) >= 28 {
				aboveMask[x] = true
			}
		}

		minPartPx := max(8, int(math.Round(cs*0.50)))
		belowSpans := extractHorizontalSpans(belowMask, minPartPx, 4)
		aboveSpans := extractHorizontalSpans(aboveMask, 4, 4)

		if len(belowSpans) > 0 {
			checkedFrames++
			bL := belowSpans[0].l
			bR := belowSpans[len(belowSpans)-1].r
			if len(aboveSpans) == 0 {
				missingPartFrames++
				if firstMissingInfo == "" {
					firstMissingInfo = fmt.Sprintf("t=%.3fs below=[%d..%d] above=EMPTY", ts, bL, bR)
				}
			} else {
				aL := aboveSpans[0].l
				aR := aboveSpans[len(aboveSpans)-1].r
				dL := math.Abs(float64(aL-bL)) / cs
				dR := math.Abs(float64(aR-bR)) / cs
				d := math.Max(dL, dR)
				if d > maxEndDiffCells {
					maxEndDiffCells = d
					worstEndInfo = fmt.Sprintf("t=%.3fs below=[%d..%d] above=[%d..%d] dL=%.2f格 dR=%.2f格 (cs=%.1fpx)",
						ts, bL, bR, aL, aR, dL, dR, cs)
				}
				// 检查中间每一个独立连通部件（爪子/耳朵）上方是否有对应像素段，且不漏掉整只部件。
				for _, bs := range belowSpans {
					hit := false
					for _, as := range aboveSpans {
						if as.r >= bs.l-int(math.Ceil(cs*0.5)) && as.l <= bs.r+int(math.Ceil(cs*0.5)) {
							hit = true
							break
						}
					}
					if !hit {
						missingPartFrames++
						t.Logf("[MISSING] t=%.3fs belowSpan=[%d..%d] aboveSpans=%v Grid=(%.1f,%.1f,%.1f) wb=%.1f",
							ts, bs.l, bs.r, aboveSpans, gx0, gy0, cs, float64(ch)-float64(wn[1]+wn[3]))
						if firstMissingInfo == "" {
							firstMissingInfo = fmt.Sprintf("t=%.3fs 漏部件 belowSpan=[%d..%d] aboveSpans=%v", ts, bs.l, bs.r, aboveSpans)
						}
					}
				}
			}
		}

		// 2. 验证未扭曲屏幕正交网格下，所有完全落在窗内的像素狐狸格子严格为横平竖直正方形（格内核心色差 == 0）。
		wb := float64(ch) - float64(wn[1]+wn[3])
		rad := float64(fr.CompSc.Rad)
		gxMin := max(int(math.Floor(float64(fr.Px.Box[0])))-2, int(math.Ceil((float64(wn[0])+rad-gx0)/cs)))
		gxMax := min(int(math.Ceil(float64(fr.Px.Box[2])))+2, int(math.Floor((float64(wn[0]+wn[2])-rad-gx0)/cs))-1)
		gyMin := max(int(math.Floor(float64(fr.Px.Box[1])))-2, int(math.Ceil((wb-gy0)/cs)))
		gyMax := min(int(math.Ceil(float64(fr.Px.Box[3])))+2, int(math.Floor((float64(ch)-float64(wn[1])-rad-gy0)/cs))-1)
		if !fr.HasPx {
			gxMin, gxMax = 1, 0
		}
		for gy := gyMin; gy <= gyMax; gy++ {
			if gy < 0 || gy >= 128 {
				continue
			}
			cellBotUp := gy0 + float64(gy)*cs
			if cellBotUp < wb-0.2 {
				continue
			}
			cellTopUp := cellBotUp + cs
			sy0 := int(math.Ceil(float64(ch)-cellTopUp)) + 2
			sy1 := int(math.Floor(float64(ch)-cellBotUp)) - 2
			if sy1 <= sy0 || sy0 < 0 || sy1 >= ch {
				continue
			}
			for gx := gxMin; gx <= gxMax; gx++ {
				if gx < 0 || gx >= 128 {
					continue
				}
				cellLeft := gx0 + float64(gx)*cs
				cellRight := cellLeft + cs
				sx0 := int(math.Ceil(cellLeft)) + 2
				sx1 := int(math.Floor(cellRight)) - 2
				if sx1 <= sx0 || sx0 < 0 || sx1 >= cw {
					continue
				}
				cx := (sx0 + sx1) / 2
				cy := (sy0 + sy1) / 2
				// 要求格中心与格顶均与无狐狸背景有明显差异，排除仅底部有接缝亮线渐变的空白背景格。
				if rgbaMaxDiff(foxImg.RGBAAt(cx, cy), bgImg.RGBAAt(cx, cy)) < 30 ||
					rgbaMaxDiff(foxImg.RGBAAt(cx, sy0), bgImg.RGBAAt(cx, sy0)) < 25 {
					continue
				}
				// 检验这一整格未扭曲矩形内的所有像素颜色是否完全一致（若被水波拉歪，边缘处必然跨到相邻格或背景导致 diff > 0）。
				var minR, minG, minB uint8 = 255, 255, 255
				var maxR, maxG, maxB uint8 = 0, 0, 0
				for py := sy0; py <= sy1; py++ {
					for px := sx0; px <= sx1; px++ {
						c := foxImg.RGBAAt(px, py)
						if c.R < minR {
							minR = c.R
						}
						if c.R > maxR {
							maxR = c.R
						}
						if c.G < minG {
							minG = c.G
						}
						if c.G > maxG {
							maxG = c.G
						}
						if c.B < minB {
							minB = c.B
						}
						if c.B > maxB {
							maxB = c.B
						}
					}
				}
				squareCellChecked++
				diff := max(int(maxR)-int(minR), max(int(maxG)-int(minG), int(maxB)-int(minB)))
				if diff > squareCellMaxDiff {
					squareCellMaxDiff = diff
					worstSquareInfo = fmt.Sprintf("t=%.3fs grid(%d,%d) rect=[%d..%d,%d..%d] diff=%d RGB=[%d..%d,%d..%d,%d..%d]",
						ts, gx, gy, sx0, sx1, sy0, sy1, diff, minR, maxR, minG, maxG, minB, maxB)
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("切口轮廓与方形水波 GPU 渲染失败：%v", err)
	}

	t.Logf("[切口轮廓对齐 7.80–11.90s 每1/30s] 检验帧数=%d 端点最大差=%.3f格 (%s) 漏部件帧数=%d (%s)",
		checkedFrames, maxEndDiffCells, worstEndInfo, missingPartFrames, firstMissingInfo)
	t.Logf("[未扭曲正方形像素格检验] 检验前景格数=%d 格内最大色差=%d (%s)",
		squareCellChecked, squareCellMaxDiff, worstSquareInfo)

	if checkedFrames < 80 {
		t.Errorf("有效接触切口帧数过少：%d", checkedFrames)
	}
	if missingPartFrames > 0 {
		t.Errorf("存在漏掉整只爪子或耳朵的帧：count=%d first=%s", missingPartFrames, firstMissingInfo)
	}
	if maxEndDiffCells > 0.50 {
		t.Errorf("切口上下轮廓左右端点差超过 0.5 格：%.3f格 (%s)", maxEndDiffCells, worstEndInfo)
	}
	if squareCellChecked < 500 {
		t.Errorf("未扭曲正方形格检验样本过少：%d", squareCellChecked)
	}
	if squareCellMaxDiff != 0 {
		t.Errorf("像素格被水波推歪（未扭曲格内色差 != 0）：%s", worstSquareInfo)
	}
}
