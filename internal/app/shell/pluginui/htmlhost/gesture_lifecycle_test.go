// gesture_lifecycle_test.go 覆盖单源一次性手势登记表防复用/错插件/错代际/错序号/过期校验、
// TSX 表面活跃手势核验、HTML 在途挂载身份取消与多窗口 WindowID 透传卸载清理。
package htmlhost

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"
)

func TestSingleSourceOneShotGestureRegistry(t *testing.T) {
	now := time.Date(2026, 12, 14, 18, 0, 0, 0, time.UTC)
	mgr, _, _ := newTestHarness(t)
	mgr.nowFn = func() time.Time { return now }

	tok, err := mgr.IssueGesture("com.demo.g", "gen-1", "surf-1", 3, "openPanel", "target-a")
	if err != nil || !isHostGestureTokenHex(tok) {
		t.Fatalf("IssueGesture 失败: tok=%q err=%v", tok, err)
	}
	if mgr.ConsumeGesture("com.demo.other", "gen-1", "surf-1", 3, "openPanel", "target-a", tok) {
		t.Fatal("错插件不得消费手势令牌")
	}
	if mgr.ConsumeGesture("com.demo.g", "gen-2", "surf-1", 3, "openPanel", "target-a", tok) {
		t.Fatal("错实例代际不得消费手势令牌")
	}
	if mgr.ConsumeGesture("com.demo.g", "gen-1", "surf-2", 3, "openPanel", "target-a", tok) {
		t.Fatal("错表面不得消费手势令牌")
	}
	if mgr.ConsumeGesture("com.demo.g", "gen-1", "surf-1", 4, "openPanel", "target-a", tok) {
		t.Fatal("错 MountSeq 不得消费手势令牌")
	}
	if mgr.ConsumeGesture("com.demo.g", "gen-1", "surf-1", 3, "openSession", "target-a", tok) {
		t.Fatal("错 actionID 不得消费手势令牌")
	}
	if mgr.ConsumeGesture("com.demo.g", "gen-1", "surf-1", 3, "openPanel", "target-b", tok) {
		t.Fatal("错 targetID 不得消费手势令牌")
	}
	if !mgr.ConsumeGesture("com.demo.g", "gen-1", "surf-1", 3, "openPanel", "target-a", tok) {
		t.Fatal("全部 6 项匹配的有效令牌首次消费应成功")
	}
	if mgr.ConsumeGesture("com.demo.g", "gen-1", "surf-1", 3, "openPanel", "target-a", tok) {
		t.Fatal("已消费令牌二次重放必须被拒绝")
	}

	tokExp, err := mgr.IssueGesture("com.demo.g", "gen-1", "surf-1", 3, "openPanel", "target-a")
	if err != nil {
		t.Fatalf("IssueGesture exp: %v", err)
	}
	now = now.Add(gestureTokenTTL + time.Second)
	if mgr.ConsumeGesture("com.demo.g", "gen-1", "surf-1", 3, "openPanel", "target-a", tokExp) {
		t.Fatal("过期手势令牌必须被拒绝")
	}

	tokDecl, err := mgr.IssueDeclarativeGesture("com.demo.g", "gen-decl-1", "surf-decl", "btn_open", "doc-1")
	if err != nil {
		t.Fatalf("IssueDeclarativeGesture: %v", err)
	}
	if mgr.VerifyHostActionGesture("com.demo.g", "gen-wrong", "surf-decl", string(uischema.HostActionOpenPanel), "panel-1", tokDecl) {
		t.Fatal("声明式按钮手势错代际必须被拒")
	}
	if mgr.VerifyHostActionGesture("com.demo.g", "gen-decl-1", "surf-other", string(uischema.HostActionOpenPanel), "panel-1", tokDecl) {
		t.Fatal("声明式按钮手势错表面必须被拒")
	}
	if !mgr.VerifyHostActionGesture("com.demo.g", "gen-decl-1", "surf-decl", string(uischema.HostActionOpenPanel), "panel-1", tokDecl) {
		t.Fatal("声明式按钮手势匹配代际应一次性放行")
	}
	if mgr.VerifyHostActionGesture("com.demo.g", "gen-decl-1", "surf-decl", string(uischema.HostActionOpenPanel), "panel-1", tokDecl) {
		t.Fatal("声明式按钮手势不得二次重放")
	}

	for _, collidingBtnID := range []string{string(uischema.HostActionOpenPanel), string(uischema.HostActionSend)} {
		tokCollide, cErr := mgr.IssueDeclarativeGesture("com.demo.g", "gen-decl-2", "surf-settings", collidingBtnID, "settings-doc")
		if cErr != nil {
			t.Fatalf("IssueDeclarativeGesture(%q): %v", collidingBtnID, cErr)
		}
		if mgr.VerifyHostActionGesture("com.demo.other", "gen-decl-2", "surf-settings", string(uischema.HostActionOpenPanel), "ext:com.demo.g:main", tokCollide) {
			t.Fatalf("同名按钮 %q 跨插件必须被拒", collidingBtnID)
		}
		if mgr.VerifyHostActionGesture("com.demo.g", "gen-wrong", "surf-settings", string(uischema.HostActionOpenPanel), "ext:com.demo.g:main", tokCollide) {
			t.Fatalf("同名按钮 %q 错代际必须被拒", collidingBtnID)
		}
		if !mgr.VerifyHostActionGesture("com.demo.g", "gen-decl-2", "surf-settings", string(uischema.HostActionOpenPanel), "ext:com.demo.g:main", tokCollide) {
			t.Fatalf("同名按钮 %q 合法 ui.host_action 不得因 Document.ID != Target 被误拒", collidingBtnID)
		}
		if mgr.VerifyHostActionGesture("com.demo.g", "gen-decl-2", "surf-settings", string(uischema.HostActionOpenPanel), "ext:com.demo.g:main", tokCollide) {
			t.Fatalf("同名按钮 %q 手势不得二次重放", collidingBtnID)
		}
	}

	var tsxSeq uint64 = 1
	tsxGen := "inst:com.demo.g:1"
	mgr.SetTSXHooks(&TSXHooks{
		Identity: func(surfaceID string) (string, string, uint64, pluginapi.UISlotKind, bool) {
			if surfaceID != "surf-tsx" {
				return "", "", 0, "", false
			}
			return "com.demo.g", tsxGen, tsxSeq, pluginapi.UISlotPanel, true
		},
	})
	tokOld, err := mgr.IssueTSXGesture("com.demo.g", tsxGen, "surf-tsx", tsxSeq, string(uischema.HostActionOpenExternal), "https://example.com")
	if err != nil {
		t.Fatalf("IssueTSXGesture old: %v", err)
	}
	tsxSeq = 2
	if mgr.VerifyHostActionGesture("com.demo.g", tsxGen, "surf-tsx", string(uischema.HostActionOpenExternal), "https://example.com", tokOld) {
		t.Fatal("MountSeq 推进后旧序号签发的手势令牌必须失效")
	}
	if mgr.VerifyHostActionGesture("com.plumeai.image", tsxGen, "", string(uischema.HostActionOpenPanel), "ext:com.plumeai.image:gallery", "cmd:gallery") {
		t.Fatal("已退役的 cmd:gallery 令牌必须被单源手势登记表拒绝")
	}

	tokPanelSend, err := mgr.IssueTSXGesture("com.demo.g", tsxGen, "surf-tsx", tsxSeq, string(uischema.HostActionSend), "sess-1")
	if err != nil {
		t.Fatalf("IssueTSXGesture panel send: %v", err)
	}
	if mgr.VerifyHostActionGesture("com.demo.other", tsxGen, "surf-tsx", string(uischema.HostActionSend), "sess-1", tokPanelSend) {
		t.Fatal("跨插件不得消费 TSX 手势令牌")
	}
	if mgr.VerifyHostActionGesture("com.demo.g", "inst:com.demo.g:stale", "surf-tsx", string(uischema.HostActionSend), "sess-1", tokPanelSend) {
		t.Fatal("错实例代际不得消费 TSX 手势令牌")
	}
	if !mgr.VerifyHostActionGesture("com.demo.g", tsxGen, "surf-tsx", string(uischema.HostActionSend), "sess-1", tokPanelSend) {
		t.Fatal("TSX 面板槽位活跃手势令牌应一次性放行")
	}
	if mgr.VerifyHostActionGesture("com.demo.g", tsxGen, "surf-tsx", string(uischema.HostActionSend), "sess-1", tokPanelSend) {
		t.Fatal("TSX 手势令牌不得二次重放")
	}

	tokExact, err := mgr.IssueGesture("com.demo.g", tsxGen, "surf-tsx", 0, string(uischema.HostActionOpenPanel), "panel-a")
	if err != nil {
		t.Fatalf("IssueGesture exact: %v", err)
	}
	if mgr.VerifyHostActionGesture("com.demo.g", tsxGen, "surf-tsx", string(uischema.HostActionOpenSession), "panel-a", tokExact) {
		t.Fatal("错 HostActionKind 必须被拒绝")
	}
	if mgr.VerifyHostActionGesture("com.demo.g", tsxGen, "surf-tsx", string(uischema.HostActionOpenPanel), "panel-b", tokExact) {
		t.Fatal("错 targetID 必须被拒绝")
	}
	if !mgr.VerifyHostActionGesture("com.demo.g", tsxGen, "surf-tsx", string(uischema.HostActionOpenPanel), "panel-a", tokExact) {
		t.Fatal("精确匹配 (actionID, targetID) 的宿主手势应放行")
	}
	if mgr.VerifyHostActionGesture("com.demo.g", tsxGen, "surf-tsx", string(uischema.HostActionOpenPanel), "panel-a", tokExact) {
		t.Fatal("宿主手势不得二次重放")
	}

	tokWildcardTarget, err := mgr.IssueGesture("com.demo.g", tsxGen, "surf-tsx", 0, string(uischema.HostActionOpenPanel), "")
	if err != nil {
		t.Fatalf("IssueGesture wildcard target: %v", err)
	}
	if !mgr.VerifyHostActionGesture("com.demo.g", tsxGen, "surf-tsx", string(uischema.HostActionOpenPanel), "dynamic-panel", tokWildcardTarget) {
		t.Fatal("targetID 为空且 actionID 精确匹配时应放行")
	}
}

