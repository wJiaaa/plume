// chat_selection_quote.go 管理正文划词选区监听状态、多窗格 PaneRect 命中与悬浮“引用选中内容”及插件扩展气泡弹层。
package transcript

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/engines/nativeui"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func canQuoteToPaneComposer(cp *pane.ChatPane) bool {
	return cp == nil || (!cp.Child.ReadOnly && !cp.Child.ComposerDisabled)
}

type selQuoteGeom struct {
	visible               bool
	canQuote              bool
	readyAt               time.Time
	side                  ui.Side
	placement             overlay.PopoverPlacement
	anchorWinX, top, h    float32
	quote, from, pluginID string
}

func (a *view) pluginSelectionActions(
	cp *pane.ChatPane,
	view *state.SessionView,
	quote, from string,
	msgs locales.Messages,
) []stateplugins.SelectionActionItem {
	if a.host.SelectionActions == nil {
		return nil
	}
	return a.host.SelectionActions(stateplugins.SelectionActionReq{
		PaneID:       paneID(cp),
		SessionID:    paneSessionID(cp, view),
		SelectedText: quote,
		FromLabel:    from,
		IsChild:      cp != nil && cp.IsChild(),
	}, msgs)
}

// buildSelectionQuotePopoverFor 保留静态快照入口以兼容测试直接调用。
func (a *view) buildSelectionQuotePopoverFor(
	view *state.SessionView,
	cp *pane.ChatPane,
	listEl ui.Element,
	listRect, focusedRowRect ui.Rect,
	selectedQuote, selectedFrom string,
	_ time.Time,
) {
	a.buildSelectionQuoteHostCore(
		view,
		cp,
		listEl,
		func() ui.Rect { return listRect },
		func() ui.Rect { return focusedRowRect },
		func() string { return selectedQuote },
		func() string { return selectedFrom },
		func() float32 { return kit.ScrollY(a.app.TranscriptViewportFor(cp, view).ScrollState) },
		nil,
		nil,
		theme.Reader(),
	)
}

