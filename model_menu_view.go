// 模型选择器主视图：输入框触发按钮、设置页下拉、弹层框架与搜索框。
package main

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
)

// buildModelTrigger 对齐 Plume ModelTrigger：一个厂商标、一个名字、一个下拉箭头，其余在悬停提示里。
// 不带边框：输入框本身已经有一圈了。换模型时厂商标和名字一起翻落：新的从上面落下，旧的往下淡出。
func (a *app) buildModelTrigger(c *ui.Context, p palette) {
	model := a.currentComposerModel(a.modelIdx)
	clashes := a.ambiguousModelNames(a.modelGroupsAll())
	label := model.name
	if clashes[strings.ToLower(strings.TrimSpace(model.name))] {
		label = model.provider + " · " + model.name
	}
	brand := brandOfModel(model.modelID, model.name)
	tip := fmt.Sprintf("%s · %s · %s 上下文", model.provider, model.name, model.window)

	// ButtonBase 默认 Shrink(0)；输入框变窄时要由模型名先截断让位，否则发送按钮会被挤出卡片。
	btn := ui.ButtonBase(c.Key("composer-model-btn")).Height(28).Shrink(1).MaxWidth(260).Padding(0, 6, 0, 8).Radius(p.rBtn).Gap(4).
		AlignItems(ui.Center).Cursor(ui.CursorPointer).Tooltip(tip).Bind(&a.modelBtnHandle)
	background := ui.Transparent
	if (a.modelMenuOpen && !a.modelMenuFromSettings) || btn.Hovered() {
		background = p.cardHover
	}
	p.hover(btn.Background(background))

	// 厂商标和名字按模型换 key：换模型时旧的一组带着 Exit 退场，新的一组带着 Enter 进场，两者交叠成一次翻落。
	roll := verticalRollTransition()
	btn.Children(func() {
		p.motion(ui.Row(c.Key("composer-model-"+model.id)).Gap(4).AlignItems(ui.Center).MinWidth(0), roll).Children(func() {
			buildModelBrandIcon(c, brand, 13, p)
			ui.Text(c, label).FontSize(14).FontWeight(400).TextColor(p.ink).SingleLine().MinWidth(0)
		})
		ui.Icon(c, iconChevronDown).Size(14, 14).TextColor(p.inkMuted).Shrink(0)
	})
	if btn.Clicked() {
		if a.modelMenuOpen && !a.modelMenuFromSettings {
			a.closeModelMenu(c)
		} else {
			a.openModelMenu(c, false)
		}
	}
}

// buildSettingsModelSelect 对齐 Plume ModelSelect：设置页「默认模型」下拉按钮，点开共用同一份 ModelMenu。
func (a *app) buildSettingsModelSelect(c *ui.Context, p palette) {
	model := a.currentComposerModel(a.modelIdx)
	clashes := a.ambiguousModelNames(a.modelGroupsAll())
	label := model.name
	if clashes[strings.ToLower(strings.TrimSpace(model.name))] {
		label = model.name + " · " + model.provider
	}
	tip := fmt.Sprintf("%s · %s · %s 上下文", model.provider, model.name, model.window)

	openHere := a.modelMenuOpen && a.modelMenuFromSettings
	btn := ui.ButtonBase(c.Key("settings-model-select")).Height(34).Width(240).Padding(0, 12, 0, 14).Radius(p.rBtn).Gap(8).
		AlignItems(ui.Center).Justify(ui.SpaceBetween).Cursor(ui.CursorPointer).
		Label("当前模型：" + label).Tooltip(tip).Bind(&a.modelSelectHandle)
	bg := p.card
	if openHere || btn.Hovered() {
		bg = p.cardHover
	}
	p.hover(btn.Background(bg))
	reduced := a.reduceMotion(c)
	btn.Children(func() {
		plumeScrollText(c, "settings-model-select-label", label, 14, 400, p.ink, btn.Hovered(), reduced)
		rotatingDropdownChevron(c, openHere, 12, p.inkFaint, reduced)
	})
	if btn.Clicked() {
		if openHere {
			a.closeModelMenu(c)
		} else {
			a.openModelMenu(c, true)
		}
	}
}

// buildModelMenu 对齐 Plume ModelMenu + ModelRail + MenuSearch + Popover：
// - 模型 >= 8 时顶部固定 34px 搜索框（MenuSearch）+ 固定高度 420px 避免过滤时卡片上下跳动；
// - 厂商 >= 2 且可搜索时左侧加一列厂商标（ModelRail），卡片宽度 380px（否则 272px）；
// - 支持方向键 / 回车 / Escape（先清搜索再关闭）、鼠标悬停与键盘共享高亮且滚动不抢焦点、长模型名右边渐隐与悬停跑马灯、悬停窗口↔收藏星交换。
func (a *app) buildModelMenu(c *ui.Context, p palette, forSettings bool) {
	// 关上时不再构建卡片，退场由卡片自己的过渡播完（只重绘）。
	if a.modelMenuFromSettings != forSettings || !a.modelMenuOpen {
		return
	}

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
			sections = append(sections, modelMenuSection{key: "__favourites__", title: "收藏", models: favs, foldable: false})
		}
	} else {
		if a.modelMenuQuery == "" && view == railPickAll {
			if favs := a.favouriteIndices(groups, a.prefs.StarredModels); len(favs) > 0 {
				sections = append(sections, modelMenuSection{key: "__favourites__", title: "收藏", models: favs, foldable: false})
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
		label:        "选择模型",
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
		if len(sections) == 0 {
			popoverMenuEmpty(c, "没有匹配的模型", p)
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
		placeholder: "搜索模型或供应商",
		clearLabel:  "清除搜索",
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
