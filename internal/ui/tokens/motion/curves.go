// Package motion 提供 Plume 标准动效时长、缓动曲线、MyGo 1.0 过渡样式规格与双沿差速液态轨迹器。
// 本文件定义标准动效时长常量与标准缓动曲线（贝塞尔曲线复用 ui.CubicBezier）。
package motion

import (
	"time"

	"github.com/egoist/mygo/ui"
)

// Plume 标准动效时长档位。
const (
	DurationInstant          = 120 * time.Millisecond // 即时反馈：悬停、按下（100–150ms）
	DurationOverlayIn        = 150 * time.Millisecond // 菜单/浮层原位微缩入场（零位移）
	DurationOverlayOut       = 110 * time.Millisecond // 菜单/浮层原位微缩退场（零位移）
	DurationSmall            = 180 * time.Millisecond // 小型进入：Toast、Tooltip、勾选（150–250ms）
	DurationSmallOut         = 140 * time.Millisecond // 小型离开（120–200ms）
	DurationLabelSwap        = 180 * time.Millisecond // 标题/面包屑轻换字时长
	DurationContentSwitch    = 210 * time.Millisecond // 主内容区微升显影时长（起手利落、收尾丝滑无拖尾）
	DurationLightboxReset    = 220 * time.Millisecond // 灯箱缩放/平移态关闭前回正至 1×
	DurationLightboxBack     = 260 * time.Millisecond // 灯箱原位回飞关闭（起手轻柔、落地干脆）
	DurationLightboxBackdrop = 260 * time.Millisecond // 灯箱暗幕同步淡入/淡出
	DurationMedium           = 280 * time.Millisecond // 中型进入：对话框、抽屉（250–350ms）
	DurationMediumOut        = 190 * time.Millisecond // 中型离开（短约三分之一）
	DurationLightboxOpen     = 320 * time.Millisecond // 灯箱从原位可见区非线性展开（前载曲线尾段近乎静止，较 340ms 收短 20ms 去拖尾）
	DurationLarge            = 400 * time.Millisecond // 大型整页切换、全屏面板（350–500ms）
	DurationStagger          = 40 * time.Millisecond  // 子元素错峰（20–50ms）
	DurationSpring           = 270 * time.Millisecond // 弹簧、过冲（同档 1.5 倍）
	// UserBubbleArriveDuration 对齐旧 Plume --plume-t-arrive（450ms，用户气泡弹出微弹时长）。
	UserBubbleArriveDuration = 450 * time.Millisecond
	// ReplyEntranceDuration 是助手首帧正文阻尼弹簧上浮的总时长（1100ms，对齐桌面端阻尼收敛周期）。
	ReplyEntranceDuration = 1100 * time.Millisecond
	// ReplyEntranceOffsetY 是助手首帧正文弹簧上浮的起始纵向偏移（px）。
	ReplyEntranceOffsetY float32 = 10
	// DurationJumpFlash 是历史提问跳转落地后的外光环焦点闪光时长（900ms）。
	DurationJumpFlash = 900 * time.Millisecond
	// DurationTileReflow 是附件芯片删除后兄弟项平滑补位时长（180ms）。
	DurationTileReflow = 180 * time.Millisecond
	// DurationTileExit 是附件芯片删除缩隐退场时长（130ms）。
	DurationTileExit = 130 * time.Millisecond
	// DurationTileStagger 是多文件同时添加时的逐项错峰间隔（30ms）。
	DurationTileStagger = 30 * time.Millisecond
	// MaxTileStaggerIndex 是多文件错峰的最大延迟序号上限，防止大批量拖入尾部等待过久。
	MaxTileStaggerIndex = 8
	// DurationDropRingIn 是文件拖入虚线光环抱紧入场时长（150ms）。
	DurationDropRingIn = 150 * time.Millisecond
	// DurationDropIconRise 是文件拖入悬浮图标上浮时长（220ms）。
	DurationDropIconRise = 220 * time.Millisecond
	// DurationDropIconStagger 是文件拖入三图标错峰间隔（60ms）。
	DurationDropIconStagger = 60 * time.Millisecond
	// DurationPillRoll 是数字计数徽章纵向滚入与回弹总时长（200ms）。
	DurationPillRoll = 200 * time.Millisecond
)

