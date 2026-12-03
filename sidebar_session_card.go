// sidebar_session_card.go 管理侧栏悬停卡的 420ms 延迟、后台统计加载缓存、安全定位与会话悬停详情卡渲染。
package main

import (
	"context"
	"fmt"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/locales"
	"plume/internal/session"
)

const (
	hoverCardOpenDelay     = 420 * time.Millisecond
	hoverCardLeaveDuration = 160 * time.Millisecond
	hoverCardGap           = float32(8)
	sessionCardWidth       = float32(248)
)

type sidebarHoverCardKind int

const (
	hoverCardNone sidebarHoverCardKind = iota
	hoverCardSession
	hoverCardProject
)

type cachedSessionStats struct {
	updatedAt int64
	stats     session.Stats
	loaded    bool
}

type sidebarHoverCardState struct {
	hoverKind  sidebarHoverCardKind
	hoverID    string
	hoverRect  ui.Rect
	hoverSince time.Time

	shownKind  sidebarHoverCardKind
	shownID    string
	shownRect  ui.Rect
	leaving    bool
	leaveSince time.Time

	seenThisFrame     bool
	lastScrollY       float32
	lastDrawerScrollY float32
	measuredH         float32

	statsCache   map[string]cachedSessionStats
	statsLoading map[string]int64
	loadCancel   context.CancelFunc
}

func (hc *sidebarHoverCardState) cancelLoad() {
	if hc.loadCancel != nil {
		hc.loadCancel()
		hc.loadCancel = nil
	}
}

func (a *app) dismissSidebarHoverCard() {
	hc := &a.sessionList.hoverCard
	hc.hoverKind = hoverCardNone
	hc.hoverID = ""
	hc.hoverSince = time.Time{}
	hc.shownKind = hoverCardNone
	hc.shownID = ""
	hc.leaving = false
	hc.leaveSince = time.Time{}
	hc.measuredH = 0
}

func (a *app) isSidebarDragging() bool {
	return a.sessionList.projDrag.started || a.sessionList.sessDrag.started
}

func (a *app) hasHoverCardBlocker() bool {
	return a.hasAnyOverlayOpen() || a.hasProjectDialog() || a.isSidebarDragging()
}

// beginSidebarHoverCardFrame 在每帧构建侧栏前检查滚动变化和阻断浮层，并重置本帧悬停标记。
func (a *app) beginSidebarHoverCardFrame() {
	hc := &a.sessionList.hoverCard
	hc.seenThisFrame = false
	if a.sidebarScroll.Y != hc.lastScrollY || a.sidebarDrawerScroll.Y != hc.lastDrawerScrollY ||
		a.sidebarScroll.Scrolling() || a.sidebarDrawerScroll.Scrolling() {
		hc.lastScrollY = a.sidebarScroll.Y
		hc.lastDrawerScrollY = a.sidebarDrawerScroll.Y
		a.dismissSidebarHoverCard()
		return
	}
	if a.hasHoverCardBlocker() {
		a.dismissSidebarHoverCard()
	}
}

func (a *app) trackSidebarHoverCard(c *ui.Context, kind sidebarHoverCardKind, id string, rect ui.Rect) {
	if id == "" || rect.W <= 0 || rect.H <= 0 || a.hasHoverCardBlocker() {
		return
	}
	if a.isWindowFocused != nil && !a.isWindowFocused() {
		a.dismissSidebarHoverCard()
		return
	}
	hc := &a.sessionList.hoverCard
	hc.seenThisFrame = true
	if hc.hoverKind != kind || hc.hoverID != id {
		hc.hoverKind = kind
		hc.hoverID = id
		hc.hoverRect = rect
		hc.hoverSince = c.Now()
		c.After(hoverCardOpenDelay)
		return
	}
	hc.hoverRect = rect
}

func (a *app) ensureSessionCardStats(summary session.Summary) (session.Stats, bool) {
	hc := &a.sessionList.hoverCard
	if hc.statsCache == nil {
		hc.statsCache = map[string]cachedSessionStats{}
	}
	if cached, ok := hc.statsCache[summary.ID]; ok && cached.loaded && cached.updatedAt == summary.UpdatedAt {
		return cached.stats, true
	}
	if a.store == nil {
		if v := a.views[summary.ID]; v != nil {
			var st session.Stats
			for _, msg := range v.messages {
				st.MessageCount++
				if msg.mine {
					st.Turns++
				} else {
					st.Steps++
				}
			}
			hc.statsCache[summary.ID] = cachedSessionStats{updatedAt: summary.UpdatedAt, stats: st, loaded: true}
			return st, true
		}
		return session.Stats{}, false
	}
	if hc.statsLoading == nil {
		hc.statsLoading = map[string]int64{}
	}
	if loadingAt, busy := hc.statsLoading[summary.ID]; busy && loadingAt == summary.UpdatedAt {
		if cached, ok := hc.statsCache[summary.ID]; ok && cached.loaded {
			return cached.stats, true
		}
		return session.Stats{}, false
	}
	hc.cancelLoad()
	ctx, cancel := context.WithCancel(context.Background())
	hc.loadCancel = cancel
	hc.statsLoading[summary.ID] = summary.UpdatedAt

	sid := summary.ID
	updatedAt := summary.UpdatedAt
	store, update := a.store, a.update
	go func() {
		st, err := store.Stats(ctx, sid)
		if ctx.Err() != nil {
			return
		}
		update(func() {
			if a.sessionList.hoverCard.statsLoading[sid] == updatedAt {
				delete(a.sessionList.hoverCard.statsLoading, sid)
			}
			if err != nil {
				return
			}
			if a.sessionList.hoverCard.statsCache == nil {
				a.sessionList.hoverCard.statsCache = map[string]cachedSessionStats{}
			}
			a.sessionList.hoverCard.statsCache[sid] = cachedSessionStats{
				updatedAt: updatedAt,
				stats:     st,
				loaded:    true,
			}
		})
	}()
	if cached, ok := hc.statsCache[summary.ID]; ok && cached.loaded {
		return cached.stats, true
	}
	return session.Stats{}, false
}

