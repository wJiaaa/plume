// thinking_orb_math.go 提供预设尺寸与恒定几何缓存解析、噪声/斐波那契球面投影、连续 darkMix 灰阶与零分配稳定深度排序。
package thinking

import (
	"math"
	"sync"
)

type orbSpherePt struct {
	x       float64
	y       float64
	z       float64
	lon     float64
	ringIdx int
}

type orbOrbitSpec struct {
	roRatio   float64
	h2        float64
	ux, uy    float64
	vx, vy    float64
	vz        float64
	speed     float64
	ghostUnit [][3]float64
}

type orbAngleCS struct {
	a, ca, sa float64
	a3, a5    float64
}

type orbPrecomputed struct {
	fibDirs      [][3]float64
	spherePts    []orbSpherePt
	ringCount    int
	orbits       []orbOrbitSpec
	ribbonAngles []orbAngleCS
	rubikMoves   []orbRubikMove
}

type orbPresetCacheKey struct {
	mode string
	size int
}

var (
	orbPresetMu    sync.RWMutex
	orbPresetCache = map[orbPresetCacheKey]orbResolved{}
)

// orbNearestPresetSize 把任意渲染尺寸映射到最接近的预设档位（20/32/64）。
func orbNearestPresetSize(size float64) int {
	switch {
	case size <= 26:
		return 20
	case size <= 48:
		return 32
	default:
		return 64
	}
}

// resolveOrbPreset 对齐 thinking-orbs 的 resolvePreset(state, size)，并一次性预计算与帧时刻无关的静态几何表。
func resolveOrbPreset(state string, size float64) orbResolved {
	mode, ok := orbStateToMode[state]
	if !ok {
		mode = "ring"
	}
	presetSize := orbNearestPresetSize(size)
	key := orbPresetCacheKey{mode: mode, size: presetSize}

	orbPresetMu.RLock()
	if hit, ok := orbPresetCache[key]; ok {
		orbPresetMu.RUnlock()
		return hit
	}
	orbPresetMu.RUnlock()

	preset := orbPresets[mode][presetSize]
	opts := orbBaseProfiles[mode]
	if preset.count != 1 {
		opts = orbScaleCounts(opts, preset.count)
	}
	if preset.size != 1 {
		opts = orbScaleRadii(opts, preset.size)
	}
	if preset.hasExtra {
		if preset.extra.scanMul != 0 {
			opts.scanMul = preset.extra.scanMul
		}
		if preset.extra.dimBase != 0 {
			opts.dimBase = preset.extra.dimBase
		}
		if preset.extra.hasSpin {
			opts.spin = preset.extra.spin
			opts.hasSpin = true
		}
		if preset.extra.bandMul != 0 {
			opts.bandMul = preset.extra.bandMul
		}
		if preset.extra.wobMul != 0 {
			opts.wobMul = preset.extra.wobMul
		}
		if preset.extra.spread != 0 {
			opts.spread = preset.extra.spread
		}
	}
	resolved := orbResolved{
		mode:  mode,
		speed: preset.speed,
		opts:  opts,
		pre:   buildOrbPrecomputed(mode, opts),
	}

	orbPresetMu.Lock()
	orbPresetCache[key] = resolved
	orbPresetMu.Unlock()
	return resolved
}

func buildOrbPrecomputed(mode string, o orbOpts) orbPrecomputed {
	var pre orbPrecomputed
	switch mode {
	case "globe", "rubik":
		pre.spherePts = buildOrbSphereGrid(o.latRings, o.lonDensity)
		if mode == "rubik" {
			pre.rubikMoves = orbMakeMoves(o.moveCount)
		}
	case "wave":
		pre.spherePts = buildOrbSphereGrid(o.rings, o.lonDensity)
		pre.ringCount = o.rings + 1
	case "braid":
		pre.fibDirs = buildOrbFibDirs(o.ghostN)
	case "ribbon", "ring":
		pre.fibDirs = buildOrbFibDirs(o.ghostN)
		if o.segs > 0 {
			pre.ribbonAngles = make([]orbAngleCS, o.segs)
			for k := 0; k < o.segs; k++ {
				a := float64(k) / float64(o.segs) * 2 * math.Pi
				pre.ribbonAngles[k] = orbAngleCS{
					a:  a,
					ca: math.Cos(a),
					sa: math.Sin(a),
					a3: a * 3,
					a5: a * 5,
				}
			}
		}
	case "web":
		pre.fibDirs = buildOrbFibDirs(o.nodeN)
	case "orbits":
		pre.orbits = buildOrbOrbitSpecs(o.orbitN, o.ghostN)
	}
	return pre
}

