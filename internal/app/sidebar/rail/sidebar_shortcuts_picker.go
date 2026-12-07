// sidebar_shortcuts_picker.go 渲染两套完全独立的侧栏自定义浮层（入口一顶部导航浮层 + 入口二快捷列表浮层）、溢出更多菜单与右键上下文菜单。
package rail

import (
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *view) buildSidebarShortcutsPicker(c *ui.Context, p theme.Palette) {
	a.buildTopNavMorePopover(c, p)
	a.buildShortcutListMorePopover(c, p)
	a.buildSidebarShortcutContextMenu(c, p)

	st := &a.SessionList.Shortcuts
	if st.TopNavPickerOpen {
		a.buildNavSlotPickerPopover(c, p, navSlotPickerConfig{
			Key:           "sidebar-topnav-picker",
			Title:         "自定义顶部导航",
			Label:         "自定义顶部导航",
			Slot:          state.SidebarNavSlotTopBar,
			AnchorHandle:  st.TopNavAnchorHandle,
			FallbackPoint: ui.Point{X: kit.SidebarDefaultWidth + 8, Y: kit.MainToolbarHeight + 8},
			HasCustom:     a.Prefs.HasCustomSidebarTopNav(),
			OnReset: func() {
				a.Prefs.ResetSidebarTopNav()
				a.SavePreferences()
			},
			OnClose: func() {
				st.TopNavPickerOpen = false
				st.TopNavPickerClosedAt = c.Now()
			},
		})
	}
	if st.PickerOpen {
		a.buildNavSlotPickerPopover(c, p, navSlotPickerConfig{
			Key:           "sidebar-shortcuts-picker",
			Title:         "自定义快捷列表",
			Label:         "自定义侧栏功能",
			Slot:          state.SidebarNavSlotShortcutList,
			AnchorHandle:  st.TopAnchorHandle,
			FallbackPoint: ui.Point{X: kit.SidebarDefaultWidth + 8, Y: kit.MainToolbarHeight + 44},
			HasCustom:     a.Prefs.HasCustomSidebarShortcuts(),
			OnReset: func() {
				a.Prefs.ResetSidebarShortcuts()
				a.SavePreferences()
			},
			OnClose: func() {
				st.PickerOpen = false
				st.PickerClosedAt = c.Now()
			},
		})
	}
}

type navSlotPickerConfig struct {
	Key, Title, Label, Slot string
	AnchorHandle            ui.Handle
	FallbackPoint           ui.Point
	HasCustom               bool
	OnReset, OnClose        func()
}

