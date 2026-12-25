// display_snapshot_test.go 验证跨平台纯 Go 半开区间选屏、双屏接缝亚像素（1439.75）精度与贴边光标钳制。
package screencap

import (
	"image"
	"testing"
)

func TestDisplaySelectionAcrossSyntheticDesktop(t *testing.T) {
	displays := []DisplayDesc{
		{ID: 101, Bounds: image.Rect(0, 0, 1440, 900), ScaleFactor: 2, Primary: true},
		{ID: 102, Bounds: image.Rect(-1920, -180, 0, 900), ScaleFactor: 1},
		{ID: 103, Bounds: image.Rect(1440, 100, 3360, 1180), ScaleFactor: 2},
		{ID: 104, Bounds: image.Rect(100, -1080, 2020, 0), ScaleFactor: 1},
		{ID: 105, Bounds: image.Rect(100, 1180, 2020, 2260), ScaleFactor: 1},
	}
	for _, display := range displays {
		points := []image.Point{
			display.Bounds.Min,
			display.Bounds.Min.Add(image.Pt(40, 40)),
			display.Bounds.Max.Sub(image.Pt(1, 1)),
		}
		for _, point := range points {
			selected, ok := ResolveDisplayAt(displays, point)
			if !ok || selected.DisplayID != display.ID || selected.Bounds != display.Bounds {
				t.Fatalf("显示器命中错误：pointer=%v selected=%+v ok=%v want=%+v", point, selected, ok, display)
			}
		}
	}
	if _, ok := ResolveDisplayAt(displays, image.Pt(20, 1100)); ok {
		t.Fatal("显示器间隙不得回落最近显示器，应明确返回 false")
	}
}

func TestAppKitMouseSubpixelSeamAndEdgeClamping(t *testing.T) {
	const primaryH = 900.0
	displays := []DisplayDesc{
		{ID: 101, Bounds: image.Rect(0, 0, 1440, 900), ScaleFactor: 2, Primary: true},
		{ID: 102, Bounds: image.Rect(-1920, -180, 0, 900), ScaleFactor: 1},
		{ID: 103, Bounds: image.Rect(1440, 100, 3360, 1180), ScaleFactor: 2},
		{ID: 104, Bounds: image.Rect(100, -1080, 2020, 0), ScaleFactor: 1},
		{ID: 105, Bounds: image.Rect(100, 1180, 2020, 2260), ScaleFactor: 1},
	}
	cases := []struct {
		name       string
		mouseX     float64
		mouseY     float64
		wantID     int64
		wantCursor image.Point
	}{
		{
			name:       "双屏接缝亚像素1439.75留在左主屏不误判右屏",
			mouseX:     1439.75,
			mouseY:     400.25,
			wantID:     101,
			wantCursor: image.Pt(1439, 499),
		},
		{
			name:       "双屏接缝整点1440.0准确落入右屏",
			mouseX:     1440.0,
			mouseY:     400.25,
			wantID:     103,
			wantCursor: image.Pt(1440, 499),
		},
		{
			name:       "负坐标接缝亚像素-0.25留在左侧副屏",
			mouseX:     -0.25,
			mouseY:     450.0,
			wantID:     102,
			wantCursor: image.Pt(-1, 450),
		},
		{
			name:       "垂直接缝亚像素900.25留在上方副屏",
			mouseX:     720.25,
			mouseY:     900.25,
			wantID:     104,
			wantCursor: image.Pt(720, -1),
		},
		{name: "主屏最底边Dock边缘", mouseX: 720, mouseY: 0, wantID: 101, wantCursor: image.Pt(720, 899)},
		{name: "主屏与上方副屏接缝优先主屏", mouseX: 720, mouseY: 900, wantID: 101, wantCursor: image.Pt(720, 0)},
		{name: "上方副屏悬空底边", mouseX: 1600, mouseY: 900, wantID: 104, wantCursor: image.Pt(1600, -1)},
		{name: "上方副屏顶边", mouseX: 500, mouseY: 1980, wantID: 104, wantCursor: image.Pt(500, -1080)},
		{name: "左侧副屏底边", mouseX: -500, mouseY: 0, wantID: 102, wantCursor: image.Pt(-500, 899)},
		{name: "右侧副屏右下角", mouseX: 3360, mouseY: -280, wantID: 103, wantCursor: image.Pt(3359, 1179)},
		{name: "下方副屏最底边", mouseX: 800, mouseY: -1360, wantID: 105, wantCursor: image.Pt(800, 2259)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pointer := AppKitMouseToTopLeft(tc.mouseX, tc.mouseY, primaryH)
			got, ok := ResolveDisplayAt(displays, pointer)
			if !ok {
				t.Fatalf("ResolveDisplayAt(%v) failed for mouse=(%v,%v)", pointer, tc.mouseX, tc.mouseY)
			}
			if got.DisplayID != tc.wantID || got.Cursor != tc.wantCursor {
				t.Fatalf("got id=%d cursor=%v, want id=%d cursor=%v", got.DisplayID, got.Cursor, tc.wantID, tc.wantCursor)
			}
			if !got.Cursor.In(got.Bounds) {
				t.Fatalf("clamped cursor %v must be strictly inside bounds %v", got.Cursor, got.Bounds)
			}
		})
	}
	gapPtr := AppKitMouseToTopLeft(20, -200, primaryH)
	if _, ok := ResolveDisplayAt(displays, gapPtr); ok {
		t.Fatal("多屏间隙处应返回 false")
	}
}
