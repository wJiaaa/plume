// capture_native_test.go 验证官方 plugins/screencapture 单轨适配器的显示器/光标映射、
// 单轨选屏、隐藏光标选项、面板句柄提权错误处理、窗口定位选项与 Linux portal 路径。
package screenhost

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/screencapture"

	"plume/internal/infra/platform/screencap"
	"plume/internal/plugin/runtime/capext"
)

func TestCaptureScreenNativeDisplayCursorAndWindowFiltering(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 400, 200))
	img.SetRGBA(10, 20, color.RGBA{R: 12, G: 34, B: 56, A: 255})

	var gotSrc screencapture.Source
	var gotOpts screencapture.Options
	res, err := captureScreenWithDeps(context.Background(), nativeCaptureDeps{
		goos: "darwin",
		activeDisplay: func() (captureDisplayTarget, bool) {
			return captureDisplayTarget{
				displayID: 42,
				bounds:    image.Rect(100, 50, 300, 150),
				cursor:    image.Pt(140, 80),
				hasCursor: true,
			}, true
		},
		capture: func(_ context.Context, src screencapture.Source, opts screencapture.Options) (*image.RGBA, error) {
			gotSrc = src
			gotOpts = opts
			return img, nil
		},
		listWindows: func(context.Context) ([]screencapture.Window, error) {
			return []screencapture.Window{
				{ID: 1, Title: "Plume Screen Capture", App: "Plume", Bounds: mygo.Rectangle{X: 0, Y: 0, Width: 800, Height: 600}},
				{ID: 2, Title: "Plume Overlay Toast", App: "Plume", Bounds: mygo.Rectangle{X: 20, Y: 20, Width: 240, Height: 90}},
				{ID: 3, Title: "Tiny", App: "Helper", Bounds: mygo.Rectangle{X: 10, Y: 10, Width: 20, Height: 20}},
				{ID: 4, Title: "Editor", App: "Code", Bounds: mygo.Rectangle{X: 120, Y: 60, Width: 500, Height: 400}},
			}, nil
		},
	})
	if err != nil {
		t.Fatalf("captureScreenWithDeps failed: %v", err)
	}
	if !gotOpts.HideCursor {
		t.Fatal("定格抓屏必须设置 HideCursor=true，避免冻结旧光标")
	}
	if gotSrc.ID() != 42 || gotSrc.IsWindow() {
		t.Fatalf("应按当前光标所在显示器 ID=42 抓取，got=%+v", gotSrc)
	}
	if res.Bounds != image.Rect(100, 50, 300, 150) || res.Scale != 2.0 || !res.HasCursor || res.Cursor != image.Pt(140, 80) {
		t.Fatalf("显示坐标与光标映射异常：%+v", res)
	}
	if c := res.Image.NRGBAAt(10, 20); c != (color.NRGBA{R: 12, G: 34, B: 56, A: 255}) {
		t.Fatalf("RGBA->NRGBA 像素转换异常：%v", c)
	}
	if len(res.Windows) != 1 || res.Windows[0].ID != 4 || res.Windows[0].Owner != "Code" {
		t.Fatalf("应过滤自身覆盖窗/浮卡与过小辅助窗，仅保留业务窗：%v", res.Windows)
	}
}

