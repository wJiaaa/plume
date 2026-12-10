// sidebar_shortcuts_picker.go 渲染统一的「自定义侧栏导航」分区管理浮层（顶部导航 / 快捷列表 / 可添加功能）、溢出更多菜单与右键上下文菜单。
package rail

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *view) buildSidebarShortcutsPicker() {
	a.buildTopNavMorePopover()
	a.buildShortcutListMorePopover()
	a.buildSidebarShortcutContextMenu()

	st := &a.SessionList.Shortcuts
	kit.PopoverHost(func() bool {
		_ = a.Signals.Watch(kit.DomainOverlays)
		return st.TopNavPickerOpen || st.PickerOpen
	}, kit.PopoverHostOptions{}, func() {
		anchor := st.TopAnchorHandle
		fallback := ui.Point{X: kit.SidebarDefaultWidth + 8, Y: kit.MainToolbarHeight + 44}
		if st.TopNavPickerOpen || !anchor.Valid() {
			anchor = st.TopNavAnchorHandle
			fallback = ui.Point{X: kit.SidebarDefaultWidth + 8, Y: kit.MainToolbarHeight + 8}
		}
		a.buildUnifiedNavCustomizerPopover(anchor, fallback)
	})
}

// buildUnifiedNavCustomizerPopover 在单一浮层内清晰分区管理顶部导航栏、快捷列表与未固定功能。
func (a *view) buildUnifiedNavCustomizerPopover(anchor ui.Element, fallback ui.Point) {
	c := ui.Current()
	r := theme.Reader()
	inkMuted := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })
	inkFaint := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })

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
		Label:       func() string { return "自定义侧栏导航" },
		OnClose:     a.closeUnifiedNavCustomizer,
	}
	if !anchor.Valid() {
		spec.Anchor = ui.Element{}
		spec.FromPoint = true
		spec.Point = fallback
		spec.Placement = kit.PopoverRight
	}

	spec.Body = func(_ ui.Element) {
		ui.DynamicOn(func() string {
			_ = a.Signals.Watch(kit.DomainSidebar)
			_ = a.Signals.Watch(kit.DomainPlugins)
			catalog := a.buildShortcutCatalog(locales.In(c.Locale()))
			topNavPinned, listPinned := a.resolveDualNavPinned(catalog)
			var b strings.Builder
			fmt.Fprintf(&b, "%s:%v:%v|", c.Locale(), a.Prefs.HasCustomSidebarTopNav(), a.Prefs.HasCustomSidebarShortcuts())
			for _, it := range topNavPinned {
				b.WriteString(it.ID + ",")
			}
			b.WriteByte('|')
			for _, it := range listPinned {
				b.WriteString(it.ID + ",")
			}
			b.WriteByte('|')
			for _, it := range catalog {
				b.WriteString(it.ID + "=" + it.Title + ",")
			}
			return b.String()
		}, func(key string) {
			m := locales.In(strings.SplitN(key, ":", 2)[0]) // 键以语言开头，body 用键里的语言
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
				ui.Row().Key("nav-cust-header").Style(
					s.Width(s.Fill), s.Height(26), s.Padding(theme.Space2, theme.Space6, theme.Space4, theme.Space8),
					s.Align(s.Center), s.Gap(theme.Space6),
				).Children(func() {
					ui.Text("自定义侧栏导航").Style(s.FontSize(theme.FontLabel), s.FontWeight(theme.WeightMedium), s.TextColor(inkMuted), s.SingleLine(true))
					ui.Spacer()
					if a.Prefs.HasCustomSidebarTopNav() || a.Prefs.HasCustomSidebarShortcuts() {
						a.buildNavPillAction(r, "nav-cust-reset", "恢复默认", "恢复默认", false, func() {
							a.Prefs.ResetAllSidebarNav()
							a.SavePreferences()
							a.Signals.Notify(kit.DomainSidebar, kit.DomainOverlays)
						})
					}
				})

				a.buildNavCustomizerSectionHeader(r, "顶部导航栏", "常驻横向胶囊")
				for i, it := range topNavPinned {
					a.buildNavPinnedRow(r, "top", it, i, len(topNavPinned), topIDs)
				}

				kit.PopoverMenuSeparator()

				a.buildNavCustomizerSectionHeader(r, "快捷列表", "新对话下方")
				if len(listPinned) == 0 {
					ui.Box().Style(s.Width(s.Fill), s.Padding(theme.Space4, theme.Space8)).Children(func() {
						ui.Text("暂无固定快捷项").Style(s.FontSize(theme.FontCaption), s.TextColor(inkFaint))
					})
				} else {
					for i, it := range listPinned {
						a.buildNavPinnedRow(r, "list", it, i, len(listPinned), listIDs)
					}
				}

				if len(available) > 0 {
					kit.PopoverMenuSeparator()
					a.buildNavCustomizerSectionHeader(r, "未固定功能", "点击添加到对应位置")
					for _, it := range available {
						a.buildNavAvailableRow(r, it)
					}
				}
			})
		})
	}
	kit.Popover(spec)
}

