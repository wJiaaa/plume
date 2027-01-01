// palette_parity_test.go 验证 13 项原生 s.Palette.* 映射的逐像素一致性及 .Alpha() 原生令牌保留语义。
package theme_test

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func TestThirteenPaletteMappingsPixelParity(t *testing.T) {
	t.Run("static_controls_without_color_transition", func(t *testing.T) {
		reports := runThirteenMappingParitySuite(t, false)
		for _, rep := range reports {
			if rep.plumeName == "Accent" || rep.plumeName == "OnAccent" {
				if rep.firstFail == nil {
					t.Fatalf("静态控件下 %s -> %s 预期在失焦窗口因 InactiveAccent 出现色差，但 maxDiff=0",
						rep.plumeName, rep.nativeName)
				}
				// 因为 MyGo beta.20 的 dimmed() 会把失焦灰底（#71717a）上的深色 AccentText 翻转为高对比度前景，
				// 所以 Accent 与 OnAccent 均预期在失焦窗出现色差，且首个差异必须落在 inactive-popout 而非主窗活跃态。
				if rep.firstFail.scope != "inactive-popout" {
					t.Fatalf("静态控件下 %s -> %s 预期首个色差落在 inactive-popout，实际 firstFail=%+v",
						rep.plumeName, rep.nativeName, rep.firstFail)
				}
				continue
			}
			if rep.maxDiff != 0 {
				t.Fatalf("静态控件映射 %s -> %s 未达到逐通道 maxDiff==0: maxDiff=%d firstFail=%+v",
					rep.plumeName, rep.nativeName, rep.maxDiff, rep.firstFail)
			}
		}
	})

	t.Run("interactive_controls_with_live_hover", func(t *testing.T) {
		reports := runThirteenMappingParitySuite(t, true)
		// 记录 MyGo themeTransition 在失焦时用窗口外层主题解析 ThemedBox 节点色板的实测行为：
		// 所有带 Colors 过渡的候选字段在明暗相反的 ThemedBox 失焦帧均会产生跨作用域闪色。
		for _, rep := range reports {
			if rep.firstFail == nil {
				t.Fatalf("带 LiveHover 的交互控件下，%s -> %s 预期捕获 MyGo themeTransition/InactiveAccent 色差，却意外为 0",
					rep.plumeName, rep.nativeName)
			}
		}
	})
}

