// panel_preview_quote.go 管理右侧文件预览（Markdown 渲染与只读代码/源码编辑器）的划词引用浮条、行号提取与右键引用菜单。
package preview

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const previewSelectionQuoteGap float32 = 8

type previewSelQuoteGeom struct {
	visible    bool
	readyAt    time.Time
	side       ui.Side
	placement  overlay.PopoverPlacement
	anchorWinX float32
	top        float32
	h          float32
	quote      string
	startLine  int
	endLine    int
}

type previewSelQuoteSource struct {
	keyPrefix             string
	viewportEl            ui.Element
	readScrollY           func() float32
	readScrollYUntracked  func() float32
	isSelecting           func() bool
	hasFocus              func() bool
	readQuote             func() (text string, startLine, endLine int)
	resolveKeyboardAnchor func(vpRect ui.Rect, scrollY, lineH float32) (anchorLocalX, topDocY, spanH float32, ok bool)
	onCardScroll          func(ui.ScrollEvent) bool
}

func (a *view) buildPreviewDraftQuote(st *TabState, rawText string, startLine, endLine int) (state.DraftQuote, bool) {
	text := strings.TrimSpace(rawText)
	if text == "" {
		return state.DraftQuote{}, false
	}
	var srcPath, srcLabel string
	if st != nil {
		srcPath = strings.TrimSpace(st.Path)
		srcLabel = strings.TrimSpace(st.RelPath)
		if srcLabel == "" && strings.TrimSpace(st.DocMemoryName) != "" {
			srcLabel = strings.TrimSpace(st.DocMemoryName)
		}
		if srcLabel == "" && srcPath != "" {
			srcLabel = filepath.Base(srcPath)
		}
		if st.TextTruncated && st.TextSlice == SliceTail {
			// 因为大文件末尾切片的缓冲区行号与原磁盘文件不对齐，所以不附带伪行号。
			startLine, endLine = 0, 0
		}
	}
	if startLine <= 0 {
		startLine, endLine = 0, 0
	} else if endLine < startLine {
		endLine = startLine
	}
	return state.DraftQuote{
		Text:        text,
		From:        "file",
		SourcePath:  srcPath,
		SourceLabel: srcLabel,
		StartLine:   startLine,
		EndLine:     endLine,
	}, true
}

func (a *view) quotePreviewSelection(st *TabState, rawText string, startLine, endLine int) {
	if a == nil || a.host == nil || a.host.AddFileQuote == nil {
		return
	}
	q, ok := a.buildPreviewDraftQuote(st, rawText, startLine, endLine)
	if !ok {
		return
	}
	sid := a.ownerSessionForPreviewState(st)
	fromPopout := st != nil && st.isPopout()
	a.host.AddFileQuote(q, sid, fromPopout)
}

func editorSelectionLineRange(ed *editor.State) (startLine, endLine int) {
	if ed == nil || ed.Buffer == nil {
		return 0, 0
	}
	sel := ed.Selection()
	if sel.Empty() {
		return 0, 0
	}
	startOff, endOff := sel.Start(), sel.End()
	startPos := ed.Buffer.Pos(startOff)
	endPos := ed.Buffer.Pos(endOff)
	startLine = startPos.Line + 1
	endLine = endPos.Line + 1
	// 若选区尾部恰好落在下一行第 0 列（整行含末尾换行符），不把空白首列算进下一行。
	if endOff > startOff && endPos.Col == 0 && endLine > startLine {
		endLine--
	}
	return startLine, endLine
}

func (a *view) bindPreviewMarkdownContextMenu(selectHost ui.Element, st *TabState, q *state.SelectionQuoteState) {
	c := ui.Current()
	selectHost.ContextMenu(func(menu *ui.Menu) {
		theme.StylePopoverMenu(menu)
		if a.host.AddFileQuote != nil {
			selQuote := display.FormatSelectedTexts(ui.Untrack(selectHost.SelectedTexts), nil)
			if strings.TrimSpace(selQuote) != "" {
				label := locales.In(ui.Untrack(c.Locale)).ChatQuoteToComposer()
				menu.Item(label).OnClick(func() {
					a.quotePreviewSelection(st, selQuote, 0, 0)
					q.Dismiss()
					q.Bump()
				})
				menu.Separator()
			}
		}
		menu.EditItems()
	})
}

