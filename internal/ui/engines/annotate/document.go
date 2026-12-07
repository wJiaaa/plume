// document.go 维护标注文档状态机：工具参数、选中态同步、Undo/Redo 历史栈、动态步骤重编与方向键微调。
package annotate

import (
	"image/color"
	"math"

	"github.com/egoist/mygo/ui"
)

const maxUndoSnapshots = 100

// Document 维护一张原图上的全部标注项、当前工具参数、选中态与 Undo/Redo 历史栈。
type Document struct {
	Width       int
	Height      int
	Unit        float64 // 每 1 屏幕逻辑点对应的原图像素数（Retina 2x 截屏为 2.0）
	ActiveTool  ToolKind
	Weight      float64 // 0.6 / 1.0 / 1.8
	Color       color.NRGBA
	TextBg      color.NRGBA
	StrokeWidth float64
	FontSize    float64
	StepRadius  float64
	MosaicBlock int
	MosaicBrush float64

	Items      []Item
	SelectedID int
	NextID     int
	NextStep   int

	undoStack [][]Item
	redoStack [][]Item

	rev *ui.Signal[uint64]
}

// NewDocument 针对指定原图像素尺寸创建全新标注文档（Unit=1.0，默认画笔工具）。
func NewDocument(width, height int) *Document {
	return NewDocumentWithUnit(width, height, 1.0)
}

// NewDocumentWithUnit 创建带屏幕缩放单位的标注文档（供 Retina 截屏保持一致视觉粗细）。
func NewDocumentWithUnit(width, height int, unit float64) *Document {
	u := clampUnit(unit)
	w := 1.0
	return &Document{
		Width:       max(1, width),
		Height:      max(1, height),
		Unit:        u,
		ActiveTool:  ToolPen,
		Weight:      w,
		Color:       PresetColors[0],
		TextBg:      TextBgPresets[0],
		StrokeWidth: StrokeForWeight(w, u),
		FontSize:    FontSizeForWeight(w, u),
		StepRadius:  StepRadiusForWeight(w, u),
		MosaicBlock: MosaicBlockForWeight(w, u),
		MosaicBrush: MosaicBrushForWeight(w, u),
		NextID:      1,
		NextStep:    1,
		rev:         ui.NewSignal(uint64(0)),
	}
}

func (d *Document) ensureRev() {
	if d != nil && d.rev == nil {
		d.rev = ui.NewSignal(uint64(0))
	}
}

// Rev 返回文档当前响应式修订号并订阅变更（用于 Retained 视图绑定与重绘 Effect）。
func (d *Document) Rev() uint64 {
	if d == nil || d.rev == nil {
		return 0
	}
	return d.rev.Get()
}

// Notify 递增文档修订号，通知所有订阅该文档的画布与工具栏刷新。
func (d *Document) Notify() {
	if d == nil || d.rev == nil {
		return
	}
	d.rev.Set(d.rev.Peek() + 1)
}

// Select 更新当前选中标注 ID 并通知订阅视图刷新。
func (d *Document) Select(id int) {
	if d == nil || d.SelectedID == id {
		return
	}
	d.SelectedID = id
	d.Notify()
}

// Dirty 报告文档是否包含至少一条标注。
func (d *Document) Dirty() bool {
	return d != nil && len(d.Items) > 0
}

// SetActiveTool 切换当前工具并清空选中项（与旧版一致）。
func (d *Document) SetActiveTool(t ToolKind) {
	if d == nil {
		return
	}
	d.ActiveTool = t
	d.SelectedID = 0
	d.Notify()
}

