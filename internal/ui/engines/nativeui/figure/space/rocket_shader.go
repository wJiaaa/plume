// rocket_shader.go 用显卡画太空里的火箭：箭体按距离场求交，金属与漆面反射太阳和地球，尾焰沿视线累加发光气体。
package space

import "github.com/egoist/mygo/ui/shader"

// 坐标以画面中心为原点、画面高为 1；箭体竖轴为 y，长 2.1。
var rocketShader = shader.MustCompile(`package main

var Time float
var Turn vec2   // 绕竖轴转多少、俯仰多少，弧度
var Seat vec3   // 箭在画面里的位置（中心偏移，以画面高为 1）和高度占比
var Power float // 推力，0 熄火，1 是额定
var Climb float // 已经升了多高，星空和地球跟着往下走
var Tint vec3   // 箭身的主色

const pi = 3.14159265

func hash1(n float) float { return fract(sin(n) * 43758.5453) }

func hash(p vec3) float {
	q := fract(p * 0.1031)
	q += dot(q, q.zyx+31.32)
	return fract((q.x + q.y) * q.z)
}

func noise(p vec3) float {
	i := floor(p)
	f := p - i
	f = f * f * (3 - 2*f)
	a := mix(mix(hash(i), hash(i+vec3(1, 0, 0)), f.x), mix(hash(i+vec3(0, 1, 0)), hash(i+vec3(1, 1, 0)), f.x), f.y)
	b := mix(mix(hash(i+vec3(0, 0, 1)), hash(i+vec3(1, 0, 1)), f.x), mix(hash(i+vec3(0, 1, 1)), hash(i+vec3(1, 1, 1)), f.x), f.y)
	return mix(a, b, f.z)
}

func fbm(p vec3) float {
	v := 0.5 * noise(p)
	p = p*2.03 + vec3(3.1, 1.7, 9.2)
	v += 0.25 * noise(p)
	p = p*2.01 + vec3(7.3, 2.9, 4.1)
	v += 0.125 * noise(p)
	p = p*2.02 + vec3(1.3, 8.1, 2.7)
	v += 0.0625 * noise(p)
	return v / 0.9375
}

// ---- 箭体的形状，竖轴是 y，长约 2 ----

const bodyR = 0.150

func radius(y float) float {
	if y > 0.34 { // 卵形整流罩
		t := clamp((y-0.34)/0.76, 0, 1)
		return bodyR * pow(max(0, 1-pow(t, 1.95)), 0.78)
	}
	if y < -0.60 {
		t := clamp((-0.60-y)/0.20, 0, 1)
		return bodyR * (1 - 0.20*t*t)
	}
	return bodyR
}

func bell(y float) float { // 喷管：喉部细，往下张开
	t := clamp((-0.80-y)/0.20, 0, 1)
	return mix(0.046, 0.112, pow(t, 0.62))
}

// 返回距离和材质：1 箭身 2 尾翼 3 喷管 4 舷窗框 5 舷窗玻璃
func field(p vec3) vec2 {
	r := length(p.xz)
	d := max((r-radius(p.y))*0.80, max(p.y-1.10, -0.80-p.y))
	m := 1.0

	// 四片后掠尾翼：折到同一个象限里只算一片
	q := abs(p.xz)
	if q.x < q.y {
		q = q.yx
	}
	edge := vec2(q.x, p.y)
	lead := dot(edge-vec2(bodyR-0.01, -0.43), normalize(vec2(0.80, 0.36)))
	trail := dot(edge-vec2(0.36, -0.985), normalize(vec2(0.34, -1.0)))
	fin := max(max(lead, trail), max(q.x-0.36, bodyR-0.05-q.x))
	thick := mix(0.014, 0.004, clamp((q.x-bodyR)/0.21, 0, 1))
	fin = max(fin, q.y-thick) - 0.004
	if fin*0.9 < d {
		d = fin * 0.9
		m = 2
	}

	b := max(abs(r-bell(p.y))-0.007, max(p.y+0.79, -1.0-p.y)) * 0.8
	if b < d {
		d = b
		m = 3
	}

	// 舷窗：前后各一扇
	w := vec3(p.x, p.y-0.36, abs(p.z)-radius(0.36)+0.004)
	ring := length(vec2(length(w.xy)-0.047, w.z)) - 0.0085
	if ring < d {
		d = ring
		m = 4
	}
	pane := length(w*vec3(1, 1, 2.6)) - 0.045
	if pane*0.6 < d {
		d = pane * 0.6
		m = 5
	}
	return vec2(d, m)
}

func normalAt(p vec3) vec3 {
	e := vec2(1, -1) * 0.0009
	return normalize(e.xyy*field(p+e.xyy).x + e.yyx*field(p+e.yyx).x + e.yxy*field(p+e.yxy).x + e.xxx*field(p+e.xxx).x)
}

func shadow(p, l vec3) float {
	k, t := 1.0, 0.02
	for i := 0; i < 16; i++ {
		h := field(p + l*t).x
		k = min(k, 11*h/t)
		t += clamp(h, 0.012, 0.12)
		if k < 0.01 || t > 1.3 {
			break
		}
	}
	return clamp(k, 0, 1)
}

func occlusion(p, n vec3) float {
	o := 0.0
	o += (0.02 - field(p+n*0.02).x) * 1.0
	o += (0.07 - field(p+n*0.07).x) * 0.55
	o += (0.16 - field(p+n*0.16).x) * 0.30
	return clamp(1-o*3.2, 0, 1)
}

// ---- 光 ----

func sunDir() vec3 { return normalize(vec3(0.86, 0.40, 0.20)) }

// 反射里看得见的东西：地球的蓝光、两条长灯、太阳。金属的高级感全靠它
func around(d vec3) vec3 {
	c := mix(vec3(0.012, 0.016, 0.028), vec3(0.05, 0.16, 0.36), smoothstep(-0.05, -0.75, d.y))
	c += vec3(0.16, 0.34, 0.62) * exp(-pow((d.y+0.16)*9, 2)) * 0.55
	a := atan2(d.x, d.z)
	c += vec3(1.0, 0.97, 0.92) * 1.55 * smoothstep(0.17, 0.06, abs(a-1.02)) * smoothstep(-0.75, -0.2, d.y)
	c += vec3(0.50, 0.68, 1.0) * 0.75 * smoothstep(0.10, 0.03, abs(a+1.55)) * smoothstep(-0.85, -0.1, d.y)
	c += vec3(1.0, 0.95, 0.86) * 7 * pow(max(0, dot(d, sunDir())), 220)
	return c
}

// 一道环形接缝
func seam(y, at float) float { return smoothstep(0.0030, 0.0008, abs(y-at)) }

func shade(p, n, v vec3, m float) vec3 {
	l := sunDir()
	base := vec3(0.74, 0.76, 0.80)
	rough := 0.24
	metal := 0.0
	glow := vec3(0)
	r := length(p.xz)
	a := atan2(p.x, p.z)
	if m < 1.5 {
		// 白色陶瓷漆的箭身；罩尖、腰线用主色，尾段是碳纤维
		paint := smoothstep(0.0012, -0.0012, 0.775-p.y)
		paint = max(paint, smoothstep(0.0012, -0.0012, abs(p.y+0.02)-0.012))
		paint = max(paint, smoothstep(0.0012, -0.0012, abs(p.y+0.058)-0.0045))
		base = mix(base, Tint*0.80, paint)
		rough = mix(rough, 0.20, paint)
		tail := smoothstep(0.0012, -0.0012, p.y+0.50)
		weave := 0.5 + 0.5*sin((a*bodyR+p.y)*420)*sin((a*bodyR-p.y)*420)
		base = mix(base, vec3(0.030, 0.034, 0.042)*(0.8+0.5*weave), tail)
		rough = mix(rough, 0.30, tail)
		line := seam(p.y, 0.775) + seam(p.y, 0.335) + seam(p.y, 0.155) + seam(p.y, -0.175) + seam(p.y, -0.335) + seam(p.y, -0.50)
		side := abs(fract(a/(pi/3)+0.5) - 0.5) * (pi / 3) * r
		if p.y > -0.50 && p.y < 0.335 {
			line += smoothstep(0.0022, 0.0006, side) * 0.75
		}
		// 一圈细小的铆钉和一块检修口
		dots := length(vec2(abs(fract(a/(pi/24)+0.5)-0.5)*(pi/24)*r, min(abs(p.y-0.170), abs(p.y+0.350))))
		line += smoothstep(0.0030, 0.0016, dots) * 0.55
		hatch := max(abs(a-0.62)*bodyR-0.036, abs(p.y+0.255)-0.046)
		line += smoothstep(0.0022, 0.0006, abs(hatch)) * 0.8
		base *= 1 - 0.68*clamp(line, 0, 1)
		base *= 0.975 + 0.05*noise(vec3(a*9, p.y*26, 2))
		rough += 0.06 * noise(vec3(a*14, p.y*18, 7))
	} else if m < 2.5 {
		base = vec3(0.085, 0.092, 0.110)
		metal = 0.65
		rough = 0.27 + 0.05*noise(vec3(p.xz*60, p.y*14))
		tip := smoothstep(0.0015, -0.0015, 0.318-r)
		base = mix(base, Tint*0.85, tip)
		metal = mix(metal, 0, tip)
		base *= 1 - 0.7*smoothstep(0.0028, 0.0008, abs(r-0.318)) - 0.5*smoothstep(0.0024, 0.0006, abs(r-0.232))
	} else if m < 3.5 {
		base = vec3(0.42, 0.40, 0.39)
		metal = 1
		rough = 0.34
		heat := clamp((-0.82-p.y)/0.18, 0, 1)
		base = mix(base, vec3(0.50, 0.36, 0.30), heat*0.7)
		glow = vec3(1.0, 0.26, 0.06) * pow(heat, 1.6) * Power * 1.5
		glow += vec3(0.7, 0.85, 1.0) * smoothstep(bell(p.y), bell(p.y)-0.012, r) * Power * 1.6
	} else if m < 4.5 {
		base = vec3(0.80, 0.80, 0.82)
		metal = 1
		rough = 0.18
	} else {
		base = vec3(0.02, 0.05, 0.10)
		rough = 0.05
		glow = vec3(1.0, 0.66, 0.30) * (0.35 + 0.35*smoothstep(-0.05, 0.05, p.y-0.36))
	}

	h := normalize(l + v)
	nl := max(dot(n, l), 0)
	nv := max(dot(n, v), 0.02)
	nh := max(dot(n, h), 0)
	f0 := mix(vec3(0.045), base, metal)
	fr := f0 + (1-f0)*pow(1-max(dot(h, v), 0), 5)
	a2 := rough * rough * rough * rough
	den := nh*nh*(a2-1) + 1
	spec := fr * (a2 / (pi * den * den)) * 0.25 / max(0.06, nv*nl+0.05)
	sh := shadow(p+n*0.004, l)
	ao := occlusion(p, n)
	sun := vec3(1.0, 0.945, 0.86) * 3.05
	c := (base*(1-metal)/pi + spec) * sun * nl * sh

	// 地球从下面反上来的蓝光，和背光面的一点冷光
	c += base * (1 - metal*0.7) * vec3(0.09, 0.22, 0.50) * pow(0.5-0.5*dot(n, normalize(vec3(0.55, 0.80, 0.20))), 1.6) * ao * 1.05
	c += base * vec3(0.020, 0.026, 0.040) * ao

	// 尾焰照亮箭尾
	e := vec3(0, -1.12, 0) - p
	ed := length(e)
	c += base * vec3(1.0, 0.52, 0.20) * max(dot(n, e/ed), 0) / (0.05 + ed*ed*7) * Power * 0.62 * ao

	fe := f0 + (max(vec3(1-rough), f0)-f0)*pow(1-nv, 5)
	c += around(reflect(-v, n)) * fe * mix(1, 0.45, rough) * (0.35 + 0.65*ao) * mix(1.0, 1.25, metal)
	return c + glow
}

// ---- 尾焰 ----

func flame(p vec3) vec4 {
	s := -0.94 - p.y
	if s < 0 {
		return vec4(0)
	}
	long := 0.34 + 1.10*Power
	u := s / long
	if u > 1.3 {
		return vec4(0)
	}
	r := length(p.xz)
	wide := 0.082 + 0.150*pow(s, 0.85)*(0.55+0.55*Power)
	if r > wide*2.3 {
		return vec4(0)
	}
	// 湍流顺着气流往下跑，越往外、越往后越散
	flow := vec3(p.x*11, p.y*4.2+Time*10, p.z*11)
	swirl := noise(flow)*0.62 + noise(flow*2.3+vec3(4, Time*6, 1))*0.38 - 0.5
	d := r/wide + swirl*(0.25+1.15*smoothstep(0.05, 0.9, u))
	d = max(d, 0)
	fade := pow(max(0, 1-u/1.3), 1.7)
	soft := exp(-d*d*3.2) * fade
	core := exp(-pow(r/wide, 2)*15) * pow(max(0, 1-u*1.35), 1.4)
	// 马赫环：超音速气流里一节一节的亮斑，离喷口越远越淡
	gap := 0.098 + 0.040*Power
	k := s/gap - 0.35
	ring := pow(0.5+0.5*cos(k*2*pi), 7) * exp(-u*3.6) * exp(-pow(r/wide, 2)*10) * step(0.0, k+0.5)
	c := mix(vec3(1.0, 0.34, 0.07), vec3(0.52, 0.07, 0.02), smoothstep(0.08, 0.90, u)) * soft * 1.05
	c += vec3(0.12, 0.26, 0.85) * exp(-d*d*1.6) * exp(-u*9) * 0.35
	c += mix(vec3(0.55, 0.76, 1.0), vec3(1.0, 0.56, 0.20), smoothstep(0.02, 0.34, u)) * core * 2.3
	c += mix(vec3(0.80, 0.90, 1.0), vec3(1.0, 0.74, 0.42), smoothstep(0.05, 0.5, u)) * ring * 4.2
	return vec4(c*smoothstep(0, 0.10, s), soft)
}

// ---- 太空 ----

func stars(p vec2, layer float) vec3 {
	size := 0.085 + 0.05*layer
	q := p + vec2(layer*3.7, layer*1.9)
	q.y -= Climb * (0.022 + 0.014*layer)
	i := floor(q / size)
	s := hash(vec3(i, layer*13+5))
	if s > 0.30 {
		return vec3(0)
	}
	c := (i + vec2(0.15+0.7*hash1(s*91.7), 0.15+0.7*hash1(s*57.3))) * size
	d := q - c
	lum := pow(hash1(s*33.1), 5)
	r := 0.0007 + 0.0014*lum
	twinkle := 0.78 + 0.22*sin(Time*(1.1+2*hash1(s*7.7))+s*60)
	inside := abs(fract(q/size) - 0.5)
	k := smoothstep(r+0.0012, r*0.3, length(d)) + lum*0.30*exp(-length(d)*190)*smoothstep(0.5, 0.36, max(inside.x, inside.y))
	return mix(vec3(0.72, 0.82, 1.0), vec3(1.0, 0.86, 0.70), step(0.72, hash1(s*19.3))) * k * twinkle * (0.30 + 0.9*lum)
}

func space(p vec2) vec3 {
	c := mix(vec3(0.0030, 0.0050, 0.0120), vec3(0.0008, 0.0011, 0.0030), smoothstep(0.4, -0.5, p.y))
	// 淡淡一条银河，斜着穿过去
	b := dot(p-vec2(0.1, -0.14), normalize(vec2(0.42, 1))) + 0.04*(fbm(vec3(p*3, 1))-0.5)
	far := p + vec2(0, -Climb*0.008)
	dust := fbm(vec3(far*4.2, 4))
	fine := fbm(vec3(far*15+dust*3, 9))
	c += vec3(0.0105, 0.0135, 0.0250) * exp(-b*b*30) * smoothstep(0.38, 0.86, dust) * (0.35+1.3*fine)
	c += vec3(0.0110, 0.0060, 0.0045) * exp(-b*b*90) * smoothstep(0.45, 0.85, fine)
	c += stars(p, 0) + stars(p, 1) + stars(p, 2)

	// 地球：画面下方一道巨大的弧，太阳正从右边的地平线后面出来
	R := 2.05
	o := vec2(-0.50, 0.372+R+Climb*0.0045)
	d := length(p-o) - R
	n := normalize(p - o)
	dawn := vec2(0.40, -0.917) // 日出的方位
	face := clamp(dot(n, dawn), 0, 1)
	near := pow(face, 26)
	wide := pow(face, 5)
	h := max(d, 0)
	air := vec3(0.10, 0.34, 1.0)*(exp(-h*30)*0.55+exp(-h*110)*1.0)*(0.045+0.60*wide)
	air += vec3(1.0, 0.62, 0.30) * exp(-h*80) * near * 0.55
	air += vec3(1.0, 0.86, 0.66) * exp(-h*260) * pow(face, 170) * 4.5
	z := sqrt(max(0, R*R-dot(p-o, p-o)))
	g := vec3(p-o, z) / R
	turn := Time * 0.003
	q := vec3(g.x*cos(turn)-g.z*sin(turn), g.y, g.x*sin(turn)+g.z*cos(turn)) * 9
	swirl := fbm(q*0.9 + vec3(0, 0, 2))
	cloud := smoothstep(0.47, 0.80, fbm(q*vec3(1.5, 2.6, 1.5)+swirl*2.6))
	ground := mix(vec3(0.006, 0.030, 0.090), vec3(0.020, 0.048, 0.040), smoothstep(0.50, 0.58, fbm(q*0.5+vec3(5, 2, 8))))
	day := smoothstep(0.10, 0.95, dot(g, normalize(vec3(0.50, -0.86, -0.10))))
	ball := mix(ground*2.2, vec3(0.62, 0.70, 0.82), cloud*0.85) * day * day * 0.34
	lamp := pow(clamp(fbm(q*7)-0.52, 0, 1)*2.6, 3) * smoothstep(0.52, 0.64, fbm(q*0.5+vec3(5, 2, 8)))
	ball += vec3(1.0, 0.62, 0.28) * lamp * (1 - day) * (1 - cloud) * 0.9
	ball += (vec3(0.06, 0.24, 0.80)*(0.05+0.55*wide) + vec3(1.0, 0.56, 0.26)*near*0.35) * exp(d*22) * 0.75
	c = mix(c+air, ball, smoothstep(0.0012, -0.0012, d))
	return c
}

func tone(c vec3) vec3 {
	c = c * (2.51*c + 0.03) / (c*(2.43*c+0.59) + 0.14)
	return pow(clamp(c, 0, 1), vec3(1/2.2))
}

func Fragment(dst vec4, pos vec2) vec4 {
	sz := rectSize()
	p := (pos - sz*0.5) / sz.y // 高为 1，y 朝下
	px := 1 / (sz.y * pixelScale())

	shake := Power * 0.0016
	p += shake * vec2(noise(vec3(Time*31, 0, 1))-0.5, noise(vec3(Time*27, 5, 1))-0.5)

	c := space(p)

	// 相机绕着箭转，用长焦，透视不夸张
	yaw, pitch := Turn.x, Turn.y
	dist := 6.4
	zoom := 2.10 / (2 * dist * max(Seat.z, 0.05))
	at := vec3(0, 0.05, 0)
	p -= Seat.xy
	f := vec3(-sin(yaw)*cos(pitch), -sin(pitch), -cos(yaw)*cos(pitch))
	rt := vec3(cos(yaw), 0, -sin(yaw))
	up := cross(rt, f)
	ro := at - f*dist
	rd := normalize(f + (rt*p.x-up*p.y)*zoom*2)

	// 只在包住箭和尾焰的圆柱里走
	A := rd.x*rd.x + rd.z*rd.z
	B := ro.x*rd.x + ro.z*rd.z
	C := ro.x*ro.x + ro.z*ro.z
	hitT := 1e5
	bound := B*B - A*(C-0.40*0.40)
	if bound > 0 {
		t := (-B - sqrt(bound)) / A
		end := (-B + sqrt(bound)) / A
		near := 1e5
		tn := t
		m, mn := 0.0, 1.0
		wide := px * zoom * 2 * dist * 0.8
		for i := 0; i < 72; i++ {
			q := ro + rd*t
			h := field(q)
			if h.x < near {
				near = h.x
				tn = t
				mn = h.y
			}
			if h.x < 0.0006 {
				m = h.y
				hitT = t
				break
			}
			t += h.x
			if t > end {
				break
			}
		}
		cover := 1.0
		if m < 0.5 { // 擦边而过：按离表面多近补半透明，轮廓就没有锯齿
			cover = 1 - smoothstep(0, wide, near)
			hitT, m = mix(1e5, tn, step(0.5, cover)), mn
			t = tn
		}
		if cover > 0.01 {
			q := ro + rd*t
			c = mix(c, shade(q, normalAt(q), -rd, m), cover)
		}
	}

	// 尾焰是发光的气体，沿视线累加
	if Power > 0.01 {
		wide := 0.40
		bound = B*B - A*(C-wide*wide)
		if bound > 0 {
			t0 := (-B - sqrt(bound)) / A
			t1 := min((-B+sqrt(bound))/A, hitT)
			if t1 > t0 {
				st := (t1 - t0) / 30
				j := hash(vec3(dst.xy, fract(Time*7)*13))
				sum := vec3(0)
				for i := 0; i < 30; i++ {
					sum += flame(ro + rd*(t0+(float(i)+j)*st)).rgb
				}
				c += sum * st * 5.2
			}
		}
		// 喷口的辉光漫到周围
		mouth := vec2(dot(vec3(0, -1.04, 0)-ro, rt), -dot(vec3(0, -1.04, 0)-ro, up)) / (zoom * 2 * dist)
		g := length((p - mouth) * vec2(1, 0.72))
		c += vec3(1.0, 0.50, 0.20) * (0.034*exp(-g*7) + 0.13*exp(-g*21)) * Power
	}

	c *= 1 - 0.30*smoothstep(0.35, 0.95, length((pos/sz-0.5)*vec2(1.1, 1)))
	c = tone(c)
	c += (hash(vec3(dst.xy, 3)) - 0.5) / 255
	return vec4(c, 1)
}
`)

var (
	rocketTime  = rocketShader.Uniform("Time")
	rocketTurn  = rocketShader.Uniform("Turn")
	rocketSeat  = rocketShader.Uniform("Seat")
	rocketPower = rocketShader.Uniform("Power")
	rocketClimb = rocketShader.Uniform("Climb")
	rocketTint  = rocketShader.Uniform("Tint")
)
