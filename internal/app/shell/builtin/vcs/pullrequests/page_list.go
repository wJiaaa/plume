// page_list.go 渲染拉取请求左侧列表栏：账号筛选、关键字搜索、三分组折叠、未读点与更新行短暂高亮。
package pullrequests

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/vcs/pullrequests"
	"plume/internal/plugin/builtin/vcs/pullrequests/forge"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (p *Plugin) buildListPane(
	c *ui.Context,
	pal theme.Palette,
	m locales.Messages,
	accounts []domain.AccountView,
	snap domain.Snapshot,
	grouped domain.GroupedPRs,
	selectedKey string,
	fixedW float32,
	fullWidth bool,
) {
	reduced := pal.Reduced || (p.app != nil && p.app.ReduceMotion(c))
	p.uiMu.Lock()
	refreshing := p.refreshing
	filterAcct := p.filterAccount
	acctOpen := p.acctMenuOpen
	p.uiMu.Unlock()

	col := ui.Column(c.Key("pr-list-pane")).FillHeight().MinHeight(0).Background(pal.Sidebar)
	if fullWidth || fixedW <= 0 {
		col.Grow(1).MinWidth(0)
	} else {
		col.Width(fixedW).Shrink(0).BorderWidth(0, 1, 0, 0).BorderColor(pal.LineSoft)
	}

	col.Children(func() {
		// 1. 列表顶栏：标题 + 刷新 + 代码托管设置入口
		ui.Row(c.Key("pr-list-hdr")).Shrink(0).FillWidth().Height(44).
			Padding(0, theme.Space10, 0, theme.Space12).Gap(theme.Space6).
			AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(pal.LineSoft).Children(func() {
			ui.Icon(c, icons.GitPullRequestArrow).Size(15, 15).TextColor(pal.InkMuted).Shrink(0)
			ui.Text(c, m.PrPageTitle()).FontSize(theme.FontControl).FontWeight(theme.WeightSemibold).
				TextColor(pal.Ink).SingleLine().Grow(1).MinWidth(0)
			tip := m.PrRefresh()
			if refreshing {
				tip = m.PrRefreshing()
			}
			action.IconButton(c, pal, action.IconSpec{
				Key:        "pr-refresh-btn",
				Icon:       icons.RefreshCw,
				Label:      tip,
				Tooltip:    tip,
				Size:       26,
				IconSize:   14,
				Radius:     pal.RBtn,
				Disabled:   refreshing,
				ShrinkZero: true,
				OnClick: func() {
					p.triggerRefreshAsync(true)
					c.Invalidate()
				},
			})
			action.IconButton(c, pal, action.IconSpec{
				Key:        "pr-settings-btn",
				Icon:       icons.Settings2,
				Label:      m.SettingsNavHosting(),
				Tooltip:    m.SettingsNavHosting(),
				Size:       26,
				IconSize:   14,
				Radius:     pal.RBtn,
				ShrinkZero: true,
				OnClick: func() {
					p.openHostingSettings(c)
				},
			})
		})

		// 2. 筛选区：账号下拉 + 关键字搜索（支持标题、仓库、分支、#编号）
		ui.Column(c.Key("pr-list-filters")).Shrink(0).FillWidth().
			Padding(theme.Space8, theme.Space10).Gap(theme.Space6).
			BorderWidth(0, 0, 1, 0).BorderColor(pal.LineSoft).Children(func() {
			form.Select(c, pal, form.SelectSpec{
				Key:       "pr-account-select",
				Label:     m.PrAllAccounts(),
				Value:     p.selectedAccountLabel(m, accounts, filterAcct),
				FillWidth: true,
				Height:    28,
				Open:      acctOpen,
				Anchor:    &p.acctMenuAnchor,
				OnClick: func() {
					p.uiMu.Lock()
					p.acctMenuOpen = !p.acctMenuOpen
					p.uiMu.Unlock()
					c.Invalidate()
				},
			})
			form.TextField(c, pal, form.TextFieldSpec{
				BoxKey:      "pr-search-box",
				InputKey:    "pr-search-input",
				ClearKey:    "pr-search-clear",
				Value:       &p.filterQuery,
				Label:       m.PrSearchPlaceholder(),
				Placeholder: m.PrSearchPlaceholder(),
				PrefixIcon:  icons.Search,
				Height:      28,
				FontSize:    theme.FontCaption,
				CardBg:      true,
				Clearable:   true,
				Handle:      &p.searchHandle,
				OnClear: func() {
					p.filterQuery = ""
					c.Invalidate()
				},
			})
		})

		// 3. 局部账号拉取失败提醒（不阻塞其他正常账号结果）
		if len(snap.AccountErrors) > 0 {
			var firstErr string
			for _, msg := range snap.AccountErrors {
				firstErr = msg
				break
			}
			ui.Box(c.Key("pr-acct-err-wrap")).Shrink(0).FillWidth().Padding(theme.Space6, theme.Space10, 0, theme.Space10).Children(func() {
				feedback.Banner(c, pal, feedback.BannerSpec{
					Key:   "pr-acct-err-banner",
					Tone:  feedback.BannerWarning,
					Icon:  icons.TriangleAlert,
					Title: firstErr,
				})
			})
		}

		// 4. 空筛选结果或三分组滚动列表（必须使用 layout.NativeScroll）
		if grouped.Total() == 0 {
			feedback.EmptyState(c, pal, feedback.EmptySpec{
				Key:      "pr-empty-filtered",
				Icon:     icons.GitPullRequestArrow,
				Title:    m.PrEmptyListTitle(),
				Subtitle: m.PrEmptyListSub(),
			})
			return
		}

		layout.NativeScroll(c, pal, "pr-list-scroll", &p.listScroll, layout.NativeScrollOptions{
			Reduced:     reduced,
			TopInset:    4,
			BottomInset: 8,
		}, func() {
			ui.Column(c.Key("pr-list-groups")).FillWidth().Padding(theme.Space6, theme.Space6, theme.Space16, theme.Space6).
				Gap(theme.Space8).Children(func() {
				p.buildPRGroupSection(c, pal, m, forge.GroupWaitingReview, m.PrGroupWaitingReview(), grouped.WaitingReview, selectedKey, true, reduced)
				p.buildPRGroupSection(c, pal, m, forge.GroupAuthored, m.PrGroupAuthored(), grouped.Authored, selectedKey, false, reduced)
				p.buildPRGroupSection(c, pal, m, forge.GroupReviewed, m.PrGroupReviewed(), grouped.Reviewed, selectedKey, false, reduced)
			})
		})
	})
}

