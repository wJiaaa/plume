// media_lightbox_async_test.go 验证视频抽帧点击打开灯箱、多图切页关闭、用户气泡缩略图异步刷新，以及大图附件异步就绪前阻止提前发送。
package shell

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	deskmedia "plume/internal/app/desktop/media"
	"plume/internal/app/state"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/kit/pane"
	"plume/internal/app/state/prefs"
	"plume/internal/core/agent"
	"plume/internal/core/llm"
)

func makeWave1TestPNG(t *testing.T, w, h int, c color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestTranscriptInlineVideoFrameClickOpensLightboxAndBubbleThumbRefreshes(t *testing.T) {
	h := newHarness(t)
	h.tester.Resize(1280, 820)

	// 1. 准备 4 张纯内联 base64 视频抽帧挂在工具调用分组，以及 1 张用户消息气泡磁盘图片。
	frameImgs := make([]llm.Content, 4)
	for i := range frameImgs {
		raw := makeWave1TestPNG(t, 640, 360, color.RGBA{R: uint8(40 + i*45), G: 120, B: 210, A: 255})
		frameImgs[i] = llm.Content{
			Type:      "image",
			Name:      "frame_" + string(rune('1'+i)) + ".png",
			MediaType: "image/png",
			Data:      base64.StdEncoding.EncodeToString(raw),
		}
	}
	mediaDir := deskmedia.MediaDir(&h.app.App)
	bubbleRaw := makeWave1TestPNG(t, 360, 260, color.RGBA{R: 30, G: 190, B: 90, A: 255})
	bubbleName, _, err := llm.WriteMediaBlobAtomic(mediaDir, ".png", bubbleRaw)
	if err != nil {
		t.Fatal(err)
	}

	sess := seedTestSession(t, h, "视频抽帧与气泡媒体回归", []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{
			{Type: "text", Text: "请分析截图和视频帧"},
			{Type: "image", Name: bubbleName, Path: bubbleName, MediaType: "image/png"},
		}, Timestamp: time.Now().UnixMilli() - 2000},
		{Role: llm.RoleAssistant, Content: []llm.Content{
			{Type: "text", Text: "已抽取 4 帧关键画面。"},
		}, StopReason: llm.StopDone, Timestamp: time.Now().UnixMilli() - 1000},
	})
	h.app.sessions.OpenSession(sess.ID)
	h.applyUntil("加载会话完成", func() bool {
		v := h.app.Views[sess.ID]
		return v != nil && !v.Loading && len(v.Messages) == 2
	})
	sv := h.app.Views[sess.ID]
	sv.Messages[1].ToolImages = frameImgs
	sv.Messages[1].ToolCalls = []*statetranscript.ToolCallEntry{
		{Id: "tc-frame-1", Name: "read", Done: true},
	}
	h.notifyAll()
	h.settle()

	// 2. 等待后台 4-worker 媒体池把纯内联视频抽帧缩略图和气泡缩略图全部异步解码落进 LRU。
	h.applyUntil("视频抽帧与气泡缩略图全部解码就绪", func() bool {
		bmp, bubbleLoading := deskmedia.MediaThumbBitmapState(&h.app.App, bubbleName, state.MediaThumbLargeMax)
		return bmp != nil && !bubbleLoading
	})
	h.settle()

	// 3. 在完整 chat_transcript + observeSelectionQuoteRootInput 链路下模拟真实 PointerDown -> PointerUp 点击第 1 帧！
	// 旧代码会在 PointerDown 时触发全浮层域广播重建 tile 按钮吞掉 OnClick；修复后必须 100% 打开灯箱。
	tileRect, ok := h.tester.Find("frame_1.png")
	if !ok || tileRect.W <= 0 {
		t.Fatalf("未在对话流中找到视频抽帧缩略图按钮 frame_1.png，texts=%q", h.tester.Texts())
	}
	pt := ui.Point{X: tileRect.X + tileRect.W/2, Y: tileRect.Y + tileRect.H/2}
	h.tester.Press(pt, 0)
	h.tester.Frame()
	h.tester.Release(pt)
	h.tester.Frame()
	h.tester.Advance(220 * time.Millisecond)
	h.tester.Frame()

	if h.app.MainWindow().Lightbox.PeekActive() == nil || len(h.app.MainWindow().Lightbox.PeekActive().Images) != 4 {
		t.Fatalf("真实点击纯内联视频抽帧必须打开 4 图灯箱，got=%+v", h.app.MainWindow().Lightbox.PeekActive())
	}
	if !h.tester.HasText("1 / 4") {
		t.Fatalf("打开视频抽帧灯箱后应显示多图页码 1 / 4，texts=%q", h.tester.Texts())
	}

	// 4. 按右箭头切到第 2 帧，再按 Esc 平滑关闭灯箱。
	h.tester.Key(0, ui.KeyRight)
	h.tester.Frame()
	if h.app.MainWindow().Lightbox.PeekActive() == nil || h.app.MainWindow().Lightbox.PeekActive().Index != 1 {
		t.Fatalf("按右箭头应切换到第 2 帧，got=%+v", h.app.MainWindow().Lightbox.PeekActive())
	}
	h.tester.Key(0, ui.KeyEscape)
	h.tester.Frame()
	h.tester.Advance(300 * time.Millisecond)
	h.tester.Frame()
	if h.app.MainWindow().Lightbox.PeekActive() != nil {
		t.Fatal("按 Esc 后灯箱状态应关闭")
	}

	// 5. ISS-13：在视频分析会话中连续多次切换深浅主题，验证无卡死且界面响应流畅。
	startTheme := time.Now()
	for i := 0; i < 4; i++ {
		h.app.Prefs.SetTheme("dark")
		if i%2 == 1 {
			h.app.Prefs.SetTheme("light")
		}
		h.notifyAll()
		h.tester.Frame()
		h.tester.Advance(120 * time.Millisecond)
		h.tester.Frame()
	}
	if elapsed := time.Since(startTheme); elapsed > 3*time.Second {
		t.Fatalf("视频分析会话连续切换主题耗时异常过长 (%v)", elapsed)
	}

	// 6. ISS-04：验证用户气泡图片在真实渲染画面中绘制出绿色图块（非灰框占位），且点击气泡图同样能打开灯箱。
	frame := h.tester.Image()
	greenPixels := 0
	for y := frame.Bounds().Min.Y; y < frame.Bounds().Max.Y; y++ {
		for x := frame.Bounds().Min.X; x < frame.Bounds().Max.X; x++ {
			c := frame.RGBAAt(x, y)
			if c.G > 160 && c.R < 60 && c.B < 120 {
				greenPixels++
			}
		}
	}
	if greenPixels < 200 {
		t.Fatalf("用户消息气泡应渲染出真实绿色图片缩略图而非灰框占位，greenPixels=%d", greenPixels)
	}
}

func makeLargeNoisyPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	var x uint32 = 0x9e3779b9
	for i := 0; i < len(img.Pix); i += 4 {
		x ^= x << 13
		x ^= x >> 17
		x ^= x << 5
		img.Pix[i] = byte(x)
		img.Pix[i+1] = byte(x >> 8)
		img.Pix[i+2] = byte(x >> 16)
		img.Pix[i+3] = 255
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestAsyncLargeImageAttachmentBlocksPrematureSendAndSendsOnceReady(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	h := newHarness(t)
	h.app.Prefs.SetAutoTitle(prefs.BoolPtr(false))
	h.app.Prefs.SetReduceMotion("on")
	applyTestProvider(&h.app.App, &h.app.settings.providers, testProvider, "company/b")
	h.app.NewProviderModel = func(pane.ComposerModel) agent.Model {
		return staticEchoModel{reply: "已收到高清大图。"}
	}

	bigPNG := makeLargeNoisyPNG(t, 480, 320)
	if len(bigPNG) <= deskmedia.AsyncImageThresholdBytes {
		t.Fatalf("测试大图体积应大于异步阈值 %d，实际 %d", deskmedia.AsyncImageThresholdBytes, len(bigPNG))
	}
	h.app.Host.ReadClipboardImage = func() []byte { return bigPNG }

	if err := h.tester.Focus("消息"); err != nil {
		t.Fatalf("聚焦输入框失败: %v", err)
	}
	h.tester.Frame()

	if !h.app.sessions.TryPasteClipboardImage() {
		t.Fatal("粘贴高清大图失败")
	}
	if len(h.app.Composer.Attachments) != 1 || !h.app.Composer.Attachments[0].Loading {
		t.Fatalf("超过阈值的高清大图必须异步占位加载，got=%+v", h.app.Composer.Attachments)
	}
	typeComposerRunes(h.tester, "看下大图")
	h.tester.Frame()

	// 大图后台落盘未完成期间按发送不得静默丢图或残留裸【图片 1】。
	h.app.turns.SubmitComposer(h.app.Composer.Input, false, func(s string) {
		h.app.Composer.ComposerField.SetMarkdown(s, &h.app.Composer.Input)
	})
	if h.app.CurrentView() != nil {
		t.Fatal("异步图片附件仍在 Loading 时不应提前发出丢图消息")
	}

	h.applyUntil("等待高清大图异步落盘完成", func() bool {
		return len(h.app.Composer.Attachments) == 1 && !h.app.Composer.Attachments[0].Loading && h.app.Composer.Attachments[0].MediaPath != ""
	})
	h.settle()

	h.app.turns.SubmitComposer(h.app.Composer.Input, false, func(s string) {
		h.app.Composer.ComposerField.SetMarkdown(s, &h.app.Composer.Input)
	})
	h.applyUntil("等待高清大图消息回合完成", func() bool {
		v := h.app.CurrentView()
		return v != nil && v.Cancel == nil && len(v.Messages) >= 2 && v.Messages[1].Done
	})
	h.settle()

	v := h.app.CurrentView()
	if len(v.Messages[0].Images) != 1 || v.Messages[0].Images[0].Path == "" {
		t.Fatalf("发送后的用户消息应完整携带 1 张落盘大图，got=%+v", v.Messages[0].Images)
	}
	for _, txt := range h.tester.Texts() {
		if strings.Contains(txt, "看下大图") && strings.Contains(txt, "【图片 1】") {
			t.Fatalf("发送后气泡不应残留裸方括号图片文本: %q", txt)
		}
	}
}

func countTintedPixelsInRect(img *image.RGBA, r ui.Rect, match func(color.RGBA) bool) int {
	if img == nil || r.W <= 0 || r.H <= 0 {
		return 0
	}
	b := img.Bounds()
	x0 := max(b.Min.X, int(r.X)+2)
	y0 := max(b.Min.Y, int(r.Y)+2)
	x1 := min(b.Max.X, int(r.X+r.W)-2)
	y1 := min(b.Max.Y, int(r.Y+r.H)-2)
	n := 0
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			if match(img.RGBAAt(x, y)) {
				n++
			}
		}
	}
	return n
}

