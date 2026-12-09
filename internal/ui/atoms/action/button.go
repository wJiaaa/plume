// button.go 提供全应用统一的动作按钮原语（扁平克制：无渐变、无彩色阴影、九档语义色 × 五档尺寸）。
package action

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/motion"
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
	LabelFunc    func() string // 可选响应式按钮文案，非空时优先于 Label
	Tooltip      string
	TooltipFunc  func() string // 可选响应式提示文案，非空时优先于 Tooltip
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
	DisabledFunc func() bool // 可选响应式禁用态读取器，避免调用方用 ui.DynamicOn 包裹整枚按钮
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

type buttonSizeMetrics struct {
	h, padX, fontSize, radius, gap, iconSize float32
	weight                                   s.Weight
}

func resolveButtonSizeMetrics(p theme.Palette, spec ButtonSpec) buttonSizeMetrics {
	switch spec.Size {
	case SizeXS:
		return buttonSizeMetrics{
			h: theme.HeightXS, padX: theme.Space8, fontSize: theme.FontLabel,
			radius: p.RSM, gap: theme.Space4, iconSize: 12, weight: theme.WeightRegular,
		}
	case SizeSM:
		return buttonSizeMetrics{
			h: theme.HeightSM, padX: theme.Space8, fontSize: theme.FontLabel,
			radius: p.RSM, gap: theme.Space4, iconSize: 12, weight: theme.WeightRegular,
		}
	case SizeLG:
		return buttonSizeMetrics{
			h: theme.HeightDefault, padX: theme.Space12, fontSize: theme.FontControl,
			radius: p.RBtn, gap: 5, iconSize: 14, weight: theme.WeightMedium,
		}
	case SizeXL:
		return buttonSizeMetrics{
			h: theme.HeightLG, padX: theme.Space16, fontSize: theme.FontTitle,
			radius: p.RBtn, gap: theme.Space6, iconSize: 14, weight: theme.WeightMedium,
		}
	default: // SizeMD
		m := buttonSizeMetrics{
			h: theme.HeightMD, padX: theme.Space10, fontSize: theme.FontSmall,
			radius: p.RBtn, gap: theme.Space6, iconSize: 13.5, weight: theme.WeightRegular,
		}
		if spec.Tone == ToneCard {
			m.padX = theme.Space12
			m.weight = theme.WeightMedium
		}
		return m
	}
}

