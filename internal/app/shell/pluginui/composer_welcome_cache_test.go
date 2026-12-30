// composer_welcome_cache_test.go 验证 welcome_line 持久化缓存零启动直出、首推后自动卸载释放挂载锁，
// 以及未启动插件的 composer_item 静态/缓存图标兜底渲染与隐藏偏好遵循。
package pluginui

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"

	"plume/internal/app/shell/pluginui/htmlhost"
	"plume/internal/ui/engines/pluginsurface"
)

type cachedStubRuntime struct {
	*fakeRuntime
	composerCache map[string]struct {
		doc    uischema.Document
		locale string
	}
	welcomeCache map[string]uischema.Document
}

func (r *cachedStubRuntime) CachedComposerItem(pluginID, slotID, generation string) (uischema.Document, string, bool) {
	if item, ok := r.composerCache[pluginID+"\x00"+slotID+"\x00"+generation]; ok {
		return item.doc.Clone(), item.locale, true
	}
	return uischema.Document{}, "", false
}

func (r *cachedStubRuntime) CachedWelcomeLine(pluginID, slotID, generation, locale string) (uischema.Document, bool) {
	if doc, ok := r.welcomeCache[pluginID+"\x00"+slotID+"\x00"+generation+"\x00"+pluginapi.NormalizeLocale(locale)]; ok {
		return doc.Clone(), true
	}
	return uischema.Document{}, false
}

func TestWelcomeLineCacheHitAndAutoUnmountAfterMount(t *testing.T) {
	baseRT := newFakeRuntime()
	unmountCh := make(chan pluginapi.UIUnmountBody, 4)
	baseRT.unmountFn = func(_, _ string, body pluginapi.UIUnmountBody) error {
		unmountCh <- body
		return nil
	}
	rt := &cachedStubRuntime{
		fakeRuntime:  baseRT,
		welcomeCache: map[string]uischema.Document{},
	}
	mgr := htmlhost.NewManager(htmlhost.ManagerConfig{Runtime: rt})
	t.Cleanup(mgr.Close)

	surfaces := pluginsurface.NewState(nil)
	slots := []ExternalSlotEntry{{
		PluginID: "com.plumeai.daily-quote", DisplayName: "每日一句", Generation: "g1",
		Slot: pluginapi.UISlotDecl{Kind: pluginapi.UISlotWelcomeLine, ID: "daily-quote", Title: "每日一句"},
	}}
	adapter := NewExternalUIAdapter(ExternalUIAdapterConfig{
		Manager:   mgr,
		Surfaces:  surfaces,
		CatalogFn: func() []ExternalSlotEntry { return slots },
	})

	// 1. 缓存命中时零进程直出文案，绝不发起 MountUI。
	rt.welcomeCache["com.plumeai.daily-quote\x00daily-quote\x00g1\x00zh-Hans"] = uischema.Document{
		SchemaVersion: uischema.SchemaVersion,
		Slot:          uischema.SlotWelcomeLine,
		ID:            "daily-quote",
		Title:         "缓存命中的每日一句",
		Icon:          "sparkles",
	}
	if text, ready := adapter.CurrentWelcomeLine("zh-Hans"); !ready || text != "缓存命中的每日一句" {
		t.Fatalf("expected cached welcome line, got text=%q ready=%v", text, ready)
	}
	select {
	case req := <-baseRT.mountCh:
		t.Fatalf("cache hit must not trigger MountUI, got %+v", req)
	case <-time.After(40 * time.Millisecond):
	}

	// 2. 缓存未命中（如切换英文）时触发 MountUI，并在宽限期后自动 UnmountUI 释放挂载锁以便空闲回收。
	if text, ready := adapter.CurrentWelcomeLine("en"); ready || text != "" {
		t.Fatalf("expected cache miss on en locale, got text=%q ready=%v", text, ready)
	}
	adapter.RefreshWelcomeLine(context.Background(), "en")
	select {
	case req := <-baseRT.mountCh:
		if req.Kind != pluginapi.UISlotWelcomeLine || req.SlotID != "daily-quote" {
			t.Fatalf("unexpected mount request: %+v", req)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for welcome_line MountUI")
	}
	select {
	case unm := <-unmountCh:
		if unm.Reason != "welcome_line_cached" || unm.SurfaceID != "ext:com.plumeai.daily-quote:daily-quote" {
			t.Fatalf("unexpected auto-unmount body: %+v", unm)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("expected welcome_line auto UnmountUI to release idle lock")
	}
}

func TestStaticComposerFallbackRespectsCacheAndInvokesOnDemand(t *testing.T) {
	baseRT := newFakeRuntime()
	rt := &cachedStubRuntime{
		fakeRuntime: baseRT,
		composerCache: map[string]struct {
			doc    uischema.Document
			locale string
		}{},
	}
	mgr := htmlhost.NewManager(htmlhost.ManagerConfig{Runtime: rt})
	t.Cleanup(mgr.Close)

	surfaces := pluginsurface.NewState(nil)
	slot := ExternalSlotEntry{
		PluginID: "com.plumeai.screenshot", Origin: "local", DisplayName: "截屏", Generation: "g1",
		Slot: pluginapi.UISlotDecl{Kind: pluginapi.UISlotComposerItem, ID: "capture", Title: "截屏", Icon: "camera"},
	}
	adapter := NewExternalUIAdapter(ExternalUIAdapterConfig{
		Manager:   mgr,
		Surfaces:  surfaces,
		CatalogFn: func() []ExternalSlotEntry { return []ExternalSlotEntry{slot} },
	})

	// 1. 缓存记录 Disabled=true 时遵循隐藏偏好。
	rt.composerCache["com.plumeai.screenshot\x00capture\x00g1"] = struct {
		doc    uischema.Document
		locale string
	}{
		doc: uischema.Document{
			SchemaVersion: uischema.SchemaVersion,
			Slot:          uischema.SlotComposerItem,
			ID:            "capture",
			Icon:          "camera",
			Disabled:      true,
		},
		locale: pluginapi.LocaleZhHans,
	}
	if cached, _, ok := mgr.CachedComposerItem("com.plumeai.screenshot", "capture", "g1"); !ok || !cached.Disabled {
		t.Fatalf("expected Disabled=true cached composer_item, got %+v ok=%v", cached, ok)
	}

	// 2. 触发静态槽位动作应以 slot.invoke 按需唤醒插件。
	rpcCh := make(chan pluginapi.UIRPCRequest, 1)
	baseRT.rpcFn = func(_ string, req pluginapi.UIRPCRequest) (pluginapi.UIRPCResponse, error) {
		rpcCh <- req
		return pluginapi.UIRPCResponse{Result: json.RawMessage(`{"ok":true}`)}, nil
	}
	adapter.fireAction(slot, "click", "s-1", nil)
	select {
	case req := <-rpcCh:
		if req.Method != "slot.invoke" || req.SurfaceID != "capture" || req.SessionID != "s-1" {
			t.Fatalf("unexpected static slot.invoke rpc: %+v", req)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for slot.invoke rpc")
	}
}
