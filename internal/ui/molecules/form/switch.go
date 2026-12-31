// switch.go 提供带弹性过冲动效的拨动开关（Switch）。
package form

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

var switchTrackMotion = motion.Spec{
	Transition: ui.Transition{
		Animation: ui.Animation{Duration: motion.DurationSmall, Ease: motion.EaseOut},
		Colors:    true,
	},
}

// Switch 渲染 38×22 拨动开关（用于立即生效的布尔设置），遵循主题平滑过渡与减少动态效果降级，label 支持静态字符串与响应式读取器。
func Switch[L ui.StringValue](key string, label L, checked *ui.Signal[bool], onChange func(bool)) ui.Element {
	return SwitchDisabled(key, label, checked, false, onChange)
}

// SwitchDisabled 渲染支持禁用态的 38×22 拨动开关；disabled=true 时保留原生 Switch 语义与勾选位并呈现置灰不可点击态，label 支持静态字符串与响应式读取器。
func SwitchDisabled[L ui.StringValue](key string, label L, checked *ui.Signal[bool], disabled bool, onChange func(bool)) ui.Element {
	if checked == nil {
		checked = ui.NewSignal(false)
	}
	r := theme.Reader()
	reducedFn := theme.ReducedOf(r)

	sw := ui.SwitchBase(checked).Key(key).Style(
		s.Width(38), s.Height(22),
		s.Radius(11),
		s.Cursor(theme.ControlCursor()),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			return s.Of(
				s.Background(cur.Line),
				s.When(checked, s.Background(cur.Accent)),
				motion.SanitizeSpec(switchTrackMotion, cur.Animating || cur.Reduced),
			)
		}),
		s.Disabled(s.Opacity(0.45), s.Cursor(s.CursorDefault)),
	).Label(label).Disabled(disabled)
	if !disabled && onChange != nil {
		sw.OnChange(func() { onChange(checked.Peek()) })
	}

	knobX := theme.AnimateToOrJump(func() float32 {
		if checked.Get() {
			return 16
		}
		return 0
	}, motion.SwitchOvershootAnim(), reducedFn)

	sw.Children(func() {
		ui.Box().Key(key+"-knob").Style(
			s.Position(s.Absolute), s.Left(3), s.Top(3),
			s.Width(16), s.Height(16),
			s.Radius(8),
			s.Background(s.RGB(255, 255, 255)),
			s.BorderWidth(1),
			theme.StyleOf(r, func(cur theme.Palette) s.Attr {
				return s.Of(
					s.BorderColor(s.RGBA(0, 0, 0, theme.Lerp(0.14, 0.32, cur.DarkMix))),
					s.Shadow(s.BoxShadow{
						X: 0, Y: 1,
						Blur:  theme.Lerp(2.5, 3, cur.DarkMix),
						Color: s.RGBA(0, 0, 0, theme.Lerp(0.16, 0.55, cur.DarkMix)),
					}),
				)
			}),
			ui.LivePose(func() s.Transform {
				return s.Transform{X: knobX.Get()}
			}),
		)
	})
	return sw
}
