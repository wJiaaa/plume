// fox_body.go 提供身体、尾巴的距离场源码段，以及身体在屏幕外时的空实现。
package shaders

// foxShaderArmCoat 是手臂的毛色：和身体同一种橙，肩头顺着胸口的白毛过渡，看不出胳膊是接上去的。
const foxShaderArmCoat = `
// softPad 是正式开场毛绒爪的肉垫：掌垫分成上面一瓣、两侧两瓣和底下一小瓣，瓣与瓣之间留一道浅沟；
// 指头上的肉垫下圆上尖，像一颗颗小豆子。
func softPad(q vec3, a vec3, ta vec3, tb vec3) float {
	d := el(q-vec3(0.0, 0.006, 0.184), vec3(0.090, 0.068, 0.056))
	d = smin(d, el(a-vec3(0.086, -0.060, 0.176), vec3(0.068, 0.062, 0.054)), 0.020)
	d = smin(d, el(q-vec3(0.0, -0.080, 0.174), vec3(0.060, 0.046, 0.050)), 0.020)
	t := smin(el(a-ta-vec3(-0.008, 0.014, 0.100), vec3(0.060, 0.057, 0.050)), el(a-ta-vec3(-0.005, 0.060, 0.090), vec3(0.041, 0.046, 0.043)), 0.030)
	u := smin(el(a-tb-vec3(-0.016, 0.014, 0.096), vec3(0.054, 0.053, 0.048)), el(a-tb-vec3(-0.012, 0.056, 0.086), vec3(0.037, 0.042, 0.041)), 0.030)
	return min(d, min(t, u))
}

// softPadShade 给肉垫上色：中间嫩粉、边缘偏玫红，带细小的皮肤颗粒，左上一点湿润的高光。
func softPadShade(q vec3, n vec3, r vec3, nv float) vec3 {
	grain := nz3(q*1.7)*0.6 + nz3(q*3.9+0.4)*0.4
	base := mix(vec3(0.86, 0.225, 0.205), vec3(1.05, 0.50, 0.43), smoothstep(0.30, 0.92, nv))
	base *= 0.86 + 0.28*grain
	w := clamp(dot(n, KeyD)*0.55+0.45, 0.0, 1.0)
	c := base * (AmbU*0.55 + AmbD*0.45 + KeyC*(0.16+0.70*w*w))
	c += vec3(0.42, 0.075, 0.05) * (1.0 - nv) * (1.0 - nv)
	hl := max(dot(r, normalize(KeyD+vec3(0.10, 0.05, 0.55))), 0.0)
	c += KeyC * (pow(hl, 9.0)*0.13 + smoothstep(0.955, 0.985, hl)*0.50)
	return c
}

// whiskerDots 在嘴角外侧点三颗淡淡的胡须点，近看脸上不空。
func whiskerDots(c vec3, q vec3) vec3 {
	if !formalFur() || q.z < 0.75 {
		return c
	}
	x := abs(q.x) - 0.8*(LipWVal-0.165)
	d := min(min(length(vec2(x-0.225, q.y+0.290)), length(vec2(x-0.290, q.y+0.272))), length(vec2(x-0.262, q.y+0.335)))
	return mix(c, vec3(0.42, 0.17, 0.09), 0.60*smoothstep(0.019, 0.008, d))
}

func bellyCoat(c vec3, b vec3, nz float, w float) vec3 {
	belly := length((b - vec3(0.0, -0.06, 0.42)) * vec3(1.35, 0.92, 0.8))
	return mix(c, crmCol(), w*smoothstep(0.50, 0.42, belly+(nz-0.5)*0.06))
}

func armCoat(i int, q vec3, nz float) vec3 {
	c := orgCol()
	if Pix > 0.5 {
		return c
	}
	c *= 1.16
	// 指尖浅一点、指缝和肉垫边上深一点，近看层次更清楚。
	c = mix(c, vec3(1.12, 0.36, 0.075), 0.45*smoothstep(0.16, 0.40, q.y/PawScale))
	if q.z > 0.0 {
		c *= mix(0.58, 1.0, smoothstep(0.0, 0.050, padH(q/PawScale, i)))
	}
	if Body < 0.5 {
		return c
	}
	p := transpose(getPR(i))*q + getPP(i)
	sh := Sh1
	if i == 0 {
		sh = Sh0
	}
	return bellyCoat(c, bodL(p), nz, smoothstep(0.52, 0.30, length(p-sh)))
}
`

