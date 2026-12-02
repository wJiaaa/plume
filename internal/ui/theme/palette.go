package theme

import (
	"math"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"
)

// CornerRadius 是全站圆角基准（固定 8px，全站 0 胶囊圆角）。
const CornerRadius float32 = 8

// Palette 汇总 Plume 全站语义色板、圆角梯度与当前明暗过渡态。
// 本包高内聚管理色板、Oklab 插值、毛玻璃与过渡安全门面，零业务逻辑依赖。
type Palette struct {
	Dark           bool
	DarkMix        float32 // 0.0 = 纯浅色，1.0 = 纯深色；明暗过渡期间在 (0, 1) 平滑推进
	Animating      bool    // 明暗、强调色或对比度处于连续插值期时为 true
	Epoch          uint64  // 主题稳态世代号：每次主题切换收敛后递增，防止局部 AnimateColor 从旧主题色回闪
	WindowBg       ui.Color
	WindowTint     ui.Color
	Shell          ui.Color
	Sidebar        ui.Color
	SidebarSurface ui.Color
	Card           ui.Color
	CardHover      ui.Color
	Elevated       ui.Color
	Input          ui.Color
	Float          ui.Color
	Line           ui.Color
	LineSoft       ui.Color
	LineFloat      ui.Color
	Ink            ui.Color
	InkMuted       ui.Color
	InkFaint       ui.Color
	Accent         ui.Color
	AccentDim      ui.Color
	Violet         ui.Color
	Ok             ui.Color
	Warning        ui.Color
	Danger         ui.Color
	BubbleUserBg   ui.Color
	ComposerTray   ui.Color

	RXS     float32 // 4
	RSM     float32 // 6
	RBtn    float32 // 8
	RCard   float32 // 12
	RDialog float32 // 14.4
}

// ComputeRadii 根据统一圆角基准推导五档圆角梯度。
func ComputeRadii() (rXS, rSM, rBtn, rCard, rDialog float32) {
	rXS = CornerRadius * 0.5
	rSM = CornerRadius * 0.75
	rBtn = CornerRadius
	rCard = CornerRadius * 1.5
	rDialog = CornerRadius * 1.8
	return
}

// Lerp 在 [a, b] 间按 t∈[0,1] 线性插值。
func Lerp(a, b, t float32) float32 {
	if t <= 0 {
		return a
	}
	if t >= 1 {
		return b
	}
	return a + (b-a)*t
}

// QuantizedDarkMix 将过渡中的 DarkMix 量化为 4 阶步进（0/0.25/0.5/0.75/1），
// 用于会触发整块重排/重新词法高亮的 Markdown 与原生 ui.Theme，兼顾顺滑视觉与极低 CPU 开销。
func QuantizedDarkMix(d float32) float32 {
	if d <= SnapEpsilon {
		return 0
	}
	if d >= 1-SnapEpsilon {
		return 1
	}
	return float32(math.Round(float64(d)*4)) / 4
}

// Compute 计算稳态浅色或深色下的完整语义色板。
func Compute(dark bool, accent ui.Color, contrast float64) Palette {
	if accent.A == 0 {
		accent = ui.Hex("#339cff")
	}
	rXS, rSM, rBtn, rCard, rDialog := ComputeRadii()
	k := float32(0.5 + contrast)
	if dark {
		bg := ui.Hex("#191919")
		fg := ui.Hex("#eeeeee")
		sidebarBase := bg.Mix(fg, 0.042*k)
		sidebarSurface := bg.MixOklab(sidebarBase, 0.40)
		floatCol := bg.Mix(fg, 0.10*k)
		return Palette{
			Dark:           true,
			DarkMix:        1,
			WindowBg:       bg,
			WindowTint:     bg.Mix(fg, 0.04*k).Alpha(0.78),
			Shell:          bg,
			Sidebar:        sidebarBase,
			SidebarSurface: sidebarSurface,
			Card:           bg.Mix(fg, 0.03),
			CardHover:      fg.Alpha(0.075),
			Elevated:       fg.Alpha(0.15),
			Input:          bg.Mix(fg, 0.035*k),
			Float:          floatCol,
			Line:           bg.Mix(fg, 0.075*k),
			LineSoft:       bg.Mix(fg, 0.05*k),
			LineFloat:      fg.Alpha(0.10),
			Ink:            fg,
			InkMuted:       bg.Mix(fg, 0.70),
			InkFaint:       bg.Mix(fg, 0.56),
			Accent:         accent,
			AccentDim:      accent.Alpha(0.14),
			Violet:         ui.Hex("#b18cf5"),
			Ok:             ui.Hex("#3ecf8e"),
			Warning:        ui.Hex("#fbbf24"),
			Danger:         ui.Hex("#f2555a"),
			BubbleUserBg:   bg.Mix(fg, 0.03),
			ComposerTray:   fg.Alpha(0.05),
			RXS:            rXS,
			RSM:            rSM,
			RBtn:           rBtn,
			RCard:          rCard,
			RDialog:        rDialog,
		}
	}

	bg := ui.Hex("#ffffff")
	fg := ui.Hex("#262626")
	sidebarBase := bg.Mix(fg, 0.042*k*0.45)
	sidebarSurface := bg.MixOklab(sidebarBase, 0.40)
	return Palette{
		Dark:           false,
		DarkMix:        0,
		WindowBg:       bg,
		WindowTint:     bg.Alpha(0.70),
		Shell:          bg,
		Sidebar:        sidebarBase,
		SidebarSurface: sidebarSurface,
		Card:           bg.Mix(fg, 0.06*k*0.45),
		CardHover:      fg.Alpha(0.05),
		Elevated:       fg.Alpha(0.10),
		Input:          ui.Hex("#ffffff"),
		Float:          ui.Hex("#ffffff"),
		Line:           bg.Mix(fg, 0.075*k*1.7),
		LineSoft:       bg.Mix(fg, 0.05*k*1.7),
		LineFloat:      fg.Alpha(0.10),
		Ink:            fg,
		InkMuted:       bg.Mix(fg, 0.70),
		InkFaint:       bg.Mix(fg, 0.52),
		Accent:         accent,
		AccentDim:      accent.Alpha(0.10),
		Violet:         ui.Hex("#b18cf5"),
		Ok:             ui.Hex("#3ecf8e"),
		Warning:        ui.Hex("#d97706"),
		Danger:         ui.Hex("#c92a30"),
		BubbleUserBg:   fg.Alpha(0.05),
		ComposerTray:   fg.Alpha(0.03),
		RXS:            rXS,
		RSM:            rSM,
		RBtn:           rBtn,
		RCard:          rCard,
		RDialog:        rDialog,
	}
}

