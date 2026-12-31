// hole_shader.go 用显卡画黑洞：逐像素倒追光线在引力场里的弯曲路径，得到视界、光子环、吸积盘和被拉弯的星空。
package space

import "github.com/egoist/mygo/ui/shader"

var holeShader = shader.MustCompile(`package main

// 黑洞：逐像素倒着追一条光线，看它从哪里来。
//
// 单位里光速为 1，Mass 就是史瓦西半径 rs。光子绕史瓦西黑洞的轨道满足 u'' + u = (3/2)·rs·u²（u = 1/r，
// 对方位角求导），写成直角坐标就是加速度 a = -(3/2)·rs·h²·x/r⁵，h = x×v 沿途不变；这里按这个加速度一步步积分。
// 由它自然得到：阴影边缘在瞄准距离 (3√3/2)·rs；盘的内缘取最内稳定圆轨道 3rs；盘后方的光绕过黑洞，
// 在上下各成一道弧。盘面亮度和颜色乘以频率比 g = √(1-1.5rs/r) / (1-Ω·λ)，Ω = √(rs/2r³)：
// 前一项是引力红移，后一项是多普勒，所以朝我们转来的一侧更亮更白，另一侧更暗更红。

var Time float // 秒；0 时也是完整的画面
var Turn vec2  // 绕竖轴转的角度、俯仰角，弧度；俯仰夹在 ±1.45，推荐默认 (0.4, 0.17)
var Near float // 镜头远近，1 为默认，越大越近
var Mass float // 黑洞质量，1 为默认，0.5–2：视界、光子环、盘内缘和弯曲程度一起变

const Pi = 3.14159265
const Lens = 0.66 // 视野：画面高度对应的正切

func hash(p vec3) float {
	q := fract(p * 0.1031)
	q += dot(q, q.zyx+31.32)
	return fract((q.x + q.y) * q.z)
}

func noise(p vec3) float {
	i := floor(p)
	f := p - i
	f = f * f * f * (f*(f*6-15) + 10)
	a := mix(mix(hash(i), hash(i+vec3(1, 0, 0)), f.x), mix(hash(i+vec3(0, 1, 0)), hash(i+vec3(1, 1, 0)), f.x), f.y)
	b := mix(mix(hash(i+vec3(0, 0, 1)), hash(i+vec3(1, 0, 1)), f.x), mix(hash(i+vec3(0, 1, 1)), hash(i+vec3(1, 1, 1)), f.x), f.y)
	return mix(a, b, f.z)
}

func spin(v vec2, a float) vec2 {
	c, s := cos(a), sin(a)
	return vec2(v.x*c-v.y*s, v.x*s+v.y*c)
}

// 盘里的气体被拉成一圈圈细丝；foot 是一个像素在盘上盖住多宽，比它还细的花纹直接收成平均值。
func threads(c vec2, r, seed, foot float) float {
	v, sum := 0.0, 0.0
	along, across, amp := 1.3, 1.7, 1.0
	for i := 0; i < 5; i++ {
		keep := smoothstep(0.52, 0.14, across*foot)
		if keep > 0 {
			q := spin(c, float(i)*1.7+seed) * along
			n := noise(vec3(q+seed*3.1, r*across+seed*7.7))
			if i > 1 {
				n = 1 - abs(2*n-1)
				n = n*n*1.5 - 0.08
			}
			v += (n - 0.5) * amp * keep
		}
		sum += amp
		along *= 1.75
		across *= 2.35
		amp *= 0.72
	}
	return v / sum * 1.9
}

// 盘在半径 r、方位 c 处有多浓。按开普勒角速度转，内快外慢；两层花纹此消彼长，永远不会越缠越紧。
func gas(c vec2, r, foot float) float {
	omega := 0.80 * pow(3/r, 1.5)
	span := 14.0
	t := Time/span + 0.31
	pa, pb := fract(t), fract(t+0.5)
	wa, wb := 0.5-0.5*cos(2*Pi*pa), 0.5-0.5*cos(2*Pi*pb)
	a := threads(spin(c, -omega*(pa*span+5)), r, 1+mod(floor(t), 17)*0.37, foot)
	b := threads(spin(c, -omega*(pb*span+5)), r, 9+mod(floor(t+0.5), 17)*0.41, foot)
	return clamp(0.5+(a*wa+b*wb)/sqrt(wa*wa+wb*wb), 0, 1.3)
}

// 冷到热：暗红、橙金、暖白、微微发蓝的白。
func heat(x float) vec3 {
	c := mix(vec3(0.20, 0.012, 0.003), vec3(1.0, 0.20, 0.028), smoothstep(0.12, 0.62, x))
	c = mix(c, vec3(1.0, 0.52, 0.13), smoothstep(0.48, 0.86, x))
	c = mix(c, vec3(1.0, 0.84, 0.60), smoothstep(0.82, 1.22, x))
	return mix(c, vec3(0.86, 0.93, 1.0), smoothstep(1.20, 1.75, x))
}

// 星点落在方向球的格子里；px 是一个像素此刻盖住多大的角度，被透镜挤小的星只变暗、不闪。
func stars(d vec3, px float) vec3 {
	col := vec3(0)
	for k := 0; k < 3; k++ {
		n := 11.0 + 13*float(k)
		p := d * n
		i := floor(p)
		s := hash(i + float(k)*19)
		if s < 0.17-0.035*float(k) {
			c := i + 0.25 + 0.5*vec3(hash(i+3.1), hash(i+7.7), hash(i+13.3))
			dir := normalize(c)
			q := dir*n - i // 离格子边近的星按比例变暗，不会被边界切掉半颗
			room := min(min(min(q.x, 1-q.x), min(q.y, 1-q.y)), min(q.z, 1-q.z))
			away := length(d - dir)
			big := (0.0011 + 0.0017*pow(fract(s*97), 6)) * (1 - 0.18*float(k))
			r := max(big, px*0.75)
			b := (0.35 + 2.4*pow(fract(s*53), 5)) * big * big / (r * r)
			tint := mix(vec3(0.72, 0.84, 1.0), vec3(1.0, 0.86, 0.70), smoothstep(0.55, 0.95, fract(s*31)))
			col += tint * b * smoothstep(0.04, 0.18, room) * smoothstep(room/n, room*0.35/n, away) * (exp(-away*away/(r*r)*1.2) + 0.035*b*exp(-away/(r*2.4)))
		}
	}
	return col
}

func sky(d vec3) vec3 {
	n := noise(d*2.3+4)*0.55 + noise(d*5.1+9)*0.28 + noise(d*11.3+2)*0.17
	band := exp(-pow(dot(d, normalize(vec3(0.35, 0.80, 0.42))), 2) * 7)
	dust := smoothstep(0.35, 0.75, n)
	return vec3(0.0005, 0.0009, 0.0018) + vec3(0.0016, 0.0032, 0.0068)*dust*(0.15+1.5*band)
}

// 弱场里没有逐步积分的那一段路，光偏了多少（史瓦西偏折公式沿直线的定积分，全程为 2rs/b）。
func outer(b, s float) float {
	k := s / sqrt(s*s+b*b)
	return 2.0/3 - (k - k*k*k/3)
}

// 把方向 d 朝 toward 那一侧转 a。
func aim(d, toward vec3, a float) vec3 {
	side := toward - d*dot(toward, d)
	l := length(side)
	if l < 1e-5 {
		return d
	}
	return d*cos(a) + side/l*sin(a)
}

// 追一条光线：返回沿途积累的光、还剩多少能透到背后，以及最后射向星空的方向。
func trace(uv vec2, px float) (vec4, vec3) {
	pitch := clamp(Turn.y, -1.45, 1.45)
	if abs(pitch) < 0.03 { // 正侧着看时盘薄得消失，留一条线
		if pitch < 0 {
			pitch = -0.03
		} else {
			pitch = 0.03
		}
	}
	cy, sy, cp, sp := cos(Turn.x), sin(Turn.x), cos(pitch), sin(pitch)
	far := 30.0 / max(Near, 0.2)
	back := vec3(sy*cp, sp, cy*cp)
	right := vec3(cy, 0, -sy)
	up := cross(back, right)
	ro := back * far
	rd := normalize(right*uv.x*Lens + up*uv.y*Lens - back)

	rs := Mass
	in := 3 * rs
	out := max(11.5, in*2.1)
	edge := out + 2.5
	near := -dot(ro, rd)
	b2 := dot(ro, ro) - near*near
	b := sqrt(b2)
	light := vec3(0)
	left := 1.0

	if b2 > edge*edge {
		a := 1.5 * rs / b * (4.0/3 - outer(b, near))
		return vec4(0, 0, 0, 1), aim(rd, -(ro + rd*near), a)
	}
	half := sqrt(edge*edge - b2)
	p := ro + rd*(near-half)
	v := aim(rd, -p, 1.5*rs/b*(outer(b, half)-outer(b, near)))
	h := cross(p, v)
	h2 := dot(h, h)
	pull := -1.5 * rs * h2
	r := edge
	acc := p * pull / (r * r * r * r * r)
	fell := false

	// 紧挨着的另一条光线（离黑洞再远一个像素）跟这一条差多少；它走到盘上散开多宽，花纹就柔化多少
	e := normalize(ro + rd*near + right*1e-5)
	ea := px * Lens
	xi, eta := e*ea*(near-half), e*ea
	grow := pull * 2 * ea * near / b
	side := normalize(h)
	seen := 0
	calm := 1.0 // 走到离黑洞最近处时还剩多少光能透过去
	low := edge
	haze := smoothstep(3.0*rs, 5.2*rs, b)

	for i := 0; i < 80; i++ {
		dt := clamp(0.115*r, 0.05*rs, 0.95)
		q := p + v*dt + acc*(0.5*dt*dt)
		rq := length(q)
		r5 := r * r * r * r * r
		bend := (xi*pull+p*grow)/r5 - p*(5*pull*dot(p, xi)/(r5*r*r))
		if p.y*q.y < 0 && seen < 2 {
			// 穿过盘面：在这一步的抛物线上找交点
			t := dt * p.y / (p.y - q.y)
			t -= (p.y + v.y*t + 0.5*acc.y*t*t) / (v.y + acc.y*t)
			x := p + v*t + acc*(0.5*t*t)
			w := v + acc*t
			rr := length(x.xz)
			seen++
			if rr > in*0.90 && rr < out {
				c := x.xz / rr
				wy := w.y + 0.02*sign(w.y)
				slope := abs(w.y) / length(w)
				gap := xi + eta*t
				gap -= w * (gap.y / wy)
				broad := side*ea*(near-half+float(i)*0.6) // 横着的那个方向几乎不受弯曲影响
				broad -= w * (broad.y / wy)
				foot := abs(dot(gap.xz, c)) + 0.6*abs(dot(broad.xz, c))
				n := gas(c, rr*3/in, foot*3/in)
				u := in / rr
				soft := foot * 0.35
				body := smoothstep(in*0.96-soft, in*1.14+soft, rr) * smoothstep(out+soft, out*0.50-soft, rr)
				thick := body * smoothstep(0.12, 0.95, n+0.22*body) * (0.25 + 2.2*n*n)
				// 引力红移与多普勒合在一起的频率比（史瓦西圆轨道）
				om := sqrt(0.5 * rs / (rr * rr * rr))
				g := sqrt(max(0.0, 1-1.5*rs/rr)) / (1 + om*h.y)
				flux := pow(u, 2.2) * (1 - 0.66*sqrt(u))
				glow := heat(1.46 * pow(3/in, 0.30) * pow(u, 0.70) * pow(g, 1.75) * (0.52 + 0.80*n))
				cover := 1 - exp(-thick*0.9/max(slope, 0.10))
				light += left * cover * glow * flux * 20 * pow(3/in, 0.7) * pow(g, 3.0) * (0.08 + 2.0*n*n)
				left *= 1 - cover*0.97
			}
		}
		if rq < low {
			low, calm = rq, left
		}
		// 盘面上下一层稀薄的热气，给亮处一圈柔光
		hot := exp(-abs(q.y)*5.5/rq) * pow(in/max(rq, in), 1.8) * smoothstep(out, in, rq)
		light += left * haze * vec3(1.0, 0.36, 0.09) * hot * dt * 0.030 * pow(1-0.5*clamp(h.y/b, -1, 1), 2)
		if rq < rs*1.02 {
			fell = true
			break
		}
		if rq > edge && dot(q, v) > 0 {
			p = q
			break
		}
		nxt := q * pull / (rq * rq * rq * rq * rq)
		v += (acc + nxt) * (0.5 * dt)
		xi += eta*dt + bend*(0.5*dt*dt)
		eta += bend * dt
		p, acc, r = q, nxt, rq
		if left < 0.015 {
			break
		}
	}
	// 光子环：绕了一圈以上才逃出来的光，全挤在临界瞄准距离 (3√3/2)rs 外侧一根细线里
	bc := 2.598 * rs
	line := (b - bc*1.004) / max(ea*far*0.75, 0.010*rs)
	light += calm * vec3(1.0, 0.72, 0.44) * exp(-line*line) * 1.1 * pow(1-0.5*clamp(h.y/b, -1, 1), 2.6)
	if fell {
		left = 0
	}
	v = normalize(v)
	return vec4(light, left), aim(v, -p, 1.5*rs/b*outer(b, half))
}

func Fragment(dst vec4, pos vec2) vec4 {
	sz := rectSize()
	px := 1 / (sz.y * pixelScale())
	uv := (pos - sz*0.5) / sz.y
	uv = spin(vec2(uv.x, -uv.y), 0.16)
	got, d := trace(uv, px)
	wide := clamp(length(dfdx(d))+length(dfdy(d)), px*0.6, 0.2)
	col := got.rgb + got.a*(stars(d, wide*0.5)+sky(d))
	// 压亮部时保住颜色，只有最亮处才慢慢发白
	l := max(max(col.r, col.g), max(col.b, 1e-4))
	m := 1 - exp(-l*1.25)
	col = mix(col/l*m, vec3(m), 0.62*smoothstep(1.0, 5.0, l))
	col = pow(clamp(col, 0, 1), vec3(1/2.2))
	return vec4(col, 1)
}
`)

var (
	holeTime = holeShader.Uniform("Time")
	holeTurn = holeShader.Uniform("Turn")
	holeNear = holeShader.Uniform("Near")
	holeMass = holeShader.Uniform("Mass")
)