func TestCaptureScreenNativePropagatesErrorsAndSupportsLinuxPortal(t *testing.T) {
	_, err := captureScreenWithDeps(context.Background(), nativeCaptureDeps{
		goos: "darwin",
		capture: func(context.Context, screencapture.Source, screencapture.Options) (*image.RGBA, error) {
			return nil, screencapture.ErrDenied
		},
	})
	if !errors.Is(err, screencapture.ErrDenied) {
		t.Fatalf("ErrDenied 必须直接返回：err=%v", err)
	}

	boom := errors.New("stream unavailable")
	_, err = captureScreenWithDeps(context.Background(), nativeCaptureDeps{
		goos: "windows",
		capture: func(context.Context, screencapture.Source, screencapture.Options) (*image.RGBA, error) {
			return nil, boom
		},
	})
	if !errors.Is(err, boom) {
		t.Fatalf("单轨实现失败时必须直接暴露错误（零静默回退）：err=%v", err)
	}

	// Linux 使用零 Source 并容忍 Windows() 返回 ErrUnsupported。
	var linuxSrc screencapture.Source
	linuxRes, linuxErr := captureScreenWithDeps(context.Background(), nativeCaptureDeps{
		goos: "linux",
		capture: func(_ context.Context, src screencapture.Source, _ screencapture.Options) (*image.RGBA, error) {
			linuxSrc = src
			return image.NewRGBA(image.Rect(0, 0, 32, 24)), nil
		},
		listWindows: func(context.Context) ([]screencapture.Window, error) {
			return nil, errors.ErrUnsupported
		},
	})
	if linuxErr != nil || linuxRes == nil || linuxSrc.ID() != 0 || len(linuxRes.Windows) != 0 {
		t.Fatalf("Linux portal 抓屏应零 Source 成功并忽略不支持的窗口枚举：res=%+v err=%v src=%+v", linuxRes, linuxErr, linuxSrc)
	}
}

func TestResolveActiveDisplaySingleTrackAcrossMacSeamAndWindows(t *testing.T) {
	displays := []mygo.Display{
		{ID: 101, Bounds: mygo.Rectangle{X: 0, Y: 0, Width: 1440, Height: 900}, ScaleFactor: 2, Primary: true},
		{ID: 103, Bounds: mygo.Rectangle{X: 1440, Y: 100, Width: 1920, Height: 1080}, ScaleFactor: 1.5},
	}

	// macOS：双屏接缝亚像素 1439.75 必须保留在左主屏（101），且严禁调用带 math.Round 的 screenCursor。
	gotMacLeft, ok := resolveActiveDisplay(
		"darwin",
		displays,
		func() (float64, float64, bool) { return 1439.75, 400.25, true },
		func() mygo.Point {
			t.Fatal("darwin 路径不得回落到带 math.Round 的 CursorScreenPoint")
			return mygo.Point{}
		},
	)
	if !ok || gotMacLeft.displayID != 101 || gotMacLeft.cursor != image.Pt(1439, 499) || gotMacLeft.scale != 2 {
		t.Fatalf("macOS 1439.75 接缝选屏错误：ok=%v target=%+v", ok, gotMacLeft)
	}

	// macOS：1440.0 准确落入右屏（103）。
	gotMacRight, ok := resolveActiveDisplay(
		"darwin",
		displays,
		func() (float64, float64, bool) { return 1440.0, 400.25, true },
		nil,
	)
	if !ok || gotMacRight.displayID != 103 || gotMacRight.cursor != image.Pt(1440, 499) || gotMacRight.scale != 1.5 {
		t.Fatalf("macOS 1440.0 右屏选屏错误：ok=%v target=%+v", ok, gotMacRight)
	}

	// macOS：未舍入鼠标坐标读取失败或多屏间隙均直接返回 false，绝不回落最近显示器。
	if _, ok := resolveActiveDisplay("darwin", displays, func() (float64, float64, bool) { return 0, 0, false }, nil); ok {
		t.Fatal("macOS 鼠标读取失败不得回落最近显示器")
	}
	if _, ok := resolveActiveDisplay("darwin", displays, func() (float64, float64, bool) { return 1500, 880, true }, nil); ok {
		t.Fatal("macOS 多屏间隙不得回落最近显示器")
	}

	// Windows：复用同一套纯 Go 半开区间选屏与边缘钳制，间隙同样返回 false 不回落 nearest。
	gotWinLeft, ok := resolveActiveDisplay("windows", displays, nil, func() mygo.Point { return mygo.Point{X: 1439, Y: 450} })
	if !ok || gotWinLeft.displayID != 101 || gotWinLeft.cursor != image.Pt(1439, 450) {
		t.Fatalf("Windows 左屏选屏错误：ok=%v target=%+v", ok, gotWinLeft)
	}
	gotWinEdge, ok := resolveActiveDisplay("windows", displays, nil, func() mygo.Point { return mygo.Point{X: 3360, Y: 1180} })
	if !ok || gotWinEdge.displayID != 103 || gotWinEdge.cursor != image.Pt(3359, 1179) {
		t.Fatalf("Windows 右下边缘钳制错误：ok=%v target=%+v", ok, gotWinEdge)
	}
	if _, ok := resolveActiveDisplay("windows", displays, nil, func() mygo.Point { return mygo.Point{X: 1500, Y: 20} }); ok {
		t.Fatal("Windows 多屏间隙不得回落最近显示器")
	}
}