func forwardQuoteOverlayScroll(listEl *ui.ListElement[state.TranscriptItem, string], scrollSt *ui.ScrollState) func(ui.ScrollEvent) bool {
	return func(ev ui.ScrollEvent) bool {
		if scrollSt == nil || listEl == nil || !listEl.Valid() {
			return false
		}
		if ev.DY == 0 || ev.Mods&(ui.Ctrl|ui.Cmd) != 0 || (ev.Mods&ui.Shift != 0 && ev.DX == 0) {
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
		if ev.DY < 0 {
			listEl.HoldPlace()
		}
		listEl.Element.ScrollTo(ui.Untrack(scrollSt.X), nextY)
		return true
	}
}

// buildSelectionQuoteHostFor 常驻挂载选区浮条宿主：仅在可见性/上下翻转/插件项变更时重挂，滚动期间 s.Left/s.Top 响应式跟随零重建。
func (a *view) buildSelectionQuoteHostFor(
	view *state.SessionView,
	cp *pane.ChatPane,
	selectHost ui.Element,
	listEl *ui.ListElement[state.TranscriptItem, string],
	scrollSt *ui.ScrollState,
	focusedRowRect *ui.Signal[ui.Rect],
	focusedFrom *ui.Signal[string],
	quoteTick *ui.Signal[uint64],
	chipCopyMap map[ui.Element]map[int]string,
	pal ui.Reader[theme.Palette],
) {
	a.buildSelectionQuoteHostCore(
		view,
		cp,
		selectHost,
		listEl.Bounds,
		focusedRowRect.Get,
		func() string { return display.FormatSelectedTexts(selectHost.SelectedTexts(), chipCopyMap) },
		focusedFrom.Get,
		scrollSt.Y,
		quoteTick,
		forwardQuoteOverlayScroll(listEl, scrollSt),
		pal,
	)
}

func (a *view) buildSelectionQuoteHostCore(
	view *state.SessionView,
	cp *pane.ChatPane,
	selectHost ui.Element,
	readListRect, readRowRect func() ui.Rect,
	readQuote, readFrom func() string,
	readScrollY func() float32,
	quoteTick *ui.Signal[uint64],
	onCardScroll func(ui.ScrollEvent) bool,
	pal ui.Reader[theme.Palette],
) {
	vp := a.app.TranscriptViewportFor(cp, view)
	if vp == nil {
		return
	}
	c := ui.Current()
	q := &vp.SelQuote
	winScope := a.app.CurrentWindow()
	if winScope != nil {
		ui.OnCleanup(winScope.RegisterSelectionQuoteObserver(q, readScrollY))
	}
	winSize := c.Size()
	readMsgs := localeMsgsReader(c)
	geomMemo := ui.NewMemo(func() selQuoteGeom {
		if quoteTick != nil {
			_ = quoteTick.Get()
		}
		_, scrollY := q.EnsureTick().Get(), readScrollY()
		a.watchDomains(kit.DomainOverlays, kit.DomainPlugins)
		if selectHost.Selecting() || q.Pressing {
			return selQuoteGeom{}
		}
		selQuote := readQuote()
		if selQuote == "" {
			q.Reset()
			return selQuoteGeom{}
		}
		paneOverlayOpen := cp != nil && cp.Composer != nil && (cp.Composer.Ac.Open || cp.Composer.QuotePreviewID != "")
		isPopoutWin := (winScope != nil && winScope.Popout) || (cp != nil && cp.IsPopout())
		blocked := paneOverlayOpen
		if !blocked && isPopoutWin {
			popWin := winScope
			if (popWin == nil || !popWin.Popout) && cp != nil {
				popWin = a.app.WindowForPane(cp)
			}
			winID := ""
			if popWin != nil {
				winID = popWin.WindowID
			} else if cp != nil {
				winID = cp.ID
			}
			blocked = a.app.HasPopoutModalOpen(winID) ||
				(popWin != nil && (popWin.AnchorPaneID != "" || popWin.HasAnyPanePopoverOpen()))
		} else if !blocked {
			blocked = a.host.HasAnyOverlayOpen != nil && a.host.HasAnyOverlayOpen()
		}
		if blocked {
			return selQuoteGeom{}
		}
		if !selectHost.FocusWithin() {
			if q.LastQuote != "" {
				q.HasAnchor, q.ReadyAt, q.Dismissed, q.LastQuote = false, time.Time{}, true, selQuote
			}
			return selQuoteGeom{}
		}
		listRect, rowRect := readListRect(), readRowRect()
		if !q.HasAnchor && q.KeyboardPending {
			q.KeyboardPending = false
			if rowRect.W > 0 && rowRect.H > 0 && listRect.W > 0 && (!q.Dismissed || selQuote != q.LastQuote) {
				lineH := a.app.Prefs.FontSizeValue() * 1.6
				q.AnchorLocalX = min(max(rowRect.X+rowRect.W/2-listRect.X, 0), listRect.W)
				q.AnchorTopDocY, q.AnchorSpanH = max(float32(0), rowRect.Y-listRect.Y+scrollY), min(rowRect.H, lineH*1.1)
				q.HasAnchor, q.Dismissed, q.ReadyAt = true, false, time.Time{}
			}
		}
		if !q.HasAnchor || q.Dismissed || listRect.W <= 0 || listRect.H <= 0 {
			return selQuoteGeom{}
		}
		if !q.ReadyAt.IsZero() && c.Now().Before(q.ReadyAt) {
			return selQuoteGeom{readyAt: q.ReadyAt}
		}
		viewTop, viewBot := listRect.Y+q.AnchorTopDocY-scrollY, listRect.Y+q.AnchorTopDocY-scrollY+q.AnchorSpanH
		if viewBot <= listRect.Y+2 || viewTop >= listRect.Y+listRect.H-2 {
			return selQuoteGeom{}
		}
		visTop := max(viewTop, listRect.Y)
		visBot := max(visTop+1, min(viewBot, listRect.Y+listRect.H))
		placement, side := overlay.PlacementTop, ui.SideTop
		if visTop-selectionQuoteGap-30 < listRect.Y && visBot+selectionQuoteGap+30 <= listRect.Y+listRect.H {
			placement, side = overlay.PlacementBottom, ui.SideBottom
		}
		anchorWinX, halfW := listRect.X+q.AnchorLocalX, q.CardWidth/2
		if halfW <= 0 {
			halfW = 58
		}
		var col ui.Rect
		if cp != nil {
			if col = cp.PaneRect; col.W <= 0 && cp.PaneHandle.Valid() {
				col = cp.PaneHandle.Bounds()
			}
		}
		if col.W <= 0 && (cp == nil || cp.IsPrimary()) && a.app.ChatPaneHandle.Valid() {
			col = a.app.ChatPaneHandle.Bounds()
		}
		minX, maxX := overlay.PopoverEdgeMargin+halfW, winSize.Get().Width-overlay.PopoverEdgeMargin-halfW
		if col.W > 0 {
			minX, maxX = max(minX, col.X+8+halfW), min(maxX, col.X+col.W-8-halfW)
		}
		if maxX >= minX {
			anchorWinX = min(max(anchorWinX, minX), maxX)
		}
		from, pSig := readFrom(), ""
		canQuote := canQuoteToPaneComposer(cp)
		actions := a.pluginSelectionActions(cp, view, selQuote, from, readMsgs())
		if !canQuote && len(actions) == 0 {
			return selQuoteGeom{}
		}
		for _, it := range actions {
			pSig += "|" + it.Key + ":" + it.Label
		}
		q.LastQuote = selQuote
		return selQuoteGeom{true, canQuote, time.Time{}, side, placement, anchorWinX, visTop, visBot - visTop, selQuote, from, pSig}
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
		canQuote  bool
		side      ui.Side
		placement overlay.PopoverPlacement
		pluginSig string
	}
	mountMemo := ui.NewMemo(func() barMountKey {
		g := geomMemo.Get()
		return barMountKey{g.visible, g.canQuote, g.side, g.placement, g.pluginID}
	})
	ui.DynamicOn(mountMemo.Get, func(mk barMountKey) {
		if !mk.visible {
			return
		}
		dismiss := func() {
			q.Dismiss()
			q.Bump()
		}
		g := ui.Untrack(geomMemo.Get)
		pluginActions := a.pluginSelectionActions(cp, view, g.quote, g.from, ui.Untrack(readMsgs))
		ui.Overlay(func() {
			target := ui.Box().Key(paneScopedKey(cp, "selection-quote-anchor")).Style(
				s.Position(s.Absolute), s.Width(1),
				s.Left(func() s.Length { return s.Px(geomMemo.Get().anchorWinX) }),
				s.Top(func() s.Length { return s.Px(geomMemo.Get().top) }),
				s.Height(func() s.Length { return s.Px(max(float32(1), geomMemo.Get().h)) }),
			).IgnoreInput(true)
			ui.AttachTo(target, ui.Placement{Side: mk.side, Align: s.Center, Offset: selectionQuoteGap, EdgeMargin: overlay.PopoverEdgeMargin}, func(panel ui.Element) {
				motionWrap := theme.ApplyMotion(
					ui.Box().Key(paneScopedKey(cp, "selection-quote-motion")).Style(s.Overflow(s.Visible)),
					overlay.PopoverMotion(mk.placement),
				)
				motionWrap.Children(func() {
					card := ui.Row().Key(paneScopedKey(cp, "selection-quote-bar")).Style(
						s.Align(s.Center), s.BorderWidth(1), s.Overflow(s.Clip),
						theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
							return s.Of(s.Radius(cur.RBtn), s.Background(cur.Float), s.BorderColor(cur.LineFloat), theme.PopoverShadowAttr(cur.DarkMix))
						}),
					).KeepFocus().Role(ui.RoleMenu).Label(locales.ChatQuoteSelectionLabel)
					card.ObserveInput(func(ev ui.InputEvent) { q.ObserveCardInput(ev) })
					if onCardScroll != nil {
						// 因为选区浮条挂在独立 Overlay 层，不在列表父子链中，所以手动透传竖向滚轮以免阻断双指滚动。
						card.OnScroll(onCardScroll)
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
						needSep := false
						if mk.canQuote {
							a.selectionPopoverActionBtn(paneScopedKey(cp, "selection-quote-btn"), icons.QuoteOpen, locales.ChatQuoteToComposer, "", pal, func() {
								g := geomMemo.Peek()
								a.addQuoteForPane(cp, g.quote, g.from)
								dismiss()
							})
							needSep = true
						}
						for _, item := range pluginActions {
							act := item
							if needSep {
								ui.Box().Style(s.Width(1), s.Height(16), s.Background(palLine(pal)))
							}
							needSep = true
							a.selectionPopoverActionBtn(paneScopedKey(cp, "selection-plugin-"+act.Key), act.Icon, func() string { return act.Label }, act.Tooltip, pal, func() {
								if act.OnClick != nil {
									act.OnClick()
								}
								dismiss()
							})
						}
					})
				})
			})
		})
	})
}

