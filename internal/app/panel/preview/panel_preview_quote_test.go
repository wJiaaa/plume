// panel_preview_quote_test.go 验证右侧文件预览（Markdown 大小文件与代码/源码编辑器）的划词浮条、行号提取、右键引用与浮层遮挡。
package preview

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"plume/internal/app/state"
	"plume/internal/app/state/kit/pane"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/ui/tokens/theme"
)

type stubOverlayState struct {
	hasModal   func() bool
	watchModal func() bool
	watchAny   func() bool
}

func (s stubOverlayState) HasModalBackdropOpen() bool {
	return s.hasModal != nil && s.hasModal()
}

func (s stubOverlayState) WatchModalBackdropOpen() bool {
	return s.watchModal != nil && s.watchModal()
}

func (s stubOverlayState) WatchAnyOverlayOpen() bool {
	return s.watchAny != nil && s.watchAny()
}

type capturedFileQuote struct {
	quote      pane.DraftQuote
	sessionID  string
	fromPopout bool
}

func openAndWaitPreview(t *testing.T, a *state.App, h *Host, path string, line int) (int, *TabState) {
	t.Helper()
	if h.OpenPreviewTab == nil {
		bindPreviewTestOpeners(a, h)
	}
	if a.RT == nil {
		a.RT = &state.Runtime{}
	}
	uiQueue := make(chan func(), 16)
	a.RT.BindDispatch(func(fn func()) { uiQueue <- fn })
	if line > 0 {
		OpenFilePreviewAtLine(a, h, path, line)
	} else {
		OpenFilePreview(a, h, path)
	}
	ids := h.sortedTabIDs()
	if len(ids) == 0 {
		t.Fatalf("未创建预览标签：%s", path)
	}
	tabID := ids[len(ids)-1]
	st := h.tabState(tabID)
	deadline := time.After(3 * time.Second)
	for st.Loading || st.Mode == ModeLoading {
		select {
		case fn := <-uiQueue:
			fn()
		case <-deadline:
			t.Fatalf("等待文件预览加载超时：%s (mode=%v loading=%v)", path, st.Mode, st.Loading)
		}
	}
	return tabID, st
}

func mountPreviewQuoteTester(
	t *testing.T,
	a *state.App,
	h *Host,
	ref statewf.PanelTabRef,
	w, height float32,
) *ui.Tester {
	t.Helper()
	p := theme.Compute(false, s.Hex("#339cff"), 0.5)
	palSig := ui.NewSignal(p)
	winScope := a.MainWindow()
	if ref.Owner.WindowID != "" && ref.Owner.WindowID != state.MainWindowID {
		winScope = a.EnsureWindow(ref.Owner.WindowID, true)
	}
	tester := ui.NewTester(func() {
		c := ui.Current()
		winScope.UICtx = c
		theme.Bind(palSig)
		root := c.Root()
		root.Style(s.Background(p.Shell))
		root.ObserveInput(func(ev ui.InputEvent) {
			winScope.ObserveRootInput(ev, c.Now())
		})
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			BuildPreviewPane(a, h, ref)
		})
	}, w, height)
	tester.SetLocale("zh-Hans")
	tester.Frame()
	tester.Frame()
	return tester
}

