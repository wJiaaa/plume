package display

import (
	"image"
	"strings"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func countDistinctPixels(img *image.RGBA, rect ui.Rect, bg s.Color) int {
	if img == nil {
		return 0
	}
	b := img.Bounds()
	x0 := max(b.Min.X, int(rect.X))
	y0 := max(b.Min.Y, int(rect.Y))
	x1 := min(b.Max.X, int(rect.X+rect.W))
	y1 := min(b.Max.Y, int(rect.Y+rect.H))
	count := 0
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			c := img.RGBAAt(x, y)
			dr := int(c.R) - int(bg.R)
			dg := int(c.G) - int(bg.G)
			db := int(c.B) - int(bg.B)
			if dr < 0 {
				dr = -dr
			}
			if dg < 0 {
				dg = -dg
			}
			if db < 0 {
				db = -db
			}
			if dr+dg+db >= 10 {
				count++
			}
		}
	}
	return count
}

func TestInlineChipParagraphInteractCopyAndRender(t *testing.T) {
	clicked := false
	menuOpened := false
	menuActionChosen := false

	var paraEl ui.Element
	var chipMap map[ui.Element]map[int]string
	dark := ui.NewSignal(false)

	tt := ui.NewTester(func() {
		c := ui.Current()
		ui.Dynamic(func() {
			p := theme.Compute(dark.Get(), theme.AccentBlue, 0)
			c.Root().Style(s.Background(p.Shell))
			host := ui.Box().Key("host").Style(s.Width(360), s.Padding(12), s.Background(p.BubbleUserBg)).Selectable()
			chipMap = map[ui.Element]map[int]string{}
			host.Children(func() {
				el, m := InlineChipParagraph(InlineChipParagraphSpec{
					Key:          "bubble-p",
					FontSize:     14,
					LineHeight:   24.0 / 14.0,
					MaxChipW:     240,
					ReduceMotion: true,
					Segments: []InlineChipSegment{
						{Chip: &InlineChipItem{
							Key:       "chip-folder",
							Label:     "文件",
							Icon:      icons.Folder,
							IconColor: func(cur theme.Palette) s.Color { return theme.AttachmentKindColor("folder", cur) },
							OnClick:   func() { clicked = true },
							ContextMenu: func(menu *ui.Menu) {
								menuOpened = true
								menu.Item("打开").OnClick(func() {
									menuActionChosen = true
								})
							},
						}},
						{Text: " 看下这个目录 "},
						{Chip: &InlineChipItem{
							Key:       "chip-zip",
							Label:     "very-long-archive-name-for-truncation-verification.zip",
							Tooltip:   "仅文件名",
							Icon:      icons.FileArchive,
							IconColor: func(cur theme.Palette) s.Color { return theme.AttachmentKindColor("archive", cur) },
							Muted:     true,
						}},
					},
				})
				paraEl = el
				if len(m) > 0 {
					chipMap[paraEl] = m
				}
			})
			host.CopyData(func(parts []ui.SelectedText) transfer.Data {
				return CopyDataForSelection(parts, chipMap)
			})
		})
	}, 420, 160)

	// 1. 芯片可按标签找到并响应左键单击与右键菜单。
	folderRect, ok := tt.Find("文件")
	if !ok || folderRect.W <= 0 || folderRect.H <= 0 {
		t.Fatalf("未找到内联文件夹芯片，画面=%q", tt.Texts())
	}
	if err := tt.Click("文件"); err != nil {
		t.Fatalf("点击文件夹芯片失败: %v", err)
	}
	tt.Frame()
	if !clicked {
		t.Fatal("左键单击内联芯片未触发 OnClick")
	}

	tt.RightClickAt(ui.Point{X: folderRect.X + folderRect.W/2, Y: folderRect.Y + folderRect.H/2})
	tt.Frame()
	if !menuOpened {
		t.Fatal("右键内联芯片未弹出 ContextMenu")
	}
	if err := tt.ChooseMenuItem("打开"); err != nil {
		t.Fatalf("选择右键菜单项失败: %v", err)
	}
	tt.Frame()
	if !menuActionChosen {
		t.Fatal("右键菜单「打开」动作未触发")
	}

	// 2. 选区格式化：U+FFFC 按 chipMap 还原为【label】，普通链接 U+FFFC/U+2060 被剥离。
	fullText := "\uFFFC 看下这个目录 \uFFFC"
	formatted := FormatSelectedTexts([]ui.SelectedText{
		{Element: paraEl, Text: fullText, Start: 0, End: len([]rune(fullText))},
		{Element: ui.Element{}, Text: "See \uFFFC\u2060docs", Start: 0, End: len([]rune("See \uFFFC\u2060docs"))},
	}, chipMap)
	want := "【文件】 看下这个目录 【very-long-archive-name-for-truncation-verification.zip】\nSee docs"
	if formatted != want {
		t.Fatalf("FormatSelectedTexts 结果不符:\ngot:  %q\nwant: %q", formatted, want)
	}

	// 3. 超长文件名中间截断必须保留 .zip 扩展名。
	shaped := truncateInlineChipLabel("very-long-archive-name-for-truncation-verification.zip", 120, s.Of(s.FontSize(14), s.LineHeight(1)))
	if !strings.HasSuffix(shaped.display, ".zip") || !strings.Contains(shaped.display, "…") {
		t.Fatalf("超长文件名应中间截断并保留扩展名，got=%q", shaped.display)
	}

	// 4. 明暗双主题真渲染像素校验。
	for _, isDark := range []bool{false, true} {
		dark.Set(isDark)
		tt.SetDark(isDark)
		tt.Frame()
		pal := theme.Compute(isDark, theme.AccentBlue, 0)
		rect, ok := tt.Find("文件")
		if !ok {
			t.Fatalf("dark=%v 未找到芯片", isDark)
		}
		if px := countDistinctPixels(tt.Image(), rect, pal.BubbleUserBg); px < 40 {
			t.Fatalf("dark=%v 芯片渲染像素过少: px=%d rect=%+v", isDark, px, rect)
		}
	}
	assertCleanReactive(t, tt)
}

