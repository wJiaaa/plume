// sidebar_shortcuts.go 渲染「新对话」下方快捷功能区：顶部固定圆角虚线编辑槽、条目平滑进退场动画与激活左指示胶囊。
package rail

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type shortcutListSnap struct {
	catalog       []sidebarShortcutItem
	byID          map[string]sidebarShortcutItem
	listPinned    []sidebarShortcutItem
	visibleList   []sidebarShortcutItem
	overflowList  []sidebarShortcutItem
	pinnedIDs     []string
	pinnedIndex   map[string]int
	listEditOpen  bool
	canDrag       bool
	wantMore      bool
	overflowCount int
}

func (a *view) computeShortcutListSnap(m locales.Messages) *shortcutListSnap {
	catalog := a.buildShortcutCatalog(m)
	byID := make(map[string]sidebarShortcutItem, len(catalog))
	for _, it := range catalog {
		byID[it.ID] = it
	}
	_, listPinned := a.resolveDualNavPinned(catalog)
	st := &a.SessionList.Shortcuts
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
	return &shortcutListSnap{
		catalog: catalog, byID: byID, listPinned: listPinned,
		visibleList: visibleList, overflowList: overflowList,
		pinnedIDs: pinnedIDs, pinnedIndex: pinnedIndex,
		listEditOpen: listEditOpen, canDrag: len(visibleList) > 1,
		wantMore:      !listEditOpen && len(overflowList) > 0,
		overflowCount: max(len(overflowList), max(0, len(listPinned)-state.SidebarShortcutMaxVisible)),
	}
}

// buildSidebarTopZone 渲染侧栏顶部固定区：入口一（顶部横向胶囊导航栏）、「新对话」主按钮、稳锚虚线自定义编辑槽与入口二（快捷列表及溢出更多行）。
func (a *view) buildSidebarTopZone(p theme.Palette, keyPrefix string, availW float32) {
	m := locales.In(ui.Current().Locale())
	st := &a.SessionList.Shortcuts
	if st.ItemRects == nil {
		st.ItemRects = make(map[string]ui.Rect)
	}
	if st.LeavingCollapses == nil {
		st.LeavingCollapses = make(map[string]bool)
	}
	reduced := p.Reduced || a.ReduceMotion()

	snapMemo := ui.NewMemo(func() *shortcutListSnap {
		_ = a.Signals.Watch(kit.DomainSidebar)
		_ = a.Signals.Watch(kit.DomainOverlays)
		_ = a.Signals.Watch(kit.DomainPlugins)
		return a.computeShortcutListSnap(m)
	})

	var prevPinned map[string]bool
	orderTrackFn := func() []string {
		sn := snapMemo.Get()
		if prevPinned != nil {
			for id := range prevPinned {
				if _, stillPinned := sn.pinnedIndex[id]; !stillPinned && !reduced {
					st.LeavingCollapses[id] = true
				}
			}
		}
		for id := range sn.pinnedIndex {
			delete(st.LeavingCollapses, id)
		}
		st.OrderTrack = syncShortcutOrderTrack(st.OrderTrack, sn.pinnedIDs, sn.catalog, st.LeavingCollapses)
		nextPinned := make(map[string]bool, len(sn.pinnedIndex))
		for id := range sn.pinnedIndex {
			nextPinned[id] = true
		}
		prevPinned = nextPinned
		return append([]string(nil), st.OrderTrack...)
	}

	ui.Column().Key(keyPrefix+"sidebar-top-zone").Style(
		s.Width(s.Fill), s.NoShrink(true), s.Padding(4, 10),
	).Children(func() {
		a.buildSidebarTopNavBar(p, keyPrefix, availW, reduced)
		ui.Box().Key(keyPrefix+"topnav-gap").Style(s.Width(s.Fill), s.Height(4), s.NoShrink(true))
		a.newChatRow(p)

		// 固定在「新对话」正下方的 0px 稳定锚点：无论下方增删多少项或虚线槽展开到何处，右侧「自定义快捷列表」浮层始终纹丝不动。
		ui.Box().Key(keyPrefix+"shortcuts-top-anchor").Style(
			s.Width(s.Fill), s.Height(0), s.NoShrink(true),
		).IgnoreInput(true).Ref(&st.TopAnchorHandle)

		listEditOpenFn := func() bool { return snapMemo.Get().listEditOpen }
		listEditP := a.buildAnimatedShortcutEditSlot(p, keyPrefix, listEditOpenFn, reduced)
		closingListEditFn := func() bool { return !listEditOpenFn() && listEditP.Get() > 0.01 }

		// 有序进退场槽位与互补「更多」行：以 ui.For 保活全部槽位并做固定高度刚体缩放，兼顾新增从 0 展开与移出原地收拢。
		ui.Column().Key(keyPrefix+"shortcuts-list").Style(
			s.Width(s.Fill),
			s.Dynamic(func() s.Attr {
				sn := snapMemo.Get()
				if len(sn.visibleList) > 0 || len(st.LeavingCollapses) > 0 || sn.wantMore {
					return s.Padding(3, 0, 0, 0)
				}
				return s.Padding(0)
			}),
		).Children(func() {
			ui.For(orderTrackFn, func(id string) string { return id }, func(id string) {
				if id == state.SidebarTopNavHome {
					return
				}
				if item, ok := snapMemo.Peek().byID[id]; ok {
					a.buildAnimatedShortcutRowSlot(p, keyPrefix, item, snapMemo, listEditP, closingListEditFn, reduced)
				}
			})
			a.buildAnimatedShortcutMoreSlot(p, keyPrefix, snapMemo, listEditP, closingListEditFn, reduced)
		})
	})
}

