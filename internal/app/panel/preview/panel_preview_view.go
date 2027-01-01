// panel_preview_view.go 渲染文本/Markdown/图片/PDF 预览窗格及文件图标、体积格式化辅助。
package preview

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	statetranscript "plume/internal/app/state/interaction/transcript"

	"plume/internal/app/state/kit"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/engines/markdown"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// refreshPreviewIfChangedAt 通过单次轻量 os.Stat 比对磁盘 mtime/size，零常驻 FD 实现外部改动热刷新。
func (a *view) refreshPreviewIfChangedAt(tabID int, st *TabState, targetLine int) {
	if st == nil || st.Path == "" || st.Loading {
		return
	}
	update := a.app.RT.DispatchFn()
	if update == nil {
		return
	}
	prevMode := st.Mode
	switch prevMode {
	case ModeCode, ModeMarkdown, ModeHTML, ModeImage, ModeBinary, ModeError:
	default:
		// 加载中、音视频播放与多页 PDF WebView 不自动打断当前状态。
		return
	}
	gen := st.LoadGen
	filePath := st.Path
	prevMod := st.ModTime
	prevSize := st.SizeBytes
	parentCtx := st.LoadCtx
	if parentCtx == nil {
		parentCtx = a.app.RT.LifeContext()
	}
	go func() {
		if parentCtx.Err() != nil {
			return
		}
		info, err := os.Stat(filePath)
		if err != nil || !info.Mode().IsRegular() || parentCtx.Err() != nil {
			return
		}
		changed := prevMode == ModeError ||
			(!prevMod.IsZero() && !info.ModTime().Equal(prevMod)) ||
			info.Size() != prevSize
		if !changed {
			return
		}
		update(func() {
			if st.LoadGen != gen || st.Path != filePath || st.Loading || st.Mode == ModeLoading {
				return
			}
			if targetLine > 0 {
				st.TargetLine = targetLine
				st.RevealLine = targetLine
				st.RevealAt = time.Time{}
				st.PendingScrollY = 0
			} else {
				capturePreviewScroll(st)
			}
			a.loadFilePreviewForTab(tabID, st, previewLoadOpts{
				keepTextSlice: true,
				keepContent:   st.Mode != ModeError,
			})
		})
	}()
}

type previewBodyKey struct {
	mode          Mode
	contentGen    int
	showSource    bool
	textTruncated bool
	textSlice     TextSlice
	hasBuf        bool
	hasBitmap     bool
	pdfFailed     bool
	htmlFailed    bool
	docFailed     bool
	pluginViewer  bool
	textLen       int
}

