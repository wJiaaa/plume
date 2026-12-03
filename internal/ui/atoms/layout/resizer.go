// resizer.go 提供侧栏与右侧面板共用的无外观分栏拖拽调宽热区（支持双击恢复默认宽度）。
package layout

import (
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
func (s *EdgeResizerState) Reset() {
	s.Dragging = false
	s.Dirty = false
	s.Overshoot = 0
}

// Finish 结束拖拽，若有实际宽度改动则触发 onCommit 落盘回调。
func (s *EdgeResizerState) Finish(onCommit func()) {
	if !s.Dragging && !s.Dirty {
		return
	}
	dirty := s.Dirty
	s.Reset()
	if dirty && onCommit != nil {
		onCommit()
	}
}

// EdgeResizerSpec 描述分栏拖拽热区的位置、边界与持久化回调。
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
	PrefWidth    *float32
	InvertDelta  bool // 右侧面板向左拖（dx < 0）变宽时设为 true
	LeftX        func(width float32) float32
	Recompute    func() float32
	OnReset      func()
	OnCommit     func()
}

// EdgeResizer 渲染可悬停变光标、拖动调宽与双击复位的分栏拖拽热区。
func EdgeResizer(c *ui.Context, st *EdgeResizerState, spec EdgeResizerSpec) (width float32, active bool) {
	width = spec.CurWidth
	if !spec.Enabled || spec.PrefWidth == nil {
		st.Finish(spec.OnCommit)
		return width, false
	}
	bottomInset := spec.BottomInset
	if bottomInset <= 0 {
		bottomInset = theme.CardInset
	}
	handle := ui.Box(c.Key(spec.Key)).Absolute().Top(spec.TopInset).Bottom(bottomInset).Width(8).ZIndex(25).
		Cursor(ui.CursorResizeColumn).Role(ui.RoleSplitter).Label(spec.Label)
	hovered := handle.Hovered()
	doubleClicked := handle.DoubleClicked()
	dx, _, held := handle.Dragged()

	if doubleClicked {
		st.Reset()
		if *spec.PrefWidth != spec.DefaultWidth {
			*spec.PrefWidth = spec.DefaultWidth
			if spec.OnReset != nil {
				spec.OnReset()
			}
		}
		if spec.Recompute != nil {
			width = spec.Recompute()
		}
	} else if held {
		if !st.Dragging {
			st.Dragging = true
			st.Overshoot = 0
		}
		if dx != 0 {
			delta := dx
			if spec.InvertDelta {
				delta = -dx
			}
			want := width + delta + st.Overshoot
			clamped := min(max(want, spec.MinWidth), spec.MaxWidth)
			st.Overshoot = want - clamped
			if clamped != *spec.PrefWidth {
				*spec.PrefWidth = clamped
				st.Dirty = true
			}
			if spec.Recompute != nil {
				width = spec.Recompute()
			}
		}
	} else if st.Dragging {
		st.Finish(spec.OnCommit)
	}

	if spec.LeftX != nil {
		handle.Left(spec.LeftX(width))
	}
	return width, held || hovered
}
