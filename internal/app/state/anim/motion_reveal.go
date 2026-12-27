// motion_reveal.go 提供浮动交互卡过渡规格、旋转指示箭头与响应式前景色值读取器。
package anim

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

// ColorValue 约束静态或响应式前景色入参（支持 s.Color 与 func() s.Color）。
type ColorValue interface {
	s.Color | func() s.Color
}

func colorValueReader[C ColorValue](v C) (read func() s.Color, staticVal s.Color, isStatic bool) {
	switch x := any(v).(type) {
	case s.Color:
		return func() s.Color { return x }, x, true
	case func() s.Color:
		if x == nil {
			return func() s.Color { return s.Color{} }, s.Color{}, true
		}
		return x, s.Color{}, false
	default:
		return func() s.Color { return s.Color{} }, s.Color{}, true
	}
}

func textColorAttr[C ColorValue](v C) s.Attr {
	read, staticCol, isStatic := colorValueReader(v)
	if isStatic {
		return s.TextColor(staticCol)
	}
	return s.TextColor(read)
}

func reducedReader(staticReduced bool) func() bool {
	redFn := theme.Reduced()
	return func() bool { return staticReduced || redFn() }
}

// FloatCardTransition 返回输入框上方浮动交互卡（审批/提问/插件询问/计划卡）专属的底部轻浮上入与轻落退场过渡规格；
// reduced 为 true 时以负时长跳过出入场动画实现瞬切，避免 MyGo 零时长退化为 500ms 默认弹簧。
func FloatCardTransition(reduced bool) motion.Spec {
	if reduced {
		return motion.Spec{
			Transition: ui.Transition{
				Animation:    ui.Animation{Duration: -1},
				Opacity:      true,
				Pose:         true,
				ExitDuration: -1,
			},
		}
	}
	return motion.Spec{
		Transition: ui.Transition{
			Animation:    ui.Animation{Duration: PlumeDurationBase, Ease: EasePlumeOut},
			Opacity:      true,
			Pose:         true,
			ExitDuration: 150 * time.Millisecond,
			ExitEase:     motion.EaseIn,
		},
		Enter:    s.Of(s.Y(10), s.Opacity(0)),
		Exit:     s.Of(s.Y(8), s.Opacity(0)),
		HasEnter: true,
		HasExit:  true,
	}
}

// ChevronHoverColor 以 200ms --plume-e-out 平滑过渡折叠箭头在静息与悬停/激活态之间的前景色，
// 主题渐变期与 Epoch 切换时通过 theme.AnimateColorTo 瞬切零回闪。
func ChevronHoverColor[H ui.BoolValue](pal ui.Reader[theme.Palette], hot H, idle, active func(theme.Palette) s.Color) *ui.AnimatedColor {
	readHot, _, _ := motion.BoolValueReader(hot)
	animSpec := ui.Animation{
		Duration:  PlumeDurationBase,
		Ease:      EasePlumeOut,
		NonMotion: true,
	}
	return theme.AnimateColorTo(pal, func() s.Color {
		var p theme.Palette
		if pal != nil {
			p = pal.Get()
		}
		if readHot() {
			return active(p)
		}
		return idle(p)
	}, animSpec)
}

// RotatingChevron 画 0°→90° 旋转的展开/折叠小箭头，统一曲线（200ms --plume-e-out）与基线微调。
func RotatingChevron[V ui.BoolValue, C ColorValue](open V, size float32, col C, offsetY float32, reduced bool) ui.Element {
	readOpen, staticOpen, isStatic := motion.BoolValueReader(open)
	ic := ui.Icon(icons.Chevron).Style(s.Width(size), s.Height(size), textColorAttr(col), s.NoShrink(true))
	if isStatic {
		rot := float32(0)
		if staticOpen {
			rot = 90
		}
		return ic.Style(s.Pose(s.Transform{Y: offsetY, Rotate: rot}))
	}
	rot := theme.AnimateToOrJump(func() float32 {
		if readOpen() {
			return 90
		}
		return 0
	}, ui.Animation{Duration: PlumeDurationBase, Ease: EasePlumeOut}, reducedReader(reduced))
	return ic.Style(ui.LivePose(func() s.Transform {
		return s.Transform{Y: offsetY, Rotate: rot.Get()}
	}))
}