// buildSidebarHoverCard 结算悬停计时并在 Overlay 中渲染会话悬停卡或项目悬停卡。
func (a *app) buildSidebarHoverCard(c *ui.Context, p palette, topInset float32) {
	hc := &a.sessionList.hoverCard
	if a.hasHoverCardBlocker() || (a.isWindowFocused != nil && !a.isWindowFocused()) {
		a.dismissSidebarHoverCard()
		return
	}
	now := c.Now()
	reduced := a.reduceMotion(c)

	if hc.seenThisFrame {
		if hc.shownKind == hc.hoverKind && hc.shownID == hc.hoverID {
			hc.leaving = false
			hc.leaveSince = time.Time{}
			hc.shownRect = hc.hoverRect
		} else if !hc.hoverSince.IsZero() {
			elapsed := now.Sub(hc.hoverSince)
			if elapsed >= hoverCardOpenDelay {
				hc.shownKind = hc.hoverKind
				hc.shownID = hc.hoverID
				hc.shownRect = hc.hoverRect
				hc.leaving = false
				hc.leaveSince = time.Time{}
				hc.measuredH = 0
			} else {
				c.After(hoverCardOpenDelay - elapsed)
			}
		}
	} else {
		hc.hoverKind = hoverCardNone
		hc.hoverID = ""
		hc.hoverSince = time.Time{}
		if hc.shownKind != hoverCardNone {
			if reduced {
				a.dismissSidebarHoverCard()
				return
			}
			if !hc.leaving {
				hc.leaving = true
				hc.leaveSince = now
			}
			elapsed := now.Sub(hc.leaveSince)
			if elapsed >= hoverCardLeaveDuration {
				a.dismissSidebarHoverCard()
				return
			}
			c.After(hoverCardLeaveDuration - elapsed)
		}
	}

	if hc.shownKind == hoverCardNone || hc.shownID == "" {
		return
	}

	switch hc.shownKind {
	case hoverCardSession:
		summary, ok := a.findSession(hc.shownID)
		if !ok {
			a.dismissSidebarHoverCard()
			return
		}
		a.buildSessionHoverCard(c, summary, hc.shownRect, hc.leaving, reduced, topInset, p)
	case hoverCardProject:
		proj, _ := a.findProject(hc.shownID)
		if proj == nil {
			a.dismissSidebarHoverCard()
			return
		}
		groups := a.sidebarGroups()
		count := len(groups.byProject[proj.ID])
		a.buildProjectHoverCard(c, *proj, count, hc.shownRect, hc.leaving, reduced, topInset, p)
	}
}

