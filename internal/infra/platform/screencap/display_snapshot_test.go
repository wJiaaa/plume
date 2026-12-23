//go:build darwin && !ios

// display_snapshot_test.go 验证 macOS 多屏指针选屏、接缝优先级与贴边光标钳制。
package screencap

import (
	"image"
	"testing"
)

func TestDarwinDisplaySelectionAcrossSyntheticDesktop(t *testing.T) {
	displays := []darwinDisplay{
		{id: 101, bounds: image.Rect(0, 0, 1440, 900)},
		{id: 102, bounds: image.Rect(-1920, -180, 0, 900)},
		{id: 103, bounds: image.Rect(1440, 100, 3360, 1180)},
		{id: 104, bounds: image.Rect(100, -1080, 2020, 0)},
		{id: 105, bounds: image.Rect(100, 1180, 2020, 2260)},
	}
	for _, display := range displays {
		points := []image.Point{display.bounds.Min, display.bounds.Min.Add(image.Pt(40, 40)), display.bounds.Max.Sub(image.Pt(1, 1))}
		for _, point := range points {
			selected, err := selectDarwinDisplay(displays, point)
			if err != nil || selected.id != display.id || selected.bounds != display.bounds {
				t.Fatalf("显示器命中错误：pointer=%v selected=%+v err=%v want=%+v", point, selected, err, display)
			}
		}
	}
	if _, err := selectDarwinDisplay(displays, image.Pt(20, 1100)); err == nil {
		t.Fatal("显示器间隙应明确报告无法定位")
	}
}

func TestDarwinAppKitMouseEdgeClampingAcrossMultiDisplay(t *testing.T) {
	const primaryH = 900.0
	displays := []darwinDisplay{
		{id: 101, bounds: image.Rect(0, 0, 1440, 900)},
		{id: 102, bounds: image.Rect(-1920, -180, 0, 900)},
		{id: 103, bounds: image.Rect(1440, 100, 3360, 1180)},
		{id: 104, bounds: image.Rect(100, -1080, 2020, 0)},
		{id: 105, bounds: image.Rect(100, 1180, 2020, 2260)},
	}
	cases := []struct {
		name       string
		mouse      cgPoint
		wantID     uint32
		wantCursor image.Point
	}{
		{name: "主屏最底边Dock边缘", mouse: cgPoint{X: 720, Y: 0}, wantID: 101, wantCursor: image.Pt(720, 899)},
		{name: "主屏与上方副屏接缝优先主屏", mouse: cgPoint{X: 720, Y: 900}, wantID: 101, wantCursor: image.Pt(720, 0)},
		{name: "上方副屏悬空底边", mouse: cgPoint{X: 1600, Y: 900}, wantID: 104, wantCursor: image.Pt(1600, -1)},
		{name: "上方副屏顶边", mouse: cgPoint{X: 500, Y: 1980}, wantID: 104, wantCursor: image.Pt(500, -1080)},
		{name: "左侧副屏底边", mouse: cgPoint{X: -500, Y: 0}, wantID: 102, wantCursor: image.Pt(-500, 899)},
		{name: "右侧副屏右下角", mouse: cgPoint{X: 3360, Y: -280}, wantID: 103, wantCursor: image.Pt(3359, 1179)},
		{name: "下方副屏最底边", mouse: cgPoint{X: 800, Y: -1360}, wantID: 105, wantCursor: image.Pt(800, 2259)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := resolveDarwinDisplayAt(displays, tc.mouse, primaryH)
			if err != nil {
				t.Fatalf("resolveDarwinDisplayAt(%+v) failed: %v", tc.mouse, err)
			}
			if got.id != tc.wantID || got.cursor != tc.wantCursor {
				t.Fatalf("got id=%d cursor=%v, want id=%d cursor=%v", got.id, got.cursor, tc.wantID, tc.wantCursor)
			}
			if !got.cursor.In(got.bounds) {
				t.Fatalf("clamped cursor %v must be strictly inside bounds %v", got.cursor, got.bounds)
			}
		})
	}
	if _, err := resolveDarwinDisplayAt(displays, cgPoint{X: 20, Y: -200}, primaryH); err == nil {
		t.Fatal("多屏间隙处仍应返回错误")
	}
}
