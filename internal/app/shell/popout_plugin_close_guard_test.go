// popout_plugin_close_guard_test.go 端到端验证独立面板副窗中纯契约侧聊插件的关闭守卫与数据安全契约：
// 原生关窗必须经 panel.beforeClose 确认拦截而不直接删除 SQLite 子会话，取消关闭保留副窗与数据，确认关闭后对称关窗并删除子会话。
package shell

import (
	"context"
	"testing"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	deskwin "plume/internal/app/desktop/windows"
	panelframe "plume/internal/app/panel/frame"
	collabbridge "plume/internal/app/shell/hosts/collab"
	"plume/internal/app/state"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

type hookableShellPopoutWindow struct {
	fakePopoutWindow
	onClose []func(*mygo.CloseEvent)
}

func (w *hookableShellPopoutWindow) OnClose(fn func(*mygo.CloseEvent)) func() {
	w.onClose = append(w.onClose, fn)
	return func() {}
}

func (w *hookableShellPopoutWindow) triggerNativeClose() *mygo.CloseEvent {
	ev := &mygo.CloseEvent{}
	for _, fn := range w.onClose {
		if fn != nil {
			fn(ev)
		}
	}
	if !ev.DefaultPrevented() {
		w.Close()
	}
	return ev
}

func TestPopoutSideChatNativeCloseCancelAndConfirmDeletesChildSessionOnce(t *testing.T) {
	h := newSplitE2EHarness(t)
	var popWins []*hookableShellPopoutWindow
	h.app.Host.NewPopoutWindow = func(opts mygo.WindowOptions) state.PopoutWindow {
		w := &hookableShellPopoutWindow{fakePopoutWindow: fakePopoutWindow{opts: opts}}
		popWins = append(popWins, w)
		return w
	}

	_ = attachContractPluginsForCollabE2E(t, h)
	parent := seedNamedSession(t, h, "侧聊副窗关窗守卫父会话")
	h.app.sessions.OpenSession(parent.ID)
	waitSessionLoaded(t, h, parent.ID)

	// 1. 在后台协程创建原生侧聊子会话（避免 callUISync 自锁）、绑定打开原生 side-chat 面板，并写入真实消息以确保触发关闭确认。
	type createRes struct {
		sum session.Summary
		err error
	}
	createCh := make(chan createRes, 1)
	go func() {
		sum, err := h.app.nativeCollab.SideChatModule().CreateSideChatSession(context.Background(), parent.ID, "")
		createCh <- createRes{sum: sum, err: err}
	}()
	var created createRes
	h.applyUntil("创建原生侧聊子会话", func() bool {
		select {
		case created = <-createCh:
			return true
		default:
			return false
		}
	})
	if created.err != nil {
		t.Fatalf("创建侧聊子会话失败: %v", created.err)
	}
	sideID := created.sum.ID
	tabID, ok := h.app.nativeCollab.OpenSideChatTab(collabbridge.SideChatOpenTabRequest{
		ParentSessionID: parent.ID,
		SideSessionID:   sideID,
	})
	if !ok || tabID <= 0 {
		t.Fatal("打开原生 side-chat 面板失败")
	}
	h.settle()
	if err := h.store.Append(context.Background(), sideID, llm.Message{
		Role:      llm.RoleUser,
		Content:   []llm.Content{{Type: "text", Text: "保留这条侧聊消息，未确认前绝不能删除"}},
		Timestamp: time.Now().UnixMilli(),
	}); err != nil {
		t.Fatalf("向侧聊子会话写入消息失败: %v", err)
	}

	// 2. 将侧聊标签弹出为独立原生面板窗口，并挂载归属该副窗的原生侧聊面板（内含关闭确认浮层）。
	deskwin.PopoutPanelTab(&h.app.App, &h.app.desktop.windows, tabID)
	h.settle()
	pw := deskwin.FindPanelWindowByTabID(&h.app.desktop.windows, tabID)
	if len(popWins) != 1 || pw == nil || !h.app.panelCtrl.HasPopoutTab(tabID) {
		t.Fatalf("侧聊标签应弹出到独立副窗：wins=%d pw=%v popout=%v", len(popWins), pw, h.app.panelCtrl.HasPopoutTab(tabID))
	}
	popWin := popWins[0]
	popDarkSig := ui.NewSignal(false)
	popTT := ui.NewTester(func() {
		res := theme.NewResolver(func() theme.Target {
			return theme.Target{Dark: popDarkSig.Get(), Accent: s.Hex("#339cff"), Contrast: 0.5, Reduced: true}
		})
		theme.Bind(res)
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			panelframe.BuildSinglePanelTabContent(&h.app.panels.frame, pw.TabRef, 0)
		})
	}, 720, 560)
	defer popTT.Close()
	popTT.SetLocale("zh-Hans")
	t.Cleanup(func() {
		resetTT := ui.NewTester(func() {}, 32, 32)
		resetTT.SetLocale("")
		resetTT.Close()
	})
	popTT.Frame()

	cancelLabel := locales.In("zh-Hans").CommonCancel()

	// 3. 点击原生副窗关闭按钮：必须 PreventDefault，副窗不退出、弹出确认框且 SQLite 子会话不被删除。
	ev1 := popWin.triggerNativeClose()
	if !ev1.DefaultPrevented() || popWin.closed {
		t.Fatalf("有消息侧聊原生关窗必须 PreventDefault 且不能直接关窗：prevented=%v closed=%v", ev1.DefaultPrevented(), popWin.closed)
	}
	h.applyUntil("副窗挂载侧聊关闭确认对话框", func() bool {
		popTT.Frame()
		return popTT.HasText(cancelLabel)
	})
	if _, err := h.store.Get(context.Background(), sideID); err != nil {
		t.Fatalf("弹出关闭确认期间绝不能提前删除侧聊子会话 %q: %v", sideID, err)
	}

	// 4. 在副窗点击取消关闭：确认框关闭、副窗保持存活且子会话完整保留。
	if err := popTT.Click(cancelLabel); err != nil {
		t.Fatalf("点击取消关闭失败: %v", err)
	}
	h.applyUntil("取消关闭后副窗确认对话框消失", func() bool {
		popTT.Frame()
		return !popTT.HasText(cancelLabel)
	})
	if popWin.closed || !h.app.panelCtrl.HasPopoutTab(tabID) {
		t.Fatalf("取消关闭后副窗与弹出标签必须保持存活：closed=%v popout=%v", popWin.closed, h.app.panelCtrl.HasPopoutTab(tabID))
	}
	if _, err := h.store.Get(context.Background(), sideID); err != nil {
		t.Fatalf("取消关闭后侧聊子会话 %q 必须保持存在: %v", sideID, err)
	}

	// 5. 再次点击原生关窗并点击确认关闭：副窗对称关闭，SQLite 侧聊子会话被彻底删除。
	ev2 := popWin.triggerNativeClose()
	if !ev2.DefaultPrevented() {
		t.Fatal("第二次原生关窗同样必须经过关闭确认守卫")
	}
	h.applyUntil("再次触发原生关窗后副窗显示确认对话框", func() bool {
		popTT.Frame()
		return popTT.HasText(cancelLabel)
	})
	confirmLabel := locales.In("zh-Hans").SideChatCloseConfirmButton()
	if !popTT.HasText(confirmLabel) {
		confirmLabel = locales.In("en").SideChatCloseConfirmButton()
	}
	if err := popTT.Click(confirmLabel); err != nil {
		t.Fatalf("点击确认关闭按钮 %q 失败，当前文案=%q: %v", confirmLabel, popTT.Texts(), err)
	}
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		drainHarnessUpdates(h)
		popTT.Frame()
		_, getErr := h.store.Get(context.Background(), sideID)
		if popWin.closed && !h.app.panelCtrl.HasPopoutTab(tabID) && getErr != nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	_, finalGetErr := h.store.Get(context.Background(), sideID)
	t.Fatalf("确认关闭未完成：popClosed=%v hasPopout=%v storeGetErr=%v popTexts=%q",
		popWin.closed, h.app.panelCtrl.HasPopoutTab(tabID), finalGetErr, popTT.Texts())
}
