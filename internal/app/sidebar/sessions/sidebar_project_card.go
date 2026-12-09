// sidebar_project_card.go 渲染侧栏项目悬停详情卡（项目名、会话数与全部源文件夹路径，单卡保活淡出并响应式钳位）。
package sessions

import (
	"fmt"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace/project"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

const (
	projectCardMinWidth = float32(220)
	projectCardMaxWidth = float32(340)
)

func computeHoverCardPosition(anchor ui.Rect, cardW, cardH, winW, winH, topInset float32) (x, y float32) {
	right := anchor.X + anchor.W + HoverCardGap
	left := right
	if winW > 0 && right+cardW > winW-HoverCardGap {
		left = anchor.X - HoverCardGap - cardW
	}
	x = max(HoverCardGap, left)
	minTop := max(HoverCardGap, topInset+HoverCardGap)
	desired := max(minTop, anchor.Y-6)
	if winH > 0 && cardH > 0 {
		maxTop := max(minTop, winH-cardH-HoverCardGap)
		y = min(desired, maxTop)
	} else {
		y = desired
	}
	return x, y
}

func hoverCardEnterTransition() motion.Spec {
	return motion.Spec{
		Transition: ui.Transition{
			Animation: ui.Animation{Duration: motion.DurationSmall, Ease: motion.EaseOutStrong},
			Opacity:   true,
			Pose:      true,
		},
		Enter:    s.Of(s.X(-4), s.Opacity(0)),
		HasEnter: true,
	}
}

func uniqueProjectFolders(proj project.Project) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(proj.Folders)+1)
	add := func(dir string) {
		if dir == "" || seen[dir] {
			return
		}
		seen[dir] = true
		out = append(out, dir)
	}
	add(proj.Path)
	for _, f := range proj.Folders {
		add(f)
	}
	return out
}

// buildProjectHoverCard 渲染对齐旧版 ProjectCard.tsx 的项目悬停卡，单卡保活淡出、不挂嵌套 Tooltip。
func (a *view) buildProjectHoverCard(
	projectID string,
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

	projInit, _ := a.FindProject(projectID)
	if projInit == nil {
		return
	}
	folders := uniqueProjectFolders(*projInit)
	defaultH := float32(72 + len(folders)*20)

	ui.Overlay(func() {
		card := ui.Column().Key("sidebar-project-card-"+projectID).Style(
			s.Position(s.Absolute),
			s.Left(func() s.Length {
				_ = a.Signals.Watch(kit.DomainOverlays)
				ws, h := winSize.Get(), measuredH.Get()
				if h <= 0 {
					h = defaultH
				}
				x, _ := computeHoverCardPosition(a.SessionList.HoverCard.ShownRect, projectCardMaxWidth, h, ws.Width, ws.Height, topInset)
				return s.Px(x)
			}),
			s.Top(func() s.Length {
				_ = a.Signals.Watch(kit.DomainOverlays)
				ws, h := winSize.Get(), measuredH.Get()
				if h <= 0 {
					h = defaultH
				}
				_, y := computeHoverCardPosition(a.SessionList.HoverCard.ShownRect, projectCardMaxWidth, h, ws.Width, ws.Height, topInset)
				return s.Px(y)
			}),
			s.MinWidth(projectCardMinWidth), s.MaxWidth(projectCardMaxWidth),
			s.Padding(10, 12), s.BorderWidth(1), s.Overflow(s.Clip),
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
			ui.Text(func() string {
				_ = a.Signals.Watch(kit.DomainSidebar)
				if pr, _ := a.FindProject(projectID); pr != nil {
					return pr.Name
				}
				return projInit.Name
			}).Style(s.FontSize(14), s.TextColor(ink), s.SingleLine(true))
			ui.Row().Style(s.Margin(4, 0, 0, 0), s.Gap(6), s.Align(s.Center)).Children(func() {
				ui.Icon(icons.MessageSquare).Style(s.Width(12), s.Height(12), s.TextColor(inkFaint), s.NoShrink(true))
				ui.Text(func() string {
					_ = a.Signals.Watch(kit.DomainSidebar)
					groups := a.sidebarGroups()
					return locales.ProjectCardChats(len(groups.ByProject[projectID]))
				}).Style(s.FontSize(13), s.TextColor(inkMuted), s.SingleLine(true))
			})
			if len(folders) > 0 {
				ui.Column().Style(s.Width(s.Fill), s.Margin(8, 0, 0, 0), s.Gap(4)).Children(func() {
					for _, dir := range folders {
						ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Start)).Children(func() {
							ui.Box().Style(s.Padding(3, 0, 0, 0), s.NoShrink(true)).Children(func() {
								ui.Icon(icons.Folder).Style(s.Width(12), s.Height(12), s.TextColor(inkFaint))
							})
							ui.Text(dir).Style(s.FontSize(13), s.LineHeight(1.35), s.TextColor(inkMuted), s.Grow(1), s.MinWidth(0))
						})
					}
				})
			}
		})
	})
}

