// chat_selection_quote.go 管理正文划词选区监听状态、多窗格 PaneRect 命中与悬浮“引用选中内容”及插件扩展气泡弹层。
package transcript

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/infra/locales"
	"plume/internal/ui/engines/nativeui"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *view) observeSelectionQuoteRootInput(ev ui.InputEvent) {
	lineH := a.Prefs.FontSizeValue() * 1.6
	seen := map[*state.SessionView]bool{}
	hitPane := a.PaneAtPoint(ev.X, ev.Y)
	for _, cp := range a.VisiblePanes() {
		sv := a.ViewForPane(cp)
		if sv == nil || seen[sv] {
			continue
		}
		// 若指针松手发生在另一窗格内且当前窗格未按压，跳过非目标窗格，避免双屏误触发。
		if ev.Kind == ui.InputPointerUp && !sv.SelQuote.Pressing && hitPane != nil && hitPane != cp {
			continue
		}
		seen[sv] = true
		sv.SelQuote.ObserveRootInput(ev, sv.ScrollState.Y, lineH)
	}
	if sv := a.CurrentView(); sv != nil && !seen[sv] {
		sv.SelQuote.ObserveRootInput(ev, sv.ScrollState.Y, lineH)
	}
}

func (a *view) observeSelectionQuotePopoutInput(sw *state.SessionPopoutWindow, ev ui.InputEvent) {
	if sw == nil {
		return
	}
	lineH := a.Prefs.FontSizeValue() * 1.6
	sw.Viewport.SelQuote.ObserveRootInput(ev, sw.Viewport.ScrollState.Y, lineH)
}

