// fox_sdf.go 提供狐狸的参数声明、部件距离场与法线源码段。
package shaders

// foxShaderCommonDecl 是全功能版与头部特化版共享的 uniform 声明。
const foxShaderCommonDecl = `package main

var CanvasH float
var C vec2
var S float
var T float
var Fur float
var HP vec3
var HR mat3
var Gaze vec2
var Lid vec4
var Ear vec4
var Mouth vec4
var Snif float
var Pupil float

var PP0 vec3
var PP1 vec3
var PR0 mat3
var PR1 mat3
var Sh0 vec3
var Sh1 vec3
var El0 vec3
var El1 vec3
var Toe0 vec3
var Toe1 vec3
var UpA vec2

// ArmShape 依次是手腕半径、肩部半径、肩与身体交接处的融合宽度、肩部毛长比例。
var ArmShape vec4

// PawScale 是爪子相对基准造型的大小。
var PawScale float

var KeyD vec3
var KeyC vec3
var RimC vec3
var RimL vec3
var AmbU vec3
var AmbD vec3
var UpC vec3
var Up float

// 以下为每帧在 CPU 预计算的几何常量，与原 GLSL 公式严格等价。
var EarM0 mat3
var EarM1 mat3
var EarC0 vec3
var EarC1 vec3
var ArmPA0 vec3
var ArmPA1 vec3
var ArmA0 vec3
var ArmA1 vec3
var ArmB0 vec3
var ArmB1 vec3
var ArmK0 vec3
var ArmK1 vec3
var ArmSeg0 vec4
var ArmSeg1 vec4
var LidCZ vec2
var LipWVal float
var TongueY float
`

const foxShaderFullExtraDecl = `
var Pix float
const PixCut = 0.35
var Body float
var BP vec3
var BR mat3
var Tail vec3
var Leg vec4
var LegCS vec4
`

const foxShaderHeadExtraDecl = `
const Pix = 0.0
const PixCut = 0.35
const Body = 0.0
`

const foxShaderPixExtraDecl = `
const Pix = 1.0
var PixCut float
var Body float
var BP vec3
var BR mat3
var Tail vec3
var Leg vec4
var LegCS vec4
`

