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
	Text     func() string // 徽标文案读取器（nil 视为空串）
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
			s.TextBoxTrim(s.TrimBoth),
			s.TextBoxEdge(s.EdgeIdeographic),
			s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color {
				_, _, fg := badgeResolvedColors(cur, spec)
				return fg
			})),
			s.SingleLine(true),
		}
		if spec.Text != nil {
			ui.Text(spec.Text).Style(txtAttrs...)
		} else {
			ui.Text("").Style(txtAttrs...)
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
			s.TextBoxTrim(s.TrimBoth),
			s.TextBoxEdge(s.EdgeCap, s.EdgeAlphabetic),
			s.TextColor(s.Palette.AccentText),
			s.SingleLine(true),
		)
	})
}

// ThemedImageSpec 描述支持明暗主题连续交叉淡入淡出的多色图像（SVG/Bitmap）外观。
type ThemedImageSpec struct {
	Key   string
	Light ui.ImageSource
	Dark  ui.ImageSource // 为 nil 或与 Light 相同时退化为单层渲染
	Size  float32        // > 0 时按固定宽高渲染；<= 0 时撑满父容器（Width/Height Fill）
	Fit   ui.Fit         // 零值默认 ui.Contain
}

// ThemedImage 渲染随 DarkMix 连续交叉淡入淡出的明暗双图（零重建，保留 SVG 原生多色不染色）。
func ThemedImage(spec ThemedImageSpec) ui.Element {
	light := nonNilImageSource(spec.Light)
	dark := nonNilImageSource(spec.Dark)
	if light == nil && dark == nil {
		return ui.Element{}
	}
	sizeAttrs := []s.Attr{s.NoShrink(true)}
	if spec.Size > 0 {
		sizeAttrs = append(sizeAttrs, s.Width(spec.Size), s.Height(spec.Size))
	} else {
		sizeAttrs = append(sizeAttrs, s.Width(s.Fill), s.Height(s.Fill))
	}
	if dark == nil || light == nil || dark == light {
		src := light
		if src == nil {
			src = dark
		}
		img := newThemedImageEl(src).Fit(spec.Fit).Style(sizeAttrs...)
		if spec.Key != "" {
			img.Key(spec.Key)
		}
		return img
	}

	r := theme.Reader()
	box := ui.Box().Style(sizeAttrs...)
	if spec.Key != "" {
		box.Key(spec.Key)
	}
	box.Children(func() {
		lightImg := newThemedImageEl(light).Fit(spec.Fit).Style(
			s.Position(s.Absolute), s.Width(s.Fill), s.Height(s.Fill),
			ui.LiveOpacity(func() float32 { return 1 - r.Get().DarkMix }),
		)
		darkImg := newThemedImageEl(dark).Fit(spec.Fit).Style(
			s.Position(s.Absolute), s.Width(s.Fill), s.Height(s.Fill),
			ui.LiveOpacity(func() float32 { return r.Get().DarkMix }),
		)
		if spec.Key != "" {
			lightImg.Key(spec.Key + "-light")
			darkImg.Key(spec.Key + "-dark")
		}
	})
	return box
}

func newThemedImageEl(src ui.ImageSource) *ui.ImageElement {
	switch v := src.(type) {
	case *ui.SVG:
		return ui.Image(v)
	case *ui.Bitmap:
		return ui.Image(v)
	default:
		return ui.Image(func() ui.ImageSource { return src })
	}
}

// nonNilImageSource 剥离具类型 nil 指针（如 (*ui.SVG)(nil)），避免调用方直接赋值结构体字段时误走双层路径。
func nonNilImageSource(src ui.ImageSource) ui.ImageSource {
	switch v := src.(type) {
	case nil:
		return nil
	case *ui.SVG:
		if v == nil {
			return nil
		}
	case *ui.Bitmap:
		if v == nil {
			return nil
		}
	}
	return src
}
