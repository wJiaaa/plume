// stacked_chart.go 复用 mygo/ui/chart 绘制使用统计堆叠柱状图（指标/分组切换、悬停明细与可点击图例显隐）。
package usage

import (
	"fmt"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/chart"

	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/ops/usage"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/theme"
)

var (
	metricOrder = []domain.ChartMetric{domain.MetricTokens, domain.MetricCost, domain.MetricRequests, domain.MetricSpeed}
	groupOrder  = []domain.GroupBy{domain.GroupModel, domain.GroupModelProvider, domain.GroupProvider}
)

func (p *Plugin) buildStackedChartCard(c *ui.Context, pal theme.Palette, m locales.Messages) {
	reduced := p.app != nil && p.app.ReduceMotion(c)
	sc := p.report.Stacked

	ui.Column(c.Key("usage-stacked-card")).FillWidth().Padding(theme.Space16).Gap(theme.Space12).
		Radius(pal.RCard).Background(pal.Card).Border(1, pal.LineSoft).Children(func() {
		// 标题 + 指标切换 + 维度切换
		ui.Row(c.Key("usage-stacked-hdr")).FillWidth().Wrap().Gap(theme.Space8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, m.UsageStackedTitle()).FontSize(theme.FontTitle).FontWeight(theme.WeightSemibold).TextColor(pal.Ink).Grow(1).MinWidth(0)
			metricLabels := []string{m.UsageMetricTokens(), m.UsageMetricCost(), m.UsageMetricRequests(), m.UsageMetricSpeed()}
			if form.Segmented(c, pal, "usage-metric-seg", &p.metricIdx, metricLabels, true, reduced) {
				if p.metricIdx >= 0 && p.metricIdx < len(metricOrder) {
					p.filter.Metric = metricOrder[p.metricIdx]
					p.recomputeReport()
					c.Invalidate()
				}
			}
			groupLabels := []string{m.UsageGroupModel(), m.UsageGroupModelProvider(), m.UsageGroupProvider()}
			if form.Segmented(c, pal, "usage-group-seg", &p.groupIdx, groupLabels, true, reduced) {
				if p.groupIdx >= 0 && p.groupIdx < len(groupOrder) {
					p.filter.GroupBy = groupOrder[p.groupIdx]
					clear(p.hiddenStacked)
					p.recomputeReport()
					c.Invalidate()
				}
			}
		})

		if len(sc.Buckets) == 0 || len(sc.Series) == 0 {
			ui.Text(c, m.UsageEmpty()).FontSize(theme.FontSmall).TextColor(pal.InkMuted)
			return
		}

		// 过滤被图例隐藏的系列后构造堆叠数据矩阵。
		visibleSeries := make([]string, 0, len(sc.Series))
		visibleColors := make([]ui.Color, 0, len(sc.Series))
		for i, sKey := range sc.Series {
			if p.hiddenStacked[sKey] {
				continue
			}
			visibleSeries = append(visibleSeries, sKey)
			visibleColors = append(visibleColors, seriesColorAt(pal, i))
		}

		labels := make([]string, len(sc.Buckets))
		for i, b := range sc.Buckets {
			labels[i] = b.Label
		}
		matrix := make([][]float64, len(visibleSeries))
		for si, sKey := range visibleSeries {
			row := make([]float64, len(sc.Buckets))
			for bi, b := range sc.Buckets {
				row[bi] = b.Values[sKey]
			}
			matrix[si] = row
		}
		stacked := chart.Stack(matrix, chart.StackStandard)
		maxY := 1.0
		for _, ser := range stacked {
			for _, seg := range ser {
				if seg.Hi > maxY {
					maxY = seg.Hi
				}
			}
		}

		xScale := chart.NewBand(labels...).Padding(0.26, 0.12)
		yScale := chart.NewLinear(0, maxY).Nice(4)
		yScale.Format = func(v float64) string { return formatMetricValue(sc.Metric, v) }
		xTicks := sparseBandTicks(xScale.Ticks(), 8)
		yTicks := yScale.Ticks(4)
		xs := make([]float32, len(sc.Buckets))
		for i := range sc.Buckets {
			xs[i] = xScale.At(i)
		}

		chart.Plot(c.Key("usage-stacked-plot"), chart.Axes{
			Left:   yTicks,
			Bottom: xTicks,
			Label: func(_ chart.Side, tick chart.Tick) {
				ui.Text(c, tick.Label).FontSize(theme.FontMicro).TextColor(pal.InkFaint).NoWrap()
			},
		}, func(area ui.Element) {
			area.Draw(func(pt *ui.Painter, r ui.Rect) {
				gridCol := pal.LineSoft
				for _, tick := range yTicks {
					y := chart.Y(r, tick.At)
					pt.Line(r.X, y, r.X+r.W, y, 1, gridCol)
				}
			})
			chart.Select(c, area, &p.stackedSelected, xs, func(i int) string {
				b := sc.Buckets[i]
				return fmt.Sprintf("%s: %s", b.Label, formatMetricValue(sc.Metric, b.Total))
			})
			for si, ser := range stacked {
				col := visibleColors[si]
				for bi, seg := range ser {
					if seg.Hi <= seg.Lo {
						continue
					}
					barCol := col
					if p.stackedSelected >= 0 && p.stackedSelected != bi {
						barCol = col.Alpha(0.45)
					}
					chart.Rect(c.Key(fmt.Sprintf("usage-bar-%d-%d", si, bi)), xScale.Band(bi), yScale.Span(seg.Lo, seg.Hi)).
						Background(barCol).Radius(2)
				}
			}
			if idx := p.stackedSelected; idx >= 0 && idx < len(sc.Buckets) {
				b := sc.Buckets[idx]
				chart.RuleX(c.Key("usage-bar-rule"), xs[idx], 1).Background(pal.InkFaint.Alpha(0.4))
				tipText := fmt.Sprintf("%s · %s (%d req)", b.Label, formatMetricValue(sc.Metric, b.Total), b.Requests)
				chart.Anchor(c.Key("usage-bar-tip"), xs[idx], 0.96, ui.Center, ui.Start, func() {
					ui.Row(c).Padding(theme.Space4, theme.Space8).Radius(pal.RSM).
						Background(pal.Float).Border(1, pal.LineFloat).Children(func() {
						ui.Text(c, tipText).FontSize(theme.FontMicro).TextColor(pal.Ink).NoWrap()
					})
				})
			}
		}).FillWidth().Height(196).Gap(theme.Space6)

		// 可点击图例（切换单系列显隐）
		ui.Row(c.Key("usage-stacked-legend")).FillWidth().Wrap().Gap(theme.Space6).AlignItems(ui.Center).Children(func() {
			for i, sKey := range sc.Series {
				key := sKey
				hidden := p.hiddenStacked[key]
				label := key
				if key == domain.OtherSeriesKey {
					label = m.UsageOtherSeries()
				}
				col := seriesColorAt(pal, i)
				buildLegendToggle(c, pal, fmt.Sprintf("usage-leg-%d", i), label, formatMetricValue(sc.Metric, sc.Totals[key]), col, hidden, func() {
					p.hiddenStacked[key] = !p.hiddenStacked[key]
					c.Invalidate()
				})
			}
		})
	})
}

