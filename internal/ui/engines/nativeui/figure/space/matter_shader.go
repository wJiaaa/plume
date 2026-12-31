// matter_shader.go 用显卡画球和棒：分子、晶格、行星与向量共用，逐像素解析求交，按摄影棚灯光着色并带接触影子。
package space

import "github.com/egoist/mygo/ui/shader"

var matterShader = shader.MustCompile(`package main

// 球和棒的三维画面：分子、晶格、行星、向量都用它。球与棒逐像素解析求交，不走步进；
// 光照是一间摄影棚：左前上方一块方形柔光箱、右侧一根灯条、背后一道轮廓光。
// 坐标约在 [-1,1]，x 向右、y 向上、z 朝向看的人；输出预乘透明度，底下的页面透得出来。

var Time float
var Turn vec2  // 绕竖轴转多少、低头多少，弧度
var Near float // 1 为默认远近
var Count vec2 // 球数 棒数
var Dark float // 0 浅色页面 1 深色页面

var Balls [48]vec4  // x y z 半径；半径为 0 的球只当棒的端点，不画
var Paint [48]vec4  // 颜色（屏幕色值）与强调：1 点亮，0 平常，-1 淡成磨砂
var Sticks [96]vec4 // 两端是第几个球、半径、几重键；0 是箭头，尖在后一端
var Sides [32]vec4  // 前 32 根棒的多重键朝哪边并排；不给就自己挑一个

const far = 1000.0

func linear(c vec3) vec3 { return pow(max(c, vec3(0)), vec3(2.2)) }

// 从画面方向转回物体自己的方向。
func inward(v vec3) vec3 {
	cp, sp := cos(Turn.y), sin(Turn.y)
	v = vec3(v.x, cp*v.y+sp*v.z, -sp*v.y+cp*v.z)
	cy, sy := cos(Turn.x), sin(Turn.x)
	return vec3(cy*v.x-sy*v.z, v.y, sy*v.x+cy*v.z)
}

func outward(v vec3) vec3 {
	cy, sy := cos(Turn.x), sin(Turn.x)
	v = vec3(cy*v.x+sy*v.z, v.y, -sy*v.x+cy*v.z)
	cp, sp := cos(Turn.y), sin(Turn.y)
	return vec3(v.x, cp*v.y-sp*v.z, sp*v.y+cp*v.z)
}

// 一块方形灯在某个方向看过去有多亮；soft 越大边越糊。
func lamp(d, at, across vec3, w, h, soft float) float {
	z := dot(d, at)
	if z <= 0.05 {
		return 0
	}
	up := cross(at, across)
	q := abs(vec2(dot(d, across), dot(d, up)) / z)
	return smoothstep(w+soft, w-soft, q.x) * smoothstep(h+soft, h-soft, q.y)
}

// 摄影棚：某个方向上反射到什么。浅色页面四周放黑旗，白球的边才压得住；深色页面靠灯条勾边。
func studio(d vec3, soft float) vec3 {
	up := smoothstep(-0.6, 0.9, d.y)
	day := mix(vec3(0.50, 0.53, 0.60), vec3(1.02, 1.03, 1.06), up)
	day *= mix(1, 0.16, smoothstep(0.15+soft, -0.55, d.z))
	night := mix(vec3(0.030, 0.034, 0.050), vec3(0.15, 0.17, 0.23), up)
	c := mix(day, night, Dark)
	c += vec3(1.0, 0.985, 0.96) * 7.0 * lamp(d, vec3(-0.557, 0.650, 0.517), vec3(0.681, 0, 0.732), 0.44, 0.34, 0.05+soft)
	c += mix(vec3(0.9, 0.95, 1.0)*1.5, vec3(0.62, 0.76, 1.0)*3.2, Dark) * lamp(d, vec3(0.905, 0.176, 0.387), vec3(-0.393, 0, 0.919), 0.13, 1.25, 0.05+soft)
	c += mix(vec3(0.75), vec3(0.75, 0.82, 1.0)*2.0, Dark) * lamp(d, vec3(-0.80, 0.10, -0.592), vec3(0.595, 0, -0.804), 0.30, 1.1, 0.10+soft)
	return c
}

func ends(j int) (a, b vec4) {
	s := Sticks[j]
	return Balls[int(s.x+0.5)], Balls[int(s.y+0.5)]
}

// 箭头的圆锥：底面圆心、半径与高。
func tip(j int, a, b vec4) (foot vec3, r, long float) {
	r = Sticks[j].z * 2.7
	long = min(r*2.5, distance(a.xyz, b.xyz)*0.6)
	return b.xyz + normalize(a.xyz-b.xyz)*long, r, long
}

// 视线碰到圆锥的地方：t、盖住这个像素多少；3 是锥面、4 是底面。
func cone(ro, rd vec3, foot, axis vec3, r, long, px float) (t, in float, side int) {
	o := ro - foot
	oy, dy := dot(o, axis), dot(rd, axis)
	if dy > 1e-4 {
		t = -oy / dy
		u := o + rd*t
		d := length(u)
		// 圆盘斜着看是椭圆，各个方向上一个像素跨过的距离不同
		slant := dot(u, rd-axis*dy) / (max(d, 1e-5) * sqrt(max(1-dy*dy, 1e-5)))
		in = clamp((r-d)/(px*sqrt(1+slant*slant*(1/(dy*dy)-1)))+0.5, 0, 1)
		if in > 0.999 {
			return t, 1, 4
		}
	}
	// 半径随高度收到零：x² + z² = (k·(long - y))²
	k := r / long
	e := long - oy
	op, dp := o-axis*oy, rd-axis*dy
	qa := dot(dp, dp) - k*k*dy*dy
	qb := dot(op, dp) + k*k*e*dy
	qc := dot(op, op) - k*k*e*e
	disc := qb*qb - qa*qc
	t2 := -qb / qa
	rim := k * abs(e-dy*t2)
	d := length(op + dp*t2)
	soft := clamp((rim-d)/px+0.5, 0, 1)
	if qa > 0 && soft > 0 {
		t2 -= sqrt(max(disc, 0)) / qa
		y := oy + dy*t2
		if dy <= 0 {
			soft *= clamp(y/(px*sqrt(1-dy*dy)+1e-5)+0.5, 0, 1) // 底边
		} else if y <= 0 {
			soft = 0
		}
		if y < long && soft > in {
			return t2, soft, 3
		}
	}
	return t, in, 4
}

// 第 j 根棒里第 m 条的偏移与粗细。
func strand(j, m int, ba vec3) (off vec3, r float) {
	s := Sticks[j]
	if s.w < 1.5 {
		return vec3(0), s.z
	}
	side := vec3(0)
	if j < 32 {
		side = Sides[j].xyz
	}
	side -= ba * dot(side, ba) / dot(ba, ba)
	if dot(side, side) < 1e-6 {
		side = cross(ba, vec3(0.31, 0.27, 0.91))
	}
	side = normalize(side)
	if s.w < 2.5 {
		return side * (float(m)*2 - 1) * s.z * 1.12, s.z * 0.66
	}
	return side * (float(m) - 1) * s.z * 1.55, s.z * 0.56
}

// 棒上某点的颜色：两端各随所连的球，在露出来的那截正中分界。
func stickPaint(j int, h, px float) vec4 {
	s := Sticks[j]
	i, k := int(s.x+0.5), int(s.y+0.5)
	long := distance(Balls[i].xyz, Balls[k].xyz)
	mid := 0.5 + 0.5*(Balls[i].w-Balls[k].w)/long
	w := max(px*0.7, 0.0012) / long
	c := mix(Paint[i], Paint[k], smoothstep(mid-w, mid+w, h))
	if s.w < 0.5 {
		c = Paint[k] // 箭头一个颜色
	}
	c.w = min(Paint[i].w, Paint[k].w)
	return c
}

// 摸到的是什么、在哪：id 小于 100 是球，其余是 100 + 棒号*4 + 第几条。
func surface(p vec3, id int, px float) (n vec3, paint vec4) {
	if id < 100 {
		return normalize(p - Balls[id].xyz), Paint[id]
	}
	j := (id - 100) / 4
	a, b := ends(j)
	ba := b.xyz - a.xyz
	part := (id - 100) - j*4
	if Sticks[j].w < 0.5 && part > 0 {
		paint = Paint[int(Sticks[j].y+0.5)]
		axis := normalize(ba)
		if part == 3 {
			foot, r, long := tip(j, a, b)
			d := p - foot
			d -= axis * dot(d, axis)
			return normalize(normalize(d+vec3(1e-5))*long + axis*r), paint
		}
		return -axis, paint
	}
	off, _ := strand(j, part, ba)
	h := clamp(dot(p-a.xyz-off, ba)/dot(ba, ba), 0, 1)
	n = normalize(p - a.xyz - off - ba*h)
	// 棒插进球的地方带一点圆角，看着是一体成型
	da, db := p-a.xyz, p-b.xyz
	ea, eb := length(da)-a.w, length(db)-b.w
	if a.w > 0 {
		n = normalize(mix(normalize(da), n, smoothstep(-0.001, Sticks[j].z*0.55, ea)))
	}
	if b.w > 0 {
		n = normalize(mix(normalize(db), n, smoothstep(-0.001, Sticks[j].z*0.55, eb)))
	}
	return n, stickPaint(j, h, px)
}

// 一处表面的颜色：柔光、棚灯反射、邻居的遮挡和染色都在这里。key、rim 是物体自己方向里的灯。
func shade(p, rd vec3, id int, px float, key, rim, top vec3) vec3 {
	n, paint := surface(p, id, px)
	base := linear(paint.rgb)
	r := reflect(rd, n)
	ndv := clamp(-dot(n, rd), 0, 1)

	open, sun, clear := 1.0, 1.0, 1.0
	bounce, mirror := vec3(0), vec3(0)
	curve := 1.0
	if id < 100 {
		curve = Balls[id].w
	} else {
		curve = Sticks[(id-100)/4].z * 0.6
	}
	for i := 0; i < int(Count.x+0.5); i++ {
		b := Balls[i]
		if i == id || b.w <= 0 {
			continue
		}
		solid := 1 + 0.85*min(Paint[i].w, 0)
		d := b.xyz - p
		l2 := dot(d, d)
		l := sqrt(l2)
		size := b.w / l
		nl := dot(n, d) / l
		if nl > -size {
			hide := clamp(0.5*(nl/size+1)*size*size, 0, 1)
			if nl > size {
				hide = nl * size * size
			}
			hide *= solid
			open *= 1 - 0.9*hide
			bounce += linear(Paint[i].rgb) * hide
		}
		k := dot(d, key)
		if k > 0 {
			gap := sqrt(max(l2-k*k, 0)) - b.w
			soft := 0.012 + 0.22*k
			sun = min(sun, mix(1, smoothstep(-soft*0.55, soft, gap), solid))
		}
		k = dot(d, r)
		if k > 0 {
			gap := sqrt(max(l2-k*k, 0)) - b.w
			soft := 0.006 + 0.10*k
			seen := smoothstep(soft, -soft, gap) * solid
			clear *= 1 - seen
			mirror = mix(mirror, linear(Paint[i].rgb), seen)
		}
	}
	for j := 0; j < int(Count.y+0.5); j++ {
		if id >= 100 && (id-100)/4 == j {
			continue
		}
		a, b := ends(j)
		solid := 1 + 0.85*min(min(Paint[int(Sticks[j].x+0.5)].w, Paint[int(Sticks[j].y+0.5)].w), 0)
		thick := Sticks[j].z * (1 + 0.45*min(Sticks[j].w-1, 1))
		ba := b.xyz - a.xyz
		oa := p - a.xyz
		baba, oaba := dot(ba, ba), dot(oa, ba)
		d := a.xyz + ba*clamp(oaba/baba, 0, 1) - p
		l2 := max(dot(d, d), thick*thick)
		if l2 < 0.09 {
			l := sqrt(l2)
			size := thick / l
			open *= 1 - 0.75*solid*clamp(0.5*(dot(n, d)/l/size+1)*size*size, 0, 1)
		}
		dba, oad := dot(key, ba), dot(oa, key)
		den := max(baba-dba*dba, 1e-5)
		t := (-oad*baba + dba*oaba) / den
		if t > 0 {
			h := clamp((oaba-oad*dba)/den, 0, 1)
			gap := length(a.xyz+ba*h-p-key*t) - thick
			soft := 0.010 + 0.22*t
			sun = min(sun, mix(1, smoothstep(-soft*0.55, soft, gap), solid))
		}
	}

	light := outward(n)
	ndl := dot(n, key)
	wrap := clamp((ndl+0.28)/1.28, 0, 1)
	// 明暗交界处颜色更饱和，像光钻进表面一点再出来
	lit := wrap * wrap * mix(0.30, 1, sun)
	deep := base * (0.75 + 0.5*base/(max(max(base.r, base.g), base.b)+0.02))
	turn := smoothstep(0, 0.5, wrap) * (1 - smoothstep(0.35, 0.85, wrap))
	albedo := mix(base, deep, turn*0.8)
	up := 0.5 + 0.5*light.y
	air := mix(mix(vec3(0.22, 0.24, 0.32), vec3(0.74, 0.77, 0.84), up), mix(vec3(0.075, 0.085, 0.125), vec3(0.30, 0.34, 0.44), up), Dark)
	c := albedo * (lit*mix(vec3(1.92, 1.86, 1.75), vec3(2.05, 1.98, 1.88), Dark) + air*open)
	c += albedo * bounce * 0.55 * mix(0.8, 0.5, Dark)

	// 釉面：一层清漆映出棚灯，底下一层粗的高光把灯的边晕开
	fres := 0.060 + 0.94*pow(1-ndv, 5)
	w := outward(r)
	hid := mix(0.35, 1, open)
	glaze := studio(w, 0.02+min(2.2*px/curve, 0.5))*clear + mirror*air*0.9
	hazy := studio(w, 0.42) * mix(0.2, 1, clear)
	c += glaze * fres * hid
	c += hazy * (0.014 + 0.08*pow(1-ndv, 3)) * mix(0.45, 1, Dark) * hid * mix(vec3(1), base*1.6+0.2, 0.5)
	c += mix(vec3(0.10), vec3(0.42, 0.55, 0.95), Dark) * pow(1-ndv, 3) * clamp(dot(n, rim)+0.25, 0, 1) * mix(0.4, 1.0, Dark) * open
	// 浅色页面上，贴边一圈压深一点，近白的球才不会化进底色
	c *= 1 - (1-Dark)*0.34*pow(1-ndv, 2.6)

	if paint.w > 0 {
		beat := 1 + 0.06*sin(Time*2.2)
		glow := base + 0.10*max(max(base.r, base.g), base.b)
		c += glow * paint.w * beat * mix(0.20, 0.34, Dark) * (0.55 + 1.5*pow(1-ndv, 2))
	}
	return c
}

// 淡出的部分：像磨砂玻璃，正面几乎透明、边缘才显形。
func frosted(p, rd vec3, id int, px float, key vec3) vec4 {
	n, paint := surface(p, id, px)
	fade := clamp(-paint.w, 0, 1)
	ndv := clamp(-dot(n, rd), 0, 1)
	page := mix(vec3(0.50, 0.55, 0.66), vec3(0.26, 0.30, 0.38), Dark)
	c := mix(linear(paint.rgb), page, 0.55+0.25*fade)
	c *= 0.62 + 0.5*clamp(dot(n, key)*0.5+0.5, 0, 1)
	spark := lamp(outward(reflect(rd, n)), vec3(-0.557, 0.650, 0.517), vec3(0.681, 0, 0.732), 0.44, 0.34, 0.16)
	c += spark * 0.35
	a := mix(mix(0.17, 0.13, Dark), 0.66, pow(1-ndv, 1.7)) + spark*0.18
	if id >= 100 { // 磨砂的棒接到实心球上时，接口处化开，不在球面上留一圈印子
		one, two := ends((id - 100) / 4)
		if Paint[int(Sticks[(id-100)/4].x+0.5)].w >= 0 {
			a *= smoothstep(0, one.w*0.25+1e-5, distance(p, one.xyz)-one.w)
		}
		if Paint[int(Sticks[(id-100)/4].y+0.5)].w >= 0 {
			a *= smoothstep(0, two.w*0.25+1e-5, distance(p, two.xyz)-two.w)
		}
	}
	return vec4(c, mix(1, a, smoothstep(0, 0.6, fade)))
}

func tone(c vec3) vec3 {
	c = c * (2.51*c + 0.03) / (c*(2.43*c+0.59) + 0.14)
	return pow(clamp(c, 0, 1), vec3(1/2.2))
}

func Fragment(dst vec4, pos vec2) vec4 {
	box := rectSize()
	unit := min(box.y, box.x*0.98) * 0.5
	uv := (pos - box*0.5) / unit
	uv.y = -uv.y

	// 长焦镜头，略高于物体，看得到底下的影子
	eye := vec3(0, 0.92, 5.4)
	look := normalize(vec3(0, -0.035, 0) - eye)
	right := vec3(1, 0, 0)
	lift := cross(right, look)
	reach := length(eye)
	half := 1.16 / max(Near, 0.05)
	ray := normalize(look*reach + (right*uv.x+lift*uv.y)*half)
	grain := half / (unit * pixelScale()) // 物体那么远处，一个像素有多宽

	balls := int(Count.x + 0.5)
	hull := 0.0
	for i := 0; i < balls; i++ {
		hull = max(hull, length(Balls[i].xyz)+Balls[i].w)
	}

	col := vec3(0)
	alpha := 0.0
	rest := min(min(pos.x, box.x-pos.x), min(pos.y, box.y-pos.y)) / (unit * 0.22)
	inside := smoothstep(0, 1, rest) // 影子和光晕靠近边缘时淡尽，看不出画面有框

	// 影子：物体浮在一块看不见的台面上方，越近越实
	floor := -hull*0.86 - 0.05
	if ray.y < -0.02 {
		at := eye + ray*((floor-eye.y)/ray.y)
		wide := length(at.xz) / (hull*1.5 + 0.12)
		if wide < 1 {
			q := inward(at)
			sky := inward(normalize(vec3(-0.10, 1, 0.16)))
			dim := 1.0
			for i := 0; i < balls; i++ {
				b := Balls[i]
				if b.w <= 0 {
					continue
				}
				d := b.xyz - q
				k := max(dot(d, sky), 0.02)
				gap := length(d-sky*k) - b.w
				soft := 0.05 + 0.20*k
				dim *= 1 - 0.62*(1+0.8*min(Paint[i].w, 0))*smoothstep(soft, -soft, gap)*min(1, 0.45+1.6*b.w/soft)
			}
			for j := 0; j < int(Count.y+0.5); j++ {
				a, b := ends(j)
				ba, oa := b.xyz-a.xyz, q-a.xyz
				baba, dba := dot(ba, ba), dot(sky, ba)
				oaba, oad := dot(oa, ba), dot(oa, sky)
				den := max(baba-dba*dba, 1e-5)
				h := clamp((oaba-oad*dba)/den, 0, 1)
				at := a.xyz + ba*h - q
				k := max(dot(at, sky), 0.02)
				soft := 0.05 + 0.20*k
				pale := min(min(Paint[int(Sticks[j].x+0.5)].w, Paint[int(Sticks[j].y+0.5)].w), 0)
				dim *= 1 - 0.5*(1+0.8*pale)*smoothstep(soft, -soft*0.6, length(at-sky*k)-Sticks[j].z)*min(1, 2.2*Sticks[j].z/soft)
			}
			a := (1 - dim) * smoothstep(1, 0.45, wide) * inside
			alpha = a * mix(0.40, 0.62, Dark)
			col = mix(vec3(0.17, 0.20, 0.30), vec3(0), Dark) * alpha
		}
	}

	ro := inward(eye)
	rd := inward(ray)
	along := -dot(ro, rd)
	miss := length(ro + rd*along)
	if miss > hull+0.12 {
		return vec4(col, alpha)
	}

	near, edge, veil := far, far, far
	nearID, edgeID, veilID := -1, -1, -1
	edgeIn, veilIn := 0.0, 0.0
	halo := vec4(0)
	for i := 0; i < balls; i++ {
		b := Balls[i]
		if b.w <= 0 {
			continue
		}
		oc := ro - b.xyz
		k := -dot(oc, rd)
		d := length(oc + rd*k)
		px := grain * k / reach
		if Paint[i].w > 0 {
			hue := Paint[i].rgb
			top := max(max(hue.r, hue.g), hue.b)
			vivid := smoothstep(0.35, 0.75, (top-min(min(hue.r, hue.g), hue.b))/(top+0.01)) // 灰黑的球不带光晕，免得把底色弄脏
			g := vivid * Paint[i].w * exp(-max(d-b.w, 0)*mix(26, 17, Dark)/ (b.w*14+0.25))
			halo += vec4(linear(Paint[i].rgb)+0.03, 1) * g
		}
		in := clamp((b.w-d)/px+0.5, 0, 1)
		if in <= 0 {
			continue
		}
		t := k - sqrt(max(b.w*b.w-d*d, 0))
		if Paint[i].w < -0.004 {
			if t < veil {
				veil, veilID, veilIn = t, i, in
			}
		} else if in > 0.999 {
			if t < near {
				near, nearID = t, i
			}
		} else if t < edge {
			edge, edgeID, edgeIn = t, i, in
		}
	}
	for j := 0; j < int(Count.y+0.5); j++ {
		a, b := ends(j)
		ba := b.xyz - a.xyz
		baba := dot(ba, ba)
		// 先看离整根棒有多远，大多数像素在这里就走了
		oa := ro - a.xyz
		bard := dot(ba, rd)
		c := cross(ba, rd)
		c /= max(length(c), 1e-5)
		apart := abs(dot(oa, c))
		if apart > Sticks[j].z*2.8+grain*2 {
			continue
		}
		lines := int(clamp(Sticks[j].w, 1, 3) + 0.5)
		if Sticks[j].w < 0.5 {
			foot, wide, long := tip(j, a, b)
			t, in, side := cone(ro, rd, foot, normalize(ba), wide, long, grain)
			which := 100 + j*4 + 3
			if side == 4 {
				which -= 1
			}
			if in > 0.999 {
				if t < near {
					near, nearID = t, which
				}
			} else if in > 0 && t < edge {
				edge, edgeID, edgeIn = t, which, in
			}
			b.xyz = foot
			ba = b.xyz - a.xyz
			baba = dot(ba, ba)
			bard = dot(ba, rd)
		}
		pale := min(Paint[int(Sticks[j].x+0.5)].w, Paint[int(Sticks[j].y+0.5)].w)
		for m := 0; m < lines; m++ {
			off, r := strand(j, m, ba)
			o := oa - off
			baoa, rdoa := dot(ba, o), dot(rd, o)
			ka := max(baba-bard*bard, 1e-6)
			kb := baba*rdoa - baoa*bard
			d := abs(dot(o, c)) // 不用判别式：大数相减在有的显卡上会算成零
			t := (-kb - sqrt(max(ka*baba*(r*r-d*d), 0))) / ka
			y := baoa + t*bard
			if y < 0 || y > baba {
				// 圆头：只有端点没有球时才看得见
				if y > 0 {
					o -= ba
				}
				k := -dot(o, rd)
				d = length(o + rd*k)
				t = k - sqrt(max(r*r-d*d, 0))
			}
			in := clamp((r-d)/(grain*t/reach)+0.5, 0, 1)
			if in <= 0 {
				continue
			}
			if pale < -0.004 {
				if t < veil {
					veil, veilID, veilIn = t, 100+j*4+m, in
				}
			} else if in > 0.999 {
				if t < near {
					near, nearID = t, 100+j*4+m
				}
			} else if t < edge {
				edge, edgeID, edgeIn = t, 100+j*4+m, in
			}
		}
	}

	if halo.w > 0 {
		h := min(halo.w, 1) * mix(0.16, 0.30, Dark) * inside
		tint := pow(clamp(halo.rgb/halo.w*mix(1.3, 1.5, Dark), 0, 1), vec3(1/2.2))
		col = col*(1-h) + tint*h
		alpha = alpha*(1-h) + h*mix(1, 0.55, Dark)
	}

	key := inward(normalize(vec3(-0.52, 0.72, 0.60)))
	rim := inward(normalize(vec3(0.62, 0.30, -0.72)))
	top := inward(vec3(0, 1, 0))
	if nearID >= 0 {
		col = tone(shade(ro+rd*near, rd, nearID, grain, key, rim, top))
		alpha = 1
	}
	if edgeID >= 0 && edge < near {
		c := tone(shade(ro+rd*edge, rd, edgeID, grain, key, rim, top))
		col = mix(col, c, edgeIn)
		alpha = mix(alpha, 1, edgeIn)
	}
	if veilID >= 0 && veil < near {
		v := frosted(ro+rd*veil, rd, veilID, grain, key)
		a := v.w * veilIn
		col = col*(1-a) + tone(v.rgb)*a
		alpha = alpha*(1-a) + a
	}
	return vec4(col, alpha)
}
`)
