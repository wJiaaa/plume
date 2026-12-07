// sidebar_shortcuts_picker.go 渲染两套完全独立的侧栏自定义浮层（入口一顶部导航浮层 + 入口二快捷列表浮层）、溢出更多菜单与右键上下文菜单。
package rail

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *view) buildSidebarShortcutsPicker(p theme.Palette) {
	a.buildTopNavMorePopover(p)
	a.buildShortcutListMorePopover(p)
	a.buildSidebarShortcutContextMenu(p)

	st := &a.SessionList.Shortcuts
	ui.Show(func() bool {
		_ = a.Signals.Watch(kit.DomainOverlays)
		return st.TopNavPickerOpen
	}, func() {
		a.buildNavSlotPickerPopover(p, navSlotPickerConfig{
			Key:           "sidebar-topnav-picker",
			Title:         "自定义顶部导航",
			Label:         "自定义顶部导航",
			Slot:          state.SidebarNavSlotTopBar,
			Anchor:        st.TopNavAnchorHandle,
			FallbackPoint: ui.Point{X: kit.SidebarDefaultWidth + 8, Y: kit.MainToolbarHeight + 8},
			HasCustom:     func() bool { return a.Prefs.HasCustomSidebarTopNav() },
			OnReset: func() {
				a.Prefs.ResetSidebarTopNav()
				a.SavePreferences()
				a.Signals.Notify(kit.DomainSidebar, kit.DomainOverlays)
			},
			OnClose: func() {
				st.TopNavPickerOpen = false
				st.TopNavPickerClosedAt = ui.Current().Now()
				a.Signals.Notify(kit.DomainOverlays, kit.DomainSidebar)
			},
		})
	})

	ui.Show(func() bool {
		_ = a.Signals.Watch(kit.DomainOverlays)
		return st.PickerOpen
	}, func() {
		a.buildNavSlotPickerPopover(p, navSlotPickerConfig{
			Key:           "sidebar-shortcuts-picker",
			Title:         "自定义快捷列表",
			Label:         "自定义侧栏功能",
			Slot:          state.SidebarNavSlotShortcutList,
			Anchor:        st.TopAnchorHandle,
			FallbackPoint: ui.Point{X: kit.SidebarDefaultWidth + 8, Y: kit.MainToolbarHeight + 44},
			HasCustom:     func() bool { return a.Prefs.HasCustomSidebarShortcuts() },
			OnReset: func() {
				a.Prefs.ResetSidebarShortcuts()
				a.SavePreferences()
				a.Signals.Notify(kit.DomainSidebar, kit.DomainOverlays)
			},
			OnClose: func() {
				st.PickerOpen = false
				st.PickerClosedAt = ui.Current().Now()
				a.Signals.Notify(kit.DomainOverlays, kit.DomainSidebar)
			},
		})
	})
}

type navSlotPickerConfig struct {
	Key, Title, Label, Slot string
	Anchor                  ui.Element
	FallbackPoint           ui.Point
	HasCustom               func() bool
	OnReset, OnClose        func()
}

