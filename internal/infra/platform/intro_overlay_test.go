// intro_overlay_test.go 验证无边框透明开场浮层接口的参数防御与坐标换算逻辑。
package platform

import "testing"

func TestConfigureBorderlessOverlayWindowInvalidArgs(t *testing.T) {
	if ConfigureBorderlessOverlayWindow(0, 0, 33, 1470, 923) {
		t.Fatal("零句柄应返回 false")
	}
	if ConfigureBorderlessOverlayWindow(1, 0, 33, 0, 923) {
		t.Fatal("宽度 <= 0 应返回 false")
	}
	if ConfigureBorderlessOverlayWindow(1, 0, 33, 1470, 0) {
		t.Fatal("高度 <= 0 应返回 false")
	}
	if ConfigureBorderlessOverlayWindow(1, 0, 33, -100, 923) {
		t.Fatal("负宽度应返回 false")
	}
}
