// thinking_orb_paths.go 实现 Morph、Orbits 与 Ribbon 三种路径形态思考球零分配帧生成器。
package thinking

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

const orbMorphSamples = 160

// orbMorphBaseSamples 在包初始化时预采样圆/三角/方各 160 个等参点，消除每帧 320 次闭包与三角函数求值。
var orbMorphBaseSamples = func() [3][orbMorphSamples][2]float64 {
	circle := func(f float64) [2]float64 {
		a := -math.Pi/2 + f*2*math.Pi
		return [2]float64{math.Cos(a) * 0.24, math.Sin(a) * 0.24}
	}
	triangle := orbPolyPath([][2]float64{
		{0, -0.26},
		{0.24, 0.16},
		{-0.24, 0.16},
	})
	square := orbPolyPath([][2]float64{
		{0, -0.2},
		{0.2, -0.2},
		{0.2, 0.2},
		{-0.2, 0.2},
		{-0.2, -0.2},
	})
	cycle := [3]orbPathFn{circle, triangle, square}
	var out [3][orbMorphSamples][2]float64
	for k, fn := range cycle {
		for i := 0; i < orbMorphSamples; i++ {
			out[k][i] = fn(float64(i) / float64(orbMorphSamples))
		}
	}
	return out
}()

// orbFrameMorph 对齐 thinking-orbs 的 frameMorph（shaping：圆→三角→方 轮廓点列变形）。
func orbFrameMorph(size, t float64, o orbOpts, scratch *orbRenderScratch) orbFrame {
	const (
		holdDur  = 1.4
		morphDur = 0.9
		segDur   = holdDur + morphDur
		kCount   = len(orbMorphBaseSamples)
	)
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
	sA := &orbMorphBaseSamples[k]
	sB := sA
	if held < 0 {
		sB = &orbMorphBaseSamples[(k+1)%kCount]
	}

	var pts [orbMorphSamples][2]float64
	if m == 0 {
		for i := 0; i < orbMorphSamples; i++ {
			pts[i] = [2]float64{sA[i][0] * sprd, sA[i][1] * sprd}
		}
	} else {
		for i := 0; i < orbMorphSamples; i++ {
			a := sA[i]
			b := sB[i]
			pts[i] = [2]float64{
				(a[0] + (b[0]-a[0])*m) * sprd,
				(a[1] + (b[1]-a[1])*m) * sprd,
			}
		}
	}
	var segLens [orbMorphSamples]float64
	total := 0.0
	for i := 0; i < orbMorphSamples; i++ {
		a := pts[i]
		b := pts[(i+1)%orbMorphSamples]
		dx := b[0] - a[0]
		dy := b[1] - a[1]
		l := math.Sqrt(dx*dx + dy*dy)
		segLens[i] = l
		total += l
	}

	n := max(6, orbJSRound(34*o.iconD))
	re := o.rDot * 1.35 * sprd
	pulse := 1 + 0.02*math.Sin(local*3.1)
	dots := scratch.resetDots(n)
	c2 := size / 2
	dotR := max(0.35, re*size)
	seg := 0
	acc := 0.0
	invN := 1.0 / float64(n)
	for k2 := 0; k2 < n; k2++ {
		target := float64(k2) * invN * total
		for acc+segLens[seg] < target && seg < orbMorphSamples-1 {
			acc += segLens[seg]
			seg++
		}
		a := pts[seg]
		b := pts[(seg+1)%orbMorphSamples]
		f := 0.0
		if segLens[seg] > 0 {
			f = min(1, (target-acc)/segLens[seg])
		}
		x := (a[0] + (b[0]-a[0])*f) * pulse
		y := (a[1] + (b[1]-a[1])*f) * pulse
		dots = append(dots, orbDot{
			x: c2 + x*size, y: c2 + y*size, z: 0,
			r:     dotR,
			white: 0.1,
			a:     1,
		})
	}
	return scratch.finalize(dots, nil, o.rMin)
}

// orbFrameOrbits 对齐 thinking-orbs 的 frameOrbits（working：3D 倾斜轨道与运行粒子）。
func orbFrameOrbits(size, t float64, o orbOpts, pre *orbPrecomputed, scratch *orbRenderScratch) orbFrame {
	cx, cy := size/2, size/2
	R := size / 2 * 0.82
	proj := orbNewProj(t*0.12, 0.3, cx, cy, 1)
	rs := orbRadiusScale(size, o.rsPow)
	particles := o.particles
	dots := scratch.resetDots(o.orbitN * (o.ghostN + particles))
	ghostR := o.ghostR * rs
	invParticles := 0.0
	if particles > 0 {
		invParticles = 2 * math.Pi / float64(particles)
	}

	for i := range pre.orbits {
		orb := &pre.orbits[i]
		ro := R * orb.roRatio
		invRo := 1.0 / ro
		for _, g := range orb.ghostUnit {
			px, py, z := proj.project(g[0]*R, g[1]*R, g[2]*R)
			depth := (z*invRo + 1) * 0.5
			dots = append(dots, orbDot{
				x: px, y: py, z: z,
				r:     ghostR,
				white: 0.72,
				a:     o.ghostA * (0.4 + 0.6*depth),
			})
		}
		baseA := t*orb.speed + orb.h2*6
		for m := 0; m < particles; m++ {
			a := baseA + float64(m)*invParticles
			sa, ca := math.Sincos(a)
			px, py, z := proj.project((orb.ux*ca+orb.vx*sa)*ro, (orb.uy*ca+orb.vy*sa)*ro, orb.vz*sa*ro)
			depth := (z*invRo + 1) * 0.5
			dots = append(dots, orbDot{
				x: px, y: py, z: z,
				r:     (o.partR + o.partRDepth*depth) * rs,
				white: 0.3 - 0.22*depth,
				a:     1,
			})
		}
	}
	return scratch.finalize(dots, nil, o.rMin)
}

