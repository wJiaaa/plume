// lifecycle_boundary_test.go 验证 ExternalUIAdapter 按 MountSeq 水位隔离清理与过期关闭确认框拒投。
package pluginui

import (
	"context"
	"encoding/json"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"

	"plume/internal/app/shell/pluginui/htmlhost"
)

func TestUnmountPluginMountSeqWatermarkProtectsReEnabledMounts(t *testing.T) {
	mgr, _, created := newTestHarness(t)
	adapter := NewExternalUIAdapter(ExternalUIAdapterConfig{Manager: mgr})

	const pid = "com.demo.toggle"
	// 1. 停用前挂载旧 HTML 页面与旧声明式轻槽位并记录 SlotMeta。
	oldHTML, err := mgr.EnsureMounted(nil, htmlhost.SurfaceDescriptor{
		PluginID: pid, SurfaceID: "ext:com.demo.toggle:old-html", Slot: uischema.SlotPanel, Entry: "ui/index.html",
	})
	if err != nil {
		t.Fatalf("mount old html: %v", err)
	}
	mgr.EnsureNativeSlotMounted(pid, "v1", "old-rail", "ext:com.demo.toggle:old-rail", pluginapi.UISlotRailMeter)
	cutoffSeq := mgr.CurrentMountSeq()

	// 2. 模拟在异步 UI 卸载执行前插件已快速重新启用并挂载新页面、新 SlotMeta 与关闭确认窗。
	newHTML, err := mgr.EnsureMounted(nil, htmlhost.SurfaceDescriptor{
		PluginID: pid, SurfaceID: "ext:com.demo.toggle:new-html", Slot: uischema.SlotPanel, Entry: "ui/index.html",
	})
	if err != nil {
		t.Fatalf("mount new html: %v", err)
	}
	if newHTML.MountSeq() <= cutoffSeq {
		t.Fatalf("expected new html mountSeq > cutoffSeq(%d), got %d", cutoffSeq, newHTML.MountSeq())
	}
	mgr.EnsureNativeSlotMounted(pid, "v1", "new-rail", "ext:com.demo.toggle:new-rail", pluginapi.UISlotRailMeter)
	mgr.SetSlotTitle(pid, "ext:com.demo.toggle:new-html", "Fresh Title")
	adapter.setClosePrompt(&panelClosePrompt{pluginID: pid, tabID: 9, kind: "ext:com.demo.toggle:new-html", mountSeq: newHTML.MountSeq()})

	// 3. 迟到的停用异步清理携带 cutoffSeq：必须拆除旧挂载，但完好保留新挂载、新 SlotMeta 与关闭弹窗。
	if clearedAll := adapter.CleanupPlugin(pid, cutoffSeq); clearedAll {
		t.Fatal("CleanupPlugin with newer mounts surviving must return clearedAll=false")
	}
	if !(*created)[0].IsDestroyed() || mgr.AuthorizeCallerPage(pid, "ext:com.demo.toggle:old-html", oldHTML.Page()) {
		t.Fatal("old HTML mount <= cutoffSeq must be destroyed")
	}
	if (*created)[1].IsDestroyed() || !mgr.AuthorizeCallerPage(pid, "ext:com.demo.toggle:new-html", newHTML.Page()) {
		t.Fatal("new HTML mount > cutoffSeq must stay alive")
	}
	if meta, ok := mgr.SlotMeta(pid, "ext:com.demo.toggle:new-html"); !ok || meta.Title != "Fresh Title" {
		t.Fatalf("new mount SlotMeta must be preserved, got ok=%v meta=%+v", ok, meta)
	}
	if adapter.closePromptForWindow("") == nil {
		t.Fatal("new mount closePrompt must be preserved")
	}

	// 4. 无上界整插件清理（UnmountAllMountSeq）必须全量清空且重复调用幂等。
	if !adapter.CleanupPlugin(pid, htmlhost.UnmountAllMountSeq) {
		t.Fatal("unbounded CleanupPlugin must return clearedAll=true")
	}
	if !(*created)[1].IsDestroyed() {
		t.Fatal("unbounded CleanupPlugin must clear all mounts")
	}
	if adapter.closePromptForWindow("") != nil {
		t.Fatal("unbounded CleanupPlugin must clear closePrompt")
	}
	if !adapter.CleanupPlugin(pid, htmlhost.UnmountAllMountSeq) {
		t.Fatal("duplicate CleanupPlugin must remain idempotent")
	}
}

