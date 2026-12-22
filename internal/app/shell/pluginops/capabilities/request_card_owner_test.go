// request_card_owner_test.go 验证外部官方插件可裁决自己 Owner 会话上的非受限 request_card，仍严防跨插件与高敏审批越权。
package capabilities

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"testing"

	"plume/internal/app/state"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/session"
)

func TestResolvePluginUIRequestExternalOwnerAndProtectedGuard(t *testing.T) {
	a := &state.App{
		RT:    state.NewRuntime(state.RuntimeOptions{}),
		Views: map[string]*state.SessionView{},
	}
	defer a.RT.Close(0, nil, nil)
	a.RT.BindDispatch(func(fn func()) { fn() })
	a.AgentRuntime.Workflow.EnsureInit()
	a.ReplaceSessionList([]session.Summary{
		{ID: "sess-ops", Owner: "com.example.ops"},
		{ID: "sess-other", Owner: "com.acme.other"},
	})
	respCh := make(chan workflow.HumanResponse, 1)
	a.AgentRuntime.Approvals = []*state.PendingApproval{
		{
			Kind:        statewf.RequestKindQuestion,
			HumanRespCh: respCh,
			Req: agent.ApprovalRequest{
				ID:        "req-remote-run",
				SessionID: "sess-ops",
				ToolName:  "com.example.ops/remote_run",
			},
		},
		{
			Kind: statewf.RequestKindApproval,
			Req: agent.ApprovalRequest{
				ID:           "req-ops-esc",
				SessionID:    "sess-ops",
				MustAskHuman: true,
			},
		},
		{
			Kind: statewf.RequestKindQuestion,
			Req: agent.ApprovalRequest{
				ID:        "req-other",
				SessionID: "sess-other",
			},
		},
	}

	var resolvedAny bool
	st := NewSteward(StewardDeps{
		App: a,
		ResolveApproval: func(string, agent.ApprovalDecision) {
			resolvedAny = true
		},
	})
	ctx := context.Background()

	// 1. 跨插件裁决必须被拒绝。
	if _, err := st.ResolvePluginUIRequest(ctx, "com.evil.plug", "ext:com.evil.plug:card", "req-remote-run", "answer", json.RawMessage(`{"command":"whoami"}`)); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("expected cross-plugin rejection, got %v", err)
	}
	if _, err := st.ResolvePluginUIRequest(ctx, "com.example.ops", "ext:com.example.ops:card", "req-other", "decline", nil); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("expected cross-owner rejection, got %v", err)
	}
	// 2. 高敏 MustAskHuman 审批绝不允许经外部 request_card 放行。
	if _, err := st.ResolvePluginUIRequest(ctx, "com.example.ops", "ext:com.example.ops:card", "req-ops-esc", "answer", nil); !errors.Is(err, os.ErrPermission) || resolvedAny {
		t.Fatalf("expected MustAskHuman approval blocked, got err=%v resolvedAny=%v", err, resolvedAny)
	}
	// 3. 归属自身会话的自定义 human.request 可回传编辑后命令载荷。
	if _, err := st.ResolvePluginUIRequest(ctx, "com.example.ops", "ext:com.example.ops:card", "req-remote-run", "answer", json.RawMessage(`{"command":"ls -la","timeoutSec":30}`)); err != nil {
		t.Fatalf("expected owner resolve ok, got %v", err)
	}
	select {
	case resp := <-respCh:
		var reply struct {
			Answer map[string]any `json:"answer"`
		}
		if err := json.Unmarshal(resp.Payload, &reply); err != nil {
			t.Fatalf("unmarshal reply: %v", err)
		}
		if reply.Answer["command"] != "ls -la" {
			t.Fatalf("unexpected edited command payload: %s", string(resp.Payload))
		}
	default:
		t.Fatal("expected response delivered on HumanRespCh")
	}
}
