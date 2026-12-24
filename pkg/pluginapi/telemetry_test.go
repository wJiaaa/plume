// telemetry_test.go 验证 v2.9 受控遥测契约、session.truncated 编解码、清单权限联动与 panel 快捷键解析校验。
package pluginapi

import (
	"encoding/json"
	"errors"
	"math"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/wJiaaa/plume/pkg/internal/strictjson"
)

func TestV29TelemetryEnumsConstantsAndSchema(t *testing.T) {
	if !ValidCapability(CapTelemetryObserve) || CapTelemetryObserve != "telemetry.observe" {
		t.Fatalf("unexpected CapTelemetryObserve: %q", CapTelemetryObserve)
	}
	if !ValidEventHook(EventTelemetry) || EventTelemetry != "telemetry.event" {
		t.Fatalf("unexpected EventTelemetry: %q", EventTelemetry)
	}
	if !ValidEventHook(EventSessionTruncated) || EventSessionTruncated != "session.truncated" {
		t.Fatalf("unexpected EventSessionTruncated: %q", EventSessionTruncated)
	}

	allSources := []TelemetrySource{
		TelemetrySourceSystem, TelemetrySourceContext, TelemetrySourceUser,
		TelemetrySourceThinking, TelemetrySourceAssistant,
		TelemetrySourceToolCall, TelemetrySourceToolResult,
		TelemetrySourceCompaction,
		TelemetrySourceRequest, TelemetrySourceRetry, TelemetrySourceLifecycle,
		TelemetrySourceNotice, TelemetrySourceApproval, TelemetrySourceHook,
	}
	if len(allSources) != 14 {
		t.Fatalf("expected 14 telemetry sources, got %d", len(allSources))
	}
	for _, src := range allSources {
		if !ValidTelemetrySource(src) {
			t.Fatalf("expected TelemetrySource %q to be valid", src)
		}
	}
	if !ValidTelemetrySource(TelemetrySourceContext) {
		t.Fatal("TelemetrySourceContext must remain valid for synthetic history projection")
	}
	for _, bad := range []TelemetrySource{"", "subagent", "unknown", "TOOL-CALL", "tool_call"} {
		if ValidTelemetrySource(bad) {
			t.Fatalf("expected TelemetrySource %q to be invalid", bad)
		}
	}

	allStatuses := []TelemetryStatus{
		TelemetryStatusRunning, TelemetryStatusDone, TelemetryStatusError,
		TelemetryStatusCancelled, TelemetryStatusInterrupted,
	}
	for _, st := range allStatuses {
		if !ValidTelemetryStatus(st) {
			t.Fatalf("expected TelemetryStatus %q to be valid", st)
		}
	}
	for _, bad := range []TelemetryStatus{"", "ok", "failed", "DONE"} {
		if ValidTelemetryStatus(bad) {
			t.Fatalf("expected TelemetryStatus %q to be invalid", bad)
		}
	}

	schemaBytes, err := os.ReadFile("manifest-v2.schema.json")
	if err != nil {
		t.Fatalf("read manifest-v2.schema.json: %v", err)
	}
	if _, err := strictjson.Parse(schemaBytes, 24); err != nil {
		t.Fatalf("manifest-v2.schema.json invalid strict JSON: %v", err)
	}
	schemaText := string(schemaBytes)
	for _, token := range []string{`"telemetry.observe"`, `"telemetry.event"`, `"session.truncated"`, `"shortcut"`} {
		if !strings.Contains(schemaText, token) {
			t.Fatalf("manifest-v2.schema.json missing %s", token)
		}
	}
}

