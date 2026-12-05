// capture_window.go 实现全局定格截屏覆盖窗：
// 全屏无边框透明 Panel/AlwaysOnTop 定格画面、自动选窗高亮、拖拽选区、实时像素放大镜与 ⌘C 取色、
// 复用 engines/annotate 8 工具就地标注，以及完成写剪贴板+可选存盘/下载至桌面/置顶钉图小窗。
package screenshot

import (
	"image"
	"math"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/infra/platform/screencap"
	eng "plume/internal/ui/engines/annotate"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type capturePhase uint8

const (
	phasePick capturePhase = iota
	phaseAnnotate
)

type captureSession struct {
	res      *screencap.CaptureResult
	fullBmp  *ui.Bitmap
	phase    capturePhase
	hoverX   float32
	hoverY   float32
	hasHover bool

	dragging   bool
	dragStartX float32
	dragStartY float32
	dragAccumX float32
	dragAccumY float32
	selection  image.Rectangle // 像素坐标选区

	croppedImg *image.NRGBA
	croppedBmp *ui.Bitmap
	doc        *eng.Document
	canvas     eng.CanvasState
}

func (p *Plugin) openCaptureOverlayWindow(res *screencap.CaptureResult) {
	if !p.enabled.Load() || res == nil || res.Image == nil {
		p.capturing.Store(false)
		return
	}
	sess := &captureSession{
		res:     res,
		fullBmp: ui.NewBitmap(res.Image),
		phase:   phasePick,
	}

	bounds := res.Bounds
	if bounds.Empty() {
		bounds = res.Image.Bounds()
	}
	winW := max(320, bounds.Dx())
	winH := max(240, bounds.Dy())
	initX, initY := bounds.Min.X, bounds.Min.Y
	if initX == 0 && initY == 0 {
		// MyGo 在 X==0 && Y==0 时会自动置 Center: true 导致多屏或带菜单栏屏幕错位；
		// 建窗时暂离原点关闭居中，创建后立即精确落回 bounds 逻辑范围。
		initX = 1
	}
	opts := mygo.WindowOptions{
		Title:         "Plume Screenshot",
		X:             initX,
		Y:             initY,
		Width:         winW,
		Height:        winH,
		Frameless:     true,
		Transparent:   true,
		Panel:         true,
		AlwaysOnTop:   true,
		DisableResize: true,
		DisableShadow: true,
		SkipTaskbar:   true,
		Content:       ui.View(func(c *ui.Context) { p.buildCaptureOverlayView(c, sess) }),
	}

	p.mu.Lock()
	factory := p.winFactory
	if factory == nil {
		factory = defaultWindowFactory
	}
	p.activeCapture = sess
	p.mu.Unlock()

	win := factory(opts)
	if win == nil {
		p.mu.Lock()
		p.activeCapture = nil
		p.mu.Unlock()
		p.capturing.Store(false)
		return
	}
	p.mu.Lock()
	p.captureWin = win
	p.mu.Unlock()
	win.OnClosed(func() {
		p.mu.Lock()
		if p.captureWin == win {
			p.captureWin = nil
			p.activeCapture = nil
		}
		p.mu.Unlock()
		p.capturing.Store(false)
	})
	if sb, ok := win.(interface{ SetBounds(mygo.Rectangle) }); ok {
		sb.SetBounds(mygo.Rectangle{X: bounds.Min.X, Y: bounds.Min.Y, Width: winW, Height: winH})
	} else if sp, ok := win.(interface{ SetPosition(int, int) }); ok {
		sp.SetPosition(bounds.Min.X, bounds.Min.Y)
	}
	win.Focus()
}

func (p *Plugin) closeCaptureWindow() {
	p.mu.Lock()
	w := p.captureWin
	p.captureWin = nil
	p.activeCapture = nil
	p.mu.Unlock()
	p.capturing.Store(false)
	if w != nil {
		w.Close()
	}
}

// buildCaptureOverlayView 渲染定格选区、放大镜与标注工具条（同时供单测直接调用验证）。
func (p *Plugin) buildCaptureOverlayView(c *ui.Context, sess *captureSession) {
	if sess == nil || sess.res == nil || sess.res.Image == nil {
		return
	}
	pal := theme.Compute(true, ui.RGB(59, 130, 246), 0.6)
	m := locales.In(c.Locale())

	root := ui.Box(c.Key("shot-overlay-root")).Fill().Cursor(ui.CursorCrosshair)
	if root.OverlayShortcut(0, ui.KeyEscape) {
		p.closeCaptureWindow()
		return
	}
	if sess.phase == phasePick && root.OverlayShortcut(ui.Cmd, ui.KeyC) {
		if _, _, _, hex, ok := screencap.SampleColor(sess.res.Image, int(sess.hoverX), int(sess.hoverY)); ok {
			p.writeClipboardText(hex)
			p.notifyToast(m.ShotColorCopied(hex), false)
		}
	}
	textInputFocused := sess.canvas.EditingTextID != 0 && sess.canvas.TextHandle.Focused(c)
	if sess.phase == phaseAnnotate && !textInputFocused {
		if root.OverlayShortcut(ui.Cmd, ui.KeyZ) && sess.doc != nil {
			sess.doc.Undo()
			sess.canvas.SyncTextSelection(sess.doc)
		}
		if (root.OverlayShortcut(0, ui.KeyDelete) || root.OverlayShortcut(0, ui.KeyBackspace)) && sess.doc != nil && sess.doc.SelectedID != 0 {
			if sess.doc.DeleteSelected() {
				sess.canvas.SyncTextSelection(sess.doc)
			}
		}
		if root.OverlayShortcut(0, ui.KeyEnter) {
			p.finishCaptureToClipboard(m, sess)
			return
		}
	}

	if sess.phase == phasePick {
		p.buildPickPhase(c, root, pal, m, sess)
		return
	}
	p.buildAnnotatePhase(c, root, pal, m, sess)
}

func (p *Plugin) buildPickPhase(c *ui.Context, root ui.Element, pal theme.Palette, m locales.Messages, sess *captureSession) {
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
	}

	// 严格遵循 MyGo 拖拽契约：累计位移、在 !held 分支收尾并配套 PressCanceled() 兜底。
	dx, dy, held := root.Dragged()
	if root.PressCanceled() {
		sess.dragging = false
		sess.dragAccumX, sess.dragAccumY = 0, 0
	} else if held {
		if !sess.dragging {
			sess.dragging = true
			sess.dragStartX, sess.dragStartY = sess.hoverX, sess.hoverY
			sess.dragAccumX, sess.dragAccumY = 0, 0
		} else {
			sess.dragAccumX += dx
			sess.dragAccumY += dy
		}
		curX := sess.dragStartX + float32(float64(sess.dragAccumX)*sx)
		curY := sess.dragStartY + float32(float64(sess.dragAccumY)*sy)
		sess.selection = image.Rect(int(sess.dragStartX), int(sess.dragStartY), int(curX), int(curY)).Canon()
	} else if sess.dragging {
		// 0px 单击选窗 vs 拖拽自由选区
		if math.Hypot(float64(sess.dragAccumX), float64(sess.dragAccumY)) < 4 {
			if mapped, ok := pickWindowRectInImage(sess.res, sess.dragStartX, sess.dragStartY); ok {
				sess.selection = mapped
			}
		}
		sess.dragging = false
		sess.dragAccumX, sess.dragAccumY = 0, 0
		if sess.selection.Dx() >= 8 && sess.selection.Dy() >= 8 {
			enterAnnotatePhase(sess)
		}
	}

	// 悬停窗高亮矩形
	var previewRect image.Rectangle
	if sess.dragging {
		previewRect = sess.selection
	} else if sess.hasHover {
		if mapped, ok := pickWindowRectInImage(sess.res, sess.hoverX, sess.hoverY); ok {
			previewRect = mapped
		}
	}

	root.Draw(func(painter *ui.Painter, r ui.Rect) {
		if sess.fullBmp != nil {
			painter.ImageRegion(sess.fullBmp, ui.Rect{}, r, ui.ImageOptions{})
		}
		painter.Fill(r, ui.RGBA(0, 0, 0, 0.42), 0)
		if !previewRect.Empty() {
			scaleX := r.W / max(float32(1), float32(imgB.Dx()))
			scaleY := r.H / max(float32(1), float32(imgB.Dy()))
			dst := ui.Rect{
				X: r.X + float32(previewRect.Min.X)*scaleX,
				Y: r.Y + float32(previewRect.Min.Y)*scaleY,
				W: float32(previewRect.Dx()) * scaleX,
				H: float32(previewRect.Dy()) * scaleY,
			}
			if sess.fullBmp != nil {
				src := ui.Rect{
					X: float32(previewRect.Min.X), Y: float32(previewRect.Min.Y),
					W: float32(previewRect.Dx()), H: float32(previewRect.Dy()),
				}
				painter.ImageRegion(sess.fullBmp, src, dst, ui.ImageOptions{})
			}
			painter.Stroke(dst, pal.Accent, 2, 2)
		}
		if sess.hasHover {
			drawColorLoupe(painter, r, sess.res.Image, int(sess.hoverX), int(sess.hoverY), pal)
		}
	})

	root.Children(func() {
		ui.Row(c.Key("shot-hint-pill")).Absolute().Top(16).Left(16).Padding(6, 12).Radius(pal.RBtn).
			Background(ui.RGBA(18, 18, 22, 0.78)).Border(1, ui.RGBA(255, 255, 255, 0.14)).IgnoreInput(true).Children(func() {
			ui.Text(c, m.ShotHintPick()).FontSize(theme.FontCaption).TextColor(ui.RGB(245, 245, 245)).SingleLine()
		})
	})
}

