// post.go 提供尘粒、泛光模糊与收尾色调映射透明输出的 Kage 着色器源码。
package shaders

// Particles 是尘粒遍的着色器源码。
// 不要画的像素返回全透明而不用 discard：两者画出来一样，但 Windows 的编译器遇到这里的 discard 会报内部错误，光尘整层画不出来。
const Particles = `package main

var Res vec2
var Win vec4

func Fragment(dst vec4, pos vec2) vec4 {
	q := pos/rectSize()*2.0 - 1.0
	P := vec2(instanceData(0), instanceData(1))
	in_ := P.x > Win.x && P.x < Win.x+Win.z && P.y > Win.y && P.y < Win.y+Win.w
	k := instanceData(2)
	vc := vec4(instanceData(3), instanceData(4), instanceData(5), instanceData(6))
	if k > 1.5 {
		if !in_ {
			return vec4(0.0)
		}
		a := vc.a
		if k > 2.5 {
			// 颜料滴是圆的，边缘抗锯齿。
			a *= clamp((1.0-length(q))*rectSize().x*0.5+0.5, 0.0, 1.0)
		}
		return vec4(vc.rgb*a, a)
	}
	if in_ {
		return vec4(0.0)
	}
	r := length(q)
	g := exp(-r*r*7.0) * 1.5 * smoothstep(1.0, 0.6, r)
	cov := image0Sample((P / Res) * image0Size()).a
	add := vc.rgb * vc.a * g * (1.0 - 0.92*cov)
	return vec4(clamp(add/4.0, vec3(0.0), vec3(1.0)), 0.0)
}
`

// Blur 是泛光模糊遍的着色器源码。
const Blur = `package main

var Pxl vec2
var Th float
var HasPt float

func readSrc(uv vec2) vec3 {
	u := clamp(uv, vec2(0.0), vec2(1.0))
	s := image0Sample(u * image0Size())
	c := s.rgb * s.rgb * 4.0
	if HasPt > 0.5 {
		pt := image1Sample(u * image1Size())
		if pt.a > 0.001 {
			c = c*(1.0-pt.a) + pt.rgb
		} else {
			c += pt.rgb * 4.0
		}
	}
	return c
}

func ign(p vec2) float {
	return fract(52.9829189*fract(dot(p, vec2(0.06711056, 0.00583715)))) - 0.5
}

func dither3(p vec2) vec3 {
	q := floor(p)
	return vec3(
		ign(q),
		ign(q+vec2(17.0, 31.0)),
		ign(q+vec2(53.0, 11.0)),
	) / 255.0
}

func Fragment(dst vec4, pos vec2) vec4 {
	u := pos / rectSize()
	// 5 点 Kawase 核（利用硬件双线性 2×2 滤波覆盖原 9 点对角支撑区），节省 44% 全屏泛光采样带宽。
	c := readSrc(u) * 0.28
	c += (readSrc(u+vec2(-1.4, -1.4)*Pxl) +
		readSrc(u+vec2(-1.4, 1.4)*Pxl) +
		readSrc(u+vec2(1.4, -1.4)*Pxl) +
		readSrc(u+vec2(1.4, 1.4)*Pxl)) * 0.18
	if Th > 0.0 {
		l := max(c.r, max(c.g, c.b))
		c *= smoothstep(Th, Th*2.2, l)
	}
	c = min(c, vec3(12.0))
	e := sqrt(clamp(c/4.0, vec3(0.0), vec3(1.0)))
	e = clamp(e+dither3(dst.xy)*step(vec3(1e-5), e), vec3(0.0), vec3(1.0))
	return vec4(e, 1.0)
}
`

