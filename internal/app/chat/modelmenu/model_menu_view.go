// model_menu_view.go 渲染模型选择弹层主面板、顶部搜索条、左侧厂商筛选轨与底部可视分档点阵滑杆（MyGo 1.0 Retained Mode）。
package modelmenu

import (
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/infra/locales"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type modelMenuOpenMode struct {
	searchable bool
	railed     bool
	notice     string
}

func (a *view) buildModelMenuFor(win *state.WindowScope, ps *state.PaneScope) {
	if win == nil {
		win = a.app.MainWindow()
	}
	if ps == nil && win != nil {
		ps = win.ActivePaneScope()
	}
	if win == nil || ps == nil {
		return
	}
	overlay.PopoverHost(ps.ModelMenu.WatchOpen, func() {
		a.buildModelMenuOpenFor(win, ps)
	})
}

func (a *view) effectiveStarredFor(targetSID string) []string {
	starred := a.app.Prefs.StarredModels()
	if cwd := a.app.SessionCWD(targetSID); cwd != "" && a.app.ProjectModelOverrideFor != nil {
		if eff := a.app.ProjectModelOverrideFor(cwd); eff.HasFavoriteModels {
			return eff.FavoriteModels
		}
	}
	return starred
}

func resolveEffectiveRailPick(cur pane.ModelRailPick, railed, hasStarred bool, houses []kit.ModelBrand) pane.ModelRailPick {
	pick := cur
	if pick == "" || !railed {
		return pane.RailPickAll
	}
	if pick == pane.RailPickFavourites {
		if !hasStarred {
			return pane.RailPickAll
		}
		return pick
	}
	if pick == pane.RailPickAll {
		return pick
	}
	for _, h := range houses {
		if pane.ModelRailPick(h) == pick {
			return pick
		}
	}
	return pane.RailPickAll
}

func (a *view) buildModelMenuOpenFor(win *state.WindowScope, ps *state.PaneScope) {
	c := ui.Current()
	pal := theme.Reader()
	palRed := theme.ReducedOf(pal)
	readRed := func() bool { return a.app.ReduceMotion() || palRed() }
	readMsgs := func() locales.Messages { return locales.In(c.Locale()) }
	targetPane := ps.Pane
	if targetPane == nil {
		targetPane = win.AnchorPane()
	}
	targetSID := a.paneSessionID(targetPane)
	scroll := kit.EnsureScroll(&ps.ModelMenu.Scroll)
	pointerGate := overlay.NewPointerHoverGate()

	type scopeBundle struct {
		scope   modelMenuScope
		cache   *pane.ModelMenuCache
		lock    sessionEngineLock
		starred []string
	}
	bundleMemo := ui.NewMemoFunc(func() scopeBundle {
		_ = a.app.ModelCatalogRev()
		if targetPane != nil {
			_ = targetPane.EnsureComposer().ComposerSignals().WatchDraftRev()
		}
		_ = a.app.Workspace.WatchWorkspaceRev()
		_ = a.app.WatchViewsRev()
		_ = a.app.SidebarSignals().WatchSessions()
		if sig := a.app.ViewSignal(targetSID, a.app.ViewForPane(targetPane)); sig != nil {
			_, _ = sig.WatchMessages(), sig.WatchMeta()
		}
		cache := a.ensureModelMenuCacheFor(ps)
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
			ps, pal, readRed, readMsgs, mode, targetPane, scroll, pointerGate,
			func() (modelMenuScope, *pane.ModelMenuCache, []string) {
				b := bundleMemo.Get()
				return b.scope, b.cache, b.starred
			},
		)
	})
}