func buttonMetrics(p theme.Palette, spec ButtonSpec) (h, padX, fontSize, radius, gap, iconSize float32, weight s.Weight) {
	m := resolveButtonSizeMetrics(p, spec)
	h = m.h
	padX = m.padX
	fontSize = m.fontSize
	radius = m.radius
	gap = m.gap
	iconSize = m.iconSize
	defaultWeight := m.weight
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

func buttonThemeAttr(p theme.Palette, spec ButtonSpec, reduced, hasDynamicDisabled bool) s.Attr {
	_, _, _, radius, _, _, _ := buttonMetrics(p, spec)
	col := resolveButtonColors(p, spec)

	attrs := make([]s.Attr, 0, 10)
	attrs = append(attrs,
		s.Radius(radius),
		s.Background(col.bg),
		s.TextColor(col.fg),
	)
	if col.hasBorder {
		attrs = append(attrs, s.BorderWidth(1), s.BorderColor(col.border))
	}

	interactive := !spec.Disabled || hasDynamicDisabled
	if interactive {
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
		if !reduced {
			pressAttrs = append(pressAttrs, s.Scale(theme.PressScaleDown))
		}
		if len(pressAttrs) > 0 {
			attrs = append(attrs, s.Pressed(pressAttrs...))
		}

		if reduced {
			attrs = append(attrs, theme.HoverAttr(p.Animating))
		} else {
			attrs = append(attrs, theme.HoverWithAttr(motion.ButtonTransitionSpec(), p.Animating))
		}
	}

	if spec.Disabled || hasDynamicDisabled {
		disAttrs := []s.Attr{s.Opacity(0.42), s.Cursor(s.CursorDefault)}
		if col.disabledFg.IsSet() {
			disAttrs = append(disAttrs, s.TextColor(col.disabledFg))
		}
		attrs = append(attrs, s.Disabled(disAttrs...))
		if !interactive {
			attrs = append(attrs, theme.HoverAttr(p.Animating))
		}
	}
	return s.Of(attrs...)
}

// Button 渲染统一尺寸节奏、悬停/按下反馈与禁用态的扁平动作按钮。
func Button(spec ButtonSpec) ui.Element {
	r := theme.Reader()
	initP := r.Peek()
	h, padX, fontSize, _, gap, iconSize, weight := buttonMetrics(initP, spec)
	hasDynDisabled := spec.DisabledFunc != nil
	isDisabled := func() bool {
		if spec.Disabled {
			return true
		}
		return spec.DisabledFunc != nil && spec.DisabledFunc()
	}

	attrs := make([]s.Attr, 0, 8)
	attrs = append(attrs,
		s.Height(h),
		s.Padding(0, padX),
		s.Align(s.Center),
		s.Justify(s.Center),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			return buttonThemeAttr(cur, spec, cur.Reduced, hasDynDisabled)
		}),
	)
	if spec.MaxWidth > 0 {
		attrs = append(attrs, s.MaxWidth(spec.MaxWidth), s.Shrink(1), s.MinWidth(0), s.Overflow(s.Clip))
	}

	btn := ui.ButtonBase().Key(spec.Key).Style(attrs...)
	if spec.LabelFunc != nil {
		btn.Label(spec.LabelFunc)
	} else {
		btn.Label(spec.Label)
	}
	if hasDynDisabled {
		btn.Disabled(isDisabled)
	} else {
		btn.Disabled(spec.Disabled)
	}
	if !spec.Disabled || hasDynDisabled {
		btn.Group()
	}
	if spec.TooltipFunc != nil {
		btn.Tooltip(spec.TooltipFunc)
	} else if spec.Tooltip != "" {
		btn.Tooltip(spec.Tooltip)
	}

	lblAttrs := []s.Attr{s.FontSize(fontSize), s.FontWeight(weight), s.SingleLine(true)}
	if spec.MaxWidth > 0 {
		lblAttrs = append(lblAttrs, s.Shrink(1), s.MinWidth(0))
	}
	renderLabel := func() {
		if spec.LabelFunc != nil {
			ui.Text(spec.LabelFunc).Style(lblAttrs...)
			return
		}
		ui.Text(spec.Label).Style(lblAttrs...)
	}

	btn.Children(func() {
		if spec.Icon != nil || spec.TrailingIcon != nil || len(spec.Keycaps) > 0 {
			rowAttrs := []s.Attr{s.Align(s.Center), s.Gap(gap)}
			if spec.MaxWidth > 0 {
				rowAttrs = append(rowAttrs, s.Shrink(1), s.MinWidth(0))
			}
			ui.Row().Style(rowAttrs...).Children(func() {
				if spec.Icon != nil {
					if spec.Disabled {
						ui.Icon(spec.Icon).Style(s.Width(iconSize), s.Height(iconSize), s.NoShrink(true))
					} else {
						iconKey := spec.Key
						if iconKey == "" {
							iconKey = spec.Label
						}
						AnimatedIconGroup(iconKey+"-ico", spec.Icon, iconSize, s.Color{})
					}
				}
				renderLabel()
				if spec.TrailingIcon != nil {
					trailSize := max(float32(11), iconSize-1)
					ui.Icon(spec.TrailingIcon).Style(s.Width(trailSize), s.Height(trailSize), s.Opacity(0.84), s.NoShrink(true))
				}
				if len(spec.Keycaps) > 0 {
					ui.Row().Style(s.Align(s.Center), s.Gap(3), s.Margin(0, 0, 0, 2), s.NoShrink(true)).Children(func() {
						for _, k := range spec.Keycaps {
							ui.Box().Style(
								s.Height(18), s.MinWidth(18), s.Padding(0, 4),
								s.BorderWidth(1),
								theme.StyleOf(r, func(cur theme.Palette) s.Attr {
									return s.Of(s.Radius(cur.RSM), s.BorderColor(resolveButtonColors(cur, spec).fg.Alpha(0.30)))
								}),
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
		renderLabel()
	})
	if spec.OnClick != nil && (!spec.Disabled || hasDynDisabled) {
		btn.OnClick(func() {
			if hasDynDisabled && ui.Untrack(isDisabled) {
				return
			}
			spec.OnClick()
		})
	}
	return btn
}