// ToolChevron 对齐旧 Plume tool-group.css .tool-chevron：12px 正中心旋转（240ms --plume-e-out），
// 显隐走 120ms --plume-e-soft（可展开时 0.80 透明度，不可展开时透明占位防行内跳动）。
func ToolChevron[O, S ui.BoolValue, C ColorValue](key string, open O, shown S, col C, reduced bool) ui.Element {
	readOpen, staticOpen, openStatic := motion.BoolValueReader(open)
	readShown, staticShown, shownStatic := motion.BoolValueReader(shown)
	readRed := reducedReader(reduced)
	ic := ui.Icon(icons.Chevron).Key(key).Style(s.Width(12), s.Height(12), textColorAttr(col), s.NoShrink(true))
	if shownStatic {
		alpha := float32(0)
		if staticShown {
			alpha = 0.80
		}
		ic.Style(s.Opacity(alpha))
	} else {
		alphaAnim := theme.AnimateToOrJump(func() float32 {
			if readShown() {
				return 0.80
			}
			return 0
		}, ui.Animation{Duration: plumeDurationQuick, Ease: EasePlumeSoft, NonMotion: true}, readRed)
		ic.Style(ui.LiveOpacity(alphaAnim))
	}
	if openStatic {
		rot := float32(0)
		if staticOpen {
			rot = 90
		}
		return ic.Style(s.Pose(s.Transform{Rotate: rot, OriginX: s.Frac(0.5), OriginY: s.Frac(0.5)}))
	}
	rotAnim := theme.AnimateToOrJump(func() float32 {
		if readOpen() {
			return 90
		}
		return 0
	}, ui.Animation{Duration: 240 * time.Millisecond, Ease: EasePlumeOut}, readRed)
	return ic.Style(ui.LivePose(func() s.Transform {
		return s.Transform{Rotate: rotAnim.Get(), OriginX: s.Frac(0.5), OriginY: s.Frac(0.5)}
	}))
}

// RotatingChevronReveal 画带悬停显隐的 0°→90° 折叠箭头（用于侧栏分组头）。
func RotatingChevronReveal[O, V ui.BoolValue, C ColorValue](open O, visible V, size float32, col C, reduced bool) ui.Element {
	readOpen, staticOpen, openStatic := motion.BoolValueReader(open)
	readVis, staticVis, visStatic := motion.BoolValueReader(visible)
	readRed := reducedReader(reduced)
	ic := ui.Icon(icons.Chevron).Style(s.Width(size), s.Height(size), textColorAttr(col), s.NoShrink(true))
	animSpec := ui.Animation{Duration: motion.DurationSmall, Ease: motion.EaseOutStrong}
	if visStatic {
		ic.Style(s.Opacity(FadeRevealOpacity(staticVis)))
	} else {
		alpha := theme.AnimateToOrJump(func() float32 {
			return FadeRevealOpacity(readVis())
		}, ui.Animation{Duration: motion.DurationSmall, Ease: motion.EaseOutStrong, NonMotion: true}, readRed)
		ic.Style(ui.LiveOpacity(alpha))
	}
	if openStatic {
		rot := float32(0)
		if staticOpen {
			rot = 90
		}
		return ic.Style(s.Pose(s.Transform{Rotate: rot}))
	}
	rot := theme.AnimateToOrJump(func() float32 {
		if readOpen() {
			return 90
		}
		return 0
	}, animSpec, readRed)
	return ic.Style(ui.LivePose(ui.AnimatedPose{Rotate: rot}))
}

// RotatingDropdownChevron 画 0°→180° 翻转的展开/收起箭头（对齐旧 Plume Caret，120ms --plume-t-quick）。
func RotatingDropdownChevron[V ui.BoolValue, C ColorValue](open V, size float32, col C, reduced bool) ui.Element {
	readOpen, staticOpen, isStatic := motion.BoolValueReader(open)
	ic := ui.Icon(icons.ChevronDown).Style(s.Width(size), s.Height(size), textColorAttr(col), s.NoShrink(true))
	if isStatic {
		rot := float32(0)
		if staticOpen {
			rot = 180
		}
		return ic.Style(s.Pose(s.Transform{Rotate: rot}))
	}
	rot := theme.AnimateToOrJump(func() float32 {
		if readOpen() {
			return 180
		}
		return 0
	}, ui.Animation{Duration: plumeDurationQuick, Ease: EasePlumeOut}, reducedReader(reduced))
	return ic.Style(ui.LivePose(ui.AnimatedPose{Rotate: rot}))
}
