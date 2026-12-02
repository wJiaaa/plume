// thinking_orb_math.go 提供预设尺寸缓存解析、噪声/斐波那契球面投影、连续 darkMix 灰阶与深度排序。
package main

import (
	"math"
	"slices"
	"sync"
)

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

// resolveOrbPreset 对齐 thinking-orbs 的 resolvePreset(state, size)。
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
	resolved := orbResolved{mode: mode, speed: preset.speed, opts: opts}

	orbPresetMu.Lock()
	orbPresetCache[key] = resolved
	orbPresetMu.Unlock()
	return resolved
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

func orbFibDir(i, n int) [3]float64 {
	golden := math.Pi * (3 - math.Sqrt(5))
	y := 1 - 2*(float64(i)+0.5)/float64(n)
	rad := math.Sqrt(max(0, 1-y*y))
	a := float64(i) * golden
	return [3]float64{rad * math.Cos(a), y, rad * math.Sin(a)}
}

func orbAngleDelta(a, b float64) float64 {
	return math.Atan2(math.Sin(a-b), math.Cos(a-b))
}

type orbProj func(x, y, z float64) (px, py, pz float64)

func orbMakeProj(yaw, tilt, cx, cy, scale float64) orbProj {
	st := math.Sin(tilt)
	ct := math.Cos(tilt)
	sy := math.Sin(yaw)
	cyw := math.Cos(yaw)
	return func(x, y, z float64) (float64, float64, float64) {
		x1 := x*cyw + z*sy
		z1 := -x*sy + z*cyw
		y1 := y*ct - z1*st
		z2 := y*st + z1*ct
		return cx + x1*scale, cy - y1*scale, z2
	}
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

func orbFinalizeFrame(dots []orbDot, lines []orbLine, rMin float64) orbFrame {
	if rMin <= 0 {
		rMin = 0.3
	}
	visibleDots := make([]orbDot, 0, len(dots))
	for _, d := range dots {
		if d.a < 0.02 {
			continue
		}
		if d.r < rMin {
			d.r = rMin
		}
		visibleDots = append(visibleDots, d)
	}
	slices.SortStableFunc(visibleDots, func(a, b orbDot) int {
		switch {
		case a.z < b.z:
			return -1
		case a.z > b.z:
			return 1
		default:
			return 0
		}
	})
	visibleLines := make([]orbLine, 0, len(lines))
	for _, l := range lines {
		if l.a < 0.02 {
			continue
		}
		visibleLines = append(visibleLines, l)
	}
	return orbFrame{dots: visibleDots, lines: visibleLines}
}
