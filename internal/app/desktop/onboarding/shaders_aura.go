// shaders_aura.go 定义欢迎页专用的 GPU 丝绸晨雾微光着色器与软件渐变兜底，
// 以及从 Plume 连续主题色板派生的液态玻璃局部色板 glassPalette。
package onboarding

import (
	"math"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"

	"plume/internal/ui/tokens/theme"
)

type glassPalette struct {
	Background s.Color // 直接复用 p.Shell
	Ink        s.Color // 直接复用 p.Ink
	InkMuted   s.Color // 直接复用 p.InkMuted
	BorderHi   s.Color // 滑块软渲染描边
	TrackBed   s.Color // 滑块胶囊柔和底槽
	ThumbTint  s.Color // 液态玻璃圆球静置磨砂底色
	Brand      s.Color // #3291FF 确认态液态亮蓝
	DarkMix    float32
}

// resolveGlassPalette 基于 Plume 连续主题过渡色板派生液态玻璃控件所需色值（零 p.Dark 硬切）。
func resolveGlassPalette(p theme.Palette) glassPalette {
	dm := clamp32(p.DarkMix, 0, 1)
	return glassPalette{
		Background: p.Shell,
		Ink:        p.Ink,
		InkMuted:   p.InkMuted,
		BorderHi:   p.Line,
		TrackBed:   s.RGBA(0, 0, 0, 16.0/255.0).Mix(s.RGBA(255, 255, 255, 24.0/255.0), dm),
		ThumbTint:  s.RGB(255, 255, 255).Mix(s.RGB(46, 48, 54), dm),
		Brand:      brandBlue,
		DarkMix:    dm,
	}
}

// auraShader 在 Plume 原生 Shell 底色之上叠加三团超柔慢速流动的极光晨雾（浅色 5.5% 珍珠蓝紫银雾，深色 10.5% 冷月星云），
// 焦点随步骤弹簧平滑漂移，并注入亚像素 dither 彻底消除 8-bit 渐变色带。
var auraShader = shader.MustCompile(`package main

var BaseColor vec4
var AccentColor vec4
var FocusPos vec2
var Time float
var DarkMix float

func hash12(p vec2) float {
	h := dot(p, vec2(127.1, 311.7))
	return fract(sin(h) * 43758.5453)
}

func Fragment(dst vec4, pos vec2) vec4 {
	sz := max(rectSize(), vec2(1.0, 1.0))
	uv := pos / sz
	aspect := sz.x / sz.y

	t := Time * 0.22
	fx := clamp(FocusPos.x, 0.15, 0.85)
	fy := clamp(FocusPos.y, 0.12, 0.72)

	// 三团超柔慢速漂移光团，构成苹果感丝绸晨雾
	c1 := vec2(fx+sin(t*0.85)*0.055, fy+cos(t*0.65)*0.038)
	c2 := vec2(clamp(1.0-fx+0.12, 0.18, 0.86)+cos(t*0.58+1.4)*0.06, clamp(fy+0.28, 0.25, 0.82)+sin(t*0.72)*0.045)
	c3 := vec2(0.5+sin(t*0.42+2.6)*0.09, 0.14+cos(t*0.5+0.8)*0.03)

	d1 := (uv - c1) * vec2(aspect*0.82, 1.15)
	d2 := (uv - c2) * vec2(aspect*0.76, 1.05)
	d3 := (uv - c3) * vec2(aspect*0.64, 1.30)

	g1 := exp(-dot(d1, d1) * 3.1)
	g2 := exp(-dot(d2, d2) * 2.6)
	g3 := exp(-dot(d3, d3) * 2.2)

	colBlue := mix(vec3(0.24, 0.56, 0.99), vec3(0.18, 0.50, 1.00), DarkMix)
	colViolet := mix(vec3(0.56, 0.44, 0.96), vec3(0.46, 0.34, 0.92), DarkMix)
	colMist := mix(vec3(0.74, 0.86, 1.00), vec3(0.14, 0.30, 0.58), DarkMix)

	// 顺带融入一点用户当前主题强调色，与系统视觉浑然一体
	colBlue = mix(colBlue, AccentColor.rgb, 0.28)

	base := BaseColor.rgb
	str1 := mix(0.058, 0.115, DarkMix)
	str2 := mix(0.044, 0.088, DarkMix)
	str3 := mix(0.038, 0.062, DarkMix)

	out := mix(base, colBlue, clamp(g1*str1, 0.0, 0.22))
	out = mix(out, colViolet, clamp(g2*str2, 0.0, 0.18))
	out = mix(out, colMist, clamp(g3*str3, 0.0, 0.16))

	// 顶部极淡天光提亮 + 底部微弱沉淀，拉出画布纵向呼吸纵深
	vGrad := smoothstep(0.0, 1.0, uv.y)
	topLift := mix(vec3(1.0, 1.0, 1.0), vec3(0.20, 0.24, 0.32), DarkMix)
	out = mix(out, topLift, (1.0-vGrad)*mix(0.035, 0.04, DarkMix))

	// 亚像素抖动抑制 8-bit 色带
	n := (hash12(pos) - 0.5) / 255.0
	out = clamp(out+vec3(n, n, n), vec3(0.0), vec3(1.0))
	return vec4(out, 1.0)
}
`)

var (
	auraBaseColor   = auraShader.Uniform("BaseColor")
	auraAccentColor = auraShader.Uniform("AccentColor")
	auraFocusPos    = auraShader.Uniform("FocusPos")
	auraTime        = auraShader.Uniform("Time")
	auraDarkMix     = auraShader.Uniform("DarkMix")
)

// drawAmbientAura 在全屏画布绘制丝绸晨雾微光背景；GPU 走 auraShader，无头软件渲染自动降级为柔和双色渐变。
func drawAmbientAura(painter *ui.Painter, r ui.Rect, focusX, focusY float32, lp glassPalette, accent s.Color, reduced bool, vals *shader.Values) {
	if r.W <= 0 || r.H <= 0 {
		return
	}
	if painter.Accelerated() && vals != nil {
		var sec float32
		if !reduced {
			painter.AnimationFrameRate(30)
			ms := math.Mod(float64(painter.Now().UnixMilli()), 600000.0)
			if ms < 0 {
				ms += 600000.0
			}
			sec = float32(ms / 1000.0)
		}
		vals.
			Color(auraBaseColor, lp.Background).
			Color(auraAccentColor, accent).
			Vec2(auraFocusPos, clamp32(focusX, 0.15, 0.85), clamp32(focusY, 0.12, 0.72)).
			Float(auraTime, sec).
			Float(auraDarkMix, lp.DarkMix)
		auraShader.Draw(painter, r, shader.Options{Values: vals})
		return
	}

	// 软件渲染兜底：纯线性丝绸晨雾微阶渐变（绝不绘制硬边缘实心圆，保持通透洁净）
	topTint := s.RGB(242, 246, 255).Mix(s.RGB(22, 27, 40), lp.DarkMix)
	midTint := s.RGB(249, 248, 254).Mix(s.RGB(24, 24, 34), lp.DarkMix)
	painter.FillGradient(r, ui.LinearGradient{
		Angle: 145,
		Stops: []ui.GradientStop{
			{Color: lp.Background.Mix(topTint, 0.85), At: 0},
			{Color: lp.Background.Mix(midTint, 0.55), At: 0.48},
			{Color: lp.Background, At: 1},
		},
	}, 0)
}
