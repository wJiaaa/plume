// render_refresh_test.go 覆盖 Markdown 主题原地刷新、块级 Hook 失效键、流式追加、表格链接变化、语言与图库隔离。
package markdown

import (
	"context"
	"image"
	"image/color"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"
)

func refreshSolidBitmap(w, h int, col color.NRGBA) *ui.Bitmap {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetNRGBA(x, y, col)
		}
	}
	return ui.NewBitmap(img)
}

func refreshSampleAvgLuma(img *image.RGBA, r ui.Rect) float64 {
	if img == nil || r.W <= 0 || r.H <= 0 {
		return -1
	}
	b := img.Bounds()
	x0 := max(b.Min.X, int(r.X))
	y0 := max(b.Min.Y, int(r.Y))
	x1 := min(b.Max.X, int(r.X+r.W))
	y1 := min(b.Max.Y, int(r.Y+r.H))
	if x0 >= x1 || y0 >= y1 {
		return -1
	}
	var sum float64
	var count int
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			c := img.RGBAAt(x, y)
			sum += 0.299*float64(c.R) + 0.587*float64(c.G) + 0.114*float64(c.B)
			count++
		}
	}
	if count == 0 {
		return -1
	}
	return sum / float64(count)
}

func refreshCountColorInRect(img *image.RGBA, r ui.Rect, match func(color.RGBA) bool) int {
	if img == nil || r.W <= 0 || r.H <= 0 {
		return 0
	}
	b := img.Bounds()
	x0 := max(b.Min.X, int(r.X))
	y0 := max(b.Min.Y, int(r.Y))
	x1 := min(b.Max.X, int(r.X+r.W))
	y1 := min(b.Max.Y, int(r.Y+r.H))
	count := 0
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			if match(img.RGBAAt(x, y)) {
				count++
			}
		}
	}
	return count
}

func refreshDistinctTheme(dark bool) *Theme {
	base := DefaultTheme(ui.LightTheme())
	if dark {
		base = DefaultTheme(ui.DarkTheme())
	}
	th := *base
	if !dark {
		th.Text = style.RGB(24, 24, 28)
		th.Muted = style.RGB(110, 110, 120)
		th.Link = style.RGB(20, 95, 225)
		th.CodeBackground = style.RGB(238, 240, 246)
		th.CodeBlockBackground = style.RGB(244, 246, 250)
		th.CodeBlockBorder = style.RGB(205, 210, 222)
		th.TableBorder = style.RGB(200, 205, 215)
		th.TableHeader = style.RGB(235, 240, 250)
		th.TableStripe = style.RGB(246, 248, 252)
		th.Checkbox = style.RGB(25, 115, 230)
		th.CheckboxBorder = style.RGB(140, 145, 160)
		th.CodeColors.Text = style.RGB(30, 32, 38)
		th.CodeColors.Tokens[1].Color = style.RGB(180, 30, 90)
	} else {
		th.Text = style.RGB(236, 238, 242)
		th.Muted = style.RGB(150, 156, 170)
		th.Link = style.RGB(90, 215, 150)
		th.CodeBackground = style.RGB(26, 30, 40)
		th.CodeBlockBackground = style.RGB(18, 22, 30)
		th.CodeBlockBorder = style.RGB(56, 64, 80)
		th.TableBorder = style.RGB(60, 68, 84)
		th.TableHeader = style.RGB(28, 34, 46)
		th.TableStripe = style.RGB(22, 26, 36)
		th.Checkbox = style.RGB(45, 205, 130)
		th.CheckboxBorder = style.RGB(235, 185, 45)
		th.CodeColors.Text = style.RGB(228, 232, 240)
		th.CodeColors.Tokens[1].Color = style.RGB(110, 220, 245)
	}
	return &th
}

