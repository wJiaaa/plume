// scene_arm_clear.go 负责头、耳给举起的手臂自然让位，并在 CPU 侧用与着色器同源的距离场度量手臂和爪子到头、耳的间隙。
package foxintro

import "math"

// armClearState 保存头、耳给手臂让位的平滑量。
type armClearState struct {
	inited    bool
	headDodge [4]float64 // hx, hy, roll, yaw
	earYield  [4]float64 // el, elf, er, erf
}

func (st *armClearState) reset() {
	*st = armClearState{}
}

// stepHeadYield 在每步弹簧更新后推进头、耳让位：单手举高时头微微偏向另一侧，同侧耳朵向脑后让开。
func (s *Scene) stepHeadYield(dt float64) {
	if !s.winVisual.Enabled {
		return
	}
	var targetHead, targetEar [4]float64
	if w := 1.0 - s.pounceTuckWeight(); !s.body && !s.stand && w > 0.01 {
		hy := s.ch[chHY].x
		liftL := clamp64(s.ch[chLP].x, 0, 1) * smoothstep64(hy-0.95, hy+0.35, s.ch[chL1].x) * w
		liftR := clamp64(s.ch[chRP].x, 0, 1) * smoothstep64(hy-0.95, hy+0.35, s.ch[chR1].x) * w
		diff := liftR - liftL
		both := math.Min(liftL, liftR)
		targetHead = [4]float64{-0.09 * diff, 0, 0.042 * diff, -0.032 * diff}

		singleL := math.Max(0, liftL-both)
		singleR := math.Max(0, liftR-both)
		targetEar = [4]float64{
			0.08*singleL - 0.10*both,
			-0.26*singleL - 0.34*both,
			0.08*singleR - 0.10*both,
			-0.26*singleR - 0.34*both,
		}
	}
	alpha := 1.0
	if s.armClear.inited && dt > 0 {
		alpha = 1.0 - math.Exp(-dt/0.085)
	}
	for i := range targetHead {
		s.armClear.headDodge[i] = lerp64(s.armClear.headDodge[i], targetHead[i], alpha)
		s.armClear.earYield[i] = lerp64(s.armClear.earYield[i], targetEar[i], alpha)
	}
	s.armClear.inited = true
}

// 下列绒毛厚度与手臂粗细与着色器同源，改着色器时必须同步。
const (
	furHead = 0.105
	furEar  = furHead * 0.80
)

// 手臂粗细与爪子大小：正式开场是细细软软的一条，只比手腕略粗着接进身体；样片比对模式沿用样片的粗细。
const (
	armWristR      = 0.122
	armShoulderR   = 0.168
	pawScale       = 1.02
	pawScaleSample = 1.16
)

var (
	armShapeFormal = [4]float32{armWristR, armShoulderR, 0.22, 0.70}
	armShapeSample = [4]float32{0.150, 0.285, 0.06, 0.62}
)

// armGapRelease 是手臂越过不参与度量的边界后，每单位距离放宽的间隙。
const armGapRelease = 6.0

// headProbe 缓存一帧内头、耳的姿势，供同一帧反复度量间隙。
type headProbe struct {
	hp     vec3
	hr     [9]float32
	ear    [2][9]float32
	mouth  float64
	hidden float64 // 低于该高度的手臂看不见或本就贴着下巴，不参与度量
	behind float64 // 深度小于该值的手臂在头的后面，被脸挡住，不参与度量
	root   float64 // 曲线上超过该比例的一段是从下巴底下长出来的上臂根部，本就贴着脸颊
}

func (s *Scene) newHeadProbe(p *Params) headProbe {
	pr := headProbe{
		hp:    f32ToVec3(p.HP),
		hr:    p.HR,
		mouth: float64(p.Mouth[0]),
	}
	pr.ear[0] = buildEarMat(-1, float64(p.Ear[0]), float64(p.Ear[1]))
	pr.ear[1] = buildEarMat(1, float64(p.Ear[2]), float64(p.Ear[3]))
	// 身体在屏幕外时只管底边以上；露出身体后头直接坐在肩上，下巴线以下的上臂与下巴毛本来就挨着。
	pr.hidden, pr.behind, pr.root = -0.35, math.Inf(-1), 1
	if p.Body > 0.5 {
		// 站着举手时上臂从腮帮子底下伸出来，腮帮以下的部分挨着绒毛是正常的。
		pr.hidden, pr.behind, pr.root = pr.hp[1]-lerp64(0.90, 0.62, s.standWeight()), pr.hp[2]+0.10, 0.66
	}
	return pr
}

// ballGap 返回世界坐标球（半径 rad、毛长 fur）到头、耳绒毛外沿的间隙，负值即穿模。
func (h *headProbe) ballGap(wp vec3, rad, fur float64) float64 {
	q := mat3MulVec(h.hr, v3Add(wp, h.hp, -1))
	head := headSDFCPU(q, h.mouth) - furHead
	ear := math.Min(earSDFCPU(q, h.ear[0], -1), earSDFCPU(q, h.ear[1], 1)) - furEar
	return math.Min(head, ear) - rad - fur
}

