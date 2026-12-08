// transition.go 提供 MyGo 1.0 主题安全的悬停/结构过渡、离屏缓存、阴影与无回闪颜色动画门面。
package theme

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"
)

// StripColorLag 剥离 Transition 上的 Colors 与 Shadow 颜色滞后，
// 防止 mygo/ui 在主题逐帧 Oklab 渐变期间不断重置计时器导致拖尾撕裂。
func StripColorLag(tr ui.Transition) ui.Transition {
	return motion.StripColorLag(tr)
}

// SanitizeMotion 清洗结构性出入场过渡规格：剥离颜色与阴影滞后，保留位移、缩放、折叠与淡入淡出。
func SanitizeMotion(sp motion.Spec) motion.Spec {
	return sp.WithoutColorLag()
}

// MotionAttr 返回已剥离颜色/阴影滞后的结构性过渡 style.Attr，可直接传入 el.Style(...)。
func MotionAttr(sp motion.Spec) s.Attr {
	return SanitizeMotion(sp).Attr()
}

// ApplyMotion 是全站所有结构性过渡（弹窗、浮层、抽屉、遮罩、折叠、标签弹入、Toast、换词滚动）的统一安全入口。
func ApplyMotion(el ui.Element, sp motion.Spec) ui.Element {
	return el.Style(MotionAttr(sp))
}

// Motion 是 Palette 上的结构性过渡便捷方法，等价于 ApplyMotion。
func (p Palette) Motion(el ui.Element, sp motion.Spec) ui.Element {
	return ApplyMotion(el, sp)
}

// HoverAttr 根据当前是否处于全局主题动画期返回标准 120ms 悬停色过渡属性。
func HoverAttr(animating bool) s.Attr {
	if animating {
		return ui.Animate(nil)
	}
	return motion.HoverColors()
}

// HoverWithAttr 根据全局主题动画期按需返回自定义过渡属性；主题渐变期自动剥离颜色/阴影滞后。
func HoverWithAttr(sp motion.Spec, animating bool) s.Attr {
	return motion.SanitizeSpec(sp, animating)
}

// HoverStyle 返回响应主题动画期的悬停色过渡属性（供 Retained 视图直接传给 .Style(...)）。
func HoverStyle(pal ui.Reader[Palette]) s.Attr {
	return s.Dynamic(func() s.Attr {
		return HoverAttr(pal.Get().Animating)
	})
}

// HoverWithStyle 返回响应主题动画期的自定义交互过渡属性（供 Retained 视图直接传给 .Style(...)）。
func HoverWithStyle(pal ui.Reader[Palette], sp motion.Spec) s.Attr {
	return s.Dynamic(func() s.Attr {
		return HoverWithAttr(sp, pal.Get().Animating)
	})
}

// Hover 为交互元素施加标准 120ms 悬停色过渡；全局主题 Oklab 渐变期自动跳过局部颜色滞后。
func (p Palette) Hover(el ui.Element) ui.Element {
	if p.Animating {
		return el.Style(ui.Animate(nil))
	}
	return el.Style(motion.HoverColors())
}

// HoverWith 为需要自定义颜色/阴影交互过渡的控件施加过渡；全局主题 Oklab 渐变期自动剥离颜色滞后。
func (p Palette) HoverWith(el ui.Element, sp motion.Spec) ui.Element {
	return el.Style(motion.SanitizeSpec(sp, p.Animating))
}

// CacheLayer 在界面稳态时为大型弹窗/面板开启离屏 GPU 缓存；
// 在明暗渐变期自动跳过离屏缓存，避免每帧整张离屏纹理重复光栅化拖慢帧率。
func (p Palette) CacheLayer(el ui.Element) ui.Element {
	if p.Animating {
		return el
	}
	return el.Cache()
}

// CacheLayerIf 仅在 active 为真且非主题渐变期时开启离屏缓存。
func (p Palette) CacheLayerIf(el ui.Element, active bool) ui.Element {
	if !active || p.Animating {
		return el
	}
	return el.Cache()
}

// AnimateColorTo 为交互前景/图标色提供主题安全的 1.0 响应式颜色动画：
// 在全局主题渐变期、减少动态效果或主题 Epoch 世代切换时直接 Jump 到目标色（零滞后、零旧色回闪）；
// 稳态交互下按 anim 平滑过渡。
func AnimateColorTo(pal ui.Reader[Palette], target func() s.Color, anim ui.Animation) *ui.AnimatedColor {
	initP := pal.Peek()
	initC := ui.Untrack(target)
	ac := ui.NewAnimatedColor(initC, anim)
	lastEpoch := initP.Epoch
	type sample struct {
		color     s.Color
		animating bool
		reduced   bool
		epoch     uint64
	}
	ui.Watch(func() sample {
		p := pal.Get()
		return sample{
			color:     target(),
			animating: p.Animating,
			reduced:   p.Reduced,
			epoch:     p.Epoch,
		}
	}, func(cur, _ sample) {
		if cur.animating || cur.reduced || cur.epoch != lastEpoch {
			lastEpoch = cur.epoch
			ac.Jump(cur.color)
			return
		}
		ac.Animate(cur.color, anim)
	})
	return ac
}

// DialogShadowAttr 返回随 DarkMix 连续过渡的模态弹窗双层阴影属性。
func DialogShadowAttr(darkMix float32) s.Attr {
	return s.Shadow(
		s.BoxShadow{Y: 8, Blur: Lerp(20, 22, darkMix), Spread: -4, Color: s.RGBA(0, 0, 0, Lerp(0.07, 0.28, darkMix))},
		s.BoxShadow{Y: 2, Blur: 6, Spread: -1, Color: s.RGBA(0, 0, 0, Lerp(0.04, 0.16, darkMix))},
	)
}

// PopoverShadowAttr 返回随 DarkMix 连续过渡的锚点浮层双层阴影属性。
func PopoverShadowAttr(darkMix float32) s.Attr {
	return s.Shadow(
		s.BoxShadow{Y: 4, Blur: Lerp(12, 14, darkMix), Spread: -2, Color: s.RGBA(0, 0, 0, Lerp(0.06, 0.22, darkMix))},
		s.BoxShadow{Y: 1, Blur: Lerp(3, 4, darkMix), Color: s.RGBA(0, 0, 0, Lerp(0.04, 0.14, darkMix))},
	)
}

// ApplyDialogShadow 为模态弹窗施加随 DarkMix 连续过渡的双层阴影。
func (p Palette) ApplyDialogShadow(el ui.Element) ui.Element {
	return el.Style(DialogShadowAttr(p.DarkMix))
}

// ApplyPopoverShadow 为锚点浮层施加随 DarkMix 连续过渡的轻盈双层阴影。
func (p Palette) ApplyPopoverShadow(el ui.Element) ui.Element {
	return el.Style(PopoverShadowAttr(p.DarkMix))
}
