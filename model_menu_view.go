// model_menu_view.go 渲染模型选择弹层主面板、顶部搜索条与左侧厂商筛选轨。
package main

import (
	"github.com/egoist/mygo/ui"

	"plume/internal/locales"
)

// buildModelMenu 对齐 Plume ModelMenu + ModelRail + MenuSearch + Popover：
// - 模型 >= 8 时顶部固定 34px 搜索框（MenuSearch）+ 固定高度 420px 避免过滤时卡片上下跳动；
// - 厂商 >= 2 且可搜索时左侧加一列厂商标（ModelRail），卡片宽度 380px（否则 272px）；
// - 支持方向键 / 回车 / Escape（先清搜索再关闭）、鼠标悬停与键盘共享高亮且滚动不抢焦点、长模型名右边渐隐与悬停跑马灯、悬停窗口↔收藏星交换。
func (a *app) buildModelMenu(c *ui.Context, p palette, forSettings bool) {
	// 关上时不再构建卡片，退场由卡片自己的过渡播完（只重绘）。
	if a.modelMenuFromSettings != forSettings || !a.modelMenuOpen {
		return
	}
	m := locales.In(c.Locale())

	// 查询文字变化时把高亮和滚动位置重置回第一行（对齐 ModelMenu.tsx:309-312）。
	if a.modelMenuQuery != a.modelMenuPrevQuery {
		a.modelMenuPrevQuery = a.modelMenuQuery
		a.modelMenuActive = 0
		a.modelMenuScroll.Y = 0
	}

	groups := a.modelGroupsAll()
	clashes := a.ambiguousModelNames(groups)
	total := len(a.models)
	searchable := total >= modelMenuSearchFrom
	houses := a.housesOfGroups(groups)
	hasStarred := len(a.favouriteIndices(groups, a.prefs.StarredModels)) > 0
	railed := searchable && len(houses) >= 2

	// 选的那一项不在了（最后一颗星取消了、厂商不存在了）就回到全部。
	view := a.modelMenuPick
	if view == "" {
		view = railPickAll
	}
	if !railed {
		view = railPickAll
	} else if view == railPickFavourites {
		if !hasStarred {
			view = railPickAll
		}
	} else if view != railPickAll {
		found := false
		for _, h := range houses {
			if modelRailPick(h) == view {
				found = true
				break
			}
		}
		if !found {
			view = railPickAll
		}
	}
	a.modelMenuPick = view

	baseGroups := groups
	if view != railPickAll && view != railPickFavourites {
		baseGroups = a.filterModelHouse(groups, modelBrand(view))
	}
	shown := a.filterModelGroups(baseGroups, a.modelMenuQuery)

	var sections []modelMenuSection
	if view == railPickFavourites {
		if favs := a.favouriteIndices(shown, a.prefs.StarredModels); len(favs) > 0 {
			sections = append(sections, modelMenuSection{key: "__favourites__", title: m.ModelMenuFavorites(), models: favs, foldable: false})
		}
	} else {
		if a.modelMenuQuery == "" && view == railPickAll {
			if favs := a.favouriteIndices(groups, a.prefs.StarredModels); len(favs) > 0 {
				sections = append(sections, modelMenuSection{key: "__favourites__", title: m.ModelMenuFavorites(), models: favs, foldable: false})
			}
		}
		for _, g := range shown {
			sections = append(sections, modelMenuSection{key: g.provider, title: g.provider, models: g.models, foldable: true})
		}
	}

	opened := func(s modelMenuSection) bool {
		return !s.foldable || a.modelMenuQuery != "" || !a.modelMenuCollapsed[s.key]
	}

	var reachable []int
	starts := map[string]int{}
	for _, s := range sections {
		if !opened(s) {
			continue
		}
		starts[s.key] = len(reachable)
		reachable = append(reachable, s.models...)
	}

	at := a.modelMenuActive
	if len(reachable) == 0 {
		at = -1
	} else {
		if at < 0 {
			at = 0
		}
		if at >= len(reachable) {
			at = len(reachable) - 1
		}
	}

	menuW := modelMenuWideWidth
	if railed {
		menuW = modelMenuRailWidth
	}
	anchorHandle := a.modelBtnHandle
	placement := popoverTop
	columnHandle := a.chatPaneHandle
	if forSettings {
		anchorHandle = a.modelSelectHandle
		placement = popoverBottom
		columnHandle = ui.Handle{}
	}
	rowRadius := popoverRowRadius(p)

	spec := popoverSpec{
		key:          "model-pop-card",
		anchorHandle: anchorHandle,
		columnHandle: columnHandle,
		placement:    placement,
		align:        popoverAlignEnd,
		width:        menuW,
		role:         ui.RoleMenu,
		label:        m.ModelMenuTitle(),
		scrollState:  &a.modelMenuScroll,
		handleEscape: true,
		onClose:      func() { a.closeModelMenu(c) },
	}
	if searchable {
		spec.height = modelMenuMaxHeight
		spec.header = func() { a.buildModelMenuSearch(c, p, reachable, at) }
	} else {
		spec.maxHeight = modelMenuMaxHeight
	}
	if railed {
		spec.aside = func() { a.buildModelRail(c, houses, hasStarred, view, p) }
	}

	pointerMoved := false
	spec.onCard = func(card ui.Element) {
		// 追踪卡片坐标系内的指针位移：只有指针真的动了才把高亮交给悬停行，避免方向键滚动把高亮拽回静止鼠标底下。
		if px, py, over := card.PointerPosition(); over {
			if px != a.modelMenuLastPtr.X || py != a.modelMenuLastPtr.Y {
				a.modelMenuLastPtr = ui.Point{X: px, Y: py}
				pointerMoved = true
			}
		}
		if card.OverlayShortcut(0, ui.KeyEscape) {
			if a.modelMenuQuery != "" {
				a.modelMenuQuery = ""
				a.modelMenuPrevQuery = ""
				a.modelMenuActive = 0
				a.modelMenuScroll.Y = 0
			} else {
				a.closeModelMenu(c)
			}
		}
		if searchable && len(reachable) > 0 {
			if card.OverlayShortcut(0, ui.KeyDown) {
				a.modelMenuActive = (at + 1) % len(reachable)
				a.modelMenuKeyed = true
			}
			if card.OverlayShortcut(0, ui.KeyUp) {
				a.modelMenuActive = (at + len(reachable) - 1) % len(reachable)
				a.modelMenuKeyed = true
			}
			if card.OverlayShortcut(0, ui.KeyEnter) && at >= 0 && at < len(reachable) {
				a.chooseModel(reachable[at])
				a.closeModelMenu(c)
			}
		}
	}
	spec.body = func(_ ui.Element) {
		if total == 0 {
			popoverMenuItem(c, p, popoverMenuItemSpec{
				key: "model-menu-add-provider", icon: iconPlus, title: m.ModelSettingsAddProvider(),
				onClick: func() {
					a.closeModelMenu(c)
					a.settingsSection = secModels
					a.settingsOpen = true
					a.settingsModels.openAddModal()
				},
			})
			return
		}
		if len(sections) == 0 {
			popoverMenuEmpty(c, m.ModelMenuEmpty(), p)
			return
		}
		for _, section := range sections {
			folded := !opened(section)
			a.buildModelSectionHead(c, section, folded, rowRadius, p)
			if folded {
				continue
			}
			baseIdx := starts[section.key]
			// 行与行之间留一丝空隙，填了底的那行读起来是一张自己的卡片。
			ui.Column(c).FillWidth().Gap(2).Children(func() {
				for offset, modelIndex := range section.models {
					flatIdx := baseIdx + offset
					shortcut := 0
					if !searchable && a.modelMenuQuery == "" && flatIdx < modelMenuShortcuts {
						shortcut = flatIdx + 1
					}
					if a.buildModelMenuRow(c, section.key, modelIndex, flatIdx, at, searchable, pointerMoved, clashes, shortcut, rowRadius, p) {
						a.chooseModel(modelIndex)
						a.closeModelMenu(c)
					}
				}
			})
		}
	}
	a.buildPopover(c, p, spec)
}

