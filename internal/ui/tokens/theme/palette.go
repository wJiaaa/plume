package theme

import (
	"math"
	"sync"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"
)

// CornerRadius 是全站主控件圆角基准（10px，推导 6/8/10/16/22 + 全胶囊 999 统一圆角令牌阶梯）。
const CornerRadius float32 = 10

// Palette 汇总 Plume 全站语义色板、圆角梯度与当前明暗过渡态。
// 本包高内聚管理色板、Oklab 插值、毛玻璃与过渡安全门面，零业务逻辑依赖。
type Palette struct {
	Dark            bool
	DarkMix         float32 // 0.0 = 纯浅色，1.0 = 纯深色；明暗过渡期间在 (0, 1) 平滑推进
	Animating       bool    // 明暗、强调色或对比度处于连续插值期时为 true
	Reduced         bool    // 应用内三态「减少动态效果」最终生效状态（system/on/off）
	Epoch           uint64  // 主题稳态世代号：每次主题切换收敛后递增，防止局部 AnimateColor 从旧主题色回闪
	WindowBg        ui.Color
	WindowTint      ui.Color
	Shell           ui.Color
	Sidebar         ui.Color
	SidebarSurface  ui.Color
	Card            ui.Color
	CardHover       ui.Color
	Elevated        ui.Color
	Input           ui.Color
	Float           ui.Color
	Line            ui.Color
	LineSoft        ui.Color
	LineFloat       ui.Color
	Ink             ui.Color
	InkMuted        ui.Color
	InkFaint        ui.Color
	Icon            ui.Color // 全局可交互图标统一默认色（更深沉清晰，悬停/按下统一提亮至 Ink）
	IconMuted       ui.Color // 次级装饰图标与折叠指示箭头默认色
	Accent          ui.Color
	AccentDim       ui.Color
	OnAccent        ui.Color
	Violet          ui.Color
	Ok              ui.Color
	Warning         ui.Color
	Danger          ui.Color
	Chart2          ui.Color
	Chart3          ui.Color
	Chart5          ui.Color
	BubbleUserBg    ui.Color
	ComposerTray    ui.Color
	CodeBg          ui.Color
	CodeFg          ui.Color
	InlineCodeBg    ui.Color
	InlineCodeFg    ui.Color
	BackdropFrom    ui.Color
	BackdropTo      ui.Color
	BackdropAlpha   float32
	HasSkin         bool
	HasCustomColors bool

	RXS     float32 // 6
	RSM     float32 // 8
	RBtn    float32 // 10
	RCard   float32 // 16
	RDialog float32 // 22
	RBubble float32 // 20（用户气泡）
	RPill   float32 // 999（全胶囊：工具胶囊、审批主次胶囊按钮）
}

