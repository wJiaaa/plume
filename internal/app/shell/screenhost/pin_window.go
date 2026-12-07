// pin_window.go 实现按插件隔离管理的桌面无边框置顶贴图小窗（screen.pin/open|close|close_all）。
package screenhost

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/draw"
	_ "image/jpeg"
	_ "image/png"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/infra/locales"
	"plume/internal/plugin/runtime/capext"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// OpenPin 读取 media:// 图像并在桌面指定逻辑位置打开一张无边框置顶贴图窗口。
func (s *Service) OpenPin(ctx context.Context, pluginID string, req capext.ScreenPinOpenRequest) (string, error) {
	if s == nil {
		return "", pluginapi.NewError(pluginapi.CodeProcessExited, "screenhost unavailable")
	}
	if s.cfg.ReadMedia == nil {
		return "", pluginapi.NewError(pluginapi.CodeUnsupported, "media store unavailable")
	}
	_, raw, err := s.cfg.ReadMedia(ctx, req.MediaRef)
	if err != nil {
		return "", err
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return "", pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid image data for screen.pin")
	}
	nrgba := toNRGBA(img)
	w, h := req.Width, req.Height
	if w <= 0 {
		w = max(1, nrgba.Bounds().Dx())
	}
	if h <= 0 {
		h = max(1, nrgba.Bounds().Dy())
	}
	at := mygo.Rectangle{X: req.X, Y: req.Y, Width: w, Height: h}
	title := strings.TrimSpace(req.Title)
	if title == "" {
		title = "Plume Pin"
	}
	pinID := fmt.Sprintf("pin-%d", s.pinSeq.Add(1))
	done := make(chan bool, 1)
	s.postUI(func() {
		ok := s.openPinWindowOnUI(pluginID, pinID, title, nrgba, at)
		done <- ok
	})
	select {
	case ok := <-done:
		if !ok {
			return "", pluginapi.NewError(pluginapi.CodeHandlerError, "failed to create pin window")
		}
		return pinID, nil
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

// ClosePin 关闭指定插件拥有的单个贴图窗口。
func (s *Service) ClosePin(_ context.Context, pluginID, pinID string) error {
	if s == nil {
		return nil
	}
	v, ok := s.pinWins.Load(pinID)
	if !ok {
		return nil
	}
	entry, _ := v.(pinEntry)
	if entry.pluginID != strings.TrimSpace(pluginID) {
		return pluginapi.NewError(pluginapi.CodePermissionDenied, "pin belongs to another plugin")
	}
	s.pinWins.Delete(pinID)
	if entry.win != nil {
		s.postUI(func() { entry.win.Close() })
	}
	return nil
}

// CloseAllPins 关闭指定插件拥有的全部桌面贴图窗口。
func (s *Service) CloseAllPins(_ context.Context, pluginID string) error {
	if s == nil {
		return nil
	}
	pid := strings.TrimSpace(pluginID)
	var toClose []WindowHandle
	s.pinWins.Range(func(k, v any) bool {
		if entry, ok := v.(pinEntry); ok && entry.pluginID == pid {
			s.pinWins.Delete(k)
			if entry.win != nil {
				toClose = append(toClose, entry.win)
			}
		}
		return true
	})
	if len(toClose) > 0 {
		s.postUI(func() {
			for _, w := range toClose {
				w.Close()
			}
		})
	}
	return nil
}

func (s *Service) closeAllPinsAny() {
	var toClose []WindowHandle
	s.pinWins.Range(func(k, v any) bool {
		s.pinWins.Delete(k)
		if entry, ok := v.(pinEntry); ok && entry.win != nil {
			toClose = append(toClose, entry.win)
		}
		return true
	})
	for _, w := range toClose {
		w.Close()
	}
}

func (s *Service) openPinWindowOnUI(pluginID, pinID, title string, img *image.NRGBA, at mygo.Rectangle) bool {
	bmp := ui.NewBitmap(img)
	initX, initY := at.X, at.Y
	if initX == 0 && initY == 0 {
		// 规避 MyGo X==0 && Y==0 自动 Center:true。
		initX = 1
	}

	var win WindowHandle
	opts := mygo.WindowOptions{
		Title:         title,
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
		DisableShadow: false,
		SkipTaskbar:   true,
		Content: ui.View(func(c *ui.Context) {
			buildPinWindowView(c, bmp, func() {
				if win != nil {
					win.Close()
				}
			})
		}),
	}
	win = s.cfg.WindowFactory(opts)
	if win == nil {
		return false
	}
	if cp, ok := win.(interface{ ConfigurePin(string) }); ok {
		cp.ConfigurePin(opts.Title)
	}
	if sb, ok := win.(interface{ SetBounds(mygo.Rectangle) }); ok {
		sb.SetBounds(at)
	} else if sp, ok := win.(interface{ SetPosition(int, int) }); ok {
		sp.SetPosition(at.X, at.Y)
	}
	s.pinWins.Store(pinID, pinEntry{pluginID: strings.TrimSpace(pluginID), win: win})
	win.OnClosed(func() {
		s.pinWins.Delete(pinID)
	})
	s.scheduleWindowReveal(win, func() bool {
		_, exists := s.pinWins.Load(pinID)
		return exists
	}, func() {
		if si, ok := win.(interface{ ShowInactive() }); ok {
			si.ShowInactive()
		} else if sh, ok := win.(interface{ Show() }); ok {
			sh.Show()
		}
	})
	return true
}

func buildPinWindowView(c *ui.Context, bmp *ui.Bitmap, onClose func()) {
	pal := theme.Compute(true, ui.RGB(59, 130, 246), 0.6)
	m := locales.In(c.Locale())
	c.Root().Background(ui.Transparent)

	root := ui.Box(c.Key("shot-pin-root")).Fill().Clip().DragWindow().Cursor(ui.CursorGrab)
	if root.OverlayShortcut(0, ui.KeyEscape) {
		if onClose != nil {
			onClose()
		}
		return
	}
	hovered := root.Hovered()
	root.Draw(func(painter *ui.Painter, r ui.Rect) {
		if bmp != nil {
			painter.ImageRegion(bmp, ui.Rect{}, r, ui.ImageOptions{})
		}
		painter.Stroke(ui.Rect{X: r.X + 0.5, Y: r.Y + 0.5, W: max(float32(0), r.W-1), H: max(float32(0), r.H-1)}, ui.RGBA(255, 255, 255, 0.16), 0, 1)
	})
	root.Children(func() {
		if hovered {
			closeBtn := ui.ButtonBase(c.Key("shot-pin-close")).Absolute().Top(6).Right(6).
				Size(24, 24).Radius(12).Center().
				Border(1, ui.RGBA(255, 255, 255, 0.20)).Shadow(0, 4, 12, 0, ui.RGBA(0, 0, 0, 0.35)).
				Cursor(ui.CursorPointer).Label(m.ShotPinnedClose())
			bg := ui.RGBA(0, 0, 0, 0.65)
			if closeBtn.Hovered() {
				bg = ui.RGBA(0, 0, 0, 0.85)
			}
			pal.Hover(closeBtn.Background(bg))
			closeBtn.Children(func() {
				ui.Icon(c, icons.Close).Size(13, 13).TextColor(ui.RGB(255, 255, 255))
			})
			closeBtn.OnClick(func() {
				if onClose != nil {
					onClose()
				}
			})
		}
	})
}

func toNRGBA(src image.Image) *image.NRGBA {
	if n, ok := src.(*image.NRGBA); ok {
		return n
	}
	b := src.Bounds()
	dst := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(dst, dst.Bounds(), src, b.Min, draw.Src)
	return dst
}
