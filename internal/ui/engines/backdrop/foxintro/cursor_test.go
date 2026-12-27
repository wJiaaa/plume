// cursor_test.go 验证系统光标屏幕坐标减窗口实际原点到画布设备像素坐标的纯函数换算。
package foxintro

import (
	"math"
	"testing"
)

func TestScreenCursorToCanvas(t *testing.T) {
	cases := []struct {
		name      string
		cursorX   float64
		cursorY   float64
		winOrigin [2]float64
		scale     float64
		wantX     float64
		wantY     float64
	}{
		{
			name:      "菜单栏33pt_缩放1",
			cursorX:   600,
			cursorY:   433,
			winOrigin: [2]float64{0, 33},
			scale:     1.0,
			wantX:     600,
			wantY:     400,
		},
		{
			name:      "菜单栏33pt_缩放1.5",
			cursorX:   600,
			cursorY:   433,
			winOrigin: [2]float64{0, 33},
			scale:     1.5,
			wantX:     900,
			wantY:     600,
		},
		{
			name:      "菜单栏33pt_缩放2",
			cursorX:   750,
			cursorY:   640,
			winOrigin: [2]float64{0, 33},
			scale:     2.0,
			wantX:     1500,
			wantY:     1214,
		},
		{
			name:      "Dock常驻_窗口原点仍在菜单栏下沿_缩放2",
			cursorX:   1200,
			cursorY:   850,
			winOrigin: [2]float64{0, 33},
			scale:     2.0,
			wantX:     2400,
			wantY:     1634,
		},
		{
			name:      "副屏在左侧负坐标_缩放1",
			cursorX:   -1500,
			cursorY:   520,
			winOrigin: [2]float64{-1920, 25},
			scale:     1.0,
			wantX:     420,
			wantY:     495,
		},
		{
			name:      "副屏在左侧负坐标_缩放1.5",
			cursorX:   -1500,
			cursorY:   520,
			winOrigin: [2]float64{-1920, 25},
			scale:     1.5,
			wantX:     630,
			wantY:     742.5,
		},
		{
			name:      "副屏在左侧负坐标_缩放2",
			cursorX:   -1500,
			cursorY:   520,
			winOrigin: [2]float64{-1920, 25},
			scale:     2.0,
			wantX:     840,
			wantY:     990,
		},
		{
			name:      "副屏在上方负坐标_缩放1",
			cursorX:   800,
			cursorY:   -600,
			winOrigin: [2]float64{0, -1080},
			scale:     1.0,
			wantX:     800,
			wantY:     480,
		},
		{
			name:      "副屏在上方负坐标_缩放1.5",
			cursorX:   800,
			cursorY:   -600,
			winOrigin: [2]float64{0, -1080},
			scale:     1.5,
			wantX:     1200,
			wantY:     720,
		},
		{
			name:      "副屏在上方负坐标_缩放2",
			cursorX:   800,
			cursorY:   -600,
			winOrigin: [2]float64{0, -1080},
			scale:     2.0,
			wantX:     1600,
			wantY:     960,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotX, gotY := ScreenCursorToCanvas(tc.cursorX, tc.cursorY, tc.winOrigin[0], tc.winOrigin[1], tc.scale)
			if math.Abs(gotX-tc.wantX) > 1e-6 || math.Abs(gotY-tc.wantY) > 1e-6 {
				t.Fatalf("ScreenCursorToCanvas(%v,%v, origin=%v, scale=%v) = (%.4f,%.4f), want (%.4f,%.4f)",
					tc.cursorX, tc.cursorY, tc.winOrigin, tc.scale, gotX, gotY, tc.wantX, tc.wantY)
			}
		})
	}
}

func TestPlayerSetMouseScreenWithDockAndScales(t *testing.T) {
	scales := []float64{1.0, 1.5, 2.0}
	grounds := []float64{0, 76}
	for _, sc := range scales {
		for _, gnd := range grounds {
			p := NewPlayer(PlayerConfig{
				LogicalW: 1470,
				LogicalH: 923,
				GroundPt: gnd,
				Quality: QualityConfig{
					InitialScale: sc,
					ReducedScale: sc,
				},
			})
			p.SetMouseScreen(750, 640, 0, 33)
			wantX, wantY := ScreenCursorToCanvas(750, 640, 0, 33, sc)
			if math.Abs(p.Scene().mouseX-wantX) > 1e-6 || math.Abs(p.Scene().mouseY-wantY) > 1e-6 {
				t.Fatalf("scale=%.1f ground=%.0f: scene mouse=(%.2f,%.2f) want=(%.2f,%.2f)",
					sc, gnd, p.Scene().mouseX, p.Scene().mouseY, wantX, wantY)
			}
		}
	}
}
