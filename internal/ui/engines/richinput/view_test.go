package richinput

import (
	"image"
	"strings"
	"testing"
	"time"

	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"

	"plume/internal/ui/tokens/theme"
)

func typeRunes(tt *ui.Tester, s string) {
	for _, r := range s {
		tt.Type(string(r))
	}
}

func assertCleanReactive(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if got := tt.Untracked(); len(got) > 0 {
		t.Fatalf("unexpected untracked reads: %v", got)
	}
	if got := tt.OwnedWrites(); len(got) > 0 {
		t.Fatalf("unexpected owned writes: %v", got)
	}
	if got := tt.StaticEffects(); len(got) > 0 {
		t.Fatalf("unexpected static effects: %v", got)
	}
}

func TestComposerThemeLightDarkAndMix(t *testing.T) {
	light := theme.Compute(false, mygostyle.Hex("#339cff"), 0.5)
	dark := theme.Compute(true, mygostyle.Hex("#339cff"), 0.5)
	mid := theme.Mix(light, dark, 0.5)

	tl := ComposerTheme(light, 14, "", 0)
	td := ComposerTheme(dark, 14, "JetBrains Mono", 12.6)
	tm := ComposerTheme(mid, 14, "", 0)

	if tl.CodeFont != "monospace" || td.CodeFont != "JetBrains Mono" {
		t.Fatalf("unexpected code fonts: light=%q dark=%q", tl.CodeFont, td.CodeFont)
	}
	if tl.CodeBlockBackground != light.Ink.Alpha(0.04) {
		t.Fatalf("light CodeBlockBackground = %+v, want %+v", tl.CodeBlockBackground, light.Ink.Alpha(0.04))
	}
	if td.CodeBlockBackground != dark.Ink.Alpha(0.05) {
		t.Fatalf("dark CodeBlockBackground = %+v, want %+v", td.CodeBlockBackground, dark.Ink.Alpha(0.05))
	}
	if tm.CodeBlockBackground != mid.Ink.Alpha(0.045) {
		t.Fatalf("mid CodeBlockBackground = %+v, want %+v", tm.CodeBlockBackground, mid.Ink.Alpha(0.045))
	}
	for i, h := range tl.Headings {
		if h.Top <= 0 || h.Bottom <= 0 {
			t.Fatalf("heading[%d] Top/Bottom must be positive to prevent richtext default fallback: %+v", i, h)
		}
	}
}

