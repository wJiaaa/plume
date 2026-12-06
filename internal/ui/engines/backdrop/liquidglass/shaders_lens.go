// shaders_lens.go 定义液态玻璃透镜折射着色器与轨道文字微光扫射着色器（1:1 对齐参考站点 engine.ts）。
package liquidglass

import "github.com/egoist/mygo/ui/shader"

// LensShader 读取 backdropSample 实时折射底层像素，叠加内部放大、3-tap RGB 色散、三层内倒角暗部、
// 6 次方菲涅耳高光、棚拍边缘光、点击白光闪耀、底部暖色焦散、确认态亮蓝融色与双层软阴影。
var LensShader = shader.MustCompile(`package main

var Center vec2
var HalfSize vec2
var Radius float
var Bevel float
var Refract float
var Magnify float
var Dispersion float
var Frost float
var Dissolve float
var Rim float
var Inner float
var Caustic float
var LightFlash float
var ShadowAmt float
var ShadowSoft float
var ShadowOff float
var DarkMix float
var TintColor vec4
var FillColor vec4

func sdRoundRect(p vec2, b vec2, r float) float {
	rr := min(r, min(b.x, b.y))
	q := abs(p) - b + vec2(rr, rr)
	return length(max(q, vec2(0.0, 0.0))) + min(max(q.x, q.y), 0.0) - rr
}

func domeHeight(d float, bevel float) float {
	t := pow(clamp(-d/max(bevel, 1.0), 0.0, 1.0), 1.0/1.4)
	return sqrt(max(0.0, 1.0-(1.0-t)*(1.0-t)))
}

func dimRGB(v float) float {
	return pow(clamp(v, 0.0, 1.0), 1.0/2.2)
}

func sampleBG(p vec2) vec3 {
	c := backdropSample(p)
	if c.a > 0.001 {
		return c.rgb / c.a
	}
	return mix(vec3(0.984, 0.984, 0.988), vec3(0.051, 0.055, 0.063), DarkMix)
}

func Fragment(dst vec4, pos vec2) vec4 {
	local := pos - Center
	dist := sdRoundRect(local, HalfSize, Radius)
	aa := max(0.85, 1.0/max(pixelScale(), 1.0))
	inside := 1.0 - smoothstep(-aa, aa, dist)
	outside := 1.0 - inside

	shOff := vec2(0.0, ShadowOff)
	dNear := sdRoundRect(local-shOff, HalfSize, Radius)
	dFar := sdRoundRect(local-shOff*1.55, HalfSize, Radius)
	near := 1.0 - smoothstep(-5.0, max(ShadowSoft, 1.0), dNear)
	far := 1.0 - smoothstep(-9.0, max(ShadowSoft*1.5, 1.0), dFar)
	ny := clamp(local.y/max(HalfSize.y, 1.0), -1.0, 1.0)
	vFade := smoothstep(-0.15, 0.9, ny)*0.90 + 0.10
	sh := clamp((near*0.65+far*0.45)*ShadowAmt*vFade*outside, 0.0, 0.85)
	shA := 1.0 - dimRGB(1.0-sh)

	if inside < 0.001 {
		return vec4(0.0, 0.0, 0.0, shA)
	}

	e := 1.25
	h := domeHeight(dist, Bevel)
	dx := sdRoundRect(local+vec2(e, 0.0), HalfSize, Radius)
	dy := sdRoundRect(local+vec2(0.0, e), HalfSize, Radius)
	hGrad := vec2(domeHeight(dx, Bevel)-h, domeHeight(dy, Bevel)-h) / e
	normal := normalize(vec3(-hGrad*38.0, 1.0))
	gradDir := normalize(vec2(dx-dist, dy-dist) + vec2(1e-5, 0.0))

	depth := clamp(1.0-h, 0.0, 1.0)
	edgeBand := max(Bevel*0.38, 2.0)
	edge := 1.0 - smoothstep(0.0, edgeBand, -dist)

	magnified := local / (Magnify*h + 1.0)
	bend := -gradDir * Refract * pow(edge, 1.6)
	split := Dispersion * 0.35
	baseP := Center + magnified
	rCol := sampleBG(baseP + bend*(1.0+split)).r
	gCol := sampleBG(baseP + bend).g
	bCol := sampleBG(baseP + bend*(1.0-split)).b
	glass := vec3(rCol, gCol, bCol)

	nx := clamp(local.x/max(HalfSize.x, 1.0), -1.0, 1.0)
	lit := 1.0 - Dissolve*0.85
	top := ((1.0-smoothstep(-0.05, 0.75, ny))*(1.0-nx*0.12)*0.16 + 0.015) * lit
	glass *= pow(clamp(vec3(1.0)-vec3(1.0, 1.0, 0.72)*top, vec3(0.0), vec3(1.0)), vec3(1.0/2.2))

	frostAmt := clamp(Frost*0.86, 0.0, 0.94)
	glass = mix(glass, TintColor.rgb, frostAmt)

	up := clamp(-gradDir.y, 0.0, 1.0)
	down := clamp(gradDir.y, 0.0, 1.0)
	left := clamp(-gradDir.x, 0.0, 1.0)
	right := clamp(gradDir.x, 0.0, 1.0)
	innerStr := Inner * mix(1.0, 0.55, DarkMix) * lit
	innerBand := smoothstep(-Bevel*0.20, -Bevel*0.024, dist)
	glass *= dimRGB(1.0 - innerBand*(up+left*0.6+right*0.3+down*0.15)*innerStr*1.9)
	deepBand := smoothstep(-Bevel*0.72, -Bevel*0.14, dist)
	glass *= dimRGB(1.0 - deepBand*left*innerStr*1.6)
	hx := (dist + Bevel*0.45) / max(Bevel*0.26, 1.0)
	ring := exp(-hx * hx)
	glass *= dimRGB(1.0 - ring*(right*0.85+up*0.45+left*0.35+down*0.25)*innerStr*1.25)

	fresnel := pow(clamp(1.0-normal.z, 0.0, 1.0), 6.0)
	rimW := max(1.3, 1.1/max(pixelScale(), 1.0))
	rimLine := 1.0 - smoothstep(0.0, rimW*2.2, abs(dist+rimW*1.6))
	fall := exp(-(local.y / 30.0) * (local.y / 30.0))
	studio := right*right*fall*0.95 + down*down*0.25 + left*left*0.60 + up*up*0.45
	rimCol := mix(vec3(1.0, 1.0, 1.0), vec3(0.86, 0.93, 1.0), DarkMix)
	glass += rimCol * (rimLine*studio*Rim + fresnel*0.22*Rim) * lit
	glass += vec3(1.0, 0.92, 0.86) * smoothstep(0.68, 0.98, depth) * down * Caustic * lit

	if LightFlash > 0.001 {
		rad := length(local) / max(min(HalfSize.x, HalfSize.y), 1.0)
		flash := exp(-rad*rad*2.2) * LightFlash * mix(0.45, 0.28, DarkMix)
		glass = mix(glass, vec3(1.0, 1.0, 1.0), clamp(flash, 0.0, 0.65))
	}

	if Dissolve > 0.001 {
		blueCol := FillColor.rgb
		spec := rimLine*(up*0.45+left*0.25+right*0.25)*0.32 + fresnel*0.18
		blueGlass := clamp(blueCol+vec3(spec), vec3(0.0), vec3(1.0))
		glass = mix(glass, blueGlass, clamp(Dissolve, 0.0, 1.0))
	}

	glass = clamp(glass, vec3(0.0), vec3(1.0))
	outA := clamp(inside+shA*(1.0-inside), 0.0, 1.0)
	return vec4(glass*inside, outA)
}
`)