func (a *view) mountPreviewMarkdownSelectionQuote(
	tabID int,
	st *TabState,
	q *state.SelectionQuoteState,
	selectHost, viewportEl ui.Element,
	scrollSt *ui.ScrollState,
) {
	a.mountPreviewSelectionQuoteHost(st, q, previewSelQuoteSource{
		keyPrefix:            fmt.Sprintf("prev-md-quote-%d-%d", tabID, st.ContentGen),
		viewportEl:           viewportEl,
		readScrollY:          scrollSt.Y,
		readScrollYUntracked: func() float32 { return ui.Untrack(scrollSt.Y) },
		isSelecting:          selectHost.Selecting,
		hasFocus:             selectHost.FocusWithin,
		readQuote: func() (string, int, int) {
			return display.FormatSelectedTexts(selectHost.SelectedTexts(), nil), 0, 0
		},
		resolveKeyboardAnchor: func(vpRect ui.Rect, scrollY, lineH float32) (float32, float32, float32, bool) {
			if vpRect.W <= 0 || vpRect.H <= 0 {
				return 0, 0, 0, false
			}
			return vpRect.W / 2, max(float32(0), scrollY+12), lineH * 1.1, true
		},
		onCardScroll: func(ev ui.ScrollEvent) bool {
			if scrollSt == nil || !viewportEl.Valid() || ev.DY == 0 || ev.Mods&(ui.Ctrl|ui.Cmd) != 0 || (ev.Mods&ui.Shift != 0 && ev.DX == 0) {
				return false
			}
			dx, dy := ev.DX, ev.DY
			if dx < 0 {
				dx = -dx
			}
			if dy < 0 {
				dy = -dy
			}
			if dx > dy {
				return false
			}
			curY, maxY := ui.Untrack(scrollSt.Y), ui.Untrack(scrollSt.MaxY)
			nextY := min(maxY, max(float32(0), curY+ev.DY))
			if nextY == curY {
				return false
			}
			viewportEl.ScrollTo(ui.Untrack(scrollSt.X), nextY)
			return true
		},
	})
}

func (a *view) mountPreviewEditorSelectionQuote(
	tabID int,
	st *TabState,
	q *state.SelectionQuoteState,
	editorWrap ui.Element,
	mountedEd *editor.State,
) {
	a.mountPreviewSelectionQuoteHost(st, q, previewSelQuoteSource{
		keyPrefix:            fmt.Sprintf("prev-ed-quote-%d-%d", tabID, st.ContentGen),
		viewportEl:           editorWrap,
		readScrollY:          func() float32 { return float32(mountedEd.ScrollY()) },
		readScrollYUntracked: func() float32 { return float32(ui.Untrack(mountedEd.ScrollY)) },
		isSelecting:          func() bool { return false },
		hasFocus:             editorWrap.FocusWithin,
		readQuote: func() (string, int, int) {
			txt := mountedEd.SelectedText()
			if strings.TrimSpace(txt) == "" {
				return "", 0, 0
			}
			startLine, endLine := editorSelectionLineRange(mountedEd)
			return txt, startLine, endLine
		},
		resolveKeyboardAnchor: func(vpRect ui.Rect, scrollY, lineH float32) (float32, float32, float32, bool) {
			sel := mountedEd.Selection()
			if sel.Empty() || vpRect.W <= 0 || vpRect.H <= 0 {
				return 0, 0, 0, false
			}
			rStart, okStart := mountedEd.Rect(sel.Start())
			rEnd, okEnd := mountedEd.Rect(sel.End())
			switch {
			case okStart && okEnd:
				top := min(rStart.Y, rEnd.Y)
				bot := max(rStart.Y+rStart.H, rEnd.Y+rEnd.H)
				x := (rStart.X + rEnd.X) / 2
				if rEnd.Y > rStart.Y+1 {
					x = min(max(rStart.X+48, vpRect.W*0.35), vpRect.W-12)
				}
				return min(max(x, 0), vpRect.W), max(float32(0), top+scrollY), max(lineH*1.1, bot-top), true
			case okStart:
				return min(max(rStart.X+48, 0), vpRect.W), max(float32(0), rStart.Y+scrollY), max(lineH*1.1, rStart.H), true
			case okEnd:
				return min(max(rEnd.X, 0), vpRect.W), max(float32(0), rEnd.Y+scrollY), max(lineH*1.1, rEnd.H), true
			default:
				return vpRect.W / 2, max(float32(0), scrollY+12), lineH * 1.1, true
			}
		},
	})
}

func (a *view) isPreviewSelectionOverlayBlocked(st *TabState, winScope *state.WindowScope) bool {
	if st != nil && st.TreePopoverOpen {
		return true
	}
	isPopoutWin := (winScope != nil && winScope.Popout) || (st != nil && st.isPopout())
	if isPopoutWin {
		winID := ""
		if winScope != nil {
			winID = winScope.WindowID
		} else if st != nil {
			winID = st.Owner.WindowID
		}
		return a.app.HasPopoutModalOpen(winID) ||
			(winScope != nil && (winScope.AnchorPaneID != "" || winScope.HasAnyPanePopoverOpen()))
	}
	return a.host.HasAnyOverlayOpen != nil && a.host.HasAnyOverlayOpen()
}

