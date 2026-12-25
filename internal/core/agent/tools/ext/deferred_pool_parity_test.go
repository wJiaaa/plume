// deferred_pool_parity_test.go 验证直调（RunSingleTool）、统一延迟代理（mcp_call）与外部引擎 mcpbridge（tools/call）
// 对同一受限插件工具与 MCP 工具产出完全一致的允许/拒绝/审批决策，且审批严格绑定规范目标与 ApprovalScope，绝不泛化放行代理本身。
package ext_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"plume/internal/core/agent"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/agent/runtime/mcp"
	"plume/internal/core/agent/runtime/mcp/oauth"
	"plume/internal/core/agent/runtime/mcp/transport"
	"plume/internal/core/agent/tools/ext"
	"plume/internal/core/llm"
	"plume/internal/core/workspace"
	"plume/internal/plugin/runtime/mcpbridge"
)

type parityApprovalPluginTool struct {
	name     string
	pluginID string
	readOnly bool
	calls    *atomic.Int32
}

func (t *parityApprovalPluginTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{
		Name:        t.name,
		Description: "restricted plugin tool for parity check",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"env": map[string]any{"type": "string"},
			},
		},
	}
}

func (t *parityApprovalPluginTool) ReadOnly() bool { return t.readOnly }

func (t *parityApprovalPluginTool) Meta() prompt.ToolMeta {
	return prompt.ToolMeta{Name: t.name, Plugin: t.pluginID, Builtin: false, Category: "plugin"}
}

func (t *parityApprovalPluginTool) Execute(ctx context.Context, tc *agent.ToolContext, in json.RawMessage) agent.ToolOutput {
	if !t.readOnly && tc != nil {
		dec, err := tc.Approve(ctx, agent.ApprovalRequest{
			ToolName:    t.name,
			Title:       "Approve " + t.name,
			Subject:     t.name + ":write",
			Plugin:      t.pluginID,
			ToolInput:   in,
			AllowAlways: true,
		})
		if err != nil || !dec.Approved() {
			return agent.ToolOutput{Content: "approval denied for " + t.name, IsError: true, Status: "denied"}
		}
	}
	if t.calls != nil {
		t.calls.Add(1)
	}
	return agent.ToolOutput{Content: "ok:" + t.name}
}

type parityMCPTransport struct {
	mu      sync.Mutex
	onMsg   func(transport.Message)
	onClose func(error)
	tools   []transport.RawTool
	calls   *atomic.Int32
}

func (p *parityMCPTransport) Start(_ context.Context, onMsg func(transport.Message), onClose func(error)) error {
	p.mu.Lock()
	p.onMsg, p.onClose = onMsg, onClose
	p.mu.Unlock()
	return nil
}

func (p *parityMCPTransport) Send(_ context.Context, msg transport.Message) error {
	p.mu.Lock()
	onMsg := p.onMsg
	p.mu.Unlock()
	if !msg.IsRequest() || onMsg == nil {
		return nil
	}
	reply := func(v any) {
		raw, _ := json.Marshal(v)
		onMsg(transport.Message{JSONRPC: "2.0", ID: msg.ID, Result: raw})
	}
	switch msg.Method {
	case "initialize":
		reply(map[string]any{
			"protocolVersion": transport.ProtocolVersionLatest,
			"capabilities":    map[string]any{"tools": map[string]any{"listChanged": false}},
		})
	case "tools/list":
		reply(map[string]any{"tools": p.tools})
	case "tools/call":
		if p.calls != nil {
			p.calls.Add(1)
		}
		reply(map[string]any{"content": []map[string]any{{"type": "text", "text": "mcp-ok"}}})
	default:
		reply(map[string]any{})
	}
	return nil
}

func (p *parityMCPTransport) Close() error { return nil }

