// render.go 实现 8 种标注工具的纯 Go 原图像素离屏合成与无损 PNG 导出。
package annotate

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"strconv"
	"strings"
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
	for _, it := range doc.Items {
		renderItem(out, it)
	}
	return out
}

// ExportPNG 将原图与全部标注合成为标准 PNG 字节流。
func ExportPNG(src image.Image, doc *Document) ([]byte, error) {
	composed := Composite(src, doc)
	if composed == nil {
		return nil, image.ErrFormat
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, composed); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func renderItem(dst *image.NRGBA, it Item) {
	switch it.Kind {
	case ToolPen:
		if len(it.Points) == 1 {
			drawDisc(dst, it.Points[0].X, it.Points[0].Y, max(1.0, it.StrokeWidth/2), it.Color)
			return
		}
		for i := 1; i < len(it.Points); i++ {
			drawCapsule(dst, it.Points[i-1], it.Points[i], max(1.0, it.StrokeWidth/2), it.Color)
		}
	case ToolLine:
		drawCapsule(dst, it.Start, it.End, max(1.0, it.StrokeWidth/2), it.Color)
	case ToolArrow:
		drawArrow(dst, it.Start, it.End, max(2.0, it.StrokeWidth), it.Color)
	case ToolRect:
		drawRectStroke(dst, it.Bounds(), max(1.0, it.StrokeWidth), it.Color)
	case ToolEllipse:
		drawEllipseStroke(dst, it.Bounds(), max(1.0, it.StrokeWidth), it.Color)
	case ToolStep:
		r := max(12.0, it.FontSize*0.75)
		drawDisc(dst, it.Start.X, it.Start.Y, r+1.5, color.NRGBA{R: 255, G: 255, B: 255, A: 245})
		drawDisc(dst, it.Start.X, it.Start.Y, r, it.Color)
		label := strconv.Itoa(max(1, it.StepNumber))
		scale := max(1, int(math.Round(it.FontSize/10.0)))
		tw := len(label)*6*scale - scale
		th := 7 * scale
		drawBitmapText(dst, label, int(math.Round(it.Start.X))-tw/2, int(math.Round(it.Start.Y))-th/2, scale, color.NRGBA{R: 255, G: 255, B: 255, A: 255})
	case ToolText:
		drawTextBox(dst, it)
	case ToolMosaic:
		applyMosaic(dst, it.Bounds(), max(4, it.MosaicBlock))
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

func drawArrow(dst *image.NRGBA, a, b Point, width float64, col color.NRGBA) {
	dx, dy := b.X-a.X, b.Y-a.Y
	length := math.Hypot(dx, dy)
	if length < 1 {
		drawDisc(dst, a.X, a.Y, width/2, col)
		return
	}
	ux, uy := dx/length, dy/length
	headLen := min(length*0.45, max(12.0, width*3.8))
	headHalfW := headLen * 0.48
	shaftEnd := Point{X: b.X - ux*(headLen*0.65), Y: b.Y - uy*(headLen*0.65)}
	drawCapsule(dst, a, shaftEnd, width/2, col)

	p1 := b
	p2 := Point{X: b.X - ux*headLen - uy*headHalfW, Y: b.Y - uy*headLen + ux*headHalfW}
	p3 := Point{X: b.X - ux*headLen + uy*headHalfW, Y: b.Y - uy*headLen - ux*headHalfW}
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
	tl := Point{X: r.X, Y: r.Y}
	tr := Point{X: r.X + r.W, Y: r.Y}
	br := Point{X: r.X + r.W, Y: r.Y + r.H}
	bl := Point{X: r.X, Y: r.Y + r.H}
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
			// 近似欧氏距离到椭圆边界
			gx, gy := dx/rx, dy/ry
			grad := math.Hypot(gx, gy)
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

func applyMosaic(dst *image.NRGBA, r RectF, block int) {
	b := dst.Bounds()
	x0 := max(b.Min.X, int(math.Floor(r.X)))
	y0 := max(b.Min.Y, int(math.Floor(r.Y)))
	x1 := min(b.Max.X, int(math.Ceil(r.X+r.W)))
	y1 := min(b.Max.Y, int(math.Ceil(r.Y+r.H)))
	if x1 <= x0 || y1 <= y0 {
		return
	}
	for by := y0; by < y1; by += block {
		ey := min(y1, by+block)
		for bx := x0; bx < x1; bx += block {
			ex := min(x1, bx+block)
			var sr, sg, sb, sa, cnt int
			for y := by; y < ey; y++ {
				row := (y - b.Min.Y) * dst.Stride
				for x := bx; x < ex; x++ {
					i := row + (x-b.Min.X)*4
					sr += int(dst.Pix[i])
					sg += int(dst.Pix[i+1])
					sb += int(dst.Pix[i+2])
					sa += int(dst.Pix[i+3])
					cnt++
				}
			}
			if cnt == 0 {
				continue
			}
			avgR, avgG, avgB, avgA := uint8(sr/cnt), uint8(sg/cnt), uint8(sb/cnt), uint8(sa/cnt)
			for y := by; y < ey; y++ {
				row := (y - b.Min.Y) * dst.Stride
				for x := bx; x < ex; x++ {
					i := row + (x-b.Min.X)*4
					dst.Pix[i], dst.Pix[i+1], dst.Pix[i+2], dst.Pix[i+3] = avgR, avgG, avgB, avgA
				}
			}
		}
	}
}

func drawTextBox(dst *image.NRGBA, it Item) {
	text := strings.TrimSpace(it.Text)
	if text == "" {
		return
	}
	scale := max(1, int(math.Round(it.FontSize/8.0)))
	lines := wrapTextLines(text, it.FontSize, max(60.0, it.TextWidth))
	lh := int(math.Round(max(12.0, it.FontSize*1.35)))
	x0 := int(math.Round(it.Start.X))
	y0 := int(math.Round(it.Start.Y))
	for idx, line := range lines {
		drawBitmapText(dst, line, x0, y0+idx*lh, scale, it.Color)
	}
}

func wrapTextLines(text string, fontSize, width float64) []string {
	if text == "" {
		return []string{""}
	}
	charW := max(6.0, fontSize*0.62)
	maxChars := max(1, int(math.Floor(width/charW)))
	var out []string
	for _, para := range strings.Split(text, "\n") {
		runes := []rune(para)
		if len(runes) == 0 {
			out = append(out, "")
			continue
		}
		for len(runes) > maxChars {
			out = append(out, string(runes[:maxChars]))
			runes = runes[maxChars:]
		}
		out = append(out, string(runes))
	}
	return out
}

// 5x7 基础数字/ASCII 点阵字形表（其余非 ASCII 字符回退实心方块轮廓，确保无头纯 Go 零外部依赖导出）。
var font5x7 = map[rune][7]uint8{
	'0': {0x0E, 0x11, 0x13, 0x15, 0x19, 0x11, 0x0E},
	'1': {0x04, 0x0C, 0x04, 0x04, 0x04, 0x04, 0x0E},
	'2': {0x0E, 0x11, 0x01, 0x02, 0x04, 0x08, 0x1F},
	'3': {0x1F, 0x02, 0x04, 0x02, 0x01, 0x11, 0x0E},
	'4': {0x02, 0x06, 0x0A, 0x12, 0x1F, 0x02, 0x02},
	'5': {0x1F, 0x10, 0x1E, 0x01, 0x01, 0x11, 0x0E},
	'6': {0x06, 0x08, 0x10, 0x1E, 0x11, 0x11, 0x0E},
	'7': {0x1F, 0x01, 0x02, 0x04, 0x08, 0x08, 0x08},
	'8': {0x0E, 0x11, 0x11, 0x0E, 0x11, 0x11, 0x0E},
	'9': {0x0E, 0x11, 0x11, 0x0F, 0x01, 0x02, 0x0C},
	'A': {0x0E, 0x11, 0x11, 0x1F, 0x11, 0x11, 0x11},
	'B': {0x1E, 0x11, 0x11, 0x1E, 0x11, 0x11, 0x1E},
	'C': {0x0E, 0x11, 0x10, 0x10, 0x10, 0x11, 0x0E},
	'D': {0x1C, 0x12, 0x11, 0x11, 0x11, 0x12, 0x1C},
	'E': {0x1F, 0x10, 0x10, 0x1E, 0x10, 0x10, 0x1F},
	'F': {0x1F, 0x10, 0x10, 0x1E, 0x10, 0x10, 0x10},
	'G': {0x0E, 0x11, 0x10, 0x17, 0x11, 0x11, 0x0F},
	'H': {0x11, 0x11, 0x11, 0x1F, 0x11, 0x11, 0x11},
	'I': {0x0E, 0x04, 0x04, 0x04, 0x04, 0x04, 0x0E},
	'J': {0x07, 0x02, 0x02, 0x02, 0x02, 0x12, 0x0C},
	'K': {0x11, 0x12, 0x14, 0x18, 0x14, 0x12, 0x11},
	'L': {0x10, 0x10, 0x10, 0x10, 0x10, 0x10, 0x1F},
	'M': {0x11, 0x1B, 0x15, 0x15, 0x11, 0x11, 0x11},
	'N': {0x11, 0x19, 0x15, 0x13, 0x11, 0x11, 0x11},
	'O': {0x0E, 0x11, 0x11, 0x11, 0x11, 0x11, 0x0E},
	'P': {0x1E, 0x11, 0x11, 0x1E, 0x10, 0x10, 0x10},
	'Q': {0x0E, 0x11, 0x11, 0x11, 0x15, 0x12, 0x0D},
	'R': {0x1E, 0x11, 0x11, 0x1E, 0x14, 0x12, 0x11},
	'S': {0x0F, 0x10, 0x10, 0x0E, 0x01, 0x01, 0x1E},
	'T': {0x1F, 0x04, 0x04, 0x04, 0x04, 0x04, 0x04},
	'U': {0x11, 0x11, 0x11, 0x11, 0x11, 0x11, 0x0E},
	'V': {0x11, 0x11, 0x11, 0x11, 0x11, 0x0A, 0x04},
	'W': {0x11, 0x11, 0x11, 0x15, 0x15, 0x1B, 0x11},
	'X': {0x11, 0x11, 0x0A, 0x04, 0x0A, 0x11, 0x11},
	'Y': {0x11, 0x11, 0x0A, 0x04, 0x04, 0x04, 0x04},
	'Z': {0x1F, 0x01, 0x02, 0x04, 0x08, 0x10, 0x1F},
	'-': {0x00, 0x00, 0x00, 0x1F, 0x00, 0x00, 0x00},
	'.': {0x00, 0x00, 0x00, 0x00, 0x00, 0x0C, 0x0C},
	'!': {0x04, 0x04, 0x04, 0x04, 0x04, 0x00, 0x04},
	'?': {0x0E, 0x11, 0x01, 0x02, 0x04, 0x00, 0x04},
	':': {0x00, 0x0C, 0x0C, 0x00, 0x0C, 0x0C, 0x00},
	' ': {0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00},
}

func drawBitmapText(dst *image.NRGBA, text string, x, y, scale int, col color.NRGBA) {
	cx := x
	for _, r := range strings.ToUpper(text) {
		glyph, ok := font5x7[r]
		if !ok {
			glyph = [7]uint8{0x1F, 0x11, 0x15, 0x15, 0x15, 0x11, 0x1F}
		}
		for row := range 7 {
			bits := glyph[row]
			for colIdx := range 5 {
				if bits&(1<<uint(4-colIdx)) == 0 {
					continue
				}
				for sy := range scale {
					for sx := range scale {
						blendPixel(dst, cx+colIdx*scale+sx, y+row*scale+sy, col, 1.0)
					}
				}
			}
		}
		cx += 6 * scale
	}
}
