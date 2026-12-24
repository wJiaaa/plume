// card_test.go 无头回归验证 V18 生图工具卡 BuildCard：
// 覆盖进度估算/重试/五阶段文案、多图完成说明与分类错误卡、两钮毛玻璃悬停条与五项右键菜单、
// 窄回调（CopyMedia/AttachMedia/SaveMedia/RevealMedia/OpenInTab/Annotate）与无批注降级、
// 窗口隔离多图灯箱 1:1 控制条与 OnRestRectUpdated 飞入、卸载 disposed 拦截迟到回调、
// 异步位图加载/立即失败/超时、非法引用拒绝、删会话失效与明暗双语热切。
package image

import (
	"encoding/json"
	"errors"
	stdimage "image"
	"image/color"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/engines/pluginsurface"
	"plume/internal/ui/tokens/theme"
)

func makeTestCardBitmap(w, h int, col color.NRGBA) *ui.Bitmap {
	img := stdimage.NewNRGBA(stdimage.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, col)
		}
	}
	return ui.NewBitmap(img)
}

func assertCleanCardSignals(t *testing.T, tester *ui.Tester) {
	t.Helper()
	if got := tester.Untracked(); len(got) > 0 {
		t.Fatalf("unexpected untracked signal reads: %+v", got)
	}
	if got := tester.StaticEffects(); len(got) > 0 {
		t.Fatalf("unexpected static effects: %+v", got)
	}
	if got := tester.OwnedWrites(); len(got) > 0 {
		t.Fatalf("unexpected owned signal writes: %+v", got)
	}
}

func TestCardProgressEstimateAndRetrySpanFormatting(t *testing.T) {
	m := locales.In("zh-Hans")
	if got := cardEstimateExpectedMs("gpt-image-1", "high", 2, true); got <= 45_000 {
		t.Fatalf("expected gpt-image high edit 2x > 45s, got %.0f", got)
	}
	if got := cardEstimateProgressAt(999_999, 22_000); got > cardEstimateCeiling {
		t.Fatalf("progress must stay <= %.2f, got %.4f", cardEstimateCeiling, got)
	}
	if got := cardStageLabelForProgress(m, 0.05); got != m.ImgGenStageBrief() {
		t.Fatalf("stage 0.05 got %q", got)
	}
	if got := cardStageLabelForProgress(m, 0.25); got != m.ImgGenStageDraft() {
		t.Fatalf("stage 0.25 got %q", got)
	}
	if got := cardStageLabelForProgress(m, 0.50); got != m.ImgGenStageScene() {
		t.Fatalf("stage 0.50 got %q", got)
	}
	if got := cardStageLabelForProgress(m, 0.75); got != m.ImgGenStageDetail() {
		t.Fatalf("stage 0.75 got %q", got)
	}
	if got := cardStageLabelForProgress(m, 0.92); got != m.ImgGenStageFinish() {
		t.Fatalf("stage 0.92 got %q", got)
	}
	if got := cardFormatRetrySpan(45_000); got != "45s" {
		t.Fatalf("45s got %q", got)
	}
	if got := cardFormatRetrySpan(12 * 60_000); got != "12m" {
		t.Fatalf("12m got %q", got)
	}
	if got := cardFormatRetrySpan(113 * 60_000); got != "1h 53m" {
		t.Fatalf("1h 53m got %q", got)
	}
	p0, a0 := cardRevealEaseOut(0, cardRevealDurMs, false)
	pMid, aMid := cardRevealEaseOut(325, cardRevealDurMs, false)
	pEnd, aEnd := cardRevealEaseOut(650, cardRevealDurMs, false)
	if p0 != 0 || !a0 || pMid <= 0.5 || !aMid || pEnd != 1 || aEnd {
		t.Fatalf("unexpected reveal curve: (%.2f,%v) (%.2f,%v) (%.2f,%v)", p0, a0, pMid, aMid, pEnd, aEnd)
	}
}

func TestCardGeneratingMultiCanvasProgressRetryAndLiveCompletion(t *testing.T) {
	m := locales.In("zh-Hans")
	bmp := makeTestCardBitmap(160, 90, color.NRGBA{R: 70, G: 140, B: 230, A: 255})

	startedAt := time.Now().Add(-15 * time.Second).UnixMilli()
	progBytes, _ := json.Marshal(cardProgressPayload{
		Stage:       "generating",
		Model:       "gpt-image-1",
		ModelName:   "GPT Image 1",
		AspectRatio: "16:9",
		Count:       2,
		StartedAt:   startedAt,
	})
	initCtx, _ := json.Marshal(map[string]any{
		"sessionId":  "s1",
		"callId":     "call-gen",
		"toolName":   "image_generate",
		"done":       false,
		"liveOutput": string(progBytes) + "\n",
	})

	var emit func(topic string, payload json.RawMessage)
	widthSig := ui.NewSignal[float32](900)
	tester := ui.NewTester(func() {
		ui.Column().Key("root").Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(12)).Children(func() {
			BuildCard(pluginsurface.View{
				PluginID:       "plume.image",
				SlotID:         "image-card",
				SurfaceID:      "ext:plume.image:image-card:call-gen",
				SessionID:      "s1",
				Width:          widthSig,
				InitialContext: initCtx,
				Subscribe: func(receive func(topic string, payload json.RawMessage)) func() {
					emit = receive
					return func() { emit = nil }
				},
			}, Deps{
				Bitmap: func(ref string, _ int) (*ui.Bitmap, bool) {
					if ref == "media://s1/out-1.png" {
						return bmp, false
					}
					return nil, false
				},
			})
		})
	}, 960, 360)
	t.Cleanup(tester.Close)
	tester.SetLocale("zh-Hans")
	tester.Frame()

	texts := strings.Join(tester.Texts(), " ")
	if !strings.Contains(texts, "%") {
		t.Fatalf("expected percent badge on generating image card, texts=%q", texts)
	}
	if strings.Contains(texts, m.ImgGenRetrying()) {
		t.Fatalf("normal generating state must not show retry caption, texts=%q", texts)
	}
	if emit == nil {
		t.Fatal("expected card to register Subscribe listener")
	}

	// 发送其他 callId 的噪声更新不得污染本卡片。
	otherPayload, _ := json.Marshal(map[string]any{
		"callId": "call-other",
		"retry":  cardRetryInfo{Attempt: 1, DelayMs: 1000, Reason: "502"},
	})
	emit("card.updated", otherPayload)
	tester.Frame()
	if tester.HasText(m.ImgGenRetrying()) {
		t.Fatalf("mismatched callId update must be ignored, texts=%q", tester.Texts())
	}

	// 命中本 callId 的重试进度应切换标题为「连接不稳，正在重试」。
	retryBytes, _ := json.Marshal(cardProgressPayload{
		Stage:       "generating",
		Model:       "gpt-image-1",
		ModelName:   "GPT Image 1",
		AspectRatio: "16:9",
		Count:       2,
		StartedAt:   startedAt,
		Retry:       &cardRetryInfo{Attempt: 1, DelayMs: 1200, Reason: "502"},
	})
	retryUpdate, _ := json.Marshal(map[string]any{
		"callId":     "call-gen",
		"liveOutput": string(progBytes) + "\n" + string(retryBytes) + "\n",
	})
	emit("card.updated", retryUpdate)
	tester.Frame()
	if !tester.HasText(m.ImgGenRetrying()) {
		t.Fatalf("retrying state should switch caption to %q, texts=%q", m.ImgGenRetrying(), tester.Texts())
	}

	// 收到精简 Items 完成事件后无缝从生成占位过渡到完成图片与模型/尺寸说明。
	doneDet, _ := json.Marshal(cardDetailsWire{
		Model:          "gpt-image-1",
		ModelName:      "GPT Image 1",
		RequestedCount: 1,
		Count:          1,
		Items: []cardShotWire{{
			ID:        "shot-done-1",
			SessionID: "s1",
			Prompt:    "sunrise bay",
			ModelName: "GPT Image 1",
			MediaRef:  "media://s1/out-1.png",
			Width:     1536,
			Height:    1024,
		}},
	})
	doneUpdate, _ := json.Marshal(map[string]any{
		"callId":  "call-gen",
		"done":    true,
		"details": json.RawMessage(doneDet),
	})
	emit("card.updated", doneUpdate)
	tester.Frame()
	if tester.HasText("GPT Image 1") || tester.HasText("1536×1024") {
		t.Fatalf("completed image card must not render top model/dimension caption, texts=%q", tester.Texts())
	}
	if _, ok := tester.Find(m.ImgGenMenuView()); !ok {
		t.Fatalf("expected clickable completed image tile, texts=%q", tester.Texts())
	}
	assertCleanCardSignals(t, tester)
}

