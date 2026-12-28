// stacked_legend.go 实现堆叠柱状图毛玻璃悬停浮窗、可交互图例开关与防重叠 X 轴刻度规整。
package usage

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/chart"

	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/tokens/theme"
)

func buildStackedPopover(
	r ui.Reader[theme.Palette],
	sc StackedChart,
	visibleSeries []stackedSeriesItem,
	visibleTotals []float64,
	maxY float64,
	idx int,
	plotEl, areaEl ui.Element,
) {
	c := ui.Current()
	b := sc.Buckets[idx]
	breakdown := make([]stackedSegEntry, 0, len(visibleSeries))
	for _, item := range visibleSeries {
		if v := b.Values[item.key]; v > 0 {
			breakdown = append(breakdown, stackedSegEntry{key: item.key, colorIdx: item.colorIdx, value: v})
		}
	}
	slices.SortStableFunc(breakdown, func(x, y stackedSegEntry) int {
		return cmp.Compare(y.value, x.value)
	})
	shown := min(len(breakdown), stackedMaxPopoverRows)
	left, top := computeStackedPopoverPos(sc, visibleTotals, maxY, idx, shown, len(breakdown), plotEl, areaEl)

	buildChartPopover("usage-stacked-popover", left, top, func() {
		ui.Row().Style(
			s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(theme.Space10),
			s.Padding(0, 0, theme.Space4, 0), s.BorderWidth(0, 0, 1, 0),
			s.BorderColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.LineSoft })),
		).Children(func() {
			ui.Text(b.Label).Style(
				s.FontSize(theme.FontLabel), s.FontWeight(theme.WeightSemibold), s.NoWrap(true),
				s.TextColor(s.Palette.Text),
			)
			ui.Text(formatMetricValue(sc.Metric, visibleTotals[idx])).Style(
				s.FontSize(theme.FontLabel), s.FontWeight(theme.WeightSemibold), s.FontFeatures("tnum"), s.NoWrap(true),
				s.TextColor(theme.ColorOf(r, usageToneAccent)),
			)
		})

		if shown > 0 {
			ui.Column().Style(s.Width(s.Fill), s.Gap(3)).Children(func() {
				for ri := range shown {
					entry := breakdown[ri]
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space6)).Children(func() {
						ui.Box().Style(
							s.Width(7), s.Height(7), s.Radius(3.5), s.NoShrink(true),
							s.Background(theme.ColorOf(r, func(cur theme.Palette) s.Color { return seriesColorAt(cur, entry.colorIdx) })),
						)
						ui.Text(func() string { return formatSeriesDisplayName(liveMsgs(c), entry.key) }).Style(
							s.FontSize(theme.FontLabel), s.SingleLine(true), s.Grow(1), s.MinWidth(0),
							s.TextColor(s.Palette.TextMuted),
						)
						ui.Text(formatMetricValue(sc.Metric, entry.value)).Style(
							s.FontSize(theme.FontLabel), s.FontWeight(theme.WeightMedium), s.FontFeatures("tnum"), s.NoWrap(true), s.NoShrink(true),
							s.TextColor(s.Palette.Text),
						)
					})
				}
				if extra := len(breakdown) - stackedMaxPopoverRows; extra > 0 {
					ui.Text(func() string {
						return fmt.Sprintf("+%d %s", extra, liveMsgs(c).UsageMoreSeriesSuffix())
					}).Style(
						s.FontSize(theme.FontMicro), s.FontFeatures("tnum"),
						s.TextColor(s.Palette.TextMuted),
					)
				}
			})
		}

		ui.Text(func() string {
			return fmt.Sprintf("%d %s", b.Requests, liveMsgs(c).UsageReqUnit())
		}).Style(
			s.FontSize(theme.FontMicro), s.FontFeatures("tnum"),
			s.TextColor(s.Palette.TextMuted),
		)
	})
}

func computeStackedPopoverPos(
	sc StackedChart,
	visibleTotals []float64,
	maxY float64,
	idx, shown, totalRows int,
	plotEl, areaEl ui.Element,
) (left, top float32) {
	cw, ch := float32(680), stackedPlotHeight
	areaOffX, areaOffY := float32(56), float32(10)
	areaW, areaH := stackedRefPlotW, float32(166)
	if pb := plotEl.Bounds(); pb.W > 0 && pb.H > 0 {
		cw, ch = pb.W, pb.H
		if ab := areaEl.Bounds(); ab.W > 0 && ab.H > 0 {
			areaOffX = ab.X - pb.X
			areaOffY = ab.Y - pb.Y
			areaW = ab.W
			areaH = ab.H
		}
	}
	slotW := areaW / float32(max(1, len(sc.Buckets)))
	barW := max(float32(4), min(float32(30), slotW*0.68))
	railW := max(float32(4), min(slotW-2, barW+12))
	cx := areaOffX + (float32(idx)+0.5)*slotW

	const (
		popEstW = float32(204)
		pad     = float32(8)
		gap     = float32(12)
	)
	popEstH := float32(52 + shown*18)
	if totalRows > stackedMaxPopoverRows {
		popEstH += 16
	}
	left = cx + railW*0.5 + gap
	if left+popEstW > cw-pad {
		left = cx - railW*0.5 - popEstW - gap
	}
	left = max(pad, min(left, max(pad, cw-popEstW-pad)))

	topFrac := float32(min(1.0, visibleTotals[idx]/max(1e-9, maxY)))
	anchorY := areaOffY + max(float32(14), areaH*(1-topFrac))
	top = max(pad, min(anchorY-popEstH*0.5, max(pad, ch-popEstH-pad)))
	return left, top
}

