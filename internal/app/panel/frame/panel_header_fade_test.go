// panel_header_fade_test.go 像素级验证 UI-16、#005 与 #014：
// 1) 浅/深双主题 × 毛玻璃开/关（4 组合）下，右侧面板顶栏横向溢出标签条均经纯 GPU 真 Alpha EdgeFade 平滑羽化左右边缘（零 Element.Mask）；
// 2) 毛玻璃态（VibrancyHUD）在冷蓝/深蓝动态底上零纯白/实黑硬块补丁，且最左/最右边缘墨迹平滑衰减至底层毛玻璃（杜绝硬切半截字）；
// 3) 边缘渐隐不阻断标签点击与悬停，滚到两端时对应侧渐隐自动收起，零信号泄漏。
package frame

import (
	"encoding/json"
	"image"
	"image/color"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/prefs"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func maxBandColorDiff(img *image.RGBA, x0, y0, x1, y1 int, ref color.RGBA) float64 {
	b := img.Bounds()
	x0, y0 = max(b.Min.X, x0), max(b.Min.Y, y0)
	x1, y1 = min(b.Max.X, x1), min(b.Max.Y, y1)
	var peak float64
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			c := img.RGBAAt(x, y)
			d := max(math.Abs(float64(c.R)-float64(ref.R)), max(math.Abs(float64(c.G)-float64(ref.G)), math.Abs(float64(c.B)-float64(ref.B))))
			if d > peak {
				peak = d
			}
		}
	}
	return peak
}

