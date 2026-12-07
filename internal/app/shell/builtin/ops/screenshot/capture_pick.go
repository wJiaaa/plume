// capture_pick.go 实现截屏选区/选窗阶段交互以及标注阶段的全局快捷键分流：
// 悬停窗口高亮、框选拖拽、⌘C 取色穿透收起与分层 Esc/Undo/Redo/删除/方向键微调。
package screenshot

import (
	"image"
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/infra/platform/screencap"
	"plume/internal/ui/tokens/theme"
)

func (p *Plugin) bindAnnotateShortcuts(root ui.Element, m locales.Messages, sess *captureSession) {
	c := ui.Current()
	root.OverlayShortcut(0, ui.KeyEscape, func() {
		if sess.canvas.TextFocused() {
			sess.canvas.FlushText(sess.doc)
			sess.canvas.BlurText()
			return
		}
		if sess.doc != nil && sess.doc.SelectedID != 0 {
			sess.doc.Select(0)
			sess.canvas.SyncTextSelection(sess.doc)
			sess.bump()
			return
		}
		p.closeCaptureWindow()
	})

	redoFn := func() {
		if sess.canvas.TextFocused() || sess.doc == nil {
			return
		}
		if sess.doc.Redo() {
			sess.canvas.SyncTextSelection(sess.doc)
			sess.bump()
		}
	}
	root.OverlayShortcut(ui.Cmd|ui.Shift, ui.KeyZ, redoFn)
	root.OverlayShortcut(ui.Ctrl, ui.KeyY, redoFn)
	root.OverlayShortcut(ui.Cmd, ui.KeyZ, func() {
		if sess.canvas.TextFocused() || sess.doc == nil {
			return
		}
		if sess.doc.Undo() {
			sess.canvas.SyncTextSelection(sess.doc)
			sess.bump()
		}
	})

	delFn := func() {
		if sess.canvas.TextFocused() || sess.doc == nil {
			return
		}
		if sess.doc.DeleteSelected() {
			sess.canvas.SyncTextSelection(sess.doc)
			sess.bump()
		}
	}
	root.OverlayShortcut(0, ui.KeyDelete, delFn)
	root.OverlayShortcut(0, ui.KeyBackspace, delFn)

	nudge := func(dx, dy float64) {
		if sess.canvas.TextFocused() || sess.doc == nil {
			return
		}
		step := max(1.0, sess.doc.Unit)
		if c.Modifiers()&ui.Shift != 0 {
			step *= 10.0
		}
		if sess.doc.NudgeSelected(dx*step, dy*step) {
			sess.bump()
		}
	}
	root.OverlayShortcut(0, ui.KeyLeft, func() { nudge(-1, 0) })
	root.OverlayShortcut(ui.Shift, ui.KeyLeft, func() { nudge(-1, 0) })
	root.OverlayShortcut(0, ui.KeyRight, func() { nudge(1, 0) })
	root.OverlayShortcut(ui.Shift, ui.KeyRight, func() { nudge(1, 0) })
	root.OverlayShortcut(0, ui.KeyUp, func() { nudge(0, -1) })
	root.OverlayShortcut(ui.Shift, ui.KeyUp, func() { nudge(0, -1) })
	root.OverlayShortcut(0, ui.KeyDown, func() { nudge(0, 1) })
	root.OverlayShortcut(ui.Shift, ui.KeyDown, func() { nudge(0, 1) })

	root.OverlayShortcut(0, ui.KeyEnter, func() {
		if sess.canvas.TextFocused() {
			return
		}
		p.finishCaptureToClipboard(m, sess)
	})
}

func (p *Plugin) buildPickPhase(pal theme.Palette, m locales.Messages, sess *captureSession) {
	imgB := sess.res.Image.Bounds()
	root := ui.Box().Key("shot-overlay-root").Style(
		s.Width(s.Fill), s.Height(s.Fill), s.Cursor(s.CursorCrosshair),
	)
	root.OverlayShortcut(0, ui.KeyEscape, func() { p.closeCaptureWindow() })

	copyColor := func() {
		if _, _, _, hex, ok := screencap.SampleColor(sess.res.Image, int(sess.hoverX), int(sess.hoverY)); ok {
			p.writeClipboardText(hex)
			sess.loupeCopied = true
			p.notifyToast(m.ShotColorCopied(hex), false)
			p.leaveCaptureWithToast(sess, &overlayToast{text: m.ShotToastColorCopied()}, 700*time.Millisecond)
		}
	}
	root.OverlayShortcut(ui.Cmd, ui.KeyC, copyColor)
	root.OverlayShortcut(ui.Ctrl, ui.KeyC, copyColor)

	scaleFactors := func() (float64, float64) {
		bounds := root.Bounds()
		if bounds.W <= 0 || bounds.H <= 0 {
			return 1, 1
		}
		return float64(imgB.Dx()) / float64(bounds.W), float64(imgB.Dy()) / float64(bounds.H)
	}

	root.OnPointerMove(func(x, y float32) {
		if sess.dragging {
			return
		}
		sx, sy := scaleFactors()
		sess.hoverX = float32(float64(x) * sx)
		sess.hoverY = float32(float64(y) * sy)
		sess.hasHover = true
		sess.loupeCopied = false
		sess.bump()
	})
	root.OnPointer(func(ev ui.PointerEvent) {
		sx, sy := scaleFactors()
		switch ev.Kind {
		case ui.PointerPress:
			if ev.Button != 0 {
				return
			}
			sess.hoverX = float32(float64(ev.X) * sx)
			sess.hoverY = float32(float64(ev.Y) * sy)
			sess.hasHover = true
			sess.loupeCopied = false
			sess.dragging = true
			sess.dragKind = selDragCreate
			sess.dragStartX, sess.dragStartY = sess.hoverX, sess.hoverY
			sess.dragStartWin = ev.Window
			sess.dragAccumX, sess.dragAccumY = 0, 0
			sess.selection = image.Rectangle{}
			sess.bump()
		case ui.PointerMove:
			if !sess.dragging {
				return
			}
			sess.dragAccumX = ev.Window.X - sess.dragStartWin.X
			sess.dragAccumY = ev.Window.Y - sess.dragStartWin.Y
			curX := sess.dragStartX + float32(float64(sess.dragAccumX)*sx)
			curY := sess.dragStartY + float32(float64(sess.dragAccumY)*sy)
			sess.selection = image.Rect(int(sess.dragStartX), int(sess.dragStartY), int(curX), int(curY)).Canon().Intersect(imgB)
			sess.bump()
		case ui.PointerRelease:
			if !sess.dragging {
				return
			}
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
				if !p.currentSettings().EffectiveOpenEditor() {
					p.finishCaptureToClipboard(m, sess)
					return
				}
				enterAnnotatePhase(sess)
				return
			}
			sess.bump()
		case ui.PointerCancel:
			sess.dragging = false
			sess.dragKind = selDragNone
			sess.dragAccumX, sess.dragAccumY = 0, 0
			sess.bump()
		}
	})

	// 底图：100% 不透明定格快照，与真实桌面 1:1 重合，不参与淡入。
	root.Draw(func(painter *ui.Painter, r ui.Rect) {
		if sess.fullBmp != nil {
			painter.ImageRegion(sess.fullBmp, ui.Rect{}, r, ui.ImageOptions{})
		}
	})
	reduced := p.reduceMotion()
	root.Children(func() {
		buildPickOverlayLayer(sess, imgB, pal, m, reduced)
	})
}
