// geometry.go 实现与旧版 screenshot-geometry.ts / useToolbarPlacement.ts 1:1 对齐的纯几何计算：
// 选区 8 手柄顺序与光标、边带抓取、无缩水边界平移、跨对边翻转拉伸，以及工具栏下→上→内自动翻转定位与拖动钳制。
package screenshot

import (
	"math"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	eng "plume/internal/ui/engines/annotate"
)

const (
	minSelectionPx float32 = 10 // 拖动不足 10px 视为单击选窗
	handleGrabPx   float32 = 10 // 8 手柄切比雪夫命中半径
	edgeGrabPx     float32 = 14 // 选区 4 条边移动抓取带宽度
	toolbarGapPx   float32 = 12 // 工具条与选区之间的间距
	screenMarginPx float32 = 12 // 工具条距屏幕四边的最小留白
)

// SelHandle 标识选区 8 个调整手柄（四角在前、四边在后，小选区重叠时角优先命中）。
type SelHandle string

const (
	HandleNone SelHandle = ""
	HandleNW   SelHandle = "nw"
	HandleNE   SelHandle = "ne"
	HandleSE   SelHandle = "se"
	HandleSW   SelHandle = "sw"
	HandleN    SelHandle = "n"
	HandleE    SelHandle = "e"
	HandleS    SelHandle = "s"
	HandleW    SelHandle = "w"
)

// allSelHandles 严格保持四角优先于四边的命中顺序。
var allSelHandles = []SelHandle{
	HandleNW, HandleNE, HandleSE, HandleSW,
	HandleN, HandleE, HandleS, HandleW,
}

// selHandleCursor 返回对应选区手柄的调整光标。
func selHandleCursor(h SelHandle) s.CursorShape {
	switch h {
	case HandleNW, HandleSE:
		return s.CursorResizeNWSE
	case HandleNE, HandleSW:
		return s.CursorResizeNESW
	case HandleN, HandleS:
		return s.CursorResizeNS
	case HandleE, HandleW:
		return s.CursorResizeEW
	default:
		return s.CursorDefault
	}
}

// selHandlePoint 返回指定手柄在选区坐标系中的锚点。
func selHandlePoint(r ui.Rect, h SelHandle) (float32, float32) {
	midX := r.X + r.W/2
	midY := r.Y + r.H/2
	switch h {
	case HandleNW:
		return r.X, r.Y
	case HandleNE:
		return r.X + r.W, r.Y
	case HandleSE:
		return r.X + r.W, r.Y + r.H
	case HandleSW:
		return r.X, r.Y + r.H
	case HandleN:
		return midX, r.Y
	case HandleE:
		return r.X + r.W, midY
	case HandleS:
		return midX, r.Y + r.H
	case HandleW:
		return r.X, midY
	default:
		return r.X, r.Y
	}
}

// hitSelHandle 使用切比雪夫方形容差检测点 (px, py) 命中的选区手柄（四角优先）。
func hitSelHandle(r ui.Rect, px, py, tol float32) SelHandle {
	for _, h := range allSelHandles {
		hx, hy := selHandlePoint(r, h)
		if float32(math.Abs(float64(px-hx))) <= tol && float32(math.Abs(float64(py-hy))) <= tol {
			return h
		}
	}
	return HandleNone
}

func insideRect(r ui.Rect, px, py float32) bool {
	return px >= r.X && px <= r.X+r.W && py >= r.Y && py <= r.Y+r.H
}

// onSelectionEdge 判断点是否落在选区四条边的抓取带内（含外扩半宽）。
func onSelectionEdge(r ui.Rect, px, py, grab float32) bool {
	half := grab / 2
	outer := ui.Rect{X: r.X - half, Y: r.Y - half, W: r.W + grab, H: r.H + grab}
	if !insideRect(outer, px, py) {
		return false
	}
	return (px-r.X) <= half || (r.X+r.W-px) <= half || (py-r.Y) <= half || (r.Y+r.H-py) <= half
}

func rectFromTwo(x0, y0, x1, y1 float32) ui.Rect {
	minX, maxX := min(x0, x1), max(x0, x1)
	minY, maxY := min(y0, y1), max(y0, y1)
	return ui.Rect{X: minX, Y: minY, W: maxX - minX, H: maxY - minY}
}

// clampRectToViewport 将选区裁回 [0, vpW] × [0, vpH]。
func clampRectToViewport(r ui.Rect, vpW, vpH float32) ui.Rect {
	x0 := min(vpW, max(float32(0), r.X))
	y0 := min(vpH, max(float32(0), r.Y))
	x1 := min(vpW, max(float32(0), r.X+r.W))
	y1 := min(vpH, max(float32(0), r.Y+r.H))
	return ui.Rect{X: x0, Y: y0, W: max(float32(0), x1-x0), H: max(float32(0), y1-y0)}
}

// moveSelectionRect 按位移 (dx, dy) 平移选区并夹紧在视口内，保持选区宽高不变。
func moveSelectionRect(orig ui.Rect, dx, dy, vpW, vpH float32) ui.Rect {
	maxX := max(float32(0), vpW-orig.W)
	maxY := max(float32(0), vpH-orig.H)
	return ui.Rect{
		X: min(maxX, max(float32(0), orig.X+dx)),
		Y: min(maxY, max(float32(0), orig.Y+dy)),
		W: orig.W,
		H: orig.H,
	}
}

