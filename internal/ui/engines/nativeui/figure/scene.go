// Package figure 实现智能界面的统一画图工具：函数曲线、几何图形、受力箭头与物体共用一套坐标、
// 配色、标注避让、时间轴和拖动交互，调用方只提供数学坐标下的图形描述。
//
// scene.go 定义图形描述、坐标范围推导、像素映射与刻度计算（纯计算，不绘制）。
package figure

import (
	"math"
	"strconv"
)

// Kind 是图形种类。
type Kind string

// 画图工具支持的图形种类。
const (
	KindCurve   Kind = "curve"
	KindLine    Kind = "line"
	KindArrow   Kind = "arrow"
	KindPoint   Kind = "point"
	KindCircle  Kind = "circle"
	KindArc     Kind = "arc"
	KindPolygon Kind = "polygon"
	KindLabel   Kind = "label"
	KindBody    Kind = "body"
)

// Vec 是数学坐标系中的一点，Y 轴向上。
type Vec struct{ X, Y float64 }

func (v Vec) finite() bool {
	return !math.IsNaN(v.X) && !math.IsInf(v.X, 0) && !math.IsNaN(v.Y) && !math.IsInf(v.Y, 0)
}

// Range 是一条坐标轴的显示范围；Set 为假表示由内容推导。
type Range struct {
	Min, Max float64
	Set      bool
}

func (r Range) span() float64 { return r.Max - r.Min }

// cut 把超出画面的一段截到声明的范围内：默认只截两头都超出的，loose 为真时有交集就截。
func (r Range) cut(declared Range, loose bool) Range {
	across := r.Min <= declared.Min && r.Max >= declared.Max
	if !declared.Set || (!across && (!loose || r.Max < declared.Min || r.Min > declared.Max)) {
		return r
	}
	return Range{Min: max(r.Min, declared.Min), Max: min(r.Max, declared.Max), Set: true}
}

func (r Range) include(v float64) Range {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return r
	}
	if !r.Set {
		return Range{Min: v, Max: v, Set: true}
	}
	return Range{Min: min(r.Min, v), Max: max(r.Max, v), Set: true}
}

// Drag 描述可拖动点写回的变量：X/Y 写回坐标，Angle 写回绕 Center 的角度（0–360 度）。
type Drag struct {
	X, Y, Angle string
	Center      Vec
}

// Active 报告该点是否可拖动。
func (d Drag) Active() bool { return d.X != "" || d.Y != "" || d.Angle != "" }

// Shape 是一个待绘制图形；角度一律为度，长度为数学坐标单位，Width 为像素线宽。
type Shape struct {
	Kind     Kind
	Points   []Vec
	Depth    []float64 // 三维坐标的第三个数，与 Points 一一对应；为空表示平面图形
	Fn       func(x float64) float64
	Domain   Range
	R        float64
	From, To float64
	W, H     float64
	Rotate   float64
	Power    float64
	Order    int // 三维的线并排画几根，用来表示双键、三键
	Body     string
	Color    string
	Label    string
	Width    float32
	Dash     bool
	Fill     bool
	Flip     bool
	Drag     Drag
}

// Scene 是某一时刻的完整画面。
type Scene struct {
	X, Y           Range
	Axes, Grid     bool
	Equal          bool
	XLabel, YLabel string
	View           [2]float64 // 三维画面的初始角度：绕竖轴、俯仰，度
	ViewSet        bool
	Shapes         []Shape
}

// extent 返回图形除曲线以外的坐标包围点，供范围推导与越界检查。
func (sh Shape) extent() []Vec {
	if len(sh.Depth) > 0 {
		return nil // 三维图形按自己的包围球取景，不撑大平面坐标的范围
	}
	switch sh.Kind {
	case KindCircle, KindArc:
		if len(sh.Points) == 0 {
			return nil
		}
		c := sh.Points[0]
		return []Vec{{c.X - sh.R, c.Y - sh.R}, {c.X + sh.R, c.Y + sh.R}}
	case KindBody:
		if len(sh.Points) == 0 || sh.Body == BodyStars || sh.Body == BodyHole {
			return nil
		}
		x0, y0, x1, y1 := bodyBox(sh)
		return []Vec{{x0, y0}, {x1, y1}}
	case KindCurve:
		return nil
	}
	return sh.Points
}

const (
	fallbackSpan  = 10.0
	autoPadRatio  = 0.08
	maxGrowRatio  = 2.0
	rangeEpsilon  = 1e-9
	curveFitSteps = 64
)

