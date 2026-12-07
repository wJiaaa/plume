// sidebar_session_card.go 管理侧栏悬停卡的 420ms 延迟、后台统计加载缓存、安全定位与会话悬停详情卡渲染。
package sessions

import (
	"fmt"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const (
	hoverCardOpenDelay     = 420 * time.Millisecond
	HoverCardLeaveDuration = 160 * time.Millisecond
	HoverCardGap           = float32(8)
	sessionCardWidth       = float32(248)
)

func (a *view) isSidebarDragging() bool {
	return a.SessionList.ProjDrag.Started || a.SessionList.SessDrag.Started
}

func (a *view) hasHoverCardBlocker() bool {
	if a.host.HasAnyOverlayOpen != nil && a.host.HasAnyOverlayOpen() {
		return true
	}
	return a.HasProjectDialog() || a.isSidebarDragging()
}

// beginSidebarHoverCardFrame 在构建侧栏前检查滚动变化与阻断浮层，并重置本帧悬停标记。
func (a *view) beginSidebarHoverCardFrame() {
	hc := &a.SessionList.HoverCard
	hc.SeenThisFrame = false
	sbScroll := kit.EnsureScroll(&a.SidebarScroll)
	drScroll := kit.EnsureScroll(&a.SidebarDrawerScroll)
	if sbScroll.Y() != hc.LastScrollY || drScroll.Y() != hc.LastDrawerScrollY ||
		sbScroll.Scrolling() || drScroll.Scrolling() {
		hc.LastScrollY = sbScroll.Y()
		hc.LastDrawerScrollY = drScroll.Y()
		a.DismissSidebarHoverCard()
		return
	}
	if a.hasHoverCardBlocker() {
		a.DismissSidebarHoverCard()
	}
}

func (a *view) trackSidebarHoverCard(kind state.SidebarHoverCardKind, id string, rect ui.Rect) {
	if id == "" || rect.W <= 0 || rect.H <= 0 || a.hasHoverCardBlocker() {
		return
	}
	if a.Host.IsWindowFocused != nil && !a.Host.IsWindowFocused() {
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
	hc.SeenThisFrame = true
	if hc.ShownKind == kind && hc.ShownID == id {
		hc.Leaving = false
		hc.LeaveSince = time.Time{}
		hc.ShownRect = rect
		hc.HoverKind = kind
		hc.HoverID = id
		hc.HoverRect = rect
		a.Signals.Notify(kit.DomainOverlays)
		return
	}
	if hc.HoverKind != kind || hc.HoverID != id {
		hc.HoverKind = kind
		hc.HoverID = id
		hc.HoverRect = rect
		hc.HoverSince = now
		if c != nil {
			expectedKind, expectedID, expectedSince := kind, id, now
			c.After(hoverCardOpenDelay, func() {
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
		hc.HoverKind = state.HoverCardNone
		hc.HoverID = ""
		hc.HoverSince = time.Time{}
		hc.SeenThisFrame = false
	}
	if hc.ShownKind != kind || hc.ShownID != id {
		return
	}
	if a.ReduceMotion() {
		a.DismissSidebarHoverCard()
		a.Signals.Notify(kit.DomainOverlays)
		return
	}
	now := time.Now()
	c := ui.Current()
	if c != nil {
		now = c.Now()
	}
	hc.Leaving = true
	hc.LeaveSince = now
	a.Signals.Notify(kit.DomainOverlays)
	if c != nil {
		expectedSince := now
		c.After(HoverCardLeaveDuration, func() {
			cur := &a.SessionList.HoverCard
			if !cur.Leaving || !cur.LeaveSince.Equal(expectedSince) {
				return
			}
			a.DismissSidebarHoverCard()
			a.Signals.Notify(kit.DomainOverlays)
		})
	}
}

// buildSidebarHoverCard 订阅悬停卡状态与侧栏滚动，在 Overlay 中渲染会话悬停卡或项目悬停卡。
func (a *view) buildSidebarHoverCard(p theme.Palette, topInset float32) {
	sbScroll := kit.EnsureScroll(&a.SidebarScroll)
	drScroll := kit.EnsureScroll(&a.SidebarDrawerScroll)
	type scrollPos struct{ mainY, drawerY float32 }
	ui.Watch(func() scrollPos {
		return scrollPos{mainY: sbScroll.Y(), drawerY: drScroll.Y()}
	}, func(cur, prev scrollPos) {
		hc := &a.SessionList.HoverCard
		if cur == prev {
			hc.LastScrollY = cur.mainY
			hc.LastDrawerScrollY = cur.drawerY
			return
		}
		hc.LastScrollY = cur.mainY
		hc.LastDrawerScrollY = cur.drawerY
		if hc.ShownKind != state.HoverCardNone || hc.HoverKind != state.HoverCardNone {
			a.DismissSidebarHoverCard()
			a.Signals.Notify(kit.DomainOverlays)
		}
	})

	ui.Dynamic(func() {
		_ = a.Signals.Watch(kit.DomainOverlays)
		_ = a.Signals.Watch(kit.DomainSidebar)
		hc := &a.SessionList.HoverCard
		if a.hasHoverCardBlocker() || (a.Host.IsWindowFocused != nil && !a.Host.IsWindowFocused()) {
			return
		}
		if hc.ShownKind == state.HoverCardNone || hc.ShownID == "" {
			return
		}
		// 卡片展示期间每帧检测窗口失焦或阻断浮层，关闭后随子树卸载自动停止（静止态零开销）。
		guardLoop := ui.OnFrame(func(_ ui.Frame) bool {
			if a.SessionList.HoverCard.ShownKind == state.HoverCardNone {
				return false
			}
			if a.hasHoverCardBlocker() || (a.Host.IsWindowFocused != nil && !a.Host.IsWindowFocused()) {
				a.DismissSidebarHoverCard()
				a.Signals.Notify(kit.DomainOverlays)
				return false
			}
			return true
		})
		ui.OnCleanup(guardLoop.Stop)
		reduced := a.ReduceMotion() || p.Reduced
		switch hc.ShownKind {
		case state.HoverCardSession:
			summary, ok := a.FindSession(hc.ShownID)
			if !ok || summary.Archived {
				a.DismissSidebarHoverCard()
				return
			}
			a.buildSessionHoverCard(summary, hc.ShownRect, hc.Leaving, reduced, topInset, p)
		case state.HoverCardProject:
			proj, _ := a.FindProject(hc.ShownID)
			if proj == nil {
				return
			}
			groups := a.sidebarGroups()
			count := len(groups.ByProject[proj.ID])
			a.buildProjectHoverCard(*proj, count, hc.ShownRect, hc.Leaving, reduced, topInset, p)
		}
	})
}

func (a *view) buildSessionHoverCard(
	summary session.Summary,
	anchor ui.Rect,
	leaving, reduced bool,
	topInset float32,
	p theme.Palette,
) {
	c := ui.Current()
	m := locales.In(c.Locale())
	now := c.Now()
	stats, spend, hasSpend, loaded := a.ensureSessionCardStats(summary)
	title := summary.Title
	if title == "" {
		title = m.TrayNewSessionFallback()
	}
	location := cardFolderName(a.SessionCWD(summary.ID))
	if summary.Pinned {
		if proj, _ := a.FindProject(summary.ProjectID); proj != nil && proj.Name != "" {
			location = proj.Name
		}
	}
	if location == "" {
		if proj, _ := a.FindProject(summary.ProjectID); proj != nil {
			location = proj.Name
		}
	}

	var allProviders []llm.ProviderConfig
	if a.host.AllDisplayProviders != nil {
		allProviders = a.host.AllDisplayProviders()
	}
	costStr, priced := FormatSessionSpendOrEstimate(stats, spend, hasSpend, allProviders, m)
	fresh := sessionFreshTokens(stats)
	cacheRate := FormatCardCacheRate(stats.Reply)
	turnsStr := "–"
	if loaded {
		turnsStr = m.SessionCardTurnsSteps(stats.Turns, stats.Steps)
	}

	winSz := c.Size().Get()
	estH := a.SessionList.HoverCard.MeasuredH
	if estH <= 0 {
		estH = 224
	}
	x, y := computeHoverCardPosition(anchor, sessionCardWidth, estH, winSz.Width, winSz.Height, topInset)

	ui.Overlay(func() {
		attrs := []s.Attr{
			s.Position(s.Absolute), s.Left(x), s.Top(y), s.Width(sessionCardWidth),
			s.Radius(p.RCard), s.Background(p.Float), s.BorderWidth(1), s.BorderColor(p.LineFloat), s.Overflow(s.Clip),
		}
		if leaving {
			attrs = append(attrs, s.Opacity(0))
		}
		card := ui.Column().Key("sidebar-session-card-" + summary.ID).Style(attrs...).IgnoreInput(true)
		p.ApplyPopoverShadow(card)
		if !reduced {
			p.Motion(card, hoverCardEnterTransition())
		}
		ui.Watch(card.Size().Get, func(sz, _ ui.Size) {
			if sz.Height > 0 {
				a.SessionList.HoverCard.MeasuredH = sz.Height
			}
		})

		card.Children(func() {
			// 顶部：标题（最多 3 行）+ 时间
			ui.Row().Style(s.Width(s.Fill), s.Padding(10, 12, 8, 12), s.Gap(8), s.Align(s.Start)).Children(func() {
				ui.Text(title).Style(s.FontSize(14), s.LineHeight(1.35), s.TextColor(p.Ink), s.MaxLines(3), s.Grow(1), s.MinWidth(0))
				if summary.UpdatedAt > 0 {
					ui.Text(formatCardWhen(time.UnixMilli(summary.UpdatedAt), now, m)).Style(s.FontSize(12), s.TextColor(p.InkFaint), s.SingleLine(true), s.NoShrink(true))
				}
			})
			// 位置：项目名或目录名
			if location != "" {
				ui.Row().Style(s.Width(s.Fill), s.Padding(0, 12, 8, 12), s.Gap(6), s.Align(s.Center)).Children(func() {
					ui.Icon(icons.FolderOpen).Style(s.Width(12), s.Height(12), s.TextColor(p.InkFaint), s.NoShrink(true))
					ui.Text(location).Style(s.FontSize(13), s.TextColor(p.InkMuted), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
				})
			}
			// 费用 + 总 token + 主会话缓存命中率
			ui.Row().Style(s.Width(s.Fill), s.Padding(6, 12, 2, 12), s.Gap(8), s.Align(s.End)).Children(func() {
				if priced {
					ui.Text(costStr).Style(s.FontSize(18), s.FontWeight(theme.WeightSemibold), s.TextColor(p.Ink), s.SingleLine(true), s.NoShrink(true))
				} else {
					ui.Text(costStr).Style(s.FontSize(14), s.TextColor(p.InkFaint), s.SingleLine(true), s.NoShrink(true))
				}
				ui.Spacer()
				ui.Column().Style(s.Align(s.End), s.Gap(2)).Children(func() {
					ui.Row().Style(s.Gap(3), s.Align(s.Center)).Children(func() {
						ui.Text(FormatCardTokens(fresh)).Style(s.FontSize(12), s.FontWeight(theme.WeightMedium), s.TextColor(p.InkMuted), s.SingleLine(true))
						ui.Text(m.SessionCardTokens()).Style(s.FontSize(12), s.TextColor(p.InkFaint), s.SingleLine(true))
					})
					ui.Row().Style(s.Gap(4), s.Align(s.Center)).Children(func() {
						ui.Text(m.SessionCardMainCache()).Style(s.FontSize(12), s.TextColor(p.InkFaint), s.SingleLine(true))
						ui.Text(cacheRate).Style(s.FontSize(12), s.FontWeight(theme.WeightMedium), s.TextColor(p.InkMuted), s.SingleLine(true))
					})
				})
			})
			// 三列网格：第一行轮次/输入/输出；第二行起按主会话 + 各建有子会话的插件分格展示用量。
			pluginParts := a.sessionHoverPluginParts(summary)
			ui.Column().Style(s.Width(s.Fill), s.Padding(8, 12), s.Gap(8)).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
					sessionCardStatCell(icons.MessagesSquare, m.SessionCardTurns(), turnsStr, p)
					sessionCardStatCell(icons.ArrowDownToLine, m.SessionCardInput(), FormatCardTokens(stats.Input+stats.CacheWrite), p)
					sessionCardStatCell(icons.ArrowUpFromLine, m.SessionCardOutput(), FormatCardTokens(stats.Output), p)
				})
				cells := make([]sessionCardUsageCell, 0, 1+len(pluginParts))
				cells = append(cells, sessionCardUsageCell{icon: icons.MessageSquare, label: m.SessionCardPartMain(), value: formatCardTokensOrDash(fresh)})
				for _, part := range pluginParts {
					label, ic := a.pluginDisplayMeta(part.Owner, m)
					cells = append(cells, sessionCardUsageCell{icon: ic, label: label, value: formatCardTokensOrDash(part.Tokens)})
				}
				for start := 0; start < len(cells); start += 3 {
					rowCells := cells[start:min(start+3, len(cells))]
					ui.Row().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
						for _, cell := range rowCells {
							sessionCardStatCell(cell.icon, cell.label, cell.value, p)
						}
						for pad := len(rowCells); pad < 3; pad++ {
							ui.Box().Style(s.Grow(1), s.MinWidth(0))
						}
					})
				}
			})
			// 底部：开始时间 · 读缓存
			foot := m.SessionCardReadCache(FormatCardTokens(stats.CacheRead))
			if summary.CreatedAt > 0 {
				foot = fmt.Sprintf("%s · %s", m.SessionCardStarted(formatCardStarted(time.UnixMilli(summary.CreatedAt), now)), foot)
			}
			ui.Box().Style(s.Width(s.Fill), s.Padding(0, 12, 10, 12)).Children(func() {
				ui.Text(foot).Style(s.FontSize(12), s.TextColor(p.InkFaint), s.SingleLine(true))
			})
		})
	})
}

func sessionCardStatCell(icon *ui.SVG, label, value string, p theme.Palette) {
	ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(2)).Children(func() {
		ui.Row().Style(s.Gap(4), s.Align(s.Center)).Children(func() {
			ui.Icon(icon).Style(s.Width(11), s.Height(11), s.TextColor(p.InkFaint), s.NoShrink(true))
			ui.Text(label).Style(s.FontSize(12), s.TextColor(p.InkFaint), s.SingleLine(true))
		})
		ui.Text(value).Style(s.FontSize(13), s.TextColor(p.Ink), s.SingleLine(true))
	})
}
