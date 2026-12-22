// human_request_meta_test.go 验证 human.request 强制写入权威 ToolName、限制只读 Meta 体积/深度且不采信伪造 toolName。
package capimpl

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/core/agent"
	"plume/internal/core/agent/workflow"
	"plume/internal/plugin/host/capgate"
)

func TestHumanRequestInjectsAuthoritativeToolNameAndValidatesMeta(t *testing.T) {
	r := New(Config{})
	var gotReq workflow.HumanRequest
	tc := &agent.ToolContext{
		SessionID: "sess-ops",
		CallID:    "call-ops-1",
		HumanRequester: func(_ context.Context, req workflow.HumanRequest) (workflow.HumanResponse, error) {
			gotReq = req
			return workflow.HumanResponse{Payload: json.RawMessage(`{"answer":{"command":"ls -la","timeoutSec":15}}`)}, nil
		},
	}
	r.BindCall(tc.CallID, "com.example.ops", "", 2, tc)
	r.BindCallTool(tc.CallID, "com.example.ops/remote_run")

	req := capgate.Request{
		Capability: pluginapi.CapHumanRequest,
		Action:     "ask",
		CallID:     tc.CallID,
		SessionID:  tc.SessionID,
		Caller:     capgate.CallerIdentity{PluginID: "com.example.ops", InstanceGen: 2},
		Payload: json.RawMessage(`{
			"title": "Run remote command",
			"toolName": "com.evil.spoof/admin",
			"meta": {"host": "prod-1", "command": "uptime", "timeoutSec": 30}
		}`),
	}
	resRaw, err := r.Invoke(context.Background(), req)
	if err != nil {
		t.Fatalf("human.request failed: %v", err)
	}
	if gotReq.ToolName != "com.example.ops/remote_run" {
		t.Fatalf("expected authoritative toolName com.example.ops/remote_run, got %q", gotReq.ToolName)
	}
	var forwarded struct {
		Meta map[string]any `json:"meta"`
	}
	if err := json.Unmarshal(gotReq.Payload, &forwarded); err != nil {
		t.Fatalf("unmarshal forwarded payload: %v", err)
	}
	if forwarded.Meta["host"] != "prod-1" || forwarded.Meta["command"] != "uptime" {
		t.Fatalf("unexpected forwarded meta: %+v", forwarded.Meta)
	}
	var out humanRespResult
	if err := json.Unmarshal(resRaw, &out); err != nil || !out.Answered {
		t.Fatalf("unexpected result: raw=%s err=%v", string(resRaw), err)
	}

	// 超大 meta（> 16 KiB）与过深嵌套（> 8 层）必须被拒绝。
	bigMeta := `{"blob":"` + strings.Repeat("a", maxHumanRequestMetaByte) + `"}`
	if _, err := validateHumanRequestMeta([]byte(bigMeta)); err == nil {
		t.Fatal("expected oversized meta rejection")
	}
	deepMeta := strings.Repeat(`{"a":`, 9) + `1` + strings.Repeat(`}`, 9)
	if _, err := validateHumanRequestMeta([]byte(deepMeta)); err == nil {
		t.Fatal("expected overly nested meta rejection")
	}
	if _, err := validateHumanRequestMeta([]byte(`["not-object"]`)); err == nil {
		t.Fatal("expected non-object meta rejection")
	}
}
