// video_thumb_tile_test.go 验证用户消息气泡 80×80 视频缩略图与全屏视频灯箱拉起。
package transcript

import (
	"image"
	"image/color"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	chatmd "plume/internal/app/chat/markdown"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/llm"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func TestUserBubbleVideoTileOpensVideoLightbox(t *testing.T) {
	dir := t.TempDir()
	clip := filepath.Join(dir, "demo.mp4")
	if err := os.WriteFile(clip, []byte("mp4-data"), 0o600); err != nil {
		t.Fatal(err)
	}
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	img.SetRGBA(0, 0, color.RGBA{R: 50, G: 90, B: 140, A: 255})
	bmp := ui.NewBitmap(img)

	a := &state.App{CurrentID: "sess-vid-tile"}
	h := &Host{
		Markdown: &chatmd.Host{
			VideoThumbState: func(string, int) (state.VideoThumbMeta, bool) {
				return state.VideoThumbMeta{Bitmap: bmp, Width: 1280, Height: 720, Duration: 14 * time.Second}, false
			},
		},
	}
	pal := theme.Compute(false, theme.AccentBlue, 0.5)
	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		ui.Column().Children(func() {
			refs := []llm.FileAttachment{{Name: "demo.mp4", Label: "demo.mp4", Path: clip, Kind: string(kit.AttachmentKindVideo)}}
			sent := kit.ResolveSentAttachments(nil, refs, "", locales.In("zh-Hans"))
			newView(a, h).buildUserBubbleImagesFor(nil, &state.ChatMessage{}, sent, nil, localeMsgsReader(), theme.Reader(), nil)
		})
	}, 480, 200)
	defer tt.Close()
	tt.SetLocale("zh-Hans")
	tt.Frame()
	tt.Frame()

	if !tt.HasText("0:14") {
		t.Fatalf("80×80 视频缩略图应展示短时长 0:14，texts=%v", tt.Texts())
	}
	if err := tt.Click(locales.PreviewVideoPlayerLabel() + " demo.mp4"); err != nil {
		t.Fatalf("点击 80×80 视频缩略图失败：%v", err)
	}
	tt.Frame()
	vlb := a.MainWindow().Lightbox.PeekVideo()
	if vlb == nil || vlb.Path != clip {
		t.Fatalf("点击视频缩略图应打开全屏视频灯箱：got=%+v want=%q", vlb, clip)
	}
	if vlb.Poster != bmp || vlb.NaturalWidth != 1280 || vlb.NaturalHeight != 720 {
		t.Fatalf("点击视频缩略图应透传封面与自然宽高：got poster=%v size=%dx%d", vlb.Poster, vlb.NaturalWidth, vlb.NaturalHeight)
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("80×80 视频缩略图存在 Untracked：%v", u)
	}
}
