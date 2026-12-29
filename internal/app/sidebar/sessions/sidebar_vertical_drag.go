// sidebar_vertical_drag.go 提供侧栏项目行与逻辑分组行共用的原生指针垂直拖拽重排手势辅助。
package sessions

import (
	"math"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	statenav "plume/internal/app/state/interaction/navigation"
)

// VerticalRowDragSpec 描述可拖拽项目行或逻辑分组行绑定共享原生指针垂直拖拽所需的动态回调契约。
type VerticalRowDragSpec struct {
	ItemID        string
	Title         func() string
	CanDrag       func() bool
	Index         func() int
	IDs           func() []string
	Els           func() map[string]ui.Element
	FallbackRects func() map[string]ui.Rect
	OnLeftPress   func(ui.Point)
	OnRightClick  func(ui.Point)
	OnMove        func(from, to int)
}

// BindVerticalRowDrag 在 MyGo 1.0 OnPointer 事件流上绑定侧栏项目或逻辑分组的垂直拖拽重排手势。
// 每次按下实时读取 CanDrag/Index/Title 以兼容常驻 ui.For 复用，移动期仅更新 DragY 避免每像素广播，
// 并在 PointerCancel 与组件卸载时立即清态防卡死。
func BindVerticalRowDrag(a *state.App, btn ui.Element, drag *statenav.SidebarVerticalDragState, spec VerticalRowDragSpec) (consumeSuppressed func() bool) {
	if a == nil || btn == (ui.Element{}) || drag == nil {
		return func() bool { return false }
	}
	c := ui.Current()
	suppressClick := false
	clearDrag := func(notify, deferNotify bool) {
		if !drag.Active || drag.ItemID != spec.ItemID {
			return
		}
		wasStarted := drag.Started
		*drag = statenav.SidebarVerticalDragState{DragY: drag.DragY}
		if !notify || !wasStarted {
			return
		}
		if deferNotify {
			// 因为 OnCleanup 可能在响应式树更新期同步触发，延后至下一帧通知避免 OwnedWrites。
			c.Post(a.SidebarSignals().BumpDrag)
			return
		}
		a.SidebarSignals().BumpDrag()
	}

	canDragNow := func() bool {
		return spec.CanDrag == nil || spec.CanDrag()
	}

	resolveDragRange := func(pointerY float32) (from, to int, ok bool) {
		if spec.Index == nil {
			return -1, -1, false
		}
		from = spec.Index()
		var ids []string
		if spec.IDs != nil {
			ids = spec.IDs()
		}
		if from < 0 || len(ids) == 0 || from >= len(ids) || ids[from] != spec.ItemID {
			return -1, -1, false
		}
		var els map[string]ui.Element
		if spec.Els != nil {
			els = spec.Els()
		}
		var fallback map[string]ui.Rect
		if spec.FallbackRects != nil {
			fallback = spec.FallbackRects()
		}
		to = ComputeDropTargetFromEls(ids, els, fallback, "", from, pointerY)
		if to < 0 || to >= len(ids) {
			return -1, -1, false
		}
		return from, to, true
	}

	btn.OnPointer(func(ev ui.PointerEvent) {
		switch ev.Kind {
		case ui.PointerPress:
			if ev.Button == 1 {
				if spec.OnRightClick != nil {
					spec.OnRightClick(ev.Window)
				}
				return
			}
			if ev.Button != 0 {
				return
			}
			if spec.OnLeftPress != nil {
				spec.OnLeftPress(ev.Window)
			}
			if !canDragNow() {
				return
			}
			from := -1
			if spec.Index != nil {
				from = spec.Index()
			}
			if from < 0 {
				return
			}
			title := ""
			if spec.Title != nil {
				title = spec.Title()
			}
			suppressClick = false
			dragY := EnsureDragY(&drag.DragY, ev.Window.Y)
			*drag = statenav.SidebarVerticalDragState{
				Active:   true,
				ItemID:   spec.ItemID,
				Title:    title,
				From:     from,
				To:       from,
				StartX:   ev.Window.X,
				StartY:   ev.Window.Y,
				PointerX: ev.Window.X,
				PointerY: ev.Window.Y,
				DragY:    dragY,
			}

		case ui.PointerMove:
			if !drag.Active || drag.ItemID != spec.ItemID {
				return
			}
			if !canDragNow() {
				clearDrag(true, false)
				return
			}
			drag.DeltaX = ev.Window.X - drag.StartX
			drag.DeltaY = ev.Window.Y - drag.StartY
			drag.PointerX = ev.Window.X
			drag.PointerY = ev.Window.Y
			dragY := EnsureDragY(&drag.DragY, ev.Window.Y)
			startedNow := false
			if !drag.Started && float32(math.Abs(float64(drag.DeltaY))) >= statenav.SidebarDragThreshold {
				drag.Started = true
				startedNow = true
			}
			if !drag.Started {
				return
			}
			dragY.Set(ev.Window.Y)
			nextFrom, nextTo, ok := resolveDragRange(drag.PointerY)
			if !ok {
				clearDrag(true, false)
				return
			}
			changed := nextFrom != drag.From || nextTo != drag.To
			drag.From = nextFrom
			drag.To = nextTo
			if startedNow {
				a.DismissSidebarHoverCard()
				a.SidebarSignals().BumpDrag()
			} else if changed {
				a.SidebarSignals().BumpDrag()
			}

		case ui.PointerRelease:
			if !drag.Active || drag.ItemID != spec.ItemID {
				return
			}
			wasStarted := drag.Started
			if !wasStarted {
				*drag = statenav.SidebarVerticalDragState{DragY: drag.DragY}
				return
			}
			// 因为拖拽途中列表可能发生外部增删，松手前必须实时重算当前源索引与目标索引，
			// 避免信任按下期旧 From 导致误移动相邻项或越界。
			from, to, ok := resolveDragRange(ev.Window.Y)
			*drag = statenav.SidebarVerticalDragState{DragY: drag.DragY}
			suppressClick = true
			if ok && canDragNow() && from != to && spec.OnMove != nil {
				spec.OnMove(from, to)
			}
			a.SidebarSignals().BumpDrag()

		case ui.PointerCancel:
			suppressClick = false
			clearDrag(true, false)
		}
	})

	ui.OnCleanup(func() {
		suppressClick = false
		clearDrag(true, true)
	})

	return func() bool {
		if !suppressClick {
			return false
		}
		suppressClick = false
		return true
	}
}
