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

func (a *view) buildModelMenu() {
	openMemo := ui.NewMemo(func() bool {
		_ = a.Signals.Watch(kit.DomainOverlays)
		return a.Overlays.ModelMenuOpen
	})
	kit.PopoverHost(openMemo.Get, kit.PopoverHostOptions{}, func() {
		a.buildModelMenuOpen()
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

func (a *view) buildModelMenuOpen() {
	c := ui.Current()
	pal := theme.Reader()
	palRed := theme.ReducedOf(pal)
	readRed := func() bool { return a.ReduceMotion() || palRed() }
	readMsgs := func() locales.Messages { return locales.In(c.Locale()) }
	targetPane := state.AnchorPane(a.App)
	targetSID := a.paneSessionID(targetPane)
	scroll := kit.EnsureScroll(&a.Overlays.ModelMenuScroll)

	querySig := ui.NewSignal(a.Overlays.ModelMenuQuery)
	pickSig := ui.NewSignal(a.Overlays.ModelMenuPick)
	activeSig := ui.NewSignal(a.Overlays.ModelMenuActive)
	keyedSig := ui.NewSignal(a.Overlays.ModelMenuKeyed)
	collapseRev := ui.NewSignal(0)
	pointerGate := kit.NewPointerHoverGate()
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
			notice:     modelMenuLockNotice(readMsgs(), b.lock, b.scope.hiddenCount),
		}
	})

	ui.DynamicOn(modeMemo.Get, func(mode modelMenuOpenMode) {
		a.buildModelMenuCard(
			pal, readRed, readMsgs, mode, targetPane, scroll,
			querySig, pickSig, activeSig, keyedSig, collapseRev, pointerGate,
			func() (modelMenuScope, *state.ModelMenuCache, []string) {
				b := bundleMemo.Get()
				return b.scope, b.cache, b.starred
			},
		)
	})
}

func (a *view) buildModelMenuCard(
	pal ui.Reader[theme.Palette],
	readRed func() bool,
	readMsgs func() locales.Messages,
	mode modelMenuOpenMode,
	targetPane *state.ChatPane,
	scroll *ui.ScrollState,
	querySig *ui.Signal[string],
	pickSig *ui.Signal[state.ModelRailPick],
	activeSig *ui.Signal[int],
	keyedSig *ui.Signal[bool],
	collapseRev *ui.Signal[int],
	pointerGate *kit.PointerHoverGate,
	readBundle func() (modelMenuScope, *state.ModelMenuCache, []string),
) {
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
		m := readMsgs()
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
		pointerGate.LockKeyboard()
		setActive(0, false)
		scroll.ScrollTo(0, 0)
	}
	moveActive := func(delta int) {
		snap := snapMemo.Peek()
		n := len(snap.layout.reachable)
		if n == 0 {
			return
		}
		cur := clampModelMenuActive(activeSig.Peek(), n)
		next := (cur + delta + n) % n
		pointerGate.LockKeyboard()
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
		a: a, pal: pal, readRed: readRed, readMsgs: readMsgs, targetPane: targetPane,
		searchable: mode.searchable,
		querySig:   querySig, keyedSig: keyedSig, collapseRev: collapseRev,
		snapMemo: snapMemo, activeSel: activeSel,
		pointerGate: pointerGate,
		onRowHover: func(flatIdx int) {
			if activeSig.Peek() != flatIdx || keyedSig.Peek() {
				setActive(flatIdx, false)
			}
		},
		chooseModel: chooseModel,
	}

	initMsgs := ui.Untrack(readMsgs)
	anchorBtn := state.AnchorButtonHandle(a.App, func(cp *state.ChatPane) ui.Element { return cp.ModelBtnHandle }, a.Overlays.ModelBtnHandle)
	spec := kit.PopoverSpec{
		Key:          "model-pop-card",
		Anchor:       anchorBtn,
		Column:       state.AnchorPaneHandle(a.App),
		Placement:    kit.PopoverTop,
		Align:        kit.PopoverAlignStart,
		Width:        menuW,
		Role:         ui.RoleMenu,
		Label:        func() string { return initMsgs.ModelMenuTitle() },
		ScrollState:  scroll,
		HandleEscape: true,
		OnClose:      a.closeModelMenu,
	}
	if ui.Untrack(readRed) {
		spec.MotionPreset = kit.PopoverMotionInstant
	}
	if mode.searchable {
		spec.Height = modelMenuMaxHeight
		spec.Header = func() {
			a.buildModelMenuSearch(pal, readMsgs, querySig, resetList, moveActive, commitActive)
		}
	} else {
		spec.MaxHeight = modelMenuMaxHeight
	}
	if mode.railed {
		spec.Aside = func() {
			a.buildModelRail(pal, readMsgs, housesMemo, hasStarredMemo, pickSel, pickSig, resetList)
		}
	}
	if mode.notice != "" {
		spec.Footer = func() { buildModelMenuLockFooter(pal, mode.notice) }
	}

	spec.OnCard = func(card ui.Element) {
		cardEl = card
		card.OnPointerMove(func(px, py float32) {
			pointerGate.ObserveMove(card, px, py)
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
		rc.windowMemo = windowMemo
		rowRefsMemo := ui.NewMemoFunc(func() []visibleRowRef {
			return windowMemo.Get().refs
		}, slices.Equal)

		ui.Show(func() bool {
			_ = a.Signals.Watch(kit.DomainOverlays)
			return len(a.Models) == 0
		}, func() {
			kit.PopoverMenuItem(kit.PopoverMenuItemSpec{
				Key: "model-menu-add-provider", Icon: icons.Plus, Title: ui.Untrack(readMsgs).ModelSettingsAddProvider(),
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
				kit.PopoverMenuEmpty(func() string { return readMsgs().ModelMenuEmpty() })
			}, func() {
				ui.Box().Key("model-vspacer-top").Style(
					s.Width(s.Fill),
					s.Height(func() s.Length { return s.Px(windowMemo.Get().topSpacer) }),
				)
				ui.For(rowRefsMemo, func(ref visibleRowRef) string { return ref.key }, func(ref visibleRowRef) {
					if ref.isHead {
						buildModelSectionHead(rc, ref)
					} else {
						buildModelMenuRow(rc, ref)
					}
				})
				ui.Box().Key("model-vspacer-bot").Style(
					s.Width(s.Fill),
					s.Height(func() s.Length { return s.Px(windowMemo.Get().bottomSpacer) }),
				)
			})
		})
	}
	kit.Popover(spec)
}