func (a *view) buildNavCustomizerSectionHeader(r ui.Reader[theme.Palette], title, hint string) {
	inkFaint := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })
	hintCol := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint.Alpha(0.75) })
	ui.Row().Style(s.Width(s.Fill), s.Padding(theme.Space2, theme.Space8), s.Align(s.Center), s.Gap(theme.Space6)).Children(func() {
		ui.Text(title).Style(s.FontSize(11), s.FontWeight(theme.WeightMedium), s.TextColor(inkFaint), s.SingleLine(true))
		ui.Spacer()
		ui.Text(hint).Style(s.FontSize(10.5), s.TextColor(hintCol), s.SingleLine(true))
	})
}

func (a *view) buildNavPinnedRow(
	r ui.Reader[theme.Palette], zone string, it sidebarShortcutItem, idx, total int, ids []string,
) {
	isTop := zone == "top"
	rowKey := "nav-cust-" + zone + "-" + it.ID
	ink := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })
	inkFaint := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })
	ui.Row().Key(rowKey).Style(
		s.Width(s.Fill), s.Height(theme.HeightForm), s.Padding(0, theme.Space6, 0, theme.Space8),
		s.Align(s.Center), s.Gap(theme.Space6), s.Radius(kit.PopoverRowRadius()),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			return s.Of(
				s.Hover(s.Background(cur.CardHover.Alpha(0.65))),
				theme.HoverAttr(cur.Animating),
			)
		}),
	).Children(func() {
		ui.Box().Style(s.Width(16), s.NoShrink(true), s.Justify(s.Center), s.Align(s.Center), s.TextColor(ink)).Children(func() {
			ui.Icon(it.Icon).Style(s.Width(14.5), s.Height(14.5))
		})
		ui.Text(it.Title).Style(
			s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium), s.TextColor(ink),
			s.SingleLine(true), s.Grow(1), s.MinWidth(0),
		)
		if it.Locked {
			ui.Text("常驻").Style(s.FontSize(10.5), s.FontWeight(theme.WeightMedium), s.TextColor(inkFaint), s.SingleLine(true))
			return
		}

		minIdx := 0
		if isTop && len(ids) > 0 && ids[0] == state.SidebarTopNavHome {
			minIdx = 1
		}
		if idx > minIdx {
			a.buildNavRowMiniIcon(r, rowKey+"-up", icons.ChevronUp, "上移 "+it.Title, false, func() {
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
			a.buildNavRowMiniIcon(r, rowKey+"-down", icons.ChevronDown, "下移 "+it.Title, false, func() {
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

		otherSlot, moveLabel := state.RailNavSlotShortcutList, "移至快捷列表 "+it.Title
		if !isTop {
			otherSlot, moveLabel = state.RailNavSlotTopBar, "移至顶部导航 "+it.Title
		}
		if it.NavPlacement.AllowsSlot(otherSlot) {
			a.buildNavRowMiniIcon(r, rowKey+"-move", icons.ArrowRightLeft, moveLabel, false, func() {
				a.moveNavItemToOtherSlot(it.ID, isTop)
			})
		} else {
			lockTag := "仅顶栏"
			if !isTop {
				lockTag = "仅快捷"
			}
			ui.Text(lockTag).Style(s.FontSize(10), s.TextColor(inkFaint), s.SingleLine(true))
		}

		rmLabel := "从顶部导航移出 " + it.Title
		if !isTop {
			rmLabel = "从侧栏移出 " + it.Title
		}
		a.buildNavRowMiniIcon(r, rowKey+"-rm", icons.Close, rmLabel, true, func() {
			a.removeNavItemFromSlot(it.ID, isTop)
		})
	})
}

func (a *view) buildNavAvailableRow(r ui.Reader[theme.Palette], it sidebarShortcutItem) {
	rowKey := "nav-cust-avail-" + it.ID
	allowTop := it.NavPlacement.AllowsSlot(state.RailNavSlotTopBar)
	allowList := it.NavPlacement.AllowsSlot(state.RailNavSlotShortcutList)
	iconCol := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Icon })
	inkMuted := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })
	ui.Row().Key(rowKey).Style(
		s.Width(s.Fill), s.Height(theme.HeightForm), s.Padding(0, theme.Space6, 0, theme.Space8),
		s.Align(s.Center), s.Gap(theme.Space6), s.Radius(kit.PopoverRowRadius()),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			return s.Of(
				s.Hover(s.Background(cur.CardHover.Alpha(0.65))),
				theme.HoverAttr(cur.Animating),
			)
		}),
	).Children(func() {
		ui.Box().Style(s.Width(16), s.NoShrink(true), s.Justify(s.Center), s.Align(s.Center), s.TextColor(iconCol)).Children(func() {
			ui.Icon(it.Icon).Style(s.Width(14.5), s.Height(14.5))
		})
		ui.Text(it.Title).Style(
			s.FontSize(theme.FontControl), s.FontWeight(theme.WeightRegular), s.TextColor(inkMuted),
			s.SingleLine(true), s.Grow(1), s.MinWidth(0),
		)
		if allowTop {
			a.buildNavPillAction(r, rowKey+"-add-top", "顶栏", it.Title+" · 加入顶部导航", false, func() {
				a.moveNavItemToOtherSlot(it.ID, false)
			})
		}
		if allowList {
			a.buildNavPillAction(r, rowKey+"-add-list", "快捷", it.Title+" · 加入快捷列表", false, func() {
				a.moveNavItemToOtherSlot(it.ID, true)
			})
		}
	})
}

