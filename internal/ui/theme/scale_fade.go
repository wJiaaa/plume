// scale_fade.go 提供不触发 MyGo v0.10.0 大坐标 CPU ClipMask 的纯 GPU 离屏缩放淡入淡出效果，
// 以及对齐旧版 Plume overlay.css 的对话框标准时长、缓动曲线与通用遮罩/入场缩放原语。
package theme

import (
	"time"

	"github.com/egoist/mygo/ui"
)

const (
	// DialogEnterDuration 对齐旧 Plume theme.css 的 --plume-t-base（200ms）。
	DialogEnterDuration = 200 * time.Millisecond
	// DialogExitDuration 对齐旧 Plume theme.css 的 --plume-t-leave（120ms）。
	DialogExitDuration = 120 * time.Millisecond
	// DialogStartScale 对齐旧 Plume overlay.css 的 scale(0.98)：只缩 2%，读起来像在原地长出来。
	DialogStartScale float32 = 0.98
)

var (
	// EasePlumeOut 对齐旧 Plume theme.css 的 --plume-e-out。
	EasePlumeOut = ui.CubicBezier(0.165, 0.84, 0.44, 1)
	// EasePlumeIn 对齐旧 Plume theme.css 的 --plume-e-in（浮层/弹窗退场镜像曲线）。
	EasePlumeIn = ui.CubicBezier(0.55, 0, 1, 0.45)
	// DialogEffectMargin 为弹窗离屏缩放留足双层投影（offsetY=8, blur=22 → 1.5*blur+offsetY≈42）外扩边距，
	// 避免动画期间投影边缘被裁切，且与稳态 Cache 的 ink 边距一致不触发纹理重分配。
	DialogEffectMargin = ui.Point{X: 44, Y: 44}
)

// scaleFadeEffect 将元素的离屏缓存位图围绕元素几何中心做缩放与透明混合。
// 由于元素自身不设置 Element.Scale（world.Set 保持 false），其内部圆角裁切与滚动区在光栅化进离屏纹理时
// 不会经过 ui/effect.go 的 unworld 逆矩阵计算，从根源避免大坐标窗口触发 CPU raster.ClipMask 纹理堆积。
type scaleFadeEffect struct {
	scale   float32
	opacity float32
	margin  ui.Point
}

// ScaleFadeEffect 返回用于弹窗原地微缩放淡入/淡出的离屏效果。
// 当 opacity >= 0.999 时不施加额外 Tint，直接透传宿主 Painter 透明度；
// margin 应覆盖元素外投影范围（如 DialogEffectMargin），避免动画期间投影边缘被裁切。
func ScaleFadeEffect(scale, opacity float32, margin ui.Point) ui.Effect {
	return scaleFadeEffect{
		scale:   scale,
		opacity: opacity,
		margin:  margin,
	}
}

func (e scaleFadeEffect) EffectMargin() ui.Point {
	return e.margin
}

func (e scaleFadeEffect) PaintEffect(p *ui.Painter, box ui.Rect, content *ui.Bitmap, inset ui.Point) {
	if content == nil || e.opacity <= 0.001 || e.scale <= 0 {
		return
	}
	pixelScale := p.Scale()
	if pixelScale <= 0 {
		pixelScale = 1
	}
	w, h := content.Size()
	if w <= 0 || h <= 0 {
		return
	}
	from := ui.Rect{
		X: box.X - inset.X/pixelScale,
		Y: box.Y - inset.Y/pixelScale,
		W: float32(w) / pixelScale,
		H: float32(h) / pixelScale,
	}
	cx := box.X + box.W/2
	cy := box.Y + box.H/2
	var opts ui.ImageOptions
	if e.opacity < 0.999 {
		alpha := min(float32(1), max(float32(0), e.opacity))
		opts.Tint = ui.RGBA(255, 255, 255, alpha)
	}
	p.Transform(ui.Scaling(e.scale, e.scale), cx, cy, func() {
		p.ImageRegion(content, ui.Rect{}, from, opts)
	})
}

// DialogBackdropTransition 返回对齐旧版 Plume 的弹窗遮罩/容器纯淡入淡出过渡：
// 入场 200ms EasePlumeOut，退场 120ms EasePlumeIn，零位移与零元素级缩放；
// 当 reduced 为 true 时单帧瞬切，支持应用内三态 ReduceMotion。
func DialogBackdropTransition(reduced bool) ui.ElementTransition {
	if reduced {
		return ui.ElementTransition{
			Duration:     -1,
			ExitDuration: -1,
			Position:     true,
		}
	}
	return ui.ElementTransition{
		Duration:     DialogEnterDuration,
		Ease:         EasePlumeOut,
		ExitDuration: DialogExitDuration,
		ExitEase:     EasePlumeIn,
		Position:     true,
		Enter:        &ui.Motion{Opacity: 0},
		Exit:         &ui.Motion{Opacity: 0},
	}
}

// DialogEnterScaleEffect 为调用方关闭即早返回的通用弹窗提供 200ms 原地微缩放（0.98 → 1）入场效果：
// 透明度由外层宿主 Transition 统一驱动，此处仅叠加中心缩放并透传宿主透明度；落定或 reduced 时返回 nil。
func DialogEnterScaleEffect(c *ui.Context, card ui.Element, reduced bool) ui.Effect {
	if reduced {
		return nil
	}
	bornAt := *ui.Local(card, "plume-dialog-enter-at", func() time.Time { return c.Now() })
	elapsed := c.Now().Sub(bornAt)
	if elapsed >= DialogEnterDuration {
		return nil
	}
	t := float32(max(0.0, elapsed.Seconds()/DialogEnterDuration.Seconds()))
	k := min(float32(1), max(float32(0), EasePlumeOut(t)))
	scale := DialogStartScale + (1-DialogStartScale)*k
	c.AnimationFrame()
	return ScaleFadeEffect(scale, 1, DialogEffectMargin)
}
