// market_filters.go 渲染 Electron 1:1 风格单行货架筛选条（「已安装」｜「全部分类」+ 各货架 + 溢出「更多」弹层）。
package market

import (
	"github.com/egoist/mygo/ui"

	stateext "plume/internal/app/state/extensions"
	coremarket "plume/internal/core/commands/market"
	"plume/internal/ui/atoms/action"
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
			buildFilterChip(c, p, "market-f-shelf-"+string(tab)+"-"+shelf, nameOf(shelf), shelfIconFor(shelf), cur == shelf, func() {
				st.Market.ToggleFilter(tab, shelf)
			})
		}
		if len(overflow) > 0 {
			moreText := moreLabel
			moreIcon := icons.MoreHorizontal
			moreActive := false
			for _, cat := range overflow {
				if cur == cat {
					moreText = nameOf(cat)
					moreIcon = shelfIconFor(cat)
					moreActive = true
					break
				}
			}
			btn := ui.ButtonBase(c.Key("market-f-more-"+string(tab))).Bind(&st.Market.MoreShelvesAnchor).
				Height(theme.HeightForm).Padding(0, 14).Radius(16).
				Cursor(ui.CursorPointer).Label(moreText)
			bg, fg, icFg, weight := ui.Transparent, p.InkMuted, p.Icon, theme.WeightRegular
			if moreActive {
				bg, fg, icFg, weight = p.CardHover, p.Ink, p.Ink, theme.WeightMedium
			} else if btn.Hovered() {
				bg, fg, icFg = p.CardHover.Alpha(0.6), p.Ink, p.Ink
			}
			p.Hover(btn.Background(bg))
			btn.OnClick(func() { st.Market.ToggleMenu("more-shelves") })
			moreHov := btn.Hovered() || st.Market.OpenMenu == "more-shelves"
			btn.Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
					action.AnimatedIcon(c, "market-f-more-ico-"+string(tab), moreIcon, 15, icFg, moreHov, p.Reduced)
					ui.Text(c, moreText).FontSize(marketFontLabel).FontWeight(weight).TextColor(fg).SingleLine()
					action.AnimatedIcon(c, "market-f-more-chev-"+string(tab), icons.ChevronDown, 13, p.IconMuted, moreHov, p.Reduced)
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
								Key: "market-more-" + shelf, Title: nameOf(shelf), Icon: shelfIconFor(shelf), Selected: cur == shelf,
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
	btn := ui.ButtonBase(c.Key(key)).Height(theme.HeightForm).Padding(0, 14).
		Radius(16).Cursor(ui.CursorPointer).Label(label)
	bg, fg, icFg, weight := ui.Transparent, p.InkMuted, p.Icon, theme.WeightRegular
	if active {
		bg, fg, icFg, weight = p.CardHover, p.Ink, p.Ink, theme.WeightMedium
	} else if btn.Hovered() {
		bg, fg, icFg = p.CardHover.Alpha(0.6), p.Ink, p.Ink
	}
	p.Hover(btn.Background(bg))
	btn.OnClick(onClick)
	btn.Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
			if icon != nil {
				action.AnimatedIcon(c, key+"-ico", icon, 15, icFg, btn.Hovered(), p.Reduced)
			}
			ui.Text(c, label).FontSize(marketFontLabel).FontWeight(weight).TextColor(fg).SingleLine()
		})
	})
}

// shelfIconFor 按货架名返回与 Electron SHELF_ICONS 一致的矢量图标，未匹配时回退 Shapes。
func shelfIconFor(name string) *ui.SVG {
	switch name {
	case "开发":
		return icons.Code2
	case "工作流":
		return icons.Workflow
	case "工具":
		return icons.Wrench
	case "连接":
		return icons.Cable
	case "外观":
		return icons.Paintbrush
	case "游戏":
		return icons.Gamepad2
	case "浏览器":
		return icons.Globe
	case "搜索":
		return icons.Search
	case "文档":
		return icons.FileText
	case "数据":
		return icons.Database
	case "设计":
		return icons.Palette
	case "办公":
		return icons.Briefcase
	case "协作":
		return icons.Users
	case "思考":
		return icons.Lightbulb
	case "科研":
		return icons.FlaskConical
	case "云与运维":
		return icons.Cloud
	case "安全":
		return icons.Shield
	case "媒体":
		return icons.Image
	case "本机":
		return icons.Monitor
	default:
		return icons.Shapes
	}
}
