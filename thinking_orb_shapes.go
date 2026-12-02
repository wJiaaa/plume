// thinking_orb_shapes.go 实现 Braid、Globe、Rubik 与 Wave 四种三维点阵思考球帧生成器。
package main

import (
	"math"
)

// orbFrameBraid 对齐 thinking-orbs 的 frameBraid（weaving：3 股 3D 螺旋编织带）。
func orbFrameBraid(size, t float64, o orbOpts) orbFrame {
	cx, cy := size/2, size/2
	R := size / 2 * 0.76
	pt := orbMakeProj(t*0.4, 0.3, cx, cy, 1)
	rs := orbRadiusScale(size, o.rsPow)
	ghostN := o.ghostN
	strandN := o.strandN
	turns := o.turns
	dots := make([]orbDot, 0, ghostN+3*strandN)

	for i := 0; i < ghostN; i++ {
		d := orbFibDir(i, ghostN)
		px, py, z := pt(d[0]*R, d[1]*R, d[2]*R)
		depth := (z/R + 1) / 2
		dots = append(dots, orbDot{
			x: px, y: py, z: z,
			r:     0.8 * rs,
			white: 0.78,
			a:     0.1 + 0.22*depth,
		})
	}

	for s := 0; s < 3; s++ {
		phase := float64(s) / 3.0 * 2 * math.Pi
		for i := 0; i < strandN; i++ {
			u := (orbFrac(float64(i)/float64(strandN)+t*0.045)*2 - 1) * 0.96
			surf := math.Sqrt(max(0, 1-u*u))
			endFade := min(1, (1-math.Abs(u))/0.1)
			a := u*math.Pi*turns + phase
			weave := 1 + 0.075*math.Sin(u*math.Pi*turns*2+phase*2+t*0.8)
			rr := surf * R * weave
			px, py, zr := pt(math.Cos(a)*rr, u*R*weave, math.Sin(a)*rr)
			depth := (zr/R + 1) / 2
			dots = append(dots, orbDot{
				x: px, y: py, z: zr,
				r:     (o.rBase + o.rDepth*depth) * rs,
				white: 0.55 - 0.45*depth,
				a:     endFade * (0.45 + 0.55*depth),
			})
		}
	}
	return orbFinalizeFrame(dots, nil, o.rMin)
}

type orbRubikMove struct {
	axis int
	lo   float64
	hi   float64
	ang  float64
}

type orbSolveState struct {
	amount []float64
	active int
}

func orbSolveCycle(timeSec float64, count int, slotDur, rest float64) orbSolveState {
	cyc := 2*float64(count)*slotDur + rest
	tc := math.Mod(timeSec, cyc)
	if tc < 0 {
		tc += cyc
	}
	amount := make([]float64, count)
	active := -1
	if tc < 2*float64(count)*slotDur {
		slot := int(math.Floor(tc / slotDur))
		p := (tc - float64(slot)*slotDur) / slotDur
		cl := min(1, p/0.7)
		u3 := 1 - cl
		ep := 1 - u3*u3*u3
		if slot < count {
			for i := 0; i < slot; i++ {
				amount[i] = 1
			}
			amount[slot] = ep
			active = slot
		} else {
			u := 2*count - 1 - slot
			for i := 0; i < u; i++ {
				amount[i] = 1
			}
			amount[u] = 1 - ep
			active = u
		}
	}
	return orbSolveState{amount: amount, active: active}
}