type fakeNativeHandleWin struct {
	fakeWin
	handle uintptr
}

func (w *fakeNativeHandleWin) NativeHandle() uintptr { return w.handle }

func TestApplyNativePanelConfigChecksHandleAndBoolReturn(t *testing.T) {
	// 1. 句柄为 0 必须报错且不得调用原生函数。
	called := false
	err := applyNativePanelConfigForGOOS("darwin", &fakeNativeHandleWin{handle: 0}, "overlay", func(uintptr) bool {
		called = true
		return true
	})
	if err == nil || called {
		t.Fatalf("零句柄应报错且跳过调用：err=%v called=%v", err, called)
	}

	// 2. 原生配置返回 false 时必须显式暴露错误，不得静默丢弃 bool 返回值。
	var gotHandle uintptr
	err = applyNativePanelConfigForGOOS("darwin", &fakeNativeHandleWin{handle: 0x1234}, "overlay", func(h uintptr) bool {
		gotHandle = h
		return false
	})
	if err == nil || gotHandle != 0x1234 {
		t.Fatalf("原生配置返回 false 时应返回错误并透传句柄：err=%v handle=0x%x", err, gotHandle)
	}

	// 3. 原生配置返回 true 时成功无错。
	err = applyNativePanelConfigForGOOS("darwin", &fakeNativeHandleWin{handle: 0x5678}, "pin", func(h uintptr) bool {
		return h == 0x5678
	})
	if err != nil {
		t.Fatalf("原生配置成功不应返回错误：%v", err)
	}

	// 4. 非 darwin 平台与无 NativeHandle 轻替身均安全跳过。
	if err := applyNativePanelConfigForGOOS("windows", &fakeNativeHandleWin{handle: 0x5678}, "overlay", func(uintptr) bool {
		t.Fatal("非 darwin 平台不应调用 macOS 面板配置")
		return false
	}); err != nil {
		t.Fatalf("非 darwin 平台不应返回错误：%v", err)
	}
	if err := applyNativePanelConfigForGOOS("darwin", &fakeWin{}, "overlay", func(uintptr) bool {
		t.Fatal("无 NativeHandle 的测试替身不应触发原生调用")
		return false
	}); err != nil {
		t.Fatalf("无 NativeHandle 的测试替身不应返回错误：%v", err)
	}
}

