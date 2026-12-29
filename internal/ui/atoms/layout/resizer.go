// resizer.go 提供侧栏与右侧面板共用的无外观分栏拖拽调宽热区（支持双击恢复默认宽度）。
package layout

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

// EdgeResizerState 保存可拖拽分栏边界的运行时状态。
type EdgeResizerState struct {
	Dragging    bool
	Dirty       bool
	Overshoot   float32
	draggingSig *ui.Signal[bool]
}

// IsDragging 返回响应式的拖拽活跃态（首次读取时惰性创建主线程信号）。
func (st *EdgeResizerState) IsDragging() bool {
	if st == nil {
		return false
	}
	if st.draggingSig == nil {
		st.draggingSig = ui.NewSignal(st.Dragging)
	}
	return st.draggingSig.Get()
}

func (st *EdgeResizerState) setDragging(v bool) {
	st.Dragging = v
	if st.draggingSig != nil && st.draggingSig.Peek() != v {
		st.draggingSig.Set(v)
	}
}

// Reset 清空拖拽状态与越界累积量。
func (st *EdgeResizerState) Reset() {
	st.setDragging(false)
	st.Dirty = false
	st.Overshoot = 0
}

// Finish 结束拖拽，若有实际宽度改动则触发 onCommit 落盘回调。
func (st *EdgeResizerState) Finish(onCommit func()) {
	if !st.Dragging && !st.Dirty {
		return
	}
	dirty := st.Dirty
	st.Reset()
	if dirty && onCommit != nil {
		onCommit()
	}
}

// EdgeResizerSpec 描述分栏拖拽热区的位置、边界、响应式宽度信号与持久化回调。
type EdgeResizerSpec struct {
	Key           string
	Label         string
	Enabled       bool
	TopInset      float32
	BottomInset   float32
	CurWidth      float32
	MinWidth      float32
	MaxWidth      float32
	DefaultWidth  float32
	Width         *ui.Signal[float32]                     // 可选响应式宽度信号（与 PrefWidth 二选一或同时提供）
	PrefWidth     *float32                                // 可选宽度指针，拖拽或双击复位时同步写入
	ReadPrefWidth func() float32                          // 可选持久化偏好宽度读取回调（配合 Width + OnChange 保留窄窗双击复位与拖拽基准）
	Active        *ui.Signal[bool]                        // 可选活跃信号（悬停或拖拽中为 true）
	InvertDelta   bool                                    // 右侧面板向左拖（dx < 0）变宽时设为 true
	DynamicBounds func() (curW, minW, maxW, defW float32) // 可选响应式边界解析，避免父级在拖拽/缩放期间重建热区
	LeftX         func(width float32) float32
	Recompute     func() float32
	OnChange      func(width float32)
	OnReset       func()
	OnCommit      func()
	OnDragState   func(dragging bool) // 可选拖拽态变化回调（按下置 true，松手/取消/卸载置 false）
}

