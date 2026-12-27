// comp.go 提供主合成（comp）遍的 Kage 着色器源码。
package shaders

// CompSc 是主合成遍的着色器源码，由各段子程序拼成。
const CompSc = compScHeadSource + compScSeamSource + compScSpaceSource + compScPixelSource + compScHomeSource + compScBodySource

const compScHeadSource = `package main

var Res vec2
var Scale float
var Win vec4
var Rad float
var WinA float
var Bow vec4
var BowC vec2
var Grid vec3
var PixOn float
var Rip0 vec4
var Rip1 vec4
var Rip2 vec4
var Rev vec3
var Blank vec3
var Seam float
var BgRect vec4
var GlRect vec4
var HasUI float
var WinStyle float
var ShadowA float
var ContentA vec4
var LayoutNorm vec4
var MaskRect vec4
var Feather vec4
var Paint vec4
var FeatherTex vec4
var TrafficA vec4
var TrafficB vec4
var FoxBox vec4
var PxBox vec4

func ign(p vec2) float {
	return fract(52.9829189*fract(dot(p, vec2(0.06711056, 0.00583715)))) - 0.5
}

func dither3(p vec2) vec3 {
	d := ign(floor(p)) / 255.0
	return vec3(d, -d, d)
}

func hs(p vec2) float {
	return fract(sin(dot(p, vec2(41.3, 289.1))) * 43758.5453)
}

func lin(c vec3) vec3 {
	return pow(max(c, vec3(0.0)), vec3(2.2))
}

func spec(u float) vec3 {
	r := 1.05*exp(-pow((u-0.80)/0.20, 2.0)) + 0.34*exp(-pow((u-0.06)/0.11, 2.0))
	g := 0.92 * exp(-pow((u-0.53)/0.175, 2.0))
	b := 1.05 * exp(-pow((u-0.23)/0.145, 2.0))
	return vec3(r, g, b)
}

func bow(p vec2) vec3 {
	if Bow.z < 0.002 {
		return vec3(0.0)
	}
	q := p - BowC
	r := length(q)
	u := (r - Bow.x) / Bow.y
	if u < -0.6 || u > 1.6 {
		return vec3(0.0)
	}
	a := atan2(q.x, q.y)
	e := smoothstep(-0.35, 0.30, u) * smoothstep(1.35, 0.70, u) * (0.72 + 0.28*sin(a*3.0+1.1))
	c := spec(clamp(u, 0.0, 1.0))
	c = mix(vec3(dot(c, vec3(0.33))), c, 0.80) + 0.10
	return c * e * Bow.z
}

func sdr(p vec2, b vec4, r float) float {
	q := abs(p-b.xy-b.zw*0.5) - b.zw*0.5 + r
	return length(max(q, vec2(0.0))) + min(max(q.x, q.y), 0.0) - r
}

func snap(c vec3) vec3 {
	pal := [14]vec3{
		vec3(0.965, 0.537, 0.231),
		vec3(0.902, 0.435, 0.157),
		vec3(0.824, 0.329, 0.106),
		vec3(0.60, 0.20, 0.07),
		vec3(1.0, 0.945, 0.867),
		vec3(0.957, 0.816, 0.651),
		vec3(1.0, 0.64, 0.61),
		vec3(0.21, 0.125, 0.12),
		vec3(1.0, 1.0, 1.0),
		vec3(0.98, 0.70, 0.30),
		vec3(0.66, 0.22, 0.17),
		vec3(0.85, 0.62, 0.50),
		vec3(0.42, 0.22, 0.12),
		vec3(1.0, 0.72, 0.45),
	}
	best := 9.0
	out := c
	for i := 0; i < 14; i++ {
		d := (pal[i] - c) * vec3(0.9, 1.2, 0.8)
		k := dot(d, d)
		if k < best {
			best = k
			out = pal[i]
		}
	}
	return out
}

func sampleFox(upCoord vec2) vec4 {
	uv := vec2(upCoord.x/Res.x, 1.0-upCoord.y/Res.y)
	v := image0Sample(uv * image0Size())
	return vec4(v.rgb*v.rgb*4.0, v.a)
}

func fetchPx(gi ivec2) vec4 {
	if gi.x < 0 || gi.y < 0 || gi.x >= 128 || gi.y >= 128 {
		return vec4(0.0)
	}
	v := image1At(vec2(float(gi.x)+0.5, 127.5-float(gi.y)))
	return vec4(v.rgb*v.rgb*4.0, v.a)
}

func sampleBgGl(uv vec2, rect vec4) vec3 {
	lx := clamp(uv.x*rect.z, 0.5, rect.z-0.5)
	ly := clamp((1.0-uv.y)*rect.w, 0.5, rect.w-0.5)
	v := image2Sample(vec2(rect.x+lx, rect.y+ly))
	return v.rgb * v.rgb * 4.0
}

func sampleUI(wu vec2) vec3 {
	v := image3Sample(clamp(wu, vec2(0.0), vec2(1.0)) * image3Size())
	return lin(v.rgb)
}

func blendTrafficDot(w vec3, p vec2, center vec2, rad float, fill vec3, edge vec3, alpha float) vec3 {
	d := length(p-center) - rad
	cov := clamp(0.5-d, 0.0, 1.0) * alpha
	if cov <= 0.001 {
		return w
	}
	ring := smoothstep(-1.6, -0.3, d)
	col := mix(fill, edge, ring*0.55)
	return mix(w, col, cov)
}

func drawTrafficLightsLinear(w vec3, p vec2, W vec4, ta vec4, tb vec4, isLight float) vec3 {
	if tb.y < 0.5 || tb.w < 0.001 {
		return w
	}
	if tb.z < 0.5 {
		rad := max(tb.x*W.w, 1.0)
		cy := W.y + ta.w*W.w
		if abs(p.y-cy) > rad+4.0 || p.x < W.x+ta.x*W.z-rad-4.0 || p.x > W.x+ta.z*W.z+rad+4.0 {
			return w
		}
		// 线性空间轻度补偿 fin 的 tm 压缩，确保三圆点在窗口出现到交接全程鲜明清晰（预计算 sRGB^2.2 常量）。
		w = blendTrafficDot(w, p, vec2(W.x+ta.x*W.z, cy), rad, vec3(1.080, 0.123, 0.101), vec3(0.681, 0.043, 0.032), tb.w)
		w = blendTrafficDot(w, p, vec2(W.x+ta.y*W.z, cy), rad, vec3(1.071, 0.552, 0.025), vec3(0.681, 0.302, 0.006), tb.w)
		w = blendTrafficDot(w, p, vec2(W.x+ta.z*W.z, cy), rad, vec3(0.018, 0.614, 0.050), vec3(0.006, 0.362, 0.018), tb.w)
		return w
	}
	// Windows 右上角标题栏最小化 / 最大化 / 关闭极简按钮。
	titleH := max(LayoutNorm.y*W.w, 12.0*Scale)
	if p.y < W.y || p.y > W.y+titleH || p.x < W.x+W.z-138.0*Scale {
		return w
	}
	btnW := 46.0 * Scale
	cy := W.y + titleH*0.5
	glyph := vec3(0.718, 0.755, 0.832)
	if isLight > 0.5 {
		glyph = vec3(0.036, 0.043, 0.061)
	}
	// 最小化横线
	cMin := vec2(W.x+W.z-btnW*2.5, cy)
	dMin := max(abs(p.x-cMin.x)-5.0*Scale, abs(p.y-cMin.y)-0.65*Scale)
	w = mix(w, glyph, clamp(0.5-dMin, 0.0, 1.0)*tb.w*0.85)
	// 最大化方框
	cMax := vec2(W.x+W.z-btnW*1.5, cy)
	qMax := abs(p-cMax) - vec2(4.5*Scale)
	dMax := abs(max(qMax.x, qMax.y)) - 0.65*Scale
	w = mix(w, glyph, clamp(0.5-dMax, 0.0, 1.0)*tb.w*0.85)
	// 关闭叉号
	cCls := vec2(W.x+W.z-btnW*0.5, cy)
	dp := p - cCls
	d1 := abs(dp.x-dp.y) * 0.70710678
	d2 := abs(dp.x+dp.y) * 0.70710678
	dCls := max(min(d1, d2)-0.65*Scale, max(abs(dp.x), abs(dp.y))-4.8*Scale)
	w = mix(w, glyph, clamp(0.5-dCls, 0.0, 1.0)*tb.w*0.85)
	return w
}
`

