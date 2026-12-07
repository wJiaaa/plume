// sidebar_nav_more.go 负责侧栏双自定义导航入口的溢出切分纯函数以及入口一、入口二溢出「更多」菜单浮层渲染。
package rail

import (
	"strconv"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const (
	topNavItemHeight   = float32(30)
	topNavIconWidth    = float32(34)
	topNavItemGap      = float32(4)
	topNavEditGap      = float32(6)
	topNavExpandedMinW = float32(66)
	topNavExpandedMaxW = float32(130)
)

// estimateTopNavLabelWidth 按中英文字符宽度精准估算顶部胶囊文字净宽，左右对称且杜绝单行省略截断。
func estimateTopNavLabelWidth(title string) float32 {
	var w float32
	for _, r := range title {
		if r > 0x7f {
			w += 13.4
		} else {
			w += 7.8
		}
	}
	return min(float32(88), max(float32(28), w+4))
}

// topNavLabelWrapWidth 返回激活胶囊文字容器的总宽（含左 5px + 右 10px 内边距，使胶囊左右视觉留白对称）。
func topNavLabelWrapWidth(title string) float32 {
	return estimateTopNavLabelWidth(title) + 15
}

// topNavExpandedWidth 计算顶部导航项处于选中 Pill 胶囊态（9px 左内边距 + 16px 图标 + 文字容器）时的目标宽度。
func topNavExpandedWidth(title string) float32 {
	raw := float32(9) + 16 + topNavLabelWrapWidth(title)
	return min(topNavExpandedMaxW, max(topNavExpandedMinW, raw))
}

func topNavSlotBudgetWidth(item sidebarShortcutItem, activeID string) float32 {
	if item.ID == activeID {
		return topNavExpandedWidth(item.Title)
	}
	return topNavIconWidth
}

// partitionTopNavItems 根据侧栏实时可用宽度与软上限切分顶部横向胶囊栏的直出项与溢出项。
// 永远保证至少展示首位「主页」项；编辑态自动为尾部原地「+」与「完成」按钮预留空间，避免溢出侧栏右缘。
func partitionTopNavItems(
	items []sidebarShortcutItem,
	activeID string,
	availW float32,
	maxVisible int,
	editMode bool,
) (visible, overflow []sidebarShortcutItem) {
	if len(items) == 0 {
		return nil, nil
	}
	if availW <= 0 {
		availW = kit.SidebarDefaultWidth - 20
	}
	if maxVisible <= 0 {
		maxVisible = state.SidebarTopNavMaxVisible
	}
	gap := topNavItemGap
	editReserve := float32(0)
	if editMode {
		// 编辑态所有项统一收缩为等宽紧凑图标，既为尾部「+」「完成」留足空间，也让横向拖拽重排手感更规整。
		activeID = ""
		gap = topNavEditGap
		editReserve = 30 + gap + 42 + gap
	}
	effectiveAvail := max(topNavExpandedMinW, availW-editReserve)

	var totalW float32
	for i, it := range items {
		if i > 0 {
			totalW += gap
		}
		totalW += topNavSlotBudgetWidth(it, activeID)
	}
	if len(items) <= maxVisible && totalW <= effectiveAvail+0.5 {
		return items, nil
	}

	moreReserve := topNavIconWidth + gap
	budget := max(topNavExpandedMinW, effectiveAvail-moreReserve)
	var used float32
	cut := 0
	for i, it := range items {
		if i >= maxVisible {
			break
		}
		need := topNavSlotBudgetWidth(it, activeID)
		if i > 0 {
			need += gap
		}
		if i > 0 && used+need > budget+0.5 {
			break
		}
		used += need
		cut = i + 1
	}
	if cut < 1 {
		cut = 1
	}
	if cut >= len(items) {
		return items, nil
	}
	return items[:cut], items[cut:]
}

// partitionShortcutListItems 按直出条数上限切分「新对话」下方快捷列表；编辑态临时全部展开以便排序管理。
func partitionShortcutListItems(items []sidebarShortcutItem, maxVisible int, editMode bool) (visible, overflow []sidebarShortcutItem) {
	if len(items) == 0 {
		return nil, nil
	}
	if maxVisible <= 0 {
		maxVisible = state.SidebarShortcutMaxVisible
	}
	if editMode || len(items) <= maxVisible {
		return items, nil
	}
	return items[:maxVisible], items[maxVisible:]
}

func overflowHasActiveAndBadge(items []sidebarShortcutItem, isActive func(string) bool) (activeTitle string, badgeSum int) {
	for _, it := range items {
		if isActive != nil && isActive(it.ID) && activeTitle == "" {
			activeTitle = it.Title
		}
		if it.BadgeCount > 0 {
			badgeSum += it.BadgeCount
		}
	}
	return activeTitle, badgeSum
}

func (a *view) buildTopNavMorePopover(c *ui.Context, p theme.Palette) {
	st := &a.SessionList.Shortcuts
	if !st.TopMoreOpen {
		return
	}
	m := locales.In(c.Locale())
	catalog := a.buildShortcutCatalog(m)
	topNav, _ := a.resolveDualNavPinned(catalog)
	availW := max(float32(0), a.resolvedSidebarInnerWidth(c)-20)
	_, overflow := partitionTopNavItems(topNav, a.activeTopNavID(), availW, state.SidebarTopNavMaxVisible, st.TopNavEditMode || st.TopNavPickerOpen)
	if len(overflow) == 0 {
		st.TopMoreOpen = false
		return
	}
	a.buildNavOverflowMenu(c, p, navOverflowSpec{
		Key:            "sidebar-topnav-more-menu",
		Label:          "更多顶部导航",
		CustomizeTitle: "自定义顶部导航",
		Slot:           state.SidebarNavSlotTopBar,
		AnchorHandle:   st.TopMoreHandle,
		Placement:      kit.PopoverBottom,
		Items:          overflow,
		OnClose: func() {
			st.TopMoreOpen = false
			st.TopMoreClosedAt = c.Now()
		},
	})
}

func (a *view) buildShortcutListMorePopover(c *ui.Context, p theme.Palette) {
	st := &a.SessionList.Shortcuts
	if !st.ListMoreOpen {
		return
	}
	m := locales.In(c.Locale())
	catalog := a.buildShortcutCatalog(m)
	_, shortcuts := a.resolveDualNavPinned(catalog)
	_, overflow := partitionShortcutListItems(shortcuts, state.SidebarShortcutMaxVisible, st.EditMode || st.PickerOpen)
	if len(overflow) == 0 {
		st.ListMoreOpen = false
		return
	}
	a.buildNavOverflowMenu(c, p, navOverflowSpec{
		Key:            "sidebar-list-more-menu",
		Label:          "更多快捷功能",
		CustomizeTitle: "自定义快捷列表",
		Slot:           state.SidebarNavSlotShortcutList,
		AnchorHandle:   st.ListMoreHandle,
		Placement:      kit.PopoverRight,
		Items:          overflow,
		OnClose: func() {
			st.ListMoreOpen = false
			st.ListMoreClosedAt = c.Now()
		},
	})
}

type navOverflowSpec struct {
	Key, Label, CustomizeTitle, Slot string
	AnchorHandle                     ui.Handle
	Placement                        kit.PopoverPlacement
	Items                            []sidebarShortcutItem
	OnClose                          func()
}

func (a *view) buildNavOverflowMenu(c *ui.Context, p theme.Palette, cfg navOverflowSpec) {
	reduced := p.Reduced || a.ReduceMotion(c)
	rowRadius := kit.PopoverRowRadius(p)
	spec := kit.PopoverSpec{
		Key:          cfg.Key,
		AnchorHandle: cfg.AnchorHandle,
		Placement:    cfg.Placement,
		Align:        kit.PopoverAlignStart,
		Width:        kit.PopoverWidthCompact,
		MaxHeight:    kit.PopoverMaxHeight,
		Surface:      kit.PopoverSurfaceMenu,
		Role:         ui.RoleMenu,
		Label:        cfg.Label,
		OnClose:      cfg.OnClose,
	}
	if !c.Resolve(cfg.AnchorHandle).Valid() {
		spec.AnchorHandle = ui.Handle{}
		spec.FromPoint = true
		spec.Point = ui.Point{X: kit.SidebarDefaultWidth + 8, Y: kit.MainToolbarHeight + 44}
		spec.Placement = kit.PopoverRight
	}

	spec.Body = func(_ ui.Element) {
		ui.Column(c).FillWidth().Gap(2).Children(func() {
			for _, item := range cfg.Items {
				it := item
				active := a.isTopNavItemActive(it.ID)
				rowKey := cfg.Key + "-item-" + it.ID
				row := ui.ButtonBase(c.Key(rowKey)).FillWidth().Height(theme.HeightForm).Padding(0, theme.Space8).Radius(rowRadius).
					Cursor(ui.CursorPointer).Label(it.Title)
				hovered := row.Hovered()
				pressed := row.Pressed()
				bg := ui.Transparent
				if pressed {
					bg = p.Elevated
				} else if active || hovered {
					bg = p.CardHover
				}
				p.Hover(row.Background(bg))
				theme.ApplyPressMotion(row, pressed, reduced)

				iconFg, textFg, weight := p.Icon, p.Ink, theme.WeightRegular
				if active || hovered || pressed {
					iconFg = p.Ink
				}
				if active {
					weight = theme.WeightMedium
				}
				row.Children(func() {
					ui.Row(c).FillWidth().Gap(theme.Space8).AlignItems(ui.Center).Children(func() {
						ui.Box(c.Key(rowKey + "-ic-slot")).Width(18).Shrink(0).Center().Children(func() {
							kit.AnimatedIcon(c, rowKey+"-ic", it.Icon, 15, iconFg, hovered, reduced)
						})
						ui.Text(c, it.Title).FontSize(theme.FontControl).FontWeight(weight).
							TextColor(textFg).SingleLine().Grow(1).MinWidth(0)
						if it.BadgeCount > 0 {
							buildShortcutBadgePill(c, rowKey+"-badge", it.BadgeCount, it.BadgeDanger, p)
						} else if active {
							ui.Icon(c, icons.Check).Size(13, 13).TextColor(p.Ink)
						}
					})
				})
				if row.RightClicked() {
					cfg.OnClose()
					if cfg.Slot == state.SidebarNavSlotTopBar {
						a.openTopNavContextMenu(row, it.ID, it.Title)
					} else {
						a.openShortcutContextMenu(row, it.ID, it.Title)
					}
				}
				if row.Clicked() {
					cfg.OnClose()
					a.activateNavItem(c, it.ID)
				}
			}

			kit.PopoverMenuSeparator(c, p)
			kit.PopoverMenuItem(c, p, kit.PopoverMenuItemSpec{
				Key:   cfg.Key + "-customize",
				Icon:  icons.Sliders,
				Title: cfg.CustomizeTitle,
				OnClick: func() {
					cfg.OnClose()
					if cfg.Slot == state.SidebarNavSlotTopBar {
						a.enterTopNavEditMode(c, true)
					} else {
						a.enterShortcutsEditMode(c, true)
					}
				},
			})
		})
	}
	kit.Popover(c, p, spec)
}

func (a *view) resolvedSidebarInnerWidth(c *ui.Context) float32 {
	if c == nil {
		return kit.SidebarDefaultWidth
	}
	winW, _ := c.Size()
	if winW > 0 && winW < kit.CompactWindowWidth {
		return min(kit.SidebarDefaultWidth, max(float32(220), winW-kit.CardInset*2-36))
	}
	w, _ := a.sidebarWidthFor(winW)
	return w
}

// buildShortcutListMoreRow 渲染入口二（新对话下方快捷列表）超出条数后的底端「更多」收纳行，并与编辑态退场缩进同频对齐。
func (a *view) buildShortcutListMoreRow(c *ui.Context, p theme.Palette, keyPrefix string, overflow []sidebarShortcutItem, overflowCount int, listEditP float32, interactive, reduced bool) {
	st := &a.SessionList.Shortcuts
	activeTitle, badgeSum := overflowHasActiveAndBadge(overflow, a.isShortcutActive)
	active := activeTitle != "" || st.ListMoreOpen

	rowKey := keyPrefix + "shortcut-list-more"
	shell := ui.Box(c.Key(rowKey)).FillWidth().Height(30).Radius(p.RBtn).Bind(&st.ListMoreHandle)
	hovered := interactive && shell.Hovered()
	pressed := false
	shell.Children(func() {
		btn := ui.ButtonBase(c.Key(rowKey+"-btn")).FillWidth().Height(30).Padding(0, 8, 0, 10+20*listEditP).Radius(p.RBtn).
			Cursor(ui.CursorPointer).Label("更多快捷功能")
		if !interactive {
			btn.IgnoreInput(true)
		}
		pressed = interactive && btn.Pressed()
		theme.ApplyPressMotion(btn, pressed, reduced)

		iconFg, textFg, weight := p.Icon, p.InkMuted, theme.WeightRegular
		if active || hovered || pressed {
			iconFg, textFg = p.Ink, p.Ink
		}
		if activeTitle != "" {
			weight = theme.WeightMedium
		}
		btn.Children(func() {
			ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
				kit.AnimatedIcon(c, rowKey+"-icon", icons.MoreHorizontal, 15, iconFg, hovered, reduced)
				title := "更多"
				if activeTitle != "" {
					title = "更多 · " + truncateNavLabel(activeTitle, 6)
				}
				ui.Text(c, title).FontSize(13.5).FontWeight(weight).TextColor(textFg).SingleLine().Grow(1).MinWidth(0)
				if badgeSum > 0 {
					buildShortcutBadgePill(c, rowKey+"-badge", badgeSum, true, p)
				} else {
					ui.Text(c, strconv.Itoa(overflowCount)).FontSize(11).FontWeight(theme.WeightMedium).TextColor(p.InkFaint).SingleLine()
				}
			})
		})
		if interactive && btn.RightClicked() {
			a.openShortcutContextMenu(btn, "", "")
		}
		if interactive && btn.Clicked() {
			a.toggleListMore(c)
		}

		pillTarget := float32(0)
		if activeTitle != "" && listEditP < 0.25 {
			pillTarget = 1
		}
		pillP := anim.AnimateToOrJump(shell, "list-more-active-pill", pillTarget, ui.Animation{Duration: anim.PlumeDurationBase, Ease: anim.EasePlumeOut, NonMotion: true}, reduced)
		if pillP > 0.02 {
			pillH := 14 * pillP
			ui.Box(c.Key(rowKey + "-pill")).Absolute().Left(2).Top((30 - pillH) / 2).Width(2.5).Height(pillH).
				Radius(1.25).Background(p.Accent.Alpha(pillP)).IgnoreInput(true)
		}
	})

	bg := ui.Transparent
	if pressed {
		bg = p.Elevated
	} else if active || hovered {
		bg = p.CardHover
	}
	p.Hover(shell.Background(bg))
}

func truncateNavLabel(s string, maxRunes int) string {
	if utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	return string([]rune(s)[:maxRunes]) + "…"
}
