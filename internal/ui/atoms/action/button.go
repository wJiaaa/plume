// button.go 提供全应用统一的动作按钮原语（扁平克制：无渐变、无彩色阴影、九档语义色 × 五档尺寸）。
package action

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/ui/tokens/theme"
)

// ButtonTone 定义按钮的视觉强弱层级（一个操作区域建议至多放置一个 Primary）。
type ButtonTone uint8

const (
	ToneOutline       ButtonTone = iota // 透明底 + Line 描边 + Ink 字
	ToneCard                            // Card 底 + LineFloat/LineSoft 描边
	ToneSoft                            // Card 浅底 + Ink 字（无描边，对齐 Electron button.variant.soft）
	ToneSecondary                       // CardHover 底 + Ink 字（弹窗次操作钮）
	TonePrimary                         // Ink 实底 + Shell 字（主操作钮）
	ToneAccent                          // Accent 实底 + 白字（插件或特定强调动作）
	ToneDanger                          // Danger 实底 + 白字（不可逆危险主操作）
	ToneDangerOutline                   // 透明底 + Line→Danger 描边 + Danger 字
	ToneGhost                           // 透明底 + Icon→Ink（无框轻操作）
)

// ButtonSize 定义按钮五档高度刻度。
type ButtonSize uint8

const (
	SizeMD ButtonSize = iota // 28px（默认：设置与面板常规按钮）
	SizeXS                   // 22px，RSM（内联紧凑小按钮）
	SizeSM                   // 24px，RSM（行内小操作钮）
	SizeLG                   // 30px（审批条与提交按钮）
	SizeXL                   // 34px（弹窗底部动作按钮）
)

// ButtonSpec 描述文字或图标+文字动作按钮的外观、状态与点击回调。
type ButtonSpec struct {
	Key          string
	Label        string
	Tooltip      string
	Icon         *ui.SVG
	TrailingIcon *ui.SVG
	IconSize     float32
	Tone         ButtonTone
	Size         ButtonSize
	FontWeight   s.Weight
	MaxWidth     float32
	Keycaps      []string
	Pill         bool // 为真时采用全局 RPill 全胶囊圆角（对齐审批/对话框主次胶囊按钮规范）
	Disabled     bool
	OnClick      func()
}

type buttonColors struct {
	bg, hoverBg, pressBg             s.Color
	fg, hoverFg, pressFg, disabledFg s.Color
	border, hoverBorder, pressBorder s.Color
	hasBorder                        bool
}

func resolveButtonColors(p theme.Palette, spec ButtonSpec) buttonColors {
	switch spec.Tone {
	case TonePrimary:
		return buttonColors{
			bg:      p.Ink,
			hoverBg: p.Ink.Mix(p.Shell, 0.16),
			pressBg: p.Ink.Mix(p.Shell, 0.26),
			fg:      p.Shell,
		}
	case ToneAccent:
		return buttonColors{
			bg:      p.Accent,
			hoverBg: p.Accent.Mix(s.RGB(0, 0, 0), 0.10),
			pressBg: p.Accent.Mix(s.RGB(0, 0, 0), 0.20),
			fg:      s.RGB(255, 255, 255),
		}
	case ToneDanger:
		return buttonColors{
			bg:      p.Danger,
			hoverBg: p.Danger.Mix(s.RGB(0, 0, 0), 0.12),
			pressBg: p.Danger.Mix(s.RGB(0, 0, 0), 0.22),
			fg:      s.RGB(255, 255, 255),
		}
	case ToneSoft:
		return buttonColors{
			bg:      p.Card,
			hoverBg: p.CardHover,
			pressBg: p.Elevated,
			fg:      p.Ink,
		}
	case ToneSecondary:
		return buttonColors{
			bg:      p.CardHover,
			hoverBg: p.Elevated,
			pressBg: p.Ink.Alpha(theme.Lerp(0.16, 0.22, p.DarkMix)),
			fg:      p.Ink,
		}
	case ToneCard:
		border := p.LineFloat
		fg := p.Ink
		if spec.Size == SizeXS {
			border = p.LineSoft
			fg = p.InkMuted
		}
		return buttonColors{
			hasBorder:  true,
			bg:         p.Card,
			hoverBg:    p.CardHover,
			pressBg:    p.CardHover,
			fg:         fg,
			hoverFg:    p.Ink,
			pressFg:    p.Ink,
			disabledFg: p.InkFaint,
			border:     border,
		}
	case ToneDangerOutline:
		return buttonColors{
			hasBorder:   true,
			bg:          s.Transparent,
			hoverBg:     p.Danger.Alpha(0.10),
			pressBg:     p.Danger.Alpha(0.15),
			fg:          p.Danger,
			border:      p.Line,
			hoverBorder: p.Danger.Alpha(0.50),
			pressBorder: p.Danger.Alpha(0.50),
		}
	case ToneGhost:
		return buttonColors{
			bg:      s.Transparent,
			hoverBg: p.CardHover,
			pressBg: p.Elevated,
			fg:      p.Icon,
			hoverFg: p.Ink,
			pressFg: p.Ink,
		}
	default: // ToneOutline
		return buttonColors{
			hasBorder: true,
			bg:        s.Transparent,
			hoverBg:   p.CardHover,
			pressBg:   p.Elevated,
			fg:        p.Ink,
			border:    p.Line,
		}
	}
}

