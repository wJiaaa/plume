//go:build darwin && !ios

package screencap

import (
	"math"
	"testing"
)

func TestDarwinUnroundedMouseLocationNoPanic(t *testing.T) {
	// 验证 AppKit 只读未舍入鼠标坐标查询不 panic 且返回有限浮点值。
	x, y, ok := UnroundedMouseLocation()
	if ok && (math.IsNaN(x) || math.IsInf(x, 0) || math.IsNaN(y) || math.IsInf(y, 0)) {
		t.Fatalf("invalid unrounded mouse location: (%v, %v)", x, y)
	}
}

func TestElevateScreenOverlayAndConfigurePinWindowRejectZeroHandle(t *testing.T) {
	// 零原生句柄必须安全返回 false，不解引用 Objective-C 对象。
	if ElevateScreenOverlay(0) {
		t.Fatal("zero handle must return false for ElevateScreenOverlay")
	}
	if ConfigurePinWindow(0) {
		t.Fatal("zero handle must return false for ConfigurePinWindow")
	}
}
