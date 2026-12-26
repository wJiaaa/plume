// sidebar_vertical_drag.go 提供侧栏项目行与逻辑分组行共用的原生指针垂直拖拽重排手势辅助。
package sessions

import (
	"math"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
)

// VerticalDragSnapshot 表示单次侧栏垂直列表行拖拽的当前快照，用于项目与逻辑分组两类状态结构的无锁双向同步。
type VerticalDragSnapshot struct {
	Active, Started                bool
	ItemID, Title                  string
	From, To                       int
	StartX, StartY, DeltaX, DeltaY float32
	PointerX, PointerY             float32
	DragY                          *ui.Signal[float32]
}

// VerticalRowDragSpec 描述可拖拽项目行或逻辑分组行绑定共享原生指针垂直拖拽所需的动态回调契约。
type VerticalRowDragSpec struct {
	ItemID        string
	Title         func() string
	CanDrag       func() bool
	Index         func() int
	IDs           func() []string
	Els           func() map[string]ui.Element
	FallbackRects func() map[string]ui.Rect
	Read          func() VerticalDragSnapshot
	Write         func(VerticalDragSnapshot)
	OnLeftPress   func(ui.Point)
	OnRightClick  func(ui.Point)
	OnMove        func(from, to int)
}

// BindVerticalRowDrag 在 MyGo 1.0 OnPointer 事件流上绑定侧栏项目或逻辑分组的垂直拖拽重排手势。
// 每次按下实时读取 CanDrag/Index/Title 以兼容常驻 ui.For 复用，移动期仅更新 DragY 避免每像素广播，
// 并在 PointerCancel 与组件卸载时立即清态防卡死。
func BindVerticalRowDrag(a *state.App, btn ui.Element, spec VerticalRowDragSpec) (consumeSuppressed func() bool) {
	if a == nil || btn == (ui.Element{}) || spec.Read == nil || spec.Write == nil {
		return func() bool { return false }
	}
	c := ui.Current()
	suppressClick := false
	clearDrag := func(notify, deferNotify bool) {
		sn := spec.Read()
		if !sn.Active || sn.ItemID != spec.ItemID {
			return
		}
		wasStarted := sn.Started
		spec.Write(VerticalDragSnapshot{DragY: sn.DragY})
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
			cur := spec.Read()
			dragY := EnsureDragY(&cur.DragY, ev.Window.Y)
			spec.Write(VerticalDragSnapshot{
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
			})

		case ui.PointerMove:
			sn := spec.Read()
			if !sn.Active || sn.ItemID != spec.ItemID {
				return
			}
			if !canDragNow() {
				clearDrag(true, false)
				return
			}
			sn.DeltaX = ev.Window.X - sn.StartX
			sn.DeltaY = ev.Window.Y - sn.StartY
			sn.PointerX = ev.Window.X
			sn.PointerY = ev.Window.Y
			dragY := EnsureDragY(&sn.DragY, ev.Window.Y)
			startedNow := false
			if !sn.Started && float32(math.Abs(float64(sn.DeltaY))) >= state.SidebarDragThreshold {
				sn.Started = true
				startedNow = true
			}
			if !sn.Started {
				spec.Write(sn)
				return
			}
			dragY.Set(ev.Window.Y)
			var ids []string
			if spec.IDs != nil {
				ids = spec.IDs()
			}
			var els map[string]ui.Element
			if spec.Els != nil {
				els = spec.Els()
			}
			var fallback map[string]ui.Rect
			if spec.FallbackRects != nil {
				fallback = spec.FallbackRects()
			}
			nextTo := ComputeDropTargetFromEls(ids, els, fallback, "", sn.From, sn.PointerY)
			toChanged := nextTo != sn.To
			sn.To = nextTo
			spec.Write(sn)
			if startedNow {
				a.DismissSidebarHoverCard()
				a.SidebarSignals().BumpDrag()
			} else if toChanged {
				a.SidebarSignals().BumpDrag()
			}

		case ui.PointerRelease:
			sn := spec.Read()
			if !sn.Active || sn.ItemID != spec.ItemID {
				return
			}
			spec.Write(VerticalDragSnapshot{DragY: sn.DragY})
			if sn.Started {
				suppressClick = true
				if sn.From != sn.To && spec.OnMove != nil {
					spec.OnMove(sn.From, sn.To)
				}
				a.SidebarSignals().BumpDrag()
			}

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
