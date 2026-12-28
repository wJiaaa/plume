// stacked_chart.go 复用 mygo/ui/chart 绘制使用统计堆叠柱状图：
// niceMax 干净刻度、30 天 X 轴防叠字、220ms 紧凑入场动效、悬停引导轨、毛玻璃跟随浮窗与图例双向聚焦联动。
package usage

import (
	"fmt"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/chart"

	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/theme"
)

const (
	stackedBarGrowDuration = 220 * time.Millisecond
	stackedBarMaxStagger   = 48 * time.Millisecond
	stackedTickCount       = 3
	stackedPlotHeight      = float32(200)
	stackedRefPlotW        = float32(610)
	stackedMaxPopoverRows  = 6
)

func buildStackedChartCard(st *usageViewState) {
	c := ui.Current()
	r := theme.Reader()
	metricOpts := []form.SegmentedOption{
		{Label: func() string { return liveMsgs(c).UsageMetricTokens() }},
		{Label: func() string { return liveMsgs(c).UsageMetricCost() }},
		{Label: func() string { return liveMsgs(c).UsageMetricRequests() }},
		{Label: func() string { return liveMsgs(c).UsageMetricSpeed() }},
	}
	groupOpts := []form.SegmentedOption{
		{Label: func() string { return liveMsgs(c).UsageGroupModel() }},
		{Label: func() string { return liveMsgs(c).UsageGroupModelProvider() }},
		{Label: func() string { return liveMsgs(c).UsageGroupProvider() }},
	}

	ui.Column().Key("usage-stacked-card").Style(
		s.Width(s.Fill), s.Padding(14, 16), s.Gap(theme.Space12), s.BorderWidth(1),
		usageCardStyle(r),
	).Children(func() {
		ui.Row().Key("usage-stacked-hdr").Style(
			s.Width(s.Fill), s.Wrap(true), s.Gap(theme.Space8), s.Align(s.Center),
		).Children(func() {
			ui.Text(func() string { return liveMsgs(c).UsageStackedTitle() }).Style(
				s.FontSize(theme.FontTitle), s.FontWeight(theme.WeightSemibold),
				s.TextColor(s.Palette.Text),
				s.Grow(1), s.MinWidth(0),
			)
			form.SegmentedOptions("usage-metric-seg", st.metricSig, metricOpts, true, func(idx int) {
				if idx < 0 || idx >= len(metricOrder) || idx == st.lastMetricIdx {
					return
				}
				st.lastMetricIdx = idx
				st.hoveredBucketSig.Set(-1)
				st.hoveredStackedSeriesSig.Set("")
				st.loadReport()
			})
			form.SegmentedOptions("usage-group-seg", st.groupSig, groupOpts, true, func(idx int) {
				if idx < 0 || idx >= len(groupOrder) || idx == st.lastGroupIdx {
					return
				}
				st.lastGroupIdx = idx
				clear(st.hiddenStacked)
				st.hoveredBucketSig.Set(-1)
				st.hoveredStackedSeriesSig.Set("")
				st.loadReport()
			})
		})

		ui.DynamicOn(st.stackedLegendRevSig.Get, func(uint64) {
			buildStackedChartBody(st, st.report.Stacked)
		})
	})
}

type stackedSeriesItem struct {
	key      string
	colorIdx int
}

type stackedSegEntry struct {
	key      string
	colorIdx int
	value    float64
}

type stackedLayout struct {
	visibleSeries []stackedSeriesItem
	visibleTotals []float64
	maxY          float64
	xTicks        []chart.Tick
	yTicks        []chart.Tick
	xs            []float32
}