// ComputeRadii 根据统一圆角令牌基准推导五档圆角梯度（6 / 8 / 10 / 16 / 22）。
func ComputeRadii() (rXS, rSM, rBtn, rCard, rDialog float32) {
	rXS = 6
	rSM = 8
	rBtn = CornerRadius
	rCard = 16
	rDialog = 22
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
		windowBg := ui.Hex("#141414")
		sidebarBase := bg.Mix(fg, 0.042*k)
		sidebarSurface := bg.MixOklab(sidebarBase, 0.40)
		floatCol := bg.Mix(fg, 0.10*k)
		return Palette{
			Dark:           true,
			DarkMix:        1,
			WindowBg:       windowBg,
			WindowTint:     windowBg.Alpha(0.76),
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
			InkMuted:       bg.Mix(fg, 0.72),
			InkFaint:       bg.Mix(fg, 0.56),
			Icon:           bg.Mix(fg, 0.80),
			IconMuted:      bg.Mix(fg, 0.64),
			Accent:         accent,
			AccentDim:      accent.Alpha(0.14),
			OnAccent:       ui.Hex("#ffffff"),
			Violet:         ui.Hex("#b18cf5"),
			Ok:             ui.Hex("#3ecf8e"),
			Warning:        ui.Hex("#fbbf24"),
			Danger:         ui.Hex("#f2555a"),
			Chart2:         ui.Hex("#34d399"),
			Chart3:         ui.Hex("#fbbf24"),
			Chart5:         ui.Hex("#f472b6"),
			BubbleUserBg:   bg.Mix(fg, 0.03),
			ComposerTray:   fg.Alpha(0.05),
			CodeBg:         bg.Mix(ui.RGB(0, 0, 0), 0.18),
			CodeFg:         fg,
			InlineCodeBg:   fg.Alpha(0.10),
			InlineCodeFg:   fg,
			BackdropFrom:   bg,
			BackdropTo:     bg,
			RXS:            rXS,
			RSM:            rSM,
			RBtn:           rBtn,
			RCard:          rCard,
			RDialog:        rDialog,
			RBubble:        20,
			RPill:          999,
		}
	}

	bg := ui.Hex("#ffffff")
	fg := ui.Hex("#262626")
	windowBg := ui.Hex("#f7f7f8")
	sidebarBase := bg.Mix(fg, 0.042*k*0.45)
	sidebarSurface := bg.MixOklab(sidebarBase, 0.40)
	return Palette{
		Dark:           false,
		DarkMix:        0,
		WindowBg:       windowBg,
		WindowTint:     bg.Alpha(0.80),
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
		InkMuted:       bg.Mix(fg, 0.72),
		InkFaint:       bg.Mix(fg, 0.54),
		Icon:           bg.Mix(fg, 0.80),
		IconMuted:      bg.Mix(fg, 0.64),
		Accent:         accent,
		AccentDim:      accent.Alpha(0.10),
		OnAccent:       ui.Hex("#ffffff"),
		Violet:         ui.Hex("#b18cf5"),
		Ok:             ui.Hex("#3ecf8e"),
		Warning:        ui.Hex("#d97706"),
		Danger:         ui.Hex("#c92a30"),
		Chart2:         ui.Hex("#10b981"),
		Chart3:         ui.Hex("#f59e0b"),
		Chart5:         ui.Hex("#ec4899"),
		BubbleUserBg:   fg.Alpha(0.05),
		ComposerTray:   fg.Alpha(0.03),
		CodeBg:         bg.Mix(ui.RGB(0, 0, 0), 0.04),
		CodeFg:         fg,
		InlineCodeBg:   fg.Alpha(0.075),
		InlineCodeFg:   fg,
		BackdropFrom:   bg,
		BackdropTo:     bg,
		RXS:            rXS,
		RSM:            rSM,
		RBtn:           rBtn,
		RCard:          rCard,
		RDialog:        rDialog,
		RBubble:        20,
		RPill:          999,
	}
}

