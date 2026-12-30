package actions

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"

	"plume/internal/app/shell/pluginui"
	"plume/internal/app/shell/pluginui/htmlhost"
	"plume/internal/ui/engines/pluginsurface"
)

// TestHostActionOpenModalForwardsPayloadSessionIDNotTarget 验证 openModal 仅透传 payload.sessionId，
// 不会被必填的 target 槽位名（如 hooks-runs-modal）污染。
func TestHostActionOpenModalForwardsPayloadSessionIDNotTarget(t *testing.T) {
	dataDir := t.TempDir()
	app, rt, _ := newTestAppWithSerialUI(t, dataDir)
	mgr := htmlhost.NewManager(htmlhost.ManagerConfig{})
	t.Cleanup(mgr.Close)

	extUI := pluginui.NewExternalUIAdapter(pluginui.ExternalUIAdapterConfig{
		Manager:  mgr,
		Surfaces: pluginsurface.NewState(nil),
		CatalogFn: func() []pluginui.ExternalSlotEntry {
			return []pluginui.ExternalSlotEntry{
				{
					PluginID:     "com.plumeai.hooks",
					Origin:       "local",
					DisplayName:  "Hooks",
					Generation:   "g1",
					EnabledOrder: 1,
					Slot: pluginapi.UISlotDecl{
						Kind:         pluginapi.UISlotModal,
						ID:           "hooks-runs-modal",
						Presentation: pluginapi.PresentationTSX,
						Entry:        "ui/HookRunsModal.tsx",
						Title:        "Hook Runs",
					},
				},
			}
		},
	})
	extUI.BindNativeSlots(pluginui.NativeSlotsHooks{
		ReduceMotion: func() bool { return true },
	})
	t.Cleanup(extUI.CloseTSXHost)

	h := New(Deps{
		App:   app,
		RT:    rt,
		ExtUI: func() *pluginui.ExternalUIAdapter { return extUI },
	})
	defer h.Close()

	// 1. 目标为模态槽位名 + 载荷带真实分屏 sessionId，必须传真实 sessionId 而非 target。
	raw, err := h.Handle(context.Background(), "com.plumeai.hooks", uischema.HostAction{
		Kind:         uischema.HostActionOpenModal,
		Target:       "hooks-runs-modal",
		Payload:      map[string]any{"sessionId": "sess-split-1"},
		GestureToken: "tok-open-1",
	})
	if err != nil {
		t.Fatalf("Handle(openModal): %v", err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil || out["modal"] != "hooks-runs-modal" {
		t.Fatalf("unexpected openModal response: %s (%v)", string(raw), err)
	}
	pid, slotID, gotSID, ok := extUI.ActiveNativeModalTarget()
	if !ok {
		t.Fatal("expected active native modal target after openModal")
	}
	if pid != "com.plumeai.hooks" || slotID != "hooks-runs-modal" {
		t.Fatalf("target = (%q, %q), want (com.plumeai.hooks, hooks-runs-modal)", pid, slotID)
	}
	if gotSID != "sess-split-1" {
		t.Fatalf("SessionID = %q, want sess-split-1 (must not be polluted by target)", gotSID)
	}

	// 2. 未携带 payload.sessionId 时，SessionID 必须为空串而非 target 槽位名。
	if _, err := h.Handle(context.Background(), "com.plumeai.hooks", uischema.HostAction{
		Kind:         uischema.HostActionOpenModal,
		Target:       "hooks-runs-modal",
		GestureToken: "tok-open-2",
	}); err != nil {
		t.Fatalf("Handle(openModal without sessionId): %v", err)
	}
	_, _, gotSID2, ok2 := extUI.ActiveNativeModalTarget()
	if !ok2 || gotSID2 != "" {
		t.Fatalf("expected empty SessionID when payload omits sessionId, got ok=%v sid=%q", ok2, gotSID2)
	}
}
