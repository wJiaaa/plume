// rose.go 实现三叶玫瑰曲线（r = cos 3θ）等待动画的 GPU 实例化 SDF 着色器、CPU 降级渲染与 1.6s 扫光标签。
package thinking

import (
	"image"
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"
)

const (
	// RoseFrameRate 控制三叶玫瑰曲线平滑追踪帧率（60fps）。
	RoseFrameRate = 60
	// RoseAngularSpeed 定义轨迹头沿 r = cos 3θ 行进的角速度（2 rad/s）。
	RoseAngularSpeed = 2.0
	// RoseTrailArc 定义高亮拖尾覆盖的弧度长度（1.6 rad）。
	RoseTrailArc = 1.6
	// RoseShimmerPeriodMs 定义旁侧「Thinking」标签亮带扫过周期（1.6s）。
	RoseShimmerPeriodMs = 1600.0
	// RoseEnterDelay 是首块若在 300ms 内到达则跳过等待态的门槛。
	RoseEnterDelay = 300 * time.Millisecond
	// RoseEnterDuration 是等待态从 scale 0.9 淡入的时长（280ms）。
	RoseEnterDuration = 280 * time.Millisecond
	// RoseExitDuration 是首块到达后平滑淡出的时长（200ms）。
	RoseExitDuration = 200 * time.Millisecond

	roseGuideSegments = 96
	roseTrailSegments = 48
	roseUnitSpace     = 64.0
	roseRadiusUnits   = 26.0
	roseGuideWidth    = 2.4
	roseGuideAlpha    = 0.18
)

// roseSmoothShader 在单个 Quad 内解析计算三叶玫瑰曲线（r = cos 3θ）底轨与渐变粗细拖尾的精确 SDF 覆盖，
// 以 max 合成替代多段半透明胶囊叠加，彻底消除 20×20px 小尺寸下的顶点叠脏与边缘锯齿毛刺。
var roseSmoothShader = shader.MustCompile(`package main

var InkColor vec4
var Elapsed float
var Reduced float

func segDist(p, a, b vec2) float {
	pa := p - a
	ba := b - a
	denom := dot(ba, ba)
	h := 0.0
	if denom > 1e-8 {
		h = clamp(dot(pa, ba)/denom, 0.0, 1.0)
	}
	return length(pa - ba*h)
}

func rosePt(th float) vec2 {
	r := 25.2 * cos(3.0*th)
	ang := th - 1.5707963268
	return vec2(32.0+r*cos(ang), 32.0+r*sin(ang))
}

func smoothCov(d, rad, aa float) float {
	t := clamp((rad+aa*0.5-d)/max(aa, 1e-4), 0.0, 1.0)
	return t * t * (3.0 - 2.0*t)
}

func Fragment(dst vec4, pos vec2) vec4 {
	sz := rectSize()
	side := max(min(sz.x, sz.y), 1.0)
	ox := (sz.x - side) * 0.5
	oy := (sz.y - side) * 0.5
	p := (pos - vec2(ox, oy)) * (64.0 / side)

	// 约 1.25 物理像素的亚像素抗锯齿柔边，小尺寸下无阶梯毛刺。
	pxPerUnit := max(side*pixelScale()/64.0, 0.2)
	aa := max(1.25/pxPerUnit, 0.75)

	// 1. 完整闭合三叶底轨（θ ∈ [0, π]），取最小距离实现绝对均匀透明度、零顶点叠黑。
	dGuide := 1e6
	prev := rosePt(0.0)
	for i := 1; i <= 54; i++ {
		th := 3.1415926536 * float(i) / 54.0
		cur := rosePt(th)
		dGuide = min(dGuide, segDist(p, prev, cur))
		prev = cur
	}
	aGuide := 0.28 * smoothCov(dGuide, 1.60, aa)

	// 2. 丝滑圆帽渐变拖尾：MAX 合成防重叠变黑。
	aTrail := 0.0
	if Reduced < 0.5 {
		head := 2.0 * Elapsed
		tail := head - 1.65
		prev = rosePt(tail)
		for i := 1; i <= 30; i++ {
			sMid := (float(i) - 0.5) / 30.0
			th := tail + 1.65*float(i)/30.0
			cur := rosePt(th)
			d := segDist(p, prev, cur)
			rad := 0.5 * (1.2 + 6.0*pow(sMid, 0.85))
			aSeg := pow(sMid, 1.75) * smoothCov(d, rad, aa)
			aTrail = max(aTrail, aSeg)
			prev = cur
		}
	} else {
		// 减弱动效静态代表帧：柔和点亮顶部花瓣微弧，保持视觉重心。
		prev = rosePt(-0.45)
		for i := 1; i <= 12; i++ {
			sMid := (float(i) - 0.5) / 12.0
			th := -0.45 + 0.90*float(i)/12.0
			cur := rosePt(th)
			d := segDist(p, prev, cur)
			aSeg := (0.35 + 0.45*sin(sMid*3.1415926536)) * smoothCov(d, 2.2, aa)
			aTrail = max(aTrail, aSeg)
			prev = cur
		}
	}

	outA := InkColor.a * max(aGuide, aTrail)
	if outA <= 0.002 {
		return vec4(0.0)
	}
	return vec4(InkColor.rgb*outA, outA)
}
`)