// orbFrameRibbon 对齐 thinking-orbs 的 frameRibbon（composing 多车道丝带，及 faceOn=true 时的 breathing 波动圆环）。
func orbFrameRibbon(size, t float64, o orbOpts, pre *orbPrecomputed, scratch *orbRenderScratch) orbFrame {
	cx, cy := size/2, size/2
	R := size / 2 * 0.78
	invR := 1.0 / R
	spin := o.spin
	const camTilt = 0.3
	proj := orbNewProj(t*0.1*spin, camTilt, cx, cy, 1)
	rs := orbRadiusScale(size, o.rsPow)

	lanes := max(1, orbJSRound(float64(o.lanes)*o.bandMul))
	segs := len(pre.ribbonAngles)
	dots := scratch.resetDots(len(pre.fibDirs) + lanes*segs)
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

	ya := t * 0.24 * spin
	ta := 0.55 + 0.3*math.Sin(t*0.18)*spin
	if o.faceOn {
		ta = -camTilt
	}
	uz, ux := math.Sincos(ya)
	sinTa, cosTa := math.Sincos(ta)
	vx := -uz * sinTa
	vy := cosTa
	vz := ux * sinTa
	nx := -uz * vy
	ny := uz*vx - ux*vz
	nz := ux * vy

	wobAmp := 0.23 * o.wobMul
	baseR := R
	if o.faceOn {
		baseR = R / (1 + 0.85*wobAmp)
	}
	halfLanes := float64(lanes-1) / 2.0
	edgeDiv := max(1.0, halfLanes)

	// 预计算与车道 w 无关的 seg 级正弦项（sin(a*3-t*1.7)、cos(a*3-t*1.7) 与 0.07*sin(a*5+t*1.1)），
	// 使 lanes×segs 内层循环实现零 math.Sin 调用（和角公式精度 <1e-15，完全无损）。
	var sinB3Buf, cosB3Buf, wob5Buf [128]float64
	sinB3 := sinB3Buf[:0]
	cosB3 := cosB3Buf[:0]
	wob5 := wob5Buf[:0]
	if segs > len(sinB3Buf) {
		sinB3 = make([]float64, segs)
		cosB3 = make([]float64, segs)
		wob5 = make([]float64, segs)
	} else {
		sinB3 = sinB3Buf[:segs]
		cosB3 = cosB3Buf[:segs]
		wob5 = wob5Buf[:segs]
	}
	t17 := t * 1.7
	t11 := t * 1.1
	for k := 0; k < segs; k++ {
		ang := pre.ribbonAngles[k]
		s3, c3 := math.Sincos(ang.a3 - t17)
		sinB3[k] = 0.16 * s3
		cosB3[k] = 0.16 * c3
		wob5[k] = 0.07 * math.Sin(ang.a5+t11)
	}

	for w := 0; w < lanes; w++ {
		laneOff := (float64(w) - halfLanes) * 0.075
		edge := math.Abs(float64(w)-halfLanes) / edgeDiv
		rEdgeMul := (1 - 0.25*edge) * rs
		whiteBase := 0.52 + 0.18*edge
		sinW, cosW := math.Sincos(float64(w) * 0.22)
		for k := 0; k < segs; k++ {
			ang := pre.ribbonAngles[k]
			wob := (sinB3[k]*cosW + cosB3[k]*sinW + wob5[k]) * o.wobMul
			radial := 1.0
			off := laneOff + wob
			if o.faceOn {
				radial = 1 + wob
				off = laneOff
			}
			x := ux*ang.ca + vx*ang.sa + nx*off
			y := vy*ang.sa + ny*off
			z := uz*ang.ca + vz*ang.sa + nz*off
			scale := (baseR * radial) / math.Sqrt(x*x+y*y+z*z)
			px, py, zr := proj.project(x*scale, y*scale, z*scale)
			depth := (zr*invR + 1) * 0.5
			dots = append(dots, orbDot{
				x: px, y: py, z: zr,
				r:     (o.rBase + o.rDepth*depth) * rEdgeMul,
				white: whiteBase - 0.44*depth,
				a:     0.4 + 0.6*depth,
			})
		}
	}
	return scratch.finalize(dots, nil, o.rMin)
}
