// page_list.go 实现 plume.pull-requests 的 RailPageSidebarContributor：以与 Plume 左侧主侧边栏及 SSH 主机同源的
// 极简无框风格渲染顶部刷新/设置胶囊、轻量融底搜索框、三态筛选条、多账号切换与吸顶可折叠 PR 分组列表。
package pullrequests

import (
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/anim"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/vcs/pullrequests"
	"plume/internal/plugin/builtin/vcs/pullrequests/forge"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// HasRailPageSidebar 报告 plume.pull-requests 为其独立页提供自定义左侧主侧边栏。
func (p *Plugin) HasRailPageSidebar(pageID string) bool {
	return p.enabled.Load() && pageID == domain.RailPageID
}

// BuildRailPageSidebar 在宿主左侧主侧栏主体区（顶部导航胶囊栏下方、底部系统栏上方）渲染同风格拉取请求列表。
func (p *Plugin) BuildRailPageSidebar(c *ui.Context, pal theme.Palette, m locales.Messages, req stateplugins.PageSidebarReq) {
	if c == nil || !p.enabled.Load() || req.PageID != domain.RailPageID {
		return
	}
	svc := p.Service()
	if svc == nil {
		return
	}
	kp := req.KeyPrefix
	reduced := req.ReducedMotion || pal.Reduced || (p.app != nil && p.app.ReduceMotion(c))
	scroll := &p.listScroll
	if kp != "" {
		scroll = &p.drawerScroll
	}
	accounts := svc.Store().List()
	snap := svc.Snapshot()
	signedOut := len(accounts) == 0
	var enabledAccounts []domain.AccountView
	for _, a := range accounts {
		if a.Enabled {
			enabledAccounts = append(enabledAccounts, a)
		}
	}
	grouped := domain.FilterAndGroup(snap.Items, domain.FilterOptions{AccountID: p.filterAccount, Query: p.filterQuery})
	visibleGrouped := filterGroupedByTab(grouped, p.listFilter)

	// 1. 顶部固定区：padTop=0 与默认侧栏「新对话」及 SSH「新建主机」保持 0px 垂直像素对齐，左右 10px 同轴。
	ui.Column(c.Key(kp+"pr-sidebar-top")).FillWidth().Shrink(0).Padding(0, 10, 4, 10).Gap(6).Children(func() {
		if signedOut {
			p.buildAddAccountCapsule(c, pal, m, kp, reduced)
			return
		}
		p.buildSidebarTopActionRow(c, pal, m, kp, reduced)
		p.buildSidebarSearchBox(c, pal, m, kp)
		p.buildSidebarFilterBar(c, pal, m, kp, reduced)
		if len(enabledAccounts) > 1 {
			p.buildSidebarAccountPills(c, pal, m, kp, enabledAccounts, snap.AccountErrors, reduced)
		}
	})

	// 2. 中部可滚动区：复用主侧栏与 SSH 同款吸顶毛玻璃底板、可折叠分组与悬停操作浮现动效。
	var scrollTopY float32
	applyStickyBg := func(el ui.Element) {
		if !req.VibrantOuter {
			el.Background(req.StickyBg)
			return
		}
		pinned := scroll != nil && scroll.Y > 1 && el.Bounds().H > 0 && el.Bounds().Y <= scrollTopY+14
		target := float32(0)
		if pinned {
			target = 1
		}
		if alpha := anim.AnimateToOrJump(el, "pr-sticky-pin-bg", target, anim.HoverFadeAnimation(), reduced); alpha > 0.005 {
			el.Radius(pal.RBtn).Background(pal.WindowBg.Alpha(theme.Lerp(0.84, 0.86, pal.DarkMix) * alpha))
		}
	}
	anim.NativeScroll(c, pal, kp+"pr-list-scroll", scroll, anim.NativeScrollOptions{
		Reduced: reduced, TopInset: 4, BottomInset: 4,
		OnScrollElement: func(sc ui.Element) { scrollTopY = sc.Bounds().Y },
	}, func() {
		ui.Column(c.Key(kp+"pr-list-body")).FillWidth().Padding(6, 10, 8, 10).Children(func() {
			if signedOut {
				ui.Column(c.Key(kp+"pr-sidebar-signed-out")).FillWidth().Padding(24, 8).Gap(6).AlignItems(ui.Center).Children(func() {
					ui.Text(c, m.PrEmptyNoAccountsTitle()).FontSize(13).LineHeight(1.5).TextColor(pal.InkFaint).TextAlign(ui.Center)
					ui.Text(c, m.PrHostsSupported()).FontSize(11.5).LineHeight(1.45).TextColor(pal.InkFaint).TextAlign(ui.Center)
				})
				return
			}
			for _, msg := range snap.AccountErrors {
				ui.Box(c.Key(kp+"pr-acct-err-notice")).FillWidth().Margin(0, 0, 8, 0).
					Padding(6, 10).Radius(pal.RBtn).Border(1, pal.Line).Children(func() {
					ui.Text(c, msg).FontSize(11.5).TextColor(pal.Danger).LineHeight(1.45)
				})
				break
			}
			if visibleGrouped.Total() == 0 {
				ui.Column(c.Key(kp+"pr-sidebar-empty")).FillWidth().Padding(24, 8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, m.PrEmptyListTitle()).FontSize(13).LineHeight(1.625).TextColor(pal.InkFaint).TextAlign(ui.Center)
				})
				return
			}
			firstSection := true
			emit := func(group forge.PRGroup, title string, items []forge.PRSummary, emphasize bool) {
				if len(items) == 0 {
					return
				}
				p.buildPRGroupSection(c, pal, m, kp, group, title, items, p.selectedKey, emphasize, firstSection, applyStickyBg, reduced)
				firstSection = false
			}
			emit(forge.GroupWaitingReview, m.PrGroupWaitingReview(), visibleGrouped.WaitingReview, true)
			emit(forge.GroupAuthored, m.PrGroupAuthored(), visibleGrouped.Authored, false)
			emit(forge.GroupReviewed, m.PrGroupReviewed(), visibleGrouped.Reviewed, false)
		})
	})
}