func TestCardCompletedHoverActionsNarrowDepsAndClassifiedErrors(t *testing.T) {
	m := locales.In("zh-Hans")
	bmp1 := makeTestCardBitmap(160, 90, color.NRGBA{R: 60, G: 130, B: 220, A: 255})

	rec1 := cardShotWire{
		ID:        "r1",
		SessionID: "s1",
		Prompt:    "harbor",
		Model:     "gpt-image-1",
		ModelName: "GPT Image 1",
		Width:     1536,
		Height:    1024,
		MediaRef:  "media://s1/harbor.png",
	}
	detSingleBytes, _ := json.Marshal(cardDetailsWire{
		Model:          "gpt-image-1",
		ModelName:      "GPT Image 1",
		RequestedCount: 2,
		Count:          1,
		Items:          []cardShotWire{rec1},
	})
	detQuotaBytes, _ := json.Marshal(cardDetailsWire{
		Model:     "gpt-image-1",
		ModelName: "GPT Image 1",
		ErrorInfo: &cardErrorInfo{Hint: cardErrorHintBilling, RetryAfterMs: 12 * 60_000, Detail: "quota detail"},
	})
	detKeyBytes, _ := json.Marshal(cardDetailsWire{
		Model:     "gpt-image-1",
		ModelName: "GPT Image 1",
		ErrorInfo: &cardErrorInfo{Hint: cardErrorHintKey},
	})
	detBlockedBytes, _ := json.Marshal(cardDetailsWire{
		Model:     "gpt-image-1",
		ModelName: "GPT Image 1",
		ErrorInfo: &cardErrorInfo{Hint: cardErrorHintBlocked},
	})

	ctxSingle, _ := json.Marshal(map[string]any{"sessionId": "s1", "callId": "c-single", "done": true, "details": json.RawMessage(detSingleBytes)})
	ctxQuota, _ := json.Marshal(map[string]any{"sessionId": "s1", "callId": "c-quota", "done": true, "isError": true, "details": json.RawMessage(detQuotaBytes)})
	ctxKey, _ := json.Marshal(map[string]any{"sessionId": "s1", "callId": "c-key", "done": true, "isError": true, "details": json.RawMessage(detKeyBytes)})
	ctxBlocked, _ := json.Marshal(map[string]any{"sessionId": "s1", "callId": "c-blocked", "done": true, "isError": true, "details": json.RawMessage(detBlockedBytes)})
	ctxGeneric, _ := json.Marshal(map[string]any{"sessionId": "s1", "callId": "c-gen-err", "done": true, "isError": true, "result": "upstream timeout"})

	type attachCall struct {
		sid string
		ref string
	}
	var copiedRefs []string
	var attached []attachCall
	var savedRefs []string
	var revealedRefs []string
	var openedInTab []string
	var annotateSrc string
	nextDerivedRef := "media://s1/harbor-marked.png"
	denyNextSave := false
	openTabReturns := true

	deps := Deps{
		Bitmap: func(ref string, _ int) (*ui.Bitmap, bool) {
			if ref == "media://s1/harbor.png" {
				return bmp1, false
			}
			return nil, false
		},
		CopyMedia: func(mediaRef string) error {
			copiedRefs = append(copiedRefs, mediaRef)
			return nil
		},
		AttachMedia: func(sessionID, mediaRef string) error {
			attached = append(attached, attachCall{sid: sessionID, ref: mediaRef})
			return nil
		},
		SaveMedia: func(mediaRef string) error {
			if denyNextSave {
				denyNextSave = false
				return errors.New("save forbidden")
			}
			savedRefs = append(savedRefs, mediaRef)
			return nil
		},
		RevealMedia: func(mediaRef string) error {
			revealedRefs = append(revealedRefs, mediaRef)
			return nil
		},
		OpenInTab: func(mediaRef string) bool {
			openedInTab = append(openedInTab, mediaRef)
			return openTabReturns
		},
		Annotate: func(mediaRef string, saved func(string)) {
			annotateSrc = mediaRef
			saved(nextDerivedRef)
		},
	}

	widthSig := ui.NewSignal[float32](880)
	tester := ui.NewTester(func() {
		ui.Column().Key("root").Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(12), s.Gap(12)).Children(func() {
			BuildCard(pluginsurface.View{
				SessionID:      "s1",
				Width:          widthSig,
				InitialContext: ctxSingle,
			}, deps)
			BuildCard(pluginsurface.View{SessionID: "s1", Width: widthSig, InitialContext: ctxQuota}, deps)
			BuildCard(pluginsurface.View{SessionID: "s1", Width: widthSig, InitialContext: ctxKey}, deps)
			BuildCard(pluginsurface.View{SessionID: "s1", Width: widthSig, InitialContext: ctxBlocked}, deps)
			BuildCard(pluginsurface.View{SessionID: "s1", Width: widthSig, InitialContext: ctxGeneric}, deps)
		})
	}, 960, 820)
	t.Cleanup(tester.Close)
	tester.SetLocale("zh-Hans")
	tester.Frame()

	wantCaption := m.ImgGenPartial(1)
	if !tester.HasText(wantCaption) {
		t.Fatalf("expected partial failure caption %q, texts=%q", wantCaption, tester.Texts())
	}
	if tester.HasText("GPT Image 1 · 1536×1024") {
		t.Fatalf("completed partial card must not prepend model/dimension title, texts=%q", tester.Texts())
	}
	if !tester.HasText(m.ImgGenQuotaSpent("GPT Image 1")) || !tester.HasText(m.ImgGenResetsIn("12m")) {
		t.Fatalf("expected quota card title & reset time, texts=%q", tester.Texts())
	}
	if !tester.HasText(m.ImgGenNotAllowed("GPT Image 1")) || !tester.HasText(m.ImgGenRefused()) || !tester.HasText("upstream timeout") {
		t.Fatalf("expected key/blocked/generic error cards, texts=%q", tester.Texts())
	}

	// 悬停卡片底部浮现且仅包含 2 钮（左编辑、右下载），严禁出现多余「附加」「复制」按钮。
	imgRect, ok := tester.Find(m.ImgGenMenuView())
	if !ok {
		t.Fatalf("expected clickable generated image, texts=%q", tester.Texts())
	}
	tester.MoveTo(ui.Point{X: imgRect.X + 20, Y: imgRect.Y + 20})
	tester.Frame()
	editRect, ok := tester.Find(m.ImgGenEditBtn())
	if !ok {
		t.Fatalf("expected hover edit button %q, texts=%q", m.ImgGenEditBtn(), tester.Texts())
	}
	if _, hasDL := tester.Find(m.ImgGenDownloadBtn()); !hasDL {
		t.Fatalf("expected hover download button %q", m.ImgGenDownloadBtn())
	}
	if _, hasExtraAttach := tester.Find(m.ImgGenMenuAddToChat()); hasExtraAttach {
		t.Fatalf("hover bar must match 2-button layout without attach button")
	}
	if _, hasExtraCopy := tester.Find(m.ImgGenMenuCopy()); hasExtraCopy {
		t.Fatalf("hover bar must match 2-button layout without copy button")
	}
	if editRect.Y < imgRect.Y+imgRect.H/2 {
		t.Fatalf("hover edit button should sit at bottom half of image: img=%+v edit=%+v", imgRect, editRect)
	}

	// 点击编辑：经 deps.Annotate 保存回调直接走 deps.AttachMedia 附回来源会话（零 RPC）。
	if err := tester.Click(m.ImgGenEditBtn()); err != nil {
		t.Fatalf("click edit: %v", err)
	}
	tester.Frame()
	if annotateSrc != "media://s1/harbor.png" {
		t.Fatalf("annotateSrc = %q, want media://s1/harbor.png", annotateSrc)
	}
	if len(attached) != 1 || attached[0] != (attachCall{sid: "s1", ref: "media://s1/harbor-marked.png"}) {
		t.Fatalf("expected AttachMedia with annotated mediaRef, got %+v", attached)
	}

	// 批注回调返回越权路径时直接拦截并局部报错，绝不调用 AttachMedia。
	nextDerivedRef = "../escape.png"
	if err := tester.Click(m.ImgGenEditBtn()); err != nil {
		t.Fatalf("click edit with unsafe derived ref: %v", err)
	}
	tester.Frame()
	if len(attached) != 1 || !tester.HasText(m.ImgGenLoadFailed()) {
		t.Fatalf("unsafe derived mediaRef must fail locally without AttachMedia: attached=%+v texts=%q", attached, tester.Texts())
	}

	// 下载失败展示错误条，随后成功自动清空错误条。
	denyNextSave = true
	if err := tester.Click(m.ImgGenDownloadBtn()); err != nil {
		t.Fatalf("click denied download: %v", err)
	}
	tester.Frame()
	if len(savedRefs) != 0 || !tester.HasText("save forbidden") {
		t.Fatalf("failed SaveMedia must show error: saved=%+v texts=%q", savedRefs, tester.Texts())
	}
	if err := tester.Click(m.ImgGenDownloadBtn()); err != nil {
		t.Fatalf("click allowed download: %v", err)
	}
	tester.Frame()
	if len(savedRefs) != 1 || savedRefs[0] != "media://s1/harbor.png" {
		t.Fatalf("expected deps.SaveMedia called, got %+v", savedRefs)
	}
	if tester.HasText("save forbidden") {
		t.Fatalf("subsequent successful download should clear previous error, texts=%q", tester.Texts())
	}

	// 验证右键 5 项动作与无 Annotate 降级附加原图。
	ctrlProbe := newCardController(nil, nil, pluginsurface.View{SessionID: "s1"}, deps, cardState{sessionID: "s1"})
	shot := cardShot{ID: "r1", SessionID: "s1", MediaRef: "media://s1/harbor.png", ValidMedia: true}
	ctrlProbe.openShotInTab(0, shot, ui.Rect{}, 0)
	ctrlProbe.attachShot(shot)
	ctrlProbe.copyShot(shot, nil)
	ctrlProbe.revealShot(shot)
	if len(openedInTab) != 1 || openedInTab[0] != "media://s1/harbor.png" {
		t.Fatalf("expected deps.OpenInTab called, got %+v", openedInTab)
	}
	if len(copiedRefs) != 1 || copiedRefs[0] != "media://s1/harbor.png" {
		t.Fatalf("expected deps.CopyMedia called, got %+v", copiedRefs)
	}
	if len(revealedRefs) != 1 || revealedRefs[0] != "media://s1/harbor.png" {
		t.Fatalf("expected deps.RevealMedia called, got %+v", revealedRefs)
	}
	if len(attached) != 2 || attached[1] != (attachCall{sid: "s1", ref: "media://s1/harbor.png"}) {
		t.Fatalf("expected attachShot to invoke deps.AttachMedia, got %+v", attached)
	}

	fallbackDeps := deps
	fallbackDeps.Annotate = nil
	ctrlFallback := newCardController(nil, nil, pluginsurface.View{SessionID: "s1"}, fallbackDeps, cardState{sessionID: "s1"})
	ctrlFallback.triggerAnnotate(shot)
	if len(attached) != 3 || attached[2] != (attachCall{sid: "s1", ref: "media://s1/harbor.png"}) {
		t.Fatalf("missing Annotate callback must fall back to AttachMedia with original shot: %+v", attached)
	}
	if cardRevealMenuLabel(m) == "" {
		t.Fatal("cardRevealMenuLabel must return non-empty localized label")
	}
	assertCleanCardSignals(t, tester)
}

