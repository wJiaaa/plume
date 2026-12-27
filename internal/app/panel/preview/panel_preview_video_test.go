// panel_preview_video_test.go 验证右侧预览面板的视频标签生命周期、错误回退、窄屏适配、全屏折返与音频控制条回同步。
package preview

import (
	"image"
	"image/color"
	"io"
	"slices"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/infra/locales"
	"plume/internal/ui/molecules/overlay/videoplayer"
	"plume/internal/ui/tokens/theme"
)

type stubVideoDecoder struct {
	frames int
	idx    int
	step   time.Duration
	img    *image.RGBA
}

func newStubVideoDecoder(frames int, step time.Duration) *stubVideoDecoder {
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	for y := 0; y < 4; y++ {
		for x := 0; x < 4; x++ {
			img.SetRGBA(x, y, color.RGBA{R: 32, G: 64, B: 128, A: 255})
		}
	}
	return &stubVideoDecoder{frames: frames, step: step, img: img}
}

func (d *stubVideoDecoder) Duration() time.Duration {
	if d.frames <= 0 || d.step <= 0 {
		return 0
	}
	return time.Duration(d.frames) * d.step
}

func (d *stubVideoDecoder) Next() (ui.VideoFrame, error) {
	if d.idx >= d.frames {
		return ui.VideoFrame{}, io.EOF
	}
	d.idx++
	return ui.VideoFrame{Image: d.img, Duration: d.step}, nil
}

func (d *stubVideoDecoder) Rewind() error {
	d.idx = 0
	return nil
}

func (d *stubVideoDecoder) Seek(target time.Duration) (time.Duration, error) {
	if d.step <= 0 || d.frames <= 0 {
		d.idx = 0
		return 0, nil
	}
	i := min(d.frames-1, max(0, int(target/d.step)))
	d.idx = i
	return time.Duration(i) * d.step, nil
}

func TestVideoTabInspectSnapshotAndClearMediaErr(t *testing.T) {
	vp, err := ui.NewVideoPlayer(newStubVideoDecoder(10, 100*time.Millisecond))
	if err != nil {
		t.Fatalf("NewVideoPlayer: %v", err)
	}
	vp.Pause()

	h := &Host{}
	st := &TabState{
		Path:        "clip.mp4",
		Mode:        ModeVideo,
		VideoPlayer: vp,
		MediaErr:    "decode failed",
	}
	h.setTabState(11, st)

	snap, ok := InspectTab(h, 11)
	if !ok || !snap.HasVideoPlayer {
		t.Fatalf("InspectTab 应报告 HasVideoPlayer=true，got ok=%v snap=%+v", ok, snap.HasVideoPlayer)
	}

	st.ClearMediaResources()
	if st.MediaErr != "" || st.VideoPlayer != nil {
		t.Fatalf("ClearMediaResources 应释放 VideoPlayer 并清零 MediaErr，got err=%q vp=%v", st.MediaErr, st.VideoPlayer)
	}
	snapAfter, ok := InspectTab(h, 11)
	if !ok || snapAfter.HasVideoPlayer {
		t.Fatalf("清理后 HasVideoPlayer 应为 false，got ok=%v has=%v", ok, snapAfter.HasVideoPlayer)
	}
}