func buildLegendToggle(c *ui.Context, pal theme.Palette, key, label, value string, col ui.Color, hidden bool, onToggle func()) {
	btn := ui.ButtonBase(c.Key(key)).Height(theme.HeightXS).Padding(0, theme.Space8).Gap(theme.Space6).
		Radius(pal.RSM).AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(label)
	bg := pal.Ink.Alpha(0.04)
	if btn.Hovered() {
		bg = pal.Ink.Alpha(0.08)
	}
	if hidden {
		btn.Opacity(0.42)
	}
	pal.Hover(btn.Background(bg))
	btn.Children(func() {
		ui.Box(c).Size(8, 8).Radius(4).Background(col).Shrink(0)
		ui.Text(c, label).FontSize(theme.FontMicro).TextColor(pal.Ink).NoWrap()
		if value != "" {
			ui.Text(c, value).FontSize(theme.FontMicro).TextColor(pal.InkFaint).NoWrap()
		}
	})
	if btn.Clicked() && onToggle != nil {
		onToggle()
	}
}

func sparseBandTicks(ticks []chart.Tick, maxCount int) []chart.Tick {
	if len(ticks) <= maxCount || maxCount <= 1 {
		return ticks
	}
	step := (len(ticks) + maxCount - 1) / maxCount
	out := make([]chart.Tick, 0, maxCount+1)
	for i := 0; i < len(ticks); i += step {
		out = append(out, ticks[i])
	}
	if last := ticks[len(ticks)-1]; len(out) == 0 || out[len(out)-1].Label != last.Label {
		out = append(out, last)
	}
	return out
}

func formatMetricValue(metric domain.ChartMetric, v float64) string {
	switch metric {
	case domain.MetricCost:
		return formatCost(v, false)
	case domain.MetricRequests:
		return fmt.Sprintf("%.0f", v)
	case domain.MetricSpeed:
		return fmt.Sprintf("%.0f t/s", v)
	default:
		return formatCompactFloat(v)
	}
}