var (
	roseInkUniform     = roseSmoothShader.Uniform("InkColor")
	roseElapsedUniform = roseSmoothShader.Uniform("Elapsed")
	roseReducedUniform = roseSmoothShader.Uniform("Reduced")
)

// roseShimmerShader 在 1.6s 周期内令一道亮色光带扫过 Thinking 标签文字。
var roseShimmerShader = shader.MustCompile(`package main

var BaseColor vec4
var LitColor vec4
var Phase float

func Fragment(dst vec4, pos vec2) vec4 {
	sz := rectSize()
	w := max(sz.x, 1.0)
	// 光带从左外侧 -0.4w 扫至右外侧 +1.4w，平滑高斯过渡。
	center := (-0.4 + 1.8*Phase) * w
	half := max(w*0.28, 16.0)
	dist := abs(pos.x - center) / half
	t := clamp(1.0-dist, 0.0, 1.0)
	glow := t * t * (3.0 - 2.0*t)
	col := mix(BaseColor, LitColor, glow)
	return vec4(col.rgb*col.a, col.a)
}
`)

var (
	roseShimmerBase  = roseShimmerShader.Uniform("BaseColor")
	roseShimmerLit   = roseShimmerShader.Uniform("LitColor")
	roseShimmerPhase = roseShimmerShader.Uniform("Phase")
)

// RoseSegment 描述 64 单位空间内的一段胶囊线段几何，用于渲染与单测断言。
type RoseSegment struct {
	X1, Y1 float64
	X2, Y2 float64
	Radius float64
	Alpha  float64
}

// RosePoint 计算极坐标三叶玫瑰曲线 r = cos(3θ) 在 64×64 单位空间内的笛卡尔坐标。
func RosePoint(theta float64) (x, y float64) {
	r := roseRadiusUnits * math.Cos(3*theta)
	// 旋转 -π/2 使主花瓣自然居中向上，视觉重心端正。
	angle := theta - math.Pi/2
	return 32.0 + r*math.Cos(angle), 32.0 + r*math.Sin(angle)
}

// BuildRoseSegments 生成某时刻 elapsedSec 下的底轨与追踪轨迹胶囊线段集合（reduced=true 时冻结静态代表帧）。
func BuildRoseSegments(elapsedSec float64, reduced bool, dst []RoseSegment) []RoseSegment {
	out := dst[:0]
	// 1. 完整底轨（θ ∈ [0, π] 恰好闭合三瓣玫瑰），宽 2.4 单位、不透明度 18%。
	guideRad := roseGuideWidth * 0.5
	px, py := RosePoint(0)
	for i := 1; i <= roseGuideSegments; i++ {
		th := math.Pi * float64(i) / float64(roseGuideSegments)
		nx, ny := RosePoint(th)
		out = append(out, RoseSegment{X1: px, Y1: py, X2: nx, Y2: ny, Radius: guideRad, Alpha: roseGuideAlpha})
		px, py = nx, ny
	}
	if reduced {
		return out
	}
	// 2. 轨迹点以 2 rad/s 前进，拖尾长 1.6 rad：从尾 s=0 到头 s=1，透明度 s^1.8、线宽 0.4 + 7*s^0.9。
	head := RoseAngularSpeed * elapsedSec
	tail := head - RoseTrailArc
	px, py = RosePoint(tail)
	for i := 1; i <= roseTrailSegments; i++ {
		sMid := (float64(i) - 0.5) / float64(roseTrailSegments)
		th := tail + RoseTrailArc*float64(i)/float64(roseTrailSegments)
		nx, ny := RosePoint(th)
		alpha := math.Pow(sMid, 1.8)
		width := 0.4 + 7.0*math.Pow(sMid, 0.9)
		if alpha > 0.005 {
			out = append(out, RoseSegment{
				X1: px, Y1: py, X2: nx, Y2: ny,
				Radius: width * 0.5,
				Alpha:  alpha,
			})
		}
		px, py = nx, ny
	}
	return out
}

