// panel_preview_find.go 负责文件预览的全局 Cmd/Ctrl+F 模式分发、Markdown 渲染态高亮定位与 HTML/Doc WebView 页内查找条。
package preview

import (
	"fmt"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/markdown/parser"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/infra/doctext/documents"
	"plume/internal/infra/locales"
	"plume/internal/ui/engines/markdown"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/theme"
)

// previewWebViewFinder 抽象 *mygo.Page 的页内查找能力，便于生产直调原生 WebView 并在无头测试中验证路由。
type previewWebViewFinder interface {
	FindInPage(text string, opts mygo.FindOptions) (mygo.FindResult, error)
	StopFindInPage()
}

type previewFindState struct {
	Open        bool
	Query       string
	QuerySig    *ui.Signal[string]
	Rev         *ui.Signal[uint64]
	Matches     []markdown.SearchMatch
	ActiveIdx   int
	ScrollGen   uint64
	WebActive   int
	WebTotal    int
	WebSeq      uint64
	FocusBar    func()
	ScrollChunk func(chunkIdx int)
}

func (f *previewFindState) querySignal() *ui.Signal[string] {
	if f.QuerySig == nil {
		f.QuerySig = ui.NewSignal(f.Query)
	}
	return f.QuerySig
}

func (f *previewFindState) watchRev() uint64 {
	return kit.EnsureRevSignal(&f.Rev).Get()
}

func (f *previewFindState) bumpRev() {
	kit.BumpRevSignal(&f.Rev)
}

func (f *previewFindState) isOpen() bool {
	_ = f.watchRev()
	return f.Open
}

func (f *previewFindState) activeMatch() (markdown.SearchMatch, bool) {
	if len(f.Matches) == 0 || f.ActiveIdx < 0 || f.ActiveIdx >= len(f.Matches) {
		return markdown.SearchMatch{}, false
	}
	return f.Matches[f.ActiveIdx], true
}

func (f *previewFindState) bindFocus(fn func()) func() {
	f.FocusBar = fn
	return func() {
		f.FocusBar = nil
	}
}

func (st *TabState) webViewFinder() previewWebViewFinder {
	if st == nil || st.PluginDocViewerMounted {
		return nil
	}
	if st.Mode == ModeHTML && !st.ShowSource {
		if st.webViewFinderOverride != nil {
			return st.webViewFinderOverride
		}
		if st.HTMLWebView != nil && !st.HTMLWebView.IsDestroyed() {
			if page := st.HTMLWebView.Page(); page != nil {
				return page
			}
		}
		return nil
	}
	if st.Mode == ModeDocument {
		if st.webViewFinderOverride != nil {
			return st.webViewFinderOverride
		}
		if st.DocWebView != nil && !st.DocWebView.IsDestroyed() {
			if page := st.DocWebView.Page(); page != nil {
				return page
			}
		}
	}
	return nil
}

func (st *TabState) supportsDockedFind() bool {
	if st == nil || st.PluginDocViewerMounted {
		return false
	}
	if st.Mode == ModeMarkdown && !st.ShowSource {
		return true
	}
	return st.webViewFinder() != nil
}

func (st *TabState) canReceiveFindShortcut() bool {
	if st == nil || st.PluginDocViewerMounted {
		return false
	}
	switch st.Mode {
	case ModeCode:
		return st.Buf != nil
	case ModeMarkdown:
		return !st.ShowSource || st.Buf != nil
	case ModeHTML:
		if st.ShowSource {
			return st.Buf != nil
		}
		return st.webViewFinderOverride != nil || !st.HTMLWebViewFailed
	case ModeDocument:
		if st.webViewFinderOverride != nil {
			return true
		}
		return st.Doc != nil && st.Doc.Preview != nil && st.Doc.Preview.Kind != documents.KindGrid && !st.DocWebViewFailed
	default:
		// PDF 保持框架边界，由内置 PDF WebView 自行响应 Cmd/Ctrl+F；图片、音视频、二进制与错误态不支持内容查找。
		return false
	}
}

