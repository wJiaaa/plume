// sidebar_shortcuts.go 渲染「新对话」下方快捷功能区：顶部固定圆角虚线编辑槽、条目平滑进退场动画与激活左指示胶囊。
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

// buildSidebarTopZone 渲染侧栏顶部固定区：「新对话」主按钮、稳锚顶部虚线自定义编辑槽（仅编辑态展开）与平滑进退场快捷行。
func (a *view) buildSidebarTopZone(c *ui.Context, p theme.Palette, keyPrefix string) {
	m := locales.In(c.Locale())
	catalog := a.buildShortcutCatalog(m)
	byID := make(map[string]sidebarShortcutItem, len(catalog))
	for _, it := range catalog {
		byID[it.ID] = it
	}
	pinned := a.resolvedPinnedShortcuts(catalog)
	pinnedIDs := make([]string, 0, len(pinned))
	pinnedIndex := make(map[string]int, len(pinned))
	for i, item := range pinned {
		pinnedIDs = append(pinnedIDs, item.ID)
		pinnedIndex[item.ID] = i
	}

	st := &a.SessionList.Shortcuts
	if st.ItemRects == nil {
		st.ItemRects = make(map[string]ui.Rect, len(catalog))
	}
	if st.LeavingCollapses == nil {
		st.LeavingCollapses = make(map[string]bool, len(catalog))
	}
	if st.Drag.Active {
		if _, ok := pinnedIndex[st.Drag.ItemID]; !ok {
			st.Drag = state.SidebarShortcutDragState{}
		}
	}
	st.OrderTrack = syncShortcutOrderTrack(st.OrderTrack, pinnedIDs, catalog, st.LeavingCollapses)

	reduced := p.Reduced || a.ReduceMotion(c)
	editOpen := st.EditMode || st.PickerOpen
	canDrag := len(pinned) > 1

	ui.Column(c.Key(keyPrefix+"sidebar-top-zone")).FillWidth().Shrink(0).Padding(6, 10, 4, 10).Children(func() {
		a.newChatRow(c, p)

		// 固定在「新对话」正下方的 0px 稳定锚点：无论下方增删多少项或虚线槽展开到何处，右侧「自定义侧栏」浮层始终纹丝不动。
		ui.Box(c.Key(keyPrefix + "shortcuts-top-anchor")).FillWidth().Height(0).Shrink(0).
			IgnoreInput(true).Bind(&st.TopAnchorHandle)

		// 虚线「+」自定义编辑槽固定在全部快捷项正上方，仅长按或右键调出自定义编辑态时平滑展开。
		anim.PlumeCollapse(c, keyPrefix+"shortcuts-edit-slot", editOpen, reduced, func() {
			ui.Box(c.Key(keyPrefix+"shortcuts-edit-wrap")).FillWidth().Padding(5, 0, 2, 0).Children(func() {
				a.buildShortcutEditHeaderSlot(c, p, keyPrefix, reduced)
			})
		})

		// 有序进退场槽位：新增项自 grow=0 平滑展开左滑淡入，移出项原地收拢淡出，不引起突变跳动。
		if len(st.OrderTrack) > 0 {
			listTopPad := float32(0)
			if len(pinned) > 0 || len(st.LeavingCollapses) > 0 {
				listTopPad = 3
			}
			ui.Column(c.Key(keyPrefix+"shortcuts-list")).FillWidth().Padding(listTopPad, 0, 0, 0).Children(func() {
				for _, id := range st.OrderTrack {
					item, ok := byID[id]
					if !ok {
						continue
					}
					idx, isPinned := pinnedIndex[id]
					rowKey := keyPrefix + "shortcut-slot-" + id
					shown := anim.PlumeCollapse(c, rowKey, isPinned, reduced, func() {
						rowWrap := ui.Column(c.Key(rowKey+"-slide")).FillWidth().Padding(1, 0, 1, 0)
						enterT := float32(0)
						if isPinned {
							enterT = 1
						}
						slideP := anim.AnimateToOrJump(rowWrap, "slide-x", enterT, ui.Animation{
							Duration:  anim.PlumeDurationBase,
							Ease:      anim.EasePlumeOut,
							NonMotion: true,
						}, reduced)
						if slideP < 0.999 {
							rowWrap.Translate(-8*(1-slideP), 0)
						}
						rowWrap.Children(func() {
							a.buildSidebarShortcutRow(c, p, keyPrefix, idx, item, pinnedIDs, isPinned && canDrag, editOpen, reduced)
						})
					})
					if !isPinned {
						if shown > 0.5 {
							st.LeavingCollapses[id] = true
						} else {
							delete(st.LeavingCollapses, id)
						}
					} else {
						delete(st.LeavingCollapses, id)
					}
				}
			})
		}
	})
}

