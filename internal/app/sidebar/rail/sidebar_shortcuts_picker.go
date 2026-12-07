// sidebar_shortcuts_picker.go 渲染稳锚在侧栏顶部右缘的「自定义侧栏」管理浮层与快捷区右键上下文菜单。
package rail

import (
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *view) buildSidebarShortcutsPicker(c *ui.Context, p theme.Palette) {
	a.buildSidebarShortcutContextMenu(c, p)

	st := &a.SessionList.Shortcuts
	if !st.PickerOpen {
		return
	}
	m := locales.In(c.Locale())
	catalog := a.buildShortcutCatalog(m)
	rowRadius := kit.PopoverRowRadius(p)
	reduced := p.Reduced || a.ReduceMotion(c)

	// 锚定在「新对话」正下方 0px 固定锚点：无论增删多少条目或虚线编辑槽展开收起，浮层 Y 坐标纹丝不动。
	spec := kit.PopoverSpec{
		Key:          "sidebar-shortcuts-picker",
		AnchorHandle: st.TopAnchorHandle,
		Placement:    kit.PopoverRight,
		Align:        kit.PopoverAlignStart,
		Width:        kit.PopoverWidthDefault,
		MaxHeight:    kit.PopoverMaxHeight,
		Surface:      kit.PopoverSurfaceMenu,
		Role:         ui.RoleDialog,
		Label:        "自定义侧栏功能",
		OnClose: func() {
			st.PickerOpen = false
			st.PickerClosedAt = c.Now()
		},
	}
	if !c.Resolve(st.TopAnchorHandle).Valid() {
		spec.AnchorHandle = ui.Handle{}
		spec.FromPoint = true
		spec.Point = ui.Point{X: kit.SidebarDefaultWidth + 8, Y: kit.MainToolbarHeight + 44}
		spec.Placement = kit.PopoverRight
	}

	colorAnim := ui.Animation{Duration: anim.PlumeDurationBase, Ease: anim.EasePlumeOut, NonMotion: true}

	spec.Body = func(_ ui.Element) {
		ui.Column(c).FillWidth().Gap(theme.Space2).Children(func() {
			ui.Row(c.Key("sc-picker-header")).FillWidth().Padding(theme.Space4, theme.Space6, theme.Space6, theme.Space8).
				AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
				ui.Text(c, "自定义侧栏").FontSize(theme.FontLabel).FontWeight(theme.WeightMedium).
					TextColor(p.InkFaint).SingleLine()
				ui.Spacer(c)
				if a.Prefs.HasCustomSidebarShortcuts() {
					resetBtn := ui.ButtonBase(c.Key("sc-picker-reset")).Height(20).Padding(0, theme.Space6).Radius(p.RSM).
						Center().Cursor(ui.CursorPointer).Label("恢复默认")
					hovered := resetBtn.Hovered()
					bg, fg := ui.Transparent, p.InkMuted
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
					resetBtn.OnClick(func() {
						a.Prefs.ResetSidebarShortcuts()
						a.SavePreferences()
					})
				}
			})

			for _, item := range catalog {
				it := item
				pinned := a.Prefs.IsSidebarShortcutPinned(it.ID)
				rowKey := "sc-pick-" + it.ID
				actionTip := "固定到侧栏"
				if pinned {
					actionTip = "从侧栏移出"
				}
				row := ui.ButtonBase(c.Key(rowKey)).FillWidth().Height(theme.HeightForm).Padding(0, theme.Space8).Radius(rowRadius).
					Cursor(ui.CursorPointer).Label(it.Title + " · " + actionTip)
				if it.Description != "" {
					theme.AttachTooltip(c, row, it.Description, theme.TooltipRight)
				}
				hovered := row.Hovered()
				pressed := row.Pressed()
				rowBg := ui.Transparent
				if pressed {
					rowBg = p.Elevated
				} else if hovered {
					rowBg = p.CardHover
				}
				p.Hover(row.Background(rowBg))
				theme.ApplyPressMotion(row, pressed, reduced)

				targetIconFg := p.Icon
				targetTextFg := p.InkMuted
				titleWeight := theme.WeightRegular
				if pinned {
					targetIconFg = p.Ink
					targetTextFg = p.Ink
					titleWeight = theme.WeightMedium
				} else if hovered || pressed {
					targetIconFg = p.Ink
					targetTextFg = p.Ink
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
						ui.Box(c.Key(rowKey+"-toggle")).Size(16, 16).Center().Shrink(0).Children(func() {
							if pinned {
								ui.Icon(c, icons.Check).Size(13.5, 13.5).TextColor(checkFg)
							}
						})
					})
				})
				row.OnClick(func() {
					a.Prefs.ToggleSidebarShortcut(it.ID)
					a.SavePreferences()
				})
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
					Title: "自定义快捷功能",
					OnClick: func() {
						closeMenu()
						a.enterShortcutsEditMode(c, true)
					},
				})
				if menu.ItemID != "" {
					targetID := menu.ItemID
					kit.PopoverMenuSeparator(c, p)
					kit.PopoverMenuItem(c, p, kit.PopoverMenuItemSpec{
						Key:    "sc-ctx-remove",
						Icon:   icons.Close,
						Title:  "从侧栏移出",
						Danger: true,
						OnClick: func() {
							closeMenu()
							a.Prefs.ToggleSidebarShortcut(targetID)
							a.SavePreferences()
						},
					})
				}
			})
		},
	})
}