func TestVideoNilPlayerErrorFallbackAndResponsiveRender(t *testing.T) {
	a := &state.App{CurrentID: "sess-video-test"}
	v := newView(a, &Host{})
	pal := theme.Compute(false, theme.AccentBlue, 0.5)
	pal.Reduced = true

	errState := &TabState{
		Path:     "broken.mp4",
		Mode:     ModeVideo,
		MediaErr: "unsupported codec",
	}
	ttErr := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		v.buildVideoPreviewPane(21, errState)
	}, 480, 320)
	defer ttErr.Close()
	ttErr.Frame()
	if untracked := ttErr.Untracked(); len(untracked) > 0 {
		t.Fatalf("错误回退卡存在 Untracked 读取：%v", untracked)
	}
	if static := ttErr.StaticEffects(); len(static) > 0 {
		t.Fatalf("错误回退卡存在 StaticEffects：%v", static)
	}
	if owned := ttErr.OwnedWrites(); len(owned) > 0 {
		t.Fatalf("错误回退卡存在 OwnedWrites：%v", owned)
	}
	if !slices.Contains(ttErr.Texts(), "unsupported codec") {
		t.Fatalf("错误回退卡应展示具体错误摘要，got=%v", ttErr.Texts())
	}

	vp, err := ui.NewVideoPlayer(newStubVideoDecoder(20, 500*time.Millisecond))
	if err != nil {
		t.Fatalf("NewVideoPlayer: %v", err)
	}
	vp.Pause()
	vp.SetVolume(videoplayer.DefaultVolume)
	t.Cleanup(vp.Close)

	st := &TabState{
		Path:        "sample.mp4",
		Mode:        ModeVideo,
		VideoPlayer: vp,
	}
	mounted := ui.NewSignal(true)
	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		ui.Show(mounted.Get, func() {
			v.buildVideoPreviewPane(22, st)
		})
	}, 520, 320)
	defer tt.Close()
	tt.Frame()
	if untracked := tt.Untracked(); len(untracked) > 0 {
		t.Fatalf("视频播放器宽屏存在 Untracked 读取：%v", untracked)
	}
	if static := tt.StaticEffects(); len(static) > 0 {
		t.Fatalf("视频播放器宽屏存在 StaticEffects：%v", static)
	}
	if owned := tt.OwnedWrites(); len(owned) > 0 {
		t.Fatalf("视频播放器宽屏存在 OwnedWrites：%v", owned)
	}

	tt.Resize(340, 240)
	tt.Frame()
	if untracked := tt.Untracked(); len(untracked) > 0 {
		t.Fatalf("视频播放器窄屏存在 Untracked 读取：%v", untracked)
	}
	if static := tt.StaticEffects(); len(static) > 0 {
		t.Fatalf("视频播放器窄屏存在 StaticEffects：%v", static)
	}

	if err := tt.Click(locales.PreviewMediaPlay()); err != nil {
		t.Fatalf("点击播放按钮失败：%v", err)
	}
	tt.Frame()
	if !vp.Playing() {
		t.Fatalf("点击播放按钮后 VideoPlayer 应进入播放态")
	}
	if err := tt.Click(locales.PreviewVideoFullscreen()); err != nil {
		t.Fatalf("点击全屏按钮失败：%v", err)
	}
	tt.Frame()
	if _, ok := tt.Find(locales.PreviewVideoExitFullscreen()); !ok {
		t.Fatalf("进入全屏后应显示退出全屏按钮")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if _, ok := tt.Find(locales.PreviewVideoExitFullscreen()); ok {
		t.Fatalf("按 Escape 后应退出全屏浮层")
	}

	vp.Play()
	mounted.Set(false)
	tt.Frame()
	if vp.Playing() {
		t.Fatalf("视频预览卸载后 VideoPlayer 必须暂停")
	}

	h := &Host{}
	h.setTabState(22, st)
	vp.Play()
	ResetPopoutState(h, 22, nil)
	if vp.Playing() {
		t.Fatalf("ResetPopoutState 必须暂停 VideoPlayer")
	}
	a.Host.OpenPathFn = func(string) error { return nil }
	a.Host.RevealPathFn = func(string) {}
	vp.Play()
	v.openPreviewExternally(st)
	if vp.Playing() {
		t.Fatalf("openPreviewExternally 必须暂停 VideoPlayer")
	}
}

func TestVideoScrubberZeroDurationAndMediaControlBarResync(t *testing.T) {
	if got := clampMediaSeekSeconds(10*time.Second, 0); got != 0 {
		t.Fatalf("clampMediaSeekSeconds(10s, 0) = %v, want 0", got)
	}
	if got := clampMediaSeekSeconds(15*time.Second, 10*time.Second); got != 10 {
		t.Fatalf("clampMediaSeekSeconds(15s, 10s) = %v, want 10", got)
	}

	a := &state.App{CurrentID: "sess-media-bar"}
	v := newView(a, &Host{})
	pal := theme.Compute(false, theme.AccentBlue, 0.5)
	pal.Reduced = true
	posSig := ui.NewSignal(0 * time.Second)
	durSig := ui.NewSignal(0 * time.Second)
	seekCalls := 0
	var lastSeek time.Duration
	acceptSeek := true
	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		v.buildMediaControlBar("test-bar", mediaControlSpec{
			playing:  func() bool { return false },
			pos:      posSig.Get,
			dur:      durSig.Get,
			muted:    func() bool { return false },
			loop:     func() bool { return false },
			rate:     func() float64 { return 1 },
			onToggle: func() {},
			onSeek: func(d time.Duration) {
				seekCalls++
				lastSeek = d
				if acceptSeek {
					posSig.Set(d)
				}
			},
			onMute: func() {},
			onLoop: func() {},
			onRate: func(float64) {},
		})
	}, 420, 80)
	defer tt.Close()
	tt.Frame()
	if untracked := tt.Untracked(); len(untracked) > 0 {
		t.Fatalf("buildMediaControlBar 存在 Untracked 读取：%v", untracked)
	}
	if static := tt.StaticEffects(); len(static) > 0 {
		t.Fatalf("buildMediaControlBar 存在 StaticEffects：%v", static)
	}

	sliderRect, ok := tt.Find(locales.MediaSeekSliderLabel())
	if !ok {
		t.Fatalf("未找到音频进度条滑块")
	}
	tt.ClickAt(sliderRect.Center())
	tt.Frame()
	if seekCalls != 0 {
		t.Fatalf("dur <= 0 时点击进度条不应触发 onSeek，got=%d", seekCalls)
	}

	durSig.Set(30 * time.Second)
	posSig.Set(6 * time.Second)
	tt.Frame()
	tt.Frame()
	sliderRect, _ = tt.Find(locales.MediaSeekSliderLabel())
	tt.ClickAt(sliderRect.Center())
	tt.Frame()
	if seekCalls != 1 || lastSeek < 12*time.Second || lastSeek > 18*time.Second {
		t.Fatalf("dur=30s 点击中点应 seek 到约 15s，got calls=%d last=%v", seekCalls, lastSeek)
	}
	if !slices.Contains(tt.Texts(), "00:30") {
		t.Fatalf("音频控制条应展示总时长 00:30，got=%v", tt.Texts())
	}

	acceptSeek = false
	posSig.Set(9 * time.Second)
	tt.Frame()
	tt.ClickAt(ui.Point{X: sliderRect.X + sliderRect.W*0.8, Y: sliderRect.Y + sliderRect.H/2})
	tt.Frame()
	tt.Frame()
	if !slices.Contains(tt.Texts(), "00:09") {
		t.Fatalf("松手后应回同步到真实位置 00:09，got=%v", tt.Texts())
	}
}

