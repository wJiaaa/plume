package markdown

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func inlineSpans(st *viewState) []ui.Span {
	var spans []ui.Span
	for _, n := range st.elems {
		if n.row == nil || n.row.pass != st.pass {
			continue
		}
		for _, piece := range n.row.para.Pieces {
			spans = append(spans, piece.Spans...)
		}
	}
	return spans
}

func spanText(st *viewState, text string) *ui.Span {
	spans := inlineSpans(st)
	for i := range spans {
		if spans[i].Text == text {
			return &spans[i]
		}
	}
	return nil
}

func TestInlineHTMLStyles(t *testing.T) {
	th := &Theme{
		Deleted:     style.RGB(180, 20, 30),
		Mark:        style.RGB(250, 220, 80),
		Kbd:         style.RGB(230, 230, 230),
		KbdPaddingX: 4,
	}
	o := &Options{Theme: func() *Theme { return th }}
	var v *ViewElement
	tt := ui.NewTester(func() {
		v = View("<del>gone</del> <mark>marked</mark> <sup>2</sup> <sub>n</sub> <kbd>Cmd</kbd>", o)
	}, 600, 120)
	st := v.st

	gone := spanText(st, "gone")
	marked := spanText(st, "marked")
	sup := spanText(st, "2")
	sub := spanText(st, "n")
	kbd := spanText(st, "Cmd")
	if gone == nil || marked == nil || sup == nil || sub == nil || kbd == nil {
		t.Fatalf("missing styled spans: %v", inlineSpans(st))
	}
	rg := style.Resolve(gone.Style)
	if !rg.Strikethrough() || rg.TextColor() != th.Deleted {
		t.Errorf("deleted span = %+v", *gone)
	}
	rm := style.Resolve(marked.Style)
	if rm.Background() != th.Mark || rm.Radius() == 0 || rm.Padding().Left == 0 {
		t.Errorf("mark span = %+v", *marked)
	}
	rsup := style.Resolve(sup.Style)
	if rsup.BaselineShift() <= 0 || rsup.FontSize() >= st.th.FontSize {
		t.Errorf("sup span = %+v", *sup)
	}
	rsub := style.Resolve(sub.Style)
	if rsub.BaselineShift() >= 0 || rsub.FontSize() >= st.th.FontSize {
		t.Errorf("sub span = %+v", *sub)
	}
	rkbd := style.Resolve(kbd.Style)
	if rkbd.Background() != th.Kbd || rkbd.FontSize() >= st.th.FontSize || rkbd.Padding().Left != th.KbdPaddingX {
		t.Errorf("kbd span = %+v", *kbd)
	}
	assertCleanTester(t, tt)
}

func TestStripEmojiOnlyChangesOrdinaryText(t *testing.T) {
	src := "🤖 ready 🎉\nnext → ✓ `keep 🎉` [docs 🎉](https://example.com/🎉)"
	o := &Options{StripEmoji: true}
	var v *ViewElement
	tt := ui.NewTester(func() {
		v = View(src, o)
	}, 700, 160)
	st := v.st
	var got strings.Builder
	for _, span := range inlineSpans(st) {
		got.WriteString(span.Text)
	}
	if strings.Contains(got.String(), "🤖") || strings.Count(got.String(), "🎉") != 1 {
		t.Fatalf("ordinary text retained emoji: %q", got.String())
	}
	if !strings.Contains(got.String(), "keep 🎉") || !strings.Contains(got.String(), "docs") {
		t.Fatalf("代码或链接正文显示异常：%q", got.String())
	}
	linkFound := false
	for _, in := range st.doc.Inlines(1) {
		if in.Dest == "https://example.com/🎉" {
			linkFound = true
		}
	}
	if !linkFound {
		t.Fatal("清理可见文字不应改写链接目的地")
	}
	if !strings.Contains(got.String(), "→") || !strings.Contains(got.String(), "✓") {
		t.Fatalf("typographic symbols were stripped: %q", got.String())
	}
	assertCleanTester(t, tt)
}