func TestViewLiveMarkdownTypingAndSubmit(t *testing.T) {
	var st State
	val := ui.NewSignal("")
	pal := ui.NewSignal(theme.Compute(false, mygostyle.Hex("#339cff"), 0.5))

	var submits []bool
	pasteImages := 0
	interceptPaste := false

	tt := ui.NewTester(func() {
		View(&st, val, pal, Options{
			Key:         "composer-test",
			Placeholder: func() string { return "Ask anything..." },
			AutoFocus:   true,
			MinLines:    2,
			MaxLines:    6,
			PadTop:      8,
			PadRight:    12,
			PadBottom:   8,
			PadLeft:     12,
			OnPasteImage: func() bool {
				if !interceptPaste {
					return false
				}
				pasteImages++
				return true
			},
			OnSubmit: func(later bool) {
				submits = append(submits, later)
			},
		})
	}, 520, 320)

	// 1. 标题 + Shift+Enter 换行
	typeRunes(tt, "# Title")
	tt.Key(ui.Shift, ui.KeyEnter)
	// 2. 行内格式：bold / italic / code / strikethrough / link
	typeRunes(tt, "**bold** *italic* `code` ~~del~~ [Plume](https://example.com)")
	tt.Key(ui.Shift, ui.KeyEnter)
	// 3. 列表与退出列表
	typeRunes(tt, "- item")
	tt.Key(ui.Shift, ui.KeyEnter)
	tt.Key(ui.Shift, ui.KeyEnter)
	// 4. 引用与退出引用
	typeRunes(tt, "> quote")
	tt.Key(ui.Shift, ui.KeyEnter)
	tt.Key(ui.Shift, ui.KeyEnter)
	// 5. 带语言围栏代码块：```go + Shift+Enter + 代码 + Shift+Enter + ``` + Shift+Enter
	typeRunes(tt, "```go")
	tt.Key(ui.Shift, ui.KeyEnter)
	typeRunes(tt, `fmt.Println("hi")`)
	tt.Key(ui.Shift, ui.KeyEnter)
	typeRunes(tt, "```")
	tt.Key(ui.Shift, ui.KeyEnter)
	typeRunes(tt, "tail")

	// 验证文档结构。
	docText := st.EnsureDoc().Text()
	var paras []richtext.Paragraph
	for _, para := range docText.Paragraphs() {
		paras = append(paras, para)
	}
	if len(paras) < 6 {
		t.Fatalf("expected at least 6 paragraphs, got %d (%q)", len(paras), st.Markdown())
	}
	if paras[0].Style.Heading != 1 {
		t.Fatalf("para 0 heading = %d, want 1", paras[0].Style.Heading)
	}
	if paras[2].Style.List != richtext.Bullets {
		t.Fatalf("para 2 list = %v, want Bullets", paras[2].Style.List)
	}
	if !paras[3].Style.Quote {
		t.Fatalf("para 3 quote = false, want true")
	}
	if !paras[4].Style.CodeBlock || paras[4].Style.CodeInfo != "go" {
		t.Fatalf("para 4 codeblock style = %+v, want CodeBlock CodeInfo=go", paras[4].Style)
	}
	if paras[5].Style.CodeBlock {
		t.Fatalf("para 5 should exit codeblock after closing fence: %+v", paras[5].Style)
	}

	// 验证行内链接已实时转换为 Link 属性（而非保留原始方括号）。
	hasLink := false
	for _, r := range paras[1].Runs {
		if r.Text == "Plume" && r.Attributes.Link == "https://example.com" {
			hasLink = true
		}
	}
	if !hasLink {
		t.Fatalf("inline link was not live-converted in para 1: %+v", paras[1].Runs)
	}

	// 验证 Enter 触发 OnSubmit(false) 且 val 已同步最新 Markdown。
	tt.Key(0, ui.KeyEnter)
	if len(submits) != 1 || submits[0] {
		t.Fatalf("Enter submits = %+v, want [false]", submits)
	}
	wantSubstrings := []string{
		"# Title",
		"**bold** *italic* `code` ~~del~~ [Plume](https://example.com)",
		"- item",
		"> quote",
		"```go\nfmt.Println(\"hi\")\n```",
		"tail",
	}
	for _, sub := range wantSubstrings {
		if !strings.Contains(val.Peek(), sub) {
			t.Fatalf("synced Markdown missing %q:\n%s", sub, val.Peek())
		}
	}

	// 验证 Cmd+Enter 触发 OnSubmit(true)。
	tt.Key(ui.Cmd, ui.KeyEnter)
	if len(submits) != 2 || !submits[1] {
		t.Fatalf("Cmd+Enter submits = %+v, want [false, true]", submits)
	}

	// 验证 Cmd+V 拦截粘贴图片。
	interceptPaste = true
	beforePaste := st.PlainText()
	tt.SetClipboard("should-not-paste")
	tt.Key(ui.Cmd, ui.KeyV)
	if pasteImages != 1 || st.PlainText() != beforePaste {
		t.Fatalf("Cmd+V image intercept failed: count=%d textChanged=%v", pasteImages, st.PlainText() != beforePaste)
	}
	assertCleanReactive(t, tt)
}