func computeStackedLayout(sc StackedChart, hidden map[string]bool) stackedLayout {
	visibleSeries := make([]stackedSeriesItem, 0, len(sc.Series))
	for i, sKey := range sc.Series {
		if hidden[sKey] {
			continue
		}
		visibleSeries = append(visibleSeries, stackedSeriesItem{key: sKey, colorIdx: i % 10})
	}

	labels := make([]string, len(sc.Buckets))
	visibleTotals := make([]float64, len(sc.Buckets))
	rawMaxY := 0.0
	for bi, b := range sc.Buckets {
		labels[bi] = b.Label
		var sum float64
		for _, item := range visibleSeries {
			if v := b.Values[item.key]; v > 0 {
				sum += v
			}
		}
		visibleTotals[bi] = sum
		if sum > rawMaxY {
			rawMaxY = sum
		}
	}
	maxY := float64(stackedTickCount)
	if rawMaxY > 0 {
		maxY = niceMax(rawMaxY, stackedTickCount)
	}

	xScale := chart.NewBand(labels...).Padding(0.28, 0.12)
	yScale := chart.NewLinear(0, maxY)
	yScale.Format = func(v float64) string { return formatAxisMetricValue(sc.Metric, v) }
	yTicks := make([]chart.Tick, stackedTickCount+1)
	for ti := 0; ti <= stackedTickCount; ti++ {
		val := maxY * float64(ti) / float64(stackedTickCount)
		yTicks[ti] = chart.Tick{
			At:    yScale.At(val),
			Label: formatAxisMetricValue(sc.Metric, val),
		}
	}
	xs := make([]float32, len(sc.Buckets))
	for i := range sc.Buckets {
		xs[i] = xScale.At(i)
	}
	return stackedLayout{
		visibleSeries: visibleSeries,
		visibleTotals: visibleTotals,
		maxY:          maxY,
		xTicks:        computeNonOverlappingXTicks(xScale.Ticks(), stackedRefPlotW),
		yTicks:        yTicks,
		xs:            xs,
	}
}

func buildStackedChartBody(st *usageViewState, sc StackedChart) {
	c := ui.Current()
	r := theme.Reader()
	if len(sc.Buckets) == 0 || len(sc.Series) == 0 {
		ui.Text(func() string { return liveMsgs(c).UsageEmpty() }).Style(
			s.FontSize(theme.FontSmall),
			s.TextColor(s.Palette.TextMuted),
		)
		return
	}

	lay := computeStackedLayout(sc, st.hiddenStacked)
	var plotEl, areaEl ui.Element
	instantReveal := st.lastRevealInstant

	ui.Box().Key("usage-stacked-stage").Style(s.Width(s.Fill), s.Position(s.Relative)).Children(func() {
		plotEl = chart.Plot(chart.Axes{
			Left:   lay.yTicks,
			Bottom: lay.xTicks,
			Gap:    theme.Space6,
			Label: func(_ chart.Side, tick chart.Tick) {
				ui.Text(tick.Label).Style(
					s.FontSize(theme.FontMicro), s.FontFeatures("tnum"), s.NoWrap(true),
					s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })),
				)
			},
		}, func(area ui.Element) {
			areaEl = area
			bindStackedPlotArea(st, r, area, sc, lay, instantReveal)
		}).Key("usage-stacked-plot").Style(s.Width(s.Fill), s.Height(stackedPlotHeight))

		ui.DynamicOn(st.hoveredBucketSig.Get, func(idx int) {
			if idx < 0 || idx >= len(sc.Buckets) {
				return
			}
			buildStackedPopover(r, sc, lay.visibleSeries, lay.visibleTotals, lay.maxY, idx, plotEl, areaEl)
		})
	})

	buildStackedLegend(st, c, sc)
}