func (a *view) selectionPopoverActionBtn(key string, icon *ui.SVG, labelFn func() string, tip string, pal ui.Reader[theme.Palette], onClick func()) {
	spec := primitive.ClickableBoxSpec{
		Key:     key,
		Label:   labelFn,
		Tone:    primitive.ToneGhost,
		Height:  28,
		Padding: s.Padding(0, 10),
		Gap:     6,
		Role:    ui.RoleMenuItem,
		OnClick: onClick,
		Children: func(_ primitive.InteractiveState) {
			if icon != nil {
				ui.Icon(icon).Style(s.Width(12.5), s.Height(12.5), s.TextColor(palMuted(pal)))
			}
			ui.Text(labelFn).Style(s.FontSize(12), s.FontWeight(theme.WeightMedium), s.TextColor(palInk(pal)), s.SingleLine(true))
		},
	}
	if tip != "" {
		spec.Tooltip = func() string { return tip }
	}
	primitive.ClickableBox(spec).KeepFocus()
}

func nativeUIStatesByIndexForMessage(view *state.SessionView, m *state.ChatMessage) map[int]*nativeui.BlockState {
	if view == nil || m == nil {
		return nil
	}
	msgPrefix, seqPrefix := fmt.Sprintf("msg:%d:idx:", m.Id), ""
	if m.Seq >= 0 {
		seqPrefix = fmt.Sprintf("seq:%d:idx:", m.Seq)
	}
	matchPrefix := func(k string) (int, bool) {
		if seqPrefix != "" {
			if idx, ok := parseNativeUIKeyIndex(k, seqPrefix); ok {
				return idx, true
			}
		}
		if m.Id > 0 {
			return parseNativeUIKeyIndex(k, msgPrefix)
		}
		return 0, false
	}
	states := map[int]*nativeui.BlockState{}
	for k, raw := range view.NativeUI.Raw {
		if idx, ok := matchPrefix(k); ok && len(raw) > 0 {
			states[idx] = nativeui.UnmarshalState(raw)
		}
	}
	for k, st := range view.NativeUI.Live {
		if idx, ok := matchPrefix(k); ok && st != nil {
			states[idx] = st
		}
	}
	if len(states) == 0 {
		return nil
	}
	return states
}
func parseNativeUIKeyIndex(key, prefix string) (int, bool) {
	if !strings.HasPrefix(key, prefix) {
		return 0, false
	}
	n, err := strconv.Atoi(strings.TrimPrefix(key, prefix))
	return n, err == nil
}

