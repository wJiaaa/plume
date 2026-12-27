// spring.go 实现解析解阻尼谐振子弹簧积分器、橡皮筋形变、波前缓动与余弦蓝紫青光谱工具。
package onboarding

import (
	"math"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type springParams struct {
	Omega float64
	Zeta  float64
}

// Spring 保存一维物理弹簧的位置与速度。
type Spring struct {
	X float64
	V float64
}

// 液态玻璃滑动确认控件的核心物理弹簧常数集。
var (
	springPress    = springParams{Omega: 16.0, Zeta: 0.60}
	springHoverX   = springParams{Omega: 17.0, Zeta: 0.42}
	springHoverY   = springParams{Omega: 12.0, Zeta: 0.34}
	springSlide    = springParams{Omega: 14.0, Zeta: 0.75}
	springDraw     = springParams{Omega: 13.4, Zeta: 1.00}
	springSpin     = springParams{Omega: 18.0, Zeta: 1.00}
	springDissolve = springParams{Omega: 40.0, Zeta: 1.00}
	springMorph    = springParams{Omega: 20.0, Zeta: 1.00}
	springMembrane = springParams{Omega: 24.0, Zeta: 0.32}
)

// stepSpring 使用解析解推进阻尼谐振子（零欧拉发散，支持任意 dt），返回是否仍在运动。
func stepSpring(s *Spring, target float64, p springParams, dt float64) bool {
	if s == nil {
		return false
	}
	if dt <= 0 {
		return math.Abs(s.X-target) > 5e-4 || math.Abs(s.V) > 0.005
	}
	if dt > 0.05 {
		dt = 0.05
	}
	d := s.X - target
	if p.Zeta > 0.9995 {
		b := s.V + p.Omega*d
		e := math.Exp(-p.Omega * dt)
		s.X = target + (d+b*dt)*e
		s.V = (s.V - p.Omega*b*dt) * e
	} else {
		wd := p.Omega * math.Sqrt(max(1e-6, 1.0-p.Zeta*p.Zeta))
		b := (s.V + p.Zeta*p.Omega*d) / wd
		e := math.Exp(-p.Zeta * p.Omega * dt)
		cosV, sinV := math.Cos(wd*dt), math.Sin(wd*dt)
		x := (d*cosV + b*sinV) * e
		s.X = target + x
		s.V = e*wd*(b*cosV-d*sinV) - p.Zeta*p.Omega*x
	}
	scale := max(1.0, math.Abs(target))
	if math.Abs(s.X-target) < 5e-4*scale && math.Abs(s.V) < 0.005*scale {
		s.X = target
		s.V = 0
		return false
	}
	return true
}

// rubberBand 计算端点橡皮筋阻尼位移。
func rubberBand(offset, limit, resistance float64) float64 {
	if limit <= 0 || offset == 0 {
		return 0
	}
	if resistance <= 0 {
		resistance = 0.55
	}
	sign := 1.0
	if offset < 0 {
		sign = -1.0
		offset = -offset
	}
	return sign * limit * (1.0 - 1.0/(offset*resistance/limit+1.0))
}

var (
	easeWaveFront = ui.CubicBezier(0.22, 1.0, 0.36, 1.0)
	easeRimFade   = ui.CubicBezier(0.42, 0.0, 0.58, 1.0)
)

func evalUnitEasing(ease ui.Easing, t float64) float64 {
	if t <= 0 {
		return 0
	}
	if t >= 1 {
		return 1
	}
	return clamp64(float64(ease(float32(t))), 0, 1)
}

func easeWaveFrontAt(t float64) float64 {
	return evalUnitEasing(easeWaveFront, t)
}

func easeRimFadeAt(t float64) float64 {
	return evalUnitEasing(easeRimFade, t)
}

// cosinePaletteRGB 按余弦光谱公式生成青蓝 -> 天蓝 -> 电光蓝 -> 矢车菊紫 -> 薰衣草紫连续色谱。
func cosinePaletteRGB(t float64) [3]float32 {
	const twoPi = 2.0 * math.Pi
	a := [3]float64{0.3868, 0.4775, 0.9051}
	b := [3]float64{0.3987, 0.2431, 0.0931}
	c := [3]float64{0.5, 0.5, 0.5}
	d := [3]float64{0.4333, 0.0268, 0.7671}
	var out [3]float32
	for i := range 3 {
		v := a[i] + b[i]*math.Cos(twoPi*(c[i]*t+d[i]))
		out[i] = float32(clamp64(v, 0, 1))
	}
	return out
}

// brandBlue 为确认态核心亮蓝 #3291FF。
var brandBlue = style.RGB(50, 145, 255)

func clamp64(v, lo, hi float64) float64 {
	return min(hi, max(lo, v))
}

func clamp32(v, lo, hi float32) float32 {
	return min(hi, max(lo, v))
}

func lerp64(a, b, t float64) float64 {
	return a + (b-a)*t
}