func (h *headProbe) pawGap(paw vec3, pr [9]float32, pts []pawLocalSample) float64 {
	gap := math.Inf(1)
	for _, tp := range pts {
		wp := v3Add(paw, mat3TransposeMulVec(pr, v3Scale(tp.local, pawScale)), 1)
		gap = math.Min(gap, h.ballGap(wp, tp.radius*pawScale, tp.fur))
	}
	return gap
}

// armGap 沿手臂曲线取看得见部分的最小间隙。
func (h *headProbe) armGap(pa, el, sh vec3) float64 {
	const steps = 32
	gap := math.Inf(1)
	for k := 0; k <= steps; k++ {
		u := float64(k) / steps
		wp := bezierPoint(pa, el, sh, u)
		// 越过「看不见」的边界后要求逐渐放宽而不是突然不管，手臂才不会随采样点进出忽左忽右。
		slack := armGapRelease * (math.Max(0, u-h.root) + math.Max(0, h.hidden-wp[1]) + math.Max(0, h.behind-wp[2]))
		if slack > 1 {
			continue
		}
		rad := lerp64(armWristR, armShoulderR, smoothstep64(0.05, 1.0, u))
		fur := furHead * lerp64(0.34, float64(armShapeFormal[3]), smoothstep64(0.10, 0.45, u))
		gap = math.Min(gap, h.ballGap(wp, rad, fur)+slack)
	}
	return gap
}

func bezierPoint(pa, el, sh vec3, u float64) vec3 {
	inv := 1.0 - u
	return vec3{
		inv*inv*pa[0] + 2*inv*u*el[0] + u*u*sh[0],
		inv*inv*pa[1] + 2*inv*u*el[1] + u*u*sh[1],
		inv*inv*pa[2] + 2*inv*u*el[2] + u*u*sh[2],
	}
}

func bezierCurveLength(pa, el, sh vec3) float64 {
	const segs = 16
	prev := pa
	total := 0.0
	for k := 1; k <= segs; k++ {
		cur := bezierPoint(pa, el, sh, float64(k)/segs)
		total += v3Len(v3Add(cur, prev, -1))
		prev = cur
	}
	return total
}

type pawLocalSample struct {
	local  vec3
	radius float64
	fur    float64
	name   string
}

func pawSampleLocalPoints(toe [3]float32) []pawLocalSample {
	const flBase = 0.105
	o := float64(toe[0])
	ty := float64(toe[1])
	tz := float64(toe[2])
	cNeg := clamp64(ty-tz, 0, 1)
	cPos := clamp64(ty+tz, 0, 1)

	taNeg := vec3{-(0.088 + 0.020*o), 0.205 + 0.020*o - 0.085*cNeg, 0.03 + 0.085*cNeg}
	tbNeg := vec3{-(0.228 + 0.040*o), 0.100 + 0.012*o - 0.050*cNeg, 0.015 + 0.080*cNeg}
	taPos := vec3{0.088 + 0.020*o, 0.205 + 0.020*o - 0.085*cPos, 0.03 + 0.085*cPos}
	tbPos := vec3{0.228 + 0.040*o, 0.100 + 0.012*o - 0.050*cPos, 0.015 + 0.080*cPos}

	const pawFur = flBase * 0.36
	return []pawLocalSample{
		{local: vec3{0, 0, 0}, radius: 0.23, fur: pawFur, name: "palm"},
		{local: vec3{-0.18, -0.06, 0}, radius: 0.15, fur: pawFur, name: "palmL"},
		{local: vec3{0.18, -0.06, 0}, radius: 0.15, fur: pawFur, name: "palmR"},
		{local: taNeg, radius: 0.115, fur: pawFur, name: "toeL1"},
		{local: tbNeg, radius: 0.105, fur: pawFur, name: "toeL2"},
		{local: taPos, radius: 0.115, fur: pawFur, name: "toeR1"},
		{local: tbPos, radius: 0.105, fur: pawFur, name: "toeR2"},
	}
}

func f32ToVec3(v [3]float32) vec3 { return vec3{float64(v[0]), float64(v[1]), float64(v[2])} }

func v3Scale(v vec3, k float64) vec3 {
	return vec3{v[0] * k, v[1] * k, v[2] * k}
}

func mat3MulVec(m [9]float32, v vec3) vec3 {
	return vec3{
		float64(m[0])*v[0] + float64(m[3])*v[1] + float64(m[6])*v[2],
		float64(m[1])*v[0] + float64(m[4])*v[1] + float64(m[7])*v[2],
		float64(m[2])*v[0] + float64(m[5])*v[1] + float64(m[8])*v[2],
	}
}

