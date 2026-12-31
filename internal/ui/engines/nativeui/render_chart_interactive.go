// render_chart_interactive.go 实现原生 Chart（bar/line/area/pie）的柔和 Satin 绘制、
// 稳态 0fps 入场动画与悬停交互联动（严格遵循 MyGo 1.0 Draw 零 Signal.Get 与 ReduceMotion 瞬切契约）。
package nativeui

import (
	"fmt"
	"math"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/chart"

	"plume/internal/ui/engines/nativeui/dsl"
	"plume/internal/ui/engines/nativeui/figure"
	"plume/internal/ui/tokens/theme"
)

// chartEaseOut 以三次缓出近似 cubic-bezier(0.22, 1, 0.36, 1)，零额外跨包依赖且落定柔和。
func chartEaseOut(u float32) float32 {
	inv := 1 - max(0, min(1, u))
	return 1 - inv*inv*inv
}

const (
	chartBarEnterDuration  = 320 * time.Millisecond
	chartLineEnterDuration = 380 * time.Millisecond
	chartPieEnterDuration  = 380 * time.Millisecond
	chartSelMoveDuration   = 140 * time.Millisecond
)

// newChartEntranceLoop 为原生图表提供单次 0→1 入场缓动进度读取器：
// 减弱动效开启时直接停在 1.0 且零帧循环；播放完毕达 1.0 立即返回 false 停钟（稳态严格 0fps）。
// 进度由主线程局部普通 float32 持有，Draw 回调读取零 Signal.Get()，避免订阅泄漏。
func newChartEntranceLoop(el ui.Element, dur time.Duration, isReduced func() bool) func() float32 {
	if dur <= 0 || (isReduced != nil && ui.Untrack(isReduced)) {
		return func() float32 { return 1 }
	}
	progress := float32(0)
	var elapsed time.Duration
	// 因为 MyGo 1.0 OnFrame 返回 false 即永久停钟，所以此处单次创建并在收敛后返回 false 保障稳态 0fps。
	ui.OnFrame(func(f ui.Frame) bool {
		if isReduced != nil && ui.Untrack(isReduced) {
			progress = 1
			el.Repaint()
			return false
		}
		if f.Delta > 0 {
			elapsed += f.Delta
		}
		u := float32(elapsed.Seconds() / dur.Seconds())
		if u >= 1 {
			progress = 1
			el.Repaint()
			return false
		}
		progress = chartEaseOut(u)
		el.Repaint()
		return true
	})
	return func() float32 { return progress }
}

// chartValueText 写出一个数据点；缺失时为短横。
func chartValueText(v float64, unit string) string {
	if math.IsNaN(v) {
		return "–"
	}
	return dsl.FormatUnitValue(dsl.FormatGroupedNumber(dsl.RoundTo(v, 4), 0, false), unit)
}

// ringText 排出圆环中间的数字；放不下时缩小字号，不压到圆环上。
func ringText(painter *ui.Painter, text string, room float32) *ui.TextLayout {
	size := float32(theme.FontControl)
	for {
		lay := painter.ShapeText(text, s.Of(s.FontSize(size), s.FontWeight(theme.WeightSemibold), s.FontFeatures("tnum")), 0)
		if lay.Width <= room || size <= 8 {
			return lay
		}
		size = max(8, min(size-0.5, size*room/lay.Width))
	}
}

// pieColorOrder 是扇区取色的次序：相邻两块、以及首尾两块的颜色都明显不同。
var pieColorOrder = [8]int{0, 5, 1, 3, 6, 2, 7, 4}

// pieLegendWidth 是图例最宽值，名称与数值不会隔得太远。
const pieLegendWidth float32 = 340

func chartHighlightColor(col s.Color, darkMix float32) s.Color {
	// 浅色下保持原色饱和度（仅极微提亮 5% 避免泛白发粉），暗色下轻提亮 10%，搭配其余项淡化突出焦点。
	return col.MixOklab(s.RGB(255, 255, 255), theme.Lerp(0.05, 0.10, darkMix))
}

