// chat_selection_quote.go 管理正文划词选区监听状态、多窗格 PaneRect 命中与悬浮“引用选中内容”及插件扩展气泡弹层。
package transcript

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/chat/transcript/cards"
	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/engines/nativeui"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type selQuoteVisKey struct {
	hasAnchor, dismissed, keyboardPending, pressing bool
	ax, ay, ah                                      float32
	readyNano                                       int64
}

func selQuoteStateKey(q *state.SelectionQuoteState) (selQuoteVisKey, bool) {
	active := q.HasAnchor || q.KeyboardPending || q.Pressing || q.ClickingCard
	return selQuoteVisKey{
		q.HasAnchor, q.Dismissed, q.KeyboardPending, q.Pressing,
		q.AnchorLocalX, q.AnchorTopDocY, q.AnchorSpanH, q.ReadyAt.UnixNano(),
	}, active
}

func observeSelQuote(q *state.SelectionQuoteState, ev ui.InputEvent, now time.Time, scrollY, lineH float32) bool {
	before, wasActive := selQuoteStateKey(q)
	q.ObserveRootInput(ev, now, scrollY, lineH)
	after, nowActive := selQuoteStateKey(q)
	return (wasActive || nowActive) && before != after
}

func (a *view) observeSelectionQuoteRootInput(ev ui.InputEvent) {
	now, lineH := ui.Current().Now(), a.Prefs.FontSizeValue()*1.6
	seen, hitPane := map[*state.SessionView]bool{}, a.PaneAtPoint(ev.X, ev.Y)
	for _, cp := range a.VisiblePanes() {
		sv := a.ViewForPane(cp)
		if sv == nil || seen[sv] || (ev.Kind == ui.InputPointerUp && !sv.SelQuote.Pressing && hitPane != nil && hitPane != cp) {
			continue
		}
		seen[sv] = true
		if observeSelQuote(&sv.SelQuote, ev, now, kit.ScrollY(sv.ScrollState), lineH) {
			sv.SelQuote.Bump()
		}
	}
	if sv := a.CurrentView(); sv != nil && !seen[sv] {
		if observeSelQuote(&sv.SelQuote, ev, now, kit.ScrollY(sv.ScrollState), lineH) {
			sv.SelQuote.Bump()
		}
	}
}

func (a *view) observeSelectionQuotePopoutInput(sw *state.SessionPopoutWindow, ev ui.InputEvent) {
	if sw == nil {
		return
	}
	if observeSelQuote(&sw.Viewport.SelQuote, ev, ui.Current().Now(), kit.ScrollY(sw.Viewport.ScrollState), a.Prefs.FontSizeValue()*1.6) {
		sw.Viewport.SelQuote.Bump()
	}
}

