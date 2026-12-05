// hit.go 实现原图像素坐标下的标注命中检测、手柄优先选择与无漂移拖动形变计算。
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
		if hitItem(d.Items[i], px, py, radius) {
			return d.Items[i].ID, HandleMove
		}
	}
	return 0, HandleNone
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
		// 按图形包围盒整体钳制偏移量，确保拖到画布边缘时保持刚性平移而非逐顶点压扁图形。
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
		maxW := max(60.0, float64(d.Width)-orig.Start.X)
		it.TextWidth = min(maxW, max(60.0, orig.TextWidth+dx))
	}
}

func hitItem(it Item, px, py, tol float64) bool {
	switch it.Kind {
	case ToolPen:
		r := max(tol, it.StrokeWidth/2+4)
		for i := 1; i < len(it.Points); i++ {
			if distPointToSegment(px, py, it.Points[i-1], it.Points[i]) <= r {
				return true
			}
		}
		if len(it.Points) == 1 {
			return math.Hypot(px-it.Points[0].X, py-it.Points[0].Y) <= r
		}
		return false
	case ToolLine, ToolArrow:
		r := max(tol, it.StrokeWidth/2+5)
		return distPointToSegment(px, py, it.Start, it.End) <= r
	case ToolStep:
		r := max(12.0, it.FontSize*0.75) + 4
		return math.Hypot(px-it.Start.X, py-it.Start.Y) <= r
	default:
		b := it.Bounds()
		return px >= b.X-tol && px <= b.X+b.W+tol && py >= b.Y-tol && py <= b.Y+b.H+tol
	}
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
