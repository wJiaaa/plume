// capture_annotate.go 实现全屏采集覆盖窗的原地选区标注阶段：
// 选区开窗标注画布、双线边框、4 条边带移动、8 手柄拉伸、深色玻璃浮动工具条与无损 PNG 合成导出。
package screenhost

import (
	"image"
	"math"
	"os"

	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/infra/platform/screencap"
	eng "plume/internal/ui/engines/annotate"
	"plume/internal/ui/tokens/theme"
)

func (s *Service) buildAnnotatePhase(c *ui.Context, root ui.Element, pal theme.Palette, m locales.Messages, sess *captureSession) {
	if sess.doc == nil {
		enterAnnotatePhase(sess)
	}
	bounds := root.Bounds()
	imgB := sess.res.Image.Bounds()
	selR := imgRectToOverlay(sess.selection, imgB, bounds)
	if selR.W < 1 || selR.H < 1 {
		selR = ui.Rect{X: 10, Y: 10, W: max(float32(100), bounds.W-20), H: max(float32(80), bounds.H-20)}
	}

	if sess.toolbar.dragging {
		root.Cursor(ui.CursorGrabbing)
	} else {
		root.Cursor(ui.CursorNotAllowed)
	}

	root.Draw(func(painter *ui.Painter, r ui.Rect) {
		if sess.fullBmp != nil {
			painter.ImageRegion(sess.fullBmp, ui.Rect{}, r, ui.ImageOptions{})
		}
		curSel := imgRectToOverlay(sess.selection, imgB, r)
		drawCutoutDim(painter, r, curSel, ui.RGBA(0, 0, 0, 0.30))
	})

	estBarW := eng.EstimateToolbarWidth(sess.doc.SelectedID != 0, true, sess.allowPin, sess.allowSave, true)
	tbPos := sess.toolbar.resolve(selR, estBarW, eng.ToolbarHeightPx, eng.BubbleReservePx, max(float32(320), bounds.W), max(float32(240), bounds.H))
	fullMap := eng.ViewportMapping{
		ImgRect: bounds,
		Scale:   float64(max(float32(1), bounds.W)) / max(1.0, float64(imgB.Dx())),
	}

	var onPin, onDownload func()
	if sess.allowPin {
		onPin = func() { s.completeCaptureAction(sess, "pin") }
	}
	if sess.allowSave {
		onDownload = func() { s.completeCaptureAction(sess, "save") }
	}

	root.Children(func() {
		ui.Box(c.Key("shot-sel-cutout")).Absolute().Left(selR.X).Top(selR.Y).Width(selR.W).Height(selR.H).Clip().Children(func() {
			eng.BuildCanvasWithOptions(c, "shot-ann-canvas", sess.fullBmp, sess.doc, &sess.canvas, pal, m.AnnotateTextPlaceholder(), eng.CanvasOptions{
				SrcImg:       sess.res.Image,
				Viewport:     &fullMap,
				HideBackdrop: true,
				ShowMosaic:   true,
			})
		})

		ui.Box(c.Key("shot-sel-frame")).Absolute().Left(selR.X).Top(selR.Y).Width(selR.W).Height(selR.H).
			IgnoreInput(true).Draw(func(painter *ui.Painter, r ui.Rect) {
			painter.Stroke(ui.Rect{X: r.X - 1, Y: r.Y - 1, W: r.W + 2, H: r.H + 2}, ui.RGBA(0, 0, 0, 0.35), 0, 1)
			painter.Stroke(r, pal.Accent, 0, 1)
		})

		buildSelectionEdgeAndHandles(c, pal, sess, selR, bounds, imgB)

		ui.Box(c.Key("shot-toolbar-anchor")).Absolute().Left(tbPos.X).Top(tbPos.Y).Cursor(ui.CursorDefault).Children(func() {
			eng.BuildFloatingToolbar(c, "shot-ann-tb", sess.doc, pal, eng.ToolbarConfig{
				Labels:          overlayToolbarLabels(m),
				BubbleSide:      tbPos.BubbleSide,
				ViewportW:       bounds.W,
				BarLeft:         tbPos.X,
				OnPin:           onPin,
				OnDownload:      onDownload,
				OnCancel:        func() { s.closeCaptureWindow(captureOutcome{action: "cancel"}) },
				OnConfirm:       func() { s.completeCaptureAction(sess, "copy") },
				Grabbing:        sess.toolbar.dragging,
				OnSelectMutated: func() { sess.canvas.SyncTextSelection(sess.doc) },
				OnBarDrag: func(dx, dy float32, held, canceled bool) {
					sess.toolbar.handleDrag(dx, dy, held, canceled, estBarW, eng.ToolbarHeightPx, eng.BubbleReservePx, bounds.W, bounds.H)
				},
			})
		})
	})
}