func (p *Plugin) buildPRGroupSection(
	c *ui.Context,
	pal theme.Palette,
	_ locales.Messages,
	group forge.PRGroup,
	title string,
	items []forge.PRSummary,
	selectedKey string,
	showUnreadDot bool,
	reduced bool,
) {
	if len(items) == 0 {
		return
	}
	p.uiMu.Lock()
	collapsed := p.groupCollapsed[group]
	p.uiMu.Unlock()

	ui.Column(c.Key("pr-grp-" + string(group))).FillWidth().Gap(theme.Space2).Children(func() {
		head := ui.ButtonBase(c.Key("pr-grp-hd-"+string(group))).FillWidth().Height(26).
			Padding(0, theme.Space6).Radius(pal.RSM).Cursor(ui.CursorPointer).
			Expanded(!collapsed).Label(title)
		bg := ui.Transparent
		if head.Hovered() {
			bg = pal.CardHover
		}
		pal.Hover(head.Background(bg))
		head.Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
				chev := icons.ChevronDown
				if collapsed {
					chev = icons.Chevron
				}
				ui.Icon(c, chev).Size(11, 11).TextColor(pal.InkFaint).Shrink(0)
				if showUnreadDot {
					feedback.StatusDot(c, 6, pal.Accent, false)
				}
				ui.Text(c, title).FontSize(theme.FontLabel).FontWeight(theme.WeightMedium).
					TextColor(pal.InkMuted).SingleLine().Grow(1).MinWidth(0)
				ui.Text(c, fmt.Sprintf("%d", len(items))).FontSize(11).FontFeatures("tnum").
					TextColor(pal.InkFaint).SingleLine().Shrink(0)
			})
		})
		head.OnClick(func() {
			p.uiMu.Lock()
			p.groupCollapsed[group] = !p.groupCollapsed[group]
			p.uiMu.Unlock()
			c.Invalidate()
		})

		display.CollapsibleBlock(c, "pr-grp-body-"+string(group), !collapsed, reduced, func() {
			ui.Column(c).FillWidth().Gap(theme.Space2).Children(func() {
				for _, item := range items {
					p.buildPRListRow(c, pal, group, item, item.Key() == selectedKey, showUnreadDot)
				}
			})
		})
	})
}

