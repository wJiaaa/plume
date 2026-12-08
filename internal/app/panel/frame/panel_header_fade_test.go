// panel_header_fade_test.go 像素级验证 UI-16：毛玻璃或异色顶栏中面板标签横向滚动边缘使用真 Alpha 遮罩，绝不叠加纯白切块。
package frame

import (
	"image/color"
	"math"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/session"
)

func TestUI16PanelHeaderTabsUseTrueAlphaFadeWithoutWhitePatch(t *testing.T) {
	cases := []struct {
		name      string
		dark      bool
		backdrop  s.Color
		wantRGB   color.RGBA
		tolerance float64
	}{
		{
			name:      "light_vibrant_tinted_backdrop",
			dark:      false,
			backdrop:  s.RGB(186, 198, 212), // 模拟浅色动态毛玻璃透出的冷蓝灰背景（旧版实色白补丁会盖成 RGB~255）
			wantRGB:   color.RGBA{R: 186, G: 198, B: 212, A: 255},
			tolerance: 6,
		},
		{
			name:      "dark_vibrant_tinted_backdrop",
			dark:      true,
			backdrop:  s.RGB(42, 52, 68), // 模拟深色动态毛玻璃透出的深蓝灰背景
			wantRGB:   color.RGBA{R: 42, G: 52, B: 68, A: 255},
			tolerance: 6,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a := &state.App{
				CurrentID: "sess-ui16-fade",
				Prefs:     state.Preferences{PanelWidth: 340},
				Sessions:  []session.Summary{{ID: "sess-ui16-fade", Title: "UI-16 顶栏羽化"}},
				Panels: state.PanelHostState{
					PanelOpen:        true,
					ActivePanelTabID: 3,
					NextPanelTabID:   5,
					PanelTabs: []*state.PanelTab{
						{Id: 1, Kind: state.PanelPreview, Preview: &state.PreviewPanelState{Path: "/tmp/chapter01_overview.md"}},
						{Id: 2, Kind: state.PanelPreview, Preview: &state.PreviewPanelState{Path: "/tmp/chapter02_market_analysis.md"}},
						{Id: 3, Kind: state.PanelPreview, Preview: &state.PreviewPanelState{Path: "/tmp/chapter03_architecture.md"}},
						{Id: 4, Kind: state.PanelFiles},
						{Id: 5, Kind: state.PanelGit},
					},
				},
			}
			h := &Host{SyncCurrentSessionPanelPersistence: func() {}, PopoutPanelTab: func(int) {}}
			p := kit.PlumePalette(tc.dark, state.AccentPresets[0].Color, 0.5)
			p.Reduced = true

			tester := ui.NewTester(func() {
				ui.Row().Style(s.Width(s.Fill), s.Height(36), s.Background(tc.backdrop)).Children(func() {
					ui.Box().Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill))
					BuildPanelTopRowLive(a, h, p, PanelTopRowLiveLayout{
						PanelW:        func() float32 { return 340 },
						PanelProgress: func() float32 { return 1 },
						MaxProgress:   func() float32 { return 0 },
						LeftPad:       func() float32 { return 10 },
						RightPad:      func() float32 { return 42 },
						Compact:       func() bool { return false },
					})
				})
			}, 900, 64)
			tester.SetLocale("zh-Hans")
			tester.SetDark(tc.dark)
			tester.Frame()
			tester.Frame()

			scrollSt := kit.EnsureScroll(&a.Panels.PanelTabScroll)
			maxX := ui.Untrack(scrollSt.MaxX)
			if maxX <= 20 {
				t.Fatalf("多标签应产生足够横向溢出（maxX>20），实际 maxX=%.1f", maxX)
			}
			// 滚动到中段，使左右两端同时处于羽化态。
			scrollSt.ScrollTo(maxX/2, 0)
			for range 6 {
				tester.Advance(16 * time.Millisecond)
				tester.Frame()
			}

			tabListRect, ok := tester.Find("面板标签页")
			if !ok {
				// 按角色定位 TabList 容器
				for _, acc := range tester.AccessAll() {
					if acc.Role == ui.RoleTabList && acc.Bounds.W > 40 {
						tabListRect = acc.Bounds
						ok = true
						break
					}
				}
			}
			if !ok {
				t.Fatalf("未定位到右侧面板标签滚动条 RoleTabList")
			}

			img := tester.Image()
			midY := int(tabListRect.Y + tabListRect.H/2)
			checkEdgePixel := func(side string, x int) {
				t.Helper()
				if x < img.Bounds().Min.X || x >= img.Bounds().Max.X || midY < img.Bounds().Min.Y || midY >= img.Bounds().Max.Y {
					t.Fatalf("%s 采样点 (%d,%d) 越界 %+v", side, x, midY, img.Bounds())
				}
				got := color.RGBAModel.Convert(img.At(x, midY)).(color.RGBA)
				dr := math.Abs(float64(got.R) - float64(tc.wantRGB.R))
				dg := math.Abs(float64(got.G) - float64(tc.wantRGB.G))
				db := math.Abs(float64(got.B) - float64(tc.wantRGB.B))
				if dr > tc.tolerance || dg > tc.tolerance || db > tc.tolerance {
					t.Fatalf("%s 边缘像素应通过真 Alpha 完全透出毛玻璃底色 %+v，实际=%+v（疑似残留实色补丁切块）", side, tc.wantRGB, got)
				}
			}
			checkEdgePixel("left", int(math.Floor(float64(tabListRect.X)))+1)
			checkEdgePixel("right", int(math.Ceil(float64(tabListRect.X+tabListRect.W)))-2)
		})
	}
}