func buildSelectionEdgeAndHandles(c *ui.Context, pal theme.Palette, sess *captureSession, selR, bounds ui.Rect, imgB image.Rectangle) {
	half := edgeGrabPx / 2
	edges := [4]struct {
		key string
		r   ui.Rect
	}{
		{"shot-edge-t", ui.Rect{X: selR.X, Y: selR.Y - half, W: selR.W, H: edgeGrabPx}},
		{"shot-edge-b", ui.Rect{X: selR.X, Y: selR.Y + selR.H - half, W: selR.W, H: edgeGrabPx}},
		{"shot-edge-l", ui.Rect{X: selR.X - half, Y: selR.Y, W: edgeGrabPx, H: selR.H}},
		{"shot-edge-r", ui.Rect{X: selR.X + selR.W - half, Y: selR.Y, W: edgeGrabPx, H: selR.H}},
	}
	for _, ed := range edges {
		el := ui.Box(c.Key(ed.key)).Absolute().Left(ed.r.X).Top(ed.r.Y).Width(ed.r.W).Height(ed.r.H).Cursor(ui.CursorMove)
		dx, dy, held := el.Dragged()
		applySelMoveDrag(sess, dx, dy, held, el.PressCanceled(), selR, bounds, imgB)
	}

	order := []SelHandle{HandleN, HandleE, HandleS, HandleW, HandleNW, HandleNE, HandleSE, HandleSW}
	for _, h := range order {
		hnd := h
		hx, hy := selHandlePoint(selR, hnd)
		el := ui.Box(c.Key("shot-h-"+string(hnd))).Absolute().Left(hx-5).Top(hy-5).Size(10, 10).
			Radius(5).Background(pal.Accent).Border(2, ui.RGB(255, 255, 255)).
			Shadow(0, 1, 3, 0, ui.RGBA(0, 0, 0, 0.35)).Cursor(selHandleCursor(hnd))
		dx, dy, held := el.Dragged()
		applySelResizeDrag(sess, hnd, dx, dy, held, el.PressCanceled(), selR, bounds, imgB)
	}
}

func applySelMoveDrag(sess *captureSession, dx, dy float32, held, canceled bool, curSel, bounds ui.Rect, imgB image.Rectangle) {
	if canceled && sess.dragKind == selDragMove {
		sess.selection = overlayRectToImg(sess.dragOrig, bounds, imgB)
		sess.dragKind = selDragNone
		sess.dragAccumX, sess.dragAccumY = 0, 0
		return
	}
	if held {
		if sess.dragKind != selDragMove {
			sess.dragKind = selDragMove
			sess.dragOrig = curSel
			sess.dragAccumX, sess.dragAccumY = 0, 0
		} else {
			sess.dragAccumX += dx
			sess.dragAccumY += dy
			moved := moveSelectionRect(sess.dragOrig, sess.dragAccumX, sess.dragAccumY, bounds.W, bounds.H)
			sess.selection = overlayRectToImg(moved, bounds, imgB)
		}
		return
	}
	if sess.dragKind == selDragMove {
		sess.dragKind = selDragNone
		sess.dragAccumX, sess.dragAccumY = 0, 0
	}
}

