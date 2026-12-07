// resizer.go 提供侧栏与右侧面板共用的无外观分栏拖拽调宽热区（支持双击恢复默认宽度）。
package layout

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

// EdgeResizerState 保存可拖拽分栏边界的运行时状态。
type EdgeResizerState struct {
	Dragging  bool
	Dirty     bool
	Overshoot float32
}

// Reset 清空拖拽状态与越界累积量。
func (st *EdgeResizerState) Reset() {
	st.Dragging = false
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
	Key          string
	Label        string
	Enabled      bool
	TopInset     float32
	BottomInset  float32
	CurWidth     float32
	MinWidth     float32
	MaxWidth     float32
	DefaultWidth float32
	Width        *ui.Signal[float32] // 可选响应式宽度信号（与 PrefWidth 二选一或同时提供）
	PrefWidth    *float32            // 可选宽度指针，拖拽或双击复位时同步写入
	Active       *ui.Signal[bool]    // 可选活跃信号（悬停或拖拽中为 true）
	InvertDelta  bool                // 右侧面板向左拖（dx < 0）变宽时设为 true
	LeftX        func(width float32) float32
	Recompute    func() float32
	OnChange     func(width float32)
	OnReset      func()
	OnCommit     func()
}

// EdgeResizer 渲染可悬停变光标、拖动调宽与双击复位的分栏拖拽热区。
func EdgeResizer(st *EdgeResizerState, spec EdgeResizerSpec) ui.Element {
	if !spec.Enabled || (spec.Width == nil && spec.PrefWidth == nil) {
		st.Finish(spec.OnCommit)
		return ui.Element{}
	}
	bottomInset := spec.BottomInset
	if bottomInset <= 0 {
		bottomInset = theme.CardInset
	}

	initW := spec.CurWidth
	if initW <= 0 && spec.Width != nil {
		initW = spec.Width.Peek()
	}
	if initW <= 0 && spec.PrefWidth != nil {
		initW = *spec.PrefWidth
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
	if spec.LeftX != nil {
		attrs = append(attrs, s.Left(func() s.Length {
			return s.Px(spec.LeftX(widthSig.Get()))
		}))
	}

	var dragStartWinX, dragStartWidth float32
	handle := ui.Box().Key(spec.Key).Role(ui.RoleSplitter).Label(spec.Label).Style(attrs...)
	handle.OnHover(func(in bool) {
		hovered = in
		updateActive()
	})
	handle.OnPointer(func(ev ui.PointerEvent) {
		switch ev.Kind {
		case ui.PointerPress:
			if ev.Button != 0 {
				return
			}
			if ev.Clicks == 2 {
				st.Reset()
				cur := widthSig.Peek()
				if spec.PrefWidth != nil {
					cur = *spec.PrefWidth
				}
				if cur != spec.DefaultWidth {
					if spec.PrefWidth != nil {
						*spec.PrefWidth = spec.DefaultWidth
					}
					if spec.OnReset != nil {
						spec.OnReset()
					}
					applyWidth(spec.DefaultWidth)
				} else if spec.Recompute != nil {
					widthSig.Set(spec.Recompute())
				}
				updateActive()
				return
			}
			st.Dragging = true
			st.Dirty = false
			st.Overshoot = 0
			dragStartWinX = ev.Window.X
			dragStartWidth = widthSig.Peek()
			updateActive()
		case ui.PointerMove:
			if !st.Dragging {
				return
			}
			delta := ev.Window.X - dragStartWinX
			if spec.InvertDelta {
				delta = -delta
			}
			want := dragStartWidth + delta
			clamped := min(max(want, spec.MinWidth), spec.MaxWidth)
			st.Overshoot = want - clamped
			prev := widthSig.Peek()
			if spec.PrefWidth != nil {
				prev = *spec.PrefWidth
			}
			if clamped != prev {
				st.Dirty = true
				applyWidth(clamped)
			}
		case ui.PointerRelease, ui.PointerCancel:
			if st.Dragging {
				st.Finish(spec.OnCommit)
				updateActive()
			}
		}
	})
	ui.OnCleanup(func() {
		hovered = false
		st.Finish(spec.OnCommit)
		if spec.Active != nil && spec.Active.Peek() {
			spec.Active.Set(false)
		}
	})
	return handle
}
