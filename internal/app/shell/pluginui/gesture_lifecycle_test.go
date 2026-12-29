// gesture_lifecycle_test.go 覆盖核心运行时安全与时序不变量：
// 单源一次性手势登记表防复用/错插件/错代际/错序号/过期校验、TSX 表面活跃手势核验、
// 精确 HTML/TSX 面板关闭守卫、目录 Origin 指纹与过期闭包拒投、以及多窗口 WindowID 透传与卸载清理。
package pluginui

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"

	stateplugins "plume/internal/app/state/extensions/plugins"
)

func TestSingleSourceOneShotGestureRegistry(t *testing.T) {
	now := time.Date(2026, 12, 14, 18, 0, 0, 0, time.UTC)
	mgr, _, _ := newTestHarness(t)
	mgr.nowFn = func() time.Time { return now }

	// 1. 绑定 mountSeq > 0 的手势：严格核验全部 6 项字段、单次消费与 TTL 过期。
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

	// 过期令牌必拒。
	tokExp, err := mgr.IssueGesture("com.demo.g", "gen-1", "surf-1", 3, "openPanel", "target-a")
	if err != nil {
		t.Fatalf("IssueGesture exp: %v", err)
	}
	now = now.Add(gestureTokenTTL + time.Second)
	if mgr.ConsumeGesture("com.demo.g", "gen-1", "surf-1", 3, "openPanel", "target-a", tokExp) {
		t.Fatal("过期手势令牌必须被拒绝")
	}

	// 2. VerifyHostActionGesture：覆盖声明式按钮（含按钮 ID 恰为合法 HostActionKind 同名场景）与外部 TSX 活跃挂载。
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

	// 3. 外部 TSX 活跃表面手势：MountSeq 推进后旧手势失效；拒绝退役 cmd:*、跨插件、错代际与二次重放。
	var tsxSeq uint64 = 1
	tsxGen := "inst:com.demo.g:1"
	mgr.tsxHooks.Store(&tsxManagerHooks{
		identity: func(surfaceID string) (string, string, uint64, pluginapi.UISlotKind, bool) {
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

	// 非声明式零序号宿主手势（IssueGesture）：严格精确匹配 actionID 与 targetID，并支持空 targetID 匹配同动作任意目标。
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

func TestInterceptClosePanelTabCoversExternalInstanceAndExactUnmount(t *testing.T) {
	mgr, rt, _ := newTestHarness(t)
	var mu sync.Mutex
	var rpcMethod, rpcGen string
	var rpcSeq uint64
	rt.rpcFn = func(_ string, req pluginapi.UIRPCRequest) (pluginapi.UIRPCResponse, error) {
		mu.Lock()
		rpcMethod = req.Method
		mu.Unlock()
		return pluginapi.UIRPCResponse{Result: json.RawMessage(`{"preventClose":true,"message":"unsaved edits"}`)}, nil
	}

	kind := externalSlotKey("com.demo.guard", "editor-panel")
	adapter := NewExternalUIAdapter(ExternalUIAdapterConfig{
		Manager: mgr,
		CatalogFn: func() []ExternalSlotEntry {
			return []ExternalSlotEntry{{
				PluginID: "com.demo.guard", Origin: "market", DisplayName: "Editor", Generation: "g1",
				Slot: pluginapi.UISlotDecl{
					Kind: pluginapi.UISlotPanel, ID: "editor-panel", Title: "Editor", Entry: "ui/panel.html",
				},
			}}
		},
	})

	inst, err := mgr.EnsureMounted(nil, SurfaceDescriptor{
		PluginID: "com.demo.guard", Generation: "g1", SlotID: "editor-panel", SurfaceID: kind,
		Slot: uischema.SlotPanel, Entry: "ui/panel.html",
	})
	if err != nil {
		t.Fatalf("mount html panel failed: %v", err)
	}
	instGen, seq, err := mgr.WaitSurfaceIdentity(context.Background(), "com.demo.guard", kind)
	if err != nil || seq != inst.mountSeq {
		t.Fatalf("WaitSurfaceIdentity: gen=%q seq=%d want=%d err=%v", instGen, seq, inst.mountSeq, err)
	}

	prevent := adapter.InterceptClosePanelTab(1, kind, func() {})
	prompt := adapter.closePromptForWindow("")
	if !prevent || prompt == nil || prompt.message != "unsaved edits" || prompt.surfaceID != kind {
		t.Fatalf("InterceptClosePanelTab 必须覆盖外部面板实例，got prevent=%v prompt=%+v", prevent, prompt)
	}
	rt.mu.Lock()
	if len(rt.rpcGens) == 1 {
		rpcGen, rpcSeq = rt.rpcGens[0], rt.rpcSeqs[0]
	}
	rt.mu.Unlock()
	mu.Lock()
	gotMethod := rpcMethod
	mu.Unlock()
	if gotMethod != "panel.beforeClose" || rpcGen != instGen || rpcSeq != seq {
		t.Fatalf("panel.beforeClose 未携带外部面板真实身份: method=%q gen=%q seq=%d (want %q, %d)", gotMethod, rpcGen, rpcSeq, instGen, seq)
	}

	mgr.UnmountSurface(kind, "tab_closed")
	rt.mu.Lock()
	unmounts := append([]pluginapi.UIUnmountBody(nil), rt.unmounts...)
	unmountGens := append([]string(nil), rt.unmountGens...)
	rt.mu.Unlock()
	if len(unmounts) != 1 || unmounts[0].SurfaceID != kind || unmounts[0].MountSeq != seq || unmountGens[0] != instGen {
		t.Fatalf("UnmountUI 载荷或代际不匹配: unmounts=%+v gens=%v", unmounts, unmountGens)
	}
}

func TestCatalogOriginFingerprintAndStaleClosureGuard(t *testing.T) {
	mgr, rt, _ := newTestHarness(t)
	rpcDone := make(chan struct{}, 4)
	rpcCount := 0
	rt.rpcFn = func(_ string, _ pluginapi.UIRPCRequest) (pluginapi.UIRPCResponse, error) {
		rpcCount++
		rpcDone <- struct{}{}
		return pluginapi.UIRPCResponse{Result: json.RawMessage(`{"ok":true}`)}, nil
	}

	curOrigin := "local"
	enabled := true
	adapter := NewExternalUIAdapter(ExternalUIAdapterConfig{
		Manager: mgr,
		CatalogFn: func() []ExternalSlotEntry {
			if !enabled {
				return nil
			}
			return []ExternalSlotEntry{{
				PluginID: "com.demo.origin", Origin: curOrigin, DisplayName: "OriginDemo", Generation: "g1",
				Slot: pluginapi.UISlotDecl{Kind: pluginapi.UISlotQuoteAction, ID: "quote", Title: "Quote"},
			}}
		},
	})

	snap1 := adapter.catalogSnapshot()
	actions := adapter.SelectionActions(stateplugins.SelectionActionReq{SessionID: "s1", SelectedText: "hi"})
	if len(actions) != 1 {
		t.Fatalf("expected 1 quote action, got %d", len(actions))
	}

	// 仅变更 Origin 时指纹必须变化并刷新目录快照，旧闭包触发必须被拒绝。
	curOrigin = "marketplace"
	snap2 := adapter.catalogSnapshot()
	if snap1 == snap2 || snap1.fingerprint == snap2.fingerprint {
		t.Fatalf("ExternalSlotEntry.Origin 变更必须触发 catalogFingerprint 刷新")
	}
	actions[0].OnClick()
	if rpcCount != 0 {
		t.Fatalf("Origin 变更后旧动作闭包必须被拦截，got rpcCount=%d", rpcCount)
	}

	// 重新采集闭包正常触发一次，停用后旧闭包同样拦截。
	freshActions := adapter.SelectionActions(stateplugins.SelectionActionReq{SessionID: "s1", SelectedText: "hi"})
	freshActions[0].OnClick()
	select {
	case <-rpcDone:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for fresh slot.invoke RPC")
	}
	rt.mu.Lock()
	afterFresh := len(rt.rpcs)
	rt.mu.Unlock()
	if afterFresh != 1 {
		t.Fatalf("当前有效闭包应触发 1 次 slot.invoke RPC，got=%d", afterFresh)
	}
	enabled = false
	freshActions[0].OnClick()
	rt.mu.Lock()
	afterDisabled := len(rt.rpcs)
	rt.mu.Unlock()
	if afterDisabled != 1 {
		t.Fatalf("插件停用后旧动作闭包不得再次触发 RPC，got=%d", afterDisabled)
	}
}

func TestMultiWindowContextPropagation(t *testing.T) {
	mgr, _, _ := newTestHarness(t)
	kindPanel := externalSlotKey("com.demo.mw", "panel-a")

	// 1. Popout HTML 面板透传自身 WindowID 并可按 SurfaceWindowOwnership 查询，卸载后自动清理。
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

	// 2. Popout 且 WindowID 为空时绝不回退主窗 ID。
	if _, err := mgr.EnsureMounted(nil, SurfaceDescriptor{
		PluginID: "com.demo.mw", Generation: "g1", SlotID: "panel-a", SurfaceID: kindPanel,
		Slot: uischema.SlotPanel, Entry: "ui/panel.html", Popout: true, WindowID: "",
	}); err != nil {
		t.Fatalf("EnsureMounted popout empty win: %v", err)
	}
	if winID, popout, ok := mgr.ActiveSurfaceWindowOwnership(kindPanel); !ok || !popout || winID != "" {
		t.Fatalf("Popout 缺 WindowID 时不得回退主窗: win=%q popout=%v ok=%v", winID, popout, ok)
	}

	// 3. WaitSurfaceIdentity 错误分支：未挂载表面返回 CodeNotFound。
	if _, _, err := mgr.WaitSurfaceIdentity(context.Background(), "com.demo.mw", "nonexistent"); err == nil {
		t.Fatal("未挂载表面 WaitSurfaceIdentity 应返回错误")
	} else {
		var pe *pluginapi.Error
		if !errors.As(err, &pe) || pe.Code != pluginapi.CodeNotFound {
			t.Fatalf("期望 CodeNotFound，got=%v", err)
		}
	}
}
