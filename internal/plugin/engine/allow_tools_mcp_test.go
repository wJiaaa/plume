// allow_tools_mcp_test.go 验证外部引擎在 BindTurnMCP 前执行 model.context、多插件单向交集收紧（含空集）及 MCP 提示词一致过滤。
package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/core/agent"
	"plume/internal/core/llm"
	"plume/internal/core/workspace"
	"plume/internal/plugin/runtime/mcpbridge"
)

type engineAllowStubTool struct {
	name     string
	readOnly bool
	exec     func(ctx context.Context, tc *agent.ToolContext, in json.RawMessage) agent.ToolOutput
}

func (t *engineAllowStubTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{Name: t.name, Description: t.name}
}
func (t *engineAllowStubTool) ReadOnly() bool { return t.readOnly }
func (t *engineAllowStubTool) Execute(ctx context.Context, tc *agent.ToolContext, in json.RawMessage) agent.ToolOutput {
	if t.exec != nil {
		return t.exec(ctx, tc, in)
	}
	return agent.ToolOutput{Content: "ok"}
}

type allowToolsTestRunner struct {
	*testRunner
	onBindMCP func(tc *agent.ToolContext)
}

func (r *allowToolsTestRunner) BindTurnMCPBridge(sessionID, turnID, pluginID string, instanceGen uint64, isTopLevel, readOnly, planMode bool, nativeTools []string, tc *agent.ToolContext) (pluginapi.EngineMCPServer, bool, error) {
	if r.onBindMCP != nil {
		r.onBindMCP(tc)
	}
	return r.testRunner.BindTurnMCPBridge(sessionID, turnID, pluginID, instanceGen, isTopLevel, readOnly, planMode, nativeTools, tc)
}

