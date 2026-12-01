package main

import (
	"math"
	"runtime"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"
	"github.com/kittors/satin-mygo/motion"
)

// frostedBackdropShader 复刻旧 Plume 的 .plume-scrim-frost：原生画布实时毛玻璃并混上主题底色。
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

// drawFrostedSurface 在支持 GPU 时画实时毛玻璃背景，headless/软件渲染时自动回退到纯色填充。
func drawFrostedSurface(painter *ui.Painter, r ui.Rect, blur float32, tint, fallback ui.Color, radius float32) {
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

// shortcutLabel 按平台生成快捷键文案：macOS 用 ⌘，Windows/Linux 用 Ctrl+。
func shortcutLabel(key string) string {
	if runtime.GOOS == "darwin" {
		return "⌘" + key
	}
	return "Ctrl+" + key
}

// ctrlShortcutLabel 按平台生成 Control 快捷键文案：macOS 用 ⌃，Windows/Linux 用 Ctrl+。
func ctrlShortcutLabel(key string) string {
	if runtime.GOOS == "darwin" {
		return "⌃" + key
	}
	return "Ctrl+" + key
}

// 几何参数，取自 go-motion 验证 demo（对齐旧 Plume 源码 theme.css / layout.ts / window-chrome.ts / conversation.css）。
// 动效的曲线、时长和过渡统一用 github.com/kittors/satin-mygo/motion，不在这里另定一套。
const (
	railWidth           float32 = 48
	sidebarDefaultWidth float32 = 248
	sidebarMinWidth     float32 = 240
	sidebarMaxWidth     float32 = 420
	panelDefaultWidth   float32 = 420
	panelMinWidth       float32 = 300
	panelToggleRoom     float32 = 42
	contentMinWidth     float32 = 420
	compactWindowWidth  float32 = 760
	mainToolbarHeight   float32 = 40
	nativeHeaderHeight  float32 = 32
	cardInset           float32 = 4
	contentMaxWidth     float32 = 864
	contentWideMaxWidth float32 = 1120
	welcomeMaxWidth     float32 = 672
)

// palette 对应 Plume theme.css 推导出的核心语义色板。
type palette struct {
	dark           bool
	darkMix        float32 // 0.0 = 纯浅色，1.0 = 纯深色；明暗过渡期间在 (0,1) 平滑推进
	animating      bool    // 主题明暗、强调色或对比度正在平滑过渡中，用于暂停局部按钮颜色滞后以保证全屏 0ms 相位同步
	windowBg       ui.Color
	windowTint     ui.Color
	shell          ui.Color
	sidebar        ui.Color
	sidebarSurface ui.Color
	card           ui.Color
	cardHover      ui.Color
	elevated       ui.Color
	input          ui.Color
	float          ui.Color
	line           ui.Color
	lineSoft       ui.Color
	lineFloat      ui.Color
	ink            ui.Color
	inkMuted       ui.Color
	inkFaint       ui.Color
	accent         ui.Color
	accentDim      ui.Color
	violet         ui.Color
	ok             ui.Color
	warning        ui.Color
	danger         ui.Color
	bubbleUserBg   ui.Color
	composerTray   ui.Color

	// 非胶囊圆角梯度（由固定的 cornerRadius 8px 推导，全站 0 胶囊圆角）
	rXS     float32 // 微角（代码高亮、小块内嵌）：4
	rSM     float32 // 次级/徽标/芯片圆角（替代 999 胶囊）：6
	rBtn    float32 // 按钮/输入框/列表行/分段器主圆角：8
	rCard   float32 // 卡片/面板/主工作区容器圆角：12
	rDialog float32 // 弹窗/输入框托盘/气泡大容器圆角：14.4
}

// cornerRadius 是全站圆角的基准，固定 8px，不再给人调。
const cornerRadius float32 = 8

func computeRadii() (rXS, rSM, rBtn, rCard, rDialog float32) {
	rXS = cornerRadius * 0.5
	rSM = cornerRadius * 0.75
	rBtn = cornerRadius
	rCard = cornerRadius * 1.5
	rDialog = cornerRadius * 1.8
	return
}

func plumePalette(dark bool, accent ui.Color, contrast float64) palette {
	if accent.A == 0 {
		accent = ui.Hex("#339cff")
	}
	rXS, rSM, rBtn, rCard, rDialog := computeRadii()
	k := float32(0.5 + contrast)
	if dark {
		bg := ui.Hex("#191919")
		fg := ui.Hex("#eeeeee")
		// --plume-sidebar: color-mix(in srgb, fg 4.2%*k, bg)
		// .sidebar-surface: color-mix(in oklab, shell 60%, sidebar)
		// --plume-window-tint: color-mix(in srgb, var(--plume-float) 60%, transparent)
		sidebarBase := bg.Mix(fg, 0.042*k)
		sidebarSurface := bg.MixOklab(sidebarBase, 0.40)
		floatCol := bg.Mix(fg, 0.10*k)
		return palette{
			dark:           true,
			darkMix:        1,
			windowBg:       bg, // 不开毛玻璃时外圈与对话同底，合体卡片靠描边分层，侧栏比两边亮一档（对齐 app.tsx）
			windowTint:     floatCol.Alpha(0.60),
			shell:          bg,
			sidebar:        sidebarBase,
			sidebarSurface: sidebarSurface,
			card:           bg.Mix(fg, 0.03),
			cardHover:      fg.Alpha(0.075),
			elevated:       fg.Alpha(0.15),
			input:          bg.Mix(fg, 0.035*k),
			float:          floatCol,
			line:           bg.Mix(fg, 0.075*k),
			lineSoft:       bg.Mix(fg, 0.05*k),
			lineFloat:      fg.Alpha(0.10),
			ink:            fg,
			inkMuted:       bg.Mix(fg, 0.70),
			inkFaint:       bg.Mix(fg, 0.56),
			accent:         accent,
			accentDim:      accent.Alpha(0.14),
			violet:         ui.Hex("#b18cf5"),
			ok:             ui.Hex("#3ecf8e"),
			warning:        ui.Hex("#fbbf24"),
			danger:         ui.Hex("#f2555a"),
			bubbleUserBg:   bg.Mix(fg, 0.03), // 深色用卡片底，不随强调色染色
			composerTray:   fg.Alpha(0.05),
			rXS:            rXS,
			rSM:            rSM,
			rBtn:           rBtn,
			rCard:          rCard,
			rDialog:        rDialog,
		}
	}

	bg := ui.Hex("#ffffff")
	fg := ui.Hex("#262626")
	// --plume-sidebar: color-mix(in srgb, fg 4.2%*k*0.45, bg)（浅色 k-surface=0.45）
	// .sidebar-surface: color-mix(in oklab, shell 60%, sidebar)
	// --plume-window-tint: color-mix(in srgb, var(--plume-shell) 70%, transparent)
	sidebarBase := bg.Mix(fg, 0.042*k*0.45)
	sidebarSurface := bg.MixOklab(sidebarBase, 0.40)
	return palette{
		dark:           false,
		darkMix:        0,
		windowBg:       bg, // 不开毛玻璃时外圈与对话同底，合体卡片靠描边分层（对齐 app.tsx）
		windowTint:     bg.Alpha(0.70),
		shell:          bg,
		sidebar:        sidebarBase,
		sidebarSurface: sidebarSurface,
		card:           bg.Mix(fg, 0.06*k*0.45),
		cardHover:      fg.Alpha(0.05),
		elevated:       fg.Alpha(0.10),
		input:          ui.Hex("#ffffff"),
		float:          ui.Hex("#ffffff"),
		line:           bg.Mix(fg, 0.075*k*1.7),
		lineSoft:       bg.Mix(fg, 0.05*k*1.7),
		lineFloat:      fg.Alpha(0.10),
		ink:            fg,
		inkMuted:       bg.Mix(fg, 0.70),
		inkFaint:       bg.Mix(fg, 0.52),
		accent:         accent,
		accentDim:      accent.Alpha(0.10),
		violet:         ui.Hex("#b18cf5"),
		ok:             ui.Hex("#3ecf8e"),
		warning:        ui.Hex("#d97706"),
		danger:         ui.Hex("#c92a30"),
		bubbleUserBg:   fg.Alpha(0.05), // 浅色用正文色 5% 的中性浅底
		composerTray:   fg.Alpha(0.03),
		rXS:            rXS,
		rSM:            rSM,
		rBtn:           rBtn,
		rCard:          rCard,
		rDialog:        rDialog,
	}
}

const (
	// themeTransitionDuration 控制明暗主题切换的总时长：快起柔收，首帧即有明显响应，190ms 干脆落定。
	themeTransitionDuration    = 190 * time.Millisecond
	themeAccentDuration        = 140 * time.Millisecond
	themeContrastDuration      = 90 * time.Millisecond
	themeTransitionSnapEpsilon = float32(0.001)
)

// quantizedDarkMix 将过渡中的 darkMix 量化为 4 阶步进（0/0.25/0.5/0.75/1），
// 用于会触发整块重排/重新词法高亮的 Markdown 与原生 ui.Theme，兼顾顺滑视觉与极低 CPU 开销。
func quantizedDarkMix(d float32) float32 {
	if d <= themeTransitionSnapEpsilon {
		return 0
	}
	if d >= 1-themeTransitionSnapEpsilon {
		return 1
	}
	return float32(math.Round(float64(d)*4)) / 4
}

func lerpFloat32(a, b, t float32) float32 {
	if t <= 0 {
		return a
	}
	if t >= 1 {
		return b
	}
	return a + (b-a)*t
}

// mixPalette 在感知均匀的 Oklab 色彩空间中对浅/深两套语义色板做连续插值，
// 避免 sRGB 线性混合导致的发灰断层，并确保全界面所有表面、文字与描边同频演变。
func mixPalette(light, dark palette, t float32) palette {
	if t <= themeTransitionSnapEpsilon {
		light.dark = false
		light.darkMix = 0
		return light
	}
	if t >= 1-themeTransitionSnapEpsilon {
		dark.dark = true
		dark.darkMix = 1
		return dark
	}
	return palette{
		dark:           t >= 0.5,
		darkMix:        t,
		windowBg:       light.windowBg.MixOklab(dark.windowBg, t),
		windowTint:     light.windowTint.MixOklab(dark.windowTint, t),
		shell:          light.shell.MixOklab(dark.shell, t),
		sidebar:        light.sidebar.MixOklab(dark.sidebar, t),
		sidebarSurface: light.sidebarSurface.MixOklab(dark.sidebarSurface, t),
		card:           light.card.MixOklab(dark.card, t),
		cardHover:      light.cardHover.MixOklab(dark.cardHover, t),
		elevated:       light.elevated.MixOklab(dark.elevated, t),
		input:          light.input.MixOklab(dark.input, t),
		float:          light.float.MixOklab(dark.float, t),
		line:           light.line.MixOklab(dark.line, t),
		lineSoft:       light.lineSoft.MixOklab(dark.lineSoft, t),
		lineFloat:      light.lineFloat.MixOklab(dark.lineFloat, t),
		ink:            light.ink.MixOklab(dark.ink, t),
		inkMuted:       light.inkMuted.MixOklab(dark.inkMuted, t),
		inkFaint:       light.inkFaint.MixOklab(dark.inkFaint, t),
		accent:         light.accent.MixOklab(dark.accent, t),
		accentDim:      light.accentDim.MixOklab(dark.accentDim, t),
		violet:         light.violet.MixOklab(dark.violet, t),
		ok:             light.ok.MixOklab(dark.ok, t),
		warning:        light.warning.MixOklab(dark.warning, t),
		danger:         light.danger.MixOklab(dark.danger, t),
		bubbleUserBg:   light.bubbleUserBg.MixOklab(dark.bubbleUserBg, t),
		composerTray:   light.composerTray.MixOklab(dark.composerTray, t),
		rXS:            light.rXS,
		rSM:            light.rSM,
		rBtn:           light.rBtn,
		rCard:          light.rCard,
		rDialog:        light.rDialog,
	}
}

type themeAccentTrack struct {
	initialized bool
	from        ui.Color
	to          ui.Color
	shown       ui.Color
}

// animatedPlumePalette 在窗口根节点驱动明暗、强调色与界面对比度的平滑 Oklab 插值：
// 首次开窗直接落位无闪屏；切换中途再次切换可无缝反向折返；开启「减少动态效果」时瞬间到位；
// 过渡落定后自动停止请求动画帧，保持静默零开销。
func animatedPlumePalette(c *ui.Context, targetDark bool, targetAccent ui.Color, targetContrast float64, reduced bool) palette {
	if targetAccent.A == 0 {
		targetAccent = ui.Hex("#339cff")
	}
	root := c.Root()
	wantDark := float32(0)
	if targetDark {
		wantDark = 1
	}

	var darkMix float32
	if reduced {
		darkMix = root.Jump("plume-theme-dark", wantDark)
	} else {
		darkMix = root.AnimateTo("plume-theme-dark", wantDark, ui.Animation{
			Duration:  themeTransitionDuration,
			Ease:      motion.EaseOutStrong,
			NonMotion: true,
		})
	}
	darkMix = min(float32(1), max(float32(0), darkMix))

	var contrast float32
	if reduced {
		contrast = root.Jump("plume-theme-contrast", float32(targetContrast))
	} else {
		contrast = root.AnimateTo("plume-theme-contrast", float32(targetContrast), ui.Animation{
			Duration:  themeContrastDuration,
			Ease:      motion.EaseOut,
			NonMotion: true,
		})
	}

	accTrack := ui.Local(root, "plume-theme-accent-track", func() themeAccentTrack { return themeAccentTrack{} })
	accent := targetAccent
	accentMoving := false
	if !accTrack.initialized || reduced {
		accTrack.initialized = true
		accTrack.from = targetAccent
		accTrack.to = targetAccent
		accTrack.shown = targetAccent
		root.Jump("plume-theme-accent-k", 1)
	} else {
		if targetAccent != accTrack.to {
			accTrack.from = accTrack.shown
			accTrack.to = targetAccent
			root.Jump("plume-theme-accent-k", 0)
		}
		k := root.AnimateTo("plume-theme-accent-k", 1, ui.Animation{
			Duration:  themeAccentDuration,
			Ease:      motion.EaseOutStrong,
			NonMotion: true,
		})
		if k >= 1-themeTransitionSnapEpsilon {
			accTrack.from = accTrack.to
			accTrack.shown = accTrack.to
		} else {
			accTrack.shown = accTrack.from.MixOklab(accTrack.to, max(0, k))
			accentMoving = true
		}
		accent = accTrack.shown
	}

	darkMoving := darkMix > themeTransitionSnapEpsilon && darkMix < 1-themeTransitionSnapEpsilon
	contrastMoving := math.Abs(float64(contrast)-targetContrast) > 0.002

	var p palette
	switch {
	case darkMix <= themeTransitionSnapEpsilon:
		p = plumePalette(false, accent, float64(contrast))
	case darkMix >= 1-themeTransitionSnapEpsilon:
		p = plumePalette(true, accent, float64(contrast))
	default:
		light := plumePalette(false, accent, float64(contrast))
		dark := plumePalette(true, accent, float64(contrast))
		p = mixPalette(light, dark, darkMix)
	}
	p.animating = darkMoving || accentMoving || contrastMoving
	return p
}

// windowOuterColor 返回窗口外圈底色：开启 macOS 毛玻璃且处于明暗过渡中时，
// 用平滑钟形包络柔和缓冲底层 NSVisualEffectView 的瞬时切换，过渡完成后无缝恢复清透毛玻璃。
func (p palette) windowOuterColor(vibrancy bool) ui.Color {
	if !vibrancy {
		return p.windowBg
	}
	if p.darkMix <= themeTransitionSnapEpsilon || p.darkMix >= 1-themeTransitionSnapEpsilon {
		return p.windowTint
	}
	bell := float32(math.Sin(math.Pi * float64(p.darkMix)))
	return p.windowTint.MixOklab(p.windowBg, bell*0.72)
}

// applyHoverColors 在常规交互时为按钮施加 120ms 悬停色过渡；
// 当全局主题处于 Oklab 渐变期时跳过局部颜色滞后，保证全屏按钮与背景 0ms 相位差同步变色。
func applyHoverColors(el ui.Element, p palette) ui.Element {
	if p.animating {
		return el
	}
	return el.Transition(motion.HoverColors())
}

// withoutColorLag 去除弹窗、浮层与抽屉出入场动画上的 Colors 滞后，
// 让大容器背景与描边和内部文字、控件完全同频随 palette 渐变。
// 注意：mygo/ui 在所有属性开关全为 false 时默认回退开启全部属性（含 Colors 与 Shadows），
// 因此关闭 Colors 后若无其他显式开关，须置 Position: true 避免引擎重新开启颜色滞后。
func withoutColorLag(tr ui.ElementTransition) ui.ElementTransition {
	tr.Colors = false
	if !tr.Position && !tr.Size && !tr.Shadows && !tr.Width && !tr.Height {
		tr.Position = true
	}
	return tr
}

func svgIcon(body string) *ui.SVG {
	return ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.85" stroke-linecap="round" stroke-linejoin="round">` + body + `</svg>`))
}

var (
	iconArrowLeft         = svgIcon(`<path d="m12 19-7-7 7-7"/><path d="M19 12H5"/>`)
	iconArrowRight        = svgIcon(`<path d="M5 12h14"/><path d="m12 5 7 7-7 7"/>`)
	iconMessageSquare     = svgIcon(`<path d="M21 15a2 2 0 0 1-2 2H7l-4 4V5a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2z"/>`)
	iconMessagesSquare    = svgIcon(`<path d="M14 9a2 2 0 0 1-2 2H6l-4 4V4a2 2 0 0 1 2-2h8a2 2 0 0 1 2 2z"/><path d="M18 9h2a2 2 0 0 1 2 2v11l-4-4h-6a2 2 0 0 1-2-2v-1"/>`)
	iconSquarePen         = svgIcon(`<path d="M12 3H5a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h14a2 2 0 0 0 2-2v-7"/><path d="M18.375 2.625a1 1 0 0 1 3 3l-9.013 9.014a2 2 0 0 1-.853.505l-2.873.84a.5.5 0 0 1-.62-.62l.84-2.873a2 2 0 0 1 .506-.852z"/>`)
	iconChevron           = svgIcon(`<path d="m9 18 6-6-6-6"/>`)
	iconSettings          = svgIcon(`<path d="M12.22 2h-.44a2 2 0 0 0-2 2v.18a2 2 0 0 1-1 1.73l-.43.25a2 2 0 0 1-2 0l-.15-.08a2 2 0 0 0-2.73.73l-.22.38a2 2 0 0 0 .73 2.73l.15.1a2 2 0 0 1 1 1.72v.51a2 2 0 0 1-1 1.74l-.15.09a2 2 0 0 0-.73 2.73l.22.38a2 2 0 0 0 2.73.73l.15-.08a2 2 0 0 1 2 0l.43.25a2 2 0 0 1 1 1.73V20a2 2 0 0 0 2 2h.44a2 2 0 0 0 2-2v-.18a2 2 0 0 1 1-1.73l.43-.25a2 2 0 0 1 2 0l.15.08a2 2 0 0 0 2.73-.73l.22-.39a2 2 0 0 0-.73-2.73l-.15-.08a2 2 0 0 1-1-1.74v-.5a2 2 0 0 1 1-1.74l.15-.09a2 2 0 0 0 .73-2.73l-.22-.38a2 2 0 0 0-2.73-.73l-.15.08a2 2 0 0 1-2 0l-.43-.25a2 2 0 0 1-1-1.73V4a2 2 0 0 0-2-2z"/><circle cx="12" cy="12" r="3"/>`)
	iconSend              = svgIcon(`<path d="m5 12 7-7 7 7"/><path d="M12 19V5"/>`)
	iconStop              = svgIcon(`<rect x="6" y="6" width="12" height="12" rx="2" fill="currentColor" stroke="none"/>`)
	iconCopy              = svgIcon(`<rect width="14" height="14" x="8" y="8" rx="2" ry="2"/><path d="M4 16c-1.1 0-2-.9-2-2V4c0-1.1.9-2 2-2h10c1.1 0 2 .9 2 2"/>`)
	iconCheck             = svgIcon(`<path d="M20 6 9 17l-5-5"/>`)
	iconArrowDown         = svgIcon(`<path d="M12 5v14"/><path d="m19 12-7 7-7-7"/>`)
	iconClose             = svgIcon(`<path d="M18 6 6 18"/><path d="m6 6 12 12"/>`)
	iconPalette           = svgIcon(`<circle cx="13.5" cy="6.5" r=".5" fill="currentColor"/><circle cx="17.5" cy="10.5" r=".5" fill="currentColor"/><circle cx="8.5" cy="7.5" r=".5" fill="currentColor"/><circle cx="6.5" cy="12.5" r=".5" fill="currentColor"/><path d="M12 2C6.5 2 2 6.5 2 12s4.5 10 10 10c.926 0 1.648-.746 1.648-1.688 0-.437-.18-.835-.437-1.125-.29-.289-.438-.652-.438-1.125a1.64 1.64 0 0 1 1.668-1.668h1.996c3.051 0 5.555-2.503 5.555-5.554C21.965 6.012 17.461 2 12 2z"/>`)
	iconSun               = svgIcon(`<circle cx="12" cy="12" r="4"/><path d="M12 2v2"/><path d="M12 20v2"/><path d="m4.93 4.93 1.41 1.41"/><path d="m17.66 17.66 1.41 1.41"/><path d="M2 12h2"/><path d="M20 12h2"/><path d="m6.34 17.66-1.41 1.41"/><path d="m19.07 4.93-1.41 1.41"/>`)
	iconMoon              = svgIcon(`<path d="M12 3a6 6 0 0 0 9 9 9 9 0 1 1-9-9Z"/>`)
	iconLayers            = svgIcon(`<path d="m12.83 2.18a2 2 0 0 0-1.66 0L2.6 6.08a1 1 0 0 0 0 1.83l8.58 3.91a2 2 0 0 0 1.66 0l8.58-3.9a1 1 0 0 0 0-1.83Z"/><path d="m22 17.65-9.17 4.16a2 2 0 0 1-1.66 0L2 17.65"/><path d="m22 12.65-9.17 4.16a2 2 0 0 1-1.66 0L2 12.65"/>`)
	iconInfo              = svgIcon(`<circle cx="12" cy="12" r="10"/><path d="M12 16v-4"/><path d="M12 8h.01"/>`)
	iconSearch            = svgIcon(`<circle cx="11" cy="11" r="8"/><path d="m21 21-4.3-4.3"/>`)
	iconChevronDown       = svgIcon(`<path d="m6 9 6 6 6-6"/>`)
	iconStarFilled        = svgIcon(`<polygon points="12 2 15.09 8.26 22 9.27 17 14.14 18.18 21.02 12 17.77 5.82 21.02 7 14.14 2 9.27 8.91 8.26 12 2" fill="currentColor"/>`)
	iconStar              = svgIcon(`<polygon points="12 2 15.09 8.26 22 9.27 17 14.14 18.18 21.02 12 17.77 5.82 21.02 7 14.14 2 9.27 8.91 8.26 12 2"/>`)
	iconGrid2x2           = svgIcon(`<path d="M12 3v18"/><path d="M3 12h18"/><rect x="3" y="3" width="18" height="18" rx="2"/>`)
	iconBox               = svgIcon(`<path d="M21 8a2 2 0 0 0-1-1.73l-7-4a2 2 0 0 0-2 0l-7 4A2 2 0 0 0 3 8v8a2 2 0 0 0 1 1.73l7 4a2 2 0 0 0 2 0l7-4A2 2 0 0 0 21 16Z"/><path d="m3.3 7 8.7 5 8.7-5"/><path d="M12 22V12"/>`)
	iconSquareTerminal    = svgIcon(`<path d="m7 11 2-2-2-2"/><path d="M11 13h4"/><rect width="18" height="18" x="3" y="3" rx="2" ry="2"/>`)
	iconPlus              = svgIcon(`<path d="M5 12h14"/><path d="M12 5v14"/>`)
	iconTelescope         = svgIcon(`<path d="m10.065 12.493-6.18 1.318a.934.934 0 0 1-1.108-.702l-.537-2.15a1.07 1.07 0 0 1 .691-1.265l13.504-4.44"/><path d="m13.56 11.747 4.332-.924"/><path d="m16 21-3.105-6.21"/><path d="M16.485 5.94a2 2 0 0 1 1.455-2.425l1.09-.272a1 1 0 0 1 1.212.727l1.515 6.06a1 1 0 0 1-.727 1.213l-1.09.272a2 2 0 0 1-2.425-1.455z"/><path d="m6.158 8.633 1.114 4.456"/><path d="m8 21 3.105-6.21"/><circle cx="12" cy="13" r="2"/>`)
	iconHammer            = svgIcon(`<path d="m15 12-9.373 9.373a1 1 0 0 1-3.001-3L12 9"/><path d="m18 15 4-4"/><path d="m21.5 11.5-1.914-1.914A2 2 0 0 1 19 8.172v-.344a2 2 0 0 0-.586-1.414l-1.657-1.657A6 6 0 0 0 12.516 3H9l1.243 1.243A6 6 0 0 1 12 8.485V10l2 2h1.172a2 2 0 0 1 1.414.586L18.5 14.5"/>`)
	iconRefreshCw         = svgIcon(`<path d="M3 12a9 9 0 0 1 9-9 9.75 9.75 0 0 1 6.74 2.74L21 8"/><path d="M21 3v5h-5"/><path d="M21 12a9 9 0 0 1-9 9 9.75 9.75 0 0 1-6.74-2.74L3 16"/><path d="M8 16H3v5"/>`)
	iconBug               = svgIcon(`<path d="M12 20v-9"/><path d="M14 7a4 4 0 0 1 4 4v3a6 6 0 0 1-12 0v-3a4 4 0 0 1 4-4z"/><path d="M14.12 3.88 16 2"/><path d="M21 21a4 4 0 0 0-3.81-4"/><path d="M21 5a4 4 0 0 1-3.55 3.97"/><path d="M22 13h-4"/><path d="M3 21a4 4 0 0 1 3.81-4"/><path d="M3 5a4 4 0 0 0 3.55 3.97"/><path d="M6 13H2"/><path d="m8 2 1.88 1.88"/><path d="M9 7.13V6a3 3 0 1 1 6 0v1.13"/>`)
	iconPin               = svgIcon(`<path d="M12 17v5"/><path d="M9 10.76a2 2 0 0 1-1.11 1.79l-1.78.9A2 2 0 0 0 5 15.24V16a1 1 0 0 0 1 1h12a1 1 0 0 0 1-1v-.76a2 2 0 0 0-1.11-1.79l-1.78-.9A2 2 0 0 1 15 10.76V7a1 1 0 0 1 1-1 2 2 0 0 0 0-4H8a2 2 0 0 0 0 4 1 1 0 0 1 1 1z"/>`)
	iconPinOff            = svgIcon(`<path d="M12 17v5"/><path d="M15 9.34V7a1 1 0 0 1 1-1 2 2 0 0 0 0-4H7.89"/><path d="m2 2 20 20"/><path d="M9 9v1.76a2 2 0 0 1-1.11 1.79l-1.78.9A2 2 0 0 0 5 15.24V16a1 1 0 0 0 1 1h11"/>`)
	iconArchive           = svgIcon(`<rect width="20" height="5" x="2" y="3" rx="1"/><path d="M4 8v11a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8"/><path d="M10 12h4"/>`)
	iconArchiveRestore    = svgIcon(`<rect width="20" height="5" x="2" y="3" rx="1"/><path d="M4 8v11a2 2 0 0 0 2 2h2"/><path d="M20 8v11a2 2 0 0 1-2 2h-2"/><path d="m9 15 3-3 3 3"/><path d="M12 12v9"/>`)
	iconMoreHorizontal    = svgIcon(`<circle cx="12" cy="12" r="1"/><circle cx="19" cy="12" r="1"/><circle cx="5" cy="12" r="1"/>`)
	iconPencil            = svgIcon(`<path d="M21.174 6.812a1 1 0 0 0-3.986-3.987L3.842 16.174a2 2 0 0 0-.5.83l-1.321 4.352a.5.5 0 0 0 .623.622l4.353-1.32a2 2 0 0 0 .83-.497z"/><path d="m15 5 4 4"/>`)
	iconMail              = svgIcon(`<rect width="20" height="16" x="2" y="4" rx="2"/><path d="m22 7-8.97 5.7a1.94 1.94 0 0 1-2.06 0L2 7"/>`)
	iconMailOpen          = svgIcon(`<path d="M21.2 8.4c.5.38.8.97.8 1.6v10a2 2 0 0 1-2 2H4a2 2 0 0 1-2-2V10a2 2 0 0 1 .8-1.6l8-6a2 2 0 0 1 2.4 0l8 6Z"/><path d="m22 10-8.97 5.7a1.94 1.94 0 0 1-2.06 0L2 10"/>`)
	iconTrash2            = svgIcon(`<path d="M3 6h18"/><path d="M19 6v14c0 1-1 2-2 2H7c-1 0-2-1-2-2V6"/><path d="M8 6V4c0-1 1-2 2-2h4c1 0 2 1 2 2v2"/><line x1="10" x2="10" y1="11" y2="17"/><line x1="14" x2="14" y1="11" y2="17"/>`)
	iconTriangleAlert     = svgIcon(`<path d="m21.73 18-8-14a2 2 0 0 0-3.48 0l-8 14A2 2 0 0 0 4 21h16a2 2 0 0 0 1.73-3"/><path d="M12 9v4"/><path d="M12 17h.01"/>`)
	iconPlay              = svgIcon(`<polygon points="6 4 20 12 6 20 6 4" fill="currentColor" stroke="none"/>`)
	iconGitFork           = svgIcon(`<circle cx="12" cy="18" r="3"/><circle cx="6" cy="6" r="3"/><circle cx="18" cy="6" r="3"/><path d="M18 9v2c0 .6-.4 1-1 1H7c-.6 0-1-.4-1-1V9"/><path d="M12 12v3"/>`)
	iconRotateCcw         = svgIcon(`<path d="M3 12a9 9 0 1 0 9-9 9.75 9.75 0 0 0-6.74 2.74L3 8"/><path d="M3 3v5h5"/>`)
	iconPaperclip         = svgIcon(`<path d="m16 6-8.414 8.586a2 2 0 0 0 2.829 2.829l8.414-8.586a4 4 0 1 0-5.657-5.657l-8.379 8.551a6 6 0 1 0 8.485 8.485l8.379-8.551"/>`)
	iconSparkles          = svgIcon(`<path d="M9.937 15.5A2 2 0 0 0 8.5 14.063l-6.135-1.582a.5.5 0 0 1 0-.962L8.5 9.936A2 2 0 0 0 9.937 8.5l1.582-6.135a.5.5 0 0 1 .963 0L14.063 8.5A2 2 0 0 0 15.5 9.937l6.135 1.581a.5.5 0 0 1 0 .964L15.5 14.063a2 2 0 0 0-1.437 1.437l-1.582 6.135a.5.5 0 0 1-.963 0z"/><path d="M20 3v4"/><path d="M22 5h-4"/>`)
	iconBell              = svgIcon(`<path d="M10.268 21a2 2 0 0 0 3.464 0"/><path d="M3.262 15.326A1 1 0 0 0 4 17h16a1 1 0 0 0 .74-1.673C19.41 13.956 18 12.499 18 8A6 6 0 0 0 6 8c0 4.499-1.411 5.956-2.738 7.326"/>`)
	iconDownload          = svgIcon(`<path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4"/><polyline points="7 10 12 15 17 10"/><line x1="12" x2="12" y1="15" y2="3"/>`)
	iconDatabase          = svgIcon(`<ellipse cx="12" cy="5" rx="9" ry="3"/><path d="M3 5v14a9 3 0 0 0 18 0V5"/><path d="M3 12a9 3 0 0 0 18 0"/>`)
	iconSliders           = svgIcon(`<line x1="4" x2="4" y1="21" y2="14"/><line x1="4" x2="4" y1="10" y2="3"/><line x1="12" x2="12" y1="21" y2="12"/><line x1="12" x2="12" y1="8" y2="3"/><line x1="20" x2="20" y1="21" y2="16"/><line x1="20" x2="20" y1="12" y2="3"/><line x1="2" x2="6" y1="14" y2="14"/><line x1="10" x2="14" y1="8" y2="8"/><line x1="18" x2="22" y1="16" y2="16"/>`)
	iconListFilter        = svgIcon(`<path d="M2 5h20"/><path d="M6 12h12"/><path d="M9 19h6"/>`)
	iconMonitor           = svgIcon(`<rect width="20" height="14" x="2" y="3" rx="2"/><line x1="8" x2="16" y1="21" y2="21"/><line x1="12" x2="12" y1="17" y2="21"/>`)
	iconQuote             = svgIcon(`<path d="M16 3a2 2 0 0 0-2 2v6a2 2 0 0 0 2 2 1 1 0 0 1 1 1v1a2 2 0 0 1-2 2 1 1 0 0 0-1 1v2a1 1 0 0 0 1 1 6 6 0 0 0 6-6V5a2 2 0 0 0-2-2z"/><path d="M5 3a2 2 0 0 0-2 2v6a2 2 0 0 0 2 2 1 1 0 0 1 1 1v1a2 2 0 0 1-2 2 1 1 0 0 0-1 1v2a1 1 0 0 0 1 1 6 6 0 0 0 6-6V5a2 2 0 0 0-2-2z"/>`)
	iconChevronUp         = svgIcon(`<path d="m18 15-6-6-6 6"/>`)
	iconArrowUpRight      = svgIcon(`<path d="M7 7h10v10"/><path d="M7 17 17 7"/>`)
	iconFolderOpen        = svgIcon(`<path d="m6 14 1.5-2.9A2 2 0 0 1 9.24 10H20a2 2 0 0 1 1.94 2.5l-1.54 6a2 2 0 0 1-1.95 1.5H4a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h3.9a2 2 0 0 1 1.69.9l.81 1.2a2 2 0 0 0 1.67.9H18a2 2 0 0 1 2 2v2"/>`)
	iconFileText          = svgIcon(`<path d="M15 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V7Z"/><path d="M14 2v4a2 2 0 0 0 2 2h4"/><path d="M10 9H8"/><path d="M16 13H8"/><path d="M16 17H8"/>`)
	iconImage             = svgIcon(`<rect width="18" height="18" x="3" y="3" rx="2" ry="2"/><circle cx="9" cy="9" r="2"/><path d="m21 15-3.086-3.086a2 2 0 0 0-2.828 0L6 21"/>`)
	iconZap               = svgIcon(`<path d="M4 14a1 1 0 0 1-.78-1.63l9.9-10.2a.5.5 0 0 1 .86.46l-1.92 6.02A1 1 0 0 0 13 10h7a1 1 0 0 1 .78 1.63l-9.9 10.2a.5.5 0 0 1-.86-.46l1.92-6.02A1 1 0 0 0 11 14z"/>`)
	iconUndo              = svgIcon(`<path d="M9 14 4 9l5-5"/><path d="M4 9h10.5a5.5 5.5 0 0 1 5.5 5.5a5.5 5.5 0 0 1-5.5 5.5H11"/>`)
	iconCheckSquare       = svgIcon(`<rect width="18" height="18" x="3" y="3" rx="2"/><path d="m9 12 2 2 4-4"/>`)
	iconSquare            = svgIcon(`<rect width="18" height="18" x="3" y="3" rx="2"/>`)
	iconListOrdered       = svgIcon(`<line x1="10" x2="21" y1="6" y2="6"/><line x1="10" x2="21" y1="12" y2="12"/><line x1="10" x2="21" y1="18" y2="18"/><path d="M4 6h1v4"/><path d="M4 10h2"/><path d="M6 18H4c0-1 2-2 2-3s-1-1.5-2-1"/>`)
	iconFolder            = svgIcon(`<path d="M20 20a2 2 0 0 0 2-2V8a2 2 0 0 0-2-2h-7.9a2 2 0 0 1-1.69-.9L9.6 3.9A2 2 0 0 0 7.93 3H4a2 2 0 0 0-2 2v13a2 2 0 0 0 2 2Z"/>`)
	iconFolderPlus        = svgIcon(`<path d="M12 10v6"/><path d="M9 13h6"/><path d="M20 20a2 2 0 0 0 2-2V8a2 2 0 0 0-2-2h-7.9a2 2 0 0 1-1.69-.9L9.6 3.9A2 2 0 0 0 7.93 3H4a2 2 0 0 0-2 2v13a2 2 0 0 0 2 2Z"/>`)
	iconFile              = svgIcon(`<path d="M15 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V7Z"/><path d="M14 2v4a2 2 0 0 0 2 2h4"/>`)
	iconFileCode          = svgIcon(`<path d="M10 12.5 8 15l2 2.5"/><path d="m14 12.5 2 2.5-2 2.5"/><path d="M14 2v4a2 2 0 0 0 2 2h4"/><path d="M15 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V7z"/>`)
	iconGitBranch         = svgIcon(`<line x1="6" x2="6" y1="3" y2="15"/><circle cx="18" cy="6" r="3"/><circle cx="6" cy="18" r="3"/><path d="M18 9a9 9 0 0 1-9 9"/>`)
	iconGitCommit         = svgIcon(`<circle cx="12" cy="12" r="3"/><line x1="3" x2="9" y1="12" y2="12"/><line x1="15" x2="21" y1="12" y2="12"/>`)
	iconGitCommitVertical = svgIcon(`<path d="M12 3v6"/><circle cx="12" cy="12" r="3"/><path d="M12 15v6"/>`)
	iconColumns           = svgIcon(`<rect width="18" height="18" x="3" y="3" rx="2"/><path d="M12 3v18"/>`)
	iconWrapText          = svgIcon(`<line x1="3" x2="21" y1="6" y2="6"/><path d="M3 12h15a3 3 0 1 1 0 6h-4"/><polyline points="16 16 14 18 16 20"/><line x1="3" x2="10" y1="18" y2="18"/>`)
	iconShield            = svgIcon(`<path d="M20 13c0 5-3.5 7.5-7.66 8.95a1 1 0 0 1-.67-.01C7.5 20.5 4 18 4 13V6a1 1 0 0 1 1-1c2 0 4.5-1.2 6.24-2.72a1.17 1.17 0 0 1 1.52 0C14.51 3.81 17 5 19 5a1 1 0 0 1 1 1z"/>`)
	iconShieldCheck       = svgIcon(`<path d="M20 13c0 5-3.5 7.5-7.66 8.95a1 1 0 0 1-.67-.01C7.5 20.5 4 18 4 13V6a1 1 0 0 1 1-1c2 0 4.5-1.2 6.24-2.72a1.17 1.17 0 0 1 1.52 0C14.51 3.81 17 5 19 5a1 1 0 0 1 1 1z"/><path d="m9 12 2 2 4-4"/>`)
	iconShieldAlert       = svgIcon(`<path d="M20 13c0 5-3.5 7.5-7.66 8.95a1 1 0 0 1-.67-.01C7.5 20.5 4 18 4 13V6a1 1 0 0 1 1-1c2 0 4.5-1.2 6.24-2.72a1.17 1.17 0 0 1 1.52 0C14.51 3.81 17 5 19 5a1 1 0 0 1 1 1z"/><path d="M12 8v4"/><path d="M12 16h.01"/>`)
	iconLock              = svgIcon(`<rect width="18" height="11" x="3" y="11" rx="2" ry="2"/><path d="M7 11V7a5 5 0 0 1 10 0v4"/>`)
	iconWrench            = svgIcon(`<path d="M14.7 6.3a1 1 0 0 0 0 1.4l1.6 1.6a1 1 0 0 0 1.4 0l3.77-3.77a6 6 0 0 1-7.94 7.94l-6.91 6.91a2.12 2.12 0 0 1-3-3l6.91-6.91a6 6 0 0 1 7.94-7.94l-3.76 3.76z"/>`)
	iconExternalLink      = svgIcon(`<path d="M15 3h6v6"/><path d="M10 14 21 3"/><path d="M18 13v6a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V8a2 2 0 0 1 2-2h6"/>`)
	iconCornerUpRight     = svgIcon(`<path d="m15 14 5-5-5-5"/><path d="M4 20v-7a4 4 0 0 1 4-4h12"/>`)
	iconMinus             = svgIcon(`<path d="M5 12h14"/>`)
	iconEye               = svgIcon(`<path d="M2.062 12.348a1 1 0 0 1 0-.696 10.75 10.75 0 0 1 19.876 0 1 1 0 0 1 0 .696 10.75 10.75 0 0 1-19.876 0"/><circle cx="12" cy="12" r="3"/>`)
	iconCode              = svgIcon(`<polyline points="16 18 22 12 16 6"/><polyline points="8 6 2 12 8 18"/>`)
	iconCheckCircle       = svgIcon(`<circle cx="12" cy="12" r="10"/><path d="m9 12 2 2 4-4"/>`)
	iconXCircle           = svgIcon(`<circle cx="12" cy="12" r="10"/><path d="m15 9-6 6"/><path d="m9 9 6 6"/>`)
	iconFolderInput       = svgIcon(`<path d="M2 9V5a2 2 0 0 1 2-2h3.9a2 2 0 0 1 1.69.9l.81 1.2a2 2 0 0 0 1.67.9H20a2 2 0 0 1 2 2v10a2 2 0 0 1-2 2H4a2 2 0 0 1-2-2v-1"/><path d="M2 13h10"/><path d="m9 16 3-3-3-3"/>`)
	iconBrain             = svgIcon(`<path d="M12 18V5m3 8a4.17 4.17 0 0 1-3-4a4.17 4.17 0 0 1-3 4m8.598-6.5A3 3 0 1 0 12 5a3 3 0 1 0-5.598 1.5"/><path d="M17.997 5.125a4 4 0 0 1 2.526 5.77"/><path d="M18 18a4 4 0 0 0 2-7.464"/><path d="M19.967 17.483A4 4 0 1 1 12 18a4 4 0 1 1-7.967-.517"/><path d="M6 18a4 4 0 0 1-2-7.464"/><path d="M6.003 5.125a4 4 0 0 0-2.526 5.77"/>`)
	iconCircleHelp        = svgIcon(`<circle cx="12" cy="12" r="10"/><path d="M9.09 9a3 3 0 0 1 5.83 1c0 2-3 3-3 3"/><path d="M12 17h.01"/>`)
	iconFilePlus          = svgIcon(`<path d="M15 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V7Z"/><path d="M14 2v4a2 2 0 0 0 2 2h4"/><path d="M9 15h6"/><path d="M12 18v-6"/>`)
	iconFolderTree        = svgIcon(`<path d="M20 10a1 1 0 0 0 1-1V6a1 1 0 0 0-1-1h-2.5a1 1 0 0 1-.8-.4l-.9-1.2A1 1 0 0 0 15 3h-2a1 1 0 0 0-1 1v5a1 1 0 0 0 1 1Z"/><path d="M20 21a1 1 0 0 0 1-1v-3a1 1 0 0 0-1-1h-2.9a1 1 0 0 1-.88-.55l-.42-.85a1 1 0 0 0-.92-.6H13a1 1 0 0 0-1 1v5a1 1 0 0 0 1 1Z"/><path d="M3 5a2 2 0 0 0 2 2h3"/><path d="M3 3v13a2 2 0 0 0 2 2h3"/>`)
	iconTerminal          = svgIcon(`<polyline points="4 17 10 11 4 5"/><line x1="12" x2="20" y1="19" y2="19"/>`)
	iconHand              = svgIcon(`<path d="M18 11V6a2 2 0 0 0-2-2a2 2 0 0 0-2 2"/><path d="M14 10V4a2 2 0 0 0-2-2a2 2 0 0 0-2 2v2"/><path d="M10 10.5V6a2 2 0 0 0-2-2a2 2 0 0 0-2 2v8"/><path d="M18 8a2 2 0 1 1 4 0v6a8 8 0 0 1-8 8h-2c-2.8 0-4.5-.86-5.99-2.34l-3.6-3.6a2 2 0 0 1 2.83-2.82L7 15"/>`)
	iconCircleAlert       = svgIcon(`<circle cx="12" cy="12" r="10"/><line x1="12" x2="12" y1="8" y2="12"/><line x1="12" x2="12.01" y1="16" y2="16"/>`)
	iconFolderLock        = svgIcon(`<rect width="8" height="5" x="14" y="17" rx="1"/><path d="M10 20H4a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h3.9a2 2 0 0 1 1.69.9l.81 1.2a2 2 0 0 0 1.67.9H20a2 2 0 0 1 2 2v2.5"/><path d="M20 17v-2a2 2 0 1 0-4 0v2"/>`)
	iconGripVertical      = svgIcon(`<circle cx="9" cy="12" r="1"/><circle cx="9" cy="5" r="1"/><circle cx="9" cy="19" r="1"/><circle cx="15" cy="12" r="1"/><circle cx="15" cy="5" r="1"/><circle cx="15" cy="19" r="1"/>`)
	iconCornerDownLeft    = svgIcon(`<polyline points="9 10 4 15 9 20"/><path d="M20 4v7a4 4 0 0 1-4 4H4"/>`)
	iconClipboardPen      = svgIcon(`<rect width="8" height="4" x="8" y="2" rx="1"/><path d="M16 4h2a2 2 0 0 1 2 2v14a2 2 0 0 1-2 2h-5.5"/><path d="M4 13.5V6a2 2 0 0 1 2-2h2"/><path d="M13.378 15.626a1 1 0 1 0-3.004-3.004l-5.01 5.012a2 2 0 0 0-.506.854l-.837 2.87a.5.5 0 0 0 .62.62l2.87-.837a2 2 0 0 0 .854-.506z"/>`)
	iconGlobe             = svgIcon(`<circle cx="12" cy="12" r="10"/><path d="M12 2a14.5 14.5 0 0 0 0 20 14.5 14.5 0 0 0 0-20"/><path d="M2 12h20"/>`)
	iconChevronLeft       = svgIcon(`<path d="m15 18-6-6 6-6"/>`)
	iconCompass           = svgIcon(`<path d="m16.24 7.76-1.804 5.411a2 2 0 0 1-1.265 1.265L7.76 16.24l1.804-5.411a2 2 0 0 1 1.265-1.265z"/><circle cx="12" cy="12" r="10"/>`)
	iconMoveHorizontal    = svgIcon(`<path d="m18 8 4 4-4 4"/><path d="m6 8-4 4 4 4"/><path d="M2 12h20"/>`)
	iconZoomIn            = svgIcon(`<circle cx="11" cy="11" r="8"/><line x1="21" x2="16.65" y1="21" y2="16.65"/><line x1="11" x2="11" y1="8" y2="14"/><line x1="8" x2="14" y1="11" y2="11"/>`)
	iconZoomOut           = svgIcon(`<circle cx="11" cy="11" r="8"/><line x1="21" x2="16.65" y1="21" y2="16.65"/><line x1="8" x2="14" y1="11" y2="11"/>`)
	iconMaximize2         = svgIcon(`<polyline points="15 3 21 3 21 9"/><polyline points="9 21 3 21 3 15"/><line x1="21" x2="14" y1="3" y2="10"/><line x1="3" x2="10" y1="21" y2="14"/>`)
	iconCircleStop        = svgIcon(`<circle cx="12" cy="12" r="10"/><rect x="9" y="9" width="6" height="6" rx="1"/>`)
	iconFileJson          = svgIcon(`<path d="M15 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V7Z"/><path d="M14 2v4a2 2 0 0 0 2 2h4"/><path d="M10 12a1 1 0 0 0-1 1v1a1 1 0 0 1-1 1 1 1 0 0 1 1 1v1a1 1 0 0 0 1 1"/><path d="M14 18a1 1 0 0 0 1-1v-1a1 1 0 0 1 1-1 1 1 0 0 1-1-1v-1a1 1 0 0 0-1-1"/>`)
	iconSplit             = svgIcon(`<path d="M16 3h5v5"/><path d="M8 3H3v5"/><path d="M12 22v-8.3a4 4 0 0 0-1.172-2.872L3 3"/><path d="m15 9 6-6"/>`)
)
