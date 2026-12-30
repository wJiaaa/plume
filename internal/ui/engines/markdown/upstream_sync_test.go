// upstream_sync_test.go 覆盖从 MyGo beta.13 与 beta.17 回移的流式增量解析、任务项缓存、HardBreaks 复制、代码块 TabSize、隐藏 HTML 锚点与 ScrollToAnchor 解析（#4594）及无 LoadImage 时 SetImage 热刷新回收（#4623）测试。
package markdown

import (
	"image/color"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"
)

func TestUpstreamSyncStreamAppendAndCompleteTail(t *testing.T) {
	src := ui.NewSignal("")
	done := ui.NewSignal(false)
	var v *ViewElement
	opts := &Options{
		Reveal: &Reveal{
			Unit:         ByWord,
			Direct:       true,
			CompleteTail: true,
			Fade:         -1,
		},
	}
	tt := ui.NewTester(func() {
		v = Stream(src, done, opts)
	}, 600, 300)

	src.Set("Hello **wor")
	tt.Frame()
	if got := v.st.doc.Source(); !strings.Contains(got, "**wor**") {
		t.Fatalf("CompleteTail 应修补未闭合加粗，实际 doc=%q", got)
	}

	src.Set("Hello **world**!")
	tt.Frame()
	done.Set(true)
	tt.Frame()
	if got := v.st.doc.Source(); got != "Hello **world**!" {
		t.Fatalf("流式结束后应收敛为原文，实际 doc=%q", got)
	}

	// 同首字节就地编辑不递增 gen，切换首字节的新文档递增 gen。
	genBefore := v.st.gen
	src.Set("Hello updated!")
	tt.Frame()
	if v.st.gen != genBefore {
		t.Fatalf("同首字节编辑不应递增 gen：before=%d after=%d", genBefore, v.st.gen)
	}
	src.Set("Different document")
	tt.Frame()
	if v.st.gen != genBefore+1 {
		t.Fatalf("切换首字节文档应递增 gen：before=%d after=%d", genBefore, v.st.gen)
	}
	assertCleanTester(t, tt)
}

func TestUpstreamSyncStreamPureAppendPath(t *testing.T) {
	src := ui.NewSignal("First line\n")
	done := ui.NewSignal(false)
	var v *ViewElement
	opts := &Options{
		Reveal: &Reveal{
			Unit: ByWord,
			Fade: 100 * time.Millisecond,
		},
	}
	tt := ui.NewTester(func() {
		v = Stream(src, done, opts)
	}, 600, 300)
	tt.Advance(200 * time.Millisecond)

	verBefore := v.st.docVersion
	// 仅淡入推进但文本未变时不应重复解析递增 docVersion。
	tt.Advance(16 * time.Millisecond)
	if v.st.docVersion != verBefore {
		t.Fatalf("文本未变时不应递增 docVersion：before=%d after=%d", verBefore, v.st.docVersion)
	}

	src.Set("First line\nSecond paragraph appended.")
	tt.Advance(500 * time.Millisecond)
	done.Set(true)
	tt.Advance(200 * time.Millisecond)
	if got := v.st.doc.Source(); got != "First line\nSecond paragraph appended." {
		t.Fatalf("纯追加路径结果不符：got=%q", got)
	}
	if !v.Revealed().Peek() {
		t.Fatalf("流式结束且推进后应已完全显露")
	}
	assertCleanTester(t, tt)
}

func TestUpstreamSyncTaskListLazyLineAndLabelCache(t *testing.T) {
	src := ui.NewSignal("# Tasks\n\n- [ ] Alpha\n- [x] Beta\n")
	var gotLine int
	var gotChecked bool
	var clicks int
	opts := &Options{
		OnTask: func(line int, checked bool) {
			clicks++
			gotLine = line
			gotChecked = checked
		},
	}
	var v *ViewElement
	tt := ui.NewTester(func() {
		v = View(src, opts)
	}, 600, 300)
	tt.Frame()

	// 点击第一项（第 3 行）应惰性算出 1-based 行号 3 并请求勾选。
	tt.Click("Alpha")
	if clicks != 1 || gotLine != 3 || !gotChecked {
		t.Fatalf("点击第一项期望 (clicks=1, line=3, checked=true)，实际 (%d, %d, %v)", clicks, gotLine, gotChecked)
	}

	// 编辑第二项文案后，其缓存的无障碍标签应及时更新。
	src.Set("# Tasks\n\n- [ ] Alpha\n- [x] Beta updated\n")
	tt.Frame()
	listRow := v.st.root.kids.Peek()[1]
	secondItem := listRow.kids.Peek()[1]
	if got := secondItem.label.Peek(); got != "Beta updated" {
		t.Fatalf("任务项文案更新后标签应刷新：got=%q", got)
	}

	tt.Click("Beta updated")
	if clicks != 2 || gotLine != 4 || gotChecked {
		t.Fatalf("点击第二项期望 (clicks=2, line=4, checked=false)，实际 (%d, %d, %v)", clicks, gotLine, gotChecked)
	}
	assertCleanTester(t, tt)
}

