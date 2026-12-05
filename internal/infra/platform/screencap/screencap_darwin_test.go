//go:build darwin && !ios

package screencap

import "testing"

func TestDarwinCoreGraphicsDisplaySizeNoPanic(t *testing.T) {
	// L3-14: 验证 CoreGraphics purego 符号加载与主屏逻辑点尺寸查询不 panic
	w, h := mainDisplayLogicalSize()
	if (w < 0) || (h < 0) {
		t.Fatalf("unexpected negative logical display size: %dx%d", w, h)
	}
}
