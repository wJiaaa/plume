// canvas.go 实现原图像素标注画布控件：支持独立视口与全屏选区开窗两种模式、
// 多行文字就地编辑与 MyGo 严格拖拽接线。
package annotate

import (
	"fmt"
	"image"
	"image/color"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

// CanvasOptions 配置画布的可选扩展能力（供全屏原地选区浮层与看图器共用）。
type CanvasOptions struct {
	SrcImg       *image.NRGBA     // 原图像素，用于实时马赛克笔刷所见即所得预览
	Viewport     *ViewportMapping // 非空时使用外部全屏坐标映射（不自动居中 Contain）
	HideBackdrop bool             // 为 true 时不重复绘制 srcBmp（由外部浮层绘制）
	ShowMosaic   bool             // 为 true 且当前为马赛克工具时绘制圆形笔刷落点圈
}

type mosaicCacheKey struct {
	block  int
	gx, gy int
}

// CanvasState 保存标注画布的瞬态交互状态与马赛克预览缓存（由调用方跨帧持有）。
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
	DragMoved      bool
	WasSelectedID  int
	TapCandidateID int
	Draft          *Item

	HoverPt  Point
	HasHover bool

	EditingTextID    int
	TextDraft        string
	TextSynced       string
	TextUndoPushed   bool
	PendingTextFocus bool
	TextHandle       ui.Handle

	mosaicCacheSrc *image.NRGBA
	mosaicCache    map[mosaicCacheKey]color.NRGBA
}

type dragMode int

const (
	dragNone dragMode = iota
	dragCreate
	dragEdit
)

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
		s.PendingTextFocus = false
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