func TestViewHeightGrowsAndDarkThemeAndLinkClick(t *testing.T) {
	var st State
	val := ui.NewSignal("")
	pal := ui.NewSignal(theme.Compute(false, mygostyle.Hex("#339cff"), 0.5))
	var ed ui.Element

	tt := ui.NewTester(func() {
		View(&st, val, pal, Options{
			Key:       "grow-test",
			Label:     func() string { return "grow-editor" },
			MinLines:  2,
			MaxLines:  5,
			PadTop:    10,
			PadRight:  10,
			PadBottom: 10,
			PadLeft:   10,
			Ref:       &ed,
			TokenMatcher: func(paraIndex int, style richtext.ParagraphStyle, text string) []TokenSpan {
				if paraIndex == 0 && strings.HasPrefix(text, "/help") {
					return []TokenSpan{{StartByte: 0, EndByte: 5, Kind: TokenCommand}}
				}
				return nil
			},
			OnSubmit: func(bool) {},
		})
	}, 480, 300)

	// 内边距属于编辑器自身，使编辑器宽度完整贴合外容器且边缘点击直接聚焦。
	if rect, ok := tt.Find("grow-editor"); !ok || rect.W != 480 {
		t.Fatalf("editor bounds should span full container width including padding: ok=%v rect=%+v", ok, rect)
	}
	tt.ClickAt(ui.Point{X: 4, Y: 4})
	tt.Frame()

	initialH := st.LastHeight
	typeRunes(tt, "/help line1")
	tt.Key(ui.Shift, ui.KeyEnter)
	typeRunes(tt, "line2 @file.go https://example.com")
	tt.Key(ui.Shift, ui.KeyEnter)
	typeRunes(tt, "line3")
	tt.Key(ui.Shift, ui.KeyEnter)
	typeRunes(tt, "line4")
	tt.Frame()
	tt.Frame()

	if st.LastHeight <= initialH {
		t.Fatalf("expected height to grow with lines: initial=%.1f current=%.1f", initialH, st.LastHeight)
	}
	maxExpected := float32(5) * defaultFontSize * defaultLineHeight
	if st.LastHeight > maxExpected+0.5 {
		t.Fatalf("height %.1f exceeded MaxLines clamp %.1f", st.LastHeight, maxExpected)
	}

	// 切换深色主题无报错渲染。
	pal.Set(theme.Compute(true, mygostyle.Hex("#339cff"), 0.5))
	tt.Frame()
	if img := tt.Image(); img == nil || img.Bounds().Dx() != 480 {
		t.Fatalf("dark theme render failed")
	}

	// 普通单击链接不打开浏览器，按住 Cmd 单击链接才调用 OpenURL。
	val.Set("[Plume](https://example.com)")
	tt.Frame()
	tt.ClickAt(ui.Point{X: 24, Y: 18})
	if opened := tt.OpenedURLs(); len(opened) != 0 {
		t.Fatalf("plain click should not open URL, got %v", opened)
	}
	// 推进虚拟时钟，避免连续同点单击被识别为双击选词。
	tt.Advance(time.Second)
	tt.HoldModifiers(ui.Cmd)
	tt.ClickAt(ui.Point{X: 24, Y: 18})
	tt.HoldModifiers(0)
	if opened := tt.OpenedURLs(); len(opened) != 1 || opened[0] != "https://example.com" {
		t.Fatalf("Cmd+Click should open URL, got %v", opened)
	}
	assertCleanReactive(t, tt)
}

func TestViewBoldShiftEnterDoesNotBleedToNextLine(t *testing.T) {
	var st State
	val := ui.NewSignal("")
	pal := ui.NewSignal(theme.Compute(false, mygostyle.Hex("#339cff"), 0.5))

	tt := ui.NewTester(func() {
		View(&st, val, pal, Options{
			Key:       "bleed-test",
			AutoFocus: true,
			OnSubmit:  func(bool) {},
		})
	}, 480, 240)

	typeRunes(tt, "**bold**")
	tt.Key(ui.Shift, ui.KeyEnter)
	typeRunes(tt, "- plain item")
	tt.Frame()

	want := "**bold**\n- plain item"
	if got := val.Peek(); got != want {
		t.Fatalf("format bled into next line:\nwant: %q\ngot:  %q", want, got)
	}
	assertCleanReactive(t, tt)
}