// pickWindowRectInImage 将图像局部像素点叠加虚拟桌面起点偏移 res.Bounds.Min 与缩放映射回桌面逻辑坐标选窗，
// 再把命中的窗口矩形减回 Min 偏移并缩放回图像像素空间，修复 Windows 左侧负坐标副屏与 Retina 错位。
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
	cropped := screencap.CropImage(sess.res.Image, sess.selection)
	if cropped == nil {
		return
	}
	sess.croppedImg = cropped
	sess.croppedBmp = ui.NewBitmap(cropped)
	sess.doc = eng.NewDocument(cropped.Bounds().Dx(), cropped.Bounds().Dy())
	sess.canvas.ResetDrag()
	sess.phase = phaseAnnotate
}

func (p *Plugin) buildAnnotatePhase(c *ui.Context, root ui.Element, pal theme.Palette, m locales.Messages, sess *captureSession) {
	labels := eng.ToolbarLabels{
		Pen: m.AnnotateToolPen(), Arrow: m.AnnotateToolArrow(), Line: m.AnnotateToolLine(),
		Rect: m.AnnotateToolRect(), Ellipse: m.AnnotateToolEllipse(), Step: m.AnnotateToolStep(),
		Text: m.AnnotateToolText(), Mosaic: m.AnnotateToolMosaic(),
		Undo: m.AnnotateUndo(), Clear: m.AnnotateClear(),
	}
	root.Background(ui.RGBA(12, 12, 16, 0.78)).Children(func() {
		ui.Column(c.Key("shot-ann-shell")).Fill().Padding(18, 22).Gap(12).AlignItems(ui.Center).Children(func() {
			ui.Box(c.Key("shot-ann-stage")).Grow(1).MinHeight(0).FillWidth().
				Radius(pal.RCard).Background(ui.RGBA(18, 18, 22, 0.92)).Border(1, pal.Accent).Clip().Children(func() {
				eng.BuildCanvas(c, "shot-ann-canvas", sess.croppedBmp, sess.doc, &sess.canvas, pal, m.AnnotateTextPlaceholder())
			})
			ui.Row(c.Key("shot-ann-bar")).Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
				eng.BuildToolbar(c, "shot-ann-tb", sess.doc, pal, labels)
				shotBarActionBtn(c, pal, "shot-act-pin", icons.Pin, m.ShotActionPin(), false, func() {
					p.pinCurrentCapture(m, sess)
				})
				shotBarActionBtn(c, pal, "shot-act-dl", icons.Download, m.ShotActionDownload(), false, func() {
					p.downloadCaptureToDesktop(m, sess)
				})
				shotBarActionBtn(c, pal, "shot-act-done", icons.Check, m.ShotActionDone(), true, func() {
					p.finishCaptureToClipboard(m, sess)
				})
				shotBarActionBtn(c, pal, "shot-act-cancel", icons.Close, m.ShotActionCancel(), false, func() {
					p.closeCaptureWindow()
				})
			})
		})
	})
}

func shotBarActionBtn(c *ui.Context, pal theme.Palette, key string, ic *ui.SVG, label string, primary bool, onClick func()) {
	btn := ui.ButtonBase(c.Key(key)).Height(32).Padding(0, 10).Radius(pal.RBtn).Center().
		Gap(6).Cursor(ui.CursorPointer).Label(label)
	bg, fg := pal.Float, pal.Ink
	if primary {
		bg, fg = pal.Accent, pal.OnAccent
	} else if btn.Hovered() {
		bg = pal.CardHover
	}
	pal.Hover(btn.Background(bg).Border(1, pal.LineFloat))
	btn.Children(func() {
		ui.Icon(c, ic).Size(14, 14).TextColor(fg)
		ui.Text(c, label).FontSize(theme.FontCaption).TextColor(fg).SingleLine()
	})
	btn.OnClick(onClick)
}