// Mix 在感知均匀的 Oklab 色彩空间中对任意两套色板做连续插值，避免 sRGB 混合发灰与亮度断层。
func Mix(from, to Palette, t float32) Palette {
	if t <= SnapEpsilon {
		return from
	}
	if t >= 1-SnapEpsilon {
		return to
	}
	darkMix := Lerp(from.DarkMix, to.DarkMix, t)
	bdAlpha := Lerp(from.BackdropAlpha, to.BackdropAlpha, t)
	var bdFrom, bdTo ui.Color
	switch {
	case from.BackdropAlpha <= SnapEpsilon && to.BackdropAlpha > SnapEpsilon:
		bdFrom, bdTo = to.BackdropFrom, to.BackdropTo
	case from.BackdropAlpha > SnapEpsilon && to.BackdropAlpha <= SnapEpsilon:
		bdFrom, bdTo = from.BackdropFrom, from.BackdropTo
	default:
		bdFrom = from.BackdropFrom.MixOklab(to.BackdropFrom, t)
		bdTo = from.BackdropTo.MixOklab(to.BackdropTo, t)
	}
	return Palette{
		Dark:           darkMix >= 0.5,
		DarkMix:        darkMix,
		WindowBg:       from.WindowBg.MixOklab(to.WindowBg, t),
		WindowTint:     from.WindowTint.MixOklab(to.WindowTint, t),
		Shell:          from.Shell.MixOklab(to.Shell, t),
		Sidebar:        from.Sidebar.MixOklab(to.Sidebar, t),
		SidebarSurface: from.SidebarSurface.MixOklab(to.SidebarSurface, t),
		Card:           from.Card.MixOklab(to.Card, t),
		CardHover:      from.CardHover.MixOklab(to.CardHover, t),
		Elevated:       from.Elevated.MixOklab(to.Elevated, t),
		Input:          from.Input.MixOklab(to.Input, t),
		Float:          from.Float.MixOklab(to.Float, t),
		Line:           from.Line.MixOklab(to.Line, t),
		LineSoft:       from.LineSoft.MixOklab(to.LineSoft, t),
		LineFloat:      from.LineFloat.MixOklab(to.LineFloat, t),
		Ink:            from.Ink.MixOklab(to.Ink, t),
		InkMuted:       from.InkMuted.MixOklab(to.InkMuted, t),
		InkFaint:       from.InkFaint.MixOklab(to.InkFaint, t),
		Icon:           from.Icon.MixOklab(to.Icon, t),
		IconMuted:      from.IconMuted.MixOklab(to.IconMuted, t),
		Accent:         from.Accent.MixOklab(to.Accent, t),
		AccentDim:      from.AccentDim.MixOklab(to.AccentDim, t),
		OnAccent:       from.OnAccent.MixOklab(to.OnAccent, t),
		Violet:         from.Violet.MixOklab(to.Violet, t),
		Ok:             from.Ok.MixOklab(to.Ok, t),
		Warning:        from.Warning.MixOklab(to.Warning, t),
		Danger:         from.Danger.MixOklab(to.Danger, t),
		Chart2:         from.Chart2.MixOklab(to.Chart2, t),
		Chart3:         from.Chart3.MixOklab(to.Chart3, t),
		Chart5:         from.Chart5.MixOklab(to.Chart5, t),
		BubbleUserBg:   from.BubbleUserBg.MixOklab(to.BubbleUserBg, t),
		ComposerTray:   from.ComposerTray.MixOklab(to.ComposerTray, t),
		CodeBg:         from.CodeBg.MixOklab(to.CodeBg, t),
		CodeFg:         from.CodeFg.MixOklab(to.CodeFg, t),
		InlineCodeBg:   from.InlineCodeBg.MixOklab(to.InlineCodeBg, t),
		InlineCodeFg:   from.InlineCodeFg.MixOklab(to.InlineCodeFg, t),
		BackdropFrom:   bdFrom,
		BackdropTo:     bdTo,
		BackdropAlpha:  bdAlpha,
		HasSkin:        from.HasSkin || to.HasSkin,
		RXS:            Lerp(from.RXS, to.RXS, t),
		RSM:            Lerp(from.RSM, to.RSM, t),
		RBtn:           Lerp(from.RBtn, to.RBtn, t),
		RCard:          Lerp(from.RCard, to.RCard, t),
		RDialog:        Lerp(from.RDialog, to.RDialog, t),
		RBubble:        Lerp(from.RBubble, to.RBubble, t),
		RPill:          Lerp(from.RPill, to.RPill, t),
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
var Opacity float

func Fragment(dst vec4, pos vec2) vec4 {
	b := backdropSample(pos)
	srcRGB := b.rgb / max(b.a, 0.001)
	blurLayer := vec4(mix(srcRGB, Tint.rgb, Tint.a), 1.0)
	holeLayer := vec4(Tint.rgb*Tint.a, Tint.a)
	return mix(holeLayer, blurLayer, b.a) * Opacity
}
`)

var (
	frostedTintVar    = frostedBackdropShader.Uniform("Tint")
	frostedOpacityVar = frostedBackdropShader.Uniform("Opacity")
	frostedValuesMu   sync.Mutex
	frostedValuesBuf  = frostedBackdropShader.NewValues()
)

// DrawFrostedSurface 在支持 GPU 时画实时毛玻璃背景，headless/软件渲染时自动回退到纯色填充。
func DrawFrostedSurface(painter *ui.Painter, r ui.Rect, blur float32, tint, fallback ui.Color, radius float32) {
	DrawFrostedSurfaceOpacity(painter, r, blur, tint, fallback, radius, 1)
}

// DrawFrostedSurfaceOpacity 按固定模糊半径与整层不透明度 opacity（0..1）绘制实时毛玻璃，
// 用于纯重绘遮罩动画期间还原固定 backdrop-filter 配合整层 opacity 淡入淡出的视觉手感。
func DrawFrostedSurfaceOpacity(painter *ui.Painter, r ui.Rect, blur float32, tint, fallback ui.Color, radius, opacity float32) {
	opacity = min(float32(1), max(float32(0), opacity))
	if opacity <= dialogEffectEpsilon {
		return
	}
	if painter.Accelerated() {
		frostedValuesMu.Lock()
		frostedValuesBuf.Color(frostedTintVar, tint)
		frostedValuesBuf.Float(frostedOpacityVar, opacity)
		frostedBackdropShader.Draw(painter, r, shader.Options{
			Radius:       radius,
			BackdropBlur: blur,
			Values:       frostedValuesBuf,
		})
		frostedValuesMu.Unlock()
		return
	}
	if fallback.A == 0 {
		fallback = tint
	}
	if opacity < 1-dialogEffectEpsilon {
		fallback.A = uint8(math.Round(float64(fallback.A) * float64(opacity)))
	}
	painter.Fill(r, fallback, radius)
}
