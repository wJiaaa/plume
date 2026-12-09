// sidebar_shortcuts_picker.go 渲染统一的「自定义侧栏导航」分区管理浮层（顶部导航 / 快捷列表 / 可添加功能）、溢出更多菜单与右键上下文菜单。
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
	kit.PopoverHost(p, func() bool {
		_ = a.Signals.Watch(kit.DomainOverlays)
		return st.TopNavPickerOpen || st.PickerOpen
	}, kit.PopoverHostOptions{}, func() {
		anchor := st.TopAnchorHandle
		fallback := ui.Point{X: kit.SidebarDefaultWidth + 8, Y: kit.MainToolbarHeight + 44}
		if st.TopNavPickerOpen || !anchor.Valid() {
			anchor = st.TopNavAnchorHandle
			fallback = ui.Point{X: kit.SidebarDefaultWidth + 8, Y: kit.MainToolbarHeight + 8}
		}
		a.buildUnifiedNavCustomizerPopover(p, anchor, fallback)
	})
}

// buildUnifiedNavCustomizerPopover 在单一浮层内清晰分区管理顶部导航栏、快捷列表与未固定功能：
// 支持顺序微调、显式槽位切换、移除与恢复默认；关闭即保存，零残余编辑态、零顶栏挤走图标与 × 闪现。
func (a *view) buildUnifiedNavCustomizerPopover(p theme.Palette, anchor ui.Element, fallback ui.Point) {
	reduced := p.Reduced || a.ReduceMotion()
	rowRadius := kit.PopoverRowRadius(p)

	spec := kit.PopoverSpec{
		Key:         "sidebar-nav-customizer",
		Anchor:      anchor,
		Placement:   kit.PopoverRight,
		Align:       kit.PopoverAlignStart,
		Width:       280,
		MaxHeight:   460,
		Surface:     kit.PopoverSurfaceMenu,
		ClosePolicy: kit.PopoverKeepOpen,
		Role:        ui.RoleDialog,
		Label:       "自定义侧栏导航",
		OnClose:     a.closeUnifiedNavCustomizer,
	}
	if !anchor.Valid() {
		spec.Anchor = ui.Element{}
		spec.FromPoint = true
		spec.Point = fallback
		spec.Placement = kit.PopoverRight
	}

	spec.Body = func(_ ui.Element) {
		ui.Dynamic(func() {
			_ = a.Signals.Watch(kit.DomainSidebar)
			_ = a.Signals.Watch(kit.DomainPlugins)
			m := locales.In(ui.Current().Locale())
			catalog := a.buildShortcutCatalog(m)
			topNavPinned, listPinned := a.resolveDualNavPinned(catalog)

			assigned := make(map[string]bool, len(topNavPinned)+len(listPinned))
			topIDs := make([]string, 0, len(topNavPinned))
			for _, it := range topNavPinned {
				assigned[it.ID] = true
				topIDs = append(topIDs, it.ID)
			}
			listIDs := make([]string, 0, len(listPinned))
			for _, it := range listPinned {
				assigned[it.ID] = true
				listIDs = append(listIDs, it.ID)
			}
			var available []sidebarShortcutItem
			for _, it := range catalog {
				if !assigned[it.ID] && it.ID != state.SidebarTopNavHome {
					available = append(available, it)
				}
			}

			ui.Column().Style(s.Width(s.Fill), s.Gap(theme.Space2)).Children(func() {
				// 标题头与恢复默认
				ui.Row().Key("nav-cust-header").Style(
					s.Width(s.Fill), s.Height(26), s.Padding(theme.Space2, theme.Space6, theme.Space4, theme.Space8),
					s.Align(s.Center), s.Gap(theme.Space6),
				).Children(func() {
					ui.Text("自定义侧栏导航").Style(s.FontSize(theme.FontLabel), s.FontWeight(theme.WeightMedium), s.TextColor(p.InkMuted), s.SingleLine(true))
					ui.Spacer()
					if a.Prefs.HasCustomSidebarTopNav() || a.Prefs.HasCustomSidebarShortcuts() {
						a.buildNavPillAction(p, "nav-cust-reset", "恢复默认", "恢复默认", false, reduced, func() {
							a.Prefs.ResetAllSidebarNav()
							a.SavePreferences()
							a.Signals.Notify(kit.DomainSidebar, kit.DomainOverlays)
						})
					}
				})

				// 分区 1：顶部导航栏
				a.buildNavCustomizerSectionHeader(p, "顶部导航栏", "常驻横向胶囊")
				for i, it := range topNavPinned {
					a.buildNavPinnedRow(p, "top", it, i, len(topNavPinned), topIDs, rowRadius, reduced)
				}

				kit.PopoverMenuSeparator(p)

				// 分区 2：快捷列表
				a.buildNavCustomizerSectionHeader(p, "快捷列表", "新对话下方")
				if len(listPinned) == 0 {
					ui.Box().Style(s.Width(s.Fill), s.Padding(theme.Space4, theme.Space8)).Children(func() {
						ui.Text("暂无固定快捷项").Style(s.FontSize(theme.FontCaption), s.TextColor(p.InkFaint))
					})
				} else {
					for i, it := range listPinned {
						a.buildNavPinnedRow(p, "list", it, i, len(listPinned), listIDs, rowRadius, reduced)
					}
				}

				// 分区 3：未固定功能（显式一键加入顶部或快捷，零隐式搬家迷惑）
				if len(available) > 0 {
					kit.PopoverMenuSeparator(p)
					a.buildNavCustomizerSectionHeader(p, "未固定功能", "点击添加到对应位置")
					for _, it := range available {
						a.buildNavAvailableRow(p, it, rowRadius, reduced)
					}
				}
			})
		})
	}
	kit.Popover(p, spec)
}