func formatChartSelectedReadout(xLabel string, yKeys []string, seriesVals [][]float64, idx int, unit string) string {
	if idx < 0 || len(seriesVals) == 0 || idx >= len(seriesVals[0]) {
		return ""
	}
	if len(yKeys) == 1 {
		return fmt.Sprintf("%s %s", xLabel, chartValueText(seriesVals[0][idx], unit))
	}
	return formatChartPointSummary(xLabel, yKeys, seriesVals, idx, unit)
}

func formatChartPointSummary(xLabel string, yKeys []string, seriesVals [][]float64, idx int, unit string) string {
	if idx < 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString(xLabel)
	for si, yk := range yKeys {
		if idx >= len(seriesVals[si]) {
			continue
		}
		b.WriteString(" · ")
		if len(yKeys) > 1 {
			b.WriteString(yk)
			b.WriteString(": ")
		}
		b.WriteString(chartValueText(seriesVals[si][idx], unit))
	}
	return b.String()
}

func formatPieReadoutSpans(pal theme.Palette, m *chartRenderModel, idx int) []ui.Span {
	if m == nil || len(m.data.seriesVals) == 0 || idx < 0 || idx >= len(m.data.xLabels) {
		return nil
	}
	safe, total, _ := pieTotals(m.data.seriesVals[0])
	pct := int(math.Round(safe[idx] / total * 100))
	val := s.Of(s.TextColor(pal.Ink), s.FontWeight(theme.WeightSemibold), s.FontFeatures("tnum"))
	return []ui.Span{
		{Text: m.data.xLabels[idx] + " · ", Style: s.Of(s.TextColor(pal.InkMuted))},
		{Text: dsl.FormatUnitValue(dsl.FormatGroupedNumber(safe[idx], 0, false), m.unit), Style: val},
		{Text: fmt.Sprintf(" (%d%%)", pct), Style: s.Of(s.TextColor(pal.InkMuted), s.FontFeatures("tnum"))},
	}
}

func formatChartReadoutSpans(pal theme.Palette, m *chartRenderModel, idx int) []ui.Span {
	if m == nil || idx < 0 || len(m.data.seriesVals) == 0 || idx >= len(m.data.seriesVals[0]) {
		return nil
	}
	muted := s.Of(s.TextColor(pal.InkMuted))
	val := s.Of(s.TextColor(pal.Ink), s.FontWeight(theme.WeightSemibold), s.FontFeatures("tnum"))
	if len(m.data.yKeys) == 1 {
		return []ui.Span{{Text: m.data.xLabels[idx] + " ", Style: muted}, {Text: chartValueText(m.data.seriesVals[0][idx], m.unit), Style: val}}
	}
	spans := []ui.Span{{Text: m.data.xLabels[idx], Style: muted}}
	for si, yk := range m.data.yKeys {
		if idx >= len(m.data.seriesVals[si]) {
			continue
		}
		spans = append(spans,
			ui.Span{Text: " · " + yk + ": ", Style: muted},
			ui.Span{Text: chartValueText(m.data.seriesVals[si][idx], m.unit), Style: val},
		)
	}
	return spans
}

func chartAriaLabel(title, readout, fallback string) string {
	switch {
	case title != "" && readout != "":
		return title + ", " + readout
	case title != "":
		return title
	case readout != "":
		return readout
	case fallback != "":
		return fallback
	default:
		return "Chart"
	}
}

func attachCartesianSelection(
	area ui.Element,
	getXs func() []float32,
	hoverSelIdx *ui.Signal[int],
	selDisplayIdx func() int,
	commitSel func(int),
) {
	hitAt := func(x float32) int {
		b := area.Bounds()
		xs := getXs()
		if b.W <= 0 || len(xs) == 0 {
			return -1
		}
		return chart.Nearest(xs, max(float32(0), min(float32(1), x/b.W)))
	}
	area.Focusable().OnPointer(func(e ui.PointerEvent) {
		idx := hitAt(e.X)
		if idx < 0 {
			return
		}
		switch e.Kind {
		case ui.PointerMove:
			if e.Pointer != ui.PointerTouch && hoverSelIdx.Peek() != idx {
				hoverSelIdx.Set(idx)
			}
		case ui.PointerPress:
			// 因为触控抬手会走 PointerRelease 且滑动滚动会取消，所以按下时排除触控。
			if e.Button == 0 && e.Pointer != ui.PointerTouch {
				hoverSelIdx.Set(-1)
				commitSel(idx)
			}
		case ui.PointerRelease:
			if e.Pointer == ui.PointerTouch {
				hoverSelIdx.Set(-1)
				commitSel(idx)
			}
		}
	}).OnHover(func(in bool) {
		if !in && hoverSelIdx.Peek() != -1 {
			hoverSelIdx.Set(-1)
		}
	}).OnKey(func(k ui.KeyEvent) bool {
		xs := getXs()
		if len(xs) == 0 {
			return false
		}
		cur := ui.Untrack(selDisplayIdx)
		if cur < 0 {
			cur = len(xs) - 1
		}
		next := cur
		switch k.Key {
		case ui.KeyLeft:
			next = max(0, cur-1)
		case ui.KeyRight:
			next = min(len(xs)-1, cur+1)
		case ui.KeyHome:
			next = 0
		case ui.KeyEnd:
			next = len(xs) - 1
		default:
			return false
		}
		hoverSelIdx.Set(-1)
		commitSel(next)
		return true
	})
}

