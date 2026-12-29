// card_test.go 覆盖对话中网页内容 BuildCard 的前端行为：出现即可用、没有外壳与标题栏、宽高跟随内容、
// 自动激活绝不授予用户手势、移到侧栏释放视口并可放回、切走窗口不销毁、被让位后静态画面兜底、
// 140ms 拖宽防抖、复制失败可重试以及双主题双语零重建。
package preview

import (
	"errors"
	"image/color"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/infra/locales"
	"plume/internal/ui/engines/pluginsurface"
)

const testSnapID = "snap-card"

// cardBench 是一张已发布网页卡的测试台：记录视口挂载情况，并可模拟让位、失焦与宿主事件。
type cardBench struct {
	tt       *ui.Tester
	dark     *ui.Signal[bool]
	rpc      *mockPreviewRPC
	bus      *mockEventBus
	art      pluginapi.PreviewArtifactView
	width    *ui.Signal[float32]
	focused  *ui.Signal[bool]
	shown    *ui.Signal[bool]
	live     bool // 宿主是否仍保留这个网页
	mounted  bool
	mounts   int
	gestures []string
	tokens   []string
}

func newCardBench(t *testing.T, height int, poster *ui.Bitmap) *cardBench {
	t.Helper()
	b := &cardBench{
		bus: newMockEventBus(), width: ui.NewSignal[float32](560), focused: ui.NewSignal(true), shown: ui.NewSignal(true), live: true,
		art: pluginapi.PreviewArtifactView{SnapshotID: testSnapID, SessionID: "sess-c", Title: "Card Title", Height: height, Published: true},
	}
	b.rpc = newMockPreviewRPC(pluginapi.WebSurfaceStateResponse{
		Mode: "preview", MountSeq: 2, ActiveID: testSnapID, Artifacts: []pluginapi.PreviewArtifactView{b.art},
	})
	view := pluginsurface.View{
		PluginID: "plume.preview", SlotID: "preview-card", SurfaceID: "card-bench", SessionID: "sess-c", PaneID: "main", MountSeq: 2,
		Width: b.width, Shown: b.shown, Call: b.rpc.call, Subscribe: b.bus.subscribe,
		InitialContext: mustJSON(t, map[string]any{
			"callId": "call-bench", "done": true,
			"details": map[string]any{"snapshotId": testSnapID, "title": b.art.Title, "published": true, "height": height},
		}),
		Gesture: func(actionID, targetID string) (string, error) {
			b.tokens = append(b.tokens, actionID+":"+targetID)
			return "gest-tok-move-1", nil
		},
	}
	deps := Deps{
		BuildViewport: func(string) {
			b.mounts++
			b.mounted = true
			ui.OnCleanup(func() { b.mounted = false })
			ui.Column().Key("live-page").Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Hex("#1EB46E"))).Children(func() {
				ui.Text("LIVE_PAGE")
			})
		},
		HasLiveHandle: func(string) bool { return b.live },
		MarkGesture:   func(id string) { b.gestures = append(b.gestures, id) },
		Focused:       b.focused.Get,
	}
	if poster != nil {
		deps.Poster = func(string) *ui.Bitmap { return poster }
	}
	b.tt, b.dark = newThemedTester(900, 700, false, func() {
		ui.Column().Key("chat-col").Style(s.Width(func() s.Length { return s.Px(b.width.Get()) })).Children(func() {
			BuildCard(view, deps)
		})
	})
	b.settle()
	return b
}

func (b *cardBench) settle() {
	for range 3 {
		b.tt.Frame()
	}
}

func (b *cardBench) emit(t *testing.T, payload map[string]any) {
	t.Helper()
	payload["sessionId"], payload["snapshotId"] = "sess-c", testSnapID
	b.bus.emit(eventSurfaceUpdated, mustJSON(t, payload))
	b.settle()
}

func (b *cardBench) actionCount(id string) int {
	n := 0
	for _, req := range b.rpc.actionRequests() {
		if req.ActionID == id {
			n++
		}
	}
	return n
}

