package theme

import (
	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"
)

// StripColorLag 剥离容器/浮层/出入场过渡上的 Colors 与 Shadows 颜色滞后，
// 防止 mygo/ui 的 animateColors 在主题逐帧 Oklab 渐变期间不断重置计时器导致拖尾撕裂。
// 关键保障：mygo/ui 在 Position/Size/Width/Height/Colors/Shadows 全为 false 时会自动回退开启全部属性，
// 因此在关闭 Colors 与 Shadows 后若其余属性开关均未显式开启，必须自动置 Position: true 阻断该回退。
func StripColorLag(tr ui.ElementTransition) ui.ElementTransition {
	tr.Colors = false
	tr.Shadows = false
	if !tr.Position && !tr.Size && !tr.Width && !tr.Height {
		tr.Position = true
	}
	return tr
}

// Hover 为交互元素施加标准 120ms 悬停色过渡；
// 当全局主题正在 Oklab 渐变时自动跳过局部颜色滞后，确保按钮、输入框、标签与背景 0ms 相位差同步变色。
func (p Palette) Hover(el ui.Element) ui.Element {
	if p.Animating {
		return el
	}
	return el.Transition(motion.HoverColors())
}

// HoverWith 为需要自定义颜色/阴影交互过渡的控件（如开关轨道、输入框聚焦边框）施加过渡；
// 当全局主题正在 Oklab 渐变时自动跳过，避免与全局色板产生二次平滑滞后。
func (p Palette) HoverWith(el ui.Element, tr ui.ElementTransition) ui.Element {
	if p.Animating {
		return el
	}
	return el.Transition(tr)
}

// ApplyMotion 是全站所有结构性过渡（弹窗、浮层、抽屉、遮罩、折叠、标签弹入、Toast、换词滚动）的统一安全入口：
// 完整保留 Enter/Exit/尺寸/位移动效，同时通过 StripColorLag 永久杜绝任何组件在明暗切换期掉队撕裂。
func ApplyMotion(el ui.Element, tr ui.ElementTransition) ui.Element {
	return el.Transition(StripColorLag(tr))
}

// Motion 是 Palette 上的结构性过渡便捷方法，等价于 ApplyMotion。
func (p Palette) Motion(el ui.Element, tr ui.ElementTransition) ui.Element {
	return ApplyMotion(el, tr)
}

// CacheLayer 在界面稳态时为大型弹窗/面板开启离屏 GPU 缓存；
// 在明暗渐变期自动跳过离屏缓存，避免每帧整张离屏纹理重复光栅化拖慢帧率。
func (p Palette) CacheLayer(el ui.Element) ui.Element {
	if p.Animating {
		return el
	}
	return el.Cache()
}

type colorMotionKey struct {
	key   any
	epoch uint64
}

// AnimateColor 为交互前景/图标色提供主题安全的平滑颜色动画：
// 在全局主题渐变期直接返回 target（零滞后跟随 Oklab 色板）；
// 渐变结束进入新稳态时随 p.Epoch 自动切换到新状态键，防止从旧主题色回闪。
func (p Palette) AnimateColor(el ui.Element, key any, target ui.Color, anim ui.Animation) ui.Color {
	if p.Animating {
		return target
	}
	return el.AnimateColor(colorMotionKey{key: key, epoch: p.Epoch}, target, anim)
}

// ApplyDialogShadow 为模态弹窗施加随 DarkMix 连续过渡的双层阴影。
func (p Palette) ApplyDialogShadow(el ui.Element) ui.Element {
	d := p.DarkMix
	return el.
		Shadow(0, 8, Lerp(20, 22, d), -4, ui.RGBA(0, 0, 0, Lerp(0.07, 0.28, d))).
		Shadow(0, 2, 6, -1, ui.RGBA(0, 0, 0, Lerp(0.04, 0.16, d)))
}

// ApplyPopoverShadow 为锚点浮层施加随 DarkMix 连续过渡的轻盈双层阴影。
func (p Palette) ApplyPopoverShadow(el ui.Element) ui.Element {
	d := p.DarkMix
	return el.
		Shadow(0, 4, Lerp(12, 14, d), -2, ui.RGBA(0, 0, 0, Lerp(0.06, 0.22, d))).
		Shadow(0, 1, Lerp(3, 4, d), 0, ui.RGBA(0, 0, 0, Lerp(0.04, 0.14, d)))
}
