// sidebar_shortcuts.go 渲染「新对话」下方快捷功能区：顶部固定圆角虚线编辑槽、条目平滑进退场动画与激活左指示胶囊。
package rail

import (
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const shortcutEditSlotHeight, shortcutRowSlotHeight = float32(35), float32(32)

var (
	shortcutEditOpenAnim  = ui.Animation{Spring: ui.SpringOptions{Duration: 260 * time.Millisecond, Bounce: 0.06}, NonMotion: true}
	shortcutEditCloseAnim = ui.Animation{Spring: ui.SpringOptions{Duration: 220 * time.Millisecond, Bounce: 0}, NonMotion: true}
	shortcutRowMotionAnim = shortcutEditCloseAnim
)

// buildSidebarTopNavOnly 在插件自定义接管左侧主侧栏主体区时，仅保留最顶部入口一横向胶囊导航栏，
// 与默认侧栏顶栏保持 0px 像素对齐，确保用户随时可切回主页或其他插件入口。
func (a *view) buildSidebarTopNavOnly(c *ui.Context, p theme.Palette, keyPrefix string, availW float32) {
	m := locales.In(c.Locale())
	catalog := a.buildShortcutCatalog(m)
	topNavPinned, _ := a.resolveDualNavPinned(catalog)
	st := &a.SessionList.Shortcuts
	if st.TopNavRects == nil {
		st.TopNavRects = make(map[string]ui.Rect, len(catalog))
	}
	reduced := p.Reduced || a.ReduceMotion(c)
	topNavEditOpen := st.TopNavEditMode || st.TopNavPickerOpen
	ui.Column(c.Key(keyPrefix+"sidebar-top-zone")).FillWidth().Shrink(0).Padding(4, 10, 4, 10).Children(func() {
		a.buildSidebarTopNavBar(c, p, keyPrefix, availW, topNavPinned, topNavEditOpen, reduced)
	})
}

// buildSidebarTopZone 渲染侧栏顶部固定区：入口一（顶部横向胶囊导航栏）、「新对话」主按钮、稳锚虚线自定义编辑槽与入口二（快捷列表及溢出更多行）。
func (a *view) buildSidebarTopZone(c *ui.Context, p theme.Palette, keyPrefix string, availW float32) {
	m := locales.In(c.Locale())
	catalog := a.buildShortcutCatalog(m)
	byID := make(map[string]sidebarShortcutItem, len(catalog))
	for _, it := range catalog {
		byID[it.ID] = it
	}
	topNavPinned, listPinned := a.resolveDualNavPinned(catalog)
	st := &a.SessionList.Shortcuts
	if st.ItemRects == nil {
		st.ItemRects = make(map[string]ui.Rect, len(catalog))
	}
	if st.LeavingCollapses == nil {
		st.LeavingCollapses = make(map[string]bool, len(catalog))
	}

	reduced := p.Reduced || a.ReduceMotion(c)
	topNavEditOpen := st.TopNavEditMode || st.TopNavPickerOpen
	listEditOpen := st.EditMode || st.PickerOpen

	visibleList, overflowList := partitionShortcutListItems(listPinned, state.SidebarShortcutMaxVisible, listEditOpen)
	pinnedIDs := make([]string, 0, len(visibleList))
	pinnedIndex := make(map[string]int, len(visibleList))
	for i, item := range visibleList {
		pinnedIDs = append(pinnedIDs, item.ID)
		pinnedIndex[item.ID] = i
	}
	if st.Drag.Active {
		if _, ok := pinnedIndex[st.Drag.ItemID]; !ok {
			st.Drag = state.SidebarShortcutDragState{}
		}
	}
	st.OrderTrack = syncShortcutOrderTrack(st.OrderTrack, pinnedIDs, catalog, st.LeavingCollapses)
	canDrag := len(visibleList) > 1

	ui.Column(c.Key(keyPrefix+"sidebar-top-zone")).FillWidth().Shrink(0).Padding(4, 10, 4, 10).Children(func() {
		a.buildSidebarTopNavBar(c, p, keyPrefix, availW, topNavPinned, topNavEditOpen, reduced)
		ui.Box(c.Key(keyPrefix + "topnav-gap")).FillWidth().Height(4).Shrink(0)
		a.newChatRow(c, p)

		// 固定在「新对话」正下方的 0px 稳定锚点：无论下方增删多少项或虚线槽展开到何处，右侧「自定义快捷列表」浮层始终纹丝不动。
		ui.Box(c.Key(keyPrefix + "shortcuts-top-anchor")).FillWidth().Height(0).Shrink(0).
			IgnoreInput(true).Bind(&st.TopAnchorHandle)

		// 入口二专属同步微动效编辑槽：居中无裁切刚体缩放展开/收起，零顶切、零底切、零白雾、零毛边残影。
		listEditP := a.buildAnimatedShortcutEditSlot(c, p, keyPrefix, listEditOpen, reduced)
		closingListEdit := !listEditOpen && listEditP > 0.01

		// 有序进退场槽位与互补「更多」行：以固定高度刚体缩放替代 PlumeCollapse，彻底消除纯白膏药遮罩与退出抽搐。
		wantMore := !listEditOpen && len(overflowList) > 0
		overflowCount := max(len(overflowList), max(0, len(listPinned)-state.SidebarShortcutMaxVisible))
		if len(st.OrderTrack) > 0 || wantMore || overflowCount > 0 {
			listTopPad := float32(0)
			if len(visibleList) > 0 || len(st.LeavingCollapses) > 0 || wantMore {
				listTopPad = 3
			}
			ui.Column(c.Key(keyPrefix+"shortcuts-list")).FillWidth().Padding(listTopPad, 0, 0, 0).Children(func() {
				for _, id := range st.OrderTrack {
					if id == state.SidebarTopNavHome {
						continue
					}
					item, ok := byID[id]
					if !ok {
						continue
					}
					idx, isPinned := pinnedIndex[id]
					rowP := a.buildAnimatedShortcutRowSlot(c, p, keyPrefix, idx, item, pinnedIDs, isPinned, isPinned && canDrag, listEditOpen, listEditP, closingListEdit, reduced)
					if !isPinned && rowP > 0.02 {
						st.LeavingCollapses[id] = true
					} else {
						delete(st.LeavingCollapses, id)
					}
				}
				a.buildAnimatedShortcutMoreSlot(c, p, keyPrefix, wantMore, overflowList, overflowCount, listEditP, closingListEdit, reduced)
			})
		}
	})
}

// buildAnimatedShortcutEditSlot 以居中无裁切刚体缩放展开/收起编辑槽，四边圆角虚线永不破框、零顶切零毛边。
func (a *view) buildAnimatedShortcutEditSlot(c *ui.Context, p theme.Palette, keyPrefix string, open, reduced bool) float32 {
	slot := ui.Box(c.Key(keyPrefix + "shortcuts-edit-slot")).FillWidth().Shrink(0)
	target, trAnim := float32(0), shortcutEditCloseAnim
	if open {
		target, trAnim = 1, shortcutEditOpenAnim
	}
	prog := max(float32(0), min(float32(1), anim.AnimateToOrJump(slot, "list-edit-p", target, trAnim, reduced)))
	slot.Height(shortcutEditSlotHeight * prog)
	alpha := max(float32(0), min(float32(1), (prog-0.22)/0.68))
	if alpha <= 0.01 {
		return prog
	}
	slot.Children(func() {
		// 稳态占据 [5, 33]（中心 cy=19）；按 sy=prog 居中缩放后视觉范围恒为 [5*prog, 33*prog]，绝不切边也不越界。
		wrap := ui.Box(c.Key(keyPrefix + "shortcuts-edit-wrap")).Absolute().Top(19*prog - 14).Left(0).Right(0).Height(28).Opacity(alpha)
		if !open {
			wrap.IgnoreInput(true)
		}
		if prog < 0.995 {
			wrap.Scale(0.96+0.04*prog, prog)
		}
		wrap.Children(func() { a.buildShortcutEditHeaderSlot(c, p, keyPrefix, open, reduced) })
	})
	return prog
}

// buildAnimatedShortcutRowSlot 用固定 32px 临界阻尼刚体缩放承载快捷行增删进退场，彻底移除白色渐变遮罩与腰斩裁切。
func (a *view) buildAnimatedShortcutRowSlot(c *ui.Context, p theme.Palette, keyPrefix string, idx int, item sidebarShortcutItem, pinnedIDs []string, isPinned, canDrag, listEditOpen bool, listEditP float32, closingListEdit, reduced bool) float32 {
	rowKey := keyPrefix + "shortcut-slot-" + item.ID
	slot := ui.Box(c.Key(rowKey)).FillWidth().Shrink(0)
	target := float32(0)
	if isPinned {
		target = 1
	}
	rowP := max(float32(0), min(float32(1), anim.AnimateToOrJump(slot, "row-p", target, shortcutRowMotionAnim, reduced)))
	slot.Height(shortcutRowSlotHeight * rowP)
	rowAlpha := max(float32(0), min(float32(1), (rowP-0.22)/0.70))
	if rowAlpha <= 0.01 {
		return rowP
	}
	slot.Children(func() {
		wrap := ui.Box(c.Key(rowKey + "-wrap")).Absolute().Top(16*rowP - 15).Left(0).Right(0).Height(30).Opacity(rowAlpha)
		if !isPinned {
			wrap.IgnoreInput(true)
		}
		if rowP < 0.995 {
			wrap.Scale(0.97+0.03*rowP, rowP)
			if isPinned {
				wrap.Translate(-6*(1-rowP), 0)
			}
		}
		wrap.Children(func() {
			a.buildSidebarShortcutRow(c, p, keyPrefix, idx, item, pinnedIDs, canDrag, listEditOpen, listEditP, closingListEdit || !isPinned, reduced)
		})
	})
	return rowP
}

// buildAnimatedShortcutMoreSlot 与第 5 项共享同一 220ms 临界阻尼曲线，退出编辑态时高度互补（32*(1-t)+32*t≡32px）杜绝上下抽搐。
func (a *view) buildAnimatedShortcutMoreSlot(c *ui.Context, p theme.Palette, keyPrefix string, wantMore bool, overflow []sidebarShortcutItem, overflowCount int, listEditP float32, closingListEdit, reduced bool) {
	slot := ui.Box(c.Key(keyPrefix + "shortcuts-more-slot")).FillWidth().Shrink(0)
	target := float32(0)
	if wantMore {
		target = 1
	}
	moreP := max(float32(0), min(float32(1), anim.AnimateToOrJump(slot, "more-p", target, shortcutRowMotionAnim, reduced)))
	slot.Height(shortcutRowSlotHeight * moreP)
	moreAlpha := max(float32(0), min(float32(1), (moreP-0.22)/0.70))
	if moreAlpha <= 0.01 || overflowCount <= 0 {
		return
	}
	slot.Children(func() {
		wrap := ui.Box(c.Key(keyPrefix + "shortcuts-more-wrap")).Absolute().Top(16*moreP - 15).Left(0).Right(0).Height(30).Opacity(moreAlpha)
		if !wantMore || closingListEdit {
			wrap.IgnoreInput(true)
		}
		if moreP < 0.995 {
			wrap.Scale(0.97+0.03*moreP, moreP)
		}
		wrap.Children(func() {
			a.buildShortcutListMoreRow(c, p, keyPrefix, overflow, overflowCount, listEditP, wantMore && !closingListEdit, reduced)
		})
	})
}

func (a *view) buildSidebarShortcutRow(
	c *ui.Context,
	p theme.Palette,
	keyPrefix string,
	idx int,
	item sidebarShortcutItem,
	pinnedIDs []string,
	canDrag, editMode bool,
	editP float32,
	closingEdit, reduced bool,
) {
	st := &a.SessionList.Shortcuts
	if canDrag && st.Drag.Started && st.Drag.To == idx && st.Drag.From > idx {
		drawShortcutDropLine(c, keyPrefix+"sc-drop-before-"+item.ID, p.Accent)
	}

	rowKey := keyPrefix + "shortcut-" + item.ID
	shell := ui.Box(c.Key(rowKey)).FillWidth().Height(30).Radius(p.RBtn)
	if canDrag {
		if r := shell.Bounds(); r.H > 0 {
			st.ItemRects[item.ID] = r
		}
	}
	if canDrag && st.Drag.Started && st.Drag.ItemID == item.ID {
		shell.Opacity(0.42)
	}

	active := a.isShortcutActive(item.ID)
	// 退场收拢期间抑制光标误触 Hover 高亮，待列表稳稳落位后再自然响应悬停。
	hovered := !closingEdit && shell.Hovered()
	pressed := false
	var chargeProgress float32
	removeP := editP
	if st.Drag.Started {
		removeP = 0
	}
	shell.Children(func() {
		mainBtn := ui.ButtonBase(c.Key(rowKey+"-btn")).FillWidth().Height(30).Padding(0, 8, 0, 10).Radius(p.RBtn).
			Cursor(ui.CursorPointer).Label(item.Title)
		if closingEdit {
			mainBtn.IgnoreInput(true)
		}
		pressed = !closingEdit && mainBtn.Pressed()
		if !closingEdit && mainBtn.RightClicked() {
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
		mainBtn.Children(func() {
			ui.Row(c).FillWidth().Padding(0, 24*removeP, 0, 0).AlignItems(ui.Center).Children(func() {
				// 拖拽手柄与上方编辑槽 100% 同频平滑伸缩（0→20px），图标文字同步滑移零硬跳。
				if editP > 0.02 {
					gripFg := p.InkFaint
					if hovered {
						gripFg = p.InkMuted
					}
					grip := ui.Box(c.Key(rowKey+"-grip")).Width(12*editP).Height(16).Margin(0, 8*editP, 0, 0).
						Center().Shrink(0).Clip().Opacity(editP)
					if editP < 0.995 {
						s := 0.75 + 0.25*editP
						grip.Scale(s, s)
					}
					grip.Children(func() {
						ui.Icon(c, icons.GripVertical).Size(12, 12).TextColor(gripFg)
					})
				}
				kit.AnimatedIcon(c, rowKey+"-icon", item.Icon, 15, iconFg, hovered && !st.Drag.Started, reduced)
				ui.Box(c.Key(rowKey + "-ic-gap")).Width(8).Shrink(0)
				ui.Text(c, item.Title).FontSize(13.5).FontWeight(weight).TextColor(textFg).SingleLine().Grow(1).MinWidth(0)
				if removeP <= 0.04 && !active && item.BadgeCount > 0 {
					buildShortcutBadgePill(c, rowKey+"-badge", item.BadgeCount, item.BadgeDanger, p)
				}
			})
		})
		if !closingEdit && !dragSuppressed && !lpSuppressed && mainBtn.Clicked() {
			a.activateShortcut(c, item.ID)
		}

		// 左侧激活态弹性伸缩强调色胶囊条：退场礼让拖拽把手，避免蓝条与 ⋮⋮ 挤在同一行左侧混叠。
		pillTarget := float32(0)
		if active && !editMode && editP < 0.25 {
			pillTarget = 1
		}
		pillP := anim.AnimateToOrJump(shell, "active-pill", pillTarget, ui.Animation{Duration: anim.PlumeDurationBase, Ease: anim.EasePlumeOut, NonMotion: true}, reduced)
		if pillP > 0.02 {
			pillH := 14 * pillP
			ui.Box(c.Key(rowKey + "-pill")).Absolute().Left(2).Top((30 - pillH) / 2).Width(2.5).Height(pillH).
				Radius(1.25).Background(p.Accent.Alpha(pillP)).IgnoreInput(true)
		}

		// 收紧右侧 × 按钮淡出阈值，使其与左侧拖拽把手同步干净退场，消除退场末尾 2 帧残影鬼影。
		rmAlpha := max(float32(0), min(float32(1), (removeP-0.18)/0.68))
		if rmAlpha > 0.02 {
			rmWrap := ui.Row(c.Key(rowKey + "-remove-wrap")).Absolute().Right(5).Top(4).Height(22).
				AlignItems(ui.Center).Opacity(rmAlpha)
			if !editMode {
				rmWrap.IgnoreInput(true)
			}
			if removeP < 0.995 {
				s := 0.80 + 0.20*rmAlpha
				rmWrap.Scale(s, s)
			}
			rmWrap.Children(func() {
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
	if canDrag && st.Drag.Started && st.Drag.To == idx && st.Drag.From < idx {
		drawShortcutDropLine(c, keyPrefix+"sc-drop-after-"+item.ID, p.Accent)
	}
}

// buildShortcutEditHeaderSlot 渲染固定位于全部快捷项正上方的圆角虚线「+ 添加功能」槽与「完成」收起钮。
func (a *view) buildShortcutEditHeaderSlot(c *ui.Context, p theme.Palette, keyPrefix string, activeEdit, reduced bool) {
	st := &a.SessionList.Shortcuts
	ui.Row(c.Key(keyPrefix + "shortcuts-edit-bar")).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
		btn := ui.ButtonBase(c.Key(keyPrefix+"btn-customize-shortcuts")).Grow(1).MinWidth(0).Height(28).Padding(0, 10).
			Radius(p.RBtn).Center().Cursor(ui.CursorPointer).Label("自定义侧栏功能")
		hovered, pressed := activeEdit && btn.Hovered(), activeEdit && btn.Pressed()
		fillBg, strokeCol, fg := ui.Transparent, p.Ink.Alpha(theme.Lerp(0.18, 0.24, p.DarkMix)), p.InkMuted
		switch {
		case pressed:
			fillBg, strokeCol, fg = p.Elevated, p.Ink.Alpha(theme.Lerp(0.34, 0.44, p.DarkMix)), p.Ink
		case activeEdit && st.PickerOpen:
			fillBg, strokeCol, fg = p.CardHover, p.Ink.Alpha(theme.Lerp(0.32, 0.42, p.DarkMix)), p.Ink
		case hovered:
			fillBg, strokeCol, fg = p.Ink.Alpha(theme.Lerp(0.04, 0.07, p.DarkMix)), p.Ink.Alpha(theme.Lerp(0.32, 0.42, p.DarkMix)), p.Ink
		}
		p.Hover(btn.Background(fillBg).TextColor(fg))
		theme.ApplyPressMotion(btn, pressed, reduced)
		btn.Draw(func(painter *ui.Painter, r ui.Rect) {
			if r.W > 2 && r.H > 2 {
				painter.StrokePath(dashedRoundedRectPath(r, p.RBtn), 1, strokeCol)
			}
		})
		btn.Children(func() {
			ui.Row(c).Gap(5).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
				// 仅主动悬停时触发 + 旋转微动效，杜绝点「完成」关闭浮层瞬间误回转呈 ×。
				kit.AnimatedIcon(c, keyPrefix+"btn-customize-plus", icons.Plus, 13.5, fg, hovered, reduced)
				ui.Text(c, "添加功能").FontSize(12).FontWeight(theme.WeightMedium).TextColor(fg).SingleLine()
			})
		})
		btn.OnClick(func() { a.toggleShortcutsPicker(c) })

		doneBtn := ui.ButtonBase(c.Key(keyPrefix+"btn-customize-done")).Height(28).Padding(0, 9).Radius(p.RBtn).
			Center().Shrink(0).Cursor(ui.CursorPointer).Label("完成自定义")
		doneHovered, donePressed := activeEdit && doneBtn.Hovered(), activeEdit && doneBtn.Pressed()
		doneBg, doneFg := p.Ink.Alpha(theme.Lerp(0.05, 0.08, p.DarkMix)), p.InkMuted
		if donePressed {
			doneBg, doneFg = p.Elevated, p.Ink
		} else if doneHovered {
			doneBg, doneFg = p.CardHover, p.Ink
		}
		p.Hover(doneBtn.Background(doneBg).TextColor(doneFg))
		theme.ApplyPressMotion(doneBtn, donePressed, reduced)
		doneBtn.Children(func() {
			ui.Text(c, "完成").FontSize(12).FontWeight(theme.WeightMedium).TextColor(doneFg).SingleLine()
		})
		doneBtn.OnClick(func() { a.exitShortcutsEditMode(c) })
	})
}