func bindStackedPlotArea(
	st *usageViewState,
	r ui.Reader[theme.Palette],
	area ui.Element,
	sc StackedChart,
	lay stackedLayout,
	instantReveal bool,
) {
	theme.RepaintOn(area, r)
	// 因为 Draw 回调严禁调用 Signal.Get()，所以用 Watch(带首帧跳过守卫) 驱动重绘。
	firstBucketWatch := true
	ui.Watch(st.hoveredBucketSig.Get, func(_, _ int) {
		if firstBucketWatch {
			firstBucketWatch = false
			return
		}
		area.Repaint()
	})
	firstSeriesWatch := true
	ui.Watch(st.hoveredStackedSeriesSig.Get, func(_, _ string) {
		if firstSeriesWatch {
			firstSeriesWatch = false
			return
		}
		area.Repaint()
	})

	chart.Select(area, chart.Selection{
		Index: st.hoveredBucketSig,
		Xs:    func() []float32 { return lay.xs },
		Describe: func(i int) string {
			b := sc.Buckets[i]
			return fmt.Sprintf("%s: %s", b.Label, formatMetricValue(sc.Metric, lay.visibleTotals[i]))
		},
	})

	nBuckets := len(sc.Buckets)
	staggerStep := time.Duration(0)
	if nBuckets > 1 {
		staggerStep = min(6*time.Millisecond, stackedBarMaxStagger/time.Duration(nBuckets))
	}
	maxStagger := min(stackedBarMaxStagger, time.Duration(max(0, nBuckets-1))*staggerStep)
	totalDur := stackedBarGrowDuration + maxStagger
	readProg := startEntranceProgress(area, totalDur, instantReveal, theme.ReducedOf(r))

	area.Draw(func(pt *ui.Painter, rect ui.Rect) {
		drawStackedBars(pt, rect, r.Peek(), sc, lay, st.hoveredBucketSig.Peek(), st.hoveredStackedSeriesSig.Peek(), readProg(), staggerStep, totalDur)
	})
}

func drawStackedBars(
	pt *ui.Painter,
	rect ui.Rect,
	cur theme.Palette,
	sc StackedChart,
	lay stackedLayout,
	hovBucket int,
	hovSeries string,
	u float32,
	staggerStep, totalDur time.Duration,
) {
	if rect.W <= 0 || rect.H <= 0 {
		return
	}
	gridCol := usageGridLineColor(cur)
	for _, tick := range lay.yTicks {
		y := chart.Y(rect, tick.At)
		pt.Line(rect.X, y, rect.X+rect.W, y, 1, gridCol)
	}

	nBuckets := len(sc.Buckets)
	slotW := rect.W / float32(max(1, nBuckets))
	barW := max(float32(4), min(float32(30), slotW*0.68))
	railW := max(float32(4), min(slotW-2, barW+12))
	if hovBucket >= 0 && hovBucket < nBuckets {
		cx := rect.X + float32(hovBucket)*slotW + slotW*0.5
		pt.Fill(ui.Rect{X: cx - railW*0.5, Y: rect.Y - 2, W: railW, H: rect.H + 4}, usageHoverRailColor(cur), 6)
	}

	baseY := rect.Y + rect.H
	cornerR := min(float32(4), barW*0.45)
	for bi, b := range sc.Buckets {
		tot := lay.visibleTotals[bi]
		if tot <= 0 {
			continue
		}
		drawStackedColumn(pt, cur, b, bi, tot, lay, rect, baseY, slotW, barW, cornerR, hovBucket, hovSeries, u, staggerStep, totalDur)
	}
}

func drawStackedColumn(
	pt *ui.Painter,
	cur theme.Palette,
	b StackedBucket,
	bi int,
	tot float64,
	lay stackedLayout,
	rect ui.Rect,
	baseY, slotW, barW, cornerR float32,
	hovBucket int,
	hovSeries string,
	u float32,
	staggerStep, totalDur time.Duration,
) {
	activeSegs := make([]stackedSegEntry, 0, len(lay.visibleSeries))
	for _, item := range lay.visibleSeries {
		if v := b.Values[item.key]; v > 0 {
			activeSegs = append(activeSegs, stackedSegEntry{key: item.key, colorIdx: item.colorIdx, value: v})
		}
	}
	if len(activeSegs) == 0 {
		return
	}

	colScaleY, colAlpha := stackedColumnEntrance(bi, u, staggerStep, totalDur)
	fullH := max(float32(2), float32(tot/lay.maxY)*rect.H)
	totalH := max(float32(1.5), fullH*colScaleY)
	topY := baseY - totalH
	effR := min(cornerR, totalH*0.5)
	x := rect.X + float32(bi)*slotW + slotW*0.5 - barW*0.5

	const segGap = float32(1.5)
	effGap := float32(0)
	if totalH > float32(max(0, len(activeSegs)-1))*segGap+float32(len(activeSegs))*2 {
		effGap = segGap
	}
	usableH := max(float32(len(activeSegs))*1.5, totalH-effGap*float32(max(0, len(activeSegs)-1)))

	curBottom := baseY
	for si, seg := range activeSegs {
		isTop := si == len(activeSegs)-1
		segH := max(float32(1.5), float32(seg.value/tot)*usableH)
		segY := curBottom - segH
		if isTop {
			segY = min(segY, topY)
			segH = max(float32(1.5), curBottom-segY)
		}
		col := resolveStackedSegColor(cur, seg, bi, hovBucket, hovSeries, colAlpha)
		segRect := ui.Rect{X: x, Y: segY, W: barW, H: segH}
		if isTop {
			pt.FillRadii(segRect, [4]float32{effR, effR, 0, 0}, col)
		} else {
			pt.Fill(segRect, col, 0)
		}
		curBottom = segY - effGap
	}
}

