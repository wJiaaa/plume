// donut_charts.go 复用 mygo/ui/chart (Pie + Sector) 绘制 10 类 Token 构成环图与 4 段耗时构成环图（带图例显隐切换）。
package usage

import (
	"fmt"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/chart"

	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/tokens/theme"
)

func (p *Plugin) buildDonutChartsRow(c *ui.Context, pal theme.Palette, m locales.Messages) {
	ui.Row(c.Key("usage-donuts-row")).FillWidth().Wrap().Gap(theme.Space12).AlignItems(ui.Stretch).Children(func() {
		p.buildTokenPartsDonut(c, pal, m)
		p.buildTimingDonut(c, pal, m)
	})
}

func (p *Plugin) buildTokenPartsDonut(c *ui.Context, pal theme.Palette, m locales.Messages) {
	tb := p.report.TokenParts
	ui.Column(c.Key("usage-token-donut-card")).Grow(1).Basis(300).MinWidth(260).
		Padding(theme.Space16).Gap(theme.Space12).Radius(pal.RCard).
		Background(pal.Card).Border(1, pal.LineSoft).Children(func() {
		ui.Row(c.Key("usage-token-donut-hdr")).FillWidth().AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
			ui.Text(c, m.UsageTokenPartsTitle()).FontSize(theme.FontTitle).FontWeight(theme.WeightSemibold).TextColor(pal.Ink).Grow(1).MinWidth(0)
			display.Badge(c, pal, display.BadgeSpec{
				Key:  "usage-cache-share-badge",
				Text: fmt.Sprintf("%s %.1f%%", m.UsageCacheInputShare(), tb.CacheInputShare*100),
				Tone: display.BadgeSuccess,
			})
		})

		values := make([]float64, 0, len(tb.Slices))
		colors := make([]ui.Color, 0, len(tb.Slices))
		var visibleTotal float64
		for i, sl := range tb.Slices {
			if p.hiddenTokenPart[sl.Key] || sl.Value <= 0 {
				continue
			}
			values = append(values, sl.Value)
			colors = append(colors, seriesColorAt(pal, i))
			visibleTotal += sl.Value
		}

		ui.Row(c.Key("usage-token-donut-body")).FillWidth().Gap(theme.Space12).AlignItems(ui.Center).Children(func() {
			drawDonut(c, pal, "usage-token-ring", values, colors, formatCompactFloat(visibleTotal))
			ui.Column(c.Key("usage-token-legend")).Grow(1).MinWidth(0).Gap(theme.Space4).Children(func() {
				for i, sl := range tb.Slices {
					key := sl.Key
					label := tokenPartLabel(m, key)
					valStr := fmt.Sprintf("%s (%.0f%%)", formatCompactFloat(sl.Value), sl.Share*100)
					buildLegendToggle(c, pal, "usage-tp-"+key, label, valStr, seriesColorAt(pal, i), p.hiddenTokenPart[key], func() {
						p.hiddenTokenPart[key] = !p.hiddenTokenPart[key]
						c.Invalidate()
					})
				}
			})
		})
	})
}

