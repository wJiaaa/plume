package uischema

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestDecodeFourGoldenSurfaces(t *testing.T) {
	// 规格第 4 节原文设置文档金样。
	specSettings := `{"schemaVersion":1,"kind":"settings","id":"display","title":"显示","fields":[{"kind":"toggle","id":"compact","label":"紧凑模式","value":false}],"actions":[{"id":"save","label":"保存","style":"primary"}]}`
	doc, err := Decode([]byte(specSettings))
	if err != nil {
		t.Fatalf("spec settings golden failed: %v", err)
	}
	if doc.Kind != KindSettings || len(doc.Fields) != 1 || doc.Fields[0].Value != false {
		t.Fatalf("unexpected settings doc: %+v", doc)
	}

	card := `{
		"schemaVersion":1,"kind":"card","id":"summary","title":"摘要",
		"body":[{"kind":"text","text":"已完成检查"},{"kind":"badge","text":"正常"}],
		"actions":[{"id":"refresh","label":"刷新"}]
	}`
	cdoc, err := Decode([]byte(card))
	if err != nil {
		t.Fatalf("card golden failed: %v", err)
	}
	if cdoc.Body[1].EffectiveTone() != ToneNeutral || cdoc.Actions[0].EffectiveStyle() != StyleSecondary {
		t.Fatalf("default tone/style not applied: %+v", cdoc)
	}

	panel := `{
		"schemaVersion":1,"kind":"panel","id":"inspector","title":"检查器",
		"body":[{"kind":"badge","text":"警告","tone":"warning"},{"kind":"text","text":"细节文本"}]
	}`
	if _, err := Decode([]byte(panel)); err != nil {
		t.Fatalf("panel golden failed: %v", err)
	}

	form := `{
		"schemaVersion":1,"kind":"form","id":"filter","title":"过滤条件",
		"fields":[
			{"kind":"text","id":"query","label":"关键词","required":true,"value":"plume"},
			{"kind":"toggle","id":"case_sensitive","label":"区分大小写","value":false},
			{"kind":"select","id":"scope","label":"范围","value":"all","options":[{"id":"all","label":"全部"},{"id":"open","label":"仅打开"}]}
		],
		"actions":[{"id":"apply","label":"应用","style":"primary"},{"id":"reset","label":"重置"}]
	}`
	if _, err := Decode([]byte(form)); err != nil {
		t.Fatalf("form golden failed: %v", err)
	}
}

func TestDecodeRejectsInvalidDocuments(t *testing.T) {
	cases := []struct {
		name string
		raw  string
	}{
		{"empty", ""},
		{"too_large", `{"schemaVersion":1,"kind":"card","id":"a","title":"t","body":[{"kind":"text","text":"` + strings.Repeat("x", MaxDocumentBytes) + `"}]}`},
		{"invalid_utf8", "{\"schemaVersion\":1,\"kind\":\"card\",\"id\":\"a\",\"title\":\"\xff\",\"body\":[{\"kind\":\"text\",\"text\":\"x\"}]}"},
		{"duplicate_key", `{"schemaVersion":1,"schemaVersion":1,"kind":"card","id":"a","title":"t","body":[{"kind":"text","text":"x"}]}`},
		{"trailing_value", `{"schemaVersion":1,"kind":"card","id":"a","title":"t","body":[{"kind":"text","text":"x"}]}{}`},
		{"unknown_field", `{"schemaVersion":1,"kind":"card","id":"a","title":"t","extra":1,"body":[{"kind":"text","text":"x"}]}`},
		{"null_field", `{"schemaVersion":1,"kind":"card","id":"a","title":"t","actions":null,"body":[{"kind":"text","text":"x"}]}`},
		{"card_with_fields", `{"schemaVersion":1,"kind":"card","id":"a","title":"t","body":[{"kind":"text","text":"x"}],"fields":[]}`},
		{"card_without_body", `{"schemaVersion":1,"kind":"card","id":"a","title":"t"}`},
		{"form_with_body", `{"schemaVersion":1,"kind":"form","id":"a","title":"t","body":[],"fields":[{"kind":"toggle","id":"f","label":"F","value":false}],"actions":[{"id":"ok","label":"OK"}]}`},
		{"form_without_actions", `{"schemaVersion":1,"kind":"form","id":"a","title":"t","fields":[{"kind":"toggle","id":"f","label":"F","value":false}]}`},
		{"text_block_with_tone", `{"schemaVersion":1,"kind":"card","id":"a","title":"t","body":[{"kind":"text","text":"x","tone":"info"}]}`},
		{"badge_text_too_long", `{"schemaVersion":1,"kind":"card","id":"a","title":"t","body":[{"kind":"badge","text":"` + strings.Repeat("a", MaxLabelRunes+1) + `"}]}`},
		{"duplicate_field_id", `{"schemaVersion":1,"kind":"form","id":"a","title":"t","fields":[{"kind":"toggle","id":"dup","label":"A","value":true},{"kind":"toggle","id":"dup","label":"B","value":false}],"actions":[{"id":"ok","label":"OK"}]}`},
		{"duplicate_action_id", `{"schemaVersion":1,"kind":"card","id":"a","title":"t","body":[{"kind":"text","text":"x"}],"actions":[{"id":"go","label":"A"},{"id":"go","label":"B"}]}`},
		{"duplicate_option_id", `{"schemaVersion":1,"kind":"form","id":"a","title":"t","fields":[{"kind":"select","id":"s","label":"S","value":"x","options":[{"id":"x","label":"X"},{"id":"x","label":"X2"}]}],"actions":[{"id":"ok","label":"OK"}]}`},
		{"select_value_not_in_options", `{"schemaVersion":1,"kind":"form","id":"a","title":"t","fields":[{"kind":"select","id":"s","label":"S","value":"z","options":[{"id":"x","label":"X"}]}],"actions":[{"id":"ok","label":"OK"}]}`},
		{"two_primary_actions", `{"schemaVersion":1,"kind":"card","id":"a","title":"t","body":[{"kind":"text","text":"x"}],"actions":[{"id":"a","label":"A","style":"primary"},{"id":"b","label":"B","style":"primary"}]}`},
		{"text_field_with_options", `{"schemaVersion":1,"kind":"form","id":"a","title":"t","fields":[{"kind":"text","id":"q","label":"Q","value":"v","options":[]}],"actions":[{"id":"ok","label":"OK"}]}`},
		{"toggle_with_string_value", `{"schemaVersion":1,"kind":"form","id":"a","title":"t","fields":[{"kind":"toggle","id":"q","label":"Q","value":"false"}],"actions":[{"id":"ok","label":"OK"}]}`},
		{"deep_nesting", strings.Repeat(`{"a":`, 18) + `1` + strings.Repeat(`}`, 18)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := Decode([]byte(tc.raw)); err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
		})
	}
}

