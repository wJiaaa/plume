// market_filters.go 渲染 Electron 1:1 风格单行货架筛选条（「已安装」｜「全部分类」+ 各货架 + 溢出「更多」弹层）。
package market

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	stateext "plume/internal/app/state/extensions"
	coremarket "plume/internal/core/commands/market"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// BuildTabFilterBar 按当前一级分类提取货架名并根据视口宽度自适应计算内联货架数后渲染筛选条。
func BuildTabFilterBar(p theme.Palette, st *stateext.HubState, installedLabel, allLabel, moreLabel, otherLabel string) {
	if st == nil {
		return
	}
	sig, _ := AcquireHubSignals(st)
	ui.Dynamic(func() {
		tab := sig.ActiveTab.Get()
		buildTabFilterBarDynamic(p, st, sig, tab, true, installedLabel, allLabel, moreLabel, otherLabel)
	})
}

// BuildTabFilterBarFor 为指定一级分类渲染筛选条；interactive 为 false（滑轨退场层）时跳过共享句柄绑定与弹层渲染。
func BuildTabFilterBarFor(p theme.Palette, st *stateext.HubState, tab stateext.HubTab, interactive bool, installedLabel, allLabel, moreLabel, otherLabel string) {
	if st == nil {
		return
	}
	sig, _ := AcquireHubSignals(st)
	normTab := stateext.NormalizeHubTab(tab)
	ui.Dynamic(func() {
		buildTabFilterBarDynamic(p, st, sig, normTab, interactive, installedLabel, allLabel, moreLabel, otherLabel)
	})
}

func buildTabFilterBarDynamic(
	p theme.Palette, st *stateext.HubState, sig *HubSignals, tab stateext.HubTab, interactive bool,
	installedLabel, allLabel, moreLabel, otherLabel string,
) {
	vw := sig.ViewWidth.Get()
	_ = sig.Rev.Get()
	kind := coremarket.KindPlugin
	switch stateext.NormalizeHubTab(tab) {
	case stateext.TabSkills:
		kind = coremarket.KindSkill
	case stateext.TabConnectors:
		kind = coremarket.KindConnector
	}
	shelves := coremarket.Shelves(coremarket.EntriesByKind(st.Market.Catalog.Entries, kind))
	names := make([]string, 0, len(shelves))
	for _, sh := range shelves {
		names = append(names, sh.Category)
	}
	maxInline := 5
	if vw > 0 && vw < 760 {
		maxInline = 2
	} else if vw > 0 && vw < 960 {
		maxInline = 4
	}
	buildFilterBarWithSignals(p, st, sig, tab, names, installedLabel, allLabel, moreLabel, otherLabel, maxInline, interactive)
}

// BuildFilterBar 渲染单行筛选条：「已安装」（Blocks 图标）｜「全部分类」（LayoutGrid 图标）+ 货架签（超出收进「更多」）。
func BuildFilterBar(
	p theme.Palette, st *stateext.HubState, tab stateext.HubTab,
	shelves []string, installedLabel, allLabel, moreLabel, otherLabel string, maxInline int,
) {
	if st == nil {
		return
	}
	sig, _ := AcquireHubSignals(st)
	buildFilterBarWithSignals(p, st, sig, tab, shelves, installedLabel, allLabel, moreLabel, otherLabel, maxInline, true)
}

func buildFilterBarWithSignals(
	p theme.Palette, st *stateext.HubState, sig *HubSignals, tab stateext.HubTab,
	shelves []string, installedLabel, allLabel, moreLabel, otherLabel string, maxInline int, interactive bool,
) {
	filterSig := sig.FilterSignal(tab)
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

	ui.Row().Key("market-filters-"+string(tab)).Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(theme.Space4)).Children(func() {
		buildFilterChip(p, "market-f-installed-"+string(tab), installedLabel, icons.Blocks,
			func() bool { return filterSig.Get() == stateext.FilterInstalled },
			func() {
				if interactive {
					st.Market.ToggleFilter(tab, stateext.FilterInstalled)
					sig.SyncFromState()
				}
			},
		)
		ui.Box().Style(style.Width(1), style.Height(16), style.Background(p.Line), style.Margin(0, theme.Space6), style.NoShrink(true))
		buildFilterChip(p, "market-f-all-"+string(tab), allLabel, icons.LayoutGrid,
			func() bool { return filterSig.Get() == stateext.FilterAll },
			func() {
				if interactive {
					st.Market.SetFilter(tab, stateext.FilterAll)
					sig.SyncFromState()
				}
			},
		)
		for _, cat := range visible {
			shelf := cat
			buildFilterChip(p, "market-f-shelf-"+string(tab)+"-"+shelf, nameOf(shelf), shelfIconFor(shelf),
				func() bool { return filterSig.Get() == shelf },
				func() {
					if interactive {
						st.Market.ToggleFilter(tab, shelf)
						sig.SyncFromState()
					}
				},
			)
		}
		if len(overflow) > 0 {
			buildOverflowShelvesButton(p, st, sig, tab, filterSig, overflow, moreLabel, nameOf, interactive)
		}
	})
}

