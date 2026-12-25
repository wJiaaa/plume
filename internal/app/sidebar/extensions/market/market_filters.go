// market_filters.go 渲染 Electron 1:1 风格单行货架筛选条（「已安装」｜「全部分类」+ 各货架 + 溢出「更多」弹层）。
package market

import (
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	stateext "plume/internal/app/state/extensions"
	coremarket "plume/internal/core/commands/market"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

type filterBarKey struct {
	tab        stateext.HubTab
	maxInline  int
	shelvesKey string
}

func computeFilterBarKey(st *stateext.HubState, sig *HubSignals, tab stateext.HubTab) filterBarKey {
	normTab := stateext.NormalizeHubTab(tab)
	vw := sig.ReadViewWidth()
	srcID := sig.SelectedSourceID.Get()
	_ = sig.Rev.Get()
	kind := coremarket.KindPlugin
	switch normTab {
	case stateext.TabSkills:
		kind = coremarket.KindSkill
	case stateext.TabConnectors:
		kind = coremarket.KindConnector
	}
	shelves := coremarket.Shelves(coremarket.EntriesByKindAndSource(st.Market.Catalog.Entries, kind, srcID))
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
	return filterBarKey{tab: normTab, maxInline: maxInline, shelvesKey: strings.Join(names, "\x00")}
}

// BuildTabFilterBarFor 为指定一级分类渲染筛选条；interactive 为 false（滑轨退场层）时跳过共享句柄绑定与弹层渲染；
// 可选 trailing 回调会在筛选条尾部渲染条件性辅助操作（如项目作用域切换与全部更新）。
func BuildTabFilterBarFor(st *stateext.HubState, tab stateext.HubTab, interactive bool, installedLabel, allLabel, moreLabel, otherLabel func() string, trailing ...func()) {
	if st == nil {
		return
	}
	sig, _ := AcquireHubSignals(st)
	normTab := stateext.NormalizeHubTab(tab)
	var extraTrailing func()
	if len(trailing) > 0 {
		extraTrailing = trailing[0]
	}
	ui.DynamicOn(func() filterBarKey {
		return computeFilterBarKey(st, sig, normTab)
	}, func(k filterBarKey) {
		var names []string
		if k.shelvesKey != "" {
			names = strings.Split(k.shelvesKey, "\x00")
		}
		buildFilterBarWithSignals(st, sig, k.tab, names, installedLabel, allLabel, moreLabel, otherLabel, k.maxInline, interactive, extraTrailing)
	})
}

// BuildFilterBar 渲染单行筛选条：「已安装」（Blocks 图标）｜「全部分类」（LayoutGrid 图标）+ 货架签（超出收进「更多」）。
func BuildFilterBar(
	st *stateext.HubState, tab stateext.HubTab,
	shelves []string, installedLabel, allLabel, moreLabel, otherLabel func() string, maxInline int,
) {
	if st == nil {
		return
	}
	sig, _ := AcquireHubSignals(st)
	buildFilterBarWithSignals(st, sig, tab, shelves, installedLabel, allLabel, moreLabel, otherLabel, maxInline, true, nil)
}

// BuildSourceFilterStrip 在用户配置了多个市场源时渲染紧凑的来源切换条（「全部源」+ 各已启用源），
// 默认仅含内置官方源时不占位渲染（零视觉噪音）。
func BuildSourceFilterStrip(st *stateext.HubState, interactive bool) {
	if st == nil {
		return
	}
	sig, _ := AcquireHubSignals(st)
	ui.DynamicOn(func() string {
		_ = sig.Rev.Get()
		if len(st.Market.Catalog.Sources) <= 1 {
			return ""
		}
		var b strings.Builder
		for i, src := range st.Market.Catalog.Sources {
			if !src.Enabled {
				continue
			}
			if i > 0 {
				b.WriteByte('|')
			}
			b.WriteString(src.ID)
			b.WriteByte(':')
			b.WriteString(src.Name)
		}
		return b.String()
	}, func(key string) {
		if key == "" {
			return
		}
		var enabled []coremarket.SourceStatus
		for _, src := range st.Market.Catalog.Sources {
			if src.Enabled {
				enabled = append(enabled, src)
			}
		}
		if len(enabled) <= 1 {
			return
		}
		items := make([]form.TabItem, 0, len(enabled)+1)
		items = append(items, form.TabItem{
			ID:    "",
			Key:   "market-src-filter-all",
			Label: locales.ExtMarketSourcesAll,
			Icon:  icons.Globe,
		})
		for _, src := range enabled {
			sid, sname := src.ID, src.Name
			items = append(items, form.TabItem{
				ID:    sid,
				Key:   "market-src-filter-" + sid,
				Label: func() string { return sname },
			})
		}
		ui.Box().Key("market-src-filter-wrap").Style(style.Width(style.Fill), style.Padding(theme.Space8, 0, 0, 0)).Children(func() {
			form.TabStrip(form.TabStripSpec{
				Key:        "market-src-filter-strip",
				Variant:    form.TabVariantGhostPill,
				Items:      items,
				Height:     theme.HeightSM,
				FontSize:   marketFontCaption,
				FontWeight: theme.WeightMedium,
				Gap:        theme.Space4,
				ItemPadX:   9,
				ReadOnly:   !interactive,
				ActiveID:   sig.SelectedSourceID.Get,
				OnSelect: func(id string) {
					if !interactive {
						return
					}
					st.Market.SetSelectedSource(id)
					sig.SyncFromState()
				},
			})
		})
	})
}

func buildFilterBarWithSignals(
	st *stateext.HubState, sig *HubSignals, tab stateext.HubTab,
	shelves []string, installedLabel, allLabel, moreLabel, otherLabel func() string, maxInline int, interactive bool, trailing func(),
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
			return readLabel(otherLabel)
		}
		return cat
	}

	items := make([]form.TabItem, 0, len(visible)+2)
	items = append(items,
		form.TabItem{
			ID:    stateext.FilterInstalled,
			Key:   "market-f-installed-" + string(tab),
			Label: labelReader(installedLabel),
			Icon:  icons.Blocks,
		},
		form.TabItem{
			ID:             stateext.FilterAll,
			Key:            "market-f-all-" + string(tab),
			Label:          labelReader(allLabel),
			Icon:           icons.LayoutGrid,
			LeadingDivider: true,
		},
	)
	for _, cat := range visible {
		shelf := cat
		items = append(items, form.TabItem{
			ID:    shelf,
			Key:   "market-f-shelf-" + string(tab) + "-" + shelf,
			Label: func() string { return nameOf(shelf) },
			Icon:  shelfIconFor(shelf),
		})
	}

	var moreBtnEl ui.Element
	isOverflowActive := func() bool {
		if len(overflow) == 0 {
			return false
		}
		cur := filterSig.Get()
		for _, cat := range overflow {
			if cur == cat {
				return true
			}
		}
		return false
	}

	form.TabStrip(form.TabStripSpec{
		Key:        "market-filters-" + string(tab),
		Variant:    form.TabVariantGhostPill,
		Items:      items,
		Height:     theme.HeightForm,
		FontSize:   marketFontLabel,
		FontWeight: theme.WeightMedium,
		Gap:        theme.Space4,
		ItemPadX:   11,
		FillWidth:  true,
		ReadOnly:   !interactive,
		ActiveID:   filterSig.Get,
		OnSelect: func(id string) {
			if !interactive {
				return
			}
			if id == stateext.FilterAll {
				st.Market.SetFilter(tab, stateext.FilterAll)
			} else {
				st.Market.ToggleFilter(tab, id)
			}
			sig.SyncFromState()
		},
		TrailingActiveAnchor: func() (ui.Element, bool) {
			if isOverflowActive() && moreBtnEl.Valid() {
				return moreBtnEl, true
			}
			return ui.Element{}, false
		},
		Trailing: func() {
			if len(overflow) > 0 {
				moreBtnEl = buildOverflowShelvesButton(st, sig, tab, filterSig, overflow, labelReader(moreLabel), nameOf, interactive)
			}
			if trailing != nil {
				trailing()
			}
		},
	})
}

