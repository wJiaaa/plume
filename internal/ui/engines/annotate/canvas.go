// canvas.go 实现原图像素标注画布控件：实时矢量叠加绘制、手柄交互与 MyGo 严格拖拽清态。
package annotate

import (
	"fmt"
	"image/color"
	"math"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

// CanvasState 保存标注画布的瞬态拖拽交互状态（由调用方跨帧持久化持有）。
type CanvasState struct {
	Dragging       bool
	DragMode       dragMode
	DragItemID     int
	DragHandle     HandleKind
	DragOrig       Item
	DragStartPt    Point
	DragAccumX     float32
	DragAccumY     float32
	DragUndoPushed bool
	Draft          *Item

	EditingTextID  int
	TextDraft      string
	TextSynced     string
	TextUndoPushed bool
	TextHandle     ui.Handle
}

type dragMode int

const (
	dragNone dragMode = iota
	dragCreate
	dragEdit
)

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

// SyncTextSelection 将画布文本草稿与当前选中的 ToolText 项保持双向同步（Undo 后自动刷新 TextDraft）。
func (s *CanvasState) SyncTextSelection(doc *Document) *Item {
	if s == nil || doc == nil {
		return nil
	}
	sel := doc.FindItem(doc.SelectedID)
	if sel == nil || sel.Kind != ToolText {
		s.EditingTextID = 0
		s.TextSynced = ""
		s.TextUndoPushed = false
		return nil
	}
	if s.EditingTextID != sel.ID || sel.Text != s.TextSynced {
		s.EditingTextID = sel.ID
		s.TextDraft = sel.Text
		s.TextSynced = sel.Text
		s.TextUndoPushed = false
	}
	return sel
}

// ApplyTextDraftChange 将用户输入的文本变化压入撤销栈（每次编辑会话首次变更入栈）并写入模型。
func (s *CanvasState) ApplyTextDraftChange(doc *Document, sel *Item) {
	if s == nil || doc == nil || sel == nil || s.TextDraft == sel.Text {
		return
	}
	if !s.TextUndoPushed {
		doc.PushUndo()
		s.TextUndoPushed = true
	}
	sel.Text = s.TextDraft
	s.TextSynced = s.TextDraft
}

// ViewportMapping 描述原图像素与屏幕画布矩形的等比映射关系。
type ViewportMapping struct {
	ImgRect ui.Rect // 原图在画布坐标系内的实际渲染区域
	Scale   float64 // 屏幕像素 / 原图像素
}

// ComputeViewportMapping 计算原图 (imgW, imgH) 在画布矩形 box 内按 Contain 居中显示后的映射。
func ComputeViewportMapping(box ui.Rect, imgW, imgH int) ViewportMapping {
	if box.W <= 0 || box.H <= 0 || imgW <= 0 || imgH <= 0 {
		return ViewportMapping{Scale: 1}
	}
	sx := float64(box.W) / float64(imgW)
	sy := float64(box.H) / float64(imgH)
	sc := min(sx, sy)
	if sc <= 0 {
		sc = 1
	}
	dw := float32(float64(imgW) * sc)
	dh := float32(float64(imgH) * sc)
	return ViewportMapping{
		ImgRect: ui.Rect{
			X: box.X + (box.W-dw)/2,
			Y: box.Y + (box.H-dh)/2,
			W: dw,
			H: dh,
		},
		Scale: sc,
	}
}

// ScreenToImage 将画布局部/全局坐标转换为原图像素坐标并钳制在原图边界内。
func (m ViewportMapping) ScreenToImage(sx, sy float32, imgW, imgH int) Point {
	if m.Scale <= 0 {
		return Point{}
	}
	ix := float64(sx-m.ImgRect.X) / m.Scale
	iy := float64(sy-m.ImgRect.Y) / m.Scale
	return Point{
		X: min(float64(imgW), max(0, ix)),
		Y: min(float64(imgH), max(0, iy)),
	}
}

// ImageToScreen 将原图像素坐标转换为画布绘制坐标。
func (m ViewportMapping) ImageToScreen(pt Point) (float32, float32) {
	return m.ImgRect.X + float32(pt.X*m.Scale), m.ImgRect.Y + float32(pt.Y*m.Scale)
}

// BuildCanvas 渲染可交互的标注画布（包含原图、实时标注叠加层、选中手柄与文字行内编辑框）。
func BuildCanvas(c *ui.Context, key string, srcBmp *ui.Bitmap, doc *Document, st *CanvasState, p theme.Palette, textPlaceholder string) {
	if doc == nil || st == nil {
		return
	}
	canvas := ui.Box(c.Key(key)).Grow(1).MinWidth(0).MinHeight(0).Fill().Clip().Cursor(ui.CursorCrosshair)
	bounds := canvas.Bounds()
	mapping := ComputeViewportMapping(bounds, doc.Width, doc.Height)

	// MyGo 拖拽契约：必须累计位移、结合 PointerPosition 局部坐标映射原图像素，并在 !held 与 PressCanceled 必经清态。
	dx, dy, held := canvas.Dragged()
	if canvas.PressCanceled() {
		st.CancelDrag(doc)
	} else if held {
		px, py, _ := canvas.PointerPosition()
		imgPt := mapping.ScreenToImage(bounds.X+px, bounds.Y+py, doc.Width, doc.Height)
		if !st.Dragging {
			st.Dragging = true
			st.DragAccumX, st.DragAccumY = 0, 0
			st.DragStartPt = imgPt
			st.DragUndoPushed = false
			hitRadius := max(8.0, 10.0/max(0.1, mapping.Scale))
			if id, h := doc.HitTest(imgPt.X, imgPt.Y, hitRadius); id != 0 {
				doc.SelectedID = id
				if found := doc.FindItem(id); found != nil {
					st.DragMode = dragEdit
					st.DragItemID = id
					st.DragHandle = h
					st.DragOrig = found.Clone()
				}
			} else {
				st.DragMode = dragCreate
				st.Draft = startDraftItem(doc, imgPt)
			}
		} else {
			st.DragAccumX += dx
			st.DragAccumY += dy
			imgDX := float64(st.DragAccumX) / max(0.05, mapping.Scale)
			imgDY := float64(st.DragAccumY) / max(0.05, mapping.Scale)
			curImgPt := Point{
				X: min(float64(doc.Width), max(0, st.DragStartPt.X+imgDX)),
				Y: min(float64(doc.Height), max(0, st.DragStartPt.Y+imgDY)),
			}
			if st.DragMode == dragEdit {
				if math.Hypot(imgDX, imgDY) >= 0.5 || st.DragUndoPushed {
					if !st.DragUndoPushed {
						doc.PushUndo()
						st.DragUndoPushed = true
					}
					doc.ApplyDrag(st.DragItemID, st.DragHandle, st.DragOrig, imgDX, imgDY)
				}
			} else if st.DragMode == dragCreate && st.Draft != nil {
				updateDraftItem(st.Draft, curImgPt)
			}
		}
	} else if st.Dragging {
		// !held 必经清态收尾路径：提交新建图形或结束手柄拖动。
		if st.DragMode == dragCreate && st.Draft != nil {
			commitDraftItem(doc, st)
		}
		st.ResetDrag()
	}

	canvas.Draw(func(painter *ui.Painter, r ui.Rect) {
		m := ComputeViewportMapping(r, doc.Width, doc.Height)
		if srcBmp != nil && m.ImgRect.W > 0 && m.ImgRect.H > 0 {
			painter.Image(srcBmp, m.ImgRect, ui.Contain)
		}
		painter.Clip(m.ImgRect, 0, func() {
			for _, it := range doc.Items {
				paintPreviewItem(painter, m, it, it.ID == doc.SelectedID, p)
			}
			if st.Draft != nil {
				paintPreviewItem(painter, m, *st.Draft, false, p)
			}
		})
	})

	// 选中文本项时在图片坐标旁挂载轻量输入框，输入压入撤销栈并支持 Undo 后自动同步 TextDraft。
	if sel := st.SyncTextSelection(doc); sel != nil && mapping.ImgRect.W > 0 {
		sx, sy := mapping.ImageToScreen(sel.Start)
		boxW := max(float32(140), float32(sel.TextWidth*mapping.Scale))
		canvas.Children(func() {
			localX := max(float32(8), sx-bounds.X)
			localY := max(float32(8), sy-bounds.Y)
			inp := ui.TextInput(c.Key(fmt.Sprintf("%s-txt-%d", key, sel.ID)), &st.TextDraft).
				Absolute().Left(localX).Top(localY).Width(boxW).Height(30).
				Padding(4, 8).Radius(p.RBtn).Background(p.Float).Border(1, p.Accent).
				TextColor(p.Ink).FontSize(13).Placeholder(textPlaceholder).Bind(&st.TextHandle)
			if inp.Changed() {
				st.ApplyTextDraftChange(doc, sel)
			}
		})
	}
}

func startDraftItem(doc *Document, pt Point) *Item {
	it := &Item{
		Kind:        doc.ActiveTool,
		Color:       doc.Color,
		StrokeWidth: doc.StrokeWidth,
		FontSize:    doc.FontSize,
		MosaicBlock: doc.MosaicBlock,
		Start:       pt,
		End:         pt,
	}
	switch doc.ActiveTool {
	case ToolPen:
		it.Points = []Point{pt}
	case ToolStep:
		it.StepNumber = doc.NextStep
	case ToolText:
		it.Text = ""
		it.TextWidth = max(120, float64(doc.Width)*0.28)
	}
	return it
}

func updateDraftItem(draft *Item, pt Point) {
	if draft == nil {
		return
	}
	switch draft.Kind {
	case ToolPen:
		if n := len(draft.Points); n == 0 || math.Hypot(pt.X-draft.Points[n-1].X, pt.Y-draft.Points[n-1].Y) >= 1.5 {
			draft.Points = append(draft.Points, pt)
		}
	case ToolStep, ToolText:
		draft.Start = pt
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
	case ToolPen:
		if len(draft.Points) > 0 {
			doc.AddItem(*draft)
		}
	default:
		if math.Hypot(draft.End.X-draft.Start.X, draft.End.Y-draft.Start.Y) >= 2 {
			doc.AddItem(*draft)
		}
	}
}

func toUIColor(c color.NRGBA) ui.Color {
	return ui.RGBA(c.R, c.G, c.B, float32(c.A)/255.0)
}

func paintPreviewItem(painter *ui.Painter, m ViewportMapping, it Item, selected bool, p theme.Palette) {
	col := toUIColor(it.Color)
	sw := max(float32(1.5), float32(it.StrokeWidth*m.Scale))
	switch it.Kind {
	case ToolPen:
		if len(it.Points) >= 2 {
			pts := make([][2]float32, len(it.Points))
			for i, pt := range it.Points {
				x, y := m.ImageToScreen(pt)
				pts[i] = [2]float32{x, y}
			}
			painter.StrokePolyline(pts, sw, col)
		}
	case ToolLine:
		x0, y0 := m.ImageToScreen(it.Start)
		x1, y1 := m.ImageToScreen(it.End)
		painter.StrokePolyline([][2]float32{{x0, y0}, {x1, y1}}, sw, col)
	case ToolArrow:
		x0, y0 := m.ImageToScreen(it.Start)
		x1, y1 := m.ImageToScreen(it.End)
		painter.StrokePolyline([][2]float32{{x0, y0}, {x1, y1}}, sw, col)
		dx, dy := float64(x1-x0), float64(y1-y0)
		if dist := math.Hypot(dx, dy); dist > 2 {
			ux, uy := dx/dist, dy/dist
			hl := min(dist*0.45, max(10.0, float64(sw)*3.5))
			hw := hl * 0.45
			lx, ly := x1-float32(ux*hl+uy*hw), y1-float32(uy*hl-ux*hw)
			rx, ry := x1-float32(ux*hl-uy*hw), y1-float32(uy*hl+ux*hw)
			painter.StrokePolyline([][2]float32{{lx, ly}, {x1, y1}, {rx, ry}}, sw, col)
		}
	case ToolRect:
		b := it.Bounds()
		x, y := m.ImageToScreen(Point{X: b.X, Y: b.Y})
		painter.Stroke(ui.Rect{X: x, Y: y, W: float32(b.W * m.Scale), H: float32(b.H * m.Scale)}, col, 0, sw)
	case ToolEllipse:
		b := it.Bounds()
		x, y := m.ImageToScreen(Point{X: b.X, Y: b.Y})
		w, h := float32(b.W*m.Scale), float32(b.H*m.Scale)
		painter.Stroke(ui.Rect{X: x, Y: y, W: w, H: h}, col, min(w, h)/2, sw)
	case ToolStep:
		cx, cy := m.ImageToScreen(it.Start)
		r := max(float32(9), float32(it.FontSize*0.75*m.Scale))
		painter.Fill(ui.Rect{X: cx - r, Y: cy - r, W: r * 2, H: r * 2}, col, r)
		painter.Stroke(ui.Rect{X: cx - r, Y: cy - r, W: r * 2, H: r * 2}, ui.RGB(255, 255, 255), r, 1.5)
		lbl := strconv.Itoa(max(1, it.StepNumber))
		fs := max(float32(10), r*1.15)
		tw := float32(len(lbl)) * fs * 0.56
		painter.Text(cx-tw/2, cy-fs*0.62, lbl, fs, ui.RGB(255, 255, 255))
	case ToolMosaic:
		b := it.Bounds()
		x, y := m.ImageToScreen(Point{X: b.X, Y: b.Y})
		w, h := float32(b.W*m.Scale), float32(b.H*m.Scale)
		painter.Fill(ui.Rect{X: x, Y: y, W: w, H: h}, ui.RGBA(120, 120, 128, 0.35), 2)
		painter.Stroke(ui.Rect{X: x, Y: y, W: w, H: h}, p.Accent, 2, 1.5)
	case ToolText:
		b := it.Bounds()
		x, y := m.ImageToScreen(Point{X: b.X, Y: b.Y})
		w, h := float32(b.W*m.Scale), float32(b.H*m.Scale)
		if selected {
			painter.Stroke(ui.Rect{X: x, Y: y, W: w, H: h}, col.Alpha(0.7), 3, 1)
		} else {
			painter.Stroke(ui.Rect{X: x, Y: y, W: w, H: h}, col.Alpha(0.28), 3, 1)
			if strings.TrimSpace(it.Text) != "" {
				fs := max(float32(10), float32(it.FontSize*m.Scale))
				lh := max(float32(12), fs*1.35)
				for idx, line := range wrapTextLines(it.Text, it.FontSize, max(60.0, it.TextWidth)) {
					painter.Text(x+4, y+float32(idx)*lh+2, line, fs, col)
				}
			}
		}
	}

	if selected {
		for _, h := range it.Handles() {
			hx, hy := m.ImageToScreen(h.Pos)
			hr := ui.Rect{X: hx - 5, Y: hy - 5, W: 10, H: 10}
			painter.Fill(hr, ui.RGB(255, 255, 255), 5)
			painter.Stroke(hr, p.Accent, 5, 2)
		}
	}
}
