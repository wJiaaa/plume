// hit.go 实现原图像素坐标下的标注命中检测、重叠叠层循环、Shift 几何约束与无漂移拖动形变计算。
package annotate

import "math"

// HitTest 检测原图像素坐标 (px, py) 命中的控制手柄或图形 ID（优先选中项手柄，其次顶层图形）。
func (d *Document) HitTest(px, py, radius float64) (itemID int, handle HandleKind) {
	if d == nil {
		return 0, HandleNone
	}
	if radius <= 0 {
		radius = 10
	}
	if sel := d.FindItem(d.SelectedID); sel != nil {
		for _, h := range sel.Handles() {
			if math.Hypot(px-h.Pos.X, py-h.Pos.Y) <= radius {
				return sel.ID, h.Kind
			}
		}
	}
	for i := len(d.Items) - 1; i >= 0; i-- {
		it := d.Items[i]
		if hitItem(it, px, py, radius, it.ID == d.SelectedID) {
			return it.ID, HandleMove
		}
	}
	return 0, HandleNone
}

// HitAll 返回原图像素坐标 (px, py) 处从顶到底命中的全部图形 ID（供重叠标记原地循环切层）。
func (d *Document) HitAll(px, py, radius float64) []int {
	if d == nil {
		return nil
	}
	if radius <= 0 {
		radius = 10
	}
	var ids []int
	for i := len(d.Items) - 1; i >= 0; i-- {
		it := d.Items[i]
		if hitItem(it, px, py, radius, it.ID == d.SelectedID) {
			ids = append(ids, it.ID)
		}
	}
	return ids
}

// ConstrainEnd 在按住 Shift 拖动时约束几何形状：
// 直线/箭头吸附最近 15° 方向，矩形/椭圆约束为正方形/正圆。
func ConstrainEnd(kind ToolKind, start, end Point, shift bool) Point {
	if !shift {
		return end
	}
	dx := end.X - start.X
	dy := end.Y - start.Y
	switch kind {
	case ToolLine, ToolArrow:
		dist := math.Hypot(dx, dy)
		if dist < 1e-6 {
			return end
		}
		step := math.Pi / 12.0 // 15°
		ang := math.Round(math.Atan2(dy, dx)/step) * step
		return Point{
			X: start.X + math.Cos(ang)*dist,
			Y: start.Y + math.Sin(ang)*dist,
		}
	case ToolRect, ToolEllipse:
		side := max(math.Abs(dx), math.Abs(dy))
		sx := 1.0
		if dx < 0 {
			sx = -1.0
		}
		sy := 1.0
		if dy < 0 {
			sy = -1.0
		}
		return Point{X: start.X + sx*side, Y: start.Y + sy*side}
	default:
		return end
	}
}

// ApplyDrag 根据原始快照 orig 和总像素位移 (dx, dy) 更新目标项位置或手柄几何，避免累积舍入漂移。
func (d *Document) ApplyDrag(itemID int, handle HandleKind, orig Item, dx, dy float64) {
	it := d.FindItem(itemID)
	if it == nil {
		return
	}
	clampPt := func(pt Point) Point {
		return Point{
			X: min(float64(d.Width), max(0, pt.X)),
			Y: min(float64(d.Height), max(0, pt.Y)),
		}
	}
	switch handle {
	case HandleMove:
		cdx, cdy := clampMoveDelta(orig.Bounds(), dx, dy, float64(d.Width), float64(d.Height))
		it.Start = Point{X: orig.Start.X + cdx, Y: orig.Start.Y + cdy}
		it.End = Point{X: orig.End.X + cdx, Y: orig.End.Y + cdy}
		if len(orig.Points) > 0 {
			it.Points = make([]Point, len(orig.Points))
			for i, pt := range orig.Points {
				it.Points[i] = Point{X: pt.X + cdx, Y: pt.Y + cdy}
			}
		}
	case HandleStart:
		it.Start = clampPt(Point{X: orig.Start.X + dx, Y: orig.Start.Y + dy})
	case HandleEnd:
		it.End = clampPt(Point{X: orig.End.X + dx, Y: orig.End.Y + dy})
	case HandleTL:
		b := orig.Bounds()
		it.Start = clampPt(Point{X: b.X + dx, Y: b.Y + dy})
		it.End = clampPt(Point{X: b.X + b.W, Y: b.Y + b.H})
	case HandleTR:
		b := orig.Bounds()
		it.Start = clampPt(Point{X: b.X, Y: b.Y + dy})
		it.End = clampPt(Point{X: b.X + b.W + dx, Y: b.Y + b.H})
	case HandleBL:
		b := orig.Bounds()
		it.Start = clampPt(Point{X: b.X + dx, Y: b.Y})
		it.End = clampPt(Point{X: b.X + b.W, Y: b.Y + b.H + dy})
	case HandleBR:
		b := orig.Bounds()
		it.Start = clampPt(Point{X: b.X, Y: b.Y})
		it.End = clampPt(Point{X: b.X + b.W + dx, Y: b.Y + b.H + dy})
	case HandleTextRight:
		minW := max(60.0, orig.FontSize*2)
		maxW := max(minW, float64(d.Width)-orig.Start.X)
		it.TextWidth = min(maxW, max(minW, orig.TextWidth+dx))
	}
	d.Notify()
}