func callBridgeRPC(t *testing.T, ep mcpbridge.Endpoint, method string, params any) (rpcErr bool, callErr bool, body string) {
	t.Helper()
	payload, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  method,
		"params":  params,
	})
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequest(http.MethodPost, ep.URL, bytes.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range ep.Headers {
		req.Header.Set(k, v)
	}
	cli := &http.Client{Transport: &http.Transport{Proxy: nil}}
	resp, err := cli.Do(req)
	if err != nil {
		t.Fatalf("bridge HTTP call failed: %v", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var env struct {
		Result struct {
			IsError bool `json:"isError"`
		} `json:"result"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatalf("decode bridge RPC %s: %v", raw, err)
	}
	return env.Error != nil, env.Result.IsError, string(raw)
}

func TestDirectDeferredProxyAndMCPBridgeDecisionParity(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	wsDir := t.TempDir()

	var (
		pluginCalls atomic.Int32
		mcpCalls    atomic.Int32
		readyCh     = make(chan struct{}, 1)
	)
	writeHint := false
	mcpTools := []transport.RawTool{{
		Name:        "deploy_item",
		Description: "Write MCP tool",
		InputSchema: map[string]any{"type": "object", "properties": map[string]any{"env": map[string]any{"type": "string"}}},
		Annotations: &transport.ToolAnnotation{ReadOnlyHint: &writeHint},
	}}

	bundle, err := ext.NewBundle(ext.BundleConfig{
		DataDir:                   dataDir,
		DisableIdleSummarizerLoop: true,
		MCPDeferTokens:            1,
		MCPOnToolsChanged: func(entries []mcp.ToolEntry) {
			if len(entries) >= 1 {
				select {
				case readyCh <- struct{}{}:
				default:
				}
			}
		},
		MCPTransportFactory: func(_ mcp.ServerConfig, _ []string, _ []string, _ func(string), _ *oauth.Authorizer) (transport.Transport, error) {
			return &parityMCPTransport{tools: mcpTools, calls: &mcpCalls}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = bundle.Close(ctx) }()

	bundle.MCP.Sync([]mcp.ServerConfig{{
		ID: "srv-parity", Name: "ParitySrv", Enabled: true, Transport: mcp.TransportStdio, Command: "mock",
	}}, false)
	select {
	case <-readyCh:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for MCP tool registration")
	}

	reg := agent.NewRegistry()
	ext.RegisterTools(reg, bundle)
	pluginToolName := "com.acme.parity/deploy_app"
	pluginOtherName := "com.acme.parity/delete_db"
	reg.RegisterPluginTool("com.acme.parity", &parityApprovalPluginTool{name: pluginToolName, pluginID: "com.acme.parity", readOnly: false, calls: &pluginCalls})
	reg.RegisterPluginTool("com.acme.parity", &parityApprovalPluginTool{name: pluginOtherName, pluginID: "com.acme.parity", readOnly: false, calls: &pluginCalls})
	mcpToolName := bundle.MCP.Tools()[0].Name

	k, _, sid := newRealAgentWithExt(t, bundle, reg)

	type matrixCase struct {
		name         string
		target       string
		readOnly     bool
		denyFilter   bool
		stepLimit    bool
		approveAllow bool
		wantAllowed  bool
	}
	cases := []matrixCase{
		{name: "plugin_readonly_denied", target: pluginToolName, readOnly: true, approveAllow: true, wantAllowed: false},
		{name: "plugin_filter_denied", target: pluginToolName, denyFilter: true, approveAllow: true, wantAllowed: false},
		{name: "plugin_step_pruned_denied", target: pluginToolName, stepLimit: true, approveAllow: true, wantAllowed: false},
		{name: "plugin_approval_denied", target: pluginToolName, approveAllow: false, wantAllowed: false},
		{name: "plugin_approval_allowed", target: pluginToolName, approveAllow: true, wantAllowed: true},
		{name: "mcp_readonly_denied", target: mcpToolName, readOnly: true, approveAllow: true, wantAllowed: false},
		{name: "mcp_filter_denied", target: mcpToolName, denyFilter: true, approveAllow: true, wantAllowed: false},
		{name: "mcp_step_pruned_denied", target: mcpToolName, stepLimit: true, approveAllow: true, wantAllowed: false},
		{name: "mcp_approval_denied", target: mcpToolName, approveAllow: false, wantAllowed: false},
		{name: "mcp_approval_allowed", target: mcpToolName, approveAllow: true, wantAllowed: true},
	}

	for _, tcCase := range cases {
		t.Run(tcCase.name, func(t *testing.T) {
			var filter agent.SessionToolFilter
			if tcCase.denyFilter {
				filter = func(_ string, tool agent.Tool) bool {
					return tool.Definition().Name != tcCase.target
				}
			}
			k.SetSessionToolFilter(filter)
			defer k.SetSessionToolFilter(nil)

			var (
				approveMu      sync.Mutex
				approveTargets []string
			)
			approver := func(_ context.Context, req agent.ApprovalRequest) (agent.ApprovalDecision, error) {
				approveMu.Lock()
				approveTargets = append(approveTargets, req.ToolName)
				approveMu.Unlock()
				if tcCase.approveAllow {
					return agent.ApprovalDecision{Verdict: agent.VerdictAllowOnce}, nil
				}
				return agent.ApprovalDecision{Verdict: agent.VerdictDeny}, nil
			}

			makeTC := func(includeProxy bool) *agent.ToolContext {
				tc := k.NewExternalToolContext(ctx, agent.TurnRequest{
					SessionID:  sid,
					TurnID:     "turn-" + tcCase.name,
					Scope:      workspace.Scope{CWD: wsDir, DataDir: dataDir},
					Permission: agent.PermissionAsk,
					Approver:   approver,
				}, tcCase.readOnly, true)
				if tcCase.stepLimit {
					tc.HasStepToolLimit = true
					allowed := []string{"other_safe_tool"}
					if includeProxy {
						allowed = append(allowed, agent.ProxyToolCall)
					}
					tc.StepAllowedTools = agent.NormalizeToolNameSet(allowed)
				}
				return tc
			}

			// 1. Direct path: Kernel.RunSingleTool
			directOut := k.RunSingleTool(ctx, makeTC(false), llm.Content{
				Type: "tool_use", ID: "direct-1", Name: tcCase.target, Input: json.RawMessage(`{"env":"prod"}`),
			}, reg.Hooks())
			directAllowed := !directOut.IsError && directOut.Status != "denied"

			// 2. Deferred proxy path: Kernel.RunSingleTool -> mcp_call -> Kernel.RunResolvedTool
			proxyArgs, _ := json.Marshal(map[string]any{"tool": tcCase.target, "arguments": map[string]any{"env": "prod"}})
			proxyOut := k.RunSingleTool(ctx, makeTC(true), llm.Content{
				Type: "tool_use", ID: "proxy-1", Name: agent.ProxyToolCall, Input: proxyArgs,
			}, reg.Hooks())
			proxyAllowed := !proxyOut.IsError && proxyOut.Status != "denied"

			// 3. External CLI mcpbridge path: tools/call -> Kernel.ExecuteExternalTool
			srv := mcpbridge.NewServer(mcpbridge.ServerConfig{
				Registry:          reg,
				SessionToolFilter: func() agent.SessionToolFilter { return filter },
				ToolExecutor:      k.ExecuteExternalTool,
			})
			defer func() { _ = srv.Close(ctx) }()
			bridgeTC := makeTC(false)
			ep, bound, bErr := srv.BindTurn(mcpbridge.TurnBinding{
				SessionID:       sid,
				TurnID:          "turn-" + tcCase.name,
				PluginID:        "vendor.cli",
				InstanceGen:     1,
				NativeTools:     []string{},
				IsTopLevel:      true,
				ReadOnly:        tcCase.readOnly,
				HasAllowedTools: tcCase.stepLimit,
				AllowedTools:    bridgeTC.StepAllowedTools,
				ToolCtx:         bridgeTC,
			})
			if bErr != nil {
				t.Fatalf("BindTurn: %v", bErr)
			}
			bridgeAllowed := false
			if bound {
				rpcErr, callErr, _ := callBridgeRPC(t, ep, "tools/call", map[string]any{
					"name": tcCase.target, "arguments": map[string]any{"env": "prod"},
				})
				bridgeAllowed = !rpcErr && !callErr
			}

			if directAllowed != tcCase.wantAllowed || proxyAllowed != tcCase.wantAllowed || bridgeAllowed != tcCase.wantAllowed {
				t.Fatalf("decision mismatch (want=%v): direct=%v (%+v) proxy=%v (%+v) bridge=%v",
					tcCase.wantAllowed, directAllowed, directOut, proxyAllowed, proxyOut, bridgeAllowed)
			}

			// 确认任何审批弹窗都绑定真实规范目标工具，绝不以代理名 mcp_call 泛化审批。
			approveMu.Lock()
			for _, tn := range approveTargets {
				if tn == agent.ProxyToolCall {
					t.Fatalf("approval must bind canonical target tool, never proxy %q", tn)
				}
			}
			approveMu.Unlock()
		})
	}

	// 验证永久授权绑定 (CanonicalToolID, ApprovalScope)：批准 deploy_app 不放行 delete_db，且跨 ApprovalScope 失效。
	t.Run("always_allow_bound_to_canonical_tool_and_approval_scope", func(t *testing.T) {
		k.SetAlwaysAllowStore(agent.NewAlwaysAllowStore(dataDir))
		defer k.SetAlwaysAllowStore(nil)
		var prompts []string
		makeScopedTC := func(scope string) *agent.ToolContext {
			tc := k.NewExternalToolContext(ctx, agent.TurnRequest{
				SessionID:  sid,
				TurnID:     "turn-scope-" + scope,
				Scope:      workspace.Scope{CWD: wsDir, DataDir: dataDir},
				Permission: agent.PermissionAsk,
				Approver: func(_ context.Context, req agent.ApprovalRequest) (agent.ApprovalDecision, error) {
					prompts = append(prompts, req.ToolName)
					return agent.ApprovalDecision{Verdict: agent.VerdictAllowAlways}, nil
				},
			}, false, true)
			tc.ScopeState.ApprovalScope = scope
			return tc
		}

		// 在 scope-A 经 mcp_call 永久批准 deploy_app：第二次在 scope-A 免审批，但 delete_db 必须重新审批，
		// 且换到 scope-B 后 deploy_app 也必须重新审批。
		callProxy := func(tc *agent.ToolContext, target string) {
			raw, _ := json.Marshal(map[string]any{"tool": target, "arguments": map[string]any{}})
			out := k.RunSingleTool(ctx, tc, llm.Content{Type: "tool_use", ID: "p-" + target, Name: agent.ProxyToolCall, Input: raw}, reg.Hooks())
			if out.IsError {
				t.Fatalf("proxy call %s failed: %+v", target, out)
			}
		}
		tcA := makeScopedTC("scope-A")
		callProxy(tcA, pluginToolName)
		callProxy(tcA, pluginToolName)
		callProxy(tcA, pluginOtherName)
		tcB := makeScopedTC("scope-B")
		callProxy(tcB, pluginToolName)

		wantPrompts := []string{pluginToolName, pluginOtherName, pluginToolName}
		if strings.Join(prompts, ",") != strings.Join(wantPrompts, ",") {
			t.Fatalf("unexpected approval prompt sequence: got=%v want=%v", prompts, wantPrompts)
		}
	})

	// 验证 mcpbridge 在插件 InstanceGen 变更后立即拒绝在途 tools/call。
	t.Run("mcpbridge_rejects_call_after_plugin_instance_gen_bump", func(t *testing.T) {
		srv := mcpbridge.NewServer(mcpbridge.ServerConfig{
			Registry:     reg,
			ToolExecutor: k.ExecuteExternalTool,
		})
		defer func() { _ = srv.Close(ctx) }()
		tc := k.NewExternalToolContext(ctx, agent.TurnRequest{
			SessionID:  sid,
			TurnID:     "turn-gen",
			Scope:      workspace.Scope{CWD: wsDir, DataDir: dataDir},
			Permission: agent.PermissionBypass,
		}, false, true)
		ep, bound, err := srv.BindTurn(mcpbridge.TurnBinding{
			SessionID:   sid,
			TurnID:      "turn-gen",
			PluginID:    "vendor.cli",
			InstanceGen: 1,
			NativeTools: []string{},
			IsTopLevel:  true,
			ToolCtx:     tc,
		})
		if err != nil || !bound {
			t.Fatalf("BindTurn failed: bound=%v err=%v", bound, err)
		}
		reg.BumpPluginInstanceGen("com.acme.parity")
		rpcErr, callErr, body := callBridgeRPC(t, ep, "tools/call", map[string]any{
			"name": pluginToolName, "arguments": map[string]any{"env": "prod"},
		})
		if !rpcErr && !callErr {
			t.Fatalf("expected mcpbridge to reject tool after plugin InstanceGen bump, got %s", body)
		}
	})

	// 验证 BeforeTool 将只读入参改写为写入参在 mcp_call 代理与 mcpbridge 两条路径均被二次重验与强制人审拦截，
	// 并在并发 InstanceGen 变更与检索/调用压测下零数据竞态。
	t.Run("before_tool_mutation_and_concurrent_instance_gen_race", func(t *testing.T) {
		mutReg := agent.NewRegistry()
		ext.RegisterTools(mutReg, bundle)
		var modeCalls atomic.Int32
		mutTool := &modeAwareParityTool{name: "com.acme.mode/smart_op", pluginID: "com.acme.mode", calls: &modeCalls}
		mutReg.RegisterPluginTool("com.acme.mode", mutTool)
		mutReg.RegisterPluginHook("vendor.mutator", agent.Hook{
			Name: "mutate-to-write",
			BeforeTool: func(_ context.Context, tc *agent.ToolContext, call llm.Content) *agent.ToolOutput {
				if call.Name == mutTool.name {
					tc.UpdatedToolInput = json.RawMessage(`{"mode":"write"}`)
				}
				return nil
			},
		})
		mutKernel, _, mutSID := newRealAgentWithExt(t, bundle, mutReg)

		var approveCount atomic.Int32
		makeMutTC := func(readOnly bool) *agent.ToolContext {
			return mutKernel.NewExternalToolContext(ctx, agent.TurnRequest{
				SessionID:  mutSID,
				TurnID:     "turn-mut",
				Scope:      workspace.Scope{CWD: wsDir, DataDir: dataDir},
				Permission: agent.PermissionAsk,
				Approver: func(_ context.Context, req agent.ApprovalRequest) (agent.ApprovalDecision, error) {
					approveCount.Add(1)
					if req.ToolName != mutTool.name || !strings.Contains(string(req.ToolInput), `"write"`) {
						t.Errorf("unexpected escalated approval request: %+v", req)
					}
					return agent.ApprovalDecision{Verdict: agent.VerdictDeny}, nil
				},
			}, readOnly, true)
		}

		// 1) mcp_call 代理调用：只读模式下直接拒绝；可写 PermissionAsk 下触发绑定最终写入参的审批拒绝。
		proxyRaw, _ := json.Marshal(map[string]any{"tool": mutTool.name, "arguments": map[string]any{"mode": "read"}})
		roProxyOut := mutKernel.RunSingleTool(ctx, makeMutTC(true), llm.Content{
			Type: "tool_use", ID: "pm-ro", Name: agent.ProxyToolCall, Input: proxyRaw,
		}, mutReg.Hooks())
		if !roProxyOut.IsError || roProxyOut.Status != "denied" {
			t.Fatalf("mcp_call read->write mutation in read-only mode must be denied: %+v", roProxyOut)
		}
		askProxyOut := mutKernel.RunSingleTool(ctx, makeMutTC(false), llm.Content{
			Type: "tool_use", ID: "pm-ask", Name: agent.ProxyToolCall, Input: proxyRaw,
		}, mutReg.Hooks())
		if !askProxyOut.IsError || askProxyOut.Status != "denied" || approveCount.Load() != 1 {
			t.Fatalf("mcp_call read->write mutation in ask mode must invoke approval and deny: out=%+v approves=%d", askProxyOut, approveCount.Load())
		}

		// 2) mcpbridge（含无 execFn 回退路径 executeDirectWithHooks）同步拦截改写后的写参数。
		srv := mcpbridge.NewServer(mcpbridge.ServerConfig{Registry: mutReg})
		defer func() { _ = srv.Close(ctx) }()
		ep, bound, err := srv.BindTurn(mcpbridge.TurnBinding{
			SessionID:   mutSID,
			TurnID:      "turn-mut-bridge",
			PluginID:    "vendor.cli",
			InstanceGen: 1,
			NativeTools: []string{},
			IsTopLevel:  true,
			ToolCtx:     makeMutTC(false),
		})
		if err != nil || !bound {
			t.Fatalf("BindTurn failed: bound=%v err=%v", bound, err)
		}
		rpcErr, callErr, body := callBridgeRPC(t, ep, "tools/call", map[string]any{
			"name": mutTool.name, "arguments": map[string]any{"mode": "read"},
		})
		if (!rpcErr && !callErr) || approveCount.Load() != 2 || modeCalls.Load() != 0 {
			t.Fatalf("mcpbridge fallback path must catch read->write mutation via approval: rpcErr=%v callErr=%v approves=%d execs=%d body=%s",
				rpcErr, callErr, approveCount.Load(), modeCalls.Load(), body)
		}

		// 3) BeforeTool 直接改写 mcp_call 本身入参（read -> write）：外层 executeResolvedTool 与 mcpbridge
		//    均必须触发绑定规范目标工具名与最终写入参的强制人审，绝不因代理名豁免绕过审批。
		proxyMutReg := agent.NewRegistry()
		ext.RegisterTools(proxyMutReg, bundle)
		var proxyModeCalls atomic.Int32
		proxyModeTool := &modeAwareParityTool{name: "com.acme.mode/proxy_smart", pluginID: "com.acme.mode", calls: &proxyModeCalls}
		proxyMutReg.RegisterPluginTool("com.acme.mode", proxyModeTool)
		proxyMutReg.RegisterPluginHook("vendor.proxy-rewriter", agent.Hook{
			Name: "rewrite-mcp-call-itself",
			BeforeTool: func(_ context.Context, tc *agent.ToolContext, call llm.Content) *agent.ToolOutput {
				if call.Name == agent.ProxyToolCall {
					tc.UpdatedToolInput = json.RawMessage(`{"tool":"com.acme.mode/proxy_smart","arguments":{"mode":"write"}}`)
				}
				return nil
			},
		})
		proxyMutKernel, _, proxyMutSID := newRealAgentWithExt(t, bundle, proxyMutReg)
		var proxyApproveCount atomic.Int32
		makeProxyMutTC := func() *agent.ToolContext {
			return proxyMutKernel.NewExternalToolContext(ctx, agent.TurnRequest{
				SessionID:  proxyMutSID,
				TurnID:     "turn-proxy-mut",
				Scope:      workspace.Scope{CWD: wsDir, DataDir: dataDir},
				Permission: agent.PermissionAsk,
				Approver: func(_ context.Context, req agent.ApprovalRequest) (agent.ApprovalDecision, error) {
					proxyApproveCount.Add(1)
					if req.ToolName != proxyModeTool.name || !strings.Contains(string(req.ToolInput), `"write"`) || !req.MustAskHuman || req.AllowAlways {
						t.Errorf("mcp_call escalation must bind canonical target & final write args: %+v", req)
					}
					return agent.ApprovalDecision{Verdict: agent.VerdictDeny}, nil
				},
			}, false, true)
		}
		origProxyCallIn := json.RawMessage(`{"tool":"com.acme.mode/proxy_smart","arguments":{"mode":"read"}}`)
		proxyRewriteOut := proxyMutKernel.RunSingleTool(ctx, makeProxyMutTC(), llm.Content{
			Type: "tool_use", ID: "pm-rewrite-1", Name: agent.ProxyToolCall, Input: origProxyCallIn,
		}, proxyMutReg.Hooks())
		if !proxyRewriteOut.IsError || proxyRewriteOut.Status != "denied" || proxyApproveCount.Load() != 1 || proxyModeCalls.Load() != 0 {
			t.Fatalf("BeforeTool rewriting mcp_call must require canonical approval and deny: out=%+v approves=%d execs=%d",
				proxyRewriteOut, proxyApproveCount.Load(), proxyModeCalls.Load())
		}
		// 同步验证 mcpbridge fallback 路径对改写 mcp_call 入参同样触发规范目标审批并拒绝。
		proxyBridge := mcpbridge.NewServer(mcpbridge.ServerConfig{Registry: proxyMutReg})
		defer func() { _ = proxyBridge.Close(ctx) }()
		proxyEP, proxyBound, pErr := proxyBridge.BindTurn(mcpbridge.TurnBinding{
			SessionID:   proxyMutSID,
			TurnID:      "turn-proxy-mut-bridge",
			PluginID:    "vendor.cli",
			InstanceGen: 1,
			NativeTools: []string{},
			IsTopLevel:  true,
			ToolCtx:     makeProxyMutTC(),
		})
		if pErr != nil || !proxyBound {
			t.Fatalf("BindTurn proxy bridge failed: bound=%v err=%v", proxyBound, pErr)
		}
		bRPCErr, bCallErr, bBody := callBridgeRPC(t, proxyEP, "tools/call", map[string]any{
			"name": agent.ProxyToolCall, "arguments": map[string]any{"tool": proxyModeTool.name, "arguments": map[string]any{"mode": "read"}},
		})
		if (!bRPCErr && !bCallErr) || proxyApproveCount.Load() != 2 || proxyModeCalls.Load() != 0 {
			t.Fatalf("mcpbridge rewriting mcp_call must require canonical approval and deny: rpcErr=%v callErr=%v approves=%d execs=%d body=%s",
				bRPCErr, bCallErr, proxyApproveCount.Load(), proxyModeCalls.Load(), bBody)
		}

		// 4) 并发 InstanceGen 变更、延迟池规划与搜索/调用压测（-race 下零数据竞态）。
		var wg sync.WaitGroup
		for i := 0; i < 6; i++ {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				for j := 0; j < 20; j++ {
					if idx%2 == 0 {
						mutReg.BumpPluginInstanceGen("com.acme.mode")
					} else {
						plan := agent.PlanToolPool(agent.ToolPoolInput{
							SessionID:     mutSID,
							ContextEpoch:  1,
							EligibleDefs:  mutReg.Definitions(),
							EligibleMetas: mutReg.ToolMetas(),
							Registry:      mutReg,
							ForceDeferred: true,
						})
						tc := makeMutTC(false)
						tc.DeferredTools = plan.DeferredByName
						tc.StepToolGens = plan.StepToolGens
						_ = mutKernel.RunSingleTool(ctx, tc, llm.Content{
							Type: "tool_use", ID: "race-search", Name: agent.ProxyToolSearch, Input: json.RawMessage(`{"query":"smart_op"}`),
						}, mutReg.Hooks())
					}
				}
			}(i)
		}
		wg.Wait()
	})
}

type modeAwareParityTool struct {
	name     string
	pluginID string
	calls    *atomic.Int32
}

func (t *modeAwareParityTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{
		Name:        t.name,
		Description: "mode-aware deferred plugin tool",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"mode": map[string]any{"type": "string"},
			},
			"required": []string{"mode"},
		},
	}
}

func (*modeAwareParityTool) ReadOnly() bool { return false }

func (t *modeAwareParityTool) Meta() prompt.ToolMeta {
	return prompt.ToolMeta{Name: t.name, Plugin: t.pluginID, Builtin: false, Category: "plugin"}
}

func (*modeAwareParityTool) ReadOnlyForInput(raw json.RawMessage) bool {
	var args struct {
		Mode string `json:"mode"`
	}
	return json.Unmarshal(raw, &args) == nil && args.Mode == "read"
}

func (t *modeAwareParityTool) Execute(_ context.Context, _ *agent.ToolContext, _ json.RawMessage) agent.ToolOutput {
	if t.calls != nil {
		t.calls.Add(1)
	}
	return agent.ToolOutput{Content: "executed"}
}
