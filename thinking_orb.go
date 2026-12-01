package main

import (
	"math"
	"slices"
	"sync"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"
)

// thinking_orb.go 完整移植原版 Plume（main 分支）使用的 thinking-orbs@0.3.2 渲染引擎。
//
// 原版引擎包含 9 种 Mood 对应的独立几何与运动模型（ring/orbits/globe/rubik/wave/web/braid/ribbon/morph）、
// 3 档尺寸（20/32/64）的手调预设、3D 透视投影与 Z 轴深度排序、以及严格的纯单色灰白着色（不染色）。
// 在 MyGo 中通过单次 GPU/CPU 实例化 SDF 着色器绘制整帧线段与圆点，避免 Painter.Fill 的整像素吸附抖动。

const (
	// thinkingOrbFrameRate 对齐原版 ThinkingOrb.tsx 复用的全局 30fps 节拍（ticker.ts）。
	thinkingOrbFrameRate = 30
	// thinkingOrbStaticSeconds 对齐原版减少动态效果时冻结的代表帧时刻（0.6s，不乘 speed）。
	thinkingOrbStaticSeconds = 0.6
)

// thinkingOrbShader 用单次 DrawInstances 绘制整帧的胶囊线段（web 模式连线）与亚像素抗锯齿圆点。
// 每个实例携带 7 个浮点数据：
//
//	0,1: 起点 A（相对实例包围盒左上角，DIP）
//	2,3: 终点 B（圆点时 B == A）
//	4:   半径 / 线半宽（DIP）
//	5:   灰度值（0..1，sRGB）
//	6:   透明度（0..1）
var thinkingOrbShader = shader.MustCompile(`package main

func Fragment(dst vec4, pos vec2) vec4 {
	a := vec2(instanceData(0), instanceData(1))
	b := vec2(instanceData(2), instanceData(3))
	rad := instanceData(4)
	gray := instanceData(5)
	alpha := instanceData(6)

	pa := pos - a
	ba := b - a
	denom := dot(ba, ba)
	h := 0.0
	if denom > 1e-8 {
		h = clamp(dot(pa, ba)/denom, 0.0, 1.0)
	}
	d := length(pa - ba*h)

	s := pixelScale()
	cov := clamp((rad-d)*s+0.5, 0.0, 1.0)
	if rad*s < 0.5 {
		cov *= rad * s * 2.0
	}
	outA := alpha * cov
	if outA <= 0.001 {
		return vec4(0.0)
	}
	g := gray * outA
	return vec4(g, g, g, outA)
}
`)

type orbDot struct {
	x     float64
	y     float64
	z     float64
	r     float64
	white float64
	a     float64
}

type orbLine struct {
	x1    float64
	y1    float64
	x2    float64
	y2    float64
	white float64
	a     float64
	w     float64
}

type orbFrame struct {
	dots  []orbDot
	lines []orbLine
}

// orbOpts 对应 thinking-orbs 引擎的 Profile + Preset 合并后的几何参数。
// 带 has* 标记的字段用于区分“未设置（走默认值）”与显式设为 0（如 ring 的 ghostN=0、spin=0）。
type orbOpts struct {
	latRings   int
	lonDensity int
	rings      int
	lanes      int
	segs       int
	orbitN     int
	ghostN     int
	hasGhostN  bool
	nodeN      int
	strandN    int
	signals    int
	moveCount  int
	particles  int
	turns      float64
	thr        float64
	lineW      float64

	rBase      float64
	rDepth     float64
	rActive    float64
	rBoost     float64
	rDot       float64
	ghostR     float64
	ghostA     float64
	partR      float64
	partRDepth float64
	nodeR      float64
	nodeRDepth float64
	rSizeMul   float64

	inkFar  float64
	inkSpan float64
	rsPow   float64
	rMin    float64

	iconD   float64
	scanMul float64
	dimBase float64
	spin    float64
	hasSpin bool
	bandMul float64
	wobMul  float64
	spread  float64
	faceOn  bool
	shape   int // <0 表示正常轮播（圆→三角→方）
}

type orbPresetExtra struct {
	scanMul float64
	dimBase float64
	spin    float64
	hasSpin bool
	bandMul float64
	wobMul  float64
	spread  float64
}

type orbPreset struct {
	speed    float64
	count    float64
	size     float64
	hasExtra bool
	extra    orbPresetExtra
}

type orbResolved struct {
	mode  string
	speed float64
	opts  orbOpts
}

// orbStateToMode 映射 9 种运行行 Mood 到 thinking-orbs 的 9 种渲染模式。
var orbStateToMode = map[string]string{
	"working":    "orbits",
	"searching":  "globe",
	"solving":    "rubik",
	"listening":  "wave",
	"connecting": "web",
	"weaving":    "braid",
	"composing":  "ribbon",
	"breathing":  "ring",
	"shaping":    "morph",
}