// buildPreviewPane 渲染右侧「文件预览」标签页：顶栏常驻与下拉树弹层独立挂载，正文仅在内容或视图模式变化时重建。
func (a *view) buildPreviewPane(ref statewf.PanelTabRef) {
	if !ref.Valid() {
		return
	}
	st := a.host.ensureTabState(ref)
	if st == nil {
		return
	}
	tabID := ref.ID
	if st.Block != nil {
		a.buildBlockPane(tabID, st)
		return
	}
	c := ui.Current()
	pal := theme.Reader()
	ui.Column().Key(fmt.Sprintf("preview-pane-%d", tabID)).Style(
		s.Grow(1), s.MinHeight(0), s.Width(s.Fill),
	).Children(func() {
		a.buildPreviewHeader(tabID, st)
		a.buildPreviewFindBar(tabID, st)
		a.buildPopoutPreviewFindShortcut(st)
		ui.DynamicOn(func() previewBodyKey {
			_ = a.app.PanelSignals().WatchPreview()
			_ = a.app.PluginsSignals().WatchCatalog()
			return previewBodyKey{
				mode: st.Mode, contentGen: st.ContentGen, showSource: st.ShowSource,
				textTruncated: st.TextTruncated, textSlice: st.TextSlice, hasBuf: st.Buf != nil, hasBitmap: st.Bitmap != nil,
				pdfFailed: st.PdfWebViewFailed, htmlFailed: st.HTMLWebViewFailed,
				docFailed:    st.DocWebViewFailed,
				pluginViewer: st.Mode != ModeLoading && st.Mode != ModeError && a.hasPluginDocumentViewer(st),
				textLen:      len(st.Text),
			}
		}, func(_ previewBodyKey) {
			if st.Mode != ModeLoading && st.Mode != ModeError && a.tryBuildPluginDocumentViewer(tabID, st) {
				return
			}
			if st.PluginDocViewerMounted {
				a.cleanupPluginDocumentViewer(tabID, st)
			}
			switch st.Mode {
			case ModeLoading:
				ui.Column().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
					ui.Text(locales.PreviewLoading).Style(
						s.FontSize(13), s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint })),
					)
				})
			case ModeError:
				feedback.EmptyState(feedback.EmptySpec{
					Key:       fmt.Sprintf("prev-err-%d", tabID),
					Icon:      icons.TriangleAlert,
					IconSize:  24,
					IconColor: pal.Peek().Danger,
					Title:     locales.PreviewOpenFailedTitle,
					Subtitle:  func() string { return st.ErrText },
					Actions: func() {
						kit.PanelActionButton(fmt.Sprintf("prev-err-retry-%d", tabID), locales.CommonRetry, func() {
							a.loadFilePreviewForTab(tabID, st, previewLoadOpts{})
						})
					},
				})
			case ModeCode:
				if st.TextTruncated {
					a.buildLargeTextBanner(tabID, st)
				}
				if st.Buf != nil {
					a.renderPreviewEditor(tabID, st, fmt.Sprintf("prev-ed-%d-%d", tabID, st.ContentGen))
				}
			case ModeMarkdown:
				if st.ShowSource && st.Buf != nil {
					a.renderPreviewEditor(tabID, st, fmt.Sprintf("prev-md-ed-%d-%d", tabID, st.ContentGen))
				} else {
					a.renderPreviewMarkdown(tabID, st)
				}
			case ModeHTML:
				if st.ShowSource {
					if st.TextTruncated {
						a.buildLargeTextBanner(tabID, st)
					}
					if st.Buf != nil {
						a.renderPreviewEditor(tabID, st, fmt.Sprintf("prev-html-ed-%d-%d", tabID, st.ContentGen))
					}
				} else {
					a.buildHTMLPreviewPane(tabID, st)
				}
			case ModeImage:
				a.buildImagePreviewPane(tabID, st)
			case ModeVideo:
				a.buildVideoPreviewPane(tabID, st)
			case ModeAudio:
				a.buildAudioPreviewPane(tabID, st)
			case ModePDF:
				a.buildPDFPreviewPane(tabID, st)
			case ModeDocument:
				a.buildDocumentPreviewPane(tabID, st)
			default: // ModeBinary
				fallbackIcon := icons.File
				if st.FallbackReason == FallbackImageTooLarge || st.FallbackReason == FallbackImageDecodeFailed {
					fallbackIcon = icons.Image
				}
				feedback.EmptyState(feedback.EmptySpec{
					Key:   fmt.Sprintf("prev-bin-%d", tabID),
					Icon:  fallbackIcon,
					Title: func() string { return filepath.Base(st.Path) },
					Subtitle: func() string {
						_, sub := previewFallbackPresentation(locales.In(c.Locale()), st)
						return sub
					},
					Actions: func() {
						a.buildPreviewOpenRevealActions(fmt.Sprintf("prev-bin-%d", tabID), st.Path, false, nil)
					},
				})
			}
		})
	})
	overlay.PopoverHost(func() bool {
		_ = a.app.PanelSignals().WatchPanelModal()
		return st.TreePopoverOpen && st.TreeKey != "" && a.host.BuildPreviewFileTree != nil && a.host.PreparePreviewFileTree != nil
	}, func() {
		a.buildPreviewFileTreePopover(tabID, st)
	})
}

