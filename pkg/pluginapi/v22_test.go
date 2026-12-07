package pluginapi

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestV22CapabilitiesSettingsNavGroupAndShortcutScope(t *testing.T) {
	for _, cap := range []Capability{
		CapGlobalShortcut, CapScreenCapture, CapScreenPin, CapClipboardWrite, CapFilesExport,
	} {
		if !ValidCapability(cap) {
			t.Fatalf("expected v2.2 capability %q to be valid", cap)
		}
	}

	raw := `{
		"manifestVersion": 2,
		"id": "com.example.capture",
		"version": "0.1.0",
		"displayName": "Capture",
		"api": {"major": 2, "minMinor": 2, "maxMinor": 2},
		"runtime": "native-bin",
		"artifacts": {
			"darwin-arm64": {"path": "bin/darwin-arm64/plugin", "sha256": "` + strings.Repeat("a", 64) + `"}
		},
		"activation": {"mode": "onStartup", "reason": "global hotkey"},
		"capabilities": [
			{"name": "global.shortcut"},
			{"name": "screen.capture"},
			{"name": "screen.pin"},
			{"name": "clipboard.write"},
			{"name": "files.export"}
		],
		"uiSlots": [
			{"kind": "native_settings", "id": "settings", "title": "Capture", "icon": "camera", "settingsNavGroup": "agent", "order": 70},
			{"kind": "composer_item", "id": "trigger", "icon": "camera"}
		]
	}`
	m, err := ParseManifest([]byte(raw))
	if err != nil {
		t.Fatalf("ParseManifest v2.2 failed: %v", err)
	}
	if m.UISlots[0].SettingsNavGroup != SettingsNavAgent {
		t.Fatalf("unexpected settingsNavGroup: %q", m.UISlots[0].SettingsNavGroup)
	}

	badSlot := strings.Replace(raw, `"kind": "native_settings"`, `"kind": "composer_chip"`, 1)
	if _, err := ParseManifest([]byte(badSlot)); err == nil {
		t.Fatal("expected settingsNavGroup on non-settings slot to fail")
	}

	badGroup := strings.Replace(raw, `"settingsNavGroup": "agent"`, `"settingsNavGroup": "unknown"`, 1)
	if _, err := ParseManifest([]byte(badGroup)); err == nil {
		t.Fatal("expected invalid settingsNavGroup to fail")
	}

	syncRaw, err := json.Marshal(StateSyncBody{
		Scope: StateScopeShortcut,
		Data:  json.RawMessage(`{"id":"capture","accelerator":"Alt+A","gestureToken":"tok-1"}`),
	})
	if err != nil {
		t.Fatalf("marshal state.sync: %v", err)
	}
	body, err := DecodeStateSyncBody(syncRaw)
	if err != nil || body.Scope != StateScopeShortcut {
		t.Fatalf("DecodeStateSyncBody shortcut failed: body=%+v err=%v", body, err)
	}
}
