// Package annotate 提供零业务依赖的原图像素标注引擎（看图器与全局截屏共用）。
// 支持 8 种工具（pen/arrow/line/rect/ellipse/step/text/mosaic）、原图像素坐标、
// 选中拖动、2 点/4 角/文字右宽手柄、每笔独立属性、撤销栈与纯 Go PNG 合成导出。
// model.go 定义标注数据模型、撤销栈、命中检测与手柄形变算法。
package annotate

import "image/color"

// ToolKind 枚举 8 种原图像素标注工具。
type ToolKind string

const (
	ToolPen     ToolKind = "pen"
	ToolArrow   ToolKind = "arrow"
	ToolLine    ToolKind = "line"
	ToolRect    ToolKind = "rect"
	ToolEllipse ToolKind = "ellipse"
	ToolStep    ToolKind = "step"
	ToolText    ToolKind = "text"
	ToolMosaic  ToolKind = "mosaic"
)

// AllTools 按工具栏展示顺序列出全部 8 种工具。
var AllTools = []ToolKind{
	ToolPen, ToolArrow, ToolLine, ToolRect, ToolEllipse, ToolStep, ToolText, ToolMosaic,
}

// HandleKind 标识选中图形上可拖拽的手柄类型。
type HandleKind int

const (
	HandleNone HandleKind = iota
	HandleMove
	HandleStart     // line / arrow 起点手柄
	HandleEnd       // line / arrow 终点手柄
	HandleTL        // rect / ellipse / mosaic 左上角手柄
	HandleTR        // 右上角手柄
	HandleBL        // 左下角手柄
	HandleBR        // 右下角手柄
	HandleTextRight // text 右侧宽度手柄
)

// Point 表示原图像素坐标系下的二维点（范围 [0, Width] × [0, Height]）。
type Point struct {
	X float64
	Y float64
}

// RectF 表示原图像素坐标系下的规范矩形。
type RectF struct {
	X, Y, W, H float64
}

// Item 表示单笔标注图形，每笔独立持有颜色、线宽、字号与马赛克块大小。
type Item struct {
	ID          int
	Kind        ToolKind
	Color       color.NRGBA
	StrokeWidth float64
	FontSize    float64
	MosaicBlock int
	Points      []Point
	Start       Point
	End         Point
	Text        string
	TextWidth   float64
	StepNumber  int
}

// Clone 返回单笔标注的深拷贝。
func (it Item) Clone() Item {
	out := it
	if len(it.Points) > 0 {
		out.Points = append([]Point(nil), it.Points...)
	}
	return out
}

// Bounds 返回图形在原图像素坐标系下的包围盒。
func (it Item) Bounds() RectF {
	switch it.Kind {
	case ToolPen:
		if len(it.Points) == 0 {
			return RectF{}
		}
		minX, maxX := it.Points[0].X, it.Points[0].X
		minY, maxY := it.Points[0].Y, it.Points[0].Y
		for _, pt := range it.Points[1:] {
			minX = min(minX, pt.X)
			maxX = max(maxX, pt.X)
			minY = min(minY, pt.Y)
			maxY = max(maxY, pt.Y)
		}
		return RectF{X: minX, Y: minY, W: maxX - minX, H: maxY - minY}
	case ToolStep:
		r := max(12.0, it.FontSize*0.75)
		return RectF{X: it.Start.X - r, Y: it.Start.Y - r, W: r * 2, H: r * 2}
	case ToolText:
		w := max(60.0, it.TextWidth)
		lines := wrapTextLines(it.Text, it.FontSize, w)
		lh := max(14.0, it.FontSize*1.35)
		h := float64(max(1, len(lines))) * lh
		return RectF{X: it.Start.X, Y: it.Start.Y, W: w, H: h}
	default:
		minX := min(it.Start.X, it.End.X)
		minY := min(it.Start.Y, it.End.Y)
		maxX := max(it.Start.X, it.End.X)
		maxY := max(it.Start.Y, it.End.Y)
		return RectF{X: minX, Y: minY, W: maxX - minX, H: maxY - minY}
	}
}

// HandlePoint 是单个手柄在原图像素坐标中的位置与类型。
type HandlePoint struct {
	Kind HandleKind
	Pos  Point
}

