// inline_video_view_test.go 验证对话 Markdown 裸画布内联视频的安全路径校验、激活播放、滚出释放与解码失败降级。
package markdown

import (
	"image"
	"image/color"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit/pane"
	"plume/internal/infra/locales"
	uimd "plume/internal/ui/engines/markdown"
	"plume/internal/ui/tokens/theme"
)

func makeTestPosterBitmap() *ui.Bitmap {
	img := image.NewRGBA(image.Rect(0, 0, 16, 9))
	for y := range 9 {
		for x := range 16 {
			img.SetRGBA(x, y, color.RGBA{R: 30, G: 44, B: 68, A: 255})
		}
	}
	return ui.NewBitmap(img)
}

func TestResolveLocalVideoPathRejectsRemoteAndUnsafe(t *testing.T) {
	dir := t.TempDir()
	clip := filepath.Join(dir, "demo.mp4")
	if err := os.WriteFile(clip, []byte("fake-mp4"), 0o600); err != nil {
		t.Fatal(err)
	}
	a := &state.App{}
	val := localImagePathValidator(a, dir)

	if _, err := resolveLocalVideoPath(dir, "https://example.com/a.mp4", val); err == nil {
		t.Fatalf("远程 https 视频链接必须被拒绝")
	}
	if _, err := resolveLocalVideoPath(dir, "http://example.com/a.mp4", val); err == nil {
		t.Fatalf("远程 http 视频链接必须被拒绝")
	}
	if _, err := resolveLocalVideoPath(dir, "../outside.mp4", val); err == nil {
		t.Fatalf("目录穿越视频路径必须被拒绝")
	}
	got, err := resolveLocalVideoPath(dir, "demo.mp4", val)
	if err != nil {
		t.Fatalf("合法工作区相对视频路径应放行：%v", err)
	}
	want, _ := filepath.EvalSymlinks(clip)
	if got != want {
		t.Fatalf("解析路径不符：got=%q want=%q", got, want)
	}
}

