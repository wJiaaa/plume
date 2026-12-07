//go:build !darwin || ios

// scroll_phase_other.go 为非 macOS 桌面平台提供滚轮手势监听器的空实现。
package platform

// InstallMacScrollPhaseMonitor 在非 macOS 平台上为空操作，由物理层回退至 MyGo Precise 判定。
func InstallMacScrollPhaseMonitor() func() {
	return func() {}
}
