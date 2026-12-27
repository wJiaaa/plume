// fox_shade.go 提供狐狸的材质、光照与毛发步进主循环源码段。
package shaders

// foxShaderShadeSource 是毛绒狐狸 Kage 着色器的材质光照、3D 噪声与主循环源码段。
const foxShaderShadeSource = `
func coat(id int, q vec3, nz float) (vec3, float) {
	mIn := 0.0
	if Pix > 0.5 {
		nz = 0.5
	}
	if id == 0 || id == 3 {
		if Pix > 0.5 && q.z > 0.7 {
			if mo := pixelMouth(q); mo.a > 0.5 {
				return mo.rgb, mIn
			}
		}
		if Pix < 0.5 && Mouth.x > 0.02 && q.z > 0.7 && mouF(q) < mouthRim(q) {
			mIn = 1.0
			return mix(vec3(0.030, 0.004, 0.006), vec3(0.15, 0.018, 0.020), smoothstep(0.82, 1.0, q.z)), mIn
		}
		x := abs(q.x)
		line := -0.245 + 0.135*smoothstep(0.03, 0.22, x) - 0.19*smoothstep(0.40, 0.68, x) + 0.25*smoothstep(0.72, 1.12, x)
		w := smoothstep(0.05, -0.05, q.y-line+(nz-0.5)*0.20)
		c := mix(orgCol(), deepCol(), 0.55*smoothstep(0.15, 1.0, q.y+0.35*(1.0-q.z))*0.6+0.25*smoothstep(0.2, -0.6, q.z))
		dxy := q.xy - vec2(0.0, 0.1)
		c = mix(c, vec3(0.98, 0.27, 0.03), 0.45*exp(-dot(dxy, dxy)*3.0))

		ink := 0.0
		if id == 3 || (q.z > 0.15 && q.y > -0.55 && q.y < 0.75) {
			ink = lidInk(q, id)
			if ink > 1.5 {
				return drkCol(), mIn
			}
			if !formalFur() {
				c = mix(c, drkCol(), ink)
			}
		}

		brow := length((vec2(x, q.y) - vec2(0.40, 0.44)) * vec2(1.0, 1.5))
		c = mix(c, vec3(1.0, 0.42, 0.12), 0.45*smoothstep(0.20, 0.02, brow)*0.8)
		c = mix(c, crmCol(), w)
		blush := length((vec2(x, q.y) - vec2(0.74, -0.36)) * vec2(1.0, 1.35))
		if coarsePix() {
			return mix(c, vec3(1.0, 0.37, 0.33), Mouth.w*step(blush, 0.115)), mIn
		}
		c = mix(c, vec3(1.0, 0.33, 0.26), 0.62*Mouth.w*smoothstep(0.24, 0.03, blush)*smoothstep(-0.1, 0.3, q.z))
		return faceCoat(c, q, ink), mIn
	}
	if id == 1 {
		inQ := vec3(q.x*1.05, q.y-0.10, (q.z-0.25)*1.15)
		inn := smoothstep(0.07, 0.0, rconeConst(inQ, 0.32, 0.04, 0.60, 0.46666667, 0.88443328))
		c := mix(orgCol(), deepCol(), 0.8*smoothstep(0.45, 0.95, q.y))
		if Pix > 0.5 {
			earPink := mix(vec3(1.0, 0.38, 0.35), crmCol(), 0.45*smoothstep(0.32, 0.04, q.y))
			return mix(c, earPink, step(0.35, inn)), mIn
		}
		return mix(c, mix(vec3(0.90, 0.36, 0.27), crmCol(), 0.65*smoothstep(0.40, 0.05, q.y)+0.25*nz), inn), mIn
	}
	if Body > 0.5 && id == 6 {
		c := mix(orgCol(), deepCol(), 0.4*smoothstep(0.3, -0.7, q.z))
		belly := length((q - vec3(0.0, -0.06, 0.42)) * vec3(1.35, 0.92, 0.8))
		c = mix(c, crmCol(), smoothstep(0.50, 0.42, belly+(nz-0.5)*0.06))
		if softArm() {
			c = footCoat(c, q)
		}
		return c, mIn
	}
	if Body > 0.5 && id == 7 {
		_, tt := tailF(q)
		z := 0.62 + 0.055*abs(fract(atan2(q.y+0.1, q.x-0.6)*2.2)-0.5)*2.0
		return mix(mix(deepCol(), orgCol(), smoothstep(0.0, 0.5, tt)), crmCol(), smoothstep(z, z+0.05, tt+(nz-0.5)*0.08)), mIn
	}
	if id >= 4 && softArm() {
		return armCoat(id-4, q, nz), mIn
	}
	return mix(orgCol(), deepCol(), 0.35*smoothstep(0.0, -0.8, q.y)), mIn
}

func hash(p vec2) float {
	return fract(sin(dot(p, vec2(12.9898, 78.233))) * 43758.5453)
}

func occ(p vec3, n vec3) float {
	useHead := length(p-HP) < 1.95
	useEar := length(p-EarC0) < 1.25 || length(p-EarC1) < 1.25
	useArm0 := armCapsuleDist(p, 0) < 0.80
	useArm1 := armCapsuleDist(p, 1) < 0.80
	useBody := Body > 0.5 && length(p-bodCenter()) < 2.55
	o := 0.0
	s := 1.0
	for i := 1; i <= 3; i++ {
		h := 0.12 * float(i)
		o += (h - max(0.0, distFSelect(p+n*h, useHead, useEar, useArm0, useArm1, useBody))) * s
		s *= 0.70
	}
	return clamp(1.0-0.92*o, 0.25, 1.0)
}

func env(r vec3) vec3 {
	c := mix(AmbD, AmbU, smoothstep(-0.5, 0.8, r.y)) * 0.5
	c += KeyC * 0.5 * smoothstep(0.80, 0.98, dot(r, normalize(vec3(-0.42, 0.60, 0.68))))
	c += UpC * Up * 0.35 * smoothstep(-0.55, -0.95, r.y)
	return c
}

func evalH(p vec3, useHead bool, useArm0 bool, useArm1 bool) (float, int, vec3) {
	d := 1e4
	hI := 0
	hL := vec3(0.0)
	if useHead {
		h := HR * (p - HP)
		e := eyeL(h)
		d = el(e, eR(h))
		hI = 1
		hL = e

		nh := h - vec3(0.0, Snif, 0.0)
		var n float
		if Pix > 0.5 {
			n = elInv(nh-vec3(0.0, -0.212, 1.085), vec3(7.40740741, 11.36363636, 11.11111111), vec3(54.86968450, 129.13223140, 123.45679012))
		} else {
			n = elInv(nh-vec3(0.0, -0.212, 1.085), vec3(9.43396226, 17.24137931, 13.88888889), vec3(89.00000000, 297.26516052, 192.90123457))
		}
		n = smin(n, elInv(nh-vec3(0.0, -0.262, 1.085), vec3(22.72727273, 19.23076923, 19.23076923), vec3(516.52892562, 369.82248521, 369.82248521)), 0.075)
		if n < d {
			d = n
			hI = 2
			hL = h
		}

		if Mouth.x > 0.12 && Pix < 0.5 {
			g := el(h-vec3(0.0, TongueY-tongueHide(), 0.885), vec3(LipWVal*0.70, 0.030+0.042*Mouth.x, 0.125))
			if g < d {
				d = g
				hI = 4
				hL = h
			}
		}
	}

	if useArm0 && UpA.x >= 0.3 {
		b := length(p-PP0) - 0.5
		if b < d {
			if b <= 0.2 {
				w := pawL(p, 0)
				b = padH(w/PawScale, 0) * PawScale
				if b < d {
					d = b
					hI = 3
					hL = w
				}
			} else {
				d = b
				hI = 3
				hL = pawL(p, 0)
			}
		}
	}
	if useArm1 && UpA.y >= 0.3 {
		b := length(p-PP1) - 0.5
		if b < d {
			if b <= 0.2 {
				w := pawL(p, 1)
				b = padH(w/PawScale, 1) * PawScale
				if b < d {
					d = b
					hI = 3
					hL = w
				}
			} else {
				d = b
				hI = 3
				hL = pawL(p, 1)
			}
		}
	}
	return d, hI, hL
}

func distH(p vec3, useHead bool, useArm0 bool, useArm1 bool) float {
	d, _, _ := evalH(p, useHead, useArm0, useArm1)
	return d
}

func nH(p vec3, useHead bool, useArm0 bool, useArm1 bool) vec3 {
	e := vec2(0.002, -0.002)
	return normalize(
		e.xyy*distH(p+e.xyy, useHead, useArm0, useArm1) +
			e.yyx*distH(p+e.yyx, useHead, useArm0, useArm1) +
			e.yxy*distH(p+e.yxy, useHead, useArm0, useArm1) +
			e.xxx*distH(p+e.xxx, useHead, useArm0, useArm1),
	)
}

func shadeH(p vec3, rd vec3, f float, id int, q vec3, useHead bool, useArm0 bool, useArm1 bool) vec3 {
	n := nH(p, useHead, useArm0, useArm1)
	v := -rd
	r := reflect(rd, n)
	nv := max(dot(n, v), 0.0)
	fr := 0.04 + 0.96*pow(1.0-nv, 5.0)
	dl := dot(n, KeyD)

	if id == 1 {
		e := normalize(q / erVec())
		if Pix > 0.5 {
			return pixelEye(e)
		}
		sd := 1.0
		lidVal := Lid.y
		if (HR * (p - HP)).x < 0.0 {
			sd = -1.0
			lidVal = Lid.x
		}
		g := normalize(vec3(Gaze.x*0.62+sd*0.10, Gaze.y*0.52, 1.0))
		g.xz = rotCS(g.xz, 0.94275467, -0.33348709*sd)
		g.yz = rotCS(g.yz, 0.99875026, 0.04997917)
		g = normalize(g / vec3(1.0, 1.1, 0.8))
		if formalFur() {
			return faceEye(q, e, g, nv, dl, f, mix(-0.13, 0.36, lidVal))
		}
		a := acos(clamp(dot(e, g), -1.0, 1.0))
		d := e.xy - g.xy
		ang := atan2(d.y, d.x)

		scl := vec3(0.96, 0.90, 0.84) * (0.62 + 0.38*smoothstep(-0.5, 0.5, -a+1.5))
		rad := 1.12
		u := a / rad
		fib := 0.5 + 0.5*sin(ang*46.0+3.0*sin(ang*9.0))*smoothstep(0.45, 0.9, u)
		iris := mix(vec3(0.10, 0.028, 0.010), vec3(1.25, 0.46, 0.06), pow(clamp(0.56-d.y*0.85, 0.0, 1.0), 1.5))
		iris *= 0.75 + 0.4*fib
		iris = mix(iris, vec3(0.035, 0.010, 0.006), smoothstep(0.74, 1.0, u))
		pLo := 0.56 + 0.18*clamp(Pupil, 0.0, 1.2)
		pHi := 0.70 + 0.16*clamp(Pupil, 0.0, 1.2)
		iris = mix(vec3(0.008, 0.004, 0.004), iris, smoothstep(pLo, pHi, u))
		c := mix(iris, scl, smoothstep(0.97, 1.03, u))

		up := mix(-0.13, 0.36, lidVal)
		sh := smoothstep(0.0, 0.16, up+0.02-q.y)
		c *= (0.35 + 0.65*sh) * (AmbU*0.45 + AmbD*0.25 + KeyC*(0.55+0.45*max(dl, 0.0)))
		o := c + env(r)*(fr+0.10)*1.1
		h1 := smoothstep(0.135, 0.105, length((e.xy-g.xy*0.55-vec2(-0.24, 0.34))*vec2(0.88, 0.74)))
		h2 := smoothstep(0.075, 0.05, length((e.xy-g.xy*0.55-vec2(0.25, -0.27))))
		o = mix(o, KeyC*1.9+0.35, h1*0.96)
		o = mix(o, KeyC*1.1+0.2, h2*0.72)
		return o
	}

	if id == 2 {
		if formalFur() {
			return faceNose(q, n, r, nv, dl, f)
		}
		nq := vec2(abs(q.x)-0.050, q.y-Snif+0.236-0.35*(abs(q.x)-0.05))
		ho := smoothstep(0.026, 0.010, length(nq*vec2(0.75, 1.5)))
		c := vec3(0.075, 0.030, 0.026) * (AmbU + KeyC*(0.25+max(dl, 0.0))) * (1.0 - 0.85*ho)
		if Pix > 0.5 {
			return vec3(0.036, 0.013, 0.012)
		}
		sp := pow(max(dot(r, normalize(vec3(-0.25, 0.75, 0.6))), 0.0), 26.0)
		return c + env(r)*fr*0.9 + KeyC*sp*0.42*(1.0-ho) + RimC*pow(1.0-nv, 3.0)*0.15
	}

	if Pix > 0.5 {
		if id == 4 {
			return vec3(0.95, 0.30, 0.26)
		}
		return vec3(1.0, 0.37, 0.34)
	}
	if id == 4 {
		if formalFur() {
			return faceTongue(q, r, dl)
		}
		return vec3(0.86, 0.17, 0.15)*(AmbU*0.5+AmbD*0.4+KeyC*(0.35+0.5*max(dl, 0.0))) + KeyC*pow(max(dot(r, KeyD), 0.0), 22.0)*0.25
	}
	if formalFur() {
		return softPadShade(q, n, r, nv)
	}
	w := clamp(dl*0.5+0.5, 0.0, 1.0)
	c := pnkCol() * (AmbU*0.5 + AmbD*0.3 + KeyC*w*0.8)
	c += vec3(0.6, 0.10, 0.06) * pow(1.0-nv, 2.0) * 0.5
	return c + KeyC*pow(max(dot(r, KeyD), 0.0), 18.0)*0.22
}

func light(alb vec3, n vec3, v vec3, h float, ao float, gF float, gI int) vec3 {
	dl := dot(n, KeyD)
	if Pix > 0.5 {
		k := dl + (ao-0.8)*0.35
		if k > 0.62 {
			return alb * (1.0 + 0.24*(1.0-smoothstep(0.2, 0.6, alb.g)))
		}
		if k > -0.02 {
			return alb * mix(1.0, 0.90, smoothstep(0.2, 0.6, alb.g))
		}
		return alb * 0.70
	}
	wL := clamp(dl*0.62+0.38, 0.0, 1.0)
	wL *= wL
	self := mix(mix(0.62, 0.34, smoothstep(0.03, 0.09, gF)), 1.0, smoothstep(0.0, 0.9, h))
	cr := smoothstep(0.45, 0.75, alb.g)
	self = mix(self, 1.0, 0.50*cr)
	alb = mix(mix(alb*alb*1.05, alb, 0.35+0.65*ao), alb, cr*0.6)
	c := alb * (mix(AmbD, AmbU, n.y*0.5+0.5)*(0.35+0.65*ao) + KeyC*wL*mix(0.55, 1.0, ao)) * self

	fr := 1.0 - clamp(dot(n, v), 0.0, 1.0)
	back := pow(fr, 5.6) * 1.30 * (0.60 + 0.40*n.y)
	rm := mix(RimL, RimC, smoothstep(-0.55, 0.45, n.x))
	rimMask := 1.0
	if gI == 3 {
		rimMask = 0.0
	}
	pawAo := mix(0.35, 1.0, ao)
	upPaw := 1.0
	if gI == 4 || gI == 5 {
		pawAo = clamp(ao*2.6-1.6, 0.0, 1.0)
		upPaw = ao * ao * ao * 0.25
	}
	c += (rm*1.5 + alb*rm*1.2) * (back * rimMask) * (0.25 + 0.75*h) * pawAo

	upL := clamp(-n.y*0.75+0.25-n.z*0.25, 0.0, 1.0)
	c += (alb*0.8 + 0.2) * UpC * Up * upL * upL * 1.6 * (0.4 + 0.6*h) * upPaw
	return c + AmbU*(fr*sqrt(fr)*0.06*h)
}

// nz3 从 528×198（22 片 66×66 含 1px 环绕边，8×3 网格，约 418KB）重叠 RGBA 图集做 1 次硬件双线性 image0Sample，
// 再按当前层做 Z 轴线性插值，精确复现 WebGL 64³ GL_REPEAT + GL_LINEAR 三线性噪声且常驻 GPU L2 纹理缓存。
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

func toL(id int, p vec3) vec3 {
	h := HR * (p - HP)
	if id == 1 {
		return earL(h)
	}
	if Body > 0.5 && id >= 6 {
		return bodL(p)
	}
	if id >= 4 {
		return pawL(p, id-4)
	}
	return h
}

func sphereSpan(ro vec3, rd vec3, center vec3, radius float) vec2 {
	oc := ro - center
	b := dot(oc, rd)
	c := dot(oc, oc) - radius*radius
	disc := b*b - c
	if disc < 0.0 {
		return vec2(1e9, -1e9)
	}
	sd := sqrt(disc)
	return vec2(-b-sd, -b+sd)
}

func armSpan(ro vec3, rd vec3, pa vec3, pb vec3, pc vec3, pp vec3) vec2 {
	// 沿二次贝塞尔曲线取紧贴多球包络，确保完全包住张爪指尖与毛层同时减少脸部区域的误命中。
	sp := sphereSpan(ro, rd, pp, 0.72)
	m1 := 0.5625*pa + 0.375*pb + 0.0625*pc
	s1 := sphereSpan(ro, rd, m1, 0.58)
	sp = vec2(min(sp.x, s1.x), max(sp.y, s1.y))
	m2 := 0.25*pa + 0.50*pb + 0.25*pc
	s2 := sphereSpan(ro, rd, m2, 0.58)
	sp = vec2(min(sp.x, s2.x), max(sp.y, s2.y))
	m3 := 0.0625*pa + 0.375*pb + 0.5625*pc
	s3 := sphereSpan(ro, rd, m3, 0.58)
	sp = vec2(min(sp.x, s3.x), max(sp.y, s3.y))
	s4 := sphereSpan(ro, rd, pc, 0.54)
	return vec2(min(sp.x, s4.x), max(sp.y, s4.y))
}

func Fragment(dst vec4, pos vec2) vec4 {
	fc := vec2(dst.x, CanvasH-dst.y)
	xy := (fc - C) / S
	xy += vec2(dot(Warp.xy, xy), dot(Warp.zw, xy))
	ro := vec3(0.0, 0.0, 7.5)
	rd := normalize(vec3(xy.x, xy.y, 0.0) - ro)

	// 射线级紧贴包围球合集检测：头+双耳+双臂分段球+身体，背景像素零步进返回，
	// 并为命中像素记录各部件交集标志，步进循环中跳过不相交部件的 SDF 计算。
	hs := sphereSpan(ro, rd, HP, 1.62)
	hitHead := hs.x <= hs.y
	sp := hs
	e0s := sphereSpan(ro, rd, EarC0, 1.02)
	sp = vec2(min(sp.x, e0s.x), max(sp.y, e0s.y))
	e1s := sphereSpan(ro, rd, EarC1, 1.02)
	sp = vec2(min(sp.x, e1s.x), max(sp.y, e1s.y))
	hitEar := e0s.x <= e0s.y || e1s.x <= e1s.y
	a0s := armSpan(ro, rd, ArmPA0, El0, Sh0, PP0)
	hitArm0 := a0s.x <= a0s.y
	sp = vec2(min(sp.x, a0s.x), max(sp.y, a0s.y))
	a1s := armSpan(ro, rd, ArmPA1, El1, Sh1, PP1)
	hitArm1 := a1s.x <= a1s.y
	sp = vec2(min(sp.x, a1s.x), max(sp.y, a1s.y))
	hitBody := false
	if Body > 0.5 {
		bs := sphereSpan(ro, rd, bodCenter(), 2.55)
		hitBody = bs.x <= bs.y
		sp = vec2(min(sp.x, bs.x), max(sp.y, bs.y))
	}
	tStart := max(5.4, sp.x-0.12)
	tEnd := min(10.5, sp.y)
	if tStart > tEnd {
		return vec4(0.0)
	}

	t := tStart + T*0.0
	tr := 1.0
	col := vec3(0.0)
	jit := hash(fc)
	n := vec3(0.0)
	v := -rd
	inFur := false
	k := 0
	ao := 1.0
	pxPart := 0
	needHard := hitHead || (hitArm0 && UpA.x >= 0.3) || (hitArm1 && UpA.y >= 0.3)

	// 预缓存与毛层深度 hh 无关的光照几何量（进毛层时算一次，与原版 light 数学等价）。
	lightDiff := vec3(0.0)
	rimBack := 0.0
	rimCol := vec3(0.0)
	upBase := vec3(0.0)
	ambRim := vec3(0.0)

	for i := 0; i < 96; i++ {
		p := ro + rd*t
		f, fl, id := evalF(p, hitHead, hitEar, hitArm0, hitArm1, hitBody)
		h := 1e4
		if needHard && f <= 0.42 {
			hd, hid, hq := evalH(p, hitHead, hitArm0, hitArm1)
			h = hd
			if h < 0.0012 {
				col += tr * shadeH(p, rd, f, hid, hq, hitHead, hitArm0, hitArm1)
				if pxPart == 0 {
					if hid == 3 {
						if length(p-PP0) < length(p-PP1) {
							pxPart = 4
						} else {
							pxPart = 5
						}
					} else {
						pxPart = 1
					}
				}
				tr = 0.0
				break
			}
		} else if f > 0.42 {
			h = f - 0.20
		}

		if f < fl {
			if !inFur || k%8 == 0 {
				n = nFAt(p, f, id, hitHead, hitEar, hitArm0, hitArm1, hitBody)
				if !inFur {
					ao = occ(p-n*f, n)
					t -= jit * fl * 0.10
				}
				if Pix <= 0.5 {
					dl := dot(n, KeyD)
					wL := clamp(dl*0.62+0.38, 0.0, 1.0)
					wL *= wL
					lightDiff = mix(AmbD, AmbU, n.y*0.5+0.5)*(0.35+0.65*ao) + KeyC*wL*mix(0.55, 1.0, ao)
					fr := 1.0 - clamp(dot(n, v), 0.0, 1.0)
					rimBack = pow(fr, 5.6) * 1.30 * (0.60 + 0.40*n.y)
					rimCol = mix(RimL, RimC, smoothstep(-0.55, 0.45, n.x))
					upL := clamp(-n.y*0.75+0.25-n.z*0.25, 0.0, 1.0)
					upBase = UpC * Up * upL * upL * 1.6
					ambRim = AmbU * (fr * sqrt(fr) * 0.06)
				}
				inFur = true
			}
			k++
			hh := clamp(f/fl, 0.0, 1.0)
			st := max(0.013, fl*0.150)
			baseP := p - n*f
			baseQ := toL(id, baseP)

			s := 0.5
			den := 1.0
			if Pix > 0.5 {
				if f >= fl*PixCut {
					den = 0.0
				}
			} else {
				q := baseQ
				var nl vec3
				if id == 0 || id == 3 {
					nl = HR * n
				} else if id == 4 || id == 5 {
					nl = getPR(id-4) * n
				} else if Body > 0.5 && id >= 6 {
					nl = bodNormal(n)
				} else {
					nl = toL(id, baseP+n) - q
				}
				dn := vec3(q.x*0.55, -0.75, 0.1)
				dn -= nl * dot(dn, nl)
				q -= dn * hh * hh * fl * 0.95
				s = nz3(q*2.9)*0.70 + nz3(q*1.3+0.3)*0.30
				if f > 0.0 {
					hiDen := s*1.42 - 0.10 - hh*0.92
					if hiDen <= 0.0 {
						den = 0.0
					} else if s*1.42-0.10-hh*(0.92/0.45) >= 1.0/2.8 {
						den = 1.0
					} else {
						big := nz3(q*0.22 + 0.11)
						l := 0.45 + 0.55*smoothstep(0.2, 0.8, big*0.45+s*0.6)
						den = clamp((s*1.42-0.10-hh/l*0.92)*2.8, 0.0, 1.0)
					}
				}
			}

			a := 1.0
			if f > 0.0 {
				if den <= 0.0 {
					a = 0.0
				} else {
					a = 1.0 - exp(-den*st/fl*11.0)
				}
			}
			if a > 0.004 {
				if pxPart == 0 {
					if id == 1 {
						pxPart = 2
					} else if id == 6 || id == 7 {
						pxPart = 3
					} else if id == 4 {
						pxPart = 4
					} else if id == 5 {
						pxPart = 5
					} else {
						pxPart = 1
					}
				}
				alb, mIn := coat(id, baseQ, s)
				if Pix <= 0.5 {
					alb *= 0.80 + 0.42*s
					if id < 2 || id == 3 {
						m := HR * (p - HP)
						if m.z >= 0.72 && m.y < -0.10 && m.y > -0.65 && abs(m.x) < 0.28 {
							alb = lipCoat(alb, m)
						}
					}
				}
				lit := alb
				if mIn <= 0.5 {
					if Pix > 0.5 {
						lit = light(alb, n, v, hh, ao, fl, id)
					} else {
						self := mix(mix(0.62, 0.34, smoothstep(0.03, 0.09, fl)), 1.0, smoothstep(0.0, 0.9, hh))
						cr := smoothstep(0.45, 0.75, alb.g)
						self = mix(self, 1.0, 0.50*cr)
						albL := mix(mix(alb*alb*1.05, alb, 0.35+0.65*ao), alb, cr*0.6)
						if formalFur() {
							// 白毛在下巴这类暗处也保持奶白，不发灰。
							albL *= 1.0 + 0.55*cr*(1.0-ao)
						}
						c := albL * lightDiff * self
						rimMask := rimKeep(id, p)
						pawAo := mix(0.35, 1.0, ao)
						upPaw := 1.0
						if id == 4 || id == 5 {
							pawAo = clamp(ao*2.6-1.6, 0.0, 1.0)
							upPaw = ao * ao * ao * 0.25
						}
						c += (rimCol*1.5 + albL*rimCol*1.2) * (rimBack * rimMask) * (0.25 + 0.75*hh) * pawAo
						c += (albL*0.8 + 0.2) * upBase * (0.4 + 0.6*hh) * upPaw
						lit = c + ambRim*hh
					}
				}
				col += tr * a * lit
				tr *= 1.0 - a
			}
			if tr < 0.015 {
				tr = 0.0
				break
			}
			t += min(st, max(h*0.8, 0.002))
		} else {
			inFur = false
			t += min(max((f-fl)*0.92, 0.004), max(h*0.95, 0.002))
		}
		if t > tEnd {
			break
		}
	}

	alpha := 1.0 - tr
	if Pix > 0.5 && PixCut > 0.5 {
		if alpha <= 0.5 {
			return vec4(0.0)
		}
		col /= alpha
		// 正式配置 128×128 像素遍在 alpha 通道编码部件组（180=头 200=耳 220=身尾 240=左臂爪 255=右臂爪），
		// 保持 > 0.5 命中语义同时供 comp 遍在爪子与头/耳/身交界补 1 格深橙勾边。
		partA := 180.0 / 255.0
		if pxPart == 2 {
			partA = 200.0 / 255.0
		} else if pxPart == 3 {
			partA = 220.0 / 255.0
		} else if pxPart == 4 {
			partA = 240.0 / 255.0
		} else if pxPart == 5 {
			partA = 255.0 / 255.0
		}
		return vec4(sqrt(clamp(col/4.0, vec3(0.0), vec3(1.0))), partA)
	}
	return vec4(sqrt(clamp(col/4.0, vec3(0.0), vec3(1.0))), alpha)
}
`