func TestValidateAction(t *testing.T) {
	formDoc := Document{
		SchemaVersion: 1,
		Kind:          KindForm,
		ID:            "cfg",
		Title:         "配置",
		Fields: []Field{
			{Kind: FieldText, ID: "name", Label: "名称", Required: true, Value: "init"},
			{Kind: FieldToggle, ID: "enabled", Label: "启用", Required: true, Value: false},
			{Kind: FieldSelect, ID: "mode", Label: "模式", Value: "fast", Options: []Option{
				{ID: "fast", Label: "快"},
				{ID: "safe", Label: "稳"},
			}},
		},
		Actions: []Action{{ID: "submit", Label: "提交", Style: StylePrimary}},
	}

	// 合法提交：false 是有效开关值。
	okEvent := ActionEvent{
		DocumentID: "cfg",
		Revision:   1,
		ActionID:   "submit",
		Values: map[string]json.RawMessage{
			"name":    json.RawMessage(`"plume"`),
			"enabled": json.RawMessage(`false`),
			"mode":    json.RawMessage(`"safe"`),
		},
	}
	if err := ValidateAction(formDoc, okEvent); err != nil {
		t.Fatalf("expected valid action event, got %v", err)
	}

	// 反例集合。
	badEvents := []struct {
		name string
		ev   ActionEvent
	}{
		{"wrong_doc_id", ActionEvent{DocumentID: "other", Revision: 1, ActionID: "submit", Values: okEvent.Values}},
		{"zero_revision", ActionEvent{DocumentID: "cfg", Revision: 0, ActionID: "submit", Values: okEvent.Values}},
		{"unknown_action", ActionEvent{DocumentID: "cfg", Revision: 1, ActionID: "hack", Values: okEvent.Values}},
		{"missing_field", ActionEvent{DocumentID: "cfg", Revision: 1, ActionID: "submit", Values: map[string]json.RawMessage{
			"name": json.RawMessage(`"ok"`), "enabled": json.RawMessage(`false`),
		}}},
		{"extra_field", ActionEvent{DocumentID: "cfg", Revision: 1, ActionID: "submit", Values: map[string]json.RawMessage{
			"name": json.RawMessage(`"ok"`), "enabled": json.RawMessage(`false`), "mode": json.RawMessage(`"fast"`), "extra": json.RawMessage(`"x"`),
		}}},
		{"blank_required_text", ActionEvent{DocumentID: "cfg", Revision: 1, ActionID: "submit", Values: map[string]json.RawMessage{
			"name": json.RawMessage(`"   \t\n  "`), "enabled": json.RawMessage(`false`), "mode": json.RawMessage(`"fast"`),
		}}},
		{"wrong_toggle_type", ActionEvent{DocumentID: "cfg", Revision: 1, ActionID: "submit", Values: map[string]json.RawMessage{
			"name": json.RawMessage(`"ok"`), "enabled": json.RawMessage(`"false"`), "mode": json.RawMessage(`"fast"`),
		}}},
		{"unknown_select_option", ActionEvent{DocumentID: "cfg", Revision: 1, ActionID: "submit", Values: map[string]json.RawMessage{
			"name": json.RawMessage(`"ok"`), "enabled": json.RawMessage(`false`), "mode": json.RawMessage(`"unknown"`),
		}}},
	}
	for _, tc := range badEvents {
		t.Run(tc.name, func(t *testing.T) {
			if err := ValidateAction(formDoc, tc.ev); err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
		})
	}

	// card 提交要求 values 为空。
	cardDoc := Document{
		SchemaVersion: 1, Kind: KindCard, ID: "c1", Title: "卡片",
		Body:    []Block{{Kind: BlockText, Text: "hi"}},
		Actions: []Action{{ID: "ok", Label: "OK"}},
	}
	if err := ValidateAction(cardDoc, ActionEvent{DocumentID: "c1", Revision: 2, ActionID: "ok", Values: map[string]json.RawMessage{}}); err != nil {
		t.Fatalf("card empty values should pass: %v", err)
	}
	if err := ValidateAction(cardDoc, ActionEvent{DocumentID: "c1", Revision: 2, ActionID: "ok", Values: map[string]json.RawMessage{"a": json.RawMessage(`"b"`)}}); err == nil {
		t.Fatal("card non-empty values must fail")
	}
}