func (a *view) buildSidebarShortcutRow(
	c *ui.Context,
	p theme.Palette,
	keyPrefix string,
	idx int,
	item sidebarShortcutItem,
	pinnedIDs []string,
	canDrag, editMode, reduced bool,
) {
	st := &a.SessionList.Shortcuts
	dragTargetBefore := canDrag && st.Drag.Started && st.Drag.To == idx && st.Drag.From > idx
	dragTargetAfter := canDrag && st.Drag.Started && st.Drag.To == idx && st.Drag.From < idx
	if dragTargetBefore {
		drawShortcutDropLine(c, keyPrefix+"sc-drop-before-"+item.ID, p.Accent)
	}

	rowKey := keyPrefix + "shortcut-" + item.ID
	shell := ui.Box(c.Key(rowKey)).FillWidth().Height(30).Radius(p.RBtn)
	if canDrag {
		if r := shell.Bounds(); r.H > 0 {
			st.ItemRects[item.ID] = r
		}
	}
	draggingThis := canDrag && st.Drag.Started && st.Drag.ItemID == item.ID
	if draggingThis {
		shell.Opacity(0.42)
	}

	active := a.isShortcutActive(item.ID)
	hovered := shell.Hovered()
	pressed := false
	var chargeProgress float32
	shell.Children(func() {
		mainBtn := ui.ButtonBase(c.Key(rowKey+"-btn")).FillWidth().Height(30).Padding(0, 8, 0, 10).Radius(p.RBtn).
			Cursor(ui.CursorPointer).Label(item.Title)
		pressed = mainBtn.Pressed()
		if mainBtn.RightClicked() {
			a.openShortcutContextMenu(mainBtn, item.ID, item.Title)
		}

		dragSuppressed, lpSuppressed := a.handleShortcutPointer(c, mainBtn, shell, item, idx, pinnedIDs, canDrag, &chargeProgress)

		iconFg, textFg, weight := p.Icon, p.InkMuted, theme.WeightRegular
		if active || hovered || pressed {
			iconFg, textFg = p.Ink, p.Ink
		}
		if active {
			weight = theme.WeightMedium
		}
		theme.ApplyPressMotion(mainBtn, pressed && !st.Drag.Started, reduced)
		showEditRemove := editMode && !st.Drag.Started
		mainBtn.Children(func() {
			rowPadRight := float32(0)
			if showEditRemove {
				rowPadRight = 24
			}
			ui.Row(c).FillWidth().Padding(0, rowPadRight, 0, 0).Gap(8).AlignItems(ui.Center).Children(func() {
				if editMode {
					gripFg := p.InkFaint
					if hovered {
						gripFg = p.InkMuted
					}
					p.Motion(
						ui.Box(c.Key(rowKey+"-grip")).Size(12, 16).Center().Shrink(0),
						anim.HoverRevealTransition(),
					).Children(func() {
						ui.Icon(c, icons.GripVertical).Size(12, 12).TextColor(gripFg)
					})
				}
				kit.AnimatedIcon(c, rowKey+"-icon", item.Icon, 15, iconFg, hovered && !st.Drag.Started, reduced)
				ui.Text(c, item.Title).FontSize(13.5).FontWeight(weight).TextColor(textFg).SingleLine().Grow(1).MinWidth(0)
				if !showEditRemove && !active && item.BadgeCount > 0 {
					buildShortcutBadgePill(c, rowKey+"-badge", item.BadgeCount, item.BadgeDanger, p)
				}
			})
		})
		if !dragSuppressed && !lpSuppressed && mainBtn.Clicked() {
			a.activateShortcut(c, item.ID)
		}

		// 左侧激活态弹性伸缩强调色胶囊条（静息为 0，激活平滑伸展至 14px）。
		pillTarget := float32(0)
		if active && !editMode {
			pillTarget = 1
		}
		pillP := anim.AnimateToOrJump(shell, "active-pill", pillTarget, ui.Animation{
			Duration:  anim.PlumeDurationBase,
			Ease:      anim.EasePlumeOut,
			NonMotion: true,
		}, reduced)
		if pillP > 0.02 {
			pillH := 14 * pillP
			ui.Box(c.Key(rowKey + "-pill")).Absolute().Left(2).Top((30 - pillH) / 2).Width(2.5).Height(pillH).
				Radius(1.25).Background(p.Accent.Alpha(pillP)).IgnoreInput(true)
		}

		if showEditRemove {
			p.Motion(
				ui.Row(c.Key(rowKey+"-remove-wrap")).Absolute().Right(5).Top(4).Height(22).AlignItems(ui.Center),
				anim.HoverRevealTransition(),
			).Children(func() {
				kit.SidebarSmallIconButton(c, rowKey+"-remove", "从侧栏移出 "+item.Title, "从侧栏移出", icons.Close, false, p, func() {
					a.Prefs.ToggleSidebarShortcut(item.ID)
					a.SavePreferences()
				}, nil)
			})
		}
	})

	bg := ui.Transparent
	if pressed {
		bg = p.Elevated
	} else if active || hovered {
		bg = p.CardHover
	}
	p.Hover(shell.Background(bg))
	if chargeProgress > 0.01 {
		prog := chargeProgress
		shell.DrawOver(func(painter *ui.Painter, r ui.Rect) {
			drawLongPressChargeOverlay(painter, r, prog, p.Accent)
		})
	}

	if dragTargetAfter {
		drawShortcutDropLine(c, keyPrefix+"sc-drop-after-"+item.ID, p.Accent)
	}
}

