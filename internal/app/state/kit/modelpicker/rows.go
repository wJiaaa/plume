// rows.go 渲染共享模型选择器的顶部搜索条、左侧品牌筛选轨、供应商折叠分组头及单条模型行。
package modelpicker

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func buildSearchBar(
	c *ui.Context,
	p theme.Palette,
	m locales.Messages,
	st *State,
	popKey string,
	layout pickerLayout,
	viewH float32,
	choose func(optIdx int),
) {
	reachable := layout.reachable
	resetList := func() {
		st.PrevQuery = ""
		st.Active = 0
		st.Scroll.Y = 0
	}
	kit.BuildPopoverSearchBarEx(c, p, kit.PopoverSearchBarSpec{
		BarKey:      popKey + "-search-bar",
		InputKey:    popKey + "-search-input",
		ClearKey:    popKey + "-search-clear",
		Query:       &st.Query,
		Handle:      &st.SearchHandle,
		Placeholder: m.ModelMenuSearchPlaceholder(),
		ClearLabel:  m.ModelMenuClearSearch(),
		FontSize:    14,
		AutoFocus:   st.Open,
		OnClear:     resetList,
		OnKey: func(k ui.TextKey) bool {
			if k.Mods != 0 {
				return false
			}
			cur := clampActive(st.Active, len(reachable))
			switch k.Key {
			case ui.KeyDown:
				if len(reachable) > 0 {
					st.Active = (cur + 1) % len(reachable)
					st.Keyed = true
					scrollActiveIntoView(st, layout, viewH)
				}
				return true
			case ui.KeyUp:
				if len(reachable) > 0 {
					st.Active = (cur + len(reachable) - 1) % len(reachable)
					st.Keyed = true
					scrollActiveIntoView(st, layout, viewH)
				}
				return true
			case ui.KeyEnter:
				if cur >= 0 && cur < len(reachable) {
					choose(reachable[cur])
				}
				return true
			case ui.KeyEscape:
				if k.Text() != "" {
					k.SetText("")
					st.Query = ""
					resetList()
					return true
				}
				return false
			}
			return false
		},
	})
}

func buildBrandRail(c *ui.Context, p theme.Palette, m locales.Messages, st *State, popKey string, houses []kit.ModelBrand, pick string) {
	ui.Column(c.Key(popKey+"-rail")).Width(38).Shrink(0).FillHeight().BorderWidth(0, 1, 0, 0).BorderColor(p.LineFloat).Children(func() {
		anim.NativeScroll(c, p, popKey+"-rail-scroll", nil, anim.NativeScrollOptions{
			Reduced:       p.Reduced,
			HideScrollbar: true,
			GuardNested:   true,
		}, func() {
			ui.Column(c).FillWidth().Padding(6).Gap(2).AlignItems(ui.Center).Children(func() {
				buildRailButton(c, p, st, popKey+"-rail-all", m.ModelMenuAll(), pick == railPickAll, func(fg ui.Color) {
					ui.Icon(c, icons.Grid2x2).Size(15, 15).TextColor(fg)
				}, func() {
					st.Pick = railPickAll
				})
				ui.Box(c).Margin(4, 0).Size(20, 1).Shrink(0).Background(p.LineFloat)
				for _, house := range houses {
					h := house
					buildRailButton(c, p, st, popKey+"-rail-"+string(h), kit.BrandDisplayName(m, h), pick == string(h), func(_ ui.Color) {
						kit.BuildModelBrandIcon(c, h, 16, p)
					}, func() {
						st.Pick = string(h)
					})
				}
			})
		})
	})
}

func buildRailButton(c *ui.Context, p theme.Palette, st *State, key, label string, active bool, icon func(fg ui.Color), onPress func()) {
	btn := ui.ButtonBase(c.Key(key)).Size(26, 26).Radius(p.RBtn).Center().
		Cursor(ui.CursorPointer).Label(label).Tooltip(label)
	bg := ui.Transparent
	fg := p.InkFaint
	if active || btn.Hovered() {
		bg = p.CardHover
		fg = p.Ink
	}
	p.Hover(btn.Background(bg))
	fg = p.AnimateColor(btn, "fg", fg, anim.HoverFadeAnimation())
	btn.Children(func() { icon(fg) })
	if btn.Clicked() {
		onPress()
		st.Active = 0
		st.Scroll.Y = 0
		st.SearchHandle.Focus(c)
	}
}

func buildSectionHead(c *ui.Context, p theme.Palette, st *State, popKey string, g pickerGroup, folded bool, rowRadius float32, reduced bool) {
	title := g.provider
	if title == "" {
		title = locales.In(c.Locale()).ModelBrandOther()
	}
	head := ui.ButtonBase(c.Key(popKey+"-sec-"+title)).FillWidth().Height(pickerSectionHeadH).
		Padding(0, 8).Gap(6).Radius(rowRadius).AlignItems(ui.Center).
		Cursor(ui.CursorPointer).Expanded(!folded)
	color := p.InkFaint
	bg := ui.Transparent
	if head.Hovered() {
		color = p.InkMuted
		bg = p.CardHover
	}
	color = p.AnimateColor(head, "color", color, anim.HoverFadeAnimation())
	p.Hover(head.Background(bg))
	head.Children(func() {
		anim.RotatingChevron(c, !folded, 11, color, 0, reduced)
		ui.Text(c, title).FontSize(12).TextColor(color).SingleLine().Grow(1).MinWidth(0)
		ui.Text(c, fmt.Sprintf("%d", len(g.indices))).FontSize(12).TextColor(color).FontFeatures("tnum").Shrink(0)
	})
	if head.Clicked() {
		if st.Collapsed == nil {
			st.Collapsed = map[string]bool{}
		}
		st.Collapsed[g.provider] = !folded
	}
}