func (a *view) buildNavRowMiniIcon(r ui.Reader[theme.Palette], key string, ic *ui.SVG, label string, danger bool, onClick func()) {
	btn := ui.ButtonBase().Key(key).Style(
		s.Width(20), s.Height(20), s.Justify(s.Center), s.Align(s.Center), s.NoShrink(true), s.Cursor(s.CursorPointer),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			hoverFg := cur.Ink
			if danger {
				hoverFg = cur.Danger
			}
			return s.Of(
				s.Radius(cur.RSM), s.Background(s.Transparent), s.TextColor(cur.InkFaint),
				s.Hover(s.Background(cur.CardHover), s.TextColor(hoverFg)),
				s.Pressed(s.Background(cur.Elevated), s.TextColor(hoverFg)),
				theme.HoverAttr(cur.Animating),
			)
		}),
	).Label(label)
	theme.AttachTooltip(btn, label, theme.TooltipTop)
	theme.ApplyPressMotion(btn)
	btn.Children(func() { ui.Icon(ic).Style(s.Width(12), s.Height(12)) })
	btn.OnClick(onClick)
}

func (a *view) buildNavPillAction(r ui.Reader[theme.Palette], key, text, label string, danger bool, onClick func()) {
	btn := ui.ButtonBase().Key(key).Style(
		s.Height(20), s.Padding(0, theme.Space6), s.Justify(s.Center), s.Align(s.Center), s.NoShrink(true), s.Cursor(s.CursorPointer),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			fg := cur.InkMuted
			if danger {
				fg = cur.Danger
			}
			return s.Of(
				s.Radius(cur.RSM), s.Background(cur.Ink.Alpha(theme.Lerp(0.045, 0.08, cur.DarkMix))), s.TextColor(fg),
				s.Hover(s.Background(cur.CardHover), s.TextColor(cur.Ink)),
				s.Pressed(s.Background(cur.Elevated), s.TextColor(cur.Ink)),
				theme.HoverAttr(cur.Animating),
			)
		}),
	).Label(label)
	theme.ApplyPressMotion(btn)
	btn.Children(func() {
		ui.Text(text).Style(s.FontSize(11), s.FontWeight(theme.WeightMedium), s.SingleLine(true))
	})
	btn.OnClick(onClick)
}

func (a *view) buildSidebarShortcutContextMenu() {
	c := ui.Current()
	var lastMenu *state.SidebarShortcutMenuState
	kit.PopoverHostKeyed(func() string {
		_ = a.Signals.Watch(kit.DomainOverlays)
		menu := a.SessionList.Shortcuts.ContextMenu
		if menu == nil {
			return ""
		}
		lastMenu = menu
		return menu.ItemID + "@" + string(menu.Slot) + "@" + c.Locale()
	}, kit.PopoverHostOptions{}, func(activeKey string) {
		menu := lastMenu
		if menu == nil {
			return
		}
		closeMenu := func() {
			a.SessionList.Shortcuts.ContextMenu = nil
			a.Signals.Notify(kit.DomainOverlays)
		}
		isTopSlot := menu.Slot == state.SidebarNavSlotTopBar
		m := locales.In(activeKey[strings.LastIndex(activeKey, "@")+1:])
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

		kit.Popover(kit.PopoverSpec{
			Key:       "sidebar-shortcut-context-menu",
			FromPoint: true,
			Point:     menu.Point,
			Placement: kit.PopoverBottom,
			Align:     kit.PopoverAlignStart,
			Width:     kit.PopoverWidthCompact,
			Role:      ui.RoleMenu,
			Label:     func() string { return "快捷功能菜单" },
			OnClose:   closeMenu,
			Body: func(_ ui.Element) {
				ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
					kit.PopoverMenuItem(kit.PopoverMenuItemSpec{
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
							kit.PopoverMenuItem(kit.PopoverMenuItemSpec{
								Key: "sc-ctx-move-slot", Icon: icons.ArrowRightLeft, Title: moveTitle,
								OnClick: func() {
									closeMenu()
									a.moveNavItemToOtherSlot(targetID, isTopSlot)
								},
							})
						}
						kit.PopoverMenuSeparator()
						removeTitle := "从侧栏移出"
						if isTopSlot {
							removeTitle = "从顶部导航移出"
						}
						kit.PopoverMenuItem(kit.PopoverMenuItemSpec{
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
