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
	statetranscript "plume/internal/app/state/interaction/transcript"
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

const maxExternalQuoteActions = 3

type selQuoteGeom struct {
	visible               bool
	canQuote              bool
	canSideChat           bool
	readyAt               time.Time
	side                  ui.Side
	anchorWinX, top, h    float32
	quote, from, pluginID string
}

func (a *view) canAskInSideChat(cp *pane.ChatPane, view *state.SessionView) bool {
	if a.host.AskInSideChat == nil || (cp != nil && cp.IsChild()) {
		return false
	}
	sid := strings.TrimSpace(paneSessionID(cp, view))
	if sid == "" {
		return false
	}
	return a.host.CanAskInSideChat == nil || a.host.CanAskInSideChat(sid)
}

func (a *view) pluginSelectionActions(
	cp *pane.ChatPane,
	view *state.SessionView,
	quote, from string,
) []stateplugins.SelectionActionItem {
	if a.host.SelectionActions == nil {
		return nil
	}
	items := a.host.SelectionActions(stateplugins.SelectionActionReq{
		PaneID:       paneID(cp),
		SessionID:    paneSessionID(cp, view),
		SelectedText: quote,
		FromLabel:    from,
		IsChild:      cp != nil && cp.IsChild(),
	})
	if len(items) > maxExternalQuoteActions {
		return items[:maxExternalQuoteActions]
	}
	return items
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
		nil,
		func() string { return selectedQuote },
		func() string { return selectedFrom },
		func() float32 { return kit.ScrollY(a.app.TranscriptViewportFor(cp, view).ScrollState) },
		nil,
		nil,
		theme.Reader(),
	)
}

func forwardQuoteOverlayScroll(
	listEl *ui.ListElement[statetranscript.TranscriptItem, string],
	scrollSt *ui.ScrollState,
	releaseFollow func(),
) func(ui.ScrollEvent) bool {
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
		if ev.DY < 0 && releaseFollow != nil {
			releaseFollow()
		}
		// 改走 MyGo 锚点相对推进 ScrollBy，避免 Element.ScrollTo 按估算总高跳位。
		return listEl.ScrollBy(ev.DY)
	}
}

// buildSelectionQuoteHostFor 常驻挂载选区浮条宿主：仅在可见性/上下翻转/插件项变更时重挂，滚动期间 s.Left/s.Top 响应式跟随零重建。
func (a *view) buildSelectionQuoteHostFor(
	view *state.SessionView,
	cp *pane.ChatPane,
	selectHost ui.Element,
	listEl *ui.ListElement[statetranscript.TranscriptItem, string],
	scrollSt *ui.ScrollState,
	focusedRowEl *ui.Signal[ui.Element],
	focusedFrom *ui.Signal[string],
	quoteTick *ui.Signal[uint64],
	chipCopyMap map[ui.Element]map[int]string,
	releaseFollow func(),
	pal ui.Reader[theme.Palette],
) {
	a.buildSelectionQuoteHostCore(
		view,
		cp,
		selectHost,
		listEl.Bounds,
		func() ui.Rect {
			if el := focusedRowEl.Get(); el.Valid() {
				return el.Bounds()
			}
			return ui.Rect{}
		},
		focusedRowEl.Get,
		func() string { return display.FormatSelectedTexts(selectHost.SelectedTexts(), chipCopyMap) },
		focusedFrom.Get,
		scrollSt.Y,
		quoteTick,
		forwardQuoteOverlayScroll(listEl, scrollSt, releaseFollow),
		pal,
	)
}