func drawVerticalDashedGuide(painter *ui.Painter, x, y0, y1 float32, col s.Color) {
	const dashLen float32 = 4
	const gapLen float32 = 3
	for y := y0; y < y1; y += dashLen + gapLen {
		endY := min(y+dashLen, y1)
		painter.Line(x, y, x, endY, 1, col)
	}
}

func renderCartesianChartNative(
	pal ui.Reader[theme.Palette],
	key string,
	initModel *chartRenderModel,
	readModel func() *chartRenderModel,
	isEnterReduced func() bool,
	isUserReduced func() bool,
	hoverSelIdx *ui.Signal[int],
	selDisplayIdx func() int,
	commitSel func(int),
	ariaLabelFn func() string,
	flow *figure.Flow,
) {
	faintCol := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint })
	axes := chart.Axes{
		Left:   initModel.yTicks,
		Bottom: initModel.xTicks,
		Gap:    theme.Space8,
		Label: func(_ chart.Side, t chart.Tick) {
			ui.Text(t.Label).Style(s.FontSize(theme.FontMicro), s.FontFeatures("tnum"), s.TextColor(faintCol), s.NoWrap(true))
		},
	}

	chart.Plot(axes, func(area ui.Element) {
		area.Label(ariaLabelFn)
		theme.RepaintOn(area, pal)
		renderLineAreaPlot(area, pal, initModel, readModel, isEnterReduced, isUserReduced, hoverSelIdx, selDisplayIdx, commitSel, flow)
	}).Key(key+"-plot").Style(s.Width(s.Fill), s.Height(initModel.height), s.Padding(0, theme.Space12, 0, 0))
}

func computePlotCoords(m *chartRenderModel) ([]float32, [][]float32) {
	xs := make([]float32, len(m.data.xLabels))
	for i := range m.data.xLabels {
		xs[i] = m.xScale.At(i)
	}
	ysBySeries := make([][]float32, len(m.data.seriesVals))
	for si, vals := range m.data.seriesVals {
		ys := make([]float32, len(vals))
		for i, v := range vals {
			ys[i] = m.yScale.At(v)
		}
		ysBySeries[si] = ys
	}
	return xs, ysBySeries
}