const foxShaderFullBodySDF = `
// footLocal 把身体坐标换到脚的坐标：原点在髋部，y 向下是腿，z 向前是脚尖，脚尖略朝外撇。
func footLocal(b vec3) vec3 {
	s := 1.0
	cs := LegCS.zw
	if b.x < 0.0 {
		s = -1.0
		cs = LegCS.xy
	}
	q := b - vec3(0.27*s, -0.42, 0.02)
	q.yz = rotCS(q.yz, cs.x, cs.y)
	q.x = q.x*s - 0.16*q.z
	return q
}

// nearFoot 返回脚坐标系里的一点离脚掌有多近，1 为在脚上，0 为在腿和肚子上。
func nearFoot(q vec3) float {
	return smoothstep(0.44, 0.30, length(q-vec3(0.0, -0.44, 0.12)))
}

// bodyFur 返回身体的毛长比例：身上蓬松，脚上短，脚趾才看得清。
func bodyFur(p vec3) float {
	if softArm() {
		return mix(0.8, 0.24, nearFoot(footLocal(bodL(p))))
	}
	return 0.8
}

// footCoat 在脚底画肉垫：脚往前抬起来时能看见粉粉的一瓣掌垫和三颗脚趾垫。
func footCoat(c vec3, b vec3) vec3 {
	q := footLocal(b)
	on := nearFoot(q)
	c = mix(c, vec3(1.12, 0.36, 0.075), 0.45*smoothstep(0.20, 0.34, q.z)*on)
	if q.y > -0.36 || on < 0.01 {
		return c
	}
	d := length((q.xz-vec2(0.0, 0.08))*vec2(1.0, 0.86)) - 0.105
	d = min(d, length(vec2(abs(q.x)-0.105, q.z-0.285))-0.048)
	d = min(d, length(q.xz-vec2(0.0, 0.320))-0.050)
	k := smoothstep(0.014, -0.014, d) * smoothstep(-0.44, -0.47, q.y) * on
	return mix(c, vec3(1.25, 0.42, 0.30), k)
}

func bodL(p vec3) vec3 {
	return BR * (p - BP)
}

func bodNormal(n vec3) vec3 {
	return BR * n
}

func bodCenter() vec3 {
	return BP
}

func bez(p vec3, pa vec3, pb vec3, pc vec3) (float, float) {
	a := pb - pa
	b := pa - 2.0*pb + pc
	kk := 1.0 / dot(b, b)
	return bezPre(p, pa, a, b, vec3(kk, kk*dot(a, b), 2.0*dot(a, a)))
}

func tailF(b vec3) (float, float) {
	pa := vec3(0.0, -0.42, -0.32)
	pc := vec3(0.62+Tail.x, 0.52+Tail.y, -0.60+Tail.z)
	pb := vec3(0.95+Tail.x*0.35, -0.62, -0.72)
	d, tv := bez(b, pa, pb, pc)
	rad := mix(0.13, 0.36, smoothstep(0.0, 0.62, tv)) * mix(1.0, 0.30, smoothstep(0.70, 1.0, tv))
	return (d - rad) * 0.85, tv
}

func bodyF(b vec3) float {
	d := 0.0
	if softArm() {
		// 正式开场是上窄下圆的小胖身子，撑得住大脑袋，胳膊也不显得粗。
		d = smin(el(b-vec3(0.0, 0.10, 0.0), vec3(0.47, 0.52, 0.42)), el(b-vec3(0.0, -0.17, 0.03), vec3(0.60, 0.46, 0.50)), 0.20)
	} else {
		d = el(b, vec3(0.50, 0.60, 0.44))
	}
	s := 1.0
	cs := LegCS.zw
	if b.x < 0.0 {
		s = -1.0
		cs = LegCS.xy
	}
	if softArm() {
		// 腿往下收细，脚掌宽而扁，前面三个圆圆的脚趾，看得出是一只脚而不是一个球。
		f := footLocal(b)
		k := rconeConst(vec3(f.x, -f.y, f.z), 0.20, 0.13, 0.30, 0.23333333, 0.97239681)
		e := el(f-vec3(0.0, -0.41, 0.09), vec3(0.175, 0.095, 0.225))
		e = smin(e, el(vec3(abs(f.x)-0.108, f.y+0.415, f.z-0.255), vec3(0.070, 0.074, 0.088)), 0.022)
		e = smin(e, el(f-vec3(0.0, -0.412, 0.290), vec3(0.068, 0.076, 0.088)), 0.022)
		return smin(d, smin(k, e, 0.07), 0.12)
	}
	q := b - vec3(0.25*s, -0.42, 0.02)
	q.yz = rotCS(q.yz, cs.x, cs.y)
	g := smin(rconeConst(vec3(q.x, -q.y, q.z), 0.20, 0.15, 0.34, 0.14705882, 0.98912775), el(q-vec3(0.0, -0.42, 0.08), vec3(0.17, 0.11, 0.23)), 0.08)
	return smin(d, g, 0.12)
}
`

const foxShaderHeadBodySDF = `
func footCoat(c vec3, b vec3) vec3 { return c }
func bodyFur(p vec3) float { return 0.8 }
func bodL(p vec3) vec3      { return vec3(0.0) }
func bodNormal(n vec3) vec3 { return vec3(0.0) }
func bodCenter() vec3       { return vec3(0.0) }
func tailF(b vec3) (float, float) { return 1e4, 0.0 }
func bodyF(b vec3) float    { return 1e4 }
`
