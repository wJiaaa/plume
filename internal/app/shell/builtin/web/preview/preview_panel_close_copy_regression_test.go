// preview_panel_close_copy_regression_test.go 回归验证交互预览两类缺陷：
//  1. 从右侧面板关闭切回对话流静帧态及宽度变化时，外层卡片严禁滞后/溢出，静帧激活按钮居中不挤压折行；
//  2. 点击「复制整页」必须真实调用 WriteClipboardImage 写入 PNG，缺少剪贴板写入器时报错而绝不误报成功，
//     且静帧态临时离屏抓图失败时可安全回退已有静帧 PNG。
package preview

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"math"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/web/preview"
	"plume/internal/ui/tokens/theme"
)

func absDiffU8(a, b uint8) int {
	if a >= b {
		return int(a - b)
	}
	return int(b - a)
}

func makeTestPNG(t *testing.T, w, h int, c color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode test png: %v", err)
	}
	return buf.Bytes()
}

func TestPreviewCardPosterCenteredAndWidthTracksContainerOnPanelClose(t *testing.T) {
	_, p, _, _ := newPreviewTestHarness(t)
	mZH := locales.In("zh-Hans")
	pal := theme.Compute(true, theme.AccentBlue, 0.6)
	pal.Reduced = true

	snap, err := p.Store().Upsert(domain.Snapshot{
		SessionID:  "sess-p1",
		Title:      "鹈鹕骑自行车",
		SourceKind: domain.SourceHTML,
		HTML:       "<div>pelican</div>",
		Published:  true,
		Height:     520,
	})
	if err != nil {
		t.Fatal(err)
	}
	detailsRaw, _ := json.Marshal(domain.CardDetails{
		SnapshotID: snap.ID,
		Title:      snap.Title,
		Published:  true,
		Height:     520,
	})
	// 模拟从右侧竖长面板关闭时 ReturnFromPanel 采集到的竖向静帧图。
	portraitPoster := makeTestPNG(t, 260, 420, color.RGBA{R: 205, G: 234, B: 253, A: 255})
	p.HostManager().StorePoster(snap.ID, portraitPoster)

	// 1. 先移入右侧面板并在窄对话列（480px）下渲染一帧。
	p.openInRightPanel(snap)
	curW := float32(480)
	curWSig := ui.NewSignal(curW)
	tester := ui.NewTester(func() {
		ui.Column().Key("chat-col").Style(s.Width(func() s.Length { return s.Px(curWSig.Get()) })).Children(func() {
			ui.DynamicOn(curWSig.Get, func(w float32) {
				p.BuildToolCard(mZH, stateplugins.ToolCardReq{
					PaneID: "main", SessionID: "sess-p1", CallID: "call-close", ToolName: domain.ToolName,
					Details: detailsRaw, Done: true, Width: w,
				})
			})
		})
	}, 900, 600)
	tester.SetLocale("zh-Hans")
	tester.Frame()

	// 2. 模拟用户点击右侧面板标签关闭按钮（CleanupPanelTab -> ReturnFromPanel），
	//    且在面板收起动画途中（仅推进 40ms，小于 140ms 防抖窗口）对话列扩宽至 760px。
	p.CleanupPanelTab(1, domain.PanelKind)
	curW = 760
	curWSig.Set(curW)
	tester.Advance(40 * time.Millisecond)
	tester.Frame()

	// 校验卡片宽度立即贴合对话列 760px，且「点击激活交互」文本水平居中、单行、不贴右边缘溢出。
	copyBtnRect, ok := tester.Find(mZH.PreviewWebCopyFullPage())
	if !ok {
		t.Fatalf("未找到复制按钮 %q", mZH.PreviewWebCopyFullPage())
	}
	moveBtnRect, ok := tester.Find(mZH.PreviewWebMoveToPanel())
	if !ok {
		t.Fatalf("未找到移入面板按钮 %q", mZH.PreviewWebMoveToPanel())
	}
	if moveBtnRect.X+moveBtnRect.W < curW-40 || moveBtnRect.X+moveBtnRect.W > curW+1 {
		t.Errorf("关闭右侧面板后预览卡片未同步贴合对话列宽 %.0fpx：copy=%+v move=%+v", curW, copyBtnRect, moveBtnRect)
	}

	// 推进超过防抖窗口后，通过真渲染像素校验静帧图水平居中、激活胶囊叠于中央而非被挤到右边缘。
	tester.Advance(200 * time.Millisecond)
	tester.Frame()
	img := tester.Image()
	if img == nil {
		t.Fatal("tester.Image() 返回 nil")
	}
	// 在静帧区上半部（y=70，避开正中激活胶囊）扫描浅蓝静帧图 RGB(205,234,253) 的水平边界。
	isPosterBlue := func(px color.RGBA) bool {
		return px.R >= 180 && px.G >= 210 && px.B >= 230
	}
	minBlueX, maxBlueX := -1, -1
	for x := 2; x < int(curW)-2; x++ {
		if isPosterBlue(img.RGBAAt(x, 70)) {
			if minBlueX < 0 {
				minBlueX = x
			}
			maxBlueX = x
		}
	}
	if minBlueX < 0 {
		t.Fatal("真渲染画面中未检测到静帧图区域")
	}
	posterCenterX := float64(minBlueX+maxBlueX) / 2
	wantCenterX := float64(curW) / 2
	if math.Abs(posterCenterX-wantCenterX) > 4 {
		t.Errorf("静帧图应水平居中于卡片（期望中心 x≈%.1f），实际蓝区 [%d..%d]（中心 x=%.1f）", wantCenterX, minBlueX, maxBlueX, posterCenterX)
	}
	// 在静帧区中线（y=37+150=187），静帧画布中央应清晰露出浅蓝静帧图（无居中遮罩挡画面），
	// 且右侧中线空白区 80px 内不得出现被横向推挤过去的胶囊边框/文本（轻量激活胶囊叠于右下角卡片内）。
	centerMidPx := img.RGBAAt(int(curW)/2, 187)
	if !isPosterBlue(centerMidPx) {
		t.Errorf("有静帧海报时画布中心应清晰露出静帧图（胶囊位于右下角）：卡片中心 (%.0f,187) got %+v", curW/2, centerMidPx)
	}
	bgRef := img.RGBAAt(20, 187)
	rightEdgeDiff := 0
	for y := 150; y <= 225; y++ {
		for x := int(curW) - 85; x <= int(curW)-4; x++ {
			px := img.RGBAAt(x, y)
			if absDiffU8(px.R, bgRef.R)+absDiffU8(px.G, bgRef.G)+absDiffU8(px.B, bgRef.B) > 12 {
				rightEdgeDiff++
			}
		}
	}
	if rightEdgeDiff > 0 {
		t.Errorf("静帧激活按钮被横向推至卡片右边缘：右侧空白区出现 %d 个非背景像素（bgRef=%+v）", rightEdgeDiff, bgRef)
	}

	// 3. 反向缩窄对话列（如重新打开右侧面板，760px -> 460px，同样在 40ms 内）：
	//    外层卡片绝不能保持旧的 760px 导致右侧溢出。
	curW = 460
	curWSig.Set(curW)
	tester.Advance(40 * time.Millisecond)
	tester.Frame()
	narrowMoveRect, ok := tester.Find(mZH.PreviewWebMoveToPanel())
	if !ok {
		t.Fatalf("缩窄后未找到移入面板按钮")
	}
	if narrowMoveRect.X+narrowMoveRect.W > curW+1 {
		t.Errorf("对话列缩窄至 %.0fpx 时预览卡片外层发生横向溢出：moveBtn=%+v", curW, narrowMoveRect)
	}

	// 4. 在带静帧图的卡片上点击激活按钮，仍应正常触发对话流激活。
	if err := tester.Click(mZH.PreviewWebClickToActivate()); err != nil {
		t.Fatalf("点击带静帧图的激活按钮失败：%v", err)
	}
	tester.Frame()
	if !p.HostManager().cardSnapshot(snap.ID).activeInChat {
		t.Fatal("点击带静帧图的激活按钮后 activeInChat 应置为 true")
	}
}

