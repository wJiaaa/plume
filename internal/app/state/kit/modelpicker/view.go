// view.go 渲染共享模型选择触发按钮与弹层主壳层（虚拟列表、键盘导航与指针悬停协调）。
package modelpicker

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// BuildBrandIcon 按模型 ID 与展示名渲染对应的厂商矢量图标（彩色或单色），供外部紧凑触发器复用。
func BuildBrandIcon(c *ui.Context, p theme.Palette, modelID, name string, size float32) ui.Element {
	return kit.BuildModelBrandIcon(c, kit.BrandOfModel(modelID, name), size, p)
}

// BuildTrigger 渲染标准设置行模型选择触发按钮：选中具体模型时附带对应品牌图标，跟随默认时简洁展示文案。
func BuildTrigger(c *ui.Context, p theme.Palette, st *State, spec TriggerSpec) ui.Element {
	if st == nil {
		return ui.Element{}
	}
	w := spec.Width
	if w <= 0 {
		w = 220
	}
	display := DisplayLabel(spec.SelectedID, spec.Options, spec.FollowDefaultLabel)
	brand, hasBrand := SelectedBrand(spec.SelectedID, spec.Options)
	label := spec.Label
	if label == "" {
		label = display
	}

	btn := ui.ButtonBase(c.Key(spec.Key)).Height(theme.HeightDefault).Width(w).
		Padding(0, theme.Space8, 0, theme.Space10).Radius(p.RBtn).
		AlignItems(ui.Center).Label(label).Expanded(st.Open).
		Disabled(spec.Disabled).Bind(&st.Anchor)
	if spec.Disabled {
		btn.Opacity(0.45)
	} else {
		btn.Cursor(ui.CursorPointer)
	}

	bg := p.Card
	borderCol := p.Line
	if st.Open {
		bg = p.CardHover
		borderCol = p.Accent.Alpha(theme.Lerp(0.45, 0.55, p.DarkMix))
	} else if !spec.Disabled && btn.Hovered() {
		bg = p.CardHover
	}
	p.Hover(btn.Background(bg).Border(1, borderCol))

	btn.Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space6).MinWidth(0).Children(func() {
			if hasBrand {
				ui.Box(c).Width(15).Shrink(0).Center().Children(func() {
					kit.BuildModelBrandIcon(c, brand, 13.5, p)
				})
			}
			ui.Text(c, display).FontSize(theme.FontControl).TextColor(p.Ink).
				SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
			ui.Icon(c, icons.ChevronDown).Size(14, 14).TextColor(p.InkMuted).Shrink(0)
		})
	})

	if !spec.Disabled {
		btn.OnClick(func() {
			if spec.OnClick != nil {
				spec.OnClick()
				return
			}
			st.Toggle()
		})
	}
	return btn
}