// buildShortcutEditHeaderSlot 渲染固定位于全部快捷项正上方的圆角虚线「+ 添加功能」槽与「完成」收起钮。
func (a *view) buildShortcutEditHeaderSlot(c *ui.Context, p theme.Palette, keyPrefix string, reduced bool) {
	st := &a.SessionList.Shortcuts
	ui.Row(c.Key(keyPrefix + "shortcuts-edit-bar")).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
		btn := ui.ButtonBase(c.Key(keyPrefix+"btn-customize-shortcuts")).Grow(1).MinWidth(0).Height(28).Padding(0, 10).
			Radius(p.RBtn).Center().Cursor(ui.CursorPointer).Label("自定义侧栏功能")
		hovered := btn.Hovered()
		pressed := btn.Pressed()

		fillBg := ui.Transparent
		strokeCol := p.Ink.Alpha(theme.Lerp(0.18, 0.24, p.DarkMix))
		fg := p.InkMuted
		switch {
		case pressed:
			fillBg = p.Elevated
			strokeCol = p.Ink.Alpha(theme.Lerp(0.34, 0.44, p.DarkMix))
			fg = p.Ink
		case st.PickerOpen:
			fillBg = p.CardHover
			strokeCol = p.Ink.Alpha(theme.Lerp(0.32, 0.42, p.DarkMix))
			fg = p.Ink
		case hovered:
			fillBg = p.Ink.Alpha(theme.Lerp(0.04, 0.07, p.DarkMix))
			strokeCol = p.Ink.Alpha(theme.Lerp(0.32, 0.42, p.DarkMix))
			fg = p.Ink
		}
		p.Hover(btn.Background(fillBg).TextColor(fg))
		theme.ApplyPressMotion(btn, pressed, reduced)
		btn.Draw(func(painter *ui.Painter, r ui.Rect) {
			if r.W <= 2 || r.H <= 2 {
				return
			}
			painter.StrokePath(dashedRoundedRectPath(r, p.RBtn), 1, strokeCol)
		})
		btn.Children(func() {
			ui.Row(c).Gap(5).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
				kit.AnimatedIcon(c, keyPrefix+"btn-customize-plus", icons.Plus, 13.5, fg, hovered || st.PickerOpen, reduced)
				ui.Text(c, "添加功能").FontSize(12).FontWeight(theme.WeightMedium).TextColor(fg).SingleLine()
			})
		})
		btn.OnClick(func() {
			a.toggleShortcutsPicker(c)
		})

		doneBtn := ui.ButtonBase(c.Key(keyPrefix+"btn-customize-done")).Height(28).Padding(0, 9).Radius(p.RBtn).
			Center().Shrink(0).Cursor(ui.CursorPointer).Label("完成自定义")
		doneHovered := doneBtn.Hovered()
		donePressed := doneBtn.Pressed()
		doneBg := p.Ink.Alpha(theme.Lerp(0.05, 0.08, p.DarkMix))
		doneFg := p.InkMuted
		if donePressed {
			doneBg = p.Elevated
			doneFg = p.Ink
		} else if doneHovered {
			doneBg = p.CardHover
			doneFg = p.Ink
		}
		p.Hover(doneBtn.Background(doneBg).TextColor(doneFg))
		theme.ApplyPressMotion(doneBtn, donePressed, reduced)
		doneBtn.Children(func() {
			ui.Text(c, "完成").FontSize(12).FontWeight(theme.WeightMedium).TextColor(doneFg).SingleLine()
		})
		doneBtn.OnClick(func() {
			a.exitShortcutsEditMode(c)
		})
	})
}