func TestMarkdownThemeFlipUpdatesCodeTableImageAndCheckboxInPlace(t *testing.T) {
	darkSig := ui.NewSignal(false)
	lightTh := refreshDistinctTheme(false)
	darkTh := refreshDistinctTheme(true)

	doc := strings.Join([]string{
		"```go",
		"package demo",
		"func main() {}",
		"```",
		"",
		"| ColA | ColB |",
		"| --- | --- |",
		"| row1 | val1 |",
		"| row2 | val2 |",
		"",
		"![RemoteBtn](https://example.com/pic.png)",
		"",
		"![LocalWait](missing.png)",
		"",
		"- [x] CheckedTask",
		"- [ ] UncheckedTask",
	}, "\n")

	opts := &Options{
		Theme: func() *Theme {
			if darkSig.Get() {
				return darkTh
			}
			return lightTh
		},
	}

	var ve *ViewElement
	tt := ui.NewTester(func() {
		ui.Column().Style(
			style.Width(style.Fill), style.Height(style.Fill), style.Padding(12),
			style.Background(func() style.Color {
				if darkSig.Get() {
					return style.RGB(12, 14, 20)
				}
				return style.RGB(255, 255, 255)
			}),
		).Children(func() {
			ve = View(doc, opts)
		})
	}, 640, 720)
	defer tt.Close()
	tt.Frame()

	codeBox, okCode := tt.AccessByRole(ui.RoleGroup, "Code, go")
	if !okCode {
		t.Fatalf("找不到代码块节点，texts=%q", tt.Texts())
	}
	tableEl, okTable := tt.AccessByRole(ui.RoleTable, "")
	if !okTable {
		t.Fatalf("找不到表格节点，texts=%q", tt.Texts())
	}
	remoteBtn, okRemote := tt.AccessByRole(ui.RoleButton, "RemoteBtn")
	if !okRemote {
		t.Fatalf("找不到远程图片降级按钮，texts=%q", tt.Texts())
	}
	placeholderEl, okPlaceholder := tt.AccessByRole(ui.RoleImage, "LocalWait")
	if !okPlaceholder {
		t.Fatalf("找不到图片占位容器，texts=%q", tt.Texts())
	}
	checkedEl, okChecked := tt.AccessByRole(ui.RoleCheckBox, "CheckedTask")
	if !okChecked {
		t.Fatalf("找不到已勾选复选框，texts=%q", tt.Texts())
	}

	// 记录浅色下的代码块块指针与像素亮度。
	var codeRowBefore *blockRow
	for _, k := range ve.st.root.kids.Peek() {
		if k.key.kind == parser.CodeBlock {
			codeRowBefore = k
			break
		}
	}
	if codeRowBefore == nil || codeRowBefore.code == nil {
		t.Fatal("未找到代码块 blockRow")
	}
	lightCodeSpans := codeRowBefore.code.chunks[0].spans.Peek()
	var lightCodeFirstCol style.Color
	for _, sp := range lightCodeSpans {
		if c := style.Resolve(sp.Style).TextColor(); c.IsSet() {
			lightCodeFirstCol = c
			break
		}
	}

	lightImg := tt.Image()
	lightCodeLuma := refreshSampleAvgLuma(lightImg, codeBox.Bounds)
	lightTableLuma := refreshSampleAvgLuma(lightImg, tableEl.Bounds)
	lightRemoteLuma := refreshSampleAvgLuma(lightImg, remoteBtn.Bounds)
	lightPlaceholderLuma := refreshSampleAvgLuma(lightImg, placeholderEl.Bounds)
	lightCheckedBlue := refreshCountColorInRect(lightImg, checkedEl.Bounds, func(c color.RGBA) bool {
		return int(c.B) > int(c.G)+30 && int(c.B) > int(c.R)+60
	})
	if lightCodeLuma < 180 || lightTableLuma < 180 || lightRemoteLuma < 180 || lightPlaceholderLuma < 180 {
		t.Fatalf("浅色基线亮度异常：code=%.1f table=%.1f remote=%.1f placeholder=%.1f",
			lightCodeLuma, lightTableLuma, lightRemoteLuma, lightPlaceholderLuma)
	}
	if lightCheckedBlue == 0 {
		t.Fatalf("浅色下已勾选复选框应渲染蓝色背景，got bluePixels=0 rect=%+v", checkedEl.Bounds)
	}

	// 翻转至深色主题：全部节点必须原位换肤且保持同一 blockRow 实例。
	darkSig.Set(true)
	tt.Frame()
	tt.Frame()

	var codeRowAfter *blockRow
	for _, k := range ve.st.root.kids.Peek() {
		if k.key.kind == parser.CodeBlock {
			codeRowAfter = k
			break
		}
	}
	if codeRowAfter != codeRowBefore {
		t.Fatalf("明暗翻转应原地换肤，不得重建代码块 blockRow：before=%p after=%p", codeRowBefore, codeRowAfter)
	}
	darkCodeSpans := codeRowAfter.code.chunks[0].spans.Peek()
	var darkCodeFirstCol style.Color
	for _, sp := range darkCodeSpans {
		if c := style.Resolve(sp.Style).TextColor(); c.IsSet() {
			darkCodeFirstCol = c
			break
		}
	}
	if darkCodeFirstCol == lightCodeFirstCol {
		t.Fatalf("明暗翻转后代码块高亮 Span 颜色未更新：light=%+v dark=%+v", lightCodeFirstCol, darkCodeFirstCol)
	}

	darkImg := tt.Image()
	darkCodeLuma := refreshSampleAvgLuma(darkImg, codeBox.Bounds)
	darkTableLuma := refreshSampleAvgLuma(darkImg, tableEl.Bounds)
	darkRemoteLuma := refreshSampleAvgLuma(darkImg, remoteBtn.Bounds)
	darkPlaceholderLuma := refreshSampleAvgLuma(darkImg, placeholderEl.Bounds)
	darkCheckedGreen := refreshCountColorInRect(darkImg, checkedEl.Bounds, func(c color.RGBA) bool {
		return int(c.G) > int(c.B)+20 && int(c.G) > int(c.R)+60
	})

	if darkCodeLuma > 90 {
		t.Fatalf("深色翻转后代码块卡片背景未刷新：lightLuma=%.1f darkLuma=%.1f", lightCodeLuma, darkCodeLuma)
	}
	if darkTableLuma > 90 {
		t.Fatalf("深色翻转后默认表格背景/边框未刷新：lightLuma=%.1f darkLuma=%.1f", lightTableLuma, darkTableLuma)
	}
	if darkRemoteLuma > 90 {
		t.Fatalf("深色翻转后远程图片降级按钮背景未刷新：lightLuma=%.1f darkLuma=%.1f", lightRemoteLuma, darkRemoteLuma)
	}
	if darkPlaceholderLuma > 90 {
		t.Fatalf("深色翻转后图片占位容器背景未刷新：lightLuma=%.1f darkLuma=%.1f", lightPlaceholderLuma, darkPlaceholderLuma)
	}
	if darkCheckedGreen == 0 {
		t.Fatalf("深色翻转后已勾选复选框背景应切为绿色，got greenPixels=0 rect=%+v", checkedEl.Bounds)
	}
	assertCleanTester(t, tt)
}

