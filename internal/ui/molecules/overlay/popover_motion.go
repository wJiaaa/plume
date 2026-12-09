// popover_motion.go 提供锚点浮层的定位参数计算、列边界预测与入/退场规格拆分辅助函数。
package overlay

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"
)

func popoverPlacement(placement PopoverPlacement, align PopoverAlign, gap float32) ui.Placement {
	side := ui.SideTop
	switch placement {
	case PlacementBottom:
		side = ui.SideBottom
	case PlacementRight:
		side = ui.SideRight
	}
	al := style.Start
	switch align {
	case AlignCenter:
		al = style.Center
	case AlignEnd:
		al = style.End
	}
	return ui.Placement{Side: side, Align: al, Offset: gap, EdgeMargin: PopoverEdgeMargin}
}

// PopoverMotion 返回与首选方向匹配且可随 AttachTo 翻边自动镜像的 MyGo 1.0 浮层过渡规格。
// 显式关闭 Scale（保留位移与淡入淡出），避免宽屏大坐标下与 Opacity 离屏组叠加触发 CPU ClipMask 与 Metal 纹理堆积。
func PopoverMotion(placement PopoverPlacement) motion.Spec {
	sp := motion.PopoverSpec()
	sp.Transition.Flip = true
	offsetAttr := style.Of(style.Y(-6), style.Opacity(0))
	switch placement {
	case PlacementTop:
		offsetAttr = style.Of(style.Y(6), style.Opacity(0))
	case PlacementRight:
		offsetAttr = style.Of(style.X(-6), style.Opacity(0))
	}
	sp.Enter, sp.Exit, sp.HasEnter, sp.HasExit = offsetAttr, offsetAttr, true, true
	return sp
}

// splitPopoverMotion 将浮层动效拆为外层 AttachTo 根节点专用的 Enter 规格与内层卡片容器专用的 Exit 规格：
// MyGo 1.0 的 enters()/flipEnter() 只作用于 AttachTo 根节点 l.root，而 leaveLayer() 会先删除 l.root 下无 Exit 的子节点；
// 拆分后打开仍保留自动翻边 Enter，关闭时由内层 card 整体退场，完整保留 Header/Body/Footer 内容不再闪出空壳。
func splitPopoverMotion(sp motion.Spec, noExit bool) (enterSpec, exitSpec motion.Spec) {
	enterSpec = sp
	enterSpec.HasExit = false
	enterSpec.Exit = style.Attr{}
	enterSpec.Transition.ExitDuration = 0

	exitSpec = sp
	exitSpec.HasEnter = false
	exitSpec.Enter = style.Attr{}
	exitSpec.Transition.Flip = false
	if noExit {
		exitSpec.HasExit = false
		exitSpec.Exit = style.Attr{}
		exitSpec.Transition.ExitDuration = 0
	}
	return enterSpec, exitSpec
}

func predictAttachAlongAxis(t0, tsize, at, self, size, limit, edge float32) float32 {
	pos := func(a, s float32) float32 { return t0 + a*tsize - s*size }
	over := func(v float32) float32 {
		return max(float32(0), edge-v) + max(float32(0), v+size-(limit-edge))
	}
	p := pos(at, self)
	if over(p) > 0 {
		if q := pos(1-at, 1-self); over(q) < over(p) {
			p = q
		}
	}
	if over(p) > 0 {
		p = max(edge, min(p, limit-edge-size))
	}
	return p
}

func alignFraction(align PopoverAlign) float32 {
	switch align {
	case AlignCenter:
		return 0.5
	case AlignEnd:
		return 1
	default:
		return 0
	}
}
