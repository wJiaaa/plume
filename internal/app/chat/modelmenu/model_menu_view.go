// model_menu_view.go 渲染模型选择弹层主面板、顶部搜索条与左侧厂商筛选轨（MyGo 1.0 Retained Mode）。
package modelmenu

import (
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type modelMenuOpenMode struct {
	searchable bool
	railed     bool
	notice     string
}

func (a *view) buildModelMenu(p theme.Palette) {
	openMemo := ui.NewMemo(func() bool {
		_ = a.Signals.Watch(kit.DomainOverlays)
		return a.Overlays.ModelMenuOpen
	})
	ui.Show(openMemo, func() {
		a.buildModelMenuOpen(p)
	})
}

func (a *view) effectiveStarredFor(targetSID string) []string {
	starred := a.Prefs.StarredModels
	if a.host.ProjectModelOverrideFor != nil {
		if cwd := a.SessionCWD(targetSID); cwd != "" {
			if eff := a.host.ProjectModelOverrideFor(cwd); eff.HasFavoriteModels {
				return eff.FavoriteModels
			}
		}
	}
	return starred
}

func resolveEffectiveRailPick(cur state.ModelRailPick, railed, hasStarred bool, houses []kit.ModelBrand) state.ModelRailPick {
	pick := cur
	if pick == "" || !railed {
		return state.RailPickAll
	}
	if pick == state.RailPickFavourites {
		if !hasStarred {
			return state.RailPickAll
		}
		return pick
	}
	if pick == state.RailPickAll {
		return pick
	}
	for _, h := range houses {
		if state.ModelRailPick(h) == pick {
			return pick
		}
	}
	return state.RailPickAll
}

func (a *view) buildModelMenuOpen(p theme.Palette) {
	m := locales.In(ui.Current().Locale())
	targetPane := state.AnchorPane(a.App)
	targetSID := a.paneSessionID(targetPane)
	scroll := kit.EnsureScroll(&a.Overlays.ModelMenuScroll)

	querySig := ui.NewSignal(a.Overlays.ModelMenuQuery)
	pickSig := ui.NewSignal(a.Overlays.ModelMenuPick)
	activeSig := ui.NewSignal(a.Overlays.ModelMenuActive)
	keyedSig := ui.NewSignal(a.Overlays.ModelMenuKeyed)
	collapseRev := ui.NewSignal(0)
	ui.Watch(func() uint64 { return a.Signals.Watch(kit.DomainOverlays) }, func(_, _ uint64) {
		if querySig.Peek() != a.Overlays.ModelMenuQuery {
			querySig.Set(a.Overlays.ModelMenuQuery)
		}
		if pickSig.Peek() != a.Overlays.ModelMenuPick {
			pickSig.Set(a.Overlays.ModelMenuPick)
		}
		if activeSig.Peek() != a.Overlays.ModelMenuActive {
			activeSig.Set(a.Overlays.ModelMenuActive)
		}
		if keyedSig.Peek() != a.Overlays.ModelMenuKeyed {
			keyedSig.Set(a.Overlays.ModelMenuKeyed)
		}
	})

	type scopeBundle struct {
		scope   modelMenuScope
		cache   *state.ModelMenuCache
		lock    sessionEngineLock
		starred []string
	}
	bundleMemo := ui.NewMemoFunc(func() scopeBundle {
		_ = a.Signals.Watch(kit.DomainOverlays)
		_ = a.Signals.Watch(kit.DomainComposer)
		cache := a.ensureModelMenuCache()
		starred := a.effectiveStarredFor(targetSID)
		lock := a.sessionEngineLockFor(targetSID)
		return scopeBundle{
			scope:   a.scopeModelMenuForLock(cache, lock, starred),
			cache:   cache,
			lock:    lock,
			starred: starred,
		}
	}, nil)

	modeMemo := ui.NewMemo(func() modelMenuOpenMode {
		b := bundleMemo.Get()
		searchable := b.scope.allowedCount >= modelMenuSearchFrom
		railed := searchable && len(b.scope.houses) >= 2
		return modelMenuOpenMode{
			searchable: searchable,
			railed:     railed,
			notice:     modelMenuLockNotice(m, b.lock, b.scope.hiddenCount),
		}
	})

	ui.DynamicOn(modeMemo.Get, func(mode modelMenuOpenMode) {
		a.buildModelMenuCard(p, m, mode, targetPane, scroll, querySig, pickSig, activeSig, keyedSig, collapseRev, func() (modelMenuScope, *state.ModelMenuCache, []string) {
			b := bundleMemo.Get()
			return b.scope, b.cache, b.starred
		})
	})
}

func (a *view) buildModelMenuCard(
	p theme.Palette,
	m locales.Messages,
	mode modelMenuOpenMode,
	targetPane *state.ChatPane,
	scroll *ui.ScrollState,
	querySig *ui.Signal[string],
	pickSig *ui.Signal[state.ModelRailPick],
	activeSig *ui.Signal[int],
	keyedSig *ui.Signal[bool],
	collapseRev *ui.Signal[int],
	readBundle func() (modelMenuScope, *state.ModelMenuCache, []string),
) {
	reduced := a.ReduceMotion() || p.Reduced
	effectivePickMemo := ui.NewMemo(func() state.ModelRailPick {
		scope, _, _ := readBundle()
		return resolveEffectiveRailPick(pickSig.Get(), mode.railed, len(scope.allFavs) > 0, scope.houses)
	})
	pickSel := ui.NewSelector(effectivePickMemo)

	housesMemo := ui.NewMemoFunc(func() []kit.ModelBrand {
		scope, _, _ := readBundle()
		return scope.houses
	}, slices.Equal)
	hasStarredMemo := ui.NewMemo(func() bool {
		scope, _, _ := readBundle()
		return len(scope.allFavs) > 0
	})

	snapMemo := ui.NewMemoFunc(func() menuSnapshot {
		scope, cache, starred := readBundle()
		pick := effectivePickMemo.Get()
		query := querySig.Get()
		_ = collapseRev.Get()

		baseGroups := scope.groups
		if pick != state.RailPickAll && pick != state.RailPickFavourites {
			baseGroups = scope.byHouse[kit.ModelBrand(pick)]
		}
		shown := a.filterModelGroups(baseGroups, query)
		var sections []modelMenuSection
		if pick == state.RailPickFavourites {
			favs := scope.allFavs
			if query != "" {
				favs = a.favouriteIndices(shown, starred)
			}
			if len(favs) > 0 {
				sections = append(sections, modelMenuSection{key: "__favourites__", title: m.ModelMenuFavorites(), models: favs, foldable: false})
			}
		} else {
			if query == "" && pick == state.RailPickAll && len(scope.allFavs) > 0 {
				sections = append(sections, modelMenuSection{key: "__favourites__", title: m.ModelMenuFavorites(), models: scope.allFavs, foldable: false})
			}
			for _, g := range shown {
				sections = append(sections, modelMenuSection{key: g.Provider, title: g.Provider, models: g.Models, foldable: true})
			}
		}
		opened := func(sec modelMenuSection) bool {
			return !sec.foldable || query != "" || !a.Overlays.ModelMenuCollapsed[sec.key]
		}
		return menuSnapshot{
			sections:    sections,
			layout:      buildModelMenuLayout(sections, opened),
			selectedIdx: a.modelIndexForPane(targetPane),
			clashes:     cache.Clashes,
			query:       query,
		}
	}, nil)

	activeMemo := ui.NewMemo(func() int {
		return clampModelMenuActive(activeSig.Get(), len(snapMemo.Get().layout.reachable))
	})
	activeSel := ui.NewSelector(activeMemo)

	var cardEl ui.Element
	currentViewH := func() float32 {
		if cardEl.Valid() {
			return modelMenuViewportHeight(cardEl.Bounds().H, mode.searchable)
		}
		return modelMenuViewportHeight(0, mode.searchable)
	}

	setActive := func(next int, keyed bool) {
		a.Overlays.ModelMenuActive = next
		a.Overlays.ModelMenuKeyed = keyed
		activeSig.Set(next)
		keyedSig.Set(keyed)
	}
	resetList := func() {
		a.Overlays.ModelMenuPrevQuery = a.Overlays.ModelMenuQuery
		setActive(0, false)
		scroll.ScrollTo(0, 0)
	}
	ptrMoved := false
	moveActive := func(delta int) {
		snap := snapMemo.Peek()
		n := len(snap.layout.reachable)
		if n == 0 {
			return
		}
		cur := clampModelMenuActive(activeSig.Peek(), n)
		next := (cur + delta + n) % n
		ptrMoved = false
		setActive(next, true)
		a.scrollModelMenuActiveIntoView(snap.layout, currentViewH())
	}
	chooseModel := func(modelIndex int) {
		a.chooseModelForPane(targetPane, modelIndex)
		a.closeModelMenu()
	}
	commitActive := func() {
		snap := snapMemo.Peek()
		cur := clampModelMenuActive(activeSig.Peek(), len(snap.layout.reachable))
		if cur >= 0 && cur < len(snap.layout.reachable) {
			chooseModel(snap.layout.reachable[cur])
		}
	}

	menuW := modelMenuWideWidth
	if mode.railed {
		menuW = modelMenuRailWidth
	}
	rc := &menuRenderCtx{
		a: a, p: p, m: m, targetPane: targetPane,
		rowRadius: kit.PopoverRowRadius(p), searchable: mode.searchable, reduced: reduced,
		querySig: querySig, keyedSig: keyedSig, collapseRev: collapseRev,
		snapMemo: snapMemo, activeSel: activeSel,
		pointerMoved: func() bool { return ptrMoved },
		onRowHover: func(flatIdx int) {
			if activeSig.Peek() != flatIdx || keyedSig.Peek() {
				setActive(flatIdx, false)
			}
		},
		chooseModel: chooseModel,
	}

	anchorBtn := state.AnchorButtonHandle(a.App, func(cp *state.ChatPane) ui.Element { return cp.ModelBtnHandle }, a.Overlays.ModelBtnHandle)
	spec := kit.PopoverSpec{
		Key:          "model-pop-card",
		Anchor:       anchorBtn,
		Column:       state.AnchorPaneHandle(a.App),
		Placement:    kit.PopoverTop,
		Align:        kit.PopoverAlignStart,
		Width:        menuW,
		Role:         ui.RoleMenu,
		Label:        m.ModelMenuTitle(),
		ScrollState:  scroll,
		NoExit:       true,
		HandleEscape: true,
		OnClose:      a.closeModelMenu,
	}
	if mode.searchable {
		spec.Height = modelMenuMaxHeight
		spec.Header = func() {
			a.buildModelMenuSearch(p, m, querySig, resetList, moveActive, commitActive)
		}
	} else {
		spec.MaxHeight = modelMenuMaxHeight
	}
	if mode.railed {
		spec.Aside = func() {
			a.buildModelRail(p, m, housesMemo, hasStarredMemo, pickSel, pickSig, resetList, reduced)
		}
	}
	if mode.notice != "" {
		spec.Footer = func() { buildModelMenuLockFooter(p, mode.notice) }
	}

	spec.OnCard = func(card ui.Element) {
		cardEl = card
		card.OnPointerMove(func(px, py float32) {
			if !a.Overlays.ModelMenuPtrInit {
				a.Overlays.ModelMenuLastPtr = ui.Point{X: px, Y: py}
				a.Overlays.ModelMenuPtrInit = true
				return
			}
			if px != a.Overlays.ModelMenuLastPtr.X || py != a.Overlays.ModelMenuLastPtr.Y {
				a.Overlays.ModelMenuLastPtr = ui.Point{X: px, Y: py}
				ptrMoved = true
			}
		})
		card.OverlayShortcut(0, ui.KeyEscape, func() {
			if querySig.Peek() != "" {
				a.Overlays.ModelMenuQuery = ""
				querySig.Set("")
				resetList()
				return
			}
			a.closeModelMenu()
		})
		card.OverlayShortcut(0, ui.KeyDown, func() { moveActive(1) })
		card.OverlayShortcut(0, ui.KeyUp, func() { moveActive(-1) })
		card.OverlayShortcut(0, ui.KeyEnter, commitActive)
		if !mode.searchable {
			digitKeys := [...]ui.Key{ui.Key1, ui.Key2, ui.Key3, ui.Key4}
			for idx, dk := range digitKeys {
				slot := idx
				card.OverlayShortcut(0, dk, func() {
					if querySig.Peek() != "" {
						return
					}
					reach := snapMemo.Peek().layout.reachable
					if slot < len(reach) {
						chooseModel(reach[slot])
					}
				})
			}
		}
	}

	spec.Body = func(card ui.Element) {
		cardSize := card.Size()
		windowMemo := ui.NewMemoFunc(func() visibleMenuWindow {
			snap := snapMemo.Get()
			viewH := modelMenuViewportHeight(cardSize.Get().Height, mode.searchable)
			return buildVisibleMenuWindow(a, snap, mode.searchable, scroll.Y(), viewH)
		}, sameVisibleMenuWindow)

		ui.Show(func() bool {
			_ = a.Signals.Watch(kit.DomainOverlays)
			return len(a.Models) == 0
		}, func() {
			kit.PopoverMenuItem(p, kit.PopoverMenuItemSpec{
				Key: "model-menu-add-provider", Icon: icons.Plus, Title: m.ModelSettingsAddProvider(),
				OnClick: func() {
					a.closeModelMenu()
					a.Settings.SettingsSection = state.SecModels
					a.Settings.SettingsOpen = true
					a.Settings.SettingsModels.OpenAddModal()
					a.Signals.Notify(kit.DomainSettings, kit.DomainOverlays)
				},
			})
		}, func() {
			ui.Show(func() bool { return len(snapMemo.Get().sections) == 0 }, func() {
				kit.PopoverMenuEmpty(m.ModelMenuEmpty(), p)
			}, func() {
				ui.Box().Key("model-vspacer-top").Style(
					s.Width(s.Fill),
					s.Height(func() s.Length { return s.Px(windowMemo.Get().topSpacer) }),
				)
				ui.For(func() []visibleMenuRow { return windowMemo.Get().rows }, func(row visibleMenuRow) string { return row.key }, func(row visibleMenuRow) {
					if row.isHead {
						buildModelSectionHead(rc, row)
					} else {
						buildModelMenuRow(rc, row)
					}
				})
				ui.Box().Key("model-vspacer-bot").Style(
					s.Width(s.Fill),
					s.Height(func() s.Length { return s.Px(windowMemo.Get().bottomSpacer) }),
				)
			})
		})
	}
	kit.Popover(p, spec)
}
