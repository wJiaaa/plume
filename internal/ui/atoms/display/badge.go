// badge.go 提供克制语义徽标与状态标签（遵循 Satin 原则：默认中性浅底 + 6px 语义彩点，杜绝刺眼大彩块）。
package display

import (
	"strconv"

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
func Badge(c *ui.Context, p theme.Palette, spec BadgeSpec) ui.Element {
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

	var el ui.Element
	if spec.Key != "" {
		el = ui.Row(c.Key(spec.Key))
	} else {
		el = ui.Row(c)
	}
	el.Shrink(0).Padding(theme.Space2, theme.Space8).Gap(theme.Space6).
		Radius(p.RSM).Background(bg).AlignItems(ui.Center)
	if spec.Outlined {
		el.Border(1, p.LineSoft)
	}
	el.Children(func() {
		if spec.Dot {
			ui.Box(c).Size(6, 6).Radius(3).Background(dotCol).Shrink(0)
		}
		ui.Text(c, spec.Text).FontSize(fontSize).FontWeight(theme.WeightMedium).TextColor(fg).SingleLine()
	})
	return el
}

func badgeColors(p theme.Palette, tone BadgeTone) (dot, bg, fg ui.Color) {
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
func MarkNumber(c *ui.Context, p theme.Palette, n int) ui.Element {
	return ui.Box(c).Height(16).MinWidth(16).Padding(0, 4).Radius(8).
		Background(p.Accent).Center().Shrink(0).Children(func() {
		ui.Text(c, strconv.Itoa(n)).FontSize(theme.FontMicro).FontWeight(theme.WeightSemibold).
			FontFeatures("tnum").TextColor(p.OnAccent).SingleLine()
	})
}