func TestUpstreamSyncHardBreaksCopyMarkdown(t *testing.T) {
	mdSrc := "first line\nsecond line\r\nthird line\n\n```go\na := 1\nb := 2\n```\n"
	var softView, hardView *ViewElement
	tt := ui.NewTester(func() {
		ui.Column().Children(func() {
			softView = View(mdSrc, &Options{HardBreaks: false})
			hardView = View(mdSrc, &Options{HardBreaks: true})
		})
	}, 600, 400)
	tt.Frame()

	if got := softView.st.copyMarkdown(nil); got != mdSrc {
		t.Fatalf("HardBreaks=false 应原样复制源码：got=%q", got)
	}
	wantFull := "first line\\\nsecond line\\\nthird line\n\n```go\na := 1\nb := 2\n```\n"
	if got := hardView.st.copyMarkdown(nil); got != wantFull {
		t.Fatalf("HardBreaks=true 整篇复制应保留段落软换行为硬换行且不改代码块：\ngot =%q\nwant=%q", got, wantFull)
	}

	// 局部选区复制也应把段落软换行转为 \\\n。
	var paraElem ui.Element
	for _, n := range hardView.st.elems {
		if n.row != nil && n.row.i == 1 {
			paraElem = n.el
			break
		}
	}
	if !paraElem.Valid() {
		t.Fatal("未找到首个段落元素")
	}
	paraText := "first line\nsecond line\nthird line"
	part := ui.SelectedText{Element: paraElem, Text: paraText, Start: 6, End: 17} // "line\nsecond"
	if got := hardView.st.copyMarkdown([]ui.SelectedText{part}); got != "line\\\nsecond" {
		t.Fatalf("HardBreaks=true 局部选区复制结果不符：got=%q", got)
	}
	assertCleanTester(t, tt)
}

func TestUpstreamSyncCodeBlockTabSize(t *testing.T) {
	src := "```go\n\tx\n```\n"
	var defBox, tab2Box ui.Element
	tt := ui.NewTester(func() {
		ui.Column().Style(style.Width(500)).Children(func() {
			defBox = ui.Box().Children(func() {
				View(src, &Options{
					CodeBlock: func(b *CodeBlockView) {
						if b.tabSize() != 4 {
							t.Errorf("默认 tabSize = %v, want 4", b.tabSize())
						}
						DefaultCodeBlock(b)
					},
				})
			})
			tab2Box = ui.Box().Children(func() {
				View(src, &Options{
					CodeBlock: func(b *CodeBlockView) {
						b.TabSize = 2
						if b.tabSize() != 2 {
							t.Errorf("自定义 tabSize = %v, want 2", b.tabSize())
						}
						DefaultCodeBlock(b)
					},
				})
			})
		})
	}, 500, 300)
	tt.Frame()
	if !defBox.Valid() || !tab2Box.Valid() {
		t.Fatal("代码块容器应有效挂载")
	}
	assertCleanTester(t, tt)
}