func TestMarkdownInlineVideoActivateHandoffAndCleanup(t *testing.T) {
	dir := t.TempDir()
	good := filepath.Join(dir, "demo.mp4")
	bad := filepath.Join(dir, "broken.mkv")
	for _, p := range []string{good, bad} {
		if err := os.WriteFile(p, []byte("stub-video"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	posterBmp := makeTestPosterBitmap()
	var handedPath string
	var handedAuto bool

	h := &Host{Deps: Deps{
		VideoThumbState: func(absPath string, _ int) (pane.VideoThumbMeta, bool) {
			if filepath.Base(absPath) == "broken.mkv" {
				return pane.VideoThumbMeta{Failed: true}, false
			}
			return pane.VideoThumbMeta{
				Bitmap:   posterBmp,
				Width:    1280,
				Height:   720,
				Duration: 18 * time.Second,
			}, false
		},
		OpenFilePreviewAtTime: func(path string, _ time.Duration, autoplay bool) {
			handedPath, handedAuto = path, autoplay
		},
	},
	}
	h.inlineVideoManager().openFn = func(string) (*ui.VideoPlayer, error) {
		return ui.NewVideoPlayer(newStubInlineVideoDecoder(40, 200*time.Millisecond))
	}

	a := &state.App{CurrentID: "sess-v"}
	pal := theme.Compute(false, theme.AccentBlue, 0.5)
	pal.Reduced = true
	mounted := ui.NewSignal(true)

	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		ui.Show(mounted.Get, func() {
			opts := OptionsForSession(a, h, pal, dir, "sess-v", 1, KindReply)
			uimd.View("![修复录屏](demo.mp4)\n\n[坏格式](broken.mkv)", opts).Key("md-vid")
		})
	}, 640, 420)
	defer tt.Close()
	tt.SetLocale("zh-Hans")
	tt.Frame()
	deadline := time.NewTimer(2 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for !tt.HasText("0:18") {
		tt.Frame()
		if tt.HasText("0:18") {
			break
		}
		select {
		case <-ticker.C:
		case <-deadline.C:
			t.Fatalf("等待后台视频路径解析完成超时，海报态未显示时长 0:18，texts=%v", tt.Texts())
		}
	}

	// 1. 合法视频展示海报时长，坏格式降级回普通链接文字。
	if !tt.HasText("坏格式") {
		t.Fatalf("解码失败的 mkv 应降级为普通链接，texts=%v", tt.Texts())
	}

	// 2. 点击海报播放按钮原地激活，且单活跃管理器持有该槽位。
	if err := tt.Click("修复录屏"); err != nil {
		t.Fatalf("点击视频海报播放失败：%v", err)
	}
	tt.Frame()
	if k, vp := h.inlineVideoManager().PeekActive(""); k == "" || vp == nil {
		t.Fatalf("点击海报后应激活内联播放器，got key=%q vp=%v", k, vp)
	}

	// 3. 点击角落「在预览面板打开」应交接给右侧面板并释放内联槽位。
	if err := tt.Click(locales.ToolOpenInPreviewTooltip()); err != nil {
		t.Fatalf("激活态点击右侧预览交接按钮失败：%v", err)
	}
	tt.Frame()
	wantGood, _ := filepath.EvalSymlinks(good)
	if handedPath != wantGood || !handedAuto {
		t.Fatalf("交接右侧预览参数不符：path=%q want=%q auto=%v", handedPath, wantGood, handedAuto)
	}
	if k, vp := h.inlineVideoManager().PeekActive(""); k != "" || vp != nil {
		t.Fatalf("交接后原内联槽位必须已释放，got key=%q vp=%v", k, vp)
	}

	// 4. 再次激活后卸载视图（模拟虚拟列表滚出），必须自动释放播放器。
	if err := tt.Click("修复录屏"); err != nil {
		t.Fatalf("二次点击海报失败：%v", err)
	}
	tt.Frame()
	mounted.Set(false)
	tt.Frame()
	if k, vp := h.inlineVideoManager().PeekActive(""); k != "" || vp != nil {
		t.Fatalf("滚出卸载后必须自动释放内联播放器，got key=%q vp=%v", k, vp)
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("内联视频渲染存在 Untracked：%v", u)
	}
	if o := tt.OwnedWrites(); len(o) > 0 {
		t.Fatalf("内联视频渲染存在 OwnedWrites：%v", o)
	}
}

func TestMarkdownInlineVideoRejectedPathTriggersOnLinkFallback(t *testing.T) {
	dir := t.TempDir()
	a := &state.App{CurrentID: "sess-missing"}
	h := &Host{Deps: Deps{
		VideoThumbState: func(string, int) (pane.VideoThumbMeta, bool) {
			return pane.VideoThumbMeta{}, false
		},
	}}
	v := newView(a, h)
	pal := theme.Compute(false, theme.AccentBlue, 0.5)
	var linked string
	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		v.renderMarkdownInlineVideo(
			uimd.VideoBlockInfo{URL: "missing.mp4", Alt: "缺失录屏"},
			"", dir, "sess-missing", 1,
			func(dest string) { linked = dest },
		)
	}, 400, 120)
	defer tt.Close()
	tt.Frame()

	deadline := time.NewTimer(2 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for {
		tt.Frame()
		if _, ok := tt.AccessByRole(ui.RoleButton, "缺失录屏"); ok {
			break
		}
		select {
		case <-ticker.C:
		case <-deadline.C:
			t.Fatalf("缺失视频解析失败后未回退为可点击链接按钮，texts=%v", tt.Texts())
		}
	}
	if err := tt.Click("缺失录屏"); err != nil {
		t.Fatalf("点击缺失视频回退链接失败：%v", err)
	}
	if linked != "missing.mp4" {
		t.Fatalf("缺失视频回退链接应触发 OnLink(%q)，实际=%q", "missing.mp4", linked)
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("缺失视频回退存在 Untracked：%v", u)
	}
	if o := tt.OwnedWrites(); len(o) > 0 {
		t.Fatalf("缺失视频回退存在 OwnedWrites：%v", o)
	}
}