// orbBaseProfiles 对齐 thinking-orbs@0.3.2 的 BASE_PROFILES。
var orbBaseProfiles = map[string]orbOpts{
	"globe": {
		latRings:   17,
		lonDensity: 44,
		rBase:      0.6,
		rDepth:     1.7,
		rBoost:     1,
		inkFar:     0.62,
		inkSpan:    0.54,
		rsPow:      0.6,
		rMin:       0.3,
		scanMul:    1,
		dimBase:    1,
		rSizeMul:   1,
		shape:      -1,
	},
	"orbits": {
		orbitN:     12,
		ghostN:     40,
		hasGhostN:  true,
		ghostR:     0.9,
		ghostA:     0.5,
		particles:  3,
		partR:      1.2,
		partRDepth: 1.6,
		rsPow:      0.6,
		rMin:       0.3,
		rSizeMul:   1,
		shape:      -1,
	},
	"rubik": {
		latRings:   15,
		lonDensity: 40,
		moveCount:  14,
		rBase:      0.6,
		rDepth:     1.7,
		rActive:    0.3,
		inkFar:     0.62,
		inkSpan:    0.54,
		rsPow:      0.6,
		rMin:       0.3,
		rSizeMul:   1,
		shape:      -1,
	},
	"wave": {
		rings:      15,
		lonDensity: 40,
		rBase:      0.6,
		rDepth:     1.7,
		rsPow:      0.6,
		rMin:       0.3,
		rSizeMul:   1,
		shape:      -1,
	},
	"web": {
		nodeN:      30,
		thr:        0.72,
		signals:    5,
		nodeR:      1.4,
		nodeRDepth: 1.8,
		lineW:      0.8,
		rsPow:      0.6,
		rMin:       0.3,
		spread:     1,
		rSizeMul:   1,
		shape:      -1,
	},
	"braid": {
		strandN:   52,
		turns:     3,
		ghostN:    150,
		hasGhostN: true,
		rBase:     1.2,
		rDepth:    1.8,
		rsPow:     0.6,
		rMin:      0.3,
		rSizeMul:  1,
		shape:     -1,
	},
	"ribbon": {
		lanes:     5,
		segs:      88,
		ghostN:    150,
		hasGhostN: true,
		rBase:     1.1,
		rDepth:    1.7,
		rsPow:     0.6,
		rMin:      0.3,
		spin:      1,
		hasSpin:   true,
		bandMul:   1,
		wobMul:    1,
		rSizeMul:  1,
		shape:     -1,
	},
	// ring 与 ribbon 共用生成器；faceOn 抵消俯仰角并将波动移到半径方向，无背景幽灵球。
	"ring": {
		lanes:     5,
		segs:      88,
		ghostN:    0,
		hasGhostN: true,
		faceOn:    true,
		rBase:     1.1,
		rDepth:    1.7,
		rsPow:     0.6,
		rMin:      0.3,
		spin:      1,
		hasSpin:   true,
		bandMul:   1,
		wobMul:    1,
		rSizeMul:  1,
		shape:     -1,
	},
	"morph": {
		rDot:     0.021,
		iconD:    1,
		rMin:     0.25,
		spread:   1,
		rSizeMul: 1,
		shape:    -1,
	},
}

// orbPresets 对齐 thinking-orbs@0.3.2 的 PRESETS（20/32/64 各自手调参数）。
var orbPresets = map[string]map[int]orbPreset{
	"orbits": {
		64: {speed: 1.885, count: 1, size: 1},
		32: {speed: 2.9072, count: 0.4251, size: 1.6849},
		20: {speed: 3.9, count: 0.238, size: 2.4},
	},
	"globe": {
		64: {speed: 2.015, count: 0.42, size: 1.15, hasExtra: true, extra: orbPresetExtra{scanMul: 4.08, dimBase: 0.45}},
		32: {speed: 2.3803, count: 0.1839, size: 1.4769, hasExtra: true, extra: orbPresetExtra{scanMul: 4.2301, dimBase: 0.45}},
		20: {speed: 2.665, count: 0.105, size: 1.75, hasExtra: true, extra: orbPresetExtra{scanMul: 4.335, dimBase: 0.45}},
	},
	"rubik": {
		64: {speed: 1.82, count: 0.35, size: 1.05},
		32: {speed: 1.8964, count: 0.1537, size: 1.4951},
		20: {speed: 1.95, count: 0.088, size: 1.9},
	},
	"wave": {
		64: {speed: 4.388, count: 0.341, size: 1},
		32: {speed: 4.1512, count: 0.169, size: 1.3232},
		20: {speed: 3.998, count: 0.105, size: 1.6},
	},
	"web": {
		64: {speed: 3.315, count: 1.35, size: 0.95},
		32: {speed: 5.0104, count: 0.4942, size: 1.2571},
		20: {speed: 6.63, count: 0.25, size: 1.52},
	},
	"braid": {
		64: {speed: 1.625, count: 0.5, size: 1},
		32: {speed: 2.2234, count: 0.2056, size: 1.2011},
		20: {speed: 2.75, count: 0.1125, size: 1.36},
	},
	"ribbon": {
		64: {speed: 2.34, count: 0.25, size: 0.85, hasExtra: true, extra: orbPresetExtra{spin: 0, hasSpin: true, bandMul: 3.9, wobMul: 1}},
		32: {speed: 2.7776, count: 0.0969, size: 0.9766, hasExtra: true, extra: orbPresetExtra{spin: 0, hasSpin: true, bandMul: 4.49, wobMul: 1}},
		20: {speed: 3.12, count: 0.051, size: 1.073, hasExtra: true, extra: orbPresetExtra{spin: 0, hasSpin: true, bandMul: 4.94, wobMul: 1}},
	},
	"ring": {
		64: {speed: 3.24, count: 0.25, size: 0.956, hasExtra: true, extra: orbPresetExtra{spin: 0, hasSpin: true, bandMul: 3.627, wobMul: 0.368}},
		32: {speed: 3.5517, count: 0.0678, size: 1.31, hasExtra: true, extra: orbPresetExtra{spin: 0, hasSpin: true, bandMul: 3.8265, wobMul: 0.4751}},
		20: {speed: 3.78, count: 0.028, size: 1.622, hasExtra: true, extra: orbPresetExtra{spin: 0, hasSpin: true, bandMul: 3.968, wobMul: 0.565}},
	},
	"morph": {
		64: {speed: 2.405, count: 0.702, size: 0.395, hasExtra: true, extra: orbPresetExtra{spread: 1.45}},
		32: {speed: 2.2057, count: 0.5937, size: 0.6916, hasExtra: true, extra: orbPresetExtra{spread: 1.45}},
		20: {speed: 2.08, count: 0.53, size: 1.011, hasExtra: true, extra: orbPresetExtra{spread: 1.45}},
	},
}

type orbPresetCacheKey struct {
	mode string
	size int
}

var (
	orbPresetMu    sync.RWMutex
	orbPresetCache = map[orbPresetCacheKey]orbResolved{}
)

