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
	Tone     BadgeTone
	Dot      bool // true：Satin 克制风格（中性底 + 6px 语义彩点）；false：柔和低饱和语义浅底
	Outlined bool
	FontSize float32
}

// Badge 渲染语义状态标签或轻量徽章。
func Badge(p theme.Palette, spec BadgeSpec) ui.Element {
	fontSize := spec.FontSize
	if fontSize <= 0 {
		fontSize = theme.FontLabel
	}
	dotCol, softBg, softFg := badgeColors(p, spec.Tone)

	bg := softBg
	fg := softFg
	if spec.Dot {
		bg = p.Elevated
		fg = p.Ink
		if spec.Tone == BadgeNeutral {
			fg = p.InkMuted
		}
	}

	attrs := []s.Attr{
		s.NoShrink(true),
		s.Padding(theme.Space2, theme.Space8),
		s.Gap(theme.Space6),
		s.Radius(p.RSM),
		s.Background(bg),
		s.Align(s.Center),
	}
	if spec.Outlined {
		attrs = append(attrs, s.BorderWidth(1), s.BorderColor(p.LineSoft))
	}
	el := ui.Row()
	if spec.Key != "" {
		el.Key(spec.Key)
	}
	el.Style(attrs...).Children(func() {
		if spec.Dot {
			ui.Box().Style(s.Width(6), s.Height(6), s.Radius(3), s.Background(dotCol), s.NoShrink(true))
		}
		ui.Text(spec.Text).Style(
			s.FontSize(fontSize),
			s.FontWeight(theme.WeightMedium),
			s.TextColor(fg),
			s.SingleLine(true),
		)
	})
	return el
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
func MarkNumber(p theme.Palette, n int) ui.Element {
	return ui.Box().Style(
		s.Height(16), s.MinWidth(16), s.Padding(0, 4), s.Radius(8),
		s.Background(p.Accent), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
	).Children(func() {
		ui.Text(strconv.Itoa(n)).Style(
			s.FontSize(theme.FontMicro),
			s.FontWeight(theme.WeightSemibold),
			s.FontFeatures("tnum"),
			s.TextColor(p.OnAccent),
			s.SingleLine(true),
		)
	})
}
