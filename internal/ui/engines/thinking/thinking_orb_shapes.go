// thinking_orb_shapes.go 实现 Braid、Globe、Rubik 与 Wave 四种三维点阵思考球零分配帧生成器。
package thinking

import (
	"math"
)

// orbFrameBraid 对齐 thinking-orbs 的 frameBraid（weaving：3 股 3D 螺旋编织带）。
func orbFrameBraid(size, t float64, o orbOpts, pre *orbPrecomputed, scratch *orbRenderScratch) orbFrame {
	cx, cy := size/2, size/2
	R := size / 2 * 0.76
	invR := 1.0 / R
	proj := orbNewProj(t*0.4, 0.3, cx, cy, 1)
	rs := orbRadiusScale(size, o.rsPow)
	strandN := o.strandN
	turns := o.turns
	dots := scratch.resetDots(len(pre.fibDirs) + 3*strandN)
	ghostR := 0.8 * rs

	for _, d := range pre.fibDirs {
		px, py, z := proj.project(d[0]*R, d[1]*R, d[2]*R)
		depth := (z*invR + 1) * 0.5
		dots = append(dots, orbDot{
			x: px, y: py, z: z,
			r:     ghostR,
			white: 0.78,
			a:     0.1 + 0.22*depth,
		})
	}

	invStrandN := 1.0 / float64(strandN)
	tShift := t * 0.045
	t08 := t * 0.8
	piTurns := math.Pi * turns
	for s := 0; s < 3; s++ {
		phase := float64(s) / 3.0 * 2 * math.Pi
		phase2 := phase * 2
		for i := 0; i < strandN; i++ {
			u := (orbFrac(float64(i)*invStrandN+tShift)*2 - 1) * 0.96
			surf := math.Sqrt(max(0, 1-u*u))
			endFade := min(1, (1-math.Abs(u))/0.1)
			a := u*piTurns + phase
			weave := 1 + 0.075*math.Sin(u*piTurns*2+phase2+t08)
			rWeave := R * weave
			rr := surf * rWeave
			sa, ca := math.Sincos(a)
			px, py, zr := proj.project(ca*rr, u*rWeave, sa*rr)
			depth := (zr*invR + 1) * 0.5
			dots = append(dots, orbDot{
				x: px, y: py, z: zr,
				r:     (o.rBase + o.rDepth*depth) * rs,
				white: 0.55 - 0.45*depth,
				a:     endFade * (0.45 + 0.55*depth),
			})
		}
	}
	return scratch.finalize(dots, nil, o.rMin)
}

type orbRubikMove struct {
	axis int
	lo   float64
	hi   float64
	ang  float64
}

type orbActiveRubikMove struct {
	axis     int
	lo, hi   float64
	ca, sa   float64
	isActive bool
}

func orbMakeMoves(count int) []orbRubikMove {
	moves := make([]orbRubikMove, count)
	for i := 0; i < count; i++ {
		fi := float64(i)
		axis := min(2, int(math.Floor(orbHashD(fi, 2.3)*3)))
		lo := -1 + 0.5*float64(min(3, int(math.Floor(orbHashD(fi, 5.9)*4))))
		dir := 1.0
		if orbHashD(fi, 7.7) >= 0.5 {
			dir = -1.0
		}
		moves[i] = orbRubikMove{axis: axis, lo: lo, hi: lo + 0.5, ang: dir * math.Pi / 2}
	}
	return moves
}

// orbBuildActiveMoves 一次性计算当前帧所有生效切片旋转的 cos/sin，消除点循环内重复三角函数计算与堆分配。
func orbBuildActiveMoves(timeSec float64, moves []orbRubikMove, slotDur, rest float64, buf []orbActiveRubikMove) []orbActiveRubikMove {
	count := len(moves)
	if count == 0 {
		return buf[:0]
	}
	cyc := 2*float64(count)*slotDur + rest
	tc := math.Mod(timeSec, cyc)
	if tc < 0 {
		tc += cyc
	}
	out := buf[:0]
	if tc >= 2*float64(count)*slotDur {
		return out
	}
	slot := int(math.Floor(tc / slotDur))
	p := (tc - float64(slot)*slotDur) / slotDur
	cl := min(1, p/0.7)
	u3 := 1 - cl
	ep := 1 - u3*u3*u3

	fullEnd := slot
	partialIdx := slot
	partialAmt := ep
	if slot >= count {
		u := 2*count - 1 - slot
		fullEnd = u
		partialIdx = u
		partialAmt = 1 - ep
	}
	for i := 0; i < fullEnd; i++ {
		mv := moves[i]
		sa, ca := math.Sincos(mv.ang)
		out = append(out, orbActiveRubikMove{axis: mv.axis, lo: mv.lo, hi: mv.hi, ca: ca, sa: sa})
	}
	if partialIdx >= 0 && partialIdx < count && partialAmt > 0 {
		mv := moves[partialIdx]
		sa, ca := math.Sincos(mv.ang * partialAmt)
		out = append(out, orbActiveRubikMove{axis: mv.axis, lo: mv.lo, hi: mv.hi, ca: ca, sa: sa, isActive: true})
	}
	return out
}

func orbApplyActiveMoves(x, y, z float64, active []orbActiveRubikMove) (rx, ry, rz float64, inActive bool) {
	for i := range active {
		mv := &active[i]
		var coord float64
		switch mv.axis {
		case 0:
			coord = x
		case 1:
			coord = y
		default:
			coord = z
		}
		if coord < mv.lo || coord >= mv.hi {
			continue
		}
		if mv.isActive {
			inActive = true
		}
		switch mv.axis {
		case 0:
			y2 := y*mv.ca - z*mv.sa
			z = y*mv.sa + z*mv.ca
			y = y2
		case 1:
			x2 := x*mv.ca + z*mv.sa
			z = -x*mv.sa + z*mv.ca
			x = x2
		default:
			x2 := x*mv.ca - y*mv.sa
			y = x*mv.sa + y*mv.ca
			x = x2
		}
	}
	return x, y, z, inActive
}

