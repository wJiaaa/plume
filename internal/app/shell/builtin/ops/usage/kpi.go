// kpi.go 渲染顶部 5 格 KPI 指标卡片、缓存未命中分析卡片及零 #hex 语义图表色板与数字格式化工具。
package usage

import (
	"fmt"
	"math"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/tokens/theme"
)

// chartSeriesColors 基于 theme 令牌与 Oklab 混色生成 10 档高区分度图表系列色，零硬编码 #hex。
func chartSeriesColors(pal theme.Palette) []s.Color {
	return []s.Color{
		theme.AccentBlue,
		theme.AccentEmerald,
		theme.AccentAmber,
		theme.AccentViolet,
		theme.AccentRose,
		theme.AccentBlue.MixOklab(theme.AccentEmerald, 0.50),
		theme.AccentAmber.MixOklab(theme.AccentRose, 0.50),
		theme.AccentViolet.MixOklab(theme.AccentBlue, 0.50),
		theme.AccentEmerald.MixOklab(theme.AccentAmber, 0.50),
		pal.InkFaint,
	}
}

func seriesColorAt(pal theme.Palette, idx int) s.Color {
	cols := chartSeriesColors(pal)
	return cols[idx%len(cols)]
}

func (p *Plugin) buildKPIGrid(m locales.Messages) {
	c := ui.Current()
	r := theme.Reader()
	k := p.report.KPI
	costVal := formatCost(k.TotalCost, k.HasUnpriced)
	costSubFn := func() string {
		if k.HasUnpriced {
			return liveMessages(c, m).UsageKpiUnpricedHint()
		}
		return fmt.Sprintf("avg %s / req", formatCost(k.AvgCostPerReq, false))
	}
	hitVal := "—"
	if k.CacheHitValid {
		hitVal = fmt.Sprintf("%.1f%%", k.CacheHitRate*100)
	}
	hitSub := fmt.Sprintf("read %s", formatCompactInt(k.CacheReadTokens))

	speedVal := "—"
	if k.SpeedSamples > 0 {
		speedVal = fmt.Sprintf("%.1f tok/s", k.OutputSpeedTPS)
	}
	ttftSub := "TTFT —"
	if k.FirstTokenCount > 0 {
		ttftSub = fmt.Sprintf("TTFT %s", formatDurationMS(int64(math.Round(k.AvgFirstTokenMS))))
	}

	inkOf := func(cur theme.Palette) s.Color { return cur.Ink }
	okOf := func(cur theme.Palette) s.Color { return cur.Ok }
	accOf := func(cur theme.Palette) s.Color { return cur.Accent }
	cards := []struct {
		key     string
		titleFn func() string
		value   string
		subFn   func() string
		accent  func(theme.Palette) s.Color
	}{
		{
			key:     "tokens",
			titleFn: func() string { return liveMessages(c, m).UsageKpiTokens() },
			value:   formatCompactInt(k.TotalTokens),
			subFn:   func() string { return liveMessages(c, m).UsageKpiTokensSub() },
			accent:  inkOf,
		},
		{
			key:     "reqs",
			titleFn: func() string { return liveMessages(c, m).UsageKpiRequests() },
			value:   fmt.Sprintf("%d", k.RequestCount),
			subFn:   func() string { return fmt.Sprintf("avg %s / req", formatCompactFloat(k.AvgTokensPerReq)) },
			accent:  inkOf,
		},
		{
			key:     "cost",
			titleFn: func() string { return liveMessages(c, m).UsageKpiCost() },
			value:   costVal,
			subFn:   costSubFn,
			accent:  inkOf,
		},
		{
			key:     "hit",
			titleFn: func() string { return liveMessages(c, m).UsageKpiCacheHit() },
			value:   hitVal,
			subFn:   func() string { return hitSub },
			accent:  okOf,
		},
		{
			key:     "speed",
			titleFn: func() string { return liveMessages(c, m).UsageKpiSpeed() },
			value:   speedVal,
			subFn:   func() string { return ttftSub },
			accent:  accOf,
		},
	}

	ui.Row().Key("usage-kpi-grid").Style(s.Width(s.Fill), s.Wrap(true), s.Gap(theme.Space8)).Children(func() {
		for _, item := range cards {
			card := item
			ui.Column().Key("usage-kpi-"+card.key).Style(
				s.Grow(1), s.Basis(126), s.MinWidth(120),
				s.Padding(theme.Space12), s.Gap(theme.Space4), s.BorderWidth(1),
				theme.StyleOf(r, func(cur theme.Palette) s.Attr {
					return s.Of(s.Radius(cur.RCard), s.Background(cur.Card), s.BorderColor(cur.LineSoft))
				}),
			).Children(func() {
				ui.Text(card.titleFn).Style(
					s.FontSize(theme.FontLabel), s.SingleLine(true),
					s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })),
				)
				ui.Text(card.value).Style(
					s.FontSize(theme.FontH2), s.FontWeight(theme.WeightSemibold),
					s.TextColor(theme.ColorOf(r, card.accent)), s.SingleLine(true),
				)
				ui.Text(card.subFn).Style(
					s.FontSize(theme.FontMicro), s.SingleLine(true),
					s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })),
				)
			})
		}
	})
}

