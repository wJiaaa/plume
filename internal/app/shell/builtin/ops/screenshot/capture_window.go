// capture_window.go 实现对齐旧版 ScreenshotOverlay.tsx / useSelectionGesture.ts 的原地全屏定格浮层：
// 覆盖窗生命周期、无顶栏文字干扰的选区/选窗阶段、17×17 放大镜与 ⌘C 取色后居中确认卡穿透收起、
// 分层 Esc / Undo / Redo / 方向键微调快捷键分流。
package screenshot

import (
	"image"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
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

	dragging     bool
	dragKind     selDragKind
	dragHandle   SelHandle
	dragStartX   float32
	dragStartY   float32
	dragStartWin ui.Point
	dragOrig     ui.Rect
	dragAccumX   float32
	dragAccumY   float32
	selection    image.Rectangle // 图像像素坐标选区（整屏坐标系单一事实源）

	croppedImg  *image.NRGBA
	croppedBmp  *ui.Bitmap
	doc         *eng.Document
	canvas      eng.CanvasState
	toolbar     toolbarPlacementState
	toast       *overlayToast
	downloading bool

	phaseSig    *ui.Signal[capturePhase]
	uiRev       *ui.Signal[uint64]
	revealedSig *ui.Signal[bool]
}

func (sess *captureSession) ensureSignals() {
	if sess == nil {
		return
	}
	if sess.phaseSig == nil {
		sess.phaseSig = ui.NewSignal(sess.phase)
	}
	if sess.uiRev == nil {
		sess.uiRev = ui.NewSignal[uint64](0)
	}
	if sess.revealedSig == nil {
		sess.revealedSig = ui.NewSignal(sess.revealed.Load())
	}
}

func (sess *captureSession) watchUI() uint64 {
	sess.ensureSignals()
	return sess.uiRev.Get()
}

func (sess *captureSession) bump() {
	if sess != nil && sess.uiRev != nil {
		sess.uiRev.Set(sess.uiRev.Peek() + 1)
	}
}

func (sess *captureSession) setPhase(ph capturePhase) {
	if sess == nil {
		return
	}
	sess.phase = ph
	if sess.phaseSig != nil && sess.phaseSig.Peek() != ph {
		sess.phaseSig.Set(ph)
	}
	sess.bump()
}

func (sess *captureSession) markRevealed() {
	if sess == nil {
		return
	}
	sess.revealed.Store(true)
	if sess.revealedSig != nil && !sess.revealedSig.Peek() {
		sess.revealedSig.Set(true)
	}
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
	sess.ensureSignals()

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
		Content:       ui.View(func() { p.buildCaptureOverlayView(sess) }),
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
		sess.markRevealed()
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

func (p *Plugin) reduceMotion() bool {
	if p != nil && p.app != nil {
		return p.app.ReduceMotion()
	}
	if c := ui.Current(); c != nil {
		return c.Preferences().ReduceMotion
	}
	return false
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
	sess.toast = toast
	sess.setPhase(phaseToast)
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
func (p *Plugin) buildCaptureOverlayView(sess *captureSession) {
	if sess == nil || sess.res == nil || sess.res.Image == nil {
		return
	}
	c := ui.Current()
	pal := theme.Compute(true, s.RGB(59, 130, 246), 0.6)
	m := locales.In(c.Locale())

	// MyGo 默认把 Root 背景设为当前主题 Background（浅色下为纯白 #FFFFFF），
	// 透明浮层窗口必须显式清为 Transparent，避免任何阶段切换或 phaseToast 露出纯白整屏。
	c.Root().Style(s.Background(s.Transparent))
	sess.ensureSignals()

	var host ui.Element
	host = ui.Box().Key("shot-overlay-host").Ref(&host).Style(s.Width(s.Fill), s.Height(s.Fill))
	hostSize := host.Size()
	host.Children(func() {
		ui.DynamicOn(sess.phaseSig.Get, func(ph capturePhase) {
			switch ph {
			case phaseToast:
				ui.Box().Key("shot-overlay-root").Style(s.Width(s.Fill), s.Height(s.Fill)).
					IgnoreInput(true).Children(func() {
					buildOverlayToastCard(sess.toast)
				})
			case phasePick:
				p.buildPickPhase(pal, m, sess)
			case phaseAnnotate:
				p.buildAnnotatePhase(pal, m, sess, host, hostSize)
			}
		})
	})
}