func TestPreviewMarkdownSmallDragSelectionQuotesToMainSession(t *testing.T) {
	dir := t.TempDir()
	mdPath := filepath.Join(dir, "report.md")
	content := "# 实验报告\n\n本实验用决策树对双月形数据进行分类并比较深度变化的影响。\n"
	if err := os.WriteFile(mdPath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	var got []capturedFileQuote
	a := &state.App{}
	h := &Host{
		Deps: Deps{
			AddFileQuote: func(q pane.DraftQuote, sid string, fromPopout bool) {
				got = append(got, capturedFileQuote{quote: q, sessionID: sid, fromPopout: fromPopout})
			},
		},
	}
	tabID, st := openAndWaitPreview(t, a, h, mdPath, 0)
	st.RelPath = "report.md"
	ref := statewf.PanelTabRef{ID: tabID, Kind: string(statewf.PanelPreview), Owner: st.Owner}

	tester := mountPreviewQuoteTester(t, a, h, ref, 640, 420)
	textRect, ok := tester.Find("本实验用决策树对双月形数据进行分类并比较深度变化的影响。")
	if !ok {
		t.Fatalf("未找到渲染后的 Markdown 正文，texts=%q", tester.Texts())
	}

	start := ui.Point{X: textRect.X + 4, Y: textRect.Y + textRect.H/2}
	end := ui.Point{X: textRect.X + textRect.W - 4, Y: textRect.Y + textRect.H/2}
	tester.Drag(start, end)
	tester.Frame()
	tester.Frame()

	if _, found := tester.Find("引用到输入框"); !found {
		t.Fatalf("小文件 Markdown 划词松手后应弹出「引用到输入框」浮条，texts=%q", tester.Texts())
	}
	if err := tester.Click("引用到输入框"); err != nil {
		t.Fatalf("点击「引用到输入框」失败: %v", err)
	}
	tester.Frame()

	if len(got) != 1 {
		t.Fatalf("应触发 1 次 AddFileQuote，实际 %d 次", len(got))
	}
	if !strings.Contains(got[0].quote.Text, "决策树") {
		t.Fatalf("引用正文应包含划选文字，实际 %q", got[0].quote.Text)
	}
	if got[0].quote.SourcePath != mdPath || got[0].quote.SourceLabel != "report.md" || got[0].quote.From != "file" {
		t.Fatalf("文件来源元数据不符：%+v", got[0].quote)
	}
	if got[0].quote.StartLine != 0 || got[0].quote.EndLine != 0 {
		t.Fatalf("Markdown 渲染视图不应附带代码行号：%+v", got[0].quote)
	}
	if got[0].fromPopout {
		t.Fatal("主窗停靠预览不应标记 fromPopout=true")
	}
	if _, stillOpen := tester.Find("引用到输入框"); stillOpen {
		t.Fatal("点击引用后浮条应收起")
	}
	assertPreviewSignalHygiene(t, tester)
}

func TestPreviewMarkdownChunkedSelectionQuotesToMainSession(t *testing.T) {
	dir := t.TempDir()
	mdPath := filepath.Join(dir, "long_notes.md")
	var b strings.Builder
	b.WriteString("# 长文档章节一\n\n首段划选测试句子用于验证大文件分块 Markdown 也能弹出引用浮条。\n\n")
	for i := 0; i < 40; i++ {
		b.WriteString("## 章节 ")
		b.WriteString(strings.Repeat("正文内容用于超过八千字节触发分块虚拟列表渲染。", 12))
		b.WriteString("\n\n")
	}
	if err := os.WriteFile(mdPath, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}

	var got []capturedFileQuote
	a := &state.App{}
	h := &Host{
		Deps: Deps{
			AddFileQuote: func(q pane.DraftQuote, sid string, fromPopout bool) {
				got = append(got, capturedFileQuote{quote: q, sessionID: sid, fromPopout: fromPopout})
			},
		},
	}
	tabID, st := openAndWaitPreview(t, a, h, mdPath, 0)
	if st.MdPrepared == nil || st.MdPrepared.ChunkCount() <= 1 {
		t.Fatalf("测试样本应触发大文件分块 Markdown，实际 prep=%v", st.MdPrepared)
	}
	st.RelPath = "docs/long_notes.md"
	ref := statewf.PanelTabRef{ID: tabID, Kind: string(statewf.PanelPreview), Owner: st.Owner}

	tester := mountPreviewQuoteTester(t, a, h, ref, 640, 420)
	textRect, ok := tester.Find("首段划选测试句子用于验证大文件分块 Markdown 也能弹出引用浮条。")
	if !ok {
		t.Fatalf("未找到大文件首段文本，texts=%q", tester.Texts())
	}
	start := ui.Point{X: textRect.X + 4, Y: textRect.Y + textRect.H/2}
	end := ui.Point{X: textRect.X + textRect.W - 4, Y: textRect.Y + textRect.H/2}
	tester.Drag(start, end)
	tester.Frame()
	tester.Frame()

	if err := tester.Click("引用到输入框"); err != nil {
		t.Fatalf("大文件 Markdown 划词后点击「引用到输入框」失败: %v, texts=%q", err, tester.Texts())
	}
	tester.Frame()

	if len(got) != 1 || !strings.Contains(got[0].quote.Text, "首段划选测试句子") || got[0].quote.SourceLabel != "docs/long_notes.md" {
		t.Fatalf("大文件 Markdown 引用结果不符：%+v", got)
	}
	assertPreviewSignalHygiene(t, tester)
}

func TestPreviewCodeEditorSelectionQuotesWithLineRangeAndRightClick(t *testing.T) {
	dir := t.TempDir()
	codePath := filepath.Join(dir, "sample.go")
	code := "package demo\n\nfunc alpha() int {\n\treturn 42\n}\n"
	if err := os.WriteFile(codePath, []byte(code), 0o600); err != nil {
		t.Fatal(err)
	}

	var got []capturedFileQuote
	a := &state.App{}
	h := &Host{
		Deps: Deps{
			AddFileQuote: func(q pane.DraftQuote, sid string, fromPopout bool) {
				got = append(got, capturedFileQuote{quote: q, sessionID: sid, fromPopout: fromPopout})
			},
		},
	}
	tabID, st := openAndWaitPreview(t, a, h, codePath, 3)
	st.RelPath = "pkg/sample.go"
	ref := statewf.PanelTabRef{ID: tabID, Kind: string(statewf.PanelPreview), Owner: st.Owner}

	tester := mountPreviewQuoteTester(t, a, h, ref, 640, 420)
	// 程序化跳行高亮不应擅自弹出划词浮条。
	if _, found := tester.Find("引用到输入框"); found {
		t.Fatal("程序化跳行选区不应主动弹出划词浮条")
	}

	// 在代码区拖拽选中第 3~4 行。
	edHandle := st.activeEditorHandle()
	ed := st.activeEditor()
	edRect := edHandle.Bounds()
	if ed == nil || edRect.W <= 0 || edRect.H <= 0 {
		t.Fatalf("编辑器句柄矩形异常：ed=%v rect=%+v", ed, edRect)
	}
	r3, ok3 := ed.Rect(strings.Index(code, "func alpha"))
	r4, ok4 := ed.Rect(strings.Index(code, "return 42") + len("return 42"))
	if !ok3 || !ok4 {
		t.Fatalf("应测得第 3~4 行屏幕坐标：ok=(%v,%v)", ok3, ok4)
	}
	dragStart := ui.Point{X: edRect.X + r3.X, Y: edRect.Y + r3.Y + r3.H/2}
	dragEnd := ui.Point{X: edRect.X + r4.X, Y: edRect.Y + r4.Y + r4.H/2}
	tester.Drag(dragStart, dragEnd)
	tester.Frame()
	tester.Frame()

	if _, found := tester.Find("引用到输入框"); !found {
		t.Fatalf("代码预览拖拽划词后应弹出「引用到输入框」浮条，sel=%q texts=%q", ed.SelectedText(), tester.Texts())
	}
	if err := tester.Click("引用到输入框"); err != nil {
		t.Fatalf("点击代码划词浮条失败: %v", err)
	}
	tester.Frame()

	if len(got) != 1 {
		t.Fatalf("应收到 1 条代码引用，实际 %d 条", len(got))
	}
	if got[0].quote.StartLine != 3 || got[0].quote.EndLine != 4 || got[0].quote.SourceLabel != "pkg/sample.go" {
		t.Fatalf("代码引用行号或路径不符：%+v", got[0].quote)
	}
	if !strings.Contains(got[0].quote.Text, "func alpha") || !strings.Contains(got[0].quote.Text, "return 42") {
		t.Fatalf("代码引用正文不符：%q", got[0].quote.Text)
	}

	// 右键只读代码编辑器（保持选区）应展示「引用到输入框」并可触发引用。
	tester.RightClickAt(dragEnd)
	tester.Frame()
	tester.Frame()
	if err := tester.Click("引用到输入框"); err != nil {
		t.Fatalf("右键菜单中应出现「引用到输入框」且可点击: %v, texts=%q", err, tester.Texts())
	}
	tester.Frame()
	if len(got) != 2 || got[1].quote.StartLine != 3 || got[1].quote.EndLine != 4 {
		t.Fatalf("右键引用结果不符：%+v", got)
	}

	// 键盘全选（Cmd+A）也应触发划词浮条。
	tester.ClickAt(dragStart)
	tester.Frame()
	tester.Key(ui.Cmd, ui.KeyA)
	tester.Frame()
	tester.Frame()
	if _, found := tester.Find("引用到输入框"); !found {
		r0, ok0 := ed.Rect(ed.Selection().Start())
		r1, ok1 := ed.Rect(ed.Selection().End())
		t.Fatalf("代码预览 Cmd+A 全选后应弹出「引用到输入框」浮条，focused=%v within=%v sel=%+v r0=%+v(%v) r1=%+v(%v) edRect=%+v texts=%q",
			ed.Focused(), edHandle.FocusWithin(), ed.Selection(), r0, ok0, r1, ok1, edHandle.Bounds(), tester.Texts())
	}
	assertPreviewSignalHygiene(t, tester)
}

func TestPreviewSelectionQuoteOverlayGuardAndPopoutRouting(t *testing.T) {
	dir := t.TempDir()
	mdPath := filepath.Join(dir, "note.md")
	if err := os.WriteFile(mdPath, []byte("用于测试浮层遮挡与独立窗口路由的段落内容。\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	overlayOpen := false
	var got []capturedFileQuote
	a := &state.App{}
	h := &Host{
		Deps: Deps{
			OverlayState: stubOverlayState{watchAny: func() bool { return overlayOpen }},
			AddFileQuote: func(q pane.DraftQuote, sid string, fromPopout bool) {
				got = append(got, capturedFileQuote{quote: q, sessionID: sid, fromPopout: fromPopout})
			},
		},
	}
	tabID, st := openAndWaitPreview(t, a, h, mdPath, 0)
	st.RelPath = "note.md"
	ref := statewf.PanelTabRef{ID: tabID, Kind: string(statewf.PanelPreview), Owner: st.Owner}

	tester := mountPreviewQuoteTester(t, a, h, ref, 640, 360)
	textRect, ok := tester.Find("用于测试浮层遮挡与独立窗口路由的段落内容。")
	if !ok {
		t.Fatalf("未找到文本，texts=%q", tester.Texts())
	}
	tester.Drag(
		ui.Point{X: textRect.X + 4, Y: textRect.Y + textRect.H/2},
		ui.Point{X: textRect.X + textRect.W - 4, Y: textRect.Y + textRect.H/2},
	)
	tester.Frame()
	tester.Frame()
	if _, found := tester.Find("引用到输入框"); !found {
		t.Fatalf("初始选区应显示浮条，texts=%q", tester.Texts())
	}

	// 打开顶层浮层后划词浮条必须自动隐藏。
	overlayOpen = true
	a.PanelSignals().BumpPanelModal()
	tester.Frame()
	if _, found := tester.Find("引用到输入框"); found {
		t.Fatal("主窗存在其他浮层时划词浮条必须隐藏")
	}

	// 浮层关闭后浮条恢复可见。
	overlayOpen = false
	a.PanelSignals().BumpPanelModal()
	tester.Frame()
	if _, found := tester.Find("引用到输入框"); !found {
		t.Fatal("浮层关闭后划词浮条应恢复可见")
	}

	// 隐藏标签页后浮条必须立即隐藏。
	NewLeaf(a, h).SetVisible(tabID, false)
	a.PanelSignals().BumpPreview()
	tester.Frame()
	if _, found := tester.Find("引用到输入框"); found {
		t.Fatal("预览标签隐藏后划词浮条必须隐藏")
	}

	// 独立弹出窗口内点击引用应透传 fromPopout=true 与归属会话 ID。
	st.Visible = true
	st.Owner = statewf.PanelOwnerKey{WindowID: "panel-popout-1", SessionID: "sess-owner"}
	popRef := statewf.PanelTabRef{ID: tabID, Kind: string(statewf.PanelPreview), Owner: st.Owner}
	popTester := mountPreviewQuoteTester(t, a, h, popRef, 640, 360)
	popRect, ok := popTester.Find("用于测试浮层遮挡与独立窗口路由的段落内容。")
	if !ok {
		t.Fatalf("弹出窗未渲染文本，texts=%q", popTester.Texts())
	}
	popTester.Drag(
		ui.Point{X: popRect.X + 4, Y: popRect.Y + popRect.H/2},
		ui.Point{X: popRect.X + popRect.W - 4, Y: popRect.Y + popRect.H/2},
	)
	popTester.Frame()
	popTester.Frame()
	if err := popTester.Click("引用到输入框"); err != nil {
		t.Fatalf("弹出窗点击引用失败: %v", err)
	}
	if len(got) != 1 || !got[0].fromPopout || got[0].sessionID != "sess-owner" {
		t.Fatalf("弹出窗引用路由参数不符：%+v", got)
	}
	assertPreviewSignalHygiene(t, tester)
	assertPreviewSignalHygiene(t, popTester)
}

func TestPreviewEditorSelectionLineRangeAndTailSliceGuard(t *testing.T) {
	buf := editor.NewBuffer("line1\nline2\nline3\n")
	ed := &editor.State{Buffer: buf, ReadOnly: true}

	// 空选区返回 (0, 0)。
	ed.Select(0, 0)
	if sl, el := editorSelectionLineRange(ed); sl != 0 || el != 0 {
		t.Fatalf("空选区期望 (0,0)，实际 (%d,%d)", sl, el)
	}

	// 单行部分选区。
	ed.Select(6, 11) // "line2"
	if sl, el := editorSelectionLineRange(ed); sl != 2 || el != 2 {
		t.Fatalf("单行选区期望 (2,2)，实际 (%d,%d)", sl, el)
	}

	// 选中整行含末尾换行符（尾部落在下一行第 0 列）不应多算一行。
	ed.Select(0, 12) // "line1\nline2\n"
	if sl, el := editorSelectionLineRange(ed); sl != 1 || el != 2 {
		t.Fatalf("含末尾换行选区期望 (1,2)，实际 (%d,%d)", sl, el)
	}

	// 大文本 SliceTail 窗口不输出伪行号。
	v := newView(&state.App{}, &Host{})
	tailTab := &TabState{Path: "/tmp/huge.log", RelPath: "huge.log", TextTruncated: true, TextSlice: SliceTail}
	q, ok := v.buildPreviewDraftQuote(tailTab, "tail snippet", 10, 15)
	if !ok || q.StartLine != 0 || q.EndLine != 0 || q.SourceLabel != "huge.log" {
		t.Fatalf("SliceTail 应剥离伪行号：ok=%v q=%+v", ok, q)
	}
}

func TestPreviewMarkdownSourceModeQuotesWithLineRange(t *testing.T) {
	dir := t.TempDir()
	mdPath := filepath.Join(dir, "guide.md")
	src := "# 标题\n\n第二行正文内容\n第三行总结\n"
	if err := os.WriteFile(mdPath, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}

	var got []capturedFileQuote
	a := &state.App{}
	h := &Host{
		Deps: Deps{
			AddFileQuote: func(q pane.DraftQuote, sid string, fromPopout bool) {
				got = append(got, capturedFileQuote{quote: q, sessionID: sid, fromPopout: fromPopout})
			},
		},
	}
	tabID, st := openAndWaitPreview(t, a, h, mdPath, 0)
	st.RelPath = "guide.md"
	st.ShowSource = true
	ref := statewf.PanelTabRef{ID: tabID, Kind: string(statewf.PanelPreview), Owner: st.Owner}

	tester := mountPreviewQuoteTester(t, a, h, ref, 640, 420)
	ed := st.activeEditor()
	edRect := st.activeEditorHandle().Bounds()
	r3, ok3 := ed.Rect(strings.Index(src, "第二行"))
	r4, ok4 := ed.Rect(strings.Index(src, "第三行总结") + len("第三行总结"))
	if !ok3 || !ok4 {
		t.Fatalf("未测得源码模式选区坐标：ok=(%v,%v)", ok3, ok4)
	}
	tester.Drag(
		ui.Point{X: edRect.X + r3.X, Y: edRect.Y + r3.Y + r3.H/2},
		ui.Point{X: edRect.X + r4.X, Y: edRect.Y + r4.Y + r4.H/2},
	)
	tester.Frame()
	tester.Frame()

	if err := tester.Click("引用到输入框"); err != nil {
		t.Fatalf("Markdown 源码模式划词点击引用失败: %v, texts=%q", err, tester.Texts())
	}
	tester.Frame()

	if len(got) != 1 || got[0].quote.StartLine != 3 || got[0].quote.EndLine != 4 || got[0].quote.SourceLabel != "guide.md" {
		t.Fatalf("Markdown 源码模式引用结果不符：%+v", got)
	}
	assertPreviewSignalHygiene(t, tester)
}

func TestPreviewMarkdownDragSelectionAutoScrollsAndQuoteBarScrolls(t *testing.T) {
	dir := t.TempDir()
	mdPath := filepath.Join(dir, "long_drag.md")
	var b strings.Builder
	b.WriteString("# 长文档拖选滚动\n\n首段拖选测试句，验证预览区向下拖选与浮条双指滚动。\n\n")
	for i := 1; i <= 36; i++ {
		b.WriteString("## 预览章节 ")
		b.WriteString(strings.Repeat("正文内容用于超过分块阈值并撑开多屏高度。", 12))
		b.WriteString("\n\n")
	}
	if err := os.WriteFile(mdPath, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}

	a := &state.App{}
	h := &Host{Deps: Deps{AddFileQuote: func(pane.DraftQuote, string, bool) {}}}
	tabID, st := openAndWaitPreview(t, a, h, mdPath, 0)
	if st.MdPrepared == nil || st.MdPrepared.ChunkCount() <= 1 {
		t.Fatalf("样本应命中分块 Markdown 虚拟列表，prep=%v", st.MdPrepared)
	}
	ref := statewf.PanelTabRef{ID: tabID, Kind: string(statewf.PanelPreview), Owner: st.Owner}
	tester := mountPreviewQuoteTester(t, a, h, ref, 640, 420)

	textRect, ok := tester.Find("首段拖选测试句，验证预览区向下拖选与浮条双指滚动。")
	if !ok {
		t.Fatalf("未找到首段文本，texts=%q", tester.Texts())
	}
	start := ui.Point{X: textRect.X + 4, Y: textRect.Y + textRect.H/2}
	pastBottom := ui.Point{X: textRect.X + 80, Y: 436}
	tester.PressButton(start, 0, 1)
	tester.MoveTo(pastBottom)
	for range 25 {
		tester.Advance(16 * time.Millisecond)
	}
	scrolledY := st.ScrollState.Y()
	tester.ReleaseButton(pastBottom, 0)
	if scrolledY < 100 {
		t.Fatalf("预览分块 Markdown 向下拖选超出底边应自动下滚：Y=%.1f", scrolledY)
	}

	// 回到顶部划选弹出浮条后，光标停在浮条上双指下滚应透传滚动。
	st.ScrollState.ScrollTo(0, 0)
	for range 4 {
		tester.Advance(16 * time.Millisecond)
	}
	textRect, ok = tester.Find("首段拖选测试句，验证预览区向下拖选与浮条双指滚动。")
	if !ok {
		t.Fatalf("回顶后未找到首段文本")
	}
	p1 := ui.Point{X: textRect.X + 4, Y: textRect.Y + textRect.H/2}
	p2 := ui.Point{X: textRect.X + 140, Y: textRect.Y + textRect.H/2}
	tester.Drag(p1, p2)
	tester.Frame()
	tester.Frame()
	quoteRect, ok := tester.Find("引用到输入框")
	if !ok {
		t.Fatalf("划选松手后应弹出预览引用浮条，texts=%q", tester.Texts())
	}
	midQuote := ui.Point{X: quoteRect.X + quoteRect.W/2, Y: quoteRect.Y + quoteRect.H/2}
	tester.SendScroll(midQuote, ui.ScrollEvent{DY: 24, Precise: true, Phase: ui.ScrollBegan})
	for range 5 {
		tester.Advance(16 * time.Millisecond)
		tester.SendScroll(midQuote, ui.ScrollEvent{DY: 24, Precise: true, Phase: ui.ScrollMoved})
	}
	tester.Advance(16 * time.Millisecond)
	tester.SendScroll(midQuote, ui.ScrollEvent{Precise: true, Phase: ui.ScrollEnded})
	tester.Advance(16 * time.Millisecond)
	if st.ScrollState.Y() < 40 {
		t.Fatalf("预览区光标停在引用浮条上双指下滚应透传滚动：Y=%.1f", st.ScrollState.Y())
	}
	assertPreviewSignalHygiene(t, tester)
}