func TestMarkdownBlockHookStreamingFallbackTableLinkLocaleAndImageIsolation(t *testing.T) {
	// 场景覆盖：
	// 1. 同一块流式连续追加（Block Hook + HTML Hook + Math Hook）
	// 2. Block Hook 返回未处理（false）回退默认渲染并继续流式追加
	// 3. 表格链接变化（无 ResolveRevision 的动态 Resolve/LinkColor + ResolveScope 切换）触发自定义 Table Block Hook 刷新
	// 4. 中英文切换更新内置文案（复制按钮与无 alt 图片占位）
	// 5. 图库更新刷新图片块，同时未含图片的已展开自定义 HTMLBlock 保持原位不重建（保留展开态）与未改段落滚动锚点保留
	textSig := ui.NewSignal(strings.Join([]string{
		"## AnchorTop",
		"",
		"KeepParagraph",
		"",
		"<details><summary>KeepBox</summary>Body</details>",
		"",
		"| Name | Ref |",
		"| --- | --- |",
		"| item | `alpha.go` |",
		"",
		"```go",
		"x := 1",
		"```",
		"",
		"![](pic.png)",
		"",
		"$$",
		"a + b",
		"$$",
		"",
		"Streaming tail",
	}, "\n"))
	doneSig := ui.NewSignal(false)
	linkEnabledSig := ui.NewSignal(false)
	linkGreenSig := ui.NewSignal(false)
	resolveScopeSig := ui.NewSignal("ws-a")

	var detailsMounts atomic.Int32
	var detailsExpanded *ui.Signal[bool]
	var tableMounts atomic.Int32
	var mathTexts []string
	var imgReady atomic.Bool
	imgCh := make(chan struct{}, 1)

	opts := &Options{
		Extensions: parser.Default | parser.ExtDollarMath,
		CodeLink: func(code string) (string, bool) {
			if code == "alpha.go" && linkEnabledSig.Get() {
				return "file://" + resolveScopeSig.Get() + "/alpha.go", true
			}
			return "", false
		},
		LinkColor: func(dest string) (Color, bool) {
			if strings.HasPrefix(dest, "file://") {
				if linkGreenSig.Get() {
					return style.RGB(30, 195, 85), true
				}
				return style.RGB(215, 45, 45), true
			}
			return Color{}, false
		},
		ResolveScope: func() string { return resolveScopeSig.Get() },
		LoadImage: func(_ context.Context, url string) (ui.ImageSource, error) {
			if url == "pic.png" {
				if imgReady.Load() {
					return refreshSolidBitmap(40, 24, color.NRGBA{R: 35, G: 210, B: 70, A: 255}), nil
				}
				<-imgCh
				return refreshSolidBitmap(40, 24, color.NRGBA{R: 35, G: 210, B: 70, A: 255}), nil
			}
			return nil, nil
		},
		Math: func(tex string) {
			mathTexts = append(mathTexts, tex)
			ui.Text("MATH:" + tex)
		},
		BlockKinds: BlockKindMask(parser.Table, parser.HTMLBlock, parser.Paragraph),
		Block: func(d *parser.Document, i int) bool {
			b := d.Block(i)
			switch b.Kind {
			case parser.Paragraph:
				// 刻意返回未处理（false），验证回退默认渲染与流式追加零异常。
				return false
			case parser.HTMLBlock:
				if strings.Contains(d.Lines(i), "KeepBox") {
					detailsMounts.Add(1)
					exp := ui.NewSignal(false)
					detailsExpanded = exp
					ui.ButtonBase().Label("KeepBoxBtn").OnClick(func() { exp.Set(!exp.Peek()) }).Children(func() {
						ui.Text(func() string {
							if exp.Get() {
								return "KeepBox:OPEN"
							}
							return "KeepBox:CLOSED"
						})
					})
					return true
				}
				return false
			case parser.Table:
				tableMounts.Add(1)
				ui.Column().Role(ui.RoleTable).Children(func() {
					for r := i + 1; r < b.Next; r = d.Block(r).Next {
						rb := d.Block(r)
						ui.Row().Children(func() {
							for cell := r + 1; cell < rb.Next; cell = d.Block(cell).Next {
								RenderCell(TableCellSpec{Cell: cell, Header: rb.Header, Align: style.Start})
							}
						})
					}
				})
				return true
			default:
				return false
			}
		},
	}

	scrollSt := ui.NewScrollState()
	var ve *ViewElement
	tt := ui.NewTester(func() {
		ui.ScrollView().TrackScroll(scrollSt).Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			ve = Stream(textSig, doneSig, opts)
		})
	}, 640, 560)
	defer tt.Close()
	tt.SetLocale("zh-Hans")
	tt.Frame()
	tt.Advance(500 * time.Millisecond)
	tt.Frame()

	// 1. 展开未改块 KeepBox，记录其挂载次数与选区/锚点位置。
	if err := tt.Click("KeepBoxBtn"); err != nil {
		t.Fatalf("点击 KeepBoxBtn 失败：%v", err)
	}
	tt.Frame()
	if detailsExpanded == nil || !detailsExpanded.Peek() || !tt.HasText("KeepBox:OPEN") {
		t.Fatalf("KeepBox 应已展开，texts=%q", tt.Texts())
	}
	keepMountsBefore := detailsMounts.Load()

	// 滚动并记录未改段落锚点。
	scrollSt.ScrollTo(0, 24)
	tt.Frame()
	if !ve.ScrollToAnchor("anchortop") {
		t.Fatal("ScrollToAnchor(anchortop) 应命中已挂载标题锚点")
	}
	tt.Frame()
	scrollYBefore := scrollSt.Y()

	// 2. 同一块流式连续追加（末尾段落 & Math 块变更）：未处理段落与 Math 均应刷新，KeepBox 展开态保留。
	textSig.Set(strings.Replace(textSig.Peek(), "a + b", "a + b + c", 1) + " more-1")
	tt.Frame()
	textSig.Set(textSig.Peek() + " more-2")
	doneSig.Set(true)
	tt.Frame()
	tt.Advance(500 * time.Millisecond)
	tt.Frame()
	if !tt.HasText("Streaming tail more-1 more-2") {
		t.Fatalf("未处理段落流式连续追加未刷新，texts=%q", tt.Texts())
	}
	if !tt.HasText("MATH:a + b + c") {
		t.Fatalf("Math Hook 未随 r.text 更新，mathTexts=%q texts=%q", mathTexts, tt.Texts())
	}
	if detailsMounts.Load() != keepMountsBefore || !detailsExpanded.Peek() {
		t.Fatalf("无关块流式追加不应重建未改 KeepBox 或丢失展开态：before=%d after=%d expanded=%v",
			keepMountsBefore, detailsMounts.Load(), detailsExpanded.Peek())
	}

	// 3. 表格链接变化：启用 CodeLink（无 ResolveRevision）并切换 ResolveScope 与 LinkColor，表格 Hook 必须刷新。
	tableBefore := tableMounts.Load()
	linkEnabledSig.Set(true)
	tt.Frame()
	tt.Frame()
	if tableMounts.Load() <= tableBefore {
		t.Fatalf("表格链接解析状态变化（无 ResolveRevision）必须触发 Table Block Hook 刷新：before=%d after=%d",
			tableBefore, tableMounts.Load())
	}
	if _, ok := tt.AccessByRole(ui.RoleLink, "alpha.go"); !ok {
		t.Fatalf("表格内 alpha.go 应在 CodeLink 启用后成为可点击链接，texts=%q", tt.Texts())
	}
	tableBeforeScope := tableMounts.Load()
	resolveScopeSig.Set("ws-b")
	linkGreenSig.Set(true)
	tt.Frame()
	tt.Frame()
	if tableMounts.Load() <= tableBeforeScope {
		t.Fatalf("表格 ResolveScope / LinkColor 变化必须触发 Table Block Hook 刷新：before=%d after=%d",
			tableBeforeScope, tableMounts.Load())
	}

	// 4. 中英文切换：内置复制按钮与图片占位文案必须往返更新，且不破坏 KeepBox 展开态。
	if !tt.HasText("复制") || !tt.HasText("图片") {
		t.Fatalf("中文环境下应显示「复制」与「图片」，texts=%q", tt.Texts())
	}
	tt.SetLocale("en")
	tt.Frame()
	if !tt.HasText("Copy") || !tt.HasText("Image") {
		t.Fatalf("切英文后应显示 Copy 与 Image，texts=%q", tt.Texts())
	}
	tt.SetLocale("zh-Hans")
	tt.Frame()
	tt.Advance(500 * time.Millisecond)
	tt.Frame()
	if !tt.HasText("复制") || !tt.HasText("图片") {
		t.Fatalf("切回中文后应恢复「复制」与「图片」，texts=%q", tt.Texts())
	}
	if detailsMounts.Load() != keepMountsBefore || !detailsExpanded.Peek() {
		t.Fatalf("中英文切换不应重建未改 KeepBox：before=%d after=%d expanded=%v",
			keepMountsBefore, detailsMounts.Load(), detailsExpanded.Peek())
	}

	// 5. 图库更新：放行图片加载就绪并触发 ClearImages，图片块应更新，未含图的 KeepBox 展开态与滚动锚点必须保留！
	imgReady.Store(true)
	imgCh <- struct{}{}
	deadline := time.Now().Add(2 * time.Second)
	gotImg := false
	for time.Now().Before(deadline) {
		tt.Advance(16 * time.Millisecond)
		tt.Frame()
		if !tt.HasText("图片") {
			gotImg = true
			break
		}
	}
	if !gotImg {
		t.Fatalf("图片异步加载完成后应替换「图片」占位为真实位图，texts=%q", tt.Texts())
	}
	if detailsMounts.Load() != keepMountsBefore || !detailsExpanded.Peek() {
		t.Fatalf("图库更新不应销毁重建未含图片的已展开 KeepBox：before=%d after=%d expanded=%v",
			keepMountsBefore, detailsMounts.Load(), detailsExpanded.Peek())
	}
	if scrollSt.Y() != scrollYBefore {
		t.Fatalf("未改块更新后滚动锚点应保留：before=%.1f after=%.1f", scrollYBefore, scrollSt.Y())
	}
	assertCleanTester(t, tt)
}