// buildAnimatedShortcutEditSlot 以居中无裁切刚体缩放展开/收起编辑槽，四边圆角虚线永不破框、零顶切零毛边。
func (a *view) buildAnimatedShortcutEditSlot(p theme.Palette, keyPrefix string, openFn func() bool, reduced bool) ui.Reader[float32] {
	prog := animateEditProgress(openFn, reduced)
	buildAnimatedShortcutRigidSlot(
		keyPrefix+"shortcuts-edit-slot", prog, shortcutEditSlotHeight, 28, 19, 0.96, 0.68,
		nil, func() bool { return !openFn() },
		func() { a.buildShortcutEditHeaderSlot(p, keyPrefix, openFn, reduced) },
	)
	return prog
}

// buildAnimatedShortcutRowSlot 用固定 32px 临界阻尼刚体缩放承载快捷行增删进退场，彻底移除白色渐变遮罩与腰斩裁切。
func (a *view) buildAnimatedShortcutRowSlot(
	p theme.Palette, keyPrefix string, item sidebarShortcutItem, snapMemo *ui.Memo[*shortcutListSnap],
	listEditP ui.Reader[float32], closingListEditFn func() bool, reduced bool,
) {
	st := &a.SessionList.Shortcuts
	isPinnedFn := func() bool { _, ok := snapMemo.Get().pinnedIndex[item.ID]; return ok }
	rowP := anim.AnimateToOrJump(func() float32 {
		if isPinnedFn() {
			return 1
		}
		return 0
	}, shortcutRowMotionAnim, func() bool { return reduced })
	ui.Watch(func() bool { return !isPinnedFn() && clamp01(rowP.Get()) > 0.02 }, func(leaving, _ bool) {
		if leaving {
			st.LeavingCollapses[item.ID] = true
		} else {
			delete(st.LeavingCollapses, item.ID)
		}
	})
	buildAnimatedShortcutRigidSlot(
		keyPrefix+"shortcut-slot-"+item.ID, rowP, shortcutRowSlotHeight, 30, 16, 0.97, 0.70,
		isPinnedFn, func() bool { return !isPinnedFn() },
		func() {
			a.buildSidebarShortcutRow(p, keyPrefix, item, snapMemo, listEditP, func() bool {
				return closingListEditFn() || !isPinnedFn()
			}, reduced)
		},
	)
}

