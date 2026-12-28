// card_test.go 覆盖原生对话流预览工具卡的核心交互与像素验证：
// 静帧海报居中与中心零遮挡、点击激活与真手势分离、移入面板卸载原视口与聚焦面板/回到对话流、
// 140ms 拖宽防抖、失焦暂停与复焦恢复、复制报错恢复、Tweak 失败回滚以及双主题双语零重建。
package webcards

import (
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"math"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit/tweakbar"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func marshalCardDetails(t *testing.T, det CardDetails) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(det)
	if err != nil {
		t.Fatalf("marshal CardDetails failed: %v", err)
	}
	return raw
}

func makePosterBitmap(t *testing.T, w, h int, c color.RGBA) *ui.Bitmap {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetRGBA(x, y, c)
		}
	}
	return ui.NewBitmap(img)
}

func TestWebCardPosterCenterAndWidthTrackingOnPanelReturn(t *testing.T) {
	mZH := locales.In("zh-Hans")
	snapID := "snap-pelican"
	snap := Snapshot{
		ID: snapID, SessionID: "sess-p1", Title: "鹈鹕骑自行车",
		SourceKind: "html", Height: 520, Published: true, InPanel: true,
	}
	portraitBmp := makePosterBitmap(t, 260, 420, color.RGBA{R: 205, G: 234, B: 253, A: 255})
	colWSig := ui.NewSignal[float32](480)
	var (
		liveMounted bool
		watchFn     func()
		focusCalls  int
	)

	spec := CardSpec{
		ToolCardReq: stateplugins.ToolCardReq{
			PaneID: "main", SessionID: "sess-p1", CallID: "call-close",
			Done:    true,
			Details: marshalCardDetails(t, CardDetails{SnapshotID: snapID, Title: snap.Title, Published: true, Height: 520}),
		},
		WidthReader: colWSig,
	}
	host := Host{
		GetSnapshot: func(string, string) (Snapshot, bool) { return snap, true },
		WatchLocal: func(_ *ui.Context, fn func()) func() {
			watchFn = fn
			return func() { watchFn = nil }
		},
		BuildViewport: func(resID string) {
			liveMounted = true
			ui.OnCleanup(func() { liveMounted = false })
			ui.Text("live-vp-" + resID)
		},
		Poster: func(id string) *ui.Bitmap {
			if id == snapID {
				return portraitBmp
			}
			return nil
		},
		FocusPanel: func(string, string) error {
			focusCalls++
			return nil
		},
	}

	palSig := ui.NewSignal(newCardTestPalette(true))
	tt := ui.NewTester(func() {
		theme.Bind(palSig)
		ui.Column().Key("chat-col").Style(s.Width(func() s.Length { return s.Px(colWSig.Get()) })).Children(func() {
			BuildCard(spec, host)
		})
	}, 900, 600)
	t.Cleanup(tt.Close)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	tt.Frame()

	if liveMounted || !tt.HasText(mZH.PreviewWebMovedToPanelNotice()) {
		t.Fatalf("移入面板态卡片不应挂载活视口且应展示已移入提示：mounted=%v texts=%v", liveMounted, tt.Texts())
	}

	// 点击「聚焦面板」应回调 host.FocusPanel。
	if err := tt.Click(mZH.PreviewWebFocusPanel()); err != nil {
		t.Fatalf("点击聚焦面板按钮失败：%v", err)
	}
	tt.Frame()
	if focusCalls != 1 {
		t.Fatalf("点击聚焦面板应调用 host.FocusPanel，got=%d", focusCalls)
	}

	// 面板退回对话流并在 40ms 内扩宽列宽至 760px：卡片立即贴合新宽度且静帧海报居中无中心遮挡。
	snap.InPanel = false
	if watchFn != nil {
		watchFn()
	}
	colWSig.Set(760)
	tt.Advance(40 * time.Millisecond)
	tt.Frame()

	moveRect, ok := tt.Find(mZH.PreviewWebMoveToPanel())
	if !ok {
		t.Fatalf("未找到移入面板按钮：%v", tt.Texts())
	}
	if moveRect.X+moveRect.W < 720 || moveRect.X+moveRect.W > 761 {
		t.Errorf("回到对话后卡片未即时贴合 760px 容器宽：moveRect=%+v", moveRect)
	}

	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	img := tt.Image()
	isPosterBlue := func(px color.RGBA) bool { return px.R >= 180 && px.G >= 210 && px.B >= 230 }
	minBlueX, maxBlueX := -1, -1
	for x := 2; x < 758; x++ {
		if isPosterBlue(img.RGBAAt(x, 70)) {
			if minBlueX < 0 {
				minBlueX = x
			}
			maxBlueX = x
		}
	}
	if minBlueX < 0 {
		t.Fatal("真渲染画面中未检测到静帧海报区域")
	}
	posterCenterX := float64(minBlueX+maxBlueX) / 2
	if math.Abs(posterCenterX-380) > 4 {
		t.Errorf("静帧图应水平居中于 760px 卡片（期望 x≈380），实际 [%d..%d] 中心=%.1f", minBlueX, maxBlueX, posterCenterX)
	}
	if !isPosterBlue(img.RGBAAt(380, 187)) {
		t.Errorf("有静帧海报时画布正中心应清晰露出海报无遮挡：px=%+v", img.RGBAAt(380, 187))
	}
	assertCardCleanReactive(t, tt)
}