func (a *view) buildSelectionQuotePopoverFor(
	c *ui.Context,
	view *state.SessionView,
	cp *pane.ChatPane,
	listEl ui.Element,
	listRect, focusedRowRect ui.Rect,
	selectedQuote, selectedFrom string,
	now time.Time,
	p theme.Palette,
) {
	vp := a.TranscriptViewportFor(cp, view)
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
		// 焦点已离开消息流（例如点到输入框或侧栏），选区高亮已不可见，立刻收起并记住选区防止残留。
		q.HasAnchor = false
		q.ReadyAt = time.Time{}
		q.Dismissed = true
		q.LastQuote = selectedQuote
		return
	}
	// 纯键盘选区（如 Shift+方向键 / Cmd+A）没有指针坐标时，回退锚定到当前聚焦行上沿。
	if !q.HasAnchor && q.KeyboardPending {
		q.KeyboardPending = false
		if focusedRowRect.W > 0 && focusedRowRect.H > 0 && listRect.W > 0 && (!q.Dismissed || selectedQuote != q.LastQuote) {
			lineH := a.Prefs.FontSizeValue() * 1.6
			q.AnchorLocalX = min(max(focusedRowRect.X+focusedRowRect.W/2-listRect.X, 0), listRect.W)
			q.AnchorTopDocY = max(float32(0), focusedRowRect.Y-listRect.Y+vp.ScrollState.Y)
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
		c.After(max(time.Millisecond, q.ReadyAt.Sub(now)))
		return
	}
	if listRect.W <= 0 || listRect.H <= 0 {
		return
	}
	viewTop := listRect.Y + q.AnchorTopDocY - vp.ScrollState.Y
	viewBot := viewTop + q.AnchorSpanH
	if viewBot <= listRect.Y+2 || viewTop >= listRect.Y+listRect.H-2 {
		return
	}
	visTop := max(viewTop, listRect.Y)
	visBot := min(viewBot, listRect.Y+listRect.H)
	if visBot < visTop+1 {
		visBot = visTop + 1
	}

	// 消息流顶部空间放不下浮条时主动翻到选区下方，避免压进顶部标题栏。
	const barEstH float32 = 30
	placement := kit.PopoverTop
	at, self := ui.AnchorTop, ui.AnchorBottom
	if visTop-selectionQuoteGap-barEstH < listRect.Y && visBot+selectionQuoteGap+barEstH <= listRect.Y+listRect.H {
		placement = kit.PopoverBottom
		at, self = ui.AnchorBottom, ui.AnchorTop
	}

	winW, _ := c.Size()
	anchorWinX := listRect.X + q.AnchorLocalX
	halfW := q.CardWidth / 2
	if halfW <= 0 {
		halfW = 58
	}
	var col ui.Rect
	if cp != nil {
		col = cp.PaneRect
		if col.W <= 0 {
			col = cp.PaneHandle.Bounds(c)
		}
	}
	if col.W <= 0 && a.IsLegacyPrimaryPane(cp) {
		col = a.ChatPaneHandle.Bounds(c)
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
	if reg := a.RT.Plugins; reg != nil {
		pluginActions = reg.SelectionActions(stateplugins.SelectionActionReq{
			PaneID:       paneID(cp),
			SessionID:    paneSessionID(cp, view),
			SelectedText: selectedQuote,
			FromLabel:    selectedFrom,
			IsChild:      cp != nil && cp.IsChild(),
		}, m)
	}

	q.LastQuote = selectedQuote
	ui.Overlay(c, func() {
		target := ui.Box(paneKey(cp, c, "selection-quote-anchor")).Absolute().
			Left(anchorWinX).Top(visTop).Size(1, visBot-visTop).IgnoreInput(true)
		card := ui.Row(paneKey(cp, c, "selection-quote-bar")).
			AttachTo(target, at, self).
			AttachEdgeMargin(kit.PopoverEdgeMargin).
			AttachedOrigin().
			AlignItems(ui.Center).
			Radius(p.RBtn).Background(p.Float).Border(1, p.LineFloat).Clip().
			KeepFocus().Role(ui.RoleMenu).Label(m.ChatQuoteSelectionLabel())
		p.Motion(card, kit.PopoverMotion(placement))
		if placement == kit.PopoverBottom {
			card.Margin(selectionQuoteGap, 0, 0, 0)
		} else {
			card.Margin(0, 0, selectionQuoteGap, 0)
		}
		kit.ApplyPopoverShadow(card, p)
		card.ObserveInput(func(ev ui.InputEvent) {
			view.SelQuote.ObserveCardInput(ev)
		})
		if card.OverlayShortcut(0, ui.KeyEscape) {
			view.SelQuote.Dismiss()
		}
		card.Children(func() {
			qBtn := ui.ButtonBase(paneKey(cp, c, "selection-quote-btn")).Height(28).Padding(0, 10).Gap(6).
				AlignItems(ui.Center).Cursor(ui.CursorPointer).KeepFocus().
				Role(ui.RoleMenuItem).Label(m.ChatQuoteToComposer())
			p.Hover(qBtn)
			if qBtn.Hovered() {
				qBtn.Background(p.CardHover)
			}
			qBtn.Children(func() {
				ui.Icon(c, icons.QuoteOpen).Size(12.5, 12.5).TextColor(p.InkMuted)
				ui.Text(c, m.ChatQuoteToComposer()).FontSize(12).FontWeight(500).TextColor(p.Ink).SingleLine()
			})
			qBtn.OnClick(func() {
				a.addQuoteForPane(c, cp, selectedQuote, selectedFrom)
				view.SelQuote.Dismiss()
			})

			for _, item := range pluginActions {
				act := item
				ui.Box(c).Width(1).Height(16).Background(p.Line)
				btn := ui.ButtonBase(paneKey(cp, c, "selection-plugin-"+act.Key)).Height(28).Padding(0, 10).Gap(6).
					AlignItems(ui.Center).Cursor(ui.CursorPointer).KeepFocus().
					Role(ui.RoleMenuItem).Label(act.Label)
				if act.Tooltip != "" {
					btn.Tooltip(act.Tooltip)
				}
				p.Hover(btn)
				if btn.Hovered() {
					btn.Background(p.CardHover)
				}
				btn.Children(func() {
					if act.Icon != nil {
						ui.Icon(c, act.Icon).Size(12.5, 12.5).TextColor(p.InkMuted)
					}
					ui.Text(c, act.Label).FontSize(12).FontWeight(500).TextColor(p.Ink).SingleLine()
				})
				btn.OnClick(func() {
					if act.OnClick != nil {
						act.OnClick(c)
					}
					view.SelQuote.Dismiss()
				})
			}
		})
		if w := card.Bounds().W; w > 0 {
			q.CardWidth = w
		}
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
