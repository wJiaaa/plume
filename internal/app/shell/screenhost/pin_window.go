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
	"log"
	"strings"
	"sync/atomic"

	"github.com/egoist/mygo"
	st "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/infra/locales"
	"plume/internal/plugin/runtime/capext"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// OpenPin 读取 media:// 图像并在桌面指定逻辑位置打开一张无边框置顶贴图窗口。
func (s *Service) OpenPin(ctx context.Context, pluginID string, req capext.ScreenPinOpenRequest) (string, error) {
	if s == nil {
		return "", pluginapi.NewError(pluginapi.CodeProcessExited, "screenhost unavailable")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	lifeCtx := s.lifeContext()
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if err := lifeCtx.Err(); err != nil {
		return "", err
	}
	title, nrgba, at, err := s.loadPinSpec(ctx, req)
	if err != nil {
		return "", err
	}
	pinID := fmt.Sprintf("pin-%d", s.pinSeq.Add(1))
	if err := s.openPinAndWait(ctx, lifeCtx, pluginID, pinID, title, nrgba, at); err != nil {
		return "", err
	}
	return pinID, nil
}

func (s *Service) loadPinSpec(ctx context.Context, req capext.ScreenPinOpenRequest) (string, *image.NRGBA, mygo.Rectangle, error) {
	if s.cfg.ReadMedia == nil {
		return "", nil, mygo.Rectangle{}, pluginapi.NewError(pluginapi.CodeUnsupported, "media store unavailable")
	}
	_, raw, err := s.cfg.ReadMedia(ctx, req.MediaRef)
	if err != nil {
		return "", nil, mygo.Rectangle{}, err
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return "", nil, mygo.Rectangle{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid image data for screen.pin")
	}
	nrgba := toNRGBA(img)
	w, h := req.Width, req.Height
	if w <= 0 {
		w = max(1, nrgba.Bounds().Dx())
	}
	if h <= 0 {
		h = max(1, nrgba.Bounds().Dy())
	}
	title := strings.TrimSpace(req.Title)
	if title == "" {
		title = "Plume Pin"
	}
	return title, nrgba, mygo.Rectangle{X: req.X, Y: req.Y, Width: w, Height: h}, nil
}

func (s *Service) openPinAndWait(
	ctx, lifeCtx context.Context,
	pluginID, pinID, title string,
	nrgba *image.NRGBA,
	at mygo.Rectangle,
) error {
	done := make(chan bool, 1)
	var execState atomic.Int32 // 0=pending, 1=running, 2=canceled
	s.postUI(func() {
		if !execState.CompareAndSwap(0, 1) {
			return
		}
		if ctx.Err() != nil || lifeCtx.Err() != nil {
			done <- false
			return
		}
		ok := s.openPinWindowOnUI(ctx, lifeCtx, pluginID, pinID, title, nrgba, at)
		if ok && (ctx.Err() != nil || lifeCtx.Err() != nil) {
			// 因为窗体刚创建完成时调用方或宿主可能已取消，所以在当前 UI 线程立即回收避免孤儿贴图窗。
			if v, loaded := s.pinWins.LoadAndDelete(pinID); loaded {
				if entry, valid := v.(pinEntry); valid && entry.win != nil {
					entry.win.Close()
				}
			}
			done <- false
			return
		}
		done <- ok
	})
	select {
	case ok := <-done:
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := lifeCtx.Err(); err != nil {
			return err
		}
		if !ok {
			return pluginapi.NewError(pluginapi.CodeHandlerError, "failed to create pin window")
		}
		return nil
	case <-ctx.Done():
		execState.CompareAndSwap(0, 2)
		return ctx.Err()
	case <-lifeCtx.Done():
		execState.CompareAndSwap(0, 2)
		return lifeCtx.Err()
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

func (s *Service) openPinWindowOnUI(ctx, lifeCtx context.Context, pluginID, pinID, title string, img *image.NRGBA, at mygo.Rectangle) bool {
	if ctx != nil && ctx.Err() != nil {
		return false
	}
	if lifeCtx != nil && lifeCtx.Err() != nil {
		return false
	}
	bmp := ui.NewBitmap(img)
	pos := mygo.Point{X: at.X, Y: at.Y}
	var win WindowHandle
	opts := mygo.WindowOptions{
		Title:         title,
		Position:      &pos,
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
		Content: ui.View(func() {
			if s.cfg.BindMotion != nil {
				s.cfg.BindMotion(ui.Current())
			}
			if s.cfg.UsePointerCursor != nil {
				theme.BindNative(theme.AttachPointerCursor(ui.NewMemo(s.cfg.UsePointerCursor)))
			}
			buildPinWindowView(bmp, func() {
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
	if err := configurePinWindow(win); err != nil {
		log.Printf("screenhost: %v", err)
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
		if gb, ok := win.(interface{ Bounds() mygo.Rectangle }); ok {
			if sb, ok := win.(interface{ SetBounds(mygo.Rectangle) }); ok {
				if overlayBoundsOff(gb.Bounds(), at) {
					sb.SetBounds(at)
				}
			}
		}
		if si, ok := win.(interface{ ShowInactive() }); ok {
			si.ShowInactive()
		} else if sh, ok := win.(interface{ Show() }); ok {
			sh.Show()
		}
		if gb, ok := win.(interface{ Bounds() mygo.Rectangle }); ok {
			if sb, ok := win.(interface{ SetBounds(mygo.Rectangle) }); ok {
				if overlayBoundsOff(gb.Bounds(), at) {
					sb.SetBounds(at)
				}
			}
		}
	})
	return true
}

func buildPinWindowView(bmp *ui.Bitmap, onClose func()) {
	c := ui.Current()
	palReader := theme.Reader()
	c.Root().Style(st.Background(st.Transparent))

	hovered := ui.NewSignal(false)
	root := ui.Box().Key("shot-pin-root").Style(
		st.Width(st.Fill), st.Height(st.Fill), st.Overflow(st.Clip), st.Cursor(st.CursorGrab),
	).DragWindow().OnHover(hovered.Set)
	root.OverlayShortcut(0, ui.KeyEscape, func() {
		if onClose != nil {
			onClose()
		}
	})
	root.Draw(func(painter *ui.Painter, r ui.Rect) {
		if bmp != nil {
			painter.ImageRegion(bmp, ui.Rect{}, r, ui.ImageOptions{})
		}
		painter.Border(ui.Rect{X: r.X + 0.5, Y: r.Y + 0.5, W: max(float32(0), r.W-1), H: max(float32(0), r.H-1)}, st.RGBA(255, 255, 255, 0.16), 1, 0)
	})
	root.Children(func() {
		ui.Show(hovered, func() {
			primitive.ClickableBox(primitive.ClickableBoxSpec{
				Key:          "shot-pin-close",
				Label:        locales.ShotPinnedClose,
				Tone:         primitive.ToneBare,
				CustomRadius: 12,
				Width:        24,
				Height:       24,
				Align:        st.Center,
				Justify:      st.Center,
				ExtraStyle: []st.Attr{
					st.Position(st.Absolute), st.Top(6), st.Right(6),
					st.Background(st.RGBA(0, 0, 0, 0.65)),
					st.Hover(st.Background(st.RGBA(0, 0, 0, 0.85))),
					st.BorderWidth(1), st.BorderColor(st.RGBA(255, 255, 255, 0.20)),
					st.Shadow(st.BoxShadow{Y: 4, Blur: 12, Color: st.RGBA(0, 0, 0, 0.35)}),
					theme.HoverOf(palReader),
				},
				OnClick: func() {
					if onClose != nil {
						onClose()
					}
				},
				Children: func(_ primitive.InteractiveState) {
					ui.Icon(icons.Close).Style(st.Width(13), st.Height(13), st.TextColor(st.RGB(255, 255, 255)))
				},
			})
		})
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
