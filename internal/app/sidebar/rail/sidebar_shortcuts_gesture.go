// sidebar_shortcuts_gesture.go 负责侧栏顶部快捷区的三态手势仲裁（短按切页、按住移动拖拽排序、按住不动 420ms 长按进编辑态）与编辑态切换。
package rail

import (
	"math"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
)

const (
	shortcutToggleDebounce    = 220 * time.Millisecond
	shortcutLongPressVisualAt = 100 * time.Millisecond
	shortcutLongPressDuration = 420 * time.Millisecond
	shortcutLongPressNewChat  = "__new_chat__"
)

func (a *view) isShortcutActive(id string) bool {
	if a.Settings.SettingsOpen {
		return false
	}
	if id == state.SidebarShortcutExtensions {
		return a.Overlays.ActivePluginRailPage == "" && a.AgentRuntime.SidebarNav.IsExtensions()
	}
	return a.Overlays.ActivePluginRailPage == id
}

func (a *view) enterShortcutsEditMode(c *ui.Context, openPicker bool) {
	a.DismissSidebarHoverCard()
	a.CloseTransientPopovers()
	st := &a.SessionList.Shortcuts
	st.EditMode = true
	st.PickerOpen = openPicker
	st.PickerClosedAt = time.Time{}
	if c != nil {
		c.Invalidate()
	}
}

func (a *view) exitShortcutsEditMode(c *ui.Context) {
	st := &a.SessionList.Shortcuts
	st.EditMode = false
	st.PickerOpen = false
	st.ContextMenu = nil
	st.Drag = state.SidebarShortcutDragState{}
	if c != nil {
		c.Invalidate()
	}
}

func (a *view) openShortcutContextMenu(src ui.Element, itemID, itemTitle string) {
	a.DismissSidebarHoverCard()
	a.CloseTransientPopovers()
	px, py, _ := src.PointerPosition()
	b := src.Bounds()
	a.SessionList.Shortcuts.ContextMenu = &state.SidebarShortcutMenuState{
		ItemID:    itemID,
		ItemTitle: itemTitle,
		Point:     ui.Point{X: b.X + px, Y: b.Y + py},
	}
}

func (a *view) activateShortcut(c *ui.Context, id string) {
	a.DismissSidebarHoverCard()
	a.CloseTransientPopovers()
	a.SessionList.Shortcuts.EditMode = false
	a.Overlays.CmdKOpen = false
	a.SkinStudio.DialogOpen = false
	a.Settings.SettingsOpen = false
	if a.isShortcutActive(id) {
		a.LeavePluginRailPage()
		a.AgentRuntime.LeaveExtensions()
		return
	}
	if id == state.SidebarShortcutExtensions {
		a.LeavePluginRailPage()
		a.AgentRuntime.SidebarNav.SwitchTo("extensions")
	} else {
		a.OpenPluginRailPage(id)
	}
	if c != nil {
		if winW, _ := c.Size(); winW > 0 && winW < kit.CompactWindowWidth {
			a.SidebarOpen = false
		}
	}
}

func (a *view) toggleShortcutsPicker(c *ui.Context) {
	st := &a.SessionList.Shortcuts
	if st.PickerOpen {
		st.PickerOpen = false
		if c != nil {
			st.PickerClosedAt = c.Now()
		}
		return
	}
	if c != nil && !st.PickerClosedAt.IsZero() && c.Now().Sub(st.PickerClosedAt) < shortcutToggleDebounce {
		st.PickerClosedAt = time.Time{}
		return
	}
	a.CloseTransientPopovers()
	st.EditMode = true
	st.PickerOpen = true
	if c != nil {
		c.Invalidate()
	}
}

// trackLongPressHold 推进无拖拽控件（如「新对话」）的长按蓄力检测，返回 (蓄力进度 [0..1], 是否应抑制本次松手点击)。
func (a *view) trackLongPressHold(c *ui.Context, btn ui.Element, targetID string) (progress float32, suppressed bool) {
	st := &a.SessionList.Shortcuts
	dx, dy, held := btn.Dragged()
	now := c.Now()
	if held {
		if st.LongPressID != targetID {
			st.LongPressID = targetID
			st.LongPressSince = now
			st.LongPressFired = false
		}
		if math.Hypot(float64(dx), float64(dy)) >= float64(state.SidebarDragThreshold) {
			st.LongPressID = ""
			st.LongPressSince = time.Time{}
			return 0, false
		}
		if st.LongPressFired {
			return 0, true
		}
		elapsed := now.Sub(st.LongPressSince)
		if elapsed >= shortcutLongPressDuration {
			st.LongPressFired = true
			a.enterShortcutsEditMode(c, true)
			return 0, true
		}
		if elapsed >= shortcutLongPressVisualAt {
			c.AnimationFrame()
			span := float32(shortcutLongPressDuration - shortcutLongPressVisualAt)
			return min(float32(1), float32(elapsed-shortcutLongPressVisualAt)/span), false
		}
		c.After(shortcutLongPressVisualAt - elapsed)
		return 0, false
	}
	if st.LongPressID == targetID {
		suppressed = st.LongPressFired
		st.LongPressID = ""
		st.LongPressSince = time.Time{}
		st.LongPressFired = false
	}
	if btn.PressCanceled() && st.LongPressID == targetID {
		st.LongPressID = ""
		st.LongPressSince = time.Time{}
		st.LongPressFired = false
	}
	return 0, suppressed
}

