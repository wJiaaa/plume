// sidebar_session_card.go 管理侧栏悬停卡的 420ms 延迟、后台统计加载缓存、单卡保活淡出、安全定位与会话悬停详情卡渲染。
package sessions

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

const (
	hoverCardOpenDelay     = 420 * time.Millisecond
	HoverCardLeaveDuration = 160 * time.Millisecond
	HoverCardGap           = float32(8)
	sessionCardWidth       = float32(248)
)

type hoverCardMountKey struct {
	kind state.SidebarHoverCardKind
	id   string
}

type sessionCardContentKey struct {
	locale      string
	title       string
	updatedAt   int64
	pinned      bool
	projectID   string
	loaded      bool
	turns       int
	steps       int
	input       int
	output      int
	cacheRead   int
	cacheWrite  int
	spendEnt    int
	spendCost   float64
	pluginSig   uint64
	pluginCount int
}

func ensureHoverCardSignals(hc *state.SidebarHoverCardState) (*ui.Signal[float32], *ui.Signal[bool]) {
	if hc.MeasuredHSig == nil {
		hc.MeasuredHSig = ui.NewSignal(hc.MeasuredH)
	}
	if hc.LeavingSig == nil {
		hc.LeavingSig = ui.NewSignal(hc.Leaving)
	}
	return hc.MeasuredHSig, hc.LeavingSig
}

func (a *view) isSidebarDragging() bool {
	return a.SessionList.ProjDrag.Started || a.SessionList.SessDrag.Started
}

func (a *view) hasHoverCardBlocker() bool {
	if a.host.HasAnyOverlayOpen != nil && a.host.HasAnyOverlayOpen() {
		return true
	}
	return a.HasProjectDialog() || a.isSidebarDragging()
}

func (a *view) trackSidebarHoverCard(kind state.SidebarHoverCardKind, id string, rect ui.Rect) {
	if id == "" || rect.W <= 0 || rect.H <= 0 || a.hasHoverCardBlocker() {
		return
	}
	if a.Host.IsWindowFocused != nil && !a.Host.IsWindowFocused() {
		a.host.cancelHoverTimers()
		a.DismissSidebarHoverCard()
		a.Signals.Notify(kit.DomainOverlays)
		return
	}
	now := time.Now()
	c := ui.Current()
	if c != nil {
		now = c.Now()
	}
	hc := &a.SessionList.HoverCard
	measuredH, leavingSig := ensureHoverCardSignals(hc)
	hc.SeenThisFrame = true
	if hc.ShownKind == kind && hc.ShownID == id {
		a.host.cancelHoverLeave()
		prevRect := hc.ShownRect
		hc.Leaving = false
		hc.LeaveSince = time.Time{}
		leavingSig.Set(false)
		hc.ShownRect = rect
		hc.HoverKind = kind
		hc.HoverID = id
		hc.HoverRect = rect
		if prevRect != rect {
			a.Signals.Notify(kit.DomainOverlays)
		}
		return
	}
	if hc.HoverKind != kind || hc.HoverID != id {
		a.host.cancelHoverOpen()
		hc.HoverKind = kind
		hc.HoverID = id
		hc.HoverRect = rect
		hc.HoverSince = now
		if c != nil {
			expectedKind, expectedID, expectedSince := kind, id, now
			a.host.hoverOpenCancel = c.After(hoverCardOpenDelay, func() {
				a.host.hoverOpenCancel = nil
				cur := &a.SessionList.HoverCard
				if cur.HoverKind != expectedKind || cur.HoverID != expectedID || !cur.HoverSince.Equal(expectedSince) {
					return
				}
				if a.hasHoverCardBlocker() || (a.Host.IsWindowFocused != nil && !a.Host.IsWindowFocused()) {
					a.DismissSidebarHoverCard()
					a.Signals.Notify(kit.DomainOverlays)
					return
				}
				cur.ShownKind = expectedKind
				cur.ShownID = expectedID
				cur.ShownRect = cur.HoverRect
				cur.Leaving = false
				cur.LeaveSince = time.Time{}
				cur.MeasuredH = 0
				measuredH.Set(0)
				leavingSig.Set(false)
				a.Signals.Notify(kit.DomainOverlays)
			})
		}
		return
	}
	hc.HoverRect = rect
}

