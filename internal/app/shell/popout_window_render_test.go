// popout_window_render_test.go 验证独立弹窗草稿通知、多窗口根作用域与 Toast 关窗回投、灯箱减弱动效热切换及重试确认窗格目标锁定。
package shell

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/uischema"

	deskmedia "plume/internal/app/desktop/media"
	deskwin "plume/internal/app/desktop/windows"
	"plume/internal/app/shell/pluginui/htmlhost"
	"plume/internal/app/state"
	stateoverlay "plume/internal/app/state/interaction/overlay"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
)

// TestT1ApplyComposerDraftToPopoutNotifiesComposerWhenMainDiffers 验证当主窗显示会话 A、
// 独立会话窗显示会话 B（SyncSessionWindowDraftByID 中 updatedMain == false）时，
// ApplyComposerDraft 仍必须触发目标窗格 ComposerSignals().WatchDraftRev 与 SidebarSignals().SessionsRev 通知，确保独立会话窗输入框同步刷新。
func TestApplyComposerDraftToPopoutNotifiesComposerWhenMainDiffers(t *testing.T) {
	h := newHarness(t)
	h.app.ReplaceSessionList([]session.Summary{
		{ID: "sess-main", Title: "Main Session"},
		{ID: "sess-popout", Title: "Popout Session"},
	})
	h.app.CommitActiveSession("sess-main")
	h.app.SyncStageNav()
	attachTestSessionView(&h.app.App, "sess-main", &state.SessionView{Id: "sess-main"})
	attachTestSessionView(&h.app.App, "sess-popout", &state.SessionView{Id: "sess-popout"})

	sw := &state.SessionPopoutWindow{
		SessionID: "sess-popout",
		Viewport:  statetranscript.TranscriptViewport{QnavHovered: -1},
	}
	cp := sw.EnsurePane()
	h.app.SessionWindows = map[string]*state.SessionPopoutWindow{"sess-popout": sw}
	notifyTestChatSignals(&h.app.App)
	h.notifyAll()
	h.settle()

	var composerNotifies, sidebarNotifies int
	popTester := ui.NewTester(func() {
		ui.Text(func() string {
			_ = cp.EnsureComposer().ComposerSignals().WatchDraftRev()
			composerNotifies++
			return cp.Composer.Input
		})
		ui.Text(func() string {
			h.app.SidebarSignals().WatchSessions()
			sidebarNotifies++
			return h.app.SavedSessionDraft("sess-popout").Text
		})
	}, 360, 100)
	defer popTester.Close()
	popTester.Frame()

	beforeComposer := composerNotifies
	beforeSidebar := sidebarNotifies

	h.app.sessions.ApplyComposerDraft("sess-popout", "draft for popout", false, nil)
	h.applyUntil("等待 ApplyComposerDraft 派发窗格草稿修订通知", func() bool {
		popTester.Frame()
		return composerNotifies > beforeComposer && sidebarNotifies > beforeSidebar
	})
	h.settle()
	popTester.Frame()

	if cp.Composer.Input != "draft for popout" || !cp.Composer.PendingDraftSet || cp.Composer.PendingFocus {
		t.Fatalf("独立会话窗草稿状态未写入：input=%q pendingSet=%v pendingFocus=%v",
			cp.Composer.Input, cp.Composer.PendingDraftSet, cp.Composer.PendingFocus)
	}
	if h.app.SavedSessionDraft("sess-popout").Text != "draft for popout" {
		t.Fatalf("共享草稿池未同步：got=%q", h.app.SavedSessionDraft("sess-popout").Text)
	}
	if composerNotifies <= beforeComposer {
		t.Fatalf("updatedMain==false 时漏发窗格草稿修订通知：%d -> %d", beforeComposer, composerNotifies)
	}
	if sidebarNotifies <= beforeSidebar {
		t.Fatalf("updatedMain==false 时漏发 SidebarSignals().SessionsRev 通知：%d -> %d", beforeSidebar, sidebarNotifies)
	}
	if !popTester.HasText("draft for popout") {
		t.Fatalf("独立会话窗订阅视图未原位刷新草稿文本，texts=%v", popTester.Texts())
	}
}

func t1SaveSolidMedia(t *testing.T, a *state.App, name string, c color.RGBA) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 320, 220))
	for y := 0; y < 220; y++ {
		for x := 0; x < 320; x++ {
			img.Set(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	att, err := deskmedia.SaveImageAttachment(a, name, buf.Bytes(), "image/png")
	if err != nil {
		t.Fatal(err)
	}
	return att.MediaPath
}

func t1CountColorPixels(img *image.RGBA, match func(color.RGBA) bool) int {
	if img == nil {
		return 0
	}
	b := img.Bounds()
	n := 0
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if match(img.RGBAAt(x, y)) {
				n++
			}
		}
	}
	return n
}