func TestTelemetryEventValidateAndDecodeRoundtrip(t *testing.T) {
	zeroRecSeq := 0
	full := TelemetryEvent{
		Seq:        42,
		RecordSeq:  &zeroRecSeq,
		SessionID:  "sess-1",
		EngineID:   "plume",
		At:         1700000001234,
		Turn:       3,
		Source:     TelemetrySourceRequest,
		Status:     TelemetryStatusDone,
		Summary:    "model request completed",
		Detail:     "latency normal\nline2",
		Input:      `{"path":"main.go"}`,
		Output:     "\x1b[32mPASS\x1b[0m\n",
		ToolName:   "read_file",
		CallID:     "call-1",
		RequestID:  "req-9",
		Provider:   "anthropic",
		Model:      "claude-sonnet",
		StartedAt:  1700000000000,
		FinishedAt: 1700000001234,
		DurationMs: 1234,
		Usage: &TelemetryUsage{
			Input:      1200,
			Output:     340,
			CacheRead:  800,
			CacheWrite: 100,
			CostUSD:    0.0142,
		},
		HookTrace: &TelemetryHookTrace{
			Hook:  "tool.execute",
			Inner: "ran",
			Layers: []TelemetryHookPass{
				{Plugin: "com.example.guard", Order: 10, Outcome: "next", ChangedInput: true},
				{Plugin: "com.example.audit", Order: 20, Outcome: "next", ChangedOutput: true},
			},
		},
		Request: &TelemetryRequestMeta{
			MessageCount: 8,
			ToolCount:    2,
			ToolNames:    []string{"read_file", "bash"},
			StopReason:   "end_turn",
		},
	}
	if err := full.Validate(); err != nil {
		t.Fatalf("full TelemetryEvent.Validate failed: %v", err)
	}

	payload, err := json.Marshal(full)
	if err != nil {
		t.Fatalf("marshal TelemetryEvent: %v", err)
	}
	hookEv := HookEvent{
		Name:      EventTelemetry,
		EventID:   "ev-tel-1",
		SessionID: "sess-1",
		Payload:   payload,
	}
	if err := hookEv.Validate(); err != nil {
		t.Fatalf("HookEvent(telemetry.event).Validate failed: %v", err)
	}
	rawHook, err := json.Marshal(hookEv)
	if err != nil {
		t.Fatalf("marshal HookEvent: %v", err)
	}
	decodedHook, err := DecodeHookEvent(rawHook)
	if err != nil {
		t.Fatalf("DecodeHookEvent(telemetry.event) failed: %v", err)
	}
	got, err := DecodeTelemetryEvent(decodedHook)
	if err != nil {
		t.Fatalf("DecodeTelemetryEvent failed: %v", err)
	}
	if !reflect.DeepEqual(got, full) {
		t.Fatalf("TelemetryEvent roundtrip mismatch:\ngot:  %+v\nwant: %+v", got, full)
	}
	if got.RecordSeq == nil || *got.RecordSeq != 0 || !strings.Contains(string(payload), `"recordSeq":0`) {
		t.Fatalf("RecordSeq pointer zero value must survive JSON roundtrip: payload=%s got=%+v", string(payload), got.RecordSeq)
	}
	negRecSeq := -1
	badRecEv := full
	badRecEv.RecordSeq = &negRecSeq
	assertCodeInvalidArg(t, badRecEv.Validate, "negative recordSeq")

	// 载荷省略 sessionId 时应从 HookEvent.SessionID 回填。
	backfillEv := HookEvent{
		Name:      EventTelemetry,
		EventID:   "ev-tel-2",
		SessionID: "sess-backfill",
		Payload:   json.RawMessage(`{"at":1700000000500,"source":"notice","summary":"started"}`),
	}
	gotBackfill, err := DecodeTelemetryEvent(backfillEv)
	if err != nil || gotBackfill.SessionID != "sess-backfill" {
		t.Fatalf("expected backfilled sessionId, got=%+v err=%v", gotBackfill, err)
	}

	// 载荷与外层 HookEvent 的 sessionId 冲突时必须拒绝。
	mismatchEv := HookEvent{
		Name:      EventTelemetry,
		EventID:   "ev-tel-3",
		SessionID: "sess-a",
		Payload:   json.RawMessage(`{"sessionId":"sess-b","at":1700000000500,"source":"notice","summary":"x"}`),
	}
	assertCodeInvalidArg(t, func() error { _, err := DecodeTelemetryEvent(mismatchEv); return err }, "sessionId mismatch")

	// 错误事件名与空载荷必须拒绝。
	assertCodeInvalidArg(t, func() error {
		_, err := DecodeTelemetryEvent(HookEvent{Name: EventSessionOpened, EventID: "e1", SessionID: "s1", Payload: payload})
		return err
	}, "wrong event name")
	assertCodeInvalidArg(t, func() error {
		_, err := DecodeTelemetryEvent(HookEvent{Name: EventTelemetry, EventID: "e1", SessionID: "s1"})
		return err
	}, "empty payload")
}

