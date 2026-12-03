// thinking_orb_render.go 实现 Web 形态帧生成、情绪调度入口及 GPU/CPU 双轨无损绘制。
package thinking

import (
	"math"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"
)

// orbFrameWeb 对齐 thinking-orbs 的 frameWeb（connecting：3D 星座节点、动态连线与信号脉冲）。
func orbFrameWeb(size, t float64, o orbOpts, pre *orbPrecomputed, scratch *orbRenderScratch) orbFrame {
	cx, cy := size/2, size/2
	R := size / 2 * 0.8 * o.spread
	proj := orbNewProj(t*0.12, 0.32, cx, cy, R)
	rs := orbRadiusScale(size, o.rsPow)
	nodeN := len(pre.fibDirs)
	thr := o.thr
	thrSq := thr * thr
	invThr := 1.0 / thr
	nodeR := o.nodeR
	nodeRDepth := o.nodeRDepth

	var nodesBuf, projBuf [64][3]float64
	nodes := nodesBuf[:0]
	projected := projBuf[:0]
	if nodeN > len(nodesBuf) {
		nodes = make([][3]float64, nodeN)
		projected = make([][3]float64, nodeN)
	} else {
		nodes = nodesBuf[:nodeN]
		projected = projBuf[:nodeN]
	}
	t24, t21, t27 := t*0.24, t*0.21, t*0.27
	for i := 0; i < nodeN; i++ {
		d := pre.fibDirs[i]
		fi := float64(i)
		x := d[0] + 0.6*(orbVnoise(fi*0.31+9, t24)-0.5)
		y := d[1] + 0.6*(orbVnoise(fi*0.53+27, t21)-0.5)
		z := d[2] + 0.6*(orbVnoise(fi*0.77+55, t27)-0.5)
		invL := 1.0 / math.Sqrt(x*x+y*y+z*z)
		nx, ny, nz := x*invL, y*invL, z*invL
		nodes[i] = [3]float64{nx, ny, nz}
		px, py, pz := proj.project(nx, ny, nz)
		projected[i] = [3]float64{px, py, pz}
	}

	lines := scratch.resetLines(nodeN * 3)
	dots := scratch.resetDots(nodeN + o.signals)
	lineW := max(0.6, o.lineW*rs)
	for i := 0; i < nodeN; i++ {
		ni := nodes[i]
		pi := projected[i]
		for j := i + 1; j < nodeN; j++ {
			nj := nodes[j]
			dx := ni[0] - nj[0]
			dy := ni[1] - nj[1]
			dz := ni[2] - nj[2]
			distSq := dx*dx + dy*dy + dz*dz
			if distSq >= thrSq {
				continue
			}
			dist := math.Sqrt(distSq)
			pj := projected[j]
			depth := ((pi[2]+pj[2])*0.5 + 1) * 0.5
			lines = append(lines, orbLine{
				x1: pi[0], y1: pi[1], x2: pj[0], y2: pj[1],
				white: 0.42,
				a:     (1 - dist*invThr) * (0.3 + 0.55*depth),
				w:     lineW,
			})
		}
	}
	t14 := t * 1.4
	for i := 0; i < nodeN; i++ {
		pi := projected[i]
		depth := (pi[2] + 1) * 0.5
		pulse := 1 + 0.25*math.Sin(t14+float64(i)*2.7)
		dots = append(dots, orbDot{
			x: pi[0], y: pi[1], z: pi[2],
			r:     (nodeR + nodeRDepth*depth) * pulse * rs,
			white: 0.55 - 0.45*depth,
			a:     1,
		})
	}
	t55 := t * 0.55
	fNodeN := float64(nodeN)
	for s := 0; s < o.signals; s++ {
		fs := float64(s)
		phase := t55 + fs*7.31
		seg := math.Floor(phase)
		a := min(nodeN-1, int(math.Floor(orbHashD(seg, fs*3.1+1.7)*fNodeN)))
		b := min(nodeN-1, int(math.Floor(orbHashD(seg, fs*5.7+4.2)*fNodeN)))
		if a == b || nodeN == 0 {
			continue
		}
		f := phase - seg
		x := orbLerp(nodes[a][0], nodes[b][0], f)
		y := orbLerp(nodes[a][1], nodes[b][1], f)
		z := orbLerp(nodes[a][2], nodes[b][2], f)
		l := max(1e-6, math.Sqrt(x*x+y*y+z*z))
		px, py, zr := proj.project(x/l, y/l, z/l)
		depth := (zr + 1) * 0.5
		dots = append(dots, orbDot{
			x: px, y: py, z: zr,
			r:     (nodeR*1.5 + nodeRDepth*depth) * rs,
			white: 0.05,
			a:     0.5 + 0.5*depth,
		})
	}
	return scratch.finalize(dots, lines, o.rMin)
}

