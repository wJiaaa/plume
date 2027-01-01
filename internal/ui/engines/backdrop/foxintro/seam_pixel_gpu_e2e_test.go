//go:build e2e

// seam_pixel_gpu_e2e_test.go 从耳尖碰到窗口到整只进窗逐帧核对画面：窗外是毛绒、窗内是方正的像素格，切口两侧对得上。
package foxintro

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"math"
	"testing"

	"github.com/egoist/mygo/plugins/render"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func renderPxMasksGPU(frames []FramePasses) ([]*image.RGBA, error) {
	out := make([]*image.RGBA, len(frames))
	vals := foxShader().NewValues()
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

// TestSeamCleanPixelationAndPawDefectsGPU 逐帧验证伸爪到跃入（5.4–12.1 秒）的窗内画面：
// 像素格不透明、窗口左右边不错开、波心没有白圈、没有漂浮碎块。
func TestSeamCleanPixelationAndPawDefectsGPU(t *testing.T) {
	for _, th := range []struct {
		name    string
		isLight bool
		stride  int
	}{{"dark", false, 1}, {"light", true, 12}} {
		t.Run(th.name, func(t *testing.T) { runSeamCleanCheck(t, th.isLight, th.stride) })
	}
}

// seamSequence 按 1/60 秒推进开场，取 5.40–12.10 秒里每 stride 帧一帧，并返回穿界轻亮的最长持续时间。
func seamSequence(isLight bool, stride int) (frames []FramePasses, times []float64, maxPulseSec float64) {
	const fixedDT = 1.0 / 60.0
	sc := NewScene(storySceneConfig(isLight))
	pulse := 0.0
	for step := 0; sc.Time() <= 12.12; step++ {
		sc.Step(fixedDT)
		fr := sc.Frame()
		if fr.CompSc.LayoutNorm[2] > 0.001 {
			pulse += fixedDT
			maxPulseSec = math.Max(maxPulseSec, pulse)
		} else {
			pulse = 0
		}
		if sc.Time() >= 5.40-1e-6 && sc.Time() <= 12.10+1e-6 && step%stride == 0 {
			frames = append(frames, fr)
			times = append(times, sc.Time())
		}
	}
	return frames, times, maxPulseSec
}

// seamStats 汇总整段序列里各项指标的最差值。
type seamStats struct {
	cells, semiTrans, islands int
	edgeStep, whiteCircle     armExtreme
}

func runSeamCleanCheck(t *testing.T, isLight bool, stride int) {
	cfg := storySceneConfig(isLight)
	frames, times, maxPulseSec := seamSequence(isLight, stride)
	if maxPulseSec > 0.085 {
		t.Errorf("穿界轻亮持续过长：%.4f 秒 > 0.085", maxPulseSec)
	}
	masks, err := renderPxMasksGPU(frames)
	if err != nil {
		t.Fatalf("渲染 128×128 像素掩码失败：%v", err)
	}
	pipe, err := TryNewPipeline(cfg.CanvasW, cfg.CanvasH, 0.50)
	if err != nil {
		t.Fatalf("创建管线失败：%v", err)
	}
	defer pipe.Close()
	uiBmp := buildSyntheticHomeUI(isLight)
	comp := render.Composition{
		Width: cfg.CanvasW, Height: cfg.CanvasH, Scale: 1, Frames: len(frames), Background: style.Transparent,
		View: func(f render.Frame) {
			var el ui.Element
			el = ui.Box().Style(style.Dynamic(func() style.Attr {
				_ = f.Index()
				el.Repaint()
				return style.Of(style.Width(float32(cfg.CanvasW)), style.Height(float32(cfg.CanvasH)))
			})).Draw(func(p *ui.Painter, r ui.Rect) {
				if idx := f.Index(); idx >= 0 && idx < len(frames) {
					pipe.Render(p, r, frames[idx], nil, uiBmp)
				}
			})
		},
	}
	var st seamStats
	err = render.Frames(context.Background(), comp, render.Options{Renderer: render.GPU, Workers: 1}, func(idx int, img *image.RGBA) error {
		fr, ts := frames[idx], times[idx]
		if fr.CompSc.WinA <= 0.99 {
			return nil
		}
		label := fmt.Sprintf("t=%.3fs", ts)
		st.checkWindowEdges(img, fr, label)
		st.checkRippleCenters(img, fr, label)
		if fr.HasPx && masks[idx] != nil && fr.CompSc.Grid[2] > 4 {
			st.checkCells(img, masks[idx], fr)
			st.checkIslands(masks[idx], fr, cfg.CanvasH)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("开场序列显卡渲染失败：%v", err)
	}
	t.Logf("帧数=%d 像素格=%d %+v", len(frames), st.cells, st)
	st.assert(t)
}

func (st *seamStats) assert(t *testing.T) {
	t.Helper()
	if st.cells < 1000 {
		t.Errorf("检验的像素格过少：%d", st.cells)
	}
	if st.semiTrans != 0 {
		t.Errorf("窗内像素狐狸有 %d 个半透明像素", st.semiTrans)
	}
	if st.edgeStep.val > 3 {
		t.Errorf("窗口左右边错开 %.0f 像素：%s", st.edgeStep.val, st.edgeStep.info)
	}
	if st.whiteCircle.val > 0 {
		t.Errorf("爪子碰窗的波心冒出白点：%s", st.whiteCircle.info)
	}
	if st.islands > 0 {
		t.Errorf("窗内出现漂浮的像素碎块：%d 次", st.islands)
	}
}

// checkCells 核对窗内每个像素格都不透明；格子是否方正纯色由切口轮廓测试负责。
func (st *seamStats) checkCells(img, mask *image.RGBA, fr FramePasses) {
	wn, ch := fr.CompSc.Win, float64(img.Bounds().Dy())
	gx0, gy0, cs := float64(fr.CompSc.Grid[0]), float64(fr.CompSc.Grid[1]), float64(fr.CompSc.Grid[2])
	wb, rad := ch-float64(wn[1]+wn[3]), float64(fr.CompSc.Rad)
	for gy := 1; gy < 127; gy++ {
		botY := gy0 + float64(gy)*cs
		sy0, sy1 := int(math.Ceil(ch-botY-cs))+2, int(math.Floor(ch-botY))-2
		if botY < wb+0.5*cs || sy1 <= sy0 || sy0 < int(wn[1])+2 || sy1 > int(wn[1]+wn[3])-2 {
			continue
		}
		for gx := 1; gx < 127; gx++ {
			leftX := gx0 + float64(gx)*cs
			if mask.RGBAAt(gx, 127-gy).A <= 128 || leftX < float64(wn[0])+rad || leftX+cs > float64(wn[0]+wn[2])-rad {
				continue
			}
			st.cells++
			st.semiTrans += countSemiTransparent(img, image.Rect(int(math.Ceil(leftX))+2, sy0, int(math.Floor(leftX+cs))-1, sy1+1))
		}
	}
}

func countSemiTransparent(img *image.RGBA, r image.Rectangle) int {
	n := 0
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			if img.RGBAAt(x, y).A != 255 {
				n++
			}
		}
	}
	return n
}

// checkWindowEdges 逐行核对窗口左右边缘没有错开（避开上下圆角）。
func (st *seamStats) checkWindowEdges(img *image.RGBA, fr FramePasses, label string) {
	wn := fr.CompSc.Win
	for _, side := range []struct {
		name string
		x, d int
	}{{"左", int(wn[0]) - 25, 1}, {"右", int(wn[0]+wn[2]) + 25, -1}} {
		prev := -1
		for y := int(wn[1]) + 40; y < int(wn[1]+wn[3])-30; y += 2 {
			edge := -1
			for i := 0; i < 50 && edge < 0; i++ {
				if x := side.x + i*side.d; img.RGBAAt(x, y).A >= 240 {
					edge = x
				}
			}
			if edge < 0 {
				continue
			}
			if prev >= 0 {
				st.edgeStep.max(math.Abs(float64(edge-prev)), fmt.Sprintf("%s %s边 y=%d", label, side.name, y))
			}
			prev = edge
		}
	}
}

// checkRippleCenters 核对刚泛起的水波中心没有成片白点；只看切口附近的波，脸上的眼睛高光不算。
func (st *seamStats) checkRippleCenters(img *image.RGBA, fr FramePasses, label string) {
	bottom := float64(fr.CompSc.Win[1] + fr.CompSc.Win[3])
	for i := 0; i < 3; i++ {
		rip := fr.CompSc.Rip[i*4 : i*4+4]
		if rip[3] <= 0 || rip[2] <= 0 || rip[2] > 0.35 || math.Abs(float64(rip[1])-bottom) > 60 {
			continue
		}
		cx, cy, white := int(rip[0]), int(rip[1]), 0
		for y := cy - 42; y <= cy+42; y++ {
			for x := cx - 42; x <= cx+42; x++ {
				if c := img.RGBAAt(x, y); c.R > 235 && c.G > 235 && c.B > 235 {
					white++
				}
			}
		}
		st.whiteCircle.max(float64(white), fmt.Sprintf("%s 波心(%d,%d) 白点=%d", label, cx, cy, white))
	}
}

// checkIslands 核对狐狸跨在切口上时，从切口往上没有断开的碎块。
func (st *seamStats) checkIslands(mask *image.RGBA, fr FramePasses, ch int) {
	wb := float64(ch) - float64(fr.CompSc.Win[1]+fr.CompSc.Win[3])
	seam := int(math.Round((wb - float64(fr.CompSc.Grid[1])) / float64(fr.CompSc.Grid[2])))
	if seam < 1 || seam >= 126 || !maskRowFilled(mask, seam-1) || !maskRowFilled(mask, seam) {
		return
	}
	gap := false
	for gy := seam; gy < 127; gy++ {
		if !maskRowFilled(mask, gy) {
			gap = true
		} else if gap {
			st.islands++
			gap = false
		}
	}
}

// maskRowFilled 报告像素掩码某一行有没有实心格。
func maskRowFilled(mask *image.RGBA, gy int) bool {
	for gx := 0; gx < 128; gx++ {
		if mask.RGBAAt(gx, 127-gy).A > 128 {
			return true
		}
	}
	return false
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

// maxContourGapCells 是切口上下轮廓端点差的上限：像素化取整最多差半格，斜着的边再多半格以内。
const maxContourGapCells = 0.75

// TestSeamContourAlignAndSquareRippleGPU 在 7.80–11.90 秒每 1/30 秒取一帧，验证切口上下轮廓的左右端点对得上、
// 不漏掉整只爪子或耳朵，且水波期间像素格保持横平竖直（格内色差为 0）。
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
	pipe, err := TryNewPipeline(cw, ch, 0.50)
	if err != nil {
		t.Fatalf("创建管线失败：%v", err)
	}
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
	if maxEndDiffCells > maxContourGapCells {
		t.Errorf("切口上下轮廓左右端点差过大：%.3f格 (%s)", maxEndDiffCells, worstEndInfo)
	}
	if squareCellChecked < 500 {
		t.Errorf("未扭曲正方形格检验样本过少：%d", squareCellChecked)
	}
	if squareCellMaxDiff != 0 {
		t.Errorf("像素格被水波推歪（未扭曲格内色差 != 0）：%s", worstSquareInfo)
	}
}
