// canvas.go 实现原图像素标注画布控件：支持独立视口与全屏选区开窗两种模式、
// 多行文字就地编辑与 MyGo 1.0 Retained + Signals 指针/键盘接线。
package annotate

import (
	"fmt"
	"image"
	"image/color"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

// CanvasOptions 配置画布的可选扩展能力（供全屏原地选区浮层与看图器共用）。
type CanvasOptions struct {
	SrcImg       *image.NRGBA           // 原图像素，用于实时马赛克笔刷所见即所得预览
	Viewport     *ViewportMapping       // 非空时使用外部全屏坐标映射（不自动居中 Contain）
	ViewportFunc func() ViewportMapping // 非空时动态提供外部坐标映射（优先于 Viewport）
	HideBackdrop bool                   // 为 true 时不重复绘制 srcBmp（由外部浮层绘制）
	ShowMosaic   bool                   // 为 true 且当前为马赛克工具时绘制圆形笔刷落点圈
}

type mosaicCacheKey struct {
	block  int
	gx, gy int
}

// CanvasState 保存标注画布的瞬态交互状态、行内文本信号与马赛克预览缓存（由调用方跨帧持有）。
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
	TextEl           ui.Element

	textDraftSig           *ui.Signal[string]
	textFocusSig           *ui.Signal[bool]
	uiRev                  *ui.Signal[uint64]
	hoverRev               *ui.Signal[uint64]
	lastPtrX               float32
	lastPtrY               float32
	textFocusedBeforePress bool

	mosaicCacheSrc *image.NRGBA
	mosaicCache    map[mosaicCacheKey]color.NRGBA
}

type dragMode int

const (
	dragNone dragMode = iota
	dragCreate
	dragEdit
)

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

func resolveCanvasMapping(box ui.Rect, doc *Document, opts CanvasOptions) ViewportMapping {
	if opts.ViewportFunc != nil {
		return opts.ViewportFunc()
	}
	if opts.Viewport != nil {
		return *opts.Viewport
	}
	return ComputeViewportMapping(box, doc.Width, doc.Height)
}

// BuildCanvas 渲染可交互的标注画布（默认 Contain 居中适配模式）。
func BuildCanvas(key string, srcBmp *ui.Bitmap, doc *Document, st *CanvasState, textPlaceholder string) ui.Element {
	return BuildCanvasWithOptions(key, srcBmp, doc, st, textPlaceholder, CanvasOptions{ShowMosaic: true})
}