func (p *Plugin) buildPRListRow(
	c *ui.Context,
	pal theme.Palette,
	group forge.PRGroup,
	item forge.PRSummary,
	selected bool,
	unreadDot bool,
) {
	key := item.Key()
	now := p.now()
	p.uiMu.Lock()
	exp, hasHL := p.highlightUntil[key]
	if hasHL && !now.Before(exp) {
		delete(p.highlightUntil, key)
		hasHL = false
	}
	p.uiMu.Unlock()

	if hasHL {
		c.After(exp.Sub(now))
	}

	rowKey := fmt.Sprintf("pr-row-%s-%s", group, key)
	btn := ui.ButtonBase(c.Key(rowKey)).FillWidth().Padding(theme.Space8, theme.Space8).
		Radius(pal.RBtn).Cursor(ui.CursorPointer).
		Label(fmt.Sprintf("%s #%d %s", item.RepoFullName, item.Number, item.Title))

	bg := ui.Transparent
	borderCol := ui.Transparent
	if selected {
		bg = pal.Card
		borderCol = pal.LineSoft
	} else if hasHL {
		// 更新行短暂高亮：基于连续 p.DarkMix 混合强调色，绝不使用 p.Dark 布尔硬切。
		alpha := float32(0.10 + 0.06*pal.DarkMix)
		bg = pal.Accent.Alpha(alpha)
		borderCol = pal.Accent.Alpha(0.28)
	} else if btn.Hovered() {
		bg = pal.CardHover
	}
	pal.Hover(btn.Background(bg).Border(1, borderCol))

	btn.Children(func() {
		ui.Column(c).FillWidth().Gap(theme.Space4).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
				if unreadDot {
					feedback.StatusDot(c, 5, pal.Accent, false)
				}
				ui.Text(c, item.Title).FontSize(theme.FontSmall).FontWeight(theme.WeightMedium).
					TextColor(pal.Ink).SingleLine().Grow(1).MinWidth(0)
				if item.Checks != forge.CheckNone {
					feedback.StatusDot(c, 6, checkStateColor(pal, item.Checks), false)
				}
			})
			meta := fmt.Sprintf("%s #%d", item.RepoFullName, item.Number)
			if strings.TrimSpace(item.Author) != "" {
				meta += " · @" + item.Author
			}
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
				ui.Text(c, meta).FontSize(11.5).FontFeatures("tnum").TextColor(pal.InkMuted).
					SingleLine().Grow(1).MinWidth(0)
				if item.HeadBranch != "" {
					ui.Text(c, item.HeadBranch).Font("monospace").FontSize(11).TextColor(pal.InkFaint).
						SingleLine().Shrink(1).MinWidth(0)
				}
			})
		})
	})

	prCopy := item
	btn.OnClick(func() {
		p.selectPR(c, prCopy, true)
	})
}
