// view.go 渲染共享模型选择弹层主壳层（虚拟列表、信号驱动过滤、键盘导航与指针悬停协调）。
package modelpicker

import (
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/theme"
)

// BuildPopover 渲染与会话窗一致的模型选择弹层（搜索、左侧品牌筛选轨、按供应商分组折叠、品牌标与上下文大小）。
func BuildPopover(st *State, spec Spec) {
	if st == nil {
		return
	}
	st.ensureSignals()
	overlay.PopoverHost(st.openSig.Get, overlay.PopoverHostOptions{}, func() {
		buildPopoverOpen(st, spec)
	})
}

type popoverMode struct {
	searchable bool
	railed     bool
}

func buildPopoverOpen(st *State, spec Spec) {
	readOptions := func() []Option {
		if spec.Options != nil {
			return spec.Options()
		}
		return nil
	}
	readSelected := func() string {
		if spec.SelectedID != nil {
			return strings.TrimSpace(spec.SelectedID())
		}
		return ""
	}
	readFollowHint := func() string {
		if spec.FollowDefaultHint != nil {
			return strings.TrimSpace(spec.FollowDefaultHint())
		}
		return ""
	}

	selectedMemo := ui.NewMemo(readSelected)
	catalogMemo := ui.NewMemoFunc(func() pickerCatalog {
		return buildCatalog(readOptions(), selectedMemo.Get())
	}, nil)
	pointerGate := overlay.NewPointerHoverGate()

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

	if spec.Options == nil {
		buildPopoverCard(st, spec, popoverMode{}, selectedMemo, catalogMemo, pointerGate, readFollowHint)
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
	pointerGate *overlay.PointerHoverGate,
	readFollowHint func() string,
) {
	c := ui.Current()
	r := theme.Reader()
	scroll := st.EnsureScroll()
	readFollowLabel := func() string {
		if spec.FollowDefaultLabel != nil {
			return strings.TrimSpace(spec.FollowDefaultLabel())
		}
		return ""
	}
	readSpecLabel := func() string {
		if spec.Label != nil {
			return spec.Label()
		}
		return ""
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
		needle := kit.NormalizeModelSearch(query)
		followLabel := readFollowLabel()
		showFollow := followLabel != "" && pick == railPickAll &&
			(needle == "" || strings.Contains(kit.NormalizeModelSearch(followLabel), needle))
		selID := selectedMemo.Get()
		showOrphan := selID != "" && !cat.matchedSaved && pick == railPickAll &&
			(needle == "" || strings.Contains(kit.NormalizeModelSearch(selID), needle))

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

	hasEffort := func() bool {
		_, _, ok := resolveActiveEffort(spec.Effort)
		return ok
	}
	stepEffort := func(delta int) bool {
		return stepActiveEffort(spec.Effort, delta)
	}

	var cardSize ui.Reader[ui.Size]
	currentViewH := func() float32 {
		ef := ui.Untrack(hasEffort)
		if cardSize != nil {
			return viewportHeightFromCardWithEffort(cardSize.Peek().Height, mode.searchable, ef)
		}
		return viewportHeightFromCardWithEffort(0, mode.searchable, ef)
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
		placement = overlay.PlacementBottom
	}
	align := spec.Align
	if align == 0 {
		align = overlay.AlignEnd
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
		r:             r,
		c:             c,
		st:            st,
		popKey:        popKey,
		rowGroupLabel: rowGroupLabel,
		searchable:    mode.searchable,
		reduced:       spec.Reduced,
		selectedMemo:  selectedMemo,
		layoutMemo:    layoutMemo,
		activeSel:     activeSel,
		choose:        chooseReachable,
		moveActive:    moveActive,
		commitActive:  commitActive,
		stepEffort:    stepEffort,
		closeMenu:     closeMenu,
		pointerGate:   pointerGate,
		onRowHover: func(flatIdx int) {
			if st.Active != flatIdx || st.Keyed {
				st.SetActive(flatIdx, false)
			}
		},
	}

	popSpec := overlay.PopoverSpec{
		Key:          popKey,
		Anchor:       anchor,
		Column:       spec.ColumnHandle,
		Placement:    placement,
		Align:        align,
		Width:        menuW,
		Surface:      overlay.SurfaceMenu,
		Role:         ui.RoleMenu,
		Label:        readSpecLabel,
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
	if spec.Effort != nil {
		popSpec.NoFooterDivider = true
		popSpec.Footer = func() {
			buildPickerEffortFooter(rc, spec.Effort)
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
		if spec.Effort != nil {
			card.OverlayShortcut(0, ui.KeyLeft, func() {
				if st.querySig.Peek() == "" {
					stepEffort(-1)
				}
			})
			card.OverlayShortcut(0, ui.KeyRight, func() {
				if st.querySig.Peek() == "" {
					stepEffort(1)
				}
			})
		}
	}

	popSpec.Body = func(card ui.Element) {
		if cardSize == nil {
			cardSize = card.Size()
		}
		windowMemo := ui.NewMemoFunc(func() visibleWindow {
			snap := layoutMemo.Get()
			viewH := viewportHeightFromCardWithEffort(cardSize.Get().Height, mode.searchable, hasEffort())
			return buildVisibleWindow(snap, popKey, scroll.Y(), viewH)
		}, sameVisibleWindow)

		ui.Show(func() bool {
			return len(layoutMemo.Get().layout.items) == 0
		}, func() {
			overlay.MenuEmpty(locales.ModelMenuEmpty())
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
					overlay.MenuSeparator()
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

	overlay.Popover(popSpec)
}

func buildPickerEffortFooter(rc *pickerRenderCtx, eff *EffortSpec) {
	if eff == nil || eff.Options == nil {
		return
	}
	stopKeyMemo := ui.NewMemo(func() string {
		opts, _, ok := resolveActiveEffort(eff)
		if !ok {
			return ""
		}
		var b strings.Builder
		for i, opt := range opts {
			if i > 0 {
				b.WriteByte('|')
			}
			b.WriteString(strings.TrimSpace(opt.ID))
		}
		return b.String()
	})
	palRed := theme.ReducedOf(rc.r)
	readRed := func() bool { return rc.reduced || palRed() }

	ui.DynamicOn(stopKeyMemo.Get, func(stopKey string) {
		if stopKey == "" {
			return
		}
		opts := ui.Untrack(eff.Options)
		if len(opts) <= 1 {
			return
		}
		stops := make([]overlay.EffortStop, len(opts))
		for i, item := range opts {
			opt := item
			id := strings.TrimSpace(opt.ID)
			lblFn := opt.Label
			if lblFn == nil {
				lblFn = func() string { return id }
			}
			stops[i] = overlay.EffortStop{
				ID:    id,
				Label: lblFn,
				IsOff: opt.IsOff,
			}
		}
		overlay.BuildEffortFooter(overlay.EffortFooterSpec{
			Key:         rc.popKey + "-effort",
			Title:       locales.EffortTitle,
			SliderLabel: func() string { return rc.msgs().EffortSliderLabel() },
			Stops:       stops,
			CurrentIndex: func() int {
				_, idx, _ := resolveActiveEffort(eff)
				return idx
			},
			Reduced: readRed,
			OnSelect: func(_ int, id string) {
				if eff.OnSelect != nil {
					eff.OnSelect(id)
				}
			},
		})
	})
}