func sidebarCapsuleBg(pal theme.Palette, disabled, hovered, pressed bool) ui.Color {
	switch {
	case disabled:
		return pal.Ink.Alpha(theme.Lerp(0.045, 0.06, pal.DarkMix))
	case pressed:
		return pal.Elevated
	case hovered:
		return pal.Ink.Alpha(theme.Lerp(0.08, 0.11, pal.DarkMix))
	default:
		return pal.Ink.Alpha(theme.Lerp(0.045, 0.06, pal.DarkMix))
	}
}

func (p *Plugin) buildAddAccountCapsule(c *ui.Context, pal theme.Palette, m locales.Messages, kp string, reduced bool) {
	row := ui.ButtonBase(c.Key(kp+"pr-add-account-btn")).FillWidth().Height(32).Padding(0, 10).Radius(pal.RBtn).
		Cursor(ui.CursorPointer).Label(m.PrEmptyAddAccount())
	pal.Hover(row.Background(sidebarCapsuleBg(pal, false, row.Hovered(), row.Pressed())).TextColor(pal.Ink))
	theme.ApplyPressMotion(row, row.Pressed(), reduced)
	row.Children(func() {
		ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
			kit.AnimatedIcon(c, kp+"pr-add-account-ic", icons.UserPlus, 15, pal.Ink, row.Hovered(), reduced)
			ui.Text(c, m.PrEmptyAddAccount()).FontSize(13.5).FontWeight(theme.WeightMedium).TextColor(pal.Ink).SingleLine()
		})
	})
	row.OnClick(func() { p.openHostingSettings(c) })
}

func (p *Plugin) buildSidebarTopActionRow(c *ui.Context, pal theme.Palette, m locales.Messages, kp string, reduced bool) {
	refreshing := p.refreshing.Load()
	refreshLabel := m.PrRefresh()
	if refreshing {
		refreshLabel = m.PrRefreshing()
	}
	ui.Row(c.Key(kp + "pr-sidebar-top-row")).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
		refBtn := ui.ButtonBase(c.Key(kp+"pr-refresh-btn")).Grow(1).MinWidth(0).Height(32).Padding(0, 10).Radius(pal.RBtn).
			Cursor(ui.CursorPointer).Disabled(refreshing).Label(refreshLabel)
		fg := pal.Ink
		if refreshing {
			fg = pal.InkMuted
		}
		pal.Hover(refBtn.Background(sidebarCapsuleBg(pal, refreshing, refBtn.Hovered(), refBtn.Pressed())).TextColor(fg))
		theme.ApplyPressMotion(refBtn, refBtn.Pressed() && !refreshing, reduced)
		refBtn.Children(func() {
			ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
				kit.AnimatedIcon(c, kp+"pr-refresh-ic", icons.RefreshCw, 14.5, fg, refBtn.Hovered() && !refreshing, reduced)
				ui.Text(c, refreshLabel).FontSize(13.5).FontWeight(theme.WeightMedium).TextColor(fg).SingleLine().MinWidth(0)
			})
		})
		refBtn.OnClick(func() {
			p.triggerRefreshAsync(true)
			c.Invalidate()
		})

		setBtn := ui.ButtonBase(c.Key(kp+"pr-settings-btn")).Size(32, 32).Radius(pal.RBtn).Center().Shrink(0).
			Cursor(ui.CursorPointer).Label(m.SettingsNavHosting())
		theme.AttachTooltip(c, setBtn, m.SettingsNavHosting(), theme.TooltipBottom)
		sfg := pal.Icon
		if setBtn.Hovered() || setBtn.Pressed() {
			sfg = pal.Ink
		}
		pal.Hover(setBtn.Background(sidebarCapsuleBg(pal, false, setBtn.Hovered(), setBtn.Pressed())))
		theme.ApplyPressMotion(setBtn, setBtn.Pressed(), reduced)
		setBtn.Children(func() {
			kit.AnimatedIcon(c, kp+"pr-settings-ic", icons.Settings2, 14.5, sfg, setBtn.Hovered(), reduced)
		})
		setBtn.OnClick(func() { p.openHostingSettings(c) })
	})
}

