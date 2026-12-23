package pluginapi

import (
	"encoding/json"
	"strings"
	"testing"
)

func v210BaseManifest() Manifest {
	return Manifest{
		ManifestVersion: ManifestVersion,
		ID:              "com.example.v210hooks",
		Version:         "1.0.0",
		DisplayName:     "V210 Hooks",
		API:             V2_10Range,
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

func TestV210ManifestVersionAndCapabilityGates(t *testing.T) {
	// 合法 v2.10 清单应支持 timeoutMs、tool.approve prompt 阶段及 3 个新事件。
	m := v210BaseManifest()
	m.Capabilities = []CapabilityGrant{{Name: CapSessionsRead}}
	m.Events = []EventHook{EventSessionWorkspaceChanged, EventTurnRecovered, EventAppQuitting}
	m.Interceptors = []InterceptorDecl{
		{Hook: InterceptPromptSubmit, Phase: PhaseBefore, Order: 0, TimeoutMs: 65000},
		{Hook: InterceptToolApprove, Phase: PhasePrompt, Order: 0, TimeoutMs: 65000},
	}
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatalf("marshal valid v2.10 manifest: %v", err)
	}
	parsed, err := ParseManifest(raw)
	if err != nil {
		t.Fatalf("ParseManifest valid v2.10 failed: %v", err)
	}
	if len(parsed.Interceptors) != 2 || parsed.Interceptors[0].TimeoutMs != 65000 || parsed.Interceptors[1].Phase != PhasePrompt {
		t.Fatalf("unexpected parsed interceptors: %+v", parsed.Interceptors)
	}

	// 低版本清单（v2.9）使用 v2.10 新字段与新事件必须被拒绝。
	badCases := []struct {
		name   string
		mutate func(*Manifest)
	}{
		{"v29_timeout", func(x *Manifest) {
			x.API = V2_9Range
			x.Interceptors = []InterceptorDecl{{Hook: InterceptPromptSubmit, Phase: PhaseBefore, TimeoutMs: 5000}}
		}},
		{"v29_prompt_phase", func(x *Manifest) {
			x.API = V2_9Range
			x.Interceptors = []InterceptorDecl{{Hook: InterceptToolApprove, Phase: PhasePrompt}}
		}},
		{"v29_workspace_changed", func(x *Manifest) {
			x.API = V2_9Range
			x.Capabilities = []CapabilityGrant{{Name: CapSessionsRead}}
			x.Events = []EventHook{EventSessionWorkspaceChanged}
		}},
		{"v29_turn_recovered", func(x *Manifest) {
			x.API = V2_9Range
			x.Capabilities = []CapabilityGrant{{Name: CapSessionsRead}}
			x.Events = []EventHook{EventTurnRecovered}
		}},
		{"v29_app_quitting", func(x *Manifest) {
			x.API = V2_9Range
			x.Events = []EventHook{EventAppQuitting}
		}},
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
		{"turn_recovered_missing_cap", func(x *Manifest) {
			x.Events = []EventHook{EventTurnRecovered}
		}},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			cm := v210BaseManifest()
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

func TestV210HookEventsAndInterceptDecode(t *testing.T) {
	// app.quitting 允许省略 sessionId。
	if err := (HookEvent{Name: EventAppQuitting, EventID: "ev-quit-1"}).Validate(); err != nil {
		t.Fatalf("app.quitting should be valid without sessionId: %v", err)
	}
	// turn.recovered 要求有效 sessionId 与 turnId，且禁止携带 outcome/error。
	recEv := HookEvent{
		Name:      EventTurnRecovered,
		EventID:   "ev-rec-1",
		SessionID: "sess-1",
		TurnID:    "turn-1",
		Payload:   json.RawMessage(`{"stopReason":"interrupted","cwd":"/tmp/demo","permissionMode":"ask"}`),
	}
	if err := recEv.Validate(); err != nil {
		t.Fatalf("turn.recovered validate failed: %v", err)
	}
	recPayload, err := DecodeTurnRecoveredPayload(recEv)
	if err != nil || recPayload.StopReason != "interrupted" || recPayload.CWD != "/tmp/demo" || recPayload.PermissionMode != "ask" {
		t.Fatalf("unexpected TurnRecoveredPayload: %+v err=%v", recPayload, err)
	}
	badRec := recEv
	badRec.Outcome = OutcomeFailed
	if err := badRec.Validate(); err == nil {
		t.Fatal("turn.recovered with outcome must fail")
	}

	// turn.finished 附加 stopReason 仅允许 stopReason 字段。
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

	// session.workspace_changed 载荷校验。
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

	// session.deleted 目录快照解码。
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

	// hook.intercept 线解码允许 tool.approve + prompt，拒绝其他 hook + prompt。
	if _, err := DecodeHookInterceptRequest(json.RawMessage(`{"hook":"tool.approve","phase":"prompt","payload":{"tool":"bash"}}`)); err != nil {
		t.Fatalf("tool.approve prompt wire decode failed: %v", err)
	}
	if _, err := DecodeHookInterceptRequest(json.RawMessage(`{"hook":"tool.execute","phase":"prompt","payload":{"tool":"bash"}}`)); err == nil {
		t.Fatal("tool.execute prompt wire decode must fail")
	}
}
