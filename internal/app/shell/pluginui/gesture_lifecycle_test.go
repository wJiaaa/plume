// gesture_lifecycle_test.go 覆盖面板关闭守卫精确身份校验与目录 Origin 指纹及过期闭包拦截。
package pluginui

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"

	"plume/internal/app/shell/pluginui/htmlhost"
	stateplugins "plume/internal/app/state/extensions/plugins"
)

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

	inst, err := mgr.EnsureMounted(nil, htmlhost.SurfaceDescriptor{
		PluginID: "com.demo.guard", Generation: "g1", SlotID: "editor-panel", SurfaceID: kind,
		Slot: uischema.SlotPanel, Entry: "ui/panel.html",
	})
	if err != nil {
		t.Fatalf("mount html panel failed: %v", err)
	}
	instGen, seq, err := mgr.WaitSurfaceIdentity(context.Background(), "com.demo.guard", kind)
	if err != nil || seq != inst.MountSeq() {
		t.Fatalf("WaitSurfaceIdentity: gen=%q seq=%d want=%d err=%v", instGen, seq, inst.MountSeq(), err)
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

func TestCatalogVersionFnSkipsFingerprintHash(t *testing.T) {
	mgr, _, _ := newTestHarness(t)
	ver := uint64(1)
	title := "Initial"
	adapter := NewExternalUIAdapter(ExternalUIAdapterConfig{
		Manager:          mgr,
		CatalogVersionFn: func() uint64 { return ver },
		CatalogFn: func() []ExternalSlotEntry {
			return []ExternalSlotEntry{{
				PluginID: "com.demo.ver", Origin: "marketplace", DisplayName: "VerDemo", Generation: "g1",
				Slot: pluginapi.UISlotDecl{Kind: pluginapi.UISlotQuoteAction, ID: "q1", Title: title},
			}}
		},
	})

	snap1 := adapter.catalogSnapshot()
	if snap1 == nil || !snap1.hasVersion || snap1.version != 1 {
		t.Fatalf("期望命中版本化目录快照：snap=%+v", snap1)
	}
	if snap1.fingerprint != 0 {
		t.Fatalf("CatalogVersionFn != nil 生产路径应跳过 FNV-64a 指纹计算并传 0，got=%d", snap1.fingerprint)
	}
	sv1 := adapter.SlotSnapshotVersion()

	ver = 2
	title = "Updated"
	snap2 := adapter.catalogSnapshot()
	if snap2 == snap1 || snap2.version != 2 || snap2.fingerprint != 0 {
		t.Fatalf("版本号递增后应重建目录快照并继续跳过指纹计算：snap=%+v", snap2)
	}
	if sv2 := adapter.SlotSnapshotVersion(); sv2 == sv1 {
		t.Fatalf("版本号递增后 SlotSnapshotVersion 应变化：v1=%d v2=%d", sv1, sv2)
	}
	got := adapter.SelectionActions(stateplugins.SelectionActionReq{SessionID: "s1", SelectedText: "hi"})
	if len(got) != 1 || got[0].Label != "Updated" {
		t.Fatalf("目录更新后动作标题未刷新：got=%+v", got)
	}
}