func (a *view) renderPreviewEditor(tabID int, st *TabState, key string) {
	c, pal, buf := ui.Current(), theme.Reader(), st.Buf
	if buf == nil {
		return
	}
	ed := &editor.State{
		Buffer:            buf,
		ReadOnly:          true,
		SoftWrap:          st.Wrap,
		GutterPadding:     10,
		Whitespace:        editor.WhitespaceNone,
		NoStickyScroll:    true,
		NoScrollPastEnd:   true,
		NoScrollbarCarets: true,
	}
	applyEdProps := func(cur theme.Palette) {
		if a.host.PlumeEditorTheme != nil {
			ed.Theme = a.host.PlumeEditorTheme(cur, cur.Shell)
		}
		ed.Font = editor.Font{Family: a.app.ResolvedCodeFont(), Size: a.app.Prefs.CodeFontSizeValue()}
		ed.LineHeight, ed.SoftWrap = a.app.Prefs.CodeLineHeightValue(), st.Wrap
	}
	ui.Untrack(func() struct{} {
		applyEdProps(pal.Peek())
		return struct{}{}
	})

	lastJumpGen := st.JumpGen
	if st.TargetLine > 0 && st.TextSlice != SliceTail {
		jumpEditorToLine(ed, st.Text, st.TargetLine)
		initJumpGen := st.JumpGen
		// 延迟到当前帧全部同代窗格挂载完成后再清零 TargetLine，避免同帧第二窗格漏跳且不阻断后续重载滚动捕获。
		c.Post(func() {
			if st.Buf == buf && st.JumpGen == initJumpGen {
				st.TargetLine = 0
			}
		})
	} else if st.PendingScrollY > 0 {
		ed.SetScrollY(float64(st.PendingScrollY))
		initPending := st.PendingScrollY
		// 延迟到当前帧全部同代窗格挂载完成后再清零 PendingScrollY，避免同帧第二窗格漏恢复且防止滞留旧滚动位。
		c.Post(func() {
			if st.Buf == buf && len(st.mountedEds) > 0 && st.PendingScrollY == initPending {
				st.PendingScrollY = 0
			}
		})
	}

	slot := st.attachEditor(ed)
	ui.OnCleanup(func() {
		st.detachEditor(slot)
		if st.Buf == buf && len(st.mountedEds) == 0 {
			st.TargetLine = 0
			st.PendingScrollY = float32(ui.Untrack(ed.ScrollY))
		}
	})

	syncReveal := a.bindPreviewRevealHighlight(st, ed, pal)
	syncReveal()

	type edStyleKey struct {
		pal        theme.Palette
		darkMix    float32
		animating  bool
		font       editor.Font
		lineHeight float32
		codeLight  string
		codeDark   string
		wrap       bool
		jumpGen    uint64
		jumpLine   int
		revealLine int
		revealAt   time.Time
	}
	firstSync := true
	ui.Watch(func() edStyleKey {
		_ = a.app.PanelSignals().WatchPreview()
		cur := pal.Get()
		k := edStyleKey{
			darkMix:    theme.QuantizedDarkMix(cur.DarkMix),
			animating:  cur.Animating,
			font:       editor.Font{Family: a.app.ResolvedCodeFont(), Size: a.app.Prefs.CodeFontSizeValue()},
			lineHeight: a.app.Prefs.CodeLineHeightValue(),
			codeLight:  a.app.Prefs.CodeLightThemeID(),
			codeDark:   a.app.Prefs.CodeDarkThemeID(),
			wrap:       st.Wrap,
			jumpGen:    st.JumpGen,
			jumpLine:   st.JumpLine,
			revealLine: st.RevealLine,
			revealAt:   st.RevealAt,
		}
		// 换肤过渡动画期间仅按量化 DarkMix 步进同步，避免每帧触发 ed.Refresh() 导致 60fps 全量重排。
		if !cur.Animating {
			k.pal = cur
		}
		return k
	}, func(cur, prev edStyleKey) {
		if firstSync {
			firstSync = false
			return
		}
		if st.Buf != buf {
			return
		}
		curP := cur.pal
		if cur.animating {
			curP = pal.Peek()
		}
		applyEdProps(curP)
		jumped := cur.jumpGen != lastJumpGen
		if jumped {
			lastJumpGen = cur.jumpGen
			if cur.jumpLine > 0 && st.TextSlice != SliceTail {
				jumpEditorToLine(ed, st.Text, cur.jumpLine)
				st.TargetLine = 0
			}
		}
		if jumped || cur.revealLine != prev.revealLine || !cur.revealAt.Equal(prev.revealAt) {
			syncReveal()
		}
		ed.Refresh()
	})

	selQuote := &statetranscript.SelectionQuoteState{}
	extraMenu := a.previewEditorExtraMenu(st, ed, selQuote)
	edHost := kit.EditorViewWithMenu(ed, &slot.handle, extraMenu).Key(key).Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill))
	a.mountPreviewEditorSelectionQuote(tabID, st, selQuote, edHost, ed)
}

