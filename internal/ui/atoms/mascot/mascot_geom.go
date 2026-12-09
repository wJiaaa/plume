// mascot_geom.go 提供四大 Mascot 家族共用的无状态 2D 纯矢量几何原语：
// 零 ClipPath 双层错位立体暗面轮廓裁剪、圆润胶囊眼、椭圆、大小双四角星芒与平滑闭环路径构建。
package mascot

import (
	"math"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type vec2 struct {
	x, y float32
}

// bodyXform 表示以指定锚点 (anchorX, anchorY) 为中心的局部刚体 + 缩放变换，用于将归一化画布映射到窗口像素坐标。
type bodyXform struct {
	ox, oy, unit     float32
	centerX, centerY float32
	anchorX, anchorY float32
	tx, ty           float32
	cosA, sinA       float32
	sx, sy           float32
}

func newAnchoredXform(r ui.Rect, viewSize, centerX, centerY, anchorX, anchorY, tx, ty, tiltDeg, sx, sy float32) bodyXform {
	side := min(r.W, r.H)
	rad := float64(tiltDeg) * math.Pi / 180
	return bodyXform{
		ox:      r.X + r.W/2,
		oy:      r.Y + r.H/2,
		unit:    side / viewSize,
		centerX: centerX,
		centerY: centerY,
		anchorX: anchorX,
		anchorY: anchorY,
		tx:      tx,
		ty:      ty,
		cosA:    float32(math.Cos(rad)),
		sinA:    float32(math.Sin(rad)),
		sx:      sx,
		sy:      sy,
	}
}

func (xf bodyXform) pt(vx, vy float32) (float32, float32) {
	dx, dy := (vx-xf.anchorX)*xf.sx, (vy-xf.anchorY)*xf.sy
	rx := dx*xf.cosA - dy*xf.sinA + xf.anchorX + xf.tx
	ry := dx*xf.sinA + dy*xf.cosA + xf.anchorY + xf.ty
	return xf.ox + (rx-xf.centerX)*xf.unit, xf.oy + (ry-xf.centerY)*xf.unit
}

func (xf bodyXform) worldPt(vx, vy float32) (float32, float32) {
	return xf.ox + (vx-xf.centerX)*xf.unit, xf.oy + (vy-xf.centerY)*xf.unit
}

func moveToX(path *ui.Path, xf bodyXform, x, y float32) {
	px, py := xf.pt(x, y)
	path.MoveTo(px, py)
}

func lineToX(path *ui.Path, xf bodyXform, x, y float32) {
	px, py := xf.pt(x, y)
	path.LineTo(px, py)
}

func cubeToX(path *ui.Path, xf bodyXform, x1, y1, x2, y2, x3, y3 float32) {
	c1x, c1y := xf.pt(x1, y1)
	c2x, c2y := xf.pt(x2, y2)
	px, py := xf.pt(x3, y3)
	path.CubeTo(c1x, c1y, c2x, c2y, px, py)
}

// buildShiftedInsetPoly 通过多边形内部偏移（零 ClipPath）精准生成“主体向左上移 (shiftX, shiftY) 并在原轮廓内裁切”后的上层主色轮廓。
// 右下侧外法线与移位方向相反处自然向内缩进露出一弯柔和立体暗面，左上侧则 100% 紧贴原边界绝不溢出。
func buildShiftedInsetPoly(pts []vec2, shiftX, shiftY float32) []vec2 {
	n := len(pts)
	if n < 3 {
		return pts
	}
	// 计算有向面积以确定外法线方向（屏幕坐标系 Y 向下：顺时针 area > 0 时外法线为 (dy, -dx)）。
	var area float32
	for i := 0; i < n; i++ {
		j := (i + 1) % n
		area += pts[i].x*pts[j].y - pts[j].x*pts[i].y
	}
	sign := float32(1)
	if area < 0 {
		sign = -1
	}

	out := make([]vec2, n)
	for i := 0; i < n; i++ {
		prev := pts[(i-1+n)%n]
		next := pts[(i+1)%n]
		tx, ty := next.x-prev.x, next.y-prev.y
		tlen := float32(math.Hypot(float64(tx), float64(ty)))
		if tlen < 1e-4 {
			out[i] = pts[i]
			continue
		}
		// 屏幕坐标下单位外法线（沿边界切线向外 90°）。
		nx, ny := sign*(ty/tlen), sign*(-tx/tlen)
		// 法线与移位向量 (shiftX, shiftY) 点积 < 0 表示往该方向偏移会缩入原形状内部。
		dot := nx*shiftX + ny*shiftY
		if dot < 0 {
			// 按平滑权重向内缩进，完美复刻同轮廓左上偏移 (-dx, -dy) 露出的右下立体月牙暗面且零边界溢出。
			w := clamp01(-dot / max(float32(0.01), float32(math.Hypot(float64(shiftX), float64(shiftY)))))
			sW := w * w * (3 - 2*w)
			out[i] = vec2{x: pts[i].x + shiftX*sW, y: pts[i].y + shiftY*sW}
		} else {
			out[i] = pts[i]
		}
	}
	return out
}

// appendClosedSmoothPath 使用 Catmull-Rom 转三次贝塞尔将闭合采样点平滑写入 ui.Path。
func appendClosedSmoothPath(path *ui.Path, pts []vec2, xf bodyXform) {
	n := len(pts)
	if n < 3 {
		return
	}
	x0, y0 := xf.pt(pts[0].x, pts[0].y)
	path.MoveTo(x0, y0)
	for i := 0; i < n; i++ {
		p0 := pts[(i-1+n)%n]
		p1 := pts[i]
		p2 := pts[(i+1)%n]
		p3 := pts[(i+2)%n]
		c1x, c1y := p1.x+(p2.x-p0.x)/6, p1.y+(p2.y-p0.y)/6
		c2x, c2y := p2.x-(p3.x-p1.x)/6, p2.y-(p3.y-p1.y)/6
		cubeToX(path, xf, c1x, c1y, c2x, c2y, p2.x, p2.y)
	}
	path.Close()
}

// sampleCubicBezier 在闭合路径组装前对单段三次贝塞尔曲线均匀采样（不含终点避免重复）。
func sampleCubicBezier(out []vec2, p0, c1, c2, p3 vec2, steps int) []vec2 {
	for i := 0; i < steps; i++ {
		t := float32(i) / float32(steps)
		u := 1 - t
		x := u*u*u*p0.x + 3*u*u*t*c1.x + 3*u*t*t*c2.x + t*t*t*p3.x
		y := u*u*u*p0.y + 3*u*u*t*c1.y + 3*u*t*t*c2.y + t*t*t*p3.y
		out = append(out, vec2{x: x, y: y})
	}
	return out
}

// drawPillEye 在变换空间内绘制圆润垂直胶囊眼（宽 w 高 h，两端半圆）。
func drawPillEye(painter *ui.Painter, path *ui.Path, xf bodyXform, cx, cy, w, h float32, col s.Color) {
	hw, hh := max(float32(1.4), w)/2, max(float32(1.4), h)/2
	r := min(hw, hh)
	kr := r * 0.55228475
	moveToX(path.Reset(), xf, cx-hw+r, cy-hh)
	lineToX(path, xf, cx+hw-r, cy-hh)
	cubeToX(path, xf, cx+hw-r+kr, cy-hh, cx+hw, cy-hh+r-kr, cx+hw, cy-hh+r)
	lineToX(path, xf, cx+hw, cy+hh-r)
	cubeToX(path, xf, cx+hw, cy+hh-r+kr, cx+hw-r+kr, cy+hh, cx+hw-r, cy+hh)
	lineToX(path, xf, cx-hw+r, cy+hh)
	cubeToX(path, xf, cx-hw+r-kr, cy+hh, cx-hw, cy+hh-r+kr, cx-hw, cy+hh-r)
	lineToX(path, xf, cx-hw, cy-hh+r)
	cubeToX(path, xf, cx-hw, cy-hh+r-kr, cx-hw+r-kr, cy-hh, cx-hw+r, cy-hh)
	painter.FillPath(path.Close(), col)
}

// drawOvalEye 在变换空间内绘制实心竖卵形眼（Ghost 家族经典眼型）。
func drawOvalEye(painter *ui.Painter, path *ui.Path, xf bodyXform, cx, cy, rx, ry float32, col s.Color) {
	const k = 0.55228475
	rx, ry = max(float32(0.8), rx), max(float32(0.8), ry)
	moveToX(path.Reset(), xf, cx+rx, cy)
	cubeToX(path, xf, cx+rx, cy+ry*k, cx+rx*k, cy+ry, cx, cy+ry)
	cubeToX(path, xf, cx-rx*k, cy+ry, cx-rx, cy+ry*k, cx-rx, cy)
	cubeToX(path, xf, cx-rx, cy-ry*k, cx-rx*k, cy-ry, cx, cy-ry)
	cubeToX(path, xf, cx+rx*k, cy-ry, cx+rx, cy-ry*k, cx+rx, cy)
	painter.FillPath(path.Close(), col)
}

// buildSparklePath 构建锋利内凹四角星芒路径。
func buildSparklePath(path *ui.Path, cx, cy, outerR, innerR, spinDeg float32) {
	base := float64(spinDeg) * math.Pi / 180
	for i := 0; i < 4; i++ {
		a0 := base + float64(i)*math.Pi/2 - math.Pi/2
		aMid, a1 := a0+math.Pi/4, a0+math.Pi/2
		x0, y0 := cx+outerR*float32(math.Cos(a0)), cy+outerR*float32(math.Sin(a0))
		mx, my := cx+innerR*float32(math.Cos(aMid)), cy+innerR*float32(math.Sin(aMid))
		x1, y1 := cx+outerR*float32(math.Cos(a1)), cy+outerR*float32(math.Sin(a1))
		if i == 0 {
			path.MoveTo(x0, y0)
		}
		path.QuadTo(mx, my, x1, y1)
	}
	path.Close()
}

// drawTwinSparkles 绘制 Arc done 态标志性一大一小两颗尖锐四角星芒（反向轻转）。
func drawTwinSparkles(painter *ui.Painter, path *ui.Path, cx, cy, bigR, spinDeg, alpha float32, col s.Color) {
	if alpha <= 0.02 || bigR <= 0.5 {
		return
	}
	buildSparklePath(path.Reset(), cx, cy, bigR, bigR*0.21, spinDeg)
	painter.FillPath(path, col.Alpha(alpha))

	smallR := bigR * 0.52
	sx, sy := cx+bigR*0.86, cy+bigR*0.88
	buildSparklePath(path.Reset(), sx, sy, smallR, smallR*0.23, -spinDeg*1.35+18)
	painter.FillPath(path, col.Alpha(alpha*0.86))
}

func appendEllipse(path *ui.Path, cx, cy, rx, ry float32) {
	const k = 0.55228475
	path.MoveTo(cx+rx, cy)
	path.CubeTo(cx+rx, cy+ry*k, cx+rx*k, cy+ry, cx, cy+ry)
	path.CubeTo(cx-rx*k, cy+ry, cx-rx, cy+ry*k, cx-rx, cy)
	path.CubeTo(cx-rx, cy-ry*k, cx-rx*k, cy-ry, cx, cy-ry)
	path.CubeTo(cx+rx*k, cy-ry, cx+rx, cy-ry*k, cx+rx, cy)
	path.Close()
}