func TestHTMLSurfaceWaitIdentityRejectsUnmountedReplacedAndEmptyGen(t *testing.T) {
	t.Run("unmounted_in_flight_returns_error", func(t *testing.T) {
		mountStarted := make(chan struct{})
		releaseMount := make(chan struct{})
		mgr, rt, _ := newTestHarness(t)
		rt.mountFn = func(_ context.Context, _ string, _ pluginapi.UIMountRequest) (json.RawMessage, string, error) {
			close(mountStarted)
			<-releaseMount
			return json.RawMessage(`{"ok":true}`), "gen-html-late", nil
		}

		if _, err := mgr.EnsureMounted(nil, SurfaceDescriptor{
			PluginID: "com.demo.html", SurfaceID: "surf-html-unmount", Slot: uischema.SlotPanel, Entry: "ui/index.html",
		}); err != nil {
			t.Fatalf("EnsureMounted failed: %v", err)
		}
		<-mountStarted

		waitDone := make(chan struct {
			gen string
			seq uint64
			err error
		}, 1)
		go func() {
			gen, seq, err := mgr.WaitSurfaceIdentity(context.Background(), "com.demo.html", "surf-html-unmount")
			waitDone <- struct {
				gen string
				seq uint64
				err error
			}{gen: gen, seq: seq, err: err}
		}()

		mgr.UnmountSurface("surf-html-unmount", "closed_while_mounting")
		close(releaseMount)

		res := <-waitDone
		if res.err == nil || res.gen != "" || res.seq != 0 {
			t.Fatalf("在途卸载的 HTML 表面必须返回错误且不得返回半填写身份，got gen=%q seq=%d err=%v", res.gen, res.seq, res.err)
		}
	})

	t.Run("empty_instance_generation_returns_error", func(t *testing.T) {
		mgr, rt, _ := newTestHarness(t)
		rt.mountFn = func(_ context.Context, _ string, _ pluginapi.UIMountRequest) (json.RawMessage, string, error) {
			return json.RawMessage(`{"ok":true}`), "   ", nil
		}

		if _, err := mgr.EnsureMounted(nil, SurfaceDescriptor{
			PluginID: "com.demo.html", SurfaceID: "surf-html-empty-gen", Slot: uischema.SlotPanel, Entry: "ui/index.html",
		}); err != nil {
			t.Fatalf("EnsureMounted failed: %v", err)
		}

		gen, seq, err := mgr.WaitSurfaceIdentity(context.Background(), "com.demo.html", "surf-html-empty-gen")
		if err == nil || gen != "" || seq != 0 {
			t.Fatalf("空 instanceGeneration 必须返回明确错误且不得返回半填写身份，got gen=%q seq=%d err=%v", gen, seq, err)
		}
	})
}