func TestSettledStaticRowsSkipSignalsAndRenewOnThemeOrEdit(t *testing.T) {
	src := ui.NewSignal("First [link](https://example.com \"old tip\")\n\n- Alpha\n- Beta\n")
	spacing := ui.NewSignal[float32](0.75)
	var v *ViewElement
	opts := &Options{
		Theme: func() *Theme {
			return &Theme{
				FontSize:     14,
				BlockSpacing: spacing.Get(),
			}
		},
	}
	tt := ui.NewTester(func() {
		v = View(src, opts)
	}, 600, 300)
	tt.Frame()

	rootKids := v.st.root.kidRows()
	if len(rootKids) != 2 {
		t.Fatalf("应挂载段落与列表两块，实际 %d", len(rootKids))
	}
	paraRow := rootKids[0]
	if !paraRow.fixed || paraRow.lookSig != nil || paraRow.kids != nil || paraRow.kidMap != nil {
		t.Fatalf("稳态叶子段落不应分配 lookSig/kids/kidMap：fixed=%v lookSig=%v kids=%v kidMap=%v",
			paraRow.fixed, paraRow.lookSig, paraRow.kids, paraRow.kidMap)
	}
	for _, pc := range paraRow.pieces.Peek() {
		if !pc.fixed || pc.spans != nil || pc.tip != nil || pc.size != nil {
			t.Fatalf("稳态文本片段不应分配 spans/tip/size 信号：fixed=%v spans=%v tip=%v size=%v",
				pc.fixed, pc.spans, pc.tip, pc.size)
		}
	}
	listRow := rootKids[1]
	items := listRow.kidRows()
	if len(items) != 2 {
		t.Fatalf("列表应包含 2 项，实际 %d", len(items))
	}
	if !items[0].fixed || items[0].lookSig != nil || items[0].number != nil || items[0].task != nil || items[0].label != nil {
		t.Fatalf("稳态普通列表项不应分配每项信号：fixed=%v lookSig=%v number=%v task=%v label=%v",
			items[0].fixed, items[0].lookSig, items[0].number, items[0].task, items[0].label)
	}

	// 热更新 BlockSpacing 时，fixed 列表块的顶距变化应触发 renewRow 并反映到新行 look.top。
	spacing.Set(1.5)
	tt.Frame()
	if gotTop := v.st.root.kidRows()[1].look.top; gotTop < 20 {
		t.Fatalf("切换主题 BlockSpacing 后稳态块顶距应更新：got=%v", gotTop)
	}

	// 仅修改链接标题与文本时，fixed pieceRow 应能检测到变更并刷新。
	src.Set("First [link](https://example.com \"new tip\")\n\n- Alpha\n- Gamma\n")
	tt.Frame()
	if !tt.HasText("Gamma") {
		t.Fatalf("更新静态文档内容后应渲染新文案，texts=%q", tt.Texts())
	}
	var gotTip string
	for _, pc := range v.st.root.kidRows()[0].pieces.Peek() {
		if pc.kind&pieceLink != 0 {
			gotTip = pc.link.tip
		}
	}
	if gotTip != "new tip" {
		t.Fatalf("稳态链接更新标题后应刷新 tip：got=%q", gotTip)
	}
	assertCleanTester(t, tt)
}

func TestBlockHookDetectsEqualLengthSourceEditsAndMarkerChanges(t *testing.T) {
	src := ui.NewSignal("| A | B |\n| :--- | :--- |\n| 1 | 2 |\n")
	renders := 0
	var lastSrc string
	opts := &Options{
		BlockKinds: BlockKindMask(parser.Table),
		Block: func(d *parser.Document, i int) bool {
			b := d.Block(i)
			renders++
			lastSrc = d.Source()[b.Start:b.End]
			ui.Text(lastSrc)
			return true
		},
	}
	tt := ui.NewTester(func() {
		View(src, opts)
	}, 600, 200)
	tt.Frame()
	if renders != 1 {
		t.Fatalf("初始应触发 1 次自定义表格钩子，实际 %d", renders)
	}

	// 等长修改表格对齐标记（字节长度、End、Next 完全相同），仍必须触发钩子重绘。
	src.Set("| A | B |\n| ---: | ---: |\n| 1 | 2 |\n")
	tt.Frame()
	if renders != 2 || !strings.Contains(lastSrc, "---:") {
		t.Fatalf("等长修改表格对齐后应重新触发 Options.Block：renders=%d src=%q", renders, lastSrc)
	}

	// 有序列表分隔符从 '.' 切换为 ')' 时应重建列表并呈现新标记。
	listSrc := ui.NewSignal("1. one\n2. two\n")
	listTT := ui.NewTester(func() {
		View(listSrc, nil)
	}, 400, 200)
	listTT.Frame()
	if !listTT.HasText("1.") {
		t.Fatalf("初始有序列表应显示 1.，texts=%q", listTT.Texts())
	}
	listSrc.Set("1) one\n2) two\n")
	listTT.Frame()
	if !listTT.HasText("1)") {
		t.Fatalf("有序列表分隔符改为 ) 后应显示 1)，texts=%q", listTT.Texts())
	}
	assertCleanTester(t, tt)
	assertCleanTester(t, listTT)
}