// foxShaderCommonSDF 是全功能版与头部特化版共享的基础几何与部件距离场。
const foxShaderCommonSDF = `
const flBase = 0.105

func epVec() vec3 { return vec3(0.415, -0.015, 0.775) }
func erVec() vec3 { return vec3(0.262, 0.305, 0.175) }

// formalFur 判断是否为正式开场的毛绒遍：毛色提亮、偏黄一点，和窗口里的像素狐狸是同一种橙。
func formalFur() bool {
	return Pix < 0.5 && ArmShape.z > 0.1
}

func orgCol() vec3 {
	if formalFur() {
		return vec3(1.00, 0.235, 0.030)
	}
	return vec3(0.86, 0.175, 0.014)
}

func deepCol() vec3 {
	if formalFur() {
		return vec3(0.62, 0.095, 0.012)
	}
	return vec3(0.42, 0.050, 0.006)
}

func crmCol() vec3 {
	if formalFur() {
		return vec3(1.18, 1.04, 0.88)
	}
	return vec3(1.06, 0.90, 0.73)
}

func pnkCol() vec3  { return vec3(0.93, 0.36, 0.30) }
func drkCol() vec3  { return vec3(0.05, 0.018, 0.012) }

func el(p vec3, r vec3) float {
	a := length(p / r)
	b := length(p / (r * r))
	return a * (a - 1.0) / b
}

func elInv(p vec3, invR vec3, invR2 vec3) float {
	a := length(p * invR)
	b := length(p * invR2)
	return a * (a - 1.0) / b
}

func smin(a float, b float, k float) float {
	h := max(k-abs(a-b), 0.0) / k
	return min(a, b) - h*h*k*0.25
}

func smax(a float, b float, k float) float {
	return -smin(-a, -b, k)
}

func rconeConst(p vec3, r1 float, r2 float, h float, b float, a float) float {
	q := vec2(length(p.xz), p.y)
	k := dot(q, vec2(-b, a))
	if k < 0.0 {
		return length(q) - r1
	}
	if k > a*h {
		return length(q-vec2(0.0, h)) - r2
	}
	return dot(q, vec2(a, b)) - r1
}

func rotCS(v vec2, c float, s float) vec2 {
	return vec2(c*v.x+s*v.y, -s*v.x+c*v.y)
}

func lidUp(h vec3) float {
	if h.x < 0.0 {
		return Lid.x
	}
	return Lid.y
}

func lidCZ(h vec3) float {
	if h.x < 0.0 {
		return LidCZ.x
	}
	return LidCZ.y
}

func eR(h vec3) vec3 {
	er := erVec()
	o := smoothstep(0.0, 0.6, lidUp(h))
	return vec3(er.xy*mix(0.86, 1.0, o), er.z*mix(0.46, 1.0, o))
}

func eyeL(h vec3) vec3 {
	s := 1.0
	if h.x < 0.0 {
		s = -1.0
	}
	q := h - vec3(0.415*s, -0.015, 0.775)
	q.xz = rotCS(q.xz, 0.94275467, -0.33348709*s)
	q.yz = rotCS(q.yz, 0.99875026, 0.04997917)
	return q
}

func earL(h vec3) vec3 {
	if h.x < 0.0 {
		return EarM0 * (h - vec3(-0.56, 0.52, -0.02))
	}
	return EarM1 * (h - vec3(0.56, 0.52, -0.02))
}

func lipY(x float) float {
	if formalFur() {
		return lipCurve(x)
	}
	s := 1.0
	if x < 0.0 {
		s = -1.0
	}
	u := min(abs(x)/LipWVal, 1.0)
	return -0.352 - 0.050*sin(3.14159*pow(u, 0.85)) + (0.012+0.030*Mouth.y*(1.0+0.9*s*Mouth.z))*u*u*u + 0.010*Mouth.x
}

func mouF(h vec3) float {
	if formalFur() {
		return mouthHole(h, lipCurve(h.x))
	}
	w := LipWVal
	u := abs(h.x) / w
	hh := 0.012 + 0.175*Mouth.x
	yb := lipY(w*sign(h.x+1e-5)) - hh*sqrt(max(1.0-u*u, 0.0))
	return max(max(h.y-lipY(h.x), (yb-h.y)*0.85), abs(h.x)-w)
}

func headF(h vec3) float {
	a := vec3(abs(h.x), h.yz)
	d := elInv(h-vec3(0.0, 0.02, 0.0), vec3(0.98039216, 1.12359551, 1.13636364), vec3(0.96116878, 1.26246686, 1.29132231))
	ch := a - vec3(0.56, -0.29, 0.18)
	ch.xy = rotCS(ch.xy, 0.97133797, 0.23770263)
	d = smin(d, elInv(ch, vec3(2.04081633, 3.22580645, 2.08333333), vec3(4.16493128, 10.40582726, 4.34027778)), 0.30)
	tip := a - vec3(0.96, -0.30, 0.02)
	tip.xy = rotCS(tip.xy, 0.87758256, 0.47942554)
	d = smin(d, elInv(tip, vec3(3.70370370, 7.69230769, 4.54545455), vec3(13.71742112, 59.17159763, 20.66115702)), 0.22)
	d = smin(d, elInv(h-vec3(0.0, -0.34, 0.74), vec3(3.03030303, 4.34782609, 3.12500000), vec3(9.18273646, 18.90359168, 9.76562500)), 0.24)
	d = smin(d, elInv(a-vec3(0.085, -0.375, 1.0), vec3(8.69565217, 10.86956522, 10.0), vec3(75.61436673, 118.14744802, 100.0)), 0.06)
	if Mouth.x > 0.02 {
		d = smin(d, elInv(h-vec3(0.0, -0.45-0.07*Mouth.x, 0.76), vec3(3.70370370, 6.25, 4.54545455), vec3(13.71742112, 39.0625, 20.66115702)), 0.24*Mouth.x+0.001)
		if Pix < 0.5 {
			d = smax(d, -max(mouF(h), 0.80-h.z), 0.022)
		}
	}
	return d
}

func earF(h vec3, curD float) (float, vec3) {
	q := earL(h)
	bs := length(q-vec3(0.0, 0.42, 0.0)) - 0.85
	if bs > 0.4 {
		return bs, q
	}
	if bs > 0.0 && bs*0.74074074 >= curD+0.11 {
		return curD + 0.20, q
	}
	e := vec3(q.x, q.y, q.z*1.55)
	d := rconeConst(e, 0.43, 0.10, 0.84, 0.39285714, 0.91959951) * 0.74074074
	inQ := vec3(q.x*1.05, q.y-0.10, (q.z-0.25)*1.15)
	return smax(d, -rconeConst(inQ, 0.32, 0.04, 0.60, 0.46666667, 0.88443328)*0.74074074, 0.07), q
}

func lidFWithEye(h vec3, q vec3) float {
	up := Lid.y
	lo := Lid.w
	sg := -1.0
	if h.x < 0.0 {
		up = Lid.x
		lo = Lid.z
		sg = 1.0
	}
	up += lidSnap(up)
	d := el(q, eR(h)+vec3(0.012, 0.012, 0.016))
	cu := mix(-0.13, 0.36, up) + q.x*sg*mix(0.10, -0.26, Mouth.z)*mix(1.0, up, 1.0-Mouth.z) + (1.0-up)*(mix(1.6, -2.3, lo)*q.x*q.x-0.06+0.20*lo)
	cl := max(mix(-0.37, -0.02, lo)-0.9*q.x*q.x*lo, mix(cu, -0.6, smoothstep(0.0, 0.12, up)))
	return min(max(d, cu-q.y), max(d, q.y-cl))
}

func getPR(i int) mat3 {
	if i == 0 {
		return PR0
	}
	return PR1
}

func getToe(i int) vec3 {
	if i == 0 {
		return Toe0
	}
	return Toe1
}

func pawL(p vec3, i int) vec3 {
	return getPR(i) * (p - getPP(i))
}

func armCapsuleDist(p vec3, i int) float {
	pp := PP1
	el := El1
	sh := Sh1
	if i == 0 {
		pp = PP0
		el = El0
		sh = Sh0
	}
	// 用贝塞尔中点把曲线拆为两段折线，保证大弯曲肘部与张开爪指都严格位于保守下界内。
	mid := 0.25*pp + 0.50*el + 0.25*sh
	s0 := mid - pp
	w0 := p - pp
	d0 := length(w0 - s0*clamp(dot(w0, s0)/max(dot(s0, s0), 1e-6), 0.0, 1.0))
	s1 := sh - mid
	w1 := p - mid
	d1 := length(w1 - s1*clamp(dot(w1, s1)/max(dot(s1, s1), 1e-6), 0.0, 1.0))
	return min(d0, d1) - 0.62
}

func bezPre(p vec3, pa vec3, a vec3, b vec3, k vec3) (float, float) {
	c := a * 2.0
	d := pa - p
	kk := k.x
	kx := k.y
	ky := kk * (k.z + dot(d, b)) / 3.0
	kz := kk * dot(d, a)
	pVal := ky - kx*kx
	p3 := pVal * pVal * pVal
	qVal := kx*(2.0*kx*kx-3.0*ky) + kz
	hVal := qVal*qVal + 4.0*p3
	if hVal >= 0.0 {
		hVal = sqrt(hVal)
		x := (vec2(hVal, -hVal) - qVal) * 0.5
		uv := sign(x) * pow(abs(x), vec2(1.0/3.0))
		tv := clamp(uv.x+uv.y-kx, 0.0, 1.0)
		e := d + (c+b*tv)*tv
		return length(e), tv
	}
	z := sqrt(-pVal)
	v := acos(clamp(qVal/(pVal*z*2.0), -1.0, 1.0)) / 3.0
	m := cos(v)
	n := sin(v) * 1.732050808
	tv2 := clamp(vec2(m+m, -n-m)*z-kx, 0.0, 1.0)
	e0 := d + (c+b*tv2.x)*tv2.x
	e1 := d + (c+b*tv2.y)*tv2.y
	d0 := dot(e0, e0)
	d1 := dot(e1, e1)
	if d0 < d1 {
		return sqrt(d0), tv2.x
	}
	return sqrt(d1), tv2.y
}

func toe(i int, s float) (vec3, vec3) {
	tv := getToe(i)
	c := clamp(tv.y+tv.z*s, 0.0, 1.0)
	o := tv.x
	a := vec3(0.088+0.020*o, 0.205+0.020*o-0.085*c, 0.03+0.085*c)
	b := vec3(0.228+0.040*o, 0.100+0.012*o-0.050*c, 0.015+0.080*c)
	return a, b
}

func pawF(q vec3, i int) float {
	d := elInv(q, vec3(3.70370370, 4.0, 5.71428571), vec3(13.71742112, 16.0, 32.65306122))
	a := vec3(abs(q.x), q.yz)
	s := 1.0
	if q.x < 0.0 {
		s = -1.0
	}
	ta, tb := toe(i, s)
	d = smin(d, elInv(a-ta, vec3(10.86956522, 8.0, 8.0), vec3(118.14744802, 64.0, 64.0)), 0.03)
	return smin(d, elInv(a-tb, vec3(12.19512195, 8.92857143, 8.69565217), vec3(148.72099941, 79.71938776, 75.61436673)), 0.03)
}

func armF(p vec3, i int) (float, float) {
	var d, tv float
	if i == 0 {
		d, tv = bezPre(p, ArmPA0, ArmA0, ArmB0, ArmK0)
	} else {
		d, tv = bezPre(p, ArmPA1, ArmA1, ArmB1, ArmK1)
	}
	return (d - mix(ArmShape.x, ArmShape.y, smoothstep(0.05, 1.0, tv))) * 0.95, tv
}

// softArm 判断是否为正式开场细软的手臂；样片比对模式沿用样片的造型与毛色。
func softArm() bool {
	return ArmShape.z > 0.1
}

// armBodyBlend 返回手臂与身体的融合宽度：只有靠肩的一段融进身体，前臂贴近身体时仍是分开的。
func armBodyBlend(tv float) float {
	return mix(0.06, ArmShape.z, smoothstep(0.45, 0.95, tv))
}

// joinBody 把「头接身体」与「手臂接身体」两片合起来；正式开场在脖子两侧圆滑相接，不留折痕。
// 只在靠肩的一段（tv 接近 1）融合：手臂离得远时拿到的是粗略下界（tv 为 0），参与融合会在下巴上留下划痕。
func joinBody(a float, b float, tv float) float {
	if softArm() {
		return smin(a, b, mix(0.002, 0.12, smoothstep(0.45, 0.95, tv)))
	}
	return min(a, b)
}

func armPawExact(p vec3, i int, curD float, needAT bool) (float, float, float) {
	cd := armCapsuleDist(p, i)
	if cd >= min(curD, 0.3) {
		return cd, 0.0, 0.0
	}
	ar, at := armF(p, i)
	if !needAT && length(p-getPP(i))-0.58 >= ar+0.15 {
		return ar, at, 0.0
	}
	w := pawL(p, i)
	return smin(pawF(w/PawScale, i)*PawScale, ar, 0.15), at, w.z
}

func padH(q vec3, i int) float {
	upVal := UpA.y
	if i == 0 {
		upVal = UpA.x
	}
	lo := 1.0 - upVal
	if lo > 0.7 {
		return 1.0
	}
	a := vec3(abs(q.x), q.yz)
	s := 1.0
	if q.x < 0.0 {
		s = -1.0
	}
	ta, tb := toe(i, s)
	if formalFur() {
		return lo*0.10 + softPad(q, a, ta, tb)
	}
	d := el(q-vec3(0.0, -0.03, 0.178), vec3(0.125, 0.092, 0.062))
	d = smin(d, el(a-vec3(0.075, -0.072, 0.172), vec3(0.06, 0.055, 0.052)), 0.05)
	// 正式配置的像素遍（PixCut 0.68）一格只有指头大小，指头上的小肉垫会变成零散粉点，所以只留掌心大肉垫。
	if Pix < 0.5 || PixCut < 0.5 {
		d = min(d, el(a-ta-vec3(-0.008, 0.027, 0.085), vec3(0.052, 0.062, 0.046)))
		d = min(d, el(a-tb-vec3(-0.016, 0.028, 0.083), vec3(0.046, 0.056, 0.044)))
	}
	return lo*0.10 + d
}
`