func (a *app) buildSessionHoverCard(
	c *ui.Context,
	summary session.Summary,
	anchor ui.Rect,
	leaving, reduced bool,
	topInset float32,
	p palette,
) {
	m := locales.In(c.Locale())
	now := c.Now()
	stats, loaded := a.ensureSessionCardStats(summary)
	title := summary.Title
	if title == "" {
		title = m.TrayNewSessionFallback()
	}
	location := cardFolderName(a.sessionCWD(summary.ID))
	if summary.Pinned {
		if proj, _ := a.findProject(summary.ProjectID); proj != nil && proj.Name != "" {
			location = proj.Name
		}
	}
	if location == "" {
		if proj, _ := a.findProject(summary.ProjectID); proj != nil {
			location = proj.Name
		}
	}

	costStr, priced := formatSessionCost(stats, a.allDisplayProviders(), m)
	fresh := sessionFreshTokens(stats)
	cacheRate := formatCardCacheRate(stats.Reply)
	turnsStr := "–"
	if loaded {
		turnsStr = m.SessionCardTurnsSteps(stats.Turns, stats.Steps)
	}

	winW, winH := c.Size()
	estH := a.sessionList.hoverCard.measuredH
	if estH <= 0 {
		estH = 224
	}
	x, y := computeHoverCardPosition(anchor, sessionCardWidth, estH, winW, winH, topInset)

	ui.Overlay(c, func() {
		card := ui.Column(c.Key("sidebar-session-card-"+summary.ID)).Absolute().Left(x).Top(y).Width(sessionCardWidth).
			Radius(p.rCard).Background(p.float).Border(1, p.lineFloat).Clip().IgnoreInput(true)
		p.core.ApplyPopoverShadow(card)
		p.motion(card, hoverCardEnterTransition())
		targetOpacity := float32(1)
		if leaving {
			targetOpacity = 0
		}
		alpha := animateToOrJump(card, "card-alpha", targetOpacity, ui.Animation{
			Duration: hoverCardLeaveDuration,
			Ease:     motion.EaseOutStrong,
		}, reduced)
		if alpha < 1 {
			card.Opacity(alpha)
		}
		if b := card.Bounds(); b.H > 0 {
			a.sessionList.hoverCard.measuredH = b.H
		}

		card.Children(func() {
			// 顶部：标题（最多 3 行）+ 时间
			ui.Row(c).FillWidth().Padding(10, 12, 8, 12).Gap(8).AlignItems(ui.Start).Children(func() {
				ui.Text(c, title).FontSize(14).LineHeight(1.35).TextColor(p.ink).MaxLines(3).Grow(1).MinWidth(0)
				if summary.UpdatedAt > 0 {
					ui.Text(c, formatCardWhen(time.UnixMilli(summary.UpdatedAt), now, m)).FontSize(12).TextColor(p.inkFaint).SingleLine().Shrink(0)
				}
			})
			// 位置：项目名或目录名
			if location != "" {
				ui.Row(c).FillWidth().Padding(0, 12, 8, 12).Gap(6).AlignItems(ui.Center).Children(func() {
					ui.Icon(c, iconFolderOpen).Size(12, 12).TextColor(p.inkFaint).Shrink(0)
					ui.Text(c, location).FontSize(13).TextColor(p.inkMuted).SingleLine().Grow(1).MinWidth(0)
				})
			}
			// 费用 + 总 token + 主会话缓存命中率
			ui.Row(c).FillWidth().Padding(6, 12, 2, 12).Gap(8).AlignItems(ui.End).Children(func() {
				if priced {
					ui.Text(c, costStr).FontSize(18).FontWeight(600).TextColor(p.ink).SingleLine().Shrink(0)
				} else {
					ui.Text(c, costStr).FontSize(14).TextColor(p.inkFaint).SingleLine().Shrink(0)
				}
				ui.Spacer(c)
				ui.Column(c).AlignItems(ui.End).Gap(2).Children(func() {
					ui.Row(c).Gap(3).AlignItems(ui.Center).Children(func() {
						ui.Text(c, formatCardTokens(fresh)).FontSize(12).FontWeight(500).TextColor(p.inkMuted).SingleLine()
						ui.Text(c, m.SessionCardTokens()).FontSize(12).TextColor(p.inkFaint).SingleLine()
					})
					ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
						ui.Text(c, m.SessionCardMainCache()).FontSize(12).TextColor(p.inkFaint).SingleLine()
						ui.Text(c, cacheRate).FontSize(12).FontWeight(500).TextColor(p.inkMuted).SingleLine()
					})
				})
			})
			// 三列网格：轮次、输入、输出；第二行：主会话 token
			ui.Column(c).FillWidth().Padding(8, 12).Gap(8).Children(func() {
				ui.Row(c).FillWidth().Gap(8).Children(func() {
					sessionCardStatCell(c, iconMessagesSquare, m.SessionCardTurns(), turnsStr, p)
					sessionCardStatCell(c, iconArrowDownToLine, m.SessionCardInput(), formatCardTokens(stats.Input+stats.CacheWrite), p)
					sessionCardStatCell(c, iconArrowUpFromLine, m.SessionCardOutput(), formatCardTokens(stats.Output), p)
				})
				ui.Row(c).FillWidth().Gap(8).Children(func() {
					sessionCardStatCell(c, iconMessageSquare, m.SessionCardPartMain(), formatCardTokensOrDash(fresh), p)
					ui.Box(c).Grow(1).MinWidth(0)
					ui.Box(c).Grow(1).MinWidth(0)
				})
			})
			// 底部：开始时间 · 读缓存
			foot := m.SessionCardReadCache(formatCardTokens(stats.CacheRead))
			if summary.CreatedAt > 0 {
				foot = fmt.Sprintf("%s · %s", m.SessionCardStarted(formatCardStarted(time.UnixMilli(summary.CreatedAt), now)), foot)
			}
			ui.Box(c).FillWidth().Padding(0, 12, 10, 12).Children(func() {
				ui.Text(c, foot).FontSize(12).TextColor(p.inkFaint).SingleLine()
			})
		})
	})
}

func sessionCardStatCell(c *ui.Context, icon *ui.SVG, label, value string, p palette) {
	ui.Column(c).Grow(1).MinWidth(0).AlignItems(ui.Center).Gap(2).Children(func() {
		ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, icon).Size(11, 11).TextColor(p.inkFaint).Shrink(0)
			ui.Text(c, label).FontSize(12).TextColor(p.inkFaint).SingleLine()
		})
		ui.Text(c, value).FontSize(13).TextColor(p.ink).SingleLine()
	})
}