func (a *view) mountPreviewSelectionQuoteHost(st *TabState, q *state.SelectionQuoteState, src previewSelQuoteSource) {
	if a == nil || a.host == nil || a.host.AddFileQuote == nil || q == nil || !src.viewportEl.Valid() {
		return
	}
	c := ui.Current()
	pal := theme.Reader()
	winScope := a.app.CurrentWindow()
	if winScope != nil {
		ui.OnCleanup(winScope.RegisterSelectionQuoteObserver(q, src.readScrollYUntracked))
	}
	ui.AfterFrame(func() {
		if src.viewportEl.Valid() {
			q.ListRect = src.viewportEl.Bounds()
		}
	})
	src.viewportEl.ObserveInput(func(ev ui.InputEvent) {
		// 因为右侧面板可被拖拽调宽，在每次指针按下前刷新实时视口矩形，确保松手换算坐标不滞后。
		if ev.Kind == ui.InputPointerDown && src.viewportEl.Valid() {
			q.ListRect = src.viewportEl.Bounds()
		}
		if q.ObserveListInput(ev, src.readScrollYUntracked()) {
			q.Bump()
		}
	})

	winSize := c.Size()
	geomMemo := ui.NewMemo(func() previewSelQuoteGeom {
		_ = q.EnsureTick().Get()
		scrollY := src.readScrollY()
		_ = a.app.Signals.Watch(kit.DomainOverlays)
		_ = a.app.Signals.Watch(kit.DomainPanel)
		if st == nil || !st.Visible || src.isSelecting() || q.Pressing {
			return previewSelQuoteGeom{}
		}
		selQuote, startLine, endLine := src.readQuote()
		if strings.TrimSpace(selQuote) == "" {
			// 因为 ObserveInput 在按键捕获阶段先于编辑器/Selectable 消费键盘选区刷新本 Memo，
			// 所以 KeyboardPending 挂起期间不调用 q.Reset()，等待紧随其后的选区信号生效。
			if !q.KeyboardPending {
				q.Reset()
			}
			return previewSelQuoteGeom{}
		}
		if a.isPreviewSelectionOverlayBlocked(st, winScope) {
			return previewSelQuoteGeom{}
		}
		if !src.hasFocus() {
			if q.LastQuote != "" {
				q.HasAnchor = false
				q.ReadyAt = time.Time{}
				q.Dismissed = true
				q.LastQuote = selQuote
			}
			return previewSelQuoteGeom{}
		}
		vpRect := src.viewportEl.Bounds()
		if vpRect.W <= 0 || vpRect.H <= 0 {
			return previewSelQuoteGeom{}
		}
		if !q.HasAnchor && q.KeyboardPending {
			q.KeyboardPending = false
			if src.resolveKeyboardAnchor != nil && (!q.Dismissed || selQuote != q.LastQuote) {
				lineH := a.app.Prefs.FontSizeValue() * 1.6
				if ax, topDocY, spanH, ok := src.resolveKeyboardAnchor(vpRect, scrollY, lineH); ok {
					q.AnchorLocalX = ax
					q.AnchorTopDocY = topDocY
					q.AnchorSpanH = spanH
					q.HasAnchor = true
					q.Dismissed = false
					q.ReadyAt = time.Time{}
				}
			}
		}
		if !q.HasAnchor || q.Dismissed {
			return previewSelQuoteGeom{}
		}
		if !q.ReadyAt.IsZero() && c.Now().Before(q.ReadyAt) {
			return previewSelQuoteGeom{readyAt: q.ReadyAt}
		}
		viewTop := vpRect.Y + q.AnchorTopDocY - scrollY
		viewBot := viewTop + q.AnchorSpanH
		if viewBot <= vpRect.Y+2 || viewTop >= vpRect.Y+vpRect.H-2 {
			return previewSelQuoteGeom{}
		}
		visTop := max(viewTop, vpRect.Y)
		visBot := max(visTop+1, min(viewBot, vpRect.Y+vpRect.H))
		placement, side := overlay.PlacementTop, ui.SideTop
		if visTop-previewSelectionQuoteGap-30 < vpRect.Y && visBot+previewSelectionQuoteGap+30 <= vpRect.Y+vpRect.H {
			placement, side = overlay.PlacementBottom, ui.SideBottom
		}
		halfW := q.CardWidth / 2
		if halfW <= 0 {
			halfW = 58
		}
		anchorWinX := vpRect.X + q.AnchorLocalX
		minX := max(overlay.PopoverEdgeMargin+halfW, vpRect.X+8+halfW)
		maxX := min(winSize.Get().Width-overlay.PopoverEdgeMargin-halfW, vpRect.X+vpRect.W-8-halfW)
		if maxX >= minX {
			anchorWinX = min(max(anchorWinX, minX), maxX)
		}
		q.LastQuote = selQuote
		return previewSelQuoteGeom{
			visible:    true,
			side:       side,
			placement:  placement,
			anchorWinX: anchorWinX,
			top:        visTop,
			h:          visBot - visTop,
			quote:      selQuote,
			startLine:  startLine,
			endLine:    endLine,
		}
	})

	var readyCancel func()
	stopReady := func() {
		if readyCancel != nil {
			readyCancel()
			readyCancel = nil
		}
	}
	ui.OnCleanup(stopReady)
	ui.Watch(func() int64 { return geomMemo.Get().readyAt.UnixNano() }, func(ns, _ int64) {
		stopReady()
		if ns > 0 {
			if wait := time.Unix(0, ns).Sub(c.Now()); wait > 0 {
				readyCancel = c.After(max(time.Millisecond, wait), func() {
					readyCancel = nil
					q.Bump()
				})
			}
		}
	})

	type barMountKey struct {
		visible   bool
		side      ui.Side
		placement overlay.PopoverPlacement
	}
	mountMemo := ui.NewMemo(func() barMountKey {
		g := geomMemo.Get()
		return barMountKey{visible: g.visible, side: g.side, placement: g.placement}
	})

	ui.DynamicOn(mountMemo.Get, func(mk barMountKey) {
		if !mk.visible {
			return
		}
		dismiss := func() {
			q.Dismiss()
			q.Bump()
		}
		ui.Overlay(func() {
			target := ui.Box().Key(src.keyPrefix+"-anchor").Style(
				s.Position(s.Absolute),
				s.Width(1),
				s.Left(func() s.Length { return s.Px(geomMemo.Get().anchorWinX) }),
				s.Top(func() s.Length { return s.Px(geomMemo.Get().top) }),
				s.Height(func() s.Length { return s.Px(max(float32(1), geomMemo.Get().h)) }),
			).IgnoreInput(true)
			place := ui.Placement{
				Side:       mk.side,
				Align:      s.Center,
				Offset:     previewSelectionQuoteGap,
				EdgeMargin: overlay.PopoverEdgeMargin,
			}
			ui.AttachTo(target, place, func(_ ui.Element) {
				motionWrap := theme.ApplyMotion(
					ui.Box().Key(src.keyPrefix+"-motion").Style(s.Overflow(s.Visible)),
					overlay.PopoverMotion(mk.placement),
				)
				motionWrap.Children(func() {
					card := ui.Row().Key(src.keyPrefix+"-bar").Style(
						s.Align(s.Center),
						s.BorderWidth(1),
						s.Overflow(s.Clip),
						theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
							return s.Of(
								s.Radius(cur.RBtn),
								s.Background(cur.Float),
								s.BorderColor(cur.LineFloat),
								theme.PopoverShadowAttr(cur.DarkMix),
							)
						}),
					).KeepFocus().Role(ui.RoleMenu).Label(locales.ChatQuoteSelectionLabel)
					card.ObserveInput(func(ev ui.InputEvent) { q.ObserveCardInput(ev) })
					if src.onCardScroll != nil {
						// 因为预览划词浮条挂在独立 Overlay 层，不在滚动容器父子链中，所以透传竖向滚轮以免卡死双指滚动。
						card.OnScroll(src.onCardScroll)
					}
					card.OverlayShortcut(0, ui.KeyEscape, dismiss)
					ui.AfterFrame(func() {
						if card.Valid() {
							if r := card.Bounds(); r.W > 0 {
								q.CardWidth = r.W
							}
						}
					})
					card.Children(func() {
						primitive.ClickableBox(primitive.ClickableBoxSpec{
							Key:     src.keyPrefix + "-btn",
							Label:   locales.ChatQuoteToComposer,
							Tone:    primitive.ToneGhost,
							Height:  28,
							Padding: s.Padding(0, 10),
							Gap:     6,
							Role:    ui.RoleMenuItem,
							OnClick: func() {
								g := geomMemo.Peek()
								a.quotePreviewSelection(st, g.quote, g.startLine, g.endLine)
								dismiss()
							},
							Children: func(_ primitive.InteractiveState) {
								ui.Icon(icons.QuoteOpen).Style(
									s.Width(12.5),
									s.Height(12.5),
									s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkMuted })),
								)
								ui.Text(locales.ChatQuoteToComposer).Style(
									s.FontSize(12),
									s.FontWeight(theme.WeightMedium),
									s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Ink })),
									s.SingleLine(true),
								)
							},
						}).KeepFocus()
					})
				})
			})
		})
	})
}
