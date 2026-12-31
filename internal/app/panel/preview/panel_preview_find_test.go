// panel_preview_find_test.go 验证预览全局 Cmd/Ctrl+F 模式分发（代码编辑器、Markdown 渲染查找条、HTML/Doc WebView 异步页内查找）、PDF 边界与弹出副窗快捷键门控。
package preview

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"plume/internal/app/state"
	stateoverlay "plume/internal/app/state/interaction/overlay"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/session"
	"plume/internal/infra/doctext/documents"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

type spyWebViewFindCall struct {
	text string
	opts mygo.FindOptions
}

type spyWebViewFinder struct {
	mu          sync.Mutex
	calls       []spyWebViewFindCall
	stopCount   int
	results     []mygo.FindResult
	onFindStart chan struct{}
	gate        chan struct{}
}

func (f *spyWebViewFinder) FindInPage(text string, opts mygo.FindOptions) (mygo.FindResult, error) {
	f.mu.Lock()
	idx := len(f.calls)
	f.calls = append(f.calls, spyWebViewFindCall{text: text, opts: opts})
	var res mygo.FindResult
	if idx < len(f.results) {
		res = f.results[idx]
	} else {
		res = mygo.FindResult{Active: 1, Matches: 3}
	}
	onStart := f.onFindStart
	gate := f.gate
	f.mu.Unlock()
	if onStart != nil {
		select {
		case onStart <- struct{}{}:
		default:
		}
	}
	if gate != nil {
		<-gate
	}
	return res, nil
}

func (f *spyWebViewFinder) StopFindInPage() {
	f.mu.Lock()
	f.stopCount++
	f.mu.Unlock()
}

func (f *spyWebViewFinder) snapshot() (calls []spyWebViewFindCall, stops int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]spyWebViewFindCall(nil), f.calls...), f.stopCount
}

func assertPreviewFindReactiveClean(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("发现未追踪信号读取 Untracked: %v", u)
	}
	if w := tt.OwnedWrites(); len(w) > 0 {
		t.Fatalf("发现非法写信号 OwnedWrites: %v", w)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("发现静态无依赖副作用 StaticEffects: %v", se)
	}
}

