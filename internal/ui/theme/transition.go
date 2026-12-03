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

// stripFadeScale 在入/出场过渡同时带透明度淡变（Opacity < 1）与缩放（Scale != 0 && Scale != 1）时清除 Scale。
// 原因：MyGo v0.10.0 在大坐标窗口（如 2560px 屏宽下浮层 X > 1000 DIP）执行 Opacity + Scale 离屏组渲染时，
// ui/effect.go 的 unworld 做 float32 逆矩阵乘法会产生 >1e-4 误差导致 nearIdentity 失败，
// 且 scene.MovedClip 仅在 A==1 && D==1 时折叠平移，迫使 gpu.Builder 关闭 GPU 解析裁切，
// 对圆角浮层及内部滚动区每帧反复执行 CPU raster.ClipMask 并在 Metal r.images（IOAccelerator）囤积上百 MB 掩码纹理。
func stripFadeScale(m *ui.Motion) *ui.Motion {
	if m == nil || m.Scale == 0 || m.Scale == 1 || m.Opacity >= 1 {
		return m
	}
	cp := *m
	cp.Scale = 0
	return &cp
}

// SanitizeMotion 清洗结构性出入场过渡：移除颜色/阴影滞后（StripColorLag），
// 并去除与 Opacity < 1 叠加的 Scale 缩放以避免大坐标窗口触发 CPU ClipMask 纹理风暴。
func SanitizeMotion(tr ui.ElementTransition) ui.ElementTransition {
	tr = StripColorLag(tr)
	tr.Enter = stripFadeScale(tr.Enter)
	tr.Exit = stripFadeScale(tr.Exit)
	return tr
}

// ApplyMotion 是全站所有结构性过渡（弹窗、浮层、抽屉、遮罩、折叠、标签弹入、Toast、换词滚动）的统一安全入口：
// 完整保留 Enter/Exit 位移与淡入淡出动效，阻断明暗切换滞后并规避大坐标 Scale+Opacity 触发 CPU ClipMask。
func ApplyMotion(el ui.Element, tr ui.ElementTransition) ui.Element {
	return el.Transition(SanitizeMotion(tr))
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

// CacheLayerIf 仅在 active 为真（如弹窗进出场缩放动画期间）且非主题渐变期时开启离屏缓存，
// 避免大型交互弹窗在稳态打字/滚动/悬停时反复重光栅化整张离屏纹理。
func (p Palette) CacheLayerIf(el ui.Element, active bool) ui.Element {
	if !active || p.Animating {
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
	if p.Animating || p.Reduced {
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