// ShimmerShader 实现 2.0s 周期的轨道文字流动高光扫射。
var ShimmerShader = shader.MustCompile(`package main

var BaseColor vec4
var LitColor vec4
var Phase float
var BandWidth float

func Fragment(dst vec4, pos vec2) vec4 {
	sz := rectSize()
	w := max(sz.x, 1.0)
	bw := max(BandWidth, 40.0)
	center := mix(-0.35*w, 1.35*w, Phase)
	d := abs(pos.x-center) / (bw * 0.5)
	glow := clamp(1.0-d, 0.0, 1.0)
	glow = glow * glow * (3.0 - 2.0*glow)
	col := mix(BaseColor, LitColor, glow)
	return vec4(col.rgb*col.a, col.a)
}
`)

var (
	lensCenter     = LensShader.Uniform("Center")
	lensHalfSize   = LensShader.Uniform("HalfSize")
	lensRadius     = LensShader.Uniform("Radius")
	lensBevel      = LensShader.Uniform("Bevel")
	lensRefract    = LensShader.Uniform("Refract")
	lensMagnify    = LensShader.Uniform("Magnify")
	lensDispersion = LensShader.Uniform("Dispersion")
	lensFrost      = LensShader.Uniform("Frost")
	lensDissolve   = LensShader.Uniform("Dissolve")
	lensRim        = LensShader.Uniform("Rim")
	lensInner      = LensShader.Uniform("Inner")
	lensCaustic    = LensShader.Uniform("Caustic")
	lensLightFlash = LensShader.Uniform("LightFlash")
	lensShadowAmt  = LensShader.Uniform("ShadowAmt")
	lensShadowSoft = LensShader.Uniform("ShadowSoft")
	lensShadowOff  = LensShader.Uniform("ShadowOff")
	lensDarkMix    = LensShader.Uniform("DarkMix")
	lensTintColor  = LensShader.Uniform("TintColor")
	lensFillColor  = LensShader.Uniform("FillColor")

	shimmerBase  = ShimmerShader.Uniform("BaseColor")
	shimmerLit   = ShimmerShader.Uniform("LitColor")
	shimmerPhase = ShimmerShader.Uniform("Phase")
	shimmerBandW = ShimmerShader.Uniform("BandWidth")
)
