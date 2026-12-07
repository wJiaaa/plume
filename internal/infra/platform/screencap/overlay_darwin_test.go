//go:build darwin && !ios

package screencap

import "testing"

func TestElevateScreenOverlayAndConfigurePinWindowSafeWithoutNSApp(t *testing.T) {
	// 无头单测进程未启动 NSApplication 时，NSApp 符号值为 0，必须安全返回 false 且不拉起 AppKit 实例。
	if ElevateScreenOverlay("") {
		t.Fatal("empty title must return false")
	}
	if ElevateScreenOverlay("Plume Screen Capture") {
		t.Fatal("expected false when NSApp is not initialized in headless tests")
	}
	if ConfigurePinWindow("Plume Pin") {
		t.Fatal("expected false when NSApp is not initialized in headless tests")
	}
}