func TestInlineChipBaselineMatchesSurroundingText(t *testing.T) {
	pal := theme.Compute(true, theme.AccentBlue, 0.5)
	tt := ui.NewTester(func() {
		theme.Bind(ui.NewSignal(pal))
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(pal.Shell), s.Padding(16), s.Align(s.Start)).Children(func() {
			ui.Column().Style(s.Padding(10, 16), s.Radius(16), s.Background(pal.BubbleUserBg)).Children(func() {
				InlineChipParagraph(InlineChipParagraphSpec{
					Key:          "align-p",
					FontSize:     14,
					LineHeight:   24.0 / 14.0,
					MaxChipW:     240,
					ReduceMotion: true,
					Segments: []InlineChipSegment{
						{Chip: &InlineChipItem{
							Key:       "align-chip",
							Label:     "文件",
							Icon:      icons.Folder,
							IconColor: func(cur theme.Palette) s.Color { return theme.FolderIconColor(cur.DarkMix) },
						}},
						{Text: " 看下这个目录"},
					},
				})
			})
		})
	}, 360, 120)
	tt.SetScale(2)
	tt.Frame()

	chipRect, ok := tt.Find("文件")
	if !ok {
		t.Fatal("未找到文件夹芯片")
	}
	img := tt.Image()
	b := img.Bounds()
	// 2x Retina 像素坐标系下分别提取芯片底色、图标、芯片内文字与周边正文的垂直包络，校验共基线居中对齐。
	const scale = 2
	cx0, cx1 := int(chipRect.X*scale), int((chipRect.X+chipRect.W)*scale)
	yMin, yMax := max(b.Min.Y, int((chipRect.Y-6)*scale)), min(b.Max.Y, int((chipRect.Y+chipRect.H+6)*scale))

	pillY0, pillY1 := yMax, -1
	iconY0, iconY1 := yMax, -1
	iconX1 := cx0
	for y := yMin; y < yMax; y++ {
		for x := cx0; x < cx1 && x < b.Max.X; x++ {
			c := img.RGBAAt(x, y)
			if int(c.B)-int(c.R) > 15 {
				if y < iconY0 {
					iconY0 = y
				}
				if y > iconY1 {
					iconY1 = y
				}
				if x > iconX1 {
					iconX1 = x
				}
			}
			if int(c.R) >= int(pal.BubbleUserBg.R)+15 && int(c.R) <= int(pal.BubbleUserBg.R)+38 &&
				absInt(int(c.R)-int(c.G)) <= 2 && absInt(int(c.G)-int(c.B)) <= 2 {
				if y < pillY0 {
					pillY0 = y
				}
				if y > pillY1 {
					pillY1 = y
				}
			}
		}
	}
	chipTxY0, chipTxY1 := yMax, -1
	for y := yMin; y < yMax; y++ {
		for x := iconX1 + 2; x < cx1 && x < b.Max.X; x++ {
			if img.RGBAAt(x, y).R > 140 {
				if y < chipTxY0 {
					chipTxY0 = y
				}
				if y > chipTxY1 {
					chipTxY1 = y
				}
			}
		}
	}
	bodyTxY0, bodyTxY1 := yMax, -1
	for y := yMin; y < yMax; y++ {
		for x := cx1 + 2; x < b.Max.X; x++ {
			if img.RGBAAt(x, y).R > 140 {
				if y < bodyTxY0 {
					bodyTxY0 = y
				}
				if y > bodyTxY1 {
					bodyTxY1 = y
				}
			}
		}
	}
	if pillY1 < pillY0 || iconY1 < iconY0 || chipTxY1 < chipTxY0 || bodyTxY1 < bodyTxY0 {
		t.Fatalf("未提取到完整像素包络: pill=%d..%d icon=%d..%d chipTx=%d..%d bodyTx=%d..%d",
			pillY0, pillY1, iconY0, iconY1, chipTxY0, chipTxY1, bodyTxY0, bodyTxY1)
	}
	if absInt(chipTxY0-bodyTxY0) > 1 || absInt(chipTxY1-bodyTxY1) > 1 {
		t.Fatalf("芯片内文字未与正文共基线: chipTx=%d..%d bodyTx=%d..%d (2x px)", chipTxY0, chipTxY1, bodyTxY0, bodyTxY1)
	}
	bodyMid := float64(bodyTxY0+bodyTxY1) / 2
	pillMid := float64(pillY0+pillY1) / 2
	iconMid := float64(iconY0+iconY1) / 2
	if absFloat(pillMid-bodyMid) > 1.5 {
		t.Fatalf("芯片底色胶囊未与正文垂直居中对齐: pillMid=%.2f bodyMid=%.2f (2x px)", pillMid, bodyMid)
	}
	if absFloat(iconMid-bodyMid) > 1.5 {
		t.Fatalf("芯片图标未与正文垂直居中对齐: iconMid=%.2f bodyMid=%.2f (2x px)", iconMid, bodyMid)
	}
	assertCleanReactive(t, tt)
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func absFloat(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}