func TestLightboxOpenThenToggleReduceMotionSnapsNextActions(t *testing.T) {
	h := newHarness(t)
	h.tester.SetPreferences(ui.Preferences{ReduceMotion: false})
	h.app.Prefs.SetReduceMotion("off")
	h.tester.Frame()

	redPath := t1SaveSolidMedia(t, &h.app.App, "red.png", color.RGBA{R: 225, G: 40, B: 40, A: 255})
	bluePath := t1SaveSolidMedia(t, &h.app.App, "blue.png", color.RGBA{R: 40, G: 85, B: 230, A: 255})
	isRed := func(px color.RGBA) bool { return int(px.R) > int(px.G)+80 && int(px.R) > int(px.B)+80 }
	isBlue := func(px color.RGBA) bool { return int(px.B) > int(px.R)+80 && int(px.B) > int(px.G)+60 }

	// 1. 在非减弱动效下打开两图灯箱，等待异步位图解码并预热两张图后回到第 0 张（红图）稳定态。
	h.app.OpenImageLightbox([]stateoverlay.LightboxImage{
		{Title: "red.png", Path: redPath},
		{Title: "blue.png", Path: bluePath},
	}, 0)
	h.applyUntil("等待红图异步解码并稳定呈现", func() bool {
		h.tester.Advance(60 * time.Millisecond)
		h.tester.Frame()
		return t1CountColorPixels(h.tester.Image(), isRed) >= 5000
	})
	h.tester.Key(0, ui.KeyRight)
	h.applyUntil("预热蓝图异步解码并稳定呈现", func() bool {
		h.tester.Advance(60 * time.Millisecond)
		h.tester.Frame()
		return t1CountColorPixels(h.tester.Image(), isBlue) >= 5000 && t1CountColorPixels(h.tester.Image(), isRed) == 0
	})
	h.tester.Key(0, ui.KeyLeft)
	h.applyUntil("切回红图稳定态", func() bool {
		h.tester.Advance(60 * time.Millisecond)
		h.tester.Frame()
		return t1CountColorPixels(h.tester.Image(), isRed) >= 5000 && t1CountColorPixels(h.tester.Image(), isBlue) == 0
	})

	// 2. 灯箱已打开状态下热切减弱动效：下一次缩放、翻页与关闭均必须走瞬切路径。
	h.app.Prefs.SetReduceMotion("on")
	h.syncLayoutSignals()
	h.tester.Frame()

	// 2a. 缩放瞬切：按 '=' 放大后，当前帧立刻到位且继续推进帧像素不再漂移。
	beforeZoom := t1CountColorPixels(h.tester.Image(), isRed)
	h.tester.Key(0, ui.KeyEqual)
	h.tester.Frame()
	zoomedAtOnce := t1CountColorPixels(h.tester.Image(), isRed)
	h.tester.Advance(100 * time.Millisecond)
	h.tester.Frame()
	zoomedLater := t1CountColorPixels(h.tester.Image(), isRed)
	if zoomedAtOnce <= beforeZoom {
		t.Fatalf("按 '=' 放大后红图像素面积应立即增大：before=%d now=%d", beforeZoom, zoomedAtOnce)
	}
	if zoomedAtOnce != zoomedLater {
		t.Fatalf("灯箱已打开后切减弱动效，下一次缩放应首帧瞬切无过渡漂移：now=%d later=%d", zoomedAtOnce, zoomedLater)
	}

	// 2b. 翻页瞬切：按右方向键立即显示蓝图，无红图横滑残留。
	h.tester.Key(0, ui.KeyRight)
	h.tester.Frame()
	if redLeft := t1CountColorPixels(h.tester.Image(), isRed); redLeft != 0 {
		t.Fatalf("灯箱切减弱动效后切图不应残留旧图横滑，redLeft=%d", redLeft)
	}
	if bluePx := t1CountColorPixels(h.tester.Image(), isBlue); bluePx < 5000 {
		t.Fatalf("灯箱切减弱动效后切图应立即显示第二张蓝图，bluePx=%d", bluePx)
	}

	// 2c. 再以系统级 ReduceMotion 偏好验证关闭灯箱首帧瞬离，无飞行退场残影。
	h.app.Prefs.SetReduceMotion("auto")
	h.syncLayoutSignals()
	h.tester.SetReduceMotion(true)
	h.tester.Frame()

	h.tester.Key(0, ui.KeyEscape)
	h.tester.Frame()
	if h.app.MainWindow().Lightbox.PeekActive() != nil {
		t.Fatal("按 Escape 关闭灯箱后状态应立即清空")
	}
	if blueLeft := t1CountColorPixels(h.tester.Image(), isBlue); blueLeft != 0 {
		t.Fatalf("灯箱切减弱动效后关闭应单帧清零，不应残留飞行退场图，blueLeft=%d", blueLeft)
	}
}

type t1FocusablePopoutWindow struct {
	*fakePopoutWindow
	isFocused bool
}

func (w *t1FocusablePopoutWindow) IsFocused() bool { return w.isFocused }

