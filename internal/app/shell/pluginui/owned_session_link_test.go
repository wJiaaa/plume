// owned_session_link_test.go 验证 HandlesOwnedSessionLinks 通用独立会话深链索引、
// 挂载前 InitialContext.focusSessionId 透传与已挂载态 host.focus_session 实时事件分发。
package pluginui

import (
	"encoding/json"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/ui/engines/pluginsurface"
	"plume/internal/ui/tokens/theme"
)

func TestOwnedSessionLinkPageLookupAndGenericFocusDelivery(t *testing.T) {
	mgr, _, _ := newTestHarness(t)
	var receivedInitial string
	var receivedTopics []string
	var receivedFocusEvents []string

	const (
		nativePluginID = "plume.orchestrator"
		nativeSlotID   = "board"
		extPluginID    = "com.acme.agent-hub"
		extSlotID      = "hub-page"
		plainPluginID  = "com.acme.plain"
	)

	if err := mgr.RegisterNativeView(NativeViewKey{
		PluginID: nativePluginID,
		Slot:     pluginapi.UISlotPage,
		SlotID:   nativeSlotID,
	}, func(v pluginsurface.View) {
		var initPayload struct {
			FocusSessionID string `json:"focusSessionId"`
		}
		if len(v.InitialContext) > 0 {
			_ = json.Unmarshal(v.InitialContext, &initPayload)
		}
		receivedInitial = initPayload.FocusSessionID
		unsub := v.Subscribe(func(topic string, payload json.RawMessage) {
			receivedTopics = append(receivedTopics, topic)
			var ev struct {
				FocusSessionID string `json:"focusSessionId"`
			}
			if json.Unmarshal(payload, &ev) == nil && ev.FocusSessionID != "" {
				receivedFocusEvents = append(receivedFocusEvents, ev.FocusSessionID)
			}
		})
		ui.OnCleanup(unsub)
		ui.Text("orchestrator-page")
	}); err != nil {
		t.Fatalf("RegisterNativeView: %v", err)
	}

	catalog := []ExternalSlotEntry{
		{
			PluginID: nativePluginID, Origin: "builtin", DisplayName: "Orchestrator", Generation: "g1",
			Slot: pluginapi.UISlotDecl{Kind: pluginapi.UISlotPage, ID: nativeSlotID, Title: "Board", HandlesOwnedSessionLinks: true},
		},
		{
			PluginID: extPluginID, Origin: "marketplace", DisplayName: "Agent Hub", Generation: "g1",
			Slot: pluginapi.UISlotDecl{
				Kind: pluginapi.UISlotPage, ID: extSlotID, Title: "Hub",
				Presentation: pluginapi.PresentationTSX, Entry: "ui/Hub.tsx",
				HandlesOwnedSessionLinks: true,
			},
		},
		{
			PluginID: plainPluginID, Origin: "marketplace", DisplayName: "Plain", Generation: "g1",
			Slot: pluginapi.UISlotDecl{Kind: pluginapi.UISlotPage, ID: "plain-page", Title: "Plain"},
		},
	}

	adapter := NewExternalUIAdapter(ExternalUIAdapterConfig{
		Manager:   mgr,
		CatalogFn: func() []ExternalSlotEntry { return catalog },
	})

	// 1. 通用目录查找：仅声明 handlesOwnedSessionLinks 的插件返回目标页，未声明者返回 false。
	nativePageID, ok := adapter.OwnedSessionLinkPage(nativePluginID)
	if !ok || nativePageID != "ext:plume.orchestrator:board" || !adapter.HandlesOwnedSessionLinks(nativePluginID) {
		t.Fatalf("OwnedSessionLinkPage(native) = (%q, %v)", nativePageID, ok)
	}
	extPageID, ok := adapter.OwnedSessionLinkPage(extPluginID)
	if !ok || extPageID != "ext:com.acme.agent-hub:hub-page" || !adapter.HandlesOwnedSessionLinks(extPluginID) {
		t.Fatalf("OwnedSessionLinkPage(ext) = (%q, %v)", extPageID, ok)
	}
	if _, ok := adapter.OwnedSessionLinkPage(plainPluginID); ok || adapter.HandlesOwnedSessionLinks(plainPluginID) {
		t.Fatal("plain page without handlesOwnedSessionLinks must not claim owned session links")
	}

	// 2. 页面未挂载前发起聚焦，首次 BuildRailPage 消费 focusSessionId 并通过 InitialContext 透传。
	if !adapter.FocusRailPageSession(nativePageID, "sess-cold-1") {
		t.Fatal("FocusRailPageSession before mount should queue pending focus")
	}

	tt := ui.NewTester(func() {
		p := theme.Compute(false, theme.AccentBlue, 0.5)
		p.Reduced = true
		theme.Bind(theme.StaticReader(p))
		adapter.BuildRailPage(nativePageID, 640, 480)
	}, 640, 480)
	defer tt.Close()
	tt.Frame()

	if receivedInitial != "sess-cold-1" {
		t.Fatalf("initial focusSessionId = %q, want sess-cold-1", receivedInitial)
	}

	// 3. 页面已挂载态再次聚焦：实时经 host.focus_session 投递给已订阅页面，不残留待消费焦点。
	if !adapter.FocusRailPageSession(nativePageID, "sess-live-2") {
		t.Fatal("FocusRailPageSession while mounted should dispatch live event")
	}
	tt.Frame()
	if len(receivedTopics) != 1 || receivedTopics[0] != "host.focus_session" || len(receivedFocusEvents) != 1 || receivedFocusEvents[0] != "sess-live-2" {
		t.Fatalf("expected live host.focus_session event for sess-live-2, topics=%v focus=%v", receivedTopics, receivedFocusEvents)
	}

	// 4. 外置插件未挂载时排队聚焦，CleanupPlugin 后必须清空待聚焦状态且不残留泄漏。
	if !adapter.FocusRailPageSession(extPageID, "sess-ext-3") {
		t.Fatal("FocusRailPageSession(ext) failed")
	}
	adapter.CleanupPlugin(extPluginID, UnmountAllMountSeq)
	if got := adapter.consumePendingPageFocus(extPageID); got != "" {
		t.Fatalf("CleanupPlugin must clear pending page focus, got %q", got)
	}
}