// buildNavSlotPickerPopover 渲染单个自定义导航入口的专属精简浮层（各自锚定在对应导航右缘，零多余 Tab 混杂）。
func (a *view) buildNavSlotPickerPopover(p theme.Palette, cfg navSlotPickerConfig) {
	isTopSlot := cfg.Slot == state.SidebarNavSlotTopBar
	activeSlot := state.RailNavSlotShortcutList
	if isTopSlot {
		activeSlot = state.RailNavSlotTopBar
	}
	rowRadius := kit.PopoverRowRadius(p)
	reduced := p.Reduced || a.ReduceMotion()

	spec := kit.PopoverSpec{
		Key:       cfg.Key,
		Anchor:    cfg.Anchor,
		Placement: kit.PopoverRight,
		Align:     kit.PopoverAlignStart,
		Width:     kit.PopoverWidthDefault,
		MaxHeight: kit.PopoverMaxHeight,
		Surface:   kit.PopoverSurfaceMenu,
		Role:      ui.RoleDialog,
		Label:     cfg.Label,
		OnClose:   cfg.OnClose,
	}
	if !cfg.Anchor.Valid() {
		spec.Anchor = ui.Element{}
		spec.FromPoint = true
		spec.Point = cfg.FallbackPoint
		spec.Placement = kit.PopoverRight
	}

	spec.Body = func(_ ui.Element) {
		ui.Dynamic(func() {
			_ = a.Signals.Watch(kit.DomainSidebar)
			_ = a.Signals.Watch(kit.DomainPlugins)
			m := locales.In(ui.Current().Locale())
			catalog := a.buildShortcutCatalog(m)
			topNavPinned, listPinned := a.resolveDualNavPinned(catalog)
			inTopSet := make(map[string]bool, len(topNavPinned))
			for _, it := range topNavPinned {
				inTopSet[it.ID] = true
			}
			inListSet := make(map[string]bool, len(listPinned))
			for _, it := range listPinned {
				inListSet[it.ID] = true
			}

			ui.Column().Style(s.Width(s.Fill), s.Gap(theme.Space2)).Children(func() {
				ui.Row().Key(cfg.Key+"-header").Style(
					s.Width(s.Fill), s.Height(26), s.Padding(theme.Space2, theme.Space6, theme.Space4, theme.Space8),
					s.Align(s.Center), s.Gap(theme.Space6),
				).Children(func() {
					ui.Text(cfg.Title).Style(
						s.FontSize(theme.FontLabel), s.FontWeight(theme.WeightMedium), s.TextColor(p.InkFaint), s.SingleLine(true),
					)
					ui.Spacer()
					if cfg.HasCustom != nil && cfg.HasCustom() {
						resetBtn := ui.ButtonBase().Key(cfg.Key+"-reset").Style(
							s.Height(20), s.Padding(0, theme.Space6), s.Radius(p.RSM),
							s.Justify(s.Center), s.Align(s.Center), s.Cursor(s.CursorPointer),
							s.Background(p.Ink.Alpha(theme.Lerp(0.04, 0.07, p.DarkMix))), s.TextColor(p.InkMuted),
							s.Hover(s.Background(p.CardHover), s.TextColor(p.Ink)),
							s.Pressed(s.Background(p.Elevated), s.TextColor(p.Ink)),
							theme.HoverAttr(p.Animating),
						).Label("恢复默认")
						theme.ApplyPressMotion(resetBtn, reduced)
						resetBtn.Children(func() {
							ui.Text("恢复默认").Style(s.FontSize(theme.FontLabel), s.FontWeight(theme.WeightMedium), s.SingleLine(true))
						})
						resetBtn.OnClick(cfg.OnReset)
					}
				})

				for _, item := range catalog {
					it := item
					if !isTopSlot && it.ID == state.SidebarTopNavHome {
						continue
					}
					allowed := it.NavPlacement.AllowsSlot(activeSlot)
					pinned, inOther := inListSet[it.ID], inTopSet[it.ID]
					if isTopSlot {
						pinned, inOther = inTopSet[it.ID], inListSet[it.ID]
					}
					a.buildNavSlotPickerRow(p, cfg.Key, it, isTopSlot, allowed, pinned, inOther, rowRadius, reduced)
				}
			})
		})
	}
	kit.Popover(p, spec)
}

