// slot_cache_and_shortcut_wake_test.go 验证轻量展示槽位持久化缓存与全局热键按需唤醒补签手势。
package pluginruntime

import (
	"context"
	"encoding/json"
	"io"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/pluginsdk"
	"github.com/wJiaaa/plume/pkg/uischema"

	pluginhost "plume/internal/plugin/host"
)

func TestSlotCachePersistsComposerAndWelcomeLineAcrossRestart(t *testing.T) {
	dataDir := t.TempDir()
	now := time.Date(2026, 12, 23, 10, 0, 0, 0, time.Local)
	nowFn := func() time.Time { return now }

	cache1 := newSlotDocCache(dataDir, nowFn)
	composerDoc := uischema.Document{
		SchemaVersion: uischema.SchemaVersion,
		Slot:          uischema.SlotComposerItem,
		ID:            "capture",
		Icon:          "camera",
		Tooltip:       "截屏 (⌥ A)",
	}
	welcomeDoc := uischema.Document{
		SchemaVersion: uischema.SchemaVersion,
		Slot:          uischema.SlotWelcomeLine,
		ID:            "daily-quote",
		Title:         "保持好奇，持续创造。",
		Icon:          "sparkles",
	}
	gens := map[string]string{
		"com.plumeai.screenshot":  "gen-shot-1",
		"com.plumeai.daily-quote": "gen-quote-1",
	}
	cache1.record([]pluginhost.PublishedDocument{
		{PluginID: "com.plumeai.screenshot", Document: composerDoc},
		{PluginID: "com.plumeai.daily-quote", Document: welcomeDoc},
	}, func(pid string) string { return gens[pid] }, pluginapi.LocaleZhHans)

	// 重启后新实例从磁盘恢复：同代际、同日、同语言命中。
	rt := &Runtime{slotCache: newSlotDocCache(dataDir, nowFn)}
	gotComp, gotLoc, ok := rt.CachedComposerItem("com.plumeai.screenshot", "capture", "gen-shot-1")
	if !ok || gotLoc != pluginapi.LocaleZhHans || gotComp.Tooltip != "截屏 (⌥ A)" {
		t.Fatalf("unexpected cached composer_item: doc=%+v loc=%q ok=%v", gotComp, gotLoc, ok)
	}
	if _, _, ok := rt.CachedComposerItem("com.plumeai.screenshot", "capture", "gen-shot-2"); ok {
		t.Fatal("mismatched generation must miss composer_item cache")
	}

	gotWelcome, ok := rt.CachedWelcomeLine("com.plumeai.daily-quote", "daily-quote", "gen-quote-1", pluginapi.LocaleZhHans)
	if !ok || gotWelcome.Title != "保持好奇，持续创造。" {
		t.Fatalf("unexpected cached welcome_line: doc=%+v ok=%v", gotWelcome, ok)
	}
	// 切换语言或跨天后 welcome_line 必须失效以触发按需刷新。
	if _, ok := rt.CachedWelcomeLine("com.plumeai.daily-quote", "daily-quote", "gen-quote-1", pluginapi.LocaleEn); ok {
		t.Fatal("locale mismatch must miss welcome_line cache")
	}
	now = now.Add(24 * time.Hour)
	if _, ok := rt.CachedWelcomeLine("com.plumeai.daily-quote", "daily-quote", "gen-quote-1", pluginapi.LocaleZhHans); ok {
		t.Fatal("next day must miss welcome_line cache")
	}

	// 停用清理后缓存从内存与磁盘同时摘除。
	rt.ClearCachedSlots("com.plumeai.screenshot")
	rtAfter := &Runtime{slotCache: newSlotDocCache(dataDir, nowFn)}
	if _, _, ok := rtAfter.CachedComposerItem("com.plumeai.screenshot", "capture", "gen-shot-1"); ok {
		t.Fatal("cleared plugin cache must not reload from disk")
	}
}

