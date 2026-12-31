// scene.go 描述一幅三维景物，并把空间坐标投到画面上；纯计算，不绘制。
package space

import (
	"math"

	s "github.com/egoist/mygo/style"
)

// Kind 是景物的种类。
type Kind string

// 支持的景物：太空里的火箭、黑洞，以及由球和棒搭成的任意形体。
const (
	KindRocket Kind = "rocket"
	KindHole   Kind = "blackhole"
	KindMatter Kind = "matter"
)

// Vec 是空间里的一点：x 向右、y 向上、z 朝向观看者。
type Vec [3]float64

// Ball 是一个球；Accent 为 1 时点亮，为负时淡成半透明，其余部分成为主角。
type Ball struct {
	At     Vec
	R      float64
	Color  s.Color
	Accent float64
}

// Stick 连接两点；Lines 是并排画几根，用来表示双键、三键。终点带箭尖时表示向量。
type Stick struct {
	From, To Vec
	R        float64
	Color    s.Color // 零值表示两端分别取所连球的颜色
	Lines    int
	Arrow    bool // 终点画成箭尖
}

// Scene 是一幅三维景物的完整描述，按 Kind 读取对应的字段。
type Scene struct {
	Kind       Kind
	Yaw, Pitch float64 // 初始角度，弧度；此后由拖动改变

	// 火箭：在画面里的中心与高度（以画面高为 1，y 向下，原点在正中）、推力、已升高多少与主色。
	SeatX, SeatY, SeatH float64
	Power, Climb        float64
	Tint                s.Color

	Mass float64 // 黑洞质量，1 为常规大小

	Balls  []Ball
	Sticks []Stick
	Fit    Fit
}

// Cinematic 报告景物是否自带深色太空背景；其余景物直接画在页面底色上。
func (sc Scene) Cinematic() bool { return sc.Kind == KindRocket || sc.Kind == KindHole }

// Fit 是把一组空间坐标收进单位球的平移与缩放；Near 是收好以后镜头还能推多近，上下不会顶出画面。
type Fit struct {
	Center Vec
	Scale  float64
	Near   float64
}

// FitBalls 以全部球和棒的包围球求出收纳方式；没有内容时不缩放。
func FitBalls(scenes []Scene) Fit {
	lo, hi := Vec{math.Inf(1), math.Inf(1), math.Inf(1)}, Vec{math.Inf(-1), math.Inf(-1), math.Inf(-1)}
	reach := func(p Vec, r float64) {
		for i := range p {
			lo[i], hi[i] = min(lo[i], p[i]-r), max(hi[i], p[i]+r)
		}
	}
	for _, sc := range scenes {
		for _, b := range sc.Balls {
			reach(b.At, b.R)
		}
		for _, k := range sc.Sticks {
			reach(k.From, k.R)
			reach(k.To, k.R)
		}
	}
	if lo[0] > hi[0] {
		return Fit{Scale: 1, Near: 1}
	}
	fit := Fit{Center: Vec{(lo[0] + hi[0]) / 2, (lo[1] + hi[1]) / 2, (lo[2] + hi[2]) / 2}}
	far := 0.0
	for _, sc := range scenes {
		for _, b := range sc.Balls {
			far = max(far, distance(b.At, fit.Center)+b.R)
		}
		for _, k := range sc.Sticks {
			far = max(far, distance(k.From, fit.Center)+k.R, distance(k.To, fit.Center)+k.R)
		}
	}
	fit.Scale = 1 / max(far, 1e-6)
	fit.Near = fit.nearest(scenes)
	return fit
}

const (
	closest  = 1.22
	headroom = 1.05
)

// 拖动时常见的俯仰，弧度；转得更陡时允许边缘稍微出画。
var usualTilts = [...]float64{0, 0.4, 0.8}

// nearest 按常见俯仰下各部分离画面中线最远的高度，算出镜头能推多近：扁的分子可以近些，细长的螺旋和方正的晶体要退远。
func (f Fit) nearest(scenes []Scene) float64 {
	tall := 0.0
	reach := func(at Vec, r float64) {
		p := f.apply(at)
		for _, tilt := range usualTilts {
			sin, cos := math.Sincos(tilt)
			tall = max(tall, math.Abs(p[1])*cos+math.Hypot(p[0], p[2])*sin+r*f.Scale)
		}
	}
	for _, sc := range scenes {
		for _, b := range sc.Balls {
			reach(b.At, b.R)
		}
		for _, k := range sc.Sticks {
			reach(k.From, k.R)
			reach(k.To, k.R)
		}
	}
	return max(1, min(closest, headroom/max(tall, 1e-6)))
}

func (f Fit) apply(p Vec) Vec {
	for i := range p {
		p[i] = (p[i] - f.Center[i]) * f.Scale
	}
	return p
}

func distance(a, b Vec) float64 {
	return math.Hypot(math.Hypot(a[0]-b[0], a[1]-b[1]), a[2]-b[2])
}