// buildArcReplyCoreControlsFor 渲染对齐 Arc 参考图的极简回复操作栏（< 1 / 2 > 版本切换、复制、重试、分叉）。
func (a *view) buildArcReplyCoreControlsFor(
	view *state.SessionView,
	cp *pane.ChatPane,
	m *state.ChatMessage,
	sid string,
	userSeq int,
	isLastRound, sessionRunning bool,
	metaTipFn func() string,
	copiedSig *ui.Signal[bool],
) {
	c, pal := ui.Current(), theme.Reader()
	readMsgs := localeMsgsReader(c)
	curP := pal.Peek()
	verActive, verTotal := view.TurnVersionInfo(userSeq)
	if verTotal >= 2 {
		verBtn := func(key string, icon *ui.SVG, labelFn func() string, disabled bool, delta int) {
			action.IconButton(action.IconSpec{
				Key:      key,
				Icon:     icon,
				Label:    labelFn,
				Tooltip:  labelFn,
				Size:     26,
				IconSize: 13.5,
				Radius:   curP.RSM,
				Disabled: func() bool { return disabled },
				OnClick: func() {
					if view.SwitchTurnVersion(userSeq, delta) {
						a.app.Signals.Notify(kit.DomainChat)
					}
				},
			})
		}
		ui.Row().Key(paneScopedKey(cp, fmt.Sprintf("versions-%d-%d", userSeq, m.Id))).Style(
			s.Height(30), s.Gap(2), s.Align(s.Center),
		).Label(func() string { return readMsgs().ChatVersionStatus(verActive+1, verTotal) }).Children(func() {
			verBtn(paneScopedKey(cp, fmt.Sprintf("ver-prev-%d", m.Id)), icons.ChevronLeft, func() string { return readMsgs().ChatVersionPrev() }, sessionRunning || verActive <= 0, -1)
			ui.Text(fmt.Sprintf("%d / %d", verActive+1, verTotal)).Style(
				s.FontSize(12), s.TextColor(palMuted(pal)), s.FontFeatures("tnum"), s.Padding(0, 4), s.SingleLine(true),
			).Unselectable()
			verBtn(paneScopedKey(cp, fmt.Sprintf("ver-next-%d", m.Id)), icons.Chevron, func() string { return readMsgs().ChatVersionNext() }, sessionRunning || verActive >= verTotal-1, +1)
		})
	}
	a.copyMiniButtonWithTipFor(view, cp, m, metaTipFn, copiedSig)
	hasTailStopRow := m.Stopped || m.Failed != "" ||
		(view != nil && view.LastStop != nil && view.LastStop.Reason != "" && view.LastStop.Reason != session.StopReasonDone)
	// 只读窗格只供查看，不放重试。
	if isLastRound && !sessionRunning && !hasTailStopRow && a.host.RetryLastTurnFor != nil && sid != "" && (cp == nil || !cp.Child.ReadOnly) {
		action.IconButton(action.IconSpec{
			Key:      paneScopedKey(cp, fmt.Sprintf("reply-retry-%d", m.Id)),
			Icon:     icons.RotateCcw,
			Label:    func() string { return readMsgs().RetryConfirmButton() },
			Tooltip:  func() string { return readMsgs().ChatRegenerateTooltip() },
			Size:     30,
			IconSize: 15,
			Radius:   curP.RBtn,
			OnClick:  func() { a.host.RetryLastTurnFor(sid) },
		})
	}
	// TurnVersions 为纯内存快照，SQLite 仅保存最新版本；仅在最新已落库版本展示分叉入口，避免切回旧版本时分出不匹配内容。
	isLatestVersion := verTotal < 2 || verActive == verTotal-1
	if m.Seq >= 0 && m.Done && !sessionRunning && isLatestVersion && (cp == nil || !cp.IsChild()) && a.host.ForkAtMessage != nil {
		msgRef := m
		action.IconButton(action.IconSpec{
			Key:      paneScopedKey(cp, fmt.Sprintf("reply-fork-%d", m.Id)),
			Icon:     icons.Split,
			Rotate90: true,
			Label:    func() string { return readMsgs().ChatForkHere() },
			Tooltip:  func() string { return readMsgs().ChatForkHere() },
			Size:     30,
			IconSize: 15,
			Radius:   curP.RBtn,
			OnClick: func() {
				if !a.app.WindowForPane(cp).Confirms.ForkingSession {
					a.host.ForkAtMessage(cp, msgRef)
				}
			},
		})
	}
}

