// canvas_drag.go 实现标注画布的拖拽状态机（新建草稿、移动/手柄形变、Shift 约束、
// 涂抹工具 0px 单击选中、重叠图形循环切层与动态光标解析）。
package annotate

import (
	"math"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (st *CanvasState) ensureSignals() {
	if st == nil {
		return
	}
	if st.textDraftSig == nil {
		st.textDraftSig = ui.NewSignal(st.TextDraft)
	}
	if st.textFocusSig == nil {
		st.textFocusSig = ui.NewSignal(false)
	}
	if st.uiRev == nil {
		st.uiRev = ui.NewSignal(uint64(0))
	}
	if st.hoverRev == nil {
		st.hoverRev = ui.NewSignal(uint64(0))
	}
}

func (st *CanvasState) rev() uint64 {
	if st == nil || st.uiRev == nil {
		return 0
	}
	return st.uiRev.Get()
}

func (st *CanvasState) bump() {
	if st != nil && st.uiRev != nil {
		st.uiRev.Set(st.uiRev.Peek() + 1)
	}
}

func (st *CanvasState) bumpHover() {
	if st != nil && st.hoverRev != nil {
		st.hoverRev.Set(st.hoverRev.Peek() + 1)
	}
}

func (st *CanvasState) syncDraftSig() {
	if st != nil && st.textDraftSig != nil && st.textDraftSig.Peek() != st.TextDraft {
		st.textDraftSig.Set(st.TextDraft)
	}
}

// TextFocused 报告当前行内文字编辑框是否持有键盘焦点（无副作用，可在 Draw 或快捷键回调中安全调用）。
func (st *CanvasState) TextFocused() bool {
	if st == nil || st.EditingTextID == 0 {
		return false
	}
	if st.textFocusSig != nil && st.textFocusSig.Peek() {
		return true
	}
	return st.TextEl.Valid() && ui.Untrack(st.TextEl.Focused)
}

// FocusText 请求将键盘焦点切入当前行内文字编辑框。
func (st *CanvasState) FocusText() {
	if st == nil {
		return
	}
	st.PendingTextFocus = true
	if st.textFocusSig != nil {
		st.textFocusSig.Set(true)
	}
	if st.TextEl.Valid() {
		st.TextEl.Focus()
	}
}

// BlurText 取消行内文字编辑框的键盘焦点。
func (st *CanvasState) BlurText() {
	if st == nil {
		return
	}
	st.PendingTextFocus = false
	if st.textFocusSig != nil {
		st.textFocusSig.Set(false)
	}
}

// SyncTextSelection 将画布文本草稿与当前选中的 ToolText 项保持双向同步（Undo 后自动刷新 TextDraft）。
func (st *CanvasState) SyncTextSelection(doc *Document) *Item {
	if st == nil || doc == nil {
		return nil
	}
	sel := doc.FindItem(doc.SelectedID)
	if sel == nil || sel.Kind != ToolText {
		changed := st.EditingTextID != 0 || st.TextSynced != ""
		st.EditingTextID = 0
		st.TextSynced = ""
		st.TextUndoPushed = false
		st.PendingTextFocus = false
		if st.textFocusSig != nil && st.textFocusSig.Peek() {
			st.textFocusSig.Set(false)
		}
		if changed {
			st.bump()
		}
		return nil
	}
	if st.EditingTextID != sel.ID || sel.Text != st.TextSynced {
		st.EditingTextID = sel.ID
		st.TextDraft = sel.Text
		st.TextSynced = sel.Text
		st.TextUndoPushed = false
		st.syncDraftSig()
		st.bump()
	}
	return sel
}

// ApplyTextDraftChange 将用户输入的文本变化压入撤销栈（每次编辑会话首次变更入栈）并写入模型。
func (st *CanvasState) ApplyTextDraftChange(doc *Document, sel *Item) {
	if st == nil || doc == nil || sel == nil || st.TextDraft == sel.Text {
		return
	}
	if !st.TextUndoPushed {
		doc.PushUndo()
		st.TextUndoPushed = true
	}
	sel.Text = st.TextDraft
	st.TextSynced = st.TextDraft
	st.syncDraftSig()
	doc.Notify()
}

// FlushText 提交当前编辑中的文字项（空白文字自动删除），用于导出前或按 Esc/⌘Enter 提交。
func (st *CanvasState) FlushText(doc *Document) bool {
	if st == nil || doc == nil || st.EditingTextID == 0 {
		return false
	}
	sel := doc.FindItem(st.EditingTextID)
	if sel == nil || sel.Kind != ToolText {
		st.EditingTextID = 0
		st.TextSynced = ""
		st.TextUndoPushed = false
		st.bump()
		return false
	}
	st.ApplyTextDraftChange(doc, sel)
	if strings.TrimSpace(sel.Text) == "" {
		doc.DeleteItem(sel.ID)
	}
	st.TextUndoPushed = false
	st.bump()
	return true
}

// ResetDrag 强制清空瞬态拖拽与草稿状态（用于 !held 与 PressCanceled 兜底防卡死）。
func (s *CanvasState) ResetDrag() {
	if s == nil {
		return
	}
	s.Dragging = false
	s.DragMode = dragNone
	s.DragItemID = 0
	s.DragHandle = HandleNone
	s.DragAccumX = 0
	s.DragAccumY = 0
	s.DragUndoPushed = false
	s.DragMoved = false
	s.WasSelectedID = 0
	s.TapCandidateID = 0
	s.Draft = nil
}

// CancelDrag 在 PressCanceled 等中断路径下安全回滚拖拽编辑前的图形快照并清态。
func (s *CanvasState) CancelDrag(doc *Document) {
	if s == nil {
		return
	}
	if s.Dragging && s.DragMode == dragEdit && doc != nil {
		if s.DragUndoPushed {
			doc.Undo()
		} else if found := doc.FindItem(s.DragItemID); found != nil {
			*found = s.DragOrig.Clone()
		}
	}
	s.ResetDrag()
}

func resolveCanvasCursor(doc *Document, st *CanvasState, hitRadius float64) style.CursorShape {
	if st.Dragging && st.DragMode == dragEdit {
		return style.CursorGrabbing
	}
	if st.HasHover {
		if id, h := doc.HitTest(st.HoverPt.X, st.HoverPt.Y, hitRadius); id != 0 {
			if h == HandleTextRight {
				return style.CursorResizeEW
			}
			if h != HandleMove {
				return style.CursorResizeNWSE
			}
			if !isPaintTool(doc.ActiveTool) || id == doc.SelectedID {
				return style.CursorMove
			}
		}
	}
	switch doc.ActiveTool {
	case ToolText:
		return style.CursorText
	case ToolStep:
		return style.CursorCopy
	default:
		return style.CursorCrosshair
	}
}

func isPaintTool(t ToolKind) bool {
	return t == ToolPen || t == ToolMosaic
}

func (s *CanvasState) beginDrag(doc *Document, imgPt Point, hitRadius float64, textWasFocused bool) {
	s.Dragging = true
	s.DragAccumX, s.DragAccumY = 0, 0
	s.DragStartPt = imgPt
	s.DragUndoPushed = false
	s.DragMoved = false
	s.WasSelectedID = doc.SelectedID
	s.TapCandidateID = 0

	// 正在编字且点在画布别处时，先提交文字并保留选中，不立刻开新框（对齐旧版）。
	if textWasFocused && s.EditingTextID != 0 {
		s.FlushText(doc)
		s.DragMode = dragNone
		return
	}

	id, h := doc.HitTest(imgPt.X, imgPt.Y, hitRadius)
	canPick := id != 0 && (h != HandleMove || !isPaintTool(doc.ActiveTool) || id == doc.SelectedID)
	if canPick {
		doc.SelectedID = id
		doc.Notify()
		if found := doc.FindItem(id); found != nil {
			s.DragMode = dragEdit
			s.DragItemID = id
			s.DragHandle = h
			s.DragOrig = found.Clone()
			return
		}
	}
	if id != 0 && isPaintTool(doc.ActiveTool) {
		s.TapCandidateID = id
	}
	s.DragMode = dragCreate
	s.Draft = startDraftItem(doc, imgPt)
}

func (s *CanvasState) updateDrag(doc *Document, dx, dy float32, scale float64, shiftHeld bool) {
	s.DragAccumX += dx
	s.DragAccumY += dy
	imgDX := float64(s.DragAccumX) / max(0.05, scale)
	imgDY := float64(s.DragAccumY) / max(0.05, scale)
	if math.Hypot(float64(s.DragAccumX), float64(s.DragAccumY)) >= 2.0 {
		s.DragMoved = true
	}
	curImgPt := Point{
		X: min(float64(doc.Width), max(0, s.DragStartPt.X+imgDX)),
		Y: min(float64(doc.Height), max(0, s.DragStartPt.Y+imgDY)),
	}
	if s.DragMode == dragEdit {
		if math.Hypot(imgDX, imgDY) >= 0.5 || s.DragUndoPushed {
			if !s.DragUndoPushed {
				doc.PushUndo()
				s.DragUndoPushed = true
			}
			doc.ApplyDrag(s.DragItemID, s.DragHandle, s.DragOrig, imgDX, imgDY)
		}
	} else if s.DragMode == dragCreate && s.Draft != nil {
		if s.Draft.Kind == ToolLine || s.Draft.Kind == ToolArrow || s.Draft.Kind == ToolRect || s.Draft.Kind == ToolEllipse {
			curImgPt = ConstrainEnd(s.Draft.Kind, s.Draft.Start, curImgPt, shiftHeld)
			curImgPt.X = min(float64(doc.Width), max(0, curImgPt.X))
			curImgPt.Y = min(float64(doc.Height), max(0, curImgPt.Y))
		}
		updateDraftItem(s.Draft, curImgPt)
	}
}

func (s *CanvasState) finishDrag(doc *Document, hitRadius float64) {
	switch s.DragMode {
	case dragCreate:
		if !s.DragMoved && s.TapCandidateID != 0 {
			doc.SelectedID = s.TapCandidateID
			doc.Notify()
		} else if s.Draft != nil {
			commitDraftItem(doc, s)
		}
	case dragEdit:
		// 在已选中的标记上原地单击（未拖动）：文字重开编辑，其余循环切至下一层重叠标记。
		if !s.DragMoved && s.DragHandle == HandleMove && s.WasSelectedID == s.DragItemID {
			if sel := doc.FindItem(s.DragItemID); sel != nil {
				if sel.Kind == ToolText {
					s.PendingTextFocus = true
				} else {
					stack := doc.HitAll(s.DragStartPt.X, s.DragStartPt.Y, hitRadius)
					if len(stack) > 1 {
						for idx, id := range stack {
							if id == sel.ID {
								doc.SelectedID = stack[(idx+1)%len(stack)]
								doc.Notify()
								break
							}
						}
					}
				}
			}
		}
	}
	s.ResetDrag()
}

func startDraftItem(doc *Document, pt Point) *Item {
	it := &Item{
		Kind:        doc.ActiveTool,
		Color:       doc.Color,
		TextBg:      doc.TextBg,
		StrokeWidth: doc.StrokeWidth,
		FontSize:    doc.FontSize,
		StepRadius:  doc.StepRadius,
		MosaicBlock: doc.MosaicBlock,
		MosaicBrush: doc.MosaicBrush,
		Start:       pt,
		End:         pt,
	}
	switch doc.ActiveTool {
	case ToolPen, ToolMosaic:
		it.Points = []Point{pt}
	case ToolStep:
		it.StepNumber = doc.NextStep
	case ToolText:
		pad := it.TextPadding()
		it.Start = Point{
			X: max(0, pt.X-pad),
			Y: max(0, pt.Y-pad-it.FontSize*0.675),
		}
		it.Text = ""
		it.TextWidth = max(140, float64(doc.Width)*0.24)
	}
	return it
}

func updateDraftItem(draft *Item, pt Point) {
	if draft == nil {
		return
	}
	switch draft.Kind {
	case ToolPen, ToolMosaic:
		if n := len(draft.Points); n == 0 || math.Hypot(pt.X-draft.Points[n-1].X, pt.Y-draft.Points[n-1].Y) >= 1.5 {
			draft.Points = append(draft.Points, pt)
		}
	case ToolStep:
		draft.Start = pt
	case ToolText:
		pad := draft.TextPadding()
		draft.Start = Point{X: max(0, pt.X-pad), Y: max(0, pt.Y-pad-draft.FontSize*0.675)}
	default:
		draft.End = pt
	}
}

func commitDraftItem(doc *Document, st *CanvasState) {
	draft := st.Draft
	if draft == nil {
		return
	}
	switch draft.Kind {
	case ToolStep:
		doc.AddItem(*draft)
	case ToolText:
		added := doc.AddItem(*draft)
		st.EditingTextID = added.ID
		st.TextDraft = added.Text
		st.TextSynced = added.Text
		st.PendingTextFocus = true
		st.syncDraftSig()
	case ToolPen, ToolMosaic:
		if len(draft.Points) > 0 {
			doc.AddItem(*draft)
			doc.SelectedID = 0
			doc.Notify()
		}
	default:
		if math.Hypot(draft.End.X-draft.Start.X, draft.End.Y-draft.Start.Y) >= 4 {
			doc.AddItem(*draft)
		}
	}
}
