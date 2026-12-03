// chat_selection_quote.go 管理正文划词选区监听状态与悬浮“引用选中内容”气泡弹层。
package transcript

import (
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *view) observeSelectionQuoteRootInput(ev ui.InputEvent) {
	view := a.CurrentView()
	if view == nil {
		return
	}
	view.SelQuote.ObserveRootInput(ev, view.ScrollState.Y, a.Prefs.FontSizeValue()*1.6)
}

func (a *view) buildSelectionQuotePopover(
	c *ui.Context,
	view *state.SessionView,
	listEl ui.Element,
	listRect, focusedRowRect ui.Rect,
	selectedQuote, selectedFrom string,
	now time.Time,
	p theme.Palette,
) {
	q := &view.SelQuote
	if q.Pressing {
		// 左键按下或拖选尚未松手时选区可能暂时为空，不能在这里 reset 清掉按压起点。
		return
	}
	if selectedQuote == "" {
		q.Reset()
		return
	}
	if a.Bus.HasAnyOverlayOpen() {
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
			q.AnchorTopDocY = max(float32(0), focusedRowRect.Y-listRect.Y+view.ScrollState.Y)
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
	viewTop := listRect.Y + q.AnchorTopDocY - view.ScrollState.Y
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
	col := a.ChatPaneHandle.Bounds(c)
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
	q.LastQuote = selectedQuote
	ui.Overlay(c, func() {
		target := ui.Box(c.Key("selection-quote-anchor")).Absolute().
			Left(anchorWinX).Top(visTop).Size(1, visBot-visTop).IgnoreInput(true)
		card := ui.Row(c.Key("selection-quote-bar")).
			AttachTo(target, at, self).
			AttachEdgeMargin(kit.PopoverEdgeMargin).
			AttachedOrigin().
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
			qBtn := ui.ButtonBase(c.Key("selection-quote-btn")).Height(28).Padding(0, 10).Gap(6).
				AlignItems(ui.Center).Cursor(ui.CursorPointer).KeepFocus().
				Role(ui.RoleMenuItem).Label(m.ChatQuoteToComposer())
			p.Hover(qBtn)
			if qBtn.Hovered() {
				qBtn.Background(p.CardHover)
			}
			qBtn.Children(func() {
				ui.Icon(c, icons.ClipboardPen).Size(12.5, 12.5).TextColor(p.InkMuted)
				ui.Text(c, m.ChatQuoteToComposer()).FontSize(12).FontWeight(500).TextColor(p.Ink).SingleLine()
			})
			qBtn.OnClick(func() {
				a.Bus.AddQuote(c, selectedQuote, selectedFrom)
				view.SelQuote.Dismiss()
			})
		})
		if w := card.Bounds().W; w > 0 {
			q.CardWidth = w
		}
	})
}
