package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/core/agent"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/plugin/runtime/mcpbridge"
)

func TestWireToolNameEnginePrompt(t *testing.T) {
	names := []string{
		"plume.subagents/task", "plume.subagents/stop_subagent", "plume.spawn-session/spawn_session",
		"plume.side-chat/dispatch_task", "other.plugin/task", "plume_subagents__task_516af4dc",
	}
	reg := agent.NewRegistry()
	for _, name := range names {
		reg.RegisterTool(engineStubTool{name: name})
	}
	reg.RegisterTool(engineStubTool{name: "plume.subagents/yield"})
	kernel := agent.NewKernel(nil, reg)
	req := agent.TurnRequest{SessionID: "top"}
	top := AppendMCPToolsPrompt("", kernel, req, false, false, true, nil)
	for _, prompt := range []string{top, ExternalEngineToolsPrompt(names)} {
		for _, want := range []string{
			"`plume_subagents__task_e1ed40eb` tool when delegating",
			"Use `plume_subagents__stop_subagent_cfa46e14` to cancel",
			"`plume_spawn-session__spawn_session_69d2cc43` tool to open",
			"Additional host tools: other_plugin__task_eee60a64, plume_side-chat__dispatch_task_2642be01, plume_subagents__task_516af4dc",
			"`dispatch_task` -> `plume_side-chat__dispatch_task_2642be01`",
		} {
			if !strings.Contains(prompt, want) {
				t.Fatalf("路由提示缺少 %q，得到 %s", want, prompt)
			}
		}
	}
	if strings.Contains(top, "yield") {
		t.Errorf("顶层提示泄露子会话工具 %s", top)
	}
	req.Prompt.Control = agent.ControlChild
	child := AppendMCPToolsPrompt("", kernel, req, false, false, true, nil)
	if !strings.Contains(child, "`plume_subagents__yield_06a7efb6` tool to return") || strings.Contains(child, "delegating") {
		t.Errorf("子会话路由异常 %s", child)
	}
	native := AppendMCPToolsPrompt("", kernel, req, false, false, true, []string{"subagents"})
	if strings.Contains(native, "yield") || !strings.Contains(native, "other_plugin__task_eee60a64") {
		t.Errorf("原生工具差集异常 %s", native)
	}
}