// buildSelectionQuotePopoverFor 根据选区与锚点状态渲染「引用到输入框」及插件扩展动作浮条。
func (a *view) buildSelectionQuotePopoverFor(
	view *state.SessionView,
	cp *pane.ChatPane,
	listEl ui.Element,
	listRect, focusedRowRect ui.Rect,
	selectedQuote, selectedFrom string,
	now time.Time,
	p theme.Palette,
) {
	vp := a.TranscriptViewportFor(cp, view)
	if vp == nil {
		return
	}
	c := ui.Current()
	q := &vp.SelQuote
	if q.Pressing {
		// 左键按下或拖选尚未松手时选区可能暂时为空，不能在这里 reset 清掉按压起点。
		return
	}
	if selectedQuote == "" {
		q.Reset()
		return
	}
	if cp != nil && cp.IsPopout() {
		if a.HasPopoutModalOpen(cp.ID) || a.Overlays.AnchorPaneID == cp.ID {
			return
		}
	} else if a.host.HasAnyOverlayOpen != nil && a.host.HasAnyOverlayOpen() {
		return
	}
	if !listEl.FocusWithin() {
		// 仅在浮条已为当前选区展示过后再失焦时收起并记住选区；首次挂载等待 AutoFocus 落定时不擦除锚点。
		if q.LastQuote != "" {
			q.HasAnchor = false
			q.ReadyAt = time.Time{}
			q.Dismissed = true
			q.LastQuote = selectedQuote
		}
		return
	}
	scrollY := kit.ScrollY(vp.ScrollState)
	// 纯键盘选区（如 Shift+方向键 / Cmd+A）没有指针坐标时，回退锚定到当前聚焦行上沿。
	if !q.HasAnchor && q.KeyboardPending {
		q.KeyboardPending = false
		if focusedRowRect.W > 0 && focusedRowRect.H > 0 && listRect.W > 0 && (!q.Dismissed || selectedQuote != q.LastQuote) {
			lineH := a.Prefs.FontSizeValue() * 1.6
			q.AnchorLocalX = min(max(focusedRowRect.X+focusedRowRect.W/2-listRect.X, 0), listRect.W)
			q.AnchorTopDocY = max(float32(0), focusedRowRect.Y-listRect.Y+scrollY)
			q.AnchorSpanH = min(focusedRowRect.H, lineH*1.1)
			q.HasAnchor = true
			q.Dismissed = false
			q.ReadyAt = time.Time{}
		}
	}
	if !q.HasAnchor || q.Dismissed {
		return
	}
	if !q.ReadyAt.IsZero() && now.Before(q.ReadyAt) {
		cancel := c.After(max(time.Millisecond, q.ReadyAt.Sub(now)), func() {
			q.Bump()
		})
		ui.OnCleanup(cancel)
		return
	}
	if listRect.W <= 0 || listRect.H <= 0 {
		return
	}
	viewTop := listRect.Y + q.AnchorTopDocY - scrollY
	viewBot := viewTop + q.AnchorSpanH
	if viewBot <= listRect.Y+2 || viewTop >= listRect.Y+listRect.H-2 {
		return
	}
	visTop := max(viewTop, listRect.Y)
	visBot := max(visTop+1, min(viewBot, listRect.Y+listRect.H))

	// 消息流顶部空间放不下浮条时主动翻到选区下方，避免压进顶部标题栏。
	const barEstH float32 = 30
	placement := kit.PopoverTop
	side := ui.SideTop
	if visTop-selectionQuoteGap-barEstH < listRect.Y && visBot+selectionQuoteGap+barEstH <= listRect.Y+listRect.H {
		placement = kit.PopoverBottom
		side = ui.SideBottom
	}

	winW := c.Size().Get().Width
	anchorWinX := listRect.X + q.AnchorLocalX
	halfW := q.CardWidth / 2
	if halfW <= 0 {
		halfW = 58
	}
	var col ui.Rect
	if cp != nil {
		col = cp.PaneRect
		if col.W <= 0 && cp.PaneHandle.Valid() {
			col = cp.PaneHandle.Bounds()
		}
	}
	if col.W <= 0 && a.IsLegacyPrimaryPane(cp) && a.ChatPaneHandle.Valid() {
		col = a.ChatPaneHandle.Bounds()
	}
	minX := kit.PopoverEdgeMargin + halfW
	maxX := winW - kit.PopoverEdgeMargin - halfW
	if col.W > 0 {
		minX = max(minX, col.X+8+halfW)
		maxX = min(maxX, col.X+col.W-8-halfW)
	}
	if maxX >= minX {
		anchorWinX = min(max(anchorWinX, minX), maxX)
	}

	m := locales.In(c.Locale())
	var pluginActions []stateplugins.SelectionActionItem
	if a.RT != nil && a.RT.Plugins != nil {
		pluginActions = a.RT.Plugins.SelectionActions(stateplugins.SelectionActionReq{
			PaneID: paneID(cp), SessionID: paneSessionID(cp, view),
			SelectedText: selectedQuote, FromLabel: selectedFrom, IsChild: cp != nil && cp.IsChild(),
		}, m)
	}

	q.LastQuote = selectedQuote
	dismiss := func() {
		vp.SelQuote.Dismiss()
		vp.SelQuote.Bump()
	}
	ui.Overlay(func() {
		target := ui.Box().Key(paneScopedKey(cp, "selection-quote-anchor")).Style(
			s.Position(s.Absolute), s.Left(anchorWinX), s.Top(visTop), s.Width(1), s.Height(visBot-visTop),
		).IgnoreInput(true)
		ui.AttachTo(target, ui.Placement{
			Side: side, Align: s.Center, Offset: selectionQuoteGap, EdgeMargin: kit.PopoverEdgeMargin,
		}, func(panel ui.Element) {
			card := ui.Row().Key(paneScopedKey(cp, "selection-quote-bar")).Style(
				s.Align(s.Center), s.Radius(p.RBtn), s.Background(p.Float),
				s.BorderWidth(1), s.BorderColor(p.LineFloat), s.Overflow(s.Clip),
				theme.MotionAttr(kit.PopoverMotion(placement)),
			).KeepFocus().Role(ui.RoleMenu).Label(m.ChatQuoteSelectionLabel())
			kit.ApplyPopoverShadow(card, p)
			card.ObserveInput(func(ev ui.InputEvent) { vp.SelQuote.ObserveCardInput(ev) })
			card.OverlayShortcut(0, ui.KeyEscape, dismiss)
			card.DrawOver(func(_ *ui.Painter, r ui.Rect) {
				if r.W > 0 {
					q.CardWidth = r.W
				}
			})
			card.Children(func() {
				a.selectionPopoverActionBtn(paneScopedKey(cp, "selection-quote-btn"), icons.QuoteOpen, m.ChatQuoteToComposer(), "", p, func() {
					a.addQuoteForPane(cp, selectedQuote, selectedFrom)
					dismiss()
				})
				for _, item := range pluginActions {
					act := item
					ui.Box().Style(s.Width(1), s.Height(16), s.Background(p.Line))
					a.selectionPopoverActionBtn(paneScopedKey(cp, "selection-plugin-"+act.Key), act.Icon, act.Label, act.Tooltip, p, func() {
						if act.OnClick != nil {
							act.OnClick()
						}
						dismiss()
					})
				}
			})
		})
	})
}

