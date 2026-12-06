// capture_window.go 实现对齐旧版 ScreenshotOverlay.tsx / useSelectionGesture.ts 的原地全屏定格浮层：
// 覆盖窗生命周期、无顶栏文字干扰的选区/选窗阶段、17×17 放大镜与 ⌘C 取色后居中确认卡穿透收起、
// 分层 Esc / Undo / Redo / 方向键微调快捷键分流。
package screenshot

import (
	"image"
	"math"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/infra/platform/screencap"
	eng "plume/internal/ui/engines/annotate"
	"plume/internal/ui/tokens/theme"
)

type capturePhase uint8

const (
	phasePick capturePhase = iota
	phaseAnnotate
	phaseToast
)

type selDragKind uint8

const (
	selDragNone selDragKind = iota
	selDragCreate
	selDragMove
	selDragResize
)

type captureSession struct {
	res     *screencap.CaptureResult
	fullBmp *ui.Bitmap
	phase   capturePhase

	hoverX       float32 // 图像像素坐标（兼容单测直接赋值）
	hoverY       float32
	hasHover     bool
	loupeCopied  bool
	animateEnter bool        // 真窗开启时启用 150ms 压暗淡入；单测直接构造 session 时保持静态立现
	revealed     atomic.Bool // 窗口已通过 OnReadyToShow 上屏

	dragging   bool
	dragKind   selDragKind
	dragHandle SelHandle
	dragStartX float32
	dragStartY float32
	dragOrig   ui.Rect
	dragAccumX float32
	dragAccumY float32
	selection  image.Rectangle // 图像像素坐标选区（整屏坐标系单一事实源）

	croppedImg  *image.NRGBA
	croppedBmp  *ui.Bitmap
	doc         *eng.Document
	canvas      eng.CanvasState
	toolbar     toolbarPlacementState
	toast       *overlayToast
	downloading bool
}

func (p *Plugin) openCaptureOverlayWindow(res *screencap.CaptureResult) {
	if !p.Enabled() || res == nil || res.Image == nil {
		p.capturing.Store(false)
		return
	}
	sess := &captureSession{
		res:          res,
		fullBmp:      ui.NewBitmap(res.Image),
		phase:        phasePick,
		animateEnter: true,
	}

	bounds := res.Bounds
	if bounds.Empty() {
		bounds = res.Image.Bounds()
	}
	seedInitialHover(sess, res, bounds)
	winW := max(320, bounds.Dx())
	winH := max(240, bounds.Dy())
	initX, initY := bounds.Min.X, bounds.Min.Y
	if initX == 0 && initY == 0 {
		// 规避 MyGo X==0 && Y==0 自动 Center:true 导致多屏或带菜单栏屏幕错位。
		initX = 1
	}
	opts := mygo.WindowOptions{
		Title:         "Plume Screenshot",
		X:             initX,
		Y:             initY,
		Width:         winW,
		Height:        winH,
		Hidden:        true,
		Frameless:     true,
		Transparent:   true,
		Panel:         true,
		AlwaysOnTop:   true,
		DisableResize: true,
		DisableMove:   true,
		DisableShadow: true,
		SkipTaskbar:   true,
		Content:       ui.View(func(c *ui.Context) { p.buildCaptureOverlayView(c, sess) }),
	}

	factory := p.resolveWinFactory()
	p.activeCapture.Store(sess)

	win := factory(opts)
	if win == nil {
		p.activeCapture.CompareAndSwap(sess, nil)
		p.capturing.Store(false)
		return
	}
	ref := &windowHandleRef{win: win}
	p.captureWin.Store(ref)
	win.OnClosed(func() {
		if p.captureWin.CompareAndSwap(ref, nil) {
			p.activeCapture.CompareAndSwap(sess, nil)
		}
		p.capturing.Store(false)
	})
	// 先在隐身态移除 macOS styleTitled 并提权至 screen-saver 层，落位整屏后等首帧 GPU 绘制完成再上屏，
	// 避免空透明窗闪现、菜单栏下移偏移或主窗提前失焦闪烁。
	if co, ok := win.(interface{ ConfigureOverlay(string) }); ok {
		co.ConfigureOverlay(opts.Title)
	}
	targetBounds := mygo.Rectangle{X: bounds.Min.X, Y: bounds.Min.Y, Width: winW, Height: winH}
	if sb, ok := win.(interface{ SetBounds(mygo.Rectangle) }); ok {
		sb.SetBounds(targetBounds)
	} else if sp, ok := win.(interface{ SetPosition(int, int) }); ok {
		sp.SetPosition(bounds.Min.X, bounds.Min.Y)
	}
	p.scheduleWindowReveal(win, func() bool {
		return p.activeCapture.Load() == sess
	}, func() {
		sess.revealed.Store(true)
		if sh, ok := win.(interface{ Show() }); ok {
			sh.Show()
		}
		win.Focus()
		// 上屏后再复核一次真实几何（对齐 Electron coverDisplay），防止跨 DPI 或系统约束造成偏差。
		if gb, ok := win.(interface{ Bounds() mygo.Rectangle }); ok {
			if sb, ok := win.(interface{ SetBounds(mygo.Rectangle) }); ok {
				if overlayBoundsOff(gb.Bounds(), targetBounds) {
					sb.SetBounds(targetBounds)
				}
			}
		}
		if inv, ok := win.(interface{ Invalidate() }); ok {
			inv.Invalidate()
		}
	})
}