func buildOrbFibDirs(n int) [][3]float64 {
	if n <= 0 {
		return nil
	}
	dirs := make([][3]float64, n)
	golden := math.Pi * (3 - math.Sqrt(5))
	invN := 1.0 / float64(n)
	for i := 0; i < n; i++ {
		y := 1 - 2*(float64(i)+0.5)*invN
		rad := math.Sqrt(max(0, 1-y*y))
		a := float64(i) * golden
		dirs[i] = [3]float64{rad * math.Cos(a), y, rad * math.Sin(a)}
	}
	return dirs
}

func buildOrbSphereGrid(rings, lonDensity int) []orbSpherePt {
	if rings <= 0 || lonDensity <= 0 {
		return nil
	}
	pts := make([]orbSpherePt, 0, (rings+1)*lonDensity)
	for li := 0; li <= rings; li++ {
		lat := -math.Pi/2 + float64(li)/float64(rings)*math.Pi
		cosLat := math.Cos(lat)
		sinLat := math.Sin(lat)
		lonCount := max(1, orbJSRound(math.Abs(cosLat)*float64(lonDensity)))
		for lj := 0; lj < lonCount; lj++ {
			lon := float64(lj) / float64(lonCount) * 2 * math.Pi
			pts = append(pts, orbSpherePt{
				x:       cosLat * math.Cos(lon),
				y:       sinLat,
				z:       cosLat * math.Sin(lon),
				lon:     lon,
				ringIdx: li,
			})
		}
	}
	return pts
}

func buildOrbOrbitSpecs(orbitN, ghostN int) []orbOrbitSpec {
	if orbitN <= 0 {
		return nil
	}
	ghostCS := make([][2]float64, ghostN)
	for k := 0; k < ghostN; k++ {
		a := float64(k) / float64(ghostN) * 2 * math.Pi
		ghostCS[k] = [2]float64{math.Cos(a), math.Sin(a)}
	}
	specs := make([]orbOrbitSpec, orbitN)
	for orb := 0; orb < orbitN; orb++ {
		forb := float64(orb)
		h1 := orbHashD(forb, 1.7)
		h2 := orbHashD(forb, 5.2)
		h3 := orbHashD(forb, 8.9)
		roRatio := 0.45 + 0.52*h1
		th := h1 * 2 * math.Pi
		phi := math.Acos(2*h2 - 1)
		sinPhi := math.Sin(phi)
		nx := sinPhi * math.Cos(th)
		ny := math.Cos(phi)
		nz := sinPhi * math.Sin(th)
		ux := -ny
		uy := nx
		ul := max(1e-6, math.Sqrt(ux*ux+uy*uy))
		ux /= ul
		uy /= ul
		vx := -nz * uy
		vy := nz * ux
		vz := nx*uy - ny*ux
		dir := -1.0
		if h3 > 0.5 {
			dir = 1.0
		}
		ghostUnit := make([][3]float64, ghostN)
		for k, cs := range ghostCS {
			ca, sa := cs[0], cs[1]
			ghostUnit[k] = [3]float64{
				(ux*ca + vx*sa) * roRatio,
				(uy*ca + vy*sa) * roRatio,
				(vz * sa) * roRatio,
			}
		}
		specs[orb] = orbOrbitSpec{
			roRatio:   roRatio,
			h2:        h2,
			ux:        ux,
			uy:        uy,
			vx:        vx,
			vy:        vy,
			vz:        vz,
			speed:     (0.25 + 0.55*h3) * dir,
			ghostUnit: ghostUnit,
		}
	}
	return specs
}

func orbJSRound(x float64) int {
	return int(math.Floor(x + 0.5))
}