func applySelResizeDrag(sess *captureSession, h SelHandle, dx, dy float32, held, canceled bool, curSel, bounds ui.Rect, imgB image.Rectangle) {
	if canceled && sess.dragKind == selDragResize && sess.dragHandle == h {
		sess.selection = overlayRectToImg(sess.dragOrig, bounds, imgB)
		sess.dragKind = selDragNone
		sess.dragHandle = HandleNone
		sess.dragAccumX, sess.dragAccumY = 0, 0
		return
	}
	if held {
		if sess.dragKind != selDragResize || sess.dragHandle != h {
			sess.dragKind = selDragResize
			sess.dragHandle = h
			sess.dragOrig = curSel
			sess.dragAccumX, sess.dragAccumY = 0, 0
		} else {
			sess.dragAccumX += dx
			sess.dragAccumY += dy
			hx, hy := selHandlePoint(sess.dragOrig, h)
			resized := clampRectToViewport(resizeSelectionRect(sess.dragOrig, h, hx+sess.dragAccumX, hy+sess.dragAccumY), bounds.W, bounds.H)
			if resized.W >= minSelectionPx && resized.H >= minSelectionPx {
				sess.selection = overlayRectToImg(resized, bounds, imgB)
			}
		}
		return
	}
	if sess.dragKind == selDragResize && sess.dragHandle == h {
		sess.dragKind = selDragNone
		sess.dragHandle = HandleNone
		sess.dragAccumX, sess.dragAccumY = 0, 0
	}
}

func imgRectToOverlay(imgR, imgB image.Rectangle, bounds ui.Rect) ui.Rect {
	if imgR.Empty() || imgB.Empty() || bounds.W <= 0 || bounds.H <= 0 {
		return ui.Rect{}
	}
	sx := bounds.W / max(float32(1), float32(imgB.Dx()))
	sy := bounds.H / max(float32(1), float32(imgB.Dy()))
	return ui.Rect{
		X: bounds.X + float32(imgR.Min.X-imgB.Min.X)*sx,
		Y: bounds.Y + float32(imgR.Min.Y-imgB.Min.Y)*sy,
		W: float32(imgR.Dx()) * sx,
		H: float32(imgR.Dy()) * sy,
	}
}

func overlayRectToImg(r, bounds ui.Rect, imgB image.Rectangle) image.Rectangle {
	if bounds.W <= 0 || bounds.H <= 0 || imgB.Empty() {
		return image.Rectangle{}
	}
	sx := float64(imgB.Dx()) / float64(bounds.W)
	sy := float64(imgB.Dy()) / float64(bounds.H)
	return image.Rect(
		imgB.Min.X+int(math.Round(float64(r.X-bounds.X)*sx)),
		imgB.Min.Y+int(math.Round(float64(r.Y-bounds.Y)*sy)),
		imgB.Min.X+int(math.Round(float64(r.X+r.W-bounds.X)*sx)),
		imgB.Min.Y+int(math.Round(float64(r.Y+r.H-bounds.Y)*sy)),
	).Canon().Intersect(imgB)
}

func pickWindowRectInImage(res *screencap.CaptureResult, imgX, imgY float32) (image.Rectangle, bool) {
	if res == nil || res.Image == nil {
		return image.Rectangle{}, false
	}
	imgB := res.Image.Bounds()
	capB := res.Bounds
	if capB.Empty() {
		capB = imgB
	}
	logPerImgX := float64(capB.Dx()) / max(1.0, float64(imgB.Dx()))
	logPerImgY := float64(capB.Dy()) / max(1.0, float64(imgB.Dy()))
	screenX := capB.Min.X + int(math.Round(float64(imgX)*logPerImgX))
	screenY := capB.Min.Y + int(math.Round(float64(imgY)*logPerImgY))
	winRect, ok := screencap.PickWindowAt(res.Windows, screenX, screenY)
	if !ok {
		return image.Rectangle{}, false
	}
	rel := winRect.Bounds.Sub(capB.Min)
	imgPerLogX := float64(imgB.Dx()) / max(1.0, float64(capB.Dx()))
	imgPerLogY := float64(imgB.Dy()) / max(1.0, float64(capB.Dy()))
	mapped := image.Rect(
		int(math.Round(float64(rel.Min.X)*imgPerLogX)),
		int(math.Round(float64(rel.Min.Y)*imgPerLogY)),
		int(math.Round(float64(rel.Max.X)*imgPerLogX)),
		int(math.Round(float64(rel.Max.Y)*imgPerLogY)),
	).Intersect(imgB)
	if mapped.Empty() {
		return image.Rectangle{}, false
	}
	return mapped, true
}