func TestCardMultiLightboxChromeFlightPopoutIsolationAndOpenInTabFallback(t *testing.T) {
	m := locales.In("zh-Hans")
	bmp1 := makeTestCardBitmap(160, 90, color.NRGBA{R: 60, G: 130, B: 220, A: 255})
	bmp2 := makeTestCardBitmap(90, 160, color.NRGBA{R: 220, G: 120, B: 60, A: 255})

	detMulti, _ := json.Marshal(cardDetailsWire{
		Model:          "gpt-image-1",
		ModelName:      "GPT Image 1",
		RequestedCount: 2,
		Count:          2,
		Items: []cardShotWire{
			{ID: "r1", SessionID: "s1", ToolCallID: "c-multi", Prompt: "harbor", Width: 1536, Height: 1024, MediaRef: "media://s1/a.png"},
			{ID: "r2", SessionID: "s1", ToolCallID: "c-multi", Prompt: "harbor 2", Width: 1024, Height: 1536, MediaRef: "media://s1/b.png"},
		},
	})
	initCtx, _ := json.Marshal(map[string]any{
		"sessionId": "s1",
		"callId":    "c-multi",
		"done":      true,
		"details":   json.RawMessage(detMulti),
	})

	type flightEv struct {
		mediaRef string
		from     ui.Rect
		to       ui.Rect
		opening  bool
	}
	var flights []flightEv
	var savedRefs []string
	var copiedRefs []string
	var annotateOpened []string

	deps := Deps{
		Bitmap: func(ref string, _ int) (*ui.Bitmap, bool) {
			switch ref {
			case "media://s1/a.png":
				return bmp1, false
			case "media://s1/b.png":
				return bmp2, false
			default:
				return nil, false
			}
		},
		CopyMedia: func(mediaRef string) error {
			copiedRefs = append(copiedRefs, mediaRef)
			return nil
		},
		SaveMedia: func(mediaRef string) error {
			savedRefs = append(savedRefs, mediaRef)
			return nil
		},
		OpenInTab: func(string) bool { return false },
		Annotate: func(mediaRef string, _ func(string)) {
			annotateOpened = append(annotateOpened, mediaRef)
		},
		Flight: func(_, mediaRef string, from, to ui.Rect, opening bool) {
			flights = append(flights, flightEv{mediaRef: mediaRef, from: from, to: to, opening: opening})
		},
	}

	// 主窗与独立副窗分别挂载，验证灯箱归属各自窗口绝不串弹。
	mainTester := ui.NewTester(func() {
		ui.Column().Key("main-root").Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(12)).Children(func() {
			BuildCard(pluginsurface.View{
				PaneID:         "main",
				SessionID:      "s1",
				InitialContext: initCtx,
			}, deps)
		})
	}, 960, 480)
	t.Cleanup(mainTester.Close)
	mainTester.SetLocale("zh-Hans")
	mainTester.Frame()

	popTester := ui.NewTester(func() {
		ui.Column().Key("pop-root").Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(12)).Children(func() {
			BuildCard(pluginsurface.View{
				PaneID:         "popout:s1",
				Popout:         true,
				SessionID:      "s1",
				InitialContext: initCtx,
			}, deps)
		})
	}, 960, 480)
	t.Cleanup(popTester.Close)
	popTester.SetLocale("zh-Hans")
	popTester.Frame()

	// 在副窗点击图片打开多图灯箱：首帧测量 rest 后经 OnRestRectUpdated 触发非零目标矩形的 opening 飞入。
	if err := popTester.Click(m.ImgGenMenuView()); err != nil {
		t.Fatalf("click image tile in popout: %v", err)
	}
	popTester.Frame()
	popTester.Frame()
	mainTester.Frame()
	if !popTester.HasText("1 / 2") {
		t.Fatalf("expected multi-image lightbox pager 1 / 2 in popout, texts=%q", popTester.Texts())
	}
	if mainTester.HasText("1 / 2") {
		t.Fatalf("popout lightbox must not leak to main window, main texts=%q", mainTester.Texts())
	}
	if len(flights) != 1 || !flights[0].opening || flights[0].mediaRef != "media://s1/a.png" {
		t.Fatalf("expected 1 opening flight event, got %+v", flights)
	}
	if flights[0].to.W <= 0 || flights[0].to.H <= 0 {
		t.Fatalf("opening flight must carry measured non-zero target rest rect, got %+v", flights[0].to)
	}

	// 验证灯箱 1:1 控件布局：右上 4 钮（批注/复制/下载/关闭）+ 左下缩放条（-/real%/+/适应）+ 底中页码。
	for _, wantLabel := range []string{
		m.AnnotateButton(),
		m.LightboxCopyLabel(),
		m.LightboxSaveAsLabel(),
		m.LightboxCloseLabel(),
		m.LightboxZoomOutLabel(),
		m.LightboxZoomResetLabel(),
		m.LightboxZoomInLabel(),
	} {
		if _, found := popTester.Find(wantLabel); !found {
			t.Fatalf("expected lightbox control %q, texts=%q", wantLabel, popTester.Texts())
		}
	}
	if _, extraAttach := popTester.Find(m.ImgGenMenuAddToChat()); extraAttach {
		t.Fatal("lightbox toolbar must not include unauthorized attach button")
	}
	pagerRect, ok := popTester.Find("1 / 2")
	if !ok || pagerRect.Y < 240 {
		t.Fatalf("pager 1 / 2 should be centered at bottom of lightbox, got rect=%+v", pagerRect)
	}
	zoomRect, ok := popTester.Find(m.LightboxZoomResetLabel())
	if !ok || zoomRect.Y < 240 || zoomRect.X > 480 {
		t.Fatalf("zoom bar should sit at bottom-left of lightbox, got rect=%+v", zoomRect)
	}

	// 放大后出现「适应」按钮，点击复位后消失。
	if _, hasFitBefore := popTester.Find(m.LightboxZoomFitLabel()); hasFitBefore {
		t.Fatal("fit button must stay hidden before zoom/pan")
	}
	if err := popTester.Click(m.LightboxZoomInLabel()); err != nil {
		t.Fatalf("click zoom in: %v", err)
	}
	popTester.Frame()
	if _, hasFitAfter := popTester.Find(m.LightboxZoomFitLabel()); !hasFitAfter {
		t.Fatalf("fit button must appear after zooming in, texts=%q", popTester.Texts())
	}
	if err := popTester.Click(m.LightboxZoomFitLabel()); err != nil {
		t.Fatalf("click zoom fit: %v", err)
	}
	popTester.Frame()
	if _, hasFitReset := popTester.Find(m.LightboxZoomFitLabel()); hasFitReset {
		t.Fatal("fit button must hide again after reset")
	}

	// 点击复制与下载：验证 CopyMedia（含 1500ms 绿勾定时器）与 SaveMedia 调用。
	if err := popTester.Click(m.LightboxCopyLabel()); err != nil {
		t.Fatalf("click lightbox copy: %v", err)
	}
	popTester.Frame()
	if len(copiedRefs) != 1 || copiedRefs[0] != "media://s1/a.png" {
		t.Fatalf("expected lightbox copy CopyMedia, got %+v", copiedRefs)
	}
	popTester.Advance(1600 * time.Millisecond)
	popTester.Frame()
	if err := popTester.Click(m.LightboxSaveAsLabel()); err != nil {
		t.Fatalf("click lightbox save: %v", err)
	}
	popTester.Frame()
	if len(savedRefs) != 1 || savedRefs[0] != "media://s1/a.png" {
		t.Fatalf("expected lightbox save to call deps.SaveMedia, got %+v", savedRefs)
	}

	// 切下一张验证 2 / 2，再点击批注验证先关灯箱再调 deps.Annotate，并触发第二张关闭回飞。
	if err := popTester.Click(m.LightboxNext()); err != nil {
		t.Fatalf("click lightbox next: %v", err)
	}
	popTester.Frame()
	if !popTester.HasText("2 / 2") {
		t.Fatalf("expected pager 2 / 2 after next, texts=%q", popTester.Texts())
	}
	if err := popTester.Click(m.AnnotateButton()); err != nil {
		t.Fatalf("click lightbox annotate: %v", err)
	}
	popTester.Frame()
	if len(annotateOpened) != 1 || annotateOpened[0] != "media://s1/b.png" {
		t.Fatalf("expected lightbox annotate called for second shot, got %+v", annotateOpened)
	}
	if len(flights) != 2 || flights[1].opening || flights[1].mediaRef != "media://s1/b.png" {
		t.Fatalf("expected closing flight event when closing lightbox for annotate, got %+v", flights)
	}
	assertCleanCardSignals(t, popTester)
	assertCleanCardSignals(t, mainTester)
}