// orbNearestPresetSize 把任意渲染尺寸映射到最接近的预设档位（20/32/64）。
func orbNearestPresetSize(size float64) int {
	switch {
	case size <= 26:
		return 20
	case size <= 48:
		return 32
	default:
		return 64
	}
}

// resolveOrbPreset 对齐 thinking-orbs 的 resolvePreset(state, size)。
func resolveOrbPreset(state string, size float64) orbResolved {
	mode, ok := orbStateToMode[state]
	if !ok {
		mode = "ring"
	}
	presetSize := orbNearestPresetSize(size)
	key := orbPresetCacheKey{mode: mode, size: presetSize}

	orbPresetMu.RLock()
	if hit, ok := orbPresetCache[key]; ok {
		orbPresetMu.RUnlock()
		return hit
	}
	orbPresetMu.RUnlock()

	preset := orbPresets[mode][presetSize]
	opts := orbBaseProfiles[mode]
	if preset.count != 1 {
		opts = orbScaleCounts(opts, preset.count)
	}
	if preset.size != 1 {
		opts = orbScaleRadii(opts, preset.size)
	}
	if preset.hasExtra {
		if preset.extra.scanMul != 0 {
			opts.scanMul = preset.extra.scanMul
		}
		if preset.extra.dimBase != 0 {
			opts.dimBase = preset.extra.dimBase
		}
		if preset.extra.hasSpin {
			opts.spin = preset.extra.spin
			opts.hasSpin = true
		}
		if preset.extra.bandMul != 0 {
			opts.bandMul = preset.extra.bandMul
		}
		if preset.extra.wobMul != 0 {
			opts.wobMul = preset.extra.wobMul
		}
		if preset.extra.spread != 0 {
			opts.spread = preset.extra.spread
		}
	}
	resolved := orbResolved{mode: mode, speed: preset.speed, opts: opts}

	orbPresetMu.Lock()
	orbPresetCache[key] = resolved
	orbPresetMu.Unlock()
	return resolved
}

func orbJSRound(x float64) int {
	return int(math.Floor(x + 0.5))
}

func orbScaleCounts(o orbOpts, scale float64) orbOpts {
	rt := math.Sqrt(scale)
	if o.latRings > 0 && o.lonDensity > 0 {
		o.latRings = max(2, orbJSRound(float64(o.latRings)*rt))
		o.lonDensity = max(2, orbJSRound(float64(o.lonDensity)*rt))
	} else if o.rings > 0 && o.lonDensity > 0 {
		o.rings = max(2, orbJSRound(float64(o.rings)*rt))
		o.lonDensity = max(2, orbJSRound(float64(o.lonDensity)*rt))
	}
	if o.lanes > 0 && o.segs > 0 {
		o.lanes = max(2, orbJSRound(float64(o.lanes)*rt))
		o.segs = max(2, orbJSRound(float64(o.segs)*rt))
	}
	if o.orbitN > 0 {
		o.orbitN = max(1, orbJSRound(float64(o.orbitN)*scale))
	}
	if o.hasGhostN && o.ghostN != 0 {
		o.ghostN = max(1, orbJSRound(float64(o.ghostN)*scale))
	}
	if o.nodeN > 0 {
		o.nodeN = max(1, orbJSRound(float64(o.nodeN)*scale))
	}
	if o.strandN > 0 {
		o.strandN = max(1, orbJSRound(float64(o.strandN)*scale))
	}
	if o.signals > 0 {
		o.signals = max(1, orbJSRound(float64(o.signals)*scale))
	}
	if o.iconD > 0 {
		o.iconD = max(0.02, o.iconD*scale)
	}
	return o
}

func orbScaleRadii(o orbOpts, scale float64) orbOpts {
	o.rBase *= scale
	o.rDepth *= scale
	o.rActive *= scale
	o.rDot *= scale
	o.ghostR *= scale
	o.partR *= scale
	o.partRDepth *= scale
	o.nodeR *= scale
	o.nodeRDepth *= scale
	o.rSizeMul *= scale
	return o
}

func orbLerp(a, b, f float64) float64 {
	return a + (b-a)*f
}

func orbFrac(x float64) float64 {
	return x - math.Floor(x)
}

func orbHashD(a, b float64) float64 {
	h := math.Sin(a*12.9898+b*78.233) * 43758.5453
	return h - math.Floor(h)
}

func orbVnoise(x, y float64) float64 {
	xi := math.Floor(x)
	yi := math.Floor(y)
	fx := x - xi
	fy := y - yi
	fx = fx * fx * (3 - 2*fx)
	fy = fy * fy * (3 - 2*fy)
	a := orbHashD(xi, yi)
	b := orbHashD(xi+1, yi)
	c := orbHashD(xi, yi+1)
	d := orbHashD(xi+1, yi+1)
	return a + (b-a)*fx + (c-a)*fy + (a-b-c+d)*fx*fy
}

func orbFibDir(i, n int) [3]float64 {
	golden := math.Pi * (3 - math.Sqrt(5))
	y := 1 - 2*(float64(i)+0.5)/float64(n)
	rad := math.Sqrt(max(0, 1-y*y))
	a := float64(i) * golden
	return [3]float64{rad * math.Cos(a), y, rad * math.Sin(a)}
}

func orbAngleDelta(a, b float64) float64 {
	return math.Atan2(math.Sin(a-b), math.Cos(a-b))
}

type orbProj func(x, y, z float64) (px, py, pz float64)

func orbMakeProj(yaw, tilt, cx, cy, scale float64) orbProj {
	st := math.Sin(tilt)
	ct := math.Cos(tilt)
	sy := math.Sin(yaw)
	cyw := math.Cos(yaw)
	return func(x, y, z float64) (float64, float64, float64) {
		x1 := x*cyw + z*sy
		z1 := -x*sy + z*cyw
		y1 := y*ct - z1*st
		z2 := y*st + z1*ct
		return cx + x1*scale, cy - y1*scale, z2
	}
}

