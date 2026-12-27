//go:build !darwin || ios

// overlay_other.go 为非 macOS 桌面平台提供截屏覆盖窗与钉图窗样式调整的空实现。
package screencap

// ElevateScreenOverlay 在非 macOS 平台上由底层窗口选项直接覆盖全屏，无需额外原生调整。
func ElevateScreenOverlay(uintptr) bool { return false }

// ConfigurePinWindow 在非 macOS 平台上无需额外移除系统标题栏圆角。
func ConfigurePinWindow(uintptr) bool { return false }