func TestTelemetryEventValidateRejectsInvalidBounds(t *testing.T) {
	base := func() TelemetryEvent {
		return TelemetryEvent{
			SessionID: "sess-1",
			At:        1700000000000,
			Source:    TelemetrySourceUser,
			Summary:   "user prompt",
		}
	}
	cases := []struct {
		name string
		mut  func(*TelemetryEvent)
	}{
		{"negative_seq", func(e *TelemetryEvent) { e.Seq = -1 }},
		{"seq_over_max_safe", func(e *TelemetryEvent) { e.Seq = MaxSafeInt + 1 }},
		{"empty_session", func(e *TelemetryEvent) { e.SessionID = "" }},
		{"bad_engine_id", func(e *TelemetryEvent) { e.EngineID = "bad\nid" }},
		{"zero_at", func(e *TelemetryEvent) { e.At = 0 }},
		{"negative_at", func(e *TelemetryEvent) { e.At = -10 }},
		{"negative_turn", func(e *TelemetryEvent) { e.Turn = -1 }},
		{"invalid_source", func(e *TelemetryEvent) { e.Source = "bogus" }},
		{"invalid_status", func(e *TelemetryEvent) { e.Status = "ok" }},
		{"empty_summary", func(e *TelemetryEvent) { e.Summary = "   " }},
		{"oversized_summary", func(e *TelemetryEvent) { e.Summary = strings.Repeat("a", MaxTelemetrySummaryBytes+1) }},
		{"invalid_utf8_output", func(e *TelemetryEvent) { e.Output = string([]byte{0xff, 0xfe}) }},
		{"finished_before_started", func(e *TelemetryEvent) { e.StartedAt = 200; e.FinishedAt = 100 }},
		{"negative_duration", func(e *TelemetryEvent) { e.DurationMs = -1 }},
		{"negative_usage_tokens", func(e *TelemetryEvent) { e.Usage = &TelemetryUsage{Input: -1} }},
		{"nan_usage_cost", func(e *TelemetryEvent) { e.Usage = &TelemetryUsage{CostUSD: math.NaN()} }},
		{"inf_usage_cost", func(e *TelemetryEvent) { e.Usage = &TelemetryUsage{CostUSD: math.Inf(1)} }},
		{"negative_usage_cost", func(e *TelemetryEvent) { e.Usage = &TelemetryUsage{CostUSD: -0.01} }},
		{"hook_trace_empty_hook", func(e *TelemetryEvent) { e.HookTrace = &TelemetryHookTrace{} }},
		{"hook_trace_bad_layer", func(e *TelemetryEvent) {
			e.HookTrace = &TelemetryHookTrace{Hook: "tool.execute", Layers: []TelemetryHookPass{{Plugin: "", Outcome: "next"}}}
		}},
		{"request_negative_count", func(e *TelemetryEvent) { e.Request = &TelemetryRequestMeta{MessageCount: -1} }},
		{"request_bad_tool_name", func(e *TelemetryEvent) { e.Request = &TelemetryRequestMeta{ToolNames: []string{"bad\nname"}} }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ev := base()
			tc.mut(&ev)
			assertCodeInvalidArg(t, ev.Validate, tc.name)
		})
	}
}

func TestSessionTruncatedPayloadDecode(t *testing.T) {
	ev := HookEvent{
		Name:      EventSessionTruncated,
		EventID:   "ev-trunc-1",
		SessionID: "sess-1",
		Payload:   json.RawMessage(`{"cutoffMs":1700000005000}`),
	}
	if err := ev.Validate(); err != nil {
		t.Fatalf("HookEvent(session.truncated).Validate failed: %v", err)
	}
	got, err := DecodeSessionTruncatedPayload(ev)
	if err != nil || got.CutoffMs != 1700000005000 {
		t.Fatalf("DecodeSessionTruncatedPayload failed: got=%+v err=%v", got, err)
	}

	zeroEv := ev
	zeroEv.Payload = json.RawMessage(`{"cutoffMs":0}`)
	if gotZero, err := DecodeSessionTruncatedPayload(zeroEv); err != nil || gotZero.CutoffMs != 0 {
		t.Fatalf("DecodeSessionTruncatedPayload(0) failed: got=%+v err=%v", gotZero, err)
	}

	badPayloads := []string{
		``,
		`{}`,
		`{"cutoffMs":-1}`,
		`{"cutoffMs":12.5}`,
		`{"cutoffMs":"100"}`,
		`{"cutoffMs":9007199254740992}`,
		`[]`,
	}
	for _, raw := range badPayloads {
		badEv := ev
		badEv.Payload = json.RawMessage(raw)
		assertCodeInvalidArg(t, func() error { _, err := DecodeSessionTruncatedPayload(badEv); return err }, raw)
	}

	wrongNameEv := ev
	wrongNameEv.Name = EventTelemetry
	assertCodeInvalidArg(t, func() error { _, err := DecodeSessionTruncatedPayload(wrongNameEv); return err }, "wrong name")
}

