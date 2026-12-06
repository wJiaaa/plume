// Package liquidglass 提供零业务依赖的液态玻璃光学折射控件、建筑工程导轨框架与全屏液态玻璃波面转场引擎。
// 属于 L2 UI 引擎层（internal/ui/engines/backdrop/liquidglass），仅依赖标准库、MyGo ui/shader 与 tokens 层。
// spring.go 实现解析解阻尼谐振子弹簧积分器、橡皮筋形变、三次贝塞尔缓动与 OKLab/余弦蓝紫青光谱工具。
package liquidglass

import (
	"math"

	"github.com/egoist/mygo/ui"
)

// SpringParams 定义阻尼谐振子角频率 omega（rad/s）与阻尼比 zeta。
type SpringParams struct {
	Omega float64
	Zeta  float64
}

// Spring 保存一维物理弹簧的位置与速度。
type Spring struct {
	X float64
	V float64
}

// 1:1 复刻 liquidglass.onemorethink.dev 的核心弹簧常数集。
var (
	SpringPress    = SpringParams{Omega: 16.0, Zeta: 0.60}
	SpringHoverX   = SpringParams{Omega: 17.0, Zeta: 0.42}
	SpringHoverY   = SpringParams{Omega: 12.0, Zeta: 0.34}
	SpringSlide    = SpringParams{Omega: 14.0, Zeta: 0.75}
	SpringDrag     = SpringParams{Omega: 40.0, Zeta: 0.999}
	SpringDraw     = SpringParams{Omega: 13.4, Zeta: 1.00}
	SpringSpin     = SpringParams{Omega: 18.0, Zeta: 1.00}
	SpringDissolve = SpringParams{Omega: 40.0, Zeta: 1.00}
	SpringMorph    = SpringParams{Omega: 20.0, Zeta: 1.00}
	SpringMembrane = SpringParams{Omega: 24.0, Zeta: 0.32}
	SpringHome     = SpringParams{Omega: 22.0, Zeta: 0.75}
)

// StepSpring 使用解析解推进阻尼谐振子（零欧拉发散，支持任意 dt），返回是否仍在运动。
func StepSpring(s *Spring, target float64, p SpringParams, dt float64) bool {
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

// RubberBand 计算端点橡皮筋阻尼位移，与参考站点 rubberBand(offset, limit, 0.55) 一致。
func RubberBand(offset, limit, resistance float64) float64 {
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

// CubicBezier 计算标准 CSS cubic-bezier(x1, y1, x2, y2) 在归一化时间 t ∈ [0,1] 处的输出值。
func CubicBezier(x1, y1, x2, y2, t float64) float64 {
	if t <= 0 {
		return 0
	}
	if t >= 1 {
		return 1
	}
	u := t
	for range 6 {
		x := sampleBezier(x1, x2, u) - t
		dx := sampleBezierDeriv(x1, x2, u)
		if math.Abs(dx) < 1e-6 {
			break
		}
		u = Clamp64(u-x/dx, 0, 1)
	}
	return Clamp64(sampleBezier(y1, y2, u), 0, 1)
}

func sampleBezier(p1, p2, u float64) float64 {
	return ((3*p1-3*p2+1)*u+(3*p2-6*p1))*u*u + 3*p1*u
}

func sampleBezierDeriv(p1, p2, u float64) float64 {
	return (3*(3*p1-3*p2+1)*u+2*(3*p2-6*p1))*u + 3*p1
}

// EaseWaveFront 对应参考站点波前缓动 cubic-bezier(0.22, 1, 0.36, 1)。
func EaseWaveFront(t float64) float64 {
	return CubicBezier(0.22, 1.0, 0.36, 1.0, t)
}

// EaseRimFade 对应参考站点四边余光消散缓动 cubic-bezier(0.42, 0, 0.58, 1)。
func EaseRimFade(t float64) float64 {
	return CubicBezier(0.42, 0.0, 0.58, 1.0, t)
}

// CosinePaletteRGB 按参考站点 SWEEP.palette 余弦公式生成青蓝 -> 天蓝 -> 电光蓝 -> 矢车菊紫 -> 薰衣草紫连续光谱。
func CosinePaletteRGB(t float64) [3]float32 {
	const twoPi = 2.0 * math.Pi
	a := [3]float64{0.3868, 0.4775, 0.9051}
	b := [3]float64{0.3987, 0.2431, 0.0931}
	c := [3]float64{0.5, 0.5, 0.5}
	d := [3]float64{0.4333, 0.0268, 0.7671}
	var out [3]float32
	for i := range 3 {
		v := a[i] + b[i]*math.Cos(twoPi*(c[i]*t+d[i]))
		out[i] = float32(Clamp64(v, 0, 1))
	}
	return out
}

// BrandBlue 返回参考站点确认态核心亮蓝 #3291FF。
var BrandBlue = ui.RGB(50, 145, 255)

// Clamp64 将浮点值钳制到 [lo, hi]。
func Clamp64(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// Clamp32 将 float32 钳制到 [lo, hi]。
func Clamp32(v, lo, hi float32) float32 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// Lerp64 执行线性插值。
func Lerp64(a, b, t float64) float64 {
	return a + (b-a)*t
}

// Lerp32 执行 float32 线性插值。
func Lerp32(a, b, t float32) float32 {
	return a + (b-a)*t
}

// MixColor 在 sRGB 空间混合两种颜色。
func MixColor(a, b ui.Color, t float32) ui.Color {
	t = Clamp32(t, 0, 1)
	mix8 := func(x, y uint8) uint8 {
		return uint8(math.Round(float64(x) + (float64(y)-float64(x))*float64(t)))
	}
	return ui.Color{R: mix8(a.R, b.R), G: mix8(a.G, b.G), B: mix8(a.B, b.B), A: mix8(a.A, b.A)}
}