// linearStops 按关键帧采样表做分段线性插值。
func linearStops(stops ...float64) ui.Easing {
	return func(tf float32) float32 {
		t := float64(tf)
		if t <= 0 {
			return float32(stops[0])
		}
		if t >= 1 {
			return float32(stops[len(stops)-1])
		}
		pos := t * float64(len(stops)-1)
		i := int(pos)
		if i >= len(stops)-1 {
			return float32(stops[len(stops)-1])
		}
		f := pos - float64(i)
		return float32(stops[i] + (stops[i+1]-stops[i])*f)
	}
}

// Plume 标准缓动曲线。
var (
	// EaseOut 用于进入、悬停与按下反馈。
	EaseOut = ui.CubicBezier(0, 0, 0.58, 1)
	// EaseOutStrong 用于小件落定与容器出现后的错峰子元素。
	EaseOutStrong = ui.CubicBezier(0.22, 1, 0.36, 1)
	// EaseEnter 对齐 Arc UI cubic-bezier(0.16, 1, 0.3, 1)：内容切换与轻换字专属入场曲线，起手敏捷利落、收尾极柔无拖尾。
	EaseEnter = ui.CubicBezier(0.16, 1, 0.3, 1)
	// EaseIn 仅用于退场离开。
	EaseIn = ui.CubicBezier(0.42, 0, 1, 1)
	// EaseInOut 用于留在屏上的换位与尺寸变化。
	EaseInOut = ui.CubicBezier(0.42, 0, 0.58, 1)
	// EaseOvershoot 用于小型确认反馈（勾选、开关圆钮、徽标）。
	EaseOvershoot = ui.CubicBezier(0.34, 1.56, 0.64, 1)
	// EaseOpen 用于展开和收回（卡片详情、抽屉、面板）。
	EaseOpen = ui.CubicBezier(0.32, 0.72, 0, 1)
	// EaseSpring 用于拖拽或滑动松手后的回弹。
	EaseSpring = linearStops(0, 0.32, 0.78, 1.04, 1.09, 1.06, 1.02, 1, 0.99, 0.99, 1)
	// EaseLinear 仅用于旋转加载与匀速进度条。
	EaseLinear ui.Easing = ui.Linear
	// SatinOpen 对齐 Satin cubic-bezier(0.2, 0.9, 0.3, 1.0)：灯箱 320ms 展开与菜单 150ms 原位微缩入场，丝滑零回弹。
	SatinOpen = ui.CubicBezier(0.2, 0.9, 0.3, 1.0)
	// SatinBack 对齐 cubic-bezier(0.30, 0.60, 0.58, 1.0)：灯箱 260ms 原位回飞，
	// 初速 ≈2.0× 匀速保证敏捷响应，中点 u=0.5 真实进度 ≈77%（u=0.7 达 92%），避免前段过猛与尾段近静止拖尾。
	SatinBack = ui.CubicBezier(0.30, 0.60, 0.58, 1.0)
	// SatinInOut 对齐 Satin cubic-bezier(0.4, 0.0, 0.2, 1.0)：灯箱 220ms 缩放/平移态回正至 1×。
	SatinInOut = ui.CubicBezier(0.4, 0.0, 0.2, 1.0)
	// EasePlumeOvershoot 对齐旧 Plume theme.css 的 --plume-e-overshoot（用户气泡发出微弹）。
	EasePlumeOvershoot = ui.CubicBezier(0.34, 1.3, 0.64, 1)
	// EaseCubicOut 是轻柔减速落位曲线（拖入光环抱紧、附件删除兄弟补位）。
	EaseCubicOut = ui.CubicBezier(0.215, 0.61, 0.355, 1)
	// EaseInCubic 是快收退场曲线（附件芯片删除缩隐）。
	EaseInCubic = ui.CubicBezier(0.55, 0.055, 0.675, 0.19)
	// EaseGlideBreath 是思考与运行态扫光文字的非对称 S 呼吸曲线（首尾停顿后先缓后快再缓掠过）。
	EaseGlideBreath = ui.CubicBezier(0.714, 0.121, 0.211, 0.888)
	// EaseReplySpring 是助手首帧正文上浮的 109 点欠阻尼弹簧曲线（峰值过冲约 1.163，经轻微回摆平滑收敛至 1）。
	EaseReplySpring = linearStops(
		0, 0.0049, 0.019, 0.0412, 0.0706, 0.1061, 0.1469, 0.1921, 0.2407, 0.292,
		0.3452, 0.3997, 0.4547, 0.5097, 0.5642, 0.6177, 0.6698, 0.72, 0.7681, 0.8139,
		0.8571, 0.8975, 0.935, 0.9696, 1.0011, 1.0296, 1.055, 1.0775, 1.0971, 1.1139,
		1.1279, 1.1394, 1.1484, 1.1551, 1.1597, 1.1623, 1.163, 1.1621, 1.1598, 1.1561,
		1.1512, 1.1454, 1.1387, 1.1313, 1.1234, 1.115, 1.1063, 1.0974, 1.0884, 1.0794,
		1.0706, 1.0619, 1.0534, 1.0452, 1.0374, 1.03, 1.0229, 1.0164, 1.0103, 1.0047,
		0.9996, 0.9949, 0.9908, 0.9872, 0.984, 0.9813, 0.979, 0.9772, 0.9757, 0.9747,
		0.9739, 0.9735, 0.9734, 0.9736, 0.974, 0.9746, 0.9754, 0.9764, 0.9774, 0.9787,
		0.98, 0.9813, 0.9827, 0.9842, 0.9857, 0.9871, 0.9886, 0.99, 0.9914, 0.9927,
		0.994, 0.9952, 0.9963, 0.9974, 0.9984, 0.9993, 1.0001, 1.0009, 1.0015, 1.0021,
		1.0026, 1.0031, 1.0034, 1.0037, 1.004, 1.0041, 1.0043, 1, 1, 1,
	)
)