func orbRadiusScale(size, pow float64) float64 {
	return math.Pow(size/300.0, pow)
}

func orbSmoothE(x float64) float64 {
	return x * x * (3 - 2*x)
}

func orbInkGray(w float64, dark bool) float32 {
	w = min(1, max(0, w))
	v := w
	if dark {
		v = 1 - w
	}
	return float32(math.Floor(v*255+0.5)) / 255.0
}

func orbFinalizeFrame(dots []orbDot, lines []orbLine, rMin float64) orbFrame {
	if rMin <= 0 {
		rMin = 0.3
	}
	visibleDots := make([]orbDot, 0, len(dots))
	for _, d := range dots {
		if d.a < 0.02 {
			continue
		}
		if d.r < rMin {
			d.r = rMin
		}
		visibleDots = append(visibleDots, d)
	}
	slices.SortStableFunc(visibleDots, func(a, b orbDot) int {
		switch {
		case a.z < b.z:
			return -1
		case a.z > b.z:
			return 1
		default:
			return 0
		}
	})
	visibleLines := make([]orbLine, 0, len(lines))
	for _, l := range lines {
		if l.a < 0.02 {
			continue
		}
		visibleLines = append(visibleLines, l)
	}
	return orbFrame{dots: visibleDots, lines: visibleLines}
}

// orbFrameBraid 对齐 thinking-orbs 的 frameBraid（weaving：3 股 3D 螺旋编织带）。
func orbFrameBraid(size, t float64, o orbOpts) orbFrame {
	cx, cy := size/2, size/2
	R := size / 2 * 0.76
	pt := orbMakeProj(t*0.4, 0.3, cx, cy, 1)
	rs := orbRadiusScale(size, o.rsPow)
	ghostN := o.ghostN
	strandN := o.strandN
	turns := o.turns
	dots := make([]orbDot, 0, ghostN+3*strandN)

	for i := 0; i < ghostN; i++ {
		d := orbFibDir(i, ghostN)
		px, py, z := pt(d[0]*R, d[1]*R, d[2]*R)
		depth := (z/R + 1) / 2
		dots = append(dots, orbDot{
			x: px, y: py, z: z,
			r:     0.8 * rs,
			white: 0.78,
			a:     0.1 + 0.22*depth,
		})
	}

	for s := 0; s < 3; s++ {
		phase := float64(s) / 3.0 * 2 * math.Pi
		for i := 0; i < strandN; i++ {
			u := (orbFrac(float64(i)/float64(strandN)+t*0.045)*2 - 1) * 0.96
			surf := math.Sqrt(max(0, 1-u*u))
			endFade := min(1, (1-math.Abs(u))/0.1)
			a := u*math.Pi*turns + phase
			weave := 1 + 0.075*math.Sin(u*math.Pi*turns*2+phase*2+t*0.8)
			rr := surf * R * weave
			px, py, zr := pt(math.Cos(a)*rr, u*R*weave, math.Sin(a)*rr)
			depth := (zr/R + 1) / 2
			dots = append(dots, orbDot{
				x: px, y: py, z: zr,
				r:     (o.rBase + o.rDepth*depth) * rs,
				white: 0.55 - 0.45*depth,
				a:     endFade * (0.45 + 0.55*depth),
			})
		}
	}
	return orbFinalizeFrame(dots, nil, o.rMin)
}

type orbRubikMove struct {
	axis int
	lo   float64
	hi   float64
	ang  float64
}

type orbSolveState struct {
	amount []float64
	active int
}

func orbSolveCycle(timeSec float64, count int, slotDur, rest float64) orbSolveState {
	cyc := 2*float64(count)*slotDur + rest
	tc := math.Mod(timeSec, cyc)
	if tc < 0 {
		tc += cyc
	}
	amount := make([]float64, count)
	active := -1
	if tc < 2*float64(count)*slotDur {
		slot := int(math.Floor(tc / slotDur))
		p := (tc - float64(slot)*slotDur) / slotDur
		cl := min(1, p/0.7)
		u3 := 1 - cl
		ep := 1 - u3*u3*u3
		if slot < count {
			for i := 0; i < slot; i++ {
				amount[i] = 1
			}
			amount[slot] = ep
			active = slot
		} else {
			u := 2*count - 1 - slot
			for i := 0; i < u; i++ {
				amount[i] = 1
			}
			amount[u] = 1 - ep
			active = u
		}
	}
	return orbSolveState{amount: amount, active: active}
}

func orbApplyMoves(x, y, z float64, moves []orbRubikMove, sc orbSolveState) (rx, ry, rz float64, inActive bool) {
	for i, mv := range moves {
		if sc.amount[i] <= 0 {
			continue
		}
		var coord float64
		switch mv.axis {
		case 0:
			coord = x
		case 1:
			coord = y
		default:
			coord = z
		}
		if coord < mv.lo || coord >= mv.hi {
			continue
		}
		if i == sc.active {
			inActive = true
		}
		a := mv.ang * sc.amount[i]
		ca := math.Cos(a)
		sa := math.Sin(a)
		switch mv.axis {
		case 0:
			y2 := y*ca - z*sa
			z = y*sa + z*ca
			y = y2
		case 1:
			x2 := x*ca + z*sa
			z = -x*sa + z*ca
			x = x2
		default:
			x2 := x*ca - y*sa
			y = x*sa + y*ca
			x = x2
		}
	}
	return x, y, z, inActive
}

func orbMakeMoves(count int) []orbRubikMove {
	moves := make([]orbRubikMove, count)
	for i := 0; i < count; i++ {
		fi := float64(i)
		axis := min(2, int(math.Floor(orbHashD(fi, 2.3)*3)))
		lo := -1 + 0.5*float64(min(3, int(math.Floor(orbHashD(fi, 5.9)*4))))
		dir := 1.0
		if orbHashD(fi, 7.7) >= 0.5 {
			dir = -1.0
		}
		moves[i] = orbRubikMove{axis: axis, lo: lo, hi: lo + 0.5, ang: dir * math.Pi / 2}
	}
	return moves
}

