// donut_charts.go 复用 mygo/ui/chart (Pie + Sector) 绘制 10 类 Token 构成环图与 4 段耗时构成环图（带图例显隐切换）。
package usage

import (
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/chart"

	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/tokens/theme"
)

func (p *Plugin) buildDonutChartsRow(pal theme.Palette, m locales.Messages) {
	ui.Row().Key("usage-donuts-row").Style(
		s.Width(s.Fill), s.Wrap(true), s.Gap(theme.Space12), s.Align(s.Stretch),
	).Children(func() {
		p.buildTokenPartsDonut(pal, m)
		p.buildTimingDonut(pal, m)
	})
}

func (p *Plugin) buildTokenPartsDonut(pal theme.Palette, m locales.Messages) {
	tb := p.report.TokenParts
	ui.Column().Key("usage-token-donut-card").Style(
		s.Grow(1), s.Basis(300), s.MinWidth(260),
		s.Padding(theme.Space16), s.Gap(theme.Space12), s.Radius(pal.RCard),
		s.Background(pal.Card), s.BorderWidth(1), s.BorderColor(pal.LineSoft),
	).Children(func() {
		ui.Row().Key("usage-token-donut-hdr").Style(
			s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space8),
		).Children(func() {
			ui.Text(m.UsageTokenPartsTitle()).Style(
				s.FontSize(theme.FontTitle), s.FontWeight(theme.WeightSemibold),
				s.TextColor(pal.Ink), s.Grow(1), s.MinWidth(0),
			)
			display.Badge(pal, display.BadgeSpec{
				Key:  "usage-cache-share-badge",
				Text: fmt.Sprintf("%s %.1f%%", m.UsageCacheInputShare(), tb.CacheInputShare*100),
				Tone: display.BadgeSuccess,
			})
		})

		values := make([]float64, 0, len(tb.Slices))
		colors := make([]s.Color, 0, len(tb.Slices))
		var visibleTotal float64
		for i, sl := range tb.Slices {
			if p.hiddenTokenPart[sl.Key] || sl.Value <= 0 {
				continue
			}
			values = append(values, sl.Value)
			colors = append(colors, seriesColorAt(pal, i))
			visibleTotal += sl.Value
		}

		ui.Row().Key("usage-token-donut-body").Style(
			s.Width(s.Fill), s.Gap(theme.Space12), s.Align(s.Center),
		).Children(func() {
			drawDonut(pal, "usage-token-ring", values, colors, formatCompactFloat(visibleTotal))
			ui.Column().Key("usage-token-legend").Style(
				s.Grow(1), s.MinWidth(0), s.Gap(theme.Space4),
			).Children(func() {
				for i, sl := range tb.Slices {
					key := sl.Key
					label := tokenPartLabel(m, key)
					valStr := fmt.Sprintf("%s (%.0f%%)", formatCompactFloat(sl.Value), sl.Share*100)
					buildLegendToggle(pal, "usage-tp-"+key, label, valStr, seriesColorAt(pal, i), p.hiddenTokenPart[key], func() {
						p.hiddenTokenPart[key] = !p.hiddenTokenPart[key]
						p.bumpUI()
					})
				}
			})
		})
	})
}

func (p *Plugin) buildTimingDonut(pal theme.Palette, m locales.Messages) {
	tm := p.report.Timing
	ui.Column().Key("usage-timing-donut-card").Style(
		s.Grow(1), s.Basis(300), s.MinWidth(260),
		s.Padding(theme.Space16), s.Gap(theme.Space12), s.Radius(pal.RCard),
		s.Background(pal.Card), s.BorderWidth(1), s.BorderColor(pal.LineSoft),
	).Children(func() {
		ui.Text(m.UsageTimingTitle()).Style(
			s.FontSize(theme.FontTitle), s.FontWeight(theme.WeightSemibold), s.TextColor(pal.Ink),
		)

		stageCols := []s.Color{theme.AccentAmber, theme.AccentViolet, theme.AccentBlue, theme.AccentEmerald}
		values := make([]float64, 0, len(tm.Slices))
		colors := make([]s.Color, 0, len(tm.Slices))
		var visibleTotal float64
		for i, sl := range tm.Slices {
			if p.hiddenTiming[sl.Key] || sl.Value <= 0 {
				continue
			}
			values = append(values, sl.Value)
			colors = append(colors, stageCols[i%len(stageCols)])
			visibleTotal += sl.Value
		}

		ui.Row().Key("usage-timing-donut-body").Style(
			s.Width(s.Fill), s.Gap(theme.Space12), s.Align(s.Center),
		).Children(func() {
			drawDonut(pal, "usage-timing-ring", values, colors, formatDurationMS(int64(visibleTotal)))
			ui.Column().Key("usage-timing-legend").Style(
				s.Grow(1), s.MinWidth(0), s.Gap(theme.Space6),
			).Children(func() {
				for i, sl := range tm.Slices {
					key := sl.Key
					label := timingStageLabel(m, key)
					valStr := fmt.Sprintf("%s (%.0f%%)", formatDurationMS(int64(sl.Value)), sl.Share*100)
					buildLegendToggle(pal, "usage-tm-"+key, label, valStr, stageCols[i%len(stageCols)], p.hiddenTiming[key], func() {
						p.hiddenTiming[key] = !p.hiddenTiming[key]
						p.bumpUI()
					})
				}
			})
		})

		// 会话数（含归档）/ 轮次 / 工具数
		ui.Row().Key("usage-timing-meta").Style(
			s.Width(s.Fill), s.Wrap(true), s.Gap(theme.Space8),
			s.Padding(theme.Space8, 0, 0, 0), s.BorderWidth(1, 0, 0, 0), s.BorderColor(pal.LineSoft),
		).Children(func() {
			display.Badge(pal, display.BadgeSpec{
				Key:  "usage-meta-sessions",
				Text: fmt.Sprintf("%s %d (%d)", m.UsageStatSessions(), tm.SessionCount, tm.ArchivedSessions),
				Tone: display.BadgeNeutral,
			})
			display.Badge(pal, display.BadgeSpec{
				Key:  "usage-meta-turns",
				Text: fmt.Sprintf("%s %d", m.UsageStatTurns(), tm.TotalTurns),
				Tone: display.BadgeNeutral,
			})
			display.Badge(pal, display.BadgeSpec{
				Key:  "usage-meta-tools",
				Text: fmt.Sprintf("%s %d", m.UsageStatTools(), tm.TotalTools),
				Tone: display.BadgeNeutral,
			})
		})
	})
}

func drawDonut(pal theme.Palette, key string, values []float64, colors []s.Color, centerText string) {
	slices := chart.Pie(values, 0.03)
	trackCol := pal.Ink.Alpha(0.08)
	box := ui.Box().Key(key).Style(
		s.Width(124), s.Height(124), s.NoShrink(true),
		s.Align(s.Center), s.Justify(s.Center),
	)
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
		ui.Text(centerText).Style(
			s.FontSize(theme.FontLabel), s.FontWeight(theme.WeightSemibold),
			s.TextColor(pal.Ink), s.NoWrap(true),
		)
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