func TestHeadingInlineCodeUsesHeadingScale(t *testing.T) {
	var v *ViewElement
	tt := ui.NewTester(func() {
		v = View("# **title** `code`", nil)
	}, 500, 100)
	st := v.st
	title := spanText(st, "title")
	code := spanText(st, "code")
	if title == nil || code == nil {
		t.Fatalf("missing heading spans: %v", inlineSpans(st))
	}
	if got := int(style.Resolve(title.Style).FontWeight()); got != st.th.Headings[0].Weight {
		t.Errorf("heading strong weight = %d, want %d", got, st.th.Headings[0].Weight)
	}
	want := st.th.FontSize * st.th.Headings[0].Size * 0.85
	if got := style.Resolve(code.Style).FontSize(); got != want {
		t.Errorf("heading code size = %v, want %v", got, want)
	}
	assertCleanTester(t, tt)
}

func TestHardBreaksOptionRendersSoftBreakAsNewline(t *testing.T) {
	src := "line one\nline two\nline three"
	var softBox, hardBox ui.Element
	tt := ui.NewTester(func() {
		ui.Column().Style(style.Width(600)).Children(func() {
			softBox = ui.Box().Style(style.Width(style.Fill)).Children(func() { View(src, &Options{HardBreaks: false}) })
			hardBox = ui.Box().Style(style.Width(style.Fill)).Children(func() { View(src, &Options{HardBreaks: true}) })
		})
	}, 600, 300)
	tt.Frame()
	if !(hardBox.Bounds().H > softBox.Bounds().H*2.2) {
		t.Fatalf("HardBreaks=true 应将三行软换行渲染为三行高度：softH=%.1f hardH=%.1f", softBox.Bounds().H, hardBox.Bounds().H)
	}
	assertCleanTester(t, tt)
}

func TestKbdBorderObjectCodeRadiusAndFileLinkEllipsis(t *testing.T) {
	th := &Theme{
		FontSize:         14,
		CodeRadius:       6,
		Kbd:              style.RGB(240, 240, 240),
		KbdBorder:        style.RGB(200, 200, 200),
		KbdRadius:        6,
		FileLinkMaxWidth: 12,
	}
	var v *ViewElement
	opts := &Options{
		Theme: func() *Theme { return th },
		FileLink: func(dest, label string) (FileLink, bool) {
			return FileLink{Label: "very_long_filename_for_file_chip_ellipsis_check.go", Line: ":42"}, true
		},
	}
	src := "Press <kbd>Cmd</kbd> with `code_val` and [x](foo.go)."
	tt := ui.NewTester(func() { v = View(src, opts) }, 700, 160)
	tt.Frame()

	codeSp := spanText(v.st, "code_val")
	if codeSp == nil || style.Resolve(codeSp.Style).Radius() != 6 {
		t.Fatalf("行内代码应使用 CodeRadius=6，got=%+v", codeSp)
	}
	paraRow := v.st.root.kids.Peek()[0]
	if len(paraRow.para.Objects) == 0 {
		t.Fatalf("设置 KbdBorder 时 <kbd> 应渲染为自绘键帽 InlineObject")
	}
	copied := v.st.copyText([]ui.SelectedText{{Element: paraRow.textEl, Text: paraPlainText(&paraRow.para), Start: 0, End: paraRow.para.Runes}})
	if !strings.Contains(copied, "Cmd") {
		t.Fatalf("实体键帽纯文本复制应完整保留按键字符 Cmd，got=%q", copied)
	}
	if !tt.HasText(":42") || !tt.HasText("…") {
		t.Fatalf("超长文件签应截断文件名并完整保留行号 :42，texts=%q", tt.Texts())
	}
	assertCleanTester(t, tt)
}