func (p *Plugin) buildTimingDonut(c *ui.Context, pal theme.Palette, m locales.Messages) {
	tm := p.report.Timing
	ui.Column(c.Key("usage-timing-donut-card")).Grow(1).Basis(300).MinWidth(260).
		Padding(theme.Space16).Gap(theme.Space12).Radius(pal.RCard).
		Background(pal.Card).Border(1, pal.LineSoft).Children(func() {
		ui.Text(c, m.UsageTimingTitle()).FontSize(theme.FontTitle).FontWeight(theme.WeightSemibold).TextColor(pal.Ink)

		stageCols := []ui.Color{theme.AccentAmber, theme.AccentViolet, theme.AccentBlue, theme.AccentEmerald}
		values := make([]float64, 0, len(tm.Slices))
		colors := make([]ui.Color, 0, len(tm.Slices))
		var visibleTotal float64
		for i, sl := range tm.Slices {
			if p.hiddenTiming[sl.Key] || sl.Value <= 0 {
				continue
			}
			values = append(values, sl.Value)
			colors = append(colors, stageCols[i%len(stageCols)])
			visibleTotal += sl.Value
		}

		ui.Row(c.Key("usage-timing-donut-body")).FillWidth().Gap(theme.Space12).AlignItems(ui.Center).Children(func() {
			drawDonut(c, pal, "usage-timing-ring", values, colors, formatDurationMS(int64(visibleTotal)))
			ui.Column(c.Key("usage-timing-legend")).Grow(1).MinWidth(0).Gap(theme.Space6).Children(func() {
				for i, sl := range tm.Slices {
					key := sl.Key
					label := timingStageLabel(m, key)
					valStr := fmt.Sprintf("%s (%.0f%%)", formatDurationMS(int64(sl.Value)), sl.Share*100)
					buildLegendToggle(c, pal, "usage-tm-"+key, label, valStr, stageCols[i%len(stageCols)], p.hiddenTiming[key], func() {
						p.hiddenTiming[key] = !p.hiddenTiming[key]
						c.Invalidate()
					})
				}
			})
		})

		// 会话数（含归档）/ 轮次 / 工具数
		ui.Row(c.Key("usage-timing-meta")).FillWidth().Wrap().Gap(theme.Space8).
			Padding(theme.Space8, 0, 0, 0).BorderWidth(1, 0, 0, 0).BorderColor(pal.LineSoft).Children(func() {
			display.Badge(c, pal, display.BadgeSpec{
				Key:  "usage-meta-sessions",
				Text: fmt.Sprintf("%s %d (%d)", m.UsageStatSessions(), tm.SessionCount, tm.ArchivedSessions),
				Tone: display.BadgeNeutral,
			})
			display.Badge(c, pal, display.BadgeSpec{
				Key:  "usage-meta-turns",
				Text: fmt.Sprintf("%s %d", m.UsageStatTurns(), tm.TotalTurns),
				Tone: display.BadgeNeutral,
			})
			display.Badge(c, pal, display.BadgeSpec{
				Key:  "usage-meta-tools",
				Text: fmt.Sprintf("%s %d", m.UsageStatTools(), tm.TotalTools),
				Tone: display.BadgeNeutral,
			})
		})
	})
}

func drawDonut(c *ui.Context, pal theme.Palette, key string, values []float64, colors []ui.Color, centerText string) {
	slices := chart.Pie(values, 0.03)
	trackCol := pal.Ink.Alpha(0.08)
	box := ui.Box(c.Key(key)).Size(124, 124).Shrink(0).Center()
	box.Draw(func(pt *ui.Painter, r ui.Rect) {
		cx, cy := r.X+r.W/2, r.Y+r.H/2
		outer := min(r.W, r.H) * 0.46
		inner := outer * 0.62
		if len(slices) == 0 {
			full := chart.Pie([]float64{1}, 0)
			pt.FillPath(chart.Sector(cx, cy, inner, outer, full[0]), trackCol)
			return
		}
		for i, sl := range slices {
			if sl.End <= sl.Start {
				continue
			}
			pt.FillPath(chart.Sector(cx, cy, inner, outer, sl), colors[i%len(colors)])
		}
	})
	box.Children(func() {
		ui.Text(c, centerText).FontSize(theme.FontLabel).FontWeight(theme.WeightSemibold).TextColor(pal.Ink).NoWrap()
	})
}

func tokenPartLabel(m locales.Messages, key string) string {
	switch key {
	case "system":
		return m.UsagePartSystem()
	case "instructions":
		return m.UsagePartInstructions()
	case "skills":
		return m.UsagePartSkills()
	case "tool_defs":
		return m.UsagePartToolDefs()
	case "user":
		return m.UsagePartUser()
	case "injected":
		return m.UsagePartInjected()
	case "assistant":
		return m.UsagePartAssistant()
	case "tool_results":
		return m.UsagePartToolResults()
	case "output_thinking":
		return m.UsagePartOutputThinking()
	default:
		return m.UsagePartOutputReply()
	}
}

func timingStageLabel(m locales.Messages, key string) string {
	switch key {
	case "wait_first":
		return m.UsageTimingWaitFirst()
	case "thinking":
		return m.UsageTimingThinking()
	case "reply":
		return m.UsageTimingReply()
	default:
		return m.UsageTimingTools()
	}
}
