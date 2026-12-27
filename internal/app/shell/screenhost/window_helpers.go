// window_helpers.go 实现 screenhost 的原生窗口工厂、macOS 句柄面板提权、首帧就绪显窗、初始指针定位与居中穿透确认浮卡。
package screenhost

import (
	"fmt"
	"image"
	"log"
	"runtime"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	st "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/platform/screencap"
)

const windowRevealFailsafe = 200 * time.Millisecond

var _ WindowHandle = (*mygo.Window)(nil)

type nativeHandleProvider interface {
	NativeHandle() uintptr
}

func defaultWindowFactory(opts mygo.WindowOptions) WindowHandle {
	w := mygo.NewWindow(opts)
	if w == nil {
		return nil
	}
	return w
}

func configureOverlayWindow(win WindowHandle) error {
	return applyNativePanelConfigForGOOS(runtime.GOOS, win, "overlay", screencap.ElevateScreenOverlay)
}

func configurePinWindow(win WindowHandle) error {
	return applyNativePanelConfigForGOOS(runtime.GOOS, win, "pin", screencap.ConfigurePinWindow)
}

func applyNativePanelConfigForGOOS(goos string, win WindowHandle, kind string, apply func(uintptr) bool) error {
	if goos != "darwin" || win == nil || apply == nil {
		return nil
	}
	provider, ok := win.(nativeHandleProvider)
	if !ok {
		return nil
	}
	handle := provider.NativeHandle()
	if handle == 0 {
		return fmt.Errorf("%s window native handle is zero; macOS panel configuration skipped", kind)
	}
	if !apply(handle) {
		return fmt.Errorf("%s window macOS panel configuration failed for handle=0x%x", kind, handle)
	}
	return nil
}

func (s *Service) openOverlayToastWindow(toast *overlayToast, hold time.Duration) {
	if old := s.toastWin.Swap(nil); old != nil && old.win != nil {
		old.win.Close()
	}
	winW, winH := 220, 180
	if toast.failed || toast.detail != "" {
		winW, winH = 560, 220
	}
	opts := mygo.WindowOptions{
		Title:         "Plume Overlay Toast",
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
		Content: ui.View(func() {
			if s.cfg.BindMotion != nil {
				s.cfg.BindMotion(ui.Current())
			}
			ui.Current().Root().Style(st.Background(st.Transparent))
			ui.Box().Key("screenhost-toast-root").Style(st.Width(st.Fill), st.Height(st.Fill)).IgnoreInput(true).Children(func() {
				buildOverlayToastCard(toast)
			})
		}),
	}
	win := s.cfg.WindowFactory(opts)
	if win == nil {
		return
	}
	ref := &windowHandleRef{win: win}
	s.toastWin.Store(ref)
	win.OnClosed(func() {
		s.toastWin.CompareAndSwap(ref, nil)
	})
	if err := configureOverlayWindow(win); err != nil {
		log.Printf("screenhost: %v", err)
	}
	if pt, ok := win.(interface{ SetIgnoreMouseEvents(bool) }); ok {
		pt.SetIgnoreMouseEvents(true)
	}
	s.scheduleWindowReveal(win, func() bool { return s.toastWin.Load() == ref }, func() {
		if si, ok := win.(interface{ ShowInactive() }); ok {
			si.ShowInactive()
		} else if sh, ok := win.(interface{ Show() }); ok {
			sh.Show()
		}
	})
	go func() {
		timer := time.NewTimer(hold)
		defer timer.Stop()
		select {
		case <-timer.C:
			s.postUI(func() {
				if s.toastWin.CompareAndSwap(ref, nil) {
					win.Close()
				}
			})
		case <-s.lifeContext().Done():
		}
	}()
}

func (s *Service) scheduleWindowReveal(win WindowHandle, alive func() bool, reveal func()) {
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
		case <-s.lifeContext().Done():
		case <-timer.C:
			s.postUI(fireOnce)
		}
	}()
}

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
	sess.hoverX, sess.hoverY = clampImagePoint(
		float64(imgB.Min.X)+float64(pt.X-bounds.Min.X)*sx,
		float64(imgB.Min.Y)+float64(pt.Y-bounds.Min.Y)*sy,
		imgB,
	)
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
