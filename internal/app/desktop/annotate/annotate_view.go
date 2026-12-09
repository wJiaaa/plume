// annotate_view.go 封装看图器标注浮层的工具条文案映射、键盘快捷键（Undo/Redo/方向键/分层 Esc）与画布/工具条装配。
package annotate

import (
	"image"
	"image/draw"

	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	eng "plume/internal/ui/engines/annotate"
)

func toNRGBAImage(src image.Image) *image.NRGBA {
	if src == nil {
		return nil
	}
	b := src.Bounds()
	if n, ok := src.(*image.NRGBA); ok && b.Min == (image.Point{}) {
		return n
	}
	dst := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(dst, dst.Bounds(), src, b.Min, draw.Src)
	return dst
}

func buildToolbarLabels(m locales.Messages) eng.ToolbarLabels {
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
		Cancel:         m.AnnotateCancel(),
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

// registerModalShortcuts 注册看图器标注浮层的分层 Esc、Undo/Redo、删除选中与方向键微调快捷键；
// 文本编辑聚焦期间经 ui.Show 彻底卸载非 Esc 快捷键，绝不吞掉输入框内的退格、删除、撤销或方向键。
func registerModalShortcuts(h *Host, sess *Session, canvasEl ui.Element) {
	ui.Shortcut(0, ui.KeyEscape, func() {
		if sess.Canvas.TextFocused() {
			sess.Canvas.FlushText(sess.Doc)
			sess.Canvas.BlurText()
			return
		}
		if sess.Doc.SelectedID != 0 {
			sess.Doc.SelectedID = 0
			sess.Canvas.SyncTextSelection(sess.Doc)
			return
		}
		Close(h)
	})

	ui.Show(func() bool {
		if sess.Doc != nil {
			_ = sess.Doc.Rev()
		}
		if canvasEl.Valid() && canvasEl.FocusWithin() {
			return false
		}
		return !sess.Canvas.TextFocused()
	}, func() {
		redo := func() {
			if sess.Doc.Redo() {
				sess.Canvas.SyncTextSelection(sess.Doc)
			}
		}
		ui.Shortcut(ui.Cmd|ui.Shift, ui.KeyZ, redo)
		ui.Shortcut(ui.Ctrl, ui.KeyY, redo)
		ui.Shortcut(ui.Cmd, ui.KeyZ, func() {
			if sess.Doc.Undo() {
				sess.Canvas.SyncTextSelection(sess.Doc)
			}
		})
		del := func() {
			if sess.Doc.DeleteSelected() && sess.Doc.FindItem(sess.Canvas.EditingTextID) == nil {
				sess.Canvas.EditingTextID = 0
			}
		}
		ui.Shortcut(0, ui.KeyDelete, del)
		ui.Shortcut(0, ui.KeyBackspace, del)
		nudge := func(dx, dy float64) func() {
			return func() {
				sess.Doc.NudgeSelected(dx, dy)
			}
		}
		ui.Shortcut(0, ui.KeyLeft, nudge(-1, 0))
		ui.Shortcut(ui.Shift, ui.KeyLeft, nudge(-10, 0))
		ui.Shortcut(0, ui.KeyRight, nudge(1, 0))
		ui.Shortcut(ui.Shift, ui.KeyRight, nudge(10, 0))
		ui.Shortcut(0, ui.KeyUp, nudge(0, -1))
		ui.Shortcut(ui.Shift, ui.KeyUp, nudge(0, -10))
		ui.Shortcut(0, ui.KeyDown, nudge(0, 1))
		ui.Shortcut(ui.Shift, ui.KeyDown, nudge(0, 10))
	})
}