func TestManifestTelemetryCapabilityGuardAndPanelShortcut(t *testing.T) {
	// 1. 订阅 telemetry.event 但缺少 telemetry.observe 必须被 ParseManifest 与 Validate 拒绝。
	missingCap := baseManifestForSlotTest(nil)
	missingCap.API = V2_13Range
	missingCap.Events = []EventHook{EventTelemetry, EventSessionTruncated}
	assertCodeInvalidManifest(t, missingCap.Validate(), "Validate missing telemetry.observe")

	rawMissingCap, err := json.Marshal(missingCap)
	if err != nil {
		t.Fatalf("marshal missingCap: %v", err)
	}
	_, err = ParseManifest(rawMissingCap)
	assertCodeInvalidManifest(t, err, "ParseManifest missing telemetry.observe")

	// 2. 同时声明 telemetry.observe 与合法 panel shortcut="Mod+L" 应通过解析与往返。
	validManifest := baseManifestForSlotTest([]UISlotDecl{
		{
			Kind:         UISlotPanel,
			ID:           "trace",
			Title:        "Trace",
			Presentation: PresentationTSX,
			Entry:        "ui/Trace.tsx",
			Shortcut:     "Mod+L",
		},
	})
	validManifest.API = V2_13Range
	validManifest.UIAssets = []AssetDigest{{Path: "ui/Trace.tsx", SHA256: validSHA}}
	validManifest.Events = []EventHook{EventTelemetry, EventSessionTruncated}
	validManifest.Capabilities = []CapabilityGrant{{Name: CapTelemetryObserve, Reason: "observe trace timeline"}}

	rawValid, err := json.Marshal(validManifest)
	if err != nil {
		t.Fatalf("marshal validManifest: %v", err)
	}
	parsed, err := ParseManifest(rawValid)
	if err != nil {
		t.Fatalf("ParseManifest valid v2.9 telemetry+shortcut failed: %v", err)
	}
	if len(parsed.UISlots) != 1 || parsed.UISlots[0].Shortcut != "Mod+L" {
		t.Fatalf("expected panel shortcut Mod+L preserved, got %+v", parsed.UISlots)
	}

	// 3. 单独订阅 session.truncated 不强制要求 telemetry.observe。
	truncOnly := baseManifestForSlotTest(nil)
	truncOnly.API = V2_13Range
	truncOnly.Events = []EventHook{EventSessionTruncated}
	if err := truncOnly.Validate(); err != nil {
		t.Fatalf("session.truncated alone should be valid: %v", err)
	}

	// 4. 非 panel 槽位声明 shortcut、裸单键 shortcut、非法修饰符与重复 shortcut 均必须拒载。
	badSlotCases := []struct {
		name  string
		slots []UISlotDecl
	}{
		{
			name: "non_panel_page_with_shortcut",
			slots: []UISlotDecl{
				{Kind: UISlotPage, ID: "p1", Presentation: PresentationTSX, Entry: "ui/Trace.tsx", Shortcut: "Mod+L"},
			},
		},
		{
			name: "non_panel_settings_with_shortcut",
			slots: []UISlotDecl{
				{Kind: UISlotSettings, ID: "s1", Presentation: PresentationTSX, Entry: "ui/Trace.tsx", Shortcut: "Mod+L"},
			},
		},
		{
			name: "bare_single_key_shortcut",
			slots: []UISlotDecl{
				{Kind: UISlotPanel, ID: "trace", Presentation: PresentationTSX, Entry: "ui/Trace.tsx", Shortcut: "L"},
			},
		},
		{
			name: "shift_only_shortcut",
			slots: []UISlotDecl{
				{Kind: UISlotPanel, ID: "trace", Presentation: PresentationTSX, Entry: "ui/Trace.tsx", Shortcut: "Shift+L"},
			},
		},
		{
			name: "unknown_modifier_cmd",
			slots: []UISlotDecl{
				{Kind: UISlotPanel, ID: "trace", Presentation: PresentationTSX, Entry: "ui/Trace.tsx", Shortcut: "Cmd+L"},
			},
		},
		{
			name: "duplicate_panel_shortcut",
			slots: []UISlotDecl{
				{Kind: UISlotPanel, ID: "t1", Presentation: PresentationTSX, Entry: "ui/Trace.tsx", Shortcut: "Mod+Shift+L"},
				{Kind: UISlotPanel, ID: "t2", Presentation: PresentationTSX, Entry: "ui/Trace.tsx", Shortcut: "Shift+Mod+L"},
			},
		},
	}
	for _, tc := range badSlotCases {
		t.Run(tc.name, func(t *testing.T) {
			m := baseManifestForSlotTest(tc.slots)
			m.API = V2_13Range
			m.UIAssets = []AssetDigest{{Path: "ui/Trace.tsx", SHA256: validSHA}}
			raw, err := json.Marshal(m)
			if err != nil {
				t.Fatalf("marshal %s: %v", tc.name, err)
			}
			_, err = ParseManifest(raw)
			assertCodeInvalidManifest(t, err, tc.name)
		})
	}

	// 显式写入空字符串 "shortcut": "" 也必须拒载。
	emptyShortcutJSON := strings.Replace(string(rawValid), `"shortcut":"Mod+L"`, `"shortcut":""`, 1)
	_, err = ParseManifest([]byte(emptyShortcutJSON))
	assertCodeInvalidManifest(t, err, "explicit empty shortcut")
}

