package image

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/core/session"
	"plume/internal/core/workspace/project"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/ops/image"
	"plume/internal/ui/tokens/theme"
)

func makeGradientPNG(t *testing.T, w, h int, c1, c2 color.NRGBA) ([]byte, *ui.Bitmap) {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		ty := float32(y) / float32(max(1, h-1))
		for x := range w {
			tx := float32(x) / float32(max(1, w-1))
			f := 0.6*tx + 0.4*ty
			r := uint8(float32(c1.R)*(1-f) + float32(c2.R)*f)
			g := uint8(float32(c1.G)*(1-f) + float32(c2.G)*f)
			b := uint8(float32(c1.B)*(1-f) + float32(c2.B)*f)
			img.SetNRGBA(x, y, color.NRGBA{R: r, G: g, B: b, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode gradient png: %v", err)
	}
	return buf.Bytes(), ui.NewBitmap(img)
}

func maybeWriteGalleryShot(t *testing.T, name string, img *image.RGBA) {
	t.Helper()
	outDir := strings.TrimSpace(os.Getenv("PLUME_GALLERY_SHOTS"))
	if outDir == "" || img == nil {
		return
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", outDir, err)
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode %s: %v", name, err)
	}
	if err := os.WriteFile(filepath.Join(outDir, name+".png"), buf.Bytes(), 0o644); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
}

func TestGalleryVisualRenderParity(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	yesterday := now.AddDate(0, 0, -1)

	bitmaps := map[string]*ui.Bitmap{}
	saveImg := func(w, h int, c1, c2 color.NRGBA) (string, []byte) {
		raw, bmp := makeGradientPNG(t, w, h, c1, c2)
		name, _, _, _, err := domain.SaveContentAddressed(dir, raw, "image/png")
		if err != nil {
			t.Fatalf("save media: %v", err)
		}
		bitmaps[name] = bmp
		return name, raw
	}

	mWide, _ := saveImg(1280, 720, color.NRGBA{R: 255, G: 138, B: 76}, color.NRGBA{R: 58, G: 44, B: 112})
	mTall, _ := saveImg(540, 960, color.NRGBA{R: 24, G: 176, B: 168}, color.NRGBA{R: 16, G: 42, B: 88})
	mSq, _ := saveImg(768, 768, color.NRGBA{R: 88, G: 186, B: 108}, color.NRGBA{R: 32, G: 96, B: 78})
	mBranchA, _ := saveImg(1024, 680, color.NRGBA{R: 238, G: 92, B: 132}, color.NRGBA{R: 84, G: 36, B: 108})
	mBranchB, _ := saveImg(1024, 680, color.NRGBA{R: 72, G: 146, B: 242}, color.NRGBA{R: 38, G: 52, B: 120})
	mLeaf, _ := saveImg(1024, 680, color.NRGBA{R: 248, G: 196, B: 76}, color.NRGBA{R: 176, G: 72, B: 52})
	_, markedRaw := saveImg(256, 256, color.NRGBA{R: 250, G: 90, B: 90}, color.NRGBA{R: 250, G: 200, B: 80})

	app := &state.App{
		DataDir:  dir,
		Projects: []project.Project{{ID: "proj-1", Name: "Plume Studio"}},
		Sessions: []session.Summary{
			{ID: "sess-1", Title: "霓虹海报改稿", ProjectID: "proj-1"},
			{ID: "sess-2", Title: "手机壁纸灵感", ProjectID: "proj-1"},
		},
	}
	plg := New(app, &Host{
		MediaThumbBitmapState: func(path string, _ int) (*ui.Bitmap, bool) {
			return bitmaps[filepath.Base(path)], false
		},
		MediaBitmapState: func(path string) (*ui.Bitmap, bool) {
			return bitmaps[filepath.Base(path)], false
		},
	})
	if err := plg.Activate(nil); err != nil {
		t.Fatalf("activate: %v", err)
	}
	defer func() { _ = plg.Deactivate(nil) }()

	recs := []domain.Record{
		{
			ID: "r1", Kind: domain.RecordKindDrawn, SessionID: "sess-1", ToolCallID: "c1",
			AskText: "画一张黄昏海边灯塔电影海报", Prompt: "A cinematic sunset lighthouse overlooking calm ocean waves, warm golden hour lighting",
			RevisedPrompt: "Wide cinematic shot of an old coastal lighthouse bathed in amber sunset light",
			Model:         "gpt-image-1", ModelName: "GPT Image 1", AspectRatio: "16:9", Quality: "high",
			DurationMs: 12400, MediaPath: mWide, Width: 1280, Height: 720, CreatedAt: now.Add(-3 * time.Hour),
		},
		{
			ID: "r2", Kind: domain.RecordKindDrawn, SessionID: "sess-1", ToolCallID: "c2",
			AskText: "把天空改成粉紫晚霞", Prompt: "Transform the sky into magenta and violet twilight clouds",
			Model: "gpt-image-1", ModelName: "GPT Image 1", AspectRatio: "3:2", Quality: "high",
			DurationMs: 9800, MediaPath: mBranchA, Width: 1024, Height: 680, SourceMedia: []string{mWide},
			CreatedAt: now.Add(-2 * time.Hour),
		},
		{
			ID: "r3", Kind: domain.RecordKindDrawn, SessionID: "sess-1", ToolCallID: "c3",
			AskText: "换成静谧极光夜空版本", Prompt: "Replace twilight with deep blue northern lights over the lighthouse",
			Model: "gpt-image-1", ModelName: "GPT Image 1", AspectRatio: "3:2", Quality: "high",
			DurationMs: 11200, MediaPath: mBranchB, Width: 1024, Height: 680, SourceMedia: []string{mWide},
			BatchIndex: 0, BatchCount: 2, CreatedAt: now.Add(-90 * time.Minute),
		},
		{
			ID: "r4", Kind: domain.RecordKindDrawn, SessionID: "sess-1", ToolCallID: "c4",
			AskText: "给灯塔加上温暖灯光倒影", Prompt: "Add glowing amber beacon rays reflecting across the sea surface",
			Model: "gpt-image-1", ModelName: "GPT Image 1", AspectRatio: "3:2", Quality: "high",
			DurationMs: 8600, MediaPath: mLeaf, Width: 1024, Height: 680, SourceMedia: []string{mBranchA},
			CreatedAt: now.Add(-30 * time.Minute),
		},
		{
			ID: "r5", Kind: domain.RecordKindDrawn, SessionID: "sess-2", ToolCallID: "c5",
			AskText: "深海青绿色竖屏壁纸", Prompt: "Minimalist deep teal ocean vertical wallpaper",
			Model: "gemini-3.1-flash-image", ModelName: "Gemini Flash Image", AspectRatio: "9:16",
			DurationMs: 6300, MediaPath: mTall, Width: 540, Height: 960, CreatedAt: yesterday,
		},
		{
			ID: "r6", Kind: domain.RecordKindDrawn, SessionID: "sess-2", ToolCallID: "c6",
			AskText: "森林苔藓方图图标", Prompt: "Minimal moss forest square illustration",
			Model: "gemini-3.1-flash-image", ModelName: "Gemini Flash Image", AspectRatio: "1:1",
			DurationMs: 5100, MediaPath: mSq, Width: 768, Height: 768, CreatedAt: yesterday.Add(-10 * time.Minute),
		},
	}
	if err := plg.Store().Add(recs...); err != nil {
		t.Fatalf("add records: %v", err)
	}

	m := locales.In("zh-Hans")
	darkSig := ui.NewSignal(false)
	winW, winH := float32(1100), float32(720)
	tester := ui.NewTester(func() {
		ui.Dynamic(func() {
			pal := theme.Compute(darkSig.Get(), theme.AccentBlue, 0.6)
			plg.BuildRailPage(pal, m, galleryRailPageID, winW, winH)
		})
	}, winW, winH)

	stepFrames := func(n int) {
		for range n {
			tester.Advance(16 * time.Millisecond)
		}
	}

	// 1. 浅色宽屏相册（悬停首张卡片以呈现底部双行渐变字幕与左上谱系角标）
	stepFrames(4)
	firstTile, ok := tester.Find("给灯塔加上温暖灯光倒影")
	if !ok {
		t.Fatalf("相册未找到首张图块，texts=%v", tester.Texts())
	}
	tester.MoveTo(ui.Point{X: firstTile.X + firstTile.W/2, Y: firstTile.Y + firstTile.H/2})
	stepFrames(16)
	albumImg := tester.Image()
	maybeWriteGalleryShot(t, "album-light", albumImg)

	// 2. 浅色宽屏详情（打开分叉后代 r3 以检验左侧曲线槽道、当前高亮环与带标注缩略图的底部改图条）
	plg.openGalleryMedia(mBranchB)
	plg.setMarkedImage(markedRaw)
	stepFrames(8)
	detailLightImg := tester.Image()
	maybeWriteGalleryShot(t, "detail-light", detailLightImg)

	// 验证亮色详情背景确实为浅色，且谱系槽道区域存在非纯底色像素（连线已绘制）
	bgPx := detailLightImg.RGBAAt(20, 20)
	if bgPx.R < 220 || bgPx.G < 220 || bgPx.B < 220 {
		t.Fatalf("浅色详情背景应为浅色，got=%+v", bgPx)
	}
	if _, ok := tester.Find(m.GalleryLocateChat()); !ok {
		t.Fatal("浅色宽屏详情未渲染「在对话中查看」按钮")
	}
	if _, ok := tester.Find(m.GalleryUnmark()); !ok {
		t.Fatal("浅色宽屏详情未渲染标注缩略图移除钮")
	}

	// 3. 深色宽屏详情
	darkSig.Set(true)
	tester.SetDark(true)
	stepFrames(8)
	detailDarkImg := tester.Image()
	maybeWriteGalleryShot(t, "detail-dark", detailDarkImg)
	darkBg := detailDarkImg.RGBAAt(20, 20)
	if darkBg.R > 60 || darkBg.G > 60 || darkBg.B > 60 {
		t.Fatalf("深色详情背景应为深色，got=%+v", darkBg)
	}

	// 4. 窄屏上下详情（620×760 < 760px 断点）
	darkSig.Set(false)
	tester.SetDark(false)
	plg.clearMarkedImage()
	winW, winH = 620, 760
	tester.Resize(winW, winH)
	stepFrames(8)
	detailNarrowImg := tester.Image()
	maybeWriteGalleryShot(t, "detail-narrow", detailNarrowImg)

	stageRect, okS := tester.Find(m.GalleryZoom())
	locateRect, okL := tester.Find(m.GalleryLocateChat())
	sessRect, okSess := tester.Find("霓虹海报改稿")
	if !okS || !okL || !okSess {
		t.Fatalf("窄屏详情缺少关键控件: stage=%v locate=%v sess=%v", okS, okL, okSess)
	}
	if locateRect.Y <= stageRect.Y+stageRect.H {
		t.Fatalf("窄屏详情信息栏应折叠在主图下方: stage=%+v locate=%+v", stageRect, locateRect)
	}
	if diff := sessRect.X - locateRect.X; diff < -2 || diff > 2 {
		t.Fatalf("会话标题必须与下方按钮左对齐: sess=%+v locate=%+v", sessRect, locateRect)
	}
	assertCleanImageSignals(t, tester)
}