func TestCardDisposedGuardsLateAnnotateAndSubscribe(t *testing.T) {
	m := locales.In("zh-Hans")
	bmp := makeTestCardBitmap(128, 128, color.NRGBA{R: 90, G: 160, B: 210, A: 255})
	det, _ := json.Marshal(cardDetailsWire{
		ModelName: "GPT Image 1",
		Count:     1,
		Items:     []cardShotWire{{ID: "r1", SessionID: "s1", MediaRef: "media://s1/late.png", Width: 512, Height: 512}},
	})
	initCtx, _ := json.Marshal(map[string]any{"sessionId": "s1", "callId": "c-dispose", "done": true, "details": json.RawMessage(det)})

	var pendingAnnotate func(string)
	var emit func(string, json.RawMessage)
	attachCalls := 0

	mountedSig := ui.NewSignal(true)
	tester := ui.NewTester(func() {
		ui.Column().Key("dispose-root").Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(12)).Children(func() {
			ui.Show(mountedSig.Get, func() {
				BuildCard(pluginsurface.View{
					SessionID:      "s1",
					InitialContext: initCtx,
					Subscribe: func(receive func(string, json.RawMessage)) func() {
						emit = receive
						return func() {}
					},
				}, Deps{
					Bitmap: func(ref string, _ int) (*ui.Bitmap, bool) {
						if ref == "media://s1/late.png" {
							return bmp, false
						}
						return nil, false
					},
					Annotate: func(_ string, saved func(string)) {
						pendingAnnotate = saved
					},
					AttachMedia: func(_, _ string) error {
						attachCalls++
						return nil
					},
				})
			})
		})
	}, 960, 400)
	t.Cleanup(tester.Close)
	tester.SetLocale("zh-Hans")
	tester.Frame()

	imgRect, ok := tester.Find(m.ImgGenMenuView())
	if !ok {
		t.Fatal("expected image tile before unmount")
	}
	tester.MoveTo(ui.Point{X: imgRect.X + 20, Y: imgRect.Y + 20})
	tester.Frame()
	if err := tester.Click(m.ImgGenEditBtn()); err != nil {
		t.Fatalf("click edit before unmount: %v", err)
	}
	tester.Frame()
	if pendingAnnotate == nil || emit == nil {
		t.Fatalf("expected pending annotate + subscribe before unmount: ann=%v emit=%v", pendingAnnotate != nil, emit != nil)
	}

	mountedSig.Set(false)
	tester.Frame()

	// 卸载后迟到回调全部到达：disposed 守卫必须静默拦截，不得写信号或调 AttachMedia。
	pendingAnnotate("media://s1/late-derived.png")
	emit("card.updated", json.RawMessage(`{"callId":"c-dispose","status":"error"}`))
	tester.Frame()

	if attachCalls != 0 {
		t.Fatalf("disposed card must drop late annotate callback: attachCalls=%d", attachCalls)
	}
	assertCleanCardSignals(t, tester)
}

