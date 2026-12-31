// videoplayer_test.go 验证共享 Satin 视频播放器的纯值辅助、快捷键与定时器、FLIP 几何、内联模式与独立全屏视图。
package videoplayer

import (
	"image"
	"image/color"
	"io"
	"math"
	"sync"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/video"

	"plume/internal/ui/tokens/theme"
)

type stubDecoder struct {
	frames int
	idx    int
	step   time.Duration
	img    *image.RGBA
}

func newStubDecoder(frames int, step time.Duration) *stubDecoder {
	img := image.NewRGBA(image.Rect(0, 0, 16, 9))
	for y := range 9 {
		for x := range 16 {
			img.SetRGBA(x, y, color.RGBA{R: 32, G: 64, B: 128, A: 255})
		}
	}
	return &stubDecoder{frames: frames, step: step, img: img}
}

func (d *stubDecoder) Duration() time.Duration {
	if d.frames <= 0 || d.step <= 0 {
		return 0
	}
	return time.Duration(d.frames) * d.step
}

func (d *stubDecoder) Next() (ui.VideoFrame, error) {
	if d.idx >= d.frames {
		return ui.VideoFrame{}, io.EOF
	}
	d.idx++
	return ui.VideoFrame{Image: d.img, Duration: d.step}, nil
}

func (d *stubDecoder) Rewind() error {
	d.idx = 0
	return nil
}

func (d *stubDecoder) Seek(target time.Duration) (time.Duration, error) {
	if d.step <= 0 || d.frames <= 0 {
		d.idx = 0
		return 0, nil
	}
	i := min(d.frames-1, max(0, int(target/d.step)))
	d.idx = i
	return time.Duration(i) * d.step, nil
}

func TestFormatDurationAndRate(t *testing.T) {
	cases := []struct {
		in   time.Duration
		want string
	}{
		{-3 * time.Second, "0:00"},
		{0, "0:00"},
		{9 * time.Second, "0:09"},
		{65 * time.Second, "1:05"},
		{10*time.Minute + 2*time.Second, "10:02"},
		{time.Hour + 5*time.Minute + 9*time.Second, "1:05:09"},
		{12*time.Hour + 34*time.Minute + 56*time.Second, "12:34:56"},
	}
	for _, tc := range cases {
		if got := FormatDuration(tc.in); got != tc.want {
			t.Fatalf("FormatDuration(%v) = %q, want %q", tc.in, got, tc.want)
		}
	}

	wantRates := []float64{1.25, 1.5, 2, 0.5, 0.75, 1}
	cur := 1.0
	for _, w := range wantRates {
		cur = NextRate(cur)
		if math.Abs(cur-w) > 1e-6 {
			t.Fatalf("NextRate 期望 %v，got %v", w, cur)
		}
	}
	if got := NextRate(0); got != 1.25 {
		t.Fatalf("非法倍率 0 应步进至 1.25x，got %v", got)
	}
	if got := FormatRate(1.0); got != "1x" {
		t.Fatalf("FormatRate(1.0) = %q, want 1x", got)
	}
	if got := FormatRate(0.75); got != "0.75x" {
		t.Fatalf("FormatRate(0.75) = %q, want 0.75x", got)
	}
}