func TestUnmountPluginZeroCutoffProtectsFirstReEnabledMount(t *testing.T) {
	mgr, _, created := newTestHarness(t)
	adapter := NewExternalUIAdapter(ExternalUIAdapterConfig{Manager: mgr})

	const pid = "com.demo.zero-cutoff"
	// 应用启动后尚未挂载任何视图时采样水位为 0；随后快速重启用首次挂载产生 mountSeq>=1，迟到清理不得误杀。
	cutoffSeq := mgr.CurrentMountSeq()
	if cutoffSeq != 0 {
		t.Fatalf("expected fresh manager CurrentMountSeq=0, got %d", cutoffSeq)
	}
	newHTML, err := mgr.EnsureMounted(nil, htmlhost.SurfaceDescriptor{
		PluginID: pid, SurfaceID: "ext:com.demo.zero-cutoff:html", Slot: uischema.SlotPanel, Entry: "ui/index.html",
	})
	if err != nil {
		t.Fatalf("EnsureMounted: %v", err)
	}
	adapter.setClosePrompt(&panelClosePrompt{pluginID: pid, tabID: 1, kind: "ext:com.demo.zero-cutoff:html", mountSeq: newHTML.MountSeq()})

	if clearedAll := adapter.CleanupPlugin(pid, cutoffSeq); clearedAll {
		t.Fatal("CleanupPlugin with sampled cutoffSeq=0 must not clear newer mountSeq>=1")
	}
	if (*created)[0].IsDestroyed() || !mgr.AuthorizeCallerPage(pid, "ext:com.demo.zero-cutoff:html", newHTML.Page()) {
		t.Fatal("cutoffSeq=0 delayed cleanup harmed first HTML mount")
	}
	if adapter.closePromptForWindow("") == nil {
		t.Fatal("cutoffSeq=0 delayed cleanup must keep newer closePrompt")
	}
}

