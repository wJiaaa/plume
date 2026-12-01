package design

import (
	"runtime"

	"github.com/egoist/mygo/ui"
)

const (
	AppName    = "Plume"
	AppVersion = "0.1.0"
)

// 几何参数，取自 go-motion 验证 demo（对齐旧 Plume 源码 theme.css / layout.ts / window-chrome.ts / conversation.css）。
// 动效的曲线、时长和过渡统一用 github.com/kittors/satin-mygo/motion，不在这里另定一套。
const (
	SidebarDefaultWidth float32 = 248
	SidebarMinWidth     float32 = 240
	SidebarMaxWidth     float32 = 420
	ContentMinWidth     float32 = 420
	MainToolbarHeight   float32 = 40
	CardInset           float32 = 4
	ContentMaxWidth     float32 = 864
	// CornerRadius 是全站圆角的基准，固定 8px，不再给人调。
	CornerRadius float32 = 8
)

// AccentPreset 是外观设置里的强调色预设，切片下标直接写入 preferences.json，必须保持稳定。
type AccentPreset struct {
	Name  string
	Color ui.Color
}

var AccentPresets = []AccentPreset{
	{Name: "Plume 蓝", Color: ui.Hex("#339cff")},
	{Name: "紫罗兰", Color: ui.Hex("#8b5cf6")},
	{Name: "翡翠绿", Color: ui.Hex("#10b981")},
	{Name: "琥珀橙", Color: ui.Hex("#f59e0b")},
	{Name: "玫瑰红", Color: ui.Hex("#f43f5e")},
}

// BrandLogo 绘制透明去底的 Plume M3 几何羽灵标志，
// 复用于欢迎页与关于页，在浅色与深色画布上均自然融入。
// 图像源由调用方（shell）从 internal/assets 解码后注入，以保持 design 零本地包依赖。
func BrandLogo(c *ui.Context, key string, src ui.ImageSource, size float32) ui.Element {
	if src == nil {
		return ui.Box(c.Key(key)).Size(size, size).Shrink(0).Role(ui.RoleImage).Label("Plume 标志")
	}
	return ui.Image(c.Key(key), src).
		Size(size, size).Shrink(0).Fit(ui.Contain).
		Role(ui.RoleImage).Label("Plume 标志")
}

// ShortcutLabel 按平台生成快捷键文案：macOS 用 ⌘，Windows/Linux 用 Ctrl+。
func ShortcutLabel(key string) string {
	if runtime.GOOS == "darwin" {
		return "⌘" + key
	}
	return "Ctrl+" + key
}

// NormalizeSidebarWidth 将侧栏偏好宽度约束到合法区间；非正值回退默认值 248。
func NormalizeSidebarWidth(width float32) float32 {
	if width <= 0 {
		return SidebarDefaultWidth
	}
	return min(max(width, SidebarMinWidth), SidebarMaxWidth)
}

// Palette 对应 Plume theme.css 推导出的核心语义色板。
type Palette struct {
	Dark         bool
	WindowBg     ui.Color
	Shell        ui.Color
	Sidebar      ui.Color
	Card         ui.Color
	CardHover    ui.Color
	Elevated     ui.Color
	Input        ui.Color
	Float        ui.Color
	Line         ui.Color
	LineSoft     ui.Color
	LineFloat    ui.Color
	Ink          ui.Color
	InkMuted     ui.Color
	InkFaint     ui.Color
	Accent       ui.Color
	AccentDim    ui.Color
	Violet       ui.Color
	Ok           ui.Color
	Warning      ui.Color
	Danger       ui.Color
	BubbleUserBg ui.Color
	ComposerTray ui.Color

	// 非胶囊圆角梯度（由固定的 CornerRadius 8px 推导，全站 0 胶囊圆角）
	RXS     float32 // 微角（代码高亮、小块内嵌）：4
	RSM     float32 // 次级/徽标/芯片圆角（替代 999 胶囊）：6
	RBtn    float32 // 按钮/输入框/列表行/分段器主圆角：8
	RCard   float32 // 卡片/面板/主工作区容器圆角：12
	RDialog float32 // 弹窗/输入框托盘/气泡大容器圆角：14.4
}

func computeRadii() (rXS, rSM, rBtn, rCard, rDialog float32) {
	rXS = CornerRadius * 0.5
	rSM = CornerRadius * 0.75
	rBtn = CornerRadius
	rCard = CornerRadius * 1.5
	rDialog = CornerRadius * 1.8
	return
}

func PlumePalette(dark bool, accent ui.Color, contrast float64) Palette {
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
		return Palette{
			Dark:         true,
			WindowBg:     sidebarSurface, // 侧栏直接铺在窗口底色上，对话卡片用 shell 浮在上面
			Shell:        bg,
			Sidebar:      sidebarSurface,
			Card:         bg.Mix(fg, 0.03),
			CardHover:    fg.Alpha(0.075),
			Elevated:     fg.Alpha(0.14),
			Input:        bg.Mix(fg, 0.035*k),
			Float:        bg.Mix(fg, 0.10*k),
			Line:         bg.Mix(fg, 0.075*k),
			LineSoft:     bg.Mix(fg, 0.05*k),
			LineFloat:    fg.Alpha(0.10),
			Ink:          fg,
			InkMuted:     bg.Mix(fg, 0.70),
			InkFaint:     bg.Mix(fg, 0.56),
			Accent:       accent,
			AccentDim:    accent.Alpha(0.14),
			Violet:       ui.Hex("#b18cf5"),
			Ok:           ui.Hex("#3ecf8e"),
			Warning:      ui.Hex("#fbbf24"),
			Danger:       ui.Hex("#f2555a"),
			BubbleUserBg: bg.Mix(fg, 0.03), // 深色用卡片底，不随强调色染色
			ComposerTray: fg.Alpha(0.05),
			RXS:          rXS,
			RSM:          rSM,
			RBtn:         rBtn,
			RCard:        rCard,
			RDialog:      rDialog,
		}
	}

	bg := ui.Hex("#ffffff")
	fg := ui.Hex("#262626")
	// 侧栏和窗口外圈是 macOS 侧栏那种浅灰（对比度默认时约 #f4f4f4），白色的对话卡片浮在上面。
	sidebarSurface := bg.Mix(fg, 0.045*k)
	return Palette{
		Dark:         false,
		WindowBg:     sidebarSurface,
		Shell:        bg,
		Sidebar:      sidebarSurface,
		Card:         bg.Mix(fg, 0.06*k*0.45),
		CardHover:    fg.Alpha(0.05),
		Elevated:     fg.Alpha(0.10),
		Input:        ui.Hex("#ffffff"),
		Float:        ui.Hex("#ffffff"),
		Line:         bg.Mix(fg, 0.075*k*1.7),
		LineSoft:     bg.Mix(fg, 0.05*k*1.7),
		LineFloat:    fg.Alpha(0.10),
		Ink:          fg,
		InkMuted:     bg.Mix(fg, 0.70),
		InkFaint:     bg.Mix(fg, 0.52),
		Accent:       accent,
		AccentDim:    accent.Alpha(0.10),
		Violet:       ui.Hex("#8b5cf6"),
		Ok:           ui.Hex("#16a34a"),
		Warning:      ui.Hex("#d97706"),
		Danger:       ui.Hex("#c92a30"),
		BubbleUserBg: fg.Alpha(0.05), // 浅色用正文色 5% 的中性浅底
		ComposerTray: fg.Alpha(0.03),
		RXS:          rXS,
		RSM:          rSM,
		RBtn:         rBtn,
		RCard:        rCard,
		RDialog:      rDialog,
	}
}