func TestVolumeMuteRestoreAndLevel(t *testing.T) {
	reduced := false
	ctrl := NewController(Options{Title: "demo.mp4", Reduced: func() bool { return reduced }})
	if ctrl.volumeSig.Peek() != DefaultVolume || ctrl.mutedSig.Peek() {
		t.Fatalf("默认音量应为 %.1f 且非静音，got vol=%.2f muted=%v", DefaultVolume, ctrl.volumeSig.Peek(), ctrl.mutedSig.Peek())
	}
	if VolumeLevel(false, 0.8) != 2 || VolumeLevel(false, 0.25) != 1 || VolumeLevel(true, 0.8) != 0 {
		t.Fatalf("VolumeLevel 分档异常")
	}

	ctrl.SetVolume(0, false)
	if !ctrl.mutedSig.Peek() || ctrl.volumeSig.Peek() != 0 {
		t.Fatalf("拖到 0 应自动静音")
	}
	ctrl.ToggleMute(false)
	if ctrl.mutedSig.Peek() || math.Abs(ctrl.volumeSig.Peek()-DefaultVolume) > 1e-6 {
		t.Fatalf("取消静音应恢复默认音量 %.1f", DefaultVolume)
	}

	ctrl.lastNonZeroVol = 0
	ctrl.SetVolume(0, true)
	ctrl.ToggleMute(false)
	if ctrl.mutedSig.Peek() || math.Abs(ctrl.volumeSig.Peek()-restoreVolume) > 1e-6 {
		t.Fatalf("lastNonZeroVol=0 时取消静音应回退 %.1f", restoreVolume)
	}

	reduced = true
	ctrl.ToggleMute(false)
	if !ctrl.mutedSig.Peek() || !ctrl.hudVisibleSig.Peek() || ctrl.hudTextSig.Peek() != defaultText(TextMutedReducedHint) {
		t.Fatalf("减弱动效静音应弹提示 HUD，got text=%q", ctrl.hudTextSig.Peek())
	}
}

func TestControllerShortcutsAndTimers(t *testing.T) {
	vp, err := ui.NewVideoPlayer(newStubDecoder(100, 100*time.Millisecond))
	if err != nil {
		t.Fatalf("NewVideoPlayer: %v", err)
	}
	vp.Pause()
	vp.SetVolume(0.5)
	t.Cleanup(vp.Close)

	var ctrl *Controller
	pal := theme.Compute(false, theme.AccentBlue, 0.5)
	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		ctrl = NewController(Options{Player: vp, Title: "movie.mp4", Reduced: func() bool { return false }})
		ctrl.Bind(ui.Current())
		ui.OnCleanup(ctrl.Dispose)
	}, 400, 240)
	defer tt.Close()
	tt.Frame()

	if ctrl.HandleKey(ui.KeyEvent{Key: ui.KeyF, Mods: ui.Cmd}, true) {
		t.Fatalf("带修饰键的 Cmd+F 不应被视频播放器消费")
	}
	if !ctrl.HandleKey(ui.KeyEvent{Key: ui.KeyK}, false) || !vp.Playing() {
		t.Fatalf("按 K 应开始播放")
	}
	ctrl.hoverCtrlSig.Set(true)
	tt.Advance(2100 * time.Millisecond)
	if ctrl.idleSig.Peek() {
		t.Fatalf("悬停控制条期间不应进入 idle")
	}
	ctrl.hoverCtrlSig.Set(false)
	tt.Advance(2100 * time.Millisecond)
	if !ctrl.idleSig.Peek() {
		t.Fatalf("离开控制条并静止 2s 后应进入 idle")
	}

	ctrl.HandleKey(ui.KeyEvent{Key: ui.KeyRight}, false)
	if ctrl.idleSig.Peek() || !ctrl.hudVisibleSig.Peek() || ctrl.hudTextSig.Peek() != defaultText(TextSeekForward) {
		t.Fatalf("按 Right 应唤醒并显示快进 HUD")
	}
	tt.Advance(800 * time.Millisecond)
	if ctrl.hudVisibleSig.Peek() {
		t.Fatalf("HUD 应在 700ms 后自动隐藏")
	}

	ctrl.CycleRate()
	if vp.Rate() != 1.25 || ctrl.rateSig.Peek() != 1.25 {
		t.Fatalf("CycleRate 应同步 1.25x")
	}
	ctrl.ToggleLoop()
	if !vp.Loop() || !ctrl.loopSig.Peek() {
		t.Fatalf("ToggleLoop 应同步 true")
	}

	ctrl.HandleKey(ui.KeyEvent{Key: ui.KeyF}, false)
	if !ctrl.fullscreenSig.Peek() {
		t.Fatalf("按 F 应进入全屏")
	}
	if ctrl.HandleKey(ui.KeyEvent{Key: ui.KeyEscape}, false) {
		t.Fatalf("allowEscape=false 不应消费 Escape")
	}
	if !ctrl.HandleKey(ui.KeyEvent{Key: ui.KeyEscape}, true) || ctrl.fullscreenSig.Peek() {
		t.Fatalf("allowEscape=true 时按 Escape 应退出全屏")
	}

	ctrl.HandleKey(ui.KeyEvent{Key: ui.KeySpace}, false)
	if vp.Playing() || ctrl.idleSig.Peek() {
		t.Fatalf("按 Space 应暂停并取消 idle")
	}
}