func TestPreviewCardIsUsableOnArrivalWithoutShellOrGesture(t *testing.T) {
	b := newCardBench(t, 300, nil)
	if !b.mounted || b.actionCount(actionActivate) != 1 {
		t.Fatalf("网页出现后应直接可用且只激活一次：mounted=%v actions=%+v", b.mounted, b.rpc.actionRequests())
	}
	if b.tt.HasText("Card Title") {
		t.Fatalf("对话中不应再有标题栏：%v", b.tt.Texts())
	}
	// 自动激活不是用户操作，绝不可授予手势，否则网页加载即可自动发消息。
	if len(b.gestures) != 0 {
		t.Fatalf("自动激活不得授予用户手势，实际=%v", b.gestures)
	}
	if err := b.tt.Click("LIVE_PAGE"); err != nil {
		t.Fatalf("点击网页内部失败：%v", err)
	}
	b.tt.Frame()
	if len(b.gestures) == 0 || b.gestures[0] != testSnapID {
		t.Fatalf("网页内的真实点击应上报手势，实际=%v", b.gestures)
	}
	if isRealGestureEvent(ui.InputEvent{Kind: ui.InputPointerUp, Canceled: true}) {
		t.Fatal("已取消的 PointerUp 不得视作有效用户手势")
	}
	if !isRealGestureEvent(ui.InputEvent{Kind: ui.InputKeyDown}) {
		t.Fatal("KeyDown 应视作有效用户手势")
	}
	assertCleanReactive(t, b.tt)
}

func TestPreviewCardFillsColumnAndFollowsContentHeight(t *testing.T) {
	b := newCardBench(t, 300, nil)
	isPage := func(x, y int) bool {
		px := b.tt.Image().RGBAAt(x, y)
		return px.G > 150 && px.R < 60 && px.B < 140
	}
	pageRows := func() int {
		n := 0
		for y := range 700 {
			if isPage(400, y) {
				n++
			}
		}
		return n
	}
	mid := 200
	if !isPage(1, mid) || !isPage(558, mid) {
		t.Fatalf("网页应与正文同宽，左右都不留边框：left=%v right=%v", b.tt.Image().RGBAAt(1, mid), b.tt.Image().RGBAAt(558, mid))
	}
	if got := pageRows(); got != 300 {
		t.Fatalf("网页高度应等于内容高度 300，实际 %d", got)
	}
	b.emit(t, map[string]any{"height": 420})
	if got := pageRows(); got != 420 {
		t.Fatalf("内容变高后应跟随到 420，实际 %d", got)
	}
	if b.mounts != 1 {
		t.Fatalf("高度变化不得重建网页，实际挂载 %d 次", b.mounts)
	}
	assertCleanReactive(t, b.tt)
}

func TestPreviewCardMovesToPanelAndComesBackUsable(t *testing.T) {
	mZH := locales.In("zh-Hans")
	b := newCardBench(t, 300, nil)
	if err := b.tt.Click(mZH.RichUiOpenInPanel()); err != nil {
		t.Fatalf("点击在侧栏打开失败：%v", err)
	}
	b.settle()
	if b.mounted || !b.tt.HasText(mZH.PreviewWebMovedToPanelNotice()) {
		t.Fatalf("移到侧栏后应释放对话中的网页并留一行说明：mounted=%v texts=%v", b.mounted, b.tt.Texts())
	}
	if want := hostActionOpenPanel + ":" + previewPanelSlotID; len(b.tokens) != 1 || b.tokens[0] != want {
		t.Fatalf("移到侧栏应申请一次 %s 手势，实际=%v", want, b.tokens)
	}
	acts := b.rpc.actionRequests()
	if last := acts[len(acts)-1]; last.ActionID != actionMoveToPanel || last.GestureToken != "gest-tok-move-1" || last.MountSeq != 2 {
		t.Fatalf("move_to_panel 载荷不符：%+v", last)
	}
	if err := b.tt.Click(mZH.PreviewWebReturnToChat()); err != nil {
		t.Fatalf("点击放回对话失败：%v", err)
	}
	b.settle()
	if !b.mounted || b.tt.HasText(mZH.PreviewWebMovedToPanelNotice()) {
		t.Fatalf("放回后应直接可用，不需要再点一次：mounted=%v texts=%v", b.mounted, b.tt.Texts())
	}
	assertCleanReactive(t, b.tt)
}