// FitRanges 依据整个时间段内的多帧画面确定稳定的显示范围：未声明的范围由内容推导，
// 已声明的范围在移动物体越界时适度放大；返回值 overflow 表示仍有物体超出最大放大范围。
func FitRanges(frames []Scene) (x, y Range, overflow bool) {
	if x, y, overflow = fitRanges(frames, false); overflow {
		return fitRanges(frames, true)
	}
	return x, y, overflow
}

// fitRanges 里贯穿画面的直线（对称轴、辅助线、画远的光线）按声明的范围截断，不撑大范围；
// cutLines 为真时，凡是有一段在画面里的直线都截断。
func fitRanges(frames []Scene, cutLines bool) (x, y Range, overflow bool) {
	if len(frames) == 0 {
		return Range{Min: 0, Max: fallbackSpan, Set: true}, Range{Min: 0, Max: fallbackSpan, Set: true}, false
	}
	declX, declY := frames[0].X, frames[0].Y
	var boxX, boxY Range
	for _, fr := range frames {
		for _, sh := range fr.Shapes {
			var ownX, ownY Range
			for _, v := range sh.extent() {
				if v.finite() {
					ownX, ownY = ownX.include(v.X), ownY.include(v.Y)
				}
			}
			if sh.Kind == KindLine && ownX.Set {
				ownX, ownY = ownX.cut(declX, cutLines), ownY.cut(declY, cutLines)
			}
			if ownX.Set {
				boxX, boxY = boxX.include(ownX.Min).include(ownX.Max), boxY.include(ownY.Min).include(ownY.Max)
			}
		}
	}
	x, overX := settleRange(declX, boxX, frames[0].Shapes)
	fitY := boxY
	if !declY.Set {
		for _, fr := range frames {
			fitY = includeCurves(fitY, fr.Shapes, x)
		}
	}
	y, overY := settleRange(declY, fitY, nil)
	return x, y, overX || overY
}

func settleRange(declared, content Range, shapes []Shape) (Range, bool) {
	if !declared.Set {
		for _, sh := range shapes {
			if sh.Kind == KindCurve && sh.Domain.Set {
				content = content.include(sh.Domain.Min).include(sh.Domain.Max)
			}
		}
		if !content.Set {
			return Range{Min: 0, Max: fallbackSpan, Set: true}, false
		}
		pad := content.span() * autoPadRatio
		if pad < rangeEpsilon {
			pad = 1
		}
		return Range{Min: content.Min - pad, Max: content.Max + pad, Set: true}, false
	}
	if declared.span() < rangeEpsilon {
		return Range{Min: declared.Min - 1, Max: declared.Max + 1, Set: true}, false
	}
	if !content.Set || (content.Min >= declared.Min-rangeEpsilon && content.Max <= declared.Max+rangeEpsilon) {
		return declared, false
	}
	pad := declared.span() * autoPadRatio / 2
	grown := declared
	if content.Min < declared.Min {
		grown.Min = content.Min - pad
	}
	if content.Max > declared.Max {
		grown.Max = content.Max + pad
	}
	if grown.span() <= declared.span()*maxGrowRatio {
		return grown, false
	}
	return declared, true
}

func includeCurves(box Range, shapes []Shape, x Range) Range {
	for _, sh := range shapes {
		if sh.Kind != KindCurve || sh.Fn == nil {
			continue
		}
		dom := x
		if sh.Domain.Set {
			dom = sh.Domain
		}
		var ys []float64
		for i := 0; i <= curveFitSteps; i++ {
			v := sh.Fn(dom.Min + dom.span()*float64(i)/curveFitSteps)
			if !math.IsNaN(v) && !math.IsInf(v, 0) && math.Abs(v) < 1e6 {
				ys = append(ys, v)
			}
		}
		for _, v := range ys {
			box = box.include(v)
		}
	}
	return box
}

// Mapper 把数学坐标映射到画布像素。
type Mapper struct {
	x, y           Range
	left, bottom   float32
	scaleX, scaleY float64
	w, h           float32
}

// NewMapper 在给定像素区域内建立映射；equal 为真时两轴等比并居中，保证圆是圆、角度不变形。
func NewMapper(x, y Range, left, top, width, height float32, equal bool) Mapper {
	m := Mapper{x: x, y: y, left: left, bottom: top + height, w: width, h: height}
	m.scaleX = float64(width) / max(x.span(), rangeEpsilon)
	m.scaleY = float64(height) / max(y.span(), rangeEpsilon)
	if !equal {
		return m
	}
	scale := min(m.scaleX, m.scaleY)
	// 等比时把富余空间补进范围，使坐标轴与网格仍铺满整块画布。
	extraX := (float64(width)/scale - x.span()) / 2
	extraY := (float64(height)/scale - y.span()) / 2
	m.x = Range{Min: x.Min - extraX, Max: x.Max + extraX, Set: true}
	m.y = Range{Min: y.Min - extraY, Max: y.Max + extraY, Set: true}
	m.scaleX, m.scaleY = scale, scale
	return m
}

