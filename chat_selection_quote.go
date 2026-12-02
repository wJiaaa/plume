// chat_selection_quote.go 管理正文划词选区监听状态与悬浮“引用选中内容”气泡弹层。
package main

import (
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/locales"
)

// selectionQuoteSnapshot 用于在根观察器先收起、浮条自身观察器紧接着命中时同步恢复锚点，
// 避免浮条首次渲染当帧 Bounds 尚未提交时被误判为点击外部。
type selectionQuoteSnapshot struct {
	hasAnchor     bool
	anchorLocalX  float32
	anchorTopDocY float32
	anchorSpanH   float32
	readyAt       time.Time
	dismissed     bool
}

// selectionQuoteState 跟踪消息流划词「引用到输入框」浮条的指针锚点与显隐生命周期。
// MyGo v0.10.0 的 SelectedTexts 仅提供文本范围不含屏幕矩形，因此用指针起止点加滚动内容坐标
// 锚定选区位置，并通过 Overlay + AttachTo 在顶边空间不足时自动翻到选区下方。
type selectionQuoteState struct {
	listRect     ui.Rect
	cardWidth    float32
	clickingCard bool
	prevSnapshot selectionQuoteSnapshot

	pressing   bool
	clicks     int
	downMods   ui.Modifiers
	downLocalX float32
	downDocY   float32

	hasAnchor       bool
	anchorLocalX    float32
	anchorTopDocY   float32
	anchorSpanH     float32
	readyAt         time.Time
	dismissed       bool
	keyboardPending bool
	lastQuote       string
}

func (s *selectionQuoteState) dismiss() {
	s.pressing = false
	s.clickingCard = false
	s.hasAnchor = false
	s.keyboardPending = false
	s.readyAt = time.Time{}
	s.dismissed = true
}

func (s *selectionQuoteState) reset() {
	s.dismiss()
	s.dismissed = false
	s.lastQuote = ""
}

func (s *selectionQuoteState) observeRootInput(ev ui.InputEvent, scrollY, lineH float32) {
	switch ev.Kind {
	case ui.InputPointerDown:
		s.prevSnapshot = selectionQuoteSnapshot{
			hasAnchor:     s.hasAnchor,
			anchorLocalX:  s.anchorLocalX,
			anchorTopDocY: s.anchorTopDocY,
			anchorSpanH:   s.anchorSpanH,
			readyAt:       s.readyAt,
			dismissed:     s.dismissed,
		}
		s.clickingCard = false
		s.pressing = false
		s.hasAnchor = false
		s.keyboardPending = false
		s.readyAt = time.Time{}
		s.dismissed = true
	case ui.InputPointerUp:
		if s.clickingCard {
			s.clickingCard = false
			return
		}
		if !s.pressing || ev.Button != 0 {
			return
		}
		s.pressing = false
		if ev.Canceled || s.listRect.W <= 0 || s.listRect.H <= 0 {
			return
		}
		upLocalX := ev.X - s.listRect.X
		upLocalY := ev.Y - s.listRect.Y
		upDocY := upLocalY + scrollY
		dx := upLocalX - s.downLocalX
		dy := upDocY - s.downDocY
		dragged := dx*dx+dy*dy >= 16
		shiftSelect := s.downMods&ui.Shift != 0
		if !dragged && s.clicks < 2 && !shiftSelect {
			// 普通单击不会新建文本选区，避免点到消息流里的按钮后误把旧选区浮条重新弹出来。
			s.hasAnchor = false
			s.dismissed = true
			return
		}
		if lineH <= 0 {
			lineH = 22.4
		}
		topDocY := min(s.downDocY, upDocY) - lineH*0.55
		botDocY := max(s.downDocY, upDocY) + lineH*0.55
		anchorX := upLocalX
		if dragged {
			anchorX = (s.downLocalX + upLocalX) / 2
		}
		s.anchorLocalX = min(max(anchorX, 0), s.listRect.W)
		s.anchorTopDocY = max(float32(0), topDocY)
		s.anchorSpanH = max(lineH*1.1, botDocY-topDocY)
		s.hasAnchor = true
		s.dismissed = false
		if s.clicks == 2 && !dragged {
			s.readyAt = ev.Time.Add(selectionDoubleClickWait)
		} else {
			s.readyAt = time.Time{}
		}
	}
}

func (s *selectionQuoteState) observeListInput(ev ui.InputEvent, scrollY float32) {
	switch ev.Kind {
	case ui.InputPointerDown:
		if ev.Button == 0 && !s.clickingCard {
			s.pressing = true
			s.dismissed = false
			s.keyboardPending = false
			s.clicks = ev.Clicks
			s.downMods = ev.Mods
			s.downLocalX = ev.X
			s.downDocY = ev.Y + scrollY
			s.hasAnchor = false
			s.readyAt = time.Time{}
		}
	case ui.InputKeyDown:
		if ev.Mods&ui.Shift != 0 || (ev.Mods == ui.Cmd && ev.Key == ui.KeyA) {
			s.keyboardPending = true
		}
	case ui.InputCommand:
		if ev.Text == "selectAll" {
			s.keyboardPending = true
		}
	}
}

func (s *selectionQuoteState) observeCardInput(ev ui.InputEvent) {
	if ev.Kind == ui.InputPointerDown && ev.Button == 0 {
		s.hasAnchor = s.prevSnapshot.hasAnchor
		s.anchorLocalX = s.prevSnapshot.anchorLocalX
		s.anchorTopDocY = s.prevSnapshot.anchorTopDocY
		s.anchorSpanH = s.prevSnapshot.anchorSpanH
		s.readyAt = s.prevSnapshot.readyAt
		s.dismissed = s.prevSnapshot.dismissed
		s.clickingCard = true
	}
}