// BloomCombine 是泛光合并遍的着色器源码。
const BloomCombine = `package main

func readBloom(idx int, uv vec2) vec3 {
	var v vec4
	if idx == 0 {
		v = image0Sample(uv * image0Size())
	} else if idx == 1 {
		v = image1Sample(uv * image1Size())
	} else if idx == 2 {
		v = image2Sample(uv * image2Size())
	} else {
		v = image3Sample(uv * image3Size())
	}
	return v.rgb * v.rgb * 4.0
}

func Fragment(dst vec4, pos vec2) vec4 {
	uv := pos / rectSize()
	b := readBloom(0, uv)*0.16 +
		readBloom(1, uv)*0.18 +
		readBloom(2, uv)*0.18 +
		readBloom(3, uv)*0.16
	e := sqrt(clamp(b/4.0, vec3(0.0), vec3(1.0)))
	return vec4(e, 1.0)
}
`

// Finish 是收尾遍（色调映射与透明输出）的着色器源码。
const Finish = `package main

var Bloom float
var DimA float
var Veil vec4
var CutoutWin float
var Flat float
var Feather vec4
var PaintOn float
var UIMatch float
var WinStyle float
var Rad float
var Time float
var Res vec2
var Win vec4
var WinA float
var TrafficA vec4
var TrafficB vec4
var HasPt float

func tm(c vec3) vec3 {
	k := max(c.r, max(c.g, c.b))
	S := 0.76
	if k < S {
		return c
	}
	d := 1.0 - S
	n := 1.0 - d*d/(k+d-S)
	c *= n / k
	g := 1.0 - 1.0/(0.15*(k-n)+1.0)
	return mix(c, vec3(n), g)
}

func blendFinDot(c vec3, p vec2, center vec2, rad float, fill vec3, edge vec3, alpha float) vec3 {
	d := length(p-center) - rad
	cov := clamp(0.5-d, 0.0, 1.0) * alpha
	if cov <= 0.001 {
		return c
	}
	ring := smoothstep(-1.6, -0.3, d)
	return mix(c, mix(fill, edge, ring*0.55), cov)
}

func ign(p vec2) float {
	return fract(52.9829189*fract(dot(p, vec2(0.06711056, 0.00583715)))) - 0.5
}

// veilAt 返回桌面压暗在纵向上的浓度：正式开场从屏幕顶边慢慢暗下来，菜单栏下面不留一条亮边。
func veilAt(y float) float {
	if WinStyle > 0.5 {
		return smoothstep(-0.02, 0.34, y)
	}
	return smoothstep(0.0, 0.09, y)
}

func Fragment(dst vec4, pos vec2) vec4 {
	uv := pos / rectSize()
	sc := image0Sample(uv * image0Size())
	c := sc.rgb * sc.rgb * 4.0
	cov := clamp(sc.a, 0.0, 1.0)

	if HasPt > 0.5 {
		pt := image2Sample(uv * image2Size())
		if pt.a > 0.001 {
			c = c*(1.0-pt.a) + pt.rgb
			cov = cov*(1.0-pt.a) + pt.a
		} else {
			c += pt.rgb * 4.0
		}
	}

	P := uv * Res
	in_ := step(Win.x, P.x) * step(P.x, Win.x+Win.z) * step(Win.y, P.y) * step(P.y, Win.y+Win.w) * clamp(WinA, 0.0, 1.0)
	isPixFox := WinStyle > 0.5 && sc.a > 0.968 && sc.a < 0.992
	if isPixFox {
		cov = 1.0
	}
	if Bloom > 0.001 && !isPixFox {
		bv := image1Sample(uv * image1Size()).rgb
		b := bv * bv * 4.0
		k := Bloom * mix(1.0, 0.45, in_) * (1.0 - Flat*in_)
		if WinStyle > 0.5 {
			// 白窗口的泛光只落在桌面上，不蒙在狐狸身上：否则紧贴窗沿的毛绒部分发白发虚，和窗里的像素部分像两截。
			k *= 1.0 - 0.85*cov*(1.0-in_)
		}
		c += b * k
	}
	cMax := max(c.r, max(c.g, c.b))
	if cMax > 1e-6 && (cov > 0.005 || cMax > 0.00055) {
		// 窗口内随跳跃进度逐步撤掉亮部压缩与颗粒，交给真窗口前底色已经一致。
		flat := Flat * in_
		c = pow(max(mix(tm(c), min(c, vec3(1.0)), flat), vec3(0.0)), vec3(1.0/2.2))
		if !isPixFox && flat < 0.999 {
			c += ign(floor(P)+vec2(Time*17.0, Time*31.0)) / 255.0
		}
	} else {
		c = vec3(0.0)
	}

	c = max(c-0.035*(1.0-cov), vec3(0.0))
	a := max(cov, max(c.r, max(c.g, c.b)))
	veil := (1.0 - a) * DimA * veilAt(P.y/Res.y)
	outA := a + veil
	outC := min(c, vec3(1.0)) + Veil.rgb*veil

	needWinMask := (UIMatch > 0.001 && WinA > 0.001) || (WinStyle > 0.5 && CutoutWin < 0.001 && WinA > 0.001 && WinA < 0.999) || CutoutWin > 0.001
	if needWinMask {
		q := abs(P-Win.xy-Win.zw*0.5) - Win.zw*0.5 + Rad
		sdWin := length(max(q, vec2(0.0))) + min(max(q.x, q.y), 0.0) - Rad
		wMask := clamp(0.5-sdWin, 0.0, 1.0)
		if wMask > 0.001 {
			if UIMatch > 0.001 && WinA > 0.001 {
				wu := clamp((P-Win.xy)/Win.zw, vec2(0.0), vec2(1.0))
				uiRaw := image3Sample(wu * image3Size()).rgb
				if TrafficB.y > 0.5 && TrafficB.z < 0.5 {
					rad := max(TrafficB.x*Win.w, 1.0)
					cy := Win.y + TrafficA.w*Win.w
					if abs(P.y-cy) <= rad+4.0 && P.x >= Win.x+TrafficA.x*Win.z-rad-4.0 && P.x <= Win.x+TrafficA.z*Win.z+rad+4.0 {
						uiRaw = blendFinDot(uiRaw, P, vec2(Win.x+TrafficA.x*Win.z, cy), rad, vec3(1.000, 0.373, 0.341), vec3(0.840, 0.240, 0.210), 1.0)
						uiRaw = blendFinDot(uiRaw, P, vec2(Win.x+TrafficA.y*Win.z, cy), rad, vec3(0.996, 0.737, 0.180), vec3(0.840, 0.580, 0.100), 1.0)
						uiRaw = blendFinDot(uiRaw, P, vec2(Win.x+TrafficA.z*Win.z, cy), rad, vec3(0.157, 0.784, 0.251), vec3(0.100, 0.630, 0.160), 1.0)
					}
				}
				m := wMask * UIMatch
				fq := abs(wu-Feather.xy-Feather.zw*0.5) - Feather.zw*0.59
				if PaintOn > 0.0 && max(fq.x, fq.y) < 0.0 {
					// 羽毛已经涂上颜色，不能被灰色羽毛的首页截图盖回去。
					m = 0.0
				}
				if WinStyle < 0.5 {
					m *= max(WinA, 0.0)
				}
				outC = mix(outC, uiRaw, m)
				outA = mix(outA, 1.0, m)
			}
			if WinStyle > 0.5 && CutoutWin < 0.001 && WinA > 0.001 && WinA < 0.999 {
				dimBase := DimA * veilAt(P.y/Res.y)
				winC := outC*WinA + Veil.rgb*dimBase*(1.0-WinA)
				winA := WinA + dimBase*(1.0-WinA)
				outC = mix(outC, winC, wMask)
				outA = mix(outA, winA, wMask)
			}
			if CutoutWin > 0.001 {
				cutMask := wMask * CutoutWin
				outC *= 1.0 - cutMask
				outA *= 1.0 - cutMask
			}
		}
	}
	return vec4(outC, clamp(outA, 0.0, 1.0))
}
`