func TestMarkdownHTMLAndMathHooksRefreshByTextAndPreserveSelection(t *testing.T) {
	var htmlMounts, mathMounts atomic.Int32
	docSig := ui.NewSignal(
		"Stable intro paragraph\n\n" +
			"<div class=\"card\">html-v1</div>\n\n" +
			"$$\nE = mc^2\n$$\n",
	)

	opts := &Options{
		HTML: func(html string) {
			htmlMounts.Add(1)
			ui.Text("HTML:" + strings.TrimSpace(html))
		},
		Math: func(tex string) {
			mathMounts.Add(1)
			ui.Text("MATH:" + strings.TrimSpace(tex))
		},
	}

	tt := ui.NewTester(func() {
		ui.Column().Style(style.Width(520), style.Padding(8)).Children(func() {
			View(docSig, opts)
		})
	}, 560, 320)
	tt.Frame()

	if !tt.HasText("HTML:<div class=\"card\">html-v1</div>") || !tt.HasText("MATH:E = mc^2") {
		t.Fatalf("初始 HTML/Math Hook 应渲染，texts=%q", tt.Texts())
	}

	// 拖选未改的首段文字，验证后续仅更新 HTML/Math 块时选区完整保留。
	introRect, ok := tt.Find("Stable intro paragraph")
	if !ok {
		t.Fatalf("应找到首段文本几何，texts=%q", tt.Texts())
	}
	tt.Drag(
		ui.Point{X: introRect.X + 1, Y: introRect.Y + introRect.H/2},
		ui.Point{X: introRect.X + introRect.W - 1, Y: introRect.Y + introRect.H/2},
	)
	tt.Frame()
	tt.Command("copy")
	if got := strings.TrimSpace(tt.Clipboard()); got != "Stable intro paragraph" {
		t.Fatalf("拖选首段后复制内容不符，got=%q", got)
	}

	htmlBefore, mathBefore := htmlMounts.Load(), mathMounts.Load()
	// 仅改 HTML 块：HTML Hook 应刷新，Math Hook 不应重建，首段选区仍可复制。
	docSig.Set(
		"Stable intro paragraph\n\n" +
			"<div class=\"card\">html-v2</div>\n\n" +
			"$$\nE = mc^2\n$$\n",
	)
	tt.Frame()
	if htmlMounts.Load() <= htmlBefore || !tt.HasText("HTML:<div class=\"card\">html-v2</div>") {
		t.Fatalf("HTML 块文本变化应触发 HTML Hook 按 r.text 刷新：before=%d after=%d texts=%q",
			htmlBefore, htmlMounts.Load(), tt.Texts())
	}
	if mathMounts.Load() != mathBefore {
		t.Fatalf("未改 Math 块不应因 HTML 块变化重建：before=%d after=%d", mathBefore, mathMounts.Load())
	}

	// 再改 Math 块：Math Hook 应刷新，HTML Hook 不应重建，首段选区仍完整保留。
	htmlAfterV2 := htmlMounts.Load()
	docSig.Set(
		"Stable intro paragraph\n\n" +
			"<div class=\"card\">html-v2</div>\n\n" +
			"$$\na^2 + b^2 = c^2\n$$\n",
	)
	tt.Frame()
	if mathMounts.Load() <= mathBefore || !tt.HasText("MATH:a^2 + b^2 = c^2") {
		t.Fatalf("Math 块文本变化应触发 Math Hook 按 r.text 刷新：before=%d after=%d texts=%q",
			mathBefore, mathMounts.Load(), tt.Texts())
	}
	if htmlMounts.Load() != htmlAfterV2 {
		t.Fatalf("未改 HTML 块不应因 Math 块变化重建：before=%d after=%d", htmlAfterV2, htmlMounts.Load())
	}
	tt.Command("copy")
	if got := strings.TrimSpace(tt.Clipboard()); got != "Stable intro paragraph" {
		t.Fatalf("更新后续 HTML/Math 块后，未改首段的文本选区应保留，got=%q", got)
	}
	assertCleanTester(t, tt)
}