func (a *app) observeSelectionQuoteRootInput(ev ui.InputEvent) {
	view := a.currentView()
	if view == nil {
		return
	}
	view.selQuote.observeRootInput(ev, view.scrollState.Y, a.prefs.fontSizeValue()*1.6)
}

func (a *app) buildSelectionQuotePopover(
	c *ui.Context,
	view *sessionView,
	listEl ui.Element,
	listRect, focusedRowRect ui.Rect,
	selectedQuote, selectedFrom string,
	now time.Time,
	p palette,
) {
	q := &view.selQuote
	if q.pressing {
		// 左键按下或拖选尚未松手时选区可能暂时为空，不能在这里 reset 清掉按压起点。
		return
	}
	if selectedQuote == "" {
		q.reset()
		return
	}
	if a.hasAnyOverlayOpen() {
		return
	}
	if !listEl.FocusWithin() {
		// 焦点已离开消息流（例如点到输入框或侧栏），选区高亮已不可见，立刻收起并记住选区防止残留。
		q.hasAnchor = false
		q.readyAt = time.Time{}
		q.dismissed = true
		q.lastQuote = selectedQuote
		return
	}
	// 纯键盘选区（如 Shift+方向键 / Cmd+A）没有指针坐标时，回退锚定到当前聚焦行上沿。
	if !q.hasAnchor && q.keyboardPending {
		q.keyboardPending = false
		if focusedRowRect.W > 0 && focusedRowRect.H > 0 && listRect.W > 0 && (!q.dismissed || selectedQuote != q.lastQuote) {
			lineH := a.prefs.fontSizeValue() * 1.6
			q.anchorLocalX = min(max(focusedRowRect.X+focusedRowRect.W/2-listRect.X, 0), listRect.W)
			q.anchorTopDocY = max(float32(0), focusedRowRect.Y-listRect.Y+view.scrollState.Y)
			q.anchorSpanH = min(focusedRowRect.H, lineH*1.1)
			q.hasAnchor = true
			q.dismissed = false
			q.readyAt = time.Time{}
		}
	}
	if !q.hasAnchor || q.dismissed {
		return
	}
	if !q.readyAt.IsZero() && now.Before(q.readyAt) {
		c.After(max(time.Millisecond, q.readyAt.Sub(now)))
		return
	}
	if listRect.W <= 0 || listRect.H <= 0 {
		return
	}
	viewTop := listRect.Y + q.anchorTopDocY - view.scrollState.Y
	viewBot := viewTop + q.anchorSpanH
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
	placement := popoverTop
	at, self := ui.AnchorTop, ui.AnchorBottom
	if visTop-selectionQuoteGap-barEstH < listRect.Y && visBot+selectionQuoteGap+barEstH <= listRect.Y+listRect.H {
		placement = popoverBottom
		at, self = ui.AnchorBottom, ui.AnchorTop
	}

	winW, _ := c.Size()
	anchorWinX := listRect.X + q.anchorLocalX
	halfW := q.cardWidth / 2
	if halfW <= 0 {
		halfW = 58
	}
	col := a.chatPaneHandle.Bounds(c)
	minX := popoverEdgeMargin + halfW
	maxX := winW - popoverEdgeMargin - halfW
	if col.W > 0 {
		minX = max(minX, col.X+8+halfW)
		maxX = min(maxX, col.X+col.W-8-halfW)
	}
	if maxX >= minX {
		anchorWinX = min(max(anchorWinX, minX), maxX)
	}

	m := locales.In(c.Locale())
	q.lastQuote = selectedQuote
	ui.Overlay(c, func() {
		target := ui.Box(c.Key("selection-quote-anchor")).Absolute().
			Left(anchorWinX).Top(visTop).Size(1, visBot-visTop).IgnoreInput(true)
		card := ui.Row(c.Key("selection-quote-bar")).
			AttachTo(target, at, self).
			AttachEdgeMargin(popoverEdgeMargin).
			AttachedOrigin().
			Radius(p.rBtn).Background(p.float).Border(1, p.lineFloat).Clip().
			KeepFocus().Role(ui.RoleMenu).Label(m.ChatQuoteSelectionLabel())
		p.motion(card, popoverMotion(placement))
		if placement == popoverBottom {
			card.Margin(selectionQuoteGap, 0, 0, 0)
		} else {
			card.Margin(0, 0, selectionQuoteGap, 0)
		}
		applyPopoverShadow(card, p)
		card.ObserveInput(func(ev ui.InputEvent) {
			view.selQuote.observeCardInput(ev)
		})
		if card.OverlayShortcut(0, ui.KeyEscape) {
			view.selQuote.dismiss()
		}
		card.Children(func() {
			qBtn := ui.ButtonBase(c.Key("selection-quote-btn")).Height(28).Padding(0, 10).Gap(6).
				AlignItems(ui.Center).Cursor(ui.CursorPointer).KeepFocus().
				Role(ui.RoleMenuItem).Label(m.ChatQuoteToComposer())
			p.hover(qBtn)
			if qBtn.Hovered() {
				qBtn.Background(p.cardHover)
			}
			qBtn.Children(func() {
				ui.Icon(c, iconClipboardPen).Size(12.5, 12.5).TextColor(p.inkMuted)
				ui.Text(c, m.ChatQuoteToComposer()).FontSize(12).FontWeight(500).TextColor(p.ink).SingleLine()
			})
			qBtn.OnClick(func() {
				a.addQuote(c, selectedQuote, selectedFrom)
				view.selQuote.dismiss()
			})
		})
		if w := card.Bounds().W; w > 0 {
			q.cardWidth = w
		}
	})
}