func (a *view) buildNavSlotPickerRow(
	p theme.Palette,
	cfgKey string,
	it sidebarShortcutItem,
	isTopSlot, allowed, pinned, inOther bool,
	rowRadius float32,
	reduced bool,
) {
	rowKey := cfgKey + "-row-" + it.ID
	actionTip := "固定到侧栏"
	if isTopSlot {
		actionTip = "固定到顶部导航"
	}
	switch {
	case it.Locked:
		actionTip = "常驻固定"
	case !allowed:
		if isTopSlot {
			actionTip = "仅限快捷列表"
		} else {
			actionTip = "仅限顶部导航"
		}
	case pinned:
		if isTopSlot {
			actionTip = "从顶部导航移出"
		} else {
			actionTip = "从侧栏移出"
		}
	}
	disabled := it.Locked || !allowed
	tip := it.Description
	if !allowed {
		if isTopSlot {
			tip = "该插件声明唯一入口为「快捷列表」"
		} else {
			tip = "该插件声明唯一入口为「顶部导航」"
		}
	} else if inOther && !pinned {
		if isTopSlot {
			tip = "当前位于快捷列表，点击将迁至顶部导航"
		} else {
			tip = "当前位于顶部导航，点击将迁至快捷列表"
		}
	}

	iconFg, textFg, titleWeight := p.Icon, p.InkMuted, theme.WeightRegular
	if pinned {
		iconFg, textFg, titleWeight = p.Ink, p.Ink, theme.WeightMedium
	}
	checkFg := p.Ink.Alpha(theme.Lerp(0.76, 0.84, p.DarkMix))

	rowAttrs := []s.Attr{
		s.Width(s.Fill), s.Height(theme.HeightForm), s.Padding(0, theme.Space8), s.Radius(rowRadius),
		s.Background(s.Transparent), s.TextColor(textFg),
		theme.HoverAttr(p.Animating),
	}
	if disabled {
		rowAttrs = append(rowAttrs, s.Opacity(0.66))
	} else {
		rowAttrs = append(rowAttrs,
			s.Cursor(s.CursorPointer),
			s.Hover(s.Background(p.CardHover), s.TextColor(p.Ink)),
			s.Pressed(s.Background(p.Elevated), s.TextColor(p.Ink)),
		)
	}
	row := ui.ButtonBase().Key(rowKey).Style(rowAttrs...).Label(it.Title + " · " + actionTip).Disabled(disabled)
	if !disabled {
		row.Group()
		theme.ApplyPressMotion(row, reduced)
	}
	if tip != "" {
		theme.AttachTooltip(row, tip, theme.TooltipRight)
	}

	row.Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(theme.Space8), s.Align(s.Center)).Children(func() {
			iconSlotAttrs := []s.Attr{s.Width(18), s.NoShrink(true), s.Justify(s.Center), s.Align(s.Center), s.TextColor(iconFg)}
			if !disabled {
				iconSlotAttrs = append(iconSlotAttrs, s.GroupHover(s.TextColor(p.Ink)), s.GroupPressed(s.TextColor(p.Ink)))
			}
			ui.Box().Key(rowKey + "-icon-slot").Style(iconSlotAttrs...).Children(func() {
				if disabled {
					ui.Icon(it.Icon).Style(s.Width(15), s.Height(15))
				} else {
					kit.AnimatedIconGroup(rowKey+"-ic", it.Icon, 15, s.Color{}, reduced)
				}
			})
			ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.Space6), s.Align(s.Center)).Children(func() {
				ui.Text(it.Title).Style(
					s.FontSize(theme.FontControl), s.FontWeight(titleWeight), s.SingleLine(true), s.Shrink(1), s.MinWidth(0),
				)
				if it.BadgeCount > 0 {
					buildShortcutBadgePill(rowKey+"-badge", it.BadgeCount, it.BadgeDanger, p)
				}
			})
			switch {
			case it.Locked:
				ui.Text("常驻").Style(s.FontSize(10.5), s.FontWeight(theme.WeightMedium), s.TextColor(p.InkMuted), s.SingleLine(true))
			case !allowed:
				lockText := "仅快捷"
				if !isTopSlot {
					lockText = "仅顶部"
				}
				ui.Text(lockText).Style(s.FontSize(10.5), s.FontWeight(theme.WeightMedium), s.TextColor(p.InkFaint), s.SingleLine(true))
			case pinned:
				ui.Box().Key(rowKey+"-toggle").Style(
					s.Width(16), s.Height(16), s.Justify(s.Center), s.Align(s.Center), s.NoShrink(true),
					s.TextColor(checkFg), s.GroupHover(s.TextColor(p.Ink)), s.GroupPressed(s.TextColor(p.Ink)),
				).Children(func() {
					ui.Icon(icons.Check).Style(s.Width(13.5), s.Height(13.5))
				})
			case inOther:
				fromText := "顶部"
				if isTopSlot {
					fromText = "快捷"
				}
				ui.Text(fromText).Style(s.FontSize(10.5), s.FontWeight(theme.WeightMedium), s.TextColor(p.InkFaint), s.SingleLine(true))
			}
		})
	})
	if !disabled {
		row.OnClick(func() {
			if isTopSlot {
				a.Prefs.ToggleSidebarTopNav(it.ID)
			} else {
				a.Prefs.ToggleSidebarShortcut(it.ID)
			}
			a.SavePreferences()
			a.Signals.Notify(kit.DomainSidebar, kit.DomainOverlays)
		})
	}
}

