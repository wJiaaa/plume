// badge.go 提供克制语义徽标与状态标签（遵循 Satin 原则：默认中性浅底 + 6px 语义彩点，杜绝刺眼大彩块）。
package display

import (
	"strconv"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

// BadgeTone 定义徽标语义色。
type BadgeTone uint8

const (
	BadgeNeutral BadgeTone = iota
	BadgeInfo
	BadgeSuccess
	BadgeWarning
	BadgeDanger
)

// BadgeSpec 描述状态徽标或轻量计数标签的外观。
type BadgeSpec struct {
	Key      string
	Text     string
	TextFunc func() string // 可选响应式徽标文案，非空时优先于 Text 原地更新
	Tone     BadgeTone
	Dot      bool // true：Satin 克制风格（中性底 + 6px 语义彩点）；false：柔和低饱和语义浅底
	Outlined bool
	FontSize float32
}

// Badge 渲染语义状态标签或轻量徽章。
func Badge(spec BadgeSpec) ui.Element {
	r := theme.Reader()
	fontSize := spec.FontSize
	if fontSize <= 0 {
		fontSize = theme.FontLabel
	}

	el := ui.Row()
	if spec.Key != "" {
		el.Key(spec.Key)
	}
	el.Style(
		s.NoShrink(true),
		s.Padding(theme.Space2, theme.Space8),
		s.Gap(theme.Space6),
		s.Align(s.Center),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			_, bg, _ := badgeResolvedColors(cur, spec)
			if spec.Outlined {
				return s.Of(s.Radius(cur.RSM), s.Background(bg), s.BorderWidth(1), s.BorderColor(cur.LineSoft))
			}
			return s.Of(s.Radius(cur.RSM), s.Background(bg))
		}),
	).Children(func() {
		if spec.Dot {
			ui.Box().Style(
				s.Width(6), s.Height(6), s.Radius(3), s.NoShrink(true),
				s.Background(theme.ColorOf(r, func(cur theme.Palette) s.Color {
					dot, _, _ := badgeColors(cur, spec.Tone)
					return dot
				})),
			)
		}
		txtAttrs := []s.Attr{
			s.FontSize(fontSize),
			s.FontWeight(theme.WeightMedium),
			s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color {
				_, _, fg := badgeResolvedColors(cur, spec)
				return fg
			})),
			s.SingleLine(true),
		}
		if spec.TextFunc != nil {
			ui.Text(spec.TextFunc).Style(txtAttrs...)
		} else {
			ui.Text(spec.Text).Style(txtAttrs...)
		}
	})
	return el
}

func badgeResolvedColors(p theme.Palette, spec BadgeSpec) (dot, bg, fg s.Color) {
	dot, bg, fg = badgeColors(p, spec.Tone)
	if spec.Dot {
		bg = p.Elevated
		fg = p.Ink
		if spec.Tone == BadgeNeutral {
			fg = p.InkMuted
		}
	}
	return dot, bg, fg
}

func badgeColors(p theme.Palette, tone BadgeTone) (dot, bg, fg s.Color) {
	switch tone {
	case BadgeInfo:
		return p.Accent, p.AccentDim, p.Accent
	case BadgeSuccess:
		return p.Ok, p.Ok.Alpha(0.14), p.Ok
	case BadgeWarning:
		return p.Warning, p.Warning.Alpha(0.16), p.Warning
	case BadgeDanger:
		return p.Danger, p.Danger.Alpha(0.14), p.Danger
	default:
		return p.InkFaint, p.Elevated, p.InkMuted
	}
}

// MarkNumber 渲染圆形强调色序号标（对齐 Electron MarkNumber：16px 实心强调色圆底 + 白字等宽数字）。
func MarkNumber(n int) ui.Element {
	r := theme.Reader()
	return ui.Box().Style(
		s.Height(16), s.MinWidth(16), s.Padding(0, 4), s.Radius(8),
		s.Background(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Accent })),
		s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
	).Children(func() {
		ui.Text(strconv.Itoa(n)).Style(
			s.FontSize(theme.FontMicro),
			s.FontWeight(theme.WeightSemibold),
			s.FontFeatures("tnum"),
			s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.OnAccent })),
			s.SingleLine(true),
		)
	})
}
