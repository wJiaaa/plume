// visuals.go 定义使用统计的 Satin 10 阶柔和色板、设置页融底卡片表面、
// 柔和状态徽标、毛玻璃跟随浮窗容器与稳态 0fps 图表入场缓出原语。
package usage

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/tokens/theme"
)

func usageCardBg(cur theme.Palette) s.Color {
	return cur.SettingsCard
}

func usageCardBorder(cur theme.Palette) s.Color {
	return cur.SettingsCardBorder
}

func usageSkeletonCardBorder(cur theme.Palette) s.Color {
	return cur.SettingsBorder
}

func usageSettingsCanvasBg(cur theme.Palette) s.Color {
	return cur.SettingsBg
}

func usageCardStyle(r ui.Reader[theme.Palette]) s.Attr {
	return theme.StyleOf(r, func(cur theme.Palette) s.Attr {
		return s.Of(
			s.Radius(cur.RCard),
			s.Background(usageCardBg(cur)),
			s.BorderColor(usageCardBorder(cur)),
		)
	})
}

func chartSeriesColors(pal theme.Palette) [10]s.Color {
	return theme.ChartColors10(pal)
}

func seriesColorAt(pal theme.Palette, idx int) s.Color {
	cols := chartSeriesColors(pal)
	if idx < 0 {
		idx = 0
	}
	return cols[idx%len(cols)]
}

func timingStageColorAt(pal theme.Palette, idx int) s.Color {
	cols := chartSeriesColors(pal)
	order := [4]s.Color{cols[4], cols[2], cols[0], cols[1]}
	if idx < 0 {
		idx = 0
	}
	return order[idx%len(order)]
}

func usageToneSuccess(pal theme.Palette) s.Color {
	return theme.ChartSoftTones(pal).Success
}

func usageToneAccent(pal theme.Palette) s.Color {
	return theme.ChartSoftTones(pal).Accent
}

func usageToneAmber(pal theme.Palette) s.Color {
	return theme.ChartSoftTones(pal).Amber
}

func usageToneCoral(pal theme.Palette) s.Color {
	return theme.ChartSoftTones(pal).Coral
}

func usageMissBarColor(pal theme.Palette) s.Color {
	return theme.ChartSoftTones(pal).MissBar
}

func usageGridLineColor(pal theme.Palette) s.Color {
	return pal.Ink.Alpha(theme.Lerp(0.06, 0.08, pal.DarkMix))
}

func usageHoverRailColor(pal theme.Palette) s.Color {
	return seriesColorAt(pal, 0).Alpha(theme.Lerp(0.07, 0.13, pal.DarkMix))
}

func usageHighlightColor(col s.Color, darkMix float32) s.Color {
	return col.MixOklab(s.RGB(255, 255, 255), theme.Lerp(0.05, 0.10, darkMix))
}

func heatmapLevelColors(pal theme.Palette) [5]s.Color {
	empty := pal.Ink.Alpha(theme.Lerp(0.06, 0.09, pal.DarkMix))
	s0 := seriesColorAt(pal, 0)
	card := usageCardBg(pal)
	return [5]s.Color{
		empty,
		card.Mix(s0, theme.Lerp(0.22, 0.26, pal.DarkMix)),
		card.Mix(s0, theme.Lerp(0.44, 0.48, pal.DarkMix)),
		card.Mix(s0, theme.Lerp(0.70, 0.72, pal.DarkMix)),
		s0,
	}
}

type softBadgeTone uint8

const (
	softBadgeNeutral softBadgeTone = iota
	softBadgeSuccess
	softBadgeInfo
	softBadgeWarning
	softBadgeDanger
)

func buildSoftBadge(key string, textFn func() string, tone softBadgeTone) {
	r := theme.Reader()
	ui.Row().Key(key).Style(
		s.Align(s.Center), s.Padding(2, 7), s.Radius(999), s.NoShrink(true),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			bg, fg := resolveSoftBadgeColors(cur, tone)
			return s.Of(s.Background(bg), s.TextColor(fg))
		}),
	).Children(func() {
		ui.Text(textFn).Style(
			s.FontSize(theme.FontLabel), s.FontWeight(theme.WeightMedium), s.FontFeatures("tnum"), s.NoWrap(true),
			s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color {
				_, fg := resolveSoftBadgeColors(cur, tone)
				return fg
			})),
		)
	})
}

func resolveSoftBadgeColors(cur theme.Palette, tone softBadgeTone) (bg, fg s.Color) {
	switch tone {
	case softBadgeSuccess:
		fg = usageToneSuccess(cur)
		return fg.Alpha(0.14), fg
	case softBadgeInfo:
		fg = usageToneAccent(cur)
		return fg.Alpha(0.14), fg
	case softBadgeWarning:
		fg = usageToneAmber(cur)
		return fg.Alpha(0.16), fg
	case softBadgeDanger:
		fg = usageToneCoral(cur)
		return fg.Alpha(0.15), fg
	default:
		return cur.Ink.Alpha(0.06), cur.InkMuted
	}
}

func buildChartPopover(key string, left, top float32, children func()) {
	box := primitive.Surface(primitive.SurfaceSpec{
		Key:          key,
		Tone:         primitive.SurfaceGlass,
		CustomRadius: 9,
		Blur:         primitive.BlurSubtle,
		Border:       primitive.BorderFloat,
		Shadow:       primitive.ShadowPopover,
		Padding:      s.Padding(8, 10),
		Gap:          theme.Space4,
		ExtraStyle: []s.Attr{
			s.Position(s.Absolute),
			s.Left(left),
			s.Top(top),
			s.ZIndex(20),
			s.MinWidth(156),
			s.MaxWidth(248),
		},
		Children: children,
	})
	box.PassThrough(true).Role(ui.RoleStatus)
}

func usageEaseOut(u float32) float32 {
	if u <= 0 {
		return 0
	}
	if u >= 1 {
		return 1
	}
	inv := 1 - u
	return 1 - inv*inv*inv
}

// startEntranceProgress 为自绘图表提供单次 0→1 线性时间进度读取器：
// 首次静默揭幕或减弱动效下直接返回 1.0 且零帧循环；播放完毕达 1.0 立即返回 false 停钟（稳态严格 0fps）。
func startEntranceProgress(el ui.Element, dur time.Duration, instant bool, isReduced func() bool) func() float32 {
	if instant || dur <= 0 || (isReduced != nil && ui.Untrack(isReduced)) {
		return func() float32 { return 1 }
	}
	progress := float32(0)
	var elapsed time.Duration
	loop := ui.OnFrame(func(f ui.Frame) bool {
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
		progress = u
		el.Repaint()
		return true
	})
	ui.OnCleanup(func() {
		loop.Stop()
	})
	return func() float32 { return progress }
}
