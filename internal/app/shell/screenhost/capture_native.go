// capture_native.go 直连 MyGo 官方 plugins/screencapture 实现全平台唯一抓屏与窗口枚举链路
// （macOS ScreenCaptureKit、Windows.Graphics.Capture、Linux xdg-desktop-portal + PipeWire），零旧实现回退。
package screenhost

import (
	"context"
	"errors"
	"image"
	"image/draw"
	"math"
	"runtime"
	"strings"
	"sync"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/screencapture"

	"plume/internal/infra/platform/screencap"
)

const minCaptureWindowSide = 60

type captureDisplayTarget struct {
	displayID int64
	bounds    image.Rectangle
	scale     float64
	cursor    image.Point
	hasCursor bool
}

type nativeCaptureDeps struct {
	goos          string
	activeDisplay func() (captureDisplayTarget, bool)
	capture       func(ctx context.Context, src screencapture.Source, opts screencapture.Options) (*image.RGBA, error)
	listWindows   func(ctx context.Context) ([]screencapture.Window, error)
}

func defaultNativeCaptureDeps() nativeCaptureDeps {
	return nativeCaptureDeps{
		goos:          runtime.GOOS,
		activeDisplay: activeDisplayForCapture,
		capture:       screencapture.Capture,
		listWindows:   screencapture.Windows,
	}
}

// captureScreenNative 通过官方 MyGo plugins/screencapture 执行单轨跨平台抓屏与顶层窗口枚举。
func captureScreenNative(ctx context.Context) (*screencap.CaptureResult, error) {
	return captureScreenWithDeps(ctx, defaultNativeCaptureDeps())
}

func captureScreenWithDeps(ctx context.Context, deps nativeCaptureDeps) (*screencap.CaptureResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if deps.capture == nil {
		return nil, errors.ErrUnsupported
	}
	var (
		src        screencapture.Source
		target     captureDisplayTarget
		hasDisplay bool
	)
	if deps.goos != "linux" && deps.activeDisplay != nil {
		target, hasDisplay = deps.activeDisplay()
		if hasDisplay && target.displayID != 0 {
			src = screencapture.DisplaySource(target.displayID)
		}
	}
	// 并发执行抓屏与顶层窗口枚举，避免 macOS 串行等待两轮 SCShareableContent 系统 IPC 放大冻屏延迟；
	// 抓屏失败时立即取消窗口枚举子上下文，不拖慢错误返回。
	var (
		rawImg *image.RGBA
		capErr error
		wins   []screencap.WindowRect
		wg     sync.WaitGroup
	)
	listCtx, cancelList := context.WithCancel(ctx)
	defer cancelList()
	if deps.listWindows != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if scWins, wErr := deps.listWindows(listCtx); wErr == nil {
				wins = convertCaptureWindows(scWins)
			}
		}()
	}
	rawImg, capErr = deps.capture(ctx, src, screencapture.Options{HideCursor: true})
	if capErr != nil {
		cancelList()
	}
	wg.Wait()
	if capErr != nil {
		return nil, capErr
	}
	nrgba := rgbaToNRGBA(rawImg)
	if nrgba == nil {
		return nil, errors.New("screencapture: empty image")
	}
	return buildNativeCaptureResult(nrgba, target, hasDisplay, wins), nil
}

