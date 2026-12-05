// sidebar_session_card.go 管理侧栏悬停卡的 420ms 延迟、后台统计加载缓存、安全定位与会话悬停详情卡渲染。
package sessions

import (
	"fmt"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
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
	return a.host.HasAnyOverlayOpen() || a.HasProjectDialog() || a.isSidebarDragging()
}

// beginSidebarHoverCardFrame 在每帧构建侧栏前检查滚动变化和阻断浮层，并重置本帧悬停标记。
func (a *view) beginSidebarHoverCardFrame() {
	hc := &a.SessionList.HoverCard
	hc.SeenThisFrame = false
	if a.SidebarScroll.Y != hc.LastScrollY || a.SidebarDrawerScroll.Y != hc.LastDrawerScrollY ||
		a.SidebarScroll.Scrolling() || a.SidebarDrawerScroll.Scrolling() {
		hc.LastScrollY = a.SidebarScroll.Y
		hc.LastDrawerScrollY = a.SidebarDrawerScroll.Y
		a.DismissSidebarHoverCard()
		return
	}
	if a.hasHoverCardBlocker() {
		a.DismissSidebarHoverCard()
	}
}

func (a *view) trackSidebarHoverCard(c *ui.Context, kind state.SidebarHoverCardKind, id string, rect ui.Rect) {
	if id == "" || rect.W <= 0 || rect.H <= 0 || a.hasHoverCardBlocker() {
		return
	}
	if a.Host.IsWindowFocused != nil && !a.Host.IsWindowFocused() {
		a.DismissSidebarHoverCard()
		return
	}
	hc := &a.SessionList.HoverCard
	hc.SeenThisFrame = true
	if hc.HoverKind != kind || hc.HoverID != id {
		hc.HoverKind = kind
		hc.HoverID = id
		hc.HoverRect = rect
		hc.HoverSince = c.Now()
		c.After(hoverCardOpenDelay)
		return
	}
	hc.HoverRect = rect
}

// buildSidebarHoverCard 结算悬停计时并在 Overlay 中渲染会话悬停卡或项目悬停卡。
func (a *view) buildSidebarHoverCard(c *ui.Context, p theme.Palette, topInset float32) {
	hc := &a.SessionList.HoverCard
	if a.hasHoverCardBlocker() || (a.Host.IsWindowFocused != nil && !a.Host.IsWindowFocused()) {
		a.DismissSidebarHoverCard()
		return
	}
	now := c.Now()
	reduced := a.ReduceMotion(c)

	if hc.SeenThisFrame {
		if hc.ShownKind == hc.HoverKind && hc.ShownID == hc.HoverID {
			hc.Leaving = false
			hc.LeaveSince = time.Time{}
			hc.ShownRect = hc.HoverRect
		} else if !hc.HoverSince.IsZero() {
			elapsed := now.Sub(hc.HoverSince)
			if elapsed >= hoverCardOpenDelay {
				hc.ShownKind = hc.HoverKind
				hc.ShownID = hc.HoverID
				hc.ShownRect = hc.HoverRect
				hc.Leaving = false
				hc.LeaveSince = time.Time{}
				hc.MeasuredH = 0
			} else {
				c.After(hoverCardOpenDelay - elapsed)
			}
		}
	} else {
		hc.HoverKind = state.HoverCardNone
		hc.HoverID = ""
		hc.HoverSince = time.Time{}
		if hc.ShownKind != state.HoverCardNone {
			if reduced {
				a.DismissSidebarHoverCard()
				return
			}
			if !hc.Leaving {
				hc.Leaving = true
				hc.LeaveSince = now
			}
			elapsed := now.Sub(hc.LeaveSince)
			if elapsed >= HoverCardLeaveDuration {
				a.DismissSidebarHoverCard()
				return
			}
			c.After(HoverCardLeaveDuration - elapsed)
		}
	}

	if hc.ShownKind == state.HoverCardNone || hc.ShownID == "" {
		return
	}

	switch hc.ShownKind {
	case state.HoverCardSession:
		summary, ok := a.FindSession(hc.ShownID)
		if !ok {
			a.DismissSidebarHoverCard()
			return
		}
		a.buildSessionHoverCard(c, summary, hc.ShownRect, hc.Leaving, reduced, topInset, p)
	case state.HoverCardProject:
		proj, _ := a.FindProject(hc.ShownID)
		if proj == nil {
			a.DismissSidebarHoverCard()
			return
		}
		groups := a.sidebarGroups()
		count := len(groups.ByProject[proj.ID])
		a.buildProjectHoverCard(c, *proj, count, hc.ShownRect, hc.Leaving, reduced, topInset, p)
	}
}