func TestInlineChipVisualCacheReusesLayoutAndRefreshesColor(t *testing.T) {
	var cache inlineChipCache
	lightCol := theme.FolderIconColor(0)
	darkCol := theme.FolderIconColor(1)
	chip := &InlineChipItem{
		Label:     "very-long-quarterly-archive-filename-for-cache-test.zip",
		Icon:      icons.FileArchive,
		IconColor: func(theme.Palette) s.Color { return lightCol },
		Muted:     false,
	}

	first := cache.get(chip, 180, 14, 24.0/14.0)
	if first.layoutRef == nil || first.paintText == nil {
		t.Fatal("首次测量应生成文本排版句柄")
	}
	// 切换主题色回调与 Muted 态但几何参数未变时，复用同一排版对象并同步最新图标色回调。
	chip.IconColor = func(theme.Palette) s.Color { return darkCol }
	chip.Muted = true
	second := cache.get(chip, 180, 14, 24.0/14.0)
	if second.layoutRef != first.layoutRef {
		t.Fatal("参数未变时应复用已缓存的文本排版对象，避免重复调 CoreText 整形")
	}
	if second.iconColor == nil || second.iconColor(theme.Palette{}) != darkCol || !second.muted {
		t.Fatalf("命中缓存后应同步最新动态颜色回调与 Muted 状态: got fn=%v muted=%v", second.iconColor != nil, second.muted)
	}
	// 稳态命中零分配。
	if allocs := testing.AllocsPerRun(50, func() {
		_ = cache.get(chip, 180, 14, 24.0/14.0)
	}); allocs != 0 {
		t.Fatalf("inlineChipCache 命中时应零分配，got=%.1f", allocs)
	}
	// 字号或最大宽度变化后立即重新排版并清理旧条目。
	third := cache.get(chip, 120, 14, 24.0/14.0)
	if third.layoutRef == first.layoutRef || third.width >= first.width {
		t.Fatalf("MaxChipW 收窄后应重新截断排版: firstW=%v thirdW=%v", first.width, third.width)
	}
	if len(cache.entries) != 1 {
		t.Fatalf("布局参数变化后旧缓存应被清空避免膨胀，got=%d", len(cache.entries))
	}
}