func TestParsePanelShortcutPublicContract(t *testing.T) {
	spec, err := ParsePanelShortcut("Mod+Shift+Alt+L")
	if err != nil {
		t.Fatalf("ParsePanelShortcut(Mod+Shift+Alt+L) failed: %v", err)
	}
	if !spec.Mod || spec.Ctrl || !spec.Shift || !spec.Alt || spec.Key != "L" || spec.String() != "Mod+Shift+Alt+L" {
		t.Fatalf("unexpected PanelShortcutSpec: %+v str=%q", spec, spec.String())
	}

	bq, err := ParsePanelShortcut("Ctrl+Backquote")
	if err != nil || !bq.Ctrl || bq.Mod || bq.Key != "Backquote" || bq.String() != "Ctrl+Backquote" {
		t.Fatalf("unexpected Ctrl+Backquote spec: %+v err=%v", bq, err)
	}

	assertCodeInvalidArg(t, func() error { _, err := ParsePanelShortcut("L"); return err }, "bare key")
	assertCodeInvalidArg(t, func() error { _, err := ParsePanelShortcut("Super+L"); return err }, "unknown mod")
	assertCodeInvalidArg(t, func() error { _, err := ParsePanelShortcut("Mod+l"); return err }, "lowercase key")
}

func TestTelemetryListRequestValidation(t *testing.T) {
	if err := (TelemetryListRequest{SessionID: "sess-1", Offset: 0, Limit: 200}).Validate(); err != nil {
		t.Fatalf("valid TelemetryListRequest failed: %v", err)
	}
	assertCodeInvalidArg(t, func() error { return (TelemetryListRequest{SessionID: "bad\nid"}).Validate() }, "invalid sessionId")
	assertCodeInvalidArg(t, func() error { return (TelemetryListRequest{Offset: -1}).Validate() }, "negative offset")
	assertCodeInvalidArg(t, func() error { return (TelemetryListRequest{Limit: -1}).Validate() }, "negative limit")
	assertCodeInvalidArg(t, func() error { return (TelemetryListRequest{Limit: MaxTelemetryListLimit + 1}).Validate() }, "limit over max")
}

func assertCodeInvalidArg(t *testing.T, fn func() error, label string) {
	t.Helper()
	err := fn()
	var perr *Error
	if !errors.As(err, &perr) || perr.Code != CodeInvalidArgument {
		t.Fatalf("%s: expected CodeInvalidArgument, got %T %v", label, err, err)
	}
}

func assertCodeInvalidManifest(t *testing.T, err error, label string) {
	t.Helper()
	var perr *Error
	if !errors.As(err, &perr) || perr.Code != CodeInvalidManifest {
		t.Fatalf("%s: expected CodeInvalidManifest, got %T %v", label, err, err)
	}
}