func TestCardAsyncBitmapInvalidRefDeletedSessionAndReactiveThemeLocale(t *testing.T) {
	mZH := locales.In("zh-Hans")
	mEN := locales.In("en")
	bmpReady := makeTestCardBitmap(128, 128, color.NRGBA{R: 80, G: 190, B: 120, A: 255})

	loadedSig := ui.NewSignal(false)
	var bitmapLookups []string
	var emit func(topic string, payload json.RawMessage)

	detMixed, _ := json.Marshal(cardDetailsWire{
		ModelName:      "GPT Image 1",
		RequestedCount: 3,
		Count:          3,
		Items: []cardShotWire{
			{ID: "ok-async", SessionID: "s1", MediaRef: "media://s1/async.png", Width: 512, Height: 512},
			{ID: "missing-timeout", SessionID: "s1", MediaRef: "media://s1/missing.png", Width: 512, Height: 512},
			{ID: "bad-unsafe", SessionID: "s1", MediaRef: "../etc/passwd", Width: 512, Height: 512},
		},
	})
	initCtx, _ := json.Marshal(map[string]any{
		"sessionId": "s1",
		"callId":    "c-mixed",
		"done":      true,
		"details":   json.RawMessage(detMixed),
	})

	darkSig := ui.NewSignal(false)
	tester := ui.NewTester(func() {
		palRes := theme.NewResolver(func() theme.Target {
			return theme.Target{Dark: darkSig.Get(), Accent: theme.AccentBlue, Contrast: 0.6}
		})
		theme.Bind(palRes)
		ui.Column().Key("mixed-root").Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(12)).Children(func() {
			BuildCard(pluginsurface.View{
				SessionID:      "s1",
				InitialContext: initCtx,
				Subscribe: func(receive func(topic string, payload json.RawMessage)) func() {
					emit = receive
					return func() { emit = nil }
				},
			}, Deps{
				Bitmap: func(ref string, _ int) (*ui.Bitmap, bool) {
					bitmapLookups = append(bitmapLookups, ref)
					if ref == "media://s1/async.png" && loadedSig.Get() {
						return bmpReady, false
					}
					return nil, true
				},
			})
		})
	}, 960, 480)
	t.Cleanup(tester.Close)
	tester.SetLocale("zh-Hans")
	tester.Frame()

	for _, ref := range bitmapLookups {
		if ref == "../etc/passwd" {
			t.Fatalf("unsafe media ref must never be passed to deps.Bitmap: %+v", bitmapLookups)
		}
	}
	failCount := 0
	for _, txt := range tester.Texts() {
		if txt == mZH.ImgGenLoadFailed() {
			failCount++
		}
	}
	if failCount != 1 {
		t.Fatalf("expected exactly 1 immediate load failure (unsafe ref), got %d texts=%q", failCount, tester.Texts())
	}
	if _, ok := tester.Find(mZH.ImgGenMenuView()); ok {
		t.Fatalf("loading image tiles must not expose clickable view button before bitmap arrives, texts=%q", tester.Texts())
	}

	loadedSig.Set(true)
	tester.Frame()
	if _, ok := tester.Find(mZH.ImgGenMenuView()); !ok {
		t.Fatalf("loaded async image tile should expose clickable view button once bitmap arrives, texts=%q", tester.Texts())
	}
	tester.Advance(cardBitmapLoadTimeout + time.Second)
	tester.Frame()

	failCount = 0
	for _, txt := range tester.Texts() {
		if txt == mZH.ImgGenLoadFailed() {
			failCount++
		}
	}
	if failCount != 2 {
		t.Fatalf("expected 2 load failures (unsafe + timed out) and 1 loaded image, got %d texts=%q", failCount, tester.Texts())
	}

	darkSig.Set(true)
	tester.SetLocale("en")
	tester.Frame()
	if !tester.HasText(mEN.ImgGenLoadFailed()) {
		t.Fatalf("expected locale switch to update load-failed text to %q, texts=%q", mEN.ImgGenLoadFailed(), tester.Texts())
	}

	emit("session.deleted", json.RawMessage(`{"sessionId":"s1"}`))
	tester.Frame()
	if _, ok := tester.Find(mEN.ImgGenMenuView()); ok {
		t.Fatalf("deleted session card must not keep stale clickable media tiles, texts=%q", tester.Texts())
	}
	if !tester.HasText(mEN.ImgGenLoadFailed()) {
		t.Fatalf("deleted session card should show invalidated state, texts=%q", tester.Texts())
	}
	assertCleanCardSignals(t, tester)
}

