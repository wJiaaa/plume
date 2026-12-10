// surface.go 提供容器表面原子 Surface，统一承载背景层级、描边语义、圆角阶梯、阴影与可选毛玻璃背景。
package primitive

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

// SurfaceTone 定义容器表面的背景语义层级。
type SurfaceTone uint8

const (
	SurfaceTransparent SurfaceTone = iota // 透明表面
	SurfaceCard                           // 内嵌常规卡片底（Card）
	SurfaceFloat                          // 浮层/菜单/弹窗表面（Float）
	SurfaceElevated                       // 强调或抬升表面（Elevated）
	SurfaceNotice                         // 内联轻量提示条（Card + 极轻层次）
	SurfaceGlass                          // 半透明毛玻璃表面（Float/Shell 配合 BackdropBlur）
)

// BorderTone 定义容器边框语义级别。
type BorderTone uint8

const (
	BorderNone BorderTone = iota
	BorderSoft
	BorderLine
	BorderFloat
	BorderAccent
	BorderWarning
	BorderDanger
)

// SurfaceShadow 定义表面可选阴影层级（遵循 Satin 原则：普通卡片零阴影，仅浮层与模态弹窗启用）。
type SurfaceShadow uint8

const (
	ShadowNone SurfaceShadow = iota
	ShadowPopover
	ShadowDialog
)

// SurfaceSpec 描述容器表面原子的视觉层级、排版与可选子内容。
type SurfaceSpec struct {
	Key          string
	Tone         SurfaceTone
	Radius       RadiusToken
	CustomRadius float32
	Blur         BlurLevel
	Border       BorderTone
	Shadow       SurfaceShadow
	Padding      s.Attr
	Gap          float32
	Row          bool // true 时以 ui.Row 为主轴，默认 ui.Column
	Width        s.Length
	FillWidth    bool
	Clip         bool // 需要内层裁切时开启；注意外层缩放动效框不得叠加 Clip
	ExtraStyle   []s.Attr
	Ref          *ui.Element
	Children     func()
}

// ResolveSurfaceColors 根据色板解析容器表面的背景色与边框色。
func ResolveSurfaceColors(p theme.Palette, tone SurfaceTone, border BorderTone) (bg, borderCol s.Color, hasBorder bool) {
	switch tone {
	case SurfaceCard:
		bg = p.Card
	case SurfaceFloat:
		bg = p.Float
	case SurfaceElevated:
		bg = p.Elevated
	case SurfaceNotice:
		bg = p.Card.MixOklab(p.CardHover, theme.Lerp(0.28, 0.42, p.DarkMix))
	case SurfaceGlass:
		bg = p.Float.Alpha(theme.Lerp(0.82, 0.78, p.DarkMix))
	default:
		bg = s.Transparent
	}
	switch border {
	case BorderSoft:
		return bg, p.LineSoft, true
	case BorderLine:
		return bg, p.Line, true
	case BorderFloat:
		return bg, p.LineFloat, true
	case BorderAccent:
		return bg, p.Accent.Alpha(theme.Lerp(0.26, 0.36, p.DarkMix)), true
	case BorderWarning:
		return bg, p.Warning.Alpha(theme.Lerp(0.28, 0.38, p.DarkMix)), true
	case BorderDanger:
		return bg, p.Danger.Alpha(theme.Lerp(0.28, 0.38, p.DarkMix)), true
	default:
		return bg, s.Color{}, false
	}
}

// Surface 渲染具备统一背景、描边、圆角、阴影及可选毛玻璃背景虚化的容器原子。
func Surface(spec SurfaceSpec) ui.Element {
	r := theme.Reader()
	attrs := make([]s.Attr, 0, 10)
	if spec.FillWidth {
		attrs = append(attrs, s.Width(s.Fill))
	} else if spec.Width != 0 {
		attrs = append(attrs, s.Width(spec.Width))
	}
	if spec.Gap > 0 {
		attrs = append(attrs, s.Gap(spec.Gap))
	}
	if spec.Clip {
		attrs = append(attrs, s.Overflow(s.Clip))
	}
	attrs = append(attrs, spec.Padding)
	attrs = append(attrs, theme.StyleOf(r, func(cur theme.Palette) s.Attr {
		rad := spec.CustomRadius
		if rad <= 0 {
			rad = ResolveRadius(cur, spec.Radius)
		}
		bg, borderCol, hasBorder := ResolveSurfaceColors(cur, spec.Tone, spec.Border)
		parts := make([]s.Attr, 0, 6)
		parts = append(parts, s.Radius(rad))
		if spec.Blur == BlurNone {
			parts = append(parts, s.Background(bg))
		}
		if hasBorder {
			parts = append(parts, s.BorderWidth(1), s.BorderColor(borderCol))
		}
		switch spec.Shadow {
		case ShadowPopover:
			parts = append(parts, theme.PopoverShadowAttr(cur.DarkMix))
		case ShadowDialog:
			parts = append(parts, theme.DialogShadowAttr(cur.DarkMix))
		}
		return s.Of(parts...)
	}))
	if len(spec.ExtraStyle) > 0 {
		attrs = append(attrs, spec.ExtraStyle...)
	}

	var box ui.Element
	if spec.Row {
		box = ui.Row()
	} else {
		box = ui.Column()
	}
	box.Key(spec.Key).Style(attrs...)
	if spec.Blur != BlurNone {
		AttachBackdropBlur(box, BackdropBlurSpec{
			Level:        spec.Blur,
			Radius:       spec.Radius,
			CustomRadius: spec.CustomRadius,
			Tint: func(p theme.Palette) s.Color {
				bg, _, _ := ResolveSurfaceColors(p, spec.Tone, BorderNone)
				if bg.A == 0 {
					return p.Float.Alpha(theme.Lerp(0.84, 0.78, p.DarkMix))
				}
				return bg
			},
			Fallback: func(p theme.Palette) s.Color {
				return p.Float
			},
		})
	}
	if spec.Ref != nil {
		box.Ref(spec.Ref)
	}
	if spec.Children != nil {
		box.Children(spec.Children)
	}
	return box
}