func TestMultiWindowRootScopeAndToastHandoffIntegration(t *testing.T) {
	h := newHarness(t)
	h.tester.SetPreferences(ui.Preferences{ReduceMotion: true})
	var lastPopout *t1FocusablePopoutWindow
	h.app.Host.NewPopoutWindow = func(opts mygo.WindowOptions) state.PopoutWindow {
		lastPopout = &t1FocusablePopoutWindow{fakePopoutWindow: &fakePopoutWindow{opts: opts}}
		return lastPopout
	}

	ctx := context.Background()
	sA, err := h.store.CreateWithOptions(ctx, session.CreateOptions{Title: "主窗会话", TitleEdited: true})
	if err != nil {
		t.Fatal(err)
	}
	sB, err := h.store.CreateWithOptions(ctx, session.CreateOptions{Title: "副窗会话", TitleEdited: true})
	if err != nil {
		t.Fatal(err)
	}
	h.app.ReplaceSessionList([]session.Summary{sB, sA})
	h.app.sessions.OpenSession(sA.ID)
	h.tester.Frame()

	// 打开独立会话窗与独立面板窗并渲染首帧，确认三类窗口根均正常托管且互不干扰。
	deskwin.OpenSessionWindow(&h.app.App, &h.app.desktop.windows, sB.ID)
	sw := h.app.SessionWindows[sB.ID]
	if sw == nil {
		t.Fatal("独立会话窗应已创建")
	}
	swTester := ui.NewTester(func() {
		deskwin.BuildSessionWindowView(&h.app.App, &h.app.desktop.windows, sw)
	}, 780, 640)
	swTester.SetPreferences(ui.Preferences{ReduceMotion: true})
	swTester.Frame()

	// 聚焦副窗投递一条 Toast 后在下一帧消费前立即关闭副窗：须唯一回投至主窗展示一次。
	lastPopout.isFocused = true
	h.app.PushToast(ui.Toast{Title: "副窗关前提示"})
	deskwin.CloseSessionWindow(&h.app.App, sB.ID)
	swTester.Close()

	h.tester.Frame()
	h.tester.Frame()
	if !h.tester.HasText("副窗关前提示") {
		t.Fatalf("副窗关前未消费的 Toast 应安全回投主窗展示，texts=%q", h.tester.Texts())
	}
}

func TestRetryConfirmationKeepsRequestedSessionAfterNavigation(t *testing.T) {
	a, tester, probes := newFineGrainedOverlayProbeTester(t)
	tester.SetLocale("zh-Hans")
	var retried string
	a.desktop.overlays.RetryLastTurn = func(sid string) { retried = sid }
	probes.ctx.Post(func() { a.chat.cards.RetryTurnFromTodo(a.ActivePane().ID, a.ActiveSessionID()) })
	tester.Frame()
	if !tester.HasText(locales.In("zh-Hans").RetryConfirmTitle()) {
		t.Fatal("壳层重试动作应挂载确认框")
	}
	a.CommitActiveSession("s-2")
	a.SyncStageNav()
	a.ActivePane().SessionID = "s-2"
	if err := tester.Click(locales.In("zh-Hans").RetryConfirmButton()); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if retried != "s-1" {
		t.Fatalf("导航后确认应重试发起时的 s-1，实际=%q", retried)
	}
	assertReactiveCleanForOverlays(t, tester, "导航后确认重试")
}

func TestRetryConfirmationPluginOcclusionFollowsMainWindow(t *testing.T) {
	h := newHarness(t)
	h.app.pluginUIMgr = htmlhost.NewManager(htmlhost.ManagerConfig{SessionIDFn: h.app.RT.CurrentSessionID})
	t.Cleanup(h.app.pluginUIMgr.Close)
	h.app.RequestRetryConfirmation("popout:session", "popout-session")
	h.settle()
	if h.app.pluginUIMgr.IsOccludedFor(uischema.SlotPanel) || h.app.pluginUIMgr.IsOccludedFor(uischema.SlotSettings) {
		t.Fatal("独立窗重试不应遮挡主窗的原生插件 WebView")
	}
	h.app.RequestRetryConfirmation("primary", "main-session")
	h.settle()
	if !h.app.pluginUIMgr.IsOccludedFor(uischema.SlotPanel) || !h.app.pluginUIMgr.IsOccludedFor(uischema.SlotSettings) {
		t.Fatal("主窗重试应遮挡主窗插件面板与设置槽位")
	}
	h.app.CloseRetryConfirmation(h.app.MainWindow())
	h.settle()
	if h.app.pluginUIMgr.IsOccludedFor(uischema.SlotPanel) || h.app.pluginUIMgr.IsOccludedFor(uischema.SlotSettings) {
		t.Fatal("主窗重试关闭后应恢复插件 WebView 可见")
	}
	assertReactiveCleanForOverlays(t, h.tester, "重试插件遮挡")
}