func TestPreviewCardKeepsPageWhenWindowLosesFocus(t *testing.T) {
	b := newCardBench(t, 300, nil)
	b.focused.Set(false)
	b.settle()
	if !b.mounted || b.mounts != 1 || b.actionCount(actionDeactivate) != 0 {
		t.Fatalf("切走窗口不得销毁网页：mounted=%v mounts=%d actions=%+v", b.mounted, b.mounts, b.rpc.actionRequests())
	}
	syncs := b.rpc.syncMountRequests()
	if syncs[len(syncs)-1].Focused {
		t.Fatalf("失焦仍应如实同步给宿主：%+v", syncs[len(syncs)-1])
	}
	b.focused.Set(true)
	b.settle()
	if b.mounts != 1 || b.actionCount(actionActivate) != 1 {
		t.Fatalf("切回窗口不应重建或重复激活：mounts=%d actions=%+v", b.mounts, b.rpc.actionRequests())
	}
	assertCleanReactive(t, b.tt)
}

func TestPreviewCardShowsStillPictureAfterGivingWay(t *testing.T) {
	mZH := locales.In("zh-Hans")
	b := newCardBench(t, 300, makeTestBitmap(t, 560, 300, color.RGBA{R: 30, G: 90, B: 200, A: 255}))
	b.live = false
	b.emit(t, map[string]any{"reason": actionDeactivate})
	if b.mounted {
		t.Fatal("宿主收回网页后卡片应退回静态画面")
	}
	rect, ok := b.tt.Find(mZH.PreviewWebClickToActivate())
	if !ok {
		t.Fatalf("静态画面应可点击继续用：%v", b.tt.Texts())
	}
	if px := b.tt.Image().RGBAAt(int(rect.X+rect.W/2), int(rect.Y+rect.H/2)); px.B < 150 || px.R > 60 {
		t.Fatalf("静态画面上不应有任何遮挡，中心像素=%+v", px)
	}
	if n := b.actionCount(actionActivate); n != 1 {
		t.Fatalf("被让位后不得自动抢回，实际激活 %d 次", n)
	}
	b.live = true
	if err := b.tt.Click(mZH.PreviewWebClickToActivate()); err != nil {
		t.Fatalf("点击静态画面失败：%v", err)
	}
	b.settle()
	if !b.mounted || len(b.gestures) != 0 {
		t.Fatalf("点击静态画面应恢复网页且不授予手势：mounted=%v gestures=%v", b.mounted, b.gestures)
	}
	assertCleanReactive(t, b.tt)
}