func (p *Plugin) buildCacheMissCard(m locales.Messages) {
	c := ui.Current()
	r := theme.Reader()
	cm := p.report.CacheMiss
	ui.Column().Key("usage-miss-card").Style(
		s.Width(s.Fill), s.Padding(theme.Space16), s.Gap(theme.Space12), s.BorderWidth(1),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			return s.Of(s.Radius(cur.RCard), s.Background(cur.Card), s.BorderColor(cur.LineSoft))
		}),
	).Children(func() {
		ui.Row().Key("usage-miss-hdr").Style(
			s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space8), s.Wrap(true),
		).Children(func() {
			ui.Text(func() string { return liveMessages(c, m).UsageMissTitle() }).Style(
				s.FontSize(theme.FontTitle), s.FontWeight(theme.WeightSemibold),
				s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })),
				s.Grow(1), s.MinWidth(0),
			)
			if cm.MissCount > 0 {
				display.Badge(display.BadgeSpec{
					Key: "usage-miss-tokens-badge",
					Text: func() string {
						return fmt.Sprintf("%s (%.1f%%)", formatCompactInt(cm.TotalMissTokens), cm.MissRate*100)
					},
					Tone: display.BadgeWarning,
				})
				display.Badge(display.BadgeSpec{
					Key:  "usage-miss-cost-badge",
					Text: func() string { return fmt.Sprintf("+%s", formatCost(cm.TotalMissCost, false)) },
					Tone: display.BadgeDanger,
				})
			}
		})

		if cm.MissCount == 0 {
			ui.Text(func() string { return liveMessages(c, m).UsageMissEmpty() }).Style(
				s.FontSize(theme.FontSmall),
				s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })),
			)
			return
		}

		ui.Column().Key("usage-miss-list").Style(s.Width(s.Fill), s.Gap(theme.Space6)).Children(func() {
			for i, st := range cm.ByCause {
				if st.Count == 0 {
					continue
				}
				cause := st.Cause
				barFill := max(float32(0.02), float32(st.Share))
				ui.Column().Key(fmt.Sprintf("usage-miss-row-%d", i)).Style(s.Width(s.Fill), s.Gap(theme.Space4)).Children(func() {
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
						ui.Text(func() string { return missCauseLabel(liveMessages(c, m), cause) }).Style(
							s.FontSize(theme.FontSmall),
							s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })),
							s.Grow(1), s.MinWidth(0), s.SingleLine(true),
						)
						ui.Text(fmt.Sprintf("%dx · %s (%.1f%%) · +%s",
							st.Count, formatCompactInt(st.MissTokens), st.Share*100, formatCost(st.MissCost, false),
						)).Style(
							s.FontSize(theme.FontCaption),
							s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })),
							s.NoWrap(true), s.NoShrink(true),
						)
					})
					ui.Box().Style(
						s.Width(s.Fill), s.Height(6), s.Radius(3), s.Overflow(s.Clip),
						s.Background(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink.Alpha(0.08) })),
					).Children(func() {
						ui.Box().Style(
							s.Height(s.Fill), s.Width(s.Percent(barFill*100)), s.Radius(3),
							s.Background(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Warning })),
						)
					})
				})
			}
		})
	})
}

func missCauseLabel(m locales.Messages, cause session.CacheMissCause) string {
	switch cause {
	case session.MissCauseTools:
		return m.UsageMissCauseTools()
	case session.MissCausePrompt:
		return m.UsageMissCausePrompt()
	case session.MissCauseRewrite:
		return m.UsageMissCauseRewrite()
	case session.MissCauseProvider:
		return m.UsageMissCauseProvider()
	case session.MissCauseCompaction:
		return m.UsageMissCauseCompaction()
	case session.MissCauseRewind:
		return m.UsageMissCauseRewind()
	case session.MissCauseModel:
		return m.UsageMissCauseModel()
	default:
		return m.UsageMissCauseUnknown()
	}
}

func formatCompactInt(n int64) string {
	return formatCompactFloat(float64(n))
}

func formatCompactFloat(v float64) string {
	av := math.Abs(v)
	switch {
	case av >= 1_000_000_000:
		return fmt.Sprintf("%.2fB", v/1_000_000_000)
	case av >= 1_000_000:
		return fmt.Sprintf("%.2fM", v/1_000_000)
	case av >= 1_000:
		return fmt.Sprintf("%.1fK", v/1_000)
	default:
		return fmt.Sprintf("%.0f", math.Round(v))
	}
}

func formatCost(v float64, unpriced bool) string {
	prefix := "$"
	if unpriced {
		prefix = "≥ $"
	}
	if v > 0 && v < 0.01 {
		return fmt.Sprintf("%s%.4f", prefix, v)
	}
	return fmt.Sprintf("%s%.2f", prefix, v)
}

func formatDurationMS(ms int64) string {
	if ms < 1000 {
		return fmt.Sprintf("%dms", ms)
	}
	if ms < 60_000 {
		return fmt.Sprintf("%.1fs", float64(ms)/1000.0)
	}
	return fmt.Sprintf("%.1fm", float64(ms)/60_000.0)
}