// buildThinkingOrbFrame 计算指定 mood、尺寸和时刻（已乘或未乘 speed 的引擎时间 t）的几何帧。
func buildThinkingOrbFrame(mood string, size, t float64) orbFrame {
	resolved := resolveOrbPreset(mood, size)
	return buildThinkingOrbFrameInto(&resolved, size, t, nil)
}

// buildThinkingOrbFrameInto 复用调用方 scratch 缓冲计算一帧思考球几何体，运行时热路径零堆分配。
func buildThinkingOrbFrameInto(resolved *orbResolved, size, t float64, scratch *orbRenderScratch) orbFrame {
	switch resolved.mode {
	case "orbits":
		return orbFrameOrbits(size, t, resolved.opts, &resolved.pre, scratch)
	case "globe":
		return orbFrameGlobe(size, t, resolved.opts, &resolved.pre, scratch)
	case "rubik":
		return orbFrameRubik(size, t, resolved.opts, &resolved.pre, scratch)
	case "wave":
		return orbFrameWave(size, t, resolved.opts, &resolved.pre, scratch)
	case "web":
		return orbFrameWeb(size, t, resolved.opts, &resolved.pre, scratch)
	case "braid":
		return orbFrameBraid(size, t, resolved.opts, &resolved.pre, scratch)
	case "ribbon", "ring":
		return orbFrameRibbon(size, t, resolved.opts, &resolved.pre, scratch)
	case "morph":
		return orbFrameMorph(size, t, resolved.opts, scratch)
	default:
		return orbFrameRibbon(size, t, resolved.opts, &resolved.pre, scratch)
	}
}

// paintThinkingOrbFrame 把一帧 thinking-orbs 几何体以纯单色灰白抗锯齿绘制到指定矩形区域，
// 灰阶随连续 darkMix（0=浅色，1=深色）平滑插值。
func paintThinkingOrbFrame(painter *ui.Painter, box ui.Rect, frame orbFrame, darkMix float32) {
	paintThinkingOrbFrameWithScratch(painter, box, frame, darkMix, nil)
}

// paintThinkingOrbFrameWithScratch 在 GPU 路径走零分配实例化 SDF 着色器（无连线时走无分支 5-float 圆点着色器），
// 在软件后端走等价解析 SDF 原生 Go 光栅化，彻底避开 Kage CPU 字节码解释器开销。
func paintThinkingOrbFrameWithScratch(painter *ui.Painter, box ui.Rect, frame orbFrame, darkMix float32, scratch *orbRenderScratch) {
	total := len(frame.lines) + len(frame.dots)
	if total == 0 {
		return
	}
	if !painter.Accelerated() {
		paintThinkingOrbRaster(painter, box, frame, darkMix, scratch)
		return
	}
	scale := painter.Scale()
	if scale <= 0 {
		scale = 1
	}
	invScale := float32(1.0) / scale
	pad := invScale

	if len(frame.lines) == 0 {
		const stride = 5
		rects, data := scratch.resetInstances(len(frame.dots), stride)
		for i := range frame.dots {
			d := frame.dots[i]
			cx := box.X + float32(d.x)
			cy := box.Y + float32(d.y)
			rad := float32(d.r)
			minX, minY := cx-rad-pad, cy-rad-pad
			maxX, maxY := cx+rad+pad, cy+rad+pad
			qx0 := float32(math.Floor(float64(minX*scale))) * invScale
			qy0 := float32(math.Floor(float64(minY*scale))) * invScale
			qx1 := float32(math.Ceil(float64(maxX*scale))) * invScale
			qy1 := float32(math.Ceil(float64(maxY*scale))) * invScale
			if qx1 <= qx0 || qy1 <= qy0 {
				continue
			}
			rects = append(rects, ui.Rect{X: qx0, Y: qy0, W: qx1 - qx0, H: qy1 - qy0})
			data = append(data, cx-qx0, cy-qy0, rad, orbInkGray(d.white, darkMix), float32(min(1, max(0, d.a))))
		}
		scratch.saveInstances(rects, data)
		if len(rects) == 0 {
			return
		}
		thinkingOrbDotShader.DrawInstances(painter, shader.Instances{
			Rects:  rects,
			Data:   data,
			Stride: stride,
		}, shader.Options{})
		return
	}

	const stride = 7
	rects, data := scratch.resetInstances(total, stride)
	pushPrimitive := func(ax, ay, bx, by, rad, gray, alpha float32) {
		minX := min(ax, bx) - rad - pad
		minY := min(ay, by) - rad - pad
		maxX := max(ax, bx) + rad + pad
		maxY := max(ay, by) + rad + pad
		qx0 := float32(math.Floor(float64(minX*scale))) * invScale
		qy0 := float32(math.Floor(float64(minY*scale))) * invScale
		qx1 := float32(math.Ceil(float64(maxX*scale))) * invScale
		qy1 := float32(math.Ceil(float64(maxY*scale))) * invScale
		if qx1 <= qx0 || qy1 <= qy0 {
			return
		}
		rects = append(rects, ui.Rect{X: qx0, Y: qy0, W: qx1 - qx0, H: qy1 - qy0})
		data = append(data, ax-qx0, ay-qy0, bx-qx0, by-qy0, rad, gray, alpha)
	}
	for i := range frame.lines {
		l := frame.lines[i]
		pushPrimitive(
			box.X+float32(l.x1), box.Y+float32(l.y1),
			box.X+float32(l.x2), box.Y+float32(l.y2),
			float32(l.w)*0.5,
			orbInkGray(l.white, darkMix),
			float32(min(1, max(0, l.a))),
		)
	}
	for i := range frame.dots {
		d := frame.dots[i]
		cx := box.X + float32(d.x)
		cy := box.Y + float32(d.y)
		pushPrimitive(
			cx, cy, cx, cy,
			float32(d.r),
			orbInkGray(d.white, darkMix),
			float32(min(1, max(0, d.a))),
		)
	}
	scratch.saveInstances(rects, data)
	if len(rects) == 0 {
		return
	}
	thinkingOrbShader.DrawInstances(painter, shader.Instances{
		Rects:  rects,
		Data:   data,
		Stride: stride,
	}, shader.Options{})
}