func orbScaleCounts(o orbOpts, scale float64) orbOpts {
	rt := math.Sqrt(scale)
	if o.latRings > 0 && o.lonDensity > 0 {
		o.latRings = max(2, orbJSRound(float64(o.latRings)*rt))
		o.lonDensity = max(2, orbJSRound(float64(o.lonDensity)*rt))
	} else if o.rings > 0 && o.lonDensity > 0 {
		o.rings = max(2, orbJSRound(float64(o.rings)*rt))
		o.lonDensity = max(2, orbJSRound(float64(o.lonDensity)*rt))
	}
	if o.lanes > 0 && o.segs > 0 {
		o.lanes = max(2, orbJSRound(float64(o.lanes)*rt))
		o.segs = max(2, orbJSRound(float64(o.segs)*rt))
	}
	if o.orbitN > 0 {
		o.orbitN = max(1, orbJSRound(float64(o.orbitN)*scale))
	}
	if o.hasGhostN && o.ghostN != 0 {
		o.ghostN = max(1, orbJSRound(float64(o.ghostN)*scale))
	}
	if o.nodeN > 0 {
		o.nodeN = max(1, orbJSRound(float64(o.nodeN)*scale))
	}
	if o.strandN > 0 {
		o.strandN = max(1, orbJSRound(float64(o.strandN)*scale))
	}
	if o.signals > 0 {
		o.signals = max(1, orbJSRound(float64(o.signals)*scale))
	}
	if o.iconD > 0 {
		o.iconD = max(0.02, o.iconD*scale)
	}
	return o
}

func orbScaleRadii(o orbOpts, scale float64) orbOpts {
	o.rBase *= scale
	o.rDepth *= scale
	o.rActive *= scale
	o.rDot *= scale
	o.ghostR *= scale
	o.partR *= scale
	o.partRDepth *= scale
	o.nodeR *= scale
	o.nodeRDepth *= scale
	o.rSizeMul *= scale
	return o
}

func orbLerp(a, b, f float64) float64 {
	return a + (b-a)*f
}

func orbFrac(x float64) float64 {
	return x - math.Floor(x)
}

func orbHashD(a, b float64) float64 {
	h := math.Sin(a*12.9898+b*78.233) * 43758.5453
	return h - math.Floor(h)
}

func orbVnoise(x, y float64) float64 {
	xi := math.Floor(x)
	yi := math.Floor(y)
	fx := x - xi
	fy := y - yi
	fx = fx * fx * (3 - 2*fx)
	fy = fy * fy * (3 - 2*fy)
	a := orbHashD(xi, yi)
	b := orbHashD(xi+1, yi)
	c := orbHashD(xi, yi+1)
	d := orbHashD(xi+1, yi+1)
	return a + (b-a)*fx + (c-a)*fy + (a-b-c+d)*fx*fy
}

func orbAngleDelta(a, b float64) float64 {
	return math.Atan2(math.Sin(a-b), math.Cos(a-b))
}

type orbProjMatrix struct {
	st, ct  float64
	sy, cyw float64
	cx, cy  float64
	scale   float64
}

func orbNewProj(yaw, tilt, cx, cy, scale float64) orbProjMatrix {
	return orbProjMatrix{
		st:    math.Sin(tilt),
		ct:    math.Cos(tilt),
		sy:    math.Sin(yaw),
		cyw:   math.Cos(yaw),
		cx:    cx,
		cy:    cy,
		scale: scale,
	}
}

func (p orbProjMatrix) project(x, y, z float64) (px, py, pz float64) {
	x1 := x*p.cyw + z*p.sy
	z1 := -x*p.sy + z*p.cyw
	y1 := y*p.ct - z1*p.st
	z2 := y*p.st + z1*p.ct
	return p.cx + x1*p.scale, p.cy - y1*p.scale, z2
}

func orbRadiusScale(size, pow float64) float64 {
	return math.Pow(size/300.0, pow)
}

func orbSmoothE(x float64) float64 {
	return x * x * (3 - 2*x)
}

// orbInkGray 按连续明暗混合系数 darkMix（0=浅色，1=深色）把灰度权重映射为纯单色灰阶，
// 保证明暗主题切换时思考球随全局调色板同步平滑过渡而非布尔跳变。
func orbInkGray(w float64, darkMix float32) float32 {
	w = min(1, max(0, w))
	t := float64(min(1, max(0, darkMix)))
	v := w*(1-t) + (1-w)*t
	return float32(math.Floor(v*255+0.5)) / 255.0
}