const compScBodySource = `
func Fragment(dst vec4, pos vec2) vec4 {
	P := dst.xy
	up := vec2(dst.x, Res.y-dst.y)
	W := Win
	dsp := vec2(0.0)
	wave := vec4(0.0)
	waveCol := vec3(0.0)
	if WinStyle > 0.5 {
		v0, c0 := spaceWave(P, Rip0)
		v1, c1 := spaceWave(P, Rip1)
		v2, c2 := spaceWave(P, Rip2)
		wave = v0 + v1 + v2
		waveCol = c0 + c1 + c2
		dsp = wave.xy + jellyDisp(P)
	} else {
		dsp = rippleDisp(P, Rip0) + rippleDisp(P, Rip1) + rippleDisp(P, Rip2)
	}

	Q := P - dsp
	sd := sdr(Q, W, Rad)
	winShape := clamp(0.5-sd, 0.0, 1.0)
	// WinStyle > 0.5 时在 comp 中以完整不透明度绘制整张窗口画面，交由 fin 在 sRGB 预乘空间按 WinA 淡入，
	// 避免线性空间半透明再经 tm + 1/2.2 伽马编码导致窗口过渡帧被漂白发亮。
	in_ := winShape * WinA
	if WinStyle > 0.5 {
		if WinA > 0.001 {
			in_ = winShape
		} else {
			in_ = 0.0
		}
	}
	wb := Res.y - (W.y + W.w)
	Qu := vec2(Q.x, Res.y-Q.y)

	c := vec3(0.0)
	cov := 0.0
	fx := vec4(0.0)
	if up.x >= FoxBox.x && up.x <= FoxBox.z && up.y >= FoxBox.y && up.y <= FoxBox.w {
		if in_ < 0.9999 || (WinStyle > 0.5 && PixOn > 0.5 && up.y < wb) {
			if WinStyle > 0.5 {
				fx = sampleFoxSmooth(up)
			} else {
				fx = sampleFox(up)
			}
		}
	}
	if in_ < 0.9999 {
		bg := sampleBgGl(up/Res, BgRect) + bow(up)
		shA := 0.0
		if sd > 0.0 {
			if WinStyle > 0.5 {
				if ShadowA > 0.001 && sd < 110.0*Scale {
					// 真实窗口轻投影：近处轻接触影 + 远处柔和扩散影，遵循窗口圆角，随 ShadowA 慢半拍生长。
					contact := 0.0
					if sd < 42.0*Scale {
						sh0 := sdr(Q-vec2(0.0, 5.0*Scale), W+vec4(2.0, 0.0, -4.0, -2.0)*Scale, Rad) / Scale
						if ContentA.w < 0.5 {
							contact = 0.14 * exp(-max(sh0, 0.0)/7.0)
						} else {
							contact = 0.09 * exp(-max(sh0, 0.0)/6.0)
						}
					}
					sh1 := sdr(Q-vec2(0.0, 16.0*Scale), W+vec4(6.0, 0.0, -12.0, -4.0)*Scale, Rad) / Scale
					ambient := 0.14 * exp(-max(sh1, 0.0)/24.0)
					if ContentA.w < 0.5 {
						ambient = 0.24 * exp(-max(sh1, 0.0)/28.0)
					}
					shA = (contact + ambient) * ShadowA
				}
			} else if WinA > 0.001 && sd < 180.0*Scale {
				sh := sdr(P-vec2(0.0, 26.0*Scale), W+vec4(10.0, 0.0, -20.0, -8.0)*Scale, Rad) / Scale
				shA = 0.50 * WinA * exp(-max(sh, 0.0)/46.0)
			}
		}
		cov = shA
		bg *= 1.0 - shA

		c = bg*(1.0-fx.a) + fx.rgb
		cov = cov*(1.0-fx.a) + fx.a
	}
	isPixFox := false

	if in_ > 0.0 {
		var w vec3
		wu := (Q - W.xy) / W.zw

		glassFade := 1.0
		if WinStyle > 0.5 {
			glassFade = 0.0
			splitX := LayoutNorm.x
			sideMask := smoothstep(splitX-0.002, splitX+0.002, wu.x)

			if HasUI > 0.5 {
				inMask := wu.x >= MaskRect.x && wu.x <= MaskRect.z && wu.y >= MaskRect.y && wu.y <= MaskRect.w
				if inMask {
					mainBg := sampleUI(vec2(mix(splitX, 1.0, 0.5), 0.14))
					w = revealHome(wu, mainBg)
				} else {
					// 标题栏、三圆点、侧栏、羽毛与外框作为一整张画面同步出现，内容与外框不透明度始终相同。
					if wave.w > 0.01 {
						w = sampleUISplit(wu, wave.xy*0.16/W.zw)
					} else {
						w = sampleUI(wu)
					}
				}
				if (Paint.x > 0.0 && FeatherTex.z > 0.5) || LayoutNorm.w != 0.0 {
					w = paintFeather(w, wu, sampleUI(vec2(mix(splitX, 1.0, 0.5), 0.14)))
				}
			} else {
				sideFallback := lin(Blank) * 0.92
				mainFallback := lin(Blank)
				if ContentA.w > 0.5 {
					sideFallback = vec3(0.832, 0.842, 0.873)
					mainFallback = vec3(0.914, 0.918, 0.935)
				}
				w = mix(sideFallback, mainFallback, sideMask)
			}

			// 狐狸身后的光从窗口下沿往上漫入到约一半高度散掉，侧栏与主区域按同一片光连续照过、不产生交界竖边；
			// 浅色主题上半部分保持干净的浅白；狐狸跃入、界面变实时（ContentA.z 归 0）平滑退回真首页原色。
			if ContentA.z > 0.001 {
				warmY := pow(smoothstep(0.46, 1.0, wu.y), 1.45)
				warmX := 0.68 + 0.32*exp(-pow((wu.x-0.55)/0.40, 2.0))
				if ContentA.w > 0.5 {
					coolY := smoothstep(0.58, 0.0, wu.y)
					// 轻微压低纯白峰值避免死白并防止触发泛光，同时赋予上半区干净的浅白与下半区克制的暖光。
					baseScale := mix(1.0, 0.990, ContentA.z)
					coolTint := mix(vec3(1.0), vec3(0.996, 0.992, 0.988), coolY*0.65*ContentA.z)
					warmTint := mix(vec3(1.0), vec3(1.010, 0.945, 0.890), warmY*warmX*0.80*ContentA.z)
					w = w * baseScale * coolTint * warmTint
					w += vec3(0.040, 0.028, 0.016) * pow(smoothstep(0.70, 1.0, wu.y), 1.6) * warmX * ContentA.z
				} else {
					w += vec3(0.018, 0.010, 0.005) * warmY * warmX * ContentA.z
				}
			}

			w = drawTrafficLightsLinear(w, Q, W, TrafficA, TrafficB, ContentA.w)
			w = spaceTint(w, wave.z, wave.w, waveCol, ContentA.w)
		} else {
			gl := sampleBgGl(Qu/Res, GlRect) + bow(Qu)*0.16
			w = gl + lin(Blank)*0.80
			if HasUI > 0.5 {
				glassFade = 1.0 - smoothstep(0.12, 0.48, Rev.z)
				tl := wu * vec2(1180.0, 732.0)
				dl := 0.0
				if tl.x < 236.0 {
					dl = 0.14
				} else if tl.y < 232.0 {
					dl = 0.07
				}
				k := clamp((Rev.z-dl)/0.34, 0.0, 1.0)
				z := pow(2.0, floor(5.999*(1.0-k)))
				uc := tl
				if z > 1.5 {
					uc = (floor(tl/z) + 0.5) * z
				}
				uiCol := sampleUI(uc / vec2(1180.0, 732.0))
				fl := mix(sampleUI(vec2(0.10, 0.92)), sampleUI(vec2(0.60, 0.92)), smoothstep(235.0, 237.0, tl.x))
				w = mix(w, mix(fl, uiCol, smoothstep(0.0, 0.45, k))+gl*0.10*glassFade, smoothstep(0.0, 0.42, Rev.z))
				if tl.x < 84.0 && tl.y < 38.0 {
					u0 := sampleUI(wu)
					sat := max(u0.r, max(u0.g, u0.b)) - min(u0.r, min(u0.g, u0.b))
					w = mix(w, u0, smoothstep(0.10, 0.30, sat))
				}
			}
		}

		if PixOn > 0.5 && WinStyle <= 0.5 {
			cs := Grid.z
			g := (up-Grid.xy)/cs + 64.0
			if g.x >= PxBox.x-2.0 && g.x <= PxBox.z+2.0 && g.y >= PxBox.y-2.0 && g.y <= PxBox.w+2.0 {
				gi := ivec2(floor(g))
				dp := (float(gi.y) + 0.5 - 64.0) + (Grid.y-wb)/cs + (hs(vec2(float(gi.x), float(gi.y)))-0.5)*0.55
				nn := 1.0
				if dp < 0.7 {
					nn = 16.0
				} else if dp < 1.7 {
					nn = 8.0
				} else if dp < 2.8 {
					nn = 4.0
				} else if dp < 4.0 {
					nn = 2.0
				}

				if nn > 1.5 {
					fc := (floor(g*nn) + 0.5) / nn
					px := (fc-64.0)*cs + Grid.xy
					o := cs / nn * 0.27
					t := vec4(0.0)
					t += sampleFox(px + vec2(-o, -o))
					t += sampleFox(px + vec2(-o, o))
					t += sampleFox(px + vec2(o, -o))
					t += sampleFox(px + vec2(o, o))
					t *= 0.25
					if nn > 12.0 {
						t = sampleFox(up)
					} else if nn <= 6.0 {
						if t.a > 0.5 {
							t = vec4(t.rgb/t.a, 1.0)
						} else {
							t = vec4(0.0)
						}
					}
					if nn < 10.0 && t.a > 0.02 {
						c0 := fetchPx(gi)
						if c0.a > 0.5 {
							q := lin(snap(pow(clamp(c0.rgb/c0.a, vec3(0.0), vec3(1.0)), vec3(1.0/2.2))))
							mixK := 0.22
							if nn < 3.0 {
								mixK = 0.92
							} else if nn < 6.0 {
								mixK = 0.60
							}
							t.rgb = mix(t.rgb, q*t.a, mixK)
						} else {
							t.rgb = min(t.rgb, vec3(0.80, 0.24, 0.05)*t.a)
						}
					}
					w = w*(1.0-t.a) + t.rgb
				} else if g.x > 1.0 && g.y > 1.0 && g.x < 127.0 && g.y < 127.0 {
					t := fetchPx(gi)
					if t.a > 0.5 {
						nb := min(
							min(fetchPx(gi+ivec2(1, 0)).a, fetchPx(gi-ivec2(1, 0)).a),
							min(fetchPx(gi+ivec2(0, 1)).a, fetchPx(gi-ivec2(0, 1)).a),
						)
						boost := mix(1.0, 1.20, PixOn-1.0)
						q := snap(pow(clamp(t.rgb/t.a*boost, vec3(0.0), vec3(1.0)), vec3(1.0/2.2)))
						if nb < 0.5 {
							q = mix(vec3(0.55, 0.19, 0.07), vec3(0.824, 0.329, 0.106), PixOn-1.0)
						}
						w = lin(q)
					}
				}
			}
		}

		ed := -sd / Scale
		if WinStyle > 0.5 {
			if ed < 2.0 {
				// 真窗口 1px 克制圆角细轮廓线（像素狐狸穿透底边处会在下方独立层覆盖此线）。
				borderMask := smoothstep(1.25, 0.15, ed)
				if ContentA.w > 0.5 {
					w = mix(w, vec3(0.546, 0.579, 0.646), borderMask*0.42)
				} else {
					w = mix(w, vec3(0.106, 0.119, 0.164), borderMask*0.38)
				}
			}
		} else {
			w += vec3(0.55, 0.62, 0.85) * (0.16 * exp(-ed*1.1) * (0.35 + 0.65*smoothstep(0.9, 0.0, wu.y)) * glassFade)
		}
		c = mix(c, w, in_)
		cov = mix(cov, 1.0, in_)
		// 切口下方若有毛绒狐狸，防止水波轻微下推窗口底边 1–2px 遮住毛绒导致切口出现亮缝。
		if WinStyle > 0.5 && PixOn > 0.5 && up.y < wb && fx.a > 0.01 {
			c = c*(1.0-fx.a) + fx.rgb
			cov = cov*(1.0-fx.a) + fx.a
		}
	}

	// 正式配置像素狐狸独立正交网格层：
	// 1) 屏幕边界严格采用未扭曲网格 baseCell = floor((up - Grid.xy) / cs) 与水平底边 up.y >= wb，
	//    确保每个像素格永远是横平竖直的完整正方形；
	// 2) 水波不挪动狐狸的像素格：相邻格挪动不一致会让轮廓线断开；
	// 3) 第 0 格紧贴切口下方毛绒截面精准对齐（≤ 0.5 格），既不漏掉刚碰边的爪尖/耳尖，也不多扩出凸边。
	if WinStyle > 0.5 && PixOn > 0.5 && WinA > 0.001 && up.y >= wb && sdr(P, W, Rad) <= 0.0 {
		cs := Grid.z
		baseCell := floor((up - Grid.xy) / cs)
		if baseCell.x >= floor(PxBox.x)-3.0 && baseCell.x <= ceil(PxBox.z)+3.0 &&
			baseCell.y >= floor(PxBox.y)-3.0 && baseCell.y <= ceil(PxBox.w)+3.0 {
			cellCenterUp := Grid.xy + (baseCell+0.5)*cs
			isSeamRow := cellCenterUp.y < wb+cs
			gi := ivec2(baseCell)
			if gi.x > 0 && gi.y > 0 && gi.x < 127 && gi.y < 127 {
				hit := false
				t := tidyPx(gi)
				nb := 1.0
				if isSeamRow {
					hitA := seamRowAlpha(gi.x, gi.y, wb, cs)
					if hitA > 0.5 {
						hit = true
						cx := cellCenterUp.x
						belowHit := seamCellHit(cx, wb, cs)
						if t.a <= 0.5 {
							tBelow := fetchPx(gi - ivec2(0, 1))
							if tBelow.a > 0.5 {
								t = tBelow
							} else {
								t = seamFallbackSample(cx, wb, cs)
							}
						}
						lA := seamRowAlpha(gi.x-1, gi.y, wb, cs)
						rA := seamRowAlpha(gi.x+1, gi.y, wb, cs)
						uA := tidyPx(gi + ivec2(0, 1)).a
						dA := 1.0
						if !belowHit {
							dA = fetchPx(gi - ivec2(0, 1)).a
						}
						nb = min(min(lA, rA), min(uA, dA))
					}
				} else if t.a > 0.5 {
					hit = true
					dA := tidyPx(gi - ivec2(0, 1)).a
					if cellCenterUp.y-cs < wb+cs && dA <= 0.5 {
						dA = seamRowAlpha(gi.x, gi.y-1, wb, cs)
					}
					nb = min(
						min(tidyPx(gi+ivec2(1, 0)).a, tidyPx(gi-ivec2(1, 0)).a),
						min(tidyPx(gi+ivec2(0, 1)).a, dA),
					)
				}

				if hit && t.a > 0.01 {
					boost := mix(1.0, 1.20, PixOn-1.0)
					partC := decodePxPart(t.a)
					q := quantizePxSample(t, boost)
					outlineCol := mix(vec3(0.55, 0.19, 0.07), vec3(0.824, 0.329, 0.106), PixOn-1.0)
					if nb < 0.5 {
						q = outlineCol
					} else {
						q = chinShade(gi, partC, cleanPartColor(partC, despecklePxCell(gi, partC, q, boost)))
						if needsArmLayerOutline(gi, partC, q, boost) {
							q = mix(outlineCol, vec3(0.824, 0.329, 0.106), 0.6)
						}
					}
					if isSeamRow {
						flash := clamp(LayoutNorm.z, 0.0, 1.0) * 0.14
						if flash > 0.001 {
							q = mix(q, vec3(1.0, 0.96, 0.88), flash)
						}
					}
					c = lin(q)
					cov = 1.0
					isPixFox = true
				}
			}
		}
	}

	// 接缝亮线仅沿窗口下沿（底边线段）分布，避免爪子靠近左右边缘时亮线爬上竖边并在半高处硬断开；
	// 正式配置下不往窗口内像素狐狸格子上叠渐变光晕，保证格内色差恒为 0，同时保留窗外与边沿细光。
	if Seam > 0.0 && !isPixFox && up.x >= FoxBox.x-28.0*Scale && up.x <= FoxBox.z+28.0*Scale {
		bottomDx := max(max(W.x+Rad-Q.x, Q.x-(W.x+W.z-Rad)), 0.0)
		bottomDy := Q.y - (W.y + W.w)
		seamEd := length(vec2(bottomDx, bottomDy)) / Scale
		if seamEd < 40.0 {
			m := 0.0
			if WinStyle > 0.5 {
				// 取样加密并按远近加权，光晕两侧平滑淡出，不出现一格一格的竖条。
				for i := -9; i <= 9; i++ {
					m += sampleFox(vec2(up.x+float(i)*2.6*Scale, wb-2.0*Scale)).a * (10.0 - abs(float(i)))
				}
				m /= 100.0
			} else {
				for i := -3; i <= 3; i++ {
					m += sampleFox(vec2(up.x+float(i)*7.0*Scale, wb-2.0*Scale)).a
				}
				m /= 7.0
			}
			if m > 0.001 {
				r := mix(vec3(1.0, 0.84, 0.62), spec(fract(P.x/Scale/260.0))+0.3, 0.28)
				line, haze := 1.1, 0.16
				if WinStyle > 0.5 {
					// 只留一条细亮线，不在狐狸身上糊一条白雾。
					line, haze = 0.7, 0.03
				}
				c += r * m * m * Seam * (exp(-seamEd/0.9)*line + exp(-seamEd/9.0)*haze)
			}
		}
	}

	e := vec3(0.0)
	if c.r+c.g+c.b > 1e-6 {
		e = sqrt(clamp(c/4.0, vec3(0.0), vec3(1.0)))
		if !isPixFox {
			e = clamp(e+dither3(dst.xy)*step(vec3(1e-5), e), vec3(0.0), vec3(1.0))
		}
	}
	outCov := clamp(cov, 0.0, 1.0)
	if isPixFox {
		// 用 250/255 独占标记窗口内完整像素狐狸格，供 fin 遍跳过逐像素抖动与泛光梯度并还原 alpha=1。
		outCov = 250.0 / 255.0
	} else {
		if outCov > 1e-5 && outCov < 0.9999 {
			outCov = clamp(outCov+ign(floor(dst.xy)+vec2(79.0, 43.0))/255.0, 0.0, 1.0)
		}
		if WinStyle > 0.5 && outCov > 247.5/255.0 && outCov < 252.5/255.0 {
			outCov = 253.0 / 255.0
		}
	}
	return vec4(e, outCov)
}
`
