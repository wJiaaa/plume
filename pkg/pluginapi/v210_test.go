package pluginapi

import (
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/wJiaaa/plume/pkg/internal/strictjson"
)

func v212BaseManifest() Manifest {
	return Manifest{
		ManifestVersion: ManifestVersion,
		ID:              "com.example.v212hooks",
		Version:         "1.0.0",
		DisplayName:     "V212 Hooks",
		API:             V2_13Range,
		Runtime:         RuntimeNativeBin,
		Artifacts: map[string]Artifact{
			"darwin-arm64": {
				Path:   "bin/darwin-arm64/plugin",
				SHA256: strings.Repeat("a", 64),
				Size:   1024,
			},
		},
	}
}

func TestV212ManifestEventsCallbacksAndCapabilityGates(t *testing.T) {
	// 合法 v2.12 清单应支持 10 个纯会话 events、5 个 host.callback、timeoutMs 与 tool.approve prompt 阶段。
	m := v212BaseManifest()
	m.Capabilities = []CapabilityGrant{
		{Name: CapSessionsRead},
		{Name: CapTelemetryObserve},
		{Name: CapAlarmsManage},
		{Name: CapUINotifications},
		{Name: CapGlobalShortcut},
	}
	m.Events = []EventHook{
		EventSessionOpened, EventSessionClosed, EventSessionDeleted,
		EventSessionArchived, EventSessionTruncated, EventSessionWorkspaceChanged,
		EventSessionFocusChanged, EventTurnStarted, EventTurnFinished, EventTelemetry,
	}
	m.Callbacks = []HostCallback{
		CallbackAlarmFired, CallbackNotificationClicked, CallbackShortcutTriggered,
		CallbackTurnRecovered, CallbackAppQuitting,
	}
	m.Interceptors = []InterceptorDecl{
		{Hook: InterceptPromptSubmit, Phase: PhaseBefore, Order: 0, TimeoutMs: 65000},
		{Hook: InterceptToolApprove, Phase: PhasePrompt, Order: 0, TimeoutMs: 65000},
	}
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatalf("marshal valid v2.12 manifest: %v", err)
	}
	parsed, err := ParseManifest(raw)
	if err != nil {
		t.Fatalf("ParseManifest valid v2.12 failed: %v", err)
	}
	if len(parsed.Events) != 10 || len(parsed.Callbacks) != 5 || len(parsed.Interceptors) != 2 ||
		parsed.Interceptors[0].TimeoutMs != 65000 || parsed.Interceptors[1].Phase != PhasePrompt {
		t.Fatalf("unexpected parsed v2.12 manifest: events=%d callbacks=%d interceptors=%+v",
			len(parsed.Events), len(parsed.Callbacks), parsed.Interceptors)
	}

	// 缺少配套能力、使用废弃事件、或非法阶段/超时必须被拒绝。
	badCases := []struct {
		name   string
		mutate func(*Manifest)
	}{
		{"prompt_phase_wrong_hook", func(x *Manifest) {
			x.Interceptors = []InterceptorDecl{{Hook: InterceptToolExecute, Phase: PhasePrompt}}
		}},
		{"timeout_too_small", func(x *Manifest) {
			x.Interceptors = []InterceptorDecl{{Hook: InterceptPromptSubmit, Phase: PhaseBefore, TimeoutMs: 50}}
		}},
		{"timeout_too_large", func(x *Manifest) {
			x.Interceptors = []InterceptorDecl{{Hook: InterceptPromptSubmit, Phase: PhaseBefore, TimeoutMs: 65001}}
		}},
		{"workspace_changed_missing_cap", func(x *Manifest) {
			x.Events = []EventHook{EventSessionWorkspaceChanged}
		}},
		{"telemetry_missing_cap", func(x *Manifest) {
			x.Events = []EventHook{EventTelemetry}
		}},
		{"alarm_callback_missing_cap", func(x *Manifest) {
			x.Callbacks = []HostCallback{CallbackAlarmFired}
		}},
		{"notification_callback_missing_cap", func(x *Manifest) {
			x.Callbacks = []HostCallback{CallbackNotificationClicked}
		}},
		{"shortcut_callback_missing_cap", func(x *Manifest) {
			x.Callbacks = []HostCallback{CallbackShortcutTriggered}
		}},
		{"turn_recovered_callback_missing_cap", func(x *Manifest) {
			x.Callbacks = []HostCallback{CallbackTurnRecovered}
		}},
		{"retired_event_alarm_in_events", func(x *Manifest) {
			x.Capabilities = []CapabilityGrant{{Name: CapAlarmsManage}}
			x.Events = []EventHook{"alarm.fired"}
		}},
		{"retired_event_app_quitting_in_events", func(x *Manifest) {
			x.Events = []EventHook{"app.quitting"}
		}},
		{"retired_event_turn_recovered_in_events", func(x *Manifest) {
			x.Capabilities = []CapabilityGrant{{Name: CapSessionsRead}}
			x.Events = []EventHook{"turn.recovered"}
		}},
		{"retired_event_session_stopped", func(x *Manifest) {
			x.Events = []EventHook{"session.stopped"}
		}},
		{"retired_event_context_reset", func(x *Manifest) {
			x.Events = []EventHook{"context.reset"}
		}},
		{"duplicate_callback", func(x *Manifest) {
			x.Callbacks = []HostCallback{CallbackAppQuitting, CallbackAppQuitting}
		}},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			cm := v212BaseManifest()
			tc.mutate(&cm)
			b, err := json.Marshal(cm)
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			if _, err := ParseManifest(b); err == nil {
				t.Fatalf("expected ParseManifest error for case %s", tc.name)
			}
			if err := cm.Validate(); err == nil {
				t.Fatalf("expected Validate error for case %s", tc.name)
			}
		})
	}
}