type turnHoverTracker struct {
	rows  map[string]int
	moved map[string]bool
	sig   *ui.Signal[int]
}

func newTurnHoverTracker() *turnHoverTracker {
	return &turnHoverTracker{
		rows:  make(map[string]int, 4),
		moved: make(map[string]bool, 4),
		sig:   ui.NewSignal(-1),
	}
}

func (t *turnHoverTracker) Get() int { return t.sig.Get() }

func (t *turnHoverTracker) setRow(key string, turn int, in bool) {
	if in {
		t.rows[key] = turn
		t.sync()
		return
	}
	_, hasRow := t.rows[key]
	_, hasMoved := t.moved[key]
	if !hasRow && !hasMoved {
		return
	}
	delete(t.rows, key)
	delete(t.moved, key)
	t.sync()
}

func (t *turnHoverTracker) markMoved(key string) {
	if t.moved[key] {
		return
	}
	t.moved[key] = true
	t.sync()
}

func (t *turnHoverTracker) clearRow(c *ui.Context, key string) {
	_, hasRow := t.rows[key]
	_, hasMoved := t.moved[key]
	if !hasRow && !hasMoved {
		return
	}
	delete(t.rows, key)
	delete(t.moved, key)
	if c != nil {
		// 因为 ui.OnCleanup 可能在渲染或列表重排期间同步执行，所以延后至 c.Post 回写悬停信号避免触发 OwnedWrites。
		c.Post(t.sync)
		return
	}
	t.sync()
}