// buildNavSlotPickerPopover 渲染单个自定义导航入口的专属精简浮层（各自锚定在对应导航右缘，零多余 Tab 混杂）。
func (a *view) buildNavSlotPickerPopover(c *ui.Context, p theme.Palette, cfg navSlotPickerConfig) {
	m := locales.In(c.Locale())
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

	isTopSlot := cfg.Slot == state.SidebarNavSlotTopBar
	activeSlot := state.RailNavSlotShortcutList
	if isTopSlot {
		activeSlot = state.RailNavSlotTopBar
	}
	rowRadius := kit.PopoverRowRadius(p)
	reduced := p.Reduced || a.ReduceMotion(c)

	spec := kit.PopoverSpec{
		Key:          cfg.Key,
		AnchorHandle: cfg.AnchorHandle,
		Placement:    kit.PopoverRight,
		Align:        kit.PopoverAlignStart,
		Width:        kit.PopoverWidthDefault,
		MaxHeight:    kit.PopoverMaxHeight,
		Surface:      kit.PopoverSurfaceMenu,
		Role:         ui.RoleDialog,
		Label:        cfg.Label,
		OnClose:      cfg.OnClose,
	}
	if !c.Resolve(cfg.AnchorHandle).Valid() {
		spec.AnchorHandle = ui.Handle{}
		spec.FromPoint = true
		spec.Point = cfg.FallbackPoint
		spec.Placement = kit.PopoverRight
	}

	colorAnim := ui.Animation{Duration: anim.PlumeDurationBase, Ease: anim.EasePlumeOut, NonMotion: true}

	spec.Body = func(_ ui.Element) {
		ui.Column(c).FillWidth().Gap(theme.Space2).Children(func() {
			ui.Row(c.Key(cfg.Key+"-header")).FillWidth().Height(26).Padding(theme.Space2, theme.Space6, theme.Space4, theme.Space8).
				AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
				ui.Text(c, cfg.Title).FontSize(theme.FontLabel).FontWeight(theme.WeightMedium).
					TextColor(p.InkFaint).SingleLine()
				ui.Spacer(c)
				if cfg.HasCustom {
					resetBtn := ui.ButtonBase(c.Key(cfg.Key+"-reset")).Height(20).Padding(0, theme.Space6).Radius(p.RSM).
						Center().Cursor(ui.CursorPointer).Label("恢复默认")
					hovered := resetBtn.Hovered()
					bg, fg := p.Ink.Alpha(theme.Lerp(0.04, 0.07, p.DarkMix)), p.InkMuted
					if resetBtn.Pressed() {
						bg, fg = p.Elevated, p.Ink
					} else if hovered {
						bg, fg = p.CardHover, p.Ink
					}
					p.Hover(resetBtn.Background(bg).TextColor(fg))
					theme.ApplyPressMotion(resetBtn, resetBtn.Pressed(), reduced)
					resetBtn.Children(func() {
						ui.Text(c, "恢复默认").FontSize(theme.FontLabel).FontWeight(theme.WeightMedium).TextColor(fg).SingleLine()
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
				pinned := inListSet[it.ID]
				inOther := inTopSet[it.ID]
				if isTopSlot {
					pinned = inTopSet[it.ID]
					inOther = inListSet[it.ID]
				}

				rowKey := cfg.Key + "-row-" + it.ID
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
				row := ui.ButtonBase(c.Key(rowKey)).FillWidth().Height(theme.HeightForm).Padding(0, theme.Space8).Radius(rowRadius).
					Label(it.Title + " · " + actionTip)
				disabled := it.Locked || !allowed
				if disabled {
					row.Disabled(true).Opacity(0.66)
				} else {
					row.Cursor(ui.CursorPointer)
				}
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
				if tip != "" {
					theme.AttachTooltip(c, row, tip, theme.TooltipRight)
				}

				hovered := !disabled && row.Hovered()
				pressed := !disabled && row.Pressed()
				rowBg := ui.Transparent
				if pressed {
					rowBg = p.Elevated
				} else if hovered {
					rowBg = p.CardHover
				}
				p.Hover(row.Background(rowBg))
				if !disabled {
					theme.ApplyPressMotion(row, pressed, reduced)
				}

				targetIconFg := p.Icon
				targetTextFg := p.InkMuted
				titleWeight := theme.WeightRegular
				if pinned || hovered || pressed {
					targetIconFg, targetTextFg = p.Ink, p.Ink
				}
				if pinned {
					titleWeight = theme.WeightMedium
				}
				iconFg := p.AnimateColor(row, "icon-fg", targetIconFg, colorAnim)
				textFg := p.AnimateColor(row, "text-fg", targetTextFg, colorAnim)

				targetCheckFg := p.Ink.Alpha(theme.Lerp(0.76, 0.84, p.DarkMix))
				if hovered || pressed {
					targetCheckFg = p.Ink
				}
				checkFg := p.AnimateColor(row, "check-fg", targetCheckFg, colorAnim)

				row.Children(func() {
					ui.Row(c).FillWidth().Gap(theme.Space8).AlignItems(ui.Center).Children(func() {
						ui.Box(c.Key(rowKey + "-icon-slot")).Width(18).Shrink(0).Center().Children(func() {
							kit.AnimatedIcon(c, rowKey+"-ic", it.Icon, 15, iconFg, hovered, reduced)
						})
						ui.Row(c).Grow(1).MinWidth(0).Gap(theme.Space6).AlignItems(ui.Center).Children(func() {
							ui.Text(c, it.Title).FontSize(theme.FontControl).FontWeight(titleWeight).
								TextColor(textFg).SingleLine().Shrink(1).MinWidth(0)
							if it.BadgeCount > 0 {
								buildShortcutBadgePill(c, rowKey+"-badge", it.BadgeCount, it.BadgeDanger, p)
							}
						})
						switch {
						case it.Locked:
							ui.Text(c, "常驻").FontSize(10.5).FontWeight(theme.WeightMedium).TextColor(p.InkMuted).SingleLine()
						case !allowed:
							lockText := "仅快捷"
							if !isTopSlot {
								lockText = "仅顶部"
							}
							ui.Text(c, lockText).FontSize(10.5).FontWeight(theme.WeightMedium).TextColor(p.InkFaint).SingleLine()
						case pinned:
							ui.Box(c.Key(rowKey+"-toggle")).Size(16, 16).Center().Shrink(0).Children(func() {
								ui.Icon(c, icons.Check).Size(13.5, 13.5).TextColor(checkFg)
							})
						case inOther:
							fromText := "顶部"
							if isTopSlot {
								fromText = "快捷"
							}
							ui.Text(c, fromText).FontSize(10.5).FontWeight(theme.WeightMedium).TextColor(p.InkFaint).SingleLine()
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
					})
				}
			}
		})
	}

	kit.Popover(c, p, spec)
}

func (a *view) buildSidebarShortcutContextMenu(c *ui.Context, p theme.Palette) {
	menu := a.SessionList.Shortcuts.ContextMenu
	if menu == nil {
		return
	}
	closeMenu := func() { a.SessionList.Shortcuts.ContextMenu = nil }
	isTopSlot := menu.Slot == state.SidebarNavSlotTopBar
	m := locales.In(c.Locale())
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

	kit.Popover(c, p, kit.PopoverSpec{
		Key:       "sidebar-shortcut-context-menu",
		FromPoint: true,
		Point:     menu.Point,
		Placement: kit.PopoverBottom,
		Align:     kit.PopoverAlignStart,
		Width:     kit.PopoverWidthCompact,
		Role:      ui.RoleMenu,
		Label:     "快捷功能菜单",
		OnClose:   closeMenu,
		Body: func(_ ui.Element) {
			ui.Column(c).FillWidth().Gap(2).Children(func() {
				kit.PopoverMenuItem(c, p, kit.PopoverMenuItemSpec{
					Key:   "sc-ctx-customize",
					Icon:  icons.Sliders,
					Title: customizeTitle,
					OnClick: func() {
						top := isTopSlot
						closeMenu()
						if top {
							a.enterTopNavEditMode(c, true)
						} else {
							a.enterShortcutsEditMode(c, true)
						}
					},
				})
				if targetItem != nil && !targetItem.Locked {
					targetID := targetItem.ID
					otherSlot := state.RailNavSlotTopBar
					moveTitle := "移至顶部导航"
					if isTopSlot {
						otherSlot = state.RailNavSlotShortcutList
						moveTitle = "移至快捷列表"
					}
					if targetItem.NavPlacement.AllowsSlot(otherSlot) {
						kit.PopoverMenuItem(c, p, kit.PopoverMenuItemSpec{
							Key:   "sc-ctx-move-slot",
							Icon:  icons.ArrowRightLeft,
							Title: moveTitle,
							OnClick: func() {
								closeMenu()
								if isTopSlot {
									a.Prefs.ToggleSidebarShortcut(targetID)
								} else {
									a.Prefs.ToggleSidebarTopNav(targetID)
								}
								a.SavePreferences()
							},
						})
					}
					kit.PopoverMenuSeparator(c, p)
					removeTitle := "从侧栏移出"
					if isTopSlot {
						removeTitle = "从顶部导航移出"
					}
					kit.PopoverMenuItem(c, p, kit.PopoverMenuItemSpec{
						Key:    "sc-ctx-remove",
						Icon:   icons.Close,
						Title:  removeTitle,
						Danger: true,
						OnClick: func() {
							closeMenu()
							if isTopSlot {
								a.Prefs.ToggleSidebarTopNav(targetID)
							} else {
								a.Prefs.ToggleSidebarShortcut(targetID)
							}
							a.SavePreferences()
						},
					})
				}
			})
		},
	})
}