func enterAnnotatePhase(sess *captureSession) {
	if sess == nil || sess.res == nil || sess.res.Image == nil {
		return
	}
	cropped := screencap.CropImage(sess.res.Image, sess.selection)
	if cropped != nil {
		sess.croppedImg = cropped
		sess.croppedBmp = ui.NewBitmap(cropped)
	}
	imgB := sess.res.Image.Bounds()
	scale := sess.res.Scale
	if scale <= 0 {
		scale = 1.0
	}
	if sess.doc == nil {
		sess.doc = eng.NewDocumentWithUnit(imgB.Dx(), imgB.Dy(), scale)
	}
	sess.canvas.ResetDrag()
	sess.toolbar.reset()
	sess.phase = phaseAnnotate
}

func exportSessionPNG(sess *captureSession) ([]byte, *image.NRGBA, error) {
	if sess == nil || sess.res == nil || sess.res.Image == nil {
		return nil, nil, os.ErrInvalid
	}
	if sess.doc != nil {
		sess.canvas.FlushText(sess.doc)
	}
	crop := sess.selection.Canon().Intersect(sess.res.Image.Bounds())
	if crop.Empty() {
		if sess.croppedImg != nil {
			composed := eng.Composite(sess.croppedImg, sess.doc)
			raw, err := screencap.EncodePNG(composed)
			return raw, composed, err
		}
		return nil, nil, os.ErrInvalid
	}
	if sess.doc != nil && sess.doc.Width == sess.res.Image.Bounds().Dx() && sess.doc.Height == sess.res.Image.Bounds().Dy() {
		return eng.ExportRegionPNG(sess.res.Image, sess.doc, crop)
	}
	cropped := screencap.CropImage(sess.res.Image, crop)
	if cropped == nil {
		return nil, nil, os.ErrInvalid
	}
	composed := eng.Composite(cropped, sess.doc)
	raw, err := screencap.EncodePNG(composed)
	return raw, composed, err
}

func overlayToolbarLabels(m locales.Messages) eng.ToolbarLabels {
	return eng.ToolbarLabels{
		Pen:            m.AnnotateToolPen(),
		Arrow:          m.AnnotateToolArrow(),
		Line:           m.AnnotateToolLine(),
		Rect:           m.AnnotateToolRect(),
		Ellipse:        m.AnnotateToolEllipse(),
		Step:           m.AnnotateToolStep(),
		Text:           m.AnnotateToolText(),
		Mosaic:         m.AnnotateToolMosaic(),
		Undo:           m.AnnotateUndoShortcut(),
		Redo:           m.AnnotateRedo(),
		DeleteSelected: m.AnnotateDeleteSelected(),
		Clear:          m.AnnotateClear(),
		Pin:            m.ShotActionPinTip(),
		Download:       m.ShotActionDownloadTip(),
		Cancel:         m.ShotActionCancel(),
		Confirm:        m.ShotActionDone(),
		Thin:           m.AnnotateThin(),
		Medium:         m.AnnotateMedium(),
		Thick:          m.AnnotateThick(),
		ColorRed:       m.AnnotateColorRed(),
		ColorBlue:      m.AnnotateColorBlue(),
		ColorGreen:     m.AnnotateColorGreen(),
		ColorYellow:    m.AnnotateColorYellow(),
		ColorBlack:     m.AnnotateColorBlack(),
		BgTransparent:  m.AnnotateBgTransparent(),
		BgWhite:        m.AnnotateBgWhite(),
		BgBlack:        m.AnnotateBgBlack(),
		BgPaleYellow:   m.AnnotateBgPaleYellow(),
	}
}