func (a *view) buildNavCustomizerSectionHeader(p theme.Palette, title, hint string) {
	ui.Row().Style(s.Width(s.Fill), s.Padding(theme.Space2, theme.Space8), s.Align(s.Center), s.Gap(theme.Space6)).Children(func() {
		ui.Text(title).Style(s.FontSize(11), s.FontWeight(theme.WeightMedium), s.TextColor(p.InkFaint), s.SingleLine(true))
		ui.Spacer()
		ui.Text(hint).Style(s.FontSize(10.5), s.TextColor(p.InkFaint.Alpha(0.75)), s.SingleLine(true))
	})
}

func (a *view) buildNavPinnedRow(
	p theme.Palette, zone string, it sidebarShortcutItem, idx, total int, ids []string, rowRadius float32, reduced bool,
) {
	isTop := zone == "top"
	rowKey := "nav-cust-" + zone + "-" + it.ID
	ui.Row().Key(rowKey).Style(
		s.Width(s.Fill), s.Height(theme.HeightForm), s.Padding(0, theme.Space6, 0, theme.Space8),
		s.Radius(rowRadius), s.Align(s.Center), s.Gap(theme.Space6),
		s.Hover(s.Background(p.CardHover.Alpha(0.65))), theme.HoverAttr(p.Animating),
	).Children(func() {
		ui.Box().Style(s.Width(16), s.NoShrink(true), s.Justify(s.Center), s.Align(s.Center), s.TextColor(p.Ink)).Children(func() {
			ui.Icon(it.Icon).Style(s.Width(14.5), s.Height(14.5))
		})
		ui.Text(it.Title).Style(
			s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium), s.TextColor(p.Ink),
			s.SingleLine(true), s.Grow(1), s.MinWidth(0),
		)
		if it.Locked {
			ui.Text("常驻").Style(s.FontSize(10.5), s.FontWeight(theme.WeightMedium), s.TextColor(p.InkFaint), s.SingleLine(true))
			return
		}

		// 上移 / 下移按钮（顶栏首项 home 锁在 0 号位，故顶栏可调下限为 1）
		minIdx := 0
		if isTop && len(ids) > 0 && ids[0] == state.SidebarTopNavHome {
			minIdx = 1
		}
		if idx > minIdx {
			a.buildNavRowMiniIcon(p, rowKey+"-up", icons.ChevronUp, "上移 "+it.Title, false, reduced, func() {
				if isTop {
					a.Prefs.MoveSidebarTopNav(ids, idx, idx-1)
				} else {
					a.Prefs.MoveSidebarShortcut(ids, idx, idx-1)
				}
				a.SavePreferences()
				a.Signals.Notify(kit.DomainSidebar, kit.DomainOverlays)
			})
		} else {
			ui.Box().Style(s.Width(20), s.Height(20), s.NoShrink(true))
		}
		if idx < total-1 {
			a.buildNavRowMiniIcon(p, rowKey+"-down", icons.ChevronDown, "下移 "+it.Title, false, reduced, func() {
				if isTop {
					a.Prefs.MoveSidebarTopNav(ids, idx, idx+1)
				} else {
					a.Prefs.MoveSidebarShortcut(ids, idx, idx+1)
				}
				a.SavePreferences()
				a.Signals.Notify(kit.DomainSidebar, kit.DomainOverlays)
			})
		} else {
			ui.Box().Style(s.Width(20), s.Height(20), s.NoShrink(true))
		}

		// 显式跨区迁移（仅在插件 NavPlacement 允许目标槽位时展示）
		otherSlot, moveTip, moveLabel := state.RailNavSlotShortcutList, "移至快捷列表", "移至快捷列表 "+it.Title
		if !isTop {
			otherSlot, moveTip, moveLabel = state.RailNavSlotTopBar, "移至顶部导航", "移至顶部导航 "+it.Title
		}
		if it.NavPlacement.AllowsSlot(otherSlot) {
			a.buildNavRowMiniIcon(p, rowKey+"-move", icons.ArrowRightLeft, moveLabel, false, reduced, func() {
				a.moveNavItemToOtherSlot(it.ID, isTop)
			})
			_ = moveTip
		} else {
			lockTag := "仅顶栏"
			if !isTop {
				lockTag = "仅快捷"
			}
			ui.Text(lockTag).Style(s.FontSize(10), s.TextColor(p.InkFaint), s.SingleLine(true))
		}

		rmLabel := "从顶部导航移出 " + it.Title
		if !isTop {
			rmLabel = "从侧栏移出 " + it.Title
		}
		a.buildNavRowMiniIcon(p, rowKey+"-rm", icons.Close, rmLabel, true, reduced, func() {
			a.removeNavItemFromSlot(it.ID, isTop)
		})
	})
}