func TestTurnAccHydratesPluginDispatchCardAndReconcilesCallID(t *testing.T) {
	const canonical = "plume.side-chat/dispatch_task"
	const wire = "plume_side-chat__dispatch_task_2642be01"

	ctx := context.Background()
	store, err := session.Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatalf("open session store: %v", err)
	}
	defer store.Close()

	parentSess, err := store.CreateWithOptions(ctx, session.CreateOptions{Title: "主会话"})
	if err != nil {
		t.Fatalf("create parent session: %v", err)
	}
	sideSess, err := store.CreateWithOptions(ctx, session.CreateOptions{
		ParentID: parentSess.ID,
		Owner:    "plume.side-chat",
		Title:    "侧聊核对",
	})
	if err != nil {
		t.Fatalf("create side session: %v", err)
	}

	reg := agent.NewRegistry()
	reg.RegisterTool(engineStubTool{name: canonical})

	var pluginCallIDs []string
	srv := mcpbridge.NewServer(mcpbridge.ServerConfig{
		Registry: reg,
		ToolExecutor: func(_ context.Context, tc *agent.ToolContext, _ string, input json.RawMessage) agent.ToolOutput {
			pluginCallIDs = append(pluginCallIDs, tc.CallID)
			var in struct {
				Title       string `json:"title"`
				Instruction string `json:"instruction"`
			}
			_ = json.Unmarshal(input, &in)
			det, _ := json.Marshal(map[string]any{
				"mode":        "card",
				"callId":      tc.CallID,
				"taskId":      "sctask-" + tc.CallID,
				"parentId":    "sess-parent",
				"childId":     sideSess.ID,
				"title":       in.Title,
				"instruction": in.Instruction,
				"status":      "pending",
			})
			return agent.ToolOutput{
				Content: "Dispatch card prepared for " + in.Title,
				Summary: in.Title,
				Details: det,
				Status:  "ok",
			}
		},
	})
	defer srv.Close(ctx)

	ep, ok, err := srv.BindTurn(mcpbridge.TurnBinding{
		SessionID:  sideSess.ID,
		TurnID:     "turn-1",
		IsTopLevel: false,
	})
	if err != nil || !ok {
		t.Fatalf("BindTurn failed: ok=%v err=%v", ok, err)
	}
	ts := srv.TurnToolSession(sideSess.ID, "turn-1")

	var (
		reconciled [][2]string
		doneCalls  []llm.Content
		doneRes    []llm.Content
	)
	acc := NewTurnAcc(TurnAccConfig{
		Store:        store,
		TurnID:       "turn-1",
		SessionID:    sideSess.ID,
		AgentID:      "eng-com-plumeai-antigravity-antigravity",
		HasMCPBridge: true,
		ToolSession:  ts,
		Model:        ModelSpec{ProviderID: "eng-com-plumeai-antigravity-antigravity", ModelID: "gemini-4-neon"},
		Callbacks: agent.TurnCallbacks{
			OnToolCallIDReconcile: func(oldID, newID string) {
				reconciled = append(reconciled, [2]string{oldID, newID})
			},
			OnToolDone: func(call, tr llm.Content) {
				doneCalls = append(doneCalls, call)
				doneRes = append(doneRes, tr)
			},
		},
	})

	postMCPCall := func(id int, title, inst string) {
		t.Helper()
		payload, _ := json.Marshal(map[string]any{
			"jsonrpc": "2.0",
			"id":      id,
			"method":  "tools/call",
			"params": map[string]any{
				"name":      wire,
				"arguments": map[string]any{"title": title, "instruction": inst},
			},
		})
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, ep.URL, bytes.NewReader(payload))
		if err != nil {
			t.Fatalf("new mcp request: %v", err)
		}
		req.Header.Set("Content-Type", "application/json")
		for k, v := range ep.Headers {
			req.Header.Set(k, v)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("post mcp call: %v", err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("unexpected mcp status %d", resp.StatusCode)
		}
	}

	// 场景 1：常规时序（Antigravity 风格的 mcp_plume_<wire> 前缀）— tool_start 先到，mcpbridge 直接采用同一 CallID。
	in1 := json.RawMessage(`{"title":"修订设计文档","instruction":"按 R1 结论修订 design.md"}`)
	acc.HandleEvent(ctx, pluginapi.EngineTurnEvent{
		Kind: "tool_start", ToolCallID: "agy-call-1", ToolName: "mcp_plume_" + wire, ToolInput: in1,
	})
	postMCPCall(1, "修订设计文档", "按 R1 结论修订 design.md")
	acc.HandleEvent(ctx, pluginapi.EngineTurnEvent{
		Kind: "tool_done", ToolCallID: "agy-call-1", ToolName: "mcp_plume_" + wire, ToolOutput: "truncated echo",
	})

	// 场景 2：竞态时序（显式 MCPServer="plume"）— HTTP 先完成，TurnAcc 在 tool_done 时原子对齐 CallID 并水合 Details。
	postMCPCall(2, "补齐回归测试", "补跑全量门禁")
	in2 := json.RawMessage(`{"title":"补齐回归测试","instruction":"补跑全量门禁"}`)
	acc.HandleEvent(ctx, pluginapi.EngineTurnEvent{
		Kind: "tool_start", ToolCallID: "agy-call-2", MCPServer: "plume", ToolName: wire, ToolInput: in2,
	})
	acc.HandleEvent(ctx, pluginapi.EngineTurnEvent{
		Kind: "tool_done", ToolCallID: "agy-call-2", MCPServer: "plume", ToolName: wire, ToolOutput: "",
	})

	if _, err := acc.Finalize(ctx, agent.TurnResult{}, pluginapi.EngineTurnResult{StopReason: "done"}, nil); err != nil {
		t.Fatalf("Finalize failed: %v", err)
	}

	if len(doneCalls) != 2 || len(doneRes) != 2 || len(pluginCallIDs) != 2 {
		t.Fatalf("expected 2 hydrated tool calls, got calls=%d res=%d plugin=%v", len(doneCalls), len(doneRes), pluginCallIDs)
	}
	if doneCalls[0].Name != canonical || doneCalls[0].ID != "agy-call-1" || pluginCallIDs[0] != "agy-call-1" {
		t.Fatalf("scenario 1 mismatch: call=%+v pluginID=%q", doneCalls[0], pluginCallIDs[0])
	}
	if !strings.Contains(string(doneRes[0].Details), `"taskId":"sctask-agy-call-1"`) || doneRes[0].Summary != "修订设计文档" {
		t.Fatalf("scenario 1 Details not hydrated: %+v", doneRes[0])
	}
	if doneCalls[1].Name != canonical || doneCalls[1].ID != pluginCallIDs[1] || doneRes[1].ToolUseID != pluginCallIDs[1] {
		t.Fatalf("scenario 2 CallID not reconciled to plugin CallID: call=%+v res=%+v pluginID=%q", doneCalls[1], doneRes[1], pluginCallIDs[1])
	}
	if len(reconciled) != 1 || reconciled[0][0] != "agy-call-2" || reconciled[0][1] != pluginCallIDs[1] {
		t.Fatalf("expected OnToolCallIDReconcile for late call, got=%v", reconciled)
	}
	if !strings.Contains(string(doneRes[1].Details), `"title":"补齐回归测试"`) {
		t.Fatalf("scenario 2 Details not hydrated: %+v", doneRes[1])
	}

	// 验证 SQLite 持久化记录同样全部为规范名、统一 CallID 与完整 Details。
	recs, err := store.Records(ctx, sideSess.ID)
	if err != nil || len(recs) != 2 {
		t.Fatalf("expected 2 persisted records (assistant + tool_result), got len=%d err=%v", len(recs), err)
	}
	if recs[0].Message.Content[0].Name != canonical || recs[0].Message.Content[1].ID != pluginCallIDs[1] {
		t.Fatalf("persisted tool_use mismatch: %+v", recs[0].Message.Content)
	}
	if recs[1].Message.Content[0].Name != canonical || !strings.Contains(string(recs[1].Message.Content[0].Details), `"taskId":"sctask-agy-call-1"`) ||
		recs[1].Message.Content[1].ToolUseID != pluginCallIDs[1] || !strings.Contains(string(recs[1].Message.Content[1].Details), `"title":"补齐回归测试"`) {
		t.Fatalf("persisted tool_result Details/ID mismatch: %+v", recs[1].Message.Content)
	}
}

