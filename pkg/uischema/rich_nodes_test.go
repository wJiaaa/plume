// rich_nodes_test.go 验证声明式大表面配额与 7 类通用原生节点（heading/stat/tabs/table/code_view/diff_view/rich_input）的编解码、深拷贝与动作校验。
package uischema

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestDecodeDocumentLargeSurfaceWithAllRichNodes(t *testing.T) {
	raw := `{
		"schemaVersion": 2,
		"slot": "page",
		"id": "workspace_demo",
		"title": "演示工作台",
		"nodes": [
			{"kind": "heading", "text": "总览", "level": 1, "icon": "layers"},
			{"kind": "row", "gap": 12, "children": [
				{"kind": "stat", "stat": {"label": "变更文件", "value": "12", "delta": "+3", "tone": "info", "mono": true}},
				{"kind": "stat", "stat": {"label": "通过率", "value": "99.4%", "tone": "success", "icon": "check"}}
			]},
			{"kind": "input", "id": "search_box", "label": "过滤", "placeholder": "输入关键字", "bindState": "q"},
			{"kind": "tabs", "tabs": {
				"id": "main_tabs",
				"active": "list",
				"bindState": "tab_state",
				"submitOnChange": true,
				"items": [
					{
						"id": "list",
						"label": "清单",
						"badge": "2",
						"children": [
							{"kind": "table", "table": {
								"filterBy": "q",
								"emptyText": "无匹配项",
								"compact": true,
								"columns": [
									{"id": "name", "title": "名称", "sortable": true},
									{"id": "status", "title": "状态", "align": "center", "width": 100, "mono": true}
								],
								"rows": [
									{"id": "r1", "cells": ["main.go", "ok"], "tone": "success", "actionId": "open_r1"},
									{"id": "r2", "cells": ["diff.go", "warn"], "tone": "warning", "actionId": "open_r2"}
								]
							}}
						]
					},
					{
						"id": "review",
						"label": "代码与差异",
						"children": [
							{"kind": "code_view", "codeView": {"title": "snippet.go", "language": "go", "code": "package main\nfunc main() {}\n", "maxHeight": 240}},
							{"kind": "diff_view", "diffView": {
								"mode": "unified",
								"lineActionId": "add_diff_note",
								"files": [{
									"path": "pkg/demo.go",
									"status": "modified",
									"language": "go",
									"added": 1,
									"removed": 1,
									"patch": "@@ -1,2 +1,2 @@\n-old()\n+new()\n",
									"annotations": [{"side": "new", "line": 1, "text": "确认返回值", "tone": "warning"}]
								}]
							}},
							{"kind": "rich_input", "richInput": {
								"id": "composer_box",
								"label": "输入指令",
								"placeholder": "发送给插件...",
								"maxLines": 6,
								"sendLabel": "发送",
								"stopLabel": "停止",
								"submitActionId": "send_prompt",
								"stopActionId": "stop_prompt"
							}}
						]
					}
				]
			}}
		]
	}`

	doc, err := DecodeDocument([]byte(raw))
	if err != nil {
		t.Fatalf("DecodeDocument large surface failed: %v", err)
	}
	if doc.Slot != SlotPage || !doc.Slot.IsDeclarativeSurface() {
		t.Fatalf("unexpected slot %q", doc.Slot)
	}
	if doc.Nodes[0].EffectiveLevel() != 1 || doc.Nodes[2].BindState != "q" {
		t.Fatalf("unexpected heading/input decoded fields: %+v %+v", doc.Nodes[0], doc.Nodes[2])
	}

	// 验证深拷贝隔离切片与嵌套结构。
	cp := doc.Clone()
	cp.Nodes[3].Tabs.Items[0].Children[0].Table.Rows[0].Cells[0] = "mutated"
	if doc.Nodes[3].Tabs.Items[0].Children[0].Table.Rows[0].Cells[0] != "main.go" {
		t.Fatal("Document.Clone shared Table row cells slice")
	}
	cp.Nodes[3].Tabs.Items[1].Children[1].DiffView.Files[0].Annotations[0].Text = "changed"
	if doc.Nodes[3].Tabs.Items[1].Children[1].DiffView.Files[0].Annotations[0].Text != "确认返回值" {
		t.Fatal("Document.Clone shared DiffView annotations slice")
	}

	// 1. 验证大表面 ActionEvent 解码与各类结构化动作校验。
	tabsEv, err := DecodeActionEvent([]byte(`{"documentId":"workspace_demo","slot":"page","revision":1,"actionId":"main_tabs","values":{"active":"review"}}`))
	if err != nil {
		t.Fatalf("DecodeActionEvent tabs failed: %v", err)
	}
	if err := ValidateAction(doc, tabsEv); err != nil {
		t.Fatalf("ValidateAction tabs failed: %v", err)
	}

	diffEv, err := DecodeActionEvent([]byte(`{"documentId":"workspace_demo","slot":"page","revision":1,"actionId":"add_diff_note","values":{"file":"pkg/demo.go","side":"new","line":"1","comment":"请补充单测"}}`))
	if err != nil {
		t.Fatalf("DecodeActionEvent diff failed: %v", err)
	}
	if err := ValidateAction(doc, diffEv); err != nil {
		t.Fatalf("ValidateAction diff failed: %v", err)
	}

	richEv, err := DecodeActionEvent([]byte(`{"documentId":"workspace_demo","slot":"page","revision":1,"actionId":"send_prompt","values":{"text":"分析变更风险"}}`))
	if err != nil {
		t.Fatalf("DecodeActionEvent rich_input submit failed: %v", err)
	}
	if err := ValidateAction(doc, richEv); err != nil {
		t.Fatalf("ValidateAction rich_input submit failed: %v", err)
	}

	stopEv := ActionEvent{DocumentID: "workspace_demo", Slot: SlotPage, Revision: 1, ActionID: "stop_prompt"}
	if err := ValidateAction(doc, stopEv); err != nil {
		t.Fatalf("ValidateAction rich_input stop failed: %v", err)
	}

	rowEv := ActionEvent{
		DocumentID: "workspace_demo",
		Slot:       SlotPage,
		Revision:   1,
		ActionID:   "open_r1",
		Values:     map[string]json.RawMessage{"search_box": json.RawMessage(`"main"`)},
	}
	if err := ValidateAction(doc, rowEv); err != nil {
		t.Fatalf("ValidateAction table row failed: %v", err)
	}

	// 2. 反例校验：非法页签、非法 diff 侧/行号、空评论、空富文本提交与越界文档尺寸。
	badEvents := []struct {
		name string
		ev   ActionEvent
	}{
		{"unknown_tab", ActionEvent{DocumentID: "workspace_demo", Slot: SlotPage, Revision: 1, ActionID: "main_tabs", Values: map[string]json.RawMessage{"active": json.RawMessage(`"missing"`)}}},
		{"bad_diff_side", ActionEvent{DocumentID: "workspace_demo", Slot: SlotPage, Revision: 1, ActionID: "add_diff_note", Values: map[string]json.RawMessage{
			"file": json.RawMessage(`"a.go"`), "side": json.RawMessage(`"both"`), "line": json.RawMessage(`"1"`), "comment": json.RawMessage(`"x"`),
		}}},
		{"bad_diff_line", ActionEvent{DocumentID: "workspace_demo", Slot: SlotPage, Revision: 1, ActionID: "add_diff_note", Values: map[string]json.RawMessage{
			"file": json.RawMessage(`"a.go"`), "side": json.RawMessage(`"new"`), "line": json.RawMessage(`"0"`), "comment": json.RawMessage(`"x"`),
		}}},
		{"blank_rich_input", ActionEvent{DocumentID: "workspace_demo", Slot: SlotPage, Revision: 1, ActionID: "send_prompt", Values: map[string]json.RawMessage{"text": json.RawMessage(`"   "`)}}},
		{"stop_with_values", ActionEvent{DocumentID: "workspace_demo", Slot: SlotPage, Revision: 1, ActionID: "stop_prompt", Values: map[string]json.RawMessage{"text": json.RawMessage(`"x"`)}}},
	}
	for _, tc := range badEvents {
		t.Run(tc.name, func(t *testing.T) {
			if err := ValidateAction(doc, tc.ev); err == nil {
				t.Fatalf("expected ValidateAction error for %s", tc.name)
			}
		})
	}
}

