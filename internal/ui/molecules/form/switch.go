// switch.go 提供带弹性过冲动效的拨动开关（Switch）与滑杆通用白色旋钮绘制（DrawWhiteKnob）。
package form

import (
	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/ui/tokens/theme"
)

// Switch 渲染 38×22 拨动开关（用于立即生效的布尔设置），遵循主题平滑过渡与减少动态效果降级。
func Switch(c *ui.Context, p theme.Palette, key, label string, checked, reduced bool, onChange func(bool)) ui.Element {
	on := checked
	sw := ui.SwitchBase(c.Key(key), &on).Size(38, 22).Radius(11).
		Cursor(ui.CursorPointer).Label(label)
	if sw.Changed() {
		sw.Checked(on)
		if onChange != nil {
			onChange(on)
		}
	}
	trackBg := p.Line
	if on {
		trackBg = p.Accent
	}
	p.HoverWith(sw.Background(trackBg), ui.ElementTransition{
		Duration: motion.DurationSmall,
		Ease:     motion.EaseOut,
		Colors:   true,
	})
	knobX := float32(0)
	if on {
		knobX = 16
	}
	knobBorder := ui.RGBA(0, 0, 0, theme.Lerp(0.14, 0.32, p.DarkMix))
	shadowBlur := theme.Lerp(2.5, 3, p.DarkMix)
	shadowAlpha := theme.Lerp(0.16, 0.55, p.DarkMix)
	sw.Children(func() {
		knob := ui.Box(c.Key(key+"-knob")).Absolute().Left(3).Top(3).Size(16, 16).Radius(8).
			Background(ui.RGB(255, 255, 255)).Border(1, knobBorder).
			Shadow(0, 1, shadowBlur, 0, ui.RGBA(0, 0, 0, shadowAlpha))
		theme.AnimatePoseOrInstant(knob, ui.Pose{X: knobX}, motion.SwitchOvershootAnim(), reduced)
	})
	return sw
}

// DrawWhiteKnob 在自绘滑杆控件上画统一投影与描边的白色旋钮，阴影与描边随 DarkMix 平滑插值。
func DrawWhiteKnob(painter *ui.Painter, rect ui.Rect, radius, darkMix float32) {
	painter.Shadow(rect, radius, 0, 1, theme.Lerp(2.5, 3, darkMix), 0, ui.RGBA(0, 0, 0, theme.Lerp(0.16, 0.55, darkMix)))
	painter.Fill(rect, ui.RGB(255, 255, 255), radius)
	painter.Stroke(rect, ui.RGBA(0, 0, 0, theme.Lerp(0.14, 0.32, darkMix)), radius, 1)
}
