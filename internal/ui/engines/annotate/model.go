// Package annotate 提供零业务依赖的原图像素标注引擎（看图器与全局截屏共用）。
// 对齐旧版 @plume/ui 标注器：支持 8 种工具（默认画笔）、原图像素坐标、3 档视觉粗细、
// 5 色调色盘、4 档文字背景胶囊、Undo/Redo 历史栈、涂抹式实时马赛克与纯 Go PNG 合成导出。
// model.go 定义标注图形数据模型、手柄、颜色/文字底色预设与权重尺寸换算公式。
package annotate

import (
	"image/color"
	"math"
)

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

// WeightPresets 对齐旧版属性气泡 3 档权重（细 0.6 / 中 1.0 / 粗 1.8）。
var WeightPresets = []float64{0.6, 1.0, 1.8}

// HandleKind 标识选中图形上可拖拽的手柄类型。
type HandleKind int

const (
	HandleNone HandleKind = iota
	HandleMove
	HandleStart     // line / arrow 起点手柄
	HandleEnd       // line / arrow 终点手柄
	HandleTL        // rect / ellipse / legacy mosaic 左上角手柄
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

// Item 表示单笔标注图形，每笔独立持有颜色、线宽、字号、文字底色、标号半径与马赛克笔刷参数。
type Item struct {
	ID          int
	Kind        ToolKind
	Color       color.NRGBA
	TextBg      color.NRGBA // A == 0 表示透明底色（绘制细白描边保证可读性）
	StrokeWidth float64
	FontSize    float64
	StepRadius  float64 // 0 时回退 FontSize * 0.75
	MosaicBlock int
	MosaicBrush float64 // >0 且 len(Points)>0 时为涂抹式圆形马赛克笔刷；否则兼容旧矩形选区马赛克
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

// EffectiveStepRadius 返回步骤标号的圆盘半径（原图像素）。
func (it Item) EffectiveStepRadius() float64 {
	if it.StepRadius > 0 {
		return it.StepRadius
	}
	return max(12.0, it.FontSize*0.75)
}

// TextPadding 返回文字胶囊内边距（对齐旧版 0.28 * size）。
func (it Item) TextPadding() float64 {
	return max(4.0, it.FontSize*0.28)
}

// Bounds 返回图形在原图像素坐标系下的包围盒。
func (it Item) Bounds() RectF {
	switch it.Kind {
	case ToolPen:
		return pointsBounds(it.Points, 0)
	case ToolMosaic:
		if len(it.Points) > 0 {
			return pointsBounds(it.Points, max(4.0, it.MosaicBrush/2))
		}
		return rectFromTwoPoints(it.Start, it.End)
	case ToolStep:
		r := it.EffectiveStepRadius()
		return RectF{X: it.Start.X - r, Y: it.Start.Y - r, W: r * 2, H: r * 2}
	case ToolText:
		w := max(60.0, it.TextWidth)
		pad := it.TextPadding()
		lines := wrapTextLines(it.Text, it.FontSize, max(24.0, w-pad*2))
		lh := max(14.0, it.FontSize*1.35)
		h := float64(max(1, len(lines)))*lh + pad*2
		return RectF{X: it.Start.X, Y: it.Start.Y, W: w, H: h}
	default:
		return rectFromTwoPoints(it.Start, it.End)
	}
}

func pointsBounds(pts []Point, inflate float64) RectF {
	if len(pts) == 0 {
		return RectF{}
	}
	minX, maxX := pts[0].X, pts[0].X
	minY, maxY := pts[0].Y, pts[0].Y
	for _, pt := range pts[1:] {
		minX = min(minX, pt.X)
		maxX = max(maxX, pt.X)
		minY = min(minY, pt.Y)
		maxY = max(maxY, pt.Y)
	}
	return RectF{
		X: minX - inflate,
		Y: minY - inflate,
		W: (maxX - minX) + inflate*2,
		H: (maxY - minY) + inflate*2,
	}
}

func rectFromTwoPoints(a, b Point) RectF {
	minX := min(a.X, b.X)
	minY := min(a.Y, b.Y)
	maxX := max(a.X, b.X)
	maxY := max(a.Y, b.Y)
	return RectF{X: minX, Y: minY, W: maxX - minX, H: maxY - minY}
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
	case ToolRect, ToolEllipse:
		b := it.Bounds()
		return []HandlePoint{
			{Kind: HandleTL, Pos: Point{X: b.X, Y: b.Y}},
			{Kind: HandleTR, Pos: Point{X: b.X + b.W, Y: b.Y}},
			{Kind: HandleBL, Pos: Point{X: b.X, Y: b.Y + b.H}},
			{Kind: HandleBR, Pos: Point{X: b.X + b.W, Y: b.Y + b.H}},
		}
	case ToolMosaic:
		if len(it.Points) > 0 {
			return nil
		}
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

// PresetColors 对齐旧版 @plume/ui 标注条 5 色调色盘（红、蓝、绿、黄、黑）。
var PresetColors = []color.NRGBA{
	{R: 239, G: 68, B: 68, A: 255},  // 红 #ef4444
	{R: 59, G: 130, B: 246, A: 255}, // 蓝 #3b82f6
	{R: 34, G: 197, B: 94, A: 255},  // 绿 #22c55e
	{R: 234, G: 179, B: 8, A: 255},  // 黄 #eab308
	{R: 17, G: 24, B: 39, A: 255},   // 黑 #111827
}

// TextBgPresets 对齐旧版文字背景色 4 档（透明、白 90%、黑 90%、浅黄 90%）。
var TextBgPresets = []color.NRGBA{
	{R: 0, G: 0, B: 0, A: 0},         // 透明
	{R: 255, G: 255, B: 255, A: 230}, // 白 #ffffffe6
	{R: 17, G: 24, B: 39, A: 230},    // 黑 #111827e6
	{R: 253, G: 230, B: 138, A: 230}, // 浅黄 #fde68ae6
}

// StrokeForWeight 按旧版公式换算线宽（原图像素）。
func StrokeForWeight(weight, unit float64) float64 {
	return max(1.0, 4.0*clampWeight(weight)) * clampUnit(unit)
}

// FontSizeForWeight 按旧版公式换算字号（原图像素）。
func FontSizeForWeight(weight, unit float64) float64 {
	return 22.0 * math.Pow(clampWeight(weight), 0.62) * clampUnit(unit)
}

// StepRadiusForWeight 按旧版公式换算步骤圆盘半径（原图像素）。
func StepRadiusForWeight(weight, unit float64) float64 {
	return 14.0 * math.Pow(clampWeight(weight), 0.55) * clampUnit(unit)
}

// MosaicBlockForWeight 按旧版公式换算马赛克网格边长（原图像素）。
func MosaicBlockForWeight(weight, unit float64) int {
	return max(2, int(math.Round(10.0*clampUnit(unit)*clampWeight(weight))))
}

// MosaicBrushForWeight 按旧版公式换算马赛克圆形笔刷直径（原图像素）。
func MosaicBrushForWeight(weight, unit float64) float64 {
	return max(4.0, 32.0*clampUnit(unit)*clampWeight(weight))
}

func clampWeight(w float64) float64 {
	if w <= 0 {
		return 1.0
	}
	return w
}

func clampUnit(u float64) float64 {
	if u <= 0 {
		return 1.0
	}
	return u
}