func (p *Plugin) reduceMotion(c *ui.Context) bool {
	if p != nil && p.app != nil {
		return p.app.ReduceMotion(c)
	}
	return c.Preferences().ReduceMotion
}

func (p *Plugin) closeCaptureWindow() {
	old := p.captureWin.Swap(nil)
	p.activeCapture.Store(nil)
	p.capturing.Store(false)
	if old != nil && old.win != nil {
		old.win.Close()
	}
}

// leaveCaptureWithToast 立刻拿走定格画面与压暗、放行鼠标穿透，在桌面正中停留确认卡后自动关闭窗口。
func (p *Plugin) leaveCaptureWithToast(sess *captureSession, toast *overlayToast, hold time.Duration) {
	if sess == nil {
		return
	}
	sess.phase = phaseToast
	sess.toast = toast
	if ref := p.captureWin.Load(); ref != nil && ref.win != nil {
		if pt, ok := ref.win.(interface{ SetIgnoreMouseEvents(bool) }); ok {
			pt.SetIgnoreMouseEvents(true)
		}
		if inv, ok := ref.win.(interface{ Invalidate() }); ok {
			inv.Invalidate()
		}
	}
	p.requestRepaint()
	if hold <= 0 {
		hold = 700 * time.Millisecond
	}
	go func() {
		timer := time.NewTimer(hold)
		defer timer.Stop()
		select {
		case <-timer.C:
			p.dispatch(func() {
				if p.activeCapture.Load() == sess {
					p.closeCaptureWindow()
				}
			})
		case <-p.lifeContext().Done():
		}
	}()
}

// buildCaptureOverlayView 渲染定格选区、放大镜、原地标注画布与浮动工具条（同时供单测直接调用验证）。
func (p *Plugin) buildCaptureOverlayView(c *ui.Context, sess *captureSession) {
	if sess == nil || sess.res == nil || sess.res.Image == nil {
		return
	}
	pal := theme.Compute(true, ui.RGB(59, 130, 246), 0.6)
	m := locales.In(c.Locale())

	// MyGo 每帧默认把 c.Root() 背景设为 c.theme.Background（浅色模式下为纯白 #FFFFFF），
	// 透明浮层窗口必须显式清为 Transparent，避免任何阶段切换或 phaseToast 露出纯白整屏。
	c.Root().Background(ui.Transparent)

	root := ui.Box(c.Key("shot-overlay-root")).Fill()
	if sess.phase == phaseToast {
		root.IgnoreInput(true).Children(func() {
			buildOverlayToastCard(c, sess.toast)
		})
		return
	}

	textInputFocused := sess.canvas.EditingTextID != 0 && sess.canvas.TextHandle.Focused(c)
	if root.OverlayShortcut(0, ui.KeyEscape) {
		if sess.phase == phaseAnnotate && textInputFocused {
			sess.canvas.FlushText(sess.doc)
			sess.canvas.TextHandle.CancelFocus(c)
		} else if sess.phase == phaseAnnotate && sess.doc != nil && sess.doc.SelectedID != 0 {
			sess.doc.SelectedID = 0
			sess.canvas.SyncTextSelection(sess.doc)
		} else {
			p.closeCaptureWindow()
			return
		}
	}

	if sess.phase == phasePick {
		if root.OverlayShortcut(ui.Cmd, ui.KeyC) || root.OverlayShortcut(ui.Ctrl, ui.KeyC) {
			if _, _, _, hex, ok := screencap.SampleColor(sess.res.Image, int(sess.hoverX), int(sess.hoverY)); ok {
				p.writeClipboardText(hex)
				sess.loupeCopied = true
				p.notifyToast(m.ShotColorCopied(hex), false)
				p.leaveCaptureWithToast(sess, &overlayToast{text: m.ShotToastColorCopied()}, 700*time.Millisecond)
				root.IgnoreInput(true).Children(func() {
					buildOverlayToastCard(c, sess.toast)
				})
				return
			}
		}
		if p.buildPickPhase(c, root, pal, m, sess) {
			p.buildAnnotatePhase(c, root, pal, m, sess)
		}
		return
	}

	p.handleAnnotateShortcuts(c, root, m, sess, textInputFocused)
	p.buildAnnotatePhase(c, root, pal, m, sess)
}

func (p *Plugin) handleAnnotateShortcuts(c *ui.Context, root ui.Element, m locales.Messages, sess *captureSession, textInputFocused bool) {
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
		p.finishCaptureToClipboard(m, sess)
	}
}

func (p *Plugin) buildPickPhase(c *ui.Context, root ui.Element, pal theme.Palette, m locales.Messages, sess *captureSession) (enteredAnnotate bool) {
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
			if !p.currentSettings().EffectiveOpenEditor() {
				p.finishCaptureToClipboard(m, sess)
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

	// 底图：100% 不透明定格快照，与真实桌面 1:1 重合，不参与淡入。
	root.Draw(func(painter *ui.Painter, r ui.Rect) {
		if sess.fullBmp != nil {
			painter.ImageRegion(sess.fullBmp, ui.Rect{}, r, ui.ImageOptions{})
		}
	})
	// 遮罩与高亮层：对齐旧版 .shot-layer，隐身首帧保持透明，上屏后 150ms 平滑淡入。
	reduced := p.reduceMotion(c)
	root.Children(func() {
		buildPickOverlayLayer(c, sess, imgB, hoverWinImg, pal, m, reduced)
	})
	return false
}
