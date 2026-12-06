// animated_icon.go 参考 Lucide Animated 提供克制丝滑的原生分段 SVG 悬停微动效图标原语。
// 所有子图层共享 24×24 坐标系与 1.85 线宽：静息态与原 Lucide 图标像素级一致，悬停时按部件语义弹簧联动，
// 开启减少动态效果（reduced=true）时自动退回单层静态图标。
package action

import (
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func animSVG(body string) *ui.SVG {
	return ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.85" stroke-linecap="round" stroke-linejoin="round">` + body + `</svg>`))
}

var (
	// 对话气泡：前气泡 + 后气泡
	animChatFront = animSVG(`<path d="M14 9a2 2 0 0 1-2 2H6l-4 4V4a2 2 0 0 1 2-2h8a2 2 0 0 1 2 2z"/>`)
	animChatBack  = animSVG(`<path d="M18 9h2a2 2 0 0 1 2 2v11l-4-4h-6a2 2 0 0 1-2-2v-1"/>`)

	// 插件市场：屋檐遮阳篷 + 店身门框
	animStoreAwning = animSVG(`<path d="m2 7 4.41-4.41A2 2 0 0 1 7.83 2h8.34a2 2 0 0 1 1.42.59L22 7"/><path d="M2 7h20"/><path d="M22 7v3a2 2 0 0 1-2 2a2.7 2.7 0 0 1-1.59-.63.7.7 0 0 0-.82 0A2.7 2.7 0 0 1 16 12a2.7 2.7 0 0 1-1.59-.63.7.7 0 0 0-.82 0A2.7 2.7 0 0 1 12 12a2.7 2.7 0 0 1-1.59-.63.7.7 0 0 0-.82 0A2.7 2.7 0 0 1 8 12a2.7 2.7 0 0 1-1.59-.63.7.7 0 0 0-.82 0A2.7 2.7 0 0 1 4 12a2 2 0 0 1-2-2V7"/>`)
	animStoreBody   = animSVG(`<path d="M4 12v8a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2v-8"/><path d="M15 22v-4a2 2 0 0 0-2-2h-2a2 2 0 0 0-2 2v4"/>`)

	// PR 拉取请求：左侧主干 + 右侧合入箭头枝
	animPRTrunk  = animSVG(`<circle cx="5" cy="6" r="3"/><path d="M5 9v12"/>`)
	animPRBranch = animSVG(`<circle cx="19" cy="18" r="3"/><path d="m15 9-3-3 3-3"/><path d="M12 6h5a2 2 0 0 1 2 2v7"/>`)

	// 定时任务时钟：表盘 + 分针 + 时针
	animClockDial   = animSVG(`<circle cx="12" cy="12" r="10"/>`)
	animClockMinute = animSVG(`<path d="M12 6v6"/>`)
	animClockHour   = animSVG(`<path d="m12 12 4 2"/>`)

	// 画廊图片文档：文档外框 + 太阳圆点 + 山峦
	animFileImageFrame = animSVG(`<path d="M15 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V7Z"/><path d="M14 2v4a2 2 0 0 0 2 2h4"/>`)
	animFileImageSun   = animSVG(`<circle cx="10" cy="12" r="2"/>`)
	animFileImageHill  = animSVG(`<path d="m20 17-1.296-1.296a2.41 2.41 0 0 0-3.408 0L9 22"/>`)

	// SSH 主机机架：上机架 + 下机架
	animServerTop    = animSVG(`<rect width="20" height="8" x="2" y="2" rx="2" ry="2"/><line x1="6" x2="6.01" y1="6" y2="6"/>`)
	animServerBottom = animSVG(`<rect width="20" height="8" x="2" y="14" rx="2" ry="2"/><line x1="6" x2="6.01" y1="18" y2="18"/>`)

	// 通知铃铛：铃身 + 铃舌
	animBellBody    = animSVG(`<path d="M3.262 15.326A1 1 0 0 0 4 17h16a1 1 0 0 0 .74-1.673C19.41 13.956 18 12.499 18 8A6 6 0 0 0 6 8c0 4.499-1.411 5.956-2.738 7.326"/>`)
	animBellClapper = animSVG(`<path d="M10.268 21a2 2 0 0 0 3.464 0"/>`)

	// 更新下载：托盘 + 下降箭头
	animDownloadTray  = animSVG(`<path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4"/>`)
	animDownloadArrow = animSVG(`<polyline points="7 10 12 15 17 10"/><line x1="12" x2="12" y1="15" y2="3"/>`)

	// 多层叠加：顶层 + 中层 + 底层
	animLayersTop = animSVG(`<path d="m12.83 2.18a2 2 0 0 0-1.66 0L2.6 6.08a1 1 0 0 0 0 1.83l8.58 3.91a2 2 0 0 0 1.66 0l8.58-3.9a1 1 0 0 0 0-1.83Z"/>`)
	animLayersMid = animSVG(`<path d="m22 12.65-9.17 4.16a2 2 0 0 1-1.66 0L2 12.65"/>`)
	animLayersBot = animSVG(`<path d="m22 17.65-9.17 4.16a2 2 0 0 1-1.66 0L2 17.65"/>`)

	// 弹簧动效参数（对齐 Lucide Animated 克制而带物理回弹的手感，兼顾快速收敛零持续重绘）
	iconSpringSnappy = ui.Animation{Spring: ui.SpringOptions{Duration: 280 * time.Millisecond, Bounce: 0.20}}
	iconSpringBouncy = ui.Animation{Spring: ui.SpringOptions{Duration: 320 * time.Millisecond, Bounce: 0.28}}
	iconSpringSmooth = ui.Animation{Spring: ui.SpringOptions{Duration: 320 * time.Millisecond, Bounce: 0.12}}
)

type iconMotionLayer struct {
	suffix   string
	svg      *ui.SVG
	originX  float32
	originY  float32
	hasOrig  bool
	hoverPos ui.Pose
	anim     ui.Animation
}

// animatedIconLayers 按 Lucide 图标指针返回分段微动效图层表；未匹配时返回 nil 走通用轻浮兜底。
func animatedIconLayers(icon *ui.SVG) []iconMotionLayer {
	switch icon {
	case icons.MessagesSquare:
		return []iconMotionLayer{
			{suffix: "back", svg: animChatBack, hoverPos: ui.Pose{X: 0.9, Y: 0.7}, anim: iconSpringSnappy},
			{suffix: "front", svg: animChatFront, hoverPos: ui.Pose{X: -0.9, Y: -0.7}, anim: iconSpringSnappy},
		}
	case icons.Store:
		return []iconMotionLayer{
			{suffix: "body", svg: animStoreBody, hoverPos: ui.Pose{Y: 0.35}, anim: iconSpringSnappy},
			{suffix: "awning", svg: animStoreAwning, originX: 0.5, originY: 0.35, hasOrig: true, hoverPos: ui.Pose{Y: -1.1, Scale: 1.03}, anim: iconSpringBouncy},
		}
	case icons.GitPullRequestArrow:
		return []iconMotionLayer{
			{suffix: "trunk", svg: animPRTrunk, hoverPos: ui.Pose{Y: -0.4}, anim: iconSpringSnappy},
			{suffix: "branch", svg: animPRBranch, hoverPos: ui.Pose{X: -1.15}, anim: iconSpringBouncy},
		}
	case icons.Clock:
		return []iconMotionLayer{
			{suffix: "dial", svg: animClockDial, hoverPos: ui.Pose{}, anim: iconSpringSmooth},
			{suffix: "hour", svg: animClockHour, originX: 0.5, originY: 0.5, hasOrig: true, hoverPos: ui.Pose{Rotate: 63}, anim: iconSpringSmooth},
			{suffix: "minute", svg: animClockMinute, originX: 0.5, originY: 0.5, hasOrig: true, hoverPos: ui.Pose{Rotate: 90}, anim: iconSpringSnappy},
		}
	case icons.FileImage:
		return []iconMotionLayer{
			{suffix: "frame", svg: animFileImageFrame, hoverPos: ui.Pose{}, anim: iconSpringSnappy},
			{suffix: "hill", svg: animFileImageHill, hoverPos: ui.Pose{Y: -0.55}, anim: iconSpringSnappy},
			{suffix: "sun", svg: animFileImageSun, originX: 0.42, originY: 0.5, hasOrig: true, hoverPos: ui.Pose{X: 0.65, Y: -0.95, Scale: 1.08}, anim: iconSpringBouncy},
		}
	case icons.Server:
		return []iconMotionLayer{
			{suffix: "top", svg: animServerTop, hoverPos: ui.Pose{Y: -0.85}, anim: iconSpringSnappy},
			{suffix: "bot", svg: animServerBottom, hoverPos: ui.Pose{Y: 0.85}, anim: iconSpringSnappy},
		}
	case icons.Search:
		return []iconMotionLayer{
			{suffix: "lens", svg: icons.Search, originX: 0.46, originY: 0.46, hasOrig: true, hoverPos: ui.Pose{X: -0.75, Y: -0.75, Rotate: -8, Scale: 1.05}, anim: iconSpringBouncy},
		}
	case icons.Bell:
		return []iconMotionLayer{
			{suffix: "clapper", svg: animBellClapper, originX: 0.5, originY: 0.2, hasOrig: true, hoverPos: ui.Pose{X: 0.9, Rotate: -18}, anim: iconSpringBouncy},
			{suffix: "body", svg: animBellBody, originX: 0.5, originY: 0.12, hasOrig: true, hoverPos: ui.Pose{Rotate: -13}, anim: iconSpringBouncy},
		}
	case icons.Download:
		return []iconMotionLayer{
			{suffix: "tray", svg: animDownloadTray, hoverPos: ui.Pose{Y: 0.35}, anim: iconSpringSnappy},
			{suffix: "arrow", svg: animDownloadArrow, hoverPos: ui.Pose{Y: 1.55}, anim: iconSpringBouncy},
		}
	case icons.Settings:
		return []iconMotionLayer{
			{suffix: "cog", svg: icons.Settings, originX: 0.5, originY: 0.5, hasOrig: true, hoverPos: ui.Pose{Rotate: 60}, anim: iconSpringSmooth},
		}
	case icons.Layers:
		return []iconMotionLayer{
			{suffix: "bot", svg: animLayersBot, hoverPos: ui.Pose{Y: 1.1}, anim: iconSpringSnappy},
			{suffix: "mid", svg: animLayersMid, hoverPos: ui.Pose{}, anim: iconSpringSnappy},
			{suffix: "top", svg: animLayersTop, hoverPos: ui.Pose{Y: -1.1}, anim: iconSpringSnappy},
		}
	default:
		return nil
	}
}

// AnimatedIcon 渲染支持 Lucide Animated 风格悬停微动效的矢量图标。
// key 用于绑定各分段图层的持久动画通道；reduced 为 true 时退回单层静态绘制。
func AnimatedIcon(c *ui.Context, key string, icon *ui.SVG, size float32, fg ui.Color, hovered, reduced bool) {
	if icon == nil {
		return
	}
	if reduced {
		ui.Icon(c.Key(key+"-static"), icon).Size(size, size).TextColor(fg)
		return
	}
	layers := animatedIconLayers(icon)
	if len(layers) == 0 {
		ic := ui.Icon(c.Key(key+"-glyph"), icon).Size(size, size).TextColor(fg)
		pose := ui.Pose{}
		if hovered {
			pose = ui.Pose{Y: -0.6, Scale: 1.06}
		}
		theme.AnimatePoseOrInstant(ic, pose, iconSpringSnappy, false)
		return
	}
	ui.Box(c.Key(key+"-stage")).Size(size, size).Center().Children(func() {
		for _, layer := range layers {
			el := ui.Icon(c.Key(key+"-"+layer.suffix), layer.svg).Absolute().Left(0).Top(0).Size(size, size).TextColor(fg)
			if layer.hasOrig {
				el.TransformOrigin(layer.originX, layer.originY)
			}
			pose := ui.Pose{}
			if hovered {
				pose = layer.hoverPos
			}
			theme.AnimatePoseOrInstant(el, pose, layer.anim, false)
		}
	})
}