type failingCaptureWV struct {
	fakeLiveWV
	captureErr error
}

func (f *failingCaptureWV) CapturePage() ([]byte, error) {
	return nil, f.captureErr
}

func TestPreviewCopyFullPageWritesClipboardAndRejectsMissingWriter(t *testing.T) {
	dir := t.TempDir()
	mZH := locales.In("zh-Hans")

	type toastEvent struct {
		title string
		tp    string
	}
	toastCh := make(chan toastEvent, 8)
	var uiMu sync.Mutex
	var a *state.App
	a = &state.App{
		DataDir: dir,
		RT: state.NewRuntime(state.RuntimeOptions{
			DataDir: dir,
			Dispatch: func(fn func()) {
				uiMu.Lock()
				prev := len(a.PendingToasts)
				fn()
				var added []toastEvent
				for i := prev; i < len(a.PendingToasts); i++ {
					added = append(added, toastEvent{title: a.PendingToasts[i].Title, tp: a.PendingToasts[i].Type})
				}
				uiMu.Unlock()
				for _, ev := range added {
					toastCh <- ev
				}
			},
		}),
		CurrentID: "sess-copy",
		Prefs:     state.DefaultPreferences(),
		Sessions:  []session.Summary{{ID: "sess-copy", Title: "Copy"}},
		Views:     map[string]*state.SessionView{"sess-copy": {Id: "sess-copy"}},
	}
	p := New(a, nil)
	if err := p.Activate(nil); err != nil {
		t.Fatalf("Activate failed: %v", err)
	}
	t.Cleanup(func() { _ = p.Deactivate(context.Background()) })

	snap, err := p.Store().Upsert(domain.Snapshot{
		SessionID:  "sess-copy",
		Title:      "Copy Card",
		SourceKind: domain.SourceHTML,
		HTML:       "<div>copy</div>",
		Published:  true,
	})
	if err != nil {
		t.Fatal(err)
	}
	posterPNG := makeTestPNG(t, 32, 24, color.RGBA{R: 120, G: 200, B: 140, A: 255})
	p.HostManager().StorePoster(snap.ID, posterPNG)

	waitToast := func() toastEvent {
		t.Helper()
		select {
		case ev := <-toastCh:
			return ev
		case <-time.After(3 * time.Second):
			t.Fatal("等待复制 Toast 超时")
			return toastEvent{}
		}
	}

	// 1. WriteClipboardImage 为 nil 且非运行中 App 时：绝不能假报「已将整页截图复制到剪贴板」，必须返回错误 Toast。
	p.copyFullPageAsync(snap.ID, mZH)
	evNil := waitToast()
	if evNil.tp != "error" || evNil.title == mZH.PreviewWebCopySuccess() {
		t.Fatalf("缺少剪贴板写入器时严禁误报复制成功，实际 toast=%+v", evNil)
	}

	// 2. 注入 WriteClipboardImage 后：必须真实收到合法 PNG 字节并弹出成功 Toast。
	writtenCh := make(chan []byte, 1)
	a.Host.WriteClipboardImage = func(b []byte) error {
		writtenCh <- append([]byte(nil), b...)
		return nil
	}
	p.copyFullPageAsync(snap.ID, mZH)
	evOK := waitToast()
	if evOK.tp == "error" || evOK.title != mZH.PreviewWebCopySuccess() {
		t.Fatalf("期望复制成功 Toast %q，实际=%+v", mZH.PreviewWebCopySuccess(), evOK)
	}
	select {
	case gotPNG := <-writtenCh:
		img, decErr := png.Decode(bytes.NewReader(gotPNG))
		if decErr != nil || img.Bounds().Dx() != 32 || img.Bounds().Dy() != 24 {
			t.Fatalf("写入剪贴板的 PNG 字节非法：err=%v bounds=%v", decErr, img.Bounds())
		}
	case <-time.After(time.Second):
		t.Fatal("WriteClipboardImage 未被调用")
	}

	// 3. 静帧态临时离屏 WebView 抓图失败时，若已有缓存静帧 PNG 应安全回退而不报错。
	p.HostManager().testCreateHandle = func(string, bool, func(mygo.WebViewOptions) (*mygo.WebView, error)) (wvHandle, error) {
		return &failingCaptureWV{
			fakeLiveWV: fakeLiveWV{pg: nil},
			captureErr: errors.New("offscreen snapshot unavailable"),
		}, nil
	}
	gotFallback, fbErr := p.CaptureFullPagePNG(context.Background(), snap.ID)
	if fbErr != nil || !bytes.Equal(gotFallback, posterPNG) {
		t.Fatalf("临时离屏抓图失败时应回退缓存静帧 PNG：err=%v len=%d", fbErr, len(gotFallback))
	}
}
