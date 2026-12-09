// page_list.go 实现 plume.pull-requests 的 RailPageSidebarContributor：以与 Plume 左侧主侧边栏及 SSH 主机同源的
// 极简无框风格渲染顶部刷新/设置胶囊、轻量融底搜索框、三态筛选条、多账号切换与吸顶可折叠 PR 分组列表。
package pullrequests

import (
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/anim"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/vcs/pullrequests"
	"plume/internal/plugin/builtin/vcs/pullrequests/forge"
	"plume/internal/ui/atoms/edgefade"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// HasRailPageSidebar 报告 plume.pull-requests 为其独立页提供自定义左侧主侧边栏。
func (p *Plugin) HasRailPageSidebar(pageID string) bool {
	return p.enabled.Load() && pageID == domain.RailPageID
}

// BuildRailPageSidebar 在宿主左侧主侧栏主体区（顶部导航胶囊栏下方、底部系统栏上方）渲染同风格拉取请求列表。
func (p *Plugin) BuildRailPageSidebar(pal theme.Palette, m locales.Messages, req stateplugins.PageSidebarReq) {
	if !p.enabled.Load() || req.PageID != domain.RailPageID {
		return
	}
	p.ensureSignals()
	revFn := func() [2]uint64 {
		var pv uint64
		if p.app != nil {
			pv = p.app.Signals.Watch(kit.DomainPlugins)
		}
		return [2]uint64{p.pageRev.Get(), pv}
	}
	kp, reduced := req.KeyPrefix, req.ReducedMotion || pal.Reduced || (p.app != nil && p.app.ReduceMotion())
	scrollPtr := &p.listScroll
	if kp != "" {
		scrollPtr = &p.drawerScroll
	}
	scroll := kit.EnsureScroll(scrollPtr)

	ui.Column().Key(kp+"pr-sidebar-root").Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {
		// 1. 顶部固定区：padTop=0 与默认侧栏「新对话」及 SSH「新建主机」保持 0px 垂直像素对齐，左右 10px 同轴。
		// 搜索框常驻于 filterQuerySig 之外，避免输入期重建丢焦点。
		ui.Column().Key(kp+"pr-sidebar-top").Style(
			s.Width(s.Fill), s.NoShrink(true), s.Padding(0, 10, 4, 10), s.Gap(6),
		).Children(func() {
			ui.DynamicOn(revFn, func([2]uint64) {
				svc := p.Service()
				if svc == nil || len(svc.Store().List()) == 0 {
					p.buildAddAccountCapsule(pal, m, kp, reduced)
					return
				}
				p.buildSidebarTopActionRow(pal, m, kp, reduced)
			})
			ui.Show(func() bool {
				_ = revFn()
				svc := p.Service()
				return svc != nil && len(svc.Store().List()) > 0
			}, func() {
				p.buildSidebarSearchBox(pal, m, kp)
			})
			ui.DynamicOn(revFn, func([2]uint64) {
				svc := p.Service()
				if svc == nil {
					return
				}
				accounts := svc.Store().List()
				if len(accounts) == 0 {
					return
				}
				p.buildSidebarFilterBar(pal, m, kp, reduced)
				var enabled []domain.AccountView
				for _, a := range accounts {
					if a.Enabled {
						enabled = append(enabled, a)
					}
				}
				if len(enabled) > 1 {
					p.buildSidebarAccountPills(pal, m, kp, enabled, svc.Snapshot().AccountErrors, reduced)
				}
			})
		})

		// 2. 中部可滚动区：复用主侧栏与 SSH 同款纯 GPU 真 Alpha 上下边缘渐隐、吸顶底板与可折叠分组。
		var scrollEl ui.Element
		scrollTopY := func() float32 {
			if scrollEl.Valid() {
				return scrollEl.Bounds().Y
			}
			return 0
		}
		layout.NativeScroll(pal, kp+"pr-list-scroll", scroll, layout.NativeScrollOptions{
			Reduced: reduced, TopInset: 4, BottomInset: 4,
			OnScrollElement: func(sc ui.Element) { scrollEl = sc; edgefade.AttachVerticalScroll(sc, scroll, 14, 22) },
		}, func() {
			type listState struct {
				rev [2]uint64
				q   string
			}
			ui.Column().Key(kp+"pr-list-body").Style(s.Width(s.Fill), s.Padding(6, 10, 8, 10)).Children(func() {
				ui.DynamicOn(func() listState { return listState{revFn(), p.filterQuerySig.Get()} }, func(st listState) {
					svc := p.Service()
					if svc == nil {
						return
					}
					p.inBuild = true
					defer func() { p.inBuild = false }()

					if len(svc.Store().List()) == 0 {
						ui.Column().Key(kp+"pr-sidebar-signed-out").Style(s.Width(s.Fill), s.Padding(24, 8), s.Gap(6), s.Align(s.Center)).Children(func() {
							ui.Text(m.PrEmptyNoAccountsTitle()).Style(s.FontSize(13), s.LineHeight(1.5), s.TextColor(pal.InkFaint), s.TextAlign(s.Center))
							ui.Text(m.PrHostsSupported()).Style(s.FontSize(11.5), s.LineHeight(1.45), s.TextColor(pal.InkFaint), s.TextAlign(s.Center))
						})
						return
					}
					snap := svc.Snapshot()
					for _, msg := range snap.AccountErrors {
						ui.Box().Key(kp+"pr-acct-err-notice").Style(s.Width(s.Fill), s.Margin(0, 0, 8, 0), s.Padding(6, 10), s.Radius(pal.RBtn), s.BorderWidth(1), s.BorderColor(pal.Line)).Children(func() {
							ui.Text(msg).Style(s.FontSize(11.5), s.TextColor(pal.Danger), s.LineHeight(1.45))
						})
						break
					}
					grouped := domain.FilterAndGroup(snap.Items, domain.FilterOptions{AccountID: p.filterAccount, Query: st.q})
					visibleGrouped := filterGroupedByTab(grouped, p.listFilter)
					if visibleGrouped.Total() == 0 {
						ui.Column().Key(kp+"pr-sidebar-empty").Style(s.Width(s.Fill), s.Padding(24, 8), s.Align(s.Center)).Children(func() {
							ui.Text(m.PrEmptyListTitle()).Style(s.FontSize(13), s.LineHeight(1.625), s.TextColor(pal.InkFaint), s.TextAlign(s.Center))
						})
						return
					}
					firstSection := true
					emit := func(group forge.PRGroup, title string, items []forge.PRSummary, emphasize bool) {
						if len(items) == 0 {
							return
						}
						p.buildPRGroupSection(pal, m, kp, group, title, items, p.selectedKey, st.q, emphasize, firstSection, req, scroll, scrollTopY, reduced)
						firstSection = false
					}
					emit(forge.GroupWaitingReview, m.PrGroupWaitingReview(), visibleGrouped.WaitingReview, true)
					emit(forge.GroupAuthored, m.PrGroupAuthored(), visibleGrouped.Authored, false)
					emit(forge.GroupReviewed, m.PrGroupReviewed(), visibleGrouped.Reviewed, false)
				})
			})
		})
	})
}

