// panel_header_fade_test.go 像素级验证 UI-16 与 #005：
// 1) macOS 动态毛玻璃顶栏中零 Element.Mask、零纯白实色补丁切块，完整透出毛玻璃底色；
// 2) 不透明实底顶栏（非毛玻璃 p.WindowBg / 卡内顶栏 p.Shell）使用纯 GPU HorizontalEdgeFade 左右渐隐条。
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
		vibrancy  bool
		backdrop  s.Color
		wantRGB   color.RGBA
		tolerance float64
	}{
		{
			name:      "light_vibrant_tinted_backdrop",
			dark:      false,
			vibrancy:  true,
			backdrop:  s.RGB(186, 198, 212), // 模拟浅色动态毛玻璃透出的冷蓝灰背景（不得被实色白补丁盖白）
			wantRGB:   color.RGBA{R: 186, G: 198, B: 212, A: 255},
			tolerance: 6,
		},
		{
			name:      "dark_vibrant_tinted_backdrop",
			dark:      true,
			vibrancy:  true,
			backdrop:  s.RGB(42, 52, 68), // 模拟深色动态毛玻璃透出的深蓝灰背景
			wantRGB:   color.RGBA{R: 42, G: 52, B: 68, A: 255},
			tolerance: 6,
		},
		{
			name:      "light_opaque_gpu_edge_fade",
			dark:      false,
			vibrancy:  false,
			backdrop:  kit.PlumePalette(false, state.AccentPresets[0].Color, 0.5).WindowBg,
			tolerance: 4,
		},
		{
			name:      "dark_opaque_gpu_edge_fade",
			dark:      true,
			vibrancy:  false,
			backdrop:  kit.PlumePalette(true, state.AccentPresets[0].Color, 0.5).WindowBg,
			tolerance: 4,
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
			want := tc.wantRGB
			if !tc.vibrancy {
				want = color.RGBA{R: p.WindowBg.R, G: p.WindowBg.G, B: p.WindowBg.B, A: 255}
			}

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
			tester.SetVibrancy(tc.vibrancy)
			tester.Frame()
			tester.Frame()

			scrollSt := kit.EnsureScroll(&a.Panels.PanelTabScroll)
			maxX := ui.Untrack(scrollSt.MaxX)
			if maxX <= 20 {
				t.Fatalf("多标签应产生足够横向溢出（maxX>20），实际 maxX=%.1f", maxX)
			}
			scrollSt.ScrollTo(maxX/2, 0)
			for range 6 {
				tester.Advance(16 * time.Millisecond)
				tester.Frame()
			}

			tabListRect, ok := tester.Find("面板标签页")
			if !ok {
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
			sampleY := int(tabListRect.Y + tabListRect.H/2)
			if tc.vibrancy {
				sampleY = int(tabListRect.Y) + 1
			}
			checkEdgePixel := func(side string, x int) {
				t.Helper()
				if x < img.Bounds().Min.X || x >= img.Bounds().Max.X || sampleY < img.Bounds().Min.Y || sampleY >= img.Bounds().Max.Y {
					t.Fatalf("%s 采样点 (%d,%d) 越界 %+v", side, x, sampleY, img.Bounds())
				}
				got := color.RGBAModel.Convert(img.At(x, sampleY)).(color.RGBA)
				if tc.vibrancy {
					// 毛玻璃态零实色补丁：边缘要么直接透出毛玻璃冷蓝/深蓝底色，要么仅透出半透明选中芯片叠色（B 仍显著高于 R，绝不被纯白/中性灰 p.Shell/p.WindowBg 盖死）。
					if int(got.B)-int(got.R) < 12 {
						t.Fatalf("%s 边缘像素失去毛玻璃冷蓝底色（疑似被中性白/灰补丁覆盖）：got=%+v backdrop=%+v", side, got, want)
					}
					if !tc.dark && got.R >= 230 && got.G >= 230 && got.B >= 230 {
						t.Fatalf("%s 浅色毛玻璃边缘出现纯白补丁切块：got=%+v", side, got)
					}
					if tc.dark && got.R <= 28 && got.G <= 28 && got.B <= 28 {
						t.Fatalf("%s 深色毛玻璃边缘出现实黑补丁切块：got=%+v", side, got)
					}
					return
				}
				dr := math.Abs(float64(got.R) - float64(want.R))
				dg := math.Abs(float64(got.G) - float64(want.G))
				db := math.Abs(float64(got.B) - float64(want.B))
				if dr > tc.tolerance || dg > tc.tolerance || db > tc.tolerance {
					t.Fatalf("%s 不透明顶栏纯 GPU 边缘渐隐未平滑融合底色：want=%+v got=%+v", side, want, got)
				}
			}
			checkEdgePixel("left", int(math.Floor(float64(tabListRect.X)))+1)
			checkEdgePixel("right", int(math.Ceil(float64(tabListRect.X+tabListRect.W)))-2)
		})
	}
}