func (a *view) buildSidebarShortcutContextMenu(p theme.Palette) {
	ui.DynamicOn(func() *state.SidebarShortcutMenuState {
		_ = a.Signals.Watch(kit.DomainOverlays)
		return a.SessionList.Shortcuts.ContextMenu
	}, func(menu *state.SidebarShortcutMenuState) {
		if menu == nil {
			return
		}
		closeMenu := func() {
			a.SessionList.Shortcuts.ContextMenu = nil
			a.Signals.Notify(kit.DomainOverlays)
		}
		isTopSlot := menu.Slot == state.SidebarNavSlotTopBar
		m := locales.In(ui.Current().Locale())
		var targetItem *sidebarShortcutItem
		if menu.ItemID != "" {
			for _, it := range a.buildShortcutCatalog(m) {
				if it.ID == menu.ItemID {
					cp := it
					targetItem = &cp
					break
				}
			}
		}
		customizeTitle := "自定义快捷功能"
		if isTopSlot {
			customizeTitle = "自定义顶部导航"
		}

		kit.Popover(p, kit.PopoverSpec{
			Key: "sidebar-shortcut-context-menu", FromPoint: true, Point: menu.Point,
			Placement: kit.PopoverBottom, Align: kit.PopoverAlignStart, Width: kit.PopoverWidthCompact,
			Role: ui.RoleMenu, Label: "快捷功能菜单", OnClose: closeMenu,
			Body: func(_ ui.Element) {
				ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
					kit.PopoverMenuItem(p, kit.PopoverMenuItemSpec{
						Key: "sc-ctx-customize", Icon: icons.Sliders, Title: customizeTitle,
						OnClick: func() {
							top := isTopSlot
							closeMenu()
							if top {
								a.enterTopNavEditMode(true)
							} else {
								a.enterShortcutsEditMode(true)
							}
						},
					})
					if targetItem != nil && !targetItem.Locked {
						targetID := targetItem.ID
						otherSlot, moveTitle := state.RailNavSlotTopBar, "移至顶部导航"
						if isTopSlot {
							otherSlot, moveTitle = state.RailNavSlotShortcutList, "移至快捷列表"
						}
						if targetItem.NavPlacement.AllowsSlot(otherSlot) {
							kit.PopoverMenuItem(p, kit.PopoverMenuItemSpec{
								Key: "sc-ctx-move-slot", Icon: icons.ArrowRightLeft, Title: moveTitle,
								OnClick: func() {
									closeMenu()
									if isTopSlot {
										a.Prefs.ToggleSidebarShortcut(targetID)
									} else {
										a.Prefs.ToggleSidebarTopNav(targetID)
									}
									a.SavePreferences()
									a.Signals.Notify(kit.DomainSidebar, kit.DomainOverlays)
								},
							})
						}
						kit.PopoverMenuSeparator(p)
						removeTitle := "从侧栏移出"
						if isTopSlot {
							removeTitle = "从顶部导航移出"
						}
						kit.PopoverMenuItem(p, kit.PopoverMenuItemSpec{
							Key: "sc-ctx-remove", Icon: icons.Close, Title: removeTitle, Danger: true,
							OnClick: func() {
								closeMenu()
								if isTopSlot {
									a.Prefs.ToggleSidebarTopNav(targetID)
								} else {
									a.Prefs.ToggleSidebarShortcut(targetID)
								}
								a.SavePreferences()
								a.Signals.Notify(kit.DomainSidebar, kit.DomainOverlays)
							},
						})
					}
				})
			},
		})
	})
}