func (a *view) buildSessionHoverCard(
	c *ui.Context,
	summary session.Summary,
	anchor ui.Rect,
	leaving, reduced bool,
	topInset float32,
	p theme.Palette,
) {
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

	costStr, priced := FormatSessionSpendOrEstimate(stats, spend, hasSpend, a.host.AllDisplayProviders(), m)
	fresh := sessionFreshTokens(stats)
	cacheRate := FormatCardCacheRate(stats.Reply)
	turnsStr := "–"
	if loaded {
		turnsStr = m.SessionCardTurnsSteps(stats.Turns, stats.Steps)
	}

	winW, winH := c.Size()
	estH := a.SessionList.HoverCard.MeasuredH
	if estH <= 0 {
		estH = 224
	}
	x, y := computeHoverCardPosition(anchor, sessionCardWidth, estH, winW, winH, topInset)

	ui.Overlay(c, func() {
		card := ui.Column(c.Key("sidebar-session-card-"+summary.ID)).Absolute().Left(x).Top(y).Width(sessionCardWidth).
			Radius(p.RCard).Background(p.Float).Border(1, p.LineFloat).Clip().IgnoreInput(true)
		p.ApplyPopoverShadow(card)
		p.Motion(card, hoverCardEnterTransition())
		targetOpacity := float32(1)
		if leaving {
			targetOpacity = 0
		}
		alpha := anim.AnimateToOrJump(card, "card-alpha", targetOpacity, ui.Animation{
			Duration: HoverCardLeaveDuration,
			Ease:     motion.EaseOutStrong,
		}, reduced)
		if alpha < 1 {
			card.Opacity(alpha)
		}
		if b := card.Bounds(); b.H > 0 {
			a.SessionList.HoverCard.MeasuredH = b.H
		}

		card.Children(func() {
			// 顶部：标题（最多 3 行）+ 时间
			ui.Row(c).FillWidth().Padding(10, 12, 8, 12).Gap(8).AlignItems(ui.Start).Children(func() {
				ui.Text(c, title).FontSize(14).LineHeight(1.35).TextColor(p.Ink).MaxLines(3).Grow(1).MinWidth(0)
				if summary.UpdatedAt > 0 {
					ui.Text(c, formatCardWhen(time.UnixMilli(summary.UpdatedAt), now, m)).FontSize(12).TextColor(p.InkFaint).SingleLine().Shrink(0)
				}
			})
			// 位置：项目名或目录名
			if location != "" {
				ui.Row(c).FillWidth().Padding(0, 12, 8, 12).Gap(6).AlignItems(ui.Center).Children(func() {
					ui.Icon(c, icons.FolderOpen).Size(12, 12).TextColor(p.InkFaint).Shrink(0)
					ui.Text(c, location).FontSize(13).TextColor(p.InkMuted).SingleLine().Grow(1).MinWidth(0)
				})
			}
			// 费用 + 总 token + 主会话缓存命中率
			ui.Row(c).FillWidth().Padding(6, 12, 2, 12).Gap(8).AlignItems(ui.End).Children(func() {
				if priced {
					ui.Text(c, costStr).FontSize(18).FontWeight(600).TextColor(p.Ink).SingleLine().Shrink(0)
				} else {
					ui.Text(c, costStr).FontSize(14).TextColor(p.InkFaint).SingleLine().Shrink(0)
				}
				ui.Spacer(c)
				ui.Column(c).AlignItems(ui.End).Gap(2).Children(func() {
					ui.Row(c).Gap(3).AlignItems(ui.Center).Children(func() {
						ui.Text(c, FormatCardTokens(fresh)).FontSize(12).FontWeight(500).TextColor(p.InkMuted).SingleLine()
						ui.Text(c, m.SessionCardTokens()).FontSize(12).TextColor(p.InkFaint).SingleLine()
					})
					ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
						ui.Text(c, m.SessionCardMainCache()).FontSize(12).TextColor(p.InkFaint).SingleLine()
						ui.Text(c, cacheRate).FontSize(12).FontWeight(500).TextColor(p.InkMuted).SingleLine()
					})
				})
			})
			// 三列网格：第一行轮次/输入/输出；第二行起按主会话 + 各建有子会话的插件分格展示用量。
			pluginParts := a.sessionHoverPluginParts(summary)
			ui.Column(c).FillWidth().Padding(8, 12).Gap(8).Children(func() {
				ui.Row(c).FillWidth().Gap(8).Children(func() {
					sessionCardStatCell(c, icons.MessagesSquare, m.SessionCardTurns(), turnsStr, p)
					sessionCardStatCell(c, icons.ArrowDownToLine, m.SessionCardInput(), FormatCardTokens(stats.Input+stats.CacheWrite), p)
					sessionCardStatCell(c, icons.ArrowUpFromLine, m.SessionCardOutput(), FormatCardTokens(stats.Output), p)
				})
				cells := make([]sessionCardUsageCell, 0, 1+len(pluginParts))
				cells = append(cells, sessionCardUsageCell{
					icon:  icons.MessageSquare,
					label: m.SessionCardPartMain(),
					value: formatCardTokensOrDash(fresh),
				})
				for _, part := range pluginParts {
					label, ic := a.pluginDisplayMeta(part.Owner, m)
					cells = append(cells, sessionCardUsageCell{
						icon:  ic,
						label: label,
						value: formatCardTokensOrDash(part.Tokens),
					})
				}
				for start := 0; start < len(cells); start += 3 {
					end := min(start+3, len(cells))
					rowCells := cells[start:end]
					ui.Row(c).FillWidth().Gap(8).Children(func() {
						for _, cell := range rowCells {
							sessionCardStatCell(c, cell.icon, cell.label, cell.value, p)
						}
						for pad := len(rowCells); pad < 3; pad++ {
							ui.Box(c).Grow(1).MinWidth(0)
						}
					})
				}
			})
			// 底部：开始时间 · 读缓存
			foot := m.SessionCardReadCache(FormatCardTokens(stats.CacheRead))
			if summary.CreatedAt > 0 {
				foot = fmt.Sprintf("%s · %s", m.SessionCardStarted(formatCardStarted(time.UnixMilli(summary.CreatedAt), now)), foot)
			}
			ui.Box(c).FillWidth().Padding(0, 12, 10, 12).Children(func() {
				ui.Text(c, foot).FontSize(12).TextColor(p.InkFaint).SingleLine()
			})
		})
	})
}

func sessionCardStatCell(c *ui.Context, icon *ui.SVG, label, value string, p theme.Palette) {
	ui.Column(c).Grow(1).MinWidth(0).AlignItems(ui.Center).Gap(2).Children(func() {
		ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, icon).Size(11, 11).TextColor(p.InkFaint).Shrink(0)
			ui.Text(c, label).FontSize(12).TextColor(p.InkFaint).SingleLine()
		})
		ui.Text(c, value).FontSize(13).TextColor(p.Ink).SingleLine()
	})
}
