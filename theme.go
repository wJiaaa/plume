package main

import (
	_ "embed"
	"runtime"

	"github.com/egoist/mygo/ui"
)

const (
	appName    = "Plume"
	appVersion = "0.1.0"
)

//go:embed resources/logo.png
var plumeLogoPNG []byte

var plumeLogoBitmap = mustDecodeBitmap(plumeLogoPNG)

func mustDecodeBitmap(data []byte) *ui.Bitmap {
	bmp, err := ui.DecodeBitmap(data)
	if err != nil {
		panic(err)
	}
	return bmp
}

// plumeBrandLogo 绘制透明去底的 Plume M3 几何羽灵标志，
// 复用于欢迎页与关于页，在浅色与深色画布上均自然融入。
func plumeBrandLogo(c *ui.Context, key string, size float32) ui.Element {
	return ui.Image(c.Key(key), plumeLogoBitmap).
		Size(size, size).Shrink(0).Fit(ui.Contain).
		Role(ui.RoleImage).Label("Plume 标志")
}

// shortcutLabel 按平台生成快捷键文案：macOS 用 ⌘，Windows/Linux 用 Ctrl+。
func shortcutLabel(key string) string {
	if runtime.GOOS == "darwin" {
		return "⌘" + key
	}
	return "Ctrl+" + key
}

// 几何参数，取自 go-motion 验证 demo（对齐旧 Plume 源码 theme.css / layout.ts / window-chrome.ts / conversation.css）。
// 动效的曲线、时长和过渡统一用 github.com/kittors/satin-mygo/motion，不在这里另定一套。
const (
	sidebarDefaultWidth float32 = 248
	sidebarMinWidth     float32 = 240
	sidebarMaxWidth     float32 = 420
	contentMinWidth     float32 = 420
	mainToolbarHeight   float32 = 40
	cardInset           float32 = 4
	contentMaxWidth     float32 = 864
)

// palette 对应 Plume theme.css 推导出的核心语义色板。
type palette struct {
	dark         bool
	windowBg     ui.Color
	shell        ui.Color
	sidebar      ui.Color
	card         ui.Color
	cardHover    ui.Color
	elevated     ui.Color
	input        ui.Color
	float        ui.Color
	line         ui.Color
	lineSoft     ui.Color
	lineFloat    ui.Color
	ink          ui.Color
	inkMuted     ui.Color
	inkFaint     ui.Color
	accent       ui.Color
	accentDim    ui.Color
	violet       ui.Color
	ok           ui.Color
	warning      ui.Color
	danger       ui.Color
	bubbleUserBg ui.Color
	composerTray ui.Color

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
		// .sidebar-surface: color-mix(in oklab, shell 60%, sidebar)
		sidebarBase := bg.Mix(fg, 0.042*k)
		sidebarSurface := bg.MixOklab(sidebarBase, 0.40)
		return palette{
			dark:         true,
			windowBg:     sidebarSurface, // 侧栏直接铺在窗口底色上，对话卡片用 shell 浮在上面
			shell:        bg,
			sidebar:      sidebarSurface,
			card:         bg.Mix(fg, 0.03),
			cardHover:    fg.Alpha(0.075),
			elevated:     fg.Alpha(0.14),
			input:        bg.Mix(fg, 0.035*k),
			float:        bg.Mix(fg, 0.10*k),
			line:         bg.Mix(fg, 0.075*k),
			lineSoft:     bg.Mix(fg, 0.05*k),
			lineFloat:    fg.Alpha(0.10),
			ink:          fg,
			inkMuted:     bg.Mix(fg, 0.70),
			inkFaint:     bg.Mix(fg, 0.56),
			accent:       accent,
			accentDim:    accent.Alpha(0.14),
			violet:       ui.Hex("#b18cf5"),
			ok:           ui.Hex("#3ecf8e"),
			warning:      ui.Hex("#fbbf24"),
			danger:       ui.Hex("#f2555a"),
			bubbleUserBg: bg.Mix(fg, 0.03), // 深色用卡片底，不随强调色染色
			composerTray: fg.Alpha(0.05),
			rXS:          rXS,
			rSM:          rSM,
			rBtn:         rBtn,
			rCard:        rCard,
			rDialog:      rDialog,
		}
	}

	bg := ui.Hex("#ffffff")
	fg := ui.Hex("#262626")
	// 侧栏和窗口外圈是 macOS 侧栏那种浅灰（对比度默认时约 #f4f4f4），白色的对话卡片浮在上面。
	sidebarSurface := bg.Mix(fg, 0.045*k)
	return palette{
		dark:         false,
		windowBg:     sidebarSurface,
		shell:        bg,
		sidebar:      sidebarSurface,
		card:         bg.Mix(fg, 0.06*k*0.45),
		cardHover:    fg.Alpha(0.05),
		elevated:     fg.Alpha(0.10),
		input:        ui.Hex("#ffffff"),
		float:        ui.Hex("#ffffff"),
		line:         bg.Mix(fg, 0.075*k*1.7),
		lineSoft:     bg.Mix(fg, 0.05*k*1.7),
		lineFloat:    fg.Alpha(0.10),
		ink:          fg,
		inkMuted:     bg.Mix(fg, 0.70),
		inkFaint:     bg.Mix(fg, 0.52),
		accent:       accent,
		accentDim:    accent.Alpha(0.10),
		violet:       ui.Hex("#8b5cf6"),
		ok:           ui.Hex("#16a34a"),
		warning:      ui.Hex("#d97706"),
		danger:       ui.Hex("#c92a30"),
		bubbleUserBg: fg.Alpha(0.05), // 浅色用正文色 5% 的中性浅底
		composerTray: fg.Alpha(0.03),
		rXS:          rXS,
		rSM:          rSM,
		rBtn:         rBtn,
		rCard:        rCard,
		rDialog:      rDialog,
	}
}