func TestFlightGeometryAndChromeAlpha(t *testing.T) {
	box := ui.Rect{X: 760, Y: 40, W: 520, H: 720}
	orig := ComputeContentRect(box, 640, 360)
	if math.Abs(float64(orig.W-520)) > 0.01 || math.Abs(float64(orig.H-292.5)) > 0.01 {
		t.Fatalf("16:9 内联矩形偏差：got=%+v", orig)
	}
	vert := ComputeContentRect(ui.Rect{W: 1280, H: 720}, 900, 1600)
	if math.Abs(float64(vert.H-720)) > 0.01 || math.Abs(float64(vert.W-405)) > 0.01 {
		t.Fatalf("9:16 居中矩形偏差：got=%+v", vert)
	}
	if fb := ComputeContentRect(box, 0, 0); fb != box {
		t.Fatalf("nat=0 应返回原容器，got=%+v", fb)
	}

	target := ComputeContentRect(ui.Rect{W: 1280, H: 760}, 640, 360)
	tr0, op0 := ComputeFlightPose(FlightOrigin{Rect: orig, Valid: true}, target, 0)
	if op0 != 1 || math.Abs(float64(target.W*tr0.Scale-orig.W)) > 0.01 {
		t.Fatalf("t=0 姿态未与内联重合：tr=%+v op=%.2f", tr0, op0)
	}
	tr1, op1 := ComputeFlightPose(FlightOrigin{Rect: orig, Valid: true}, target, 1)
	if op1 != 1 || math.Abs(float64(tr1.X)) > 0.01 || math.Abs(float64(tr1.Scale-1)) > 0.01 {
		t.Fatalf("t=1 姿态未落定 target：tr=%+v", tr1)
	}
	trFb, opFb := ComputeFlightPose(FlightOrigin{}, target, 0)
	if math.Abs(float64(trFb.Scale-flightFallbackScale)) > 0.01 || opFb != 0 {
		t.Fatalf("origin 无效降级异常：tr=%+v op=%.2f", trFb, opFb)
	}
	if a, _ := FlightChromeAlpha(0.65, true); a != 0 {
		t.Fatalf("放大 t=0.65 控件应仍透明，got=%.2f", a)
	}
	if a, _ := FlightChromeAlpha(0.5, false); a != 0 {
		t.Fatalf("缩小 t=0.5 控件应已淡隐，got=%.2f", a)
	}
	if FlightShadowAlpha(true, 0) != 0 || FlightShadowAlpha(true, 1) != 0 || FlightShadowAlpha(false, 0.5) != 0 || math.Abs(float64(FlightShadowAlpha(true, 0.5)-1)) > 0.01 {
		t.Fatalf("阴影钟形曲线异常")
	}

	lb := ComputeLightboxRect(1440, 900, 1920, 1080)
	if lb.X <= 60 || lb.Y <= 70 || lb.W >= 1440 || lb.H >= 900 {
		t.Fatalf("灯箱舞台应四周留白居中，got=%+v", lb)
	}
	if math.Abs(float64(lb.W/lb.H-16.0/9.0)) > 0.02 {
		t.Fatalf("灯箱舞台应保持 16:9 宽高比，got=%+v", lb)
	}
	lbDefault := ComputeLightboxRect(960, 640, 0, 0)
	if lbDefault.W <= 0 || math.Abs(float64(lbDefault.W/lbDefault.H-16.0/9.0)) > 0.02 {
		t.Fatalf("未知自然尺寸时灯箱应按 16:9 默认居中，got=%+v", lbDefault)
	}
}

