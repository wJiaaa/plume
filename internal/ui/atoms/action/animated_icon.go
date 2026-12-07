// animated_icon.go 参考 Lucide Animated（lucide-animated.com）提供全站原生分段 SVG 悬停微动效引擎。
// 所有子图层共享 24×24 坐标系与 1.85 线宽：静息态与原 Lucide 图标像素级重合，悬停时按物理部件语义做克制弹簧联动，
// 开启减少动态效果（reduced=true）时自动退回单层静态绘制，零多余重绘。
package action

import (
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func animSVG(body string) *ui.SVG {
	return ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.85" stroke-linecap="round" stroke-linejoin="round">` + body + `</svg>`))
}

var (
	// 弹簧动效参数（对齐 Lucide Animated 克制而带物理回弹的手感，兼顾快速收敛零持续重绘）
	iconSpringSnappy = ui.Animation{Spring: ui.SpringOptions{Duration: 260 * time.Millisecond, Bounce: 0.22}}
	iconSpringBouncy = ui.Animation{Spring: ui.SpringOptions{Duration: 310 * time.Millisecond, Bounce: 0.28}}
	iconSpringSmooth = ui.Animation{Spring: ui.SpringOptions{Duration: 320 * time.Millisecond, Bounce: 0.14}}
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

// animatedIconLayers 按 Lucide 图标指针返回部件级分段微动效图层表；未命中时返回 nil 走通用轻浮兜底。
func animatedIconLayers(icon *ui.SVG) []iconMotionLayer {
	if layers := animatedCoreIconLayers(icon); len(layers) > 0 {
		return layers
	}
	if layers := animatedUIIconLayers(icon); len(layers) > 0 {
		return layers
	}
	return animatedExtIconLayers(icon)
}

// HasAnimatedLayers 报告指定 Lucide 图标是否具备专属多部件路径级微动效定义。
func HasAnimatedLayers(icon *ui.SVG) bool {
	return len(animatedIconLayers(icon)) > 0
}

// scaleIconMotionPose 按实际图标渲染尺寸自适应缩放位移幅度，保证 11px 迷你钮到 24px 大图标位移比例统一和谐。
func scaleIconMotionPose(p ui.Pose, size float32) ui.Pose {
	if p.X == 0 && p.Y == 0 {
		return p
	}
	k := size / 16
	if k < 0.72 {
		k = 0.72
	} else if k > 1.25 {
		k = 1.25
	}
	p.X *= k
	p.Y *= k
	return p
}

// AnimatedIcon 渲染支持 Lucide Animated 风格悬停微动效的矢量图标。
// 未触碰前以单层静态图标零开销绘制（与原 Lucide 100% 像素一致），首次悬停时按部件懒展开并从零位起播弹簧联动，
// reduced 为 true 时始终退回单层静态绘制。
func AnimatedIcon(c *ui.Context, key string, icon *ui.SVG, size float32, fg ui.Color, hovered, reduced bool) {
	if icon == nil {
		return
	}
	if reduced {
		ui.Icon(c.Key(key+"-static"), icon).Size(size, size).TextColor(fg).Shrink(0)
		return
	}
	stage := ui.Box(c.Key(key+"-stage")).Size(size, size).Center().Shrink(0)
	activated := ui.Local(stage, "anim-activated", func() bool { return false })
	deactAt := ui.Local(stage, "anim-deact-at", func() time.Time { return time.Time{} })
	justActivated := false
	if hovered {
		*deactAt = time.Time{}
		if !*activated {
			*activated = true
			justActivated = true
			c.AnimationFrame()
		}
	} else if *activated {
		if deactAt.IsZero() {
			*deactAt = c.Now().Add(650 * time.Millisecond)
			c.After(650 * time.Millisecond)
		} else if !c.Now().Before(*deactAt) {
			*activated = false
			*deactAt = time.Time{}
		}
	}
	if !*activated {
		stage.Children(func() {
			ui.Icon(c.Key(key+"-idle"), icon).Size(size, size).TextColor(fg)
		})
		return
	}
	layers := animatedIconLayers(icon)
	if len(layers) == 0 {
		stage.Children(func() {
			ic := ui.Icon(c.Key(key+"-glyph"), icon).Size(size, size).TextColor(fg)
			pose := ui.Pose{}
			if hovered && !justActivated {
				pose = scaleIconMotionPose(ui.Pose{Y: -0.6, Scale: 1.06}, size)
			}
			theme.AnimatePoseOrInstant(ic, pose, iconSpringSnappy, false)
		})
		return
	}
	stage.Children(func() {
		for _, layer := range layers {
			el := ui.Icon(c.Key(key+"-"+layer.suffix), layer.svg).Absolute().Left(0).Top(0).Size(size, size).TextColor(fg)
			if layer.hasOrig {
				el.TransformOrigin(layer.originX, layer.originY)
			}
			pose := ui.Pose{}
			if hovered && !justActivated {
				pose = scaleIconMotionPose(layer.hoverPos, size)
			}
			theme.AnimatePoseOrInstant(el, pose, layer.anim, false)
		}
	})
}
