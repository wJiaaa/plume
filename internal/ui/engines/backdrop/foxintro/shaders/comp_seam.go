// comp_seam.go 提供主合成里的水波位移与窗口切口轮廓对齐子程序。
package shaders

// compScSeamSource 包含主合成着色器中的水波位移、整格取整防抖与切口轮廓对齐子程序。
const compScSeamSource = `
// rippleDisp 计算单道水波的径向位移：
// 1) 起波时 smoothstep(0, 0.08, a) 从零平滑长出；
// 2) 波心附近乘以 smoothstep(0, 32, l) 保证最大径向斜率 ≤ 0.52 < 1，数学上杜绝空间折叠形成白色小圆圈；
// 3) 远离波峰 3.5 倍带宽时直接返回 0，跳过全屏绝大部分像素的 exp 计算。
func rippleDisp(P vec2, rip vec4) vec2 {
	if rip.w <= 0.0 {
		return vec2(0.0)
	}
	a := rip.z
	if a <= 0.0 || a > 2.2 {
		return vec2(0.0)
	}
	d := P - rip.xy
	distPx := length(d)
	l := distPx / Scale
	ringR := a * 430.0
	band := 34.0 + a*60.0
	dl := l - ringR
	if abs(dl) > band*3.5 {
		return vec2(0.0)
	}
	rise := smoothstep(0.0, 0.08, a)
	centerFade := smoothstep(0.0, 32.0, l)
	e := exp(-pow(dl/band, 2.0)) * rip.w * exp(-a*2.4) * rise * centerFade
	return d / max(distPx, 1.0) * e * 11.0 * Scale
}

func seamSampleVis(p vec2) float {
	s := sampleFox(p)
	// 主体以毛绒本体覆盖率 s.a 为准（0.50 即实边）；
	// 仅在强背光/白毛高光处，按 fin 遍在窗口底边阴影上的等效 alpha 抬升参与贡献。
	m := max(s.r, max(s.g, s.b))
	if m <= 0.25 {
		return s.a
	}
	tm := (m * (2.51*m + 0.03)) / (m*(2.43*m+0.59) + 0.14)
	brightA := (pow(clamp(tm, 0.0, 1.0), 1.0/2.2) - 0.50) * 2.0
	return max(s.a, brightA)
}

// seamCenterVis 返回格中点 cx 处的 3 点中位数可见度 med3(cx-2px, cx, cx+2px)：
// 既对实毛边界零偏移（精确以格中点四舍五入，数学保证宽部件端点误差 ≤ 0.5 格），
// 又同时滤除孤立 2px 外飘毛丝并填平实毛内部 2px 细缝隙。
func seamCenterVis(cx float, wb float) float {
	y := wb - 3.5
	a := seamSampleVis(vec2(cx-2.0, y))
	b := seamSampleVis(vec2(cx, y))
	c := seamSampleVis(vec2(cx+2.0, y))
	return max(min(a, b), min(max(a, b), c))
}

// seamCellCov 计算窗口下沿紧贴切口下方（y = wb - 3.5）处毛绒狐狸在 fin 同源可见度下于当前格宽内的实体占比。
// 沿格宽做 10 点中心对称等距采样（每点精确代表 10% 格宽，无奇点偏置）。
func seamCellCov(cx float, wb float, cs float) float {
	if cx < FoxBox.x-cs || cx > FoxBox.z+cs {
		return 0.0
	}
	y := wb - 3.5
	step := cs * 0.1
	acc := 0.0
	for i := 0; i < 10; i++ {
		v := seamSampleVis(vec2(cx+(float(i)-4.5)*step, y))
		acc += smoothstep(0.48, 0.52, v)
	}
	return acc * 0.1
}

func seamMainHit(cx float, wb float, cs float) bool {
	c := seamCellCov(cx, wb, cs)
	if c > 0.50 {
		return true
	}
	return c > 0.45 && seamCenterVis(cx, wb) >= 0.50
}

// seamCellHit 判断切口下沿毛绒狐狸是否应点亮当前第 0 格：
// 1) 10 点实体占比 > 0.50（或占比 > 0.45 且格中点 3 点中位数命中实毛）直接点亮（端点差 ≤ 0.5 格）；
// 2) 若未过主阈值但存在宽度不足 1 格的独立细部件（> 0.22，且与已点亮邻格间有清晰空隙），
//    在本地两格间占优时单格点亮，既不漏掉细耳尖/爪尖，也绝不把宽部件外缘拖尾误当独立部件外扩。
func seamCellHit(cx float, wb float, cs float) bool {
	if cx < FoxBox.x-cs || cx > FoxBox.z+cs {
		return false
	}
	if seamMainHit(cx, wb, cs) {
		return true
	}
	const tipThr = 0.22
	c0 := seamCellCov(cx, wb, cs)
	if c0 <= tipThr {
		return false
	}
	y := wb - 3.5
	lHit := seamMainHit(cx-cs, wb, cs)
	rHit := seamMainHit(cx+cs, wb, cs)
	if lHit && max(seamSampleVis(vec2(cx-0.50*cs, y)), seamSampleVis(vec2(cx-0.30*cs, y))) >= 0.30 {
		return false
	}
	if rHit && max(seamSampleVis(vec2(cx+0.50*cs, y)), seamSampleVis(vec2(cx+0.30*cs, y))) >= 0.30 {
		return false
	}
	if !lHit {
		cL := seamCellCov(cx-cs, wb, cs)
		if cL > tipThr && c0 < cL {
			return false
		}
	}
	if !rHit {
		cR := seamCellCov(cx+cs, wb, cs)
		if cR > tipThr && c0 <= cR {
			return false
		}
	}
	return true
}

// seamRowAlpha 判断第 0 格（紧贴窗口下沿的一行）在 (gx, gy) 处是否应点亮：
// 狐狸仍有部分在窗口下沿外（FoxBox.y < wb）时，第 0 格严格按切口下沿毛绒截面四舍五入对齐，
// 保证切口上下轮廓左右端点差严格 ≤ 0.5 格且不漏部件；整只狐狸完全进窗后恢复常规像素采样。
func seamRowAlpha(gx int, gy int, wb float, cs float) float {
	if FoxBox.y >= wb {
		if fetchPx(ivec2(gx, gy)).a > 0.5 {
			return 1.0
		}
		return 0.0
	}
	cx := Grid.x + (float(gx)+0.5)*cs
	if seamCellHit(cx, wb, cs) {
		return 1.0
	}
	return 0.0
}

func seamFallbackSample(cx float, wb float, cs float) vec4 {
	y := wb - 1.0
	o := cs * 0.28
	s1 := sampleFox(vec2(cx, y))
	best := s1
	s0 := sampleFox(vec2(cx-o, y))
	if s0.a > best.a {
		best = s0
	}
	s2 := sampleFox(vec2(cx+o, y))
	if s2.a > best.a {
		best = s2
	}
	return best
}
`
