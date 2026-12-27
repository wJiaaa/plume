// button.go 提供全应用统一的动作按钮原语（组合 primitive.ClickableBox，扁平克制：无渐变、无彩色阴影、九档语义色 × 五档尺寸）。
package action

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/primitive"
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
	Label        func() string // 按钮文案读取器（nil 视为空串；支持静态闭包或响应式信号/语言绑定）
	Tooltip      func() string // 可选悬停提示文案读取器（nil 时不挂载 Tooltip）
	Icon         *ui.SVG
	TrailingIcon *ui.SVG
	IconSize     float32
	Tone         ButtonTone
	Size         ButtonSize
	FontWeight   s.Weight
	MaxWidth     float32
	Keycaps      []string
	Pill         bool        // 为真时采用全局 RPill 全胶囊圆角（对齐审批/对话框主次胶囊按钮规范）
	Disabled     func() bool // 可选禁用态读取器（nil 表示始终可交互）
	Expanded     func() bool // 可选展开态读取器（作为浮层锚点时自动关闭按压缩放，防菜单抖动）
	HasExpanded  bool        // 为 true 时声明为浮层/菜单锚点按钮（禁用按压缩放）
	OnClick      func()
}

type buttonSizeMetrics struct {
	h, padX, fontSize, gap, iconSize float32
	radius                           primitive.RadiusToken
	weight                           s.Weight
}

func resolveButtonSizeMetrics(spec ButtonSpec) buttonSizeMetrics {
	switch spec.Size {
	case SizeXS:
		return buttonSizeMetrics{
			h: theme.HeightXS, padX: theme.Space8, fontSize: theme.FontLabel,
			radius: primitive.RadiusSM, gap: theme.Space4, iconSize: 12, weight: theme.WeightRegular,
		}
	case SizeSM:
		return buttonSizeMetrics{
			h: theme.HeightSM, padX: theme.Space8, fontSize: theme.FontLabel,
			radius: primitive.RadiusSM, gap: theme.Space4, iconSize: 12, weight: theme.WeightRegular,
		}
	case SizeLG:
		return buttonSizeMetrics{
			h: theme.HeightDefault, padX: theme.Space12, fontSize: theme.FontControl,
			radius: primitive.RadiusBtn, gap: 5, iconSize: 14, weight: theme.WeightMedium,
		}
	case SizeXL:
		return buttonSizeMetrics{
			h: theme.HeightLG, padX: theme.Space16, fontSize: theme.FontTitle,
			radius: primitive.RadiusBtn, gap: theme.Space6, iconSize: 14, weight: theme.WeightMedium,
		}
	default: // SizeMD
		m := buttonSizeMetrics{
			h: theme.HeightMD, padX: theme.Space10, fontSize: theme.FontSmall,
			radius: primitive.RadiusBtn, gap: theme.Space6, iconSize: 13.5, weight: theme.WeightRegular,
		}
		if spec.Tone == ToneCard {
			m.padX = theme.Space12
			m.weight = theme.WeightMedium
		}
		return m
	}
}

func mapButtonBoxTone(t ButtonTone) primitive.BoxTone {
	switch t {
	case TonePrimary:
		return primitive.TonePrimary
	case ToneAccent:
		return primitive.ToneAccent
	case ToneDanger:
		return primitive.ToneDanger
	case ToneSoft:
		return primitive.ToneSoft
	case ToneSecondary:
		return primitive.ToneSecondary
	case ToneCard:
		return primitive.ToneCard
	case ToneDangerOutline:
		return primitive.ToneDangerOutline
	case ToneGhost:
		return primitive.ToneSubtle
	default:
		return primitive.ToneOutline
	}
}

