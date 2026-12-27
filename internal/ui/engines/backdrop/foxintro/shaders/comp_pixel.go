// comp_pixel.go 提供正式配置下窗口内像素狐狸的部件 ID 解码、交界 1 格深橙勾边与孤立杂色格去噪子程序。
package shaders

const compScPixelSource = `
// sampleFoxSmooth 取毛绒狐狸颜色并顺着边缘走向做一次平滑：离屏图比屏幕分辨率低，
// 直接放大会让轮廓、眼白和嘴线出现台阶。
func sampleFoxSmooth(upCoord vec2) vec4 {
	size := image0Size()
	p := vec2(upCoord.x/Res.x, 1.0-upCoord.y/Res.y) * size
	m := image0Sample(p)
	lw := vec4(0.45, 0.55, 0.0, 1.0)
	nw := dot(image0Sample(p+vec2(-0.8, -0.8)), lw)
	ne := dot(image0Sample(p+vec2(0.8, -0.8)), lw)
	sw := dot(image0Sample(p+vec2(-0.8, 0.8)), lw)
	se := dot(image0Sample(p+vec2(0.8, 0.8)), lw)
	lm := dot(m, lw)
	lo := min(lm, min(min(nw, ne), min(sw, se)))
	hi := max(lm, max(max(nw, ne), max(sw, se)))
	if hi-lo > 0.05 {
		dir := vec2((sw+se)-(nw+ne), (nw+sw)-(ne+se))
		dir /= min(abs(dir.x), abs(dir.y)) + max((nw+ne+sw+se)*0.03, 0.01)
		dir = clamp(dir, vec2(-3.0), vec2(3.0))
		a := 0.5 * (image0Sample(p-dir/6.0) + image0Sample(p+dir/6.0))
		b := a*0.5 + 0.25*(image0Sample(p-dir*0.5)+image0Sample(p+dir*0.5))
		lb := dot(b, lw)
		if lb < lo || lb > hi {
			m = a
		} else {
			m = b
		}
	}
	return vec4(m.rgb*m.rgb*4.0, m.a)
}

// tidyPx 取一格像素狐狸并修整轮廓：去掉只连着一格的毛刺，补上被三面包住的缺口（指缝除外）。
func tidyPx(gi ivec2) vec4 {
	t := fetchPx(gi)
	l := fetchPx(gi - ivec2(1, 0))
	r := fetchPx(gi + ivec2(1, 0))
	u := fetchPx(gi + ivec2(0, 1))
	d := fetchPx(gi - ivec2(0, 1))
	n := step(0.5, l.a) + step(0.5, r.a) + step(0.5, u.a) + step(0.5, d.a)
	if t.a > 0.5 {
		if n < 1.5 {
			return vec4(0.0)
		}
		return t
	}
	if n > 2.5 && d.a > 0.5 && decodePxPart(d.a) < 4 && decodePxPart(l.a) < 4 && decodePxPart(r.a) < 4 {
		return d
	}
	return t
}

// cleanPartColor 把耳朵里零星的土黄、米白格统一成粉色内耳，把白脸颊上的明暗斑块统一成一种白。
func cleanPartColor(part int, q vec3) vec3 {
	if part == 2 && q.b > 0.46 {
		return vec3(1.0, 0.64, 0.61)
	}
	if part == 1 && (length(q-vec3(0.957, 0.816, 0.651)) < 0.05 || length(q-vec3(0.85, 0.62, 0.50)) < 0.05) {
		return vec3(1.0, 0.945, 0.867)
	}
	return q
}

func decodePxPart(a float) int {
	if a <= 0.5 {
		return 0
	}
	if a < 190.0/255.0 {
		return 1
	}
	if a < 210.0/255.0 {
		return 2
	}
	if a < 230.0/255.0 {
		return 3
	}
	if a < 247.5/255.0 {
		return 4
	}
	return 5
}

func quantizePxSample(t vec4, boost float) vec3 {
	rgb := t.rgb
	if t.a > 0.01 && t.a < 170.0/255.0 {
		rgb /= t.a
	}
	return snap(pow(clamp(rgb*boost, vec3(0.0), vec3(1.0)), vec3(1.0/2.2)))
}

func isPxFeatureColor(q vec3) bool {
	// 保护纯白眼神高光、深棕眼鼻嘴与粉色肉垫不被误改或误去噪。
	if q.r > 0.98 && q.g > 0.98 && q.b > 0.98 {
		return true
	}
	if q.r < 0.30 && q.g < 0.20 {
		return true
	}
	if q.r > 0.92 && q.g > 0.58 && q.g < 0.70 && q.b > 0.55 && q.b < 0.68 {
		return true
	}
	return false
}

func isPxFaceDarkOrWhite(q vec3) bool {
	if q.r > 0.98 && q.g > 0.98 && q.b > 0.98 {
		return true
	}
	return q.r < 0.30 && q.g < 0.20
}

func needsArmLayerOutline(gi ivec2, partC int, q vec3, boost float) bool {
	if partC <= 0 {
		return false
	}
	tL := fetchPx(gi + ivec2(-1, 0))
	tR := fetchPx(gi + ivec2(1, 0))
	tU := fetchPx(gi + ivec2(0, 1))
	tD := fetchPx(gi + ivec2(0, -1))
	pL := decodePxPart(tL.a)
	pR := decodePxPart(tR.a)
	pU := decodePxPart(tU.a)
	pD := decodePxPart(tD.a)

	// 胳膊是从身体上长出来的，两者之间不勾线，否则像贴上去的零件；头、耳紧贴前景爪子时补 1 格勾边，避免吃掉细指头。
	if partC == 3 {
		return false
	}
	if partC == 1 || partC == 2 {
		if isPxFaceDarkOrWhite(q) {
			return false
		}
		return pL >= 4 || pR >= 4 || pU >= 4 || pD >= 4
	}

	// 手臂/爪子格本身：若紧贴另一只爪子，或紧贴受保护的眼/高光/鼻/嘴格，则在非肉垫橙格补 1 格勾边。
	if partC >= 4 && !isPxFeatureColor(q) {
		if (pL >= 4 && pL != partC) || (pR >= 4 && pR != partC) || (pU >= 4 && pU != partC) || (pD >= 4 && pD != partC) {
			return true
		}
		if pL == 1 && isPxFaceDarkOrWhite(quantizePxSample(tL, boost)) {
			return true
		}
		if pR == 1 && isPxFaceDarkOrWhite(quantizePxSample(tR, boost)) {
			return true
		}
		if pU == 1 && isPxFaceDarkOrWhite(quantizePxSample(tU, boost)) {
			return true
		}
		if pD == 1 && isPxFaceDarkOrWhite(quantizePxSample(tD, boost)) {
			return true
		}
	}
	return false
}

// chinShade 让身体上紧挨下巴的一格暗一档：头是落在身上的，脸和胸口的白毛不会连成一条。
func chinShade(gi ivec2, partC int, q vec3) vec3 {
	if partC != 3 {
		return q
	}
	if decodePxPart(fetchPx(gi+ivec2(0, 1)).a) != 1 && decodePxPart(fetchPx(gi+ivec2(-1, 1)).a) != 1 && decodePxPart(fetchPx(gi+ivec2(1, 1)).a) != 1 {
		return q
	}
	if q.b > 0.5 {
		return vec3(0.957, 0.816, 0.651)
	}
	return vec3(0.824, 0.329, 0.106)
}

func despecklePxCell(gi ivec2, partC int, q vec3, boost float) vec3 {
	if isPxFeatureColor(q) {
		return q
	}
	t0 := fetchPx(gi + ivec2(-1, 0))
	t1 := fetchPx(gi + ivec2(1, 0))
	t2 := fetchPx(gi + ivec2(0, 1))
	t3 := fetchPx(gi + ivec2(0, -1))
	p0 := decodePxPart(t0.a)
	p1 := decodePxPart(t1.a)
	p2 := decodePxPart(t2.a)
	p3 := decodePxPart(t3.a)

	q0 := quantizePxSample(t0, boost)
	q1 := quantizePxSample(t1, boost)
	q2 := quantizePxSample(t2, boost)
	q3 := quantizePxSample(t3, boost)

	same := 0
	if p0 > 0 && length(q0-q) < 0.08 {
		same++
	}
	if p1 > 0 && length(q1-q) < 0.08 {
		same++
	}
	if p2 > 0 && length(q2-q) < 0.08 {
		same++
	}
	if p3 > 0 && length(q3-q) < 0.08 {
		same++
	}
	if same > 0 {
		return q
	}

	// 孤立单格杂色（四邻域均不同色）：替换为同部件优先的多数邻格颜色。
	bestCol := q
	bestScore := -1.0
	for idx := 0; idx < 4; idx++ {
		var cand vec3
		var cp int
		if idx == 0 {
			cand, cp = q0, p0
		} else if idx == 1 {
			cand, cp = q1, p1
		} else if idx == 2 {
			cand, cp = q2, p2
		} else {
			cand, cp = q3, p3
		}
		if cp <= 0 || isPxFaceDarkOrWhite(cand) {
			continue
		}
		sc := 0.0
		if cp == partC {
			sc += 1.5
		}
		if p0 > 0 && length(q0-cand) < 0.08 {
			sc += 1.0
		}
		if p1 > 0 && length(q1-cand) < 0.08 {
			sc += 1.0
		}
		if p2 > 0 && length(q2-cand) < 0.08 {
			sc += 1.0
		}
		if p3 > 0 && length(q3-cand) < 0.08 {
			sc += 1.0
		}
		if sc > bestScore {
			bestScore = sc
			bestCol = cand
		}
	}
	return bestCol
}
`