// BuildCanvasWithOptions 渲染可交互标注画布，支持原地截屏开窗映射与实时马赛克像素源。
func BuildCanvasWithOptions(key string, srcBmp *ui.Bitmap, doc *Document, st *CanvasState, textPlaceholder string, opts CanvasOptions) ui.Element {
	if doc == nil || st == nil {
		return ui.Element{}
	}
	doc.ensureRev()
	st.ensureSignals()
	st.SyncTextSelection(doc)

	var canvas ui.Element
	var canvasSize ui.Reader[ui.Size]
	canvas = ui.Box().Key(key).Ref(&canvas)
	canvasSize = canvas.Size()
	canvas.Style(
		s.Grow(1), s.MinWidth(0), s.MinHeight(0),
		s.Width(s.Fill), s.Height(s.Fill), s.Overflow(s.Clip),
		s.Cursor(func() s.CursorShape {
			_ = doc.Rev()
			_ = st.rev()
			_ = st.hoverRev.Get()
			sz := canvasSize.Get()
			m := resolveCanvasMapping(ui.Rect{W: sz.Width, H: sz.Height}, doc, opts)
			return resolveCanvasCursor(doc, st, max(8.0, 9.0/max(0.1, m.Scale)))
		}),
	)

	canvas.ObserveInput(func(ev ui.InputEvent) {
		if ev.Kind == ui.InputPointerDown && ev.Button == 0 {
			st.textFocusedBeforePress = st.TextFocused()
		}
	})
	canvas.OnHover(func(in bool) {
		if !in && st.HasHover {
			st.HasHover = false
			st.bumpHover()
			if opts.ShowMosaic && doc.ActiveTool == ToolMosaic {
				canvas.Repaint()
			}
		}
	})
	canvas.OnPointerMove(func(x, y float32) {
		bounds := canvas.Bounds()
		m := resolveCanvasMapping(bounds, doc, opts)
		if m.Scale > 0 {
			st.HoverPt = m.ScreenToImage(bounds.X+x, bounds.Y+y, doc.Width, doc.Height)
			st.HasHover = true
		} else {
			st.HasHover = false
		}
		st.bumpHover()
		if opts.ShowMosaic && doc.ActiveTool == ToolMosaic && !st.Dragging {
			canvas.Repaint()
		}
	})
	canvas.OnPointer(func(ev ui.PointerEvent) {
		bounds := canvas.Bounds()
		m := resolveCanvasMapping(bounds, doc, opts)
		hitRadius := max(8.0, 9.0/max(0.1, m.Scale))
		switch ev.Kind {
		case ui.PointerPress:
			if ev.Button != 0 {
				return
			}
			st.lastPtrX, st.lastPtrY = ev.X, ev.Y
			imgPt := m.ScreenToImage(bounds.X+ev.X, bounds.Y+ev.Y, doc.Width, doc.Height)
			st.HoverPt, st.HasHover = imgPt, true
			textWasFocused := st.textFocusedBeforePress
			st.textFocusedBeforePress = false
			st.beginDrag(doc, imgPt, hitRadius, textWasFocused)
			if textWasFocused {
				st.BlurText()
			}
			st.bump()
			canvas.Repaint()
		case ui.PointerMove:
			if !st.Dragging {
				return
			}
			dx, dy := ev.X-st.lastPtrX, ev.Y-st.lastPtrY
			st.lastPtrX, st.lastPtrY = ev.X, ev.Y
			st.HoverPt = m.ScreenToImage(bounds.X+ev.X, bounds.Y+ev.Y, doc.Width, doc.Height)
			st.HasHover = true
			st.updateDrag(doc, dx, dy, m.Scale, ev.Mods&ui.Shift != 0)
			canvas.Repaint()
		case ui.PointerRelease:
			if !st.Dragging {
				return
			}
			st.finishDrag(doc, hitRadius)
			st.bump()
			canvas.Repaint()
		case ui.PointerCancel:
			st.CancelDrag(doc)
			st.bump()
			canvas.Repaint()
		}
	})

	palReader := theme.Reader()
	useExternalClip := opts.Viewport != nil || opts.ViewportFunc != nil
	canvas.Draw(func(painter *ui.Painter, r ui.Rect) {
		curPal := palReader.Peek()
		m := ui.Untrack(func() ViewportMapping {
			return resolveCanvasMapping(r, doc, opts)
		})
		if !opts.HideBackdrop && srcBmp != nil && m.ImgRect.W > 0 && m.ImgRect.H > 0 {
			painter.Image(srcBmp, m.ImgRect, ui.Contain)
		}
		clipR := m.ImgRect
		if useExternalClip {
			clipR = r
		}
		textFocused := st.TextFocused()
		painter.Clip(clipR, 0, func() {
			stepSeq := 0
			for _, it := range doc.Items {
				if it.Kind == ToolStep {
					stepSeq++
					it.StepNumber = stepSeq
				}
				editingThis := it.Kind == ToolText && it.ID == st.EditingTextID && textFocused
				paintPreviewItem(painter, m, it, it.ID == doc.SelectedID, editingThis, opts.SrcImg, st, curPal)
			}
			if st.Draft != nil {
				dIt := *st.Draft
				if dIt.Kind == ToolStep {
					dIt.StepNumber = doc.NextStep
				}
				paintPreviewItem(painter, m, dIt, false, false, opts.SrcImg, st, curPal)
			}
			if opts.ShowMosaic && doc.ActiveTool == ToolMosaic && st.HasHover && !st.Dragging {
				paintMosaicCursor(painter, m, st.HoverPt, doc.MosaicBrush)
			}
		})
	})
	theme.RepaintOn(canvas, palReader)

	ui.Effect(func() {
		_ = doc.Rev()
		_ = st.rev()
		_ = st.textFocusSig.Get()
		_ = canvasSize.Get()
		if opts.ViewportFunc != nil {
			_ = opts.ViewportFunc()
		}
		canvas.Repaint()
	})
	type canvasWatchKey struct {
		docRev uint64
		stRev  uint64
	}
	ui.Watch(func() canvasWatchKey {
		return canvasWatchKey{docRev: doc.Rev(), stRev: st.rev()}
	}, func(_, _ canvasWatchKey) {
		sel := st.SyncTextSelection(doc)
		if sel != nil && st.PendingTextFocus {
			st.PendingTextFocus = false
			st.textFocusSig.Set(true)
		}
	})

	renderInlineTextEditor(canvas, canvasSize, key, doc, st, textPlaceholder, opts)
	return canvas
}