// orbFrameGlobe 对齐 thinking-orbs 的 frameGlobe（searching：自转 3D 经纬球 + 经线扫描波）。
func orbFrameGlobe(size, t float64, o orbOpts) orbFrame {
	const spin = 0.5
	cx, cy := size/2, size/2
	radius := size / 2 * 0.82
	tilt := 0.4 + 0.06*math.Sin(t*0.35)
	pt := orbMakeProj(t*spin, tilt, cx, cy, radius)
	scan := t * (spin + (1.7-spin)*o.scanMul)
	rs := orbRadiusScale(size, o.rsPow)
	dimBase := o.dimBase
	latRings := o.latRings
	lonDensity := o.lonDensity
	dots := make([]orbDot, 0, (latRings+1)*lonDensity)

	for li := 0; li <= latRings; li++ {
		lat := -math.Pi/2 + float64(li)/float64(latRings)*math.Pi
		cosLat := math.Cos(lat)
		sinLat := math.Sin(lat)
		lonCount := max(1, orbJSRound(math.Abs(cosLat)*float64(lonDensity)))
		for lj := 0; lj < lonCount; lj++ {
			lon := float64(lj) / float64(lonCount) * 2 * math.Pi
			px, py, z := pt(cosLat*math.Cos(lon), sinLat, cosLat*math.Sin(lon))
			depth := (z + 1) / 2
			d := orbAngleDelta(lon+t*spin, scan)
			boost := math.Exp(-(d*d)/0.18) * max(0, z)
			dots = append(dots, orbDot{
				x: px, y: py, z: z,
				r:     (o.rBase + o.rDepth*depth + o.rBoost*boost) * rs,
				white: o.inkFar - o.inkSpan*depth,
				a:     dimBase + (1-dimBase)*min(1, boost),
			})
		}
	}
	return orbFinalizeFrame(dots, nil, o.rMin)
}

// orbFrameRubik 对齐 thinking-orbs 的 frameRubik（solving：3D 球面魔方切片打乱与还原）。
func orbFrameRubik(size, t float64, o orbOpts) orbFrame {
	cx, cy := size/2, size/2
	R := size / 2 * 0.82
	pt := orbMakeProj(t*0.55, 0.35+0.1*math.Sin(t*0.9), cx, cy, R)
	rs := orbRadiusScale(size, o.rsPow)
	moves := orbMakeMoves(o.moveCount)
	sc := orbSolveCycle(t, o.moveCount, 0.42, 1.2)
	latRings := o.latRings
	lonDensity := o.lonDensity
	dots := make([]orbDot, 0, (latRings+1)*lonDensity)

	for li := 0; li <= latRings; li++ {
		lat := -math.Pi/2 + float64(li)/float64(latRings)*math.Pi
		cosLat := math.Cos(lat)
		sinLat := math.Sin(lat)
		lonCount := max(1, orbJSRound(math.Abs(cosLat)*float64(lonDensity)))
		for lj := 0; lj < lonCount; lj++ {
			lon := float64(lj) / float64(lonCount) * 2 * math.Pi
			x, y, z, inActive := orbApplyMoves(cosLat*math.Cos(lon), sinLat, cosLat*math.Sin(lon), moves, sc)
			px, py, zr := pt(x, y, z)
			depth := (zr + 1) / 2
			rExtra := 0.0
			wExtra := 0.0
			if inActive {
				rExtra = o.rActive
				wExtra = 0.14
			}
			dots = append(dots, orbDot{
				x: px, y: py, z: zr,
				r:     (o.rBase + o.rDepth*depth + rExtra) * rs,
				white: o.inkFar - o.inkSpan*depth - wExtra,
				a:     1,
			})
		}
	}
	return orbFinalizeFrame(dots, nil, o.rMin)
}

// orbFrameWave 对齐 thinking-orbs 的 frameWave（listening：3D 纬圈双频音频波形球）。
func orbFrameWave(size, t float64, o orbOpts) orbFrame {
	cx, cy := size/2, size/2
	R := size / 2 * 0.874
	pt := orbMakeProj(t*0.18, 0.38, cx, cy, 1)
	rs := orbRadiusScale(size, o.rsPow)
	rings := o.rings
	lonDensity := o.lonDensity
	dots := make([]orbDot, 0, (rings+1)*lonDensity)

	for ri := 0; ri <= rings; ri++ {
		lat := -math.Pi/2 + float64(ri)/float64(rings)*math.Pi
		cosLat := math.Cos(lat)
		sinLat := math.Sin(lat)
		w := 0.62*math.Sin(t*2.1-float64(ri)*0.52) + 0.38*math.Sin(t*1.27+float64(ri)*0.83)
		rr := R * (0.88 + 0.105*w)
		lonCount := max(1, orbJSRound(math.Abs(cosLat)*float64(lonDensity)))
		for lj := 0; lj < lonCount; lj++ {
			lon := float64(lj) / float64(lonCount) * 2 * math.Pi
			px, py, z := pt(cosLat*math.Cos(lon)*rr, sinLat*rr, cosLat*math.Sin(lon)*rr)
			depth := (z/R + 1) / 2
			crest := max(0, w)
			dots = append(dots, orbDot{
				x: px, y: py, z: z,
				r:     (o.rBase + o.rDepth*depth) * (1 + 0.4*crest) * rs,
				white: 0.66 - 0.56*depth - 0.1*crest,
				a:     1,
			})
		}
	}
	return orbFinalizeFrame(dots, nil, o.rMin)
}

type orbPathFn func(f float64) [2]float64