func (a *view) leaveSidebarHoverCard(kind state.SidebarHoverCardKind, id string) {
	hc := &a.SessionList.HoverCard
	if hc.HoverKind == kind && hc.HoverID == id {
		a.host.cancelHoverOpen()
		hc.HoverKind = state.HoverCardNone
		hc.HoverID = ""
		hc.HoverSince = time.Time{}
		hc.SeenThisFrame = false
	}
	if hc.ShownKind != kind || hc.ShownID != id {
		return
	}
	if a.ReduceMotion() || theme.Peek().Reduced {
		a.host.cancelHoverLeave()
		a.DismissSidebarHoverCard()
		a.Signals.Notify(kit.DomainOverlays)
		return
	}
	now := time.Now()
	c := ui.Current()
	if c != nil {
		now = c.Now()
	}
	_, leavingSig := ensureHoverCardSignals(hc)
	hc.Leaving = true
	hc.LeaveSince = now
	leavingSig.Set(true)
	a.host.cancelHoverLeave()
	if c != nil {
		expectedSince := now
		a.host.hoverLeaveCancel = c.After(HoverCardLeaveDuration, func() {
			a.host.hoverLeaveCancel = nil
			cur := &a.SessionList.HoverCard
			if !cur.Leaving || !cur.LeaveSince.Equal(expectedSince) {
				return
			}
			a.DismissSidebarHoverCard()
			a.Signals.Notify(kit.DomainOverlays)
		})
	}
}

// buildSidebarHoverCard 订阅悬停卡状态、窗口活跃态与侧栏滚动，以单卡保活节点在 Overlay 中渲染会话/项目悬停卡。
func (a *view) buildSidebarHoverCard(topInset float32) {
	c := ui.Current()
	r := theme.Reader()
	measuredH, leavingSig := ensureHoverCardSignals(&a.SessionList.HoverCard)
	ui.OnCleanup(func() {
		a.host.cancelHoverTimers()
		a.SessionList.HoverCard.CancelLoad()
	})

	sbScroll := kit.EnsureScroll(&a.SidebarScroll)
	drScroll := kit.EnsureScroll(&a.SidebarDrawerScroll)
	type scrollPos struct{ mainY, drawerY float32 }
	firstScroll := true
	ui.Watch(func() scrollPos {
		return scrollPos{mainY: sbScroll.Y(), drawerY: drScroll.Y()}
	}, func(cur, prev scrollPos) {
		hc := &a.SessionList.HoverCard
		hc.LastScrollY = cur.mainY
		hc.LastDrawerScrollY = cur.drawerY
		if firstScroll {
			firstScroll = false
			return
		}
		if cur == prev {
			return
		}
		if hc.ShownKind != state.HoverCardNone || hc.HoverKind != state.HoverCardNone {
			a.host.cancelHoverTimers()
			a.DismissSidebarHoverCard()
			a.Signals.Notify(kit.DomainOverlays)
		}
	})

	winActive := c.WindowActive()
	firstGuard := true
	ui.Watch(func() bool {
		_ = a.Signals.Watch(kit.DomainOverlays)
		_ = a.Signals.Watch(kit.DomainSidebar)
		active := winActive.Get()
		if a.Host.IsWindowFocused != nil && !a.Host.IsWindowFocused() {
			active = false
		}
		return !active || a.hasHoverCardBlocker()
	}, func(blocked, _ bool) {
		if firstGuard {
			firstGuard = false
			return
		}
		if !blocked {
			return
		}
		hc := &a.SessionList.HoverCard
		if hc.ShownKind != state.HoverCardNone || hc.HoverKind != state.HoverCardNone {
			a.host.cancelHoverTimers()
			a.DismissSidebarHoverCard()
			a.Signals.Notify(kit.DomainOverlays)
		}
	})

	ui.DynamicOn(func() hoverCardMountKey {
		_ = a.Signals.Watch(kit.DomainOverlays)
		_ = a.Signals.Watch(kit.DomainSidebar)
		hc := &a.SessionList.HoverCard
		if a.hasHoverCardBlocker() || !winActive.Get() || (a.Host.IsWindowFocused != nil && !a.Host.IsWindowFocused()) {
			return hoverCardMountKey{}
		}
		if hc.ShownKind == state.HoverCardNone || hc.ShownID == "" {
			return hoverCardMountKey{}
		}
		return hoverCardMountKey{kind: hc.ShownKind, id: hc.ShownID}
	}, func(k hoverCardMountKey) {
		if k.kind == state.HoverCardNone {
			return
		}
		// 仅在悬停卡实际挂载期间检测宿主窗口失焦回调，空闲零帧开销；卸载时自动由 MyGo OnCleanup 停止。
		guardLoop := ui.OnFrame(func(_ ui.Frame) bool {
			if a.SessionList.HoverCard.ShownKind == state.HoverCardNone {
				return false
			}
			if a.Host.IsWindowFocused != nil && !a.Host.IsWindowFocused() {
				a.host.cancelHoverTimers()
				a.DismissSidebarHoverCard()
				a.Signals.Notify(kit.DomainOverlays)
				return false
			}
			return true
		})
		ui.OnCleanup(guardLoop.Stop)
		switch k.kind {
		case state.HoverCardSession:
			summary, ok := a.FindSession(k.id)
			if !ok || summary.Archived {
				return
			}
			a.buildSessionHoverCard(k.id, measuredH, leavingSig, topInset, r)
		case state.HoverCardProject:
			proj, _ := a.FindProject(k.id)
			if proj == nil {
				return
			}
			a.buildProjectHoverCard(k.id, measuredH, leavingSig, topInset, r)
		}
	})
}