func stackedColumnEntrance(bi int, u float32, staggerStep, totalDur time.Duration) (scaleY, alpha float32) {
	if u >= 1 || totalDur <= 0 {
		return 1, 1
	}
	delay := min(stackedBarMaxStagger, time.Duration(bi)*staggerStep)
	elapsed := time.Duration(float64(u) * float64(totalDur))
	localU := float32(0)
	if elapsed > delay {
		localU = min(float32(1), float32((elapsed-delay).Seconds()/stackedBarGrowDuration.Seconds()))
	}
	eased := usageEaseOut(localU)
	return 0.22 + 0.78*eased, 0.92 + 0.08*eased
}

func resolveStackedSegColor(
	cur theme.Palette,
	seg stackedSegEntry,
	bi, hovBucket int,
	hovSeries string,
	colAlpha float32,
) s.Color {
	col := seriesColorAt(cur, seg.colorIdx)
	switch {
	case hovSeries != "":
		if seg.key == hovSeries {
			col = usageHighlightColor(col, cur.DarkMix)
		} else {
			col = col.Alpha(0.22)
		}
	case hovBucket >= 0:
		if bi == hovBucket {
			col = usageHighlightColor(col, cur.DarkMix)
		} else {
			col = col.Alpha(0.30)
		}
	}
	if colAlpha < 1 {
		col = col.Alpha(float32(col.A) / 255.0 * colAlpha)
	}
	return col
}

func buildStackedLegend(st *usageViewState, c *ui.Context, sc StackedChart) {
	ui.Row().Key("usage-stacked-legend").Style(
		s.Width(s.Fill), s.Wrap(true), s.Gap(theme.Space6), s.Align(s.Center),
	).Children(func() {
		for i, sKey := range sc.Series {
			key := sKey
			seriesIdx := i
			hidden := st.hiddenStacked[key]
			labelFn := func() string {
				return formatSeriesDisplayName(liveMsgs(c), key)
			}
			valStr := formatMetricValue(sc.Metric, sc.Totals[key])
			if sc.Metric != MetricSpeed {
				if share, ok := sc.Shares[key]; ok {
					valStr = fmt.Sprintf("%s (%.1f%%)", valStr, share*100)
				}
			}
			buildLegendToggle(
				fmt.Sprintf("usage-leg-%d", i),
				key,
				labelFn,
				valStr,
				func(cur theme.Palette) s.Color { return seriesColorAt(cur, seriesIdx) },
				hidden,
				st.hoveredStackedSeriesSig,
				func() {
					st.hiddenStacked[key] = !st.hiddenStacked[key]
					if st.hoveredStackedSeriesSig.Peek() == key {
						st.hoveredStackedSeriesSig.Set("")
					}
					st.stackedLegendRevSig.Update(func(v uint64) uint64 { return v + 1 })
				},
				func(in bool) {
					if in && !st.hiddenStacked[key] {
						st.hoveredStackedSeriesSig.Set(key)
					} else if !in && st.hoveredStackedSeriesSig.Peek() == key {
						st.hoveredStackedSeriesSig.Set("")
					}
				},
			)
		}
	})
}
