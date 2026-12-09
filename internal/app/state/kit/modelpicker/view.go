// view.go 渲染共享模型选择弹层主壳层（虚拟列表、信号驱动过滤、键盘导航与指针悬停协调）。
package modelpicker

import (
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

// BuildPopover 渲染与会话窗一致的模型选择弹层（搜索、左侧品牌筛选轨、按供应商分组折叠、品牌标与上下文大小）。
func BuildPopover(st *State, spec Spec) {
	if st == nil {
		return
	}
	st.ensureSignals()
	ui.Show(st.openSig.Get, func() {
		buildPopoverOpen(st, spec)
	})
}

type popoverMode struct {
	searchable bool
	railed     bool
}

func buildPopoverOpen(st *State, spec Spec) {
	readOptions := func() []Option {
		if spec.OptionsFunc != nil {
			return spec.OptionsFunc()
		}
		return spec.Options
	}
	readSelected := func() string {
		if spec.SelectedFunc != nil {
			return strings.TrimSpace(spec.SelectedFunc())
		}
		return strings.TrimSpace(spec.SelectedID)
	}
	readFollowHint := func() string {
		if spec.FollowDefaultHintFunc != nil {
			return strings.TrimSpace(spec.FollowDefaultHintFunc())
		}
		return strings.TrimSpace(spec.FollowDefaultHint)
	}

	selectedMemo := ui.NewMemo(readSelected)
	catalogMemo := ui.NewMemoFunc(func() pickerCatalog {
		return buildCatalog(readOptions(), selectedMemo.Get())
	}, nil)
	pointerGate := kit.NewPointerHoverGate()

	// 外部直接修改 QuerySignal 时自动同步字段并重置列表游标与滚动位置。
	ui.Watch(st.querySig.Get, func(next, _ string) {
		if st.Query != next || st.PrevQuery != next {
			st.Query = next
			st.PrevQuery = next
			pointerGate.LockKeyboard()
			st.SetActive(0, false)
			st.EnsureScroll().ScrollTo(0, 0)
		}
	})

	if spec.OptionsFunc == nil {
		cat := ui.Untrack(catalogMemo.Get)
		searchable := len(cat.options) >= pickerSearchFrom
		railed := searchable && len(cat.houses) >= 2
		buildPopoverCard(st, spec, popoverMode{searchable: searchable, railed: railed}, selectedMemo, catalogMemo, pointerGate, readFollowHint)
		return
	}

	ui.DynamicOn(func() popoverMode {
		cat := catalogMemo.Get()
		searchable := len(cat.options) >= pickerSearchFrom
		return popoverMode{searchable: searchable, railed: searchable && len(cat.houses) >= 2}
	}, func(mode popoverMode) {
		buildPopoverCard(st, spec, mode, selectedMemo, catalogMemo, pointerGate, readFollowHint)
	})
}

func buildPopoverCard(
	st *State,
	spec Spec,
	mode popoverMode,
	selectedMemo *ui.Memo[string],
	catalogMemo *ui.Memo[pickerCatalog],
	pointerGate *kit.PointerHoverGate,
	readFollowHint func() string,
) {
	c := ui.Current()
	r := theme.Reader()
	readReduced := func() bool { return spec.Reduced || r.Get().Reduced }
	scroll := st.EnsureScroll()
	readFollowLabel := func() string {
		if spec.FollowDefaultLabelFunc != nil {
			return strings.TrimSpace(spec.FollowDefaultLabelFunc())
		}
		return strings.TrimSpace(spec.FollowDefaultLabel)
	}
	readSpecLabel := func() string {
		if spec.LabelFunc != nil {
			return spec.LabelFunc()
		}
		return spec.Label
	}

	effectivePickMemo := ui.NewMemo(func() string {
		cat := catalogMemo.Get()
		return effectivePick(st.pickSig.Get(), mode.railed, cat.houses)
	})
	pickSel := ui.NewSelector(effectivePickMemo)

	housesMemo := ui.NewMemoFunc(func() []kit.ModelBrand {
		return catalogMemo.Get().houses
	}, slices.Equal)

	layoutMemo := ui.NewMemoFunc(func() pickerSnapshot {
		cat := catalogMemo.Get()
		pick := effectivePickMemo.Get()
		query := st.querySig.Get()
		_ = st.collapseRev.Get()

		baseGroups := cat.groups
		if pick != railPickAll {
			baseGroups = cat.byHouse[kit.ModelBrand(pick)]
		}
		shownGroups := filterGroups(cat.options, baseGroups, query)
		needle := normalizeSearch(query)
		followLabel := readFollowLabel()
		showFollow := followLabel != "" && pick == railPickAll &&
			(needle == "" || strings.Contains(normalizeSearch(followLabel), needle))
		selID := selectedMemo.Get()
		showOrphan := selID != "" && !cat.matchedSaved && pick == railPickAll &&
			(needle == "" || strings.Contains(normalizeSearch(selID), needle))

		opened := func(g pickerGroup) bool {
			return query != "" || !st.IsCollapsed(g.provider)
		}
		layout := buildPickerLayout(showFollow, showOrphan, shownGroups, opened)
		return pickerSnapshot{
			cat:         cat,
			shownGroups: shownGroups,
			layout:      layout,
			followLabel: followLabel,
			followHint:  readFollowHint(),
			selectedID:  selID,
		}
	}, nil)

	activeMemo := ui.NewMemo(func() int {
		return clampActive(st.activeSig.Get(), len(layoutMemo.Get().layout.reachable))
	})
	activeSel := ui.NewSelector(activeMemo)

	closeMenu := func() {
		st.Close()
		if spec.OnClose != nil {
			spec.OnClose()
		}
	}
	chooseReachable := func(optIdx int) {
		snap := layoutMemo.Peek()
		switch optIdx {
		case followDefaultOptionIdx:
			closeMenu()
			if spec.OnSelect != nil {
				spec.OnSelect("")
			}
		case orphanSelectedIdx:
			closeMenu()
		default:
			if optIdx >= 0 && optIdx < len(snap.cat.options) {
				id := strings.TrimSpace(snap.cat.options[optIdx].ID)
				closeMenu()
				if spec.OnSelect != nil {
					spec.OnSelect(id)
				}
			}
		}
	}

	var cardSize ui.Reader[ui.Size]
	currentViewH := func() float32 {
		if cardSize != nil {
			return viewportHeightFromCard(cardSize.Peek().Height, mode.searchable)
		}
		return viewportHeightFromCard(0, mode.searchable)
	}

	moveActive := func(delta int) {
		snap := layoutMemo.Peek()
		n := len(snap.layout.reachable)
		if n == 0 {
			return
		}
		cur := clampActive(st.Active, n)
		next := (cur + delta + n) % n
		pointerGate.LockKeyboard()
		st.SetActive(next, true)
		scrollActiveIntoView(st, snap.layout, currentViewH())
	}
	commitActive := func() {
		snap := layoutMemo.Peek()
		cur := clampActive(st.Active, len(snap.layout.reachable))
		if cur >= 0 && cur < len(snap.layout.reachable) {
			chooseReachable(snap.layout.reachable[cur])
		}
	}

	menuW := pickerWideWidth
	if mode.railed {
		menuW = pickerRailWidth
	}
	placement := spec.Placement
	if placement == 0 {
		placement = kit.PopoverBottom
	}
	align := spec.Align
	if align == 0 {
		align = kit.PopoverAlignEnd
	}
	popKey := strings.TrimSpace(spec.Key)
	if popKey == "" {
		popKey = "shared-model-picker"
	}
	rowGroupLabel := readSpecLabel
	if spec.PlainRowLabel {
		rowGroupLabel = func() string { return "" }
	}
	anchor := st.Anchor
	if spec.AnchorOverride != nil {
		anchor = *spec.AnchorOverride
	}

	rc := &pickerRenderCtx{
		p:             r.Peek(),
		r:             r,
		c:             c,
		st:            st,
		popKey:        popKey,
		rowGroupLabel: rowGroupLabel,
		searchable:    mode.searchable,
		reduced:       spec.Reduced,
		readReduced:   readReduced,
		selectedMemo:  selectedMemo,
		layoutMemo:    layoutMemo,
		activeSel:     activeSel,
		choose:        chooseReachable,
		moveActive:    moveActive,
		commitActive:  commitActive,
		closeMenu:     closeMenu,
		pointerGate:   pointerGate,
		onRowHover: func(flatIdx int) {
			if st.Active != flatIdx || st.Keyed {
				st.SetActive(flatIdx, false)
			}
		},
	}

	popSpec := kit.PopoverSpec{
		Key:          popKey,
		Anchor:       anchor,
		Column:       spec.ColumnHandle,
		Placement:    placement,
		Align:        align,
		Width:        menuW,
		Surface:      kit.PopoverSurfaceMenu,
		Role:         ui.RoleMenu,
		Label:        ui.Untrack(readSpecLabel),
		ScrollState:  scroll,
		HandleEscape: true,
		OnClose:      closeMenu,
	}
	if mode.searchable {
		popSpec.Height = pickerMaxHeight
		popSpec.Header = func() {
			buildSearchBar(rc)
		}
	} else {
		popSpec.MaxHeight = pickerMaxHeight
	}
	if mode.railed {
		popSpec.Aside = func() {
			buildBrandRail(rc, housesMemo, pickSel)
		}
	}

	popSpec.OnCard = func(card ui.Element) {
		cardSize = card.Size()
		card.OnPointerMove(func(x, y float32) {
			pointerGate.ObserveMove(card, x, y)
		})
		card.OverlayShortcut(0, ui.KeyEscape, func() {
			if st.querySig.Peek() != "" {
				st.SetQuery("")
				return
			}
			closeMenu()
		})
		card.OverlayShortcut(0, ui.KeyDown, func() { moveActive(1) })
		card.OverlayShortcut(0, ui.KeyUp, func() { moveActive(-1) })
		card.OverlayShortcut(0, ui.KeyEnter, commitActive)
	}

	popSpec.Body = func(card ui.Element) {
		if cardSize == nil {
			cardSize = card.Size()
		}
		windowMemo := ui.NewMemoFunc(func() visibleWindow {
			snap := layoutMemo.Get()
			viewH := viewportHeightFromCard(cardSize.Get().Height, mode.searchable)
			return buildVisibleWindow(snap, popKey, scroll.Y(), viewH)
		}, sameVisibleWindow)

		ui.Show(func() bool {
			return len(layoutMemo.Get().layout.items) == 0
		}, func() {
			kit.PopoverMenuEmpty(locales.In(c.Locale()).ModelMenuEmpty())
		}, func() {
			ui.Box().Key(popKey+"-vspacer-top").Style(
				s.Width(s.Fill),
				s.Height(func() s.Length { return s.Px(windowMemo.Get().topSpacer) }),
			)
			ui.For(func() []visibleRow {
				return windowMemo.Get().rows
			}, func(row visibleRow) string {
				return row.key
			}, func(row visibleRow) {
				switch row.kind {
				case itemFollowDefault, itemOrphanSaved:
					buildSpecialRow(rc, row)
				case itemSeparator:
					kit.PopoverMenuSeparator()
				case itemSectionHead:
					buildSectionHead(rc, row)
				case itemModelRow:
					buildModelRow(rc, row)
				}
			})
			ui.Box().Key(popKey+"-vspacer-bot").Style(
				s.Width(s.Fill),
				s.Height(func() s.Length { return s.Px(windowMemo.Get().bottomSpacer) }),
			)
		})
	}

	kit.Popover(popSpec)
}
