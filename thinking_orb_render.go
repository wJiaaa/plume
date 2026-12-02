// thinking_orb_render.go 实现 Web 形态帧生成、情绪调度入口及像素对齐 GPU 实例化绘制。
package main

import (
	"math"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"
)

// orbFrameWeb 对齐 thinking-orbs 的 frameWeb（connecting：3D 星座节点、动态连线与信号脉冲）。
func orbFrameWeb(size, t float64, o orbOpts) orbFrame {
	cx, cy := size/2, size/2
	R := size / 2 * 0.8 * o.spread
	pt := orbMakeProj(t*0.12, 0.32, cx, cy, R)
	rs := orbRadiusScale(size, o.rsPow)
	nodeN := o.nodeN
	thr := o.thr
	nodeR := o.nodeR
	nodeRDepth := o.nodeRDepth

	nodes := make([][3]float64, nodeN)
	for i := 0; i < nodeN; i++ {
		d := orbFibDir(i, nodeN)
		fi := float64(i)
		x := d[0] + 0.3*(orbVnoise(fi*0.31+9, t*0.24)-0.5)*2
		y := d[1] + 0.3*(orbVnoise(fi*0.53+27, t*0.21)-0.5)*2
		z := d[2] + 0.3*(orbVnoise(fi*0.77+55, t*0.27)-0.5)*2
		l := math.Sqrt(x*x + y*y + z*z)
		nodes[i] = [3]float64{x / l, y / l, z / l}
	}

	var lines []orbLine
	dots := make([]orbDot, 0, nodeN+o.signals)
	lineW := max(0.6, o.lineW*rs)
	for i := 0; i < nodeN; i++ {
		for j := i + 1; j < nodeN; j++ {
			dx := nodes[i][0] - nodes[j][0]
			dy := nodes[i][1] - nodes[j][1]
			dz := nodes[i][2] - nodes[j][2]
			dist := math.Sqrt(dx*dx + dy*dy + dz*dz)
			if dist >= thr {
				continue
			}
			x1, y1, z1 := pt(nodes[i][0], nodes[i][1], nodes[i][2])
			x2, y2, z2 := pt(nodes[j][0], nodes[j][1], nodes[j][2])
			depth := ((z1+z2)/2 + 1) / 2
			lines = append(lines, orbLine{
				x1: x1, y1: y1, x2: x2, y2: y2,
				white: 0.42,
				a:     (1 - dist/thr) * (0.3 + 0.55*depth),
				w:     lineW,
			})
		}
	}
	for i := 0; i < nodeN; i++ {
		px, py, z := pt(nodes[i][0], nodes[i][1], nodes[i][2])
		depth := (z + 1) / 2
		pulse := 1 + 0.25*math.Sin(t*1.4+float64(i)*2.7)
		dots = append(dots, orbDot{
			x: px, y: py, z: z,
			r:     (nodeR + nodeRDepth*depth) * pulse * rs,
			white: 0.55 - 0.45*depth,
			a:     1,
		})
	}
	for s := 0; s < o.signals; s++ {
		fs := float64(s)
		seg := math.Floor(t*0.55 + fs*7.31)
		a := min(nodeN-1, int(math.Floor(orbHashD(seg, fs*3.1+1.7)*float64(nodeN))))
		b := min(nodeN-1, int(math.Floor(orbHashD(seg, fs*5.7+4.2)*float64(nodeN))))
		if a == b || nodeN == 0 {
			continue
		}
		f := orbFrac(t*0.55 + fs*7.31)
		x := orbLerp(nodes[a][0], nodes[b][0], f)
		y := orbLerp(nodes[a][1], nodes[b][1], f)
		z := orbLerp(nodes[a][2], nodes[b][2], f)
		l := max(1e-6, math.Sqrt(x*x+y*y+z*z))
		px, py, zr := pt(x/l, y/l, z/l)
		depth := (zr + 1) / 2
		dots = append(dots, orbDot{
			x: px, y: py, z: zr,
			r:     (nodeR*1.5 + nodeRDepth*depth) * rs,
			white: 0.05,
			a:     0.5 + 0.5*depth,
		})
	}
	return orbFinalizeFrame(dots, lines, o.rMin)
}

