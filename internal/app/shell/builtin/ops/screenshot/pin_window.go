// pin_window.go 实现对齐旧版 PinnedShot.tsx / pin.ts 的置顶钉图小窗（Frameless + AlwaysOnTop + Panel）：
// 严格按选区原始屏幕逻辑坐标与 1:1 尺寸原地弹出、保留系统阴影与 1px 内细边、
// 支持整窗拖拽（不丢悬停态）、悬停显示右上角 24px 深色圆形关闭钮以及 Esc 关闭。
package screenshot

import (
	"image"
	"math"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/infra/platform/screencap"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// WindowHandle 抽象截屏覆盖窗与钉图窗句柄，生产由 *mygo.Window 满足，单测可注入轻替身。
type WindowHandle interface {
	Close()
	Focus()
	OnClosed(fn func()) func()
}

// WindowFactory 抽象窗口创建函数，默认走 mygo.NewWindow。
type WindowFactory func(opts mygo.WindowOptions) WindowHandle

type mygoWindowAdapter struct{ w *mygo.Window }

func (a mygoWindowAdapter) Close()                    { a.w.Close() }
func (a mygoWindowAdapter) Focus()                    { a.w.Focus() }
func (a mygoWindowAdapter) Show()                     { a.w.Show() }
func (a mygoWindowAdapter) ShowInactive()             { a.w.ShowInactive() }
func (a mygoWindowAdapter) Invalidate()               { a.w.Invalidate() }
func (a mygoWindowAdapter) Bounds() mygo.Rectangle    { return a.w.Bounds() }
func (a mygoWindowAdapter) OnClosed(fn func()) func() { return a.w.OnClosed(fn) }
func (a mygoWindowAdapter) OnReadyToShow(fn func()) func() {
	return a.w.OnReadyToShow(fn)
}
func (a mygoWindowAdapter) SetBounds(r mygo.Rectangle) {
	a.w.SetBounds(r)
}
func (a mygoWindowAdapter) SetPosition(x, y int) {
	a.w.SetPosition(x, y)
}
func (a mygoWindowAdapter) SetIgnoreMouseEvents(v bool) {
	a.w.SetIgnoreMouseEvents(v)
}
func (a mygoWindowAdapter) ConfigureOverlay(title string) {
	screencap.ElevateScreenOverlay(title)
}
func (a mygoWindowAdapter) ConfigurePin(title string) {
	screencap.ConfigurePinWindow(title)
}

func defaultWindowFactory(opts mygo.WindowOptions) WindowHandle {
	w := mygo.NewWindow(opts)
	if w == nil {
		return nil
	}
	return mygoWindowAdapter{w: w}
}

const windowRevealFailsafe = 200 * time.Millisecond

// scheduleWindowReveal 等待隐藏窗口完成首帧 GPU 渲染（OnReadyToShow）后再执行 reveal，
// 防止空透明窗提前上屏引发闪烁，并附带 200ms 兜底定时器与关闭清理。
// 若底层窗口句柄未实现 OnReadyToShow（如轻量单测替身），则同步立即执行 reveal。
func (p *Plugin) scheduleWindowReveal(win WindowHandle, alive func() bool, reveal func()) {
	if win == nil || reveal == nil {
		return
	}
	var fired atomic.Bool
	fireOnce := func() {
		if !fired.CompareAndSwap(false, true) {
			return
		}
		if alive != nil && !alive() {
			return
		}
		reveal()
	}
	rts, ok := win.(interface{ OnReadyToShow(func()) func() })
	if !ok {
		fireOnce()
		return
	}
	done := make(chan struct{})
	var stopDone atomic.Bool
	closeDone := func() {
		if stopDone.CompareAndSwap(false, true) {
			close(done)
		}
	}
	win.OnClosed(func() {
		fired.Store(true)
		closeDone()
	})
	rts.OnReadyToShow(func() {
		closeDone()
		fireOnce()
	})
	go func() {
		timer := time.NewTimer(windowRevealFailsafe)
		defer timer.Stop()
		select {
		case <-done:
		case <-p.lifeContext().Done():
		case <-timer.C:
			p.dispatch(fireOnce)
		}
	}()
}

// seedInitialHover 在首帧绘制前写入当前鼠标所在位置的图像像素坐标，
// 使首帧即直接抠亮指针下的目标窗口，避免「先整屏压暗 25% 再骤然抠亮」的闪烁。
func seedInitialHover(sess *captureSession, res *screencap.CaptureResult, bounds image.Rectangle) {
	if sess == nil || res == nil || res.Image == nil {
		return
	}
	var pt image.Point
	switch {
	case res.HasCursor:
		pt = res.Cursor
	case mygo.App.IsReady():
		cp := mygo.Screen.CursorScreenPoint()
		pt = image.Pt(cp.X, cp.Y)
	default:
		return
	}
	if !pt.In(bounds) {
		return
	}
	imgB := res.Image.Bounds()
	sx := float64(imgB.Dx()) / max(1.0, float64(bounds.Dx()))
	sy := float64(imgB.Dy()) / max(1.0, float64(bounds.Dy()))
	sess.hoverX = float32(float64(pt.X-bounds.Min.X) * sx)
	sess.hoverY = float32(float64(pt.Y-bounds.Min.Y) * sy)
	sess.hasHover = true
}

func overlayBoundsOff(got, want mygo.Rectangle) bool {
	diff := func(a, b int) int {
		if a > b {
			return a - b
		}
		return b - a
	}
	return diff(got.X, want.X) > 1 || diff(got.Y, want.Y) > 1 || diff(got.Width, want.Width) > 1 || diff(got.Height, want.Height) > 1
}

// computePinLogicalBounds 将选区图像像素矩形换算为屏幕全局逻辑坐标与尺寸，使钉图正好原地留在选区位置。
func computePinLogicalBounds(sess *captureSession, composedW, composedH int) mygo.Rectangle {
	if sess == nil || sess.res == nil || sess.res.Image == nil {
		return mygo.Rectangle{X: 100, Y: 100, Width: max(1, composedW), Height: max(1, composedH)}
	}
	imgB := sess.res.Image.Bounds()
	capB := sess.res.Bounds
	if capB.Empty() {
		capB = imgB
	}
	sel := sess.selection.Canon().Intersect(imgB)
	if sel.Empty() {
		return mygo.Rectangle{X: capB.Min.X, Y: capB.Min.Y, Width: max(1, composedW), Height: max(1, composedH)}
	}
	logPerImgX := float64(capB.Dx()) / max(1.0, float64(imgB.Dx()))
	logPerImgY := float64(capB.Dy()) / max(1.0, float64(imgB.Dy()))
	x := capB.Min.X + int(math.Round(float64(sel.Min.X)*logPerImgX))
	y := capB.Min.Y + int(math.Round(float64(sel.Min.Y)*logPerImgY))
	w := max(1, int(math.Round(float64(sel.Dx())*logPerImgX)))
	h := max(1, int(math.Round(float64(sel.Dy())*logPerImgY)))
	return mygo.Rectangle{X: x, Y: y, Width: w, Height: h}
}

func (p *Plugin) pinCurrentCapture(m locales.Messages, sess *captureSession) {
	_, composed, err := p.exportSessionPNG(sess)
	if err != nil || composed == nil {
		if err != nil {
			p.notifyToast(m.ShotFailedToast(err.Error()), true)
		}
		return
	}
	bmp := ui.NewBitmap(composed)
	at := computePinLogicalBounds(sess, composed.Bounds().Dx(), composed.Bounds().Dy())
	p.closeCaptureWindow()

	initX, initY := at.X, at.Y
	if initX == 0 && initY == 0 {
		// 规避 MyGo X==0 && Y==0 自动 Center:true
		initX = 1
	}

	var win WindowHandle
	opts := mygo.WindowOptions{
		Title:         "Plume Pin",
		X:             initX,
		Y:             initY,
		Width:         at.Width,
		Height:        at.Height,
		Hidden:        true,
		Frameless:     true,
		Transparent:   true,
		AlwaysOnTop:   true,
		Panel:         true,
		DisableResize: true,
		DisableShadow: false, // 保留系统浮层阴影，使白底截图在白底文档上仍清晰可辨
		SkipTaskbar:   true,
		Content: ui.View(func() {
			p.buildPinWindowView(bmp, func() {
				if win != nil {
					win.Close()
				}
			})
		}),
	}
	factory := p.resolveWinFactory()

	win = factory(opts)
	if win == nil {
		return
	}
	if cp, ok := win.(interface{ ConfigurePin(string) }); ok {
		cp.ConfigurePin(opts.Title)
	}
	if sb, ok := win.(interface{ SetBounds(mygo.Rectangle) }); ok {
		sb.SetBounds(at)
	} else if sp, ok := win.(interface{ SetPosition(int, int) }); ok {
		sp.SetPosition(at.X, at.Y)
	}
	pinID := p.pinSeq.Add(1)
	p.pinWins.Store(pinID, win)
	win.OnClosed(func() {
		p.pinWins.Delete(pinID)
	})
	p.scheduleWindowReveal(win, func() bool {
		_, exists := p.pinWins.Load(pinID)
		return exists
	}, func() {
		if si, ok := win.(interface{ ShowInactive() }); ok {
			si.ShowInactive()
		} else if sh, ok := win.(interface{ Show() }); ok {
			sh.Show()
		}
	})
}

func (p *Plugin) buildPinWindowView(bmp *ui.Bitmap, onClose func()) {
	c := ui.Current()
	pal := theme.Compute(true, s.RGB(59, 130, 246), 0.6)
	m := locales.In(c.Locale())
	reduced := p.reduceMotion()
	c.Root().Style(s.Background(s.Transparent))

	hoveredSig := ui.NewSignal(false)
	root := ui.Box().Key("shot-pin-root").Style(
		s.Width(s.Fill), s.Height(s.Fill), s.Overflow(s.Clip), s.Cursor(s.CursorGrab),
	).DragWindow()
	root.OnHover(hoveredSig.Set)
	root.OverlayShortcut(0, ui.KeyEscape, func() {
		if onClose != nil {
			onClose()
		}
	})
	root.Draw(func(painter *ui.Painter, r ui.Rect) {
		if bmp != nil {
			painter.ImageRegion(bmp, ui.Rect{}, r, ui.ImageOptions{})
		}
		// 图最外圈 1px 淡白内描边（对齐旧版 .shot-pinned-image outline: 1px solid rgb(255 255 255 / 0.16)）
		painter.Border(ui.Rect{X: r.X + 0.5, Y: r.Y + 0.5, W: max(float32(0), r.W-1), H: max(float32(0), r.H-1)}, s.RGBA(255, 255, 255, 0.16), 1, 0)
	})
	root.Children(func() {
		ui.Show(hoveredSig, func() {
			closeBtn := ui.ButtonBase().Key("shot-pin-close").Group().Style(
				s.Position(s.Absolute), s.Top(6), s.Right(6),
				s.Width(24), s.Height(24), s.Radius(12),
				s.Align(s.Center), s.Justify(s.Center),
				s.Background(s.RGBA(0, 0, 0, 0.65)),
				s.Hover(s.Background(s.RGBA(0, 0, 0, 0.85))),
				s.BorderWidth(1), s.BorderColor(s.RGBA(255, 255, 255, 0.20)),
				s.Shadow(s.BoxShadow{Y: 4, Blur: 12, Color: s.RGBA(0, 0, 0, 0.35)}),
				s.Cursor(s.CursorPointer),
			).Label(m.ShotPinnedClose())
			pal.Hover(closeBtn)
			closeBtn.Children(func() {
				action.AnimatedIconGroup("shot-pin-close-ico", icons.Close, 13, s.RGB(255, 255, 255), reduced)
			})
			closeBtn.OnClick(func() {
				if onClose != nil {
					onClose()
				}
			})
		})
	})
}