func TestWebCardActivationGestureIsolationMoveAndBlurDebounce(t *testing.T) {
	mZH := locales.In("zh-Hans")
	snapID := "snap-inter"
	widthSig := ui.NewSignal[float32](500)
	focusedSig := ui.NewSignal(true)
	snap := Snapshot{
		ID: snapID, SessionID: "sess-i", Title: "Interactive Card", Height: 340, Published: true,
		Tweak: &TweakSchema{Groups: []TweakGroup{{
			ID: "g1", Title: "参数",
			Controls: []TweakControl{{Key: "grid", Label: "显示网格", Type: TweakToggle, Value: false}},
		}}},
	}

	var (
		vpMounted     bool
		unmountCnt    int
		gestures      []string
		mounts        []MountInfo
		activateCnt   int
		deactivateCnt int
		moveCnt       int
		copyErr       = errors.New("clipboard writer unavailable")
		applyErr      = errors.New("tweak rejected")
		applyCalls    int
	)

	spec := CardSpec{
		ToolCardReq: stateplugins.ToolCardReq{
			PaneID: "main", SessionID: "sess-i", CallID: "call-i",
			Done:    true,
			Details: marshalCardDetails(t, CardDetails{SnapshotID: snapID, Title: snap.Title, Published: true, Height: 340}),
		},
		WidthReader: widthSig,
	}
	host := Host{
		GetSnapshot: func(string, string) (Snapshot, bool) { return snap, true },
		BuildViewport: func(resID string) {
			vpMounted = true
			ui.OnCleanup(func() {
				vpMounted = false
				unmountCnt++
			})
			ui.Column().Key("stub-vp-"+resID).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
				ui.Text("LIVE_CARD_INNER")
			})
		},
		Focused: focusedSig.Get,
		MarkGesture: func(id string) {
			gestures = append(gestures, id)
		},
		SyncMount: func(info MountInfo) (bool, error) {
			mounts = append(mounts, info)
			return false, nil
		},
		ActivateInChat: func(string, string) error {
			activateCnt++
			return nil
		},
		DeactivateInChat: func(string, string) error {
			deactivateCnt++
			return nil
		},
		MoveToPanel: func(string, string) error {
			moveCnt++
			snap.InPanel = true
			return nil
		},
		ReturnToChat: func(string, string) error {
			snap.InPanel = false
			return nil
		},
		CopyFullPage: func(string, string) error {
			return copyErr
		},
		ApplyTweaks: func(string, string, map[string]any) error {
			applyCalls++
			return applyErr
		},
	}

	palSig := ui.NewSignal(newCardTestPalette(false))
	tt := ui.NewTester(func() {
		theme.Bind(palSig)
		BuildCard(spec, host)
	}, 680, 560)
	t.Cleanup(tt.Close)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	tt.Frame()

	// 1. 点击静帧激活：严禁触发 MarkGesture，但必须调用 ActivateInChat 并挂载活视口。
	if err := tt.Click(mZH.PreviewWebClickToActivate()); err != nil {
		t.Fatalf("点击静帧激活失败：%v", err)
	}
	tt.Frame()
	if len(gestures) != 0 || !vpMounted || activateCnt != 1 {
		t.Fatalf("静帧激活不得授手势且应挂载活视口：gestures=%v mounted=%v act=%d", gestures, vpMounted, activateCnt)
	}

	// 2. 点击活视口内部触发真手势。
	if err := tt.Click("LIVE_CARD_INNER"); err != nil {
		t.Fatalf("点击活视口内部失败：%v", err)
	}
	tt.Frame()
	if len(gestures) == 0 || gestures[0] != snapID {
		t.Fatalf("活视口内真点击应触发 MarkGesture(%q)，实际=%v", snapID, gestures)
	}
	if tweakbar.IsRealGestureEvent(ui.InputEvent{Kind: ui.InputPointerUp, Canceled: true}) {
		t.Fatal("已取消的 PointerUp 不得视作有效手势")
	}

	// 3. 140ms 拖宽防抖。
	beforeResize := len(mounts)
	widthSig.Set(640)
	tt.Advance(50 * time.Millisecond)
	tt.Frame()
	if len(mounts) != beforeResize {
		t.Fatalf("50ms 内不应提前提交 SyncMount：before=%d after=%d", beforeResize, len(mounts))
	}
	tt.Advance(120 * time.Millisecond)
	tt.Frame()
	if len(mounts) != beforeResize+1 || mounts[len(mounts)-1].Width != 640 {
		t.Fatalf("140ms 到期后应提交宽度 640：mounts=%+v", mounts)
	}

	// 4. 失焦暂停与复焦恢复。
	focusedSig.Set(false)
	tt.Frame()
	if vpMounted || deactivateCnt != 1 || !tt.HasText(mZH.PreviewWebPausedBlur()) {
		t.Fatalf("失焦后应暂停卸载视口：mounted=%v deact=%d texts=%v", vpMounted, deactivateCnt, tt.Texts())
	}
	focusedSig.Set(true)
	tt.Frame()
	if !vpMounted || activateCnt != 2 {
		t.Fatalf("复焦后应恢复活视口：mounted=%v act=%d", vpMounted, activateCnt)
	}

	// 5. 复制报错与重试恢复；Tweak 失败回滚提示。
	if err := tt.Click(mZH.PreviewWebCopyFullPage()); err != nil {
		t.Fatalf("点击复制整页失败：%v", err)
	}
	tt.Frame()
	if !tt.HasText("clipboard writer unavailable") {
		t.Fatalf("复制失败应展示错误条：%v", tt.Texts())
	}
	copyErr = nil
	if err := tt.Click(mZH.CommonRetry()); err != nil {
		t.Fatalf("点击重试失败：%v", err)
	}
	tt.Frame()
	if tt.HasText("clipboard writer unavailable") {
		t.Fatalf("重试后应清除错误：%v", tt.Texts())
	}

	if err := tt.Click(mZH.PreviewWebTweakToggle()); err != nil {
		t.Fatalf("展开旋钮栏失败：%v", err)
	}
	tt.Frame()
	if err := tt.Click("显示网格"); err != nil {
		t.Fatalf("点击显示网格失败：%v", err)
	}
	tt.Advance(100 * time.Millisecond)
	tt.Frame()
	if applyCalls != 1 || !tt.HasText("tweak rejected") {
		t.Fatalf("Tweak 失败应提示错误并回滚：applyCalls=%d texts=%v", applyCalls, tt.Texts())
	}

	// 6. 移入右侧面板立即卸载卡片活视口，点击「回到对话」恢复静帧态。
	if err := tt.Click(mZH.PreviewWebMoveToPanel()); err != nil {
		t.Fatalf("点击移入面板失败：%v", err)
	}
	tt.Frame()
	if vpMounted || moveCnt != 1 || unmountCnt < 1 || !tt.HasText(mZH.PreviewWebMovedToPanelNotice()) {
		t.Fatalf("移入面板必须释放原视口挂载：mounted=%v move=%d unmounts=%d", vpMounted, moveCnt, unmountCnt)
	}
	if err := tt.Click(mZH.PreviewWebReturnToChat()); err != nil {
		t.Fatalf("点击回到对话失败：%v", err)
	}
	tt.Frame()
	if vpMounted || !tt.HasText(mZH.PreviewWebClickToActivate()) {
		t.Fatalf("回到对话应呈静帧未激活态：mounted=%v texts=%v", vpMounted, tt.Texts())
	}

	// 7. 双主题与英文热切零重建。
	palSig.Set(newCardTestPalette(true))
	tt.SetLocale("en")
	tt.Frame()
	if !strings.Contains(strings.Join(tt.Texts(), " "), "Interactive Card") {
		t.Fatalf("切英文后标题应保留：%v", tt.Texts())
	}
	assertCardCleanReactive(t, tt)
}

func TestWebCardStaticToolCardReqWidthZeroStaticEffects(t *testing.T) {
	snapID := "snap-static-w"
	snap := Snapshot{ID: snapID, SessionID: "sess-static", Title: "Static Width Card", Height: 320, Published: true}
	spec := CardSpec{
		ToolCardReq: stateplugins.ToolCardReq{
			PaneID: "main", SessionID: "sess-static", CallID: "call-static",
			Width: 520, Done: true,
			Details: marshalCardDetails(t, CardDetails{SnapshotID: snapID, Title: snap.Title, Published: true, Height: 320}),
		},
	}
	host := Host{
		GetSnapshot: func(string, string) (Snapshot, bool) { return snap, true },
	}
	palSig := ui.NewSignal(newCardTestPalette(false))
	tt := ui.NewTester(func() {
		theme.Bind(palSig)
		BuildCard(spec, host)
	}, 600, 480)
	t.Cleanup(tt.Close)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	tt.Frame()
	if !tt.HasText("Static Width Card") {
		t.Fatalf("静态宽度卡片应正常渲染标题：%v", tt.Texts())
	}
	assertCardCleanReactive(t, tt)
}