func (a *view) previewEditorExtraMenu(st *TabState, mountedEd *editor.State, selQuote *statetranscript.SelectionQuoteState) func(m locales.Messages, closeMenu func()) {
	if st == nil {
		return nil
	}
	filePath := st.Path
	relPath := st.RelPath
	canQuote := a.host.AddFileQuote != nil && mountedEd != nil
	if filePath == "" && !canQuote {
		return nil
	}
	return func(m locales.Messages, closeMenu func()) {
		c := ui.Current()
		if canQuote {
			selected := ui.Untrack(mountedEd.SelectedText)
			if strings.TrimSpace(selected) != "" {
				lines := ui.Untrack(func() [2]int {
					sl, el := editorSelectionLineRange(mountedEd)
					return [2]int{sl, el}
				})
				overlay.MenuSeparator()
				overlay.MenuItem(overlay.MenuItemSpec{
					Key:   "prev-ed-ctx-quote",
					Icon:  icons.QuoteOpen,
					Title: m.ChatQuoteToComposer,
					OnClick: func() {
						closeMenu()
						a.quotePreviewSelection(st, selected, lines[0], lines[1])
						if selQuote != nil {
							selQuote.Dismiss()
							selQuote.Bump()
						}
					},
				})
			}
		}
		if filePath == "" {
			return
		}
		overlay.MenuSeparator()
		copyTitle := m.SettingsModelsCopyPath
		copyTarget := filePath
		if relPath != "" {
			copyTitle = m.MdContextCopyRelPath
			copyTarget = relPath
		}
		overlay.MenuItem(overlay.MenuItemSpec{
			Key:   "prev-ed-ctx-copy-path",
			Icon:  icons.Copy,
			Title: copyTitle,
			OnClick: func() {
				closeMenu()
				if c != nil {
					c.WriteClipboard(copyTarget)
				}
				a.app.PushToast(ui.Toast{Title: m.MdContextCopiedPathToast(), Type: "success"})
			},
		})
		overlay.MenuItem(overlay.MenuItemSpec{
			Key:   "prev-ed-ctx-reveal",
			Icon:  icons.FolderOpen,
			Title: m.SettingsRevealInFinder,
			OnClick: func() {
				closeMenu()
				mygo.Shell.ShowItemInFolder(filePath)
			},
		})
		overlay.MenuItem(overlay.MenuItemSpec{
			Key:   "prev-ed-ctx-open-default",
			Icon:  icons.ExternalLink,
			Title: m.PreviewOpenDefault,
			OnClick: func() {
				closeMenu()
				a.app.OpenLocalPath(filePath)
			},
		})
	}
}

