// selection_quote.go 管理消息流划词「引用到输入框」浮条的指针锚点、键盘全选与显隐状态。
package transcript

import (
	"time"

	"github.com/egoist/mygo/ui"
)

// SelectionDoubleClickWait 双击松开后等待第三击的时间窗，避免三击先闪再弹引用浮条。
const SelectionDoubleClickWait = 320 * time.Millisecond

// SelectionQuoteSnapshot 用于在根观察器先收起、浮条自身观察器紧接着命中时同步恢复锚点，
// 避免浮条首次渲染当帧 Bounds 尚未提交时被误判为点击外部。
type SelectionQuoteSnapshot struct {
	HasAnchor, Dismissed, HasRowAnchor       bool
	AnchorLocalX, AnchorTopDocY, AnchorSpanH float32
	AnchorRowOffsetY                         float32
	ReadyAt                                  time.Time
}

// SelectionQuoteState 跟踪消息流划词「引用到输入框」浮条的指针锚点与显隐生命周期。
type SelectionQuoteState struct {
	ListRect                                 ui.Rect
	CardWidth                                float32
	ClickingCard, Pressing, HasAnchor        bool
	Dismissed, KeyboardPending, HasRowAnchor bool
	PrevSnapshot                             SelectionQuoteSnapshot
	Clicks                                   int
	DownMods                                 ui.Modifiers
	DownLocalX, DownDocY                     float32
	AnchorLocalX, AnchorTopDocY, AnchorSpanH float32
	AnchorRowOffsetY                         float32
	ReadyAt                                  time.Time
	LastQuote                                string
	Tick                                     *ui.Signal[uint64]
}

// EnsureTick 惰性返回局部划词状态变化信号，仅通知本会话划词浮条。
func (s *SelectionQuoteState) EnsureTick() *ui.Signal[uint64] {
	if s.Tick == nil {
		s.Tick = ui.NewSignal[uint64](0)
	}
	return s.Tick
}

// Bump 递增局部划词状态版本号，仅通知本会话划词浮条。
func (s *SelectionQuoteState) Bump() {
	if s != nil && s.Tick != nil {
		s.Tick.Set(s.Tick.Peek() + 1)
	}
}

// Dismiss 收起划词引用浮条并清空当前按压与锚点态。
func (s *SelectionQuoteState) Dismiss() {
	s.Pressing = false
	s.ClickingCard = false
	s.HasAnchor = false
	s.HasRowAnchor = false
	s.KeyboardPending = false
	s.Dismissed = true
	s.ReadyAt = time.Time{}
}

// Reset 重置划词引用状态与上次引用缓存，供切换或清空会话时复用。
func (s *SelectionQuoteState) Reset() {
	s.Dismiss()
	s.Dismissed = false
	s.LastQuote = ""
}

// ObserveRootInput 处理窗口根容器捕获的指针按下与松手事件，更新划词锚点或收起浮条。
func (s *SelectionQuoteState) ObserveRootInput(ev ui.InputEvent, now time.Time, scrollY, lineH float32) {
	switch ev.Kind {
	case ui.InputPointerDown:
		s.observeRootPointerDown()
	case ui.InputPointerUp:
		s.observeRootPointerUp(ev, now, scrollY, lineH)
	}
}

func (s *SelectionQuoteState) observeRootPointerDown() {
	s.PrevSnapshot = SelectionQuoteSnapshot{
		HasAnchor:        s.HasAnchor,
		HasRowAnchor:     s.HasRowAnchor,
		AnchorLocalX:     s.AnchorLocalX,
		AnchorTopDocY:    s.AnchorTopDocY,
		AnchorSpanH:      s.AnchorSpanH,
		AnchorRowOffsetY: s.AnchorRowOffsetY,
		ReadyAt:          s.ReadyAt,
		Dismissed:        s.Dismissed,
	}
	s.ClickingCard = false
	s.Pressing = false
	s.HasAnchor = false
	s.HasRowAnchor = false
	s.KeyboardPending = false
	s.ReadyAt = time.Time{}
	s.Dismissed = true
}

