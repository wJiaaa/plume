// tokens.go 定义 Plume UI 设计系统的统一视觉令牌：字阶、间距刻度、控件高度与动效降级原语。
// 所有 internal/ui/* 组件与业务界面应优先引用本文件常量，杜绝散落魔法数字。
package theme

import (
	"time"

	"github.com/egoist/mygo/ui"
)

// 字阶刻度（对齐 Satin 桌面产品字阶，正文字重以 400/500/600 三档为主）。
const (
	FontDisplay float32 = 24
	FontH1      float32 = 20
	FontH2      float32 = 16
	FontH3      float32 = 14.5
	FontTitle   float32 = 14
	FontBody    float32 = 13.5
	FontControl float32 = 13
	FontSmall   float32 = 12.5
	FontCaption float32 = 12
	FontLabel   float32 = 11.5
	FontMicro   float32 = 10.5
)

// 标准字重三档（避免滥用 700/800 造成界面视觉沉重）。
const (
	WeightRegular  = 400
	WeightMedium   = 500
	WeightSemibold = 600
)

// 间距刻度（4px 主阶梯；16 以下保留 2px 档仅用于控件内部紧凑排版）。
const (
	Space2  float32 = 2
	Space4  float32 = 4
	Space6  float32 = 6
	Space8  float32 = 8
	Space10 float32 = 10
	Space12 float32 = 12
	Space16 float32 = 16
	Space20 float32 = 20
	Space24 float32 = 24
	Space32 float32 = 32
)

// 控件高度档位（按钮、输入框、分段器、列表行共享统一节奏）。
const (
	HeightXS      float32 = 22 // 紧凑标签/内联小药丸
	HeightSM      float32 = 24 // 行内微型动作按钮/紧凑分段器
	HeightCompact float32 = 26 // 芯片选项/紧凑表单项
	HeightMD      float32 = 28 // 常规工具栏/面板/表格内按钮与搜索框
	HeightDefault float32 = 30 // 常规表单输入框/分段器/审批按钮
	HeightForm    float32 = 32 // 弹窗标准输入框/主导航图标钮
	HeightLG      float32 = 34 // 弹窗底部主操作按钮/浮层搜索条
)

// 面板与卡片布局基准（供分栏、浮层与窗口边界计算复用）。
const (
	CardInset float32 = 4
)

// 预设强调色（唯一色值源，供外观设置与主题计算复用，禁止业务层散落硬编码 #hex）。
var (
	AccentBlue    = ui.Hex("#339cff")
	AccentViolet  = ui.Hex("#8b5cf6")
	AccentEmerald = ui.Hex("#10b981")
	AccentAmber   = ui.Hex("#f59e0b")
	AccentRose    = ui.Hex("#f43f5e")
)

// FolderIconColor 返回文件签与文件树中目录图标的语义蓝灰，随明暗平滑过渡。
func FolderIconColor(darkMix float32) ui.Color {
	return ui.Hex("#6f8ab0").MixOklab(ui.Hex("#93aed6"), darkMix)
}

// FileExtColor 返回常见源代码与资源扩展名的语义图标色（集中于 theme 令牌源）。
func FileExtColor(ext string, p Palette) ui.Color {
	switch ext {
	case ".go":
		return ui.Hex("#00add8")
	case ".ts", ".tsx":
		return ui.Hex("#3178c6")
	case ".js", ".jsx", ".mjs", ".cjs":
		return ui.Hex("#b8860b").MixOklab(ui.Hex("#f7df1e"), p.DarkMix)
	case ".py":
		return ui.Hex("#3776ab")
	case ".rs":
		return ui.Hex("#ce5a28")
	case ".json", ".jsonc", ".yaml", ".yml", ".toml":
		return p.Warning
	case ".sh", ".bash", ".zsh":
		return p.Ok
	case ".css", ".scss", ".less":
		return p.Violet
	case ".html", ".htm", ".xml":
		return ui.Hex("#e34c26")
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".svg":
		return p.Accent
	default:
		return p.InkMuted
	}
}