func (a *view) buildLargeTextBanner(tabID int, st *TabState) {
	pal := theme.Reader()
	totalStr, shownStr := kit.FormatByteSize(st.SizeBytes), kit.FormatByteSize(st.TextShownBytes)
	nextSlice := SliceTail
	if st.TextSlice == SliceTail {
		nextSlice = SliceHead
	}
	ui.Row().Key(fmt.Sprintf("prev-large-banner-%d", tabID)).Style(
		s.NoShrink(true), s.Width(s.Fill), s.Padding(6, 10), s.Gap(8), s.Align(s.Center), s.BorderWidth(0, 0, 1, 0),
		theme.StyleOf(pal, func(cur theme.Palette) s.Attr { return s.Of(s.Background(cur.Card), s.BorderColor(cur.LineSoft)) }),
	).Children(func() {
		ui.Text(func() string {
			if st.TextSlice == SliceTail {
				return locales.PreviewLargeTextTailNote(totalStr, shownStr)
			}
			return locales.PreviewLargeTextHeadNote(totalStr, shownStr)
		}).Style(
			s.FontSize(11.5),
			s.TextColor(s.Palette.TextMuted),
			s.FontFeatures("tnum"), s.SingleLine(true), s.Grow(1), s.MinWidth(0),
		)
		action.Button(action.ButtonSpec{
			Key:  fmt.Sprintf("prev-large-slice-%d", tabID),
			Tone: action.ToneCard,
			Size: action.SizeXS,
			Label: func() string {
				if st.TextSlice == SliceTail {
					return locales.PreviewLargeTextShowHead()
				}
				return locales.PreviewLargeTextShowTail()
			},
			OnClick: func() {
				st.TextSlice, st.TextForceFull = nextSlice, false
				st.RevealLine, st.RevealAt, st.PendingScrollY = 0, time.Time{}, 0
				kit.EnsureScroll(&st.ScrollState).ScrollTo(0, 0)
				a.loadFilePreviewForTab(tabID, st, previewLoadOpts{keepTextSlice: true})
			},
		})
		if st.SizeBytes <= MaxPreviewForceFullTextBytes {
			action.Button(action.ButtonSpec{
				Key:   fmt.Sprintf("prev-large-full-%d", tabID),
				Label: locales.PreviewLargeTextLoadFull,
				Tone:  action.ToneCard,
				Size:  action.SizeXS,
				OnClick: func() {
					st.TextSlice, st.TextForceFull, st.PendingScrollY = SliceFull, true, 0
					kit.EnsureScroll(&st.ScrollState).ScrollTo(0, 0)
					a.loadFilePreviewForTab(tabID, st, previewLoadOpts{keepTextSlice: true})
				},
			})
		}
	})
}