func renderLineAreaPlot(
	area ui.Element,
	pal ui.Reader[theme.Palette],
	initModel *chartRenderModel,
	readModel func() *chartRenderModel,
	isEnterReduced func() bool,
	isUserReduced func() bool,
	hoverSelIdx *ui.Signal[int],
	selDisplayIdx func() int,
	commitSel func(int),
	flow *figure.Flow,
) {
	curModel := initModel
	xs, ysBySeries := computePlotCoords(curModel)

	firstModel := true
	ui.Watch(readModel, func(next, _ *chartRenderModel) {
		if firstModel {
			firstModel = false
			return
		}
		if next == nil || next.scaleKey != initModel.scaleKey {
			return
		}
		curModel = next
		xs, ysBySeries = computePlotCoords(next)
		area.Repaint()
	})

	// 选中圆点位置采用 ≤140ms 柔和过渡；仅当索引切换且未减弱动效时启动 OnFrame，数据变化不启帧循环。
	initIdx := ui.Untrack(selDisplayIdx)
	lastIdx := initIdx
	prevIdx := initIdx
	dotT := float32(1)
	selAnimGen := 0
	moveDotTo := func(idx int) {
		if idx < 0 || idx >= len(xs) {
			return
		}
		selAnimGen++
		gen := selAnimGen
		if prevIdx < 0 || prevIdx >= len(xs) || ui.Untrack(isUserReduced) {
			prevIdx = idx
			dotT = 1
			area.Repaint()
			return
		}
		var elapsed time.Duration
		dotT = 0
		ui.OnFrame(func(f ui.Frame) bool {
			if gen != selAnimGen || ui.Untrack(isUserReduced) {
				if gen == selAnimGen {
					prevIdx = idx
					dotT = 1
					area.Repaint()
				}
				return false
			}
			if f.Delta > 0 {
				elapsed += f.Delta
			}
			u := float32(elapsed.Seconds() / chartSelMoveDuration.Seconds())
			if u >= 1 {
				prevIdx = idx
				dotT = 1
				area.Repaint()
				return false
			}
			dotT = chartEaseOut(u)
			area.Repaint()
			return true
		})
	}

	firstSel := true
	ui.Watch(selDisplayIdx, func(curIdx, _ int) {
		if firstSel {
			firstSel = false
			return
		}
		if curIdx == lastIdx {
			return
		}
		prevIdx = lastIdx
		lastIdx = curIdx
		moveDotTo(curIdx)
	})

	attachCartesianSelection(area, func() []float32 { return xs }, hoverSelIdx, selDisplayIdx, commitSel)

	readProg := newChartEntranceLoop(area, chartLineEnterDuration, isEnterReduced)
	paint := func(painter *ui.Painter, rect ui.Rect) {
		xs, ysBySeries := flow.Trace(xs, ysBySeries)
		cur := pal.Peek()
		colors := chartSeriesColors(cur)
		for _, tk := range curModel.yTicks {
			yy := chart.Y(rect, tk.At)
			painter.Line(rect.X, yy, rect.X+rect.W, yy, 1, cur.LineSoft)
		}
		prog := readProg()
		revealW := rect.W * prog
		if revealW > 0.5 {
			clipRect := ui.Rect{X: rect.X - 4, Y: rect.Y - 8, W: revealW + 8, H: rect.H + 16}
			painter.Clip(clipRect, 0, func() {
				for si, ys := range ysBySeries {
					figure.PaintSeries(painter, rect, xs, ys, colors[si%len(colors)], curModel.kind == "area", curModel.yScale.At(0), cur.DarkMix)
				}
			})
		}

		idx := lastIdx
		if idx >= 0 && idx < len(xs) && prog > 0.05 {
			pIdx := prevIdx
			if pIdx < 0 || pIdx >= len(xs) {
				pIdx = idx
			}
			gxFrac := xs[pIdx] + (xs[idx]-xs[pIdx])*dotT
			gx := chart.X(rect, gxFrac)
			drawVerticalDashedGuide(painter, gx, rect.Y, rect.Y+rect.H, cur.InkFaint.Alpha(0.55))
			for si, ys := range ysBySeries {
				if idx >= len(ys) || pIdx >= len(ys) || figure.Missing(ys[idx]) {
					continue
				}
				seriesPrev := pIdx
				if figure.Missing(ys[seriesPrev]) {
					seriesPrev = idx
				}
				col := colors[si%len(colors)]
				pyFrac := ys[seriesPrev] + (ys[idx]-ys[seriesPrev])*dotT
				py := chart.Y(rect, pyFrac)
				painter.Fill(ui.Rect{X: gx - 8, Y: py - 8, W: 16, H: 16}, col.Alpha(0.22), 8)
				painter.Fill(ui.Rect{X: gx - 5, Y: py - 5, W: 10, H: 10}, cur.Card, 5)
				painter.Fill(ui.Rect{X: gx - 3.5, Y: py - 3.5, W: 7, H: 7}, col, 3.5)
			}
		}
	}
	area.Draw(func(painter *ui.Painter, rect ui.Rect) { flow.Paint(painter, func() { paint(painter, rect) }) })
}

