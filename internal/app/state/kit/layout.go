// layout.go 定义桌面窗口壳层几何常量、平台快捷键文案与色板/毛玻璃快捷入口。
package kit

import (
	"runtime"

	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

// DrawFrostedSurface 委托给 internal/ui/tokens/theme 的统一毛玻璃着色器实现。
func DrawFrostedSurface(painter *ui.Painter, r ui.Rect, blur float32, tint, fallback ui.Color, radius float32) {
	theme.DrawFrostedSurface(painter, r, blur, tint, fallback, radius)
}

// DrawFrostedSurfaceOpacity 以固定模糊半径配合整层不透明度绘制毛玻璃遮罩。
func DrawFrostedSurfaceOpacity(painter *ui.Painter, r ui.Rect, blur float32, tint, fallback ui.Color, radius, opacity float32) {
	theme.DrawFrostedSurfaceOpacity(painter, r, blur, tint, fallback, radius, opacity)
}

// ShortcutLabel 按平台生成快捷键文案：macOS 用 ⌘，Windows/Linux 用 Ctrl+。
func ShortcutLabel(key string) string {
	if runtime.GOOS == "darwin" {
		return "⌘" + key
	}
	return "Ctrl+" + key
}

// CtrlShortcutLabel 按平台生成 Control 快捷键文案：macOS 用 ⌃，Windows/Linux 用 Ctrl+。
func CtrlShortcutLabel(key string) string {
	if runtime.GOOS == "darwin" {
		return "⌃" + key
	}
	return "Ctrl+" + key
}

// ShortcutKeycaps 按平台返回按钮内联键帽文本切片；show 为 false 时返回 nil。
func ShortcutKeycaps(show bool, kind string) []string {
	if !show {
		return nil
	}
	mac := runtime.GOOS == "darwin"
	switch kind {
	case "esc":
		return []string{"Esc"}
	case "enter":
		if mac {
			return []string{"↩\uFE0E"}
		}
		return []string{"Enter"}
	case "cmd-enter":
		if mac {
			return []string{"⌘", "↩\uFE0E"}
		}
		return []string{"Ctrl+Enter"}
	case "shift-cmd-enter":
		if mac {
			return []string{"⇧", "⌘", "↩\uFE0E"}
		}
		return []string{"Ctrl+Shift+Enter"}
	default:
		return nil
	}
}

// 窗口壳层几何参数。
const (
	// RailWidth 保留历史布局常量并置 0（左侧 48px 竖直图标活动栏已移除）。
	RailWidth           float32 = 0
	SidebarDefaultWidth float32 = 248
	SidebarMinWidth     float32 = 240
	SidebarMaxWidth     float32 = 420
	PanelDefaultWidth   float32 = 420
	PanelMinWidth       float32 = 300
	PanelToggleRoom     float32 = 42
	ContentMinWidth     float32 = 420
	CompactWindowWidth  float32 = 760
	MainToolbarHeight   float32 = 40
	NativeHeaderHeight  float32 = 32
	CardInset           float32 = theme.CardInset
	ContentMaxWidth     float32 = 864
	ContentWideMaxWidth float32 = 1120
	WelcomeMaxWidth     float32 = 720
)

const (
	CornerRadius               = theme.CornerRadius
	ThemeTransitionDuration    = theme.DarkDuration
	ThemeAccentDuration        = theme.AccentDuration
	ThemeContrastDuration      = theme.ContrastDuration
	ThemeTransitionSnapEpsilon = theme.SnapEpsilon
)

var (
	PlumePalette                          = theme.Compute
	PlumePaletteWithColors                = theme.ComputeWithColors
	LerpFloat32                           = theme.Lerp
	QuantizedDarkMix                      = theme.QuantizedDarkMix
	MixPalette                            = theme.Mix
	AnimatedPlumePalette                  = theme.Resolve
	AnimatedPlumePaletteWithSkin          = theme.ResolveWithSkin
	AnimatedPlumePaletteWithSkinAndColors = theme.ResolveWithSkinAndColors
)