func TestFileLinkUnderlineHoverAndTaskCheckboxRadius(t *testing.T) {
	th := &Theme{
		FontSize:       14,
		LineHeight:     1.6,
		Link:           style.RGB(51, 156, 255),
		LinkUnderline:  0.4,
		Checkbox:       style.RGB(62, 207, 142),
		CheckboxBorder: style.RGB(200, 200, 200),
		CheckboxRadius: 6,
		CheckboxSize:   13,
	}
	var v *ViewElement
	opts := &Options{
		Theme: func() *Theme { return th },
		FileLink: func(dest, label string) (FileLink, bool) {
			if dest == "chip.go" {
				return FileLink{Label: "chip.go", Line: ":9"}, true
			}
			return FileLink{}, false
		},
	}
	src := "[chip.go](chip.go)\n\n[web](https://example.com)\n\n- [x] done task\n"
	tt := ui.NewTester(func() {
		ui.Current().Root().Style(style.Background(style.RGB(255, 255, 255)))
		v = View(src, opts)
	}, 640, 220)
	tt.Frame()

	// 1. 核对文件签具备 pieceFileLink 标记且 :9 行号使用淡化强调色 + tnum。
	paraRow := v.st.root.kids.Peek()[0]
	var foundFileChip bool
	for _, pc := range paraRow.pieces.Peek() {
		if pc.kind&pieceFileLink != 0 {
			foundFileChip = true
			spans := pc.cur
			if len(spans) < 2 || spans[1].Text != ":9" {
				t.Fatalf("文件签应拆出独立行号 span，got=%+v", spans)
			}
			if gotCol := style.Resolve(spans[1].Style).TextColor(); gotCol != th.Link.Alpha(0.7) {
				t.Fatalf("文件签行号应使用 0.7 透明度强调色，got=%+v want=%+v", gotCol, th.Link.Alpha(0.7))
			}
		}
	}
	if !foundFileChip {
		t.Fatalf("文件签未打上 pieceFileLink 标记")
	}

	// 2. 像素验证：普通外链静止态有淡下划线，文件签静止态无下划线、悬停后浮现蓝色下划线。
	chipRect, ok := tt.Find("chip.go:9")
	if !ok {
		t.Fatalf("找不到文件签 chip.go:9，texts=%q", tt.Texts())
	}
	webRect, ok := tt.Find("web")
	if !ok {
		t.Fatalf("找不到普通外链 web，texts=%q", tt.Texts())
	}
	sampleBlueUnderline := func(rect ui.Rect) int {
		img := tt.Image()
		b := img.Bounds()
		x0 := max(b.Min.X, int(rect.X)+1)
		x1 := min(b.Max.X, int(rect.X)+80)
		// 下划线位于文字基线下 3px（约在 22.4px 行框的 y=18..22 区域）。
		y0 := max(b.Min.Y, int(rect.Y+rect.H)-4)
		y1 := min(b.Max.Y, int(rect.Y+rect.H)+2)
		hits := 0
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				r, g, bl, _ := img.At(x, y).RGBA()
				if bl>>8 > (r>>8)+20 && bl>>8 > 140 && g>>8 > 100 {
					hits++
				}
			}
		}
		return hits
	}
	restBlue := sampleBlueUnderline(chipRect)
	webRestBlue := sampleBlueUnderline(webRect)
	if webRestBlue <= restBlue {
		t.Fatalf("普通外链静止态应比无下划线文件签多出下划线像素：webRestBlue=%d restBlue=%d", webRestBlue, restBlue)
	}
	tt.MoveTo(ui.Point{X: chipRect.X + 18, Y: chipRect.Y + chipRect.H/2})
	tt.Frame()
	hoverBlue := sampleBlueUnderline(chipRect)
	if hoverBlue <= restBlue+20 {
		t.Fatalf("文件签悬停态应浮现 1px 蓝色下划线：restBlue=%d hoverBlue=%d rect=%+v", restBlue, hoverBlue, chipRect)
	}

	// 3. 验证任务复选框使用 6px 圆角（13x13 框内为绿色、最外角像素保持白色圆角裁切）。
	if v.st.th.CheckboxRadius != 6 {
		t.Fatalf("CheckboxRadius 应解析为 6，got=%v", v.st.th.CheckboxRadius)
	}
	cbRect, ok := tt.Find("done task")
	if !ok {
		t.Fatalf("找不到任务复选框 done task")
	}
	if cbRect.W != 13 || cbRect.H != 13 {
		t.Fatalf("任务复选框尺寸应为 13x13，got=%+v", cbRect)
	}
	img := tt.Image()
	b := img.Bounds()
	greenPixels := 0
	for y := max(b.Min.Y, int(cbRect.Y)); y < min(b.Max.Y, int(cbRect.Y+cbRect.H)); y++ {
		for x := max(b.Min.X, int(cbRect.X)); x < min(b.Max.X, int(cbRect.X+cbRect.W)); x++ {
			r, g, bl, _ := img.At(x, y).RGBA()
			if g>>8 > (r>>8)+40 && g>>8 > 150 && bl>>8 < 180 {
				greenPixels++
			}
		}
	}
	if greenPixels < 40 {
		t.Fatalf("任务复选框内部应渲染绿色勾选底色，greenPixels=%d cbRect=%+v", greenPixels, cbRect)
	}
	// 检查左上角最外像素（x0, y0）被 6px 圆角裁切为底色白，不是直角绿色。
	cr, cg, cbl, _ := img.At(int(cbRect.X), int(cbRect.Y)).RGBA()
	if cr>>8 < 230 || cg>>8 < 230 || cbl>>8 < 230 {
		t.Fatalf("6px 圆角任务复选框左上角像素应保持底色白，实际 rgb=(%d,%d,%d)", cr>>8, cg>>8, cbl>>8)
	}
	assertCleanTester(t, tt)
}