func TestCardImmediateBitmapFailureAndLightboxBackdropPersistence(t *testing.T) {
	m := locales.In("zh-Hans")
	bmp1 := makeTestCardBitmap(160, 120, color.NRGBA{R: 90, G: 150, B: 230, A: 255})
	bmp2 := makeTestCardBitmap(160, 120, color.NRGBA{R: 230, G: 110, B: 80, A: 255})

	// 1. Deps.Bitmap 返回 (nil, false) 时须首帧即刻展示加载失败，无需空转 8 秒超时。
	detBroken, _ := json.Marshal(cardDetailsWire{
		ModelName: "GPT Image 1",
		Count:     1,
		Items:     []cardShotWire{{ID: "r-broken", SessionID: "s-imm", MediaRef: "media://s-imm/broken.png", Width: 512, Height: 512}},
	})
	ctxBroken, _ := json.Marshal(map[string]any{"sessionId": "s-imm", "callId": "c-broken", "done": true, "details": json.RawMessage(detBroken)})
	brokenTester := ui.NewTester(func() {
		ui.Column().Key("imm-root").Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(12)).Children(func() {
			BuildCard(pluginsurface.View{SessionID: "s-imm", InitialContext: ctxBroken}, Deps{
				Bitmap: func(string, int) (*ui.Bitmap, bool) { return nil, false },
			})
		})
	}, 720, 320)
	t.Cleanup(brokenTester.Close)
	brokenTester.SetLocale("zh-Hans")
	brokenTester.Frame()
	if !brokenTester.HasText(m.ImgGenLoadFailed()) {
		t.Fatalf("expected immediate load-failed state when Bitmap returns (nil, false), texts=%q", brokenTester.Texts())
	}
	assertCleanCardSignals(t, brokenTester)

	// 2. 打开灯箱/切图期间底层卡片缩略图保留在暗幕后，Esc 关闭后零空白闪烁。
	detTwo, _ := json.Marshal(cardDetailsWire{
		ModelName: "GPT Image 1",
		Count:     2,
		Items: []cardShotWire{
			{ID: "r1", SessionID: "s-lb", MediaRef: "media://s-lb/a.png", Width: 512, Height: 512},
			{ID: "r2", SessionID: "s-lb", MediaRef: "media://s-lb/b.png", Width: 512, Height: 512},
		},
	})
	ctxTwo, _ := json.Marshal(map[string]any{"sessionId": "s-lb", "callId": "c-two", "done": true, "details": json.RawMessage(detTwo)})

	lbTester := ui.NewTester(func() {
		ui.Column().Key("lb-root").Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(12), s.Background(s.RGB(255, 255, 255))).Children(func() {
			BuildCard(pluginsurface.View{SessionID: "s-lb", WindowID: "win-lb", InitialContext: ctxTwo}, Deps{
				Bitmap: func(ref string, _ int) (*ui.Bitmap, bool) {
					switch ref {
					case "media://s-lb/a.png":
						return bmp1, false
					case "media://s-lb/b.png":
						return bmp2, false
					default:
						return nil, false
					}
				},
			})
		})
	}, 1100, 680)
	t.Cleanup(lbTester.Close)
	lbTester.SetLocale("zh-Hans")
	lbTester.Frame()
	lbTester.Advance(300 * time.Millisecond)
	lbTester.Frame()

	firstTile, ok := lbTester.Find(m.ImgGenMenuView())
	if !ok || firstTile.W <= 0 {
		t.Fatalf("expected card image tile visible before lightbox open, texts=%q", lbTester.Texts())
	}
	countBlueInFirstTile := func() int {
		img := lbTester.Image()
		n := 0
		x1 := min(img.Bounds().Max.X, int(firstTile.X)+min(80, int(firstTile.W)-4))
		y1 := min(img.Bounds().Max.Y, int(firstTile.Y)+min(80, int(firstTile.H)-4))
		for y := int(firstTile.Y) + 4; y < y1; y++ {
			for x := int(firstTile.X) + 4; x < x1; x++ {
				px := img.RGBAAt(x, y)
				if int(px.B) > int(px.R)+20 {
					n++
				}
			}
		}
		return n
	}
	if before := countBlueInFirstTile(); before < 1000 {
		t.Fatalf("expected blue card thumbnail rendered before opening lightbox, bluePixels=%d rect=%+v", before, firstTile)
	}

	if err := lbTester.Click(m.ImgGenMenuView()); err != nil {
		t.Fatalf("open card lightbox: %v", err)
	}
	lbTester.Frame()
	lbTester.Advance(360 * time.Millisecond)
	lbTester.Frame()
	if settled := countBlueInFirstTile(); settled < 1000 {
		t.Fatalf("expected underlying card thumbnail to remain visible behind lightbox scrim, bluePixels=%d", settled)
	}
	if err := lbTester.Click(m.LightboxNext()); err != nil {
		t.Fatalf("step card lightbox next: %v", err)
	}
	lbTester.Frame()
	lbTester.Key(0, ui.KeyEscape)
	lbTester.Advance(400 * time.Millisecond)
	lbTester.Frame()
	if afterClose := countBlueInFirstTile(); afterClose < 1000 {
		t.Fatalf("expected card thumbnail intact immediately after lightbox close without remount blank flash, bluePixels=%d", afterClose)
	}
	assertCleanCardSignals(t, lbTester)
}

