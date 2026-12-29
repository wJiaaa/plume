// tool_video_test.go 验证工具调用媒体条识别视频产出、与图片同排 76×76 渲染及拉起全屏视频灯箱。
package cards

import (
	"encoding/json"
	"image"
	"image/color"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/kit/pane"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func TestToolMediaStripVideoThumbOpensVideoLightbox(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	img.SetRGBA(0, 0, color.RGBA{R: 36, G: 72, B: 108, A: 255})
	bmp := ui.NewBitmap(img)

	details, _ := json.Marshal(map[string]any{
		"shownVideos": []map[string]string{{"path": "/work/rec.mp4", "mimeType": "video/mp4"}},
	})
	members := []statetranscript.ToolGroupMember{{
		Call: &statetranscript.ToolCallEntry{Id: "tc-vid-1", Name: "record_window", Done: true, Details: details},
	}}

	sig := ToolMediaStripSignature(nil, members, nil)
	if sig == "" {
		t.Fatalf("含工具视频的媒体条签名不应为空")
	}

	a := &state.App{CurrentID: "sess-tool-vid"}
	releasedPane := ""
	h := &Host{
		VideoThumbState: func(string, int) (pane.VideoThumbMeta, bool) {
			return pane.VideoThumbMeta{Bitmap: bmp, Width: 1920, Height: 1080, Duration: 22 * time.Second}, false
		},
		BeforeOpenVideoLightbox: func(paneID string) { releasedPane = paneID },
	}
	pal := theme.Compute(false, theme.AccentBlue, 0.5)
	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		BuildToolMediaStrip(a, h, nil, "sess-tool-vid", "grp-1", members, nil)
	}, 480, 180)
	defer tt.Close()
	tt.SetLocale("zh-Hans")
	tt.Frame()
	tt.Frame()

	if !tt.HasText("0:22") {
		t.Fatalf("工具 76×76 视频缩略图应展示短时长 0:22，texts=%v", tt.Texts())
	}
	if err := tt.Click(locales.PreviewVideoPlayerLabel() + " rec.mp4"); err != nil {
		t.Fatalf("点击工具视频缩略图失败：%v", err)
	}
	tt.Frame()
	vlb := a.MainWindow().Lightbox.PeekVideo()
	if vlb == nil || vlb.Path != "/work/rec.mp4" {
		t.Fatalf("点击工具视频缩略图应打开全屏视频灯箱：got=%+v", vlb)
	}
	if vlb.Poster != bmp || vlb.NaturalWidth != 1920 || vlb.NaturalHeight != 1080 {
		t.Fatalf("点击工具视频缩略图应透传封面与自然宽高：got poster=%v size=%dx%d", vlb.Poster, vlb.NaturalWidth, vlb.NaturalHeight)
	}
	if releasedPane != "" {
		t.Fatalf("主窗格 paneID 应透传给 BeforeOpenVideoLightbox，got=%q", releasedPane)
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("工具视频缩略图存在 Untracked：%v", u)
	}
}
