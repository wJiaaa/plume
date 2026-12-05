// market_filters.go 渲染 Electron 1:1 风格单行货架筛选条（「已安装」｜「全部分类」+ 各货架 + 溢出「更多」弹层）。
package market

import (
	"github.com/egoist/mygo/ui"

	stateext "plume/internal/app/state/extensions"
	coremarket "plume/internal/core/commands/market"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// BuildFilterBar 渲染单行筛选条：「已安装」（Blocks 图标）｜「全部分类」（LayoutGrid 图标）+ 货架签（超出收进「更多」）。
func BuildFilterBar(
	c *ui.Context, p theme.Palette, st *stateext.HubState, tab stateext.HubTab,
	shelves []string, installedLabel, allLabel, moreLabel, otherLabel string, maxInline int,
) {
	if st == nil {
		return
	}
	cur := st.Market.FilterFor(tab)
	shown := shelves
	if len(shown) <= 1 {
		shown = nil
	}
	if maxInline < 1 {
		maxInline = 5
	}
	visible := shown
	var overflow []string
	if len(shown) > maxInline {
		visible = shown[:maxInline]
		overflow = shown[maxInline:]
	}
	nameOf := func(cat string) string {
		if cat == coremarket.UnfiledCategory {
			return otherLabel
		}
		return cat
	}

	ui.Row(c.Key("market-filters-" + string(tab))).FillWidth().AlignItems(ui.Center).Gap(theme.Space4).Children(func() {
		buildFilterChip(c, p, "market-f-installed-"+string(tab), installedLabel, icons.Blocks, cur == stateext.FilterInstalled, func() {
			st.Market.ToggleFilter(tab, stateext.FilterInstalled)
		})
		ui.Box(c).Width(1).Height(16).Background(p.Line).Margin(0, theme.Space6).Shrink(0)
		buildFilterChip(c, p, "market-f-all-"+string(tab), allLabel, icons.LayoutGrid, cur == stateext.FilterAll, func() {
			st.Market.SetFilter(tab, stateext.FilterAll)
		})
		for _, cat := range visible {
			shelf := cat
			buildFilterChip(c, p, "market-f-shelf-"+string(tab)+"-"+shelf, nameOf(shelf), nil, cur == shelf, func() {
				st.Market.ToggleFilter(tab, shelf)
			})
		}
		if len(overflow) > 0 {
			moreText := moreLabel
			moreActive := false
			for _, cat := range overflow {
				if cur == cat {
					moreText = nameOf(cat)
					moreActive = true
					break
				}
			}
			btn := ui.ButtonBase(c.Key("market-f-more-"+string(tab))).Bind(&st.Market.MoreShelvesAnchor).
				Height(theme.HeightMD).Padding(0, theme.Space10).Radius(p.RBtn).
				Cursor(ui.CursorPointer).Label(moreText)
			bg, fg := ui.Transparent, p.InkMuted
			if moreActive {
				bg, fg = p.CardHover, p.Ink
			} else if btn.Hovered() {
				bg, fg = p.CardHover.Alpha(0.65), p.Ink
			}
			p.Hover(btn.Background(bg))
			btn.OnClick(func() { st.Market.ToggleMenu("more-shelves") })
			btn.Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(theme.Space4).Children(func() {
					ui.Text(c, moreText).FontSize(theme.FontSmall).TextColor(fg).SingleLine()
					ui.Icon(c, icons.MoreHorizontal).Size(13, 13).TextColor(fg).Shrink(0)
				})
			})
			if st.Market.OpenMenu == "more-shelves" {
				overlay.Popover(c, p, overlay.PopoverSpec{
					Key: "market-more-shelves-pop", AnchorHandle: st.Market.MoreShelvesAnchor,
					Placement: overlay.PlacementBottom, Align: overlay.AlignStart,
					Width: overlay.PopoverWidthCompact, MaxHeight: overlay.PopoverMaxHeight,
					HandleEscape: true, OnClose: st.Market.CloseMenu,
					Body: func(_ ui.Element) {
						for _, cat := range overflow {
							shelf := cat
							overlay.MenuItem(c, p, overlay.MenuItemSpec{
								Key: "market-more-" + shelf, Title: nameOf(shelf), Selected: cur == shelf,
								OnClick: func() {
									st.Market.ToggleFilter(tab, shelf)
								},
							})
						}
					},
				})
			}
		}
	})
}

func buildFilterChip(c *ui.Context, p theme.Palette, key, label string, icon *ui.SVG, active bool, onClick func()) {
	btn := ui.ButtonBase(c.Key(key)).Height(theme.HeightMD).Padding(0, theme.Space10).
		Radius(p.RBtn).Cursor(ui.CursorPointer).Label(label)
	bg, fg := ui.Transparent, p.InkMuted
	if active {
		bg, fg = p.CardHover, p.Ink
	} else if btn.Hovered() {
		bg, fg = p.CardHover.Alpha(0.65), p.Ink
	}
	p.Hover(btn.Background(bg))
	btn.OnClick(onClick)
	btn.Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
			if icon != nil {
				ui.Icon(c, icon).Size(13.5, 13.5).TextColor(fg).Shrink(0)
			}
			ui.Text(c, label).FontSize(theme.FontSmall).FontWeight(theme.WeightMedium).TextColor(fg).SingleLine()
		})
	})
}