func sidebarCapsuleStyle(pal theme.Palette, disabled bool) []s.Attr {
	attrs := []s.Attr{s.Background(pal.Ink.Alpha(theme.Lerp(0.045, 0.06, pal.DarkMix)))}
	if !disabled {
		attrs = append(attrs, s.Hover(s.Background(pal.Ink.Alpha(theme.Lerp(0.08, 0.11, pal.DarkMix)))), s.Pressed(s.Background(pal.Elevated)))
	}
	return attrs
}

func (p *Plugin) buildAddAccountCapsule(pal theme.Palette, m locales.Messages, kp string, reduced bool) {
	attrs := append([]s.Attr{s.Width(s.Fill), s.Height(32), s.Padding(0, 10), s.Radius(pal.RBtn), s.Cursor(s.CursorPointer), s.TextColor(pal.Ink)}, sidebarCapsuleStyle(pal, false)...)
	row := ui.ButtonBase().Key(kp + "pr-add-account-btn").Group().Style(attrs...).Label(m.PrEmptyAddAccount())
	pal.Hover(row)
	theme.ApplyPressMotion(row, reduced)
	row.Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
			kit.AnimatedIconGroup(kp+"pr-add-account-ic", icons.UserPlus, 15, pal.Ink, reduced)
			ui.Text(m.PrEmptyAddAccount()).Style(s.FontSize(13.5), s.FontWeight(theme.WeightMedium), s.TextColor(pal.Ink), s.SingleLine(true))
		})
	})
	row.OnClick(func() { p.openHostingSettings() })
}