// FlushText 提交当前编辑中的文字项（空白文字自动删除），用于导出前或按 Esc/⌘Enter 提交。
func (s *CanvasState) FlushText(doc *Document) bool {
	if s == nil || doc == nil || s.EditingTextID == 0 {
		return false
	}
	sel := doc.FindItem(s.EditingTextID)
	if sel == nil || sel.Kind != ToolText {
		s.EditingTextID = 0
		s.TextSynced = ""
		s.TextUndoPushed = false
		return false
	}
	s.ApplyTextDraftChange(doc, sel)
	if strings.TrimSpace(sel.Text) == "" {
		doc.DeleteItem(sel.ID)
	}
	s.TextUndoPushed = false
	return true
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

// ScreenToImage 将画布坐标转换为原图像素坐标并钳制在原图边界内。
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

// BuildCanvas 渲染可交互的标注画布（默认 Contain 居中适配模式）。
func BuildCanvas(c *ui.Context, key string, srcBmp *ui.Bitmap, doc *Document, st *CanvasState, p theme.Palette, textPlaceholder string) {
	BuildCanvasWithOptions(c, key, srcBmp, doc, st, p, textPlaceholder, CanvasOptions{ShowMosaic: true})
}

// BuildCanvasWithOptions 渲染可交互标注画布，支持原地截屏开窗映射与实时马赛克像素源。
func BuildCanvasWithOptions(c *ui.Context, key string, srcBmp *ui.Bitmap, doc *Document, st *CanvasState, p theme.Palette, textPlaceholder string, opts CanvasOptions) {
	if doc == nil || st == nil {
		return
	}
	canvas := ui.Box(c.Key(key)).Grow(1).MinWidth(0).MinHeight(0).Fill().Clip()
	bounds := canvas.Bounds()
	mapping := ComputeViewportMapping(bounds, doc.Width, doc.Height)
	if opts.Viewport != nil {
		mapping = *opts.Viewport
	}

	px, py, over := canvas.PointerPosition()
	if over && mapping.Scale > 0 {
		st.HoverPt = mapping.ScreenToImage(bounds.X+px, bounds.Y+py, doc.Width, doc.Height)
		st.HasHover = true
	} else {
		st.HasHover = false
	}

	hitRadius := max(8.0, 9.0/max(0.1, mapping.Scale))
	canvas.Cursor(resolveCanvasCursor(doc, st, hitRadius))

	shiftHeld := c.Modifiers()&ui.Shift != 0
	textWasFocused := st.EditingTextID != 0 && st.TextHandle.Focused(c)

	dx, dy, held := canvas.Dragged()
	if canvas.PressCanceled() {
		st.CancelDrag(doc)
	} else if held {
		imgPt := mapping.ScreenToImage(bounds.X+px, bounds.Y+py, doc.Width, doc.Height)
		if !st.Dragging {
			st.beginDrag(doc, imgPt, hitRadius, textWasFocused)
		} else {
			st.updateDrag(doc, dx, dy, mapping.Scale, shiftHeld)
		}
	} else if st.Dragging {
		st.finishDrag(doc, hitRadius)
	}

	canvas.Draw(func(painter *ui.Painter, r ui.Rect) {
		m := ComputeViewportMapping(r, doc.Width, doc.Height)
		if opts.Viewport != nil {
			m = *opts.Viewport
		}
		if !opts.HideBackdrop && srcBmp != nil && m.ImgRect.W > 0 && m.ImgRect.H > 0 {
			painter.Image(srcBmp, m.ImgRect, ui.Contain)
		}
		clipR := m.ImgRect
		if opts.Viewport != nil {
			clipR = r
		}
		painter.Clip(clipR, 0, func() {
			stepSeq := 0
			for _, it := range doc.Items {
				if it.Kind == ToolStep {
					stepSeq++
					it.StepNumber = stepSeq
				}
				editingThis := it.Kind == ToolText && it.ID == st.EditingTextID && st.TextHandle.Focused(c)
				paintPreviewItem(painter, m, it, it.ID == doc.SelectedID, editingThis, opts.SrcImg, st, p)
			}
			if st.Draft != nil {
				dIt := *st.Draft
				if dIt.Kind == ToolStep {
					dIt.StepNumber = doc.NextStep
				}
				paintPreviewItem(painter, m, dIt, false, false, opts.SrcImg, st, p)
			}
			if opts.ShowMosaic && doc.ActiveTool == ToolMosaic && st.HasHover && !st.Dragging {
				paintMosaicCursor(painter, m, st.HoverPt, doc.MosaicBrush)
			}
		})
	})

	renderInlineTextEditor(c, canvas, key, bounds, mapping, doc, st, textPlaceholder)
}

func renderInlineTextEditor(c *ui.Context, canvas ui.Element, key string, bounds ui.Rect, mapping ViewportMapping, doc *Document, st *CanvasState, placeholder string) {
	sel := st.SyncTextSelection(doc)
	if sel == nil || mapping.ImgRect.W <= 0 {
		return
	}
	sx, sy := mapping.ImageToScreen(sel.Start)
	fs := max(float32(11), float32(sel.FontSize*mapping.Scale))
	pad := max(float32(4), float32(sel.TextPadding()*mapping.Scale))
	boxW := max(float32(120), float32(sel.TextWidth*mapping.Scale))
	lines := wrapTextLines(st.TextDraft, sel.FontSize, max(24.0, sel.TextWidth-sel.TextPadding()*2))
	lh := max(float32(16), fs*1.35)
	boxH := max(float32(34), float32(max(1, len(lines)))*lh+pad*2)

	bgCol := ui.RGBA(20, 20, 24, 0.72)
	if sel.TextBg.A > 0 {
		bgCol = toUIColor(sel.TextBg)
	}

	canvas.Children(func() {
		localX := max(float32(4), sx-bounds.X)
		localY := max(float32(4), sy-bounds.Y)
		inp := ui.TextAreaBase(c.Key(fmt.Sprintf("%s-txt-%d", key, sel.ID)), &st.TextDraft).
			Absolute().Left(localX).Top(localY).Width(boxW).Height(boxH).
			Padding(pad, pad).Radius(max(float32(4), fs*0.2)).
			Background(bgCol).Border(1, ui.RGBA(56, 189, 248, 0.75)).
			TextColor(toUIColor(sel.Color)).PlaceholderColor(ui.RGBA(255, 255, 255, 0.45)).
			FontSize(fs).LineHeight(1.35).Placeholder(placeholder).Bind(&st.TextHandle)
		if inp.Shortcut(ui.Cmd, ui.KeyEnter) || inp.Shortcut(ui.Ctrl, ui.KeyEnter) {
			st.FlushText(doc)
			st.TextHandle.CancelFocus(c)
		}
		if inp.Changed() {
			st.ApplyTextDraftChange(doc, sel)
		}
		if st.PendingTextFocus {
			st.PendingTextFocus = false
			st.TextHandle.Focus(c)
		}
	})
}
