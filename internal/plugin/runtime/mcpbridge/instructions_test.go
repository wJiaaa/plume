// instructions_test.go 验证 MCP initialize 响应严格依据差集过滤后的真实暴露工具与资源协议动态生成说明，不硬编码假设引擎能力。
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
	"plume/internal/core/workspace/resources"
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

func fetchInitializeInstructions(t *testing.T, ep Endpoint) string {
	t.Helper()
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
	return rpcResp.Result.Instructions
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

	ins := fetchInitializeInstructions(t, ep)
	for _, want := range []string{"task", "stop_subagent", "spawn_session", "memory_search"} {
		if !strings.Contains(ins, want) {
			t.Fatalf("expected initialize instructions to mention %q, got %q", want, ins)
		}
	}

	// 当外部引擎已声明原生 subagents 时，动态说明不得再谎报 task / stop_subagent。
	epNoSub, ok, err := srv.BindTurn(TurnBinding{
		SessionID:   "sess-2",
		TurnID:      "turn-1",
		IsTopLevel:  true,
		NativeTools: []string{GroupFS, GroupShell, GroupSearch, GroupMonitor, GroupSubagents},
	})
	if err != nil || !ok {
		t.Fatalf("BindTurn without subagents failed: ok=%v err=%v", ok, err)
	}
	insNoSub := fetchInitializeInstructions(t, epNoSub)
	if strings.Contains(insNoSub, "task") || strings.Contains(insNoSub, "stop_subagent") {
		t.Fatalf("instructions must not mention filtered-out subagents tools: %q", insNoSub)
	}
	if !strings.Contains(insNoSub, "spawn_session") || !strings.Contains(insNoSub, "memory_search") {
		t.Fatalf("instructions missing remaining tools: %q", insNoSub)
	}
}

func TestInitializeInstructionsForPureResourceBridge(t *testing.T) {
	reg := agent.NewRegistry()
	reg.RegisterTool(stubBridgeTool{name: "read", ro: true})
	router := resources.NewRouter()
	if err := router.Register(&resources.FuncHandler{SchemeName: resources.SchemeSkill, Desc: "Skills"}); err != nil {
		t.Fatal(err)
	}

	srv := NewServer(ServerConfig{Registry: reg})
	defer func() { _ = srv.Close(context.Background()) }()

	ep, ok, err := srv.BindTurn(TurnBinding{
		SessionID:   "sess-res-only",
		TurnID:      "turn-1",
		IsTopLevel:  true,
		NativeTools: AllNativeToolGroups(),
		ToolCtx:     &agent.ToolContext{SessionID: "sess-res-only", Resources: router},
	})
	if err != nil || !ok || ep.ToolCount != 0 {
		t.Fatalf("expected pure-resource bridge BindTurn ok=true ToolCount=0, got ep=%+v ok=%v err=%v", ep, ok, err)
	}
	ins := fetchInitializeInstructions(t, ep)
	if !strings.Contains(ins, "skill://") {
		t.Fatalf("expected pure-resource bridge instructions to list skill://, got %q", ins)
	}
	if strings.Contains(ins, "sub-agents") || strings.Contains(ins, "documents") {
		t.Fatalf("pure-resource bridge instructions must not hardcode unavailable tools: %q", ins)
	}
}