func orbApplyMoves(x, y, z float64, moves []orbRubikMove, sc orbSolveState) (rx, ry, rz float64, inActive bool) {
	for i, mv := range moves {
		if sc.amount[i] <= 0 {
			continue
		}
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
		if i == sc.active {
			inActive = true
		}
		a := mv.ang * sc.amount[i]
		ca := math.Cos(a)
		sa := math.Sin(a)
		switch mv.axis {
		case 0:
			y2 := y*ca - z*sa
			z = y*sa + z*ca
			y = y2
		case 1:
			x2 := x*ca + z*sa
			z = -x*sa + z*ca
			x = x2
		default:
			x2 := x*ca - y*sa
			y = x*sa + y*ca
			x = x2
		}
	}
	return x, y, z, inActive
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

// orbFrameGlobe 对齐 thinking-orbs 的 frameGlobe（searching：自转 3D 经纬球 + 经线扫描波）。
func orbFrameGlobe(size, t float64, o orbOpts) orbFrame {
	const spin = 0.5
	cx, cy := size/2, size/2
	radius := size / 2 * 0.82
	tilt := 0.4 + 0.06*math.Sin(t*0.35)
	pt := orbMakeProj(t*spin, tilt, cx, cy, radius)
	scan := t * (spin + (1.7-spin)*o.scanMul)
	rs := orbRadiusScale(size, o.rsPow)
	dimBase := o.dimBase
	latRings := o.latRings
	lonDensity := o.lonDensity
	dots := make([]orbDot, 0, (latRings+1)*lonDensity)

	for li := 0; li <= latRings; li++ {
		lat := -math.Pi/2 + float64(li)/float64(latRings)*math.Pi
		cosLat := math.Cos(lat)
		sinLat := math.Sin(lat)
		lonCount := max(1, orbJSRound(math.Abs(cosLat)*float64(lonDensity)))
		for lj := 0; lj < lonCount; lj++ {
			lon := float64(lj) / float64(lonCount) * 2 * math.Pi
			px, py, z := pt(cosLat*math.Cos(lon), sinLat, cosLat*math.Sin(lon))
			depth := (z + 1) / 2
			d := orbAngleDelta(lon+t*spin, scan)
			boost := math.Exp(-(d*d)/0.18) * max(0, z)
			dots = append(dots, orbDot{
				x: px, y: py, z: z,
				r:     (o.rBase + o.rDepth*depth + o.rBoost*boost) * rs,
				white: o.inkFar - o.inkSpan*depth,
				a:     dimBase + (1-dimBase)*min(1, boost),
			})
		}
	}
	return orbFinalizeFrame(dots, nil, o.rMin)
}

// orbFrameRubik 对齐 thinking-orbs 的 frameRubik（solving：3D 球面魔方切片打乱与还原）。
func orbFrameRubik(size, t float64, o orbOpts) orbFrame {
	cx, cy := size/2, size/2
	R := size / 2 * 0.82
	pt := orbMakeProj(t*0.55, 0.35+0.1*math.Sin(t*0.9), cx, cy, R)
	rs := orbRadiusScale(size, o.rsPow)
	moves := orbMakeMoves(o.moveCount)
	sc := orbSolveCycle(t, o.moveCount, 0.42, 1.2)
	latRings := o.latRings
	lonDensity := o.lonDensity
	dots := make([]orbDot, 0, (latRings+1)*lonDensity)

	for li := 0; li <= latRings; li++ {
		lat := -math.Pi/2 + float64(li)/float64(latRings)*math.Pi
		cosLat := math.Cos(lat)
		sinLat := math.Sin(lat)
		lonCount := max(1, orbJSRound(math.Abs(cosLat)*float64(lonDensity)))
		for lj := 0; lj < lonCount; lj++ {
			lon := float64(lj) / float64(lonCount) * 2 * math.Pi
			x, y, z, inActive := orbApplyMoves(cosLat*math.Cos(lon), sinLat, cosLat*math.Sin(lon), moves, sc)
			px, py, zr := pt(x, y, z)
			depth := (zr + 1) / 2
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
	}
	return orbFinalizeFrame(dots, nil, o.rMin)
}

// orbFrameWave 对齐 thinking-orbs 的 frameWave（listening：3D 纬圈双频音频波形球）。
func orbFrameWave(size, t float64, o orbOpts) orbFrame {
	cx, cy := size/2, size/2
	R := size / 2 * 0.874
	pt := orbMakeProj(t*0.18, 0.38, cx, cy, 1)
	rs := orbRadiusScale(size, o.rsPow)
	rings := o.rings
	lonDensity := o.lonDensity
	dots := make([]orbDot, 0, (rings+1)*lonDensity)

	for ri := 0; ri <= rings; ri++ {
		lat := -math.Pi/2 + float64(ri)/float64(rings)*math.Pi
		cosLat := math.Cos(lat)
		sinLat := math.Sin(lat)
		w := 0.62*math.Sin(t*2.1-float64(ri)*0.52) + 0.38*math.Sin(t*1.27+float64(ri)*0.83)
		rr := R * (0.88 + 0.105*w)
		lonCount := max(1, orbJSRound(math.Abs(cosLat)*float64(lonDensity)))
		for lj := 0; lj < lonCount; lj++ {
			lon := float64(lj) / float64(lonCount) * 2 * math.Pi
			px, py, z := pt(cosLat*math.Cos(lon)*rr, sinLat*rr, cosLat*math.Sin(lon)*rr)
			depth := (z/R + 1) / 2
			crest := max(0, w)
			dots = append(dots, orbDot{
				x: px, y: py, z: z,
				r:     (o.rBase + o.rDepth*depth) * (1 + 0.4*crest) * rs,
				white: 0.66 - 0.56*depth - 0.1*crest,
				a:     1,
			})
		}
	}
	return orbFinalizeFrame(dots, nil, o.rMin)
}