// glyphRasterScratch 归属单个等待指示器元素复用软件光栅缓冲区与位图，避免软件后端逐帧堆分配。
type glyphRasterScratch struct {
	rgba     *image.RGBA
	bmp      *ui.Bitmap
	alphaBuf []float32
}

func (g *glyphRasterScratch) prepare(painter *ui.Painter, box ui.Rect) (pixW, pixH int, offX, offY, uToPx, aaPx float32, dst ui.Rect, ok bool) {
	scale := painter.Scale()
	if scale <= 0 {
		scale = 1
	}
	pixW = int(math.Ceil(float64(box.W * scale)))
	pixH = int(math.Ceil(float64(box.H * scale)))
	if pixW <= 0 || pixH <= 0 {
		return 0, 0, 0, 0, 0, 0, ui.Rect{}, false
	}
	side := max(min(box.W, box.H), 1.0)
	ox := (box.W - side) * 0.5
	oy := (box.H - side) * 0.5
	uToPx = side * scale / 64.0
	pxPerUnit := max(uToPx, 0.2)
	aaUnit := max(float32(1.25)/pxPerUnit, 0.75)
	aaPx = aaUnit * uToPx
	offX = ox * scale
	offY = oy * scale
	if g.rgba == nil || g.rgba.Rect.Dx() != pixW || g.rgba.Rect.Dy() != pixH {
		g.rgba = image.NewRGBA(image.Rect(0, 0, pixW, pixH))
		g.bmp = ui.NewBitmap(g.rgba)
	}
	need := pixW * pixH
	if len(g.alphaBuf) < need {
		g.alphaBuf = make([]float32, need)
	} else {
		clear(g.alphaBuf[:need])
	}
	invScale := float32(1.0) / scale
	dst = ui.Rect{
		X: box.X,
		Y: box.Y,
		W: float32(pixW) * invScale,
		H: float32(pixH) * invScale,
	}
	return pixW, pixH, offX, offY, uToPx, aaPx, dst, true
}

func (g *glyphRasterScratch) flush(painter *ui.Painter, pixW, pixH int, ink s.Color, dst ui.Rect) {
	pix := g.rgba.Pix
	stride := g.rgba.Stride
	inkA := float32(ink.A) / 255.0
	inkR := float32(ink.R)
	inkG := float32(ink.G)
	inkB := float32(ink.B)
	for y := 0; y < pixH; y++ {
		rowA := g.alphaBuf[y*pixW : (y+1)*pixW]
		rowPix := pix[y*stride : y*stride+pixW*4]
		for x, cov := range rowA {
			off := x * 4
			outA := inkA * cov
			if outA <= 0.002 {
				rowPix[off] = 0
				rowPix[off+1] = 0
				rowPix[off+2] = 0
				rowPix[off+3] = 0
				continue
			}
			rowPix[off] = uint8(min(255, int(inkR*outA+0.5)))
			rowPix[off+1] = uint8(min(255, int(inkG*outA+0.5)))
			rowPix[off+2] = uint8(min(255, int(inkB*outA+0.5)))
			rowPix[off+3] = uint8(min(255, int(outA*255.0+0.5)))
		}
	}
	g.bmp.Update(g.rgba)
	painter.ImageRegion(g.bmp, ui.Rect{}, dst, ui.ImageOptions{})
}