// EdgeResizer 渲染可悬停变光标、拖动调宽与双击复位的分栏拖拽热区。
func EdgeResizer(st *EdgeResizerState, spec EdgeResizerSpec) ui.Element {
	setDrag := func(v bool) {
		prev := st != nil && st.Dragging
		st.setDragging(v)
		if prev != v && spec.OnDragState != nil {
			spec.OnDragState(v)
		}
	}
	resetDrag := func() {
		prev := st != nil && st.Dragging
		st.Reset()
		if prev && spec.OnDragState != nil {
			spec.OnDragState(false)
		}
	}
	finishDrag := func() {
		prev := st != nil && st.Dragging
		st.Finish(spec.OnCommit)
		if prev && !st.Dragging && spec.OnDragState != nil {
			spec.OnDragState(false)
		}
	}
	if !spec.Enabled || (spec.Width == nil && spec.PrefWidth == nil && spec.ReadPrefWidth == nil) {
		finishDrag()
		return ui.Element{}
	}
	bottomInset := spec.BottomInset
	if bottomInset <= 0 {
		bottomInset = theme.CardInset
	}

	resolveBounds := func() [4]float32 {
		if spec.DynamicBounds != nil {
			a, b, c, d := spec.DynamicBounds()
			return [4]float32{a, b, c, d}
		}
		return [4]float32{spec.CurWidth, spec.MinWidth, spec.MaxWidth, spec.DefaultWidth}
	}
	readPref := func() (float32, bool) {
		if spec.PrefWidth != nil {
			return *spec.PrefWidth, true
		}
		if spec.ReadPrefWidth != nil {
			// ReadPrefWidth 可能读取响应式偏好信号，构建期与事件内均须 Untrack 避免泄漏追踪依赖。
			return ui.Untrack(spec.ReadPrefWidth), true
		}
		return 0, false
	}
	initW := ui.Untrack(resolveBounds)[0]
	if initW <= 0 && spec.Width != nil {
		initW = spec.Width.Peek()
	}
	if initW <= 0 {
		if pw, ok := readPref(); ok {
			initW = pw
		}
	}
	widthSig := spec.Width
	if widthSig == nil {
		widthSig = ui.NewSignal(initW)
	}

	hovered := false
	updateActive := func() {
		if spec.Active != nil {
			spec.Active.Set(hovered || st.Dragging)
		}
	}
	applyWidth := func(next float32) {
		if spec.PrefWidth != nil {
			*spec.PrefWidth = next
		}
		if spec.Recompute != nil {
			next = spec.Recompute()
		}
		widthSig.Set(next)
		if spec.OnChange != nil {
			spec.OnChange(next)
		}
	}

	attrs := []s.Attr{
		s.Position(s.Absolute),
		s.Top(spec.TopInset),
		s.Bottom(bottomInset),
		s.Width(8),
		s.ZIndex(25),
		s.Cursor(s.CursorResizeColumn),
	}
	currentW := func() float32 {
		curW := resolveBounds()[0]
		sigW := widthSig.Get()
		if st.Dragging && sigW > 0 {
			return sigW
		}
		if curW > 0 {
			return curW
		}
		return sigW
	}
	if spec.LeftX != nil {
		attrs = append(attrs, s.Left(func() s.Length {
			return s.Offset(spec.LeftX(currentW()))
		}))
	}

	var dragStartWinX, dragStartWidth float32
	handle := ui.Box().Key(spec.Key).Role(ui.RoleSplitter).Label(spec.Label).Style(attrs...)
	handle.OnHover(func(in bool) {
		hovered = in
		updateActive()
	})
	handle.DragAxis(s.Horizontal)
	handle.OnPointer(func(ev ui.PointerEvent) {
		switch ev.Kind {
		case ui.PointerPress:
			if ev.Button != 0 {
				return
			}
			b := ui.Untrack(resolveBounds)
			curW, defW := b[0], b[3]
			if ev.Clicks == 2 {
				resetDrag()
				cur := curW
				if cur <= 0 {
					cur = widthSig.Peek()
				}
				if pw, ok := readPref(); ok {
					cur = pw
				}
				if cur != defW {
					if spec.PrefWidth != nil {
						*spec.PrefWidth = defW
					}
					if spec.OnReset != nil {
						spec.OnReset()
					}
					applyWidth(defW)
				} else if spec.Recompute != nil {
					widthSig.Set(spec.Recompute())
				}
				updateActive()
				return
			}
			setDrag(true)
			st.Dirty = false
			st.Overshoot = 0
			dragStartWinX = ev.Window.X
			dragStartWidth = curW
			if dragStartWidth <= 0 {
				dragStartWidth = widthSig.Peek()
			}
			updateActive()
		case ui.PointerMove:
			if !st.Dragging {
				return
			}
			b := ui.Untrack(resolveBounds)
			minW, maxW := b[1], b[2]
			delta := ev.Window.X - dragStartWinX
			if spec.InvertDelta {
				delta = -delta
			}
			want := dragStartWidth + delta
			clamped := min(max(want, minW), maxW)
			st.Overshoot = want - clamped
			prev := widthSig.Peek()
			if pw, ok := readPref(); ok {
				prev = pw
			}
			if clamped != prev {
				st.Dirty = true
				applyWidth(clamped)
			}
		case ui.PointerRelease, ui.PointerCancel:
			if st.Dragging {
				finishDrag()
				updateActive()
			}
		}
	})
	ui.OnCleanup(func() {
		hovered = false
		finishDrag()
		if spec.Active != nil && spec.Active.Peek() {
			spec.Active.Set(false)
		}
	})
	return handle
}
