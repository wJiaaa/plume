//go:build !darwin || ios

// intro_overlay_other.go 为非 macOS 桌面平台提供开场浮层原生样式调整的空实现。
package platform

// ConfigureBorderlessOverlayWindow 在非 macOS 平台上无需额外移除系统标题栏样式，直接按参数有效性返回 false。
func ConfigureBorderlessOverlayWindow(handle uintptr, _, _, w, h int) bool {
	if handle == 0 || w <= 0 || h <= 0 {
		return false
	}
	return false
}

// ResolveConstrainedWindowRect 在非 macOS 平台上无需台前调度框约束预测，直接返回 false。
func ResolveConstrainedWindowRect(_ uintptr) (x, y, w, h int, ok bool) {
	return 0, 0, 0, 0, false
}

// QueryWindowTrafficLights 在非 macOS 平台上无 macOS 交通灯按钮，直接返回 false。
func QueryWindowTrafficLights(_ uintptr) (TrafficLightsGeometry, bool) {
	return TrafficLightsGeometry{}, false
}

// SetWindowOriginUnconstrained 在非 macOS 平台上无需绕过 AppKit 台前调度约束，直接返回 false。
func SetWindowOriginUnconstrained(_ uintptr, _, _ int) bool {
	return false
}
