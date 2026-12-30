// overlays_video_lightbox_test.go 验证窗口级全屏视频灯箱的互斥打开、Escape 关闭断点回写与转右侧预览续播交接。
package overlays

import (
	"image"
	"image/color"
	"io"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateoverlay "plume/internal/app/state/interaction/overlay"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

type stubOverlayVideoDecoder struct {
	frames int
	idx    int
	step   time.Duration
	img    *image.RGBA
}

func newStubOverlayVideoDecoder(frames int, step time.Duration) *stubOverlayVideoDecoder {
	img := image.NewRGBA(image.Rect(0, 0, 16, 9))
	for y := range 9 {
		for x := range 16 {
			img.SetRGBA(x, y, color.RGBA{R: 28, G: 52, B: 96, A: 255})
		}
	}
	return &stubOverlayVideoDecoder{frames: frames, step: step, img: img}
}

func (d *stubOverlayVideoDecoder) Duration() time.Duration {
	return time.Duration(d.frames) * d.step
}

func (d *stubOverlayVideoDecoder) Next() (ui.VideoFrame, error) {
	if d.idx >= d.frames {
		return ui.VideoFrame{}, io.EOF
	}
	d.idx++
	return ui.VideoFrame{Image: d.img, Duration: d.step}, nil
}

func (d *stubOverlayVideoDecoder) Rewind() error {
	d.idx = 0
	return nil
}

func (d *stubOverlayVideoDecoder) Seek(target time.Duration) (time.Duration, error) {
	i := min(d.frames-1, max(0, int(target/d.step)))
	d.idx = i
	return time.Duration(i) * d.step, nil
}

func TestVideoLightboxMutuallyExclusiveAndHandoffToPreview(t *testing.T) {
	origOpen := videoLightboxOpenFn
	t.Cleanup(func() { videoLightboxOpenFn = origOpen })
	videoLightboxOpenFn = func(string) (*ui.VideoPlayer, error) {
		return ui.NewVideoPlayer(newStubOverlayVideoDecoder(30, 200*time.Millisecond))
	}

	a := &state.App{}
	// 先开图片灯箱，再开视频灯箱应自动互斥清掉图片灯箱。
	a.OpenImageLightboxFor("", []stateoverlay.LightboxImage{{Title: "shot.png", Path: "/work/shot.png"}}, 0)
	if a.MainWindow().Lightbox.PeekActive() == nil {
		t.Fatalf("图片灯箱应已打开")
	}

	var previewPath string
	var previewPos time.Duration
	var previewAuto bool
	h := &Host{
		Deps: Deps{
			OverlayCoreHost: OverlayCoreHost{
				OpenFilePreviewAtTime: func(path string, pos time.Duration, autoplay bool) {
					previewPath, previewPos, previewAuto = path, pos, autoplay
				},
			},
		},
	}

	pal := theme.Compute(false, theme.AccentBlue, 0.5)
	pal.Reduced = true
	closedCount := 0
	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		newView(a, h).buildVideoLightboxFor(a.MainWindow(), func(vlb *stateoverlay.VideoLightboxState) bool {
			return vlb != nil
		})
	}, 960, 640)
	defer tt.Close()
	tt.Frame()

	a.OpenVideoLightboxFor("", stateoverlay.VideoLightboxState{
		Path:        "/work/demo.mp4",
		Title:       "demo.mp4",
		StartPos:    2 * time.Second,
		OriginRect:  ui.Rect{X: 40, Y: 40, W: 80, H: 80},
		OriginValid: true,
		OnClosePos:  func(time.Duration) { closedCount++ },
	})
	tt.Frame()
	if a.MainWindow().Lightbox.PeekActive() != nil {
		t.Fatalf("打开视频灯箱后图片灯箱必须被互斥关闭")
	}
	if !a.MainWindow().Lightbox.IsOpen() {
		t.Fatalf("视频灯箱打开后 Lightbox.IsOpen() 必须为 true")
	}

	// 点击顶栏「在预览面板打开」应关闭视频灯箱并交接至右侧预览面板。
	if err := tt.Click(locales.ToolOpenInPreviewTooltip()); err != nil {
		t.Fatalf("未找到全屏视频灯箱右侧预览交接按钮：%v", err)
	}
	tt.Frame()
	if previewPath != "/work/demo.mp4" || !previewAuto || previewPos < 0 {
		t.Fatalf("交接右侧预览参数异常：path=%q pos=%v auto=%v", previewPath, previewPos, previewAuto)
	}
	if a.MainWindow().Lightbox.IsOpen() {
		t.Fatalf("交接右侧预览后视频灯箱应已关闭")
	}
	if closedCount != 1 {
		t.Fatalf("交接或关闭视频灯箱应回调 OnClosePos，got=%d", closedCount)
	}

	// 二次打开视频灯箱后，点击视频区域外暗幕空白（左上角）应直接关闭灯箱并回写进度。
	a.OpenVideoLightboxFor("", stateoverlay.VideoLightboxState{
		Path:        "/work/demo.mp4",
		Title:       "demo.mp4",
		OriginRect:  ui.Rect{X: 40, Y: 40, W: 80, H: 80},
		OriginValid: true,
		OnClosePos:  func(time.Duration) { closedCount++ },
	})
	tt.Frame()
	if !a.MainWindow().Lightbox.IsOpen() {
		t.Fatalf("二次打开视频灯箱后 Lightbox.IsOpen() 必须为 true")
	}
	tt.ClickAt(ui.Point{X: 16, Y: 16})
	tt.Frame()
	if a.MainWindow().Lightbox.IsOpen() {
		t.Fatalf("点击暗幕空白后视频灯箱应已关闭")
	}
	if closedCount != 2 {
		t.Fatalf("点击暗幕关闭应回调 OnClosePos，got=%d", closedCount)
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("视频灯箱存在 Untracked：%v", u)
	}
	if o := tt.OwnedWrites(); len(o) > 0 {
		t.Fatalf("视频灯箱存在 OwnedWrites：%v", o)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("视频灯箱存在 StaticEffects：%v", se)
	}
}
