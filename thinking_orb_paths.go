// thinking_orb_paths.go 实现 Morph、Orbits 与 Ribbon 三种路径形态思考球帧生成器。
package main

import (
	"math"
)

type orbPathFn func(f float64) [2]float64

func orbPolyPath(verts [][2]float64) orbPathFn {
	vCount := len(verts)
	segLens := make([]float64, vCount)
	total := 0.0
	for i := 0; i < vCount; i++ {
		a := verts[i]
		b := verts[(i+1)%vCount]
		l := math.Hypot(b[0]-a[0], b[1]-a[1])
		segLens[i] = l
		total += l
	}
	return func(f float64) [2]float64 {
		target := f * total
		i := 0
		for target > segLens[i] && i < vCount-1 {
			target -= segLens[i]
			i++
		}
		a := verts[i]
		b := verts[(i+1)%vCount]
		ff := 0.0
		if segLens[i] > 0 {
			ff = min(1, target/segLens[i])
		}
		return [2]float64{a[0] + (b[0]-a[0])*ff, a[1] + (b[1]-a[1])*ff}
	}
}

var (
	orbMorphCircle orbPathFn = func(f float64) [2]float64 {
		a := -math.Pi/2 + f*2*math.Pi
		return [2]float64{math.Cos(a) * 0.24, math.Sin(a) * 0.24}
	}
	orbMorphTriangle = orbPolyPath([][2]float64{
		{0, -0.26},
		{0.24, 0.16},
		{-0.24, 0.16},
	})
	orbMorphSquare = orbPolyPath([][2]float64{
		{0, -0.2},
		{0.2, -0.2},
		{0.2, 0.2},
		{-0.2, 0.2},
		{-0.2, -0.2},
	})
	orbMorphCycle = []orbPathFn{orbMorphCircle, orbMorphTriangle, orbMorphSquare}
)

// orbFrameMorph 对齐 thinking-orbs 的 frameMorph（shaping：圆→三角→方 轮廓点列变形）。
func orbFrameMorph(size, t float64, o orbOpts) orbFrame {
	const (
		holdDur  = 1.4
		morphDur = 0.9
		segDur   = holdDur + morphDur
		samples  = 160
	)
	kCount := len(orbMorphCycle)
	cycleTotal := segDur * float64(kCount)
	tc := math.Mod(t, cycleTotal)
	if tc < 0 {
		tc += cycleTotal
	}
	held := -1
	if o.shape >= 0 && o.shape < kCount {
		held = o.shape
	}
	k := held
	var local float64
	if held >= 0 {
		local = math.Mod(t, segDur)
		if local < 0 {
			local += segDur
		}
	} else {
		k = int(math.Floor(tc / segDur))
		if k >= kCount {
			k = kCount - 1
		}
		local = tc - float64(k)*segDur
	}
	m := 0.0
	if held < 0 && local > holdDur {
		m = orbSmoothE((local - holdDur) / morphDur)
	}
	sprd := o.spread
	pA := orbMorphCycle[k]
	pB := pA
	if held < 0 {
		pB = orbMorphCycle[(k+1)%kCount]
	}

	var pts [samples][2]float64
	for i := 0; i < samples; i++ {
		f := float64(i) / float64(samples)
		a := pA(f)
		b := pB(f)
		pts[i] = [2]float64{
			(a[0] + (b[0]-a[0])*m) * sprd,
			(a[1] + (b[1]-a[1])*m) * sprd,
		}
	}
	var segLens [samples]float64
	total := 0.0
	for i := 0; i < samples; i++ {
		a := pts[i]
		b := pts[(i+1)%samples]
		l := math.Hypot(b[0]-a[0], b[1]-a[1])
		segLens[i] = l
		total += l
	}

	n := max(6, orbJSRound(34*o.iconD))
	re := o.rDot * 1.35 * sprd
	pulse := 1 + 0.02*math.Sin(local*3.1)
	dots := make([]orbDot, 0, n)
	c2 := size / 2
	seg := 0
	acc := 0.0
	for k2 := 0; k2 < n; k2++ {
		target := float64(k2) / float64(n) * total
		for acc+segLens[seg] < target && seg < samples-1 {
			acc += segLens[seg]
			seg++
		}
		a := pts[seg]
		b := pts[(seg+1)%samples]
		f := 0.0
		if segLens[seg] > 0 {
			f = min(1, (target-acc)/segLens[seg])
		}
		x := (a[0] + (b[0]-a[0])*f) * pulse
		y := (a[1] + (b[1]-a[1])*f) * pulse
		dots = append(dots, orbDot{
			x: c2 + x*size, y: c2 + y*size, z: 0,
			r:     max(0.35, re*size),
			white: 0.1,
			a:     1,
		})
	}
	return orbFinalizeFrame(dots, nil, o.rMin)
}

