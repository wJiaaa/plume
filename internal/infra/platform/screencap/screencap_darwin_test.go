//go:build darwin && !ios

package screencap

import (
	"image"
	"testing"
)

func TestDarwinCoreGraphicsDisplaySizeNoPanic(t *testing.T) {
	// L3-14: 验证 CoreGraphics purego 符号加载与主屏逻辑点尺寸查询不 panic
	w, h := mainDisplayLogicalSize()
	if (w < 0) || (h < 0) {
		t.Fatalf("unexpected negative logical display size: %dx%d", w, h)
	}
}

func TestDarwinCaptureResultLogicalDIPContract(t *testing.T) {
	// R2-L3-02: Retina 2x 下 Bounds 必须返回逻辑坐标 (0,0)-(1440,900)，Scale=2.0，
	// Windows 保持原始逻辑坐标不再提前乘 2 放大。
	img := image.NewNRGBA(image.Rect(0, 0, 2880, 1800))
	wins := []WindowRect{
		{ID: 7, Title: "Editor", Bounds: image.Rect(100, 50, 700, 550)},
	}
	res := buildDarwinCaptureResult(img, wins, 1440, 900)
	wantBounds := image.Rect(0, 0, 1440, 900)
	if res.Bounds != wantBounds {
		t.Fatalf("darwin CaptureResult.Bounds = %v, want logical %v", res.Bounds, wantBounds)
	}
	if res.Scale != 2.0 {
		t.Fatalf("darwin CaptureResult.Scale = %v, want 2.0", res.Scale)
	}
	if len(res.Windows) != 1 || res.Windows[0].Bounds != wins[0].Bounds {
		t.Fatalf("darwin CaptureResult.Windows must stay logical: got %+v want %+v", res.Windows, wins)
	}

	// logW/logH <= 0 时安全回落像素边界与 1.0 缩放比
	fallback := buildDarwinCaptureResult(img, wins, 0, 0)
	if fallback.Bounds != img.Bounds() || fallback.Scale != 1.0 {
		t.Fatalf("fallback bounds/scale mismatch: bounds=%v scale=%v", fallback.Bounds, fallback.Scale)
	}
}
