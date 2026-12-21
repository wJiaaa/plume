// v21_engine_ext_test.go 验证 PR-4 向后兼容的引擎扩展字段解码与边界拦截。
package pluginapi

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestDecodeEngineModelsRequestWithCWD(t *testing.T) {
	req, err := DecodeEngineModelsRequest(json.RawMessage(`{"engineId":"codex","cwd":"/repo/app"}`))
	if err != nil || req.EngineID != "codex" || req.CWD != "/repo/app" {
		t.Fatalf("unexpected decoded models req: %+v err=%v", req, err)
	}
	if _, err := DecodeEngineModelsRequest(json.RawMessage(`{"cwd":"bad\u0000path"}`)); err == nil {
		t.Fatal("expected NUL cwd rejected")
	}
	if _, err := DecodeEngineModelsRequest(json.RawMessage(`{"cwd":"` + strings.Repeat("a", 4097) + `"}`)); err == nil {
		t.Fatal("expected oversized cwd rejected")
	}
}

func TestDecodeEngineTurnRequestExtensionsAndWarningEvent(t *testing.T) {
	raw := json.RawMessage(`{
		"turnId":"t-1","sessionId":"s-1","engineId":"codex",
		"cwd":"/repo","extraRoots":["/shared/lib","/shared/docs"],
		"action":"fork","keepTurns":3,"sourceSessionId":"s-parent"
	}`)
	req, err := DecodeEngineTurnRequest(raw)
	if err != nil {
		t.Fatalf("DecodeEngineTurnRequest failed: %v", err)
	}
	if len(req.ExtraRoots) != 2 || req.KeepTurns != 3 || req.SourceSessionID != "s-parent" || req.Action != "fork" {
		t.Fatalf("unexpected decoded fields: %+v", req)
	}

	if _, err := DecodeEngineTurnRequest(json.RawMessage(`{"turnId":"t-2","sessionId":"s-1","engineId":"codex","action":"revert","keepTurns":1}`)); err != nil {
		t.Fatalf("revert action should be accepted: %v", err)
	}
	for _, bad := range []string{
		`{"turnId":"t-1","sessionId":"s-1","engineId":"codex","keepTurns":-1}`,
		`{"turnId":"t-1","sessionId":"s-1","engineId":"codex","keepTurns":1}`,
		`{"turnId":"t-1","sessionId":"s-1","engineId":"codex","extraRoots":[""]}`,
		`{"turnId":"t-1","sessionId":"s-1","engineId":"codex","sourceSessionId":"bad\u0000id"}`,
		`{"turnId":"t-1","sessionId":"s-1","engineId":"codex","sourceSessionId":"s-parent"}`,
		`{"turnId":"t-1","sessionId":"s-1","engineId":"codex","action":"fork"}`,
		`{"turnId":"t-1","sessionId":"s-1","engineId":"codex","action":"fork","sourceSessionId":"s-1"}`,
		`{"turnId":"t-1","sessionId":"s-1","engineId":"codex","action":"revert","sourceSessionId":"s-parent"}`,
	} {
		if _, err := DecodeEngineTurnRequest(json.RawMessage(bad)); err == nil {
			t.Fatalf("expected invalid request rejected: %s", bad)
		}
	}

	ev, err := DecodeEngineTurnEvent(json.RawMessage(`{"turnId":"t-1","sessionId":"s-1","kind":"warning","text":"Model rerouted"}`))
	if err != nil || ev.Kind != "warning" || ev.Text != "Model rerouted" {
		t.Fatalf("warning event should decode cleanly: %+v err=%v", ev, err)
	}

	if !ValidEngineTurnEventKind("reset") {
		t.Fatal("expected reset event kind valid")
	}
	resetEv, err := DecodeEngineTurnEvent(json.RawMessage(`{"turnId":"t-1","sessionId":"s-1","kind":"reset"}`))
	if err != nil || resetEv.Kind != "reset" || resetEv.TurnID != "t-1" || resetEv.SessionID != "s-1" {
		t.Fatalf("reset event should decode cleanly: %+v err=%v", resetEv, err)
	}
}