// orbFrameGlobe 对齐 thinking-orbs 的 frameGlobe（searching：自转 3D 经纬球 + 经线扫描波）。
func orbFrameGlobe(size, t float64, o orbOpts, pre *orbPrecomputed, scratch *orbRenderScratch) orbFrame {
	const spin = 0.5
	cx, cy := size/2, size/2
	radius := size / 2 * 0.82
	tilt := 0.4 + 0.06*math.Sin(t*0.35)
	yaw := t * spin
	proj := orbNewProj(yaw, tilt, cx, cy, radius)
	scan := t * (spin + (1.7-spin)*o.scanMul)
	rs := orbRadiusScale(size, o.rsPow)
	dimBase := o.dimBase
	dimSpan := 1 - dimBase
	pts := pre.spherePts
	dots := scratch.resetDots(len(pts))

	for i := range pts {
		sp := pts[i]
		px, py, z := proj.project(sp.x, sp.y, sp.z)
		depth := (z + 1) * 0.5
		boost := 0.0
		if z > 0 {
			d := orbAngleDelta(sp.lon+yaw, scan)
			boost = math.Exp(-(d*d)/0.18) * z
		}
		dots = append(dots, orbDot{
			x: px, y: py, z: z,
			r:     (o.rBase + o.rDepth*depth + o.rBoost*boost) * rs,
			white: o.inkFar - o.inkSpan*depth,
			a:     dimBase + dimSpan*min(1, boost),
		})
	}
	return scratch.finalize(dots, nil, o.rMin)
}

// orbFrameRubik 对齐 thinking-orbs 的 frameRubik（solving：3D 球面魔方切片打乱与还原）。
func orbFrameRubik(size, t float64, o orbOpts, pre *orbPrecomputed, scratch *orbRenderScratch) orbFrame {
	cx, cy := size/2, size/2
	R := size / 2 * 0.82
	proj := orbNewProj(t*0.55, 0.35+0.1*math.Sin(t*0.9), cx, cy, R)
	rs := orbRadiusScale(size, o.rsPow)
	var moveBuf [32]orbActiveRubikMove
	activeMoves := orbBuildActiveMoves(t, pre.rubikMoves, 0.42, 1.2, moveBuf[:0])
	pts := pre.spherePts
	dots := scratch.resetDots(len(pts))

	for i := range pts {
		sp := pts[i]
		x, y, z, inActive := orbApplyActiveMoves(sp.x, sp.y, sp.z, activeMoves)
		px, py, zr := proj.project(x, y, z)
		depth := (zr + 1) * 0.5
		rExtra := 0.0
		wExtra := 0.0
		if inActive {
			rExtra = o.rActive
			wExtra = 0.14
		}
		dots = append(dots, orbDot{
			x: px, y: py, z: zr,
			r:     (o.rBase + o.rDepth*depth + rExtra) * rs,
			white: o.inkFar - o.inkSpan*depth - wExtra,
			a:     1,
		})
	}
	return scratch.finalize(dots, nil, o.rMin)
}

// orbFrameWave 对齐 thinking-orbs 的 frameWave（listening：3D 纬圈双频音频波形球）。
func orbFrameWave(size, t float64, o orbOpts, pre *orbPrecomputed, scratch *orbRenderScratch) orbFrame {
	cx, cy := size/2, size/2
	R := size / 2 * 0.874
	invR := 1.0 / R
	proj := orbNewProj(t*0.18, 0.38, cx, cy, 1)
	rs := orbRadiusScale(size, o.rsPow)
	ringCount := pre.ringCount
	var rrBuf, crestMulBuf, crestWBuf [32]float64
	var rrTab, crestMulTab, crestWTab []float64
	if ringCount <= len(rrBuf) {
		rrTab = rrBuf[:ringCount]
		crestMulTab = crestMulBuf[:ringCount]
		crestWTab = crestWBuf[:ringCount]
	} else {
		rrTab = make([]float64, ringCount)
		crestMulTab = make([]float64, ringCount)
		crestWTab = make([]float64, ringCount)
	}
	t21 := t * 2.1
	t127 := t * 1.27
	for ri := 0; ri < ringCount; ri++ {
		w := 0.62*math.Sin(t21-float64(ri)*0.52) + 0.38*math.Sin(t127+float64(ri)*0.83)
		rrTab[ri] = R * (0.88 + 0.105*w)
		crest := max(0, w)
		crestMulTab[ri] = (1 + 0.4*crest) * rs
		crestWTab[ri] = 0.66 - 0.1*crest
	}
	pts := pre.spherePts
	dots := scratch.resetDots(len(pts))
	for i := range pts {
		sp := pts[i]
		rr := rrTab[sp.ringIdx]
		px, py, z := proj.project(sp.x*rr, sp.y*rr, sp.z*rr)
		depth := (z*invR + 1) * 0.5
		dots = append(dots, orbDot{
			x: px, y: py, z: z,
			r:     (o.rBase + o.rDepth*depth) * crestMulTab[sp.ringIdx],
			white: crestWTab[sp.ringIdx] - 0.56*depth,
			a:     1,
		})
	}
	return scratch.finalize(dots, nil, o.rMin)
}
