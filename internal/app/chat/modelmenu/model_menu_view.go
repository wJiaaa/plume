// model_menu_view.go 渲染模型选择弹层主面板、顶部搜索条与左侧厂商筛选轨。
package modelmenu

import (
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// buildModelMenu 对齐 Plume ModelMenu + ModelRail + MenuSearch + Popover：
// - 模型 >= 8 时顶部固定 34px 搜索框（MenuSearch）+ 固定高度 420px 避免过滤时卡片上下跳动；
// - 厂商 >= 2 且可搜索时左侧加一列厂商标（ModelRail），卡片宽度 380px（否则 272px）；
// - 支持方向键 / 回车 / Escape（先清搜索再关闭）、鼠标悬停与键盘共享高亮且滚动不抢焦点、长模型名右边渐隐与悬停跑马灯、悬停窗口↔收藏星交换。
func (a *view) buildModelMenu(c *ui.Context, p theme.Palette) {
	// 关上时不再构建卡片，配合 NoExit 干脆收起，避免半透明菜单滞留在输入框上方形成拖影。
	if !a.Overlays.ModelMenuOpen {
		return
	}
	m := locales.In(c.Locale())

	// 查询文字变化时把高亮和滚动位置重置回第一行（对齐 ModelMenu.tsx:309-312）。
	if a.Overlays.ModelMenuQuery != a.Overlays.ModelMenuPrevQuery {
		a.Overlays.ModelMenuPrevQuery = a.Overlays.ModelMenuQuery
		a.Overlays.ModelMenuActive = 0
		a.Overlays.ModelMenuScroll.Y = 0
	}

	cache := a.ensureModelMenuCache()
	targetPane := state.AnchorPane(a.App)
	targetSID := a.paneSessionID(targetPane)
	selectedIdx := a.modelIndexForPane(targetPane)
	clashes := cache.Clashes
	starred := a.Prefs.StarredModels
	if a.host.ProjectModelOverrideFor != nil {
		if cwd := a.SessionCWD(state.AnchorSessionID(a.App)); cwd != "" {
			if eff := a.host.ProjectModelOverrideFor(cwd); eff.HasFavoriteModels {
				starred = eff.FavoriteModels
			}
		}
	}
	lock := a.sessionEngineLockFor(targetSID)
	scope := a.scopeModelMenuForLock(cache, lock, starred)
	groups := scope.groups
	total := scope.allowedCount
	searchable := total >= modelMenuSearchFrom
	houses := scope.houses
	allFavs := scope.allFavs
	hasStarred := len(allFavs) > 0
	railed := searchable && len(houses) >= 2

	// 选的那一项不在了（最后一颗星取消了、厂商不存在了）就回到全部。
	view := a.Overlays.ModelMenuPick
	if view == "" {
		view = state.RailPickAll
	}
	if !railed {
		view = state.RailPickAll
	} else if view == state.RailPickFavourites {
		if !hasStarred {
			view = state.RailPickAll
		}
	} else if view != state.RailPickAll {
		found := false
		for _, h := range houses {
			if state.ModelRailPick(h) == view {
				found = true
				break
			}
		}
		if !found {
			view = state.RailPickAll
		}
	}
	a.Overlays.ModelMenuPick = view

	baseGroups := groups
	if view != state.RailPickAll && view != state.RailPickFavourites {
		baseGroups = scope.byHouse[kit.ModelBrand(view)]
	}
	shown := a.filterModelGroups(baseGroups, a.Overlays.ModelMenuQuery)

	var sections []modelMenuSection
	if view == state.RailPickFavourites {
		favs := allFavs
		if a.Overlays.ModelMenuQuery != "" {
			favs = a.favouriteIndices(shown, starred)
		}
		if len(favs) > 0 {
			sections = append(sections, modelMenuSection{key: "__favourites__", title: m.ModelMenuFavorites(), models: favs, foldable: false})
		}
	} else {
		if a.Overlays.ModelMenuQuery == "" && view == state.RailPickAll && len(allFavs) > 0 {
			sections = append(sections, modelMenuSection{key: "__favourites__", title: m.ModelMenuFavorites(), models: allFavs, foldable: false})
		}
		for _, g := range shown {
			sections = append(sections, modelMenuSection{key: g.Provider, title: g.Provider, models: g.Models, foldable: true})
		}
	}

	opened := func(s modelMenuSection) bool {
		return !s.foldable || a.Overlays.ModelMenuQuery != "" || !a.Overlays.ModelMenuCollapsed[s.key]
	}

	layout := buildModelMenuLayout(sections, opened)
	reachable := layout.reachable
	at := clampModelMenuActive(a.Overlays.ModelMenuActive, len(reachable))
	viewH := modelMenuViewportHeight(c, &a.Overlays.ModelMenuScroll, searchable)
	if searchable {
		a.scrollModelMenuActiveIntoView(layout, viewH)
	}

	menuW := modelMenuWideWidth
	if railed {
		menuW = modelMenuRailWidth
	}
	rowRadius := kit.PopoverRowRadius(p)

	anchorBtn := state.AnchorButtonHandle(a.App, func(cp *state.ChatPane) ui.Handle { return cp.ModelBtnHandle }, a.Overlays.ModelBtnHandle)
	spec := kit.PopoverSpec{
		Key:          "model-pop-card",
		AnchorHandle: anchorBtn,
		ColumnHandle: state.AnchorPaneHandle(a.App),
		Placement:    kit.PopoverTop,
		Align:        kit.PopoverAlignStart,
		Width:        menuW,
		Role:         ui.RoleMenu,
		Label:        m.ModelMenuTitle(),
		ScrollState:  &a.Overlays.ModelMenuScroll,
		NoExit:       true,
		HandleEscape: true,
		OnClose:      func() { a.closeModelMenu(c) },
	}
	if searchable {
		spec.Height = modelMenuMaxHeight
		spec.Header = func() { a.buildModelMenuSearch(c, p, layout, viewH, targetPane) }
	} else {
		spec.MaxHeight = modelMenuMaxHeight
	}
	if railed {
		spec.Aside = func() { a.buildModelRail(c, houses, hasStarred, view, p) }
	}
	if notice := modelMenuLockNotice(m, lock, scope.hiddenCount); notice != "" {
		spec.Footer = func() { buildModelMenuLockFooter(c, p, notice) }
	}

	pointerMoved := false
	spec.OnCard = func(card ui.Element) {
		// 追踪卡片坐标系内的指针位移：首帧只建立基准坐标，后续指针真正移动才交回悬停高亮，避免刚打开就被静止鼠标抢走键盘焦点。
		if px, py, over := card.PointerPosition(); over {
			if !a.Overlays.ModelMenuPtrInit {
				a.Overlays.ModelMenuLastPtr = ui.Point{X: px, Y: py}
				a.Overlays.ModelMenuPtrInit = true
			} else if px != a.Overlays.ModelMenuLastPtr.X || py != a.Overlays.ModelMenuLastPtr.Y {
				a.Overlays.ModelMenuLastPtr = ui.Point{X: px, Y: py}
				pointerMoved = true
			}
		}
		if card.OverlayShortcut(0, ui.KeyEscape) {
			if a.Overlays.ModelMenuQuery != "" {
				a.Overlays.ModelMenuQuery = ""
				a.Overlays.ModelMenuPrevQuery = ""
				a.Overlays.ModelMenuActive = 0
				a.Overlays.ModelMenuScroll.Y = 0
			} else {
				a.closeModelMenu(c)
			}
		}
		if len(reachable) > 0 {
			if card.OverlayShortcut(0, ui.KeyDown) {
				a.Overlays.ModelMenuActive = (at + 1) % len(reachable)
				a.Overlays.ModelMenuKeyed = true
				a.scrollModelMenuActiveIntoView(layout, viewH)
			}
			if card.OverlayShortcut(0, ui.KeyUp) {
				a.Overlays.ModelMenuActive = (at + len(reachable) - 1) % len(reachable)
				a.Overlays.ModelMenuKeyed = true
				a.scrollModelMenuActiveIntoView(layout, viewH)
			}
			if card.OverlayShortcut(0, ui.KeyEnter) {
				cur := clampModelMenuActive(a.Overlays.ModelMenuActive, len(reachable))
				if cur >= 0 && cur < len(reachable) {
					a.chooseModelForPane(targetPane, reachable[cur])
					a.closeModelMenu(c)
				}
			}
			if !searchable && a.Overlays.ModelMenuQuery == "" {
				digitKeys := [...]ui.Key{ui.Key1, ui.Key2, ui.Key3, ui.Key4}
				for idx, dk := range digitKeys {
					if idx < len(reachable) && card.OverlayShortcut(0, dk) {
						a.chooseModelForPane(targetPane, reachable[idx])
						a.closeModelMenu(c)
						break
					}
				}
			}
		}
	}
	spec.Body = func(_ ui.Element) {
		if len(a.Models) == 0 {
			kit.PopoverMenuItem(c, p, kit.PopoverMenuItemSpec{
				Key: "model-menu-add-provider", Icon: icons.Plus, Title: m.ModelSettingsAddProvider(),
				OnClick: func() {
					a.closeModelMenu(c)
					a.Settings.SettingsSection = state.SecModels
					a.Settings.SettingsOpen = true
					a.Settings.SettingsModels.OpenAddModal()
				},
			})
			return
		}
		if len(sections) == 0 {
			kit.PopoverMenuEmpty(c, m.ModelMenuEmpty(), p)
			return
		}

		active := clampModelMenuActive(a.Overlays.ModelMenuActive, len(reachable))
		scrollY := min(max(float32(0), layout.totalH-viewH), max(float32(0), a.Overlays.ModelMenuScroll.Y))
		startIdx, endIdx := visibleModelMenuRange(layout.items, scrollY, viewH, modelMenuOverscan)
		if startIdx >= endIdx {
			if layout.totalH > 0 {
				ui.Box(c.Key("model-vspacer-empty")).FillWidth().Height(layout.totalH)
			}
			return
		}

		if topSpacer := layout.items[startIdx].top; topSpacer > 0 {
			ui.Box(c.Key("model-vspacer-top")).FillWidth().Height(topSpacer)
		}
		for i := startIdx; i < endIdx; i++ {
			item := layout.items[i]
			section := sections[item.sectionIdx]
			if item.isHead {
				a.buildModelSectionHead(c, section, item.folded, rowRadius, p)
				continue
			}
			topGap := item.topGap
			if i == startIdx {
				topGap = 0
			}
			shortcut := 0
			if !searchable && a.Overlays.ModelMenuQuery == "" && item.flatIdx < modelMenuShortcuts {
				shortcut = item.flatIdx + 1
			}
			if a.buildModelMenuRow(c, section.key, item.modelIndex, selectedIdx, item.flatIdx, active, topGap, searchable, pointerMoved, clashes, shortcut, rowRadius, p) {
				a.chooseModelForPane(targetPane, item.modelIndex)
				a.closeModelMenu(c)
			}
		}
		last := layout.items[endIdx-1]
		if bottomSpacer := max(float32(0), layout.totalH-(last.top+last.height)); bottomSpacer > 0 {
			ui.Box(c.Key("model-vspacer-bot")).FillWidth().Height(bottomSpacer)
		}
	}
	kit.Popover(c, p, spec)
}

// buildModelMenuSearch 对齐 Plume MenuSearch：复用 buildPopoverSearchBarEx 并接管 ↑↓/回车/Esc 键。
// 下方的分隔线由 buildPopover 的 header 槽位统一绘制。
func (a *view) buildModelMenuSearch(c *ui.Context, p theme.Palette, layout modelMenuLayout, viewH float32, targetPane *state.ChatPane) {
	m := locales.In(c.Locale())
	reachable := layout.reachable
	resetList := func() {
		a.Overlays.ModelMenuPrevQuery = ""
		a.Overlays.ModelMenuActive = 0
		a.Overlays.ModelMenuScroll.Y = 0
	}
	kit.BuildPopoverSearchBarEx(c, p, kit.PopoverSearchBarSpec{
		BarKey:      "model-menu-search-bar",
		InputKey:    "model-menu-search-input",
		ClearKey:    "model-search-clear",
		Query:       &a.Overlays.ModelMenuQuery,
		Handle:      &a.Overlays.ModelSearchHandle,
		Placeholder: m.ModelMenuSearchPlaceholder(),
		ClearLabel:  m.ModelMenuClearSearch(),
		FontSize:    14,
		AutoFocus:   a.Overlays.ModelMenuOpen,
		OnClear:     resetList,
		OnKey: func(k ui.TextKey) bool {
			if k.Mods != 0 {
				return false
			}
			cur := clampModelMenuActive(a.Overlays.ModelMenuActive, len(reachable))
			switch k.Key {
			case ui.KeyDown:
				if len(reachable) > 0 {
					a.Overlays.ModelMenuActive = (cur + 1) % len(reachable)
					a.Overlays.ModelMenuKeyed = true
					a.scrollModelMenuActiveIntoView(layout, viewH)
				}
				return true
			case ui.KeyUp:
				if len(reachable) > 0 {
					a.Overlays.ModelMenuActive = (cur + len(reachable) - 1) % len(reachable)
					a.Overlays.ModelMenuKeyed = true
					a.scrollModelMenuActiveIntoView(layout, viewH)
				}
				return true
			case ui.KeyEnter:
				if cur >= 0 && cur < len(reachable) {
					a.chooseModelForPane(targetPane, reachable[cur])
					a.closeModelMenu(c)
				}
				return true
			case ui.KeyEscape:
				if k.Text() != "" {
					k.SetText("")
					a.Overlays.ModelMenuQuery = ""
					resetList()
					return true
				}
				return false
			}
			return false
		},
	})
}

// buildModelRail 对齐 Plume ModelRail：左侧一列厂商筛选标（全部、可选收藏、分隔线、各厂商标），隐藏滚动条仍支持滚轮。
func (a *view) buildModelRail(c *ui.Context, houses []kit.ModelBrand, hasStarred bool, view state.ModelRailPick, p theme.Palette) {
	m := locales.In(c.Locale())
	ui.Box(c.Key("model-rail-aside")).Width(39).Shrink(0).FillHeight().BorderWidth(0, 1, 0, 0).BorderColor(p.LineFloat).Children(func() {
		anim.NativeScroll(c, p, "model-rail-scroll", nil, anim.NativeScrollOptions{
			HideScrollbar: true,
			Reduced:       a.ReduceMotion(c),
		}, func() {
			ui.Column(c).Padding(6).Gap(2).AlignItems(ui.Center).Children(func() {
				a.buildModelRailButton(c, "rail-all", m.ModelMenuAll(), view == state.RailPickAll, p, func(fg ui.Color) {
					ui.Icon(c, icons.Grid2x2).Size(15, 15).TextColor(fg)
				}, func() {
					a.Overlays.ModelMenuPick = state.RailPickAll
				})
				if hasStarred {
					a.buildModelRailButton(c, "rail-fav", m.ModelMenuFavorites(), view == state.RailPickFavourites, p, func(fg ui.Color) {
						ui.Icon(c, icons.Star).Size(15, 15).TextColor(fg)
					}, func() {
						a.Overlays.ModelMenuPick = state.RailPickFavourites
					})
				}
				// 分隔线：my-1 h-px w-5 shrink-0 bg-line-float
				ui.Box(c).Margin(4, 0).Size(20, 1).Shrink(0).Background(p.LineFloat)

				for _, house := range houses {
					h := house
					a.buildModelRailButton(c, "rail-"+string(h), kit.BrandDisplayName(m, h), view == state.ModelRailPick(h), p, func(_ ui.Color) {
						kit.BuildModelBrandIcon(c, h, 16, p)
					}, func() {
						a.Overlays.ModelMenuPick = state.ModelRailPick(h)
					})
				}
			})
		})
	})
}

func (a *view) buildModelRailButton(c *ui.Context, key, label string, active bool, p theme.Palette, icon func(fg ui.Color), onPress func()) {
	btn := ui.ButtonBase(c.Key(key)).Size(26, 26).Radius(p.RBtn).Center().
		Cursor(ui.CursorPointer).Label(label).Tooltip(label)
	bg := ui.Transparent
	fg := p.InkFaint
	if active {
		bg = p.CardHover
		fg = p.Ink
	} else if btn.Hovered() {
		bg = p.CardHover
		fg = p.Ink
	}
	p.Hover(btn.Background(bg))
	fg = p.AnimateColor(btn, "fg", fg, anim.HoverFadeAnimation())
	btn.Children(func() {
		icon(fg)
	})
	if btn.Clicked() {
		onPress()
		a.Overlays.ModelMenuActive = 0
		a.Overlays.ModelMenuScroll.Y = 0
		a.Overlays.ModelSearchHandle.Focus(c)
	}
}