func makePreviewBlob(t *testing.T, dir, name string) json.RawMessage {
	t.Helper()
	fp := filepath.Join(dir, name)
	if err := os.WriteFile(fp, []byte("# "+name+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(struct {
		FilePath string `json:"filePath"`
	}{FilePath: fp})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestPanelHeaderTabsUseTrueAlphaFadeWithoutWhitePatch(t *testing.T) {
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
			tolerance: 10,
		},
		{
			name:      "dark_vibrant_tinted_backdrop",
			dark:      true,
			vibrancy:  true,
			backdrop:  s.RGB(42, 52, 68), // 模拟深色动态毛玻璃透出的深蓝灰背景
			wantRGB:   color.RGBA{R: 42, G: 52, B: 68, A: 255},
			tolerance: 10,
		},
		{
			name:      "light_opaque_gpu_edge_fade",
			dark:      false,
			vibrancy:  false,
			backdrop:  theme.Compute(false, prefs.AccentPresets[0].Color, 0.5).WindowBg,
			tolerance: 10,
		},
		{
			name:      "dark_opaque_gpu_edge_fade",
			dark:      true,
			vibrancy:  false,
			backdrop:  theme.Compute(true, prefs.AccentPresets[0].Color, 0.5).WindowBg,
			tolerance: 10,
		},
	}

	tmpDir := t.TempDir()
	blob1 := makePreviewBlob(t, tmpDir, "chapter01_overview_long_title.md")
	blob2 := makePreviewBlob(t, tmpDir, "chapter02_market_analysis_long.md")
	blob3 := makePreviewBlob(t, tmpDir, "chapter03_architecture_notes.md")
	blob4 := makePreviewBlob(t, tmpDir, "chapter04_implementation_plan.md")

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a := &state.App{
				DataDir:   t.TempDir(),
				CurrentID: "sess-ui16-fade",
				Prefs:     prefs.NewStore(prefs.Preferences{PanelWidth: 340}),
				Sessions:  []session.Summary{{ID: "sess-ui16-fade", Title: "UI-16 顶栏羽化"}},
			}
			h := &Host{PopoutPanelTab: func(int) {}}
			ctrl := NewController(a, h)
			ref1, ok := ctrl.Open(OpenRequest{Kind: statewf.PanelPreview, RestoreVersion: statewf.PanelRestoreVersionV1, InitialBlob: blob1, OpenPanel: true})
			if !ok {
				t.Fatal("打开预览标签 1 失败")
			}
			_, _ = ctrl.Open(OpenRequest{Kind: statewf.PanelPreview, RestoreVersion: statewf.PanelRestoreVersionV1, InitialBlob: blob2, OpenPanel: true})
			ref3, _ := ctrl.Open(OpenRequest{Kind: statewf.PanelPreview, RestoreVersion: statewf.PanelRestoreVersionV1, InitialBlob: blob3, OpenPanel: true})
			_, _ = ctrl.Open(OpenRequest{Kind: statewf.PanelPreview, RestoreVersion: statewf.PanelRestoreVersionV1, InitialBlob: blob4, OpenPanel: true})
			_, _ = ctrl.Open(OpenRequest{Kind: statewf.PanelFiles, OpenPanel: true})
			_, _ = ctrl.Open(OpenRequest{Kind: statewf.PanelGit, OpenPanel: true})
			ctrl.Select(ref3.ID)

			p := theme.Compute(tc.dark, prefs.AccentPresets[0].Color, 0.5)
			p.Reduced = true
			want := tc.wantRGB
			if !tc.vibrancy {
				want = color.RGBA{R: p.WindowBg.R, G: p.WindowBg.G, B: p.WindowBg.B, A: 255}
			}

			tester := ui.NewTester(func() {
				ui.Row().Style(s.Width(s.Fill), s.Height(36), s.Background(tc.backdrop)).Children(func() {
					ui.Box().Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill))
					BuildPanelTopRowLive(h, PanelTopRowLiveLayout{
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

			scrollSt := ctrl.TabScroll()
			maxX := ui.Untrack(scrollSt.MaxX)
			if maxX <= 40 {
				t.Fatalf("多标签应产生足够横向溢出（maxX>40），实际 maxX=%.1f", maxX)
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

			// 寻找能同时覆盖文字/芯片横跨左右边界的中段滚动位，验证两侧真 Alpha 羽化而非硬切半截字。
			scrollSt.ScrollTo(maxX*0.42, 0)
			for range 6 {
				tester.Advance(16 * time.Millisecond)
				tester.Frame()
			}

			img := tester.Image()
			leftX := int(math.Floor(float64(tabListRect.X)))
			rightX := int(math.Ceil(float64(tabListRect.X + tabListRect.W)))
			topY := int(math.Floor(float64(tabListRect.Y)))
			botY := int(math.Ceil(float64(tabListRect.Y + tabListRect.H)))

			// 1. 中段安全区必须存在清晰可见的标签文字/芯片对比度。
			centerInk := maxBandColorDiff(img, leftX+int(panelTabFadeWidth)+4, topY+2, rightX-int(panelTabFadeWidth)-4, botY-2, want)
			if centerInk < 40 {
				t.Fatalf("标签条中段安全区前景对比度异常偏低: centerInk=%.1f rect=%+v", centerInk, tabListRect)
			}

			// 2. 紧贴左右裁切边界 2px 内（含文字中线全高）必须经真 Alpha 平滑消融至真实底色（零硬切半截字、零白/黑补丁色块）。
			leftEdgePeak := maxBandColorDiff(img, leftX, topY+2, leftX+2, botY-2, want)
			rightEdgePeak := maxBandColorDiff(img, rightX-2, topY+2, rightX, botY-2, want)
			if leftEdgePeak > tc.tolerance || leftEdgePeak >= centerInk*0.35 {
				t.Fatalf("左缘 2px 存在硬切残留或白/黑补丁色差: leftEdgePeak=%.1f centerInk=%.1f want=%+v", leftEdgePeak, centerInk, want)
			}
			if rightEdgePeak > tc.tolerance || rightEdgePeak >= centerInk*0.35 {
				t.Fatalf("右缘 2px 存在硬切残留或白/黑补丁色差: rightEdgePeak=%.1f centerInk=%.1f want=%+v", rightEdgePeak, centerInk, want)
			}

			// 3. 进一步遍历步进滚动确保即使文字正巧横跨左/右 0..2px 边线，左/右最外 2px 仍严格受 smoothstep Alpha 约束。
			for _, ratio := range []float32{0.25, 0.55, 0.72} {
				scrollSt.ScrollTo(maxX*ratio, 0)
				tester.Frame()
				tester.Frame()
				snap := tester.Image()
				lp := maxBandColorDiff(snap, leftX, topY+2, leftX+2, botY-2, want)
				rp := maxBandColorDiff(snap, rightX-2, topY+2, rightX, botY-2, want)
				if lp > tc.tolerance {
					t.Fatalf("scroll=%.2f 左缘 2px 出现硬切半截字或底色偏离: peak=%.1f want=%+v", ratio, lp, want)
				}
				if rp > tc.tolerance {
					t.Fatalf("scroll=%.2f 右缘 2px 出现硬切半截字或底色偏离: peak=%.1f want=%+v", ratio, rp, want)
				}
			}

			// 4. 点击穿透验证：直接点击可见标签切换激活项，不得被边缘渐隐阻断。
			scrollSt.ScrollTo(0, 0)
			tester.Frame()
			tester.Frame()
			if err := tester.Click("chapter01_overview_long_title.md"); err != nil {
				t.Fatalf("渐隐激活态下点击左侧首标签被阻断: %v", err)
			}
			tester.Frame()
			if act, ok := ctrl.ActiveTab(); !ok || act.ID != ref1.ID {
				t.Fatalf("点击首标签后 ActiveTab=%+v (ok=%v)，期望 ID=%d", act, ok, ref1.ID)
			}

			if u := tester.Untracked(); len(u) > 0 {
				t.Fatalf("存在 Untracked 信号读: %v", u)
			}
		})
	}
}

func TestPanelHeaderTabsKeepStableWidthOnSelection(t *testing.T) {
	tmpDir := t.TempDir()
	previewBlob := makePreviewBlob(t, tmpDir, "chat_selection_quote.go")

	const inlineKind = "ext:test:inline-browser"
	const longInlineTitle = "documentation_reference_overview_page"
	const shortInlineTitle = "浏览器"
	activeInlineID := "tab-short"

	a := &state.App{
		DataDir:   t.TempDir(),
		CurrentID: "sess-tab-stable-width",
		Prefs:     prefs.NewStore(prefs.Preferences{PanelWidth: 620}),
		Sessions:  []session.Summary{{ID: "sess-tab-stable-width", Title: "标签宽度稳定"}},
	}
	h := &Host{
		PopoutPanelTab: func(int) {},
		PluginSlotsHost: PluginSlotsHost{
			HasPluginPanelKind: func(kind string) bool { return kind == inlineKind },
			PanelTabMeta: func(_ int, kind string, _ locales.Messages) (stateplugins.PanelTabMeta, bool) {
				if kind != inlineKind {
					return stateplugins.PanelTabMeta{}, false
				}
				return stateplugins.PanelTabMeta{
					Title: shortInlineTitle,
					InlineTabs: []stateplugins.PanelInlineTab{
						{
							ID:       "tab-long",
							Title:    longInlineTitle,
							Active:   activeInlineID == "tab-long",
							Closable: true,
							OnSelect: func() {
								activeInlineID = "tab-long"
								a.PanelSignals().BumpTabMeta()
							},
						},
						{
							ID:       "tab-short",
							Title:    shortInlineTitle,
							Active:   activeInlineID == "tab-short",
							Closable: true,
							OnSelect: func() {
								activeInlineID = "tab-short"
								a.PanelSignals().BumpTabMeta()
							},
						},
					},
				}, true
			},
		},
	}
	ctrl := NewController(a, h)
	previewRef, ok := ctrl.Open(OpenRequest{
		Kind:           statewf.PanelPreview,
		RestoreVersion: statewf.PanelRestoreVersionV1,
		InitialBlob:    previewBlob,
		OpenPanel:      true,
	})
	if !ok {
		t.Fatal("打开预览标签失败")
	}
	inlineRef, ok := ctrl.Open(OpenRequest{
		Kind:      statewf.PanelTabKind(inlineKind),
		OpenPanel: true,
	})
	if !ok {
		t.Fatal("打开内联插件标签失败")
	}
	ctrl.Select(inlineRef.ID)

	pal := theme.Compute(false, prefs.AccentPresets[0].Color, 0.5)
	pal.Reduced = true
	palSig := ui.NewSignal(pal)

	tester := ui.NewTester(func() {
		theme.Bind(palSig)
		ui.Row().Style(s.Width(s.Fill), s.Height(36), s.Background(pal.WindowBg)).Children(func() {
			ui.Box().Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill))
			BuildPanelTopRowLive(h, PanelTopRowLiveLayout{
				PanelW:        func() float32 { return 620 },
				PanelProgress: func() float32 { return 1 },
				MaxProgress:   func() float32 { return 0 },
				LeftPad:       func() float32 { return 10 },
				RightPad:      func() float32 { return 42 },
				Compact:       func() bool { return false },
			})
		})
	}, 960, 80)
	defer tester.Close()
	tester.SetLocale("zh-Hans")
	tester.SetDark(false)
	tester.SetVibrancy(false)
	tester.Frame()
	tester.Frame()

	if maxX := ui.Untrack(ctrl.TabScroll().MaxX); maxX > 1 {
		t.Fatalf("宽面板下三枚标签不应横向溢出，实际 maxX=%.1f", maxX)
	}

	mustBounds := func(name string) ui.Rect {
		t.Helper()
		acc, found := tester.AccessNamed(name)
		if !found || acc.Bounds.W <= 0 {
			t.Fatalf("未定位到控件 %q: found=%v bounds=%+v", name, found, acc.Bounds)
		}
		return acc.Bounds
	}

	addLabel := locales.In("zh-Hans").PanelAddLabel()
	previewBefore := mustBounds("chat_selection_quote.go")
	inlineLongBefore := mustBounds(longInlineTitle)
	inlineShortBefore := mustBounds(shortInlineTitle)
	addBefore := mustBounds(addLabel)
	maxChipSelW := panelTabLabelMaxWidth + 48
	if previewBefore.W > maxChipSelW || inlineLongBefore.W > maxChipSelW {
		t.Fatalf("长标题标签应保持单行上限截断（<=%.0f），实际 preview=%.2f inline=%.2f",
			maxChipSelW, previewBefore.W, inlineLongBefore.W)
	}

	// 1. 激活左侧长标题普通标签：自身宽度、相邻标签与加号按钮位置必须保持不变。
	if err := tester.Click("chat_selection_quote.go"); err != nil {
		t.Fatalf("点击普通标签失败: %v", err)
	}
	tester.Frame()
	tester.Frame()
	if act, ok := ctrl.ActiveTab(); !ok || act.ID != previewRef.ID {
		t.Fatalf("点击后应激活普通标签 %d，实际 %+v ok=%v", previewRef.ID, act, ok)
	}
	previewAfter := mustBounds("chat_selection_quote.go")
	inlineLongAfter := mustBounds(longInlineTitle)
	inlineShortAfter := mustBounds(shortInlineTitle)
	addAfter := mustBounds(addLabel)

	if math.Abs(float64(previewAfter.W-previewBefore.W)) > 0.5 {
		t.Fatalf("激活普通标签后宽度发生跳变: before=%.2f after=%.2f", previewBefore.W, previewAfter.W)
	}
	if math.Abs(float64(inlineLongAfter.X-inlineLongBefore.X)) > 0.5 {
		t.Fatalf("激活普通标签后相邻内联标签位置漂移: before=%.2f after=%.2f", inlineLongBefore.X, inlineLongAfter.X)
	}
	if math.Abs(float64(inlineShortAfter.X-inlineShortBefore.X)) > 0.5 {
		t.Fatalf("激活普通标签后右侧标签位置漂移: before=%.2f after=%.2f", inlineShortBefore.X, inlineShortAfter.X)
	}
	if math.Abs(float64(addAfter.X-addBefore.X)) > 0.5 {
		t.Fatalf("激活普通标签后加号按钮位置漂移: before=%.2f after=%.2f", addBefore.X, addAfter.X)
	}

	// 2. 激活长标题内联子标签：内联标签与普通标签宽度及加号按钮位置均保持稳定。
	if err := tester.Click(longInlineTitle); err != nil {
		t.Fatalf("点击长标题内联子标签失败: %v", err)
	}
	tester.Frame()
	tester.Frame()
	if activeInlineID != "tab-long" {
		t.Fatalf("点击后应激活内联子标签 tab-long，实际 %q", activeInlineID)
	}
	previewAfterInline := mustBounds("chat_selection_quote.go")
	inlineLongAfterInline := mustBounds(longInlineTitle)
	inlineShortAfterInline := mustBounds(shortInlineTitle)
	addAfterInline := mustBounds(addLabel)

	if math.Abs(float64(inlineLongAfterInline.W-inlineLongBefore.W)) > 0.5 {
		t.Fatalf("激活内联子标签后宽度发生跳变: before=%.2f after=%.2f", inlineLongBefore.W, inlineLongAfterInline.W)
	}
	if math.Abs(float64(previewAfterInline.W-previewBefore.W)) > 0.5 {
		t.Fatalf("失活普通标签后宽度发生跳变: before=%.2f after=%.2f", previewBefore.W, previewAfterInline.W)
	}
	if math.Abs(float64(inlineShortAfterInline.X-inlineShortBefore.X)) > 0.5 {
		t.Fatalf("激活内联子标签后右侧标签位置漂移: before=%.2f after=%.2f", inlineShortBefore.X, inlineShortAfterInline.X)
	}
	if math.Abs(float64(addAfterInline.X-addBefore.X)) > 0.5 {
		t.Fatalf("激活内联子标签后加号按钮位置漂移: before=%.2f after=%.2f", addBefore.X, addAfterInline.X)
	}

	assertNoReactiveIssues(t, tester)
}

func TestPanelDividerMatchesSplitStrengthAndAlignment(t *testing.T) {
	colorDelta := func(img *image.RGBA, x, y int, bg s.Color) float64 {
		c := img.RGBAAt(x, y)
		dr := math.Abs(float64(c.R) - float64(bg.R))
		dg := math.Abs(float64(c.G) - float64(bg.G))
		db := math.Abs(float64(c.B) - float64(bg.B))
		return max(dr, max(dg, db))
	}
	wantFullInk := func(line, bg s.Color) float64 {
		over := line.Over(bg)
		dr := math.Abs(float64(over.R) - float64(bg.R))
		dg := math.Abs(float64(over.G) - float64(bg.G))
		db := math.Abs(float64(over.B) - float64(bg.B))
		return max(dr, max(dg, db))
	}
	sumHorizSeam := func(img *image.RGBA, seamX, y int, bg s.Color) float64 {
		var total float64
		for dx := -1; dx <= 2; dx++ {
			total += colorDelta(img, seamX+dx, y, bg)
		}
		return total
	}
	sumVertSeam := func(img *image.RGBA, x, seamY int, bg s.Color) float64 {
		var total float64
		for dy := -1; dy <= 2; dy++ {
			total += colorDelta(img, x, seamY+dy, bg)
		}
		return total
	}

	for _, dark := range []bool{false, true} {
		pal := theme.Compute(dark, prefs.AccentPresets[0].Color, 0.5)
		pal.Reduced = true
		wantShellInk := wantFullInk(pal.LineFloat, pal.Shell)
		wantTopInk := wantFullInk(pal.LineFloat, pal.WindowBg)

		// 1. 横排模式：panel-shell 左边框与顶栏 18px 竖向短线须共线，且均为 1dp 满量 LineFloat（无 0.5dp/0.68 额外衰减）。
		a := &state.App{
			DataDir:   t.TempDir(),
			CurrentID: "sess-divider-horiz",
			Prefs:     prefs.NewStore(prefs.Preferences{PanelWidth: 360}),
			Sessions:  []session.Summary{{ID: "sess-divider-horiz", Title: "分界线验证"}},
		}
		h := &Host{PopoutPanelTab: func(int) {}}
		ctrl := NewController(a, h)
		_, _ = ctrl.Open(OpenRequest{Kind: statewf.PanelStart, OpenPanel: true})
		maxPSig := ui.NewSignal(float32(0))

		tester := ui.NewTesterWith(func() {
			theme.Bind(theme.StaticReader(pal))
			ui.Column().Style(s.Width(800), s.Height(280), s.Background(pal.WindowBg)).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Height(kit.MainToolbarHeight), s.Padding(0, kit.CardInset, 0, 0), s.Justify(s.End)).Children(func() {
					ui.Box().Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill))
					BuildPanelTopRowLive(h, PanelTopRowLiveLayout{
						PanelW:        func() float32 { return 360 },
						PanelProgress: func() float32 { return 1 },
						MaxProgress:   maxPSig.Get,
						LeftPad:       func() float32 { return 10 },
						RightPad:      func() float32 { return 42 },
						Compact:       func() bool { return false },
					})
				})
				ui.Row().Style(s.Grow(1), s.Width(s.Fill), s.Padding(0, kit.CardInset, kit.CardInset, 0)).Children(func() {
					ui.Row().Style(s.Grow(1), s.Height(s.Fill), s.BorderWidth(kit.MainFrameBorder), s.BorderColor(pal.LineFloat.Alpha(0.75)), s.Background(pal.Shell)).Children(func() {
						ui.Box().Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill))
						BuildPanelLive(h, PanelLiveLayout{
							InnerPanelW:   func() float32 { return 360 - 2*kit.MainFrameBorder },
							PanelProgress: func() float32 { return 1 },
							MaxProgress:   maxPSig.Get,
							Compact:       func() bool { return false },
						})
					})
				})
			})
		}, 800, 280, ui.TesterOptions{ReduceMotion: true})
		tester.SetLocale("zh-Hans")
		tester.SetDark(dark)
		tester.Frame()
		tester.Frame()

		shellRect := ctrl.PanelHandle().Bounds()
		seamX := int(math.Floor(float64(shellRect.X)))
		img := tester.Image()

		bodyInk := sumHorizSeam(img, seamX, int(shellRect.Y)+24, pal.Shell)
		if math.Abs(bodyInk-wantShellInk) > 4 {
			t.Fatalf("dark=%v 横排 panel-shell 左边框渲染强度偏离 1dp 满量 LineFloat：got=%.1f want=%.1f (seamX=%d rect=%+v)", dark, bodyInk, wantShellInk, seamX, shellRect)
		}
		topInk := sumHorizSeam(img, seamX, int(kit.MainToolbarHeight/2), pal.WindowBg)
		if math.Abs(topInk-wantTopInk) > 4 {
			t.Fatalf("dark=%v 顶栏 18px 短分隔线渲染强度或对齐偏离 1dp 满量 LineFloat：got=%.1f want=%.1f (seamX=%d)", dark, topInk, wantTopInk, seamX)
		}

		// 全屏最大化后分割线应完全隐去。
		maxPSig.Set(1)
		ctrl.header.Maximized = true
		a.PanelSignals().BumpFrame()
		tester.Frame()
		tester.Frame()
		maxImg := tester.Image()
		if got := sumHorizSeam(maxImg, seamX, int(kit.MainToolbarHeight/2), pal.WindowBg); got > 1 {
			t.Fatalf("dark=%v 全屏最大化后顶栏分隔线应完全隐去，残留色差=%.1f", dark, got)
		}
		assertNoReactiveIssues(t, tester)
		tester.Close()

		// 2. 窄窗上下堆叠模式：panel-shell 顶边框同步采用 1dp 满量 LineFloat。
		aStack := &state.App{
			DataDir:   t.TempDir(),
			CurrentID: "sess-divider-stacked",
			Sessions:  []session.Summary{{ID: "sess-divider-stacked", Title: "堆叠分界线验证"}},
		}
		hStack := &Host{PopoutPanelTab: func(int) {}}
		ctrlStack := NewController(aStack, hStack)
		_, _ = ctrlStack.Open(OpenRequest{Kind: statewf.PanelStart, OpenPanel: true})

		stackTester := ui.NewTesterWith(func() {
			theme.Bind(theme.StaticReader(pal))
			ui.Row().Style(s.Width(640), s.Height(560), s.Background(pal.Shell)).Children(func() {
				BuildMainStageLayout(aStack, hStack, MainStageLayout{
					StageH: func() float32 { return 560 }, PanelProgress: func() float32 { return 1 },
					MaxProgress: func() float32 { return 0 }, Stacked: func() bool { return true },
				}, func() {
					ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(pal.Shell))
				})
			})
		}, 640, 560, ui.TesterOptions{ReduceMotion: true})
		stackTester.SetLocale("zh-Hans")
		stackTester.SetDark(dark)
		stackTester.Frame()
		stackTester.Frame()

		stackRect := ctrlStack.PanelHandle().Bounds()
		seamY := int(math.Floor(float64(stackRect.Y)))
		stackImg := stackTester.Image()
		stackInk := sumVertSeam(stackImg, 120, seamY, pal.Shell)
		if math.Abs(stackInk-wantShellInk) > 4 {
			t.Fatalf("dark=%v 窄窗堆叠 panel-shell 顶边框渲染强度偏离 1dp 满量 LineFloat：got=%.1f want=%.1f (seamY=%d rect=%+v)", dark, stackInk, wantShellInk, seamY, stackRect)
		}
		assertNoReactiveIssues(t, stackTester)
		stackTester.Close()
	}
}