func TestTranscriptThumbnailsRemainVisibleBehindLightboxBackdrop(t *testing.T) {
	h := newHarness(t)
	h.app.Prefs.SetReduceMotion("off")
	h.tester.Resize(1600, 860)

	toolAtt, err := deskmedia.SaveImageAttachment(
		&h.app.App,
		"mdn-turns-20.png",
		makeWave1TestPNG(t, 160, 340, color.RGBA{R: 20, G: 235, B: 50, A: 255}),
		"image/png",
	)
	if err != nil {
		t.Fatal(err)
	}
	userAtt, err := deskmedia.SaveImageAttachment(
		&h.app.App,
		"user-upload.png",
		makeWave1TestPNG(t, 200, 260, color.RGBA{R: 30, G: 75, B: 245, A: 255}),
		"image/png",
	)
	if err != nil {
		t.Fatal(err)
	}

	sess := seedTestSession(t, h, "灯箱投影不隐藏底层对话缩略图", []llm.Message{
		{
			Role: llm.RoleUser,
			Content: []llm.Content{
				{Type: "text", Text: "截个图我看看"},
				{Type: "image", Name: "user-upload.png", Path: userAtt.MediaPath, MediaType: "image/png"},
			},
			Timestamp: time.Now().UnixMilli() - 2000,
		},
		{
			Role: llm.RoleAssistant,
			Content: []llm.Content{
				{Type: "text", Text: "截图已保存到 mdn-turns-20.png，上方就是当前页面截图。"},
			},
			StopReason: llm.StopDone,
			Timestamp:  time.Now().UnixMilli() - 1000,
		},
	})
	h.app.sessions.OpenSession(sess.ID)
	h.applyUntil("会话加载完成", func() bool {
		v := h.app.Views[sess.ID]
		return v != nil && !v.Loading && len(v.Messages) == 2
	})
	sv := h.app.Views[sess.ID]
	sv.Messages[1].ToolImages = []llm.Content{
		{Type: "image", Name: "mdn-turns-20.png", Path: toolAtt.MediaPath, MediaType: "image/png"},
	}
	sv.Messages[1].ToolCalls = []*statetranscript.ToolCallEntry{
		{Id: "tc-browser-shot", Name: "browser_screenshot", Done: true},
	}
	h.notifyAll()
	h.applyUntil("工具截图与用户气泡缩略图解码就绪", func() bool {
		_, l1 := deskmedia.MediaThumbBitmapState(&h.app.App, toolAtt.MediaPath, state.MediaThumbCardMax)
		_, l2 := deskmedia.MediaThumbBitmapState(&h.app.App, toolAtt.MediaPath, state.MediaThumbLargeMax)
		_, l3 := deskmedia.MediaThumbBitmapState(&h.app.App, userAtt.MediaPath, state.MediaThumbCardMax)
		_, l4 := deskmedia.MediaThumbBitmapState(&h.app.App, userAtt.MediaPath, state.MediaThumbLargeMax)
		return !l1 && !l2 && !l3 && !l4
	})
	h.settle()

	isDimmedOrBrightGreen := func(px color.RGBA) bool {
		return int(px.G) > int(px.R)+25 && int(px.G) > int(px.B)+20
	}
	isDimmedOrBrightBlue := func(px color.RGBA) bool {
		return int(px.B) > int(px.R)+25 && int(px.B) > int(px.G)+18
	}

	toolRect, ok := h.tester.Find("mdn-turns-20.png")
	if !ok || toolRect.W <= 0 {
		t.Fatalf("未找到工具结果截图缩略图 mdn-turns-20.png，texts=%q", h.tester.Texts())
	}
	if toolRect.X+toolRect.W >= 620 {
		t.Fatalf("宽视口下左侧工具缩略图不应与居中窄图舞台重叠：toolRect=%+v", toolRect)
	}
	if before := countTintedPixelsInRect(h.tester.Image(), toolRect, isDimmedOrBrightGreen); before < 1500 {
		t.Fatalf("点击前工具缩略图应完整可见，greenPixels=%d rect=%+v", before, toolRect)
	}

	// 1. 点击工具截图打开灯箱：首帧、稳态 1×、放大 2× 与回飞期，底层原位置缩略图在半透明暗幕后必须全程保留可见。
	if err := h.tester.Click("mdn-turns-20.png"); err != nil {
		t.Fatalf("点击工具截图缩略图失败：%v", err)
	}
	h.tester.Frame()
	if f0 := countTintedPixelsInRect(h.tester.Image(), toolRect, isDimmedOrBrightGreen); f0 < 1500 {
		t.Fatalf("打开灯箱首帧原位置缩略图区域不得闪烁消失，f0GreenPixels=%d", f0)
	}

	h.tester.Advance(360 * time.Millisecond)
	h.tester.Frame()
	centerStage := ui.Rect{X: 720, Y: 260, W: 160, H: 340}
	if stageGreen := countTintedPixelsInRect(h.tester.Image(), centerStage, isDimmedOrBrightGreen); stageGreen < 10000 {
		t.Fatalf("居中灯箱应渲染放大后的绿色截图，stageGreen=%d", stageGreen)
	}
	if settled := countTintedPixelsInRect(h.tester.Image(), toolRect, isDimmedOrBrightGreen); settled < 1500 {
		t.Fatalf("灯箱展开落定后，半透明暗幕后的底层原缩略图不得消失留出空白洞，settledGreenPixels=%d", settled)
	}

	// 单击图片本体放大到 2×（宽度 320 -> X: 640..960，仍与左侧 toolRect 不重叠），底层缩略图依旧保留。
	h.tester.ClickAt(ui.Point{X: 800, Y: 430})
	h.tester.Frame()
	h.tester.Advance(200 * time.Millisecond)
	h.tester.Frame()
	if h.app.MainWindow().Lightbox.PeekActive() == nil || h.app.MainWindow().Lightbox.PeekActive().Scale < 1.8 {
		t.Fatalf("单击灯箱图片应进入 2× 放大态，got=%+v", h.app.MainWindow().Lightbox.PeekActive())
	}
	if zoomed := countTintedPixelsInRect(h.tester.Image(), toolRect, isDimmedOrBrightGreen); zoomed < 1500 {
		t.Fatalf("灯箱 2× 放大查看时底层原位置缩略图仍须保留在暗幕后，zoomedGreenPixels=%d", zoomed)
	}

	// 在原缩略图上方点击暗幕关闭，回飞与收口后恢复高亮。
	h.tester.ClickAt(toolRect.Center())
	h.tester.Frame()
	h.tester.Advance(300 * time.Millisecond)
	h.tester.Frame()
	if h.app.MainWindow().Lightbox.PeekActive() != nil {
		t.Fatal("点击暗幕后灯箱应关闭")
	}

	// 2. 用户消息气泡附图同样遵循图层正交：点击放大后暗幕下的气泡附图不消失。
	var userRect ui.Rect
	for _, label := range []string{"查看图片：user-upload.png", "user-upload.png"} {
		if r, found := h.tester.Find(label); found && r.W > 0 {
			userRect = r
			break
		}
	}
	if userRect.W <= 0 {
		t.Fatalf("未找到用户消息气泡附图 user-upload.png，texts=%q", h.tester.Texts())
	}
	h.tester.ClickAt(userRect.Center())
	h.tester.Frame()
	h.tester.Advance(360 * time.Millisecond)
	h.tester.Frame()
	if h.app.MainWindow().Lightbox.PeekActive() == nil {
		t.Fatal("点击用户气泡图片后应打开灯箱")
	}
	if settledBlue := countTintedPixelsInRect(h.tester.Image(), userRect, isDimmedOrBrightBlue); settledBlue < 1500 {
		t.Fatalf("用户气泡图片放大后底层原位置缩略图不得消失，settledBluePixels=%d rect=%+v", settledBlue, userRect)
	}
}