func (p *Plugin) buildSidebarSearchBox(c *ui.Context, pal theme.Palette, m locales.Messages, kp string) {
	box := ui.Row(c.Key(kp+"pr-search-box")).FillWidth().Height(30).Padding(0, 8).Gap(6).
		Radius(pal.RBtn).AlignItems(ui.Center)
	bg := pal.Ink.Alpha(theme.Lerp(0.035, 0.08, pal.DarkMix))
	if p.searchHandle.Focused(c) {
		bg = pal.Ink.Alpha(theme.Lerp(0.06, 0.12, pal.DarkMix))
		box.Border(1, pal.Accent.Alpha(theme.Lerp(0.45, 0.55, pal.DarkMix)))
	} else if box.Hovered() {
		bg = pal.Ink.Alpha(theme.Lerp(0.05, 0.105, pal.DarkMix))
	}
	pal.Hover(box.Background(bg))
	box.Children(func() {
		ui.Icon(c, icons.Search).Size(13.5, 13.5).TextColor(pal.InkFaint).Shrink(0)
		in := ui.TextInputBase(c.Key(kp+"pr-search-input"), &p.filterQuery).
			Label(m.PrSearchPlaceholder()).Placeholder(m.PrSearchPlaceholder()).PlaceholderColor(pal.InkFaint).
			FontSize(12.5).TextColor(pal.Ink).Grow(1).MinWidth(0).
			ContextMenu(func(menu *ui.Menu) { menu.EditItems() })
		if kp == "" {
			in.Bind(&p.searchHandle)
		}
		if in.Shortcut(0, ui.KeyEscape) && p.filterQuery != "" {
			p.filterQuery = ""
			c.Invalidate()
		}
		if p.filterQuery != "" {
			kit.SidebarSmallIconButton(c, kp+"pr-search-clear", m.CommonCancel(), m.CommonCancel(), icons.Close, false, pal, func() {
				p.filterQuery = ""
				c.Invalidate()
			}, nil)
		}
	})
}

func (p *Plugin) buildSidebarFilterBar(c *ui.Context, pal theme.Palette, m locales.Messages, kp string, reduced bool) {
	cur := p.listFilter
	if cur == "" {
		cur = "all"
	}
	items := []struct{ id, label string }{
		{"all", m.PrFilterAll()},
		{"reviewing", m.PrFilterReviewing()},
		{"authored", m.PrGroupAuthored()},
	}
	ui.Row(c.Key(kp + "pr-filter-bar")).FillWidth().Gap(4).AlignItems(ui.Center).Children(func() {
		for _, it := range items {
			f, active := it, cur == it.id
			btn := ui.ButtonBase(c.Key(kp+"pr-filter-"+f.id)).Grow(1).MinWidth(0).Height(28).
				Padding(0, 6).Radius(pal.RBtn).Center().Cursor(ui.CursorPointer).Label(f.label)
			bg, fg, weight := pal.Ink.Alpha(theme.Lerp(0.025, 0.065, pal.DarkMix)), pal.InkMuted, theme.WeightRegular
			switch {
			case btn.Pressed():
				bg, fg = pal.Elevated, pal.Ink
			case active:
				bg, fg, weight = pal.Ink.Alpha(theme.Lerp(0.08, 0.13, pal.DarkMix)), pal.Ink, theme.WeightMedium
			case btn.Hovered():
				bg, fg = pal.CardHover, pal.Ink
			}
			pal.Hover(btn.Background(bg).TextColor(fg))
			theme.ApplyPressMotion(btn, btn.Pressed(), reduced)
			btn.Children(func() {
				ui.Text(c, f.label).FontSize(12).FontWeight(weight).TextColor(fg).SingleLine().MinWidth(0)
			})
			btn.OnClick(func() {
				p.listFilter = f.id
				c.Invalidate()
			})
		}
	})
}