func TestTurnAccAnnouncesClosedStreamingToolDeltaBeforeToolStart(t *testing.T) {
	const canonical = "plume.side-chat/dispatch_task"
	const wire = "plume_side-chat__dispatch_task_2642be01"

	ctx := context.Background()
	store, err := session.Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatalf("open session store: %v", err)
	}
	defer store.Close()

	sess, err := store.CreateWithOptions(ctx, session.CreateOptions{Title: "流式预审"})
	if err != nil {
		t.Fatalf("create session: %v", err)
	}

	reg := agent.NewRegistry()
	reg.RegisterTool(engineStubTool{name: canonical})

	type announced struct {
		callID string
		tool   string
		input  string
	}
	var events []announced
	srv := mcpbridge.NewServer(mcpbridge.ServerConfig{
		Registry: reg,
		OnCallAnnounced: func(_, _, callID, canonicalTool string, input json.RawMessage) {
			events = append(events, announced{
				callID: callID,
				tool:   canonicalTool,
				input:  strings.TrimSpace(string(input)),
			})
		},
	})
	defer srv.Close(ctx)

	if _, ok, err := srv.BindTurn(mcpbridge.TurnBinding{
		SessionID:  sess.ID,
		TurnID:     "turn-stream-delta",
		IsTopLevel: true,
	}); err != nil || !ok {
		t.Fatalf("BindTurn failed: ok=%v err=%v", ok, err)
	}
	acc := NewTurnAcc(TurnAccConfig{
		Store:        store,
		TurnID:       "turn-stream-delta",
		SessionID:    sess.ID,
		AgentID:      "eng-acp-claude",
		HasMCPBridge: true,
		ToolSession:  srv.TurnToolSession(sess.ID, "turn-stream-delta"),
		Model:        ModelSpec{ProviderID: "eng-acp-claude", ModelID: "claude"},
	})

	// 1. tool_use_start 空入参先登记占位，未闭合的 tool_use_delta 分片不触发刷新。
	acc.HandleEvent(ctx, pluginapi.EngineTurnEvent{
		Kind: "tool_use_start", ToolCallID: "toolu-stream-1", ToolName: "mcp__plume__" + wire,
	})
	acc.HandleEvent(ctx, pluginapi.EngineTurnEvent{
		Kind: "tool_use_delta", ToolCallID: "toolu-stream-1", Text: `{"title":"流式`,
	})
	if len(events) != 1 || events[0].input != "" {
		t.Fatalf("expected only initial empty announcement before JSON closes, got=%+v", events)
	}

	// 2. tool_use_delta 闭合顶层 JSON 对象时（早于 tool_start）立即刷新完整参数收据；后续同参 tool_start 不重复广播。
	acc.HandleEvent(ctx, pluginapi.EngineTurnEvent{
		Kind: "tool_use_delta", ToolCallID: "toolu-stream-1", Text: `标题","instruction":"验证"}`,
	})
	if len(events) != 2 || events[1].callID != "toolu-stream-1" || events[1].tool != canonical || !strings.Contains(events[1].input, `"title":"流式标题"`) {
		t.Fatalf("expected closed delta to announce finalized JSON before tool_start, got=%+v", events)
	}
	acc.HandleEvent(ctx, pluginapi.EngineTurnEvent{
		Kind: "tool_start", ToolCallID: "toolu-stream-1", ToolName: "mcp__plume__" + wire,
	})
	if len(events) != 2 {
		t.Fatalf("expected identical tool_start not to emit duplicate announcement, got=%+v", events)
	}
}
