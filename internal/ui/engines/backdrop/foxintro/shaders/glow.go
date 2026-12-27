// glow.go 提供背景光/玻璃光合图遍的源码；正式开场的底光与光晕取小狐狸自己的橙色，在三分之一分辨率里画，边缘天然柔和。
package shaders

const compBgGlowSource = `
var Style float
var Glow vec4
var Arc vec4
var ArcB vec4

// emberHue 是小狐狸自己的颜色：奶油、杏色、橙、珊瑚，u 从 0 到 1（线性光）。
func emberHue(u float) vec3 {
	x := clamp(u, 0.0, 1.0) * 3.0
	c := mix(vec3(1.000, 0.800, 0.540), vec3(1.000, 0.520, 0.210), clamp(x, 0.0, 1.0))
	c = mix(c, vec3(1.000, 0.300, 0.080), clamp(x-1.0, 0.0, 1.0))
	return mix(c, vec3(0.960, 0.210, 0.150), clamp(x-2.0, 0.0, 1.0))
}

// glow 画狐狸身后的光，像太阳刚从地平线升起来。Glow 依次为光心横坐标、光雾浓度、狐狸单位长度与浅色标记。
// 贴着底边最亮、是奶油色，往外往上依次化成杏色和橙；用两层慢慢飘的噪声推动高度与浓淡，越靠近狐狸越明显，到屏幕两侧就散尽。
func glow(up vec2) vec3 {
	q := vec2(up.x-Glow.x, up.y) / Res.y
	n1 := fb(vec2(q.x*0.050+Time*0.0040+0.13, q.y*0.060-Time*0.0070+0.41))
	n2 := fb(vec2(q.x*0.105-Time*0.0055+0.67, q.y*0.140-Time*0.0110+0.29))
	xx := q.x * q.x
	y := q.y * (1.45 - 0.90*n1)
	w := Sw
	m := Glow.y

	core := exp(-pow(y/(0.030+0.030*w), 1.35)) * exp(-xx*mix(16.0, 7.5, min(w, 1.0)))
	skirt := exp(-y/0.100) * exp(-xx*4.2) * (0.55 + 0.90*n2)
	veil := exp(-pow(length(vec2(q.x*0.78, q.y))/0.46, 2.0)) * smoothstep(0.10, 0.80, n2*0.62+n1*0.38) * m

	far := clamp(length(vec2(q.x*0.80, q.y))*1.55+(n2-0.5)*0.40, 0.0, 1.0)
	c := emberHue(0.05) * core * 0.95
	c += emberHue(0.20+far*0.50) * skirt * 0.42
	c += emberHue(0.15+far*0.60) * veil * 0.24
	return c * w
}

// halo 画一圈柔和的暖光晕，内侧奶油、外侧珊瑚，深浅随噪声起伏、两侧化进底光里。
// Arc 依次为圆心与半径、强度，ArcB 依次为带宽与拱顶相对两脚的亮度。
func halo(up vec2) vec3 {
	if Arc.w < 0.002 {
		return vec3(0.0)
	}
	d := up - Arc.xy
	r := length(d)
	u := (r - Arc.z) / ArcB.x
	if abs(u) > 4.0 {
		return vec3(0.0)
	}
	n := fb(vec2(d.x, d.y)/Res.y*0.085 + vec2(0.21, Time*0.006))
	u += (n - 0.5) * 0.45
	top := smoothstep(0.05, 0.95, d.y/max(r, 1.0))
	return emberHue(0.46+u*0.34) * exp(-u*u*0.62) * mix(1.0, ArcB.y, top) * (0.45 + 0.95*n) * Arc.w
}
`

// CompBgGl 是背景光与玻璃光合图遍的着色器源码。
const CompBgGl = compBgGlHeadSource + compBgGlowSource + compBgGlBodySource

const compBgGlHeadSource = `package main

var Mode float
var DstSize vec2
var Res vec2
var Rad float
var Time float
var Sw float

func nz3(p vec3) float {
	fp := fract(p)
	zf := fp.z*64.0 - 0.5
	z0 := floor(zf)
	wz := zf - z0
	zWrap := mod(z0, 64.0)
	g := floor((zWrap + 0.5) / 3.0)
	tx := mod(g, 8.0)
	ty := floor(g * 0.125)
	s := image0Sample(vec2(tx*66.0+1.0+fp.x*64.0, ty*66.0+1.0+fp.y*64.0))
	c := zWrap - g*3.0
	if c < 0.5 {
		return mix(s.r, s.g, wz)
	}
	if c < 1.5 {
		return mix(s.g, s.b, wz)
	}
	return mix(s.b, s.a, wz)
}

func fb(p vec2) float {
	return nz3(vec3(p, 0.37))*0.55 + nz3(vec3(p*2.1, 0.71))*0.30 + nz3(vec3(p*4.3, 0.13))*0.15
}

func swell(up vec2) vec3 {
	if Sw < 0.002 {
		return vec3(0.0)
	}
	q := vec2((up.x-Res.x*0.5)/Res.y, up.y/Res.y)
	n := fb(vec2(q.x*0.06+Time*0.006, Time*0.012))
	w := Sw
	h := 0.030 + 0.085*w*(0.7+0.5*n)
	a := exp(-q.y/h) * exp(-q.x*q.x*mix(14.0, 5.2, min(w, 1.0)))
	c := mix(vec3(1.0, 0.44, 0.22), vec3(1.2, 1.03, 0.84), a)*a*1.15 +
		vec3(1.0, 0.55, 0.34)*exp(-q.y/(h*3.2))*exp(-q.x*q.x*3.2)*0.16
	return c * w
}

func ign(p vec2) float {
	return fract(52.9829189*fract(dot(p, vec2(0.06711056, 0.00583715)))) - 0.5
}

func dither3(p vec2) vec3 {
	d := ign(floor(p)) / 255.0
	return vec3(d, -d, d)
}
`

const compBgGlBodySource = `
func Fragment(dst vec4, pos vec2) vec4 {
	u := vec2(pos.x, DstSize.y-pos.y) * Rad
	var c vec3
	if Mode < 1.5 {
		if Style > 0.5 {
			c = glow(u) + halo(u)
		} else {
			c = swell(u)
		}
	} else {
		base := mix(vec3(0.010, 0.012, 0.020), vec3(0.022, 0.027, 0.046), u.y/Res.y)
		c = base + swell(vec2(u.x, u.y*0.8))*0.20
	}
	e := sqrt(clamp(c/4.0, vec3(0.0), vec3(1.0)))
	e = clamp(e+dither3(dst.xy)*step(vec3(1e-5), e), vec3(0.0), vec3(1.0))
	return vec4(e, 1.0)
}
`