// buildThinkingOrbFrame 计算指定 mood、尺寸和时刻（已乘或未乘 speed 的引擎时间 t）的几何帧。
func buildThinkingOrbFrame(mood string, size, t float64) orbFrame {
	resolved := resolveOrbPreset(mood, size)
	switch resolved.mode {
	case "orbits":
		return orbFrameOrbits(size, t, resolved.opts)
	case "globe":
		return orbFrameGlobe(size, t, resolved.opts)
	case "rubik":
		return orbFrameRubik(size, t, resolved.opts)
	case "wave":
		return orbFrameWave(size, t, resolved.opts)
	case "web":
		return orbFrameWeb(size, t, resolved.opts)
	case "braid":
		return orbFrameBraid(size, t, resolved.opts)
	case "ribbon", "ring":
		return orbFrameRibbon(size, t, resolved.opts)
	case "morph":
		return orbFrameMorph(size, t, resolved.opts)
	default:
		return orbFrameRibbon(size, t, resolved.opts)
	}
}

// paintThinkingOrbFrame 把一帧 thinking-orbs 几何体以纯单色灰白抗锯齿绘制到指定矩形区域，
// 灰阶随连续 darkMix（0=浅色，1=深色）平滑插值。
func paintThinkingOrbFrame(painter *ui.Painter, box ui.Rect, frame orbFrame, darkMix float32) {
	total := len(frame.lines) + len(frame.dots)
	if total == 0 {
		return
	}
	scale := painter.Scale()
	if scale <= 0 {
		scale = 1
	}
	pad := float32(1.0) / scale

	const stride = 7
	rects := make([]ui.Rect, 0, total)
	data := make([]float32, 0, total*stride)

	pushPrimitive := func(ax, ay, bx, by, rad, gray, alpha float32) {
		minX := min(ax, bx) - rad - pad
		minY := min(ay, by) - rad - pad
		maxX := max(ax, bx) + rad + pad
		maxY := max(ay, by) + rad + pad

		// 按设备像素边界精确取整，保证 Painter.snap 对包围盒零误差，
		// 着色器内 pos 坐标与亚像素端点 (ax-qx0, ay-qy0) 完全对齐。
		qx0 := float32(math.Floor(float64(minX*scale))) / scale
		qy0 := float32(math.Floor(float64(minY*scale))) / scale
		qx1 := float32(math.Ceil(float64(maxX*scale))) / scale
		qy1 := float32(math.Ceil(float64(maxY*scale))) / scale
		if qx1 <= qx0 || qy1 <= qy0 {
			return
		}
		rects = append(rects, ui.Rect{X: qx0, Y: qy0, W: qx1 - qx0, H: qy1 - qy0})
		data = append(data, ax-qx0, ay-qy0, bx-qx0, by-qy0, rad, gray, alpha)
	}

	for _, l := range frame.lines {
		pushPrimitive(
			box.X+float32(l.x1), box.Y+float32(l.y1),
			box.X+float32(l.x2), box.Y+float32(l.y2),
			float32(l.w)*0.5,
			orbInkGray(l.white, darkMix),
			float32(min(1, max(0, l.a))),
		)
	}
	for _, d := range frame.dots {
		cx := box.X + float32(d.x)
		cy := box.Y + float32(d.y)
		pushPrimitive(
			cx, cy, cx, cy,
			float32(d.r),
			orbInkGray(d.white, darkMix),
			float32(min(1, max(0, d.a))),
		)
	}
	if len(rects) == 0 {
		return
	}
	thinkingOrbShader.DrawInstances(painter, shader.Instances{
		Rects:  rects,
		Data:   data,
		Stride: stride,
	}, shader.Options{})
}