func countNonBackgroundPixels(img *image.RGBA, x0, y0, x1, y1 int, bg mygostyle.Color) int {
	if img == nil {
		return 0
	}
	b := img.Bounds()
	x0 = max(b.Min.X, x0)
	y0 = max(b.Min.Y, y0)
	x1 = min(b.Max.X, x1)
	y1 = min(b.Max.Y, y1)
	diff := 0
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
			if dr > 4 || dg > 4 || db > 4 {
				diff++
			}
		}
	}
	return diff
}

func TestViewMultilineScrollClipsWithinBounds(t *testing.T) {
	const longPrompt = "请为 Plume 设计一套温和、清晰、适合长时间阅读的数据皮肤，优先考虑我在这条消息里补充的风格偏好。" +
		"请使用 skin_studio_theme 工具，action=\"apply\"，提供 name、base (light 或 dark) 和完整的 12 色 colors，" +
		"把它保存为新作品并立即应用，不要只在回复中输出 JSON。colors 必须含 bgRoot、bgMain、bgSidebar、bgElevated、" +
		"bgHover、bgActive、textPrimary、textSecondary、textTertiary、accent、accentDim、border，所有值都用 #RRGGBB。" +
		"textPrimary 和 textSecondary 对全部六种背景的对比度至少为 4.5:1，textTertiary 至少为 3:1。如需进一步细化卡片/输入框/浮层分层、" +
		"半透明悬停与描边、状态色、代码与语法高亮或圆角，可通过可选的 tokens 覆盖对应 SkinToken。想让窗口外圈有渐变底纹时，" +
		"可以再给 backdrop：from、to 两个 #RRGGBB，文字对 from、to 也要满足同样的对比度。"

	cases := []struct {
		name      string
		padTop    float32
		padRight  float32
		padBottom float32
		padLeft   float32
	}{
		{name: "editor_padding", padTop: 12, padRight: 16, padBottom: 12, padLeft: 16},
		{name: "asymmetric_padding", padTop: 12, padRight: 16, padBottom: 0, padLeft: 16},
		{name: "base_editor", padTop: 12, padRight: 0, padBottom: 12, padLeft: 0},
	}

	p := theme.Compute(false, mygostyle.Hex("#339cff"), 0.5)
	bg := p.Float
	const topH = 40

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var st State
			val := ui.NewSignal(longPrompt)
			pal := ui.NewSignal(p)

			tt := ui.NewTester(func() {
				ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(mygostyle.Fill), mygostyle.Background(bg)).Children(func() {
					ui.Box().Key("top-guard").Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(topH))
					View(&st, val, pal, Options{
						Key:       "clip-test-" + tc.name,
						Label:     func() string { return "clip-editor" },
						MinLines:  2,
						MaxLines:  5,
						PadTop:    tc.padTop,
						PadRight:  tc.padRight,
						PadBottom: tc.padBottom,
						PadLeft:   tc.padLeft,
						OnSubmit:  func(bool) {},
					})
					ui.Box().Key("bottom-guard").Style(mygostyle.Width(mygostyle.Fill), mygostyle.Grow(1))
				})
			}, 520, 320)

			// 未传 Ref 时点击顶部留白区仍能聚焦编辑器。
			if tc.padTop > 0 {
				tt.ClickAt(ui.Point{X: 20, Y: topH + tc.padTop/2})
				tt.Frame()
				if !tt.Focused("clip-editor") {
					t.Fatalf("clicking top padding did not focus editor")
				}
			}

			// 先收口首帧排版，再分别验证滚到底部（光标在末尾）与滚回顶部（光标在开头）均不向视口外或留白区溢出。
			st.SetCaretEnd()
			tt.Frame()
			tt.Frame()

			rect, ok := tt.Find("clip-editor")
			if !ok {
				t.Fatal("clip-editor not found")
			}

			imgBottom := tt.Image()
			topOverflow := countNonBackgroundPixels(imgBottom, 0, 0, 520, int(rect.Y), bg)
			bottomOverflowAtEnd := countNonBackgroundPixels(imgBottom, 0, int(rect.Y+rect.H), 520, 320, bg)
			if topOverflow > 0 {
				t.Errorf("scrolled-to-end text overflowed above editor bounds (rect=%+v): %d leaked pixels", rect, topOverflow)
			}
			if bottomOverflowAtEnd > 0 {
				t.Errorf("scrolled-to-end text overflowed below editor bounds (rect=%+v): %d leaked pixels", rect, bottomOverflowAtEnd)
			}

			st.SetCaret(0)
			tt.Frame()
			tt.Frame()

			imgTop := tt.Image()
			topOverflowAtStart := countNonBackgroundPixels(imgTop, 0, 0, 520, int(rect.Y), bg)
			bottomOverflowAtStart := countNonBackgroundPixels(imgTop, 0, int(rect.Y+rect.H), 520, 320, bg)
			if topOverflowAtStart > 0 {
				t.Errorf("scrolled-to-start text overflowed above editor bounds (rect=%+v): %d leaked pixels", rect, topOverflowAtStart)
			}
			if bottomOverflowAtStart > 0 {
				t.Errorf("scrolled-to-start text overflowed below editor bounds (rect=%+v): %d leaked pixels", rect, bottomOverflowAtStart)
			}
			assertCleanReactive(t, tt)
		})
	}
}

