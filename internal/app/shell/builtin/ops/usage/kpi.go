// kpi.go 渲染顶部 5 格 KPI 指标卡片、缓存未命中分析卡片及零 #hex 语义图表色板与数字格式化工具。
package usage

import (
	"fmt"
	"math"

	"github.com/egoist/mygo/ui"

	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/tokens/theme"
)

// chartSeriesColors 基于 theme 令牌与 Oklab 混色生成 10 档高区分度图表系列色，零硬编码 #hex。
func chartSeriesColors(pal theme.Palette) []ui.Color {
	return []ui.Color{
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

func seriesColorAt(pal theme.Palette, idx int) ui.Color {
	cols := chartSeriesColors(pal)
	return cols[idx%len(cols)]
}

func (p *Plugin) buildKPIGrid(c *ui.Context, pal theme.Palette, m locales.Messages) {
	k := p.report.KPI
	costVal := formatCost(k.TotalCost, k.HasUnpriced)
	costSub := fmt.Sprintf("avg %s / req", formatCost(k.AvgCostPerReq, false))
	if k.HasUnpriced {
		costSub = m.UsageKpiUnpricedHint()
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

	cards := []struct {
		key, title, value, sub string
		accent                 ui.Color
	}{
		{"tokens", m.UsageKpiTokens(), formatCompactInt(k.TotalTokens), m.UsageKpiTokensSub(), pal.Ink},
		{"reqs", m.UsageKpiRequests(), fmt.Sprintf("%d", k.RequestCount), fmt.Sprintf("avg %s / req", formatCompactFloat(k.AvgTokensPerReq)), pal.Ink},
		{"cost", m.UsageKpiCost(), costVal, costSub, pal.Ink},
		{"hit", m.UsageKpiCacheHit(), hitVal, hitSub, pal.Ok},
		{"speed", m.UsageKpiSpeed(), speedVal, ttftSub, pal.Accent},
	}

	ui.Row(c.Key("usage-kpi-grid")).FillWidth().Wrap().Gap(theme.Space8).Children(func() {
		for _, item := range cards {
			ui.Column(c.Key("usage-kpi-"+item.key)).Grow(1).Basis(126).MinWidth(120).
				Padding(theme.Space12).Gap(theme.Space4).Radius(pal.RCard).
				Background(pal.Card).Border(1, pal.LineSoft).Children(func() {
				ui.Text(c, item.title).FontSize(theme.FontLabel).TextColor(pal.InkMuted).NoWrap().Clip()
				ui.Text(c, item.value).FontSize(theme.FontH2).FontWeight(theme.WeightSemibold).TextColor(item.accent).NoWrap().Clip()
				ui.Text(c, item.sub).FontSize(theme.FontMicro).TextColor(pal.InkFaint).NoWrap().Clip()
			})
		}
	})
}

func (p *Plugin) buildCacheMissCard(c *ui.Context, pal theme.Palette, m locales.Messages) {
	cm := p.report.CacheMiss
	ui.Column(c.Key("usage-miss-card")).FillWidth().Padding(theme.Space16).Gap(theme.Space12).
		Radius(pal.RCard).Background(pal.Card).Border(1, pal.LineSoft).Children(func() {
		ui.Row(c.Key("usage-miss-hdr")).FillWidth().AlignItems(ui.Center).Gap(theme.Space8).Wrap().Children(func() {
			ui.Text(c, m.UsageMissTitle()).FontSize(theme.FontTitle).FontWeight(theme.WeightSemibold).TextColor(pal.Ink).Grow(1).MinWidth(0)
			if cm.MissCount > 0 {
				display.Badge(c, pal, display.BadgeSpec{
					Key:  "usage-miss-tokens-badge",
					Text: fmt.Sprintf("%s (%.1f%%)", formatCompactInt(cm.TotalMissTokens), cm.MissRate*100),
					Tone: display.BadgeWarning,
				})
				display.Badge(c, pal, display.BadgeSpec{
					Key:  "usage-miss-cost-badge",
					Text: fmt.Sprintf("+%s", formatCost(cm.TotalMissCost, false)),
					Tone: display.BadgeDanger,
				})
			}
		})

		if cm.MissCount == 0 {
			ui.Text(c, m.UsageMissEmpty()).FontSize(theme.FontSmall).TextColor(pal.InkMuted)
			return
		}

		ui.Column(c.Key("usage-miss-list")).FillWidth().Gap(theme.Space6).Children(func() {
			for i, st := range cm.ByCause {
				if st.Count == 0 {
					continue
				}
				label := missCauseLabel(m, st.Cause)
				barFill := max(float32(0.02), float32(st.Share))
				ui.Column(c.Key(fmt.Sprintf("usage-miss-row-%d", i))).FillWidth().Gap(theme.Space4).Children(func() {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
						ui.Text(c, label).FontSize(theme.FontSmall).TextColor(pal.Ink).Grow(1).MinWidth(0).NoWrap().Clip()
						ui.Text(c, fmt.Sprintf("%dx · %s (%.1f%%) · +%s",
							st.Count, formatCompactInt(st.MissTokens), st.Share*100, formatCost(st.MissCost, false),
						)).FontSize(theme.FontCaption).TextColor(pal.InkMuted).NoWrap().Shrink(0)
					})
					ui.Box(c).FillWidth().Height(6).Radius(3).Background(pal.Ink.Alpha(0.08)).Clip().Children(func() {
						ui.Box(c).FillHeight().WidthPercent(barFill * 100).Radius(3).Background(pal.Warning)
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