// SetWeight 切换 3 档权重，更新工具默认尺寸，并同步修改当前选中标注（记入撤销栈）。
func (d *Document) SetWeight(w float64) {
	if d == nil {
		return
	}
	w = clampWeight(w)
	d.Weight = w
	d.StrokeWidth = StrokeForWeight(w, d.Unit)
	d.FontSize = FontSizeForWeight(w, d.Unit)
	d.StepRadius = StepRadiusForWeight(w, d.Unit)
	d.MosaicBlock = MosaicBlockForWeight(w, d.Unit)
	d.MosaicBrush = MosaicBrushForWeight(w, d.Unit)

	sel := d.FindItem(d.SelectedID)
	if sel == nil {
		d.Notify()
		return
	}
	switch sel.Kind {
	case ToolText:
		nextFS := d.FontSize
		if math.Abs(sel.FontSize-nextFS) < 0.01 {
			d.Notify()
			return
		}
		d.PushUndo()
		if sel.FontSize > 0 && sel.TextWidth > 0 {
			sel.TextWidth = max(60.0, sel.TextWidth*(nextFS/sel.FontSize))
		}
		sel.FontSize = nextFS
	case ToolStep:
		nextR := d.StepRadius
		if math.Abs(sel.EffectiveStepRadius()-nextR) < 0.01 {
			d.Notify()
			return
		}
		d.PushUndo()
		sel.StepRadius = nextR
		sel.FontSize = d.FontSize
	case ToolMosaic:
		if sel.MosaicBlock == d.MosaicBlock && math.Abs(sel.MosaicBrush-d.MosaicBrush) < 0.01 {
			d.Notify()
			return
		}
		d.PushUndo()
		sel.MosaicBlock = d.MosaicBlock
		sel.MosaicBrush = d.MosaicBrush
	default:
		if math.Abs(sel.StrokeWidth-d.StrokeWidth) < 0.01 {
			d.Notify()
			return
		}
		d.PushUndo()
		sel.StrokeWidth = d.StrokeWidth
	}
	d.Notify()
}

// SetColor 设置当前前景色，并同步修改当前选中标注颜色（无变化不入撤销栈）。
func (d *Document) SetColor(col color.NRGBA) {
	if d == nil {
		return
	}
	d.Color = col
	if sel := d.FindItem(d.SelectedID); sel != nil && sel.Kind != ToolMosaic && sel.Color != col {
		d.PushUndo()
		sel.Color = col
	}
	d.Notify()
}

// SetTextBg 设置文字背景色，并同步修改当前选中文字项背景色。
func (d *Document) SetTextBg(bg color.NRGBA) {
	if d == nil {
		return
	}
	d.TextBg = bg
	if sel := d.FindItem(d.SelectedID); sel != nil && sel.Kind == ToolText && sel.TextBg != bg {
		d.PushUndo()
		sel.TextBg = bg
	}
	d.Notify()
}

func cloneItems(items []Item) []Item {
	snap := make([]Item, len(items))
	for i, it := range items {
		snap[i] = it.Clone()
	}
	return snap
}

// PushUndo 将当前 Items 列表深拷贝压入撤销栈，并清空重做分支。
func (d *Document) PushUndo() {
	if d == nil {
		return
	}
	d.undoStack = append(d.undoStack, cloneItems(d.Items))
	if len(d.undoStack) > maxUndoSnapshots {
		d.undoStack = d.undoStack[len(d.undoStack)-maxUndoSnapshots:]
	}
	d.redoStack = nil
}

// CanUndo 报告是否存在可撤销的历史快照。
func (d *Document) CanUndo() bool { return d != nil && len(d.undoStack) > 0 }

// CanRedo 报告是否存在可重做的历史快照。
func (d *Document) CanRedo() bool { return d != nil && len(d.redoStack) > 0 }

// Undo 恢复到上一次快照并压入重做栈。
func (d *Document) Undo() bool {
	if !d.CanUndo() {
		return false
	}
	d.redoStack = append(d.redoStack, cloneItems(d.Items))
	last := d.undoStack[len(d.undoStack)-1]
	d.undoStack = d.undoStack[:len(d.undoStack)-1]
	d.Items = last
	d.recomputeNextStep()
	if d.FindItem(d.SelectedID) == nil {
		d.SelectedID = 0
	}
	d.Notify()
	return true
}

// Redo 恢复到下一次重做快照并压回撤销栈。
func (d *Document) Redo() bool {
	if !d.CanRedo() {
		return false
	}
	d.undoStack = append(d.undoStack, cloneItems(d.Items))
	next := d.redoStack[len(d.redoStack)-1]
	d.redoStack = d.redoStack[:len(d.redoStack)-1]
	d.Items = next
	d.SelectedID = 0
	d.recomputeNextStep()
	d.Notify()
	return true
}