func activeDisplayForCapture() (target captureDisplayTarget, ok bool) {
	// macOS 优先走 L0 只读指针选屏原语，确保多屏接缝与边缘光标钳制精确对齐且不依赖窗口循环。
	if d, found := screencap.ActiveDisplay(); found && !d.Bounds.Empty() {
		return captureDisplayTarget{
			displayID: int64(d.DisplayID),
			bounds:    d.Bounds,
			cursor:    d.Cursor,
			hasCursor: d.HasCursor,
		}, true
	}
	// mygo.Screen 在无头单测未启动 mygo.App 时会 panic，捕获后安全降级为零 Source 抓主屏。
	defer func() {
		if recover() != nil {
			target, ok = captureDisplayTarget{}, false
		}
	}()
	cursor := mygo.Screen.CursorScreenPoint()
	disp := mygo.Screen.DisplayNearestPoint(cursor)
	if disp.Bounds.Width <= 0 || disp.Bounds.Height <= 0 {
		disp = mygo.Screen.PrimaryDisplay()
	}
	if disp.Bounds.Width <= 0 || disp.Bounds.Height <= 0 {
		return captureDisplayTarget{}, false
	}
	return captureDisplayTarget{
		displayID: disp.ID,
		bounds: image.Rect(
			disp.Bounds.X,
			disp.Bounds.Y,
			disp.Bounds.X+disp.Bounds.Width,
			disp.Bounds.Y+disp.Bounds.Height,
		),
		scale:     disp.ScaleFactor,
		cursor:    image.Pt(cursor.X, cursor.Y),
		hasCursor: true,
	}, true
}

func buildNativeCaptureResult(
	nrgba *image.NRGBA,
	target captureDisplayTarget,
	hasDisplay bool,
	wins []screencap.WindowRect,
) *screencap.CaptureResult {
	imgB := nrgba.Bounds()
	bounds := imgB
	scale := 1.0
	if hasDisplay && !target.bounds.Empty() {
		bounds = target.bounds
		if target.scale > 0 {
			scale = target.scale
		} else {
			scale = computeCaptureScale(bounds.Dx(), bounds.Dy(), imgB.Dx(), imgB.Dy())
		}
	}
	res := &screencap.CaptureResult{
		Image:   nrgba,
		Bounds:  bounds,
		Scale:   scale,
		Windows: wins,
	}
	if hasDisplay && target.hasCursor {
		res.Cursor = target.cursor
		res.HasCursor = true
	}
	return res
}

func computeCaptureScale(logicalW, logicalH, imgW, imgH int) float64 {
	scaleX, scaleY := 1.0, 1.0
	if logicalW > 0 && imgW > 0 {
		scaleX = float64(imgW) / float64(logicalW)
	}
	if logicalH > 0 && imgH > 0 {
		scaleY = float64(imgH) / float64(logicalH)
	}
	if scaleX <= 0 || math.IsNaN(scaleX) || math.IsInf(scaleX, 0) {
		scaleX = 1.0
	}
	if scaleY <= 0 || math.IsNaN(scaleY) || math.IsInf(scaleY, 0) {
		scaleY = 1.0
	}
	return (scaleX + scaleY) / 2.0
}

func convertCaptureWindows(src []screencapture.Window) []screencap.WindowRect {
	if len(src) == 0 {
		return nil
	}
	out := make([]screencap.WindowRect, 0, len(src))
	for _, w := range src {
		if w.Bounds.Width < minCaptureWindowSide || w.Bounds.Height < minCaptureWindowSide {
			continue
		}
		if isOwnCaptureOverlayTitle(w.Title) {
			continue
		}
		out = append(out, screencap.WindowRect{
			ID:     w.ID,
			Title:  w.Title,
			Owner:  w.App,
			Bounds: image.Rect(w.Bounds.X, w.Bounds.Y, w.Bounds.X+w.Bounds.Width, w.Bounds.Y+w.Bounds.Height),
		})
	}
	return out
}

func isOwnCaptureOverlayTitle(title string) bool {
	trimmed := strings.TrimSpace(title)
	return trimmed == "Plume Screen Capture" || trimmed == "Plume Overlay Toast"
}

func rgbaToNRGBA(src *image.RGBA) *image.NRGBA {
	if src == nil {
		return nil
	}
	b := src.Bounds()
	// MyGo screencapture 交付的屏幕帧均为全不透明 sRGB（A=0xff）且下游严格只读，
	// 零起点且不透明时直接零拷贝共享底层字节切片，省去 4K/5K 约 32MB 逐像素重拷贝。
	if b.Min == (image.Point{}) && src.Opaque() {
		return &image.NRGBA{Pix: src.Pix, Stride: src.Stride, Rect: b}
	}
	dst := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(dst, dst.Bounds(), src, b.Min, draw.Src)
	return dst
}
