// sidebar_row_card.go 给侧栏悬停卡片一个共用的外壳（贴行定位、进退场、阴影与量高），会话卡与插件侧栏行（如拍档、群组）的卡片
// 都画在里面；插件行的卡片内容由行登记（RegisterRowCard），排版与会话卡一致：标题与时间、带文件夹图标的一行、浅色摘要。
package sessions

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/engines/pluginsurface"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// rowCardEntry 包一层指针，注销时只删自己登记的那份（函数值不能比较）。
type rowCardEntry struct {
	card func() pluginsurface.ListRowCard
}

// RegisterRowCard 登记插件侧栏行 key 的悬停卡片内容，返回的函数在行卸载时注销；同一个 key 以最后登记的为准。
// 注销时这一行的卡片正开着或等着弹出，就一并收起，免得行没了卡片还留在原处。
func RegisterRowCard(a *state.App, h *Host, key string, card func() pluginsurface.ListRowCard) (unregister func()) {
	if a == nil || h == nil || key == "" || card == nil {
		return func() {}
	}
	if h.rowCards == nil {
		h.rowCards = map[string]*rowCardEntry{}
	}
	entry := &rowCardEntry{card: card}
	h.rowCards[key] = entry
	return func() {
		if h.rowCards[key] != entry {
			return
		}
		delete(h.rowCards, key)
		hc := &a.SessionList.HoverCard
		if (hc.ShownKind == state.HoverCardRow && hc.ShownID == key) || (hc.HoverKind == state.HoverCardRow && hc.HoverID == key) {
			h.cancelHoverTimers()
			a.DismissSidebarHoverCard()
		}
	}
}

func (h *Host) rowCard(key string) func() pluginsurface.ListRowCard {
	if h == nil {
		return nil
	}
	if e := h.rowCards[key]; e != nil {
		return e.card
	}
	return nil
}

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

	ovSig := a.app.MainWindow().OverlaySignals()
	localMeasuredH := ui.NewSignal[float32](0)
	measuredForID := ""
	effectiveHeight := func() float32 {
		curID := ovSig.HoverCardID.Get()
		if h := localMeasuredH.Get(); h > 0 && measuredForID == curID {
			return h
		}
		return estimate()
	}

	ui.Overlay(func() {
		card := ui.Column().Key(key).Style(
			s.Position(s.Absolute),
			s.Left(func() s.Length {
				rect := ovSig.HoverCardRect.Get()
				ws := winSize.Get()
				h := effectiveHeight()
				x, _ := computeHoverCardPosition(rect, sessionCardWidth, h, ws.Width, ws.Height, topInset)
				return s.Px(x)
			}),
			s.Top(func() s.Length {
				rect := ovSig.HoverCardRect.Get()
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
		kit.ApplyPopoverShadow(card)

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

type rowCardContentKey struct {
	id     string
	locale string
	card   pluginsurface.ListRowCard
}

// buildRowHoverCard 画插件侧栏行的悬停卡片，内容随行登记的函数变化。
func (a *view) buildRowHoverCard(
	measuredH *ui.Signal[float32],
	leavingSig *ui.Signal[bool],
	topInset float32,
	r ui.Reader[theme.Palette],
) {
	c := ui.Current()
	ink := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })
	inkMuted := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })
	inkFaint := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })
	ovSig := a.app.MainWindow().OverlaySignals()
	current := func() (string, pluginsurface.ListRowCard) {
		id := ovSig.HoverCardID.Get()
		if fn := a.host.rowCard(id); fn != nil {
			return id, fn()
		}
		return "", pluginsurface.ListRowCard{}
	}
	estimate := func() float32 {
		_, card := current()
		return estimateSessionCardHeight(card.Title, card.Folder != "", card.Summary != "")
	}
	a.buildHoverCardShell("sidebar-row-card", estimate, measuredH, leavingSig, topInset, r, func() {
		ui.DynamicOn(func() rowCardContentKey {
			id, card := current()
			return rowCardContentKey{id: id, locale: c.Locale(), card: card}
		}, func(k rowCardContentKey) {
			if k.id != "" {
				renderRowHoverCardBody(k.card, kit.WallNow(c), locales.In(k.locale), ink, inkMuted, inkFaint)
			}
		})
	})
}

// renderRowHoverCardBody 按会话卡的排版画插件行卡片：标题（最多两行）与相对时间、带文件夹图标的一行、浅色摘要。
func renderRowHoverCardBody(card pluginsurface.ListRowCard, now time.Time, m locales.Messages, ink, inkMuted, inkFaint func() s.Color) {
	ui.Column().Style(s.Width(s.Fill), s.Padding(10, 12), s.Gap(5)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Start)).Children(func() {
			ui.Text(card.Title).Style(
				s.FontSize(13.5), s.FontWeight(theme.WeightMedium), s.LineHeight(1.35),
				s.TextColor(ink), s.MaxLines(2), s.Grow(1), s.MinWidth(0),
			)
			if card.UpdatedAt > 0 {
				ui.Text(formatCardWhen(time.UnixMilli(card.UpdatedAt), now, m)).Style(
					s.FontSize(11.5), s.Padding(1, 0, 0, 0), s.TextColor(inkFaint), s.SingleLine(true), s.NoShrink(true),
				)
			}
		})
		if card.Folder != "" {
			ui.Row().Style(s.Width(s.Fill), s.Gap(5), s.Align(s.Center)).Children(func() {
				ui.Icon(icons.Folder).Style(s.Width(12), s.Height(12), s.TextColor(inkFaint), s.NoShrink(true))
				ui.Text(card.Folder).Style(s.FontSize(12), s.TextColor(inkMuted), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
			})
		}
		if card.Summary != "" {
			ui.Text(card.Summary).Style(s.FontSize(12), s.TextColor(inkFaint), s.SingleLine(true))
		}
	})
}