func (st *TabState) stopWebViewFind() {
	if st == nil {
		return
	}
	st.Find.WebSeq++
	st.Find.WebActive = 0
	st.Find.WebTotal = 0
	if finder := st.webViewFinder(); finder != nil {
		finder.StopFindInPage()
	}
}

// OpenFind 按当前预览模式分发 Cmd/Ctrl+F：
// 代码/源码态直调活跃 editor.Find；Markdown 渲染态打开共享 FindBar 并高亮匹配块；
// HTML/Doc WebView 态打开同一 FindBar 并调 Page.FindInPage；PDF 保持框架边界返回 false。
func OpenFind(a *state.App, h *Host, tabID int) bool {
	if h == nil || tabID <= 0 {
		return false
	}
	return newView(a, h).openPreviewFind(h.tabState(tabID))
}

func (a *view) openPreviewFind(st *TabState) bool {
	if st == nil || st.PluginDocViewerMounted {
		return false
	}
	if st.usesEditorMode() {
		ed := st.activeEditor()
		if ed == nil {
			return false
		}
		ed.Run(editor.Find)
		return true
	}
	if st.Mode == ModeMarkdown && !st.ShowSource {
		wasOpen := st.Find.Open
		st.Find.Open = true
		if q := st.Find.querySignal().Peek(); q != "" {
			a.applyMarkdownFindQuery(st, q, !wasOpen)
		}
		st.Find.bumpRev()
		if wasOpen && st.Find.FocusBar != nil {
			st.Find.FocusBar()
		}
		a.notifyPopoutWindows()
		return true
	}
	if st.webViewFinder() != nil {
		wasOpen := st.Find.Open
		st.Find.Open = true
		if q := st.Find.querySignal().Peek(); q != "" {
			a.runWebViewFind(st, q, mygo.FindOptions{})
		}
		st.Find.bumpRev()
		if wasOpen && st.Find.FocusBar != nil {
			st.Find.FocusBar()
		}
		a.notifyPopoutWindows()
		return true
	}
	return false
}

func (a *view) closePreviewFind(st *TabState) {
	if st == nil {
		return
	}
	wasOpen := st.Find.Open
	st.Find.Open = false
	st.Find.Matches = nil
	st.Find.ActiveIdx = 0
	st.stopWebViewFind()
	if wasOpen {
		st.Find.bumpRev()
		a.notifyPopoutWindows()
	}
}

func (a *view) applyMarkdownFindQuery(st *TabState, q string, scrollToActive bool) {
	if st == nil {
		return
	}
	queryChanged := st.Find.Query != q
	st.Find.Query = q
	if q == "" {
		st.Find.Matches = nil
		st.Find.ActiveIdx = 0
		st.Find.bumpRev()
		return
	}
	var matches []markdown.SearchMatch
	searchOpts := markdown.SearchOptions{HardBreaks: st.Md.HardBreaks}
	if st.MdPrepared != nil && st.MdPrepared.Source() == st.Text {
		matches = st.MdPrepared.FindMatches(q, searchOpts)
	} else {
		matches = markdown.FindMatches(st.Text, parser.Default|parser.ExtDollarMath, q, searchOpts)
	}
	st.Find.Matches = matches
	if len(matches) == 0 {
		st.Find.ActiveIdx = 0
	} else if queryChanged || st.Find.ActiveIdx < 0 || st.Find.ActiveIdx >= len(matches) {
		st.Find.ActiveIdx = 0
	}
	if scrollToActive && len(matches) > 0 {
		st.Find.ScrollGen++
		if act, ok := st.Find.activeMatch(); ok && act.ChunkIdx >= 0 && st.Find.ScrollChunk != nil {
			st.Find.ScrollChunk(act.ChunkIdx)
		}
	}
	st.Find.bumpRev()
}

func (a *view) stepMarkdownFind(st *TabState, delta int) {
	if st == nil || len(st.Find.Matches) == 0 {
		return
	}
	n := len(st.Find.Matches)
	st.Find.ActiveIdx = ((st.Find.ActiveIdx+delta)%n + n) % n
	st.Find.ScrollGen++
	if act, ok := st.Find.activeMatch(); ok && act.ChunkIdx >= 0 && st.Find.ScrollChunk != nil {
		st.Find.ScrollChunk(act.ChunkIdx)
	}
	st.Find.bumpRev()
}