// Handles 返回该标注项可供拖拽的控制手柄列表。
func (it Item) Handles() []HandlePoint {
	switch it.Kind {
	case ToolLine, ToolArrow:
		return []HandlePoint{
			{Kind: HandleStart, Pos: it.Start},
			{Kind: HandleEnd, Pos: it.End},
		}
	case ToolRect, ToolEllipse, ToolMosaic:
		b := it.Bounds()
		return []HandlePoint{
			{Kind: HandleTL, Pos: Point{X: b.X, Y: b.Y}},
			{Kind: HandleTR, Pos: Point{X: b.X + b.W, Y: b.Y}},
			{Kind: HandleBL, Pos: Point{X: b.X, Y: b.Y + b.H}},
			{Kind: HandleBR, Pos: Point{X: b.X + b.W, Y: b.Y + b.H}},
		}
	case ToolText:
		b := it.Bounds()
		return []HandlePoint{
			{Kind: HandleTextRight, Pos: Point{X: b.X + b.W, Y: b.Y + b.H/2}},
		}
	default:
		return nil
	}
}

// PresetColors 是工具栏默认提供的 6 色标注调色盘（使用 RGBA 字节值，符合零 #hex 约束）。
var PresetColors = []color.NRGBA{
	{R: 239, G: 68, B: 68, A: 255},  // 红
	{R: 245, G: 158, B: 11, A: 255}, // 琥珀
	{R: 34, G: 197, B: 94, A: 255},  // 绿
	{R: 59, G: 130, B: 246, A: 255}, // 蓝
	{R: 168, G: 85, B: 247, A: 255}, // 紫
	{R: 24, G: 24, B: 27, A: 255},   // 墨黑
}

const maxUndoSnapshots = 64

// Document 维护一张原图上的全部标注项、当前工具参数、选中态与撤销栈。
type Document struct {
	Width       int
	Height      int
	ActiveTool  ToolKind
	Color       color.NRGBA
	StrokeWidth float64
	FontSize    float64
	MosaicBlock int

	Items      []Item
	SelectedID int
	NextID     int
	NextStep   int

	undoStack [][]Item
}

// NewDocument 针对指定原图像素尺寸创建全新标注文档。
func NewDocument(width, height int) *Document {
	return &Document{
		Width:       max(1, width),
		Height:      max(1, height),
		ActiveTool:  ToolArrow,
		Color:       PresetColors[0],
		StrokeWidth: 4,
		FontSize:    20,
		MosaicBlock: 12,
		NextID:      1,
		NextStep:    1,
	}
}

// PushUndo 将当前 Items 列表深拷贝压入撤销栈。
func (d *Document) PushUndo() {
	if d == nil {
		return
	}
	snap := make([]Item, len(d.Items))
	for i, it := range d.Items {
		snap[i] = it.Clone()
	}
	d.undoStack = append(d.undoStack, snap)
	if len(d.undoStack) > maxUndoSnapshots {
		d.undoStack = d.undoStack[len(d.undoStack)-maxUndoSnapshots:]
	}
}

// CanUndo 报告是否存在可撤销的历史快照。
func (d *Document) CanUndo() bool {
	return d != nil && len(d.undoStack) > 0
}

// Undo 恢复到上一次快照并同步下一个序号计数。
func (d *Document) Undo() bool {
	if !d.CanUndo() {
		return false
	}
	last := d.undoStack[len(d.undoStack)-1]
	d.undoStack = d.undoStack[:len(d.undoStack)-1]
	d.Items = last
	d.recomputeNextStep()
	if d.FindItem(d.SelectedID) == nil {
		d.SelectedID = 0
	}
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
}

// DeleteSelected 删除当前选中的标注项（可撤销）。
func (d *Document) DeleteSelected() bool {
	if d == nil || d.SelectedID == 0 {
		return false
	}
	for i, it := range d.Items {
		if it.ID == d.SelectedID {
			d.PushUndo()
			d.Items = append(d.Items[:i], d.Items[i+1:]...)
			d.SelectedID = 0
			d.recomputeNextStep()
			return true
		}
	}
	return false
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
	if it.MosaicBlock <= 0 {
		it.MosaicBlock = d.MosaicBlock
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
	return it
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
	maxStep := 0
	for _, it := range d.Items {
		if it.Kind == ToolStep && it.StepNumber > maxStep {
			maxStep = it.StepNumber
		}
	}
	d.NextStep = maxStep + 1
}