// orbFrameOrbits 对齐 thinking-orbs 的 frameOrbits（working：3D 倾斜轨道与运行粒子）。
func orbFrameOrbits(size, t float64, o orbOpts) orbFrame {
	cx, cy := size/2, size/2
	R := size / 2 * 0.82
	pt := orbMakeProj(t*0.12, 0.3, cx, cy, 1)
	rs := orbRadiusScale(size, o.rsPow)
	orbitN := o.orbitN
	ghostN := o.ghostN
	particles := o.particles
	dots := make([]orbDot, 0, orbitN*(ghostN+particles))

	for orb := 0; orb < orbitN; orb++ {
		forb := float64(orb)
		h1 := orbHashD(forb, 1.7)
		h2 := orbHashD(forb, 5.2)
		h3 := orbHashD(forb, 8.9)
		ro := R * (0.45 + 0.52*h1)
		th := h1 * 2 * math.Pi
		phi := math.Acos(2*h2 - 1)
		nx := math.Sin(phi) * math.Cos(th)
		ny := math.Cos(phi)
		nz := math.Sin(phi) * math.Sin(th)
		ux := -ny
		uy := nx
		const uz = 0.0
		ul := max(1e-6, math.Sqrt(ux*ux+uy*uy))
		ux /= ul
		uy /= ul
		vx := ny*uz - nz*uy
		vy := nz*ux - nx*uz
		vz := nx*uy - ny*ux
		dir := -1.0
		if h3 > 0.5 {
			dir = 1.0
		}
		speed := (0.25 + 0.55*h3) * dir

		for k := 0; k < ghostN; k++ {
			a := float64(k) / float64(ghostN) * 2 * math.Pi
			ca, sa := math.Cos(a), math.Sin(a)
			px, py, z := pt((ux*ca+vx*sa)*ro, (uy*ca+vy*sa)*ro, (uz*ca+vz*sa)*ro)
			depth := (z/ro + 1) / 2
			dots = append(dots, orbDot{
				x: px, y: py, z: z,
				r:     o.ghostR * rs,
				white: 0.72,
				a:     o.ghostA * (0.4 + 0.6*depth),
			})
		}
		for m := 0; m < particles; m++ {
			a := t*speed + float64(m)/float64(particles)*2*math.Pi + h2*6
			ca, sa := math.Cos(a), math.Sin(a)
			px, py, z := pt((ux*ca+vx*sa)*ro, (uy*ca+vy*sa)*ro, (uz*ca+vz*sa)*ro)
			depth := (z/ro + 1) / 2
			dots = append(dots, orbDot{
				x: px, y: py, z: z,
				r:     (o.partR + o.partRDepth*depth) * rs,
				white: 0.3 - 0.22*depth,
				a:     1,
			})
		}
	}
	return orbFinalizeFrame(dots, nil, o.rMin)
}

// orbFrameRibbon 对齐 thinking-orbs 的 frameRibbon（composing 多车道丝带，及 faceOn=true 时的 breathing 波动圆环）。
func orbFrameRibbon(size, t float64, o orbOpts) orbFrame {
	cx, cy := size/2, size/2
	R := size / 2 * 0.78
	spin := o.spin
	const camTilt = 0.3
	pt := orbMakeProj(t*0.1*spin, camTilt, cx, cy, 1)
	rs := orbRadiusScale(size, o.rsPow)

	ghostN := o.ghostN
	lanes := max(1, orbJSRound(float64(o.lanes)*o.bandMul))
	segs := o.segs
	dots := make([]orbDot, 0, ghostN+lanes*segs)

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

	ya := t * 0.24 * spin
	ta := 0.55 + 0.3*math.Sin(t*0.18)*spin
	if o.faceOn {
		ta = -camTilt
	}
	ux := math.Cos(ya)
	const uy = 0.0
	uz := math.Sin(ya)
	vx := -uz * math.Sin(ta)
	vy := math.Cos(ta)
	vz := ux * math.Sin(ta)
	nx := uy*vz - uz*vy
	ny := uz*vx - ux*vz
	nz := ux*vy - uy*vx

	wobAmp := 0.23 * o.wobMul
	baseR := R
	if o.faceOn {
		baseR = R / (1 + 0.85*wobAmp)
	}
	halfLanes := float64(lanes-1) / 2.0
	edgeDiv := max(1.0, halfLanes)
	for w := 0; w < lanes; w++ {
		laneOff := (float64(w) - halfLanes) * 0.075
		edge := math.Abs(float64(w)-halfLanes) / edgeDiv
		for k := 0; k < segs; k++ {
			a := float64(k) / float64(segs) * 2 * math.Pi
			wob := (0.16*math.Sin(a*3-t*1.7+float64(w)*0.22) + 0.07*math.Sin(a*5+t*1.1)) * o.wobMul
			radial := 1.0
			off := laneOff + wob
			if o.faceOn {
				radial = 1 + wob
				off = laneOff
			}
			ca, sa := math.Cos(a), math.Sin(a)
			x := ux*ca + vx*sa + nx*off
			y := uy*ca + vy*sa + ny*off
			z := uz*ca + vz*sa + nz*off
			l := math.Sqrt(x*x + y*y + z*z)
			rr := baseR * radial
			px, py, zr := pt(x/l*rr, y/l*rr, z/l*rr)
			depth := (zr/R + 1) / 2
			dots = append(dots, orbDot{
				x: px, y: py, z: zr,
				r:     (o.rBase + o.rDepth*depth) * (1 - 0.25*edge) * rs,
				white: 0.52 - 0.44*depth + 0.18*edge,
				a:     0.4 + 0.6*depth,
			})
		}
	}
	return orbFinalizeFrame(dots, nil, o.rMin)
}