// Mix 在感知均匀的 Oklab 色彩空间中对浅/深色板做连续插值，避免 sRGB 混合发灰与亮度断层。
func Mix(light, dark Palette, t float32) Palette {
	if t <= SnapEpsilon {
		light.Dark = false
		light.DarkMix = 0
		return light
	}
	if t >= 1-SnapEpsilon {
		dark.Dark = true
		dark.DarkMix = 1
		return dark
	}
	return Palette{
		Dark:           t >= 0.5,
		DarkMix:        t,
		WindowBg:       light.WindowBg.MixOklab(dark.WindowBg, t),
		WindowTint:     light.WindowTint.MixOklab(dark.WindowTint, t),
		Shell:          light.Shell.MixOklab(dark.Shell, t),
		Sidebar:        light.Sidebar.MixOklab(dark.Sidebar, t),
		SidebarSurface: light.SidebarSurface.MixOklab(dark.SidebarSurface, t),
		Card:           light.Card.MixOklab(dark.Card, t),
		CardHover:      light.CardHover.MixOklab(dark.CardHover, t),
		Elevated:       light.Elevated.MixOklab(dark.Elevated, t),
		Input:          light.Input.MixOklab(dark.Input, t),
		Float:          light.Float.MixOklab(dark.Float, t),
		Line:           light.Line.MixOklab(dark.Line, t),
		LineSoft:       light.LineSoft.MixOklab(dark.LineSoft, t),
		LineFloat:      light.LineFloat.MixOklab(dark.LineFloat, t),
		Ink:            light.Ink.MixOklab(dark.Ink, t),
		InkMuted:       light.InkMuted.MixOklab(dark.InkMuted, t),
		InkFaint:       light.InkFaint.MixOklab(dark.InkFaint, t),
		Accent:         light.Accent.MixOklab(dark.Accent, t),
		AccentDim:      light.AccentDim.MixOklab(dark.AccentDim, t),
		Violet:         light.Violet.MixOklab(dark.Violet, t),
		Ok:             light.Ok.MixOklab(dark.Ok, t),
		Warning:        light.Warning.MixOklab(dark.Warning, t),
		Danger:         light.Danger.MixOklab(dark.Danger, t),
		BubbleUserBg:   light.BubbleUserBg.MixOklab(dark.BubbleUserBg, t),
		ComposerTray:   light.ComposerTray.MixOklab(dark.ComposerTray, t),
		RXS:            light.RXS,
		RSM:            light.RSM,
		RBtn:           light.RBtn,
		RCard:          light.RCard,
		RDialog:        light.RDialog,
	}
}

// WindowOuterColor 返回窗口外圈底色：开启 macOS 毛玻璃且处于明暗过渡中时，
// 用平滑钟形包络柔和缓冲底层 NSVisualEffectView 的瞬时切换，过渡完成后无缝恢复清透毛玻璃。
func (p Palette) WindowOuterColor(vibrancy bool) ui.Color {
	if !vibrancy {
		return p.WindowBg
	}
	if p.DarkMix <= SnapEpsilon || p.DarkMix >= 1-SnapEpsilon {
		return p.WindowTint
	}
	bell := float32(math.Sin(math.Pi * float64(p.DarkMix)))
	return p.WindowTint.MixOklab(p.WindowBg, bell*0.72)
}

var frostedBackdropShader = shader.MustCompile(`package main

var Tint vec4

func Fragment(dst vec4, pos vec2) vec4 {
	b := backdropSample(pos)
	srcRGB := b.rgb / max(b.a, 0.001)
	blurLayer := vec4(mix(srcRGB, Tint.rgb, Tint.a), 1.0)
	holeLayer := vec4(Tint.rgb*Tint.a, Tint.a)
	return mix(holeLayer, blurLayer, b.a)
}
`)

// DrawFrostedSurface 在支持 GPU 时画实时毛玻璃背景，headless/软件渲染时自动回退到纯色填充。
func DrawFrostedSurface(painter *ui.Painter, r ui.Rect, blur float32, tint, fallback ui.Color, radius float32) {
	if painter.Accelerated() {
		frostedBackdropShader.Draw(painter, r, shader.Options{
			BackdropBlur: blur,
			Uniforms:     map[string]any{"Tint": tint},
		})
		return
	}
	if fallback.A == 0 {
		fallback = tint
	}
	painter.Fill(r, fallback, radius)
}