// orbFinalizeFrameInto 原地过滤不可见点线并使用零闭包特化稳定排序，避免每帧分配与泛型比较开销。
func orbFinalizeFrameInto(dots []orbDot, lines []orbLine, sortTmp *[]orbDot, rMin float64) orbFrame {
	if rMin <= 0 {
		rMin = 0.3
	}
	n := 0
	sorted := true
	var prevZ float64
	for i := range dots {
		d := dots[i]
		if d.a < 0.02 {
			continue
		}
		if d.r < rMin {
			d.r = rMin
		}
		if n > 0 && d.z < prevZ {
			sorted = false
		}
		prevZ = d.z
		dots[n] = d
		n++
	}
	dots = dots[:n]
	if !sorted && n > 1 {
		orbStableSortDots(dots, sortTmp)
	}

	ln := 0
	for i := range lines {
		l := lines[i]
		if l.a < 0.02 {
			continue
		}
		lines[ln] = l
		ln++
	}
	return orbFrame{dots: dots, lines: lines[:ln]}
}

func orbStableSortDots(dots []orbDot, tmpPtr *[]orbDot) {
	n := len(dots)
	const run = 16
	for start := 0; start < n; start += run {
		end := min(start+run, n)
		for i := start + 1; i < end; i++ {
			cur := dots[i]
			j := i - 1
			for j >= start && dots[j].z > cur.z {
				dots[j+1] = dots[j]
				j--
			}
			dots[j+1] = cur
		}
	}
	if n <= run {
		return
	}
	var tmp []orbDot
	if tmpPtr != nil {
		if cap(*tmpPtr) < n {
			*tmpPtr = make([]orbDot, n)
		}
		tmp = (*tmpPtr)[:n]
	} else {
		tmp = make([]orbDot, n)
	}
	src, dst := dots, tmp
	for width := run; width < n; width *= 2 {
		for left := 0; left < n; left += 2 * width {
			mid := min(left+width, n)
			right := min(left+2*width, n)
			if mid >= right || src[mid-1].z <= src[mid].z {
				copy(dst[left:right], src[left:right])
				continue
			}
			i, j, k := left, mid, left
			for i < mid && j < right {
				if src[i].z <= src[j].z {
					dst[k] = src[i]
					i++
				} else {
					dst[k] = src[j]
					j++
				}
				k++
			}
			for i < mid {
				dst[k] = src[i]
				i++
				k++
			}
			for j < right {
				dst[k] = src[j]
				j++
				k++
			}
		}
		src, dst = dst, src
	}
	if &src[0] != &dots[0] {
		copy(dots, src)
	}
}