func TestCardLightboxAsyncFullBitmapUpgrade(t *testing.T) {
	m := locales.In("zh-Hans")
	thumbBlue := makeTestCardBitmap(120, 120, color.NRGBA{R: 50, G: 110, B: 230, A: 255})
	fullGreen := makeTestCardBitmap(240, 240, color.NRGBA{R: 40, G: 210, B: 90, A: 255})
	fullReadySig := ui.NewSignal(false)

	det, _ := json.Marshal(cardDetailsWire{
		ModelName: "GPT Image 2",
		Count:     1,
		Items:     []cardShotWire{{ID: "shot-upgrade", SessionID: "s-up", MediaRef: "media://s-up/hero.png", Width: 512, Height: 512}},
	})
	initCtx, _ := json.Marshal(map[string]any{
		"sessionId": "s-up",
		"callId":    "c-up",
		"done":      true,
		"details":   json.RawMessage(det),
	})

	tester := ui.NewTester(func() {
		ui.Column().Key("up-root").Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(12)).Children(func() {
			BuildCard(pluginsurface.View{SessionID: "s-up", WindowID: "win-up", InitialContext: initCtx}, Deps{
				Bitmap: func(ref string, maxSide int) (*ui.Bitmap, bool) {
					if ref != "media://s-up/hero.png" {
						return nil, false
					}
					if maxSide == 0 {
						if fullReadySig.Get() {
							return fullGreen, false
						}
						return nil, true
					}
					return thumbBlue, false
				},
			})
		})
	}, 960, 620)
	t.Cleanup(tester.Close)
	tester.SetLocale("zh-Hans")
	tester.Frame()
	tester.Advance(320 * time.Millisecond)
	tester.Frame()

	if err := tester.Click(m.ImgGenMenuView()); err != nil {
		t.Fatalf("open lightbox: %v", err)
	}
	tester.Frame()
	tester.Advance(360 * time.Millisecond)
	tester.Frame()

	sampleCenter := func() color.RGBA {
		img := tester.Image()
		return img.RGBAAt(img.Bounds().Dx()/2, img.Bounds().Dy()/2)
	}
	before := sampleCenter()
	if int(before.B) <= int(before.G)+30 {
		t.Fatalf("expected lightbox to show blue 800px thumb while full-res is loading, center=%+v", before)
	}

	fullReadySig.Set(true)
	tester.Frame()
	after := sampleCenter()
	if int(after.G) <= int(after.B)+30 {
		t.Fatalf("expected lightbox to upgrade to green full-res bitmap once async decode completes, center=%+v", after)
	}
	assertCleanCardSignals(t, tester)
}