func (p *Plugin) buildSidebarTopActionRow(pal theme.Palette, m locales.Messages, kp string, reduced bool) {
	refreshing := p.refreshing.Load()
	refreshLabel, fg := m.PrRefresh(), pal.Ink
	if refreshing {
		refreshLabel, fg = m.PrRefreshing(), pal.InkMuted
	}
	ui.Row().Key(kp+"pr-sidebar-top-row").Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
		refAttrs := append([]s.Attr{s.Grow(1), s.MinWidth(0), s.Height(32), s.Padding(0, 10), s.Radius(pal.RBtn), s.Cursor(s.CursorPointer), s.TextColor(fg)}, sidebarCapsuleStyle(pal, refreshing)...)
		refBtn := ui.ButtonBase().Key(kp + "pr-refresh-btn").Group().Style(refAttrs...).Disabled(refreshing).Label(refreshLabel)
		pal.Hover(refBtn)
		if !refreshing {
			theme.ApplyPressMotion(refBtn, reduced)
		}
		refBtn.Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
				if refreshing {
					ui.Icon(icons.RefreshCw).Style(s.Width(14.5), s.Height(14.5), s.TextColor(fg), s.NoShrink(true))
				} else {
					kit.AnimatedIconGroup(kp+"pr-refresh-ic", icons.RefreshCw, 14.5, fg, reduced)
				}
				ui.Text(refreshLabel).Style(s.FontSize(13.5), s.FontWeight(theme.WeightMedium), s.TextColor(fg), s.SingleLine(true), s.MinWidth(0))
			})
		})
		refBtn.OnClick(func() { p.triggerRefreshAsync(true); p.bumpPage() })

		setAttrs := append([]s.Attr{s.Width(32), s.Height(32), s.Radius(pal.RBtn), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true), s.Cursor(s.CursorPointer)}, sidebarCapsuleStyle(pal, false)...)
		setBtn := ui.ButtonBase().Key(kp + "pr-settings-btn").Group().Style(setAttrs...).Label(m.SettingsNavHosting())
		theme.AttachTooltip(setBtn, m.SettingsNavHosting(), theme.TooltipBottom)
		pal.Hover(setBtn)
		theme.ApplyPressMotion(setBtn, reduced)
		setBtn.Children(func() { kit.AnimatedIconGroup(kp+"pr-settings-ic", icons.Settings2, 14.5, pal.Icon, reduced) })
		setBtn.OnClick(func() { p.openHostingSettings() })
	})
}

func (p *Plugin) buildSidebarSearchBox(pal theme.Palette, m locales.Messages, kp string) {
	box := ui.Row().Key(kp+"pr-search-box").Style(
		s.Width(s.Fill), s.Height(30), s.Padding(0, 8), s.Gap(6), s.Radius(pal.RBtn), s.Align(s.Center),
		s.Background(pal.Ink.Alpha(theme.Lerp(0.035, 0.08, pal.DarkMix))),
		s.Hover(s.Background(pal.Ink.Alpha(theme.Lerp(0.05, 0.105, pal.DarkMix)))),
		s.FocusWithin(
			s.Background(pal.Ink.Alpha(theme.Lerp(0.06, 0.12, pal.DarkMix))),
			s.BorderWidth(1), s.BorderColor(pal.Accent.Alpha(theme.Lerp(0.45, 0.55, pal.DarkMix))),
		),
	)
	pal.Hover(box)
	box.Children(func() {
		ui.Icon(icons.Search).Style(s.Width(13.5), s.Height(13.5), s.TextColor(pal.InkFaint), s.NoShrink(true))
		inp := ui.TextInputBase(p.filterQuerySig).
			Placeholder(m.PrSearchPlaceholder()).
			OnChange(func() { p.filterQuery = p.filterQuerySig.Peek() }).
			OnTextKey(func(key ui.TextKey) bool {
				if key.Key == ui.KeyEscape && key.Mods == 0 && p.filterQuerySig.Peek() != "" {
					p.setFilterQuery("")
					return true
				}
				return false
			})
		inp.Key(kp+"pr-search-input").Label(m.PrSearchPlaceholder()).Style(
			s.FontSize(12.5), s.TextColor(pal.Ink), s.PlaceholderColor(pal.InkFaint), s.Grow(1), s.MinWidth(0),
		).ContextMenu(func(menu *ui.Menu) { menu.EditItems() })
		if kp == "" {
			inp.Ref(&p.searchEl)
		}
		ui.Show(func() bool { return p.filterQuerySig.Get() != "" }, func() {
			kit.SidebarSmallIconButton(kp+"pr-search-clear", m.CommonCancel(), m.CommonCancel(), icons.Close, false, pal, func() {
				p.setFilterQuery("")
			}, nil)
		})
	})
}

