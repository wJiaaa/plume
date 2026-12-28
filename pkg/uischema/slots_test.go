package uischema

import (
	"fmt"
	"math"
	"testing"
)

func TestSlotKindClassification(t *testing.T) {
	htmlSlots := []SlotKind{
		SlotPage, SlotPanel, SlotSettings, SlotToolCard, SlotRequestCard,
		SlotCodeBlock, SlotDocumentViewer, SlotAgentDelivery, SlotConversationCard,
	}
	for _, s := range htmlSlots {
		if !s.IsHTMLSurface() || s.IsNativeSlot() || !s.Valid() {
			t.Fatalf("HTML slot %q classification broken: html=%v native=%v valid=%v",
				s, s.IsHTMLSurface(), s.IsNativeSlot(), s.Valid())
		}
	}

	nativeSlots := []SlotKind{
		SlotComposerItem, SlotComposerChip, SlotComposerAbove, SlotSessionToolbar,
		SlotTurnFooter, SlotReplyAction, SlotEnvSection, SlotSessionMark,
		SlotWelcomeLine, SlotComposerHint, SlotNativeSettings, SlotGeneralSettings,
		SlotRailMeter, SlotStartPaneItem, SlotSidebarFooter,
	}
	for _, s := range nativeSlots {
		if s.IsHTMLSurface() || !s.IsNativeSlot() || !s.Valid() {
			t.Fatalf("native slot %q classification broken: html=%v native=%v valid=%v",
				s, s.IsHTMLSurface(), s.IsNativeSlot(), s.Valid())
		}
	}

	for _, tsxOnly := range []SlotKind{SlotPageSidebar, SlotModal} {
		if tsxOnly.IsHTMLSurface() || tsxOnly.IsNativeSlot() || !tsxOnly.Valid() {
			t.Fatalf("tsx/native-only slot %q classification broken: html=%v native=%v valid=%v",
				tsxOnly, tsxOnly.IsHTMLSurface(), tsxOnly.IsNativeSlot(), tsxOnly.Valid())
		}
	}

	for _, bad := range []SlotKind{"", "card", "form", "unknown"} {
		if bad.Valid() || bad.IsHTMLSurface() || bad.IsNativeSlot() {
			t.Fatalf("invalid slot %q should not be valid", bad)
		}
	}
}

func TestGeneralSettingsDocumentValidation(t *testing.T) {
	validDoc := Document{
		SchemaVersion: SchemaVersion,
		Slot:          SlotGeneralSettings,
		ID:            "general-settings",
		Icon:          "git-fork",
		Nodes: []Node{
			{Kind: NodeToggle, ID: "offers_enabled", Label: "另开会话前先问我", Value: true, Tooltip: "说明文字", SubmitOnChange: true},
		},
	}
	if err := validDoc.Validate(); err != nil {
		t.Fatalf("valid general_settings doc rejected: %v", err)
	}

	hiddenDoc := Document{
		SchemaVersion: SchemaVersion,
		Slot:          SlotGeneralSettings,
		ID:            "general-settings",
		Icon:          "git-fork",
		Disabled:      true,
	}
	if err := hiddenDoc.Validate(); err != nil {
		t.Fatalf("disabled empty general_settings doc should be allowed for dynamic hide: %v", err)
	}

	emptyEnabled := Document{
		SchemaVersion: SchemaVersion,
		Slot:          SlotGeneralSettings,
		ID:            "general-settings",
		Icon:          "git-fork",
	}
	if err := emptyEnabled.Validate(); err == nil {
		t.Fatal("enabled general_settings doc with empty nodes must be rejected")
	}
}

func TestEnvPositionValid(t *testing.T) {
	valid := []EnvPosition{
		EnvPositionTop, EnvPositionBeforeTools, EnvPositionAfterTools,
		EnvPositionFooter, EnvPositionInline,
	}
	for _, p := range valid {
		if !p.Valid() {
			t.Fatalf("expected EnvPosition %q to be valid", p)
		}
	}
	for _, bad := range []EnvPosition{"", "bottom", "left"} {
		if bad.Valid() {
			t.Fatalf("expected EnvPosition %q to be invalid", bad)
		}
	}
}

