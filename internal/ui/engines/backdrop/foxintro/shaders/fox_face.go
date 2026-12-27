// fox_face.go 提供正式开场毛绒狐狸的五官：眼睑与眼球、鼻头、嘴线与嘴角，以及五官四周的毛。
package shaders

// foxShaderFace 是五官的着色器源码段；样片比对模式沿用样片的画法，不受这里影响。
//
// 毛绒遍的分辨率不高，硬边直接相接会出锯齿，所以五官与毛相接的地方都先柔和地暗下去再接上。
const foxShaderFace = `
// lipCurve 返回正式开场上唇线的高度，越过嘴角后顺势上扬；每步都要算，所以正弦用有理式近似。
func lipCurve(x float) float {
	u := min(abs(x)/LipWVal, 1.2)
	v := u * (1.17 - 0.17*u)
	b := v * (1.0 - v)
	return -0.352 - 0.80*b/(5.0-4.0*b) + lipRise(x)*u*u*u + 0.010*Mouth.x
}

// lipRise 返回一侧嘴角上扬的高度。
func lipRise(x float) float {
	return 0.012 + 0.030*Mouth.y*(1.0+0.9*mix(-1.0, 1.0, step(0.0, x))*Mouth.z)
}

// mouthHole 返回到口腔开口的距离，lip 为该处上唇线高度；下唇往两边收成尖角。
func mouthHole(h vec3, lip float) float {
	w := LipWVal * 0.95
	u := h.x / w
	r := sqrt(max(1.0-u*u, 0.0))
	yb := -0.3586 + 0.857*lipRise(h.x) + 0.010*Mouth.x - (0.012+0.175*Mouth.x)*r*sqrt(r)
	return max(max(h.y-lip, (yb-h.y)*0.85), abs(h.x)-w)
}

// lipCoat 把嘴线与人中画到毛上：中间略粗，往嘴角越来越细；两边嘴角各压出一个浅浅的小窝。
func lipCoat(c vec3, m vec3) vec3 {
	mx := abs(m.x)
	w := LipWVal
	lip := lipY(m.x)
	sl := (lipY(m.x+0.01) - lip) * 100.0
	if !formalFur() {
		lw := mix(0.0125, 0.0060, smoothstep(0.35, 1.0, mx/w))
		on := smoothstep(lw+0.006, lw-0.003, abs(m.y-lip)/sqrt(1.0+min(sl*sl, 9.0))) * smoothstep(w+0.008, w-0.006, mx) * step(0.72, m.z)
		on = max(on, smoothstep(0.0145, 0.006, mx)*step(-0.356, m.y)*step(m.y, -0.27)*step(0.9, m.z))
		return mix(c, drkCol(), on*0.9)
	}
	lw := mix(0.0115, 0.0035, smoothstep(0.25, 1.05, mx/w))
	on := smoothstep(lw+0.0065, lw-0.0035, abs(m.y-lip)/sqrt(1.0+min(sl*sl, 9.0))) * smoothstep(w+0.014, w-0.030, mx)
	on = max(on, smoothstep(0.0150, 0.0035, mx)*smoothstep(-0.364, -0.350, m.y)*step(m.y, -0.25)*0.9)
	if Mouth.x > 0.02 {
		on = max(on, smoothstep(0.015, 0.001, mouthHole(m, lip))*smoothstep(w*0.93, w*0.93-0.050, mx))
	}
	dd := vec2(mx-w-0.004, m.y+0.356-lipRise(m.x)-0.010*Mouth.x)
	c *= mix(vec3(1.0), vec3(0.70, 0.46, 0.38), 0.75*exp(-dot(dd, dd)*1500.0))
	under := smoothstep(0.075, 0.0, lip-m.y) * step(m.y, lip) * smoothstep(w, w*0.4, mx)
	c *= mix(vec3(1.0), vec3(0.80, 0.64, 0.56), 0.55*under)
	return mix(c, vec3(0.085, 0.026, 0.018), on*0.94)
}

// mouthRim 返回口腔内壁往外多算的一圈宽度；正式开场往嘴角逐渐收到零，嘴角才是尖的。
func mouthRim(q vec3) float {
	if !formalFur() {
		return 0.012
	}
	return 0.014*smoothstep(LipWVal*0.96, LipWVal*0.55, abs(q.x)) - 0.002
}

// faceFur 返回五官四周的毛长比例：贴着眼眶、鼻头和嘴边的毛又短又密，不会一撮撮切进五官里。
func faceFur(h vec3, ne float) float {
	if Pix > 0.5 {
		return 1.0
	}
	if !formalFur() {
		if Mouth.x > 0.02 {
			return mix(0.10, 1.0, smoothstep(-0.01, 0.10, mouF(h)))
		}
		return 1.0
	}
	if h.z < 0.55 {
		return 1.0
	}
	k := mix(0.55, 1.0, smoothstep(1.00, 1.45, ne))
	if h.z > 0.72 && h.y < -0.10 && h.y > -0.72 && abs(h.x) < 0.32 {
		lip := lipCurve(h.x)
		k = min(k, mix(0.30, 1.0, smoothstep(0.0, 0.085, max(abs(h.y-lip), abs(h.x)-LipWVal))))
		if Mouth.x > 0.02 {
			k *= mix(0.10, 1.0, smoothstep(-0.01, 0.10, mouthHole(h, lip)))
		}
		k *= mix(0.45, 1.0, smoothstep(1.0, 1.7, noseM(h)))
	}
	return k
}

// noseM 返回该处离鼻头中心的归一化距离，1 为鼻头边缘。
func noseM(h vec3) float {
	return length(vec2(h.x/0.112, (h.y-Snif+0.232)/0.074))
}

// lidInk 返回眼线浓度：样片模式睁眼时描一圈；眯眼时是一道弯弯的弧，正式开场两头收尖。返回 2 表示整格填满。
func lidInk(q vec3, id int) float {
	if id != 3 && formalFur() {
		return 0.0
	}
	e := eyeL(q)
	er := erVec()
	m := length(e.xy / er.xy)
	if m >= 1.22 {
		return 0.0
	}
	up := Lid.y
	lo := Lid.w
	sg := -1.0
	if q.x < 0.0 {
		up = Lid.x
		lo = Lid.z
		sg = 1.0
	}
	if id != 3 {
		if coarsePix() {
			return 0.0
		}
		return 0.82 * smoothstep(1.20, 1.02, m) * step(0.0, e.z+0.1) * smoothstep(0.0, 0.35, up)
	}
	cu := mix(-0.13, 0.36, up) + e.x*sg*mix(0.10, -0.26, Mouth.z)*mix(1.0, up, 1.0-Mouth.z) + (1.0-up)*(mix(1.6, -2.3, lo)*e.x*e.x-0.06+0.20*lo)
	if coarsePix() {
		if m < 1.0 && abs(e.y-cu) < mix(0.085, 0.0, up) {
			return 2.0
		}
		return 0.0
	}
	wide := mix(0.056+0.012*lo, 0.034, up)
	if formalFur() {
		// 睁大眼时眼皮贴着眼眶，由 faceCoat 的眼线接手，这里淡出。
		wide *= mix(0.92, 0.10, smoothstep(0.35, 1.16, abs(e.x)/er.x))
		return 0.90 * smoothstep(wide, wide*0.45, abs(e.y-cu)) * smoothstep(1.21, 1.10, m) * smoothstep(0.96, 0.62, up)
	}
	return 0.82 * smoothstep(wide, 0.014, abs(e.y-cu)) * smoothstep(1.10, 0.92, m)
}

// lidSnap 返回眼睛快睁圆时眼皮再往上收的量，免得眼眶上沿露出一小条断断续续的眼皮边。
func lidSnap(up float) float {
	if !formalFur() {
		return 0.0
	}
	return 0.30 * smoothstep(0.78, 0.94, up)
}

// lidBlend 返回眼皮融进脸的宽度；正式开场在计算范围 lim 的边缘逐渐收掉，闭眼时脸颊和下巴上不会留下一道划痕。
func lidBlend(h vec3, e vec3, lim float) float {
	k := 0.13 * lidCZ(h)
	if formalFur() {
		k *= smoothstep(1.0, 0.70, length(e)/lim)
	}
	return 0.002 + k
}

// eyeSocket 在脸上给眼睛让出一个完整的椭圆眼眶，嘴边鼓起的毛不会斜着切掉内眼角；闭眼时眼眶收起。
func eyeSocket(d float, h vec3, e vec3) float {
	if !formalFur() || d > 0.25 || dot(e.xy, e.xy) > 0.16 {
		return d
	}
	s := elInv(vec3(e.xy, min(e.z, 0.0)), vec3(3.73134328, 3.21543408, 5.52486188), vec3(13.92292270, 10.33901635, 30.52409877))
	return smax(d, -s-0.30*smoothstep(0.80, 0.10, lidUp(h)), 0.045)
}

// faceCoat 给五官四周的毛补上过渡色：眼眶一圈深棕眼线、眼窝的浅影、鼻头底下的接触阴影。
func faceCoat(c vec3, q vec3, ink float) vec3 {
	if !formalFur() || q.z < 0.15 {
		return c
	}
	c = mix(c, vec3(0.085, 0.026, 0.018), ink)
	e := eyeL(q)
	er := erVec()
	m := length(e.xy / er.xy)
	if m < 1.45 && e.z > -0.12 {
		open := smoothstep(0.62, 0.98, mix(Lid.y, Lid.x, step(q.x, 0.0))) * smoothstep(0.88, 0.97, m)
		top := smoothstep(-0.25, 0.55, e.y/er.y)
		c *= mix(vec3(1.0), vec3(0.78, 0.58, 0.48), 0.45*open*smoothstep(1.45, 1.02, m))
		c = mix(c, vec3(0.20, 0.062, 0.030), open*mix(0.66, 0.90, top)*smoothstep(mix(1.095, 1.150, top), 0.990, m))
	}
	if q.z > 0.75 {
		nd := noseM(q)
		low := smoothstep(-0.18, -0.30, q.y-Snif)
		c = mix(c, vec3(0.30, 0.105, 0.060), mix(0.45, 0.72, low)*smoothstep(mix(1.45, 1.75, low), 0.95, nd))
	}
	return whiskerDots(c, q)
}

// faceEye 画眼球：e 为归一化眼球坐标，g 为视线方向，f 为到眼皮或脸的距离，up 为上眼皮高度。
func faceEye(q vec3, e vec3, g vec3, nv float, dl float, f float, up float) vec3 {
	a := acos(clamp(dot(e, g), -1.0, 1.0))
	d := e.xy - g.xy
	ang := atan2(d.y, d.x)
	u := a / 1.16
	low := pow(clamp(0.56-d.y*0.85, 0.0, 1.0), 1.4)

	// 虹膜：上深下亮的琥珀色，粗细两层放射纹，靠瞳孔一圈透亮，外缘一圈深色。
	fib := 0.5 + 0.5*sin(ang*46.0+3.0*sin(ang*9.0))
	fib2 := 0.5 + 0.5*sin(ang*19.0+4.0*sin(ang*5.0)+6.0*u)
	pLo := 0.56 + 0.18*clamp(Pupil, 0.0, 1.2)
	pHi := pLo + 0.10
	iris := mix(vec3(0.17, 0.046, 0.013), vec3(1.34, 0.52, 0.065), low)
	iris *= 0.70 + 0.30*fib*smoothstep(0.50, 0.85, u) + 0.24*fib2
	iris += vec3(0.42, 0.17, 0.025) * low * smoothstep(0.13, 0.0, abs(u-pHi-0.03))
	iris = mix(iris, vec3(0.060, 0.018, 0.009), smoothstep(0.80, 0.98, u))
	iris = mix(vec3(0.010, 0.005, 0.005), iris, smoothstep(pLo, pHi, u))

	// 眼白：不是一片死白，靠近眼皮处透出暖暖的影子，眼球才显得是圆的、嵌在眼窝里。
	scl := mix(vec3(0.66, 0.46, 0.36), vec3(1.0, 0.955, 0.91), smoothstep(0.015, 0.085, f))
	c := mix(iris, scl, smoothstep(0.96, 1.05, u))

	lid := smoothstep(0.0, 0.20, up+0.03-q.y)
	c *= mix(vec3(0.34, 0.27, 0.25), vec3(1.0), lid) * (AmbU*0.50 + AmbD*0.25 + KeyC*(0.55+0.45*max(dl, 0.0)))

	// 湿润感：上方一片柔和的天光，边缘淡淡一圈，加一大一小两点高光。
	hc := e.xy - g.xy*0.55
	sky := smoothstep(0.62, 0.10, length((hc-vec2(-0.08, 0.30))*vec2(0.85, 1.15)))
	o := c + AmbU*(0.10*sky+0.28*pow(1.0-nv, 4.0))*lid
	o = mix(o, KeyC*1.9+0.35, 0.97*smoothstep(0.140, 0.108, length((hc-vec2(-0.24, 0.34))*vec2(0.90, 0.76))))
	o = mix(o, KeyC*1.1+0.2, 0.78*smoothstep(0.080, 0.050, length(hc-vec2(0.25, -0.27))))

	// 眼线：越靠眼皮越深，上粗下细；下眼皮内侧留一道细细的水光。
	top := smoothstep(-0.35, 0.50, e.y)
	wide := mix(0.022, 0.044, top)
	x := f - 0.014
	o = mix(vec3(0.105, 0.034, 0.020), o, smoothstep(0.0, wide, x)*smoothstep(0.04, 0.30, nv))
	wet := smoothstep(wide*0.55, wide, x) * smoothstep(wide+0.026, wide+0.004, x) * smoothstep(0.18, 0.32, up)
	return o + KeyC*0.20*wet*(1.0-top)*max(dl+0.25, 0.0)
}

// faceNose 画鼻头：上面一片柔和的湿润高光，鼻孔小而圆、朝外下方，和毛相接处自然暗下去。
func faceNose(q vec3, n vec3, r vec3, nv float, dl float, f float) vec3 {
	ax := abs(q.x)
	y := q.y - Snif
	hole := smoothstep(1.25, 0.60, length(vec2((ax-0.053)/0.027, (y+0.254+0.28*(ax-0.053))/0.0150)))
	grain := nz3(q*3.7)
	c := mix(vec3(0.070, 0.024, 0.021), vec3(0.150, 0.056, 0.047), smoothstep(-0.29, -0.18, y)) * (0.86 + 0.28*grain)
	c *= AmbU*1.05 + KeyC*(0.26+0.95*max(dl, 0.0))
	c *= 1.0 - 0.45*smoothstep(0.012, 0.002, ax)*smoothstep(-0.245, -0.275, y)
	c *= 1.0 - 0.86*hole
	hl := max(dot(r, normalize(vec3(-0.16, 0.74, 0.66))), 0.0)
	c += KeyC * (pow(hl, 7.0)*0.10 + smoothstep(0.90, 0.985, hl)*0.34) * (1.0 - hole)
	c += RimC * pow(1.0-nv, 3.0) * 0.10
	return mix(vec3(0.060, 0.020, 0.014), c, smoothstep(0.004, 0.040, f))
}

// tongueHide 返回舌头往下藏的距离：正式开场嘴只张一条缝时不露舌头，免得看着像嘴里有个红点。
func tongueHide() float {
	if !formalFur() {
		return 0.0
	}
	return 0.10 * smoothstep(0.55, 0.25, Mouth.x)
}

// faceTongue 画舌头：中间一道浅沟，靠里暗、靠外亮，带一点湿润的高光。
func faceTongue(q vec3, r vec3, dl float) vec3 {
	c := mix(vec3(0.62, 0.095, 0.095), vec3(0.98, 0.245, 0.205), smoothstep(0.88, 1.0, q.z))
	c *= 1.0 - 0.28*smoothstep(0.020, 0.0, abs(q.x))
	c *= AmbU*0.5 + AmbD*0.4 + KeyC*(0.35+0.5*max(dl, 0.0))
	return c + KeyC*pow(max(dot(r, KeyD), 0.0), 16.0)*0.22
}
`