func hitItem(it Item, px, py, tol float64, selected bool) bool {
	switch it.Kind {
	case ToolPen:
		return hitPolyline(it.Points, px, py, max(tol, it.StrokeWidth/2+4))
	case ToolMosaic:
		if len(it.Points) > 0 {
			return hitPolyline(it.Points, px, py, max(tol, it.MosaicBrush/2))
		}
		b := it.Bounds()
		return px >= b.X-tol && px <= b.X+b.W+tol && py >= b.Y-tol && py <= b.Y+b.H+tol
	case ToolLine, ToolArrow:
		r := max(tol, it.StrokeWidth/2+5)
		return distPointToSegment(px, py, it.Start, it.End) <= r
	case ToolStep:
		r := it.EffectiveStepRadius() + max(4.0, tol*0.5)
		return math.Hypot(px-it.Start.X, py-it.Start.Y) <= r
	case ToolRect:
		b := it.Bounds()
		if selected {
			return px >= b.X-tol && px <= b.X+b.W+tol && py >= b.Y-tol && py <= b.Y+b.H+tol
		}
		r := max(tol, it.StrokeWidth/2+4)
		tl, tr := Point{b.X, b.Y}, Point{b.X + b.W, b.Y}
		br, bl := Point{b.X + b.W, b.Y + b.H}, Point{b.X, b.Y + b.H}
		return distPointToSegment(px, py, tl, tr) <= r ||
			distPointToSegment(px, py, tr, br) <= r ||
			distPointToSegment(px, py, br, bl) <= r ||
			distPointToSegment(px, py, bl, tl) <= r
	case ToolEllipse:
		b := it.Bounds()
		if selected {
			return px >= b.X-tol && px <= b.X+b.W+tol && py >= b.Y-tol && py <= b.Y+b.H+tol
		}
		rx, ry := b.W/2, b.H/2
		if rx < 1 || ry < 1 {
			return false
		}
		nx := (px - (b.X + rx)) / rx
		ny := (py - (b.Y + ry)) / ry
		norm := math.Hypot(nx, ny)
		r := max(tol, it.StrokeWidth/2+4)
		return math.Abs(norm-1.0)*min(rx, ry) <= r
	default:
		b := it.Bounds()
		return px >= b.X-tol && px <= b.X+b.W+tol && py >= b.Y-tol && py <= b.Y+b.H+tol
	}
}

func hitPolyline(pts []Point, px, py, r float64) bool {
	for i := 1; i < len(pts); i++ {
		if distPointToSegment(px, py, pts[i-1], pts[i]) <= r {
			return true
		}
	}
	if len(pts) == 1 {
		return math.Hypot(px-pts[0].X, py-pts[0].Y) <= r
	}
	return false
}

func distPointToSegment(px, py float64, a, b Point) float64 {
	vx, vy := b.X-a.X, b.Y-a.Y
	l2 := vx*vx + vy*vy
	if l2 <= 1e-6 {
		return math.Hypot(px-a.X, py-a.Y)
	}
	t := ((px-a.X)*vx + (py-a.Y)*vy) / l2
	t = min(1.0, max(0.0, t))
	projX, projY := a.X+t*vx, a.Y+t*vy
	return math.Hypot(px-projX, py-projY)
}

func clampMoveDelta(b RectF, dx, dy, canvasW, canvasH float64) (float64, float64) {
	clampAxis := func(pos, size, delta, limit float64) float64 {
		minD := -pos
		maxD := limit - (pos + size)
		if minD > maxD {
			return 0
		}
		return min(maxD, max(minD, delta))
	}
	return clampAxis(b.X, b.W, dx, canvasW), clampAxis(b.Y, b.H, dy, canvasH)
}

type mosaicCell struct {
	gx, gy int
}

// collectMosaicCells 按旧版圆笔刷语义收集所有命中的网格块（同一格仅记录一次，无拼缝）。
func collectMosaicCells(pts []Point, block int, brush float64, imgW, imgH int) []mosaicCell {
	if len(pts) == 0 || block <= 0 || imgW <= 0 || imgH <= 0 {
		return nil
	}
	r := max(float64(block)/2, brush/2)
	reach := r + float64(block)/2
	maxGX := (imgW - 1) / block
	maxGY := (imgH - 1) / block
	seen := make(map[mosaicCell]struct{}, len(pts)*4)
	out := make([]mosaicCell, 0, len(pts)*4)
	markNear := func(px, py float64) {
		gx0 := max(0, int(math.Floor((px-reach)/float64(block))))
		gx1 := min(maxGX, int(math.Floor((px+reach)/float64(block))))
		gy0 := max(0, int(math.Floor((py-reach)/float64(block))))
		gy1 := min(maxGY, int(math.Floor((py+reach)/float64(block))))
		for gy := gy0; gy <= gy1; gy++ {
			cy := (float64(gy) + 0.5) * float64(block)
			for gx := gx0; gx <= gx1; gx++ {
				cx := (float64(gx) + 0.5) * float64(block)
				if math.Hypot(cx-px, cy-py) <= reach {
					key := mosaicCell{gx: gx, gy: gy}
					if _, dup := seen[key]; !dup {
						seen[key] = struct{}{}
						out = append(out, key)
					}
				}
			}
		}
	}
	markNear(pts[0].X, pts[0].Y)
	step := max(2.0, float64(block)*0.45)
	for i := 1; i < len(pts); i++ {
		a, b := pts[i-1], pts[i]
		dist := math.Hypot(b.X-a.X, b.Y-a.Y)
		n := max(1, int(math.Ceil(dist/step)))
		for s := 1; s <= n; s++ {
			t := float64(s) / float64(n)
			markNear(a.X+(b.X-a.X)*t, a.Y+(b.Y-a.Y)*t)
		}
	}
	return out
}