func TestPreviewFindDispatchesCodeMarkdownWebViewAndKeepsPDFBoundary(t *testing.T) {
	ws := t.TempDir()
	codePath := filepath.Join(ws, "sample.go")
	if err := os.WriteFile(codePath, []byte("package demo\n\nconst needle = \"needle\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	mdPath := filepath.Join(ws, "guide.md")
	mdContent := "# Alpha Overview\n\nFirst alpha paragraph.\n\nSecond alpha sentence.\n"
	if err := os.WriteFile(mdPath, []byte(mdContent), 0o600); err != nil {
		t.Fatal(err)
	}

	p := theme.Compute(false, s.Hex("#339cff"), 0.5)
	p.Reduced = true

	t.Run("code editor mode runs editor.Find", func(t *testing.T) {
		uiQueue := make(chan func(), 16)
		a := &state.App{RT: &state.Runtime{}, Sessions: []session.Summary{{ID: "s1", CWD: ws}}}
		a.RT.BindDispatch(func(fn func()) { uiQueue <- fn })
		h := &Host{}
		tabID := 101
		ref := statewf.PanelTabRef{ID: tabID, Kind: string(statewf.PanelPreview), Owner: statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: "s1"}}
		st := h.ensureTabState(ref)
		st.Path = codePath
		st.Mode = ModeCode
		st.Text = "package demo\n\nconst needle = \"needle\"\n"
		st.Buf = editor.NewBuffer(st.Text)

		tt := ui.NewTesterWith(func() {
			palSig := ui.NewSignal(p)
			theme.Bind(palSig)
			ui.Current().Root().Style(s.Background(p.Shell))
			BuildPreviewPane(a, h, ref)
		}, 680, 420, ui.TesterOptions{ReduceMotion: true})
		defer tt.Close()
		tt.Frame()

		if !OpenFind(a, h, tabID) {
			t.Fatal("代码态 OpenFind 应返回 true")
		}
		tt.Frame()
		if st.Find.Open {
			t.Fatal("代码态应委托 editor.Find，不应挂载停靠式 FindBar")
		}
		tt.Type("needle")
		tt.Frame()
		ed := st.activeEditor()
		if ed == nil {
			t.Fatal("代码态应存在活跃编辑器实例")
		}
		if got := ed.FindQuery().Text; got != "needle" {
			t.Fatalf("editor.Find 打开后键入关键词应写入编辑器查找栏，got=%q", got)
		}
		if total, _ := ed.FindMatches(); total != 2 {
			t.Fatalf("代码态编辑器查找应命中 2 处 needle，got=%d", total)
		}
		assertPreviewFindReactiveClean(t, tt)
	})

	t.Run("markdown rendered mode opens FindBar highlights steps and closes on Escape", func(t *testing.T) {
		a := &state.App{Sessions: []session.Summary{{ID: "s1", CWD: ws}}}
		h := &Host{}
		tabID := 102
		ref := statewf.PanelTabRef{ID: tabID, Kind: string(statewf.PanelPreview), Owner: statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: "s1"}}
		st := h.ensureTabState(ref)
		st.Path = mdPath
		st.Mode = ModeMarkdown
		st.Text = mdContent
		st.ShowSource = false
		scrolledChunks := []int{}

		tt := ui.NewTesterWith(func() {
			palSig := ui.NewSignal(p)
			theme.Bind(palSig)
			ui.Current().Root().Style(s.Background(p.Shell))
			BuildPreviewPane(a, h, ref)
		}, 680, 460, ui.TesterOptions{ReduceMotion: true})
		defer tt.Close()
		tt.Frame()

		if !OpenFind(a, h, tabID) {
			t.Fatal("Markdown 渲染态 OpenFind 应返回 true")
		}
		st.Find.ScrollChunk = func(idx int) { scrolledChunks = append(scrolledChunks, idx) }
		tt.Frame()
		if !st.Find.Open {
			t.Fatal("Markdown 渲染态应打开 FindBar")
		}
		if _, okInp := tt.Find(locales.PreviewFindPlaceholder()); !okInp {
			t.Fatalf("Markdown 查找条未挂载，texts=%v", tt.Texts())
		}

		// 输入关键词触发匹配计算、高亮与计数显示。
		tt.Type("alpha")
		tt.Frame()
		if len(st.Find.Matches) != 3 || st.Find.ActiveIdx != 0 {
			t.Fatalf("Markdown 应命中 3 处 alpha 且首项激活：len=%d active=%d", len(st.Find.Matches), st.Find.ActiveIdx)
		}
		if st.Md.Search == nil {
			t.Fatal("Markdown 渲染态应绑定 Md.Search 高亮回调")
		}
		hl := st.Md.Search()
		if hl.Query != "alpha" || hl.ActiveBlockIdx < 0 {
			t.Fatalf("Markdown 高亮回调应返回有效激活块，got=%+v", hl)
		}
		if _, ok := tt.Find("1 / 3"); !ok {
			t.Fatalf("查找条计数应显示 1 / 3，texts=%v", tt.Texts())
		}

		// 下一个 / 上一个循环跳转并推进 ScrollGen。
		prevGen := st.Find.ScrollGen
		if err := tt.Click("下一个匹配"); err != nil {
			t.Fatalf("点击下一个匹配失败：%v", err)
		}
		tt.Frame()
		if st.Find.ActiveIdx != 1 || st.Find.ScrollGen <= prevGen {
			t.Fatalf("点击下一个应推进至索引 1 并递增 ScrollGen：active=%d gen=%d->%d", st.Find.ActiveIdx, prevGen, st.Find.ScrollGen)
		}
		if err := tt.Click("上一个匹配"); err != nil {
			t.Fatalf("点击上一个匹配失败：%v", err)
		}
		tt.Frame()
		if st.Find.ActiveIdx != 0 {
			t.Fatalf("点击上一个应回到索引 0，got=%d", st.Find.ActiveIdx)
		}

		// 按 Escape 关闭查找条并清除高亮。
		tt.KeyPress(0, ui.KeyEscape)
		tt.Frame()
		if st.Find.Open {
			t.Fatal("按 Escape 后应关闭 Markdown 查找条")
		}
		if cleared := st.Md.Search(); cleared.Query != "" {
			t.Fatalf("关闭查找条后应清除高亮，got=%+v", cleared)
		}
		_ = scrolledChunks
		assertPreviewFindReactiveClean(t, tt)
	})

	t.Run("html and doc webview modes dispatch FindInPage asynchronously and stop on close", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			mode Mode
		}{
			{name: "html", mode: ModeHTML},
			{name: "doc", mode: ModeDocument},
		} {
			t.Run(tc.name, func(t *testing.T) {
				uiQueue := make(chan func(), 16)
				a := &state.App{RT: &state.Runtime{}, Sessions: []session.Summary{{ID: "s1", CWD: ws}}}
				a.RT.BindDispatch(func(fn func()) { uiQueue <- fn })
				h := &Host{}
				tabID := 110
				ref := statewf.PanelTabRef{ID: tabID, Kind: string(statewf.PanelPreview), Owner: statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: "s1"}}
				st := h.ensureTabState(ref)
				st.Path = filepath.Join(ws, "page."+tc.name)
				st.Mode = tc.mode
				st.Text = "<html><body>hello world</body></html>"
				if tc.mode == ModeDocument {
					st.Doc = &docPreviewRuntimeState{
						SessionID: "s1",
						Preview:   &documents.Preview{Kind: documents.KindHTML, HTML: st.Text},
					}
				}
				spy := &spyWebViewFinder{
					onFindStart: make(chan struct{}, 4),
					gate:        make(chan struct{}),
					results: []mygo.FindResult{
						{Active: 1, Matches: 4},
						{Active: 2, Matches: 4},
						{Active: 1, Matches: 4},
					},
				}
				st.webViewFinderOverride = spy

				tt := ui.NewTesterWith(func() {
					palSig := ui.NewSignal(p)
					theme.Bind(palSig)
					ui.Current().Root().Style(s.Background(p.Shell))
					BuildPreviewPane(a, h, ref)
				}, 680, 460, ui.TesterOptions{ReduceMotion: true})
				defer tt.Close()
				tt.Frame()

				if !OpenFind(a, h, tabID) {
					t.Fatalf("%s 态 OpenFind 应返回 true", tc.name)
				}
				tt.Frame()

				// 键入关键词后 FindInPage 在后台协程触发且不阻塞 UI 线程。
				tt.Type("hello")
				tt.Frame()
				select {
				case <-spy.onFindStart:
				case <-time.After(2 * time.Second):
					t.Fatal("等待后台调用 FindInPage 超时")
				}
				// 门闸未放行前不应提前写入结果。
				if st.Find.WebTotal != 0 {
					t.Fatalf("异步查找未返回前 WebTotal 应为 0，got=%d", st.Find.WebTotal)
				}
				close(spy.gate)
				drainPreviewQueueUntil(t, uiQueue, func() bool { return st.Find.WebTotal == 4 })
				tt.Frame()
				if st.Find.WebActive != 1 || st.Find.WebTotal != 4 {
					t.Fatalf("异步 FindInPage 结果回写异常：active=%d total=%d", st.Find.WebActive, st.Find.WebTotal)
				}

				// 下一个 / 上一个传入 FindNext 与 Backward。
				if err := tt.Click("下一个匹配"); err != nil {
					t.Fatalf("点击下一个失败：%v", err)
				}
				drainPreviewQueueUntil(t, uiQueue, func() bool { return st.Find.WebActive == 2 })
				tt.Frame()

				if err := tt.Click("上一个匹配"); err != nil {
					t.Fatalf("点击上一个失败：%v", err)
				}
				drainPreviewQueueUntil(t, uiQueue, func() bool { return st.Find.WebActive == 1 })
				tt.Frame()

				calls, stops := spy.snapshot()
				if len(calls) < 3 {
					t.Fatalf("应至少记录 3 次 FindInPage 调用，got=%+v", calls)
				}
				lastNext := calls[len(calls)-2]
				lastPrev := calls[len(calls)-1]
				if !lastNext.opts.FindNext || lastNext.opts.Backward {
					t.Fatalf("下一个匹配选项错误：%+v", lastNext.opts)
				}
				if !lastPrev.opts.FindNext || !lastPrev.opts.Backward {
					t.Fatalf("上一个匹配选项错误：%+v", lastPrev.opts)
				}
				if stops != 0 {
					t.Fatalf("查找打开期间不应提前调用 StopFindInPage，got=%d", stops)
				}

				// 关闭查找条必须调用 StopFindInPage。
				if err := tt.Click("关闭查找"); err != nil {
					t.Fatalf("点击关闭查找失败：%v", err)
				}
				tt.Frame()
				_, stopsAfter := spy.snapshot()
				if st.Find.Open || stopsAfter != 1 {
					t.Fatalf("关闭 WebView 查找条应调用 StopFindInPage：open=%v stops=%d", st.Find.Open, stopsAfter)
				}
				assertPreviewFindReactiveClean(t, tt)
			})
		}
	})

	t.Run("pdf and image modes keep framework boundary", func(t *testing.T) {
		a := &state.App{}
		h := &Host{}
		for idx, mode := range []Mode{ModePDF, ModeImage} {
			tabID := 130 + idx
			ref := statewf.PanelTabRef{ID: tabID, Kind: string(statewf.PanelPreview)}
			st := h.ensureTabState(ref)
			st.Mode = mode
			if st.canReceiveFindShortcut() {
				t.Fatalf("模式 %v 不应拦截 Cmd/Ctrl+F 快捷键", mode)
			}
			if OpenFind(a, h, tabID) || st.Find.Open {
				t.Fatalf("模式 %v 调用 OpenFind 必须返回 false 且保持关闭", mode)
			}
		}
	})
}