func (a *view) renderSessionHoverCardBody(
	summary session.Summary,
	now time.Time,
	m locales.Messages,
	ink, inkMuted, inkFaint func() s.Color,
) {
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

	ui.Row().Style(s.Width(s.Fill), s.Padding(10, 12, 8, 12), s.Gap(8), s.Align(s.Start)).Children(func() {
		ui.Text(title).Style(s.FontSize(14), s.LineHeight(1.35), s.TextColor(ink), s.MaxLines(3), s.Grow(1), s.MinWidth(0))
		if summary.UpdatedAt > 0 {
			ui.Text(formatCardWhen(time.UnixMilli(summary.UpdatedAt), now, m)).Style(s.FontSize(12), s.TextColor(inkFaint), s.SingleLine(true), s.NoShrink(true))
		}
	})
	if location != "" {
		ui.Row().Style(s.Width(s.Fill), s.Padding(0, 12, 8, 12), s.Gap(6), s.Align(s.Center)).Children(func() {
			ui.Icon(icons.FolderOpen).Style(s.Width(12), s.Height(12), s.TextColor(inkFaint), s.NoShrink(true))
			ui.Text(location).Style(s.FontSize(13), s.TextColor(inkMuted), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
		})
	}
	ui.Row().Style(s.Width(s.Fill), s.Padding(6, 12, 2, 12), s.Gap(8), s.Align(s.End)).Children(func() {
		if priced {
			ui.Text(costStr).Style(s.FontSize(18), s.FontWeight(theme.WeightSemibold), s.TextColor(ink), s.SingleLine(true), s.NoShrink(true))
		} else {
			ui.Text(costStr).Style(s.FontSize(14), s.TextColor(inkFaint), s.SingleLine(true), s.NoShrink(true))
		}
		ui.Spacer()
		ui.Column().Style(s.Align(s.End), s.Gap(2)).Children(func() {
			ui.Row().Style(s.Gap(3), s.Align(s.Center)).Children(func() {
				ui.Text(FormatCardTokens(fresh)).Style(s.FontSize(12), s.FontWeight(theme.WeightMedium), s.TextColor(inkMuted), s.SingleLine(true))
				ui.Text(m.SessionCardTokens()).Style(s.FontSize(12), s.TextColor(inkFaint), s.SingleLine(true))
			})
			ui.Row().Style(s.Gap(4), s.Align(s.Center)).Children(func() {
				ui.Text(m.SessionCardMainCache()).Style(s.FontSize(12), s.TextColor(inkFaint), s.SingleLine(true))
				ui.Text(cacheRate).Style(s.FontSize(12), s.FontWeight(theme.WeightMedium), s.TextColor(inkMuted), s.SingleLine(true))
			})
		})
	})
	pluginParts := a.sessionHoverPluginParts(summary)
	ui.Column().Style(s.Width(s.Fill), s.Padding(8, 12), s.Gap(8)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
			sessionCardStatCell(icons.MessagesSquare, m.SessionCardTurns(), turnsStr, ink, inkFaint)
			sessionCardStatCell(icons.ArrowDownToLine, m.SessionCardInput(), FormatCardTokens(stats.Input+stats.CacheWrite), ink, inkFaint)
			sessionCardStatCell(icons.ArrowUpFromLine, m.SessionCardOutput(), FormatCardTokens(stats.Output), ink, inkFaint)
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
					sessionCardStatCell(cell.icon, cell.label, cell.value, ink, inkFaint)
				}
				for pad := len(rowCells); pad < 3; pad++ {
					ui.Box().Style(s.Grow(1), s.MinWidth(0))
				}
			})
		}
	})
	foot := m.SessionCardReadCache(FormatCardTokens(stats.CacheRead))
	if summary.CreatedAt > 0 {
		foot = fmt.Sprintf("%s · %s", m.SessionCardStarted(formatCardStarted(time.UnixMilli(summary.CreatedAt), now)), foot)
	}
	ui.Box().Style(s.Width(s.Fill), s.Padding(0, 12, 10, 12)).Children(func() {
		ui.Text(foot).Style(s.FontSize(12), s.TextColor(inkFaint), s.SingleLine(true))
	})
}