func TestInlineModeAndFullscreenViewHandoff(t *testing.T) {
	vp, err := ui.NewVideoPlayer(newStubDecoder(20, 200*time.Millisecond))
	if err != nil {
		t.Fatalf("NewVideoPlayer: %v", err)
	}
	vp.Pause()
	t.Cleanup(vp.Close)

	pal := theme.Compute(false, theme.AccentBlue, 0.5)
	pal.Reduced = true
	previewCalls := 0
	closedCalls := 0
	extCalls := 0

	ttInline := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		ui.Box().Style(s.Width(440), s.Height(248)).Children(func() {
			View(Options{
				Key:           "inline-demo",
				Player:        vp,
				Title:         "demo.mp4",
				Mode:          ModeInline,
				Reduced:       func() bool { return true },
				OnOpenPreview: func(time.Duration) { previewCalls++ },
			})
		})
	}, 600, 360)
	defer ttInline.Close()
	ttInline.Frame()
	if u := ttInline.Untracked(); len(u) > 0 {
		t.Fatalf("ModeInline 存在 Untracked：%v", u)
	}
	if err := ttInline.Click(defaultText(TextOpenInPreview)); err != nil {
		t.Fatalf("ModeInline 角落右侧预览按钮未找到：%v", err)
	}
	ttInline.Frame()
	if previewCalls != 1 {
		t.Fatalf("点击右侧预览应回调 OnOpenPreview，got=%d", previewCalls)
	}

	ttFS := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		FullscreenView(FullscreenOptions{
			Options: Options{
				Key:            "standalone-fs",
				Player:         vp,
				Title:          "demo.mp4",
				Reduced:        func() bool { return true },
				OnOpenPreview:  func(time.Duration) { previewCalls++ },
				OnOpenExternal: func() { extCalls++ },
			},
			OriginRect:  ui.Rect{X: 20, Y: 20, W: 80, H: 80},
			OriginValid: true,
			OnClose:     func(time.Duration) { closedCalls++ },
		})
	}, 960, 640)
	defer ttFS.Close()
	ttFS.Frame()
	if u := ttFS.Untracked(); len(u) > 0 {
		t.Fatalf("FullscreenView 存在 Untracked：%v", u)
	}
	if o := ttFS.OwnedWrites(); len(o) > 0 {
		t.Fatalf("FullscreenView 存在 OwnedWrites：%v", o)
	}
	if se := ttFS.StaticEffects(); len(se) > 0 {
		t.Fatalf("FullscreenView 存在 StaticEffects：%v", se)
	}

	// 单击居中视频舞台应切换播放而不关闭灯箱。
	ttFS.ClickAt(ui.Point{X: 480, Y: 320})
	ttFS.Frame()
	if closedCalls != 0 {
		t.Fatalf("单击视频画面不应关闭灯箱，got closedCalls=%d", closedCalls)
	}
	if !vp.Playing() {
		t.Fatalf("单击视频画面应开始播放")
	}

	// 在灯箱中点击底栏全屏按钮应进入满窗全屏，再按 Escape 退回灯箱（不直接关闭）。
	if err := ttFS.Click(defaultText(TextFullscreen)); err != nil {
		t.Fatalf("灯箱底栏未找到全屏切换按钮：%v", err)
	}
	ttFS.Frame()
	if _, ok := ttFS.Find(defaultText(TextExitFullscreen)); !ok {
		t.Fatalf("展开满窗全屏后应切换为退出全屏按钮")
	}
	ttFS.Key(0, ui.KeyEscape)
	ttFS.Frame()
	if closedCalls != 0 {
		t.Fatalf("满窗全屏按一次 Escape 应先退回灯箱而非关闭，got closedCalls=%d", closedCalls)
	}
	if _, ok := ttFS.Find(defaultText(TextFullscreen)); !ok {
		t.Fatalf("退回灯箱后底栏应恢复全屏按钮")
	}

	// 顶栏胶囊外部打开按钮应触发 OnOpenExternal。
	if err := ttFS.Click(defaultText(TextOpenDefault)); err != nil {
		t.Fatalf("灯箱右上角胶囊未找到默认应用打开按钮：%v", err)
	}
	ttFS.Frame()
	if extCalls != 1 {
		t.Fatalf("点击默认应用打开应回调 OnOpenExternal，got=%d", extCalls)
	}

	// 灯箱态点击暗幕空白（视频舞台外左上角）应直接关闭灯箱。
	ttFS.ClickAt(ui.Point{X: 16, Y: 16})
	ttFS.Frame()
	if closedCalls != 1 {
		t.Fatalf("灯箱态点击暗幕空白应触发 OnClose，got=%d", closedCalls)
	}
}