func TestInlineChipParagraphZeroRebuildThemeSwitch(t *testing.T) {
	lightPal := theme.Compute(false, theme.AccentBlue, 0)
	darkPal := theme.Compute(true, theme.AccentBlue, 0)
	palSig := ui.NewSignal(lightPal)
	var paraEl ui.Element

	tt := ui.NewTester(func() {
		theme.Bind(palSig)
		ui.Column().Style(
			s.Width(s.Fill), s.Height(s.Fill),
			s.Background(theme.ColorOf(palSig, func(cur theme.Palette) s.Color { return cur.Shell })),
			s.Padding(12), s.Align(s.Start),
		).Children(func() {
			ui.Column().Style(
				s.Padding(10, 16), s.Radius(16),
				s.Background(theme.ColorOf(palSig, func(cur theme.Palette) s.Color { return cur.BubbleUserBg })),
			).Children(func() {
				el, _ := InlineChipParagraph(InlineChipParagraphSpec{
					Key:          "zero-rebuild-p",
					FontSize:     14,
					LineHeight:   24.0 / 14.0,
					MaxChipW:     240,
					ReduceMotion: true,
					Segments: []InlineChipSegment{
						{Chip: &InlineChipItem{
							Key:       "zero-rebuild-chip",
							Label:     "main.go",
							Icon:      icons.FileCode,
							IconColor: func(cur theme.Palette) s.Color { return theme.FileExtColor(".go", cur) },
						}},
						{Text: " 看下这个文件"},
					},
				})
				paraEl = el
			})
		})
	}, 360, 120)
	defer tt.Close()
	tt.Frame()

	chipRect, ok := tt.Find("main.go")
	if !ok {
		t.Fatalf("未找到内联文件芯片，texts=%q", tt.Texts())
	}
	paraRect := ui.Untrack(paraEl.Bounds)

	countPixels := func(img *image.RGBA, x0, y0, x1, y1 int, match func(r, g, b uint8) bool) int {
		b := img.Bounds()
		x0, y0 = max(b.Min.X, x0), max(b.Min.Y, y0)
		x1, y1 = min(b.Max.X, x1), min(b.Max.Y, y1)
		n := 0
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				c := img.RGBAAt(x, y)
				if match(c.R, c.G, c.B) {
					n++
				}
			}
		}
		return n
	}
	isDarkGoIcon := func(r, g, b uint8) bool {
		// 深色模式下 .go 图标色为 #5ec4d6（G/B 显著高于浅色 #1c7d8e）。
		return g >= 150 && b >= 165 && int(b)-int(r) >= 40
	}
	isBrightNeutral := func(r, g, b uint8) bool {
		return r >= 160 && g >= 160 && b >= 160 && absInt(int(r)-int(g)) <= 12 && absInt(int(g)-int(b)) <= 12
	}

	// 零重建切至深色模式：芯片图标色、芯片文字与正文必须全部切到深色色板。
	palSig.Set(darkPal)
	tt.SetDark(true)
	tt.Frame()
	img := tt.Image()

	if px := countPixels(img, int(chipRect.X), int(chipRect.Y), int(chipRect.X+26), int(chipRect.Y+chipRect.H), isDarkGoIcon); px < 10 {
		t.Fatalf("零重建切深色后芯片图标未切至深色青蓝：px=%d chipRect=%+v", px, chipRect)
	}
	if px := countPixels(img, int(chipRect.X+22), int(chipRect.Y), int(chipRect.X+chipRect.W), int(chipRect.Y+chipRect.H), isBrightNeutral); px < 15 {
		t.Fatalf("零重建切深色后芯片文字未切至亮色：px=%d chipRect=%+v", px, chipRect)
	}
	if px := countPixels(img, int(chipRect.X+chipRect.W+4), int(paraRect.Y), int(paraRect.X+paraRect.W), int(paraRect.Y+paraRect.H), isBrightNeutral); px < 25 {
		t.Fatalf("零重建切深色后段落正文未切至亮色：px=%d paraRect=%+v chipRect=%+v", px, paraRect, chipRect)
	}
	assertCleanReactive(t, tt)
}