func TestPreviewPopoutFindShortcutRespectsModalAndPDFBoundary(t *testing.T) {
	p := theme.Compute(false, s.Hex("#339cff"), 0.5)
	p.Reduced = true
	popWinID := "popout-preview-find"

	a := &state.App{}
	popWin := a.EnsureWindow(popWinID, true)
	h := &Host{}
	tabID := 201
	ref := statewf.PanelTabRef{
		ID:    tabID,
		Kind:  string(statewf.PanelPreview),
		Owner: statewf.PanelOwnerKey{WindowID: popWinID, SessionID: "s1"},
	}
	st := h.ensureTabState(ref)
	st.Path = filepath.Join(t.TempDir(), "pop.md")
	st.Mode = ModeMarkdown
	st.Text = "# Popout Heading\n\n" + strings.Repeat("findme ", 3)

	tt := ui.NewTesterWith(func() {
		palSig := ui.NewSignal(p)
		theme.Bind(palSig)
		ui.Current().Root().Style(s.Background(p.Shell))
		BuildPreviewPane(a, h, ref)
	}, 640, 420, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	tt.Frame()

	// 1. 弹出副窗模态确认框打开时，Cmd+F 不得穿透触发预览查找。
	popWin.Confirms.SetTerminalClose(&stateoverlay.TerminalCloseConfirmState{TabID: 1, Title: "zsh"})
	tt.Frame()
	tt.KeyPress(ui.Cmd, ui.KeyF)
	tt.Frame()
	if st.Find.Open {
		t.Fatal("弹出副窗存在模态遮罩时 Cmd+F 不得打开预览查找条")
	}

	// 2. 关闭模态后，弹出副窗内按 Cmd+F 正常打开预览查找条。
	popWin.Confirms.SetTerminalClose(nil)
	tt.Frame()
	tt.KeyPress(ui.Cmd, ui.KeyF)
	tt.Frame()
	if !st.Find.Open {
		t.Fatal("弹出副窗无模态遮罩时 Cmd+F 应打开 Markdown 查找条")
	}

	// 3. 切到 PDF 模式后关闭查找，Cmd+F 不得重新打开停靠查找条（保持 PDF 框架边界）。
	st.Find.Open = false
	st.Mode = ModePDF
	st.ContentGen++
	a.PanelSignals().BumpPreview()
	tt.Frame()
	tt.KeyPress(ui.Cmd, ui.KeyF)
	tt.Frame()
	if st.Find.Open {
		t.Fatal("弹出副窗 PDF 模式下 Cmd+F 不得挂载停靠查找条")
	}
	assertPreviewFindReactiveClean(t, tt)
}