func (a *view) buildSelectionQuoteHostCore(
	view *state.SessionView,
	cp *pane.ChatPane,
	selectHost ui.Element,
	readListRect, readRowRect func() ui.Rect,
	readRowEl func() ui.Element,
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
	var anchorRowEl ui.Element
	geomMemo := ui.NewMemo(func() selQuoteGeom {
		if quoteTick != nil {
			_ = quoteTick.Get()
		}
		_, scrollY := q.EnsureTick().Get(), readScrollY()
		ps := a.app.PluginsSignals()
		_, _ = ps.WatchCatalog(), ps.WatchLightSlots()
		if selectHost.Selecting() || q.Pressing {
			return selQuoteGeom{}
		}
		selQuote := readQuote()
		if selQuote == "" {
			q.Reset()
			return selQuoteGeom{}
		}
		paneOverlayOpen := cp != nil && cp.Composer != nil &&
			(cp.Composer.Ac.Open || cp.Composer.QuotePreviewID != "" || cp.Composer.PastePreviewID != "")
		isPopoutWin := (winScope != nil && winScope.Popout) || (cp != nil && cp.IsPopout())
		var overlayBlocked bool
		if isPopoutWin {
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
			overlayBlocked = a.app.WatchPopoutModalOpen(winID) || popWin.WatchHasPanePopoverOrAnchor()
		} else {
			overlayBlocked = a.host.OverlayState != nil && a.host.OverlayState.WatchAnyOverlayOpen()
		}
		if paneOverlayOpen || overlayBlocked {
			return selQuoteGeom{}
		}
		if !selectHost.FocusWithin() {
			if q.LastQuote != "" {
				q.HasAnchor, q.ReadyAt, q.Dismissed, q.LastQuote = false, time.Time{}, true, selQuote
			}
			return selQuoteGeom{}
		}
		var rowEl ui.Element
		if readRowEl != nil {
			rowEl = readRowEl()
		}
		listRect, rowRect := readListRect(), readRowRect()
		if !q.HasAnchor && q.KeyboardPending {
			q.KeyboardPending = false
			if rowRect.W > 0 && rowRect.H > 0 && listRect.W > 0 && (!q.Dismissed || selQuote != q.LastQuote) {
				lineH := a.app.Prefs.FontSizeValue() * 1.6
				q.AnchorLocalX = min(max(rowRect.X+rowRect.W/2-listRect.X, 0), listRect.W)
				q.AnchorTopDocY, q.AnchorSpanH = max(float32(0), rowRect.Y-listRect.Y+scrollY), min(rowRect.H, lineH*1.1)
				anchorRowEl, q.AnchorRowOffsetY, q.HasRowAnchor = rowEl, 0, rowEl.Valid()
				q.HasAnchor, q.Dismissed, q.ReadyAt = true, false, time.Time{}
			}
		}
		if !q.HasAnchor || q.Dismissed || listRect.W <= 0 || listRect.H <= 0 {
			return selQuoteGeom{}
		}
		if !q.ReadyAt.IsZero() && c.Now().Before(q.ReadyAt) {
			return selQuoteGeom{readyAt: q.ReadyAt}
		}
		viewTop, viewBot := q.ResolveViewSpan(listRect, rowRect, rowEl, &anchorRowEl, scrollY)
		if viewBot <= listRect.Y+2 || viewTop >= listRect.Y+listRect.H-2 {
			return selQuoteGeom{}
		}
		visTop := max(viewTop, listRect.Y)
		visBot := max(visTop+1, min(viewBot, listRect.Y+listRect.H))
		side := ui.SideTop
		if visTop-selectionQuoteGap-30 < listRect.Y && visBot+selectionQuoteGap+30 <= listRect.Y+listRect.H {
			side = ui.SideBottom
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
		canSideChat := a.canAskInSideChat(cp, view)
		actions := a.pluginSelectionActions(cp, view, selQuote, from)
		if !canQuote && !canSideChat && len(actions) == 0 {
			return selQuoteGeom{}
		}
		for _, it := range actions {
			pSig += "|" + it.Key + ":" + it.Label
		}
		q.LastQuote = selQuote
		return selQuoteGeom{true, canQuote, canSideChat, time.Time{}, side, anchorWinX, visTop, visBot - visTop, selQuote, from, pSig}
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
		visible     bool
		canQuote    bool
		canSideChat bool
		side        ui.Side
		pluginSig   string
	}
	mountMemo := ui.NewMemo(func() barMountKey {
		g := geomMemo.Get()
		return barMountKey{g.visible, g.canQuote, g.canSideChat, g.side, g.pluginID}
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
		pluginActions := a.pluginSelectionActions(cp, view, g.quote, g.from)
		ui.Overlay(func() {
			target := ui.Box().Key(paneScopedKey(cp, "selection-quote-anchor")).Style(
				s.Position(s.Absolute), s.Width(1),
				s.Left(func() s.Length { return s.Px(geomMemo.Get().anchorWinX) }),
				s.Top(func() s.Length { return s.Px(geomMemo.Get().top) }),
				s.Height(func() s.Length { return s.Px(max(float32(1), geomMemo.Get().h)) }),
			).IgnoreInput(true)
			ui.AttachTo(target, ui.Placement{Side: mk.side, Align: s.Center, Offset: selectionQuoteGap, EdgeMargin: overlay.PopoverEdgeMargin}, func(panel ui.Element) {
				panel.Key(paneScopedKey(cp, "selection-quote-layer")).Style(
					s.Overflow(s.Visible),
					overlay.PopoverMotionAttr(overlay.MotionStandard),
				)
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
					a.buildSelectionQuoteActions(view, cp, mk.canQuote, mk.canSideChat, geomMemo, pluginActions, dismiss)
				})
			})
		})
	})
}