func TestSkinManifestValidate(t *testing.T) {
	okSkin := SkinManifest{
		ID:          "ocean_mist",
		Name:        "海雾",
		Description: "柔和蓝灰主题",
		Light: map[string]string{
			"windowBg": "#f7f9fc",
			"card":     "#fff",
			"accent":   "#339cffcc",
		},
		Dark: map[string]string{
			"windowBg": "#12161c",
			"accent":   "#4da6ff",
		},
		Backdrop: &SkinBackdropSpec{
			From:     "#eef4ff",
			To:       "#dce8ff",
			DarkFrom: "#101826",
			DarkTo:   "#1a2436",
			Angle:    160,
			Effect:   "gradient",
		},
	}
	if err := okSkin.Validate(); err != nil {
		t.Fatalf("expected valid SkinManifest, got: %v", err)
	}

	tooManyTokens := make(map[string]string, MaxSkinTokens+1)
	for i := 0; i <= MaxSkinTokens; i++ {
		tooManyTokens[fmt.Sprintf("tok_%d", i)] = "#ffffff"
	}

	badSkins := []struct {
		name string
		skin SkinManifest
	}{
		{"empty_palettes", SkinManifest{ID: "empty", Name: "空"}},
		{"invalid_hex_named", SkinManifest{ID: "s1", Name: "S1", Light: map[string]string{"bg": "white"}}},
		{"invalid_hex_no_hash", SkinManifest{ID: "s2", Name: "S2", Light: map[string]string{"bg": "ffffff"}}},
		{"invalid_hex_5_digits", SkinManifest{ID: "s3", Name: "S3", Light: map[string]string{"bg": "#12345"}}},
		{"invalid_hex_chars", SkinManifest{ID: "s4", Name: "S4", Dark: map[string]string{"bg": "#gggggg"}}},
		{"invalid_token_key", SkinManifest{ID: "s5", Name: "S5", Light: map[string]string{"--bad;": "#ffffff"}}},
		{"too_many_tokens", SkinManifest{ID: "s6", Name: "S6", Light: tooManyTokens}},
		{"bad_backdrop_color", SkinManifest{ID: "s7", Name: "S7", Light: map[string]string{"bg": "#fff"}, Backdrop: &SkinBackdropSpec{From: "red", To: "#000"}}},
		{"half_dark_backdrop", SkinManifest{ID: "s8", Name: "S8", Light: map[string]string{"bg": "#fff"}, Backdrop: &SkinBackdropSpec{From: "#fff", To: "#000", DarkFrom: "#111"}}},
		{"bad_backdrop_angle", SkinManifest{ID: "s9", Name: "S9", Light: map[string]string{"bg": "#fff"}, Backdrop: &SkinBackdropSpec{From: "#fff", To: "#000", Angle: 400}}},
		{"bad_backdrop_effect", SkinManifest{ID: "s10", Name: "S10", Light: map[string]string{"bg": "#fff"}, Backdrop: &SkinBackdropSpec{From: "#fff", To: "#000", Effect: "blur"}}},
	}
	for _, tc := range badSkins {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.skin.Validate(); err == nil {
				t.Fatalf("expected SkinManifest %s to fail", tc.name)
			}
		})
	}
}