func splatMaxDot(alphaBuf []float32, w, h int, cx, cy, rad, aa, weight float32) {
	if weight <= 0.002 || rad <= 0 {
		return
	}
	edge := rad + aa*0.5
	x0 := max(0, int(math.Floor(float64(cx-edge))))
	y0 := max(0, int(math.Floor(float64(cy-edge))))
	x1 := min(w-1, int(math.Ceil(float64(cx+edge))))
	y1 := min(h-1, int(math.Ceil(float64(cy+edge))))
	if x0 > x1 || y0 > y1 {
		return
	}
	edgeSq := edge * edge
	inner := rad - aa*0.5
	innerSq := float32(-1)
	if inner > 0 {
		innerSq = inner * inner
	}
	invAA := float32(1.0) / max(aa, 1e-4)
	for py := y0; py <= y1; py++ {
		dy := float32(py) + 0.5 - cy
		dy2 := dy * dy
		rowOff := py * w
		for px := x0; px <= x1; px++ {
			dx := float32(px) + 0.5 - cx
			d2 := dx*dx + dy2
			if d2 >= edgeSq {
				continue
			}
			var cov float32
			if d2 <= innerSq {
				cov = 1
			} else {
				t := (edge - float32(math.Sqrt(float64(d2)))) * invAA
				if t <= 0 {
					continue
				}
				if t >= 1 {
					cov = 1
				} else {
					cov = t * t * (3.0 - 2.0*t)
				}
			}
			a := weight * cov
			if a > alphaBuf[rowOff+px] {
				alphaBuf[rowOff+px] = a
			}
		}
	}
}

func splatMaxCapsule(alphaBuf []float32, w, h int, ax, ay, bx, by, rad, aa, weight float32) {
	if weight <= 0.002 || rad <= 0 {
		return
	}
	bax := bx - ax
	bay := by - ay
	denom := bax*bax + bay*bay
	if denom <= 1e-8 {
		splatMaxDot(alphaBuf, w, h, ax, ay, rad, aa, weight)
		return
	}
	invDenom := float32(1.0) / denom
	edge := rad + aa*0.5
	x0 := max(0, int(math.Floor(float64(min(ax, bx)-edge))))
	y0 := max(0, int(math.Floor(float64(min(ay, by)-edge))))
	x1 := min(w-1, int(math.Ceil(float64(max(ax, bx)+edge))))
	y1 := min(h-1, int(math.Ceil(float64(max(ay, by)+edge))))
	if x0 > x1 || y0 > y1 {
		return
	}
	edgeSq := edge * edge
	inner := rad - aa*0.5
	innerSq := float32(-1)
	if inner > 0 {
		innerSq = inner * inner
	}
	invAA := float32(1.0) / max(aa, 1e-4)
	for py := y0; py <= y1; py++ {
		pay := float32(py) + 0.5 - ay
		rowOff := py * w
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
			if d2 >= edgeSq {
				continue
			}
			var cov float32
			if d2 <= innerSq {
				cov = 1
			} else {
				t := (edge - float32(math.Sqrt(float64(d2)))) * invAA
				if t <= 0 {
					continue
				}
				if t >= 1 {
					cov = 1
				} else {
					cov = t * t * (3.0 - 2.0*t)
				}
			}
			a := weight * cov
			if a > alphaBuf[rowOff+px] {
				alphaBuf[rowOff+px] = a
			}
		}
	}
}

func roseShaderPt(th float64) (float32, float32) {
	r := 25.2 * math.Cos(3.0*th)
	ang := th - math.Pi/2
	return float32(32.0 + r*math.Cos(ang)), float32(32.0 + r*math.Sin(ang))
}

func paintRoseRaster(painter *ui.Painter, box ui.Rect, elapsedSec float64, ink s.Color, reduced bool, scratch *RoseScratch) {
	pixW, pixH, offX, offY, uToPx, aaPx, dst, ok := scratch.raster.prepare(painter, box)
	if !ok {
		return
	}
	alphaBuf := scratch.raster.alphaBuf
	guideRad := float32(1.60) * uToPx
	px, py := roseShaderPt(0)
	px = offX + px*uToPx
	py = offY + py*uToPx
	for i := 1; i <= 54; i++ {
		th := math.Pi * float64(i) / 54.0
		nx, ny := roseShaderPt(th)
		nx = offX + nx*uToPx
		ny = offY + ny*uToPx
		splatMaxCapsule(alphaBuf, pixW, pixH, px, py, nx, ny, guideRad, aaPx, 0.28)
		px = nx
		py = ny
	}
	if !reduced {
		head := 2.0 * elapsedSec
		tail := head - 1.65
		px, py = roseShaderPt(tail)
		px = offX + px*uToPx
		py = offY + py*uToPx
		for i := 1; i <= 30; i++ {
			sMid := (float64(i) - 0.5) / 30.0
			th := tail + 1.65*float64(i)/30.0
			nx, ny := roseShaderPt(th)
			nx = offX + nx*uToPx
			ny = offY + ny*uToPx
			rad := float32(0.5*(1.2+6.0*math.Pow(sMid, 0.85))) * uToPx
			weight := float32(math.Pow(sMid, 1.75))
			splatMaxCapsule(alphaBuf, pixW, pixH, px, py, nx, ny, rad, aaPx, weight)
			px = nx
			py = ny
		}
	} else {
		px, py = roseShaderPt(-0.45)
		px = offX + px*uToPx
		py = offY + py*uToPx
		staticRad := float32(2.2) * uToPx
		for i := 1; i <= 12; i++ {
			sMid := (float64(i) - 0.5) / 12.0
			th := -0.45 + 0.90*float64(i)/12.0
			nx, ny := roseShaderPt(th)
			nx = offX + nx*uToPx
			ny = offY + ny*uToPx
			weight := float32(0.35 + 0.45*math.Sin(sMid*math.Pi))
			splatMaxCapsule(alphaBuf, pixW, pixH, px, py, nx, ny, staticRad, aaPx, weight)
			px = nx
			py = ny
		}
	}
	scratch.raster.flush(painter, pixW, pixH, ink, dst)
}