func (a *view) buildSelectionQuoteActions(
	view *state.SessionView,
	cp *pane.ChatPane,
	canQuote, canSideChat bool,
	geomMemo *ui.Memo[selQuoteGeom],
	pluginActions []stateplugins.SelectionActionItem,
	dismiss func(),
) {
	hasNative := canQuote || canSideChat
	if canQuote {
		a.selectionPopoverActionBtn(paneScopedKey(cp, "selection-quote-btn"), icons.QuoteOpen, locales.ChatQuoteToComposer, "", func() {
			g := geomMemo.Peek()
			a.addQuoteForPane(cp, g.quote, g.from)
			dismiss()
		})
	}
	if canSideChat {
		a.selectionPopoverActionBtn(paneScopedKey(cp, "selection-sidechat-btn"), icons.MessagesSquare, locales.SideChatQuoteAction, "", func() {
			g := geomMemo.Peek()
			if a.host.AskInSideChat != nil {
				a.host.AskInSideChat(paneSessionID(cp, view), g.quote, g.from)
			}
			dismiss()
		})
	}
	if hasNative && len(pluginActions) > 0 {
		ui.Box().Key(paneScopedKey(cp, "selection-native-ext-sep")).Style(s.Width(1), s.Height(16), s.Background(s.Palette.Border))
	}
	for i, item := range pluginActions {
		act := item
		if i > 0 {
			ui.Box().Style(s.Width(1), s.Height(16), s.Background(s.Palette.Border))
		}
		a.selectionPopoverActionBtn(paneScopedKey(cp, "selection-plugin-"+act.Key), act.Icon, func() string { return act.Label }, act.Tooltip, func() {
			if act.OnClick != nil {
				act.OnClick()
			}
			dismiss()
		})
	}
}

func (a *view) selectionPopoverActionBtn(key string, icon *ui.SVG, labelFn func() string, tip string, onClick func()) {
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
				ui.Icon(icon).Style(s.Width(12.5), s.Height(12.5), s.TextColor(s.Palette.TextMuted))
			}
			ui.Text(labelFn).Style(s.FontSize(12), s.FontWeight(theme.WeightMedium), s.TextColor(s.Palette.Text), s.SingleLine(true))
		},
	}
	if tip != "" {
		spec.Tooltip = func() string { return tip }
	}
	primitive.ClickableBox(spec).KeepFocus()
}

func nativeUIStatesByIndexForMessage(view *state.SessionView, m *statetranscript.ChatMessage) map[int]*nativeui.BlockState {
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

// buildArcReplyCoreControlsFor 渲染回复核心操作图标（复制、重试、分叉）。
func (a *view) buildArcReplyCoreControlsFor(
	view *state.SessionView,
	cp *pane.ChatPane,
	m *statetranscript.ChatMessage,
	sid string,
	isLastRound, sessionRunning bool,
	copiedSig *ui.Signal[bool],
) {
	pal := theme.Reader()
	readMsgs := localeMsgsReader()
	curP := pal.Peek()
	a.copyMiniButtonFor(view, cp, m, copiedSig)
	hasTailStopRow := m.Stopped || m.Failed != "" ||
		(view != nil && view.LastStop != nil && view.LastStop.Reason != "" && view.LastStop.Reason != session.StopReasonDone)
	// 只读与 SteerMode 托管子窗格不允许以 CauseHuman 自行重新生成。
	if isLastRound && !sessionRunning && !hasTailStopRow && a.host.RetryLastTurnFor != nil && sid != "" && (cp == nil || cp.Child.CanStartOwnTurn()) {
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
	if m.Seq >= 0 && m.Done && !sessionRunning && (cp == nil || !cp.IsChild()) && a.host.ForkAtMessage != nil {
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
	t.sig.Set(next)
}

func bindTranscriptRowFocusHover(
	rowEl ui.Element,
	it statetranscript.TranscriptItem,
	hover *turnHoverTracker,
	focusedFrom *ui.Signal[string],
	focusedRowEl *ui.Signal[ui.Element],
) {
	if hover != nil && it.Kind != statetranscript.ItemUser && it.Turn >= 0 {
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
			if it.Kind == statetranscript.ItemUser {
				from = "user"
			}
			focusedFrom.Set(from)
			focusedRowEl.Set(rowEl)
		}
	})
}
