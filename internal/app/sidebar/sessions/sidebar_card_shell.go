// sidebar_card_shell.go 画侧栏悬停卡片的外壳：贴行定位、进退场、阴影与量高。
package sessions

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

// buildHoverCardShell 在 Overlay 里画悬停卡片的外壳，estimate 给出还没量到高度时的估计高度，body 画卡片内容。
func (a *view) buildHoverCardShell(
	key string,
	estimate func() float32,
	measuredH *ui.Signal[float32],
	leavingSig *ui.Signal[bool],
	topInset float32,
	r ui.Reader[theme.Palette],
	body func(),
) {
	c := ui.Current()
	winSize := c.Size()
	reducedFn := func() bool { return a.app.ReduceMotion() || theme.ReducedOf(r)() }

	sb := a.app.SidebarSignals()
	localMeasuredH := ui.NewSignal[float32](0)
	measuredForID := ""
	effectiveHeight := func() float32 {
		curID := sb.WatchHoverID()
		if h := localMeasuredH.Get(); h > 0 && measuredForID == curID {
			return h
		}
		return estimate()
	}

	ui.Overlay(func() {
		card := ui.Column().Key(key).Style(
			s.Position(s.Absolute),
			s.Left(func() s.Length {
				rect := sb.WatchHoverRect()
				ws := winSize.Get()
				h := effectiveHeight()
				x, _ := computeHoverCardPosition(rect, sessionCardWidth, h, ws.Width, ws.Height, topInset)
				return s.Px(x)
			}),
			s.Top(func() s.Length {
				rect := sb.WatchHoverRect()
				ws := winSize.Get()
				h := effectiveHeight()
				_, y := computeHoverCardPosition(rect, sessionCardWidth, h, ws.Width, ws.Height, topInset)
				return s.Px(y)
			}),
			s.Width(sessionCardWidth), s.BorderWidth(1), s.Overflow(s.Clip),
			s.Opacity(func() float32 {
				if leavingSig.Get() {
					return 0
				}
				return 1
			}),
			s.X(func() float32 {
				if leavingSig.Get() && !reducedFn() {
					return -3
				}
				return 0
			}),
			s.Y(func() float32 {
				if leavingSig.Get() && !reducedFn() {
					return 1
				}
				return 0
			}),
			s.Dynamic(func() s.Attr {
				if reducedFn() {
					return ui.Animate(nil)
				}
				return theme.MotionAttr(hoverCardEnterTransition())
			}),
			theme.StyleOf(r, func(cur theme.Palette) s.Attr {
				return s.Of(s.Radius(cur.RCard), s.Background(cur.Float), s.BorderColor(cur.LineFloat))
			}),
		).IgnoreInput(true)
		card.Style(theme.LivePopoverShadow())

		cardSz := card.Size()
		ui.Watch(cardSz.Get, func(sz, _ ui.Size) {
			if sz.Height <= 0 {
				return
			}
			hc := &a.app.SessionList.HoverCard
			measuredForID = hc.ShownID
			hc.MeasuredH = sz.Height
			if localMeasuredH.Peek() != sz.Height {
				localMeasuredH.Set(sz.Height)
			}
			if measuredH.Peek() != sz.Height {
				measuredH.Set(sz.Height)
			}
		})

		card.Children(body)
	})
}