func TestReplyTransformRuleValidate(t *testing.T) {
	ok := ReplyTransformRule{
		ID:      "link_issue",
		Match:   `PROJ-([0-9]+)`,
		Replace: `[PROJ-$1](https://tracker.example.com/PROJ-$1)`,
		Scope:   ReplyScopeProse,
	}
	if err := ok.Validate(); err != nil {
		t.Fatalf("expected valid ReplyTransformRule, got: %v", err)
	}
	if (ReplyTransformRule{ID: "def", Match: `TODO`}).EffectiveScope() != ReplyScopeProse {
		t.Fatal("expected default ReplyTransformRule scope to be prose")
	}

	bad := []struct {
		name string
		rule ReplyTransformRule
	}{
		{"empty_match", ReplyTransformRule{ID: "r1", Match: "", Replace: "x"}},
		{"invalid_regex", ReplyTransformRule{ID: "r2", Match: "[unclosed", Replace: "x"}},
		{"matches_empty", ReplyTransformRule{ID: "r3", Match: ".*", Replace: "x"}},
		{"bad_scope", ReplyTransformRule{ID: "r4", Match: "TODO", Replace: "DONE", Scope: "header"}},
		{"control_char", ReplyTransformRule{ID: "r5", Match: "a\x00b", Replace: "x"}},
	}
	for _, tc := range bad {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.rule.Validate(); err == nil {
				t.Fatalf("expected ReplyTransformRule %s to fail", tc.name)
			}
		})
	}
}

func TestHostActionGestureAndDecode(t *testing.T) {
	gestureKinds := []HostActionKind{
		HostActionOpenPanel, HostActionOpenSession, HostActionOpenExternal,
		HostActionDraftInSession, HostActionSend, HostActionPickDirectory,
	}
	for _, k := range gestureKinds {
		if !k.Valid() || !k.RequiresGesture() {
			t.Fatalf("expected %q to be valid and require gesture", k)
		}
		act := HostAction{Kind: k, Target: "https://example.com"}
		if err := act.Validate(); err == nil {
			t.Fatalf("expected %q without gestureToken to be rejected", k)
		}
		act.GestureToken = "gt:usr-123"
		if err := act.Validate(); err != nil {
			t.Fatalf("expected %q with gestureToken to pass, got: %v", k, err)
		}
	}

	nonGestureKinds := []HostActionKind{
		HostActionNotify, HostActionClosePanel, HostActionSetBadge,
		HostActionSetTitle, HostActionSetUnread, HostActionResize,
	}
	for _, k := range nonGestureKinds {
		if !k.Valid() || k.RequiresGesture() {
			t.Fatalf("expected %q to be valid and NOT require gesture", k)
		}
	}

	// 严格解码合法与非法 HostAction JSON。
	okRaw := `{"kind":"openExternal","target":"https://example.com/issue/1","gestureToken":"gt:abc.1","payload":{"newTab":true}}`
	act, err := DecodeHostAction([]byte(okRaw))
	if err != nil {
		t.Fatalf("DecodeHostAction valid failed: %v", err)
	}
	if act.Kind != HostActionOpenExternal || act.Target != "https://example.com/issue/1" {
		t.Fatalf("unexpected decoded HostAction: %+v", act)
	}

	resizeRaw := `{"kind":"resize","payload":{"height":360}}`
	if _, err := DecodeHostAction([]byte(resizeRaw)); err != nil {
		t.Fatalf("DecodeHostAction resize failed: %v", err)
	}

	badRaw := []struct {
		name string
		raw  string
	}{
		{"empty", ""},
		{"missing_kind", `{"target":"p1"}`},
		{"unknown_kind", `{"kind":"execShell"}`},
		{"unknown_field", `{"kind":"notify","extra":1}`},
		{"null_field", `{"kind":"notify","target":null}`},
		{"duplicate_key", `{"kind":"notify","kind":"notify"}`},
		{"send_missing_gesture", `{"kind":"send","payload":{"text":"hi"}}`},
		{"open_external_javascript", `{"kind":"openExternal","target":"javascript:alert(1)","gestureToken":"gt:1"}`},
		{"open_external_file", `{"kind":"openExternal","target":"file:///etc/passwd","gestureToken":"gt:1"}`},
		{"open_panel_missing_target", `{"kind":"openPanel","gestureToken":"gt:1"}`},
		{"resize_too_tall", `{"kind":"resize","payload":{"height":9999}}`},
		{"resize_missing_height", `{"kind":"resize","payload":{}}`},
		{"bad_gesture_token", `{"kind":"pickDirectory","gestureToken":"invalid token with space"}`},
	}
	for _, tc := range badRaw {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := DecodeHostAction([]byte(tc.raw)); err == nil {
				t.Fatalf("expected DecodeHostAction error for %s", tc.name)
			}
		})
	}

	// 非有限数值 payload 拒绝。
	if err := (HostAction{Kind: HostActionNotify, Payload: map[string]any{"score": math.NaN()}}).Validate(); err == nil {
		t.Fatal("expected NaN payload to fail Validate")
	}
}

