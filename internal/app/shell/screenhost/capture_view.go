// capture_view.go 实现全屏采集覆盖窗的选区手势、取色快捷键与标注阶段快捷键分流视图渲染。
package screenhost

import (
	"image"
	"math"

	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/infra/platform/screencap"
	"plume/internal/ui/tokens/theme"
)

func (s *Service) buildCaptureOverlayView(c *ui.Context, sess *captureSession) {
	if sess == nil || sess.res == nil || sess.res.Image == nil {
		return
	}
	pal := theme.Compute(true, ui.RGB(59, 130, 246), 0.6)
	m := locales.In(c.Locale())
	c.Root().Background(ui.Transparent)

	root := ui.Box(c.Key("shot-overlay-root")).Fill()
	textInputFocused := sess.canvas.EditingTextID != 0 && sess.canvas.TextHandle.Focused(c)
	if root.OverlayShortcut(0, ui.KeyEscape) {
		if sess.phase == phaseAnnotate && textInputFocused {
			sess.canvas.FlushText(sess.doc)
			sess.canvas.TextHandle.CancelFocus(c)
		} else if sess.phase == phaseAnnotate && sess.doc != nil && sess.doc.SelectedID != 0 {
			sess.doc.SelectedID = 0
			sess.canvas.SyncTextSelection(sess.doc)
		} else {
			s.closeCaptureWindow(captureOutcome{action: "cancel"})
			return
		}
	}

	if sess.phase == phasePick {
		if sess.showLoupe && (root.OverlayShortcut(ui.Cmd, ui.KeyC) || root.OverlayShortcut(ui.Ctrl, ui.KeyC)) {
			if _, _, _, hex, ok := screencap.SampleColor(sess.res.Image, int(sess.hoverX), int(sess.hoverY)); ok {
				sess.loupeCopied = true
				s.closeCaptureWindow(captureOutcome{action: "color", colorHex: hex})
				return
			}
		}
		if s.buildPickPhase(c, root, pal, m, sess) {
			s.buildAnnotatePhase(c, root, pal, m, sess)
		}
		return
	}

	s.handleAnnotateShortcuts(c, root, sess, textInputFocused)
	s.buildAnnotatePhase(c, root, pal, m, sess)
}

func (s *Service) handleAnnotateShortcuts(c *ui.Context, root ui.Element, sess *captureSession, textInputFocused bool) {
	if textInputFocused || sess.doc == nil {
		return
	}
	if root.OverlayShortcut(ui.Cmd|ui.Shift, ui.KeyZ) || root.OverlayShortcut(ui.Ctrl, ui.KeyY) {
		if sess.doc.Redo() {
			sess.canvas.SyncTextSelection(sess.doc)
		}
	} else if root.OverlayShortcut(ui.Cmd, ui.KeyZ) {
		if sess.doc.Undo() {
			sess.canvas.SyncTextSelection(sess.doc)
		}
	}
	if root.OverlayShortcut(0, ui.KeyDelete) || root.OverlayShortcut(0, ui.KeyBackspace) {
		if sess.doc.DeleteSelected() {
			sess.canvas.SyncTextSelection(sess.doc)
		}
	}
	nudge := max(1.0, sess.doc.Unit)
	if c.Modifiers()&ui.Shift != 0 {
		nudge *= 10.0
	}
	switch {
	case root.OverlayShortcut(0, ui.KeyLeft) || root.OverlayShortcut(ui.Shift, ui.KeyLeft):
		sess.doc.NudgeSelected(-nudge, 0)
	case root.OverlayShortcut(0, ui.KeyRight) || root.OverlayShortcut(ui.Shift, ui.KeyRight):
		sess.doc.NudgeSelected(nudge, 0)
	case root.OverlayShortcut(0, ui.KeyUp) || root.OverlayShortcut(ui.Shift, ui.KeyUp):
		sess.doc.NudgeSelected(0, -nudge)
	case root.OverlayShortcut(0, ui.KeyDown) || root.OverlayShortcut(ui.Shift, ui.KeyDown):
		sess.doc.NudgeSelected(0, nudge)
	}
	if root.OverlayShortcut(0, ui.KeyEnter) {
		s.completeCaptureAction(sess, "copy")
	}
}

func (s *Service) buildPickPhase(c *ui.Context, root ui.Element, pal theme.Palette, m locales.Messages, sess *captureSession) (enteredAnnotate bool) {
	root.Cursor(ui.CursorCrosshair)
	bounds := root.Bounds()
	imgB := sess.res.Image.Bounds()
	sx := float64(imgB.Dx()) / max(1.0, float64(bounds.W))
	sy := float64(imgB.Dy()) / max(1.0, float64(bounds.H))
	if bounds.W <= 0 || bounds.H <= 0 {
		sx, sy = 1, 1
	}

	if px, py, over := root.PointerPosition(); over {
		sess.hoverX = float32(float64(px) * sx)
		sess.hoverY = float32(float64(py) * sy)
		sess.hasHover = true
		sess.loupeCopied = false
	}

	dx, dy, held := root.Dragged()
	if root.PressCanceled() {
		sess.dragging = false
		sess.dragKind = selDragNone
		sess.dragAccumX, sess.dragAccumY = 0, 0
	} else if held {
		if !sess.dragging {
			sess.dragging = true
			sess.dragKind = selDragCreate
			sess.dragStartX, sess.dragStartY = sess.hoverX, sess.hoverY
			sess.dragAccumX, sess.dragAccumY = 0, 0
		} else {
			sess.dragAccumX += dx
			sess.dragAccumY += dy
		}
		curX := sess.dragStartX + float32(float64(sess.dragAccumX)*sx)
		curY := sess.dragStartY + float32(float64(sess.dragAccumY)*sy)
		sess.selection = image.Rect(int(sess.dragStartX), int(sess.dragStartY), int(curX), int(curY)).Canon().Intersect(imgB)
	} else if sess.dragging {
		minImgPx := int(math.Round(float64(minSelectionPx) * max(sx, sy)))
		if math.Hypot(float64(sess.dragAccumX), float64(sess.dragAccumY)) < float64(minSelectionPx) {
			if mapped, ok := pickWindowRectInImage(sess.res, sess.dragStartX, sess.dragStartY); ok {
				sess.selection = mapped
			} else {
				sess.selection = image.Rectangle{}
			}
		}
		sess.dragging = false
		sess.dragKind = selDragNone
		sess.dragAccumX, sess.dragAccumY = 0, 0
		if sess.selection.Dx() >= max(8, minImgPx) && sess.selection.Dy() >= max(8, minImgPx) {
			if !sess.allowAnnotate {
				s.completeCaptureAction(sess, "copy")
				return false
			}
			enterAnnotatePhase(sess)
			return true
		}
	}

	var hoverWinImg image.Rectangle
	if !sess.dragging && sess.hasHover {
		if mapped, ok := pickWindowRectInImage(sess.res, sess.hoverX, sess.hoverY); ok {
			hoverWinImg = mapped
		}
	}

	root.Draw(func(painter *ui.Painter, r ui.Rect) {
		if sess.fullBmp != nil {
			painter.ImageRegion(sess.fullBmp, ui.Rect{}, r, ui.ImageOptions{})
		}
	})
	reduced := s.reduceMotion(c)
	root.Children(func() {
		buildPickOverlayLayer(c, sess, imgB, hoverWinImg, pal, m, reduced)
	})
	return false
}
