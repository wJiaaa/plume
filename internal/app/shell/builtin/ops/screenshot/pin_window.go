// pin_window.go 实现置顶钉图小窗（Frameless + AlwaysOnTop + Panel）：
// 支持整窗拖拽移动（DragWindow）与按 Esc 键或点击悬停关闭钮随时关闭。
package screenshot

import (
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type mygoWindowAdapter struct{ w *mygo.Window }

func (a mygoWindowAdapter) Close()                    { a.w.Close() }
func (a mygoWindowAdapter) Focus()                    { a.w.Focus() }
func (a mygoWindowAdapter) OnClosed(fn func()) func() { return a.w.OnClosed(fn) }
func (a mygoWindowAdapter) SetBounds(r mygo.Rectangle) {
	a.w.SetBounds(r)
}
func (a mygoWindowAdapter) SetPosition(x, y int) {
	a.w.SetPosition(x, y)
}

func defaultWindowFactory(opts mygo.WindowOptions) WindowHandle {
	w := mygo.NewWindow(opts)
	if w == nil {
		return nil
	}
	return mygoWindowAdapter{w: w}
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
	w := min(960, max(160, composed.Bounds().Dx()))
	h := min(720, max(120, composed.Bounds().Dy()))
	p.closeCaptureWindow()

	var win WindowHandle
	opts := mygo.WindowOptions{
		Title:         "Plume Pin",
		Width:         w,
		Height:        h,
		Frameless:     true,
		AlwaysOnTop:   true,
		Panel:         true,
		DisableResize: true,
		SkipTaskbar:   true,
		CornerRadius:  10,
		Content: ui.View(func(c *ui.Context) {
			p.buildPinWindowView(c, bmp, func() {
				if win != nil {
					win.Close()
				}
			})
		}),
	}
	p.mu.RLock()
	factory := p.winFactory
	if factory == nil {
		factory = defaultWindowFactory
	}
	p.mu.RUnlock()

	win = factory(opts)
	if win == nil {
		return
	}
	p.mu.Lock()
	p.pinWins = append(p.pinWins, win)
	p.mu.Unlock()
	win.OnClosed(func() {
		p.removePinWindow(win)
	})
}

func (p *Plugin) removePinWindow(target WindowHandle) {
	p.mu.Lock()
	defer p.mu.Unlock()
	kept := make([]WindowHandle, 0, len(p.pinWins))
	for _, w := range p.pinWins {
		if w != target {
			kept = append(kept, w)
		}
	}
	p.pinWins = kept
}

func (p *Plugin) buildPinWindowView(c *ui.Context, bmp *ui.Bitmap, onClose func()) {
	pal := theme.Compute(true, ui.RGB(59, 130, 246), 0.6)
	m := locales.In(c.Locale())

	root := ui.Box(c.Key("shot-pin-root")).Fill().Radius(10).Border(1, pal.LineFloat).
		Background(pal.Shell).Clip().DragWindow().Tooltip(m.ShotPinTooltip())
	if root.OverlayShortcut(0, ui.KeyEscape) {
		if onClose != nil {
			onClose()
		}
		return
	}
	hovered := root.Hovered()
	root.Children(func() {
		if bmp != nil {
			ui.Image(c.Key("shot-pin-img"), bmp).Absolute().Fill().Fit(ui.Contain)
		}
		if hovered {
			closeBtn := ui.ButtonBase(c.Key("shot-pin-close")).Absolute().Top(8).Right(8).
				Size(24, 24).Radius(12).Center().Background(ui.RGBA(18, 18, 22, 0.78)).
				Border(1, ui.RGBA(255, 255, 255, 0.2)).Cursor(ui.CursorPointer).Label(m.ShotActionCancel())
			closeBtn.Children(func() {
				ui.Icon(c, icons.Close).Size(12, 12).TextColor(ui.RGB(255, 255, 255))
			})
			closeBtn.OnClick(func() {
				if onClose != nil {
					onClose()
				}
			})
		}
	})
}
