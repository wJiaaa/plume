package uischema

import (
	"encoding/json"
	"testing"
)

func TestV22SubmitOnChangeAndIconOnlyComposerItem(t *testing.T) {
	iconDoc := Document{
		SchemaVersion: SchemaVersion,
		Slot:          SlotComposerItem,
		ID:            "capture",
		Icon:          "camera",
		Tooltip:       "Screenshot (Option+A)",
	}
	rawIcon, err := json.Marshal(iconDoc)
	if err != nil {
		t.Fatalf("marshal icon doc: %v", err)
	}
	decodedIcon, err := DecodeDocument(rawIcon)
	if err != nil {
		t.Fatalf("DecodeDocument icon-only composer_item failed: %v", err)
	}
	if err := ValidateAction(decodedIcon, ActionEvent{
		DocumentID:   "capture",
		Slot:         SlotComposerItem,
		Revision:     1,
		ActionID:     "capture",
		Values:       map[string]json.RawMessage{},
		GestureToken: "g-1",
	}); err != nil {
		t.Fatalf("ValidateAction icon-only composer_item failed: %v", err)
	}

	settingsDoc := Document{
		SchemaVersion: SchemaVersion,
		Slot:          SlotNativeSettings,
		ID:            "settings",
		Title:         "Screenshot",
		Nodes: []Node{
			{
				Kind:           NodeToggle,
				ID:             "enabled",
				Label:          "Enable global shortcut",
				Value:          true,
				SubmitOnChange: true,
			},
			{
				Kind:           NodeInput,
				ID:             "prefix",
				Label:          "File prefix",
				Value:          "shot",
				SubmitOnChange: true,
			},
			{
				Kind:  NodeButton,
				ID:    "reset",
				Label: "Reset",
				Style: StyleSecondary,
			},
		},
	}
	rawSettings, err := json.Marshal(settingsDoc)
	if err != nil {
		t.Fatalf("marshal settings doc: %v", err)
	}
	decodedSettings, err := DecodeDocument(rawSettings)
	if err != nil {
		t.Fatalf("DecodeDocument settings failed: %v", err)
	}

	// SubmitOnChange 控件自身可作为 actionId 提交，同时附带全部表单控件最新值。
	if err := ValidateAction(decodedSettings, ActionEvent{
		DocumentID: "settings",
		Slot:       SlotNativeSettings,
		Revision:   2,
		ActionID:   "enabled",
		Values: map[string]json.RawMessage{
			"enabled": json.RawMessage(`false`),
			"prefix":  json.RawMessage(`"cap"`),
		},
	}); err != nil {
		t.Fatalf("ValidateAction toggle submitOnChange failed: %v", err)
	}

	// HostAction 载荷允许直接携带 []string（如 attachMediaRefs）。
	act := HostAction{
		Kind:         HostActionDraftInSession,
		GestureToken: "cap:1",
		Payload: map[string]any{
			"append":          true,
			"attachMediaRefs": []string{"media://_screencap/shot.png"},
			"focusWindow":     true,
		},
	}
	if err := act.Validate(); err != nil {
		t.Fatalf("HostAction with []string payload failed: %v", err)
	}
}