func TestCaptureAndPinWindowOptionsUsePositionWithoutRedundantXY(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 32, 24))
	img.Set(0, 0, color.NRGBA{R: 10, G: 20, B: 30, A: 255})
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}

	var capOpts, pinOpts mygo.WindowOptions
	capCreated := make(chan struct{}, 1)
	svc := New(Config{
		PermissionAllowedFn: func() bool { return true },
		ReadMedia: func(_ context.Context, _ string) (string, []byte, error) {
			return "image/png", pngBuf.Bytes(), nil
		},
		CaptureScreenFn: func(context.Context) (*screencap.CaptureResult, error) {
			return &screencap.CaptureResult{
				Image:  img,
				Bounds: image.Rect(1440, 120, 1760, 360),
				Scale:  1,
			}, nil
		},
		WindowFactory: func(opts mygo.WindowOptions) WindowHandle {
			if opts.Title == "Plume Screen Capture" {
				capOpts = opts
				capCreated <- struct{}{}
			} else {
				pinOpts = opts
			}
			return &fakeWin{}
		},
	})

	doneCh := make(chan struct{})
	go func() {
		_, _ = svc.CaptureInteractive(context.Background(), "com.plumeai.screenshot", capext.CaptureInteractiveRequest{})
		close(doneCh)
	}()
	<-capCreated
	svc.closeCaptureWindow(captureOutcome{action: "cancel"})
	<-doneCh

	if capOpts.Position == nil || *capOpts.Position != (mygo.Point{X: 1440, Y: 120}) {
		t.Fatalf("覆盖窗应显式通过 Position 指定坐标：got=%+v", capOpts.Position)
	}
	if capOpts.X != 0 || capOpts.Y != 0 {
		t.Fatalf("覆盖窗不应重复填写被 Position 覆盖的 X/Y：X=%d Y=%d", capOpts.X, capOpts.Y)
	}

	pinID, err := svc.OpenPin(context.Background(), "com.plumeai.screenshot", capext.ScreenPinOpenRequest{
		MediaRef: "media://s/shot.png",
		X:        300,
		Y:        240,
		Width:    160,
		Height:   120,
	})
	if err != nil || pinID == "" {
		t.Fatalf("OpenPin failed: id=%q err=%v", pinID, err)
	}
	if pinOpts.Position == nil || *pinOpts.Position != (mygo.Point{X: 300, Y: 240}) {
		t.Fatalf("贴图窗应显式通过 Position 指定坐标：got=%+v", pinOpts.Position)
	}
	if pinOpts.X != 0 || pinOpts.Y != 0 {
		t.Fatalf("贴图窗不应重复填写被 Position 覆盖的 X/Y：X=%d Y=%d", pinOpts.X, pinOpts.Y)
	}
	svc.CloseAll()
}

// Linux 门户截的是整个桌面，图是物理像素；范围和倍数要按全部显示器算，否则高分屏上覆盖窗会比屏幕大。
func TestLinuxCaptureUsesWholeDesktopScale(t *testing.T) {
	shoot := func(w, h int, displays ...mygo.Display) *screencap.CaptureResult {
		t.Helper()
		res, err := captureScreenWithDeps(context.Background(), nativeCaptureDeps{
			goos:          "linux",
			desktopBounds: func() image.Rectangle { return desktopBounds(displays) },
			capture: func(context.Context, screencapture.Source, screencapture.Options) (*image.RGBA, error) {
				return image.NewRGBA(image.Rect(0, 0, w, h)), nil
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	left := mygo.Display{ID: 1, Bounds: mygo.Rectangle{Width: 1920, Height: 1080}, ScaleFactor: 2}
	right := mygo.Display{ID: 2, Bounds: mygo.Rectangle{X: 1920, Width: 1280, Height: 1080}, ScaleFactor: 2}

	if res := shoot(3840, 2160, left); res.Scale != 2 || res.Bounds != image.Rect(0, 0, 1920, 1080) {
		t.Fatalf("单块高分屏：倍数=%v 范围=%v", res.Scale, res.Bounds)
	}
	if res := shoot(6400, 2160, left, right); res.Scale != 2 || res.Bounds != image.Rect(0, 0, 3200, 1080) {
		t.Fatalf("两块屏：倍数=%v 范围=%v", res.Scale, res.Bounds)
	}
	if res := shoot(1920, 1080, left); res.Scale != 1 {
		t.Fatalf("普通屏：倍数=%v", res.Scale)
	}
	// 图和桌面长宽比对不上时（例如只截了其中一块屏），算不出可信的倍数，维持按原图显示。
	if res := shoot(3840, 2160, left, right); res.Scale != 1 || res.Bounds != image.Rect(0, 0, 3840, 2160) {
		t.Fatalf("对不上时不能乱算：倍数=%v 范围=%v", res.Scale, res.Bounds)
	}
}