func (a *view) runWebViewFind(st *TabState, q string, opts mygo.FindOptions) {
	if st == nil {
		return
	}
	st.Find.Query = q
	finder := st.webViewFinder()
	if finder == nil {
		st.Find.WebActive, st.Find.WebTotal = 0, 0
		st.Find.bumpRev()
		return
	}
	if q == "" {
		st.stopWebViewFind()
		st.Find.bumpRev()
		return
	}
	st.Find.WebSeq++
	seq := st.Find.WebSeq
	var dispatch func(func())
	if a.app != nil && a.app.RT != nil {
		dispatch = a.app.RT.DispatchFn()
	}
	applyRes := func(res mygo.FindResult, err error) {
		if !st.Find.Open || st.Find.WebSeq != seq {
			return
		}
		if err != nil {
			st.Find.WebActive, st.Find.WebTotal = 0, 0
		} else {
			st.Find.WebActive, st.Find.WebTotal = res.Active, res.Matches
		}
		st.Find.bumpRev()
		a.notifyPopoutWindows()
	}
	if dispatch == nil {
		res, err := finder.FindInPage(q, opts)
		applyRes(res, err)
		return
	}
	parentCtx := st.LoadCtx
	if parentCtx == nil {
		var rt *state.Runtime
		if a != nil && a.app != nil {
			rt = a.app.RT
		}
		parentCtx = rt.LifeContext()
	}
	// 因为 MyGo Page.FindInPage 内部通过 EvalAs 阻塞等待异步 JS 回调，所以必须在后台协程调用，避免阻塞 UI 主线程。
	go func() {
		if parentCtx.Err() != nil {
			return
		}
		res, err := finder.FindInPage(q, opts)
		if parentCtx.Err() != nil {
			return
		}
		dispatch(func() { applyRes(res, err) })
	}()
}

func (a *view) attachPreviewMarkdownSearch(st *TabState, pal ui.Reader[theme.Palette]) {
	if st == nil {
		return
	}
	querySig := st.Find.querySignal()
	st.Md.Search = func() markdown.SearchHighlight {
		_ = st.Find.watchRev()
		q := querySig.Get()
		if !st.Find.Open || q == "" {
			return markdown.SearchHighlight{}
		}
		cur := pal.Get()
		hl := markdown.SearchHighlight{
			Query:            q,
			ActiveBlockIdx:   -1,
			ActiveOccInBlock: -1,
			MatchBg:          cur.Warning.Alpha(theme.Lerp(0.24, 0.30, cur.DarkMix)),
			ActiveBg:         cur.Warning.Alpha(theme.Lerp(0.58, 0.68, cur.DarkMix)),
		}
		if act, ok := st.Find.activeMatch(); ok {
			hl.ActiveBlockIdx = act.BlockIdx
			hl.ActiveOccInBlock = act.OccInBlock
			hl.ScrollGen = st.Find.ScrollGen
		}
		return hl
	}
}

func (a *view) buildPreviewFindBar(tabID int, st *TabState) {
	ui.Show(func() bool {
		if a.app != nil {
			_ = a.app.PanelSignals().WatchPreview()
		}
		return st.Find.isOpen() && st.supportsDockedFind()
	}, func() {
		a.buildPreviewFindBarMounted(tabID, st)
	})
}

func (a *view) resolvePopoutWindowID(st *TabState) (winID string, popout bool) {
	if st != nil && st.isPopout() {
		return st.Owner.WindowID, true
	}
	if a.app != nil {
		if win := a.app.CurrentWindow(); win != nil && win.Popout {
			return win.WindowID, true
		}
	}
	return "", false
}

