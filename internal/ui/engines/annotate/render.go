// render.go 实现 8 种标注工具的纯 Go 原图像素离屏合成与无损 PNG 导出（支持整图与裁切选区导出）。
package annotate

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"strconv"
)

// Composite 将标注文档全部元素按原图像素坐标合成到 src 的副本上并返回 *image.NRGBA。
func Composite(src image.Image, doc *Document) *image.NRGBA {
	if src == nil {
		return nil
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	out := image.NewNRGBA(image.Rect(0, 0, w, h))
	draw.Draw(out, out.Bounds(), src, b.Min, draw.Src)
	if doc == nil {
		return out
	}
	stepSeq := 0
	for _, it := range doc.Items {
		if it.Kind == ToolStep {
			stepSeq++
			it.StepNumber = stepSeq
		}
		renderItem(out, it)
	}
	return out
}

// CompositeRegion 将整屏原图与整屏标注合成后裁剪出 crop 像素区域（供原地选区截屏直接导出）。
func CompositeRegion(src image.Image, doc *Document, crop image.Rectangle) *image.NRGBA {
	full := Composite(src, doc)
	if full == nil {
		return nil
	}
	clipped := crop.Canon().Intersect(full.Bounds())
	if clipped.Empty() {
		return nil
	}
	dst := image.NewNRGBA(image.Rect(0, 0, clipped.Dx(), clipped.Dy()))
	draw.Draw(dst, dst.Bounds(), full, clipped.Min, draw.Src)
	return dst
}

// ExportPNG 将原图与全部标注合成为标准 PNG 字节流。
func ExportPNG(src image.Image, doc *Document) ([]byte, error) {
	composed := Composite(src, doc)
	if composed == nil {
		return nil, image.ErrFormat
	}
	return encodePNG(composed)
}

// ExportRegionPNG 将整屏原图与标注合成后仅导出指定选区 PNG 字节流。
func ExportRegionPNG(src image.Image, doc *Document, crop image.Rectangle) ([]byte, *image.NRGBA, error) {
	composed := CompositeRegion(src, doc, crop)
	if composed == nil {
		return nil, nil, image.ErrFormat
	}
	raw, err := encodePNG(composed)
	return raw, composed, err
}

func encodePNG(img image.Image) ([]byte, error) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func renderItem(dst *image.NRGBA, it Item) {
	switch it.Kind {
	case ToolPen:
		renderSmoothPen(dst, it.Points, max(1.0, it.StrokeWidth/2), it.Color)
	case ToolLine:
		drawCapsule(dst, it.Start, it.End, max(1.0, it.StrokeWidth/2), it.Color)
	case ToolArrow:
		drawArrow(dst, it.Start, it.End, max(2.0, it.StrokeWidth), it.Color)
	case ToolRect:
		drawRectStroke(dst, it.Bounds(), max(1.0, it.StrokeWidth), it.Color)
	case ToolEllipse:
		drawEllipseStroke(dst, it.Bounds(), max(1.0, it.StrokeWidth), it.Color)
	case ToolStep:
		r := it.EffectiveStepRadius()
		ring := max(2.0, r/7.0)
		drawDisc(dst, it.Start.X, it.Start.Y, r+ring*0.5, color.NRGBA{R: 255, G: 255, B: 255, A: 242})
		drawDisc(dst, it.Start.X, it.Start.Y, r, it.Color)
		label := strconv.Itoa(max(1, it.StepNumber))
		drawCenteredStepLabel(dst, label, it.Start.X, it.Start.Y+r*0.04, max(12.0, r*1.15), color.NRGBA{R: 255, G: 255, B: 255, A: 255})
	case ToolText:
		drawTextBox(dst, it)
	case ToolMosaic:
		if len(it.Points) > 0 {
			applyMosaicBrush(dst, it.Points, max(2, it.MosaicBlock), max(4.0, it.MosaicBrush))
		} else {
			applyMosaicRect(dst, it.Bounds(), max(2, it.MosaicBlock))
		}
	}
}

func renderSmoothPen(dst *image.NRGBA, pts []Point, r float64, col color.NRGBA) {
	n := len(pts)
	if n == 0 {
		return
	}
	if n == 1 {
		drawDisc(dst, pts[0].X, pts[0].Y, r, col)
		return
	}
	if n == 2 {
		drawCapsule(dst, pts[0], pts[1], r, col)
		return
	}
	// 对齐旧版 paint.ts：用相邻中点作为端点的二次贝塞尔细分，消除尖角折痕。
	prev := pts[0]
	for i := 1; i < n-1; i++ {
		ctrl := pts[i]
		mid := Point{X: (pts[i].X + pts[i+1].X) / 2, Y: (pts[i].Y + pts[i+1].Y) / 2}
		drawQuadBezier(dst, prev, ctrl, mid, r, col)
		prev = mid
	}
	drawCapsule(dst, prev, pts[n-1], r, col)
}

func drawQuadBezier(dst *image.NRGBA, p0, ctrl, p1 Point, r float64, col color.NRGBA) {
	approxLen := math.Hypot(ctrl.X-p0.X, ctrl.Y-p0.Y) + math.Hypot(p1.X-ctrl.X, p1.Y-ctrl.Y)
	steps := max(2, min(24, int(math.Ceil(approxLen/4.0))))
	prev := p0
	for s := 1; s <= steps; s++ {
		t := float64(s) / float64(steps)
		mt := 1.0 - t
		cur := Point{
			X: mt*mt*p0.X + 2*mt*t*ctrl.X + t*t*p1.X,
			Y: mt*mt*p0.Y + 2*mt*t*ctrl.Y + t*t*p1.Y,
		}
		drawCapsule(dst, prev, cur, r, col)
		prev = cur
	}
}

func blendPixel(dst *image.NRGBA, x, y int, col color.NRGBA, cov float64) {
	if dst == nil || cov <= 0 {
		return
	}
	b := dst.Bounds()
	if x < b.Min.X || x >= b.Max.X || y < b.Min.Y || y >= b.Max.Y {
		return
	}
	sa := (float64(col.A) / 255.0) * min(1.0, cov)
	if sa <= 0 {
		return
	}
	i := (y-b.Min.Y)*dst.Stride + (x-b.Min.X)*4
	da := float64(dst.Pix[i+3]) / 255.0
	oa := sa + da*(1-sa)
	if oa <= 1e-6 {
		return
	}
	mix := func(sc, dc uint8) uint8 {
		v := (float64(sc)*sa + float64(dc)*da*(1-sa)) / oa
		return uint8(min(255.0, max(0.0, v+0.5)))
	}
	dst.Pix[i] = mix(col.R, dst.Pix[i])
	dst.Pix[i+1] = mix(col.G, dst.Pix[i+1])
	dst.Pix[i+2] = mix(col.B, dst.Pix[i+2])
	dst.Pix[i+3] = uint8(min(255.0, max(0.0, oa*255.0+0.5)))
}

func drawDisc(dst *image.NRGBA, cx, cy, r float64, col color.NRGBA) {
	minX := int(math.Floor(cx - r - 1))
	maxX := int(math.Ceil(cx + r + 1))
	minY := int(math.Floor(cy - r - 1))
	maxY := int(math.Ceil(cy + r + 1))
	for y := minY; y <= maxY; y++ {
		for x := minX; x <= maxX; x++ {
			d := math.Hypot(float64(x)-cx, float64(y)-cy)
			if cov := r + 0.5 - d; cov > 0 {
				blendPixel(dst, x, y, col, cov)
			}
		}
	}
}

func drawCapsule(dst *image.NRGBA, a, b Point, r float64, col color.NRGBA) {
	minX := int(math.Floor(min(a.X, b.X) - r - 1))
	maxX := int(math.Ceil(max(a.X, b.X) + r + 1))
	minY := int(math.Floor(min(a.Y, b.Y) - r - 1))
	maxY := int(math.Ceil(max(a.Y, b.Y) + r + 1))
	for y := minY; y <= maxY; y++ {
		for x := minX; x <= maxX; x++ {
			d := distPointToSegment(float64(x), float64(y), a, b)
			if cov := r + 0.5 - d; cov > 0 {
				blendPixel(dst, x, y, col, cov)
			}
		}
	}
}

// arrowGeometry 计算对齐旧版 paint.ts 的实心等腰箭头几何（head=stroke*4.5, wing=π/7, 杆收口 0.72*head）。
func arrowGeometry(a, b Point, width float64) (shaftEnd, p1, p2, p3 Point, ok bool) {
	dx, dy := b.X-a.X, b.Y-a.Y
	length := math.Hypot(dx, dy)
	if length < 1 {
		return a, b, b, b, false
	}
	ux, uy := dx/length, dy/length
	head := width * 4.5
	shaftLen := max(0.0, length-head*0.72)
	shaftEnd = Point{X: a.X + ux*shaftLen, Y: a.Y + uy*shaftLen}
	ang := math.Atan2(dy, dx)
	const wing = math.Pi / 7.0
	p1 = b
	p2 = Point{X: b.X - head*math.Cos(ang-wing), Y: b.Y - head*math.Sin(ang-wing)}
	p3 = Point{X: b.X - head*math.Cos(ang+wing), Y: b.Y - head*math.Sin(ang+wing)}
	return shaftEnd, p1, p2, p3, true
}

func drawArrow(dst *image.NRGBA, a, b Point, width float64, col color.NRGBA) {
	shaftEnd, p1, p2, p3, ok := arrowGeometry(a, b, width)
	if !ok {
		drawDisc(dst, a.X, a.Y, width/2, col)
		return
	}
	drawCapsule(dst, a, shaftEnd, width/2, col)
	fillTriangle(dst, p1, p2, p3, col)
}

func fillTriangle(dst *image.NRGBA, p1, p2, p3 Point, col color.NRGBA) {
	minX := int(math.Floor(min(p1.X, min(p2.X, p3.X))))
	maxX := int(math.Ceil(max(p1.X, max(p2.X, p3.X))))
	minY := int(math.Floor(min(p1.Y, min(p2.Y, p3.Y))))
	maxY := int(math.Ceil(max(p1.Y, max(p2.Y, p3.Y))))
	edge := func(a, b, p Point) float64 {
		return (p.X-a.X)*(b.Y-a.Y) - (p.Y-a.Y)*(b.X-a.X)
	}
	area := edge(p1, p2, p3)
	if math.Abs(area) < 1e-6 {
		return
	}
	sign := 1.0
	if area < 0 {
		sign = -1.0
	}
	for y := minY; y <= maxY; y++ {
		for x := minX; x <= maxX; x++ {
			pt := Point{X: float64(x) + 0.5, Y: float64(y) + 0.5}
			if edge(p1, p2, pt)*sign >= 0 && edge(p2, p3, pt)*sign >= 0 && edge(p3, p1, pt)*sign >= 0 {
				blendPixel(dst, x, y, col, 1.0)
			}
		}
	}
}

func drawRectStroke(dst *image.NRGBA, r RectF, width float64, col color.NRGBA) {
	if r.W < 1 && r.H < 1 {
		return
	}
	tl, tr := Point{r.X, r.Y}, Point{r.X + r.W, r.Y}
	br, bl := Point{r.X + r.W, r.Y + r.H}, Point{r.X, r.Y + r.H}
	hw := width / 2
	drawCapsule(dst, tl, tr, hw, col)
	drawCapsule(dst, tr, br, hw, col)
	drawCapsule(dst, br, bl, hw, col)
	drawCapsule(dst, bl, tl, hw, col)
}

func drawEllipseStroke(dst *image.NRGBA, r RectF, width float64, col color.NRGBA) {
	rx, ry := r.W/2, r.H/2
	if rx < 1 || ry < 1 {
		return
	}
	cx, cy := r.X+rx, r.Y+ry
	hw := width / 2
	minX := int(math.Floor(r.X - hw - 1))
	maxX := int(math.Ceil(r.X + r.W + hw + 1))
	minY := int(math.Floor(r.Y - hw - 1))
	maxY := int(math.Ceil(r.Y + r.H + hw + 1))
	for y := minY; y <= maxY; y++ {
		for x := minX; x <= maxX; x++ {
			dx := (float64(x) - cx) / rx
			dy := (float64(y) - cy) / ry
			norm := math.Hypot(dx, dy)
			if norm < 1e-6 {
				continue
			}
			grad := math.Hypot(dx/rx, dy/ry)
			if grad < 1e-6 {
				continue
			}
			dist := math.Abs(norm-1.0) * norm / grad
			if cov := hw + 0.5 - dist; cov > 0 {
				blendPixel(dst, x, y, col, cov)
			}
		}
	}
}

func averageBlockColor(src *image.NRGBA, x0, y0, x1, y1 int) color.NRGBA {
	b := src.Bounds()
	x0, y0 = max(b.Min.X, x0), max(b.Min.Y, y0)
	x1, y1 = min(b.Max.X, x1), min(b.Max.Y, y1)
	if x1 <= x0 || y1 <= y0 {
		return color.NRGBA{}
	}
	var sr, sg, sb, sa, cnt int
	for y := y0; y < y1; y++ {
		row := (y - b.Min.Y) * src.Stride
		for x := x0; x < x1; x++ {
			i := row + (x-b.Min.X)*4
			sr += int(src.Pix[i])
			sg += int(src.Pix[i+1])
			sb += int(src.Pix[i+2])
			sa += int(src.Pix[i+3])
			cnt++
		}
	}
	if cnt == 0 {
		return color.NRGBA{}
	}
	return color.NRGBA{R: uint8(sr / cnt), G: uint8(sg / cnt), B: uint8(sb / cnt), A: uint8(sa / cnt)}
}

func fillBlockColor(dst *image.NRGBA, x0, y0, x1, y1 int, col color.NRGBA) {
	b := dst.Bounds()
	x0, y0 = max(b.Min.X, x0), max(b.Min.Y, y0)
	x1, y1 = min(b.Max.X, x1), min(b.Max.Y, y1)
	for y := y0; y < y1; y++ {
		row := (y - b.Min.Y) * dst.Stride
		for x := x0; x < x1; x++ {
			i := row + (x-b.Min.X)*4
			dst.Pix[i], dst.Pix[i+1], dst.Pix[i+2], dst.Pix[i+3] = col.R, col.G, col.B, col.A
		}
	}
}

func applyMosaicBrush(dst *image.NRGBA, pts []Point, block int, brush float64) {
	b := dst.Bounds()
	cells := collectMosaicCells(pts, block, brush, b.Dx(), b.Dy())
	for _, cell := range cells {
		x0 := b.Min.X + cell.gx*block
		y0 := b.Min.Y + cell.gy*block
		col := averageBlockColor(dst, x0, y0, x0+block, y0+block)
		fillBlockColor(dst, x0, y0, x0+block, y0+block, col)
	}
}

func applyMosaicRect(dst *image.NRGBA, r RectF, block int) {
	b := dst.Bounds()
	x0 := max(b.Min.X, int(math.Floor(r.X)))
	y0 := max(b.Min.Y, int(math.Floor(r.Y)))
	x1 := min(b.Max.X, int(math.Ceil(r.X+r.W)))
	y1 := min(b.Max.Y, int(math.Ceil(r.Y+r.H)))
	if x1 <= x0 || y1 <= y0 {
		return
	}
	for by := y0; by < y1; by += block {
		for bx := x0; bx < x1; bx += block {
			col := averageBlockColor(dst, bx, by, min(x1, bx+block), min(y1, by+block))
			fillBlockColor(dst, bx, by, min(x1, bx+block), min(y1, by+block), col)
		}
	}
}
