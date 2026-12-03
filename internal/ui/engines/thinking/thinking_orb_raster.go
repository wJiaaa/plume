// thinking_orb_raster.go 提供思考球每元素可复用帧缓冲与无损原生 Go 解析 SDF 光栅化器。
package thinking

import (
	"image"
	"math"

	"github.com/egoist/mygo/ui"
)

// orbRenderScratch 归属单个思考球元素（经 ui.Local 持久持有），复用全部临时切片与软件光栅位图，
// 实现 30fps 运行期每帧零堆分配。
type orbRenderScratch struct {
	dots    []orbDot
	lines   []orbLine
	sortTmp []orbDot
	rects   []ui.Rect
	data    []float32
	rgba    *image.RGBA
	bmp     *ui.Bitmap
}

func (s *orbRenderScratch) resetDots(capacity int) []orbDot {
	if s == nil {
		return make([]orbDot, 0, capacity)
	}
	if cap(s.dots) < capacity {
		s.dots = make([]orbDot, 0, capacity)
	}
	return s.dots[:0]
}

func (s *orbRenderScratch) resetLines(capacity int) []orbLine {
	if s == nil {
		return make([]orbLine, 0, capacity)
	}
	if cap(s.lines) < capacity {
		s.lines = make([]orbLine, 0, capacity)
	}
	return s.lines[:0]
}

func (s *orbRenderScratch) finalize(dots []orbDot, lines []orbLine, rMin float64) orbFrame {
	var tmpPtr *[]orbDot
	if s != nil {
		s.dots = dots
		s.lines = lines
		tmpPtr = &s.sortTmp
	}
	return orbFinalizeFrameInto(dots, lines, tmpPtr, rMin)
}

func (s *orbRenderScratch) resetInstances(count, stride int) ([]ui.Rect, []float32) {
	if s == nil {
		return make([]ui.Rect, 0, count), make([]float32, 0, count*stride)
	}
	if cap(s.rects) < count {
		s.rects = make([]ui.Rect, 0, count)
	}
	if cap(s.data) < count*stride {
		s.data = make([]float32, 0, count*stride)
	}
	return s.rects[:0], s.data[:0]
}

func (s *orbRenderScratch) saveInstances(rects []ui.Rect, data []float32) {
	if s == nil {
		return
	}
	s.rects = rects
	s.data = data
}

// paintThinkingOrbRaster 在非 GPU 加速路径下以与 thinkingOrbShader 完全一致的解析 SDF 公式
// 原生光栅化到可复用位图，避免 MyGo 软件着色器解释器（shaderir/interp）的逐像素解释开销。
func paintThinkingOrbRaster(painter *ui.Painter, box ui.Rect, frame orbFrame, darkMix float32, scratch *orbRenderScratch) {
	scale := painter.Scale()
	if scale <= 0 {
		scale = 1
	}
	invScale := float32(1.0) / scale
	margin := float32(4.0)
	qx0 := float32(math.Floor(float64((box.X - margin) * scale)))
	qy0 := float32(math.Floor(float64((box.Y - margin) * scale)))
	qx1 := float32(math.Ceil(float64((box.X + box.W + margin) * scale)))
	qy1 := float32(math.Ceil(float64((box.Y + box.H + margin) * scale)))
	pixW := int(qx1 - qx0)
	pixH := int(qy1 - qy0)
	if pixW <= 0 || pixH <= 0 {
		return
	}

	var rgba *image.RGBA
	var bmp *ui.Bitmap
	if scratch != nil {
		if scratch.rgba == nil || scratch.rgba.Rect.Dx() != pixW || scratch.rgba.Rect.Dy() != pixH {
			scratch.rgba = image.NewRGBA(image.Rect(0, 0, pixW, pixH))
			scratch.bmp = ui.NewBitmap(scratch.rgba)
		} else {
			clear(scratch.rgba.Pix)
		}
		rgba = scratch.rgba
		bmp = scratch.bmp
	} else {
		rgba = image.NewRGBA(image.Rect(0, 0, pixW, pixH))
	}

	pix := rgba.Pix
	stride := rgba.Stride
	originX := box.X*scale - qx0
	originY := box.Y*scale - qy0

	for i := range frame.lines {
		l := frame.lines[i]
		ax := originX + float32(l.x1)*scale
		ay := originY + float32(l.y1)*scale
		bx := originX + float32(l.x2)*scale
		by := originY + float32(l.y2)*scale
		radPx := float32(l.w) * 0.5 * scale
		gray := orbInkGray(l.white, darkMix)
		alpha := float32(min(1, max(0, l.a)))
		orbRasterCapsule(pix, stride, pixW, pixH, ax, ay, bx, by, radPx, gray, alpha)
	}
	for i := range frame.dots {
		d := frame.dots[i]
		cx := originX + float32(d.x)*scale
		cy := originY + float32(d.y)*scale
		radPx := float32(d.r) * scale
		gray := orbInkGray(d.white, darkMix)
		alpha := float32(min(1, max(0, d.a)))
		orbRasterDot(pix, stride, pixW, pixH, cx, cy, radPx, gray, alpha)
	}

	if bmp == nil {
		bmp = ui.NewBitmap(rgba)
	} else {
		bmp.Update(rgba)
	}
	dst := ui.Rect{
		X: qx0 * invScale,
		Y: qy0 * invScale,
		W: float32(pixW) * invScale,
		H: float32(pixH) * invScale,
	}
	painter.ImageRegion(bmp, ui.Rect{}, dst, ui.ImageOptions{})
}