type asyncStubEngine struct {
	mu      sync.Mutex
	wake    func()
	ready   bool
	changed bool
	w, h    int
	pic     ui.VideoPicture
	err     error
	closed  bool
}

func newAsyncStubEngine(w, h int, c color.RGBA) *asyncStubEngine {
	stride := w * 4
	pix := make([]byte, stride*h)
	for i := 0; i < len(pix); i += 4 {
		// BGRA 布局
		pix[i+0] = c.B
		pix[i+1] = c.G
		pix[i+2] = c.R
		pix[i+3] = c.A
	}
	return &asyncStubEngine{
		w:   w,
		h:   h,
		pic: video.PictureBGRA(pix, stride, w, h),
	}
}

func (e *asyncStubEngine) deliverFirstFrame() {
	e.mu.Lock()
	e.ready = true
	e.changed = true
	wake := e.wake
	e.mu.Unlock()
	if wake != nil {
		wake()
	}
}

func (e *asyncStubEngine) SetWake(wake func()) {
	e.mu.Lock()
	e.wake = wake
	e.mu.Unlock()
}

func (e *asyncStubEngine) Frame(time.Time) (ui.VideoPicture, bool, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.ready {
		return ui.VideoPicture{}, false, false
	}
	ch := e.changed
	e.changed = false
	return e.pic, ch, true
}

func (e *asyncStubEngine) Interval() time.Duration { return 33 * time.Millisecond }
func (e *asyncStubEngine) State() (ui.VideoState, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.err != nil {
		return ui.VideoFailed, e.err
	}
	if !e.ready {
		return ui.VideoLoading, nil
	}
	return ui.VideoReady, nil
}
func (e *asyncStubEngine) Size() (int, int) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.ready {
		return 0, 0
	}
	return e.w, e.h
}
func (e *asyncStubEngine) Duration() time.Duration { return 6 * time.Second }
func (e *asyncStubEngine) Position() time.Duration { return 0 }
func (e *asyncStubEngine) Play()                   {}
func (e *asyncStubEngine) Pause()                  {}
func (e *asyncStubEngine) Seek(time.Duration)      {}
func (e *asyncStubEngine) SetLoop(bool)            {}
func (e *asyncStubEngine) SetRate(float64)         {}
func (e *asyncStubEngine) SetVolume(float64)       {}
func (e *asyncStubEngine) SetMuted(bool)           {}
func (e *asyncStubEngine) Close() error {
	e.mu.Lock()
	e.closed = true
	e.mu.Unlock()
	return nil
}

func countNearBlackPixels(img *image.RGBA, rect image.Rectangle) int {
	b := img.Bounds().Intersect(rect)
	n := 0
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			c := img.RGBAAt(x, y)
			if c.R < 10 && c.G < 10 && c.B < 10 {
				n++
			}
		}
	}
	return n
}

func makeSolidBitmap(w, h int, c color.RGBA) *ui.Bitmap {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetRGBA(x, y, c)
		}
	}
	return ui.NewBitmap(img)
}