func TestMarkdownTablePreservesMountAndSelectionOnUnchangedRevisionBump(t *testing.T) {
	revSig := ui.NewSignal(uint64(1))
	iconRevSig := ui.NewSignal(uint64(1))
	fileLabel := "alpha.go"
	hasIcon := true
	var tableMounts atomic.Int32

	doc := strings.Join([]string{
		"| ColA | ColB |",
		"| --- | --- |",
		"| TableSelectionTarget | [alpha](alpha.go) |",
	}, "\n")

	opts := &Options{
		ResolveScope:     func() string { return "/ws" },
		ResolveRevision:  revSig.Get,
		LinkIconRevision: iconRevSig.Get,
		LinkIcon: func(dest string, size float32) (InlineObject, bool) {
			if dest == "alpha.go" && hasIcon {
				return InlineObject{Width: size, Height: size * 0.8, Depth: size * 0.2}, true
			}
			return InlineObject{}, false
		},
		FileLink: func(dest, _ string) (FileLink, bool) {
			if dest == "alpha.go" {
				return FileLink{Label: fileLabel, Tooltip: "/ws/" + fileLabel}, true
			}
			return FileLink{}, false
		},
		BlockKinds: BlockKindMask(parser.Table),
		Block: func(d *parser.Document, i int) bool {
			b := d.Block(i)
			if b.Kind != parser.Table {
				return false
			}
			tableMounts.Add(1)
			ui.Column().Role(ui.RoleTable).Children(func() {
				for r := i + 1; r < b.Next; r = d.Block(r).Next {
					rb := d.Block(r)
					ui.Row().Children(func() {
						for cell := r + 1; cell < rb.Next; cell = d.Block(cell).Next {
							RenderCell(TableCellSpec{Cell: cell, Header: rb.Header, Align: style.Start})
						}
					})
				}
			})
			return true
		},
	}

	tt := ui.NewTester(func() {
		ui.Column().Style(style.Width(520), style.Padding(8)).Children(func() {
			View(doc, opts)
		})
	}, 560, 240)
	defer tt.Close()
	tt.Frame()

	cellRect, ok := tt.Find("TableSelectionTarget")
	if !ok {
		t.Fatalf("未找到表格单元格文本，texts=%q", tt.Texts())
	}
	tt.Drag(
		ui.Point{X: cellRect.X + 1, Y: cellRect.Y + cellRect.H/2},
		ui.Point{X: cellRect.X + cellRect.W - 1, Y: cellRect.Y + cellRect.H/2},
	)
	tt.Frame()

	mountsBefore := tableMounts.Load()
	// 1. 修订号递增但链接解析与图标/文件签未变时，自定义表格不得卸载重建，选区必须完整保留。
	revSig.Set(2)
	iconRevSig.Set(2)
	tt.Frame()
	tt.Frame()
	if tableMounts.Load() != mountsBefore {
		t.Fatalf("链接未变时修订号递增不得重建自定义表格：before=%d after=%d", mountsBefore, tableMounts.Load())
	}
	tt.Command("copy")
	if got := strings.TrimSpace(tt.Clipboard()); got != "TableSelectionTarget" {
		t.Fatalf("未变修订号递增不应清空表格选区，got=%q", got)
	}

	// 2. 链接文件签标题实际变更后，修订号递增必须触发自定义表格刷新并展示新标题。
	fileLabel = "beta.go"
	revSig.Set(3)
	iconRevSig.Set(3)
	tt.Frame()
	tt.Frame()
	if tableMounts.Load() <= mountsBefore {
		t.Fatalf("链接标题实际变化后应刷新自定义表格：before=%d after=%d", mountsBefore, tableMounts.Load())
	}
	if !tt.HasText("beta.go") {
		t.Fatalf("表格刷新后应展示最新文件签标题 beta.go，texts=%q", tt.Texts())
	}
	assertCleanTester(t, tt)
}
