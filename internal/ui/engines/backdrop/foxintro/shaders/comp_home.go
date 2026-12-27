// comp_home.go 提供正式配置下首页内容的显现：羽毛被拍后染回原色，问候语与输入框随后浮现。
package shaders

const compScHomeSource = `
// paintFeather 画羽毛标志：先停在内容区正中（LayoutNorm.w 是比首页位置低多少），被拍时灰色羽毛晃动，
// 颜色从爪子下面柔和地漫开；截图里原位的羽毛用底色盖住，避免出现两片。
func paintFeather(w vec3, wu vec2, bg vec3) vec3 {
	c := Feather.xy + Feather.zw*0.5
	hw := Feather.zw * Win.zw * 0.5
	home := abs((wu - c) * Win.zw)
	if home.x < hw.x*1.18 && home.y < hw.y*1.18 {
		w = bg
	}
	px := (wu - c - vec2(0.0, LayoutNorm.w)) * Win.zw
	if abs(px.x) > hw.x*1.18 || abs(px.y) > hw.y*1.18 {
		return w
	}
	cs := cos(Paint.y)
	sn := sin(Paint.y)
	q := vec2(px.x*cs+px.y*sn, -px.x*sn+px.y*cs) / hw
	w = bg
	if abs(q.x) >= 1.0 || abs(q.y) >= 1.0 {
		return w
	}
	gray := sampleUI(c + q*Feather.zw*0.5)
	if Paint.x <= 0.0 || FeatherTex.z < 0.5 {
		return gray
	}
	u := q*0.5 + 0.5
	tex := image2Sample(FeatherTex.xy + clamp(u, vec2(0.004), vec2(0.996))*FeatherTex.zw)
	col := gray
	if tex.a > 0.002 {
		col = lin(mix(pow(bg, vec3(1.0/2.2)), tex.rgb/tex.a, tex.a))
	}
	d := u - Paint.zw
	r := length(d) + 0.035*sin(atan2(d.y, d.x)*5.0+1.7)
	front := Paint.x * 1.32
	return mix(gray, col, smoothstep(front, front-0.24, r))
}

// revealHome 让问候语与输入框从羽毛下方依次浮现；笔画先带一点紫，再沉到真实颜色。
func revealHome(wu vec2, bg vec3) vec3 {
	if Rev.z <= 0.001 {
		return bg
	}
	ui := sampleUI(wu)
	from := vec2(Feather.x+Feather.z*0.5, Feather.y+Feather.w)
	d := length((wu - from) * vec2(Win.z/Win.w, 1.0))
	a := smoothstep(0.0, 1.0, (Rev.z*2.1-d)/0.34)
	ink := clamp(dot(abs(ui-bg), vec3(0.7)), 0.0, 1.0)
	tint := mix(ui, vec3(0.30, 0.16, 0.78), ink*0.75*(1.0-smoothstep(0.45, 1.0, a)))
	return mix(bg, tint, a)
}
`