func countMatchingPixels(img *image.RGBA, rect image.Rectangle, match func(color.RGBA) bool) int {
	b := img.Bounds().Intersect(rect)
	n := 0
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if match(img.RGBAAt(x, y)) {
				n++
			}
		}
	}
	return n
}

func TestFullscreenUnreadyVideoWithoutPosterDoesNotFlashBlack(t *testing.T) {
	eng := newAsyncStubEngine(64, 48, color.RGBA{R: 40, G: 120, B: 220, A: 255})
	vp := ui.NewEngineVideoPlayer(eng)
	t.Cleanup(vp.Close)

	pal := theme.Compute(false, theme.AccentBlue, 0.5)
	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.RGB(245, 245, 245)))
		FullscreenView(FullscreenOptions{
			Options: Options{
				Key:     "unready-no-poster",
				Player:  vp,
				Title:   "clip.mp4",
				Reduced: func() bool { return false },
			},
			OriginRect:  ui.Rect{X: 700, Y: 100, W: 80, H: 80},
			OriginValid: true,
		})
	}, 900, 600)
	defer tt.Close()
	tt.Frame()
	tt.Advance(24 * time.Millisecond)

	// 首帧解码完成前，缩略图与飞行路径上绝不能出现纯黑矩形闪现。
	if black := countNearBlackPixels(tt.Image(), image.Rect(0, 0, 900, 600)); black > 0 {
		t.Fatalf("播放器未 Ready 且无封面时不应绘制纯黑卡片，got near-black pixels=%d", black)
	}

	// 首帧异步到达后，ui.Video 必须已在挂载态被正常唤醒，随后完成飞入并绘制真实视频帧。
	eng.deliverFirstFrame()
	tt.Frame()
	tt.Advance(400 * time.Millisecond)
	if !ui.Untrack(vp.Ready) {
		t.Fatalf("交付首帧后 VideoPlayer 应切换为 Ready")
	}
	center := tt.Image().RGBAAt(450, 300)
	if center.B < 180 || center.R > 80 {
		t.Fatalf("首帧就绪并飞入落定后舞台中心应呈现蓝色视频帧，got=%+v", center)
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("无封面异步灯箱存在 Untracked：%v", u)
	}
	if o := tt.OwnedWrites(); len(o) > 0 {
		t.Fatalf("无封面异步灯箱存在 OwnedWrites：%v", o)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("无封面异步灯箱存在 StaticEffects：%v", se)
	}

	// 未就绪等待期间直接按 Esc 应立即收口，无需苦等兜底退场定时器。
	eng2 := newAsyncStubEngine(64, 48, color.RGBA{R: 40, G: 120, B: 220, A: 255})
	vp2 := ui.NewEngineVideoPlayer(eng2)
	t.Cleanup(vp2.Close)
	closed := 0
	ttClose := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		FullscreenView(FullscreenOptions{
			Options: Options{
				Key:     "unready-esc-close",
				Player:  vp2,
				Title:   "clip.mp4",
				Reduced: func() bool { return false },
			},
			OriginRect:  ui.Rect{X: 700, Y: 100, W: 80, H: 80},
			OriginValid: true,
			OnClose:     func(time.Duration) { closed++ },
		})
	}, 900, 600)
	defer ttClose.Close()
	ttClose.Frame()
	ttClose.Key(0, ui.KeyEscape)
	ttClose.Frame()
	if closed != 1 {
		t.Fatalf("未就绪等待期间按 Esc 应立即回调 OnClose，got=%d", closed)
	}
}