// BuildPopover 渲染与会话窗一致的模型选择弹层（搜索、左侧品牌筛选轨、按供应商分组折叠、品牌标与上下文大小）。
func BuildPopover(c *ui.Context, p theme.Palette, st *State, spec Spec) {
	if st == nil || !st.Open {
		return
	}
	m := locales.In(c.Locale())
	reduced := spec.Reduced || p.Reduced

	if st.Query != st.PrevQuery {
		st.PrevQuery = st.Query
		st.Active = 0
		st.Scroll.Y = 0
	}

	cat := buildCatalog(spec.Options, spec.SelectedID)
	total := len(spec.Options)
	searchable := total >= pickerSearchFrom
	railed := searchable && len(cat.houses) >= 2

	pick := st.Pick
	if pick == "" || !railed {
		pick = railPickAll
	} else if pick != railPickAll {
		found := false
		for _, h := range cat.houses {
			if string(h) == pick {
				found = true
				break
			}
		}
		if !found {
			pick = railPickAll
		}
	}
	st.Pick = pick

	baseGroups := cat.groups
	if pick != railPickAll {
		baseGroups = cat.byHouse[kit.ModelBrand(pick)]
	}
	shownGroups := filterGroups(spec.Options, baseGroups, st.Query)

	followLabel := strings.TrimSpace(spec.FollowDefaultLabel)
	needle := normalizeSearch(st.Query)
	showFollow := followLabel != "" && pick == railPickAll &&
		(needle == "" || strings.Contains(normalizeSearch(followLabel), needle))
	selectedID := strings.TrimSpace(spec.SelectedID)
	showOrphan := selectedID != "" && !cat.matchedSaved && pick == railPickAll &&
		(needle == "" || strings.Contains(normalizeSearch(selectedID), needle))

	opened := func(g pickerGroup) bool {
		return st.Query != "" || st.Collapsed == nil || !st.Collapsed[g.provider]
	}

	layout := buildPickerLayout(showFollow, showOrphan, shownGroups, opened)
	reachable := layout.reachable
	at := clampActive(st.Active, len(reachable))
	viewH := viewportHeight(c, &st.Scroll, searchable)
	if searchable {
		scrollActiveIntoView(st, layout, viewH)
	}

	closeMenu := func() {
		st.Close()
		if spec.OnClose != nil {
			spec.OnClose()
		}
	}
	chooseReachable := func(optIdx int) {
		switch optIdx {
		case followDefaultOptionIdx:
			closeMenu()
			if spec.OnSelect != nil {
				spec.OnSelect("")
			}
		case orphanSelectedIdx:
			closeMenu()
		default:
			if optIdx >= 0 && optIdx < len(spec.Options) {
				id := strings.TrimSpace(spec.Options[optIdx].ID)
				closeMenu()
				if spec.OnSelect != nil {
					spec.OnSelect(id)
				}
			}
		}
	}

	menuW := pickerWideWidth
	if railed {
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
	rowRadius := kit.PopoverRowRadius(p)

	anchor := st.Anchor
	if spec.AnchorOverride != nil {
		anchor = *spec.AnchorOverride
	}
	rowGroupLabel := spec.Label
	if spec.PlainRowLabel {
		rowGroupLabel = ""
	}
	popSpec := kit.PopoverSpec{
		Key:          popKey,
		AnchorHandle: anchor,
		ColumnHandle: spec.ColumnHandle,
		Placement:    placement,
		Align:        align,
		Width:        menuW,
		Surface:      kit.PopoverSurfaceMenu,
		Role:         ui.RoleMenu,
		Label:        spec.Label,
		ScrollState:  &st.Scroll,
		HandleEscape: true,
		OnClose:      closeMenu,
	}
	if searchable {
		popSpec.Height = pickerMaxHeight
		popSpec.Header = func() {
			buildSearchBar(c, p, m, st, popKey, layout, viewH, chooseReachable)
		}
	} else {
		popSpec.MaxHeight = pickerMaxHeight
	}
	if railed {
		popSpec.Aside = func() {
			buildBrandRail(c, p, m, st, popKey, cat.houses, pick)
		}
	}

	pointerMoved := false
	popSpec.OnCard = func(card ui.Element) {
		if px, py, over := card.PointerPosition(); over {
			if !st.PtrInit {
				st.LastPtr = ui.Point{X: px, Y: py}
				st.PtrInit = true
			} else if px != st.LastPtr.X || py != st.LastPtr.Y {
				st.LastPtr = ui.Point{X: px, Y: py}
				pointerMoved = true
			}
		}
		if card.OverlayShortcut(0, ui.KeyEscape) {
			if st.Query != "" {
				st.Query = ""
				st.PrevQuery = ""
				st.Active = 0
				st.Scroll.Y = 0
			} else {
				closeMenu()
			}
		}
		if len(reachable) > 0 {
			if card.OverlayShortcut(0, ui.KeyDown) {
				st.Active = (at + 1) % len(reachable)
				st.Keyed = true
				scrollActiveIntoView(st, layout, viewH)
			}
			if card.OverlayShortcut(0, ui.KeyUp) {
				st.Active = (at + len(reachable) - 1) % len(reachable)
				st.Keyed = true
				scrollActiveIntoView(st, layout, viewH)
			}
			if card.OverlayShortcut(0, ui.KeyEnter) {
				cur := clampActive(st.Active, len(reachable))
				if cur >= 0 && cur < len(reachable) {
					chooseReachable(reachable[cur])
				}
			}
		}
	}

	popSpec.Body = func(_ ui.Element) {
		if len(layout.items) == 0 {
			kit.PopoverMenuEmpty(c, m.ModelMenuEmpty(), p)
			return
		}
		active := clampActive(st.Active, len(reachable))
		scrollY := min(max(float32(0), layout.totalH-viewH), max(float32(0), st.Scroll.Y))
		startIdx, endIdx := visibleRange(layout.items, scrollY, viewH)
		if startIdx >= endIdx {
			if layout.totalH > 0 {
				ui.Box(c.Key(popKey + "-vspacer-empty")).FillWidth().Height(layout.totalH)
			}
			return
		}
		if topSpacer := layout.items[startIdx].top; topSpacer > 0 {
			ui.Box(c.Key(popKey + "-vspacer-top")).FillWidth().Height(topSpacer)
		}
		for i := startIdx; i < endIdx; i++ {
			item := layout.items[i]
			topGap := item.topGap
			if i == startIdx {
				topGap = 0
			}
			switch item.kind {
			case itemFollowDefault:
				if buildSpecialRow(c, p, st, popKey+"-default", rowGroupLabel, followLabel, spec.FollowDefaultHint, selectedID == "", item.flatIdx, active, topGap, searchable, pointerMoved, rowRadius) {
					chooseReachable(followDefaultOptionIdx)
				}
			case itemOrphanSaved:
				if buildSpecialRow(c, p, st, popKey+"-saved", rowGroupLabel, selectedID, "", true, item.flatIdx, active, topGap, searchable, pointerMoved, rowRadius) {
					chooseReachable(orphanSelectedIdx)
				}
			case itemSeparator:
				kit.PopoverMenuSeparator(c, p)
			case itemSectionHead:
				g := shownGroups[item.groupIdx]
				buildSectionHead(c, p, st, popKey, g, item.folded, rowRadius, reduced)
			case itemModelRow:
				opt := spec.Options[item.optionIdx]
				brand := cat.brands[item.optionIdx]
				if buildModelRow(c, p, st, popKey, rowGroupLabel, opt, brand, selectedID, item.optionIdx, item.flatIdx, active, topGap, searchable, pointerMoved, cat.clashes, rowRadius, reduced) {
					chooseReachable(item.optionIdx)
				}
			}
		}
		last := layout.items[endIdx-1]
		if bottomSpacer := max(float32(0), layout.totalH-(last.top+last.height)); bottomSpacer > 0 {
			ui.Box(c.Key(popKey + "-vspacer-bot")).FillWidth().Height(bottomSpacer)
		}
	}

	kit.Popover(c, p, popSpec)
}