func (a *view) buildSidebarShortcutRow(
	p theme.Palette, keyPrefix string, item sidebarShortcutItem, snapMemo *ui.Memo[*shortcutListSnap],
	editP ui.Reader[float32], closingEditFn func() bool, reduced bool,
) {
	st := &a.SessionList.Shortcuts
	rowKey := keyPrefix + "shortcut-" + item.ID
	itemIndex := func() int {
		if idx, ok := snapMemo.Get().pinnedIndex[item.ID]; ok {
			return idx
		}
		return -1
	}
	canDrag := func() bool { sn := snapMemo.Get(); _, ok := sn.pinnedIndex[item.ID]; return ok && sn.canDrag }
	isDragging := func() bool { _ = a.Signals.Watch(kit.DomainOverlays); return st.Drag.Started }
	showDrop := func(before bool) bool {
		if !canDrag() || !isDragging() {
			return false
		}
		idx := itemIndex()
		return idx >= 0 && st.Drag.To == idx && ((before && st.Drag.From > idx) || (!before && st.Drag.From < idx))
	}
	ui.Show(func() bool { return showDrop(true) }, func() { drawShortcutDropLine(keyPrefix+"sc-drop-before-"+item.ID, p.Accent) })

	hoveredSig, pressedSig, chargeSig := ui.NewSignal(false), ui.NewSignal(false), ui.NewSignal[float32](0)
	activeFn := func() bool {
		_ = a.Signals.Watch(kit.DomainSidebar)
		_ = a.Signals.Watch(kit.DomainOverlays)
		_ = a.Signals.Watch(kit.DomainSettings)
		return a.isShortcutActive(item.ID)
	}
	removePFn := func() float32 {
		if isDragging() {
			return 0
		}
		return editP.Get()
	}

	var shell ui.Element
	shell = ui.Box().Key(rowKey).Style(
		s.Width(s.Fill), s.Height(30), s.Radius(p.RBtn),
		s.Opacity(func() float32 {
			if canDrag() && isDragging() && st.Drag.ItemID == item.ID {
				return 0.42
			}
			return 1
		}),
		s.Background(func() s.Color {
			if !closingEditFn() && pressedSig.Get() {
				return p.Elevated
			}
			if activeFn() || (!closingEditFn() && hoveredSig.Get()) {
				return p.CardHover
			}
			return s.Transparent
		}),
		theme.HoverAttr(p.Animating),
	)
	shell.OnHover(func(in bool) { hoveredSig.Set(in) })
	shell.Draw(func(_ *ui.Painter, r ui.Rect) {
		if r.H > 0 {
			if st.ItemRects == nil {
				st.ItemRects = map[string]ui.Rect{}
			}
			st.ItemRects[item.ID] = r
		}
	})
	shell.DrawOver(func(painter *ui.Painter, r ui.Rect) {
		if prog := chargeSig.Peek(); prog > 0.01 {
			drawLongPressChargeOverlay(painter, r, prog, p.Accent)
		}
	})

	pillP := anim.AnimateToOrJump(func() float32 {
		if activeFn() && !snapMemo.Get().listEditOpen && editP.Get() < 0.25 {
			return 1
		}
		return 0
	}, ui.Animation{Duration: anim.PlumeDurationBase, Ease: anim.EasePlumeOut, NonMotion: true}, func() bool { return reduced })

	shell.Children(func() {
		mainBtn := ui.ButtonBase().Key(rowKey+"-btn").Style(
			s.Width(s.Fill), s.Height(30), s.Padding(0, 8, 0, 10), s.Radius(p.RBtn), s.Cursor(s.CursorPointer),
		).Label(item.Title).IgnoreInput(closingEditFn)
		mainBtn.OnPress(func(down bool) { pressedSig.Set(down) })
		theme.ApplyPressMotion(mainBtn, reduced)

		consumeGesture := a.bindNavItemGesture(mainBtn, navGestureSpec{
			Slot: state.SidebarNavSlotShortcutList, ItemID: item.ID, Title: item.Title,
			CanDrag:       func() bool { sn := snapMemo.Peek(); _, ok := sn.pinnedIndex[item.ID]; return ok && sn.canDrag },
			Index:         func() int { return snapMemo.Peek().pinnedIndex[item.ID] },
			IDs:           func() []string { return snapMemo.Peek().pinnedIDs },
			Host:          func() ui.Element { return shell },
			Charge:        chargeSig,
			SuppressCheck: func() bool { return !snapMemo.Peek().listEditOpen && editP.Peek() > 0.01 },
			OnRightClick:  func(pt ui.Point) { a.openShortcutContextMenuAt(pt, item.ID, item.Title) },
			OnLongPress:   func() { a.enterShortcutsEditMode(true) },
			OnReorder: func(ids []string, from, to int) {
				if a.Prefs.MoveSidebarShortcut(ids, from, to) {
					a.SavePreferences()
				}
			},
		})

		hotFn := func() bool { return activeFn() || (!closingEditFn() && (hoveredSig.Get() || pressedSig.Get())) }
		mainBtn.Children(func() {
			ui.Row().Style(
				s.Width(s.Fill), s.Align(s.Center),
				s.Dynamic(func() s.Attr { return s.Padding(0, 24*removePFn(), 0, 0) }),
			).Children(func() {
				// 拖拽手柄与上方编辑槽 100% 同频平滑伸缩（0→20px），图标文字同步滑移零硬跳。
				ui.Show(func() bool { return editP.Get() > 0.02 }, func() {
					ui.Box().Key(rowKey+"-grip").Style(
						s.Height(16), s.Justify(s.Center), s.Align(s.Center), s.NoShrink(true), s.Overflow(s.Clip),
						s.Dynamic(func() s.Attr { ep := editP.Get(); return s.Of(s.Width(12*ep), s.Margin(0, 8*ep, 0, 0)) }),
						ui.LiveOpacity(editP.Get),
						ui.LivePose(func() s.Transform {
							if ep := editP.Get(); ep < 0.995 {
								return s.Transform{Scale: 0.75 + 0.25*ep}
							}
							return s.Transform{}
						}),
					).Children(func() {
						ui.Icon(icons.GripVertical).Style(s.Width(12), s.Height(12), s.TextColor(func() s.Color {
							if hoveredSig.Get() {
								return p.InkMuted
							}
							return p.InkFaint
						}))
					})
				})
				ui.Box().Style(s.NoShrink(true), s.TextColor(func() s.Color {
					if hotFn() {
						return p.Ink
					}
					return p.Icon
				})).Children(func() {
					kit.AnimatedIcon(rowKey+"-icon", item.Icon, 15, s.Color{}, func() bool {
						return !closingEditFn() && hoveredSig.Get() && !isDragging()
					}, reduced)
				})
				ui.Box().Key(rowKey+"-ic-gap").Style(s.Width(8), s.NoShrink(true))
				ui.Text(item.Title).Style(
					s.FontSize(13.5), s.SingleLine(true), s.Grow(1), s.MinWidth(0),
					s.Dynamic(func() s.Attr {
						w, col := theme.WeightRegular, p.InkMuted
						if activeFn() {
							w = theme.WeightMedium
						}
						if hotFn() {
							col = p.Ink
						}
						return s.Of(s.FontWeight(w), s.TextColor(col))
					}),
				)
				if item.BadgeCount > 0 {
					ui.Show(func() bool { return removePFn() <= 0.04 && !activeFn() }, func() {
						buildShortcutBadgePill(rowKey+"-badge", item.BadgeCount, item.BadgeDanger, p)
					})
				}
			})
		})
		mainBtn.OnClick(func() {
			if !consumeGesture() {
				a.activateShortcut(item.ID)
			}
		})

		buildShortcutActivePill(rowKey+"-pill", pillP, p.Accent)
		rmAlphaFn := func() float32 { return clamp01((removePFn() - 0.18) / 0.68) }
		ui.Show(func() bool { return rmAlphaFn() > 0.02 }, func() {
			ui.Row().Key(rowKey+"-remove-wrap").Style(
				s.Position(s.Absolute), s.Right(5), s.Top(4), s.Height(22), s.Align(s.Center),
				ui.LiveOpacity(rmAlphaFn),
				ui.LivePose(func() s.Transform {
					if removePFn() >= 0.995 {
						return s.Transform{}
					}
					return s.Transform{Scale: 0.80 + 0.20*rmAlphaFn()}
				}),
			).IgnoreInput(func() bool { return !snapMemo.Get().listEditOpen }).Children(func() {
				kit.SidebarSmallIconButton(rowKey+"-remove", "从侧栏移出 "+item.Title, "从侧栏移出", icons.Close, false, p, func() {
					a.Prefs.ToggleSidebarShortcut(item.ID)
					a.SavePreferences()
					a.Signals.Notify(kit.DomainSidebar, kit.DomainOverlays)
				}, nil)
			})
		})
	})
	ui.Show(func() bool { return showDrop(false) }, func() { drawShortcutDropLine(keyPrefix+"sc-drop-after-"+item.ID, p.Accent) })
}

func (a *view) closeAnchoredSidebarMenus() {
	if (a.Workspace.ProjectMenu != nil && !a.Workspace.ProjectMenu.FromPoint) ||
		(a.SessionList.Menu != nil && !a.SessionList.Menu.FromPoint && !a.SessionList.Menu.BelowAnchor) {
		ui.Current().Post(func() {
			changed := false
			if a.Workspace.ProjectMenu != nil && !a.Workspace.ProjectMenu.FromPoint {
				a.Workspace.ProjectMenu = nil
				changed = true
			}
			if a.SessionList.Menu != nil && !a.SessionList.Menu.FromPoint && !a.SessionList.Menu.BelowAnchor {
				a.CloseSessionMenu()
				changed = true
			}
			if changed {
				a.Signals.Notify(kit.DomainOverlays)
			}
		})
	}
}