func TestMultiWindowContextPropagation(t *testing.T) {
	mgr, _, _ := newTestHarness(t)
	kindPanel := externalSlotKey("com.demo.mw", "panel-a")

	if _, err := mgr.EnsureMounted(nil, SurfaceDescriptor{
		PluginID: "com.demo.mw", Generation: "g1", SlotID: "panel-a", SurfaceID: kindPanel,
		Slot: uischema.SlotPanel, Entry: "ui/panel.html", Popout: true, WindowID: "win-pop-7",
	}); err != nil {
		t.Fatalf("EnsureMounted popout: %v", err)
	}
	if winID, popout, ok := mgr.ActiveSurfaceWindowOwnership(kindPanel); !ok || !popout || winID != "win-pop-7" {
		t.Fatalf("Popout 面板 WindowOwnership 不匹配: win=%q popout=%v ok=%v", winID, popout, ok)
	}
	mgr.UnmountSurface(kindPanel, "closed")
	if _, _, ok := mgr.ActiveSurfaceWindowOwnership(kindPanel); ok {
		t.Fatal("卸载后 ActiveSurfaceWindowOwnership 应返回 ok=false")
	}

	if _, err := mgr.EnsureMounted(nil, SurfaceDescriptor{
		PluginID: "com.demo.mw", Generation: "g1", SlotID: "panel-a", SurfaceID: kindPanel,
		Slot: uischema.SlotPanel, Entry: "ui/panel.html", Popout: true, WindowID: "",
	}); err != nil {
		t.Fatalf("EnsureMounted popout empty win: %v", err)
	}
	if winID, popout, ok := mgr.ActiveSurfaceWindowOwnership(kindPanel); !ok || !popout || winID != "" {
		t.Fatalf("Popout 缺 WindowID 时不得回退主窗: win=%q popout=%v ok=%v", winID, popout, ok)
	}

	if _, _, err := mgr.WaitSurfaceIdentity(context.Background(), "com.demo.mw", "nonexistent"); err == nil {
		t.Fatal("未挂载表面 WaitSurfaceIdentity 应返回错误")
	} else {
		var pe *pluginapi.Error
		if !errors.As(err, &pe) || pe.Code != pluginapi.CodeNotFound {
			t.Fatalf("期望 CodeNotFound，got=%v", err)
		}
	}
}