func sessionCardStatCell(icon *ui.SVG, label, value string, ink, inkFaint func() s.Color) {
	ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(2)).Children(func() {
		ui.Row().Style(s.Gap(4), s.Align(s.Center)).Children(func() {
			ui.Icon(icon).Style(s.Width(11), s.Height(11), s.TextColor(inkFaint), s.NoShrink(true))
			ui.Text(label).Style(s.FontSize(12), s.TextColor(inkFaint), s.SingleLine(true))
		})
		ui.Text(value).Style(s.FontSize(13), s.TextColor(ink), s.SingleLine(true))
	})
}

func (a *view) buildGroupActivityMark(
	r ui.Reader[theme.Palette],
	mark GroupActivityMark,
	activeCount int,
	spinnerHeight float32,
	noShrink bool,
	reduced bool,
) bool {
	switch mark {
	case GroupMarkApproval:
		tip := func() string { return locales.SidebarGroupApproval(activeCount) }
		warnCol := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Warning })
		a.groupActivityDotLive(tip, warnCol)
		return true
	case GroupMarkRunning:
		tip := func() string { return locales.SidebarGroupRunning(activeCount) }
		attrs := []s.Attr{s.Width(14), s.Height(spinnerHeight), s.Justify(s.Center), s.Align(s.Center)}
		if noShrink {
			attrs = append(attrs, s.NoShrink(true))
		}
		accentCol := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Accent })
		ui.Box().Style(attrs...).Label(tip).Tooltip(tip).Children(func() {
			anim.DrawActionSpinner(14, accentCol, reduced || r.Peek().Reduced)
		})
		return true
	case groupMarkFailed:
		dangerCol := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Danger })
		a.groupActivityDotLive(locales.SidebarStatusFailedUnread, dangerCol)
		return true
	case groupMarkDone:
		okCol := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ok })
		a.groupActivityDotLive(locales.SidebarStatusDoneUnread, okCol)
		return true
	default:
		return false
	}
}

func (a *view) buildGroupActivity(sessions []session.Summary, count int, countColor s.Color) {
	r := theme.Reader()
	mark, activeCount := a.groupActivityOf(sessions)
	if a.buildGroupActivityMark(r, mark, activeCount, 14, false, a.ReduceMotion()) {
		return
	}
	if count > 0 {
		col := countColor
		initInkFaint := r.Peek().InkFaint
		ui.Text(fmt.Sprintf("%d", count)).Style(s.FontSize(12), s.TextColor(func() s.Color {
			cur := r.Get()
			if col == (s.Color{}) || col == initInkFaint {
				return cur.InkFaint
			}
			return col
		}), s.SingleLine(true))
	}
}

func (a *view) groupActivityDotLive(tip func() string, col func() s.Color) {
	ui.Box().Style(s.Width(14), s.Height(14), s.Justify(s.Center), s.Align(s.Center)).Label(tip).Tooltip(tip).Children(func() {
		ui.Box().Style(s.Width(7), s.Height(7), s.Radius(3.5), s.NoShrink(true), s.Background(col))
	})
}