// resizeSelectionRect 按手柄拖拽更新对应边并规范化（拖过对边自动翻转，永不产生负宽高）。
func resizeSelectionRect(orig ui.Rect, h SelHandle, px, py float32) ui.Rect {
	x0, y0 := orig.X, orig.Y
	x1, y1 := orig.X+orig.W, orig.Y+orig.H
	switch h {
	case HandleNW:
		x0, y0 = px, py
	case HandleNE:
		x1, y0 = px, py
	case HandleSE:
		x1, y1 = px, py
	case HandleSW:
		x0, y1 = px, py
	case HandleN:
		y0 = py
	case HandleS:
		y1 = py
	case HandleW:
		x0 = px
	case HandleE:
		x1 = px
	}
	return rectFromTwo(x0, y0, x1, y1)
}

// ToolbarPos 描述浮动标注工具条的计算坐标与属性气泡展开方向。
type ToolbarPos struct {
	X          float32
	Y          float32
	BubbleSide eng.BubbleSide
}

// computeToolbarPosition 对齐旧版 screenshot-geometry.ts 的 toolbarPosition：
// 水平右对齐选区右侧并钳制在屏幕 12px 留白内；垂直按「选区下方 → 选区上方 → 选区内部底边」优先摆放，
// 始终预留属性气泡高度（确保切工具不跳动），气泡朝背离选区的方向展开。
func computeToolbarPosition(sel ui.Rect, barW, barH, bubbleH, vpW, vpH float32) ToolbarPos {
	maxX := max(screenMarginPx, vpW-barW-screenMarginPx)
	x := min(max(screenMarginPx, sel.X+sel.W-barW), maxX)

	extra := float32(0)
	if bubbleH > 0 {
		extra = toolbarGapPx + bubbleH
	}
	stack := barH + extra

	// 1. 优先放选区下方，气泡向下开（背离选区）。
	below := sel.Y + sel.H + toolbarGapPx
	if below+stack <= vpH-screenMarginPx {
		return ToolbarPos{X: x, Y: below, BubbleSide: eng.BubbleBelow}
	}

	// 2. 下方放不下整摞，翻到选区上方，气泡向上开（背离选区）。
	above := sel.Y - barH - toolbarGapPx
	if above-extra >= screenMarginPx {
		return ToolbarPos{X: x, Y: above, BubbleSide: eng.BubbleAbove}
	}

	// 3. 上下都放不下（如整屏选区），贴底叠放于选区内部，气泡向上开。
	overY := max(screenMarginPx, vpH-barH-screenMarginPx)
	return ToolbarPos{X: x, Y: overY, BubbleSide: eng.BubbleAbove}
}

// clampToolbarPos 将手动拖动后的工具条坐标钳制在屏幕内，顶边为属性气泡留出空间。
func clampToolbarPos(x, y, barW, barH, bubbleH, vpW, vpH float32) (float32, float32) {
	maxX := max(screenMarginPx, vpW-barW-screenMarginPx)
	minY := max(screenMarginPx, bubbleH)
	maxY := max(minY, vpH-barH-screenMarginPx)
	return min(max(screenMarginPx, x), maxX), min(max(minY, y), maxY)
}

// toolbarPlacementState 管理工具条围绕选区自动摆放与用户手动拖离后的解绑状态。
type toolbarPlacementState struct {
	manual   bool
	manualX  float32
	manualY  float32
	dragging bool
	origX    float32
	origY    float32
	accumX   float32
	accumY   float32
	lastPos  ToolbarPos
}

func (s *toolbarPlacementState) reset() {
	*s = toolbarPlacementState{}
}

func (s *toolbarPlacementState) resolve(sel ui.Rect, barW, barH, bubbleH, vpW, vpH float32) ToolbarPos {
	if s.manual {
		cx, cy := clampToolbarPos(s.manualX, s.manualY, barW, barH, bubbleH, vpW, vpH)
		side := eng.BubbleBelow
		if cy >= bubbleH {
			side = eng.BubbleAbove
		}
		s.lastPos = ToolbarPos{X: cx, Y: cy, BubbleSide: side}
		return s.lastPos
	}
	s.lastPos = computeToolbarPosition(sel, barW, barH, bubbleH, vpW, vpH)
	return s.lastPos
}

func (s *toolbarPlacementState) handleDrag(dx, dy float32, held, canceled bool, barW, barH, bubbleH, vpW, vpH float32) {
	if canceled {
		if s.dragging {
			s.manualX, s.manualY = s.origX, s.origY
		}
		s.dragging = false
		s.accumX, s.accumY = 0, 0
		return
	}
	if held {
		if !s.dragging {
			s.dragging = true
			s.origX, s.origY = s.lastPos.X, s.lastPos.Y
			s.accumX, s.accumY = 0, 0
		} else {
			s.accumX += dx
			s.accumY += dy
			if math.Hypot(float64(s.accumX), float64(s.accumY)) >= 2 {
				s.manual = true
				s.manualX, s.manualY = clampToolbarPos(s.origX+s.accumX, s.origY+s.accumY, barW, barH, bubbleH, vpW, vpH)
			}
		}
		return
	}
	if s.dragging {
		s.dragging = false
		s.accumX, s.accumY = 0, 0
	}
}