func (a *view) renderPreviewMarkdown(tabID int, st *TabState) {
	pal := theme.Reader()
	if a.host.ReplyMarkdownTheme != nil {
		st.Md.Theme = func() *markdown.Theme { return a.host.ReplyMarkdownTheme(pal.Get()) }
	}
	st.Md.WrapCode = previewMarkdownWrapCode(len(st.Text))
	st.Md.ShareSelection = true
	st.Md.Reveal = nil
	if a.host.ConfigureDocumentMarkdownOptions != nil {
		a.host.ConfigureDocumentMarkdownOptions(&st.Md, filepath.Dir(st.Path), st.Text)
	}
	a.attachPreviewMarkdownSearch(st, pal)
	scrollSt := kit.EnsureScroll(&st.ScrollState)
	prep := st.MdPrepared
	if (prep == nil || prep.Source() != st.Text) && len(st.Text) >= previewMdChunkMinBytes {
		prep = preparePreviewMarkdown(st.Text)
		st.MdPrepared = prep
	}
	selQuote := &statetranscript.SelectionQuoteState{}
	if prep != nil && prep.ChunkCount() > 1 {
		indices := make([]int, prep.ChunkCount())
		for i := range indices {
			indices[i] = i
		}
		wrap := ui.Box().Key(fmt.Sprintf("prev-md-list-wrap-%d-%d", tabID, st.ContentGen)).
			Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Overflow(s.Clip))
		a.bindPreviewMarkdownContextMenu(wrap, st, selQuote)
		wrap.Selectable()
		var listEl *ui.ListElement[int, int]
		wrap.Children(func() {
			anchor := layout.NewResizeScrollAnchor()
			listEl = ui.List(indices, func(i int) int { return i }, func(i int, row ui.ListRow) {
				anchor.TrackRow(row.Index, row.Element())
				topPad, botPad := float32(12), float32(0)
				if i > 0 {
					var mdTheme *markdown.Theme
					if st.Md.Theme != nil {
						mdTheme = ui.Untrack(st.Md.Theme)
					}
					topPad = prep.ChunkTopGap(i, mdTheme)
				}
				if i == prep.ChunkCount()-1 {
					botPad = 12
				}
				ui.Box().Key(fmt.Sprintf("prev-md-chunk-wrap-%d-%d", tabID, i)).Style(
					s.Width(s.Fill), s.MinWidth(0), s.Padding(topPad, 12, botPad, 12),
				).Children(func() {
					markdown.ViewChunk(prep, i, &st.Md).Key(fmt.Sprintf("prev-md-chunk-%d-%d-%d", tabID, st.ContentGen, i))
				})
			}).RowStyle(s.Of(s.Radius(0), s.Padding(0), s.Width(s.Fill))).Overscan(previewMarkdownOverscan(len(st.Text))).OnWidth(anchor.OnWidth)
			listEl.HoldRow(func() (int, float32, bool) {
				return anchor.Resolve(listEl.Bounds, listEl.Visible, func() float32 { return ui.Untrack(scrollSt.Y) }, nil)
			})
			ui.Watch(scrollSt.Scrolling, func(scrolling, _ bool) {
				if scrolling {
					anchor.ClearLock()
				}
			})
			listEl.Key(fmt.Sprintf("prev-md-list-%d-%d", tabID, st.ContentGen)).
				TrackScroll(scrollSt).Scrollbars(false).
				Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Height(s.Fill))
			st.Find.ScrollChunk = func(idx int) {
				if listEl != nil {
					listEl.ScrollTo(idx, s.Center)
				}
			}
			ui.OnCleanup(func() { st.Find.ScrollChunk = nil })
			layout.AttachNativeListPhysics(fmt.Sprintf("prev-md-scroll-%d-%d", tabID, st.ContentGen), wrap, listEl.Element, scrollSt, layout.NativeScrollOptions{
				TopInset: 6, BottomInset: func() float32 { return 6 },
				OnScrollEvent: func(_ ui.ScrollEvent) { anchor.ClearLock() },
			})
		})
		a.mountPreviewMarkdownSelectionQuote(tabID, st, selQuote, wrap, listEl.Element, scrollSt, func(dy float32) bool {
			// 分块虚拟列表改走锚点相对推进 ScrollBy，避免 Element.ScrollTo 按估算总高跳位。
			return listEl != nil && listEl.Valid() && listEl.ScrollBy(dy)
		})
		return
	}
	selectHost := ui.Box().Key(fmt.Sprintf("prev-md-single-host-%d-%d", tabID, st.ContentGen)).
		Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Overflow(s.Clip))
	a.bindPreviewMarkdownContextMenu(selectHost, st, selQuote)
	selectHost.Selectable()
	var scEl ui.Element
	selectHost.Children(func() {
		layout.NativeScroll(fmt.Sprintf("prev-md-scroll-%d", tabID), scrollSt, layout.NativeScrollOptions{
			TopInset: 6, BottomInset: func() float32 { return 6 },
			OnScrollElement: func(el ui.Element) { scEl = el },
		}, func() {
			ui.Box().Key(fmt.Sprintf("prev-md-wrap-%d", tabID)).Style(
				s.Width(s.Fill), s.MinWidth(0), s.Padding(12, 12),
			).Children(func() {
				markdown.View(st.Text, &st.Md).Key(fmt.Sprintf("prev-md-view-%d-%d", tabID, st.ContentGen))
			})
		})
	})
	a.mountPreviewMarkdownSelectionQuote(tabID, st, selQuote, selectHost, scEl, scrollSt, nil)
}