func (s *SelectionQuoteState) observeRootPointerUp(ev ui.InputEvent, now time.Time, scrollY, lineH float32) {
	if s.ClickingCard {
		s.ClickingCard = false
		return
	}
	if !s.Pressing || ev.Button != 0 {
		return
	}
	s.Pressing = false
	if ev.Canceled || s.ListRect.W <= 0 || s.ListRect.H <= 0 {
		return
	}
	upLocalX := ev.X - s.ListRect.X
	upLocalY := ev.Y - s.ListRect.Y
	upDocY := upLocalY + scrollY
	dx := upLocalX - s.DownLocalX
	dy := upDocY - s.DownDocY
	dragged := dx*dx+dy*dy >= 16
	shiftSelect := s.DownMods&ui.Shift != 0
	if !dragged && s.Clicks < 2 && !shiftSelect {
		// 普通单击不会新建文本选区，避免点到消息流里的按钮后误把旧选区浮条重新弹出来。
		s.HasAnchor = false
		s.Dismissed = true
		return
	}
	if lineH <= 0 {
		lineH = 22.4
	}
	topDocY := min(s.DownDocY, upDocY) - lineH*0.55
	botDocY := max(s.DownDocY, upDocY) + lineH*0.55
	anchorX := upLocalX
	if dragged {
		anchorX = (s.DownLocalX + upLocalX) / 2
	}
	s.AnchorLocalX = min(max(anchorX, 0), s.ListRect.W)
	s.AnchorTopDocY = max(float32(0), topDocY)
	s.AnchorSpanH = max(lineH*1.1, botDocY-topDocY)
	s.HasAnchor = true
	s.HasRowAnchor = false
	s.Dismissed = false
	if s.Clicks == 2 && !dragged {
		s.ReadyAt = now.Add(SelectionDoubleClickWait)
	} else {
		s.ReadyAt = time.Time{}
	}
}

// ObserveListInput 监听消息流列表上的指针按下与键盘选区快捷键，返回是否消费了可能改变选区态的输入。
func (s *SelectionQuoteState) ObserveListInput(ev ui.InputEvent, scrollY float32) bool {
	switch ev.Kind {
	case ui.InputPointerDown:
		if ev.Button == 0 && !s.ClickingCard {
			s.Pressing = true
			s.Dismissed = false
			s.KeyboardPending = false
			s.HasAnchor = false
			s.HasRowAnchor = false
			s.Clicks = ev.Clicks
			s.DownMods = ev.Mods
			s.DownLocalX = ev.X
			s.DownDocY = ev.Y + scrollY
			s.ReadyAt = time.Time{}
			return true
		}
	case ui.InputKeyDown:
		if ev.Mods&ui.Shift != 0 || (ev.Mods == ui.Cmd && ev.Key == ui.KeyA) {
			s.KeyboardPending = true
			return true
		}
	case ui.InputCommand:
		if ev.Text == "selectAll" {
			s.KeyboardPending = true
			return true
		}
	}
	return false
}

// ObserveCardInput 在点击引用浮条自身时恢复按下前快照，避免根容器指针捕获抢先关闭浮条。
func (s *SelectionQuoteState) ObserveCardInput(ev ui.InputEvent) {
	if ev.Kind == ui.InputPointerDown && ev.Button == 0 {
		s.HasAnchor = s.PrevSnapshot.HasAnchor
		s.HasRowAnchor = s.PrevSnapshot.HasRowAnchor
		s.AnchorLocalX = s.PrevSnapshot.AnchorLocalX
		s.AnchorTopDocY = s.PrevSnapshot.AnchorTopDocY
		s.AnchorSpanH = s.PrevSnapshot.AnchorSpanH
		s.AnchorRowOffsetY = s.PrevSnapshot.AnchorRowOffsetY
		s.ReadyAt = s.PrevSnapshot.ReadyAt
		s.Dismissed = s.PrevSnapshot.Dismissed
		s.ClickingCard = true
	}
}

// ResolveViewSpan 计算划词浮条在当前帧的窗口纵坐标区间：
// 首次命中已挂载行时锁定相对行顶偏移，后续随该行实时 Bounds 跟随，消除虚拟列表估算 scrollY 跳变引发的浮条漂移。
func (s *SelectionQuoteState) ResolveViewSpan(
	listRect, rowRect ui.Rect,
	rowEl ui.Element,
	anchorRowEl *ui.Element,
	scrollY float32,
) (viewTop, viewBot float32) {
	viewTop = listRect.Y + s.AnchorTopDocY - scrollY
	if !s.HasRowAnchor && anchorRowEl != nil && rowEl.Valid() && rowRect.W > 0 && rowRect.H > 0 &&
		viewTop+s.AnchorSpanH >= rowRect.Y-4 && viewTop <= rowRect.Y+rowRect.H+4 {
		*anchorRowEl = rowEl
		s.AnchorRowOffsetY = viewTop - rowRect.Y
		s.HasRowAnchor = true
	}
	if s.HasRowAnchor && anchorRowEl != nil && anchorRowEl.Valid() {
		if r := anchorRowEl.Bounds(); r.W > 0 && r.H > 0 {
			viewTop = r.Y + s.AnchorRowOffsetY
		}
	}
	return viewTop, viewTop + s.AnchorSpanH
}