func TestViewFocusShowsBlinkingCaretAndActiveSelection(t *testing.T) {
	p := theme.Compute(false, mygostyle.Hex("#339cff"), 0.5)
	bg := p.Float
	var st State
	val := ui.NewSignal("")
	pal := ui.NewSignal(p)

	tt := ui.NewTester(func() {
		ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(mygostyle.Fill), mygostyle.Background(bg)).Children(func() {
			View(&st, val, pal, Options{
				Key:       "caret-test",
				Label:     func() string { return "caret-editor" },
				MinLines:  2,
				MaxLines:  4,
				PadTop:    10,
				PadRight:  12,
				PadBottom: 10,
				PadLeft:   12,
				OnSubmit:  func(bool) {},
			})
			ui.ButtonBase().Key("blur-target").Label("blur-target").Style(mygostyle.Width(80), mygostyle.Height(28))
		})
	}, 420, 240)

	rect, ok := tt.Find("caret-editor")
	if !ok {
		t.Fatal("caret-editor not found")
	}
	// 点击编辑器使其获得焦点，空内容且无占位文案时区域内唯一前景应为可见光标。
	tt.ClickAt(ui.Point{X: rect.X + 20, Y: rect.Y + 20})
	tt.Frame()
	if !tt.Focused("caret-editor") {
		t.Fatal("clicking caret-editor should focus it")
	}
	onPixels := countNonBackgroundPixels(tt.Image(), int(rect.X), int(rect.Y), int(rect.X+rect.W), int(rect.Y+rect.H), bg)
	if onPixels == 0 {
		t.Fatalf("focused empty editor drew 0 caret pixels (rect=%+v); editor focus/caret state broken", rect)
	}

	// 推进一个闪烁半周期，确认光标真实闪烁熄灭，再推进半周期重新亮起。
	tt.Advance(550 * time.Millisecond)
	tt.Frame()
	offPixels := countNonBackgroundPixels(tt.Image(), int(rect.X), int(rect.Y), int(rect.X+rect.W), int(rect.Y+rect.H), bg)
	if offPixels >= onPixels {
		t.Fatalf("caret did not blink off after 550ms: on=%d off=%d", onPixels, offPixels)
	}
	tt.Advance(550 * time.Millisecond)
	tt.Frame()
	reOnPixels := countNonBackgroundPixels(tt.Image(), int(rect.X), int(rect.Y), int(rect.X+rect.W), int(rect.Y+rect.H), bg)
	if reOnPixels == 0 {
		t.Fatalf("caret did not blink back on after second 550ms")
	}

	// 输入并全选：聚焦态选区必须呈现带蓝色调的高亮底色（B > R+10），而非失焦态纯灰底色。
	typeRunes(tt, "hello world")
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Frame()
	imgSel := tt.Image()
	coloredSel := 0
	for y := int(rect.Y); y < int(rect.Y+rect.H); y++ {
		for x := int(rect.X); x < int(rect.X+rect.W); x++ {
			c := imgSel.RGBAAt(x, y)
			if int(c.B)-int(c.R) >= 10 {
				coloredSel++
			}
		}
	}
	if coloredSel == 0 {
		t.Fatalf("focused selection rendered without accent tint (remained dim gray)")
	}

	// 清空文本后失焦，确认光标消失且编辑器归零背景像素。
	tt.Key(0, ui.KeyBackspace)
	tt.Frame()
	if err := tt.Click("blur-target"); err != nil {
		t.Fatalf("click blur-target: %v", err)
	}
	tt.Frame()
	blurPixels := countNonBackgroundPixels(tt.Image(), int(rect.X), int(rect.Y), int(rect.X+rect.W), int(rect.Y+rect.H), bg)
	if blurPixels != 0 {
		t.Fatalf("blurred empty editor still drew %d pixels", blurPixels)
	}
	assertCleanReactive(t, tt)
}

