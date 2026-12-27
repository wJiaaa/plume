// capture_annotate.go 实现全屏采集覆盖窗的原地选区标注阶段：
// 选区开窗标注画布、双线边框、4 条边带移动、8 手柄拉伸与深色玻璃浮动工具条。
package screenhost

import (
	st "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	eng "plume/internal/ui/engines/annotate"
	"plume/internal/ui/tokens/theme"
)

func (s *Service) buildAnnotatePhase(palReader ui.Reader[theme.Palette], locFn func() string, sess *captureSession, host ui.Element, hostSize ui.Reader[ui.Size]) {
	if sess.doc == nil {
		enterAnnotatePhase(sess)
	}
	sess.canvas.SyncTextSelection(sess.doc)
	initLoc := ""
	if locFn != nil {
		initLoc = ui.Untrack(locFn)
	}
	initM := locales.In(initLoc)
	imgB := sess.res.Image.Bounds()
	fallbackW := float32(sess.res.Bounds.Dx())
	fallbackH := float32(sess.res.Bounds.Dy())
	if fallbackW <= 0 {
		fallbackW = float32(imgB.Dx())
	}
	if fallbackH <= 0 {
		fallbackH = float32(imgB.Dy())
	}

	var root ui.Element
	root = ui.Box().Key("shot-overlay-root").Ref(&root).Style(
		st.Width(st.Fill), st.Height(st.Fill),
		st.Cursor(func() st.CursorShape {
			_ = sess.watchUI()
			if sess.toolbar.dragging {
				return st.CursorGrabbing
			}
			return st.CursorNotAllowed
		}),
	)
	s.bindAnnotateShortcuts(root, sess)
	root.OnPress(func(down bool) {
		if down && sess.canvas.TextFocused() {
			sess.canvas.FlushText(sess.doc)
			sess.canvas.BlurText()
		}
	})

	rootSize := root.Size()
	resolveBounds := func() ui.Rect {
		hsz := hostSize.Get()
		rsz := rootSize.Get()
		// 优先读取已布局完成的常驻外层 host.Bounds()，避免标注子树首帧尚未完成测量时产生空边界。
		b := host.Bounds()
		if b.W <= 0 || b.H <= 0 {
			b = root.Bounds()
		}
		if b.W <= 0 {
			if hsz.Width > 0 {
				b.W = hsz.Width
			} else if rsz.Width > 0 {
				b.W = rsz.Width
			} else {
				b.W = fallbackW
			}
		}
		if b.H <= 0 {
			if hsz.Height > 0 {
				b.H = hsz.Height
			} else if rsz.Height > 0 {
				b.H = rsz.Height
			} else {
				b.H = fallbackH
			}
		}
		return b
	}
	resolveSel := func() (ui.Rect, ui.Rect) {
		bounds := resolveBounds()
		selR := imgRectToOverlay(sess.selection, imgB, bounds)
		if selR.W < 1 || selR.H < 1 {
			selR = ui.Rect{X: 10, Y: 10, W: max(float32(100), bounds.W-20), H: max(float32(80), bounds.H-20)}
		}
		return selR, bounds
	}
	resolveToolbarPos := func() (ToolbarPos, ui.Rect, float32) {
		_ = sess.watchUI()
		_ = sess.doc.Rev()
		selR, bounds := resolveSel()
		estBarW := eng.EstimateToolbarWidth(sess.doc.SelectedID != 0, true, sess.allowPin, sess.allowSave, true)
		tbPos := sess.toolbar.resolve(selR, estBarW, eng.ToolbarHeightPx, eng.BubbleReservePx, max(float32(320), bounds.W), max(float32(240), bounds.H))
		return tbPos, bounds, estBarW
	}

	root.Draw(func(painter *ui.Painter, r ui.Rect) {
		curSel := imgRectToOverlay(sess.selection, imgB, r)
		drawCutoutDim(painter, r, curSel, st.RGBA(0, 0, 0, scrimDimAlpha))
	})
	ui.Effect(func() {
		_ = sess.watchUI()
		_ = rootSize.Get()
		root.Repaint()
	})

	var onPin, onDownload func()
	if sess.allowPin {
		onPin = func() { s.completeCaptureAction(sess, "pin") }
	}
	if sess.allowSave {
		onDownload = func() { s.completeCaptureAction(sess, "save") }
	}

	root.Children(func() {
		ui.Box().Key("shot-sel-cutout").Style(
			st.Position(st.Absolute), st.Overflow(st.Clip),
			st.Dynamic(func() st.Attr {
				_ = sess.watchUI()
				selR, _ := resolveSel()
				return st.Of(st.Left(selR.X), st.Top(selR.Y), st.Width(selR.W), st.Height(selR.H))
			}),
		).Children(func() {
			placeholderFn := locales.AnnotateTextPlaceholder
			if locFn != nil {
				placeholderFn = func() string { return locales.In(locFn()).AnnotateTextPlaceholder() }
			}
			eng.BuildCanvasWithOptions("shot-ann-canvas", sess.fullBmp, sess.doc, &sess.canvas, placeholderFn, eng.CanvasOptions{
				SrcImg: sess.res.Image,
				Viewport: func() eng.ViewportMapping {
					bounds := ui.Untrack(resolveBounds)
					return eng.ViewportMapping{
						ImgRect: bounds,
						Scale:   float64(max(float32(1), bounds.W)) / max(1.0, float64(imgB.Dx())),
					}
				},
				HideBackdrop: true,
				ShowMosaic:   true,
			})
		})

		selFrame := ui.Box().Key("shot-sel-frame").Style(
			st.Position(st.Absolute),
			st.Dynamic(func() st.Attr {
				_ = sess.watchUI()
				selR, _ := resolveSel()
				return st.Of(st.Left(selR.X), st.Top(selR.Y), st.Width(selR.W), st.Height(selR.H))
			}),
		).IgnoreInput(true)
		theme.RepaintOn(selFrame, palReader)
		selFrame.Draw(func(painter *ui.Painter, r ui.Rect) {
			painter.Border(ui.Rect{X: r.X - 1, Y: r.Y - 1, W: r.W + 2, H: r.H + 2}, st.RGBA(0, 0, 0, 0.35), 1, 0)
			painter.Border(r, palReader.Peek().Accent, 1, 0)
		})

		s.buildSelectionEdgeAndHandles(palReader, sess, resolveSel, imgB)

		ui.Box().Key("shot-toolbar-anchor").Style(
			st.Position(st.Absolute), st.Cursor(st.CursorDefault),
			st.Dynamic(func() st.Attr {
				tbPos, _, _ := resolveToolbarPos()
				return st.Of(st.Left(tbPos.X), st.Top(tbPos.Y))
			}),
		).Children(func() {
			buildToolbar := func(m locales.Messages) {
				eng.BuildFloatingToolbar("shot-ann-tb", sess.doc, eng.ToolbarConfig{
					Labels: overlayToolbarLabels(m),
					BubbleSide: func() eng.BubbleSide {
						tbPos, _, _ := resolveToolbarPos()
						return tbPos.BubbleSide
					},
					ViewportW: func() float32 {
						_, bounds, _ := resolveToolbarPos()
						return bounds.W
					},
					BarLeft: func() float32 {
						tbPos, _, _ := resolveToolbarPos()
						return tbPos.X
					},
					OnPin:      onPin,
					OnDownload: onDownload,
					OnCancel:   func() { s.closeCaptureWindow(captureOutcome{action: "cancel"}) },
					OnConfirm:  func() { s.completeCaptureAction(sess, "copy") },
					Grabbing: func() bool {
						_ = sess.watchUI()
						return sess.toolbar.dragging
					},
					OnSelectMutated: func() {
						sess.canvas.SyncTextSelection(sess.doc)
						sess.bump()
					},
					OnBarDrag: func(dx, dy float32, held, canceled bool) {
						bounds := root.Bounds()
						estBarW := eng.EstimateToolbarWidth(sess.doc.SelectedID != 0, true, sess.allowPin, sess.allowSave, true)
						sess.toolbar.handleDrag(dx, dy, held, canceled, estBarW, eng.ToolbarHeightPx, eng.BubbleReservePx, bounds.W, bounds.H)
						sess.bump()
					},
				})
			}
			if locFn != nil {
				ui.DynamicOn(locFn, func(loc string) {
					buildToolbar(locales.In(loc))
				})
			} else {
				buildToolbar(initM)
			}
		})
	})
}
