// plan_draft_drag.go 实现 Draft 态步骤列表的指针拖拽重排、260ms 临界阻尼让位位移、
// 强调色投放指示线与键盘调序（手柄 ↑/↓、编辑态 Alt+↑/↓），严格遵循 MyGo 拖拽清态契约（释放/取消双清态）。
package agentplan

import (
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
)

const (
	draftDragStartThreshold float32 = 3
	draftDefaultRowStride   float32 = 34
)

// draftController 协调单张卡片在 Draft 态下的拖拽重排、原地标题编辑、+ Add step 录入与焦点移交。
type draftController struct {
	snapMemo *ui.Memo[Snapshot]
	cb       Callbacks

	// 拖拽状态信号
	activeID   *ui.Signal[string]
	fromIdx    *ui.Signal[int]
	targetIdx  *ui.Signal[int]
	dragDeltaY *ui.Signal[float32]
	dragStride *ui.Signal[float32]

	// 原地编辑与 + Add step 状态信号
	editingID  *ui.Signal[string]
	addingStep *ui.Signal[bool]
	addDraft   *ui.Signal[string]

	// 焦点连续性协调（键盘调序保焦 / 空行删步平滑移焦至相邻项）
	focusTargetID   *ui.Signal[string]
	focusTargetKind *ui.Signal[string] // "title" | "handle"

	// 仅在事件回调中读写的非响应式句柄与拖拽基准快照
	rowEls         map[string]ui.Element
	handleEls      map[string]ui.Element
	commitActive   func()
	baseIDs        []string
	baseRects      []ui.Rect
	pressActive    bool
	pressStepID    string
	pressFromIdx   int
	pressStartWinY float32
	dragInProgress bool
}

func newDraftController(snapMemo *ui.Memo[Snapshot], cb Callbacks) *draftController {
	return &draftController{
		snapMemo:        snapMemo,
		cb:              cb,
		activeID:        ui.NewSignal(""),
		fromIdx:         ui.NewSignal(-1),
		targetIdx:       ui.NewSignal(-1),
		dragDeltaY:      ui.NewSignal(float32(0)),
		dragStride:      ui.NewSignal(draftDefaultRowStride),
		editingID:       ui.NewSignal(""),
		addingStep:      ui.NewSignal(false),
		addDraft:        ui.NewSignal(""),
		focusTargetID:   ui.NewSignal(""),
		focusTargetKind: ui.NewSignal(""),
		rowEls:          make(map[string]ui.Element),
		handleEls:       make(map[string]ui.Element),
	}
}

func (c *draftController) registerRow(stepID string, el ui.Element) {
	c.rowEls[stepID] = el
}

func (c *draftController) unregisterRow(stepID string) {
	delete(c.rowEls, stepID)
}

func (c *draftController) registerHandle(stepID string, el ui.Element) {
	c.handleEls[stepID] = el
}

func (c *draftController) unregisterHandle(stepID string) {
	delete(c.handleEls, stepID)
}

func (c *draftController) stepIndexPeek(stepID string) int {
	steps := c.snapMemo.Peek().Steps
	for i, st := range steps {
		if st.ID == stepID {
			return i
		}
	}
	return -1
}

// flushPendingEdits 在 Approve / Keep planning / 开始拖拽前提交未落盘的原地改名或新步草稿。
func (c *draftController) flushPendingEdits() {
	if c.commitActive != nil {
		c.commitActive()
	}
	if c.addingStep != nil && c.addingStep.Peek() {
		if c.addDraft != nil {
			if pendingNew := strings.TrimSpace(c.addDraft.Peek()); pendingNew != "" && c.cb.OnAddStep != nil {
				c.cb.OnAddStep(pendingNew)
			}
			c.addDraft.Set("")
		}
		c.addingStep.Set(false)
	}
}

// resetDrag 清空瞬态指针拖拽状态（用于释放、PointerCancel、清理与切出 Draft 态）。
func (c *draftController) resetDrag() {
	c.pressActive = false
	c.pressStepID = ""
	c.pressFromIdx = -1
	c.dragInProgress = false
	c.baseIDs = nil
	c.baseRects = nil
	if c.activeID.Peek() != "" {
		c.activeID.Set("")
	}
	if c.fromIdx.Peek() != -1 {
		c.fromIdx.Set(-1)
	}
	if c.targetIdx.Peek() != -1 {
		c.targetIdx.Set(-1)
	}
	if c.dragDeltaY.Peek() != 0 {
		c.dragDeltaY.Set(0)
	}
}