func TestV212HookEventsHostCallbacksAndDirectionGuards(t *testing.T) {
	// 1. 线协议方向强校验：hook.event 禁止作为 KindRequest，host.callback 禁止作为 KindNotify。
	reqHookEnv := Envelope{
		V:         ProtocolVersion,
		Kind:      KindRequest,
		ID:        "h:1",
		Op:        OpHookEvent,
		TimeoutMs: 1000,
		Body:      json.RawMessage(`{"name":"session.opened","eventId":"ev-1","sessionId":"s1"}`),
	}
	if _, err := EncodeFrame(reqHookEnv); err == nil {
		t.Fatal("EncodeFrame must reject OpHookEvent as KindRequest")
	}
	if _, err := DecodeFrame([]byte(`{"v":2,"kind":"request","id":"h:1","op":"hook.event","timeoutMs":1000,"body":{"name":"session.opened","eventId":"ev-1","sessionId":"s1"}}`)); err == nil {
		t.Fatal("DecodeFrame must reject OpHookEvent as KindRequest")
	}
	if IsNotifyOp(OpHostCallback) {
		t.Fatal("OpHostCallback must NOT be a notify op")
	}
	notifyCbEnv := Envelope{
		V:    ProtocolVersion,
		Kind: KindNotify,
		Op:   OpHostCallback,
		Body: json.RawMessage(`{"name":"app.quitting","eventId":"cb-1"}`),
	}
	if _, err := EncodeFrame(notifyCbEnv); err == nil {
		t.Fatal("EncodeFrame must reject OpHostCallback as KindNotify")
	}
	reqCbEnv := Envelope{
		V:         ProtocolVersion,
		Kind:      KindRequest,
		ID:        "h:2",
		Op:        OpHostCallback,
		TimeoutMs: 2000,
		Body:      json.RawMessage(`{"name":"app.quitting","eventId":"cb-1"}`),
	}
	encodedCb, err := EncodeFrame(reqCbEnv)
	if err != nil {
		t.Fatalf("EncodeFrame OpHostCallback request failed: %v", err)
	}
	decodedCbEnv, err := DecodeFrame(encodedCb)
	if err != nil || decodedCbEnv.Op != OpHostCallback || decodedCbEnv.Kind != KindRequest {
		t.Fatalf("DecodeFrame OpHostCallback request failed: %+v err=%v", decodedCbEnv, err)
	}

	// 2. HostCallbackRequest 解码与校验：app.quitting 可省略 sessionId；turn.recovered 强制 sessionId + turnId。
	quitReq, err := DecodeHostCallbackRequest(json.RawMessage(`{"name":"app.quitting","eventId":"cb-quit-1"}`))
	if err != nil || quitReq.Name != CallbackAppQuitting {
		t.Fatalf("DecodeHostCallbackRequest(app.quitting) failed: %+v err=%v", quitReq, err)
	}
	recReq, err := DecodeHostCallbackRequest(json.RawMessage(`{"name":"turn.recovered","eventId":"cb-rec-1","sessionId":"sess-1","turnId":"turn-1","payload":{"stopReason":"interrupted","cwd":"/tmp/demo","permissionMode":"ask"}}`))
	if err != nil {
		t.Fatalf("DecodeHostCallbackRequest(turn.recovered) failed: %v", err)
	}
	recPayload, err := DecodeTurnRecoveredPayload(recReq)
	if err != nil || recPayload.StopReason != "interrupted" || recPayload.CWD != "/tmp/demo" || recPayload.PermissionMode != "ask" {
		t.Fatalf("unexpected TurnRecoveredPayload: %+v err=%v", recPayload, err)
	}
	if _, err := DecodeHostCallbackRequest(json.RawMessage(`{"name":"turn.recovered","eventId":"cb-rec-2","sessionId":"sess-1"}`)); err == nil {
		t.Fatal("turn.recovered without turnId must fail")
	}
	if _, err := DecodeHostCallbackRequest(json.RawMessage(`{"name":"alarm.fired","eventId":"cb-a1","turnId":"t1"}`)); err == nil {
		t.Fatal("alarm.fired with turnId must fail")
	}

	// 3. 所有 HookEvent 强制必填非空 sessionId。
	if _, err := DecodeHookEvent(json.RawMessage(`{"name":"session.opened","eventId":"ev-1"}`)); err == nil {
		t.Fatal("DecodeHookEvent without sessionId must fail")
	}
	if err := (HookEvent{Name: EventSessionOpened, EventID: "ev-1"}).Validate(); err == nil {
		t.Fatal("HookEvent without sessionId must fail Validate")
	}

	// 4. turn.started 要求 turnId 且禁止 outcome/error；支持自动回填 payload.TurnID。
	startEv := HookEvent{
		Name:      EventTurnStarted,
		EventID:   "ev-start-1",
		SessionID: "sess-1",
		TurnID:    "turn-1",
		Payload:   json.RawMessage(`{"parentId":"sess-parent","timestampMs":1700000001234}`),
	}
	if err := startEv.Validate(); err != nil {
		t.Fatalf("turn.started validate failed: %v", err)
	}
	startPayload, err := DecodeTurnStartedPayload(startEv)
	if err != nil || startPayload.TurnID != "turn-1" || startPayload.ParentID != "sess-parent" || startPayload.TimestampMs != 1700000001234 {
		t.Fatalf("unexpected TurnStartedPayload: %+v err=%v", startPayload, err)
	}
	badStart := startEv
	badStart.Outcome = OutcomeCompleted
	if err := badStart.Validate(); err == nil {
		t.Fatal("turn.started with outcome must fail")
	}
	mismatchStart := startEv
	mismatchStart.Payload = json.RawMessage(`{"turnId":"turn-other"}`)
	if _, err := DecodeTurnStartedPayload(mismatchStart); err == nil {
		t.Fatal("turn.started payload turnId mismatch must fail")
	}

	// 5. session.focus_changed 仅允许 paneId，禁止泄露 cwd。
	focusEv := HookEvent{
		Name:      EventSessionFocusChanged,
		EventID:   "ev-focus-1",
		SessionID: "sess-1",
		Payload:   json.RawMessage(`{"paneId":"pane-left"}`),
	}
	if err := focusEv.Validate(); err != nil {
		t.Fatalf("session.focus_changed validate failed: %v", err)
	}
	focusPayload, err := DecodeSessionFocusChangedPayload(focusEv)
	if err != nil || focusPayload.PaneID != "pane-left" {
		t.Fatalf("unexpected SessionFocusChangedPayload: %+v err=%v", focusPayload, err)
	}
	badFocus := focusEv
	badFocus.Payload = json.RawMessage(`{"paneId":"pane-left","cwd":"/secret"}`)
	if _, err := DecodeSessionFocusChangedPayload(badFocus); err == nil {
		t.Fatal("session.focus_changed payload must reject cwd field")
	}

	// 6. session.archived 显式区分 archived=false 与 archived=true，无路径权限剥离 CWD 时保留 archived=false。
	unarchiveRaw, err := json.Marshal(SessionArchivedPayload{Archived: false})
	if err != nil || string(unarchiveRaw) != `{"archived":false}` {
		t.Fatalf("SessionArchivedPayload{Archived:false} must explicitly serialize archived:false, got %s err=%v", string(unarchiveRaw), err)
	}
	unarchEv := HookEvent{
		Name:      EventSessionArchived,
		EventID:   "ev-arch-false",
		SessionID: "sess-1",
		Payload:   unarchiveRaw,
	}
	archDec, err := DecodeSessionArchivedPayload(unarchEv)
	if err != nil || archDec.Archived || archDec.CWD != "" {
		t.Fatalf("DecodeSessionArchivedPayload(false) failed: %+v err=%v", archDec, err)
	}
	archTrueEv := HookEvent{
		Name:      EventSessionArchived,
		EventID:   "ev-arch-true",
		SessionID: "sess-1",
		Payload:   json.RawMessage(`{"archived":true,"cwd":"/tmp/ws"}`),
	}
	archTrueDec, err := DecodeSessionArchivedPayload(archTrueEv)
	if err != nil || !archTrueDec.Archived || archTrueDec.CWD != "/tmp/ws" {
		t.Fatalf("DecodeSessionArchivedPayload(true) failed: %+v err=%v", archTrueDec, err)
	}
	if _, err := DecodeSessionArchivedPayload(HookEvent{Name: EventSessionArchived, EventID: "ev-bad", SessionID: "s1", Payload: json.RawMessage(`{"cwd":"/tmp/ws"}`)}); err == nil {
		t.Fatal("session.archived payload missing required archived boolean must fail")
	}
	if _, err := DecodeSessionPathPayload(archTrueEv); err == nil {
		t.Fatal("DecodeSessionPathPayload must reject session.archived (use DecodeSessionArchivedPayload)")
	}

	// 7. turn.finished 附加 stopReason 仅允许 stopReason 字段。
	finEv := HookEvent{
		Name:      EventTurnFinished,
		EventID:   "ev-fin-1",
		SessionID: "sess-1",
		TurnID:    "turn-1",
		Outcome:   OutcomeCancelled,
		Payload:   json.RawMessage(`{"stopReason":"aborted"}`),
	}
	if err := finEv.Validate(); err != nil {
		t.Fatalf("turn.finished validate failed: %v", err)
	}
	finPayload, err := DecodeTurnFinishedPayload(finEv)
	if err != nil || finPayload.StopReason != "aborted" {
		t.Fatalf("unexpected TurnFinishedPayload: %+v err=%v", finPayload, err)
	}
	finEv.Payload = json.RawMessage(`{"stopReason":"aborted","cwd":"/leak"}`)
	if _, err := DecodeTurnFinishedPayload(finEv); err == nil {
		t.Fatal("turn.finished payload must reject unexpected cwd field")
	}

	// 8. session.workspace_changed 与 session.deleted 载荷校验。
	wsEv := HookEvent{
		Name:      EventSessionWorkspaceChanged,
		EventID:   "ev-ws-1",
		SessionID: "sess-1",
		Payload:   json.RawMessage(`{"previousCwd":"/tmp/old","cwd":"/tmp/new"}`),
	}
	wsPayload, err := DecodeSessionWorkspaceChangedPayload(wsEv)
	if err != nil || wsPayload.PreviousCWD != "/tmp/old" || wsPayload.CWD != "/tmp/new" {
		t.Fatalf("unexpected workspace changed payload: %+v err=%v", wsPayload, err)
	}
	delEv := HookEvent{
		Name:      EventSessionDeleted,
		EventID:   "ev-del-1",
		SessionID: "sess-1",
		Payload:   json.RawMessage(`{"cwd":"/tmp/ws"}`),
	}
	pathPayload, err := DecodeSessionPathPayload(delEv)
	if err != nil || pathPayload.CWD != "/tmp/ws" {
		t.Fatalf("unexpected session path payload: %+v err=%v", pathPayload, err)
	}

	// 9. hook.intercept 线解码允许 tool.approve + prompt，拒绝其他 hook + prompt。
	if _, err := DecodeHookInterceptRequest(json.RawMessage(`{"hook":"tool.approve","phase":"prompt","payload":{"tool":"bash"}}`)); err != nil {
		t.Fatalf("tool.approve prompt wire decode failed: %v", err)
	}
	if _, err := DecodeHookInterceptRequest(json.RawMessage(`{"hook":"tool.execute","phase":"prompt","payload":{"tool":"bash"}}`)); err == nil {
		t.Fatal("tool.execute prompt wire decode must fail")
	}

	// 10. state.sync 拒绝已迁入 host.callback 的 scope="shortcut"。
	_, err = DecodeStateSyncBody(json.RawMessage(`{"scope":"shortcut","data":{"id":"capture"}}`))
	var perr *Error
	if !errors.As(err, &perr) || perr.Code != CodeInvalidArgument {
		t.Fatalf("DecodeStateSyncBody(shortcut) expected invalid_argument, got %v", err)
	}
}