func formatSeriesDisplayName(m locales.Messages, key string) string {
	if key == OtherSeriesKey {
		return m.UsageOtherSeries()
	}
	if strings.TrimSpace(key) == "" {
		return "unknown"
	}
	return key
}

func buildLegendToggle(
	key, itemKey string,
	labelFn func() string,
	value string,
	colorFn func(theme.Palette) s.Color,
	hidden bool,
	focusKeySig *ui.Signal[string],
	onToggle func(),
	onHover func(in bool),
) {
	r := theme.Reader()
	extra := []s.Attr{
		s.BorderWidth(1),
		s.Dynamic(func() s.Attr {
			cur := r.Get()
			focus := ""
			if focusKeySig != nil {
				focus = focusKeySig.Get()
			}
			isFocused := focus != "" && focus == itemKey && !hidden
			isDimmed := focus != "" && focus != itemKey && !hidden

			bg := cur.Ink.Alpha(0.045)
			borderCol := cur.Ink.Alpha(0)
			if isFocused {
				s0 := seriesColorAt(cur, 0)
				bg = usageCardBg(cur).Mix(s0, 0.10)
				borderCol = s0.Alpha(0.26)
			}
			op := float32(1)
			switch {
			case hidden:
				op = 0.36
			case isDimmed:
				op = 0.45
			}
			return s.Of(
				s.Background(bg),
				s.BorderColor(borderCol),
				s.Opacity(op),
				theme.HoverAttr(cur.Animating || cur.Reduced),
			)
		}),
	}
	primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key:        key,
		Label:      labelFn,
		Tone:       primitive.ToneBare,
		Radius:     primitive.RadiusSM,
		Height:     theme.HeightXS,
		Padding:    s.Padding(0, theme.Space8),
		Gap:        theme.Space6,
		Selected:   func() bool { return !hidden },
		ExtraStyle: extra,
		OnClick:    onToggle,
		OnHover:    onHover,
		Children: func(_ primitive.InteractiveState) {
			ui.Box().Style(
				s.Width(8), s.Height(8), s.Radius(4), s.NoShrink(true),
				s.Background(theme.ColorOf(r, colorFn)),
			)
			ui.Text(labelFn).Style(
				s.FontSize(theme.FontLabel), s.SingleLine(true), s.Grow(1), s.MinWidth(0),
				s.TextColor(s.Palette.Text),
			)
			if value != "" {
				ui.Text(value).Style(
					s.FontSize(theme.FontLabel), s.FontFeatures("tnum"), s.NoWrap(true), s.NoShrink(true),
					s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })),
				)
			}
		},
	})
}

// computeNonOverlappingXTicks 根治 30 天等密集柱图的 X 轴末位叠字：
// 首/尾刻度优先保留，中间常规刻度距前一项和末位均需满足 44px 最小安全间距。
func computeNonOverlappingXTicks(ticks []chart.Tick, plotRefW float32) []chart.Tick {
	n := len(ticks)
	if n <= 1 {
		return ticks
	}
	const (
		maxXTicks   = 8
		minLabelGap = float32(44)
	)
	if plotRefW <= 0 {
		plotRefW = stackedRefPlotW
	}
	slotW := plotRefW / float32(n)
	xStep := max(1, (n+maxXTicks-1)/maxXTicks)
	lastCx := float32(n-1)*slotW + slotW*0.5
	lastLabelX := float32(-1e9)
	out := make([]chart.Tick, 0, maxXTicks+1)
	for i, tk := range ticks {
		cx := float32(i)*slotW + slotW*0.5
		isFirst := i == 0
		isLast := i == n-1
		canDrawMid := !isFirst && !isLast && i%xStep == 0 && (cx-lastLabelX >= minLabelGap) && (lastCx-cx >= minLabelGap)
		canDrawLast := isLast && (isFirst || cx-lastLabelX >= minLabelGap)
		if isFirst || canDrawMid || canDrawLast {
			out = append(out, tk)
			lastLabelX = cx
		}
	}
	return out
}