// resetAll 在离开 Draft 态时同步退出拖拽、编辑态与 + Add step 录入。
func (c *draftController) resetAll() {
	c.resetDrag()
	c.commitActive = nil
	if c.editingID.Peek() != "" {
		c.editingID.Set("")
	}
	if c.addingStep.Peek() {
		c.addingStep.Set(false)
	}
	if c.addDraft.Peek() != "" {
		c.addDraft.Set("")
	}
	if c.focusTargetID.Peek() != "" {
		c.focusTargetID.Set("")
		c.focusTargetKind.Set("")
	}
}

func (c *draftController) beginEdit(stepID string) {
	c.resetDrag()
	if c.editingID.Peek() != stepID {
		c.flushPendingEdits()
		c.editingID.Set(stepID)
	}
	c.focusTargetID.Set(stepID)
	c.focusTargetKind.Set("title")
	if c.cb.OnSelectStep != nil {
		c.cb.OnSelectStep(stepID)
	}
}

func (c *draftController) endEdit(stepID string) {
	if c.editingID.Peek() == stepID {
		c.editingID.Set("")
		c.commitActive = nil
	}
}

// deleteStepAndMoveFocus 删除空行步骤并将焦点平滑移交至相邻步骤标题（优先前一项，否则后一项）。
func (c *draftController) deleteStepAndMoveFocus(stepID string) {
	steps := c.snapMemo.Peek().Steps
	idx := -1
	for i, st := range steps {
		if st.ID == stepID {
			idx = i
			break
		}
	}
	neighborID := ""
	if idx > 0 {
		neighborID = steps[idx-1].ID
	} else if idx == 0 && len(steps) > 1 {
		neighborID = steps[1].ID
	}
	c.endEdit(stepID)
	if neighborID != "" {
		c.editingID.Set(neighborID)
		c.focusTargetID.Set(neighborID)
		c.focusTargetKind.Set("title")
	}
	if c.cb.OnDeleteStep != nil {
		c.cb.OnDeleteStep(stepID)
	}
}

// moveStepByKeyboard 执行手柄 ↑/↓ 或编辑态 Alt+↑/↓ 调序并保持焦点连续。
func (c *draftController) moveStepByKeyboard(stepID string, delta int, focusKind string) bool {
	steps := c.snapMemo.Peek().Steps
	idx := -1
	for i, st := range steps {
		if st.ID == stepID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return false
	}
	target := idx + delta
	if target < 0 || target >= len(steps) {
		return false
	}
	c.focusTargetID.Set(stepID)
	c.focusTargetKind.Set(focusKind)
	if c.cb.OnReorderStep != nil {
		c.cb.OnReorderStep(idx, target)
	}
	if focusKind == "handle" {
		if el, ok := c.handleEls[stepID]; ok && el.Valid() {
			el.Focus()
		}
	}
	return true
}

func (c *draftController) snapshotRowGeometry() (float32, []string, []ui.Rect) {
	steps := c.snapMemo.Peek().Steps
	ids := make([]string, len(steps))
	rects := make([]ui.Rect, len(steps))
	for i, st := range steps {
		ids[i] = st.ID
		if el, ok := c.rowEls[st.ID]; ok && el.Valid() {
			rects[i] = el.Bounds()
		}
	}
	stride := draftDefaultRowStride
	if len(rects) >= 2 && rects[1].Y > rects[0].Y {
		stride = rects[1].Y - rects[0].Y
	} else if len(rects) >= 1 && rects[0].H > 0 {
		stride = rects[0].H + 5
	}
	return stride, ids, rects
}