func TestLargeSurfaceQuotasAndRichNodeRejections(t *testing.T) {
	// 验证声明式大表面（page）放宽至 256 KiB 且原生轻槽位（welcome_line）仍严守 64 KiB。
	if got := MaxDocumentBytesForSlot(SlotPage); got != MaxLargeSurfaceDocumentBytes {
		t.Fatalf("MaxDocumentBytesForSlot(page) = %d, want %d", got, MaxLargeSurfaceDocumentBytes)
	}
	if got := MaxDocumentBytesForSlot(SlotWelcomeLine); got != MaxDocumentBytes {
		t.Fatalf("MaxDocumentBytesForSlot(welcome_line) = %d, want %d", got, MaxDocumentBytes)
	}

	// 150 个 divider 在 page 中合法（<= 512），在 environment_section 中被拒绝（> 128）。
	nodes150 := make([]string, 150)
	for i := range nodes150 {
		nodes150[i] = `{"kind":"divider"}`
	}
	pageDoc := `{"schemaVersion":2,"slot":"page","id":"big_page","nodes":[` + strings.Join(nodes150, ",") + `]}`
	if _, err := DecodeDocument([]byte(pageDoc)); err != nil {
		t.Fatalf("expected 150 nodes valid on page slot, got %v", err)
	}
	lightDoc := `{"schemaVersion":2,"slot":"environment_section","id":"big_light","nodes":[` + strings.Join(nodes150, ",") + `]}`
	if _, err := DecodeDocument([]byte(lightDoc)); err == nil {
		t.Fatal("expected 150 nodes rejected on light slot")
	}

	badDocs := []struct {
		name string
		raw  string
	}{
		{"heading_level_4", `{"schemaVersion":2,"slot":"page","id":"p1","nodes":[{"kind":"heading","text":"H","level":4}]}`},
		{"table_cell_mismatch", `{"schemaVersion":2,"slot":"page","id":"p1","nodes":[{"kind":"table","table":{"columns":[{"id":"c1","title":"A"},{"id":"c2","title":"B"}],"rows":[{"id":"r1","cells":["only_one"]}]}}]}`},
		{"tabs_submit_without_id", `{"schemaVersion":2,"slot":"page","id":"p1","nodes":[{"kind":"tabs","tabs":{"submitOnChange":true,"items":[{"id":"t1","label":"T1","children":[{"kind":"text","text":"hi"}]}]}}]}`},
		{"tabs_invalid_active", `{"schemaVersion":2,"slot":"page","id":"p1","nodes":[{"kind":"tabs","tabs":{"active":"nope","items":[{"id":"t1","label":"T1","children":[{"kind":"text","text":"hi"}]}]}}]}`},
		{"diff_invalid_mode", `{"schemaVersion":2,"slot":"page","id":"p1","nodes":[{"kind":"diff_view","diffView":{"mode":"side","files":[]}}]}`},
		{"rich_input_bad_max_lines", `{"schemaVersion":2,"slot":"page","id":"p1","nodes":[{"kind":"rich_input","richInput":{"id":"ri","submitActionId":"go","maxLines":99}}]}`},
		{"input_invalid_bind_state", `{"schemaVersion":2,"slot":"page","id":"p1","nodes":[{"kind":"input","id":"q","label":"搜索","bindState":"BAD ID"}]}`},
		{"code_view_ctrl_char", "{\"schemaVersion\":2,\"slot\":\"page\",\"id\":\"p1\",\"nodes\":[{\"kind\":\"code_view\",\"codeView\":{\"code\":\"ok\\u0007bad\"}}]}"},
	}
	for _, tc := range badDocs {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := DecodeDocument([]byte(tc.raw)); err == nil {
				t.Fatalf("expected DecodeDocument error for %s", tc.name)
			}
		})
	}
}