func orbPolyPath(verts [][2]float64) orbPathFn {
	vCount := len(verts)
	segLens := make([]float64, vCount)
	total := 0.0
	for i := 0; i < vCount; i++ {
		a := verts[i]
		b := verts[(i+1)%vCount]
		l := math.Hypot(b[0]-a[0], b[1]-a[1])
		segLens[i] = l
		total += l
	}
	return func(f float64) [2]float64 {
		target := f * total
		i := 0
		for target > segLens[i] && i < vCount-1 {
			target -= segLens[i]
			i++
		}
		a := verts[i]
		b := verts[(i+1)%vCount]
		ff := 0.0
		if segLens[i] > 0 {
			ff = min(1, target/segLens[i])
		}
		return [2]float64{a[0] + (b[0]-a[0])*ff, a[1] + (b[1]-a[1])*ff}
	}
}

var (
	orbMorphCircle orbPathFn = func(f float64) [2]float64 {
		a := -math.Pi/2 + f*2*math.Pi
		return [2]float64{math.Cos(a) * 0.24, math.Sin(a) * 0.24}
	}
	orbMorphTriangle = orbPolyPath([][2]float64{
		{0, -0.26},
		{0.24, 0.16},
		{-0.24, 0.16},
	})
	orbMorphSquare = orbPolyPath([][2]float64{
		{0, -0.2},
		{0.2, -0.2},
		{0.2, 0.2},
		{-0.2, 0.2},
		{-0.2, -0.2},
	})
	orbMorphCycle = []orbPathFn{orbMorphCircle, orbMorphTriangle, orbMorphSquare}
)

// orbFrameMorph 对齐 thinking-orbs 的 frameMorph（shaping：圆→三角→方 轮廓点列变形）。
func orbFrameMorph(size, t float64, o orbOpts) orbFrame {
	const (
		holdDur  = 1.4
		morphDur = 0.9
		segDur   = holdDur + morphDur
		samples  = 160
	)
	kCount := len(orbMorphCycle)
	cycleTotal := segDur * float64(kCount)
	tc := math.Mod(t, cycleTotal)
	if tc < 0 {
		tc += cycleTotal
	}
	held := -1
	if o.shape >= 0 && o.shape < kCount {
		held = o.shape
	}
	k := held
	var local float64
	if held >= 0 {
		local = math.Mod(t, segDur)
		if local < 0 {
			local += segDur
		}
	} else {
		k = int(math.Floor(tc / segDur))
		if k >= kCount {
			k = kCount - 1
		}
		local = tc - float64(k)*segDur
	}
	m := 0.0
	if held < 0 && local > holdDur {
		m = orbSmoothE((local - holdDur) / morphDur)
	}
	sprd := o.spread
	pA := orbMorphCycle[k]
	pB := pA
	if held < 0 {
		pB = orbMorphCycle[(k+1)%kCount]
	}

	var pts [samples][2]float64
	for i := 0; i < samples; i++ {
		f := float64(i) / float64(samples)
		a := pA(f)
		b := pB(f)
		pts[i] = [2]float64{
			(a[0] + (b[0]-a[0])*m) * sprd,
			(a[1] + (b[1]-a[1])*m) * sprd,
		}
	}
	var segLens [samples]float64
	total := 0.0
	for i := 0; i < samples; i++ {
		a := pts[i]
		b := pts[(i+1)%samples]
		l := math.Hypot(b[0]-a[0], b[1]-a[1])
		segLens[i] = l
		total += l
	}

	n := max(6, orbJSRound(34*o.iconD))
	re := o.rDot * 1.35 * sprd
	pulse := 1 + 0.02*math.Sin(local*3.1)
	dots := make([]orbDot, 0, n)
	c2 := size / 2
	seg := 0
	acc := 0.0
	for k2 := 0; k2 < n; k2++ {
		target := float64(k2) / float64(n) * total
		for acc+segLens[seg] < target && seg < samples-1 {
			acc += segLens[seg]
			seg++
		}
		a := pts[seg]
		b := pts[(seg+1)%samples]
		f := 0.0
		if segLens[seg] > 0 {
			f = min(1, (target-acc)/segLens[seg])
		}
		x := (a[0] + (b[0]-a[0])*f) * pulse
		y := (a[1] + (b[1]-a[1])*f) * pulse
		dots = append(dots, orbDot{
			x: c2 + x*size, y: c2 + y*size, z: 0,
			r:     max(0.35, re*size),
			white: 0.1,
			a:     1,
		})
	}
	return orbFinalizeFrame(dots, nil, o.rMin)
}

// orbFrameOrbits 对齐 thinking-orbs 的 frameOrbits（working：3D 倾斜轨道与运行粒子）。
func orbFrameOrbits(size, t float64, o orbOpts) orbFrame {
	cx, cy := size/2, size/2
	R := size / 2 * 0.82
	pt := orbMakeProj(t*0.12, 0.3, cx, cy, 1)
	rs := orbRadiusScale(size, o.rsPow)
	orbitN := o.orbitN
	ghostN := o.ghostN
	particles := o.particles
	dots := make([]orbDot, 0, orbitN*(ghostN+particles))

	for orb := 0; orb < orbitN; orb++ {
		forb := float64(orb)
		h1 := orbHashD(forb, 1.7)
		h2 := orbHashD(forb, 5.2)
		h3 := orbHashD(forb, 8.9)
		ro := R * (0.45 + 0.52*h1)
		th := h1 * 2 * math.Pi
		phi := math.Acos(2*h2 - 1)
		nx := math.Sin(phi) * math.Cos(th)
		ny := math.Cos(phi)
		nz := math.Sin(phi) * math.Sin(th)
		ux := -ny
		uy := nx
		const uz = 0.0
		ul := max(1e-6, math.Sqrt(ux*ux+uy*uy))
		ux /= ul
		uy /= ul
		vx := ny*uz - nz*uy
		vy := nz*ux - nx*uz
		vz := nx*uy - ny*ux
		dir := -1.0
		if h3 > 0.5 {
			dir = 1.0
		}
		speed := (0.25 + 0.55*h3) * dir

		for k := 0; k < ghostN; k++ {
			a := float64(k) / float64(ghostN) * 2 * math.Pi
			ca, sa := math.Cos(a), math.Sin(a)
			px, py, z := pt((ux*ca+vx*sa)*ro, (uy*ca+vy*sa)*ro, (uz*ca+vz*sa)*ro)
			depth := (z/ro + 1) / 2
			dots = append(dots, orbDot{
				x: px, y: py, z: z,
				r:     o.ghostR * rs,
				white: 0.72,
				a:     o.ghostA * (0.4 + 0.6*depth),
			})
		}
		for m := 0; m < particles; m++ {
			a := t*speed + float64(m)/float64(particles)*2*math.Pi + h2*6
			ca, sa := math.Cos(a), math.Sin(a)
			px, py, z := pt((ux*ca+vx*sa)*ro, (uy*ca+vy*sa)*ro, (uz*ca+vz*sa)*ro)
			depth := (z/ro + 1) / 2
			dots = append(dots, orbDot{
				x: px, y: py, z: z,
				r:     (o.partR + o.partRDepth*depth) * rs,
				white: 0.3 - 0.22*depth,
				a:     1,
			})
		}
	}
	return orbFinalizeFrame(dots, nil, o.rMin)
}

