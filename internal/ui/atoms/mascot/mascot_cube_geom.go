// mascot_cube_geom.go 提供 Arc Cube 家族的纯 3D 向量变换、零 ClipPath 凸包圆角与 de Casteljau 切分面路径，
// 以及用于将表情严丝合缝贴合在 3D 立方体表面的 2D 仿射胶囊眼绘制原语。
package mascot

import (
	"math"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type vec3 struct {
	x, y, z float32
}

type cubeFaceDef struct {
	verts  [4]int // (TL, TR, BR, BL) 保证叉积指向外法线，且竖面直接提供仿射 (U, V) 基底
	isSide bool   // 是否为可贴脸的四个竖面之一
}

var cubeBaseVerts = [8]vec3{
	{-1, -1, -1}, // 0: LTB
	{+1, -1, -1}, // 1: RTB
	{+1, -1, +1}, // 2: RTF
	{-1, -1, +1}, // 3: LTF
	{-1, +1, +1}, // 4: LBF
	{+1, +1, +1}, // 5: RBF
	{+1, +1, -1}, // 6: RBB
	{-1, +1, -1}, // 7: LBB
}

var cubeFaces = [6]cubeFaceDef{
	{verts: [4]int{0, 1, 2, 3}, isSide: false}, // 0: 顶面 (0,-1,0)
	{verts: [4]int{4, 5, 6, 7}, isSide: false}, // 1: 底面 (0,+1,0)
	{verts: [4]int{3, 2, 5, 4}, isSide: true},  // 2: 正面 (0,0,+1)
	{verts: [4]int{2, 1, 6, 5}, isSide: true},  // 3: 右侧面 (+1,0,0)
	{verts: [4]int{1, 0, 7, 6}, isSide: true},  // 4: 背面 (0,0,-1)
	{verts: [4]int{0, 3, 4, 7}, isSide: true},  // 5: 左侧面 (-1,0,0)
}

type faceAffine struct {
	o, u, v vec2
	unit    float32
}

func (f faceAffine) pt(lu, lv float32) (float32, float32) {
	return f.o.x + lu*f.u.x + lv*f.v.x, f.o.y + lu*f.u.y + lv*f.v.y
}

func drawAffinePill(painter *ui.Painter, path *ui.Path, af faceAffine, cu, cv, w, h float32, col s.Color) {
	hw, hh := max(float32(0.03), w/2), max(float32(0.03), h/2)
	r := min(hw, hh)
	kr := r * 0.55228475
	mv := func(u, v float32) {
		x, y := af.pt(u, v)
		path.MoveTo(x, y)
	}
	ln := func(u, v float32) {
		x, y := af.pt(u, v)
		path.LineTo(x, y)
	}
	cb := func(u1, v1, u2, v2, u3, v3 float32) {
		x1, y1 := af.pt(u1, v1)
		x2, y2 := af.pt(u2, v2)
		x3, y3 := af.pt(u3, v3)
		path.CubeTo(x1, y1, x2, y2, x3, y3)
	}
	path.Reset()
	mv(cu-hw+r, cv-hh)
	ln(cu+hw-r, cv-hh)
	cb(cu+hw-r+kr, cv-hh, cu+hw, cv-hh+r-kr, cu+hw, cv-hh+r)
	ln(cu+hw, cv+hh-r)
	cb(cu+hw, cv+hh-r+kr, cu+hw-r+kr, cv+hh, cu+hw-r, cv+hh)
	ln(cu-hw+r, cv+hh)
	cb(cu-hw+r-kr, cv+hh, cu-hw, cv+hh-r+kr, cu-hw, cv+hh-r)
	ln(cu-hw, cv-hh+r)
	cb(cu-hw, cv-hh+r-kr, cu-hw+r-kr, cv-hh, cu-hw+r, cv-hh)
	painter.FillPath(path.Close(), col)
}

func collectHullRing(start int, next map[int]int) []int {
	ring := make([]int, 0, len(next))
	cur := start
	for i := 0; i < len(next)+1; i++ {
		ring = append(ring, cur)
		nxt, ok := next[cur]
		if !ok || nxt == start {
			break
		}
		cur = nxt
	}
	return ring
}

func cornerOffsetPt(from, toward vec2, r float32) vec2 {
	dx, dy := toward.x-from.x, toward.y-from.y
	d := float32(math.Hypot(float64(dx), float64(dy)))
	if d < 1e-3 {
		return from
	}
	reach := min(r, d*0.38) / d
	return vec2{x: from.x + dx*reach, y: from.y + dy*reach}
}

func buildRoundedHullPath(path *ui.Path, hull []int, proj [8]vec2, r float32) {
	n := len(hull)
	for i := 0; i < n; i++ {
		prev := proj[hull[(i-1+n)%n]]
		cur := proj[hull[i]]
		next := proj[hull[(i+1)%n]]
		pIn := cornerOffsetPt(cur, prev, r)
		pOut := cornerOffsetPt(cur, next, r)
		if i == 0 {
			path.MoveTo(pIn.x, pIn.y)
		} else {
			path.LineTo(pIn.x, pIn.y)
		}
		path.QuadTo(cur.x, cur.y, pOut.x, pOut.y)
	}
	path.Close()
}

// buildCubeVisibleFacePath 按 4 类顶点拓扑构建单个可见面路径：
// 独享外角完整二次贝塞尔圆角、共享外角按 de Casteljau 中点精确一分为二、内部中心顶点 100% 锐利尖角。
func buildCubeVisibleFacePath(
	path *ui.Path, verts [4]int, proj [8]vec2, edgeCount map[[2]int]int, prevHull, nextHull map[int]int, r float32,
) {
	started := false
	emitLine := func(p vec2) {
		if !started {
			path.MoveTo(p.x, p.y)
			started = true
		} else {
			path.LineTo(p.x, p.y)
		}
	}
	for k := 0; k < 4; k++ {
		vPrev := verts[(k+3)%4]
		vCur := verts[k]
		vNext := verts[(k+1)%4]
		inOuter := edgeCount[undirEdge(vPrev, vCur)] == 1
		outOuter := edgeCount[undirEdge(vCur, vNext)] == 1
		cur := proj[vCur]

		switch {
		case !inOuter && !outOuter:
			emitLine(cur)
		case inOuter && outOuter:
			pIn := cornerOffsetPt(cur, proj[vPrev], r)
			pOut := cornerOffsetPt(cur, proj[vNext], r)
			emitLine(pIn)
			path.QuadTo(cur.x, cur.y, pOut.x, pOut.y)
		case inOuter && !outOuter:
			pIn := cornerOffsetPt(cur, proj[vPrev], r)
			hNext, ok := nextHull[vCur]
			if !ok {
				emitLine(cur)
				continue
			}
			pOut := cornerOffsetPt(cur, proj[hNext], r)
			c1 := vec2{(pIn.x + cur.x) * 0.5, (pIn.y + cur.y) * 0.5}
			mid := vec2{0.25*pIn.x + 0.5*cur.x + 0.25*pOut.x, 0.25*pIn.y + 0.5*cur.y + 0.25*pOut.y}
			emitLine(pIn)
			path.QuadTo(c1.x, c1.y, mid.x, mid.y)
		default:
			hPrev, ok := prevHull[vCur]
			if !ok {
				emitLine(cur)
				continue
			}
			pIn := cornerOffsetPt(cur, proj[hPrev], r)
			pOut := cornerOffsetPt(cur, proj[vNext], r)
			mid := vec2{0.25*pIn.x + 0.5*cur.x + 0.25*pOut.x, 0.25*pIn.y + 0.5*cur.y + 0.25*pOut.y}
			c2 := vec2{(cur.x + pOut.x) * 0.5, (cur.y + pOut.y) * 0.5}
			emitLine(mid)
			path.QuadTo(c2.x, c2.y, pOut.x, pOut.y)
		}
	}
	path.Close()
}

func undirEdge(a, b int) [2]int {
	if a < b {
		return [2]int{a, b}
	}
	return [2]int{b, a}
}

func rotX3(v vec3, rad float64) vec3 {
	c, sn := float32(math.Cos(rad)), float32(math.Sin(rad))
	return vec3{v.x, v.y*c - v.z*sn, v.y*sn + v.z*c}
}

func rotY3(v vec3, rad float64) vec3 {
	c, sn := float32(math.Cos(rad)), float32(math.Sin(rad))
	return vec3{v.x*c + v.z*sn, v.y, -v.x*sn + v.z*c}
}

func rotZ3(v vec3, rad float64) vec3 {
	c, sn := float32(math.Cos(rad)), float32(math.Sin(rad))
	return vec3{v.x*c - v.y*sn, v.x*sn + v.y*c, v.z}
}

func sub3(a, b vec3) vec3    { return vec3{a.x - b.x, a.y - b.y, a.z - b.z} }
func dot3(a, b vec3) float32 { return a.x*b.x + a.y*b.y + a.z*b.z }
func cross3(a, b vec3) vec3 {
	return vec3{a.y*b.z - a.z*b.y, a.z*b.x - a.x*b.z, a.x*b.y - a.y*b.x}
}

func norm3(v vec3) vec3 {
	l := float32(math.Sqrt(float64(v.x*v.x + v.y*v.y + v.z*v.z)))
	if l < 1e-6 {
		return vec3{0, 0, 1}
	}
	return vec3{v.x / l, v.y / l, v.z / l}
}

func clampRange(v, lo, hi float32) float32 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
