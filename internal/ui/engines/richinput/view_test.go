package richinput

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"

	"plume/internal/ui/tokens/theme"
)

func typeRunes(tt *ui.Tester, s string) {
	for _, r := range s {
		tt.Type(string(r))
	}
}

func TestComposerThemeLightDarkAndMix(t *testing.T) {
	light := theme.Compute(false, ui.Hex("#339cff"), 0.5)
	dark := theme.Compute(true, ui.Hex("#339cff"), 0.5)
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
	val := ""
	p := theme.Compute(false, ui.Hex("#339cff"), 0.5)

	var submits []bool
	pasteImages := 0
	interceptPaste := false

	tt := ui.NewTester(func(c *ui.Context) {
		st.SyncExternal(&val)
		View(c, &st, &val, p, Options{
			Key:         "composer-test",
			Placeholder: "Ask anything...",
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
	if !paras[4].Style.CodeBlock || CodeBlockLang(paras[4].Style.ID) != "go" {
		t.Fatalf("para 4 codeblock style = %+v, want CodeBlock lang:go", paras[4].Style)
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
		if !strings.Contains(val, sub) {
			t.Fatalf("synced Markdown missing %q:\n%s", sub, val)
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
}

func TestViewHeightGrowsAndDarkThemeAndLinkClick(t *testing.T) {
	var st State
	val := ""
	dark := false
	var handle ui.Handle

	tt := ui.NewTester(func(c *ui.Context) {
		p := theme.Compute(dark, ui.Hex("#339cff"), 0.5)
		st.SyncExternal(&val)
		View(c, &st, &val, p, Options{
			Key:       "grow-test",
			Label:     "grow-editor",
			MinLines:  2,
			MaxLines:  5,
			PadTop:    10,
			PadRight:  10,
			PadBottom: 10,
			PadLeft:   10,
			Handle:    &handle,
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
	tt.ClickAt(4, 4)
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

	if st.LastHeight <= initialH {
		t.Fatalf("expected height to grow with lines: initial=%.1f current=%.1f", initialH, st.LastHeight)
	}
	maxExpected := float32(5) * defaultFontSize * defaultLineHeight
	if st.LastHeight > maxExpected+0.5 {
		t.Fatalf("height %.1f exceeded MaxLines clamp %.1f", st.LastHeight, maxExpected)
	}

	// 切换深色主题无报错渲染。
	dark = true
	tt.Frame()
	if img := tt.Image(); img == nil || img.Bounds().Dx() != 480 {
		t.Fatalf("dark theme render failed")
	}

	// 普通单击链接不打开浏览器，按住 Cmd 单击链接才调用 OpenURL。
	val = "[Plume](https://example.com)"
	tt.Frame()
	tt.ClickAt(24, 18)
	if opened := tt.OpenedURLs(); len(opened) != 0 {
		t.Fatalf("plain click should not open URL, got %v", opened)
	}
	// 推进虚拟时钟，避免连续同点单击被识别为双击选词。
	tt.Advance(time.Second)
	tt.ClickAtWith(ui.Cmd, 24, 18)
	if opened := tt.OpenedURLs(); len(opened) != 1 || opened[0] != "https://example.com" {
		t.Fatalf("Cmd+Click should open URL, got %v", opened)
	}
}

func TestViewBoldShiftEnterDoesNotBleedToNextLine(t *testing.T) {
	var st State
	val := ""
	p := theme.Compute(false, ui.Hex("#339cff"), 0.5)

	tt := ui.NewTester(func(c *ui.Context) {
		st.SyncExternal(&val)
		View(c, &st, &val, p, Options{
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
	if val != want {
		t.Fatalf("format bled into next line:\nwant: %q\ngot:  %q", want, val)
	}
}