func (a *view) buildModelMenuCard(
	ps *state.PaneScope,
	pal ui.Reader[theme.Palette],
	readRed func() bool,
	readMsgs func() locales.Messages,
	mode modelMenuOpenMode,
	targetPane *pane.ChatPane,
	scroll *ui.ScrollState,
	pointerGate *overlay.PointerHoverGate,
	readBundle func() (modelMenuScope, *pane.ModelMenuCache, []string),
) {
	effectivePickMemo := ui.NewMemo(func() pane.ModelRailPick {
		scope, _, _ := readBundle()
		return resolveEffectiveRailPick(ps.ModelMenu.WatchPick(), mode.railed, len(scope.allFavs) > 0, scope.houses)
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
		query := ps.ModelMenu.WatchQuery()
		_ = ps.ModelMenu.WatchCollapseRev()

		baseGroups := scope.groups
		if pick != pane.RailPickAll && pick != pane.RailPickFavourites {
			baseGroups = scope.byHouse[kit.ModelBrand(pick)]
		}
		shown := a.filterModelGroupsFor(ps, baseGroups, query)
		var sections []modelMenuSection
		if pick == pane.RailPickFavourites {
			favs := scope.allFavs
			if query != "" {
				favs = a.favouriteIndices(shown, starred)
			}
			if len(favs) > 0 {
				sections = append(sections, modelMenuSection{key: "__favourites__", title: m.ModelMenuFavorites(), models: favs, foldable: false})
			}
		} else {
			if query == "" && pick == pane.RailPickAll && len(scope.allFavs) > 0 {
				sections = append(sections, modelMenuSection{key: "__favourites__", title: m.ModelMenuFavorites(), models: scope.allFavs, foldable: false})
			}
			for _, g := range shown {
				sections = append(sections, modelMenuSection{key: g.Provider, title: g.Provider, models: g.Models, foldable: true})
			}
		}
		opened := func(sec modelMenuSection) bool {
			return !sec.foldable || query != "" || !ps.ModelMenu.IsCollapsed(sec.key)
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
		return clampModelMenuActive(ps.ModelMenu.WatchActive(), len(snapMemo.Get().layout.reachable))
	})
	activeSel := ui.NewSelector(activeMemo)

	var cardEl ui.Element
	currentChrome := func() modelMenuChromeSpec {
		return modelMenuChromeSpec{
			searchable:      mode.searchable,
			hasEffortFooter: a.paneHasAdjustableThinking(targetPane),
			hasEffortHint:   a.isPaneSessionRunning(targetPane),
			hasSpeedFooter:  a.paneSupportsFastMode(targetPane),
		}
	}
	currentViewH := func() float32 {
		chrome := currentChrome()
		if cardEl.Valid() {
			return modelMenuViewportHeightWithChrome(cardEl.Bounds().H, chrome)
		}
		return modelMenuViewportHeightWithChrome(0, chrome)
	}

	setActive := func(next int, keyed bool) {
		ps.ModelMenu.SetActive(next, keyed)
	}
	resetList := func() {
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
		cur := clampModelMenuActive(ps.ModelMenu.Active(), n)
		next := (cur + delta + n) % n
		pointerGate.LockKeyboard()
		setActive(next, true)
		a.scrollModelMenuActiveIntoView(ps, snap.layout, currentViewH())
	}
	chooseModel := func(modelIndex int) {
		a.chooseModelForPane(targetPane, modelIndex)
		a.closeModelMenuFor(ps)
	}
	commitActive := func() {
		snap := snapMemo.Peek()
		cur := clampModelMenuActive(ps.ModelMenu.Active(), len(snap.layout.reachable))
		if cur >= 0 && cur < len(snap.layout.reachable) {
			chooseModel(snap.layout.reachable[cur])
		}
	}

	menuW := modelMenuWideWidth
	if mode.railed {
		menuW = modelMenuRailWidth
	}
	stepEffort := func(delta int) bool {
		return a.stepThinkingEffortForPane(ps, targetPane, delta)
	}
	rc := &menuRenderCtx{
		a: a, ps: ps, pal: pal, readRed: readRed, readMsgs: readMsgs, targetPane: targetPane,
		searchable: mode.searchable,
		snapMemo:   snapMemo, activeSel: activeSel,
		pointerGate: pointerGate,
		onRowHover: func(flatIdx int) {
			if ps.ModelMenu.Active() != flatIdx || ps.ModelMenu.Keyed() {
				setActive(flatIdx, false)
			}
		},
		chooseModel: chooseModel,
	}

	anchorBtn := ps.AnchorButtonHandle(func(cp *pane.ChatPane) ui.Element { return cp.ModelBtnHandle })
	spec := overlay.PopoverSpec{
		Key:             ps.ScopedOverlayKey("model-menu"),
		Anchor:          anchorBtn,
		Column:          ps.PaneHandle(),
		Placement:       overlay.PlacementTop,
		Align:           overlay.AlignStart,
		Width:           menuW,
		Role:            ui.RoleMenu,
		Label:           func() string { return readMsgs().ModelMenuTitle() },
		ScrollState:     scroll,
		HandleEscape:    true,
		NoFooterDivider: true,
		OnClose:         func() { a.closeModelMenuFor(ps) },
	}
	if ui.Untrack(readRed) {
		spec.MotionPreset = overlay.MotionInstant
	}
	if mode.searchable {
		spec.Height = modelMenuMaxHeight
		spec.Header = func() {
			a.buildModelMenuSearch(ps, pal, readMsgs, resetList, moveActive, commitActive, stepEffort)
		}
	} else {
		spec.MaxHeight = modelMenuMaxHeight
	}
	if mode.railed {
		spec.Aside = func() {
			a.buildModelRail(ps, pal, readMsgs, housesMemo, hasStarredMemo, pickSel, resetList)
		}
	}
	spec.Footer = func() {
		a.buildModelMenuEffortFooter(ps, targetPane, pal, readRed, readMsgs)
		a.buildModelMenuSpeedFooter(targetPane, readMsgs)
		if mode.notice != "" {
			buildModelMenuLockFooter(pal, mode.notice)
		}
	}

	spec.OnCard = func(card ui.Element) {
		cardEl = card
		if !mode.searchable {
			// 无搜索框时把初始焦点从外侧触发按钮移入卡片（非 Tab 停靠点），避免 Enter 先激活触发按钮关掉弹层。
			card.TabStop(false).FocusRing(false).AutoFocus(ui.FocusOptions{PreventScroll: true})
		}
		card.OnPointerMove(func(px, py float32) {
			pointerGate.ObserveMove(card, px, py)
		})
		card.OverlayShortcut(0, ui.KeyEscape, func() {
			if ps.ModelMenu.Query() != "" {
				ps.ModelMenu.SetQuery("")
				resetList()
				return
			}
			a.closeModelMenuFor(ps)
		})
		card.OverlayShortcut(0, ui.KeyDown, func() { moveActive(1) })
		card.OverlayShortcut(0, ui.KeyUp, func() { moveActive(-1) })
		card.OverlayShortcut(0, ui.KeyEnter, commitActive)
		card.OverlayShortcut(0, ui.KeyLeft, func() {
			if ps.ModelMenu.Query() == "" {
				stepEffort(-1)
			}
		})
		card.OverlayShortcut(0, ui.KeyRight, func() {
			if ps.ModelMenu.Query() == "" {
				stepEffort(1)
			}
		})
		if !mode.searchable {
			digitKeys := [...]ui.Key{ui.Key1, ui.Key2, ui.Key3, ui.Key4}
			for idx, dk := range digitKeys {
				slot := idx
				card.OverlayShortcut(0, dk, func() {
					if ps.ModelMenu.Query() != "" {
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
			viewH := modelMenuViewportHeightWithChrome(cardSize.Get().Height, currentChrome())
			return buildVisibleMenuWindow(a, ps, snap, mode.searchable, scroll.Y(), viewH)
		}, sameVisibleMenuWindow)
		rc.windowMemo = windowMemo
		rowRefsMemo := ui.NewMemoFunc(func() []visibleRowRef {
			return windowMemo.Get().refs
		}, slices.Equal)

		ui.Show(func() bool {
			_ = a.app.ModelCatalogRev()
			return len(a.app.Models()) == 0
		}, func() {
			overlay.MenuItem(overlay.MenuItemSpec{
				Key: "model-menu-add-provider", Icon: icons.Plus, Title: func() string { return readMsgs().ModelSettingsAddProvider() },
				OnClick: func() {
					a.closeModelMenuFor(ps)
					a.host.OpenProviderSettings()
				},
			})
		}, func() {
			ui.Show(func() bool { return len(snapMemo.Get().sections) == 0 }, func() {
				overlay.MenuEmpty(func() string { return readMsgs().ModelMenuEmpty() })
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
	overlay.Popover(spec)
}