func TestCardResizePreservesRenderedImageWithoutBlankFlash(t *testing.T) {
	m := locales.In("zh-Hans")
	bmpPortrait := makeTestCardBitmap(120, 180, color.NRGBA{R: 40, G: 110, B: 235, A: 255})
	bmpWide := makeTestCardBitmap(240, 135, color.NRGBA{R: 40, G: 120, B: 240, A: 255})

	countBlueInRect := func(tester *ui.Tester, r ui.Rect) int {
		img := tester.Image()
		x0, y0 := max(0, int(r.X)+6), max(0, int(r.Y)+6)
		x1, y1 := min(img.Bounds().Max.X, int(r.X+r.W)-6), min(img.Bounds().Max.Y, int(r.Y+r.H)-6)
		n := 0
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				px := img.RGBAAt(x, y)
				if int(px.B) > int(px.R)+60 {
					n++
				}
			}
		}
		return n
	}

	t.Run("portrait", func(t *testing.T) {
		detPortrait, _ := json.Marshal(cardDetailsWire{
			ModelName: "gpt-image-2",
			Count:     1,
			Items: []cardShotWire{{
				ID: "shot-p", SessionID: "s-rz", MediaRef: "media://s-rz/p.png", Width: 1024, Height: 1536,
			}},
		})
		ctxPortrait, _ := json.Marshal(map[string]any{"sessionId": "s-rz", "callId": "c-rz-p", "done": true, "details": json.RawMessage(detPortrait)})
		widthSig := ui.NewSignal[float32](720)
		bitmapCalls := 0
		tester := ui.NewTester(func() {
			ui.Column().Key("rz-p-root").Style(
				s.Width(func() s.Length { return s.Px(widthSig.Get()) }),
				s.Height(s.Fill), s.Padding(12, 0), s.Background(s.RGB(255, 255, 255)),
			).Children(func() {
				BuildCard(pluginsurface.View{SessionID: "s-rz", Width: widthSig, InitialContext: ctxPortrait}, Deps{
					Bitmap: func(ref string, _ int) (*ui.Bitmap, bool) {
						bitmapCalls++
						if ref == "media://s-rz/p.png" {
							return bmpPortrait, false
						}
						return nil, false
					},
				})
			})
		}, 900, 420)
		t.Cleanup(tester.Close)
		tester.SetLocale("zh-Hans")

		// 暖缓存竖图首帧即满不透明度绘制，拖拽连续改变容器宽度时每帧零闪白、零重建，尺寸保持 160×240。
		for _, w := range []float32{720, 640, 520, 400, 300, 220, 360, 600} {
			widthSig.Set(w)
			tester.Frame()
			rect, ok := tester.Find(m.ImgGenMenuView())
			if !ok {
				t.Fatalf("width=%.0f expected completed portrait tile", w)
			}
			if px := countBlueInRect(tester, rect); px < 1000 {
				t.Fatalf("width=%.0f portrait tile flickered blank during resize: bluePixels=%d rect=%+v", w, px, rect)
			}
			wantW, wantH := cardCanvasDims(1024.0/1536.0, cardRowMaxWidth(w))
			if diff := rect.W - wantW; diff < -2 || diff > 2 {
				t.Fatalf("width=%.0f portrait tile width=%.1f, want %.1f", w, rect.W, wantW)
			}
			if diff := rect.H - wantH; diff < -2 || diff > 2 {
				t.Fatalf("width=%.0f portrait tile height=%.1f, want %.1f", w, rect.H, wantH)
			}
		}
		if bitmapCalls != 1 {
			t.Fatalf("resize must not rebuild portrait shot or re-query Bitmap: calls=%d", bitmapCalls)
		}
		assertCleanCardSignals(t, tester)
	})

	t.Run("wide_and_generating", func(t *testing.T) {
		detWide, _ := json.Marshal(cardDetailsWire{
			ModelName: "gpt-image-2",
			Count:     1,
			Items: []cardShotWire{{
				ID: "shot-w", SessionID: "s-rz", MediaRef: "media://s-rz/w.png", Width: 1600, Height: 900,
			}},
		})
		progBytes, _ := json.Marshal(cardProgressPayload{
			Stage:       "generating",
			Model:       "gpt-image-2",
			AspectRatio: "16:9",
			Count:       1,
			StartedAt:   time.Now().Add(-5 * time.Second).UnixMilli(),
		})
		ctxWide, _ := json.Marshal(map[string]any{"sessionId": "s-rz", "callId": "c-rz-w", "done": true, "details": json.RawMessage(detWide)})
		ctxGen, _ := json.Marshal(map[string]any{"sessionId": "s-rz", "callId": "c-rz-g", "done": false, "liveOutput": string(progBytes) + "\n"})

		widthSig := ui.NewSignal[float32](720)
		bitmapCalls := 0
		deps := Deps{
			Bitmap: func(ref string, _ int) (*ui.Bitmap, bool) {
				bitmapCalls++
				if ref == "media://s-rz/w.png" {
					return bmpWide, false
				}
				return nil, false
			},
		}
		tester := ui.NewTester(func() {
			ui.Column().Key("rz-w-root").Style(
				s.Width(func() s.Length { return s.Px(widthSig.Get()) }),
				s.Height(s.Fill), s.Padding(12, 0), s.Gap(12), s.Background(s.RGB(255, 255, 255)),
			).Children(func() {
				BuildCard(pluginsurface.View{SessionID: "s-rz", Width: widthSig, InitialContext: ctxWide}, deps)
				BuildCard(pluginsurface.View{SessionID: "s-rz", Width: widthSig, InitialContext: ctxGen}, deps)
			})
		}, 900, 700)
		t.Cleanup(tester.Close)
		tester.SetLocale("zh-Hans")

		// 跨宽图等比收缩/展开阈值拖拽时，每帧就地缩放且图像像素始终不闪白、零重建，同时生成态画布与进度角标保持完整。
		for _, w := range []float32{720, 520, 360, 240, 200, 340, 560, 700} {
			widthSig.Set(w)
			tester.Frame()
			rect, ok := tester.Find(m.ImgGenMenuView())
			if !ok {
				t.Fatalf("width=%.0f expected completed wide tile", w)
			}
			if px := countBlueInRect(tester, rect); px < 1000 {
				t.Fatalf("width=%.0f wide tile flickered blank during resize: bluePixels=%d rect=%+v", w, px, rect)
			}
			wantW, wantH := cardCanvasDims(16.0/9.0, cardRowMaxWidth(w))
			if diff := rect.W - wantW; diff < -2 || diff > 2 {
				t.Fatalf("width=%.0f wide tile width=%.1f, want %.1f", w, rect.W, wantW)
			}
			if diff := rect.H - wantH; diff < -2 || diff > 2 {
				t.Fatalf("width=%.0f wide tile height=%.1f, want %.1f", w, rect.H, wantH)
			}
			if !strings.Contains(strings.Join(tester.Texts(), " "), "%") {
				t.Fatalf("width=%.0f generating card lost percent badge during resize, texts=%q", w, tester.Texts())
			}
		}
		if bitmapCalls != 1 {
			t.Fatalf("resize must not rebuild wide shot or re-query Bitmap: calls=%d", bitmapCalls)
		}
		assertCleanCardSignals(t, tester)
	})
}