func (p *Plugin) buildSidebarFilterBar(pal theme.Palette, m locales.Messages, kp string, reduced bool) {
	cur := p.listFilter
	if cur == "" {
		cur = "all"
	}
	items := []struct{ id, label string }{
		{"all", m.PrFilterAll()},
		{"reviewing", m.PrFilterReviewing()},
		{"authored", m.PrGroupAuthored()},
	}
	ui.Row().Key(kp+"pr-filter-bar").Style(s.Width(s.Fill), s.Gap(4), s.Align(s.Center)).Children(func() {
		for _, it := range items {
			f, active := it, cur == it.id
			bg, fg, weight := pal.Ink.Alpha(theme.Lerp(0.025, 0.065, pal.DarkMix)), pal.InkMuted, theme.WeightRegular
			if active {
				bg, fg, weight = pal.Ink.Alpha(theme.Lerp(0.08, 0.13, pal.DarkMix)), pal.Ink, theme.WeightMedium
			}
			btn := ui.ButtonBase().Key(kp+"pr-filter-"+f.id).Group().Style(
				s.Grow(1), s.MinWidth(0), s.Height(28), s.Padding(0, 6), s.Radius(pal.RBtn),
				s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer),
				s.Background(bg), s.Hover(s.Background(pal.CardHover)), s.Pressed(s.Background(pal.Elevated)),
			).Label(f.label)
			pal.Hover(btn)
			theme.ApplyPressMotion(btn, reduced)
			btn.Children(func() {
				ui.Text(f.label).Style(
					s.FontSize(12), s.FontWeight(weight), s.TextColor(fg),
					s.GroupHover(s.TextColor(pal.Ink)), s.SingleLine(true), s.MinWidth(0),
				)
			})
			btn.OnClick(func() {
				p.listFilter = f.id
				p.bumpPage()
			})
		}
	})
}

func (p *Plugin) buildSidebarAccountPills(
	pal theme.Palette, m locales.Messages, kp string,
	accounts []domain.AccountView, acctErrs map[string]string, reduced bool,
) {
	ui.Row().Key(kp+"pr-acct-tabs").Style(s.Width(s.Fill), s.Gap(4), s.Align(s.Center), s.Wrap(true)).Children(func() {
		emitPill := func(key, label string, active bool, maxW float32, onClick func(), inner func(fg s.Color)) {
			bg, fg := s.Transparent, pal.InkMuted
			if active {
				bg, fg = pal.Ink.Alpha(theme.Lerp(0.07, 0.12, pal.DarkMix)), pal.Ink
			}
			attrs := []s.Attr{
				s.Height(24), s.Padding(0, 7), s.Radius(pal.RBtn), s.Cursor(s.CursorPointer), s.NoShrink(true),
				s.Background(bg), s.Hover(s.Background(pal.CardHover)),
			}
			if maxW > 0 {
				attrs = append(attrs, s.MaxWidth(maxW))
			}
			btn := ui.ButtonBase().Key(key).Group().Style(attrs...).Label(label)
			pal.Hover(btn)
			theme.ApplyPressMotion(btn, reduced)
			btn.Children(func() { inner(fg) })
			btn.OnClick(onClick)
		}
		emitPill(kp+"pr-acct-tab-all", m.PrFilterAll(), p.filterAccount == "", 0, func() {
			p.filterAccount = ""
			p.bumpPage()
		}, func(fg s.Color) {
			ui.Text(m.PrFilterAll()).Style(s.FontSize(11.5), s.TextColor(fg), s.GroupHover(s.TextColor(pal.Ink)), s.SingleLine(true))
		})
		for _, acct := range accounts {
			a := acct
			emitPill(kp+"pr-acct-tab-"+a.ID, a.DisplayTitle(), p.filterAccount == a.ID, 132, func() {
				p.filterAccount = a.ID
				p.bumpPage()
			}, func(fg s.Color) {
				ui.Row().Style(s.Align(s.Center), s.Gap(5), s.MinWidth(0)).Children(func() {
					p.buildAvatar(pal, a.Username, a.AvatarURL, a.BaseURL, 13)
					ui.Text(a.DisplayTitle()).Style(s.FontSize(11.5), s.TextColor(fg), s.GroupHover(s.TextColor(pal.Ink)), s.SingleLine(true), s.Shrink(1), s.MinWidth(0))
					if acctErrs[a.ID] != "" {
						ui.Box().Style(s.Width(5), s.Height(5), s.Radius(2.5), s.Background(pal.Danger), s.NoShrink(true))
					}
				})
			})
		}
	})
}