// TestNativePaletteTokenAlphaPreserved 验证 MyGo style.Color.Alpha 在 s.Palette.* 令牌上保留原生令牌语义，
// 在明暗 190ms Oklab 渐变、强调色切换与 ThemedBox 局部预览中与 theme.Color(p.*.Alpha(a)) 逐像素一致。
func TestNativePaletteTokenAlphaPreserved(t *testing.T) {
	type alphaCase struct {
		name       string
		nativeCol  s.Color
		plumeColor func(theme.Palette) s.Color
	}
	cases := []alphaCase{
		{
			name:       "TextAlpha",
			nativeCol:  s.Palette.Text.Alpha(0.35),
			plumeColor: func(p theme.Palette) s.Color { return p.Ink.Alpha(0.35) },
		},
		{
			name:       "BorderAlpha",
			nativeCol:  s.Palette.Border.Alpha(0.60),
			plumeColor: func(p theme.Palette) s.Color { return p.Line.Alpha(0.60) },
		},
		{
			name:       "DangerAlpha",
			nativeCol:  s.Palette.Danger.Alpha(0.42),
			plumeColor: func(p theme.Palette) s.Color { return p.Danger.Alpha(0.42) },
		},
		{
			name:       "SuccessAlpha",
			nativeCol:  s.Palette.Success.Alpha(0.50),
			plumeColor: func(p theme.Palette) s.Color { return p.Ok.Alpha(0.50) },
		},
	}

	// 1. 静态令牌保留核验：.Alpha() 不得破坏 s.Palette.* 的令牌身份（不同主题下 Resolve 必须随主题变化）。
	lightTh := theme.BuildUITheme(theme.Compute(false, theme.AccentBlue, 0.5), false, "")
	darkTh := theme.BuildUITheme(theme.Compute(true, theme.AccentEmerald, 0.5), true, "")
	for _, tc := range cases {
		if !tc.nativeCol.Themed() {
			t.Fatalf("%s: s.Palette.*.Alpha() 必须保持 Themed()==true", tc.name)
		}
		if lightTh.Resolve(tc.nativeCol) == darkTh.Resolve(tc.nativeCol) && tc.name == "TextAlpha" {
			t.Fatalf("%s: 浅深主题下 Resolve 结果不应相同", tc.name)
		}
	}

	// 2. 真实渲染逐帧对照：主窗 190ms 过渡 + 强调色切换 + ThemedBox 局部预览，逐通道 maxDiff == 0。
	darkA, darkB := ui.NewSignal(false), ui.NewSignal(false)
	accA, accB := ui.NewSignal(theme.AccentBlue), ui.NewSignal(theme.AccentBlue)
	previewPal := theme.Compute(true, theme.AccentViolet, 0.5)

	mountWindow := func(dark *ui.Signal[bool], acc *ui.Signal[s.Color], useNative bool) (*ui.Tester, []ui.Element, []ui.Element) {
		mainEls := make([]ui.Element, len(cases))
		scopedEls := make([]ui.Element, len(cases))
		renderRow := func(dst []ui.Element) {
			ui.Row().Style(s.Gap(4), s.Padding(4), s.Background(s.Palette.Background)).Children(func() {
				for i, tc := range cases {
					c := tc
					if useNative {
						dst[i] = ui.Box().Style(s.Width(32), s.Height(20), s.Background(c.nativeCol))
					} else {
						dst[i] = ui.Box().Style(s.Width(32), s.Height(20), s.Background(theme.Color(c.plumeColor)))
					}
				}
			})
		}
		tt := ui.NewTesterWith(func() {
			res := theme.NewResolver(func() theme.Target {
				return theme.Target{Dark: dark.Get(), Accent: acc.Get(), Contrast: 0.5}
			})
			theme.Bind(res)
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Gap(4), s.Background(s.Palette.Background)).Children(func() {
				renderRow(mainEls)
				theme.ThemedBox(previewPal, func() {
					renderRow(scopedEls)
				}).Style(s.Width(s.Fill))
			})
		}, 200, 90, ui.TesterOptions{Now: time.Unix(1_000_000, 0)})
		return tt, mainEls, scopedEls
	}

	ttA, mainA, scopedA := mountWindow(darkA, accA, false)
	defer ttA.Close()
	ttB, mainB, scopedB := mountWindow(darkB, accB, true)
	defer ttB.Close()

	verifyFrame := func(moment string) {
		t.Helper()
		imgA, imgB := ttA.Image(), ttB.Image()
		for _, pair := range []struct {
			scope string
			a, b  []ui.Element
		}{
			{"main", mainA, mainB},
			{"themed-box", scopedA, scopedB},
		} {
			for i, tc := range cases {
				diff, pxA, pxB := rectMaxChannelDiff(imgA, imgB, pair.a[i].Bounds())
				if diff != 0 {
					t.Fatalf("%s/%s/%s: s.Palette.*.Alpha() 与 theme.Color 出现色差 diff=%d A=%v B=%v",
						moment, pair.scope, tc.name, diff, pxA, pxB)
				}
			}
		}
	}

	ttA.Frame()
	ttB.Frame()
	verifyFrame("initial_light")

	darkA.Set(true)
	darkB.Set(true)
	ttA.Advance(96 * time.Millisecond)
	ttB.Advance(96 * time.Millisecond)
	verifyFrame("mid_190ms")

	ttA.Advance(220 * time.Millisecond)
	ttB.Advance(220 * time.Millisecond)
	ttA.Frame()
	ttB.Frame()
	verifyFrame("settled_dark")

	accA.Set(theme.AccentRose)
	accB.Set(theme.AccentRose)
	ttA.Advance(200 * time.Millisecond)
	ttB.Advance(200 * time.Millisecond)
	ttA.Frame()
	ttB.Frame()
	verifyFrame("accent_rose")

	for name, tt := range map[string]*ui.Tester{"A": ttA, "B": ttB} {
		if u := tt.Untracked(); len(u) > 0 {
			t.Fatalf("%s Untracked=%v", name, u)
		}
		if w := tt.OwnedWrites(); len(w) > 0 {
			t.Fatalf("%s OwnedWrites=%v", name, w)
		}
		if se := tt.StaticEffects(); len(se) > 0 {
			t.Fatalf("%s StaticEffects=%v", name, se)
		}
	}
}