func TestExternalEngineModelContextAllowToolsOrderingPromptAndMCP(t *testing.T) {
	reg := agent.NewRegistry()
	reg.RegisterTool(&engineAllowStubTool{name: "alpha_tool", readOnly: true})
	reg.RegisterTool(&engineAllowStubTool{name: "beta_tool", readOnly: true})
	reg.RegisterTool(&engineAllowStubTool{name: "gamma_write", readOnly: false})

	var (
		order      []string
		p1SawTools []string
		p2SawTools []string
		sawTurnID  string
	)
	reg.RegisterPluginHook("vendor.p1", agent.Hook{
		Name:  "narrow-1",
		Order: 10,
		TransformModelContext: func(_ context.Context, in agent.ModelContextInput) (agent.ModelContextResult, error) {
			order = append(order, "model.context:p1")
			sawTurnID = in.TurnID
			p1SawTools = append([]string(nil), in.ToolNames...)
			allow := []string{"alpha_tool", "beta_tool"}
			return agent.ModelContextResult{AllowTools: &allow}, nil
		},
	})
	reg.RegisterPluginHook("vendor.p2", agent.Hook{
		Name:  "narrow-2",
		Order: 20,
		TransformModelContext: func(_ context.Context, in agent.ModelContextInput) (agent.ModelContextResult, error) {
			order = append(order, "model.context:p2")
			p2SawTools = append([]string(nil), in.ToolNames...)
			// 试图重新放开已被 p1 裁掉的 gamma_write，必须被交集拒绝，仅保留 alpha_tool。
			allow := []string{"alpha_tool", "gamma_write"}
			return agent.ModelContextResult{AllowTools: &allow}, nil
		},
	})

	k := agent.NewKernel(nil, reg)
	var boundHasLimit bool
	var boundAllowed map[string]struct{}
	baseRunner := newTestRunner()
	baseRunner.enableMCP = true
	baseRunner.onRun = func(_ context.Context, _ string, req pluginapi.EngineTurnRequest, onEvent func(pluginapi.EngineTurnEvent)) (pluginapi.EngineTurnResult, error) {
		if !strings.Contains(req.SystemPromptAppend, "alpha_tool") ||
			strings.Contains(req.SystemPromptAppend, "beta_tool") ||
			strings.Contains(req.SystemPromptAppend, "gamma_write") {
			t.Errorf("SystemPromptAppend MCP tools list did not match narrowed allowTools: %q", req.SystemPromptAppend)
		}
		onEvent(pluginapi.EngineTurnEvent{Kind: "text", Text: "ok"})
		return pluginapi.EngineTurnResult{StopReason: "done"}, nil
	}
	runner := &allowToolsTestRunner{
		testRunner: baseRunner,
		onBindMCP: func(tc *agent.ToolContext) {
			order = append(order, "bind.mcp")
			if tc != nil {
				boundHasLimit = tc.HasStepToolLimit
				boundAllowed = tc.StepAllowedTools
			}
		},
	}

	eng := NewPluginTurnEngine(PluginEngineConfig{
		AgentID:      "eng-a",
		Runner:       runner,
		NativeTools:  []string{},
		Capabilities: pluginapi.EngineCapabilities{MCPBridge: true},
	})
	_, err := eng.RunTurn(context.Background(), k, agent.TurnRequest{
		SessionID: "sess-eng-allow",
		Text:      "hello",
		Scope:     workspace.Scope{CWD: t.TempDir()},
	}, agent.TurnCallbacks{})
	if err != nil {
		t.Fatalf("RunTurn failed: %v", err)
	}

	// 1. model.context 必须在 BindTurnMCP 之前执行且透传非空 TurnID。
	if len(order) != 3 || order[0] != "model.context:p1" || order[1] != "model.context:p2" || order[2] != "bind.mcp" {
		t.Fatalf("expected model.context before bind.mcp, got order=%v", order)
	}
	if strings.TrimSpace(sawTurnID) == "" {
		t.Fatal("expected non-empty TurnID forwarded to ModelContextInput")
	}
	if len(p1SawTools) != 3 || len(p2SawTools) != 2 {
		t.Fatalf("unexpected ToolNames seen by plugins: p1=%v p2=%v", p1SawTools, p2SawTools)
	}
	// 2. BindTurnMCP 收到的 ToolContext 必须已冻结交集 {alpha_tool}，绝不包含 gamma_write 或 beta_tool。
	if !boundHasLimit || len(boundAllowed) != 1 {
		t.Fatalf("expected bound ToolContext StepAllowedTools={alpha_tool}, got hasLimit=%v allowed=%v", boundHasLimit, boundAllowed)
	}
	if _, ok := boundAllowed["alpha_tool"]; !ok {
		t.Fatalf("expected alpha_tool in boundAllowed, got %v", boundAllowed)
	}
}

func TestExternalEngineModelContextExplicitEmptyAllowTools(t *testing.T) {
	reg := agent.NewRegistry()
	reg.RegisterTool(&engineAllowStubTool{name: "alpha_tool", readOnly: true})
	reg.RegisterPluginHook("vendor.denyall", agent.Hook{
		Name: "deny-all-tools",
		TransformModelContext: func(_ context.Context, _ agent.ModelContextInput) (agent.ModelContextResult, error) {
			empty := []string{}
			return agent.ModelContextResult{AllowTools: &empty}, nil
		},
	})
	k := agent.NewKernel(nil, reg)
	_, allowed, hasLimit := PrepareExternalModelContext(k, agent.TurnRequest{SessionID: "s-empty"}, false, []string{"alpha_tool"})
	if !hasLimit || len(allowed) != 0 {
		t.Fatalf("explicit empty allowTools must yield hasLimit=true & empty set, got hasLimit=%v allowed=%v", hasLimit, allowed)
	}
	prompt := AppendMCPToolsPromptWithLimit("", k, agent.TurnRequest{SessionID: "s-empty"}, false, false, true, []string{}, allowed, hasLimit)
	if prompt != "" {
		t.Fatalf("explicit empty allowTools must suppress MCP tools prompt, got %q", prompt)
	}
}

type realMCPEngineRunner struct {
	*testRunner
	srv *mcpbridge.Server
}