func TestDeclarativeInlineControlsNumberDropdownAndPageSubDialog(t *testing.T) {
	minuteOpts := make([]Option, 60)
	for i := range minuteOpts {
		lbl := string([]byte{byte('0' + i/10), byte('0' + i%10)})
		minuteOpts[i] = Option{ID: "m" + lbl, Label: lbl}
	}

	doc := Document{
		SchemaVersion: SchemaVersion,
		Slot:          SlotPage,
		ID:            "scheduled",
		FocusKey:      "card_1",
		Nodes: []Node{
			{
				Kind: NodeCallout,
				Key:  "card_1",
				Tone: ToneNeutral,
				Children: []Node{
					{
						Kind: NodeRow,
						Key:  "hdr_1",
						Gap:  8,
						Children: []Node{
							{Kind: NodeInput, ID: "name_1", Label: "Task name", Value: "Nightly", Icon: "clock", Presentation: "inline", SubmitOnChange: true},
							{Kind: NodeToggle, ID: "en_1", Label: "Enabled", Value: true, Presentation: "switch", SubmitOnChange: true},
							{Kind: NodeButton, ID: "del_1", Label: "Delete", Icon: "trash-2", Presentation: "icon", Style: StyleDanger},
						},
					},
					{
						Kind: NodeRow,
						Key:  "sched_1",
						Gap:  8,
						Children: []Node{
							{Kind: NodeSelect, ID: "min_1", Label: "Minutes", Value: "m55", Presentation: "dropdown", Mono: true, Options: minuteOpts, SubmitOnChange: true},
							{Kind: NodeNumber, ID: "int_1", Label: "Interval", Value: float64(60), Number: &NumberSpec{Min: 1, Max: 1440, Step: 1, Unit: "minutes", Width: 76}, SubmitOnChange: true},
						},
					},
				},
			},
		},
		SubDialog: &SubDialogSpec{
			ID:              "confirm_del",
			Title:           "Delete task?",
			ConfirmLabel:    "Delete",
			CancelLabel:     "Cancel",
			Danger:          true,
			SubmitActionID:  "confirm_delete",
			DismissActionID: "cancel_delete",
			Nodes:           []Node{{Kind: NodeText, Text: "Cannot be undone."}},
		},
	}

	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatalf("marshal failed: %v", err)
	}
	decoded, err := DecodeDocument(raw)
	if err != nil {
		t.Fatalf("DecodeDocument failed: %v", err)
	}
	if decoded.FocusKey != "card_1" || decoded.SubDialog == nil || decoded.SubDialog.ID != "confirm_del" {
		t.Fatalf("decoded metadata mismatch: %+v", decoded)
	}
	cloned := decoded.Clone()
	if cloned.Nodes[0].Children[1].Children[1].Number == nil || cloned.Nodes[0].Children[1].Children[1].Number.Max != 1440 {
		t.Fatalf("cloned number spec mismatch: %+v", cloned.Nodes[0].Children[1].Children[1])
	}

	// 验证 number 控件动作载荷支持 JSON number 并校验上下界。
	ev := ActionEvent{
		DocumentID: "scheduled",
		Slot:       SlotPage,
		Revision:   1,
		ActionID:   "int_1",
		Values: map[string]json.RawMessage{
			"name_1": json.RawMessage(`"Nightly"`),
			"en_1":   json.RawMessage(`true`),
			"min_1":  json.RawMessage(`"m54"`),
			"int_1":  json.RawMessage(`30`),
		},
	}
	evRaw, err := json.Marshal(ev)
	if err != nil {
		t.Fatalf("marshal action event failed: %v", err)
	}
	decEv, err := DecodeActionEvent(evRaw)
	if err != nil {
		t.Fatalf("DecodeActionEvent failed: %v", err)
	}
	if err := ValidateAction(decoded, decEv); err != nil {
		t.Fatalf("ValidateAction valid number event failed: %v", err)
	}

	// 负例：number 越界必须被 ValidateAction 拦截。
	badEv := decEv
	badEv.Values = map[string]json.RawMessage{
		"name_1": json.RawMessage(`"Nightly"`),
		"en_1":   json.RawMessage(`true`),
		"min_1":  json.RawMessage(`"m54"`),
		"int_1":  json.RawMessage(`9999`),
	}
	if err := ValidateAction(decoded, badEv); err == nil {
		t.Fatal("expected out-of-range number action to be rejected")
	}

	// 负例：轻槽位（composer_chip）仍不允许挂载 SubDialog。
	lightWithSub := Document{
		SchemaVersion: SchemaVersion,
		Slot:          SlotComposerChip,
		ID:            "chip_1",
		Title:         "Chip",
		SubDialog:     doc.SubDialog,
	}
	if err := lightWithSub.Validate(); err == nil {
		t.Fatal("expected SubDialog on composer_chip to be rejected")
	}
}
