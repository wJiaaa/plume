// slider.go 提供统一水平连续滑杆组件（Slider），复用于对比度、背景浓度、画笔粗细等设置项。
package form

import (
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

// SliderSpec 描述水平连续滑杆的范围、尺寸与回调。
type SliderSpec struct {
	Key      string
	Label    string
	Value    float64
	Min      float64
	Max      float64
	Width    float32 // 0 时默认 132
	Height   float32 // 0 时默认 22
	Disabled bool
	OnChange func(float64)
}

// Slider 渲染带语义进度条与通用白色旋钮的水平滑杆，阴影与边框随 DarkMix 平滑插值。
func Slider(c *ui.Context, p theme.Palette, spec SliderSpec) ui.Element {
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
	if val < minVal {
		val = minVal
	}
	if val > maxVal {
		val = maxVal
	}

	s := ui.SliderBase(c.Key(spec.Key), &val, minVal, maxVal).Width(w).Height(h).Padding(0, theme.Space8).
		Label(spec.Label).Disabled(spec.Disabled)
	if spec.Disabled {
		s.Opacity(0.45)
	} else {
		s.Cursor(ui.CursorPointer)
	}
	s.Draw(func(painter *ui.Painter, r ui.Rect) {
		trackX := r.X + theme.Space8
		trackW := max(float32(1), r.W-theme.Space16)
		cy := r.Y + r.H/2
		ratio := float32((val - minVal) / (maxVal - minVal))
		if ratio < 0 {
			ratio = 0
		}
		if ratio > 1 {
			ratio = 1
		}
		painter.Fill(ui.Rect{X: trackX, Y: cy - 2, W: trackW, H: 4}, p.Line, 2)
		painter.Fill(ui.Rect{X: trackX, Y: cy - 2, W: trackW * ratio, H: 4}, p.Accent, 2)
		cx := trackX + trackW*ratio
		DrawWhiteKnob(painter, ui.Rect{X: cx - 7, Y: cy - 7, W: 14, H: 14}, 7, p.DarkMix)
	})
	if !spec.Disabled && s.Changed() && spec.OnChange != nil {
		spec.OnChange(val)
	}
	return s
}