// orbFrameRibbon 对齐 thinking-orbs 的 frameRibbon（composing 多车道丝带，及 faceOn=true 时的 breathing 波动圆环）。
func orbFrameRibbon(size, t float64, o orbOpts) orbFrame {
	cx, cy := size/2, size/2
	R := size / 2 * 0.78
	spin := o.spin
	const camTilt = 0.3
	pt := orbMakeProj(t*0.1*spin, camTilt, cx, cy, 1)
	rs := orbRadiusScale(size, o.rsPow)

	ghostN := o.ghostN
	lanes := max(1, orbJSRound(float64(o.lanes)*o.bandMul))
	segs := o.segs
	dots := make([]orbDot, 0, ghostN+lanes*segs)

	for i := 0; i < ghostN; i++ {
		d := orbFibDir(i, ghostN)
		px, py, z := pt(d[0]*R, d[1]*R, d[2]*R)
		depth := (z/R + 1) / 2
		dots = append(dots, orbDot{
			x: px, y: py, z: z,
			r:     0.8 * rs,
			white: 0.78,
			a:     0.1 + 0.22*depth,
		})
	}

	ya := t * 0.24 * spin
	ta := 0.55 + 0.3*math.Sin(t*0.18)*spin
	if o.faceOn {
		ta = -camTilt
	}
	ux := math.Cos(ya)
	const uy = 0.0
	uz := math.Sin(ya)
	vx := -uz * math.Sin(ta)
	vy := math.Cos(ta)
	vz := ux * math.Sin(ta)
	nx := uy*vz - uz*vy
	ny := uz*vx - ux*vz
	nz := ux*vy - uy*vx

	wobAmp := 0.23 * o.wobMul
	baseR := R
	if o.faceOn {
		baseR = R / (1 + 0.85*wobAmp)
	}
	halfLanes := float64(lanes-1) / 2.0
	edgeDiv := max(1.0, halfLanes)
	for w := 0; w < lanes; w++ {
		laneOff := (float64(w) - halfLanes) * 0.075
		edge := math.Abs(float64(w)-halfLanes) / edgeDiv
		for k := 0; k < segs; k++ {
			a := float64(k) / float64(segs) * 2 * math.Pi
			wob := (0.16*math.Sin(a*3-t*1.7+float64(w)*0.22) + 0.07*math.Sin(a*5+t*1.1)) * o.wobMul
			radial := 1.0
			off := laneOff + wob
			if o.faceOn {
				radial = 1 + wob
				off = laneOff
			}
			ca, sa := math.Cos(a), math.Sin(a)
			x := ux*ca + vx*sa + nx*off
			y := uy*ca + vy*sa + ny*off
			z := uz*ca + vz*sa + nz*off
			l := math.Sqrt(x*x + y*y + z*z)
			rr := baseR * radial
			px, py, zr := pt(x/l*rr, y/l*rr, z/l*rr)
			depth := (zr/R + 1) / 2
			dots = append(dots, orbDot{
				x: px, y: py, z: zr,
				r:     (o.rBase + o.rDepth*depth) * (1 - 0.25*edge) * rs,
				white: 0.52 - 0.44*depth + 0.18*edge,
				a:     0.4 + 0.6*depth,
			})
		}
	}
	return orbFinalizeFrame(dots, nil, o.rMin)
}