func buildOverflowShelvesButton(
	p theme.Palette, st *stateext.HubState, sig *HubSignals, tab stateext.HubTab,
	filterSig *ui.Signal[string], overflow []string, moreLabel string, nameOf func(string) string, interactive bool,
) {
	activeCat := func() (string, bool) {
		cur := filterSig.Get()
		for _, cat := range overflow {
			if cur == cat {
				return cat, true
			}
		}
		return "", false
	}
	moreActiveFn := func() bool { _, ok := activeCat(); return ok }
	hoveredSig := ui.NewSignal(false)
	moreHovFn := func() bool { return interactive && (hoveredSig.Get() || sig.OpenMenu.Get() == "more-shelves") }

	btn := ui.ButtonBase().Key("market-f-more-"+string(tab)).Group().Style(
		style.Height(theme.HeightForm), style.Padding(0, 14), style.Radius(16),
		style.Cursor(style.CursorPointer), style.Background(style.Transparent),
		style.Hover(style.Background(p.CardHover.Alpha(0.6))),
		style.When(moreActiveFn, style.Background(p.CardHover)),
		theme.HoverAttr(p.Animating),
	).Label(moreLabel)
	if interactive {
		btn.Ref(&st.Market.MoreShelvesAnchor)
		btn.OnHover(hoveredSig.Set)
		btn.OnClick(func() { st.Market.ToggleMenu("more-shelves"); sig.SyncFromState() })
	}
	btn.Children(func() {
		ui.Row().Style(style.Align(style.Center), style.Gap(theme.Space6)).Children(func() {
			ui.Dynamic(func() {
				cat, active := activeCat()
				moreText, moreIcon := moreLabel, icons.MoreHorizontal
				if active {
					moreText, moreIcon = nameOf(cat), shelfIconFor(cat)
				}
				ui.Box().Style(
					style.TextColor(p.Icon), style.GroupHover(style.TextColor(p.Ink)),
					style.When(active, style.TextColor(p.Ink)),
				).Children(func() {
					action.AnimatedIcon("market-f-more-ico-"+string(tab), moreIcon, 15, style.Color{}, moreHovFn, p.Reduced)
				})
				weight := theme.WeightRegular
				if active {
					weight = theme.WeightMedium
				}
				ui.Text(moreText).Style(
					style.FontSize(marketFontLabel), style.FontWeight(style.Weight(weight)),
					style.TextColor(p.InkMuted), style.GroupHover(style.TextColor(p.Ink)),
					style.When(active, style.TextColor(p.Ink)), style.SingleLine(true),
				)
				action.DropdownChevron("market-f-more-chev-"+string(tab), func() bool { return sig.OpenMenu.Get() == "more-shelves" }, 13, p.IconMuted, p.Reduced)
			})
		})
	})

	if !interactive {
		return
	}
	overlay.PopoverHost(p, func() bool { return sig.OpenMenu.Get() == "more-shelves" }, overlay.PopoverHostOptions{}, func() {
		cur := filterSig.Peek()
		overlay.Popover(p, overlay.PopoverSpec{
			Key: "market-more-shelves-pop", Anchor: st.Market.MoreShelvesAnchor,
			Placement: overlay.PlacementBottom, Align: overlay.AlignStart,
			Width: overlay.PopoverWidthCompact, MaxHeight: overlay.PopoverMaxHeight,
			HandleEscape: true, OnClose: func() { st.Market.CloseMenu(); sig.SyncFromState() },
			Body: func(_ ui.Element) {
				ui.Column().Style(style.Width(style.Fill), style.Gap(2)).Children(func() {
					for _, cat := range overflow {
						shelf := cat
						overlay.MenuItem(p, overlay.MenuItemSpec{
							Key: "market-more-" + shelf, Title: nameOf(shelf), Icon: shelfIconFor(shelf),
							Selected: cur == shelf, ReserveCheckSlot: true,
							OnClick: func() { st.Market.ToggleFilter(tab, shelf); sig.SyncFromState() },
						})
					}
				})
			},
		})
	})
}

func buildFilterChip(p theme.Palette, key, label string, icon *ui.SVG, activeFn func() bool, onClick func()) {
	btn := ui.ButtonBase().Key(key).Group().Style(
		style.Height(theme.HeightForm), style.Padding(0, 14), style.Radius(16),
		style.Cursor(style.CursorPointer), style.Background(style.Transparent),
		style.Hover(style.Background(p.CardHover.Alpha(0.6))),
		style.When(activeFn, style.Background(p.CardHover)),
		theme.HoverAttr(p.Animating),
	).Label(label)
	btn.OnClick(onClick)
	btn.Children(func() {
		ui.Row().Style(style.Align(style.Center), style.Gap(theme.Space6)).Children(func() {
			if icon != nil {
				ui.Box().Style(
					style.TextColor(p.Icon), style.GroupHover(style.TextColor(p.Ink)),
					style.When(activeFn, style.TextColor(p.Ink)),
				).Children(func() {
					action.AnimatedIconGroup(key+"-ico", icon, 15, style.Color{}, p.Reduced)
				})
			}
			ui.Text(label).Style(
				style.FontSize(marketFontLabel), style.FontWeight(style.Weight(theme.WeightRegular)),
				style.TextColor(p.InkMuted), style.GroupHover(style.TextColor(p.Ink)),
				style.When(activeFn, style.FontWeight(style.Weight(theme.WeightMedium)), style.TextColor(p.Ink)),
				style.SingleLine(true),
			)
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