func TestPartialCleanupPluginAndStaleClosePromptGuards(t *testing.T) {
	// 1. 部分 CleanupPlugin 必须清理被摘除旧表面的 SlotMeta 与旧 closePrompt，同时保护新挂载表面。
	mgr, _, _ := newTestHarness(t)
	const partialPID = "com.codex.partial"
	oldSurf := "ext:com.codex.partial:old-panel"
	newSurf := "ext:com.codex.partial:new-panel"
	if _, err := mgr.EnsureMounted(nil, htmlhost.SurfaceDescriptor{
		PluginID: partialPID, Generation: "v1", SlotID: "old-panel", SurfaceID: oldSurf, Slot: uischema.SlotPanel, Entry: "ui/index.html",
	}); err != nil {
		t.Fatalf("mount old-panel failed: %v", err)
	}
	mgr.SetSlotTitle(partialPID, oldSurf, "Old Title")
	partialAdapter := NewExternalUIAdapter(ExternalUIAdapterConfig{Manager: mgr})
	cutoff := mgr.CurrentMountSeq()
	partialAdapter.setClosePrompt(&panelClosePrompt{pluginID: partialPID, surfaceID: oldSurf, mountSeq: cutoff})
	if _, err := mgr.EnsureMounted(nil, htmlhost.SurfaceDescriptor{
		PluginID: partialPID, Generation: "v1", SlotID: "new-panel", SurfaceID: newSurf, Slot: uischema.SlotPanel, Entry: "ui/index.html",
	}); err != nil {
		t.Fatalf("mount new-panel failed: %v", err)
	}
	mgr.SetSlotTitle(partialPID, newSurf, "New Title")
	if partialAdapter.CleanupPlugin(partialPID, cutoff) {
		t.Fatal("partial CleanupPlugin with newer mounts surviving must return false")
	}
	if _, exists := mgr.SlotMeta(partialPID, oldSurf); exists {
		t.Fatal("partial CleanupPlugin must clear removed old surface SlotMeta")
	}
	if partialAdapter.closePromptForWindow("") != nil {
		t.Fatal("partial CleanupPlugin must clear closePrompt for removed old surface")
	}
	if meta, exists := mgr.SlotMeta(partialPID, newSurf); !exists || meta.Title != "New Title" {
		t.Fatalf("partial CleanupPlugin must preserve surviving new surface SlotMeta, got exists=%v meta=%+v", exists, meta)
	}

	// 2. 表面已换序号后，旧关闭确认框 confirmPanelCloseRPC 必须拒绝发送 panel.beforeClose(delete:true)。
	rtH4 := newFakeRuntime()
	var h4MountCalls atomic.Int32
	var rpcCalls atomic.Int32
	rtH4.rpcFn = func(_ string, _ pluginapi.UIRPCRequest) (pluginapi.UIRPCResponse, error) {
		rpcCalls.Add(1)
		return pluginapi.UIRPCResponse{Result: json.RawMessage(`{"ok":true}`)}, nil
	}
	rtH4.mountFn = func(_ context.Context, _ string, _ pluginapi.UIMountRequest) (json.RawMessage, string, error) {
		if h4MountCalls.Add(1) == 1 {
			return nil, "inst:com.codex.h4:1", nil
		}
		return nil, "inst:com.codex.h4:2", nil
	}
	mgrH4 := htmlhost.NewManager(htmlhost.ManagerConfig{
		Runtime: rtH4,
		WebViewFactory: func(_ *mygo.Window, opts mygo.WebViewOptions) (htmlhost.WebViewHandle, error) {
			return newFakeWebView(opts), nil
		},
	})
	t.Cleanup(mgrH4.Close)
	h4Adapter := NewExternalUIAdapter(ExternalUIAdapterConfig{Manager: mgrH4})

	oldH4, err := mgrH4.EnsureMounted(nil, htmlhost.SurfaceDescriptor{
		PluginID: "com.codex.h4", Generation: "v1", SurfaceID: "ext:com.codex.h4:panel", Slot: uischema.SlotPanel, Entry: "ui/index.html",
	})
	if err != nil {
		t.Fatalf("EnsureMounted h4 old: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, _, wErr := mgrH4.WaitSurfaceIdentity(ctx, "com.codex.h4", "ext:com.codex.h4:panel"); wErr != nil {
		t.Fatalf("WaitSurfaceIdentity h4 old: %v", wErr)
	}
	newH4, err := mgrH4.EnsureMounted(nil, htmlhost.SurfaceDescriptor{
		PluginID: "com.codex.h4", Generation: "v2", SurfaceID: "ext:com.codex.h4:panel", Slot: uischema.SlotPanel, Entry: "ui/index.html",
	})
	if err != nil || newH4.MountSeq() <= oldH4.MountSeq() {
		t.Fatalf("EnsureMounted h4 replacement failed: err=%v", err)
	}
	if _, _, wErr := mgrH4.WaitSurfaceIdentity(ctx, "com.codex.h4", "ext:com.codex.h4:panel"); wErr != nil {
		t.Fatalf("WaitSurfaceIdentity h4 new: %v", wErr)
	}

	stalePrompt := &panelClosePrompt{
		pluginID: "com.codex.h4", surfaceID: "ext:com.codex.h4:panel", kind: "ext:com.codex.h4:panel",
		instanceGen: "inst:com.codex.h4:1", mountSeq: oldH4.MountSeq(), hadActiveSurface: true,
	}
	if h4Adapter.confirmPanelCloseRPC(stalePrompt, true) {
		t.Fatal("stale panelClosePrompt must abort confirmation after surface remounted")
	}
	if rpcCalls.Load() != 0 {
		t.Fatalf("stale panelClosePrompt must not send delete RPC to newer mount, calls=%d", rpcCalls.Load())
	}
}