func TestResizeTriggersChipSyncAndLiveThemeRecolorsCodeBlock(t *testing.T) {
	var st State
	val := ui.NewSignal("```go\nfmt.Println(1)\n```")
	darkSig := ui.NewSignal(false)
	chips := []InlineChip{{ID: "att-1", Style: ChipStylePill, Label: "very-long-attachment-file-name-for-width-clamp.txt"}}
	mounts := 0

	tt := ui.NewTester(func() {
		res := theme.NewResolver(func() theme.Target {
			return theme.Target{Dark: darkSig.Get(), Accent: theme.AccentBlue, Contrast: 0.5, Reduced: true}
		})
		theme.Bind(res)
		mounts++
		View(&st, val, res, Options{
			Key:       "resize-richinput",
			Label:     func() string { return "composer" },
			AutoFocus: true,
			Chips:     func() []InlineChip { return chips },
			ChipsVersion: func() int {
				return 1
			},
		})
	}, 520, 260)
	defer tt.Close()
	tt.Frame()

	wideW := st.lastAvailW
	if wideW <= 0 {
		t.Fatalf("expected positive initial lastAvailW, got %v", wideW)
	}

	// 保持 ChipsVersion 与 len(chips) 均不变，仅缩窄窗口宽度：必须重新同步芯片可用宽。
	tt.Resize(260, 260)
	tt.Frame()
	if st.lastAvailW >= wideW-100 {
		t.Fatalf("narrowing viewport did not re-sync chip availW: before=%v after=%v", wideW, st.lastAvailW)
	}

	// 切深色主题：0 重建且 LiveComposerTheme + CodeBlock spans 实时切换至深色文字色。
	darkSig.Set(true)
	tt.Advance(20 * time.Millisecond)
	tt.Frame()
	if mounts != 1 {
		t.Fatalf("theme switch must not remount richinput: mounts=%d", mounts)
	}
	gotCol := st.renderPalette.Ink
	wantDark := theme.Compute(true, theme.AccentBlue, 0.5).Ink
	if gotCol != wantDark {
		t.Fatalf("richinput renderPalette did not update to dark ink: got=%+v want=%+v", gotCol, wantDark)
	}
	// 验证 LiveComposerTheme 使用 s.Palette 语义令牌而非静态 RGB。
	lt := LiveComposerTheme(14, "monospace", 13)
	if lt.Caret != mygostyle.Palette.Text || lt.Selection != mygostyle.Palette.Selection {
		t.Fatalf("LiveComposerTheme must bind Caret/Selection to s.Palette tokens")
	}
	assertCleanReactive(t, tt)
}