func TestPreviewCardWidthDebounceCopyRetryAndDualThemes(t *testing.T) {
	mZH := locales.In("zh-Hans")
	b := newCardBench(t, 300, nil)
	before := len(b.rpc.syncMountRequests())
	b.width.Set(640)
	b.tt.Advance(50 * time.Millisecond)
	b.tt.Frame()
	if n := len(b.rpc.syncMountRequests()); n != before {
		t.Fatalf("防抖窗内不应提前同步宽度：before=%d after=%d", before, n)
	}
	b.tt.Advance(120 * time.Millisecond)
	b.tt.Frame()
	syncs := b.rpc.syncMountRequests()
	if len(syncs) != before+1 || syncs[len(syncs)-1].Width != 640 {
		t.Fatalf("防抖到期后应同步新宽度 640：%+v", syncs)
	}

	b.rpc.actionErr[actionCaptureCopy] = errors.New("clipboard image writer unavailable")
	if err := b.tt.Click(mZH.ChatAttachmentMenuCopyImage()); err != nil {
		t.Fatalf("点击复制图片失败：%v", err)
	}
	b.settle()
	if !b.tt.HasText("clipboard image writer unavailable") || !b.tt.HasText(mZH.CommonRetry()) || b.tt.HasText(mZH.CommonCopied()) {
		t.Fatalf("复制失败应如实提示并可重试：%v", b.tt.Texts())
	}
	delete(b.rpc.actionErr, actionCaptureCopy)
	if err := b.tt.Click(mZH.CommonRetry()); err != nil {
		t.Fatalf("点击重试失败：%v", err)
	}
	b.settle()
	if b.tt.HasText("clipboard image writer unavailable") {
		t.Fatalf("重试后应清除错误：%v", b.tt.Texts())
	}

	mounts := b.mounts
	light := b.tt.Image().RGBAAt(4, 690)
	b.dark.Set(true)
	b.tt.SetDark(true)
	b.settle()
	if light == b.tt.Image().RGBAAt(4, 690) {
		t.Fatal("切到深色后背景应变化")
	}
	b.tt.SetLocale("en")
	b.settle()
	if !strings.Contains(strings.Join(b.tt.Texts(), " "), "LIVE_PAGE") || b.mounts != mounts {
		t.Fatalf("切换主题和语言不得重建网页：mounts=%d→%d", mounts, b.mounts)
	}
	assertCleanReactive(t, b.tt)
}