func TestInlineCodeSymmetricPaddingAfterCJKPunctuation(t *testing.T) {
	// 回归验证 mygo-coretext-cjk-punct.patch：macOS 默认系统 UI 字体（.PingFangUITextSC）下，
	// 中文停顿标点（：、，、、等）紧接非系统代码字体（如 Menlo / Maple Mono）时，行内代码胶囊左右内边距应保持对称。
	th := &Theme{
		FontSize:           14,
		LineHeight:         1.68,
		CodeFont:           `Menlo, "PingFang SC", monospace`,
		CodeSize:           0.86,
		CodePaddingX:       4,
		CodeRadius:         4,
		CodeRadiusExplicit: true,
		InlineCodeMargin:   0.18,
		Text:               style.RGB(235, 235, 235),
		Code:               style.RGB(235, 235, 235),
		CodeBackground:     style.RGB(52, 52, 52),
	}
	src := "- 外部第三方插件是否真的复用 `CapSSH`、`CapBrowser`、`CapWebPreview`，没有统计证据。\n" +
		"- `agy` 的回复开头有记录。\n\n" +
		"本轮耗时：`codex` 40.5 秒，`agy` 88.8 秒。原始账本在 `ledger.md`。\n"

	var v *ViewElement
	tt := ui.NewTester(func() {
		ui.Current().Root().Style(style.Background(style.RGB(25, 25, 25)))
		v = View(src, &Options{Theme: func() *Theme { return th }})
	}, 860, 220)
	tt.SetLocale("zh-CN")
	tt.Frame()

	img := tt.Image()
	b := img.Bounds()
	isBg := func(x, y int) bool {
		r, g, bl, _ := img.At(x, y).RGBA()
		return int(r>>8) <= 30 && int(g>>8) <= 30 && int(bl>>8) <= 30
	}
	isGlyph := func(x, y int) bool {
		r, g, bl, _ := img.At(x, y).RGBA()
		return int(r>>8) > 85 || int(g>>8) > 85 || int(bl>>8) > 85
	}

	type pillMetric struct {
		x0, x1, w, padL, padR int
	}
	var bands [][2]int
	inBand, startY := false, 0
	for y := b.Min.Y; y < b.Max.Y; y++ {
		cnt := 0
		for x := b.Min.X; x < b.Max.X; x++ {
			if !isBg(x, y) && !isGlyph(x, y) {
				cnt++
			}
		}
		if cnt > 20 && !inBand {
			inBand, startY = true, y
		} else if cnt <= 20 && inBand {
			inBand = false
			if y-startY >= 10 {
				bands = append(bands, [2]int{startY, y - 1})
			}
		}
	}

	var pills []pillMetric
	for _, band := range bands {
		inPill, px0 := false, 0
		for x := b.Min.X; x < b.Max.X; x++ {
			colIn := true
			for y := band[0] + 4; y <= band[1]-4; y++ {
				if isBg(x, y) {
					colIn = false
					break
				}
			}
			if colIn && !inPill {
				inPill, px0 = true, x
			} else if !colIn && inPill {
				inPill = false
				px1 := x - 1
				if px1-px0 >= 12 {
					gx0, gx1 := -1, -1
					for gx := px0; gx <= px1; gx++ {
						for y := band[0]; y <= band[1]; y++ {
							if isGlyph(gx, y) {
								if gx0 == -1 {
									gx0 = gx
								}
								gx1 = gx
							}
						}
					}
					if gx0 >= 0 {
						pills = append(pills, pillMetric{
							x0: px0, x1: px1, w: px1 - px0 + 1,
							padL: gx0 - px0, padR: px1 - gx1,
						})
					}
				}
			}
		}
	}
	if len(pills) != 7 {
		t.Fatalf("应识别出 7 个行内代码胶囊，实际=%d pills=%+v", len(pills), pills)
	}
	for i, pm := range pills {
		diff := pm.padR - pm.padL
		if diff < -2 || diff > 2 {
			t.Fatalf("第 %d 个行内代码胶囊左右内边距不对称（padL=%d padR=%d diff=%+d w=%d）；若直接跑裸 go test 请改经 scripts/build/mygo_locale.py 运行",
				i, pm.padL, pm.padR, diff, pm.w)
		}
	}
	// 第 4 个（列表首 `agy`）与第 6 个（逗号后 `agy`）同字同字号，胶囊宽度应一致。
	if dw := pills[5].w - pills[3].w; dw < -1 || dw > 1 {
		t.Fatalf("相同行内代码 agy 在行首与中文逗号后的胶囊宽度不一致：lineStart=%d afterComma=%d；若直接跑裸 go test 请改经 scripts/build/mygo_locale.py 运行",
			pills[3].w, pills[5].w)
	}
	// 复制纯文本不得泄露内部占位符 U+FFFC。
	for _, r := range v.st.root.kids.Peek() {
		if r.textEl.Valid() {
			copied := v.st.copyText([]ui.SelectedText{{Element: r.textEl, Text: paraPlainText(&r.para), Start: 0, End: r.para.Runes}})
			if strings.ContainsRune(copied, '\uFFFC') {
				t.Fatalf("复制文本不应泄露内部占位字符：%q", copied)
			}
		}
	}
	assertCleanTester(t, tt)

	// 极窄宽度换行冒烟：确保中文标点后的 0 宽隔离符不会产生空行或崩溃。
	narrowTT := ui.NewTester(func() {
		View("时：`codex` 4，完：`agy` 8。", &Options{Theme: func() *Theme { return th }})
	}, 28, 220)
	narrowTT.SetLocale("zh-CN")
	narrowTT.Frame()
	if !narrowTT.HasText("codex") || !narrowTT.HasText("agy") {
		t.Fatalf("极窄宽度折行后文本缺失：%q", narrowTT.Texts())
	}
	assertCleanTester(t, narrowTT)
}

