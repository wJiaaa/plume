package uischema

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestLightSlotSizeBudgetAndRetiredSlotsRejected(t *testing.T) {
	buildPaddedDoc := func(slot SlotKind, targetLen int) []byte {
		base := Document{
			SchemaVersion: SchemaVersion,
			Slot:          slot,
			ID:            "size-test",
			Title:         "T",
		}
		for {
			raw, err := json.Marshal(base)
			if err != nil {
				t.Fatal(err)
			}
			rem := targetLen - len(raw)
			if rem <= 0 {
				return raw
			}
			if rem < 40 {
				last := &base.Nodes[len(base.Nodes)-1]
				last.Text += strings.Repeat("a", rem)
				raw2, err := json.Marshal(base)
				if err != nil {
					t.Fatal(err)
				}
				return raw2
			}
			chunk := 1800
			if rem-30 < chunk {
				chunk = rem - 30
			}
			base.Nodes = append(base.Nodes, Node{Kind: NodeText, Text: strings.Repeat("x", chunk)})
		}
	}

	// 64 KiB 精确边界放行，64 KiB + 1 拒载。
	exact64 := buildPaddedDoc(SlotSidebarFooter, MaxDocumentBytes)
	if len(exact64) != MaxDocumentBytes {
		t.Fatalf("helper produced len=%d, want %d", len(exact64), MaxDocumentBytes)
	}
	if _, err := DecodeDocument(exact64); err != nil {
		t.Fatalf("exact 64 KiB sidebar_footer_item should pass, got %v", err)
	}
	over64 := buildPaddedDoc(SlotSidebarFooter, MaxDocumentBytes+1)
	if len(over64) != MaxDocumentBytes+1 {
		t.Fatalf("helper produced len=%d, want %d", len(over64), MaxDocumentBytes+1)
	}
	if _, err := DecodeDocument(over64); err == nil {
		t.Fatal("64 KiB + 1 sidebar_footer_item must be rejected")
	}

	// 声明式文档禁止投递大表面槽位、modal、page_sidebar 与 page_header。
	for _, disallowed := range []SlotKind{SlotPage, SlotPanel, SlotSettings, SlotToolCard, SlotModal, SlotPageSidebar, SlotPageHeader} {
		raw, err := json.Marshal(Document{
			SchemaVersion: SchemaVersion,
			Slot:          disallowed,
			ID:            "not-light",
			Title:         "Disallowed",
			Nodes:         []Node{{Kind: NodeText, Text: "x"}},
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := DecodeDocument(raw); err == nil {
			t.Fatalf("DecodeDocument must reject non-light slot %q", disallowed)
		}
	}

	// 退役节点与退役容器字段一律拒载。
	retiredPayloads := []string{
		`{"schemaVersion":2,"slot":"native_settings","id":"r1","title":"T","nodes":[{"kind":"heading","text":"H"}]}`,
		`{"schemaVersion":2,"slot":"native_settings","id":"r2","title":"T","nodes":[{"kind":"table","table":{"columns":[{"id":"c1","title":"C"}],"rows":[]}}]}`,
		`{"schemaVersion":2,"slot":"native_settings","id":"r3","title":"T","nodes":[{"kind":"number","id":"n1","label":"N","value":1,"number":{"min":0,"max":10}}]}`,
		`{"schemaVersion":2,"slot":"native_settings","id":"r4","title":"T","nodes":[{"kind":"shortcut","id":"s1","label":"S","value":"Alt+A"}]}`,
		`{"schemaVersion":2,"slot":"native_settings","id":"r5","title":"T","nodes":[{"kind":"image","image":{"imageRef":"bg_1"}}]}`,
		`{"schemaVersion":2,"slot":"native_settings","id":"r6","title":"T","nodes":[{"kind":"file_drop","fileDrop":{"id":"fd","accept":"image","uploadLabel":"Up","actionId":"act"}}]}`,
		`{"schemaVersion":2,"slot":"sidebar_footer_item","id":"r7","title":"T","focusKey":"k1","nodes":[{"kind":"text","text":"x"}]}`,
		`{"schemaVersion":2,"slot":"sidebar_footer_item","id":"r8","title":"T","nodes":[{"kind":"card_grid","cardGrid":{"layout":"card","items":[]}}]}`,
	}
	for i, raw := range retiredPayloads {
		if _, err := DecodeDocument([]byte(raw)); err == nil {
			t.Fatalf("retiredPayloads[%d] must be rejected: %s", i, raw)
		}
	}
}

func TestFooterCompactCardGridAndHostActions(t *testing.T) {
	doc := Document{
		SchemaVersion: SchemaVersion,
		Slot:          SlotSidebarFooter,
		ID:            "skin-footer",
		Title:         "Skin Studio",
		Icon:          "palette",
		Footer: &FooterSpec{
			Icon:                        "palette",
			Label:                       "Skin Studio",
			PopoverTitle:                "Appearance",
			PopoverWidth:                300,
			PopoverMaxHeight:            420,
			HeaderActionLabel:           "More",
			HeaderActionID:              "open-studio",
			HeaderActionRequiresGesture: true,
		},
		Nodes: []Node{
			{
				Kind:            NodeSelect,
				ID:              "theme-source",
				Value:           "system",
				Presentation:    "segmented",
				SubmitOnChange:  true,
				RequiresGesture: true,
				Options: []Option{
					{ID: "system", Label: "System"},
					{ID: "light", Label: "Light"},
					{ID: "dark", Label: "Dark"},
				},
			},
			{
				Kind: NodeCardGrid,
				CardGrid: &CardGridSpec{
					Layout:  "compact",
					Columns: 2,
					Gap:     6,
					Items: []CardGridItem{
						{
							ID:              "skin-clawd-dark",
							Title:           "Clawd Dark",
							Selected:        true,
							BadgeIcon:       "layers",
							BadgeTooltip:    "External",
							ActionID:        "apply-clawd-dark",
							RequiresGesture: true,
							Preview: &SwatchPreview{
								Bg:      "#1C1917",
								Sidebar: "#171412",
								Accent:  "#D97757",
							},
						},
					},
				},
			},
		},
	}

	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatalf("marshal failed: %v", err)
	}
	decoded, err := DecodeDocument(raw)
	if err != nil {
		t.Fatalf("DecodeDocument valid footer compact card_grid failed: %v", err)
	}
	cloned := decoded.Clone()
	if cloned.Footer == nil || len(cloned.Nodes) != 2 || cloned.Nodes[1].CardGrid == nil {
		t.Fatalf("unexpected cloned footer doc: %+v", cloned)
	}
	if cloned.Nodes[1].CardGrid.EffectiveLayout() != "compact" {
		t.Fatalf("expected compact layout, got %q", cloned.Nodes[1].CardGrid.EffectiveLayout())
	}

	// 1) 卡片点击动作受手势门控，且携带主文档表单控件当前值。
	if err := ValidateAction(decoded, ActionEvent{
		DocumentID: "skin-footer",
		Slot:       SlotSidebarFooter,
		Revision:   1,
		ActionID:   "apply-clawd-dark",
		Values:     map[string]json.RawMessage{"theme-source": json.RawMessage(`"system"`)},
	}); err == nil {
		t.Fatal("card action with requiresGesture=true must require gestureToken")
	}
	if err := ValidateAction(decoded, ActionEvent{
		DocumentID:   "skin-footer",
		Slot:         SlotSidebarFooter,
		Revision:     1,
		ActionID:     "apply-clawd-dark",
		GestureToken: "gt:valid-1",
		Values:       map[string]json.RawMessage{"theme-source": json.RawMessage(`"system"`)},
	}); err != nil {
		t.Fatalf("valid card action failed: %v", err)
	}

	// 2) Footer 标题栏动作同样受手势门控。
	if err := ValidateAction(decoded, ActionEvent{
		DocumentID:   "skin-footer",
		Slot:         SlotSidebarFooter,
		Revision:     1,
		ActionID:     "open-studio",
		GestureToken: "gt:valid-2",
		Values:       map[string]json.RawMessage{"theme-source": json.RawMessage(`"system"`)},
	}); err != nil {
		t.Fatalf("valid footer header action failed: %v", err)
	}

	// 3) HostAction openModal (requires gesture) & closeModal (no gesture required) 仍服务 TSX 弹窗。
	if err := (HostAction{Kind: HostActionOpenModal, Target: "skin-modal"}).Validate(); err == nil {
		t.Fatal("openModal without gestureToken must fail")
	}
	if err := (HostAction{Kind: HostActionOpenModal, Target: "skin-modal", GestureToken: "gt:1"}).Validate(); err != nil {
		t.Fatalf("valid openModal failed: %v", err)
	}
	if err := (HostAction{Kind: HostActionCloseModal}).Validate(); err != nil {
		t.Fatalf("closeModal without gestureToken should pass: %v", err)
	}
}

func TestCardGridGlobalUniqueIDsAndSelectPresentation(t *testing.T) {
	// 重复 ID（卡片动作与普通按钮撞车）必须被全局去重拦下。
	dupDoc := Document{
		SchemaVersion: SchemaVersion,
		Slot:          SlotSidebarFooter,
		ID:            "dup-test",
		Title:         "Dup",
		Nodes: []Node{
			{Kind: NodeButton, ID: "same-id", Label: "Btn"},
			{
				Kind: NodeCardGrid,
				CardGrid: &CardGridSpec{
					Items: []CardGridItem{
						{ID: "card-1", Title: "Card", ActionID: "same-id"},
					},
				},
			},
		},
	}
	if err := dupDoc.Validate(); err == nil {
		t.Fatal("duplicate id between button and card action must be rejected")
	}

	// segmented 仅允许 2..5 项。
	badSeg := Document{
		SchemaVersion: SchemaVersion,
		Slot:          SlotSidebarFooter,
		ID:            "seg-test",
		Title:         "Seg",
		Nodes: []Node{
			{
				Kind:         NodeSelect,
				ID:           "mode",
				Label:        "Mode",
				Value:        "a",
				Presentation: "segmented",
				Options:      []Option{{ID: "a", Label: "A"}},
			},
		},
	}
	if err := badSeg.Validate(); err == nil {
		t.Fatal("segmented select with 1 option must fail")
	}
}