func (c *draftController) resolveDropTarget(from int, dy float32) int {
	n := len(c.baseRects)
	if n <= 1 || from < 0 || from >= n {
		return max(0, from)
	}
	fromR := c.baseRects[from]
	if fromR.H <= 0 {
		stride := c.dragStride.Peek()
		if stride <= 0 {
			stride = draftDefaultRowStride
		}
		shift := int(roundFloat32(dy / stride))
		return max(0, min(n-1, from+shift))
	}
	centerY := fromR.Y + fromR.H*0.5 + dy
	target := from
	if dy > 0 {
		for i := from + 1; i < n; i++ {
			mid := c.baseRects[i].Y + c.baseRects[i].H*0.5
			if centerY > mid {
				target = i
			}
		}
	} else if dy < 0 {
		for i := from - 1; i >= 0; i-- {
			mid := c.baseRects[i].Y + c.baseRects[i].H*0.5
			if centerY < mid {
				target = i
			}
		}
	}
	return target
}

func (c *draftController) handlePointer(stepID string, isDraft bool, ev ui.PointerEvent) {
	switch ev.Kind {
	case ui.PointerPress:
		if ev.Button != 0 || !isDraft {
			return
		}
		c.flushPendingEdits()
		c.endEdit(c.editingID.Peek())
		stride, ids, rects := c.snapshotRowGeometry()
		idx := slices.Index(ids, stepID)
		if idx < 0 {
			return
		}
		c.pressActive = true
		c.pressStepID = stepID
		c.pressFromIdx = idx
		c.pressStartWinY = ev.Window.Y
		c.dragInProgress = false
		c.baseIDs = ids
		c.baseRects = rects
		c.dragStride.Set(stride)
	case ui.PointerMove:
		if !c.pressActive || c.pressStepID != stepID {
			return
		}
		dy := ev.Window.Y - c.pressStartWinY
		if !c.dragInProgress {
			if absFloat32(dy) < draftDragStartThreshold {
				return
			}
			c.dragInProgress = true
			c.activeID.Set(stepID)
			c.fromIdx.Set(c.pressFromIdx)
			c.targetIdx.Set(c.pressFromIdx)
		}
		c.dragDeltaY.Set(dy)
		nextTarget := c.resolveDropTarget(c.pressFromIdx, dy)
		if nextTarget != c.targetIdx.Peek() {
			c.targetIdx.Set(nextTarget)
		}
	case ui.PointerRelease:
		if !c.pressActive || c.pressStepID != stepID {
			return
		}
		wasDragging := c.dragInProgress
		from := c.pressFromIdx
		to := c.targetIdx.Peek()
		c.resetDrag()
		if wasDragging {
			if from >= 0 && to >= 0 && from != to && c.cb.OnReorderStep != nil {
				c.cb.OnReorderStep(from, to)
			}
			return
		}
		// 轻点手柄：聚焦手柄以便立即键盘 ↑/↓ 调序，同时同步选中该节点。
		if el, ok := c.handleEls[stepID]; ok && el.Valid() {
			el.Focus()
		}
		if c.cb.OnSelectStep != nil {
			c.cb.OnSelectStep(stepID)
		}
	case ui.PointerCancel:
		if c.pressActive && c.pressStepID == stepID {
			c.resetDrag()
		}
	}
}

// shiftOffsetFor 计算拖拽进行中非拖行的让位位移；返回 0 表示保持原位。
func (c *draftController) shiftOffsetFor(stepID string, idx int) float32 {
	active := c.activeID.Get()
	if active == "" || active == stepID || idx < 0 {
		return 0
	}
	from := c.fromIdx.Get()
	target := c.targetIdx.Get()
	stride := c.dragStride.Get()
	if from < 0 || target < 0 || from == target {
		return 0
	}
	if from < target && idx > from && idx <= target {
		return -stride
	}
	if from > target && idx >= target && idx < from {
		return stride
	}
	return 0
}

// dropIndicatorEdge 返回某行是否应在其顶缘(-1)或底缘(+1)绘制投放指示线，0 表示无指示。
func (c *draftController) dropIndicatorEdge(stepID string, idx int) int {
	active := c.activeID.Get()
	if active == "" || active == stepID || idx < 0 {
		return 0
	}
	from := c.fromIdx.Get()
	target := c.targetIdx.Get()
	if from < 0 || target < 0 || from == target || idx != target {
		return 0
	}
	if target < from {
		return -1
	}
	return 1
}

func absFloat32(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}

func roundFloat32(v float32) float32 {
	if v >= 0 {
		return float32(int(v + 0.5))
	}
	return float32(int(v - 0.5))
}
