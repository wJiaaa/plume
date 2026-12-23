// capture_native_test.go 验证官方 plugins/screencapture 单轨适配器的显示器/光标映射、
// 隐藏光标选项、自身覆盖窗过滤、错误透传与 Linux portal 路径。
package screenhost

import (
	"context"
	"errors"
	"image"
	"image/color"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/screencapture"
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