// buildPopoutPreviewFindShortcut 为独立弹出预览窗挂载按模式门控的 Cmd/Ctrl+F 快捷键（PDF 与非文本态放行框架边界）。
func (a *view) buildPopoutPreviewFindShortcut(st *TabState) {
	ui.Show(func() bool {
		if a.app != nil {
			_ = a.app.PanelSignals().WatchPreview()
		}
		winID, popout := a.resolvePopoutWindowID(st)
		if !popout {
			return false
		}
		if a.app != nil && winID != "" && a.app.WatchPopoutModalOpen(winID) {
			return false
		}
		return st.canReceiveFindShortcut()
	}, func() {
		ui.Shortcut(ui.Cmd, ui.KeyF, func() {
			if winID, popout := a.resolvePopoutWindowID(st); popout && a.app != nil && winID != "" && a.app.HasPopoutModalOpen(winID) {
				return
			}
			_ = a.openPreviewFind(st)
		})
	})
}

func (a *view) buildPreviewFindBarMounted(tabID int, st *TabState) {
	querySig := st.Find.querySignal()
	isMarkdown := func() bool {
		return st.Mode == ModeMarkdown && !st.ShowSource
	}

	// 文档内容热刷新时重扫 Markdown 命中，避免索引指向旧语法树块。
	firstContent := true
	ui.Watch(func() int {
		if a.app != nil {
			_ = a.app.PanelSignals().WatchPreview()
		}
		return st.ContentGen
	}, func(_, _ int) {
		if firstContent {
			firstContent = false
			return
		}
		if !st.Find.Open {
			return
		}
		if q := querySig.Peek(); q != "" {
			if isMarkdown() {
				a.applyMarkdownFindQuery(st, q, false)
			} else {
				a.runWebViewFind(st, q, mygo.FindOptions{})
			}
		}
	})

	// 遵循三层 Escape 模型：仅在查找条挂载期间挂出窗口级 Escape 快捷键关闭查找。
	ui.Shortcut(0, ui.KeyEscape, func() { a.closePreviewFind(st) })

	bar := form.FindBar(form.FindBarSpec{
		Variant:     form.FindBarDocked,
		BarKey:      fmt.Sprintf("prev-find-bar-%d", tabID),
		InputKey:    fmt.Sprintf("prev-find-inp-%d", tabID),
		PrevKey:     fmt.Sprintf("prev-find-prev-%d", tabID),
		NextKey:     fmt.Sprintf("prev-find-next-%d", tabID),
		CloseKey:    fmt.Sprintf("prev-find-close-%d", tabID),
		Query:       querySig,
		Placeholder: locales.PreviewFindPlaceholder,
		PrevLabel:   locales.PreviewFindPrev,
		NextLabel:   locales.PreviewFindNext,
		CloseLabel:  locales.PreviewFindClose,
		AutoFocus:   true,
		Count: func() (int, int) {
			_ = st.Find.watchRev()
			if isMarkdown() {
				total := len(st.Find.Matches)
				if total == 0 {
					return 0, 0
				}
				return st.Find.ActiveIdx + 1, total
			}
			return st.Find.WebActive, st.Find.WebTotal
		},
		ShiftHeld: func() bool {
			if a.app == nil {
				return false
			}
			win := a.app.CurrentWindow()
			return win != nil && win.ShiftHeld
		},
		OnChange: func(v string) {
			if isMarkdown() {
				a.applyMarkdownFindQuery(st, v, true)
				return
			}
			a.runWebViewFind(st, v, mygo.FindOptions{})
		},
		OnPrev: func() {
			if isMarkdown() {
				a.stepMarkdownFind(st, -1)
				return
			}
			if q := querySig.Peek(); q != "" {
				a.runWebViewFind(st, q, mygo.FindOptions{FindNext: true, Backward: true})
			}
		},
		OnNext: func() {
			if isMarkdown() {
				a.stepMarkdownFind(st, +1)
				return
			}
			if q := querySig.Peek(); q != "" {
				a.runWebViewFind(st, q, mygo.FindOptions{FindNext: true})
			}
		},
		OnClose: func() { a.closePreviewFind(st) },
	})
	ui.OnCleanup(st.Find.bindFocus(bar.Focus))
}
