// sidebar_shortcuts.go 渲染默认对话侧栏的「新对话」按钮与快捷列表区（零干扰静息态、直接拖拽排序、条目进退场与激活指示胶囊）。
package rail

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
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
	visibleList, overflowList := partitionShortcutListItems(listPinned, state.SidebarShortcutMaxVisible, false)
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
		canDrag:       len(visibleList) > 1,
		wantMore:      len(overflowList) > 0,
		overflowCount: len(overflowList),
	}
}

// buildSidebarChatTopSubZone 渲染默认对话侧栏内位于常驻顶栏正下方的「新对话」主按钮与快捷列表区（含直接拖拽排序与溢出更多行）。
func (a *view) buildSidebarChatTopSubZone(p theme.Palette, keyPrefix string) {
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
		s.Width(s.Fill), s.NoShrink(true), s.Padding(0, 10, 4, 10),
	).Children(func() {
		a.newChatRow(p)

		// 固定在「新对话」正下方的 0px 稳定锚点：无论下方快捷项如何增删，右侧「自定义侧栏导航」浮层 Y 坐标纹丝不动。
		ui.Box().Key(keyPrefix+"shortcuts-top-anchor").Style(
			s.Width(s.Fill), s.Height(0), s.NoShrink(true),
		).IgnoreInput(true).Ref(&st.TopAnchorHandle)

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
					a.buildAnimatedShortcutRowSlot(p, keyPrefix, item, snapMemo, reduced)
				}
			})
			a.buildAnimatedShortcutMoreSlot(p, keyPrefix, snapMemo, reduced)
		})
	})
}

// buildAnimatedShortcutRowSlot 用固定 32px 临界阻尼刚体缩放承载快捷行增删进退场，无裁切、无纯白渐变遮罩。
func (a *view) buildAnimatedShortcutRowSlot(
	p theme.Palette, keyPrefix string, item sidebarShortcutItem, snapMemo *ui.Memo[*shortcutListSnap], reduced bool,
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
			a.buildSidebarShortcutRow(p, keyPrefix, item, snapMemo, func() bool { return !isPinnedFn() }, reduced)
		},
	)
}

func (a *view) buildSidebarShortcutRow(
	p theme.Palette, keyPrefix string, item sidebarShortcutItem, snapMemo *ui.Memo[*shortcutListSnap],
	closingFn func() bool, reduced bool,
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
			if !closingFn() && pressedSig.Get() {
				return p.Elevated
			}
			if activeFn() || (!closingFn() && hoveredSig.Get()) {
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
			drawLongPressRingOverlay(painter, r, p.RBtn, prog, p.Accent)
		}
	})

	pillP := anim.AnimateToOrJump(func() float32 {
		if activeFn() {
			return 1
		}
		return 0
	}, ui.Animation{Duration: anim.PlumeDurationBase, Ease: anim.EasePlumeOut, NonMotion: true}, func() bool { return reduced })

	shell.Children(func() {
		mainBtn := ui.ButtonBase().Key(rowKey+"-btn").Style(
			s.Width(s.Fill), s.Height(30), s.Padding(0, 8, 0, 10), s.Radius(p.RBtn), s.Cursor(s.CursorPointer),
		).Label(item.Title).IgnoreInput(closingFn)
		mainBtn.OnPress(func(down bool) { pressedSig.Set(down) })
		theme.ApplyPressMotion(mainBtn, reduced)

		consumeGesture := a.bindNavItemGesture(mainBtn, navGestureSpec{
			Slot: state.SidebarNavSlotShortcutList, ItemID: item.ID, Title: item.Title,
			CanDrag:      func() bool { sn := snapMemo.Peek(); _, ok := sn.pinnedIndex[item.ID]; return ok && sn.canDrag },
			Index:        func() int { return snapMemo.Peek().pinnedIndex[item.ID] },
			IDs:          func() []string { return snapMemo.Peek().pinnedIDs },
			Host:         func() ui.Element { return shell },
			Charge:       chargeSig,
			OnRightClick: func(pt ui.Point) { a.openShortcutContextMenuAt(pt, item.ID, item.Title) },
			OnLongPress:  func() { a.openUnifiedNavCustomizer(false) },
			OnReorder: func(ids []string, from, to int) {
				if a.Prefs.MoveSidebarShortcut(ids, from, to) {
					a.SavePreferences()
				}
			},
		})

		hotFn := func() bool { return activeFn() || (!closingFn() && (hoveredSig.Get() || pressedSig.Get())) }
		mainBtn.Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {
				ui.Box().Style(s.NoShrink(true), s.TextColor(func() s.Color {
					if hotFn() {
						return p.Ink
					}
					return p.Icon
				})).Children(func() {
					kit.AnimatedIcon(rowKey+"-icon", item.Icon, 15, s.Color{}, func() bool {
						return !closingFn() && hoveredSig.Get() && !isDragging()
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
					ui.Show(func() bool { return !activeFn() }, func() {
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
	})
	ui.Show(func() bool { return showDrop(false) }, func() { drawShortcutDropLine(keyPrefix+"sc-drop-after-"+item.ID, p.Accent) })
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