func mat3TransposeMulVec(m [9]float32, v vec3) vec3 {
	return vec3{
		float64(m[0])*v[0] + float64(m[1])*v[1] + float64(m[2])*v[2],
		float64(m[3])*v[0] + float64(m[4])*v[1] + float64(m[5])*v[2],
		float64(m[6])*v[0] + float64(m[7])*v[1] + float64(m[8])*v[2],
	}
}

func rotCS2(x, y, c, s float64) (float64, float64) { return c*x + s*y, -s*x + c*y }

func elCPU(p, r vec3) float64 {
	ax, ay, az := p[0]/r[0], p[1]/r[1], p[2]/r[2]
	a := math.Sqrt(ax*ax + ay*ay + az*az)
	bx, by, bz := ax/r[0], ay/r[1], az/r[2]
	b := math.Sqrt(bx*bx + by*by + bz*bz)
	if b < 1e-9 {
		return -math.Min(r[0], math.Min(r[1], r[2]))
	}
	return a * (a - 1.0) / b
}

func sminCPU(a, b, k float64) float64 {
	h := math.Max(k-math.Abs(a-b), 0.0) / k
	return math.Min(a, b) - h*h*k*0.25
}

func rconeConstCPU(p vec3, r1, r2, h, b, a float64) float64 {
	qx := math.Hypot(p[0], p[2])
	qy := p[1]
	k := qx*(-b) + qy*a
	if k < 0.0 {
		return math.Hypot(qx, qy) - r1
	}
	if k > a*h {
		return math.Hypot(qx, qy-h) - r2
	}
	return qx*a + qy*b - r1
}

// bodySDFCPU 与 shaders/fox_body.go 中正式开场的 bodyF 严格同源，用于校验肩点始终附着于身体表面或内部。
func bodySDFCPU(b vec3, leg [4]float32) float64 {
	d := sminCPU(elCPU(vec3{b[0], b[1] - 0.10, b[2]}, vec3{0.47, 0.52, 0.42}), elCPU(vec3{b[0], b[1] + 0.17, b[2] - 0.03}, vec3{0.60, 0.46, 0.50}), 0.20)
	s := 1.0
	ang := float64(leg[2])
	if b[0] < 0 {
		s = -1.0
		ang = float64(leg[0])
	}
	cs, sn := math.Cos(ang), math.Sin(ang)
	q := vec3{b[0] - 0.25*s, b[1] + 0.42, b[2] - 0.02}
	q[1], q[2] = rotCS2(q[1], q[2], cs, sn)
	g := sminCPU(
		rconeConstCPU(vec3{q[0], -q[1], q[2]}, 0.20, 0.15, 0.34, 0.14705882, 0.98912775),
		elCPU(vec3{q[0], q[1] + 0.42, q[2] - 0.08}, vec3{0.17, 0.11, 0.23}),
		0.08,
	)
	return sminCPU(d, g, 0.12)
}

func headSDFCPU(h vec3, mouthX float64) float64 {
	a := vec3{math.Abs(h[0]), h[1], h[2]}
	d := elCPU(vec3{h[0], h[1] - 0.02, h[2]}, vec3{1.02, 0.89, 0.88})

	ch := vec3{a[0] - 0.56, a[1] + 0.29, a[2] - 0.18}
	ch[0], ch[1] = rotCS2(ch[0], ch[1], 0.97133797, 0.23770263)
	d = sminCPU(d, elCPU(ch, vec3{0.49, 0.31, 0.48}), 0.30)

	tip := vec3{a[0] - 0.96, a[1] + 0.30, a[2] - 0.02}
	tip[0], tip[1] = rotCS2(tip[0], tip[1], 0.87758256, 0.47942554)
	d = sminCPU(d, elCPU(tip, vec3{0.27, 0.13, 0.22}), 0.22)

	d = sminCPU(d, elCPU(vec3{h[0], h[1] + 0.34, h[2] - 0.74}, vec3{0.33, 0.23, 0.32}), 0.24)
	d = sminCPU(d, elCPU(vec3{a[0] - 0.085, a[1] + 0.375, a[2] - 1.0}, vec3{0.115, 0.092, 0.10}), 0.06)
	if mouthX > 0.02 {
		d = sminCPU(d, elCPU(vec3{h[0], h[1] + 0.45 + 0.07*mouthX, h[2] - 0.76}, vec3{0.27, 0.16, 0.22}), 0.24*mouthX+0.001)
	}
	return d
}

func earSDFCPU(h vec3, earM [9]float32, side float64) float64 {
	q := mat3MulVec(earM, vec3{h[0] - 0.56*side, h[1] - 0.52, h[2] + 0.02})
	e := vec3{q[0], q[1], q[2] * 1.55}
	return rconeConstCPU(e, 0.43, 0.10, 0.84, 0.39285714, 0.91959951) * 0.74074074
}