func (a *view) selectionPopoverActionBtn(key string, icon *ui.SVG, label, tip string, p theme.Palette, onClick func()) {
	hovered := ui.NewSignal(false)
	btn := ui.ButtonBase().Key(key).Style(
		s.Height(28), s.Padding(0, 10), s.Gap(6), s.Align(s.Center), s.Cursor(s.CursorPointer),
		theme.HoverAttr(p.Animating),
		s.Dynamic(func() s.Attr {
			if hovered.Get() {
				return s.Background(p.CardHover)
			}
			return s.Background(s.Transparent)
		}),
	).KeepFocus().Role(ui.RoleMenuItem).Label(label).OnHover(hovered.Set).OnClick(onClick)
	if tip != "" {
		btn.Tooltip(tip)
	}
	btn.Children(func() {
		if icon != nil {
			ui.Icon(icon).Style(s.Width(12.5), s.Height(12.5), s.TextColor(p.InkMuted))
		}
		ui.Text(label).Style(s.FontSize(12), s.FontWeight(theme.WeightMedium), s.TextColor(p.Ink), s.SingleLine(true))
	})
}

func nativeUIStatesByIndexForMessage(view *state.SessionView, m *state.ChatMessage) map[int]*nativeui.BlockState {
	if view == nil || m == nil {
		return nil
	}
	msgPrefix := fmt.Sprintf("msg:%d:idx:", m.Id)
	seqPrefix := ""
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
			if idx, ok := parseNativeUIKeyIndex(k, msgPrefix); ok {
				return idx, true
			}
		}
		return 0, false
	}
	states := map[int]*nativeui.BlockState{}
	for k, raw := range view.NativeUI.Raw {
		if idx, ok := matchPrefix(k); ok && len(raw) > 0 {
			states[idx] = nativeui.UnmarshalState(raw)
		}
	}
	for k, raw := range view.NativeUI.Live {
		if idx, ok := matchPrefix(k); ok {
			if st, ok := raw.(*nativeui.BlockState); ok && st != nil {
				states[idx] = st
			}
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
	if err != nil {
		return 0, false
	}
	return n, true
}

// buildArcReplyCoreControlsFor 渲染对齐 Arc 参考图的极简回复操作栏（< 1 / 2 > 版本切换、复制、重试、赞、踩）。
func (a *view) buildArcReplyCoreControlsFor(view *state.SessionView, cp *pane.ChatPane, m *state.ChatMessage, sid string, userSeq int, isLastRound, sessionRunning bool, metaTip string, copiedSig *ui.Signal[bool], feedbackSig *ui.Signal[int], p theme.Palette) {
	msgs := locales.In(ui.Current().Locale())
	reduced := a.ReduceMotion() || p.Reduced
	if active, total := view.TurnVersionInfo(userSeq); total >= 2 {
		verBtn := func(key string, icon *ui.SVG, label string, disabled bool, delta int) {
			kit.IconButton(p, kit.IconButtonSpec{
				Key: key, Icon: icon, Label: label, Tooltip: label,
				Size: 26, IconSize: 13.5, Radius: p.RSM, Disabled: disabled,
				OnClick: func() {
					if view.SwitchTurnVersion(userSeq, delta) {
						a.Signals.Notify(kit.DomainChat)
					}
				},
			})
		}
		ui.Row().Key(paneScopedKey(cp, fmt.Sprintf("versions-%d-%d", userSeq, m.Id))).Style(
			s.Height(30), s.Gap(2), s.Align(s.Center),
		).Label(msgs.ChatVersionStatus(active+1, total)).Children(func() {
			verBtn(paneScopedKey(cp, fmt.Sprintf("ver-prev-%d", m.Id)), icons.ChevronLeft, msgs.ChatVersionPrev(), sessionRunning || active <= 0, -1)
			ui.Text(fmt.Sprintf("%d / %d", active+1, total)).Style(s.FontSize(12), s.TextColor(p.InkMuted), s.FontFeatures("tnum"), s.Padding(0, 4), s.SingleLine(true)).Unselectable()
			verBtn(paneScopedKey(cp, fmt.Sprintf("ver-next-%d", m.Id)), icons.Chevron, msgs.ChatVersionNext(), sessionRunning || active >= total-1, +1)
		})
	}
	a.copyMiniButtonWithTipFor(view, cp, m, metaTip, copiedSig, p)
	hasTailStopRow := m.Stopped || m.Failed != "" ||
		(view != nil && view.LastStop != nil && view.LastStop.Reason != "" && view.LastStop.Reason != session.StopReasonDone)
	if isLastRound && !sessionRunning && !hasTailStopRow && a.host.RetryLastTurnFor != nil && sid != "" {
		kit.IconButton(p, kit.IconButtonSpec{Key: paneScopedKey(cp, fmt.Sprintf("reply-retry-%d", m.Id)), Icon: icons.RotateCcw, Label: msgs.RetryConfirmButton(), Tooltip: msgs.ChatRegenerateTooltip(), Size: 30, IconSize: 15, Radius: p.RBtn, OnClick: func() { a.host.RetryLastTurnFor(sid) }})
	}
	feedbackBtn := func(suffix string, offIcon, onIcon *ui.SVG, label string, val int) {
		isActive := ui.NewMemo(func() bool { return feedbackSig.Get() == val })
		ui.DynamicOn(isActive.Get, func(active bool) {
			ic := offIcon
			if active {
				ic = onIcon
			}
			btn := kit.IconButton(p, kit.IconButtonSpec{
				Key: paneScopedKey(cp, fmt.Sprintf("reply-%s-%d", suffix, m.Id)), Icon: ic,
				Label: label, Tooltip: label, Size: 30, IconSize: 15, Radius: p.RBtn, Emphasis: active,
				OnClick: func() {
					if m.Feedback == val {
						m.Feedback = 0
					} else {
						m.Feedback = val
					}
					feedbackSig.Set(m.Feedback)
				},
			})
			if active && !reduced {
				anim.AnimateFrom(btn, s.Transform{Scale: 1.22, OriginX: s.Frac(0.5), OriginY: s.Frac(0.5)}, s.Transform{Scale: 1, OriginX: s.Frac(0.5), OriginY: s.Frac(0.5)}, 1, 1, ui.Animation{Duration: anim.PlumeDurationBase, Ease: anim.EasePlumeOut})
			}
		})
	}
	feedbackBtn("up", icons.ThumbsUp, icons.ThumbsUpFilled, msgs.ChatGoodResponse(), 1)
	feedbackBtn("down", icons.ThumbsDown, icons.ThumbsDownFilled, msgs.ChatBadResponse(), -1)
}

func formatTurnStatsBadge(stats *state.TurnFooterStats) (string, string) {
	return cards.FormatTurnStatsBadge(stats)
}
func formatTurnStatsBadgeFor(m locales.Messages, stats *state.TurnFooterStats) (string, string) {
	return cards.FormatTurnStatsBadgeFor(m, stats)
}
func hoverColor(hovered *ui.Signal[bool], idle, hover s.Color) func() s.Color {
	return cards.HoverColor(hovered, idle, hover)
}

func resolveTranscriptStageH(wrapSize ui.Reader[ui.Size], cp *pane.ChatPane, isLegacy bool, legacyPane ui.Element) float32 {
	if h := wrapSize.Get().Height; h > 0 {
		return h
	}
	if cp != nil && cp.PaneHandle.Valid() {
		return cp.PaneHandle.Bounds().H
	}
	if isLegacy && legacyPane.Valid() {
		return legacyPane.Bounds().H
	}
	return 0
}