// orbFrameWeb 对齐 thinking-orbs 的 frameWeb（connecting：3D 星座节点、动态连线与信号脉冲）。
func orbFrameWeb(size, t float64, o orbOpts) orbFrame {
	cx, cy := size/2, size/2
	R := size / 2 * 0.8 * o.spread
	pt := orbMakeProj(t*0.12, 0.32, cx, cy, R)
	rs := orbRadiusScale(size, o.rsPow)
	nodeN := o.nodeN
	thr := o.thr
	nodeR := o.nodeR
	nodeRDepth := o.nodeRDepth

	nodes := make([][3]float64, nodeN)
	for i := 0; i < nodeN; i++ {
		d := orbFibDir(i, nodeN)
		fi := float64(i)
		x := d[0] + 0.3*(orbVnoise(fi*0.31+9, t*0.24)-0.5)*2
		y := d[1] + 0.3*(orbVnoise(fi*0.53+27, t*0.21)-0.5)*2
		z := d[2] + 0.3*(orbVnoise(fi*0.77+55, t*0.27)-0.5)*2
		l := math.Sqrt(x*x + y*y + z*z)
		nodes[i] = [3]float64{x / l, y / l, z / l}
	}

	var lines []orbLine
	dots := make([]orbDot, 0, nodeN+o.signals)
	lineW := max(0.6, o.lineW*rs)
	for i := 0; i < nodeN; i++ {
		for j := i + 1; j < nodeN; j++ {
			dx := nodes[i][0] - nodes[j][0]
			dy := nodes[i][1] - nodes[j][1]
			dz := nodes[i][2] - nodes[j][2]
			dist := math.Sqrt(dx*dx + dy*dy + dz*dz)
			if dist >= thr {
				continue
			}
			x1, y1, z1 := pt(nodes[i][0], nodes[i][1], nodes[i][2])
			x2, y2, z2 := pt(nodes[j][0], nodes[j][1], nodes[j][2])
			depth := ((z1+z2)/2 + 1) / 2
			lines = append(lines, orbLine{
				x1: x1, y1: y1, x2: x2, y2: y2,
				white: 0.42,
				a:     (1 - dist/thr) * (0.3 + 0.55*depth),
				w:     lineW,
			})
		}
	}
	for i := 0; i < nodeN; i++ {
		px, py, z := pt(nodes[i][0], nodes[i][1], nodes[i][2])
		depth := (z + 1) / 2
		pulse := 1 + 0.25*math.Sin(t*1.4+float64(i)*2.7)
		dots = append(dots, orbDot{
			x: px, y: py, z: z,
			r:     (nodeR + nodeRDepth*depth) * pulse * rs,
			white: 0.55 - 0.45*depth,
			a:     1,
		})
	}
	for s := 0; s < o.signals; s++ {
		fs := float64(s)
		seg := math.Floor(t*0.55 + fs*7.31)
		a := min(nodeN-1, int(math.Floor(orbHashD(seg, fs*3.1+1.7)*float64(nodeN))))
		b := min(nodeN-1, int(math.Floor(orbHashD(seg, fs*5.7+4.2)*float64(nodeN))))
		if a == b || nodeN == 0 {
			continue
		}
		f := orbFrac(t*0.55 + fs*7.31)
		x := orbLerp(nodes[a][0], nodes[b][0], f)
		y := orbLerp(nodes[a][1], nodes[b][1], f)
		z := orbLerp(nodes[a][2], nodes[b][2], f)
		l := max(1e-6, math.Sqrt(x*x+y*y+z*z))
		px, py, zr := pt(x/l, y/l, z/l)
		depth := (zr + 1) / 2
		dots = append(dots, orbDot{
			x: px, y: py, z: zr,
			r:     (nodeR*1.5 + nodeRDepth*depth) * rs,
			white: 0.05,
			a:     0.5 + 0.5*depth,
		})
	}
	return orbFinalizeFrame(dots, lines, o.rMin)
}

// buildThinkingOrbFrame 计算指定 mood、尺寸和时刻（已乘或未乘 speed 的引擎时间 t）的几何帧。
func buildThinkingOrbFrame(mood string, size, t float64) orbFrame {
	resolved := resolveOrbPreset(mood, size)
	switch resolved.mode {
	case "orbits":
		return orbFrameOrbits(size, t, resolved.opts)
	case "globe":
		return orbFrameGlobe(size, t, resolved.opts)
	case "rubik":
		return orbFrameRubik(size, t, resolved.opts)
	case "wave":
		return orbFrameWave(size, t, resolved.opts)
	case "web":
		return orbFrameWeb(size, t, resolved.opts)
	case "braid":
		return orbFrameBraid(size, t, resolved.opts)
	case "ribbon", "ring":
		return orbFrameRibbon(size, t, resolved.opts)
	case "morph":
		return orbFrameMorph(size, t, resolved.opts)
	default:
		return orbFrameRibbon(size, t, resolved.opts)
	}
}

// paintThinkingOrbFrame 把一帧 thinking-orbs 几何体以纯单色灰白抗锯齿绘制到指定矩形区域。
func paintThinkingOrbFrame(painter *ui.Painter, box ui.Rect, frame orbFrame, dark bool) {
	total := len(frame.lines) + len(frame.dots)
	if total == 0 {
		return
	}
	scale := painter.Scale()
	if scale <= 0 {
		scale = 1
	}
	pad := float32(1.0) / scale

	const stride = 7
	rects := make([]ui.Rect, 0, total)
	data := make([]float32, 0, total*stride)

	pushPrimitive := func(ax, ay, bx, by, rad, gray, alpha float32) {
		minX := min(ax, bx) - rad - pad
		minY := min(ay, by) - rad - pad
		maxX := max(ax, bx) + rad + pad
		maxY := max(ay, by) + rad + pad

		// 按设备像素边界精确取整，保证 Painter.snap 对包围盒零误差，
		// 着色器内 pos 坐标与亚像素端点 (ax-qx0, ay-qy0) 完全对齐。
		qx0 := float32(math.Floor(float64(minX*scale))) / scale
		qy0 := float32(math.Floor(float64(minY*scale))) / scale
		qx1 := float32(math.Ceil(float64(maxX*scale))) / scale
		qy1 := float32(math.Ceil(float64(maxY*scale))) / scale
		if qx1 <= qx0 || qy1 <= qy0 {
			return
		}
		rects = append(rects, ui.Rect{X: qx0, Y: qy0, W: qx1 - qx0, H: qy1 - qy0})
		data = append(data, ax-qx0, ay-qy0, bx-qx0, by-qy0, rad, gray, alpha)
	}

	for _, l := range frame.lines {
		pushPrimitive(
			box.X+float32(l.x1), box.Y+float32(l.y1),
			box.X+float32(l.x2), box.Y+float32(l.y2),
			float32(l.w)*0.5,
			orbInkGray(l.white, dark),
			float32(min(1, max(0, l.a))),
		)
	}
	for _, d := range frame.dots {
		cx := box.X + float32(d.x)
		cy := box.Y + float32(d.y)
		pushPrimitive(
			cx, cy, cx, cy,
			float32(d.r),
			orbInkGray(d.white, dark),
			float32(min(1, max(0, d.a))),
		)
	}
	if len(rects) == 0 {
		return
	}
	thinkingOrbShader.DrawInstances(painter, shader.Instances{
		Rects:  rects,
		Data:   data,
		Stride: stride,
	}, shader.Options{})
}