// Clear 清空全部标注项（可撤销）。
func (d *Document) Clear() {
	if d == nil || len(d.Items) == 0 {
		return
	}
	d.PushUndo()
	d.Items = nil
	d.SelectedID = 0
	d.NextStep = 1
	d.Notify()
}

// DeleteSelected 删除当前选中的标注项（可撤销）。
func (d *Document) DeleteSelected() bool {
	if d == nil || d.SelectedID == 0 {
		return false
	}
	return d.DeleteItem(d.SelectedID)
}

// DeleteItem 按 ID 删除指定标注项（可撤销）。
func (d *Document) DeleteItem(id int) bool {
	if d == nil || id == 0 {
		return false
	}
	for i, it := range d.Items {
		if it.ID == id {
			d.PushUndo()
			d.Items = append(d.Items[:i], d.Items[i+1:]...)
			if d.SelectedID == id {
				d.SelectedID = 0
			}
			d.recomputeNextStep()
			d.Notify()
			return true
		}
	}
	return false
}

// NudgeSelected 按原图像素偏移平移当前选中标注并记录撤销点（供方向键微调）。
func (d *Document) NudgeSelected(dx, dy float64) bool {
	if d == nil || d.SelectedID == 0 || (dx == 0 && dy == 0) {
		return false
	}
	sel := d.FindItem(d.SelectedID)
	if sel == nil {
		return false
	}
	orig := sel.Clone()
	d.PushUndo()
	d.ApplyDrag(sel.ID, HandleMove, orig, dx, dy)
	return true
}

// AddItem 追加一条新标注并自动分配 ID 与序号，同时记录撤销点。
func (d *Document) AddItem(it Item) Item {
	if d == nil {
		return it
	}
	d.PushUndo()
	it.ID = d.NextID
	d.NextID++
	if it.StrokeWidth <= 0 {
		it.StrokeWidth = d.StrokeWidth
	}
	if it.FontSize <= 0 {
		it.FontSize = d.FontSize
	}
	if it.StepRadius <= 0 && it.Kind == ToolStep {
		if it.FontSize > 0 && math.Abs(it.FontSize-d.FontSize) > 0.01 {
			it.StepRadius = max(12.0, it.FontSize*0.75)
		} else {
			it.StepRadius = d.StepRadius
		}
	}
	if it.MosaicBlock <= 0 {
		it.MosaicBlock = d.MosaicBlock
	}
	if it.MosaicBrush <= 0 && it.Kind == ToolMosaic && len(it.Points) > 0 {
		it.MosaicBrush = d.MosaicBrush
	}
	if it.Color.A == 0 {
		it.Color = d.Color
	}
	if it.Kind == ToolStep && it.StepNumber <= 0 {
		it.StepNumber = d.NextStep
		d.NextStep++
	}
	if it.Kind == ToolText && it.TextWidth <= 0 {
		it.TextWidth = max(120, float64(d.Width)*0.28)
	}
	d.Items = append(d.Items, it)
	d.SelectedID = it.ID
	d.recomputeNextStep()
	d.Notify()
	return it
}

// StepIndexFor 动态计算某个步骤标号项在当前列表中的 1-based 序号（删除中间项自动重编）。
func (d *Document) StepIndexFor(id int) int {
	if d == nil {
		return 1
	}
	idx := 0
	for _, it := range d.Items {
		if it.Kind == ToolStep {
			idx++
			if it.ID == id {
				return idx
			}
		}
	}
	return max(1, d.NextStep)
}

// FindItem 按 ID 查找可变标注指针。
func (d *Document) FindItem(id int) *Item {
	if d == nil || id == 0 {
		return nil
	}
	for i := range d.Items {
		if d.Items[i].ID == id {
			return &d.Items[i]
		}
	}
	return nil
}

func (d *Document) recomputeNextStep() {
	count := 0
	for _, it := range d.Items {
		if it.Kind == ToolStep {
			count++
		}
	}
	d.NextStep = count + 1
}
