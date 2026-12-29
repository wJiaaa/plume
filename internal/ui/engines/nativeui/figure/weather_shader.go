// weather_shader.go 用显卡逐像素画出天空：云按体积算厚薄与明暗，日月、雨雪、雾、风和闪电共用同一套光照。
// 只在有显卡加速时使用；没有时由 weather_sky.go 的矢量画法代替。
package figure

import (
	"math"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"

	"plume/internal/ui/tokens/theme"
)

// 坐标以画面中心为原点、画面高为 1；画面靠右放，宽度不够时整体缩小。
var skyShader = shader.MustCompile(`package main

var Time float
var Sky vec4  // 日 云 暗 夜
var Wet vec4  // 雨 雪 雾 风
var Bolt vec2 // 有没有闪电 此刻多亮
var Dark float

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

// 云的一团：与已有的团平滑地并在一起。
func lobe(d float, p, c vec3, r float) float {
	e := length((p-c)*vec3(1, 1.1, 1)) - r
	h := clamp(0.5+0.5*(d-e)/0.07, 0, 1)
	return mix(d, e, h) - 0.07*h*(1-h)
}

// 云的外形：前面一朵主云，云多时后面再出两朵；返回到表面的距离，里面为负。
func shape(p vec3) float {
	wet := max(Wet.x, Wet.y)
	q := (p - vec3(-0.10+0.015*sin(Time*0.4), mix(0.15, 0.07, wet), 0)) / mix(1.16, 1.04, wet)
	d := 10.0
	d = lobe(d, q, vec3(-0.47, -0.035, 0.02), 0.115)
	d = lobe(d, q, vec3(-0.28, -0.08, -0.05), 0.18)
	d = lobe(d, q, vec3(-0.03, -0.18, 0.03), 0.26)
	d = lobe(d, q, vec3(0.23, -0.10, -0.04), 0.19)
	d = lobe(d, q, vec3(0.44, -0.02, 0.04), 0.12)
	d = lobe(d, q, vec3(0.08, -0.01, -0.02), 0.13)
	d = max(d, q.y-0.075) + (1-smoothstep(0, 0.5, Sky.y))*0.42

	more := smoothstep(0.55, 1, Sky.y)
	if more > 0 {
		b := 10.0
		o := p - vec3(0.02*sin(Time*0.3+2), mix(0.06, 0, wet), 0)
		b = lobe(b, o, vec3(-0.80, -0.01, 0.40), 0.10)
		b = lobe(b, o, vec3(-0.62, -0.08, 0.44), 0.16)
		b = lobe(b, o, vec3(0.40, -0.13, 0.42), 0.17)
		b = lobe(b, o, vec3(0.57, -0.06, 0.44), 0.16)
		b = lobe(b, o, vec3(0.73, -0.02, 0.41), 0.12)
		b = max(b, o.y-0.08) + (1-more)*0.4
		d = min(d, b)
	}
	return d
}

// 某处有多浓；d 是该处到云表面的距离。
func density(p vec3, d float) float {
	n := fbm(p*5.0 + vec3(-Time*(0.05+0.35*Wet.w), Time*0.015, Time*0.045))
	return clamp((-d+(n-0.52)*0.30)*13, 0, 1)
}

// 朝光源方向的厚度，只用来算明暗，细节省去一半。
func veil(p vec3) float {
	d := shape(p)
	if d > 0.12 {
		return 0
	}
	p = p*5.0 + vec3(-Time*(0.05+0.35*Wet.w), Time*0.015, Time*0.045)
	n := 0.62*noise(p) + 0.38*noise(p*2.03+vec3(3.1, 1.7, 9.2))
	return clamp((-d+(n-0.52)*0.30)*13, 0, 1)
}

// 一层雨：斜着落下的细线，下端亮、上端淡。
func rain(p vec2, layer, amount float) float {
	p.x += p.y * 0.20
	size := vec2(0.034+0.012*layer, 0.46)
	col := floor(p.x / size.x)
	seed := hash(vec3(col, layer*17+3, 5))
	y := p.y/size.y - Time*(1.9+0.5*seed+0.35*layer) + seed*9
	row := floor(y)
	s := hash(vec3(col, row, layer*7+1))
	if s > amount {
		return 0
	}
	f := y - row
	x := abs(fract(p.x/size.x)-0.3-0.4*seed) * size.x
	long := 0.30 + 0.28*s
	tail := smoothstep(0, long, f) * smoothstep(long+0.03, long, f)
	return tail * smoothstep(0.0055+0.0012*layer, 0.0015, x)
}

// 一层雪：大小不一的雪花左右轻摆着落下，越靠后越小越慢。
func snow(p vec2, layer, amount float) float {
	size := 0.15 - 0.025*layer
	p.x += 0.035 * sin(Time*0.7+layer*2+p.y*4)
	p.y -= Time * (0.075 + 0.028*(3-layer))
	i := floor(p / size)
	s := hash(vec3(i, layer*11+2))
	if s > amount {
		return 0
	}
	c := vec2(0.25+0.5*fract(s*37.0), 0.25+0.5*fract(s*91.0))
	r := (0.019 - 0.0035*layer) * (0.7 + 0.5*fract(s*13.0))
	return smoothstep(r, r*0.35, length((fract(p/size)-c)*size))
}

// 雾：几层横着拉长的薄云，各自慢慢飘。
func fog(p vec2) float {
	v := 0.0
	for i := 0; i < 4; i++ {
		k := float(i)
		y := p.y - (-0.02 + 0.13*k)
		n := fbm(vec3(p.x*1.5+Time*(0.05+0.02*k)*(1-2*mod(k, 2))+k*7.3, y*5.5, k*3.1+Time*0.04))
		band := exp(-y * y * 190)
		v += (1 - v) * clamp(band*smoothstep(0.30, 0.72, n)*0.95, 0, 1)
	}
	return v * smoothstep(1.02, 0.55, abs(p.x)) * smoothstep(0.5, 0.42, p.y)
}

// 风：几条顺着气流的细带，一段段地飘过去，两头淡尽。
func wind(p vec2) float {
	v := 0.0
	for i := 0; i < 5; i++ {
		k := float(i)
		s := hash(vec3(k, 7, 2))
		y := p.y - (0.17 + 0.062*k) - 0.022*sin(p.x*(3.0+s)+k*1.9+Time*0.5)
		head := fract(Time*(0.16+0.07*s)+s*3.7)*3.0 - 1.4
		along := (p.x - head) / (0.42 + 0.25*s)
		v = max(v, smoothstep(0.0085, 0.002, abs(y))*smoothstep(-1, 0.2, along)*smoothstep(1, 0.75, along)*(0.55+0.45*s))
	}
	return v * smoothstep(1.0, 0.7, abs(p.x))
}

// 闪电：从云里劈下来的折线，越往下越细，带一根短岔；返回亮芯与光晕。
func bolt(p vec2) vec2 {
	if p.y < -0.02 || abs(p.x) > 0.4 {
		return vec2(0)
	}
	core, glow := 0.0, 0.0
	last := vec2(0.05, 0.02)
	for i := 1; i <= 7; i++ {
		k := float(i) / 7
		side := mod(float(i), 2)*2 - 1
		at := vec2(0.05-0.11*k+side*0.020+0.030*(hash(vec3(float(i), 3, 9))-0.5), mix(0.02, 0.45, k))
		ba := at - last
		t := clamp(dot(p-last, ba)/dot(ba, ba), 0, 1)
		d := length(p - last - ba*t)
		w := 0.0085 * (1 - 0.72*(k-(1-t)/7))
		core = max(core, smoothstep(w, w*0.45, d))
		glow = max(glow, exp(-d*24)*(1-0.5*k))
		if i == 4 {
			bb := vec2(0.075, 0.11)
			t = clamp(dot(p-at, bb)/dot(bb, bb), 0, 1)
			d = length(p - at - bb*t)
			w = 0.0050 * (1 - 0.7*t)
			core = max(core, smoothstep(w, w*0.4, d)*0.85)
			glow = max(glow, exp(-d*34)*0.5*(1-t))
		}
		last = at
	}
	return vec2(core, glow*smoothstep(0.5, 0.40, p.y))
}

func Fragment(dst vec4, pos vec2) vec4 {
	sz := rectSize()
	unit := min(sz.x/2.1, sz.y)
	p := (pos - vec2(sz.x-1.05*unit, sz.y*0.5)) / unit
	night := Sky.w
	gone := smoothstep(0, 0.5, Sky.y)

	col := vec3(0)
	alpha := 0.0

	// 日月：云多时退到云后面的右上方
	orb := mix(vec2(0.22, 0.0), vec2(0.40, -0.12), gone)
	size := mix(0.215, 0.175, gone)
	sd := length(p - orb)
	n := (p - orb) / size
	reach := 0.49 - abs(orb.y) - size // 光晕在碰到上下边缘之前淡尽，看不出画面有边
	if Sky.x > 0.01 {
		sun := Sky.x * (1 - night)
		if sun > 0.01 {
			away := max(sd-size, 0)
			glow := sun * (0.44*exp(-away*9) + 0.34*exp(-away*3)) * smoothstep(reach, 0, away)
			col = vec3(1.0, 0.77, 0.36) * glow
			alpha = glow
			disc := sun * smoothstep(size+0.004, size-0.004, sd)
			fire := fbm(vec3(n*2.2, Time*0.10))
			up := clamp(0.5-0.5*dot(n, normalize(vec2(-0.5, 0.85)))*0.9, 0, 1)
			face := mix(vec3(1.0, 0.68, 0.16), vec3(1.0, 0.93, 0.60), smoothstep(0.05, 0.92, up+(fire-0.5)*0.22))
			face = mix(face, vec3(1.0, 0.86, 0.48), smoothstep(0.78, 1.0, length(n))*0.6)
			col = mix(col, face, disc)
			alpha = mix(alpha, 1, disc)
		}
		moon := Sky.x * night
		if moon > 0.01 {
			away := max(sd-size*0.92, 0)
			glow := moon * (0.24*exp(-away*9) + 0.24*exp(-away*3)) * smoothstep(reach, 0, away)
			halo := mix(vec3(0.66, 0.70, 0.96), vec3(0.72, 0.78, 1.0), Dark)
			col = col*(1-glow) + halo*glow
			alpha = alpha + glow*(1-alpha)
			m := n / 0.92
			rr := dot(m, m)
			if rr < 1.06 {
				nz := sqrt(max(0, 1-rr))
				ball := vec3(m, nz)
				bump := fbm(ball*2.6+vec3(4, 1, 7))
				sea := smoothstep(0.50, 0.62, fbm(ball*1.7+vec3(1, 9, 3)))
				lit := clamp(dot(normalize(ball+vec3(bump-0.5, bump*0.6-0.3, 0)*0.35), normalize(vec3(-0.55, -0.50, 0.66))), 0, 1)
				face := mix(vec3(0.99, 0.95, 0.84), vec3(0.84, 0.80, 0.76), sea*0.75)
				face *= mix(vec3(0.52, 0.55, 0.74), vec3(1.0), smoothstep(0.0, 0.75, lit))
				disc := moon * smoothstep(size*0.92+0.004, size*0.92-0.004, sd)
				col = mix(col, face, disc)
				alpha = mix(alpha, 1, disc)
			}
		}
	}

	// 星星：只在夜里，避开月亮
	if night > 0.01 {
		cell := floor(p / 0.21)
		s := hash(vec3(cell, 3))
		if s < 0.42 {
			c := (cell + vec2(0.2+0.6*fract(s*57.0), 0.2+0.6*fract(s*131.0))) * 0.21
			d := length(p - c)
			twinkle := 0.55 + 0.45*sin(Time*(0.8+1.6*fract(s*77.0))+s*40)
			r := 0.0045 + 0.0045*fract(s*23.0)
			star := (smoothstep(r, r*0.3, d) + 0.22*exp(-d*70)) * twinkle * night
			star *= smoothstep(size+0.05, size+0.16, length(c-orb)*max(Sky.x, 0.001)+(1-Sky.x)) * smoothstep(1.02, 0.8, abs(p.x)) * (1 - 0.6*max(Wet.x, Sky.z))
			tint := mix(vec3(0.55, 0.60, 0.90), vec3(0.95, 0.96, 1.0), Dark)
			star = clamp(star, 0, 1)
			col = col*(1-star) + tint*star
			alpha = alpha + star*(1-alpha)
		}
	}

	// 雨雪从云底落下，先画，云盖在上面；换天气时等云成形了才落
	fallen := smoothstep(0.02, 0.10, p.y) * smoothstep(0.5, 0.36, p.y) * smoothstep(0.86, 0.60, abs(p.x+0.06)) * smoothstep(0.38, 0.75, Sky.y)
	if Wet.x > 0.01 && fallen > 0 {
		a := (rain(p, 0, Wet.x)*0.95 + rain(p+vec2(0.4, 0.2), 1, Wet.x)*0.6 + rain(p+vec2(0.9, 0.7), 2, Wet.x)*0.38) * fallen
		a = clamp(a, 0, 1)
		tint := mix(vec3(0.27, 0.52, 0.90), vec3(0.62, 0.80, 1.0), Dark)
		col = col*(1-a) + tint*a
		alpha = alpha + a*(1-alpha)
	}
	if Wet.y > 0.01 && fallen > 0 {
		a := (snow(p, 0, Wet.y*0.75) + snow(p+vec2(0.31, 0.17), 1, Wet.y*0.75)*0.8 + snow(p+vec2(0.73, 0.41), 2, Wet.y*0.75)*0.6) * fallen
		a = clamp(a, 0, 1)
		tint := mix(vec3(0.60, 0.74, 0.94), vec3(0.94, 0.97, 1.0), Dark)
		col = col*(1-a) + tint*a
		alpha = alpha + a*(1-alpha)
	}

	if Bolt.x > 0.01 {
		b := bolt(p)
		glow := clamp(b.y*0.6*Bolt.y, 0, 1) * Bolt.x
		col = col*(1-glow) + vec3(1.0, 0.82, 0.40)*glow
		alpha = alpha + glow*(1-alpha)
		core := b.x * clamp(0.35+Bolt.y, 0, 1) * Bolt.x // 不闪时留一道淡淡的轮廓，静止画面也认得出是雷雨
		col = mix(col, mix(vec3(1.0, 0.72, 0.18), vec3(1.0, 0.95, 0.76), Bolt.y*mix(0.35, 1, Dark)), core)
		alpha = mix(alpha, 1, core)
	}

	// 云：沿视线一步步穿过去，按厚度累积明暗
	light := normalize(vec3(0.55, -0.70, -0.46))
	flashAt := vec3(0.02, 0.02, 0.0)
	front := vec3(0)
	cover := 0.0
	if Sky.y > 0.01 && p.y < 0.34 {
		z := -0.36 + 0.03*hash(vec3(dst.xy, 1))
		for i := 0; i < 34; i++ {
			if z > 0.66 || cover > 0.985 {
				break
			}
			q := vec3(p, z)
			d := shape(q)
			if d > 0.16 {
				z += max(d-0.14, 0.03)
				continue
			}
			den := density(q, d)
			if den > 0.01 {
				sh := veil(q+light*0.07)*1.8 + veil(q+light*0.20)*2.7
				lit := exp(-sh * 0.62)
				up := clamp((0.22-q.y)*1.8, 0, 1)
				// 浅色页面上受光面带一点天蓝，不然白云会融进白底
				bright := mix(vec3(0.91, 0.955, 1.0), vec3(1.0, 0.99, 0.97), Dark)
				low := mix(vec3(0.42, 0.54, 0.76), vec3(0.47, 0.57, 0.76), Dark)
				high := mix(vec3(0.66, 0.78, 0.96), vec3(0.76, 0.85, 0.98), Dark)
				shade := mix(low, high, up)
				c := mix(shade, bright, lit)
				near := exp(-length(p-orb)*4.2) * Sky.x * (1 - night)
				c = mix(c, vec3(1.0, 0.86, 0.58), near*lit*0.8)
				c *= mix(vec3(1), vec3(0.50, 0.54, 0.62), Sky.z*0.9)
				moonlit := mix(vec3(0.70, 0.75, 0.92), vec3(0.80, 0.84, 0.97), Dark)
				dusk := mix(mix(vec3(0.27, 0.32, 0.52), vec3(0.42, 0.48, 0.70), up), moonlit, lit*0.9)
				dusk += exp(-length(p-orb)*4.2) * Sky.x * lit * vec3(0.16, 0.15, 0.10)
				c = mix(c, dusk*mix(1, 0.72, Sky.z), night)
				c += Bolt.x * (0.12 + Bolt.y) * vec3(1.0, 0.90, 0.66) * exp(-length(q-flashAt)*5.0)
				far := smoothstep(0.15, 0.5, q.z) * 0.35 * (1 - Sky.z*0.7)
				haze := mix(mix(vec3(0.80, 0.88, 0.98), vec3(0.62, 0.70, 0.84), Dark), vec3(0.42, 0.47, 0.66), night)
				c = mix(c, haze, far)
				a := den * 0.5
				front += (1 - cover) * a * c
				cover += (1 - cover) * a
			}
			z += 0.03
		}
		col = col*(1-cover) + front
		alpha = alpha*(1-cover) + cover
	}
	if Wet.z > 0.01 {
		a := fog(p) * Wet.z * 0.86
		tint := mix(mix(vec3(0.74, 0.81, 0.90), vec3(0.70, 0.76, 0.86), Dark), vec3(0.50, 0.55, 0.72), night)
		col = col*(1-a) + tint*a
		alpha = alpha + a*(1-alpha)
	}
	if Wet.w > 0.01 {
		a := wind(p) * Wet.w * 0.8
		tint := mix(vec3(0.47, 0.62, 0.82), vec3(0.78, 0.86, 0.97), Dark)
		col = col*(1-a) + tint*a
		alpha = alpha + a*(1-alpha)
	}
	return vec4(clamp(col, vec3(0), vec3(alpha)), alpha)
}
`)