func (a *view) buildSessionHoverCard(
	sessionID string,
	measuredH *ui.Signal[float32],
	leavingSig *ui.Signal[bool],
	topInset float32,
	r ui.Reader[theme.Palette],
) {
	c := ui.Current()
	winSize := c.Size()
	ink := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })
	inkMuted := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })
	inkFaint := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })

	ui.Overlay(func() {
		card := ui.Column().Key("sidebar-session-card-"+sessionID).Style(
			s.Position(s.Absolute),
			s.Left(func() s.Length {
				_ = a.Signals.Watch(kit.DomainOverlays)
				ws, h := winSize.Get(), measuredH.Get()
				if h <= 0 {
					h = 224
				}
				x, _ := computeHoverCardPosition(a.SessionList.HoverCard.ShownRect, sessionCardWidth, h, ws.Width, ws.Height, topInset)
				return s.Px(x)
			}),
			s.Top(func() s.Length {
				_ = a.Signals.Watch(kit.DomainOverlays)
				ws, h := winSize.Get(), measuredH.Get()
				if h <= 0 {
					h = 224
				}
				_, y := computeHoverCardPosition(a.SessionList.HoverCard.ShownRect, sessionCardWidth, h, ws.Width, ws.Height, topInset)
				return s.Px(y)
			}),
			s.Width(sessionCardWidth), s.BorderWidth(1), s.Overflow(s.Clip),
			s.Opacity(func() float32 {
				if leavingSig.Get() {
					return 0
				}
				return 1
			}),
			theme.StyleOf(r, func(cur theme.Palette) s.Attr {
				return s.Of(s.Radius(cur.RCard), s.Background(cur.Float), s.BorderColor(cur.LineFloat))
			}),
		).IgnoreInput(true)
		kit.ApplyPopoverShadow(card)
		if !a.ReduceMotion() && !r.Peek().Reduced {
			theme.ApplyMotion(card, hoverCardEnterTransition())
		}
		cardSz := card.Size()
		ui.Watch(cardSz.Get, func(sz, _ ui.Size) {
			if sz.Height > 0 {
				a.SessionList.HoverCard.MeasuredH = sz.Height
				if measuredH.Peek() != sz.Height {
					measuredH.Set(sz.Height)
				}
			}
		})

		card.Children(func() {
			ui.DynamicOn(func() sessionCardContentKey {
				_ = a.Signals.Watch(kit.DomainOverlays)
				_ = a.Signals.Watch(kit.DomainSidebar)
				summary, ok := a.FindSession(sessionID)
				if !ok {
					return sessionCardContentKey{}
				}
				stats, spend, _, loaded := a.ensureSessionCardStats(summary)
				parts := a.sessionHoverPluginParts(summary)
				var pSig uint64
				if hc := &a.SessionList.HoverCard; hc.PluginPartsCache != nil {
					pSig = hc.PluginPartsCache[sessionID].Sig
				}
				return sessionCardContentKey{
					locale: c.Locale(), title: summary.Title, updatedAt: summary.UpdatedAt, pinned: summary.Pinned, projectID: summary.ProjectID,
					loaded: loaded, turns: stats.Turns, steps: stats.Steps, input: stats.Input, output: stats.Output,
					cacheRead: stats.CacheRead, cacheWrite: stats.CacheWrite, spendEnt: spend.Entries, spendCost: spend.TotalCost,
					pluginSig: pSig, pluginCount: len(parts),
				}
			}, func(_ sessionCardContentKey) {
				summary, ok := a.FindSession(sessionID)
				if !ok {
					return
				}
				a.renderSessionHoverCardBody(summary, c.Now(), locales.In(c.Locale()), ink, inkMuted, inkFaint)
			})
		})
	})
}
