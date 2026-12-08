// switch.go 提供带弹性过冲动效的拨动开关（Switch）与滑杆通用白色旋钮绘制（DrawWhiteKnob）。
package form

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/ui/tokens/theme"
)

var switchTrackMotion = motion.Spec{
	Transition: ui.Transition{
		Animation: ui.Animation{Duration: motion.DurationSmall, Ease: motion.EaseOut},
		Colors:    true,
	},
}

// Switch 渲染 38×22 拨动开关（用于立即生效的布尔设置），遵循主题平滑过渡与减少动态效果降级。
func Switch(p theme.Palette, key, label string, checked *ui.Signal[bool], reduced bool, onChange func(bool)) ui.Element {
	return SwitchDisabled(p, key, label, checked, false, reduced, onChange)
}

// SwitchDisabled 渲染支持禁用态的 38×22 拨动开关；disabled=true 时呈现置灰不可点击态且不触发 onChange。
func SwitchDisabled(p theme.Palette, key, label string, checked *ui.Signal[bool], disabled, reduced bool, onChange func(bool)) ui.Element {
	if checked == nil {
		checked = ui.NewSignal(false)
	}
	isReduced := reduced || p.Reduced

	knobBorder := s.RGBA(0, 0, 0, theme.Lerp(0.14, 0.32, p.DarkMix))
	shadowBlur := theme.Lerp(2.5, 3, p.DarkMix)
	shadowAlpha := theme.Lerp(0.16, 0.55, p.DarkMix)
	if disabled {
		sw := ui.Box().Key(key).Style(
			s.Width(38), s.Height(22),
			s.Radius(11),
			s.Cursor(s.CursorDefault),
			s.Background(p.Line),
			s.Opacity(0.45),
		).Label(label)
		sw.Children(func() {
			ui.Box().Key(key+"-knob").Style(
				s.Position(s.Absolute), s.Left(3), s.Top(3),
				s.Width(16), s.Height(16),
				s.Radius(8),
				s.Background(s.RGB(255, 255, 255)),
				s.BorderWidth(1), s.BorderColor(knobBorder),
				s.Shadow(s.BoxShadow{X: 0, Y: 1, Blur: shadowBlur, Spread: 0, Color: s.RGBA(0, 0, 0, shadowAlpha)}),
			)
		})
		return sw
	}

	sw := ui.SwitchBase(checked).Key(key).Style(
		s.Width(38), s.Height(22),
		s.Radius(11),
		s.Cursor(s.CursorPointer),
		s.Background(p.Line),
		s.When(checked, s.Background(p.Accent)),
		theme.HoverWithAttr(switchTrackMotion, p.Animating),
	).Label(label)
	if onChange != nil {
		sw.OnChange(func() { onChange(checked.Peek()) })
	}

	knobX := theme.AnimateToOrJump(func() float32 {
		if checked.Get() {
			return 16
		}
		return 0
	}, motion.SwitchOvershootAnim(), func() bool { return isReduced })

	sw.Children(func() {
		ui.Box().Key(key+"-knob").Style(
			s.Position(s.Absolute), s.Left(3), s.Top(3),
			s.Width(16), s.Height(16),
			s.Radius(8),
			s.Background(s.RGB(255, 255, 255)),
			s.BorderWidth(1), s.BorderColor(knobBorder),
			s.Shadow(s.BoxShadow{X: 0, Y: 1, Blur: shadowBlur, Spread: 0, Color: s.RGBA(0, 0, 0, shadowAlpha)}),
			ui.LivePose(func() s.Transform {
				return s.Transform{X: knobX.Get()}
			}),
		)
	})
	return sw
}

// DrawWhiteKnob 在自绘滑杆控件上画统一投影与描边的白色旋钮，阴影与描边随 DarkMix 平滑插值。
func DrawWhiteKnob(painter *ui.Painter, rect ui.Rect, radius, darkMix float32) {
	painter.Shadow(rect, radius, 0, 1, theme.Lerp(2.5, 3, darkMix), 0, s.RGBA(0, 0, 0, theme.Lerp(0.16, 0.55, darkMix)))
	painter.Fill(rect, s.RGB(255, 255, 255), radius)
	painter.Border(rect, s.RGBA(0, 0, 0, theme.Lerp(0.14, 0.32, darkMix)), 1, radius)
}
