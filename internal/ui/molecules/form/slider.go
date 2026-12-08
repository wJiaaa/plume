// slider.go 提供统一水平连续滑杆组件（Slider），复用于对比度、背景浓度、画笔粗细等设置项。
package form

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

// SliderSpec 描述水平连续滑杆的范围、尺寸与回调。
type SliderSpec struct {
	Key      string
	Label    string
	Value    *ui.Signal[float64]
	Min      float64
	Max      float64
	Width    float32 // 0 时默认 132
	Height   float32 // 0 时默认 22
	Disabled bool
	OnChange func(float64)
}

// Slider 渲染带语义进度条与通用白色旋钮的水平滑杆，阴影与边框随 DarkMix 平滑插值。
func Slider(p theme.Palette, spec SliderSpec) ui.Element {
	w := spec.Width
	if w <= 0 {
		w = 132
	}
	h := spec.Height
	if h <= 0 {
		h = theme.HeightXS
	}
	minVal, maxVal := spec.Min, spec.Max
	if maxVal <= minVal {
		minVal, maxVal = 0, 1
	}
	val := spec.Value
	if val == nil {
		val = ui.NewSignal(minVal)
	}

	attrs := []style.Attr{
		style.Width(w),
		style.Height(h),
		style.Padding(0, theme.Space8),
	}
	if spec.Disabled {
		attrs = append(attrs, style.Opacity(0.45))
	} else {
		attrs = append(attrs, style.Cursor(style.CursorPointer))
	}

	sl := ui.SliderBase(val, minVal, maxVal).Key(spec.Key).Style(attrs...).
		Label(spec.Label).Disabled(spec.Disabled)
	ui.Effect(func() {
		_ = val.Get()
		sl.Repaint()
	})
	sl.Draw(func(painter *ui.Painter, r ui.Rect) {
		trackX := r.X + theme.Space8
		trackW := max(float32(1), r.W-theme.Space16)
		cy := r.Y + r.H/2
		cur := min(maxVal, max(minVal, val.Peek()))
		ratio := float32((cur - minVal) / (maxVal - minVal))
		painter.Fill(ui.Rect{X: trackX, Y: cy - 2, W: trackW, H: 4}, p.Line, 2)
		painter.Fill(ui.Rect{X: trackX, Y: cy - 2, W: trackW * ratio, H: 4}, p.Accent, 2)
		cx := trackX + trackW*ratio
		DrawWhiteKnob(painter, ui.Rect{X: cx - 7, Y: cy - 7, W: 14, H: 14}, 7, p.DarkMix)
	})
	if !spec.Disabled && spec.OnChange != nil {
		sl.OnChange(func() { spec.OnChange(val.Peek()) })
	}
	return sl
}