func renderInlineTextEditor(canvas ui.Element, canvasSize ui.Reader[ui.Size], key string, doc *Document, st *CanvasState, placeholder string, opts CanvasOptions) {
	selTextID := ui.NewMemo(func() int {
		_ = doc.Rev()
		_ = st.rev()
		sel := doc.FindItem(doc.SelectedID)
		if sel == nil || sel.Kind != ToolText {
			return 0
		}
		return sel.ID
	})

	canvas.Children(func() {
		ui.DynamicOn(selTextID.Get, func(id int) {
			if id == 0 {
				return
			}
			commit := func() {
				st.FlushText(doc)
				st.BlurText()
			}
			ta := ui.TextAreaBase(st.textDraftSig).Placeholder(placeholder)
			el := ta.Key(fmt.Sprintf("%s-txt-%d", key, id)).
				Ref(&st.TextEl).
				FocusBind(st.textFocusSig, true).
				Style(
					s.Position(s.Absolute),
					s.BorderWidth(1),
					s.BorderColor(s.RGBA(56, 189, 248, 0.75)),
					s.PlaceholderColor(s.RGBA(255, 255, 255, 0.45)),
					s.LineHeight(1.35),
					s.Dynamic(func() s.Attr {
						_ = doc.Rev()
						draft := st.textDraftSig.Get()
						_ = canvasSize.Get()
						sel := doc.FindItem(id)
						if sel == nil || sel.Kind != ToolText {
							return s.Attr{}
						}
						bounds := canvas.Bounds()
						m := resolveCanvasMapping(bounds, doc, opts)
						if m.ImgRect.W <= 0 {
							return s.Attr{}
						}
						sx, sy := m.ImageToScreen(sel.Start)
						fs := max(float32(11), float32(sel.FontSize*m.Scale))
						pad := max(float32(4), float32(sel.TextPadding()*m.Scale))
						boxW := max(float32(120), float32(sel.TextWidth*m.Scale))
						lines := wrapTextLines(draft, sel.FontSize, max(24.0, sel.TextWidth-sel.TextPadding()*2))
						lh := max(float32(16), fs*1.35)
						boxH := max(float32(34), float32(max(1, len(lines)))*lh+pad*2)
						bgCol := s.RGBA(20, 20, 24, 0.72)
						if sel.TextBg.A > 0 {
							bgCol = toUIColor(sel.TextBg)
						}
						return s.Of(
							s.Left(max(float32(4), sx-bounds.X)),
							s.Top(max(float32(4), sy-bounds.Y)),
							s.Width(boxW), s.Height(boxH),
							s.Padding(pad, pad), s.Radius(max(float32(4), fs*0.2)),
							s.Background(bgCol), s.TextColor(toUIColor(sel.Color)), s.FontSize(fs),
						)
					}),
				).
				OnChange(func() {
					st.TextDraft = st.textDraftSig.Peek()
					if sel := doc.FindItem(id); sel != nil {
						st.ApplyTextDraftChange(doc, sel)
					}
				}).
				OnShortcut(ui.Cmd, ui.KeyEnter, commit).
				OnShortcut(ui.Ctrl, ui.KeyEnter, commit)
			_ = el
			ui.OnCleanup(func() {
				st.TextEl = ui.Element{}
			})
		})
	})
}