func svgIcon(body string) *ui.SVG {
	return ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.85" stroke-linecap="round" stroke-linejoin="round">` + body + `</svg>`))
}

var (
	iconArrowLeft   = svgIcon(`<path d="m12 19-7-7 7-7"/><path d="M19 12H5"/>`)
	iconArrowRight  = svgIcon(`<path d="M5 12h14"/><path d="m12 5 7 7-7 7"/>`)
	iconSquarePen   = svgIcon(`<path d="M12 3H5a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h14a2 2 0 0 0 2-2v-7"/><path d="M18.375 2.625a1 1 0 0 1 3 3l-9.013 9.014a2 2 0 0 1-.853.505l-2.873.84a.5.5 0 0 1-.62-.62l.84-2.873a2 2 0 0 1 .506-.852z"/>`)
	iconChevron     = svgIcon(`<path d="m9 18 6-6-6-6"/>`)
	iconSettings    = svgIcon(`<path d="M12.22 2h-.44a2 2 0 0 0-2 2v.18a2 2 0 0 1-1 1.73l-.43.25a2 2 0 0 1-2 0l-.15-.08a2 2 0 0 0-2.73.73l-.22.38a2 2 0 0 0 .73 2.73l.15.1a2 2 0 0 1 1 1.72v.51a2 2 0 0 1-1 1.74l-.15.09a2 2 0 0 0-.73 2.73l.22.38a2 2 0 0 0 2.73.73l.15-.08a2 2 0 0 1 2 0l.43.25a2 2 0 0 1 1 1.73V20a2 2 0 0 0 2 2h.44a2 2 0 0 0 2-2v-.18a2 2 0 0 1 1-1.73l.43-.25a2 2 0 0 1 2 0l.15.08a2 2 0 0 0 2.73-.73l.22-.39a2 2 0 0 0-.73-2.73l-.15-.08a2 2 0 0 1-1-1.74v-.5a2 2 0 0 1 1-1.74l.15-.09a2 2 0 0 0 .73-2.73l-.22-.38a2 2 0 0 0-2.73-.73l-.15.08a2 2 0 0 1-2 0l-.43-.25a2 2 0 0 1-1-1.73V4a2 2 0 0 0-2-2z"/><circle cx="12" cy="12" r="3"/>`)
	iconSend        = svgIcon(`<path d="m5 12 7-7 7 7"/><path d="M12 19V5"/>`)
	iconStop        = svgIcon(`<rect x="6" y="6" width="12" height="12" rx="2" fill="currentColor" stroke="none"/>`)
	iconCopy        = svgIcon(`<rect width="14" height="14" x="8" y="8" rx="2" ry="2"/><path d="M4 16c-1.1 0-2-.9-2-2V4c0-1.1.9-2 2-2h10c1.1 0 2 .9 2 2"/>`)
	iconCheck       = svgIcon(`<path d="M20 6 9 17l-5-5"/>`)
	iconArrowDown   = svgIcon(`<path d="M12 5v14"/><path d="m19 12-7 7-7-7"/>`)
	iconClose       = svgIcon(`<path d="M18 6 6 18"/><path d="m6 6 12 12"/>`)
	iconPalette     = svgIcon(`<circle cx="13.5" cy="6.5" r=".5" fill="currentColor"/><circle cx="17.5" cy="10.5" r=".5" fill="currentColor"/><circle cx="8.5" cy="7.5" r=".5" fill="currentColor"/><circle cx="6.5" cy="12.5" r=".5" fill="currentColor"/><path d="M12 2C6.5 2 2 6.5 2 12s4.5 10 10 10c.926 0 1.648-.746 1.648-1.688 0-.437-.18-.835-.437-1.125-.29-.289-.438-.652-.438-1.125a1.64 1.64 0 0 1 1.668-1.668h1.996c3.051 0 5.555-2.503 5.555-5.554C21.965 6.012 17.461 2 12 2z"/>`)
	iconLayers      = svgIcon(`<path d="m12.83 2.18a2 2 0 0 0-1.66 0L2.6 6.08a1 1 0 0 0 0 1.83l8.58 3.91a2 2 0 0 0 1.66 0l8.58-3.9a1 1 0 0 0 0-1.83Z"/><path d="m22 17.65-9.17 4.16a2 2 0 0 1-1.66 0L2 17.65"/><path d="m22 12.65-9.17 4.16a2 2 0 0 1-1.66 0L2 12.65"/>`)
	iconInfo        = svgIcon(`<circle cx="12" cy="12" r="10"/><path d="M12 16v-4"/><path d="M12 8h.01"/>`)
	iconSearch      = svgIcon(`<circle cx="11" cy="11" r="8"/><path d="m21 21-4.3-4.3"/>`)
	iconChevronDown = svgIcon(`<path d="m6 9 6 6 6-6"/>`)
	iconStarFilled  = svgIcon(`<polygon points="12 2 15.09 8.26 22 9.27 17 14.14 18.18 21.02 12 17.77 5.82 21.02 7 14.14 2 9.27 8.91 8.26 12 2" fill="currentColor"/>`)
	iconStar        = svgIcon(`<polygon points="12 2 15.09 8.26 22 9.27 17 14.14 18.18 21.02 12 17.77 5.82 21.02 7 14.14 2 9.27 8.91 8.26 12 2"/>`)
	iconGrid2x2     = svgIcon(`<path d="M12 3v18"/><path d="M3 12h18"/><rect x="3" y="3" width="18" height="18" rx="2"/>`)
	iconBox         = svgIcon(`<path d="M21 8a2 2 0 0 0-1-1.73l-7-4a2 2 0 0 0-2 0l-7 4A2 2 0 0 0 3 8v8a2 2 0 0 0 1 1.73l7 4a2 2 0 0 0 2 0l7-4A2 2 0 0 0 21 16Z"/><path d="m3.3 7 8.7 5 8.7-5"/><path d="M12 22V12"/>`)
)