func buildOverflowShelvesButton(
	st *stateext.HubState, sig *HubSignals, tab stateext.HubTab,
	filterSig *ui.Signal[string], overflow []string, moreLabel func() string, nameOf func(string) string, interactive bool,
) ui.Element {
	r := theme.Reader()
	isReduced := theme.ReducedOf(r)
	activeCat := func() (string, bool) {
		cur := filterSig.Get()
		for _, cat := range overflow {
			if cur == cat {
				return cat, true
			}
		}
		return "", false
	}
	moreActiveFn := func() bool {
		_, ok := activeCat()
		return ok
	}
	var openSig *ui.Signal[bool]
	menuOpenFn := func() bool { return false }
	if interactive {
		openSig = bindHubMenuOpen(st, sig, "more-shelves")
		menuOpenFn = openSig.Get
	}
	hoveredSig := ui.NewSignal(false)
	moreHovFn := func() bool { return interactive && (hoveredSig.Get() || menuOpenFn()) }

	moreSpec := primitive.ClickableBoxSpec{
		Key:          "market-f-more-" + string(tab),
		Label:        moreLabel,
		Tone:         primitive.ToneBare,
		CustomRadius: 16,
		Height:       theme.HeightForm,
		Padding:      style.Padding(0, 11),
		ExtraStyle: []style.Attr{
			theme.StyleOf(r, func(cur theme.Palette) style.Attr {
				if moreActiveFn() {
					return style.Of(style.Background(style.Transparent), ui.Animate(nil))
				}
				return style.Of(
					style.Background(style.Transparent),
					style.Hover(style.Background(cur.Ink.Alpha(theme.Lerp(0.04, 0.06, cur.DarkMix)))),
					theme.HoverAttr(cur.Animating || isReduced()),
				)
			}),
		},
		Children: func(_ primitive.InteractiveState) {
			ui.Row().Style(style.Align(style.Center), style.Gap(theme.Space6)).Children(func() {
				ui.Box().Style(theme.StyleOf(r, func(cur theme.Palette) style.Attr {
					return style.Of(
						style.TextColor(cur.Icon),
						style.GroupHover(style.TextColor(cur.Ink)),
						style.When(moreActiveFn, style.TextColor(cur.Ink)),
						theme.HoverWithAttr(motion.TabLabelColorSpec(), cur.Animating || isReduced()),
					)
				})).Children(func() {
					ui.DynamicOn(func() string {
						if cat, ok := activeCat(); ok {
							return cat
						}
						return ""
					}, func(cat string) {
						moreIcon := icons.MoreHorizontal
						if cat != "" {
							moreIcon = shelfIconFor(cat)
						}
						action.AnimatedIcon("market-f-more-ico-"+string(tab), moreIcon, 15, style.Color{}, moreHovFn)
					})
				})
				ui.Text(func() string {
					if cat, ok := activeCat(); ok {
						return nameOf(cat)
					}
					return moreLabel()
				}).Style(
					style.FontSize(marketFontLabel),
					style.FontWeight(style.Weight(theme.WeightMedium)),
					theme.StyleOf(r, func(cur theme.Palette) style.Attr {
						return style.Of(
							style.TextColor(cur.InkMuted),
							style.GroupHover(style.TextColor(cur.Ink)),
							style.When(moreActiveFn, style.TextColor(cur.Ink)),
							theme.HoverWithAttr(motion.TabLabelColorSpec(), cur.Animating || isReduced()),
						)
					}),
					style.SingleLine(true),
				)
				iconMuted := theme.ColorOf(r, func(cur theme.Palette) style.Color { return cur.IconMuted })
				action.DropdownChevron("market-f-more-chev-"+string(tab), menuOpenFn, 13, iconMuted)
			})
		},
	}
	if interactive {
		moreSpec.Ref = &st.Market.MoreShelvesAnchor
		moreSpec.Expanded = menuOpenFn
		moreSpec.OnHover = hoveredSig.Set
	}
	btnEl := primitive.ClickableBox(moreSpec)

	if !interactive {
		return btnEl
	}
	scopedPal, hasScoped := theme.Scoped()
	m := btnEl.MenuBase(openSig)
	// 因为 MenuBase 会将 RoleButton 改写为 RoleMenuButton，所以显式保持 RoleButton + HasPopup(PopupMenu) 以兼容既有无障碍契约。
	btnEl.Role(ui.RoleButton).HasPopup(ui.PopupMenu)

	renderPopup := func(panel ui.Element) {
		panel.Label(moreLabel)
		overlay.RenderMenuPopup(panel, overlay.MenuPopupSpec{
			Key:       "market-more-shelves-pop",
			Anchor:    btnEl,
			Align:     overlay.AlignStart,
			Width:     overlay.PopoverWidthCompact,
			MaxHeight: overlay.PopoverMaxHeight,
		}, func() {
			ui.Column().Style(style.Width(style.Fill), style.Gap(2)).Children(func() {
				for _, cat := range overflow {
					shelf := cat
					overlay.BindMenuItem(m.Item(), overlay.MenuItemSpec{
						Key:              "market-more-" + shelf,
						Title:            func() string { return nameOf(shelf) },
						Icon:             shelfIconFor(shelf),
						Selected:         func() bool { return filterSig.Get() == shelf },
						ReserveCheckSlot: true,
						OnClick: func() {
							st.Market.ToggleFilter(tab, shelf)
							st.Market.CloseMenu()
							sig.SyncFromState()
						},
					})
				}
			})
		})
	}

	m.Popup(func(panel ui.Element) {
		// 因为 MenuBase 弹层回调在独立 layer 根执行、脱离外层 theme.With 作用域，所以这里透传局部主题快照。
		if hasScoped {
			theme.With(scopedPal, func() { renderPopup(panel) })
			return
		}
		renderPopup(panel)
	}, overlay.MenuPopupPlacement(overlay.AlignStart, false))
	return btnEl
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