// AttachmentKindColor 返回附件门类的约定语义色（与 Electron FileKindIcon KIND_LOOK 对齐，集中于 theme 令牌源）。
func AttachmentKindColor(kind string, p Palette) ui.Color {
	switch kind {
	case "image":
		return ui.Hex("#8b5cf6")
	case "video":
		return ui.Hex("#ec4899")
	case "audio":
		return ui.Hex("#f59e0b")
	case "pdf":
		return ui.Hex("#ef4444")
	case "word":
		return ui.Hex("#2b7cd3")
	case "excel":
		return ui.Hex("#16a34a")
	case "powerpoint":
		return ui.Hex("#ea580c")
	case "archive":
		return ui.Hex("#a16207")
	case "design":
		return ui.Hex("#d946ef")
	case "font":
		return ui.Hex("#0ea5e9")
	case "binary":
		return p.InkFaint
	case "folder", "text":
		return p.InkMuted
	default:
		return p.InkMuted
	}
}

// ContextSegmentColor 返回上下文窗口各来源分段与缓存复用条的语义色（对齐 Electron theme.css 色谱，随 DarkMix 平滑适配明暗主题）。
func ContextSegmentColor(key string, p Palette) ui.Color {
	mix := func(lightHex, darkHex string) ui.Color {
		return ui.Hex(lightHex).MixOklab(ui.Hex(darkHex), p.DarkMix)
	}
	switch key {
	case "messages", "cacheReuse":
		return mix("#2563eb", "#339cff")
	case "tools":
		return mix("#9333ea", "#b18cf5")
	case "memoryFiles", "newInput":
		return mix("#d97706", "#fbbf24")
	case "skills":
		return mix("#10b981", "#3ecf8e")
	case "systemPrompt":
		return mix("#4f46e5", "#818cf8")
	case "subagents":
		return mix("#0891b2", "#38c6f4")
	case "plugins":
		return mix("#e11d48", "#fb7185")
	case "mcpTools":
		return mix("#0d9488", "#2dd4bf")
	default:
		return p.Line
	}
}

// AnimateToOrJump 在未启用减少动态效果时执行 el.AnimateTo(key, target, anim)；
// 在 reduced 为 true 时调用 el.Jump(key, target) 立即到位，
// 避免向 MyGo 传入 Duration==0 的 ui.Animation{} 反向退化为默认 500ms 弹簧。
func AnimateToOrJump(el ui.Element, key any, target float32, anim ui.Animation, reduced bool) float32 {
	if reduced {
		el.Jump(key, target)
		return target
	}
	return el.AnimateTo(key, target, anim)
}

// 统一按压微动效令牌（全局图标按钮、胶囊按钮与动作按钮共用同一触感曲线）。
const (
	PressScaleDown     float32 = 0.94
	PressDownDuration          = 100 * time.Millisecond
	PressReleaseSpring         = 280 * time.Millisecond
	PressReleaseBounce         = 0.06
	IconDisabledAlpha          = float32(0.34)
)

// ApplyPressMotion 对可交互按钮施加全站统一的按压缩放与弹性回弹微动效（尊重 reduced）。
func ApplyPressMotion(el ui.Element, pressed, reduced bool) ui.Element {
	pose := ui.Pose{Scale: 1}
	anim := ui.Animation{Spring: ui.SpringOptions{Duration: PressReleaseSpring, Bounce: PressReleaseBounce}}
	if pressed {
		pose = ui.Pose{Scale: PressScaleDown}
		anim = ui.Animation{Duration: PressDownDuration, Ease: ui.CubicBezier(0.22, 1, 0.36, 1)}
	}
	return AnimatePoseOrInstant(el, pose, anim, reduced)
}

// AnimatePoseOrInstant 在 instant 为 false 时调用 el.AnimatePose(pose, anim)；
// 在 instant 为 true（如开启减少动态效果或拖拽跟手）时直接设置静态变换与不透明度，
// 避免传零时长 ui.Animation{} 退化为默认 500ms 弹簧拖尾。
func AnimatePoseOrInstant(el ui.Element, pose ui.Pose, anim ui.Animation, instant bool) ui.Element {
	if !instant {
		return el.AnimatePose(pose, anim)
	}
	if pose.X != 0 || pose.Y != 0 {
		el.Translate(pose.X, pose.Y)
	}
	if pose.XPercent != 0 || pose.YPercent != 0 {
		el.TranslatePercent(pose.XPercent, pose.YPercent)
	}
	if pose.Scale != 0 && pose.Scale != 1 {
		el.Scale(pose.Scale, pose.Scale)
	}
	if pose.Rotate != 0 {
		el.Rotate(pose.Rotate)
	}
	if pose.Fade > 0 {
		el.Opacity(max(float32(0), 1-pose.Fade))
	}
	return el
}