func (p *Plugin) buildSidebarAccountPills(
	c *ui.Context, pal theme.Palette, m locales.Messages, kp string,
	accounts []domain.AccountView, acctErrs map[string]string, reduced bool,
) {
	ui.Row(c.Key(kp + "pr-acct-tabs")).FillWidth().Gap(4).AlignItems(ui.Center).Wrap().Children(func() {
		emitPill := func(key, label string, active bool, maxW float32, onClick func(), inner func(fg ui.Color)) {
			btn := ui.ButtonBase(c.Key(key)).Height(24).Padding(0, 7).Radius(pal.RBtn).Cursor(ui.CursorPointer).Shrink(0).Label(label)
			if maxW > 0 {
				btn.MaxWidth(maxW)
			}
			bg, fg := ui.Transparent, pal.InkMuted
			if active {
				bg, fg = pal.Ink.Alpha(theme.Lerp(0.07, 0.12, pal.DarkMix)), pal.Ink
			} else if btn.Hovered() {
				bg, fg = pal.CardHover, pal.Ink
			}
			pal.Hover(btn.Background(bg))
			theme.ApplyPressMotion(btn, btn.Pressed(), reduced)
			btn.Children(func() { inner(fg) })
			btn.OnClick(onClick)
		}
		emitPill(kp+"pr-acct-tab-all", m.PrFilterAll(), p.filterAccount == "", 0, func() {
			p.filterAccount = ""
			c.Invalidate()
		}, func(fg ui.Color) {
			ui.Text(c, m.PrFilterAll()).FontSize(11.5).TextColor(fg).SingleLine()
		})
		for _, acct := range accounts {
			a := acct
			emitPill(kp+"pr-acct-tab-"+a.ID, a.DisplayTitle(), p.filterAccount == a.ID, 132, func() {
				p.filterAccount = a.ID
				c.Invalidate()
			}, func(fg ui.Color) {
				ui.Row(c).AlignItems(ui.Center).Gap(5).MinWidth(0).Children(func() {
					p.buildAvatar(c, pal, a.Username, a.AvatarURL, a.BaseURL, 13)
					ui.Text(c, a.DisplayTitle()).FontSize(11.5).TextColor(fg).SingleLine().Shrink(1).MinWidth(0)
					if acctErrs[a.ID] != "" {
						ui.Box(c).Size(5, 5).Radius(2.5).Background(pal.Danger).Shrink(0)
					}
				})
			})
		}
	})
}

func (p *Plugin) buildPRGroupSection(
	c *ui.Context, pal theme.Palette, m locales.Messages, kp string,
	group forge.PRGroup, title string, items []forge.PRSummary,
	selectedKey string, emphasize, isFirst bool, applyStickyBg func(ui.Element), reduced bool,
) {
	searching := strings.TrimSpace(p.filterQuery) != ""
	open := searching || !p.groupCollapsed[group]
	wrap := ui.Column(c.Key(kp + "pr-sec-wrap-" + string(group))).FillWidth()
	if !isFirst {
		wrap.Padding(14, 0, 0, 0)
	}
	wrap.Children(func() {
		secKey := kp + "pr-grp-hd-" + string(group)
		hdrBox := ui.Box(c.Key("box-" + secKey)).FillWidth().Sticky().Top(0).ZIndex(20)
		if applyStickyBg != nil {
			applyStickyBg(hdrBox)
		}
		hovered := hdrBox.Hovered()
		fg := pal.InkFaint
		if hovered {
			fg = pal.InkMuted
		}
		hdrBox.Children(func() {
			hdr := ui.ButtonBase(c.Key(secKey)).FillWidth().Height(28).Padding(0, 8).Radius(pal.RBtn).
				Cursor(ui.CursorPointer).Expanded(open).Label(title)
			hdr.Children(func() {
				ui.Row(c).FillWidth().Gap(4).AlignItems(ui.Center).Children(func() {
					ui.Text(c, title).FontSize(13).FontWeight(500).TextColor(fg).SingleLine().MinWidth(0)
					if !searching {
						anim.RotatingChevronReveal(c, open, hovered, 12, fg, reduced)
					}
					ui.Spacer(c)
					ui.Row(c).Gap(4).AlignItems(ui.Center).Shrink(0).Children(func() {
						if emphasize {
							ui.Box(c).Size(6, 6).Radius(3).Background(pal.Accent).Shrink(0)
						}
						ui.Text(c, strconv.Itoa(len(items))).FontSize(11.5).FontFeatures("tnum").TextColor(fg).SingleLine()
					})
				})
			})
			hdr.OnClick(func() {
				if !searching {
					p.groupCollapsed[group] = !p.groupCollapsed[group]
					c.Invalidate()
				}
			})
		})
		anim.PlumeCollapse(c, kp+"pr-col-"+string(group), open, reduced, func() {
			ui.Column(c).FillWidth().Gap(2).Children(func() {
				for _, item := range items {
					p.buildSidebarPRRow(c, pal, m, kp, group, item, item.Key() == selectedKey, emphasize, reduced)
				}
			})
		})
	})
}