func TestCodeFileLinkLineSharesSinglePill(t *testing.T) {
	th := &Theme{
		FontSize:           14,
		LineHeight:         1.68,
		CodeFont:           `Menlo, "PingFang SC", monospace`,
		CodeSize:           0.86,
		CodePaddingX:       4,
		CodeRadius:         5,
		CodeRadiusExplicit: true,
		InlineCodeMargin:   0.18,
		LinkUnderline:      0.4,
		Text:               style.RGB(30, 30, 30),
		Link:               style.RGB(20, 120, 240),
		Code:               style.RGB(30, 30, 30),
		CodeBackground:     style.RGB(220, 224, 232),
	}
	var v *ViewElement
	var clicked []string
	opts := &Options{
		Theme:  func() *Theme { return th },
		OnLink: func(dest string) { clicked = append(clicked, dest) },
		CodeLink: func(code string) (string, bool) {
			if strings.Contains(code, ".go:") {
				return "file:" + code, true
			}
			return "", false
		},
		FileLink: func(dest, label string) (FileLink, bool) {
			switch dest {
			case "file:internal/types.go:323":
				return FileLink{Label: "types.go", Line: ":323"}, true
			case "file:a.go:1":
				return FileLink{Label: "a.go", Line: ":1"}, true
			case "file:b.go:2":
				return FileLink{Label: "b.go", Line: ":2"}, true
			default:
				return FileLink{}, false
			}
		},
	}
	// 仅首条作为单条像素连续性验证，另构造独立段落验证单胶囊无断缝。
	tt := ui.NewTester(func() {
		ui.Current().Root().Style(style.Background(style.RGB(255, 255, 255)))
		v = View("定 28 项。`internal/types.go:323` 也确。\n\n[a](file:a.go:1)[b](file:b.go:2)", opts)
	}, 640, 160)
	tt.SetLocale("zh-CN")
	tt.Frame()

	// 1. 第一段：`types.go` 与 `:323` 共享同一个非零 Box，且统一为无灰底、正文比例字的文件签样式。
	para0 := v.st.root.kids.Peek()[0]
	var typesBox uint32
	for _, pc := range para0.pieces.Peek() {
		if pc.kind&pieceFileLink != 0 {
			spans := pc.cur
			if len(spans) != 2 || spans[0].Text != "types.go" || spans[1].Text != ":323" {
				t.Fatalf("文件签应拆为 types.go 与 :323，got=%+v", spans)
			}
			if spans[0].Box == 0 || spans[0].Box != spans[1].Box {
				t.Fatalf("文件名与行号应共享同一非零 Box，got=%d vs %d", spans[0].Box, spans[1].Box)
			}
			for _, sp := range spans {
				rs := style.Resolve(sp.Style)
				if rs.Background().IsSet() {
					t.Fatalf("反引号文件签应与普通文件链接统一去掉灰底盒，got bg=%+v", rs.Background())
				}
				if rs.Font() == th.CodeFont {
					t.Fatalf("反引号文件签应使用正文比例字体而非等宽字体，got font=%q", rs.Font())
				}
			}
			typesBox = spans[0].Box
		}
	}
	if typesBox == 0 {
		t.Fatal("未找到 types.go:323 文件签")
	}

	// 2. 第二段：紧邻的两个文件链接必须分配不同 Box，互不串并。
	para1 := v.st.root.kids.Peek()[1]
	var boxes []uint32
	for _, pc := range para1.pieces.Peek() {
		if pc.kind&pieceFileLink != 0 {
			spans := pc.cur
			if len(spans) != 2 || spans[0].Box == 0 || spans[0].Box != spans[1].Box {
				t.Fatalf("相邻文件签内部应共享非零 Box，got=%+v", spans)
			}
			boxes = append(boxes, spans[0].Box)
		}
	}
	if len(boxes) != 2 || boxes[0] == boxes[1] {
		t.Fatalf("相邻两个文件签应有不同 Box 编号，got=%v", boxes)
	}

	// 3. 像素验证：第一段中 `types.go:323` 不得绘制灰底胶囊背景（字隙像素保持纯白底色）。
	chipInfo, ok := tt.AccessByRole(ui.RoleLink, "types.go:323")
	if !ok {
		t.Fatalf("找不到渲染后的 types.go:323 链接节点，texts=%q", tt.Texts())
	}
	chipRect := chipInfo.Bounds
	img := tt.Image()
	b := img.Bounds()
	isCodeBg := func(x, y int) bool {
		r, g, bl, _ := img.At(x, y).RGBA()
		dr := int(r>>8) - int(th.CodeBackground.R)
		dg := int(g>>8) - int(th.CodeBackground.G)
		db := int(bl>>8) - int(th.CodeBackground.B)
		return dr >= -6 && dr <= 6 && dg >= -6 && dg <= 6 && db >= -6 && db <= 6
	}
	yMid := int(chipRect.Y + chipRect.H/2)
	yTop := max(b.Min.Y, yMid-3)
	yBot := min(b.Max.Y-1, yMid+3)
	x0 := max(b.Min.X, int(chipRect.X))
	x1 := min(b.Max.X-1, int(chipRect.X+chipRect.W))
	codeBgHits := 0
	for x := x0; x <= x1; x++ {
		for y := yTop; y <= yBot; y++ {
			if isCodeBg(x, y) {
				codeBgHits++
			}
		}
	}
	if codeBgHits > 8 {
		t.Fatalf("反引号文件签不应渲染行内代码灰底胶囊：codeBgHits=%d（rect=%+v）", codeBgHits, chipRect)
	}

	// 4. 悬停下划线像素验证：悬停在左半边 `types.go` 时，右半边 `:323` 下方也必须同步浮现蓝色下划线；
	//    反过来悬停在 `:323` 时，左半边 `types.go` 也必须有下划线。
	countUnderlineBlue := func(rx0, rx1 int) int {
		frame := tt.Image()
		fb := frame.Bounds()
		ux0 := max(fb.Min.X, rx0)
		ux1 := min(fb.Max.X, rx1)
		uy0 := max(fb.Min.Y, int(chipRect.Y+chipRect.H)-6)
		uy1 := min(fb.Max.Y, int(chipRect.Y+chipRect.H)+1)
		hits := 0
		for y := uy0; y < uy1; y++ {
			for x := ux0; x < ux1; x++ {
				r, _, bl, _ := frame.At(x, y).RGBA()
				if bl>>8 > (r>>8)+40 && bl>>8 > 160 {
					hits++
				}
			}
		}
		return hits
	}
	splitX := int(chipRect.X + chipRect.W*0.66)
	leftStart, rightEnd := int(chipRect.X)+4, int(chipRect.X+chipRect.W)-4
	restLeft := countUnderlineBlue(leftStart, splitX)
	restRight := countUnderlineBlue(splitX, rightEnd)

	tt.MoveTo(ui.Point{X: chipRect.X + 16, Y: chipRect.Y + chipRect.H/2})
	tt.Frame()
	leftHoverLeft := countUnderlineBlue(leftStart, splitX)
	leftHoverRight := countUnderlineBlue(splitX, rightEnd)
	if leftHoverLeft <= restLeft+10 || leftHoverRight <= restRight+10 {
		t.Fatalf("悬停 types.go 时整条文件签（含 :323）应同步显示下划线：rest=(%d,%d) hover=(%d,%d) rect=%+v；若直接跑裸 go test 请改经 scripts/build/mygo_locale.py 运行",
			restLeft, restRight, leftHoverLeft, leftHoverRight, chipRect)
	}

	tt.MoveTo(ui.Point{X: chipRect.X + chipRect.W - 10, Y: chipRect.Y + chipRect.H/2})
	tt.Frame()
	rightHoverLeft := countUnderlineBlue(leftStart, splitX)
	rightHoverRight := countUnderlineBlue(splitX, rightEnd)
	if rightHoverLeft <= restLeft+10 || rightHoverRight <= restRight+10 {
		t.Fatalf("悬停 :323 时整条文件签（含 types.go）应同步显示下划线：rest=(%d,%d) hover=(%d,%d) rect=%+v",
			restLeft, restRight, rightHoverLeft, rightHoverRight, chipRect)
	}

	// 5. 点击验证：点击 :323 右半边也能正常触发整条链接。
	tt.ClickAt(ui.Point{X: chipRect.X + chipRect.W - 10, Y: chipRect.Y + chipRect.H/2})
	tt.Frame()
	if len(clicked) != 1 || clicked[0] != "file:internal/types.go:323" {
		t.Fatalf("点击 :323 应触发整条文件链接，got=%v", clicked)
	}
	assertCleanTester(t, tt)
}