// Button 渲染统一尺寸节奏、悬停/按下微缩反馈与禁用态的扁平动作按钮，底层复用 primitive.ClickableBox。
func Button(spec ButtonSpec) ui.Element {
	m := resolveButtonSizeMetrics(spec)
	if spec.IconSize > 0 {
		m.iconSize = spec.IconSize
	}
	weight := spec.FontWeight
	if weight == 0 {
		weight = m.weight
	}
	radTok, padX := m.radius, m.padX
	if spec.Pill {
		radTok = primitive.RadiusPill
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

	var extra, surfaceExtra []s.Attr
	if spec.MaxWidth > 0 {
		extra = append(extra, s.Shrink(1))
		surfaceExtra = append(surfaceExtra, s.Overflow(s.Clip))
	}
	if spec.Disabled != nil {
		extra = append(extra, s.Disabled(s.Opacity(0.42)))
	}

	labelFn := spec.Label
	if labelFn == nil {
		labelFn = func() string { return "" }
	}
	lblAttrs := []s.Attr{
		s.FontSize(m.fontSize),
		s.FontWeight(weight),
		s.TextBoxTrim(s.TrimBoth),
		s.TextBoxEdge(s.EdgeIdeographic),
		s.SingleLine(true),
	}
	if spec.MaxWidth > 0 {
		lblAttrs = append(lblAttrs, s.Shrink(1), s.MinWidth(0))
	}
	boxTone := mapButtonBoxTone(spec.Tone)

	// 展开/浮层锚点（HasExpanded/Expanded）由底层 ClickableBox 自动拆分为外层静止锚点壳 + 内层弹性按压层。
	return primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key:          spec.Key,
		Label:        labelFn,
		Tooltip:      spec.Tooltip,
		Tone:         boxTone,
		Radius:       radTok,
		Height:       m.h,
		MaxWidth:     spec.MaxWidth,
		Padding:      s.Padding(0, padX),
		Justify:      s.Center,
		PressScale:   theme.PressScaleDown,
		Disabled:     spec.Disabled,
		Expanded:     spec.Expanded,
		HasExpanded:  spec.HasExpanded,
		ExtraStyle:   extra,
		SurfaceStyle: surfaceExtra,
		OnClick:      spec.OnClick,
		Children: func(st primitive.InteractiveState) {
			if spec.Icon == nil && spec.TrailingIcon == nil && len(spec.Keycaps) == 0 {
				ui.Text(labelFn).Style(lblAttrs...)
				return
			}
			rowAttrs := []s.Attr{s.Align(s.Center), s.Gap(m.gap)}
			if spec.MaxWidth > 0 {
				rowAttrs = append(rowAttrs, s.Shrink(1), s.MinWidth(0))
			}
			ui.Row().Style(rowAttrs...).Children(func() {
				if spec.Icon != nil {
					iconKey := spec.Key
					if iconKey == "" && spec.Label != nil {
						iconKey = ui.Untrack(spec.Label)
					}
					AnimatedIconGroup(iconKey+"-ico", spec.Icon, m.iconSize, s.Color{})
				}
				ui.Text(labelFn).Style(lblAttrs...)
				if spec.TrailingIcon != nil {
					trailSize := max(float32(11), m.iconSize-1)
					ui.Icon(spec.TrailingIcon).Style(s.Width(trailSize), s.Height(trailSize), s.Opacity(0.84), s.NoShrink(true))
				}
				if len(spec.Keycaps) > 0 {
					renderButtonKeycaps(st.Palette, boxTone, spec.Keycaps)
				}
			})
		},
	})
}

func renderButtonKeycaps(r ui.Reader[theme.Palette], tone primitive.BoxTone, keycaps []string) {
	ui.Row().Style(s.Align(s.Center), s.Gap(3), s.Margin(0, 0, 0, 2), s.NoShrink(true)).Children(func() {
		for _, k := range keycaps {
			ui.Box().Style(
				s.Height(18), s.MinWidth(18), s.Padding(0, 4),
				s.BorderWidth(1),
				theme.StyleOf(r, func(cur theme.Palette) s.Attr {
					col := primitive.ResolveBoxColors(cur, tone, false, false, false)
					return s.Of(s.Radius(cur.RSM), s.BorderColor(col.Fg.Alpha(0.30)))
				}),
				s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
			).Children(func() {
				ui.Text(k).Style(
					s.FontSize(theme.FontLabel),
					s.Opacity(0.70),
					s.TextBoxTrim(s.TrimBoth),
					s.TextBoxEdge(s.EdgeCap, s.EdgeAlphabetic),
					s.SingleLine(true),
				)
			})
		}
	})
}
