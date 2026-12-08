// instructions_test.go 验证 MCP initialize 响应包含按活跃回合工具集动态生成的宿主工具说明。
package mcpbridge

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"plume/internal/core/agent"
	"plume/internal/core/llm"
)

type stubBridgeTool struct {
	name string
	ro   bool
}

func (t stubBridgeTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{Name: t.name, Description: "stub " + t.name}
}
func (t stubBridgeTool) ReadOnly() bool { return t.ro }
func (t stubBridgeTool) Execute(_ context.Context, _ *agent.ToolContext, _ json.RawMessage) agent.ToolOutput {
	return agent.ToolOutput{Content: "ok"}
}

func TestInitializeReturnsDynamicToolInstructions(t *testing.T) {
	reg := agent.NewRegistry()
	reg.RegisterTool(stubBridgeTool{name: "task"})
	reg.RegisterTool(stubBridgeTool{name: "stop_subagent"})
	reg.RegisterTool(stubBridgeTool{name: "spawn_session"})
	reg.RegisterTool(stubBridgeTool{name: "memory_search", ro: true})

	srv := NewServer(ServerConfig{Registry: reg})
	defer func() { _ = srv.Close(context.Background()) }()

	ep, ok, err := srv.BindTurn(TurnBinding{
		SessionID:  "sess-1",
		TurnID:     "turn-1",
		IsTopLevel: true,
	})
	if err != nil || !ok {
		t.Fatalf("BindTurn failed: ok=%v err=%v", ok, err)
	}

	reqBody := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26"}}`
	httpReq, err := http.NewRequest(http.MethodPost, ep.URL, bytes.NewBufferString(reqBody))
	if err != nil {
		t.Fatal(err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	for k, v := range ep.Headers {
		httpReq.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(httpReq)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()

	var rpcResp struct {
		Result mcpInitializeResult `json:"result"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&rpcResp); err != nil {
		t.Fatal(err)
	}
	ins := rpcResp.Result.Instructions
	for _, want := range []string{"task", "stop_subagent", "spawn_session", "memory_search"} {
		if !strings.Contains(ins, want) {
			t.Fatalf("expected initialize instructions to mention %q, got %q", want, ins)
		}
	}
}