func TestBuiltinTableColumnMaterialAndAlignmentUpdate(t *testing.T) {
	src := ui.NewSignal("| Left | Right |\n| :--- | ---: |\n| a | 123 |\n")
	tt := ui.NewTester(func() {
		View(src, nil)
	}, 600, 220)
	tt.Frame()
	if !tt.HasText("Left") || !tt.HasText("123") {
		t.Fatalf("内置表格渲染缺失文本：%q", tt.Texts())
	}
	src.Set("| Left | Right |\n| ---: | :--- |\n| a | 123 |\n")
	tt.Frame()
	if !tt.HasText("Right") {
		t.Fatalf("更新表格列对齐后应正常重绘：%q", tt.Texts())
	}
	assertCleanTester(t, tt)
}

func TestUpstreamSyncHTMLAnchorHiddenAndScrollToAnchor(t *testing.T) {
	filler := strings.Repeat("Spacer paragraph.\n\n", 20)
	src := ui.NewSignal("Before.\n\n" + filler +
		"## 标题 <a id=\"Sec-One\"></a>\n\n" + filler +
		"段落 <a name=\"mid-anchor\"></a>命中。\n\n" + filler +
		"| 列 |\n| --- |\n| 单元格 <a id=\"tbl-cell\"></a>内容 |\n")
	tt, v, shows, top := anchorView(t, src, &Options{})
	defer tt.Close()

	for _, s := range tt.Texts() {
		if strings.Contains(s, "Sec-One") || strings.Contains(s, "mid-anchor") || strings.Contains(s, "tbl-cell") {
			t.Fatalf("合法 HTML 锚点标签应隐藏，实际文本=%q", s)
		}
	}
	for _, tc := range []struct{ anchor, text string }{
		{"sec-one", "标题 "},
		{"#MID-ANCHOR", "段落 命中。"},
		{"TBL-CELL", "单元格 内容"},
	} {
		top()
		if !v.ScrollToAnchor(tc.anchor) {
			t.Fatalf("ScrollToAnchor(%q) = false，期望 true", tc.anchor)
		}
		tt.Advance(time.Second)
		if !shows(tc.text) {
			t.Fatalf("ScrollToAnchor(%q) 未滚动展示 %q", tc.anchor, tc.text)
		}
	}
	assertCleanTester(t, tt)
}

func TestUpstreamSyncSetImageWithoutLoadImageHotRefreshAndCleanup(t *testing.T) {
	const url = "sync/preview.png"
	const src = "![Preview](" + url + ")"
	blue := color.RGBA{R: 30, G: 90, B: 230, A: 255}
	o := &Options{}
	show := ui.NewSignal(true)
	tt := ui.NewTester(func() {
		ui.Show(show.Get, func() { View(src, o) })
	}, 200, 120)
	defer tt.Close()
	tt.Frame()

	// 先验证无 LoadImage 挂载再卸载不会残留空占位条目。
	show.Set(false)
	tt.Frame()
	if _, ok := o.Images.images[o.imageCacheKey(url)]; ok {
		t.Fatal("卸载全部等待视图后空占位条目应已清理")
	}

	// 再重新挂载并在无 LoadImage 下通过 SetImage 立即热刷新呈现位图。
	show.Set(true)
	tt.Frame()
	o.SetImage(url, solidTestBitmap(blue))
	waitImageColor(t, tt, "Preview", blue, 200)
	assertCleanTester(t, tt)
}