func orbRasterDot(pix []byte, stride, w, h int, cx, cy, radPx, gray, alpha float32) {
	if alpha <= 0.001 || radPx <= 0 {
		return
	}
	reach := radPx + 0.5
	x0 := max(0, int(math.Floor(float64(cx-reach))))
	y0 := max(0, int(math.Floor(float64(cy-reach))))
	x1 := min(w-1, int(math.Ceil(float64(cx+reach))))
	y1 := min(h-1, int(math.Ceil(float64(cy+reach))))
	if x0 > x1 || y0 > y1 {
		return
	}
	thinMul := float32(1)
	if radPx < 0.5 {
		thinMul = radPx * 2.0
	}
	reachSq := reach * reach
	inner := radPx - 0.5
	innerSq := float32(-1)
	if inner > 0 {
		innerSq = inner * inner
	}
	for py := y0; py <= y1; py++ {
		dy := float32(py) + 0.5 - cy
		dy2 := dy * dy
		rowOff := py * stride
		for px := x0; px <= x1; px++ {
			dx := float32(px) + 0.5 - cx
			d2 := dx*dx + dy2
			if d2 >= reachSq {
				continue
			}
			var cov float32
			if d2 <= innerSq {
				cov = 1
			} else {
				cov = radPx - float32(math.Sqrt(float64(d2))) + 0.5
				if cov > 1 {
					cov = 1
				} else if cov < 0 {
					continue
				}
			}
			outA := alpha * cov * thinMul
			if outA <= 0.001 {
				continue
			}
			orbBlendPremulGray(pix, rowOff+px*4, gray, outA)
		}
	}
}

func orbRasterCapsule(pix []byte, stride, w, h int, ax, ay, bx, by, radPx, gray, alpha float32) {
	if alpha <= 0.001 || radPx <= 0 {
		return
	}
	bax := bx - ax
	bay := by - ay
	denom := bax*bax + bay*bay
	if denom <= 1e-8 {
		orbRasterDot(pix, stride, w, h, ax, ay, radPx, gray, alpha)
		return
	}
	invDenom := float32(1.0) / denom
	reach := radPx + 0.5
	x0 := max(0, int(math.Floor(float64(min(ax, bx)-reach))))
	y0 := max(0, int(math.Floor(float64(min(ay, by)-reach))))
	x1 := min(w-1, int(math.Ceil(float64(max(ax, bx)+reach))))
	y1 := min(h-1, int(math.Ceil(float64(max(ay, by)+reach))))
	if x0 > x1 || y0 > y1 {
		return
	}
	thinMul := float32(1)
	if radPx < 0.5 {
		thinMul = radPx * 2.0
	}
	reachSq := reach * reach
	for py := y0; py <= y1; py++ {
		pay := float32(py) + 0.5 - ay
		rowOff := py * stride
		for px := x0; px <= x1; px++ {
			pax := float32(px) + 0.5 - ax
			hh := (pax*bax + pay*bay) * invDenom
			if hh < 0 {
				hh = 0
			} else if hh > 1 {
				hh = 1
			}
			dx := pax - bax*hh
			dy := pay - bay*hh
			d2 := dx*dx + dy*dy
			if d2 >= reachSq {
				continue
			}
			cov := radPx - float32(math.Sqrt(float64(d2))) + 0.5
			if cov > 1 {
				cov = 1
			} else if cov < 0 {
				continue
			}
			outA := alpha * cov * thinMul
			if outA <= 0.001 {
				continue
			}
			orbBlendPremulGray(pix, rowOff+px*4, gray, outA)
		}
	}
}

// orbBlendPremulGray 以严格单色预乘灰阶执行 src-over 混合，确保 R==G==B 无色偏。
func orbBlendPremulGray(pix []byte, off int, gray, outA float32) {
	invA := 1 - outA
	srcG := gray * outA * 255
	srcA := outA * 255
	dstG := float32(pix[off])
	dstA := float32(pix[off+3])
	g := uint8(min(255, int(srcG+dstG*invA+0.5)))
	a := uint8(min(255, int(srcA+dstA*invA+0.5)))
	pix[off] = g
	pix[off+1] = g
	pix[off+2] = g
	pix[off+3] = a
}