const foxShaderMainSDF = `
func distFSelect(p vec3, useHead bool, useEar bool, useArm0 bool, useArm1 bool, useBody bool) float {
	d := 1e4
	var h vec3
	if useHead || useEar {
		h = HR * (p - HP)
	}
	if useHead {
		d = headF(h)
		lidLim := max(d, 0.0) + 0.52
		if h.z > 0.86-lidLim && h.y > 0.12-lidLim && h.y < 0.12+lidLim {
			e := eyeL(h)
			if dot(e, e) < lidLim*lidLim {
				d = smin(eyeSocket(d, h, e), lidFWithEye(h, e), lidBlend(h, e, lidLim))
			}
		}
	}
	if useEar {
		r, _ := earF(h, d)
		if useHead {
			d = smin(d, r, 0.10)
		} else {
			d = r
		}
	}
	// 手臂单独记距离：与头混在一起算，肩部的融合宽度会在下巴处突变，留下一道折痕。
	armD := 1e4
	armAT := 0.0
	if useArm0 {
		b, at, _ := armPawExact(p, 0, d, false)
		if b < armD {
			armD = b
			armAT = at
		}
	}
	if useArm1 {
		b, at, _ := armPawExact(p, 1, min(d, armD), false)
		if b < armD {
			armD = b
			armAT = at
		}
	}
	if Body > 0.5 && useBody {
		bv := bodL(p)
		s := length(bv-vec3(0.25, -0.1, -0.2)) - 1.45
		if s < min(min(d, armD), 0.3) {
			s = bodyF(bv)
			d = joinBody(smin(d, s, 0.06), smin(armD, s, armBodyBlend(armAT)), armAT)
			td, _ := tailF(bv)
			return min(d, td)
		}
		return min(min(d, armD), s)
	}
	return min(d, armD)
}

// evalF 计算有毛部分的距离、毛长与部件编号；按射线级包围球命中掩码跳过无交集部件。
func evalF(p vec3, useHead bool, useEar bool, useArm0 bool, useArm1 bool, useBody bool) (float, float, int) {
	d := 1e4
	gI := 0
	var h vec3
	if useHead || useEar {
		h = HR * (p - HP)
	}
	var e vec3
	haveEye := false
	if useHead {
		d = headF(h)
		lidLim := max(d, 0.0) + 0.52
		if h.z > 0.86-lidLim && h.y > 0.12-lidLim && h.y < 0.12+lidLim {
			e = eyeL(h)
			haveEye = true
			if dot(e, e) < lidLim*lidLim {
				d = eyeSocket(d, h, e)
				l := lidFWithEye(h, e)
				if l < d {
					gI = 3
				}
				d = smin(d, l, lidBlend(h, e, lidLim))
			}
		}
	}

	earQY := 0.0
	if useEar {
		r, q := earF(h, d)
		if r < d {
			gI = 1
			earQY = q.y
		}
		if useHead {
			d = smin(d, r, 0.10)
		} else {
			d = r
		}
	}

	armD := 1e4
	armAT := 0.0
	armWZ := 0.0
	if useArm0 {
		b, at, wz := armPawExact(p, 0, d, true)
		armD = b
		if b < d {
			gI = 4
			armAT = at
			armWZ = wz
		}
	}
	if useArm1 {
		b, at, wz := armPawExact(p, 1, min(d, armD), true)
		if b < armD {
			armD = b
			armAT = at
			armWZ = wz
			if b < d {
				gI = 5
			}
		}
	}

	if Body > 0.5 && useBody {
		bv := bodL(p)
		s := length(bv-vec3(0.25, -0.1, -0.2)) - 1.45
		if s < min(min(d, armD), 0.3) {
			s = bodyF(bv)
			if s < min(d, armD) {
				gI = 6
			}
			d = joinBody(smin(d, s, 0.06), smin(armD, s, armBodyBlend(armAT)), armAT)
			td, _ := tailF(bv)
			if td < d {
				d = td
				gI = 7
			}
		} else if s < min(d, armD) {
			d = s
			gI = 6
		} else {
			d = min(d, armD)
		}
	} else {
		d = min(d, armD)
	}

	// 尚在毛层最大包络外时直接返回上界毛长，跳过眼/嘴等昂贵毛长调制函数。
	if d >= flBase*1.55*Fur {
		return d, flBase * Fur, gI
	}

	gF := flBase
	if gI == 0 || gI == 3 {
		if !haveEye {
			e = eyeL(h)
		}
		cz := lidCZ(h)
		ne := length(e * vec3(3.53406842, 3.03582271, 3.57142857))
		gF *= mix(mix(0.24, 0.55, cz), 1.0, smoothstep(0.95, 1.75+0.5*cz, ne))
		gF *= faceFur(h, ne)
		gF *= mix(0.42, 1.0, smoothstep(0.22, 0.62, length((h-vec3(0.0, -0.34, 1.02))*vec3(0.8, 1.0, 1.0))))
		if gI == 3 {
			gF = mix(flBase*0.20, gF, cz*0.8)
		}
	} else if gI == 1 {
		gF = flBase * mix(0.95, 0.55, smoothstep(0.0, 0.8, earQY))
	} else if gI == 4 || gI == 5 {
		gF = flBase * mix(0.16, mix(0.34, ArmShape.w, smoothstep(0.10, 0.45, armAT)), smoothstep(0.11, -0.04, armWZ))
	} else if gI == 6 {
		gF = flBase * bodyFur(p)
	} else if gI == 7 {
		gF = flBase * 1.5
	}

	gF *= Fur
	return d, gF, gI
}

func nFAt(p vec3, f float, id int, hitHead bool, hitEar bool, hitArm0 bool, hitArm1 bool, hitBody bool) vec3 {
	useHead := hitHead || id == 0 || id == 3
	useEar := false
	if hitEar || id == 1 {
		h := HR * (p - HP)
		useEar = id == 1 || (length(earL(h)-vec3(0.0, 0.42, 0.0))-0.85)*0.74074074 < f+0.16
	}
	lim := min(f, 0.3) + 0.05
	useArm0 := (hitArm0 || id == 4) && (id == 4 || armCapsuleDist(p, 0) < lim)
	useArm1 := (hitArm1 || id == 5) && (id == 5 || armCapsuleDist(p, 1) < lim)
	useBody := hitBody || id == 6 || id == 7
	e := vec2(0.0045, -0.0045)
	g := vec3(0.0)
	for j := 0; j < 4; j++ {
		var off vec3
		if j == 0 {
			off = e.xyy
		} else if j == 1 {
			off = e.yyx
		} else if j == 2 {
			off = e.yxy
		} else {
			off = e.xxx
		}
		g += off * distFSelect(p+off, useHead, useEar, useArm0, useArm1, useBody)
	}
	return normalize(g)
}
`