func (a *view) buildNavAvailableRow(p theme.Palette, it sidebarShortcutItem, rowRadius float32, reduced bool) {
	rowKey := "nav-cust-avail-" + it.ID
	allowTop := it.NavPlacement.AllowsSlot(state.RailNavSlotTopBar)
	allowList := it.NavPlacement.AllowsSlot(state.RailNavSlotShortcutList)
	ui.Row().Key(rowKey).Style(
		s.Width(s.Fill), s.Height(theme.HeightForm), s.Padding(0, theme.Space6, 0, theme.Space8),
		s.Radius(rowRadius), s.Align(s.Center), s.Gap(theme.Space6),
		s.Hover(s.Background(p.CardHover.Alpha(0.65))), theme.HoverAttr(p.Animating),
	).Children(func() {
		ui.Box().Style(s.Width(16), s.NoShrink(true), s.Justify(s.Center), s.Align(s.Center), s.TextColor(p.Icon)).Children(func() {
			ui.Icon(it.Icon).Style(s.Width(14.5), s.Height(14.5))
		})
		ui.Text(it.Title).Style(
			s.FontSize(theme.FontControl), s.FontWeight(theme.WeightRegular), s.TextColor(p.InkMuted),
			s.SingleLine(true), s.Grow(1), s.MinWidth(0),
		)
		if allowTop {
			a.buildNavPillAction(p, rowKey+"-add-top", "顶栏", it.Title+" · 加入顶部导航", false, reduced, func() {
				a.moveNavItemToOtherSlot(it.ID, false)
			})
		}
		if allowList {
			a.buildNavPillAction(p, rowKey+"-add-list", "快捷", it.Title+" · 加入快捷列表", false, reduced, func() {
				a.moveNavItemToOtherSlot(it.ID, true)
			})
		}
	})
}