// UserBubbleArriveTransform 计算用户消息气泡入场在时刻 elapsed 下的位移与缩放，
// 严格对齐旧 Plume：450ms、cubic-bezier(0.34, 1.3, 0.64, 1)、translateY(6px) scale(0.92) -> 原位、无淡入。
func UserBubbleArriveTransform(elapsed time.Duration) (y, scale float32, done bool) {
	if elapsed <= 0 {
		return 6, 0.92, false
	}
	if elapsed >= UserBubbleArriveDuration {
		return 0, 1, true
	}
	frac := float32(elapsed) / float32(UserBubbleArriveDuration)
	p := EasePlumeOvershoot(frac)
	return 6 * (1 - p), 0.92 + 0.08*p, false
}

// ReplyEntranceOffset 计算助手首帧正文阻尼弹簧上浮在时刻 elapsed 下的纵向偏移（px）。
// 仅输出纯位移，不叠加透明度淡入，避免与流式正文自带的逐字淡入产生双重发虚。
func ReplyEntranceOffset(elapsed time.Duration) (y float32, done bool) {
	if elapsed <= 0 {
		return ReplyEntranceOffsetY, false
	}
	if elapsed >= ReplyEntranceDuration {
		return 0, true
	}
	frac := float32(elapsed) / float32(ReplyEntranceDuration)
	return ReplyEntranceOffsetY * (1 - EaseReplySpring(frac)), false
}
