// sidebar_topnav.go 渲染「新对话」正上方的第一自定义导航入口（独立编辑态、Pill 胶囊微动效、长按自定义、横向拖排与自适应更多图标）。
package rail

import (
	"math"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

var topNavCapsuleSpring = ui.Animation{
	Spring:    ui.SpringOptions{Duration: 260 * time.Millisecond, Bounce: 0.16},
	NonMotion: true,
}

var topNavColorAnim = ui.Animation{
	Duration:  anim.PlumeDurationBase,
	Ease:      anim.EasePlumeOut,
	NonMotion: true,
}

// buildSidebarTopNavBar 渲染侧栏最顶部横向 Pill 胶囊导航栏，完全独立于下方快捷列表的编辑态与浮层交互。
func (a *view) buildSidebarTopNavBar(
	c *ui.Context,
	p theme.Palette,
	keyPrefix string,
	availW float32,
	items []sidebarShortcutItem,
	editMode, reduced bool,
) {
	if len(items) == 0 {
		return
	}
	st := &a.SessionList.Shortcuts
	if st.TopNavRects == nil {
		st.TopNavRects = make(map[string]ui.Rect, len(items))
	}

	activeID := a.activeTopNavID()
	displayActiveID := activeID
	if editMode {
		// 编辑态所有项统一收成等宽图标态，退出编辑态后当前激活项再平滑弹簧展开回 Pill 胶囊。
		displayActiveID = ""
	}
	visible, overflow := partitionTopNavItems(items, displayActiveID, availW, state.SidebarTopNavMaxVisible, editMode)
	visibleIDs := make([]string, 0, len(visible))
	visibleIdx := make(map[string]int, len(visible))
	for i, it := range visible {
		visibleIDs = append(visibleIDs, it.ID)
		visibleIdx[it.ID] = i
	}
	if st.TopNavDrag.Active {
		if _, ok := visibleIdx[st.TopNavDrag.ItemID]; !ok {
			st.TopNavDrag = state.SidebarShortcutDragState{}
		}
	}
	canDragAny := len(visible) > 2
	gap := topNavItemGap
	if editMode {
		gap = topNavEditGap
	}

	bar := ui.Row(c.Key(keyPrefix+"sidebar-topnav-bar")).FillWidth().Height(topNavItemHeight+8).Shrink(0).
		Padding(4, 0, 4, 0).Gap(gap).AlignItems(ui.Center).Bind(&st.TopNavAnchorHandle)
	topTarget, topAnim := float32(0), shortcutEditCloseAnim
	if editMode {
		topTarget, topAnim = 1, shortcutEditOpenAnim
	}
	topEditP := max(float32(0), min(float32(1), anim.AnimateToOrJump(bar, "topnav-edit-p", topTarget, topAnim, reduced)))
	bar.Children(func() {
		for idx, item := range visible {
			canDragItem := canDragAny && !item.Locked
			a.buildTopNavCapsuleItem(c, p, keyPrefix, idx, item, visibleIDs, item.ID == displayActiveID, canDragItem, editMode, topEditP, reduced)
		}
		if len(overflow) > 0 {
			a.buildTopNavMoreButton(c, p, keyPrefix, overflow, reduced)
		}
		if topEditP > 0.02 {
			a.buildTopNavEditControls(c, p, keyPrefix, editMode, topEditP, reduced)
		}
	})
}

func (a *view) buildTopNavCapsuleItem(
	c *ui.Context,
	p theme.Palette,
	keyPrefix string,
	idx int,
	item sidebarShortcutItem,
	visibleIDs []string,
	active, canDrag, editMode bool,
	editP float32,
	reduced bool,
) {
	st := &a.SessionList.Shortcuts
	if canDrag && st.TopNavDrag.Started && st.TopNavDrag.To == idx && st.TopNavDrag.From > idx {
		drawTopNavVerticalDropLine(c, keyPrefix+"tn-drop-before-"+item.ID, p.Accent)
	}

	itemKey := keyPrefix + "topnav-" + item.ID
	radius := topNavItemHeight / 2
	expandedW := topNavExpandedWidth(item.Title)
	labelWrapMaxW := topNavLabelWrapWidth(item.Title)

	slot := ui.Box(c.Key(itemKey)).Height(topNavItemHeight).Radius(radius).Shrink(0)
	expandTarget := float32(0)
	if active {
		expandTarget = 1
	}
	expand := max(float32(0), min(float32(1), anim.AnimateToOrJump(slot, "capsule-expand", expandTarget, topNavCapsuleSpring, reduced)))
	slot.Width(topNavIconWidth + (expandedW-topNavIconWidth)*expand)

	if r := slot.Bounds(); r.W > 0 {
		st.TopNavRects[item.ID] = r
	}
	if canDrag && st.TopNavDrag.Started && st.TopNavDrag.ItemID == item.ID {
		slot.Opacity(0.42)
	}

	hovered := slot.Hovered()
	pressed := false
	var chargeProgress float32

	slot.Children(func() {
		btn := ui.ButtonBase(c.Key(itemKey + "-btn")).Fill().Radius(radius).
			Cursor(ui.CursorPointer).Label(item.Title)
		if !active {
			theme.AttachTooltip(c, btn, item.Tooltip, theme.TooltipBottom)
		}
		pressed = btn.Pressed()
		if btn.RightClicked() {
			a.openTopNavContextMenu(slot, item.ID, item.Title)
		}

		dragSuppressed, lpSuppressed := a.handleTopNavPointer(c, btn, slot, item, idx, visibleIDs, canDrag, &chargeProgress)

		targetIconFg, targetTextFg := p.Icon, p.InkMuted
		if active || hovered || pressed {
			targetIconFg, targetTextFg = p.Ink, p.Ink
		}
		iconFg := p.AnimateColor(btn, "tn-icon-fg", targetIconFg, topNavColorAnim)
		textFg := p.AnimateColor(btn, "tn-text-fg", targetTextFg, topNavColorAnim)
		theme.ApplyPressMotion(btn, pressed && !st.TopNavDrag.Started, reduced)

		// 固定 9px 左边距 + 16px 图标：无论激活与否，首图标中心恒与下方列表图标垂直一线对齐，0px 水平抖动。
		btn.Children(func() {
			ui.Row(c).Fill().Padding(0, 0, 0, 9).AlignItems(ui.Center).Children(func() {
				ui.Box(c.Key(itemKey+"-ic-box")).Size(16, 16).Shrink(0).Center().Children(func() {
					kit.AnimatedIcon(c, itemKey+"-ic", item.Icon, 15.5, iconFg, hovered && !st.TopNavDrag.Started, reduced)
				})
				if textAreaW := max(float32(0), labelWrapMaxW*expand); textAreaW > 1 {
					textAlpha := max(float32(0), min(float32(1), (expand-0.22)/0.78))
					labelWrap := ui.Row(c.Key(itemKey+"-label-wrap")).Width(textAreaW).Height(topNavItemHeight).
						Padding(0, 10, 0, 5).AlignItems(ui.Center).Clip().Opacity(textAlpha)
					if expand < 0.995 {
						labelWrap.Translate(-4*(1-expand), 0)
					}
					labelWrap.Children(func() {
						ui.Text(c, item.Title).FontSize(13).FontWeight(theme.WeightMedium).
							TextColor(textFg).SingleLine().MinWidth(0)
					})
				}
			})
		})

		if !dragSuppressed && !lpSuppressed && btn.Clicked() {
			a.activateNavItem(c, item.ID)
		}

		if item.BadgeCount > 0 && !(editMode && !item.Locked) {
			dotColor := p.Danger
			if !item.BadgeDanger {
				dotColor = p.Accent
			}
			ui.Box(c.Key(itemKey+"-dot")).Absolute().Right(5).Top(4).Size(6, 6).Radius(3).
				Background(dotColor).Border(1, p.WindowBg).IgnoreInput(true)
		}

		// 编辑态非 home 项外角高对比度移除圆钮，同频弹性缩放进退场且外推不擦挡图标本体。
		if editP > 0.04 && !item.Locked && !st.TopNavDrag.Started {
			rmBtn := ui.ButtonBase(c.Key(itemKey+"-rm")).Absolute().Right(-4).Top(-4).Size(14, 14).Radius(7).
				Center().Cursor(ui.CursorPointer).Label("从顶部导航移出 " + item.Title).Opacity(editP)
			if !editMode {
				rmBtn.IgnoreInput(true)
			}
			if editP < 0.995 {
				s := 0.55 + 0.45*editP
				rmBtn.Scale(s, s)
			}
			rmBg, rmFg := p.Ink.Alpha(theme.Lerp(0.76, 0.86, p.DarkMix)), p.WindowBg
			if editMode && (rmBtn.Hovered() || rmBtn.Pressed()) {
				rmBg, rmFg = p.Danger, p.OnAccent
			}
			p.Hover(rmBtn.Background(rmBg).Border(1, p.WindowBg))
			rmBtn.Children(func() {
				ui.Icon(c, icons.Close).Size(8.5, 8.5).TextColor(rmFg)
			})
			rmBtn.OnClick(func() {
				a.Prefs.ToggleSidebarTopNav(item.ID)
				a.SavePreferences()
			})
		}
	})

	activeBg := p.Ink.Alpha(theme.Lerp(0.075, 0.12, p.DarkMix))
	activeHoverBg := p.Ink.Alpha(theme.Lerp(0.105, 0.155, p.DarkMix))
	targetBg := ui.Transparent
	switch {
	case pressed:
		targetBg = p.Elevated
	case active && hovered:
		targetBg = activeHoverBg
	case active:
		targetBg = activeBg
	case hovered:
		targetBg = p.CardHover
	case editMode && !item.Locked:
		targetBg = p.Ink.Alpha(theme.Lerp(0.035, 0.055, p.DarkMix))
	}
	slot.Background(p.AnimateColor(slot, "tn-bg", targetBg, topNavColorAnim))
	if editMode && !item.Locked && !active {
		slot.Border(1, p.LineSoft)
	}
	if chargeProgress > 0.01 {
		prog := chargeProgress
		slot.DrawOver(func(painter *ui.Painter, r ui.Rect) {
			drawLongPressChargeOverlay(painter, r, prog, p.Accent)
		})
	}
	if canDrag && st.TopNavDrag.Started && st.TopNavDrag.To == idx && st.TopNavDrag.From < idx {
		drawTopNavVerticalDropLine(c, keyPrefix+"tn-drop-after-"+item.ID, p.Accent)
	}
}

func (a *view) buildTopNavMoreButton(c *ui.Context, p theme.Palette, keyPrefix string, overflow []sidebarShortcutItem, reduced bool) {
	st := &a.SessionList.Shortcuts
	activeTitle, badgeSum := overflowHasActiveAndBadge(overflow, a.isTopNavItemActive)
	active := activeTitle != "" || st.TopMoreOpen

	btnKey := keyPrefix + "topnav-more"
	radius := topNavItemHeight / 2
	tip := "更多导航入口"
	if activeTitle != "" {
		tip = "更多导航入口 · 当前：" + activeTitle
	}
	shell := ui.Box(c.Key(btnKey)).Size(topNavIconWidth, topNavItemHeight).Radius(radius).Shrink(0).Bind(&st.TopMoreHandle)
	hovered := shell.Hovered()
	pressed := false

	shell.Children(func() {
		btn := ui.ButtonBase(c.Key(btnKey + "-btn")).Fill().Radius(radius).Center().
			Cursor(ui.CursorPointer).Label("更多顶部导航")
		theme.AttachTooltip(c, btn, tip, theme.TooltipBottom)
		pressed = btn.Pressed()
		theme.ApplyPressMotion(btn, pressed, reduced)

		iconFg := p.Icon
		if active || hovered || pressed {
			iconFg = p.Ink
		}
		btn.Children(func() {
			kit.AnimatedIcon(c, btnKey+"-ic", icons.MoreHorizontal, 16, iconFg, hovered, reduced)
		})
		if btn.RightClicked() {
			a.openTopNavContextMenu(shell, "", "")
		}
		if btn.Clicked() {
			a.toggleTopNavMore(c)
		}
		if activeTitle != "" {
			ui.Box(c.Key(btnKey + "-active-dot")).Absolute().Bottom(3).Left((topNavIconWidth - 10) / 2).
				Width(10).Height(2).Radius(1).Background(p.Accent).IgnoreInput(true)
		}
		if badgeSum > 0 {
			ui.Box(c.Key(btnKey+"-badge-dot")).Absolute().Right(5).Top(4).Size(6, 6).Radius(3).
				Background(p.Danger).Border(1, p.WindowBg).IgnoreInput(true)
		}
	})

	activeBg := p.Ink.Alpha(theme.Lerp(0.075, 0.12, p.DarkMix))
	targetBg := ui.Transparent
	switch {
	case pressed:
		targetBg = p.Elevated
	case active:
		targetBg = activeBg
	case hovered:
		targetBg = p.CardHover
	}
	p.Hover(shell.Background(targetBg))
}

func (a *view) handleTopNavPointer(
	c *ui.Context,
	btn, slot ui.Element,
	item sidebarShortcutItem,
	idx int,
	visibleIDs []string,
	canDrag bool,
	chargeOut *float32,
) (dragSuppressed, lpSuppressed bool) {
	st := &a.SessionList.Shortcuts
	dx, dy, held := btn.Dragged()
	now := c.Now()
	if held {
		if (st.LongPressID != item.ID || st.LongPressSlot != state.SidebarNavSlotTopBar) && (!st.TopNavDrag.Active || st.TopNavDrag.ItemID != item.ID) {
			st.LongPressID, st.LongPressSlot, st.LongPressSince, st.LongPressFired = item.ID, state.SidebarNavSlotTopBar, now, false
		}
		if canDrag {
			sd := &st.TopNavDrag
			if !sd.Active {
				b := slot.Bounds()
				px, py, ok := btn.PointerPosition()
				startX, startY := b.X+b.W/2, b.Y+b.H/2
				if ok {
					startX, startY = b.X+px, b.Y+py
				}
				*sd = state.SidebarShortcutDragState{
					Active: true, ItemID: item.ID, Title: item.Title, From: idx, To: idx,
					StartX: startX, StartY: startY, PointerX: startX, PointerY: startY, IDs: visibleIDs,
				}
			}
			if sd.ItemID == item.ID {
				sd.DeltaX += dx
				sd.DeltaY += dy
				sd.PointerX, sd.PointerY = sd.StartX+sd.DeltaX, sd.StartY+sd.DeltaY
				if !sd.Started && float32(math.Abs(float64(sd.DeltaX))) >= state.SidebarDragThreshold {
					sd.Started = true
					st.LongPressID, st.LongPressSlot, st.LongPressSince = "", "", time.Time{}
				}
				if sd.Started {
					to := kit.ComputeHorizontalDropTargetIndex(visibleIDs, st.TopNavRects, "", sd.From, sd.PointerX)
					if to == 0 && len(visibleIDs) > 0 && visibleIDs[0] == state.SidebarTopNavHome {
						to = 1
					}
					sd.To = to
					return false, false
				}
			}
		} else if math.Hypot(float64(dx), float64(dy)) >= float64(state.SidebarDragThreshold) {
			st.LongPressID, st.LongPressSlot, st.LongPressSince = "", "", time.Time{}
		}
		if st.LongPressID == item.ID && st.LongPressSlot == state.SidebarNavSlotTopBar && !st.LongPressFired {
			elapsed := now.Sub(st.LongPressSince)
			if elapsed >= shortcutLongPressDuration {
				st.LongPressFired = true
				st.TopNavDrag = state.SidebarShortcutDragState{}
				a.enterTopNavEditMode(c, true)
				return false, true
			}
			if elapsed >= shortcutLongPressVisualAt {
				c.AnimationFrame()
				*chargeOut = min(float32(1), float32(elapsed-shortcutLongPressVisualAt)/float32(shortcutLongPressDuration-shortcutLongPressVisualAt))
			} else {
				c.After(shortcutLongPressVisualAt - elapsed)
			}
		}
		return false, st.LongPressID == item.ID && st.LongPressSlot == state.SidebarNavSlotTopBar && st.LongPressFired
	}

	if st.LongPressID == item.ID && st.LongPressSlot == state.SidebarNavSlotTopBar {
		lpSuppressed = st.LongPressFired
		st.LongPressID, st.LongPressSlot, st.LongPressSince, st.LongPressFired = "", "", time.Time{}, false
	}
	if st.TopNavDrag.Active && st.TopNavDrag.ItemID == item.ID {
		sd := st.TopNavDrag
		st.TopNavDrag = state.SidebarShortcutDragState{}
		if _, _, ended := btn.DragEnded(); ended && sd.Started {
			dragSuppressed = true
			if sd.From != sd.To && a.Prefs.MoveSidebarTopNav(sd.IDs, sd.From, sd.To) {
				a.SavePreferences()
			}
		}
	}
	if btn.PressCanceled() {
		if st.TopNavDrag.Active && st.TopNavDrag.ItemID == item.ID {
			st.TopNavDrag = state.SidebarShortcutDragState{}
		}
		if st.LongPressID == item.ID && st.LongPressSlot == state.SidebarNavSlotTopBar {
			st.LongPressID, st.LongPressSlot, st.LongPressSince, st.LongPressFired = "", "", time.Time{}, false
		}
	}
	return dragSuppressed, lpSuppressed
}