func TestResolveRequestUnsupportedAndGestureRateLimit(t *testing.T) {
	mgr, _, _ := newTestHarness(t) // ResolveRequestFn == nil
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	mgr.nowFn = func() time.Time { return now }

	instA, err := mgr.EnsureMounted(nil, SurfaceDescriptor{
		PluginID: "com.demo.req", SurfaceID: "req-a", Slot: uischema.SlotRequestCard,
	})
	if err != nil {
		t.Fatal(err)
	}
	instB, err := mgr.EnsureMounted(nil, SurfaceDescriptor{
		PluginID: "com.demo.req", SurfaceID: "req-b", Slot: uischema.SlotRequestCard,
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1. 跨表面令牌必须被拒绝且不消耗目标令牌。
	tokA, err := mgr.IssueGestureToken("com.demo.req", "req-a", instA.Page(), instA.gestureKey, "pointerdown")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.HandleBridgeCall(context.Background(), "com.demo.req", "req-b", instB.Page(), BridgeRequest{
		Kind: "request.answer", RequestID: "r1", GestureToken: tokA,
	}); err == nil {
		t.Fatal("cross-surface gestureToken must be rejected")
	}

	// 2. ResolveRequestFn == nil 时消费合法令牌并返回 CodeUnsupported。
	_, err = mgr.HandleBridgeCall(context.Background(), "com.demo.req", "req-a", instA.Page(), BridgeRequest{
		Kind: "request.answer", RequestID: "r1", GestureToken: tokA,
	})
	var apiErr *pluginapi.Error
	if !errors.As(err, &apiErr) || apiErr.Code != pluginapi.CodeUnsupported {
		t.Fatalf("expected CodeUnsupported when ResolveRequestFn is nil, got %v", err)
	}

	// 3. 单表面限频防刷：超过 MaxGesturesPerWindow 返回 CodeQuotaExceeded。
	for i := 1; i < MaxGesturesPerWindow; i++ {
		if _, err := mgr.IssueGestureToken("com.demo.req", "req-a", instA.Page(), instA.gestureKey, "pointerdown"); err != nil {
			t.Fatalf("issue #%d unexpectedly failed: %v", i, err)
		}
	}
	if _, err := mgr.IssueGestureToken("com.demo.req", "req-a", instA.Page(), instA.gestureKey, "pointerdown"); !errors.As(err, &apiErr) || apiErr.Code != pluginapi.CodeQuotaExceeded {
		t.Fatalf("expected CodeQuotaExceeded after rate limit, got %v", err)
	}
}