func rowBackground(p theme.Palette, selected, isActive, hovered, useActive bool) ui.Color {
	if useActive {
		switch {
		case selected && isActive:
			return p.Accent.Alpha(0.20)
		case selected:
			return p.Accent.Alpha(0.12)
		case isActive:
			return p.CardHover
		}
		return ui.Transparent
	}
	switch {
	case selected && hovered:
		return p.Accent.Alpha(0.20)
	case selected:
		return p.Accent.Alpha(0.12)
	case hovered:
		return p.CardHover
	}
	return ui.Transparent
}

func buildSpecialRow(
	c *ui.Context,
	p theme.Palette,
	st *State,
	key, groupLabel, title, hint string,
	selected bool,
	flatIdx, activeIdx int,
	topGap float32,
	searchable, pointerMoved bool,
	rowRadius float32,
) bool {
	accessLabel := title
	if groupLabel != "" {
		accessLabel = groupLabel + " · " + title
	}
	row := ui.ButtonBase(c.Key(key)).FillWidth().Height(pickerRowHeight).Radius(rowRadius).
		Padding(0, 10, 0, 8).AlignItems(ui.Center).Cursor(ui.CursorPointer).
		Role(ui.RoleMenuItem).Label(accessLabel)
	if topGap > 0 {
		row.Margin(topGap, 0, 0, 0)
	}
	hovered := row.Hovered()
	if pointerMoved && hovered {
		if st.Active != flatIdx {
			st.Active = flatIdx
			c.Invalidate()
		}
		st.Keyed = false
		activeIdx = flatIdx
	}
	isActive := (searchable || st.Keyed) && flatIdx == activeIdx
	p.Hover(row.Background(rowBackground(p, selected, isActive, hovered, searchable || st.Keyed)))
	row.Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).MinWidth(0).Children(func() {
			ui.Box(c).Width(18).Shrink(0).Center().Children(func() {
				ui.Icon(c, icons.Sparkles).Size(13.5, 13.5).TextColor(p.InkMuted)
			})
			ui.Text(c, title).FontSize(14).TextColor(p.Ink).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
			if h := strings.TrimSpace(hint); h != "" {
				ui.Text(c, h).FontSize(12).TextColor(p.InkFaint).SingleLine().Ellipsis("…").MaxWidth(130).Shrink(1)
			}
			if selected {
				ui.Icon(c, icons.Check).Size(13, 13).TextColor(p.Accent).Shrink(0)
			}
		})
	})
	return row.Clicked()
}

func buildModelRow(
	c *ui.Context,
	p theme.Palette,
	st *State,
	popKey, groupLabel string,
	opt Option,
	brand kit.ModelBrand,
	selectedID string,
	optionIdx, flatIdx, activeIdx int,
	topGap float32,
	searchable, pointerMoved bool,
	clashes map[string]bool,
	rowRadius float32,
	reduced bool,
) bool {
	title := optionTitle(opt)
	displayLabel := title
	if clashes[strings.ToLower(title)] && strings.TrimSpace(opt.Provider) != "" {
		displayLabel = title + " · " + strings.TrimSpace(opt.Provider)
	}
	accessLabel := title
	if groupLabel != "" {
		accessLabel = groupLabel + " · " + title
	}
	selected := strings.TrimSpace(opt.ID) == selectedID
	key := fmt.Sprintf("%s-row-%d", popKey, optionIdx)

	row := ui.ButtonBase(c.Key(key)).FillWidth().Height(pickerRowHeight).Radius(rowRadius).
		AlignItems(ui.Center).Cursor(ui.CursorPointer).
		Role(ui.RoleMenuItem).Label(accessLabel)
	if topGap > 0 {
		row.Margin(topGap, 0, 0, 0)
	}
	hovered := row.Hovered()
	if pointerMoved && hovered {
		if st.Active != flatIdx {
			st.Active = flatIdx
			c.Invalidate()
		}
		st.Keyed = false
		activeIdx = flatIdx
	}
	isActive := (searchable || st.Keyed) && flatIdx == activeIdx
	p.Hover(row.Background(rowBackground(p, selected, isActive, hovered, searchable || st.Keyed)))

	row.Children(func() {
		ui.Row(c).Grow(1).MinWidth(0).FillHeight().Padding(0, 4, 0, 8).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Box(c).Width(18).Shrink(0).Center().Children(func() {
				kit.BuildModelBrandIcon(c, brand, 14, p)
			})
			anim.PlumeScrollText(c, key+"-name", displayLabel, 14, 400, p.Ink, hovered, reduced)
		})
		win := strings.TrimSpace(opt.Window)
		if win != "" || selected {
			ui.Row(c).FillHeight().Shrink(0).Padding(0, 10, 0, 8).Gap(6).AlignItems(ui.Center).Children(func() {
				if win != "" {
					ui.Text(c, win).Font("monospace").FontSize(12).TextColor(p.InkFaint)
				}
				if selected {
					ui.Icon(c, icons.Check).Size(13, 13).TextColor(p.Accent).Shrink(0)
				}
			})
		}
	})
	return row.Clicked()
}