func TestFullscreenUnreadyVideoWithPosterFliesWithoutBlackFlash(t *testing.T) {
	eng := newAsyncStubEngine(80, 60, color.RGBA{R: 40, G: 120, B: 220, A: 255})
	vp := ui.NewEngineVideoPlayer(eng)
	t.Cleanup(vp.Close)

	poster := makeSolidBitmap(80, 60, color.RGBA{R: 250, G: 205, B: 110, A: 255})
	isPosterColor := func(c color.RGBA) bool {
		return c.R > 220 && c.G > 175 && c.B > 80 && c.B < 145
	}

	pal := theme.Compute(false, theme.AccentBlue, 0.5)
	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.RGB(245, 245, 245)))
		FullscreenView(FullscreenOptions{
			Options: Options{
				Key:           "unready-with-poster",
				Player:        vp,
				Title:         "clip.mp4",
				Poster:        poster,
				NaturalWidth:  800,
				NaturalHeight: 600,
				Reduced:       func() bool { return false },
			},
			OriginRect:  ui.Rect{X: 700, Y: 100, W: 80, H: 80},
			OriginValid: true,
		})
	}, 900, 600)
	defer tt.Close()
	tt.Frame()

	// 首帧与飞行途中（解码器仍未 Ready）：必须展示封面图且零纯黑块闪现。
	for _, step := range []time.Duration{0, 24 * time.Millisecond, 120 * time.Millisecond} {
		if step > 0 {
			tt.Advance(step)
		}
		img := tt.Image()
		if black := countNearBlackPixels(img, image.Rect(0, 0, 900, 600)); black > 0 {
			t.Fatalf("有封面飞行期间（+%v）不应出现纯黑像素，got=%d", step, black)
		}
		if posterPx := countMatchingPixels(img, image.Rect(0, 0, 900, 600), isPosterColor); posterPx < 1000 {
			t.Fatalf("有封面飞行期间（+%v）应立即绘制封面位图承接动画，got poster pixels=%d", step, posterPx)
		}
	}

	// 首帧到达并飞入落定后无缝切换为真实视频帧，不再残留封面图。
	eng.deliverFirstFrame()
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	img := tt.Image()
	center := img.RGBAAt(450, 300)
	if center.B < 180 || center.R > 80 {
		t.Fatalf("首帧到达后应切换为真实蓝色视频画面，got=%+v", center)
	}
	if posterPx := countMatchingPixels(img, image.Rect(200, 120, 700, 480), isPosterColor); posterPx > 0 {
		t.Fatalf("首帧到达后封面层应立即卸载，不应残留，got=%d", posterPx)
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("有封面异步灯箱存在 Untracked：%v", u)
	}
	if o := tt.OwnedWrites(); len(o) > 0 {
		t.Fatalf("有封面异步灯箱存在 OwnedWrites：%v", o)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("有封面异步灯箱存在 StaticEffects：%v", se)
	}
}

func TestInlineUnreadyVideoWithPosterDoesNotFlashBlack(t *testing.T) {
	eng := newAsyncStubEngine(64, 48, color.RGBA{R: 40, G: 120, B: 220, A: 255})
	vp := ui.NewEngineVideoPlayer(eng)
	t.Cleanup(vp.Close)
	poster := makeSolidBitmap(64, 48, color.RGBA{R: 250, G: 205, B: 110, A: 255})

	pal := theme.Compute(false, theme.AccentBlue, 0.5)
	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		ui.Box().Style(s.Width(400), s.Height(300)).Children(func() {
			View(Options{
				Key:           "inline-poster-handoff",
				Player:        vp,
				Title:         "clip.mp4",
				Mode:          ModeInline,
				Poster:        poster,
				NaturalWidth:  640,
				NaturalHeight: 480,
				Reduced:       func() bool { return true },
			})
		})
	}, 400, 300)
	defer tt.Close()
	tt.Frame()

	before := tt.Image().RGBAAt(200, 150)
	if before.R < 220 || before.G < 175 || before.B > 145 {
		t.Fatalf("内联视频首帧未就绪时应显示封面占位而非黑底，got=%+v", before)
	}

	eng.deliverFirstFrame()
	tt.Frame()
	after := tt.Image().RGBAAt(200, 150)
	if after.B < 180 || after.R > 80 {
		t.Fatalf("内联视频首帧到达后应切换为真实蓝色画面，got=%+v", after)
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("内联视频封面占位存在 Untracked：%v", u)
	}
}