func TestV212InterceptorPhaseMatrixAndManifestDedup(t *testing.T) {
	// 1. 单源 (hook, phase) 声明态与线态白名单全量矩阵断言。
	type pair struct {
		hook  InterceptorHook
		phase InterceptorPhase
	}
	wantDecl := map[pair]bool{
		{InterceptPromptSubmit, PhaseBefore}:   true,
		{InterceptModelContext, PhaseBefore}:   true,
		{InterceptContextCompact, PhaseBefore}: true,
		{InterceptToolApprove, PhaseBefore}:    true,
		{InterceptToolApprove, PhasePrompt}:    true,
		{InterceptToolExecute, PhaseBefore}:    true,
		{InterceptToolExecute, PhaseAfter}:     true,
		{InterceptToolExecute, PhaseBoth}:      true,
		{InterceptStepEnd, PhaseAfter}:         true,
	}
	wantWire := map[pair]bool{
		{InterceptPromptSubmit, PhaseBefore}:   true,
		{InterceptModelContext, PhaseBefore}:   true,
		{InterceptContextCompact, PhaseBefore}: true,
		{InterceptToolApprove, PhaseBefore}:    true,
		{InterceptToolApprove, PhasePrompt}:    true,
		{InterceptToolExecute, PhaseBefore}:    true,
		{InterceptToolExecute, PhaseAfter}:     true,
		{InterceptStepEnd, PhaseAfter}:         true,
	}
	allHooks := []InterceptorHook{
		InterceptPromptSubmit, InterceptModelContext, InterceptToolApprove,
		InterceptToolExecute, InterceptStepEnd, InterceptContextCompact,
		InterceptorHook("unknown.hook"),
	}
	allPhases := []InterceptorPhase{
		PhaseBefore, PhaseAfter, PhaseBoth, PhasePrompt, InterceptorPhase("unknown"),
	}
	for _, h := range allHooks {
		for _, p := range allPhases {
			if got := ValidInterceptorDeclPhase(h, p); got != wantDecl[pair{h, p}] {
				t.Fatalf("ValidInterceptorDeclPhase(%q, %q) = %v, want %v", h, p, got, wantDecl[pair{h, p}])
			}
			if got := ValidInterceptorWirePhase(h, p); got != wantWire[pair{h, p}] {
				t.Fatalf("ValidInterceptorWirePhase(%q, %q) = %v, want %v", h, p, got, wantWire[pair{h, p}])
			}
		}
	}

	// 2. 清单支持同一插件同时声明 tool.approve(before) + tool.approve(prompt) 与 tool.execute(before) + tool.execute(after)。
	dual := v212BaseManifest()
	dual.Interceptors = []InterceptorDecl{
		{Hook: InterceptPromptSubmit, Phase: PhaseBefore},
		{Hook: InterceptModelContext, Phase: PhaseBefore},
		{Hook: InterceptContextCompact, Phase: PhaseBefore},
		{Hook: InterceptToolApprove, Phase: PhaseBefore},
		{Hook: InterceptToolApprove, Phase: PhasePrompt},
		{Hook: InterceptToolExecute, Phase: PhaseBefore},
		{Hook: InterceptToolExecute, Phase: PhaseAfter},
		{Hook: InterceptStepEnd, Phase: PhaseAfter},
	}
	rawDual, err := json.Marshal(dual)
	if err != nil {
		t.Fatalf("marshal dual manifest: %v", err)
	}
	if _, err := ParseManifest(rawDual); err != nil {
		t.Fatalf("ParseManifest valid dual-phase manifest failed: %v", err)
	}
	if err := dual.Validate(); err != nil {
		t.Fatalf("Validate valid dual-phase manifest failed: %v", err)
	}

	bothExec := v212BaseManifest()
	bothExec.Interceptors = []InterceptorDecl{{Hook: InterceptToolExecute, Phase: PhaseBoth}}
	rawBoth, _ := json.Marshal(bothExec)
	if _, err := ParseManifest(rawBoth); err != nil {
		t.Fatalf("ParseManifest tool.execute(both) failed: %v", err)
	}

	// 3. 非法 (hook, phase) 组合及展开重叠必须在 ParseManifest 与 Validate 双路径拒绝。
	badInterceptors := []struct {
		name  string
		decls []InterceptorDecl
	}{
		{"tool_approve_after", []InterceptorDecl{{Hook: InterceptToolApprove, Phase: PhaseAfter}}},
		{"tool_approve_both", []InterceptorDecl{{Hook: InterceptToolApprove, Phase: PhaseBoth}}},
		{"context_compact_after", []InterceptorDecl{{Hook: InterceptContextCompact, Phase: PhaseAfter}}},
		{"context_compact_both", []InterceptorDecl{{Hook: InterceptContextCompact, Phase: PhaseBoth}}},
		{"prompt_submit_after", []InterceptorDecl{{Hook: InterceptPromptSubmit, Phase: PhaseAfter}}},
		{"prompt_submit_both", []InterceptorDecl{{Hook: InterceptPromptSubmit, Phase: PhaseBoth}}},
		{"model_context_after", []InterceptorDecl{{Hook: InterceptModelContext, Phase: PhaseAfter}}},
		{"model_context_both", []InterceptorDecl{{Hook: InterceptModelContext, Phase: PhaseBoth}}},
		{"step_end_before", []InterceptorDecl{{Hook: InterceptStepEnd, Phase: PhaseBefore}}},
		{"step_end_both", []InterceptorDecl{{Hook: InterceptStepEnd, Phase: PhaseBoth}}},
		{"tool_execute_prompt", []InterceptorDecl{{Hook: InterceptToolExecute, Phase: PhasePrompt}}},
		{"dup_tool_approve_before", []InterceptorDecl{
			{Hook: InterceptToolApprove, Phase: PhaseBefore},
			{Hook: InterceptToolApprove, Phase: PhaseBefore},
		}},
		{"dup_tool_approve_prompt", []InterceptorDecl{
			{Hook: InterceptToolApprove, Phase: PhasePrompt},
			{Hook: InterceptToolApprove, Phase: PhasePrompt},
		}},
		{"overlap_exec_both_then_before", []InterceptorDecl{
			{Hook: InterceptToolExecute, Phase: PhaseBoth},
			{Hook: InterceptToolExecute, Phase: PhaseBefore},
		}},
		{"overlap_exec_both_then_after", []InterceptorDecl{
			{Hook: InterceptToolExecute, Phase: PhaseBoth},
			{Hook: InterceptToolExecute, Phase: PhaseAfter},
		}},
		{"overlap_exec_before_then_both", []InterceptorDecl{
			{Hook: InterceptToolExecute, Phase: PhaseBefore},
			{Hook: InterceptToolExecute, Phase: PhaseBoth},
		}},
		{"overlap_exec_after_then_both", []InterceptorDecl{
			{Hook: InterceptToolExecute, Phase: PhaseAfter},
			{Hook: InterceptToolExecute, Phase: PhaseBoth},
		}},
	}
	for _, tc := range badInterceptors {
		t.Run("manifest_"+tc.name, func(t *testing.T) {
			m := v212BaseManifest()
			m.Interceptors = tc.decls
			raw, err := json.Marshal(m)
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			if _, err := ParseManifest(raw); err == nil {
				t.Fatalf("ParseManifest must reject %s", tc.name)
			}
			if err := m.Validate(); err == nil {
				t.Fatalf("Validate must reject %s", tc.name)
			}
		})
	}

	// 4. DecodeHookInterceptRequest 必须严格按线态白名单放行与拒绝（线态禁止 PhaseBoth）。
	for _, h := range allHooks[:6] {
		for _, p := range allPhases[:4] {
			payload := json.RawMessage(`{"ok":true}`)
			if h == InterceptModelContext {
				payload = json.RawMessage(`{"sessionId":"s1"}`)
			}
			body, _ := json.Marshal(HookInterceptRequest{
				Hook:    h,
				Phase:   p,
				Payload: payload,
			})
			_, err := DecodeHookInterceptRequest(body)
			ok := wantWire[pair{h, p}]
			if ok && err != nil {
				t.Fatalf("DecodeHookInterceptRequest(%s, %s) failed: %v", h, p, err)
			}
			if !ok && err == nil {
				t.Fatalf("DecodeHookInterceptRequest(%s, %s) must fail", h, p)
			}
		}
	}

	// 5. manifest-v2.schema.json 同步收紧 $defs.interceptor 的精确 (hook, phase) oneOf 约束。
	schemaBytes, err := os.ReadFile("manifest-v2.schema.json")
	if err != nil {
		t.Fatalf("read manifest-v2.schema.json: %v", err)
	}
	if _, err := strictjson.Parse(schemaBytes, 24); err != nil {
		t.Fatalf("manifest-v2.schema.json invalid strict JSON: %v", err)
	}
	schemaText := string(schemaBytes)
	for _, tok := range []string{
		`"oneOf"`,
		`"context.compact"`,
		`"step.end"`,
		`"tool.approve"`,
		`"tool.execute"`,
	} {
		if !strings.Contains(schemaText, tok) {
			t.Fatalf("manifest-v2.schema.json missing %s", tok)
		}
	}
}