func (p *Plugin) buildPRGroupSection(
	pal theme.Palette, m locales.Messages, kp string,
	group forge.PRGroup, title string, items []forge.PRSummary,
	selectedKey, query string, emphasize, isFirst bool,
	req stateplugins.PageSidebarReq, scroll *ui.ScrollState, scrollTopY func() float32, reduced bool,
) {
	searching := strings.TrimSpace(query) != ""
	open := searching || !p.groupCollapsed[group]
	wrapAttrs := []s.Attr{s.Width(s.Fill)}
	if !isFirst {
		wrapAttrs = append(wrapAttrs, s.Padding(14, 0, 0, 0))
	}
	ui.Column().Key(kp + "pr-sec-wrap-" + string(group)).Style(wrapAttrs...).Children(func() {
		secKey, hdrHoverSig := kp+"pr-grp-hd-"+string(group), ui.NewSignal(false)
		var hdrBox ui.Element
		hdrAttrs := []s.Attr{s.Width(s.Fill), s.Position(s.Sticky), s.Top(0), s.ZIndex(20)}
		if !req.VibrantOuter {
			hdrAttrs = append(hdrAttrs, s.Background(req.StickyBg))
		} else {
			pinnedAlpha := theme.AnimateToOrJump(func() float32 {
				if scroll != nil && scroll.Y() > 1 && hdrBox.Valid() && hdrBox.Bounds().H > 0 && hdrBox.Bounds().Y <= scrollTopY()+14 {
					return 1
				}
				return 0
			}, anim.HoverFadeAnimation(), func() bool { return reduced })
			hdrAttrs = append(hdrAttrs, s.Radius(pal.RBtn), s.Background(func() s.Color {
				if a := pinnedAlpha.Get(); a > 0.005 {
					return pal.WindowBg.Alpha(theme.Lerp(0.84, 0.86, pal.DarkMix) * a)
				}
				return s.Transparent
			}))
		}
		hdrBox = ui.Box().Key("box-" + secKey).Ref(&hdrBox).Style(hdrAttrs...).OnHover(hdrHoverSig.Set)
		hdrBox.Children(func() {
			hdr := ui.ButtonBase().Key(secKey).Group().Style(s.Width(s.Fill), s.Height(28), s.Padding(0, 8), s.Radius(pal.RBtn), s.Cursor(s.CursorPointer)).Expanded(open).Label(title)
			hdr.Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Gap(4), s.Align(s.Center)).Children(func() {
					ui.Text(title).Style(s.FontSize(13), s.FontWeight(500), s.TextColor(pal.InkFaint), s.GroupHover(s.TextColor(pal.InkMuted)), s.SingleLine(true), s.MinWidth(0))
					if !searching {
						anim.RotatingChevronReveal(open, hdrHoverSig, 12, pal.InkFaint, reduced)
					}
					ui.Spacer()
					ui.Row().Style(s.Gap(4), s.Align(s.Center), s.NoShrink(true)).Children(func() {
						if emphasize {
							ui.Box().Style(s.Width(6), s.Height(6), s.Radius(3), s.Background(pal.Accent), s.NoShrink(true))
						}
						ui.Text(strconv.Itoa(len(items))).Style(s.FontSize(11.5), s.FontFeatures("tnum"), s.TextColor(pal.InkFaint), s.GroupHover(s.TextColor(pal.InkMuted)), s.SingleLine(true))
					})
				})
			})
			hdr.OnClick(func() {
				if !searching {
					p.groupCollapsed[group] = !p.groupCollapsed[group]
					p.bumpPage()
				}
			})
		})
		anim.PlumeCollapse(kp+"pr-col-"+string(group), open, reduced, func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
				for _, item := range items {
					p.buildSidebarPRRow(pal, m, kp, group, item, item.Key() == selectedKey, emphasize, reduced)
				}
			})
		})
	})
}