func buttonMetrics(p theme.Palette, spec ButtonSpec) (h, padX, fontSize, radius, gap, iconSize float32, weight s.Weight) {
	defaultWeight := theme.WeightRegular
	switch spec.Size {
	case SizeXS:
		h, padX, fontSize, radius, gap, iconSize = theme.HeightXS, theme.Space8, theme.FontLabel, p.RSM, theme.Space4, 12
	case SizeSM:
		h, padX, fontSize, radius, gap, iconSize = theme.HeightSM, theme.Space8, theme.FontLabel, p.RSM, theme.Space4, 12
	case SizeLG:
		h, padX, fontSize, radius, gap, iconSize = theme.HeightDefault, theme.Space12, theme.FontControl, p.RBtn, 5, 14
		defaultWeight = theme.WeightMedium
	case SizeXL:
		h, padX, fontSize, radius, gap, iconSize = theme.HeightLG, theme.Space16, theme.FontTitle, p.RBtn, theme.Space6, 14
		defaultWeight = theme.WeightMedium
	default: // SizeMD
		h, padX, fontSize, radius, gap, iconSize = theme.HeightMD, theme.Space10, theme.FontSmall, p.RBtn, theme.Space6, 13.5
		if spec.Tone == ToneCard {
			padX = theme.Space12
			defaultWeight = theme.WeightMedium
		}
	}
	if spec.IconSize > 0 {
		iconSize = spec.IconSize
	}
	weight = spec.FontWeight
	if weight == 0 {
		weight = defaultWeight
	}
	if spec.Pill {
		radius = p.RPill
		switch spec.Size {
		case SizeXS, SizeSM:
			padX = max(padX, theme.Space10)
		case SizeMD:
			padX = max(padX, theme.Space12)
		case SizeLG:
			padX = max(padX, 14)
		default:
			padX = max(padX, theme.Space16)
		}
	}
	return
}