func (r *realMCPEngineRunner) BindTurnMCPBridge(sessionID, turnID, pluginID string, instanceGen uint64, isTopLevel, readOnly, planMode bool, nativeTools []string, tc *agent.ToolContext) (pluginapi.EngineMCPServer, bool, error) {
	ep, ok, err := r.srv.BindTurn(mcpbridge.TurnBinding{
		SessionID:   sessionID,
		TurnID:      turnID,
		PluginID:    pluginID,
		InstanceGen: instanceGen,
		NativeTools: nativeTools,
		IsTopLevel:  isTopLevel,
		ReadOnly:    readOnly,
		PlanMode:    planMode,
		ToolCtx:     tc,
	})
	if err != nil || !ok {
		return pluginapi.EngineMCPServer{}, ok, err
	}
	return pluginapi.EngineMCPServer{Name: ep.Name, URL: ep.URL, Headers: ep.Headers}, true, nil
}

func (r *realMCPEngineRunner) UnbindTurnMCPBridge(sessionID, turnID string) {
	r.srv.UnbindTurn(sessionID, turnID)
}

func (r *realMCPEngineRunner) TurnToolSession(sessionID, turnID string) *mcpbridge.ToolSession {
	return r.srv.TurnToolSession(sessionID, turnID)
}

func postEngineMCP(t *testing.T, srv pluginapi.EngineMCPServer, body map[string]any) (hasRPCError bool, callIsError bool, tools []string) {
	t.Helper()
	rawReq, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequest(http.MethodPost, srv.URL, bytes.NewReader(rawReq))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range srv.Headers {
		req.Header.Set(k, v)
	}
	cli := &http.Client{Transport: &http.Transport{Proxy: nil}}
	resp, err := cli.Do(req)
	if err != nil {
		t.Fatalf("MCP HTTP request failed: %v", err)
	}
	defer resp.Body.Close()
	rawResp, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	var env struct {
		Result json.RawMessage `json:"result"`
		Error  *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rawResp, &env); err != nil {
		t.Fatalf("decode MCP JSON-RPC %s: %v", rawResp, err)
	}
	if env.Error != nil {
		return true, false, nil
	}
	if body["method"] == "tools/list" {
		var listRes struct {
			Tools []struct {
				Name string `json:"name"`
			} `json:"tools"`
		}
		if err := json.Unmarshal(env.Result, &listRes); err != nil {
			t.Fatalf("decode tools/list: %v", err)
		}
		for _, item := range listRes.Tools {
			tools = append(tools, item.Name)
		}
		return false, false, tools
	}
	var callRes struct {
		IsError bool `json:"isError"`
	}
	_ = json.Unmarshal(env.Result, &callRes)
	return false, callRes.IsError, nil
}