func (t *turnHoverTracker) sync() {
	next := -1
	for key, turn := range t.rows {
		if !t.moved[key] {
			continue
		}
		if turn > next {
			next = turn
		}
	}
	kit.SetSignalIfChanged(t.sig, next)
}

func bindTranscriptRowFocusHover(rowEl ui.Element, it state.TranscriptItem, hover *turnHoverTracker, focusedFrom *ui.Signal[string], focusedRowRect *ui.Signal[ui.Rect]) {
	if hover != nil && it.Kind != state.ItemUser && it.Kind != state.ItemShowEarlier && it.Kind != state.ItemShowLater && it.Turn >= 0 {
		c := ui.Current()
		rowKey, turn := it.Key, it.Turn
		var lastMods ui.Modifiers
		var modsTracked bool
		if c != nil {
			lastMods = ui.Untrack(c.Modifiers)
			modsTracked = true
		}
		rowEl.OnHover(func(in bool) {
			hover.setRow(rowKey, turn, in)
		})
		// 与 ActionRow 一致：仅在真实指针移动（排除纯修饰键变化与滚动 rehover）后激活跨行悬停。
		rowEl.OnPointerMove(func(_, _ float32) {
			if c != nil {
				curMods := ui.Untrack(c.Modifiers)
				if modsTracked && curMods != lastMods {
					lastMods = curMods
					return
				}
				lastMods = curMods
				modsTracked = true
			}
			hover.markMoved(rowKey)
		})
		ui.OnCleanup(func() {
			hover.clearRow(c, rowKey)
		})
	}
	ui.Watch(rowEl.FocusWithin, func(in, _ bool) {
		if in {
			from := "assistant"
			if it.Kind == state.ItemUser {
				from = "user"
			}
			focusedFrom.Set(from)
			focusedRowRect.Set(rowEl.Bounds())
		}
	})
}