func TestEditorBaseSingleLineHeightBoundPlainUnsetAndSpanKeyColors(t *testing.T) {
	// 1. 验证统一 EditorBase + s.MinHeight(0) 下单行输入不被 baseEditorStyle 的 MinHeight(40) 撑高。
	pal := theme.Compute(false, theme.AccentBlue, 0.5)
	palSig := ui.NewSignal(pal)
	var st State
	val := ui.NewSignal("one line")
	tt := ui.NewTester(func() {
		theme.Bind(palSig)
		View(&st, val, palSig, Options{
			Key:       "single-line",
			Label:     func() string { return "single-line-editor" },
			MinLines:  1,
			MaxLines:  4,
			PadTop:    10,
			PadRight:  16,
			PadBottom: 10,
			PadLeft:   16,
		})
	}, 420, 200)
	defer tt.Close()
	tt.Frame()
	tt.Frame()

	rect, ok := tt.Find("single-line-editor")
	if !ok {
		t.Fatal("single-line-editor not found")
	}
	if rect.W != 420 {
		t.Fatalf("EditorBase with padX must span full width 420, got %+v", rect)
	}
	if rect.H >= 35 {
		t.Fatalf("single-line EditorBase must honor s.MinHeight(0) instead of default 40px, got height=%.1f", rect.H)
	}

	// 2. 验证 theme.IsBound() 下 styleEditorSpans 保持普通正文颜色为 unset，而未绑定态回退静态 Ink。
	boundOut := styleEditorSpans(nil, st.EnsureDoc(), &st, pal, pal, true, "monospace", nil, 0, richtext.ParagraphStyle{}, []ui.Span{{Text: "plain body"}})
	if got := mygostyle.Resolve(boundOut[0].Style).TextColor(); got.IsSet() {
		t.Fatalf("bound theme plain body text must remain unset, got %+v", got)
	}
	unboundOut := styleEditorSpans(nil, st.EnsureDoc(), &st, pal, pal, false, "monospace", nil, 0, richtext.ParagraphStyle{}, []ui.Span{{Text: "plain body"}})
	if got := mygostyle.Resolve(unboundOut[0].Style).TextColor(); got != pal.Ink {
		t.Fatalf("unbound theme plain body text = %+v, want %+v", got, pal.Ink)
	}

	// 3. 验证仅变更 InkFaint 或 InkMuted（其余字段相同）时仍能驱动 Spans 重算而不漏刷。
	val.Set("**syntax** ~~strike~~")
	tt.Frame()
	baseCalls := 0
	var stKey State
	valKey := ui.NewSignal("**hi**")
	palKey := ui.NewSignal(pal)
	ttKey := ui.NewTester(func() {
		View(&stKey, valKey, palKey, Options{
			Key: "span-key-colors",
			TokenMatcher: func(int, richtext.ParagraphStyle, string) []TokenSpan {
				baseCalls++
				return nil
			},
		})
	}, 360, 180)
	defer ttKey.Close()
	ttKey.Frame()
	afterInit := baseCalls

	nextFaint := pal
	nextFaint.InkFaint = mygostyle.RGB(111, 122, 133)
	palKey.Set(nextFaint)
	ttKey.Frame()
	if baseCalls <= afterInit {
		t.Fatalf("changing InkFaint alone must trigger spans recompute: before=%d after=%d", afterInit, baseCalls)
	}
	afterFaint := baseCalls

	nextMuted := nextFaint
	nextMuted.InkMuted = mygostyle.RGB(88, 99, 110)
	palKey.Set(nextMuted)
	ttKey.Frame()
	if baseCalls <= afterFaint {
		t.Fatalf("changing InkMuted alone must trigger spans recompute: before=%d after=%d", afterFaint, baseCalls)
	}
	afterMuted := baseCalls

	nextRXS := nextMuted
	nextRXS.RXS = nextMuted.RXS + 3
	palKey.Set(nextRXS)
	ttKey.Frame()
	if baseCalls <= afterMuted {
		t.Fatalf("changing RXS alone must trigger spans recompute: before=%d after=%d", afterMuted, baseCalls)
	}
	assertCleanReactive(t, tt)
	assertCleanReactive(t, ttKey)
}