var (
	skyTime = skyShader.Uniform("Time")
	skyBody = skyShader.Uniform("Sky")
	skyWet  = skyShader.Uniform("Wet")
	skyBolt = skyShader.Uniform("Bolt")
	skyDark = skyShader.Uniform("Dark")
)

const skyMaxScale = float32(2) // 每个逻辑像素最多算两格宽，更高的屏也看不出差别

// skyCanvas 保存画好的一帧。页面滚动时只贴图，不重新计算。
type skyCanvas struct {
	canvas *ui.Canvas
	values *shader.Values
}

func (k *skyCanvas) paint(p *ui.Painter, pal theme.Palette, r ui.Rect, mix skyMix, clock float64) {
	scale := min(skyMaxScale, max(1, p.Scale()))
	w, h := int(math.Ceil(float64(r.W*scale))), int(math.Ceil(float64(r.H*scale)))
	if w <= 0 || h <= 0 {
		return
	}
	if k.values == nil {
		k.values = skyShader.NewValues()
	}
	if k.canvas != nil {
		if cw, ch := k.canvas.Size(); cw != w || ch != h {
			k.canvas = nil
		}
	}
	if k.canvas == nil {
		k.canvas = ui.NewCanvas(w, h)
	}
	part := func(i int) float32 { return float32(mix[i]) }
	k.values.Float(skyTime, float32(clock)).
		Vec4(skyBody, part(partSun), part(partCloud), part(partDark), part(partNight)).
		Vec4(skyWet, part(partRain), part(partSnow), part(partFog), part(partWind)).
		Vec2(skyBolt, part(partBolt), float32(boltFlash(clock))).
		Float(skyDark, pal.DarkMix)
	k.canvas.Draw(p, func(cp *ui.Painter) {
		skyShader.Draw(cp, ui.Rect{W: float32(w), H: float32(h)}, shader.Options{Values: k.values})
	})
	p.Image(k.canvas.Bitmap(), r, ui.FillBox)
}