// Button 渲染统一尺寸节奏、悬停/按下反馈与禁用态的扁平动作按钮。
func Button(p theme.Palette, spec ButtonSpec) ui.Element {
	h, padX, fontSize, radius, gap, iconSize, weight := buttonMetrics(p, spec)
	col := resolveButtonColors(p, spec)

	attrs := make([]s.Attr, 0, 16)
	attrs = append(attrs,
		s.Height(h),
		s.Padding(0, padX),
		s.Radius(radius),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Background(col.bg),
		s.TextColor(col.fg),
	)
	if col.hasBorder {
		attrs = append(attrs, s.BorderWidth(1), s.BorderColor(col.border))
	}
	if spec.MaxWidth > 0 {
		attrs = append(attrs, s.MaxWidth(spec.MaxWidth), s.Shrink(1), s.MinWidth(0), s.Overflow(s.Clip))
	}
	if !spec.Disabled {
		attrs = append(attrs, s.Cursor(s.CursorPointer))
		hoverAttrs := make([]s.Attr, 0, 3)
		if col.hoverBg.IsSet() {
			hoverAttrs = append(hoverAttrs, s.Background(col.hoverBg))
		}
		if col.hoverFg.IsSet() {
			hoverAttrs = append(hoverAttrs, s.TextColor(col.hoverFg))
		}
		if col.hoverBorder.IsSet() {
			hoverAttrs = append(hoverAttrs, s.BorderColor(col.hoverBorder))
		}
		if len(hoverAttrs) > 0 {
			attrs = append(attrs, s.Hover(hoverAttrs...))
		}

		pressAttrs := make([]s.Attr, 0, 4)
		if col.pressBg.IsSet() {
			pressAttrs = append(pressAttrs, s.Background(col.pressBg))
		}
		if col.pressFg.IsSet() {
			pressAttrs = append(pressAttrs, s.TextColor(col.pressFg))
		}
		if col.pressBorder.IsSet() {
			pressAttrs = append(pressAttrs, s.BorderColor(col.pressBorder))
		}
		if !p.Reduced {
			pressAttrs = append(pressAttrs, s.Scale(theme.PressScaleDown))
		}
		if len(pressAttrs) > 0 {
			attrs = append(attrs, s.Pressed(pressAttrs...))
		}

		if p.Reduced {
			attrs = append(attrs, theme.HoverAttr(p.Animating))
		} else {
			attrs = append(attrs, theme.HoverWithAttr(motion.ButtonTransitionSpec(), p.Animating))
		}
	} else {
		disAttrs := []s.Attr{s.Opacity(0.42)}
		if col.disabledFg.IsSet() {
			disAttrs = append(disAttrs, s.TextColor(col.disabledFg))
		}
		attrs = append(attrs, s.Disabled(disAttrs...), theme.HoverAttr(p.Animating))
	}

	btn := ui.ButtonBase().Key(spec.Key).Style(attrs...).Label(spec.Label).Disabled(spec.Disabled)
	if !spec.Disabled {
		btn.Group()
	}
	if spec.Tooltip != "" {
		btn.Tooltip(spec.Tooltip)
	}

	lblAttrs := []s.Attr{s.FontSize(fontSize), s.FontWeight(weight), s.SingleLine(true)}
	if spec.MaxWidth > 0 {
		lblAttrs = append(lblAttrs, s.Shrink(1), s.MinWidth(0))
	}

	btn.Children(func() {
		if spec.Icon != nil || spec.TrailingIcon != nil || len(spec.Keycaps) > 0 {
			rowAttrs := []s.Attr{s.Align(s.Center), s.Gap(gap)}
			if spec.MaxWidth > 0 {
				rowAttrs = append(rowAttrs, s.Shrink(1), s.MinWidth(0))
			}
			ui.Row().Style(rowAttrs...).Children(func() {
				if spec.Icon != nil {
					iconKey := spec.Key
					if iconKey == "" {
						iconKey = spec.Label
					}
					AnimatedIconGroup(iconKey+"-ico", spec.Icon, iconSize, s.Color{}, p.Reduced || spec.Disabled)
				}
				ui.Text(spec.Label).Style(lblAttrs...)
				if spec.TrailingIcon != nil {
					trailSize := max(float32(11), iconSize-1)
					ui.Icon(spec.TrailingIcon).Style(s.Width(trailSize), s.Height(trailSize), s.Opacity(0.84), s.NoShrink(true))
				}
				if len(spec.Keycaps) > 0 {
					keycapBorder := col.fg.Alpha(0.30)
					ui.Row().Style(s.Align(s.Center), s.Gap(3), s.Margin(0, 0, 0, 2), s.NoShrink(true)).Children(func() {
						for _, k := range spec.Keycaps {
							ui.Box().Style(
								s.Height(18), s.MinWidth(18), s.Padding(0, 4),
								s.Radius(p.RSM), s.BorderWidth(1), s.BorderColor(keycapBorder),
								s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
							).Children(func() {
								ui.Text(k).Style(s.FontSize(theme.FontLabel), s.Opacity(0.70), s.SingleLine(true))
							})
						}
					})
				}
			})
			return
		}
		ui.Text(spec.Label).Style(lblAttrs...)
	})
	if !spec.Disabled && spec.OnClick != nil {
		btn.OnClick(spec.OnClick)
	}
	return btn
}