// buildModelMenuSearch 对齐 Plume MenuSearch：复用 buildPopoverSearchBarEx 并接管 ↑↓/回车/Esc 键。
// 下方的分隔线由 buildPopover 的 header 槽位统一绘制。
func (a *app) buildModelMenuSearch(c *ui.Context, p palette, reachable []int, at int) {
	m := locales.In(c.Locale())
	resetList := func() {
		a.modelMenuPrevQuery = ""
		a.modelMenuActive = 0
		a.modelMenuScroll.Y = 0
	}
	buildPopoverSearchBarEx(c, p, popoverSearchBarSpec{
		barKey:      "model-menu-search-bar",
		inputKey:    "model-menu-search-input",
		clearKey:    "model-search-clear",
		query:       &a.modelMenuQuery,
		handle:      &a.modelSearchHandle,
		placeholder: m.ModelMenuSearchPlaceholder(),
		clearLabel:  m.ModelMenuClearSearch(),
		fontSize:    14,
		autoFocus:   a.modelMenuOpen,
		onClear:     resetList,
		onKey: func(k ui.TextKey) bool {
			if k.Mods != 0 {
				return false
			}
			switch k.Key {
			case ui.KeyDown:
				if len(reachable) > 0 {
					a.modelMenuActive = (at + 1) % len(reachable)
					a.modelMenuKeyed = true
				}
				return true
			case ui.KeyUp:
				if len(reachable) > 0 {
					a.modelMenuActive = (at + len(reachable) - 1) % len(reachable)
					a.modelMenuKeyed = true
				}
				return true
			case ui.KeyEnter:
				if at >= 0 && at < len(reachable) {
					a.chooseModel(reachable[at])
					a.closeModelMenu(c)
				}
				return true
			case ui.KeyEscape:
				if k.Text() != "" {
					k.SetText("")
					a.modelMenuQuery = ""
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
func (a *app) buildModelRail(c *ui.Context, houses []modelBrand, hasStarred bool, view modelRailPick, p palette) {
	m := locales.In(c.Locale())
	ui.Box(c.Key("model-rail-aside")).Shrink(0).FillHeight().BorderWidth(0, 1, 0, 0).BorderColor(p.lineFloat).Children(func() {
		ui.Scroll(c.Key("model-rail-scroll")).FillHeight().Scrollbars(false).Children(func() {
			ui.Column(c).Padding(6).Gap(2).AlignItems(ui.Center).Children(func() {
				a.buildModelRailButton(c, "rail-all", m.ModelMenuAll(), view == railPickAll, p, func(fg ui.Color) {
					ui.Icon(c, iconGrid2x2).Size(15, 15).TextColor(fg)
				}, func() {
					a.modelMenuPick = railPickAll
				})
				if hasStarred {
					a.buildModelRailButton(c, "rail-fav", m.ModelMenuFavorites(), view == railPickFavourites, p, func(fg ui.Color) {
						ui.Icon(c, iconStar).Size(15, 15).TextColor(fg)
					}, func() {
						a.modelMenuPick = railPickFavourites
					})
				}
				// 分隔线：my-1 h-px w-5 shrink-0 bg-line-float
				ui.Box(c).Margin(4, 0).Size(20, 1).Shrink(0).Background(p.lineFloat)

				for _, house := range houses {
					h := house
					a.buildModelRailButton(c, "rail-"+string(h), brandDisplayName(m, h), view == modelRailPick(h), p, func(_ ui.Color) {
						buildModelBrandIcon(c, h, 16, p)
					}, func() {
						a.modelMenuPick = modelRailPick(h)
					})
				}
			})
		})
	})
}

func (a *app) buildModelRailButton(c *ui.Context, key, label string, active bool, p palette, icon func(fg ui.Color), onPress func()) {
	btn := ui.ButtonBase(c.Key(key)).Size(26, 26).Radius(p.rBtn).Center().
		Cursor(ui.CursorPointer).Label(label).Tooltip(label)
	bg := ui.Transparent
	fg := p.inkFaint
	if active {
		bg = p.cardHover
		fg = p.ink
	} else if btn.Hovered() {
		bg = p.cardHover
		fg = p.ink
	}
	p.hover(btn.Background(bg))
	fg = p.animateColor(btn, "fg", fg, hoverFadeAnimation(a.reduceMotion(c)))
	btn.Children(func() {
		icon(fg)
	})
	if btn.Clicked() {
		onPress()
		a.modelMenuActive = 0
		a.modelMenuScroll.Y = 0
		a.modelSearchHandle.Focus(c)
	}
}
