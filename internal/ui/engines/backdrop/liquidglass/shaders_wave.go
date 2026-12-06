// shaders_wave.go 定义全屏向心吸合涟漪着色器（GatherShader）与全屏双页液态玻璃波面横扫着色器（WaveShader）。
package liquidglass

import "github.com/egoist/mygo/ui/shader"

// GatherShader 1:1 复刻 glass-gather.ts：将整页向滑块中心弯曲吸合并扩散一道带 RGB 色散与柔雾的径向涟漪。
var GatherShader = shader.MustCompile(`package main

var Origin vec2
var Span float
var Gather float
var Haze float
var RingFront float
var RingWidth float
var RingAmp float
var SplitPx float

func LayerEffect(pos vec2) vec4 {
	d := pos - Origin
	dist := length(d)
	dir := vec2(0.0, 0.0)
	if dist > 0.001 {
		dir = d / dist
	}
	reach := max(Span*1.15, 1.0)
	within := 1.0 - smoothstep(0.6*reach, reach, dist)
	near := exp(-dist / max(0.45*Span, 1.0))

	move := d * Gather * 0.16 * near
	u := (dist - RingFront) / max(RingWidth, 1.0)
	crest := exp(-u * u)
	trough := exp(-pow((u+2.6)/1.4, 2.0))
	move -= dir * (crest*22.0 - trough*8.0) * RingAmp * within

	sp := pos + move
	blur := Haze * near * near * smoothstep(48.0, 48.0+0.22*Span, dist)
	blur += 14.0 * RingAmp * exp(-pow((u*0.5+0.2)/0.9, 2.0)) * within

	col := layerSample(sp)
	if blur > 0.5 {
		acc := col * 2.0
		r1 := min(blur, 14.0)
		r2 := r1 * 0.7071
		acc += layerSample(sp+vec2(r1, 0.0)) + layerSample(sp-vec2(r1, 0.0)) +
			layerSample(sp+vec2(0.0, r1)) + layerSample(sp-vec2(0.0, r1)) +
			layerSample(sp+vec2(r2, r2))*0.85 + layerSample(sp+vec2(-r2, r2))*0.85 +
			layerSample(sp+vec2(r2, -r2))*0.85 + layerSample(sp+vec2(-r2, -r2))*0.85
		col = acc / 9.4
	}

	split := crest * RingAmp * SplitPx * within
	if split > 0.25 {
		col.r = layerSample(sp + dir*split).r
		col.b = layerSample(sp - dir*split).b
	}
	return col
}
`)