// handleShortcutPointer 仲裁快捷行的三态手势：短按切换页、按住移动无缝拖拽重排、按住不动 420ms 蓄力进自定义编辑态。
func (a *view) handleShortcutPointer(
	c *ui.Context,
	mainBtn, shell ui.Element,
	item sidebarShortcutItem,
	idx int,
	pinnedIDs []string,
	canDrag bool,
	chargeOut *float32,
) (dragSuppressed, lpSuppressed bool) {
	st := &a.SessionList.Shortcuts
	dx, dy, held := mainBtn.Dragged()
	now := c.Now()
	if held {
		if st.LongPressID != item.ID && (!st.Drag.Active || st.Drag.ItemID != item.ID) {
			st.LongPressID = item.ID
			st.LongPressSince = now
			st.LongPressFired = false
		}
		if canDrag {
			sd := &st.Drag
			if !sd.Active {
				b := shell.Bounds()
				px, py, ok := mainBtn.PointerPosition()
				startX, startY := b.X+b.W/2, b.Y+b.H/2
				if ok {
					startX, startY = b.X+px, b.Y+py
				}
				sd.Active, sd.Started = true, false
				sd.ItemID, sd.Title = item.ID, item.Title
				sd.From, sd.To = idx, idx
				sd.StartX, sd.StartY = startX, startY
				sd.DeltaX, sd.DeltaY = 0, 0
				sd.PointerX, sd.PointerY = startX, startY
				sd.IDs = pinnedIDs
			}
			if sd.ItemID == item.ID {
				sd.DeltaX += dx
				sd.DeltaY += dy
				sd.PointerX = sd.StartX + sd.DeltaX
				sd.PointerY = sd.StartY + sd.DeltaY
				if !sd.Started && float32(math.Abs(float64(sd.DeltaY))) >= state.SidebarDragThreshold {
					sd.Started = true
					st.LongPressID = ""
					st.LongPressSince = time.Time{}
				}
				if sd.Started {
					sd.To = kit.ComputeDropTargetIndex(pinnedIDs, st.ItemRects, "", sd.From, sd.PointerY)
					return false, false
				}
			}
		} else if math.Hypot(float64(dx), float64(dy)) >= float64(state.SidebarDragThreshold) {
			st.LongPressID = ""
			st.LongPressSince = time.Time{}
		}
		if st.LongPressID == item.ID && !st.LongPressFired {
			elapsed := now.Sub(st.LongPressSince)
			if elapsed >= shortcutLongPressDuration {
				st.LongPressFired = true
				st.Drag = state.SidebarShortcutDragState{}
				a.enterShortcutsEditMode(c, true)
				return false, true
			}
			if elapsed >= shortcutLongPressVisualAt {
				c.AnimationFrame()
				span := float32(shortcutLongPressDuration - shortcutLongPressVisualAt)
				*chargeOut = min(float32(1), float32(elapsed-shortcutLongPressVisualAt)/span)
			} else {
				c.After(shortcutLongPressVisualAt - elapsed)
			}
		}
		return false, st.LongPressID == item.ID && st.LongPressFired
	}

	if st.LongPressID == item.ID {
		lpSuppressed = st.LongPressFired
		st.LongPressID = ""
		st.LongPressSince = time.Time{}
		st.LongPressFired = false
	}
	if st.Drag.Active && st.Drag.ItemID == item.ID {
		sd := st.Drag
		st.Drag = state.SidebarShortcutDragState{}
		if _, _, ended := mainBtn.DragEnded(); ended && sd.Started {
			dragSuppressed = true
			if sd.From != sd.To && a.Prefs.MoveSidebarShortcut(sd.IDs, sd.From, sd.To) {
				a.SavePreferences()
			}
		}
	}
	if mainBtn.PressCanceled() {
		if st.Drag.Active && st.Drag.ItemID == item.ID {
			st.Drag = state.SidebarShortcutDragState{}
		}
		if st.LongPressID == item.ID {
			st.LongPressID = ""
			st.LongPressSince = time.Time{}
			st.LongPressFired = false
		}
	}
	return dragSuppressed, lpSuppressed
}