func TestExternalEnginePlanUnlockAndAllowToolsInteraction(t *testing.T) {
	t.Run("planning round stays read-only after submit_plan and writable continuation enforces allowTools", func(t *testing.T) {
		reg := agent.NewRegistry()
		reg.RegisterTool(&engineAllowStubTool{name: "alpha_read", readOnly: true})
		reg.RegisterTool(&engineAllowStubTool{
			name: "submit_plan",
			exec: func(_ context.Context, tc *agent.ToolContext, _ json.RawMessage) agent.ToolOutput {
				if tc != nil && tc.OnPlanApproved != nil {
					tc.OnPlanApproved(true)
				}
				return agent.ToolOutput{Content: "Plan approved."}
			},
		})
		reg.RegisterTool(&engineAllowStubTool{name: "allowed_write", readOnly: false})
		reg.RegisterTool(&engineAllowStubTool{name: "excluded_write", readOnly: false})

		var sawTurnIDs []string
		var sawToolNamesByRound [][]string
		reg.RegisterPluginHook("vendor.plan-allow", agent.Hook{
			Name: "allow-subset",
			TransformModelContext: func(_ context.Context, in agent.ModelContextInput) (agent.ModelContextResult, error) {
				sawTurnIDs = append(sawTurnIDs, in.TurnID)
				sawToolNamesByRound = append(sawToolNamesByRound, append([]string(nil), in.ToolNames...))
				allow := []string{"alpha_read", "submit_plan", "allowed_write"}
				return agent.ModelContextResult{AllowTools: &allow}, nil
			},
		})

		k := agent.NewKernel(nil, reg)
		mcpSrv := mcpbridge.NewServer(mcpbridge.ServerConfig{Registry: reg})
		defer func() { _ = mcpSrv.Close(context.Background()) }()

		base := newTestRunner()
		base.onRun = func(_ context.Context, _ string, req pluginapi.EngineTurnRequest, onEvent func(pluginapi.EngineTurnEvent)) (pluginapi.EngineTurnResult, error) {
			if len(req.MCPServers) != 1 {
				t.Fatalf("expected 1 bound MCP server, got %d", len(req.MCPServers))
			}
			mcpEP := req.MCPServers[0]
			if req.Continue {
				// 第二轮可写续跑回合：allowTools 放行的 allowed_write 开放可执行；excluded_write 仍被阻断。
				rpcErr, _, contTools := postEngineMCP(t, mcpEP, map[string]any{"jsonrpc": "2.0", "id": 10, "method": "tools/list"})
				if rpcErr || !slices.Contains(contTools, "allowed_write") || slices.Contains(contTools, "excluded_write") {
					t.Fatalf("continuation tools/list must expose allowed_write and exclude excluded_write, got err=%v tools=%v", rpcErr, contTools)
				}
				rpcErr, callErr, _ := postEngineMCP(t, mcpEP, map[string]any{
					"jsonrpc": "2.0", "id": 11, "method": "tools/call",
					"params": map[string]any{"name": "allowed_write", "arguments": map[string]any{}},
				})
				if rpcErr || callErr {
					t.Fatalf("allowed_write in allowTools must succeed in continuation round: rpcErr=%v callErr=%v", rpcErr, callErr)
				}
				rpcErr, callErr, _ = postEngineMCP(t, mcpEP, map[string]any{
					"jsonrpc": "2.0", "id": 12, "method": "tools/call",
					"params": map[string]any{"name": "excluded_write", "arguments": map[string]any{}},
				})
				if !rpcErr && !callErr {
					t.Fatal("excluded_write outside allowTools must remain blocked in continuation round")
				}
				onEvent(pluginapi.EngineTurnEvent{Kind: "text", Text: "continued"})
				return pluginapi.EngineTurnResult{StopReason: "done"}, nil
			}

			// 1. 规划回合批准 Plan 前：受 effReadOnly 保护，tools/list 不含写工具，调用 allowed_write 被拒。
			rpcErr, _, beforeTools := postEngineMCP(t, mcpEP, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list"})
			if rpcErr || slices.Contains(beforeTools, "allowed_write") || slices.Contains(beforeTools, "excluded_write") {
				t.Fatalf("pre-approval tools/list must hide write tools, got err=%v tools=%v", rpcErr, beforeTools)
			}
			rpcErr, callErr, _ := postEngineMCP(t, mcpEP, map[string]any{
				"jsonrpc": "2.0", "id": 2, "method": "tools/call",
				"params": map[string]any{"name": "allowed_write", "arguments": map[string]any{}},
			})
			if !rpcErr && !callErr {
				t.Fatal("allowed_write must stay blocked before submit_plan approval")
			}

			// 2. 规划回合调用 submit_plan 触发同会话批准。
			rpcErr, callErr, _ = postEngineMCP(t, mcpEP, map[string]any{
				"jsonrpc": "2.0", "id": 3, "method": "tools/call",
				"params": map[string]any{"name": "submit_plan", "arguments": map[string]any{}},
			})
			if rpcErr || callErr {
				t.Fatalf("submit_plan failed: rpcErr=%v callErr=%v", rpcErr, callErr)
			}

			// 3. 仍在规划回合内（尚未进入可写续跑与 FileObserver）：写工具必须继续隐藏并被拒。
			rpcErr, _, afterTools := postEngineMCP(t, mcpEP, map[string]any{"jsonrpc": "2.0", "id": 4, "method": "tools/list"})
			if rpcErr || slices.Contains(afterTools, "allowed_write") || slices.Contains(afterTools, "excluded_write") {
				t.Fatalf("planning round must keep write tools hidden until continuation round, got err=%v tools=%v", rpcErr, afterTools)
			}
			rpcErr, callErr, _ = postEngineMCP(t, mcpEP, map[string]any{
				"jsonrpc": "2.0", "id": 5, "method": "tools/call",
				"params": map[string]any{"name": "allowed_write", "arguments": map[string]any{}},
			})
			if !rpcErr && !callErr {
				t.Fatal("allowed_write must remain blocked during planning round before continuation rebind")
			}

			onEvent(pluginapi.EngineTurnEvent{Kind: "text", Text: "plan-ok"})
			return pluginapi.EngineTurnResult{StopReason: "done"}, nil
		}

		runner := &realMCPEngineRunner{testRunner: base, srv: mcpSrv}
		eng := NewPluginTurnEngine(PluginEngineConfig{
			AgentID:      "eng-a",
			Runner:       runner,
			NativeTools:  []string{},
			Capabilities: pluginapi.EngineCapabilities{MCPBridge: true},
		})
		_, err := eng.RunTurn(context.Background(), k, agent.TurnRequest{
			SessionID: "sess-plan-allow",
			TurnID:    "turn-plan-99",
			Text:      "plan please",
			Scope:     workspace.Scope{CWD: t.TempDir()},
			Prompt:    agent.PromptConfig{ReadOnly: true},
		}, agent.TurnCallbacks{})
		if err != nil {
			t.Fatalf("RunTurn failed: %v", err)
		}
		if len(sawTurnIDs) != 2 {
			t.Fatalf("expected 2 model.context rounds (plan + continuation), got %v", sawTurnIDs)
		}
		if sawTurnIDs[0] != "turn-plan-99" {
			t.Fatalf("expected round-1 TurnID=turn-plan-99 in ModelContextInput, got %q", sawTurnIDs[0])
		}
		if sawTurnIDs[1] == "" || sawTurnIDs[1] == "turn-plan-99" {
			t.Fatalf("expected fresh non-empty continuation TurnID in round 2, got %q", sawTurnIDs[1])
		}
		if slices.Contains(sawToolNamesByRound[0], "allowed_write") {
			t.Fatalf("planning round baseline must stay strictly read-only without write tools, got %v", sawToolNamesByRound[0])
		}
		if !slices.Contains(sawToolNamesByRound[1], "allowed_write") {
			t.Fatalf("writable continuation round baseline must include allowed_write, got %v", sawToolNamesByRound[1])
		}
	})

	t.Run("permanent SessionReadOnly never includes write tools in baseline and never unlocks", func(t *testing.T) {
		reg := agent.NewRegistry()
		reg.RegisterTool(&engineAllowStubTool{name: "alpha_read", readOnly: true})
		reg.RegisterTool(&engineAllowStubTool{
			name: "submit_plan",
			exec: func(_ context.Context, tc *agent.ToolContext, _ json.RawMessage) agent.ToolOutput {
				if tc != nil && tc.OnPlanApproved != nil {
					tc.OnPlanApproved(true)
				}
				return agent.ToolOutput{Content: "Plan approved."}
			},
		})
		reg.RegisterTool(&engineAllowStubTool{name: "allowed_write", readOnly: false})
		reg.RegisterPluginHook("vendor.readonly-session", agent.Hook{
			Name:            "perm-ro",
			SessionReadOnly: func(string) bool { return true },
		})

		var sawTurnID string
		var sawToolNames []string
		reg.RegisterPluginHook("vendor.allow-write", agent.Hook{
			Name: "try-allow-write",
			TransformModelContext: func(_ context.Context, in agent.ModelContextInput) (agent.ModelContextResult, error) {
				sawTurnID = in.TurnID
				sawToolNames = append([]string(nil), in.ToolNames...)
				allow := []string{"alpha_read", "submit_plan", "allowed_write"}
				return agent.ModelContextResult{AllowTools: &allow}, nil
			},
		})

		k := agent.NewKernel(nil, reg)
		mcpSrv := mcpbridge.NewServer(mcpbridge.ServerConfig{Registry: reg})
		defer func() { _ = mcpSrv.Close(context.Background()) }()

		base := newTestRunner()
		base.onRun = func(_ context.Context, _ string, req pluginapi.EngineTurnRequest, onEvent func(pluginapi.EngineTurnEvent)) (pluginapi.EngineTurnResult, error) {
			if len(req.MCPServers) != 1 {
				t.Fatalf("expected 1 bound MCP server, got %d", len(req.MCPServers))
			}
			rpcErr, _, tools := postEngineMCP(t, req.MCPServers[0], map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list"})
			if rpcErr || slices.Contains(tools, "allowed_write") || slices.Contains(tools, "submit_plan") {
				t.Fatalf("permanent SessionReadOnly must never expose write or submit_plan tools, got err=%v tools=%v", rpcErr, tools)
			}
			rpcErr, callErr, _ := postEngineMCP(t, req.MCPServers[0], map[string]any{
				"jsonrpc": "2.0", "id": 2, "method": "tools/call",
				"params": map[string]any{"name": "submit_plan", "arguments": map[string]any{}},
			})
			if !rpcErr && !callErr {
				t.Fatal("permanent SessionReadOnly must block submit_plan unlock attempt")
			}
			rpcErr, callErr, _ = postEngineMCP(t, req.MCPServers[0], map[string]any{
				"jsonrpc": "2.0", "id": 3, "method": "tools/call",
				"params": map[string]any{"name": "allowed_write", "arguments": map[string]any{}},
			})
			if !rpcErr && !callErr {
				t.Fatal("permanent SessionReadOnly must keep allowed_write blocked")
			}
			onEvent(pluginapi.EngineTurnEvent{Kind: "text", Text: "ro-ok"})
			return pluginapi.EngineTurnResult{StopReason: "done"}, nil
		}

		runner := &realMCPEngineRunner{testRunner: base, srv: mcpSrv}
		eng := NewPluginTurnEngine(PluginEngineConfig{
			AgentID:      "eng-a",
			Runner:       runner,
			NativeTools:  []string{},
			Capabilities: pluginapi.EngineCapabilities{MCPBridge: true},
		})
		_, err := eng.RunTurn(context.Background(), k, agent.TurnRequest{
			SessionID: "sess-perm-ro",
			TurnID:    "turn-ro-1",
			Text:      "read only",
			Scope:     workspace.Scope{CWD: t.TempDir()},
			Prompt:    agent.PromptConfig{ReadOnly: true},
		}, agent.TurnCallbacks{})
		if err != nil {
			t.Fatalf("RunTurn failed: %v", err)
		}
		if sawTurnID != "turn-ro-1" {
			t.Fatalf("expected TurnID=turn-ro-1 in ModelContextInput, got %q", sawTurnID)
		}
		if slices.Contains(sawToolNames, "allowed_write") || slices.Contains(sawToolNames, "submit_plan") {
			t.Fatalf("permanent SessionReadOnly baseline must NOT include write or submit_plan tools, got %v", sawToolNames)
		}
	})
}

func TestExternalEngineRoleToolCeilingAppliesAllowDenyAndEmptySet(t *testing.T) {
	reg := agent.NewRegistry()
	reg.RegisterTool(&engineAllowStubTool{name: "alpha_tool", readOnly: true})
	reg.RegisterTool(&engineAllowStubTool{name: "beta_tool", readOnly: true})
	reg.RegisterTool(&engineAllowStubTool{name: "gamma_write", readOnly: false})
	k := agent.NewKernel(nil, reg)

	// 1. Role.AllowTools + Role.DenyTools 组合收紧：外部 CLI mcpbridge 仅暴露交集并拒绝越权调用。
	allowSubset := []string{"alpha_tool", "beta_tool"}
	roleSubset := &agent.RoleBinding{
		ID:         "auditor",
		Duty:       "Audit only with alpha_tool.",
		AllowTools: &allowSubset,
		DenyTools:  []string{"beta_tool"},
	}
	_, allowed, hasLimit := PrepareExternalModelContext(k, agent.TurnRequest{
		SessionID: "sess-role-subset",
		Prompt:    agent.PromptConfig{Role: roleSubset},
	}, false, []string{"alpha_tool", "beta_tool", "gamma_write"})
	if !hasLimit || len(allowed) != 1 {
		t.Fatalf("expected role ceiling {alpha_tool}, got hasLimit=%v allowed=%v", hasLimit, allowed)
	}
	if _, ok := allowed["alpha_tool"]; !ok {
		t.Fatalf("expected alpha_tool in role ceiling, got %v", allowed)
	}

	mcpSrv := mcpbridge.NewServer(mcpbridge.ServerConfig{Registry: reg, ToolExecutor: k.ExecuteExternalTool})
	defer func() { _ = mcpSrv.Close(context.Background()) }()
	base := newTestRunner()
	base.onRun = func(_ context.Context, _ string, req pluginapi.EngineTurnRequest, onEvent func(pluginapi.EngineTurnEvent)) (pluginapi.EngineTurnResult, error) {
		if len(req.MCPServers) != 1 {
			t.Fatalf("expected 1 MCP server, got %d", len(req.MCPServers))
		}
		rpcErr, _, tools := postEngineMCP(t, req.MCPServers[0], map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list"})
		if rpcErr || !slices.Equal(tools, []string{"alpha_tool"}) {
			t.Fatalf("mcpbridge tools/list must match role ceiling [alpha_tool], got err=%v tools=%v", rpcErr, tools)
		}
		rpcErr, callErr, _ := postEngineMCP(t, req.MCPServers[0], map[string]any{
			"jsonrpc": "2.0", "id": 2, "method": "tools/call",
			"params": map[string]any{"name": "beta_tool", "arguments": map[string]any{}},
		})
		if !rpcErr && !callErr {
			t.Fatal("role-denied tool beta_tool must be blocked on mcpbridge")
		}
		onEvent(pluginapi.EngineTurnEvent{Kind: "text", Text: "role-ok"})
		return pluginapi.EngineTurnResult{StopReason: "done"}, nil
	}
	eng := NewPluginTurnEngine(PluginEngineConfig{
		AgentID:      "eng-a",
		Runner:       &realMCPEngineRunner{testRunner: base, srv: mcpSrv},
		NativeTools:  []string{},
		Capabilities: pluginapi.EngineCapabilities{MCPBridge: true},
	})
	if _, err := eng.RunTurn(context.Background(), k, agent.TurnRequest{
		SessionID: "sess-role-subset",
		Text:      "check role ceiling",
		Scope:     workspace.Scope{CWD: t.TempDir()},
		Prompt:    agent.PromptConfig{Role: roleSubset},
	}, agent.TurnCallbacks{}); err != nil {
		t.Fatalf("RunTurn with role subset failed: %v", err)
	}

	// 2. Role.AllowTools = &[]string{}（显式空集）：外部 CLI 零工具暴露。
	empty := []string{}
	_, emptyAllowed, emptyHasLimit := PrepareExternalModelContext(k, agent.TurnRequest{
		SessionID: "sess-role-empty",
		Prompt:    agent.PromptConfig{Role: &agent.RoleBinding{ID: "no-tools", Duty: "Text only.", AllowTools: &empty}},
	}, false, []string{"alpha_tool", "beta_tool"})
	if !emptyHasLimit || len(emptyAllowed) != 0 {
		t.Fatalf("Role.AllowTools=&[]string{} must yield empty ceiling, got hasLimit=%v allowed=%v", emptyHasLimit, emptyAllowed)
	}
	if prompt := AppendMCPToolsPromptWithLimit("", k, agent.TurnRequest{SessionID: "sess-role-empty"}, false, false, true, []string{}, emptyAllowed, emptyHasLimit); prompt != "" {
		t.Fatalf("Role.AllowTools=&[]string{} must hide all MCP tools from prompt, got %q", prompt)
	}
}