func renderPieChartNative(
	pal ui.Reader[theme.Palette],
	key string,
	readModel func() *chartRenderModel,
	isEnterReduced func() bool,
	hoverSelIdx *ui.Signal[int],
	selDisplayIdx func() int,
	commitSel func(int),
	ariaLabelFn func() string,
	flow *figure.Flow,
) {
	initModel := ui.Untrack(readModel)
	labels := initModel.data.xLabels
	unit := initModel.unit
	height := initModel.height
	safeVals, total, displayTotal := pieTotals(initModel.data.seriesVals[0])
	slices := chart.Pie(safeVals, 0.022)
	ringDim := min(height, 184)
	activeIdx := ui.Untrack(selDisplayIdx)
	toggleCommit := func(idx int) {
		hoverSelIdx.Set(-1)
		curSel := ui.Untrack(selDisplayIdx)
		if curSel == idx {
			commitSel(-1)
			return
		}
		commitSel(idx)
	}

	ui.Row().Key(key+"-pie").Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space20), s.Wrap(true)).Children(func() {
		pie := ui.Box().Style(s.Width(ringDim), s.Height(ringDim), s.NoShrink(true)).Label(ariaLabelFn)
		theme.RepaintOn(pie, pal)
		firstModel := true
		ui.Watch(readModel, func(next, _ *chartRenderModel) {
			if firstModel {
				firstModel = false
				return
			}
			if next == nil || next.scaleKey != initModel.scaleKey || len(next.data.seriesVals) == 0 {
				return
			}
			safeVals, total, displayTotal = pieTotals(next.data.seriesVals[0])
			slices = chart.Pie(safeVals, 0.022)
			pie.Repaint()
		})
		firstPieAct := true
		ui.Watch(selDisplayIdx, func(idx, _ int) {
			if firstPieAct {
				firstPieAct = false
				return
			}
			activeIdx = idx
			pie.Repaint()
		})

		pie.OnPointer(func(e ui.PointerEvent) {
			b := pie.Bounds()
			if b.W <= 0 || b.H <= 0 {
				return
			}
			outer := min(b.W, b.H) * 0.42
			inner := outer * 0.64
			dx := e.X - b.W/2
			dy := e.Y - b.H/2
			idx, ok := chart.SliceAt(slices, dx, dy, inner*0.85, outer*1.12)
			switch e.Kind {
			case ui.PointerMove:
				if e.Pointer == ui.PointerTouch {
					return
				}
				if ok {
					if hoverSelIdx.Peek() != idx {
						hoverSelIdx.Set(idx)
					}
				} else if hoverSelIdx.Peek() != -1 {
					hoverSelIdx.Set(-1)
				}
			case ui.PointerPress:
				// 因为触控按下再抬手会连发两次 toggleCommit 互相抵消，所以触控只在抬手时切换。
				if e.Button == 0 && e.Pointer != ui.PointerTouch && ok {
					toggleCommit(idx)
				}
			case ui.PointerRelease:
				if e.Pointer == ui.PointerTouch && ok {
					toggleCommit(idx)
				}
			}
		}).OnHover(func(in bool) {
			if !in && hoverSelIdx.Peek() != -1 {
				hoverSelIdx.Set(-1)
			}
		})

		readProg := newChartEntranceLoop(pie, chartPieEnterDuration, isEnterReduced)
		paint := func(painter *ui.Painter, rect ui.Rect) {
			slices := flow.Sectors(slices)
			cur := pal.Peek()
			colors := chartSeriesColors(cur)
			cx, cy := rect.X+rect.W/2, rect.Y+rect.H/2
			outer := min(rect.W, rect.H) * 0.42
			inner := outer * 0.64
			prog := readProg()
			sweepEnd := float64(prog) * 2 * math.Pi
			hov := activeIdx

			// 用闭合圆环描边绘制柔和底层轨道（避开 chart.Sector 2π 整圆退化），使扇区间隙自然透出柔灰底轨而非深暗硬缝。
			midR := (inner + outer) * 0.5
			trackCol := cur.Card.MixOklab(cur.Ink, theme.Lerp(0.07, 0.11, cur.DarkMix))
			painter.StrokePath((&ui.Path{}).Circle(cx, cy, midR), outer-inner, trackCol)

			for i, sl := range slices {
				if sl.Start >= sweepEnd {
					continue
				}
				vis := sl
				if vis.End > sweepEnd {
					vis.End = sweepEnd
				}
				if vis.End-vis.Start <= 1e-4 {
					continue
				}
				col := colors[pieColorOrder[i%len(pieColorOrder)]]
				if cur.DarkMix > 0 {
					col = col.MixOklab(cur.Card, theme.Lerp(0, 0.08, cur.DarkMix))
				}
				sOuter := outer
				if hov >= 0 {
					if hov == i {
						col = chartHighlightColor(col, cur.DarkMix)
						sOuter = outer + 4.5
					} else {
						col = col.Alpha(0.28)
					}
				}
				painter.FillPath(chart.Sector(cx, cy, inner, sOuter, vis), col)
			}

			valStr := dsl.FormatUnitValue(dsl.FormatGroupedNumber(displayTotal, 0, false), unit)
			subStr := ""
			if hov >= 0 && hov < len(labels) {
				pct := int(math.Round(max(0.0, safeVals[hov]) / total * 100))
				valStr = fmt.Sprintf("%d%%", pct)
				subStr = labels[hov]
				if len([]rune(subStr)) > 7 {
					subStr = string([]rune(subStr)[:6]) + "…"
				}
			}
			valLay := ringText(painter, valStr, 2*inner-theme.Space12)
			if subStr == "" {
				painter.Text(valLay, cx-valLay.Width/2, cy-valLay.Height/2, cur.Ink)
				return
			}
			subLay := painter.ShapeText(subStr, s.Of(s.FontSize(theme.FontMicro)), 0)
			totalH := valLay.Height + subLay.Height + 1
			painter.Text(valLay, cx-valLay.Width/2, cy-totalH/2, cur.Ink)
			painter.Text(subLay, cx-subLay.Width/2, cy-totalH/2+valLay.Height+1, cur.InkMuted)
		}
		pie.Draw(func(painter *ui.Painter, rect ui.Rect) { flow.Paint(painter, func() { paint(painter, rect) }) })

		// 放不下名称和数值时整列换到圆环下方，名称不会被挤没。
		ui.Column().Style(s.Grow(1), s.Basis(0), s.MinWidth(200), s.MaxWidth(pieLegendWidth), s.Gap(theme.Space4)).Children(func() {
			for i, lbl := range labels {
				idx := i
				row := ui.Row().Style(
					s.Align(s.Center), s.Gap(theme.Space8), s.Padding(3, 6), s.Radius(6),
					s.Dynamic(func() s.Attr {
						cur := pal.Get()
						hov := selDisplayIdx()
						// 显式传入 set=true 的零透明度色，避免 MyGo Transition 移出时残留悬停底色。
						bg := cur.Accent.Alpha(0)
						op := float32(1)
						if hov >= 0 {
							if hov == idx {
								bg = cur.Accent.Alpha(theme.Lerp(0.09, 0.16, cur.DarkMix))
							} else {
								op = 0.45
							}
						}
						return s.Of(s.Background(bg), s.Opacity(op), theme.HoverAttr(cur.Animating))
					}),
				).OnHover(func(in bool) {
					if in {
						hoverSelIdx.Set(idx)
					} else if hoverSelIdx.Peek() == idx {
						hoverSelIdx.Set(-1)
					}
				}).OnClick(func() { toggleCommit(idx) })
				row.Children(func() {
					ui.Box().Style(s.Width(9), s.Height(9), s.Radius(4.5), s.Background(chartSeriesColorOf(pal, pieColorOrder[idx%len(pieColorOrder)])), s.NoShrink(true))
					ui.Text(lbl).Style(s.FontSize(theme.FontSmall), s.TextColor(s.Palette.Text), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
					ui.Text(func() string { return formatPieShare(readModel(), idx) }).Style(
						s.FontSize(theme.FontCaption), s.FontFeatures("tnum"), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.NoShrink(true),
					)
				})
			}
		})
	})
}

// chartColumns 汇总数据里出现过的列，并标明是不是数值列。
func chartColumns(data []any) map[string]bool {
	columns := map[string]bool{}
	for _, item := range data {
		if row, ok := item.(map[string]any); ok {
			for k, v := range row {
				columns[k] = columns[k] || !math.IsNaN(chartNumber(v))
			}
		}
	}
	return columns
}