func TestRailMeterDocumentDecodeAndRefreshAction(t *testing.T) {
	activeRaw := `{
		"schemaVersion": 2,
		"slot": "rail_meter",
		"id": "codex-quota",
		"title": "Codex CLI",
		"subtitle": "Pro",
		"icon": "openai",
		"priority": 10,
		"nodes": [
			{"kind": "progress", "label": "每周配额", "value": 80, "max": 100, "tooltip": "3 天后重置"},
			{"kind": "progress", "label": "5 小时配额", "value": 65, "max": 100, "tooltip": "2 小时后重置"},
			{"kind": "kv", "key": "积分余额", "value": "$24.50", "mono": true},
			{"kind": "button", "id": "refresh", "label": "刷新配额", "style": "ghost"}
		]
	}`
	doc, err := DecodeDocument([]byte(activeRaw))
	if err != nil {
		t.Fatalf("DecodeDocument active rail_meter failed: %v", err)
	}
	if doc.Slot != SlotRailMeter || len(doc.Nodes) != 4 {
		t.Fatalf("unexpected decoded rail_meter doc: %+v", doc)
	}
	if err := ValidateAction(doc, ActionEvent{
		DocumentID: "codex-quota",
		Slot:       SlotRailMeter,
		Revision:   1,
		ActionID:   "refresh",
	}); err != nil {
		t.Fatalf("ValidateAction refresh on rail_meter failed: %v", err)
	}

	hiddenRaw := `{
		"schemaVersion": 2,
		"slot": "rail_meter",
		"id": "codex-quota",
		"title": "Codex CLI",
		"icon": "openai",
		"priority": 10,
		"nodes": []
	}`
	hiddenDoc, err := DecodeDocument([]byte(hiddenRaw))
	if err != nil {
		t.Fatalf("DecodeDocument hidden rail_meter failed: %v", err)
	}
	if len(hiddenDoc.Nodes) != 0 || hiddenDoc.Disabled {
		t.Fatalf("unexpected hidden rail_meter doc: %+v", hiddenDoc)
	}
}

func TestPageSidebarAndModalRejectedAsDeclarativeDocuments(t *testing.T) {
	for _, slot := range []SlotKind{SlotPageSidebar, SlotModal} {
		if slot.IsNativeSlot() || slot.IsHTMLSurface() || !slot.Valid() {
			t.Fatalf("slot %q classification mismatch: native=%v html=%v valid=%v",
				slot, slot.IsNativeSlot(), slot.IsHTMLSurface(), slot.Valid())
		}
		raw := `{"schemaVersion":2,"slot":"` + string(slot) + `","id":"disallowed","title":"Disallowed","nodes":[{"kind":"text","text":"x"}]}`
		if _, err := DecodeDocument([]byte(raw)); err == nil {
			t.Fatalf("DecodeDocument must reject %s", slot)
		}
		actRaw := `{"documentId":"disallowed","slot":"` + string(slot) + `","revision":1,"actionId":"ok","values":{}}`
		if _, err := DecodeActionEvent([]byte(actRaw)); err == nil {
			t.Fatalf("DecodeActionEvent must reject %s", slot)
		}
	}
}
