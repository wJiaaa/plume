// frame.go 定义与 Plume 原生主题色板无缝融合的液态玻璃令牌与错峰上升入场动效。
package liquidglass

import (
	"time"

	s "github.com/egoist/mygo/style"

	"plume/internal/ui/tokens/theme"
)

// Palette 直接承接 Plume 当前 theme.Palette，确保引导页与主工作台 100% 视觉同源，零割裂感。
type Palette struct {
	Background s.Color // 直接复用 p.Shell
	Ink        s.Color // 直接复用 p.Ink
	InkMuted   s.Color // 直接复用 p.InkMuted
	BorderHi   s.Color // 滑块软渲染描边
	TrackBed   s.Color // 滑块胶囊柔和底槽
	ThumbTint  s.Color // 液态玻璃圆球静置磨砂底色
	Brand      s.Color // #3291FF 确认态液态亮蓝
	DarkMix    float32
}

// ResolvePalette 基于 Plume 连续主题过渡色板派生液态玻璃控件所需色值（零 p.Dark 硬切）。
func ResolvePalette(p theme.Palette) Palette {
	dm := Clamp32(p.DarkMix, 0, 1)
	return Palette{
		Background: p.Shell,
		Ink:        p.Ink,
		InkMuted:   p.InkMuted,
		BorderHi:   p.Line,
		TrackBed:   MixColor(s.RGBA(0, 0, 0, 16.0/255.0), s.RGBA(255, 255, 255, 24.0/255.0), dm),
		ThumbTint:  MixColor(s.RGB(255, 255, 255), s.RGB(46, 48, 54), dm),
		Brand:      BrandBlue,
		DarkMix:    dm,
	}
}

// RiseIn 返回自 since 起经 delay 延迟、duration 时长的苹果感轻盈上升淡入进度。
func RiseIn(now, since time.Time, delay, duration time.Duration, risePx float32, reduced bool) (opacity float32, offsetY float32, animating bool) {
	if reduced || since.IsZero() || duration <= 0 {
		return 1, 0, false
	}
	elapsed := now.Sub(since)
	if elapsed <= delay {
		return 0, risePx, true
	}
	t := float64(elapsed-delay) / float64(duration)
	if t >= 1 {
		return 1, 0, false
	}
	eased := float32(EaseWaveFront(t))
	return eased, risePx * (1 - eased), true
}