// RoseScratch 归属单个三叶玫瑰元素复用几何、着色器值与软件光栅缓冲，实现 60fps 零每帧堆分配。
type RoseScratch struct {
	segs   []RoseSegment
	quads  []ui.Rect
	data   []float32
	vals   *shader.Values
	raster glyphRasterScratch
}

// PaintRoseFrame 在 GPU 路径走单 Quad 解析抗锯齿着色器、在软件后端走等价原生 Go 光栅化将三叶玫瑰绘制到 box 中。
func PaintRoseFrame(painter *ui.Painter, box ui.Rect, elapsedSec float64, ink s.Color, reduced bool, scratch *RoseScratch) {
	if painter == nil || box.W <= 0 || box.H <= 0 {
		return
	}
	if scratch == nil {
		scratch = &RoseScratch{}
	}
	// 非 GPU 加速路径直接走原生 Go 解析 SDF 光栅化，规避 Kage 字节码解释器逐像素三角函数循环开销。
	if !painter.Accelerated() {
		paintRoseRaster(painter, box, elapsedSec, ink, reduced, scratch)
		return
	}
	if scratch.vals == nil {
		scratch.vals = roseSmoothShader.NewValues()
	}
	red := float32(0)
	if reduced {
		red = 1
	}
	scratch.vals.Color(roseInkUniform, ink).
		Float(roseElapsedUniform, float32(elapsedSec)).
		Float(roseReducedUniform, red)
	roseSmoothShader.Draw(painter, box, shader.Options{Values: scratch.vals})
}

// DrawRoseWait 渲染完整的三叶玫瑰曲线 + 1.6s 扫光等待标签（如「Thinking」），尺寸为字号的 1.5 倍。
func DrawRoseWait(
	key string,
	label func() string,
	fontSize float32,
	ink func() s.Color,
	muted func() s.Color,
	reduced func() bool,
) ui.Element {
	if fontSize <= 0 {
		fontSize = 13
	}
	iconSide := float32(math.Round(float64(fontSize * 1.5)))
	rowH := max(iconSide, fontSize*1.5)
	c := ui.Current()
	origin := c.Now()
	scratch := &RoseScratch{}

	row := ui.Row().Key(key).Style(s.Align(s.Center), s.Gap(6), s.Height(rowH), s.NoShrink(true))
	row.Children(func() {
		iconBox := ui.Box().Key(key+"-rose").Style(s.Width(iconSide), s.Height(iconSide), s.NoShrink(true))
		iconBox.AccessHidden(true)
		iconBox.Draw(func(painter *ui.Painter, rect ui.Rect) {
			red := (reduced != nil && ui.Untrack(reduced)) || painter.ReduceMotion()
			if !red {
				painter.AnimationFrameRate(RoseFrameRate)
			}
			elapsed := max(0.0, painter.Now().Sub(origin).Seconds())
			col := s.RGB(20, 20, 20)
			if ink != nil {
				col = ui.Untrack(ink)
			}
			PaintRoseFrame(painter, rect, elapsed, col, red, scratch)
		})

		_ = drawShimmerLabelWithOrigin(key+"-label", origin, label, fontSize, rowH, ink, muted, reduced)
	})
	return row
}