// TestPreviewCardMoveToPanelGestureFailClosed 回归验证 MF-7：
// move_to_panel 手势回调为 nil、报错或返回空令牌时必须 fail-closed 报错拦截，绝不带空令牌发 RPC 导致卡片卡死。
func TestPreviewCardMoveToPanelGestureFailClosed(t *testing.T) {
	mZH := locales.In("zh-Hans")
	snapID := "snap-gest-fc"
	rpc := newMockPreviewRPC(pluginapi.WebSurfaceStateResponse{
		Mode: "preview", MountSeq: 2, ActiveID: snapID,
		Artifacts: []pluginapi.PreviewArtifactView{{
			SnapshotID: snapID, SessionID: "sess-fc", Title: "Gesture FailClosed", Height: 340, Published: true,
		}},
	})

	// 子场景 A：v.Gesture == nil 时点击移入面板，零 move_to_panel RPC 且展示本地化错误条。
	var vpMountedA bool
	viewA := pluginsurface.View{
		PluginID: "plume.preview", SlotID: "preview-card", SurfaceID: "card-fc-nil",
		SessionID: "sess-fc", PaneID: "main", MountSeq: 2,
		InitialContext: mustJSON(t, map[string]any{
			"callId": "call-fc-a", "done": true,
			"details": map[string]any{"snapshotId": snapID, "title": "Gesture FailClosed", "published": true, "height": 340},
		}),
		Call: rpc.call,
	}
	depsA := Deps{
		BuildViewport: func(resID string) {
			vpMountedA = true
			ui.OnCleanup(func() { vpMountedA = false })
			ui.Text("FC_VP_A_" + resID)
		},
	}
	ttA, _ := newThemedTester(560, 440, false, func() { BuildCard(viewA, depsA) })
	ttA.Frame()
	ttA.Frame()
	ttA.Frame()
	if err := ttA.Click(mZH.RichUiOpenInPanel()); err != nil {
		t.Fatalf("子场景 A 点击移入面板失败：%v", err)
	}
	ttA.Frame()
	for _, act := range rpc.actionRequests() {
		if act.ActionID == actionMoveToPanel {
			t.Fatalf("Gesture 为 nil 时绝不可发出 move_to_panel RPC：%+v", act)
		}
	}
	if !vpMountedA || ttA.HasText(mZH.PreviewWebMovedToPanelNotice()) {
		t.Fatalf("手势失败拦截后应保持原活视口且不得进入已移入面板态：vpMounted=%v texts=%v", vpMountedA, ttA.Texts())
	}
	if !ttA.HasText(mZH.PreviewWebUnavailable()) || !ttA.HasText(mZH.CommonRetry()) {
		t.Fatalf("Gesture 为 nil 时应显式反馈本地化错误与重试按钮：%v", ttA.Texts())
	}
	assertCleanReactive(t, ttA)

	// 子场景 B：v.Gesture 返回错误或空令牌均拦截；恢复有效令牌后才发出 move_to_panel 并释放原卡片视口。
	rpcB := newMockPreviewRPC(rpc.stateResp)
	var (
		vpMountedB bool
		gestToken  string
		gestErr    = errors.New("gesture authorization denied")
	)
	viewB := pluginsurface.View{
		PluginID: "plume.preview", SlotID: "preview-card", SurfaceID: "card-fc-err",
		SessionID: "sess-fc", PaneID: "main", MountSeq: 2,
		InitialContext: mustJSON(t, map[string]any{
			"callId": "call-fc-b", "done": true,
			"details": map[string]any{"snapshotId": snapID, "title": "Gesture FailClosed", "published": true, "height": 340},
		}),
		Call: rpcB.call,
		Gesture: func(_, _ string) (string, error) {
			return gestToken, gestErr
		},
	}
	depsB := Deps{
		BuildViewport: func(resID string) {
			vpMountedB = true
			ui.OnCleanup(func() { vpMountedB = false })
			ui.Text("FC_VP_B_" + resID)
		},
	}
	ttB, _ := newThemedTester(560, 440, false, func() { BuildCard(viewB, depsB) })
	ttB.Frame()
	ttB.Frame()
	ttB.Frame()

	// B1: 手势报错 -> 拦阻 RPC 并显示错误文本。
	if err := ttB.Click(mZH.RichUiOpenInPanel()); err != nil {
		t.Fatalf("B1 点击移入面板失败：%v", err)
	}
	ttB.Frame()
	if !vpMountedB || !ttB.HasText("gesture authorization denied") {
		t.Fatalf("B1 手势报错应保持视口并展示错误原文：vpMounted=%v texts=%v", vpMountedB, ttB.Texts())
	}

	// B2: 手势无错但返回空白令牌 -> 仍拦阻 RPC 并展示不可用错误。
	gestErr = nil
	gestToken = "   "
	if err := ttB.Click(mZH.RichUiOpenInPanel()); err != nil {
		t.Fatalf("B2 点击移入面板失败：%v", err)
	}
	ttB.Frame()
	for _, act := range rpcB.actionRequests() {
		if act.ActionID == actionMoveToPanel {
			t.Fatalf("手势报错或空令牌绝不可发出 move_to_panel RPC：%+v", act)
		}
	}
	if !vpMountedB || !ttB.HasText(mZH.PreviewWebUnavailable()) {
		t.Fatalf("B2 空手势令牌应保持视口并显式报错：vpMounted=%v texts=%v", vpMountedB, ttB.Texts())
	}

	// B3: 恢复有效手势令牌后再次点击 -> 发出带令牌的 move_to_panel 并释放原卡片视口。
	gestToken = "valid-gest-tok-2"
	if err := ttB.Click(mZH.RichUiOpenInPanel()); err != nil {
		t.Fatalf("B3 点击移入面板失败：%v", err)
	}
	ttB.Frame()
	if vpMountedB || !ttB.HasText(mZH.PreviewWebMovedToPanelNotice()) {
		t.Fatalf("B3 有效手势令牌应成功移入面板并释放原视口：vpMounted=%v texts=%v", vpMountedB, ttB.Texts())
	}
	actsB := rpcB.actionRequests()
	lastB := actsB[len(actsB)-1]
	if lastB.ActionID != actionMoveToPanel || lastB.GestureToken != "valid-gest-tok-2" {
		t.Fatalf("B3 move_to_panel 载荷不符：%+v", lastB)
	}
	assertCleanReactive(t, ttB)
}
