// thinking_orb.go 定义点阵思考球 Shader、几何结构体与 9 种情绪（Mood）预设配置表。
package thinking

import (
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

// thinkingOrbDotShader 专用于无连线模式（8/9 种 Mood）的单次 GPU 实例化圆点绘制：
// 每个实例仅携带 5 个浮点数据（cx, cy, rad, gray, alpha），消除线段投影分支与多余缓冲带宽。
var thinkingOrbDotShader = shader.MustCompile(`package main

func Fragment(dst vec4, pos vec2) vec4 {
	c := vec2(instanceData(0), instanceData(1))
	rad := instanceData(2)
	gray := instanceData(3)
	alpha := instanceData(4)

	d := length(pos - c)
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
	pre   orbPrecomputed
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