func TestLinkFocusPreservedAcrossParagraphEditsAndStyledSpans(t *testing.T) {
	// 1. 静态视图：粗体多属性样式链接在段尾追加文字、以及段首插入新链接后，原聚焦链接仍保持键盘焦点且复用同一 pieceRow。
	src := ui.NewSignal("See [**Target**](https://example.com/target) now")
	var clicked string
	var v *ViewElement
	tt := ui.NewTester(func() {
		v = View(src, &Options{
			OnLink: func(url string) { clicked = url },
		})
	}, 600, 200)
	defer tt.Close()
	tt.Frame()

	tt.Key(0, ui.KeyTab)
	tt.Frame()
	if !tt.Focused("Target") {
		t.Fatal("初始 Tab 应聚焦 Target 链接")
	}
	var targetRow *pieceRow
	for _, row := range v.st.root.kidRows()[0].pieces.Peek() {
		if row.kind&pieceLink != 0 && row.link.dest == "https://example.com/target" {
			targetRow = row
			break
		}
	}
	if targetRow == nil {
		t.Fatal("未找到 Target 链接对应的 pieceRow")
	}

	// 段尾追加文字：styled link 的 style.Of 组合经驻留后 sameSpan 为 true，不应重建 pieceRow 或丢焦。
	src.Set("See [**Target**](https://example.com/target) now with extra words")
	tt.Frame()
	if !tt.Focused("Target") {
		t.Fatal("段尾追加文字后粗体链接丢失键盘焦点")
	}

	// 段首保持同首字节就地插入一个新链接：matchPieces 应按段尾偏移与目标精准保活原 Target 行。
	src.Set("See [Earlier](https://example.com/earlier) and [**Target**](https://example.com/target) now with extra words")
	tt.Frame()
	if !tt.Focused("Target") {
		t.Fatal("段首插入新链接后原聚焦链接丢失焦点")
	}
	var keptTargetRow *pieceRow
	for _, row := range v.st.root.kidRows()[0].pieces.Peek() {
		if row.kind&pieceLink != 0 && row.link.dest == "https://example.com/target" {
			keptTargetRow = row
			break
		}
	}
	if keptTargetRow != targetRow {
		t.Fatal("段首插入新链接后应复用原有 Target *pieceRow 指针以维持节点身份")
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if clicked != "https://example.com/target" {
		t.Fatalf("按回车应激活原 Target 链接，实际 clicked=%q", clicked)
	}
	assertCleanTester(t, tt)
}

func TestRemovedFocusedLinkDoesNotTransferFocusToReplacement(t *testing.T) {
	// 流式视图中，已聚焦链接被替换为不同目标的新链接时，不得复用旧 *pieceRow 把焦点串移到新链接。
	src := ui.NewSignal("Check [Old](https://example.com/old) here")
	done := ui.NewSignal(false)
	var v *ViewElement
	tt := ui.NewTester(func() {
		v = Stream(src, done, &Options{
			Reveal: &Reveal{Unit: ByWord, Direct: true, Fade: -1},
		})
	}, 600, 200)
	defer tt.Close()
	tt.Frame()

	tt.Key(0, ui.KeyTab)
	tt.Frame()
	if !tt.Focused("Old") {
		t.Fatal("初始应聚焦 Old 链接")
	}
	var oldRow *pieceRow
	for _, row := range v.st.root.kidRows()[0].pieces.Peek() {
		if row.kind&pieceLink != 0 {
			oldRow = row
			break
		}
	}

	src.Set("Check [Other](https://example.com/other) here")
	tt.Frame()
	for _, row := range v.st.root.kidRows()[0].pieces.Peek() {
		if row.kind&pieceLink != 0 && row == oldRow {
			t.Fatal("不同目标的新链接不应复用已删除链接的 *pieceRow")
		}
	}
	if tt.Focused("Other") {
		t.Fatal("删除原聚焦链接后焦点不应串移到新链接 Other")
	}
	assertCleanTester(t, tt)
}

func TestInlineDollarMathPreservesShellVariablesAndSkillMentions(t *testing.T) {
	var asked []string
	opts := &Options{
		Extensions: parser.Default | parser.ExtDollarMath,
		InlineMath: func(tex string, _ float32) (InlineObject, bool) {
			asked = append(asked, tex)
			return InlineObject{Width: 18, Height: 10, Depth: 4, Draw: func(*ui.Painter, ui.Rect) {}}, true
		},
	}
	src := "路径 $HOME/$USER 与技能 $skill1 和 $skill2 同段时，公式 $x^2$ 仍正常渲染。"
	tt, st := rvView(t, ui.NewSignal(src), opts)
	defer tt.Close()

	got := rvParaText(t, st, 1)
	if !strings.Contains(got, "$HOME/$USER") || !strings.Contains(got, "$skill1 和 $skill2") {
		t.Fatalf("Shell 变量与技能名不应被单美元公式吞没：got=%q asked=%q", got, asked)
	}
	if len(asked) != 1 || asked[0] != "x^2" {
		t.Fatalf("仅合法行内公式 x^2 应交给 InlineMath：asked=%q", asked)
	}
	assertCleanTester(t, tt)
}