// At 返回数学坐标对应的像素位置。
func (m Mapper) At(v Vec) (px, py float32) {
	return m.left + float32((v.X-m.x.Min)*m.scaleX), m.bottom - float32((v.Y-m.y.Min)*m.scaleY)
}

// Value 返回像素位置对应的数学坐标。
func (m Mapper) Value(px, py float32) Vec {
	return Vec{X: m.x.Min + float64(px-m.left)/m.scaleX, Y: m.y.Min + float64(m.bottom-py)/m.scaleY}
}

func (m Mapper) lenX(v float64) float32 { return float32(v * m.scaleX) }
func (m Mapper) lenY(v float64) float32 { return float32(v * m.scaleY) }

// Tick 是一条刻度的数值与文字。
type Tick struct {
	Value float64
	Text  string
}

// Ticks 按像素长度给出疏密合适的刻度；范围端点落在 π/2 的整数倍时改用 π 刻度。
func Ticks(r Range, pixels float32, minGap float32) []Tick {
	span := r.span()
	if span <= 0 || pixels <= 0 || math.IsInf(span, 0) || math.IsNaN(span) {
		return nil
	}
	maxCount := max(1, int(pixels/minGap))
	if usesPi(r) {
		for _, quarter := range []float64{2, 4, 8, 16, 32} {
			step := math.Pi / 4 * quarter
			if span/step <= float64(maxCount) {
				return stepTicks(r, step, func(v float64) string { return piText(v) })
			}
		}
	}
	raw := span / float64(maxCount)
	mag := math.Pow(10, math.Floor(math.Log10(raw)))
	step := mag * 10
	for _, k := range []float64{1, 2, 5} {
		if mag*k >= raw {
			step = mag * k
			break
		}
	}
	digits := max(0, int(-math.Floor(math.Log10(step)+rangeEpsilon)))
	return stepTicks(r, step, func(v float64) string {
		if math.Abs(v) < step/1e6 {
			v = 0
		}
		return minusText(strconv.FormatFloat(v, 'f', digits, 64))
	})
}

func stepTicks(r Range, step float64, text func(float64) string) []Tick {
	var out []Tick
	first := math.Ceil(r.Min/step - 1e-6)
	for i := first; i*step <= r.Max+step*1e-6 && len(out) < 60; i++ {
		out = append(out, Tick{Value: i * step, Text: text(i * step)})
	}
	return out
}

func usesPi(r Range) bool {
	onPi := func(v float64) bool {
		k := v / (math.Pi / 2)
		return math.Abs(k-math.Round(k)) < 0.004
	}
	// 两端都是整数时按普通数值标：11 恰好接近 3.5π，但写的人并不是这个意思。
	if r.Min == math.Trunc(r.Min) && r.Max == math.Trunc(r.Max) {
		return false
	}
	return onPi(r.Min) && onPi(r.Max) && (math.Abs(r.Min) > 1 || math.Abs(r.Max) > 1)
}

func piText(v float64) string {
	num := int(math.Round(v / (math.Pi / 2)))
	if num == 0 {
		return "0"
	}
	den := 2
	if num%2 == 0 {
		num, den = num/2, 1
	}
	sign := ""
	if num < 0 {
		sign, num = "−", -num
	}
	text := sign + "π"
	if num != 1 {
		text = sign + strconv.Itoa(num) + "π"
	}
	if den != 1 {
		text += "/" + strconv.Itoa(den)
	}
	return text
}

func minusText(text string) string {
	if len(text) > 0 && text[0] == '-' {
		return "−" + text[1:]
	}
	return text
}

// DragValues 计算把可拖动点移动到目标坐标时应写回的变量值。
func DragValues(d Drag, target Vec) map[string]float64 {
	out := make(map[string]float64, 2)
	if d.Angle != "" {
		deg := math.Atan2(target.Y-d.Center.Y, target.X-d.Center.X) * 180 / math.Pi
		if deg < 0 {
			deg += 360
		}
		out[d.Angle] = deg
	}
	if d.X != "" {
		out[d.X] = target.X
	}
	if d.Y != "" {
		out[d.Y] = target.Y
	}
	return out
}
