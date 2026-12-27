// comp_space.go 提供正式开场的窗口空间抖动：整块窗口的果冻形变、一圈圈扫过窗口的空间波，以及波上的明暗与彩边。
package shaders

const compScSpaceSource = `
var Jelly vec4
var JellyTop vec4

// jellyDisp 返回整块窗口的形变位移：以接触点为支点歪斜、拉伸，顶边慢半拍；下沿在接触点附近像水面一样被拽下来。
func jellyDisp(P vec2) vec2 {
	if Jelly.z == 0.0 && Jelly.w == 0.0 && JellyTop.x == 0.0 && JellyTop.y == 0.0 && JellyTop.z == 0.0 {
		return vec2(0.0)
	}
	p := P - Jelly.xy
	h := clamp(-p.y/Win.w, 0.0, 1.0)
	th := mix(Jelly.z, JellyTop.x, h)
	st := mix(Jelly.w, JellyTop.y, h)
	d := vec2(-0.45*st*p.x-th*p.y, th*p.x+st*p.y)
	gx := p.x / JellyTop.w
	d.y += JellyTop.z * exp(-gx*gx) * exp(-max(-p.y, 0.0)/(JellyTop.w*0.45))
	return d
}

// spaceWave 返回一道空间波的位移（xy）、疏密（z，正为聚光、负为背光）与波带浓度（w），以及波带上的彩色。
// 位移幅度始终小于波宽能容纳的上限，画面只会被推挤，不会折叠出重影。
func spaceWave(P vec2, rip vec4) (vec4, vec3) {
	a := rip.z
	if rip.w <= 0.0 || a <= 0.0 || a > 1.5 {
		return vec4(0.0), vec3(0.0)
	}
	d := P - rip.xy
	dist := length(d)
	l := dist / Scale
	front := 900.0 * a / (1.0 + 0.55*a)
	band := 36.0 + 50.0*a
	x := (l - front) / band
	if abs(x) > 3.4 {
		return vec4(0.0), vec3(0.0)
	}
	env := rip.w * exp(-a*3.0) * smoothstep(0.0, 0.05, a) * smoothstep(0.0, 36.0, l) * (1.0 - smoothstep(1.1, 1.5, a))
	amp := min(11.0*env, 0.25*band)
	// 前沿最陡，身后不再拖余波，扫过去就平静。
	fall := 1.60
	if x > 0.0 {
		fall = 1.9
	}
	g := exp(-abs(x) * x * sign(x) * fall * 0.55)
	s := sin(x * 3.0)
	k := cos(x * 3.0)
	disp := amp * g * s
	slope := amp * g * (3.0*k - 1.1*fall*x*s) / band
	// 只在明暗交界处析出一线彩色，像光穿过厚玻璃的边。
	edge := g * min(env, 1.0) * (0.35 + 0.65*s*s)
	col := mix(vec3(1.00, 0.80, 0.56), vec3(1.00, 0.52, 0.34), clamp(0.5+0.80*k*s, 0.0, 1.0))
	return vec4(d/max(dist, 1.0)*disp*Scale, slope, edge), col * edge
}

// sampleUISplit 按位移方向把红、蓝两色错开取样，波纹扫过文字与标志时带一圈色散。
func sampleUISplit(wu vec2, shift vec2) vec3 {
	c := sampleUI(wu)
	c.r = sampleUI(wu - shift).r
	c.b = sampleUI(wu + shift).b
	return c
}

// spaceTint 给波带上色：浅色界面压出淡彩的暗纹，深色界面提亮成彩色的光纹。
func spaceTint(w vec3, slope float, ink float, col vec3, isLight float) vec3 {
	if ink < 0.002 {
		return w
	}
	if isLight > 0.5 {
		// 浅底亮不上去，靠背光处一层淡淡的杏色把波纹衬出来，不用灰。
		dark := clamp(-slope*1.35, 0.0, 1.0)
		w *= mix(vec3(1.0), vec3(1.00, 0.82, 0.68), dark)
		w *= mix(vec3(1.0), 0.76+0.26*col/max(ink, 0.05), min(ink*0.22, 0.22))
		return w + vec3(0.05, 0.05, 0.05)*max(slope, 0.0)
	}
	w += col*0.032 + vec3(0.120, 0.060, 0.028)*max(slope, 0.0)
	return w * (1.0 - 0.45*max(-slope, 0.0))
}
`
