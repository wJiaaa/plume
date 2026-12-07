// capture_annotate.go 实现原地选区标注阶段的 UI 装配：
// 选区开窗标注画布、双线选区边框、4 条 14px 边带移动、8 个 10px 圆形手柄拉伸、
// 围绕选区自动定位/可拖动的深色玻璃浮动工具条以及屏幕坐标映射辅助。
package screenshot

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	eng "plume/internal/ui/engines/annotate"
	"plume/internal/ui/tokens/theme"
)

func (p *Plugin) buildAnnotatePhase(pal theme.Palette, m locales.Messages, sess *captureSession, host ui.Element, hostSize ui.Reader[ui.Size]) {
	if sess.doc == nil {
		enterAnnotatePhase(sess)
	}
	// 在 BuildCanvasWithOptions 惰性初始化 CanvasState 信号前先同步选中文本草稿，
	// 避免 DynamicOn 挂载期先建信号再立刻写信号触发 OwnedWrites。
	sess.canvas.SyncTextSelection(sess.doc)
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
		s.Width(s.Fill), s.Height(s.Fill),
		s.Cursor(func() s.CursorShape {
			_ = sess.watchUI()
			if sess.toolbar.dragging {
				return s.CursorGrabbing
			}
			return s.CursorNotAllowed
		}),
	)
	p.bindAnnotateShortcuts(root, m, sess)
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
		b := root.Bounds()
		if b.W <= 0 || b.H <= 0 {
			hb := host.Bounds()
			if hb.W > 0 && hb.H > 0 {
				b = hb
			}
		}
		if b.W <= 0 {
			if rsz.Width > 0 {
				b.W = rsz.Width
			} else if hsz.Width > 0 {
				b.W = hsz.Width
			} else {
				b.W = fallbackW
			}
		}
		if b.H <= 0 {
			if rsz.Height > 0 {
				b.H = rsz.Height
			} else if hsz.Height > 0 {
				b.H = hsz.Height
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
		estBarW := eng.EstimateToolbarWidth(sess.doc.SelectedID != 0, true, true, true, true)
		tbPos := sess.toolbar.resolve(selR, estBarW, eng.ToolbarHeightPx, eng.BubbleReservePx, max(float32(320), bounds.W), max(float32(240), bounds.H))
		return tbPos, bounds, estBarW
	}

	root.Draw(func(painter *ui.Painter, r ui.Rect) {
		if sess.fullBmp != nil {
			painter.ImageRegion(sess.fullBmp, ui.Rect{}, r, ui.ImageOptions{})
		}
		curSel := imgRectToOverlay(sess.selection, imgB, r)
		drawCutoutDim(painter, r, curSel, s.RGBA(0, 0, 0, 0.30))
	})
	ui.Effect(func() {
		_ = sess.watchUI()
		_ = rootSize.Get()
		root.Repaint()
	})

	root.Children(func() {
		// 1. 原地选区开窗：整屏坐标标注画布按选区裁切透出，挪动/缩放选区时已画标记稳稳钉在原位置。
		ui.Box().Key("shot-sel-cutout").Style(
			s.Position(s.Absolute), s.Overflow(s.Clip),
			s.Dynamic(func() s.Attr {
				_ = sess.watchUI()
				selR, _ := resolveSel()
				return s.Of(s.Left(selR.X), s.Top(selR.Y), s.Width(selR.W), s.Height(selR.H))
			}),
		).Children(func() {
			eng.BuildCanvasWithOptions("shot-ann-canvas", sess.fullBmp, sess.doc, &sess.canvas, pal, m.AnnotateTextPlaceholder(), eng.CanvasOptions{
				SrcImg: sess.res.Image,
				ViewportFunc: func() eng.ViewportMapping {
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

		// 2. 选区双线边框（内 1px Accent + 外 1px 半透黑，压在浅色屏幕上也清晰可见）
		ui.Box().Key("shot-sel-frame").Style(
			s.Position(s.Absolute),
			s.Dynamic(func() s.Attr {
				_ = sess.watchUI()
				selR, _ := resolveSel()
				return s.Of(s.Left(selR.X), s.Top(selR.Y), s.Width(selR.W), s.Height(selR.H))
			}),
		).IgnoreInput(true).Draw(func(painter *ui.Painter, r ui.Rect) {
			painter.Border(ui.Rect{X: r.X - 1, Y: r.Y - 1, W: r.W + 2, H: r.H + 2}, s.RGBA(0, 0, 0, 0.35), 1, 0)
			painter.Border(r, pal.Accent, 1, 0)
		})

		// 3. 四条 14px 边带（拖动整体平移选区）与 8 个 10px 圆形调整手柄
		p.buildSelectionEdgeAndHandles(pal, sess, resolveSel, imgB)

		// 4. 围绕选区自动定位、可拖动的深色玻璃浮动工具条 + 指向性属性气泡
		ui.Box().Key("shot-toolbar-anchor").Style(
			s.Position(s.Absolute), s.Cursor(s.CursorDefault),
			s.Dynamic(func() s.Attr {
				tbPos, _, _ := resolveToolbarPos()
				return s.Of(s.Left(tbPos.X), s.Top(tbPos.Y))
			}),
		).Children(func() {
			eng.BuildFloatingToolbar("shot-ann-tb", sess.doc, pal, eng.ToolbarConfig{
				Labels: screenshotToolbarLabels(m),
				BubbleSideFunc: func() eng.BubbleSide {
					tbPos, _, _ := resolveToolbarPos()
					return tbPos.BubbleSide
				},
				ViewportWFunc: func() float32 {
					_, bounds, _ := resolveToolbarPos()
					return bounds.W
				},
				BarLeftFunc: func() float32 {
					tbPos, _, _ := resolveToolbarPos()
					return tbPos.X
				},
				OnPin:           func() { p.pinCurrentCapture(m, sess) },
				OnDownload:      func() { p.downloadCaptureToDesktop(m, sess) },
				OnCancel:        func() { p.closeCaptureWindow() },
				OnConfirm:       func() { p.finishCaptureToClipboard(m, sess) },
				GrabbingFunc:    func() bool { _ = sess.watchUI(); return sess.toolbar.dragging },
				OnSelectMutated: func() { sess.canvas.SyncTextSelection(sess.doc); sess.bump() },
				OnBarDrag: func(dx, dy float32, held, canceled bool) {
					bounds := root.Bounds()
					estBarW := eng.EstimateToolbarWidth(sess.doc.SelectedID != 0, true, true, true, true)
					sess.toolbar.handleDrag(dx, dy, held, canceled, estBarW, eng.ToolbarHeightPx, eng.BubbleReservePx, bounds.W, bounds.H)
					sess.bump()
				},
			})
		})

		ui.Dynamic(func() {
			_ = sess.watchUI()
			if sess.toast != nil {
				buildOverlayToastCard(sess.toast)
			}
		})
	})
}
