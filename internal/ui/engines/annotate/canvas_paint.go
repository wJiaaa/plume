// canvas_paint.go 实现标注画布的实时矢量预览渲染（平滑贝塞尔画笔、实心箭头、真椭圆、
// 所见即所得马赛克笔刷、文字胶囊与白描边、选中态天蓝虚线框及 10px 蓝底白边手柄）。
package annotate

import (
	"image"
	"image/color"
	"math"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

var (
	selBoxStroke = ui.RGBA(56, 189, 248, 0.95) // sky-400
	selBoxFill   = ui.RGBA(56, 189, 248, 0.10) // sky-400 / 10%
	selHandleBg  = ui.RGB(14, 165, 233)        // sky-500
	selHandleRim = ui.RGB(255, 255, 255)       // 2px 白边
	selShadow    = ui.RGBA(0, 0, 0, 0.35)
)

func toUIColor(c color.NRGBA) ui.Color {
	return ui.RGBA(c.R, c.G, c.B, float32(c.A)/255.0)
}

func paintPreviewItem(painter *ui.Painter, m ViewportMapping, it Item, selected, editingText bool, srcImg *image.NRGBA, st *CanvasState, p theme.Palette) {
	col := toUIColor(it.Color)
	sw := max(float32(1.5), float32(it.StrokeWidth*m.Scale))

	switch it.Kind {
	case ToolPen:
		paintSmoothPenPreview(painter, m, it.Points, sw, col)
	case ToolLine:
		x0, y0 := m.ImageToScreen(it.Start)
		x1, y1 := m.ImageToScreen(it.End)
		var path ui.Path
		path.MoveTo(x0, y0).LineTo(x1, y1)
		painter.StrokePath(&path, sw, col)
	case ToolArrow:
		paintArrowPreview(painter, m, it.Start, it.End, it.StrokeWidth, sw, col)
	case ToolRect:
		b := it.Bounds()
		x, y := m.ImageToScreen(Point{X: b.X, Y: b.Y})
		painter.Stroke(ui.Rect{X: x, Y: y, W: float32(b.W * m.Scale), H: float32(b.H * m.Scale)}, col, 0, sw)
	case ToolEllipse:
		paintEllipsePreview(painter, m, it.Bounds(), sw, col)
	case ToolStep:
		paintStepPreview(painter, m, it, col)
	case ToolMosaic:
		paintMosaicPreview(painter, m, it, srcImg, st, p)
	case ToolText:
		if !editingText {
			paintTextPreview(painter, m, it, col)
		}
	}

	if selected && !editingText {
		paintSelectionChrome(painter, m, it)
	}
}

func paintSmoothPenPreview(painter *ui.Painter, m ViewportMapping, pts []Point, sw float32, col ui.Color) {
	n := len(pts)
	if n == 0 {
		return
	}
	if n == 1 {
		x, y := m.ImageToScreen(pts[0])
		r := max(float32(1), sw/2)
		painter.Fill(ui.Rect{X: x - r, Y: y - r, W: r * 2, H: r * 2}, col, r)
		return
	}
	var path ui.Path
	x0, y0 := m.ImageToScreen(pts[0])
	path.MoveTo(x0, y0)
	if n == 2 {
		x1, y1 := m.ImageToScreen(pts[1])
		path.LineTo(x1, y1)
	} else {
		for i := 1; i < n-1; i++ {
			cx, cy := m.ImageToScreen(pts[i])
			nx, ny := m.ImageToScreen(pts[i+1])
			path.QuadTo(cx, cy, (cx+nx)/2, (cy+ny)/2)
		}
		lx, ly := m.ImageToScreen(pts[n-1])
		path.LineTo(lx, ly)
	}
	painter.StrokePath(&path, sw, col)
}

func paintArrowPreview(painter *ui.Painter, m ViewportMapping, a, b Point, imgWidth float64, sw float32, col ui.Color) {
	shaftEnd, p1, p2, p3, ok := arrowGeometry(a, b, max(2.0, imgWidth))
	if !ok {
		x0, y0 := m.ImageToScreen(a)
		r := max(float32(1), sw/2)
		painter.Fill(ui.Rect{X: x0 - r, Y: y0 - r, W: r * 2, H: r * 2}, col, r)
		return
	}
	ax, ay := m.ImageToScreen(a)
	sx, sy := m.ImageToScreen(shaftEnd)
	var shaft ui.Path
	shaft.MoveTo(ax, ay).LineTo(sx, sy)
	painter.StrokePath(&shaft, sw, col)

	x1, y1 := m.ImageToScreen(p1)
	x2, y2 := m.ImageToScreen(p2)
	x3, y3 := m.ImageToScreen(p3)
	var head ui.Path
	head.MoveTo(x1, y1).LineTo(x2, y2).LineTo(x3, y3).Close()
	painter.FillPath(&head, col)
}

func paintEllipsePreview(painter *ui.Painter, m ViewportMapping, b RectF, sw float32, col ui.Color) {
	x, y := m.ImageToScreen(Point{X: b.X, Y: b.Y})
	w, h := float32(b.W*m.Scale), float32(b.H*m.Scale)
	if w < 1 || h < 1 {
		return
	}
	rx, ry := w/2, h/2
	cx, cy := x+rx, y+ry
	const kappa float32 = 0.5522847498
	ox, oy := rx*kappa, ry*kappa
	var path ui.Path
	path.MoveTo(cx+rx, cy).
		CubeTo(cx+rx, cy+oy, cx+ox, cy+ry, cx, cy+ry).
		CubeTo(cx-ox, cy+ry, cx-rx, cy+oy, cx-rx, cy).
		CubeTo(cx-rx, cy-oy, cx-ox, cy-ry, cx, cy-ry).
		CubeTo(cx+ox, cy-ry, cx+rx, cy-oy, cx+rx, cy).
		Close()
	painter.StrokePath(&path, sw, col)
}

func paintStepPreview(painter *ui.Painter, m ViewportMapping, it Item, col ui.Color) {
	cx, cy := m.ImageToScreen(it.Start)
	r := max(float32(9), float32(it.EffectiveStepRadius()*m.Scale))
	ring := max(float32(1.5), r/7.0)
	box := ui.Rect{X: cx - r, Y: cy - r, W: r * 2, H: r * 2}
	painter.Fill(box, col, r)
	painter.Stroke(box, ui.RGBA(255, 255, 255, 0.95), r, ring)
	lbl := strconv.Itoa(max(1, it.StepNumber))
	fs := max(float32(10), r*1.15)
	tw := float32(len(lbl)) * fs * 0.56
	painter.Text(cx-tw/2, cy-fs*0.58+r*0.04, lbl, fs, ui.RGB(255, 255, 255))
}

func paintMosaicPreview(painter *ui.Painter, m ViewportMapping, it Item, srcImg *image.NRGBA, st *CanvasState, p theme.Palette) {
	block := max(2, it.MosaicBlock)
	if srcImg == nil {
		b := it.Bounds()
		x, y := m.ImageToScreen(Point{X: b.X, Y: b.Y})
		w, h := float32(b.W*m.Scale), float32(b.H*m.Scale)
		painter.Fill(ui.Rect{X: x, Y: y, W: w, H: h}, ui.RGBA(120, 120, 128, 0.42), 2)
		painter.Stroke(ui.Rect{X: x, Y: y, W: w, H: h}, p.Accent, 2, 1.2)
		return
	}
	if st.mosaicCacheSrc != srcImg {
		st.mosaicCacheSrc = srcImg
		st.mosaicCache = make(map[mosaicCacheKey]color.NRGBA, 256)
	}
	imgB := srcImg.Bounds()
	drawCell := func(gx, gy int) {
		x0 := imgB.Min.X + gx*block
		y0 := imgB.Min.Y + gy*block
		x1 := min(imgB.Max.X, x0+block)
		y1 := min(imgB.Max.Y, y0+block)
		if x1 <= x0 || y1 <= y0 {
			return
		}
		key := mosaicCacheKey{block: block, gx: gx, gy: gy}
		avg, ok := st.mosaicCache[key]
		if !ok {
			avg = averageBlockColor(srcImg, x0, y0, x1, y1)
			st.mosaicCache[key] = avg
		}
		sx0, sy0 := m.ImageToScreen(Point{X: float64(x0 - imgB.Min.X), Y: float64(y0 - imgB.Min.Y)})
		sx1, sy1 := m.ImageToScreen(Point{X: float64(x1 - imgB.Min.X), Y: float64(y1 - imgB.Min.Y)})
		painter.Fill(ui.Rect{X: sx0, Y: sy0, W: max(float32(1), sx1-sx0), H: max(float32(1), sy1-sy0)}, toUIColor(avg), 0)
	}

	if len(it.Points) > 0 {
		cells := collectMosaicCells(it.Points, block, max(4.0, it.MosaicBrush), imgB.Dx(), imgB.Dy())
		for _, cell := range cells {
			drawCell(cell.gx, cell.gy)
		}
		return
	}
	// 兼容旧版矩形马赛克项
	r := it.Bounds()
	gx0 := max(0, int(math.Floor(r.X/float64(block))))
	gy0 := max(0, int(math.Floor(r.Y/float64(block))))
	gx1 := min((imgB.Dx()-1)/block, int(math.Floor((r.X+r.W)/float64(block))))
	gy1 := min((imgB.Dy()-1)/block, int(math.Floor((r.Y+r.H)/float64(block))))
	for gy := gy0; gy <= gy1; gy++ {
		for gx := gx0; gx <= gx1; gx++ {
			drawCell(gx, gy)
		}
	}
}

func paintMosaicCursor(painter *ui.Painter, m ViewportMapping, imgPt Point, brush float64) {
	cx, cy := m.ImageToScreen(imgPt)
	r := max(float32(4), float32(brush*0.5*m.Scale))
	ring := ui.Rect{X: cx - r, Y: cy - r, W: r * 2, H: r * 2}
	painter.Fill(ring, ui.RGBA(255, 255, 255, 0.15), r)
	painter.Stroke(ui.Rect{X: ring.X - 1, Y: ring.Y - 1, W: ring.W + 2, H: ring.H + 2}, ui.RGBA(0, 0, 0, 0.35), r+1, 1)
	painter.Stroke(ring, ui.RGBA(255, 255, 255, 0.8), r, 1.2)
}

func paintTextPreview(painter *ui.Painter, m ViewportMapping, it Item, col ui.Color) {
	if strings.TrimSpace(it.Text) == "" {
		return
	}
	b := it.Bounds()
	x, y := m.ImageToScreen(Point{X: b.X, Y: b.Y})
	w, h := float32(b.W*m.Scale), float32(b.H*m.Scale)
	fs := max(float32(10), float32(it.FontSize*m.Scale))
	pad := max(float32(3), float32(it.TextPadding()*m.Scale))
	if it.TextBg.A > 0 {
		painter.Fill(ui.Rect{X: x, Y: y, W: w, H: h}, toUIColor(it.TextBg), max(float32(3), fs*0.2))
	}
	lh := max(float32(12), fs*1.35)
	lines := wrapTextLines(it.Text, it.FontSize, max(24.0, b.W-it.TextPadding()*2))
	halo := ui.RGBA(255, 255, 255, 0.85)
	for idx, line := range lines {
		tx := x + pad
		ty := y + pad + float32(idx)*lh
		if it.TextBg.A == 0 {
			painter.Text(tx-1, ty, line, fs, halo)
			painter.Text(tx+1, ty, line, fs, halo)
			painter.Text(tx, ty-1, line, fs, halo)
			painter.Text(tx, ty+1, line, fs, halo)
		}
		painter.Text(tx, ty, line, fs, col)
	}
}

func paintSelectionChrome(painter *ui.Painter, m ViewportMapping, it Item) {
	b := it.Bounds()
	x, y := m.ImageToScreen(Point{X: b.X, Y: b.Y})
	w, h := float32(b.W*m.Scale), float32(b.H*m.Scale)
	pad := float32(4)
	selBox := ui.Rect{X: x - pad, Y: y - pad, W: max(float32(8), w+pad*2), H: max(float32(8), h+pad*2)}
	painter.Fill(selBox, selBoxFill, 3)
	painter.StrokeDashed(selBox, selBoxStroke, 3, 1)

	for _, hnd := range it.Handles() {
		hx, hy := m.ImageToScreen(hnd.Pos)
		hr := ui.Rect{X: hx - 5, Y: hy - 5, W: 10, H: 10}
		painter.Shadow(hr, 5, 0, 1, 3, 0, selShadow)
		painter.Fill(hr, selHandleBg, 5)
		painter.Stroke(hr, selHandleRim, 5, 2)
	}
}