func (a *view) buildNavRowMiniIcon(p theme.Palette, key string, ic *ui.SVG, label string, danger, reduced bool, onClick func()) {
	hoverFg := p.Ink
	if danger {
		hoverFg = p.Danger
	}
	btn := ui.ButtonBase().Key(key).Style(
		s.Width(20), s.Height(20), s.Radius(p.RSM), s.Justify(s.Center), s.Align(s.Center), s.NoShrink(true),
		s.Cursor(s.CursorPointer), s.Background(s.Transparent), s.TextColor(p.InkFaint),
		s.Hover(s.Background(p.CardHover), s.TextColor(hoverFg)), s.Pressed(s.Background(p.Elevated), s.TextColor(hoverFg)),
		theme.HoverAttr(p.Animating),
	).Label(label)
	theme.AttachTooltip(btn, label, theme.TooltipTop)
	theme.ApplyPressMotion(btn, reduced)
	btn.Children(func() { ui.Icon(ic).Style(s.Width(12), s.Height(12)) })
	btn.OnClick(onClick)
}

func (a *view) buildNavPillAction(p theme.Palette, key, text, label string, danger, reduced bool, onClick func()) {
	fg := p.InkMuted
	if danger {
		fg = p.Danger
	}
	btn := ui.ButtonBase().Key(key).Style(
		s.Height(20), s.Padding(0, theme.Space6), s.Radius(p.RSM),
		s.Justify(s.Center), s.Align(s.Center), s.NoShrink(true), s.Cursor(s.CursorPointer),
		s.Background(p.Ink.Alpha(theme.Lerp(0.045, 0.08, p.DarkMix))), s.TextColor(fg),
		s.Hover(s.Background(p.CardHover), s.TextColor(p.Ink)),
		s.Pressed(s.Background(p.Elevated), s.TextColor(p.Ink)),
		theme.HoverAttr(p.Animating),
	).Label(label)
	theme.ApplyPressMotion(btn, reduced)
	btn.Children(func() {
		ui.Text(text).Style(s.FontSize(11), s.FontWeight(theme.WeightMedium), s.SingleLine(true))
	})
	btn.OnClick(onClick)
}

func (a *view) buildSidebarShortcutContextMenu(p theme.Palette) {
	var lastMenu *state.SidebarShortcutMenuState
	kit.PopoverHostKeyed(p, func() string {
		_ = a.Signals.Watch(kit.DomainOverlays)
		menu := a.SessionList.Shortcuts.ContextMenu
		if menu == nil {
			return ""
		}
		lastMenu = menu
		return menu.ItemID + "@" + string(menu.Slot)
	}, kit.PopoverHostOptions{}, func(string) {
		menu := lastMenu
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

		kit.Popover(p, kit.PopoverSpec{
			Key: "sidebar-shortcut-context-menu", FromPoint: true, Point: menu.Point,
			Placement: kit.PopoverBottom, Align: kit.PopoverAlignStart, Width: kit.PopoverWidthCompact,
			Role: ui.RoleMenu, Label: "快捷功能菜单", OnClose: closeMenu,
			Body: func(_ ui.Element) {
				ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
					kit.PopoverMenuItem(p, kit.PopoverMenuItemSpec{
						Key: "sc-ctx-customize", Icon: icons.Sliders, Title: "自定义侧栏导航",
						OnClick: func() {
							top := isTopSlot
							closeMenu()
							a.openUnifiedNavCustomizer(top)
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
									a.moveNavItemToOtherSlot(targetID, isTopSlot)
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
								a.removeNavItemFromSlot(targetID, isTopSlot)
							},
						})
					}
				})
			},
		})
	})
}