func TestVideoFullscreenFlightInterruptAndLayerOrder(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 640, 360))
	dec := &stubVideoDecoder{frames: 40, step: 100 * time.Millisecond, img: img}
	vp, err := ui.NewVideoPlayer(dec)
	if err != nil {
		t.Fatalf("NewVideoPlayer: %v", err)
	}
	vp.Pause()
	t.Cleanup(vp.Close)

	a := &state.App{CurrentID: "sess-fs-flight"}
	v := newView(a, &Host{})
	st := &TabState{Path: "clip.mp4", Mode: ModeVideo, VideoPlayer: vp}
	pal := theme.Compute(false, theme.AccentBlue, 0.5)
	pal.Reduced = false
	bgClicks := 0

	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Box().Style(s.Width(760), s.Height(s.Fill), s.Background(s.RGB(245, 245, 247))).Children(func() {
				ui.Box().Key("bg-btn").Label("底层测试按钮").Style(s.Width(120), s.Height(40), s.Margin(24)).OnClick(func() {
					bgClicks++
				})
			})
			ui.Column().Style(s.Width(520), s.Height(s.Fill)).Children(func() {
				ui.Box().Style(s.Height(40), s.Width(s.Fill), s.Background(s.RGB(255, 255, 255)))
				v.buildVideoPreviewPane(31, st)
			})
		})
	}, 1280, 760)
	defer tt.Close()
	tt.SetLocale("zh-Hans")
	tt.Frame()
	tt.Frame()

	stepFrames := func(n int, dt time.Duration) {
		for range n {
			tt.Advance(dt)
			tt.Frame()
		}
	}

	if err := tt.Click(locales.PreviewVideoFullscreen()); err != nil {
		t.Fatalf("点击全屏失败：%v", err)
	}
	stepFrames(10, 16*time.Millisecond)
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	stepFrames(3, 16*time.Millisecond)

	if err := tt.Click("底层测试按钮"); err != nil || bgClicks != 1 {
		t.Fatalf("退出飞回途中模态锁未解除：err=%v bgClicks=%d", err, bgClicks)
	}
	stepFrames(25, 16*time.Millisecond)
	if _, ok := tt.Find(locales.PreviewVideoExitFullscreen()); ok {
		t.Fatalf("退出飞回落定后全屏浮层应已卸载")
	}

	if err := tt.Click(locales.PreviewVideoFullscreen()); err != nil {
		t.Fatalf("二次点击全屏失败：%v", err)
	}
	stepFrames(26, 16*time.Millisecond)
	if err := tt.Click(locales.PreviewVideoExitFullscreen()); err != nil {
		t.Fatalf("稳态点击退出全屏失败：%v", err)
	}
	stepFrames(6, 16*time.Millisecond)
	tt.Key(0, ui.KeyF)
	stepFrames(24, 16*time.Millisecond)
	if err := tt.Click(locales.PreviewVideoExitFullscreen()); err != nil {
		t.Fatalf("半途折返后点击退出全屏被遮挡失败：%v", err)
	}
	stepFrames(30, 16*time.Millisecond)
	if _, ok := tt.Find(locales.PreviewVideoExitFullscreen()); ok {
		t.Fatalf("最终退出后全屏浮层应已卸载")
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("全屏 FLIP 全程存在 Untracked：%v", u)
	}
	if o := tt.OwnedWrites(); len(o) > 0 {
		t.Fatalf("全屏 FLIP 全程存在 OwnedWrites：%v", o)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("全屏 FLIP 全程存在 StaticEffects：%v", se)
	}
}