func TestSendShortcutTriggeredWakesSleepingPluginAndIssuesGesture(t *testing.T) {
	rt := NewWithConfig(pluginhost.Config{
		DataDir: t.TempDir(),
	}, nil)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = rt.Close(ctx)
	})

	const pid = "com.test.shortcut-wake-probe"
	received := make(chan pluginapi.ShortcutTriggeredEvent, 1)
	if err := rt.RegisterTestInProcessPlugin(TestInProcessPluginSpec{
		Manifest: pluginapi.Manifest{
			ManifestVersion: pluginapi.ManifestVersion,
			ID:              pid,
			DisplayName:     "Shortcut Wake Probe",
			Version:         "1.0.0",
			API:             pluginapi.V2_15Range,
			Runtime:         pluginapi.RuntimeNativeBin,
			Activation:      pluginapi.ActivationSpec{Mode: pluginapi.ActivationOnDemand},
			Capabilities: []pluginapi.CapabilityGrant{
				{Name: pluginapi.CapGlobalShortcut},
			},
			Callbacks: []pluginapi.HostCallback{
				pluginapi.CallbackShortcutTriggered,
			},
		},
		RunStream: func(ctx context.Context, in io.Reader, out io.Writer) error {
			srv := pluginsdk.New(pluginapi.Identity{ID: pid, Version: "1.0.0", API: pluginapi.V2_15Range})
			_ = srv.OnShortcut(func(_ context.Context, ev pluginapi.ShortcutTriggeredEvent, _ *pluginsdk.Host) error {
				select {
				case received <- ev:
				default:
				}
				return nil
			})
			return srv.RunStream(ctx, in, out)
		},
	}); err != nil {
		t.Fatalf("RegisterTestInProcessPlugin: %v", err)
	}
	if err := rt.RefreshAndSync(context.Background()); err != nil {
		t.Fatalf("RefreshAndSync: %v", err)
	}
	if _, running := rt.InstanceGeneration(pid); running {
		t.Fatal("onDemand plugin must not be running before shortcut trigger")
	}

	rt.SetShortcutGestureIssuer(func(pluginID, actionID string) string {
		gen, ok := rt.InstanceGeneration(pluginID)
		if !ok || gen == "" {
			return ""
		}
		return "tok:" + gen + ":" + actionID
	})

	rt.SendShortcutTriggered(pid, pluginapi.ShortcutTriggeredEvent{
		ID:          "capture",
		Accelerator: "Alt+A",
	})

	select {
	case ev := <-received:
		if ev.ID != "capture" || ev.Accelerator != "Alt+A" {
			t.Fatalf("unexpected shortcut event: %+v", ev)
		}
		gen, ok := rt.InstanceGeneration(pid)
		if !ok || ev.GestureToken != "tok:"+gen+":shortcut:capture" {
			t.Fatalf("expected gesture token bound to woken instance %q, got %q", gen, ev.GestureToken)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for sleeping plugin to wake on shortcut trigger")
	}
}

func TestSlotCachePreservesDisabledComposerItem(t *testing.T) {
	dataDir := t.TempDir()
	cache := newSlotDocCache(dataDir, time.Now)
	disabledDoc := uischema.Document{
		SchemaVersion: uischema.SchemaVersion,
		Slot:          uischema.SlotComposerItem,
		ID:            "capture",
		Icon:          "camera",
		Disabled:      true,
	}
	raw, err := json.Marshal(disabledDoc)
	if err != nil || len(raw) == 0 {
		t.Fatalf("marshal disabled doc: %v", err)
	}
	cache.record([]pluginhost.PublishedDocument{
		{PluginID: "com.plumeai.screenshot", Document: disabledDoc},
	}, func(string) string { return "g1" }, pluginapi.LocaleZhHans)

	rt := &Runtime{slotCache: newSlotDocCache(dataDir, time.Now)}
	got, _, ok := rt.CachedComposerItem("com.plumeai.screenshot", "capture", "g1")
	if !ok || !got.Disabled {
		t.Fatalf("expected cached Disabled=true composer_item, got doc=%+v ok=%v", got, ok)
	}
}
