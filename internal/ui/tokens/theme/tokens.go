// tokens.go 定义 Plume UI 设计系统的统一视觉令牌：字阶、间距刻度、控件高度与 1.0 动效降级原语。
// 所有 internal/ui/* 组件与业务界面应优先引用本文件常量，杜绝散落魔法数字。
package theme

import (
	"time"

	s "github.com/egoist/mygo/style"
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
	WeightRegular  s.Weight = s.Regular
	WeightMedium   s.Weight = s.Medium
	WeightSemibold s.Weight = s.Semibold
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
	AccentBlue    = s.Hex("#339cff")
	AccentViolet  = s.Hex("#8b5cf6")
	AccentEmerald = s.Hex("#10b981")
	AccentAmber   = s.Hex("#f59e0b")
	AccentRose    = s.Hex("#f43f5e")
)

// FolderIconColor 返回文件签与文件树中目录图标的语义蓝灰，随明暗平滑过渡。
func FolderIconColor(darkMix float32) s.Color {
	return s.Hex("#6f8ab0").MixOklab(s.Hex("#93aed6"), darkMix)
}

// FileExtColor 返回常见源代码与资源扩展名的语义图标色（集中于 theme 令牌源）。
func FileExtColor(ext string, p Palette) s.Color {
	switch ext {
	case ".go":
		return s.Hex("#00add8")
	case ".ts", ".tsx":
		return s.Hex("#3178c6")
	case ".js", ".jsx", ".mjs", ".cjs":
		return s.Hex("#b8860b").MixOklab(s.Hex("#f7df1e"), p.DarkMix)
	case ".py":
		return s.Hex("#3776ab")
	case ".rs":
		return s.Hex("#ce5a28")
	case ".json", ".jsonc", ".yaml", ".yml", ".toml":
		return p.Warning
	case ".sh", ".bash", ".zsh":
		return p.Ok
	case ".css", ".scss", ".less":
		return p.Violet
	case ".html", ".htm", ".xml":
		return s.Hex("#e34c26")
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".svg":
		return p.Accent
	default:
		return p.InkMuted
	}
}

// AttachmentKindColor 返回附件门类的约定语义色（与 Electron FileKindIcon KIND_LOOK 对齐，集中于 theme 令牌源）。
func AttachmentKindColor(kind string, p Palette) s.Color {
	switch kind {
	case "image":
		return s.Hex("#8b5cf6")
	case "video":
		return s.Hex("#ec4899")
	case "audio":
		return s.Hex("#f59e0b")
	case "pdf":
		return s.Hex("#ef4444")
	case "word":
		return s.Hex("#2b7cd3")
	case "excel":
		return s.Hex("#16a34a")
	case "powerpoint":
		return s.Hex("#ea580c")
	case "archive":
		return s.Hex("#a16207")
	case "design":
		return s.Hex("#d946ef")
	case "font":
		return s.Hex("#0ea5e9")
	case "binary":
		return p.InkFaint
	case "folder", "text":
		return p.InkMuted
	default:
		return p.InkMuted
	}
}

// ContextSegmentColor 返回上下文窗口各来源分段与缓存复用条的语义色（随 DarkMix 平滑适配明暗主题）。
func ContextSegmentColor(key string, p Palette) s.Color {
	mix := func(lightHex, darkHex string) s.Color {
		return s.Hex(lightHex).MixOklab(s.Hex(darkHex), p.DarkMix)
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

// 统一按压微动效令牌（全局图标按钮、胶囊按钮与动作按钮共用同一触感曲线）。
const (
	PressScaleDown     float32 = 0.94
	PressDownDuration          = 100 * time.Millisecond
	PressReleaseSpring         = 280 * time.Millisecond
	PressReleaseBounce         = 0.06
	IconDisabledAlpha          = float32(0.34)
)

var (
	pressMotionAttr = s.Of(
		s.Pressed(s.Scale(PressScaleDown)),
		ui.Animate(&ui.Transition{
			Animation: ui.Animation{Spring: ui.SpringOptions{Duration: PressReleaseSpring, Bounce: PressReleaseBounce}},
			Pose:      true,
		}),
	)
	pressMotionStateAttr = s.Pressed(s.Scale(PressScaleDown))
)

// PressMotionAttr 返回全站统一的按压缩放与弹性回弹样式属性（reduced 为 true 时返回零属性瞬切）。
func PressMotionAttr(reduced bool) s.Attr {
	if reduced {
		return s.Attr{}
	}
	return pressMotionAttr
}

// PressMotionStateAttr 仅返回按下态缩放样式属性，供已绑定外层 Transition（如 Hover+Pose）的按钮组合。
func PressMotionStateAttr(reduced bool) s.Attr {
	if reduced {
		return s.Attr{}
	}
	return pressMotionStateAttr
}

// ApplyPressMotion 对可交互按钮施加全站统一的按压缩放样式属性（尊重 reduced）。
func ApplyPressMotion(el ui.Element, reduced bool) ui.Element {
	if reduced {
		return el
	}
	return el.Style(pressMotionAttr)
}

// AnimateToOrJump 构造受 reduced 控制的 1.0 响应式动画数值：
// 未启用减少动态效果时按 anim 平滑过渡；reduced 为 true 时直接 Jump 瞬切，
// 避免传零时长 ui.Animation{} 退化为默认 500ms 弹簧。
func AnimateToOrJump(target func() float32, anim ui.Animation, reduced func() bool) *ui.Animated {
	initVal := ui.Untrack(target)
	val := ui.NewAnimated(initVal, anim)
	ui.Watch(target, func(v, _ float32) {
		if reduced != nil && reduced() {
			val.Jump(v)
			return
		}
		val.Animate(v, anim)
	})
	return val
}

// JumpOrAnimate 在已有 *ui.Animated 上执行尊重 instant 的目标更新：
// instant 为 true 时直接 Jump 立即到位，否则按 anim 推进。
func JumpOrAnimate(a *ui.Animated, target float32, anim ui.Animation, instant bool) {
	if a == nil {
		return
	}
	if instant {
		a.Jump(target)
		return
	}
	a.Animate(target, anim)
}