// WaveShader 1:1 复刻 glass-wave-renderer.ts 主波面着色器：
// 单 Pass 同步采样旧页（layerSample）与底层新页（backdropSample），以有机双谐波环形波前横扫全屏，
// 叠加波面透镜折射、光谱色散、非对称前后模糊、青蓝紫余弦光带、波峰纯白高光与四边 7 鼓包呼吸彩晕。
var WaveShader = shader.MustCompile(`package main

var Origin vec2
var Radius float
var Time float
var Energy float
var Held float
var ScaleK float
var RimAmt float
var HairAmt float
var FadeOut float
var DarkMix float

func quintic(t float) float {
	x := clamp(t, 0.0, 1.0)
	return x * x * x * (x*(x*6.0-15.0) + 10.0)
}

func cosinePalette(t float) vec3 {
	const tau = 6.2831853
	a := vec3(0.3868, 0.4775, 0.9051)
	b := vec3(0.3987, 0.2431, 0.0931)
	d := vec3(0.4333, 0.0268, 0.7671)
	return clamp(a+b*cos(tau*(0.5*t+d)), vec3(0.0), vec3(1.0))
}

func sampleOld(p vec2, blurR float) vec3 {
	c := layerSample(p)
	if blurR > 0.6 {
		r := min(blurR, 18.0)
		acc := c*2.0 +
			layerSample(p+vec2(r, 0.0)) + layerSample(p-vec2(r, 0.0)) +
			layerSample(p+vec2(0.0, r)) + layerSample(p-vec2(0.0, r))
		c = acc / 6.0
	}
	if c.a > 0.001 {
		return c.rgb / c.a
	}
	return mix(vec3(0.984, 0.984, 0.988), vec3(0.051, 0.055, 0.063), DarkMix)
}

func sampleNew(p vec2, blurR float) vec3 {
	// 底层新页已由 Options.BackdropBlur 做硬件高斯柔焦，此处只需轻量十字平滑补充局部焦散柔和度。
	c := backdropSample(p)
	if blurR > 4.0 {
		r := min(blurR*0.45, 10.0)
		acc := c*2.0 +
			backdropSample(p+vec2(r, 0.0)) + backdropSample(p-vec2(r, 0.0)) +
			backdropSample(p+vec2(0.0, r)) + backdropSample(p-vec2(0.0, r))
		c = acc / 6.0
	}
	if c.a > 0.001 {
		return c.rgb / c.a
	}
	return mix(vec3(0.984, 0.984, 0.988), vec3(0.051, 0.055, 0.063), DarkMix)
}

func LayerEffect(pos vec2) vec4 {
	sz := rectSize()
	k := max(ScaleK, 0.6)
	p := pos / k
	o := Origin / k
	q := p - o
	l := length(q)
	n := vec2(1.0, 0.0)
	if l > 0.001 {
		n = q / l
	}
	a := atan2(q.y, q.x)

	bend := 0.62*sin(2.0*a+Time*1.1) + 0.38*sin(3.0*a-Time*1.5+1.7)
	d := (l - Radius) + 13.2*bend

	lensW := 90.0 * 1.5
	blurSpan := 144.0
	if d > 0.0 {
		lensW = 90.0 * 0.85
		blurSpan = 54.0
	}
	u := d / lensW
	lift := exp(-u * u)
	swollen := n * Energy * 20.4 * lift * Held * k
	sp := pos - swollen

	bu := d / blurSpan
	blurR := Energy * 10.8 * exp(-bu*bu) * Held * k
	split := swollen * 0.42
	cover := smoothstep(-60.0, 60.0, d)

	var col vec3
	if cover >= 0.995 {
		col = sampleOld(sp, blurR)
		if length(split) > 0.6 {
			col.r = sampleOld(sp+split, blurR*0.6).r
			col.b = sampleOld(sp-split, blurR*0.6).b
		}
	} else if cover <= 0.005 {
		col = sampleNew(sp, blurR)
		if length(split) > 0.6 {
			col.r = sampleNew(sp+split, blurR*0.6).r
			col.b = sampleNew(sp-split, blurR*0.6).b
		}
	} else {
		oldCol := sampleOld(sp, blurR)
		newCol := sampleNew(sp, blurR)
		if length(split) > 0.6 {
			oldCol.r = sampleOld(sp+split, blurR*0.6).r
			oldCol.b = sampleOld(sp-split, blurR*0.6).b
			newCol.r = sampleNew(sp+split, blurR*0.6).r
			newCol.b = sampleNew(sp-split, blurR*0.6).b
		}
		col = mix(newCol, oldCol, cover)
	}

	inset := min(min(p.x, sz.x/k-p.x), min(p.y, sz.y/k-p.y))
	lobes := 0.5 + 0.5*sin(2.0*a+Time*1.4)*cos(a-Time*0.7+1.2)
	bandA := 0.0
	if d >= 0.0 {
		bandA = quintic(1.0 - d/78.0)
	} else {
		tailW := 180.0 * mix(0.6, 1.3, lobes)
		bandA = pow(1.0-clamp(-d/tailW, 0.0, 1.0), 2.3)
	}
	bandA *= Energy * 0.68 * mix(0.65, 1.0, exp(-inset/140.0)) * Held

	perim := atan2(p.y-sz.y/(2.0*k), p.x-sz.x/(2.0*k))
	lumps := 0.55 +
		0.18*sin(2.0*perim+Time*0.9+0.4) +
		0.15*sin(3.0*perim-Time*1.1+1.9) +
		0.12*cos(4.0*perim+Time*0.7+3.1)
	reached := smoothstep(42.0, -36.0, d)
	rimW := max(14.0*mix(0.65, 1.45, lumps), 6.0)
	hk := inset / rimW
	shimmer := 0.5 + 0.5*sin(3.0*perim+Time*2.1)
	rimA := exp(-hk*hk) * reached * RimAmt * 0.62 * mix(1.0, 0.72+0.28*shimmer, 0.6)

	hairW := max(1.5/sqrt(k), 0.9)
	hairA := exp(-pow(inset/hairW, 2.0)) * reached * HairAmt * 0.88

	flow := fract(a/6.2831853 + Time*0.16 + d*0.0012)
	glowRGB := cosinePalette(flow)
	luma := dot(glowRGB, vec3(0.299, 0.587, 0.114))
	glowRGB = clamp(mix(vec3(luma), glowRGB, 1.24), vec3(0.0), vec3(1.0))
	glowRGB = mix(glowRGB, mix(glowRGB, vec3(1.0), 0.45), 0.5*exp(-pow((d-30.0)/50.0, 2.0)))
	glowRGB = mix(glowRGB, glowRGB*0.72, 0.45*exp(-pow((d+84.0)/72.0, 2.0)))
	crestWhite := 0.72 * exp(-pow((d+8.0)/26.0, 2.0))
	glowRGB = mix(glowRGB, vec3(0.99, 0.995, 1.0), crestWhite)

	totalGlow := clamp(bandA+rimA, 0.0, 0.92) * FadeOut
	col = mix(col, glowRGB, totalGlow)
	col = mix(col, vec3(0.98, 0.99, 1.0), clamp(hairA*0.95*FadeOut, 0.0, 0.95))

	nHash := fract(sin(dot(pos, vec2(12.9898, 78.233))) * 43758.5453)
	col += (nHash - 0.5) * (1.0 / 255.0)
	return vec4(clamp(col, vec3(0.0), vec3(1.0)), 1.0)
}
`)

var (
	gatherOrigin    = GatherShader.Uniform("Origin")
	gatherSpan      = GatherShader.Uniform("Span")
	gatherAmount    = GatherShader.Uniform("Gather")
	gatherHaze      = GatherShader.Uniform("Haze")
	gatherRingFront = GatherShader.Uniform("RingFront")
	gatherRingWidth = GatherShader.Uniform("RingWidth")
	gatherRingAmp   = GatherShader.Uniform("RingAmp")
	gatherSplitPx   = GatherShader.Uniform("SplitPx")

	waveOrigin  = WaveShader.Uniform("Origin")
	waveRadius  = WaveShader.Uniform("Radius")
	waveTime    = WaveShader.Uniform("Time")
	waveEnergy  = WaveShader.Uniform("Energy")
	waveHeld    = WaveShader.Uniform("Held")
	waveScaleK  = WaveShader.Uniform("ScaleK")
	waveRimAmt  = WaveShader.Uniform("RimAmt")
	waveHairAmt = WaveShader.Uniform("HairAmt")
	waveFadeOut = WaveShader.Uniform("FadeOut")
	waveDarkMix = WaveShader.Uniform("DarkMix")
)
