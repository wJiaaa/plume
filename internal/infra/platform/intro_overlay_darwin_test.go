//go:build darwin && !ios

// intro_overlay_darwin_test.go 验证 macOS 顶部坐标系向 AppKit 底部坐标系的精确换算。
package platform

import "testing"

func TestTopLeftToAppKitFrame(t *testing.T) {
	// 主屏 1470x956，菜单栏高 33pt，浮层覆盖 [0, 33, 1470, 923] -> AppKit Y=0, H=923。
	got := topLeftToAppKitFrame(0, 33, 1470, 923, 956)
	if got.Origin.X != 0 || got.Origin.Y != 0 || got.Size.Width != 1470 || got.Size.Height != 923 {
		t.Fatalf("主屏换算异常: %+v", got)
	}

	// 右侧副屏 1920x1080（X=1470, Y=25, H=1055），主屏高 956 -> AppKit Y = 956 - 25 - 1055 = -124。
	sec := topLeftToAppKitFrame(1470, 25, 1920, 1055, 956)
	if sec.Origin.X != 1470 || sec.Origin.Y != -124 || sec.Size.Width != 1920 || sec.Size.Height != 1055 {
		t.Fatalf("副屏换算异常: %+v", sec)
	}
}
