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

// handleModalShortcuts 处理看图器标注浮层的分层 Esc、Undo/Redo、删除选中与方向键微调；返回 true 表示应关闭弹窗。
func handleModalShortcuts(c *ui.Context, backdrop ui.Element, sess *Session) bool {
	textInputFocused := sess.Canvas.EditingTextID != 0 && sess.Canvas.TextHandle.Focused(c)
	if backdrop.OverlayShortcut(0, ui.KeyEscape) {
		if textInputFocused {
			sess.Canvas.FlushText(sess.Doc)
			sess.Canvas.TextHandle.CancelFocus(c)
			return false
		}
		if sess.Doc.SelectedID != 0 {
			sess.Doc.SelectedID = 0
			sess.Canvas.SyncTextSelection(sess.Doc)
			return false
		}
		return true
	}
	if textInputFocused {
		return false
	}
	if backdrop.OverlayShortcut(ui.Cmd|ui.Shift, ui.KeyZ) || backdrop.OverlayShortcut(ui.Ctrl, ui.KeyY) {
		if sess.Doc.Redo() {
			sess.Canvas.SyncTextSelection(sess.Doc)
		}
	} else if backdrop.OverlayShortcut(ui.Cmd, ui.KeyZ) {
		if sess.Doc.Undo() {
			sess.Canvas.SyncTextSelection(sess.Doc)
		}
	}
	if backdrop.OverlayShortcut(0, ui.KeyDelete) || backdrop.OverlayShortcut(0, ui.KeyBackspace) {
		if sess.Doc.DeleteSelected() && sess.Doc.FindItem(sess.Canvas.EditingTextID) == nil {
			sess.Canvas.EditingTextID = 0
		}
	}
	nudge := 1.0
	if c.Modifiers()&ui.Shift != 0 {
		nudge = 10.0
	}
	switch {
	case backdrop.OverlayShortcut(0, ui.KeyLeft) || backdrop.OverlayShortcut(ui.Shift, ui.KeyLeft):
		sess.Doc.NudgeSelected(-nudge, 0)
	case backdrop.OverlayShortcut(0, ui.KeyRight) || backdrop.OverlayShortcut(ui.Shift, ui.KeyRight):
		sess.Doc.NudgeSelected(nudge, 0)
	case backdrop.OverlayShortcut(0, ui.KeyUp) || backdrop.OverlayShortcut(ui.Shift, ui.KeyUp):
		sess.Doc.NudgeSelected(0, -nudge)
	case backdrop.OverlayShortcut(0, ui.KeyDown) || backdrop.OverlayShortcut(ui.Shift, ui.KeyDown):
		sess.Doc.NudgeSelected(0, nudge)
	}
	return false
}
