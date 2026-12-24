package mcpbridge

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"plume/internal/core/agent"
)

func TestWireToolNameBridge(t *testing.T) {
	const canonical = "plume.subagents/task"
	const reserved = "plume_subagents__task_516af4dc"
	const wire = "plume_subagents__task_e1ed40eb"
	const stop = "plume_subagents__stop_subagent_cfa46e14"
	const spawn = "plume_spawn-session__spawn_session_69d2cc43"
	const yield = "plume_subagents__yield_06a7efb6"
	const other = "other_plugin__task_eee60a64"
	reg := agent.NewRegistry()
	for _, name := range []string{
		canonical, reserved, "plume.subagents/stop_subagent", "plume.subagents/yield",
		"plume.spawn-session/spawn_session", "other.plugin/task", "submit_plan",
	} {
		reg.RegisterTool(stubBridgeTool{name: name})
	}
	srv := NewServer(ServerConfig{
		Registry: reg,
		ToolExecutor: func(_ context.Context, _ *agent.ToolContext, name string, _ json.RawMessage) agent.ToolOutput {
			return agent.ToolOutput{Content: name}
		},
	})
	defer srv.Close(context.Background())
	client := newLoopbackHTTPClient()
	defer client.CloseIdleConnections()
	for _, tc := range []struct {
		session      string
		top          bool
		native       []string
		want         []string
		instructions []string
	}{
		{"top", true, nil, []string{wire, reserved, stop, spawn, other, "submit_plan"}, []string{
			wire + ": dispatch", "Use " + stop + " to cancel", spawn + ": open", "submit_plan: submit",
		}},
		{"child", false, nil, []string{yield, reserved, spawn, other}, []string{yield + ": submit"}},
		{"native", true, []string{GroupSubagents}, []string{reserved, spawn, other, "submit_plan"}, nil},
	} {
		t.Run(tc.session, func(t *testing.T) {
			ep, ok, err := srv.BindTurn(TurnBinding{
				SessionID: tc.session, TurnID: "turn", IsTopLevel: tc.top, NativeTools: tc.native,
			})
			if err != nil || !ok {
				t.Fatalf("BindTurn 失败 ok=%v err=%v", ok, err)
			}
			slices.Sort(tc.want)
			if got := toolNamesFromList(t, client, ep); !slices.Equal(got, tc.want) {
				t.Errorf("tools/list = %v，期望 %v", got, tc.want)
			}
			instructions := fetchInitializeInstructions(t, ep)
			for _, want := range append(tc.want, tc.instructions...) {
				if !strings.Contains(instructions, want) {
					t.Errorf("initialize 缺少 %q，得到 %s", want, instructions)
					break
				}
			}
			for _, name := range []string{wire, canonical, reserved} {
				_, body := postJSONRPC(t, client, ep, map[string]any{
					"jsonrpc": "2.0", "id": 1, "method": "tools/call",
					"params": map[string]any{"name": name, "arguments": map[string]any{}},
				})
				if tc.session != "top" && name != reserved {
					if resp := decodeRPCReply(t, body); resp.Error == nil || resp.Error.Code != rpcCodeInvalidParams {
						t.Errorf("应拒绝调用 %q，得到 %s", name, body)
					}
					continue
				}
				want := canonical
				if name == reserved {
					want = reserved
				}
				res := decodeCallResult(t, body)
				if res.IsError || len(res.Content) != 1 || res.Content[0]["text"] != want {
					t.Errorf("执行 %q 得到 %+v，期望 %q", name, res, want)
				}
			}
		})
	}
}

func TestWireToolNameSubagentGroup(t *testing.T) {
	for _, name := range []string{"task", "stop_subagent", "yield"} {
		if group, ok := ToolGroup("plume.subagents/" + name); !ok || group != GroupSubagents {
			t.Errorf("官方工具 %s 未归入 subagents", name)
		}
		if _, ok := ToolGroup("other.plugin/" + name); ok {
			t.Errorf("第三方工具 %s 被误归入原生组", name)
		}
	}
}

func TestWireToolNameEffectiveReadOnly(t *testing.T) {
	const canonical = "plume.browser/browser_act"
	const wire = "plume_browser__browser_act_dc7d5aa8"
	reg := agent.NewRegistry()
	reg.RegisterTool(&inputAwareStubTool{
		stubTool:    stubTool{name: canonical},
		readOnlyFor: func(input json.RawMessage) bool { return string(input) == "{}" },
	})
	// 隐藏的写工具与可见工具的首选编码同名，不能占用当前清单的 wire 名。
	reg.RegisterTool(&stubTool{name: wire})
	srv := NewServer(ServerConfig{Registry: reg})
	defer srv.Close(context.Background())
	ep, ok, err := srv.BindTurn(TurnBinding{
		SessionID: "readonly", TurnID: "turn", IsTopLevel: true,
		ToolCtx: &agent.ToolContext{EffectiveReadOnly: true},
	})
	if err != nil || !ok {
		t.Fatalf("BindTurn 失败 ok=%v err=%v", ok, err)
	}
	client := newLoopbackHTTPClient()
	defer client.CloseIdleConnections()
	if got := toolNamesFromList(t, client, ep); !slices.Equal(got, []string{wire}) {
		t.Errorf("只读清单工具名异常 %v", got)
	}
	for _, args := range []map[string]bool{{}, {"write": true}} {
		_, body := postJSONRPC(t, client, ep, map[string]any{
			"jsonrpc": "2.0", "id": 1, "method": "tools/call",
			"params": map[string]any{"name": wire, "arguments": args},
		})
		res := decodeCallResult(t, body)
		want := "ok:" + canonical
		if args["write"] {
			want = `tool "plume.browser/browser_act" is denied in read-only mode`
		}
		if res.IsError != args["write"] || len(res.Content) != 1 || res.Content[0]["text"] != want {
			t.Errorf("入参 %v 得到 %+v，期望 %q", args, res, want)
		}
	}
}

func TestToolSessionResolveHydrateAndSingleCallID(t *testing.T) {
	const canonical = "plume.side-chat/dispatch_task"
	const wire = "plume_side-chat__dispatch_task_2642be01"

	reg := agent.NewRegistry()
	reg.RegisterTool(stubBridgeTool{name: canonical})
	reg.RegisterTool(stubBridgeTool{name: "submit_plan"})

	var receivedCallIDs []string
	var progressChunks []string
	srv := NewServer(ServerConfig{
		Registry: reg,
		ToolExecutor: func(_ context.Context, tc *agent.ToolContext, name string, argsRaw json.RawMessage) agent.ToolOutput {
			receivedCallIDs = append(receivedCallIDs, tc.CallID)
			tc.EmitOutput("preparing card...")
			det, _ := json.Marshal(map[string]any{
				"mode":        "card",
				"callId":      tc.CallID,
				"taskId":      "sctask-" + tc.CallID,
				"parentId":    "sess-parent",
				"childId":     tc.SessionID,
				"title":       "同步评审修订",
				"instruction": "按 R1 评审结论更新文档",
				"status":      "pending",
			})
			return agent.ToolOutput{
				Content: "Dispatch card prepared",
				Summary: "同步评审修订",
				Details: det,
				Status:  "ok",
			}
		},
	})
	defer srv.Close(context.Background())

	ep, ok, err := srv.BindTurn(TurnBinding{
		SessionID:  "sess-side-1",
		TurnID:     "turn-side-1",
		IsTopLevel: false,
	})
	if err != nil || !ok {
		t.Fatalf("BindTurn 失败 ok=%v err=%v", ok, err)
	}
	ts := srv.TurnToolSession("sess-side-1", "turn-side-1")
	if ts == nil {
		t.Fatal("TurnToolSession 不应为 nil")
	}
	ts.SetOutputDeltaHandler(func(callID, chunk string) {
		progressChunks = append(progressChunks, callID+":"+chunk)
	})

	// 1. 验证显式 MCPServer、多引擎结构化前缀剥离与第三方服务隔离。
	for _, tc := range []struct {
		server string
		raw    string
		want   string
		plume  bool
	}{
		{"plume", wire, canonical, true},
		{"", wire, canonical, true},
		{"", "mcp_plume_" + wire, canonical, true},
		{"", "mcp__plume__" + wire, canonical, true},
		{"", "plume:" + wire, canonical, true},
		{"", "plume/" + wire, canonical, true},
		{"github", wire, wire, false},
		{"", "mcp__github__submit_plan", "mcp__github__submit_plan", false},
	} {
		got, isPlume := ts.ResolveExternalToolName(tc.server, tc.raw)
		if got != tc.want || isPlume != tc.plume {
			t.Fatalf("ResolveExternalToolName(%q, %q) = (%q, %v), want (%q, %v)", tc.server, tc.raw, got, isPlume, tc.want, tc.plume)
		}
	}

	client := newLoopbackHTTPClient()
	defer client.CloseIdleConnections()

	// 2. 常规时序：外部引擎先宣告 eng-call-1，mcpbridge 执行时直接认领同一 CallID 并透传实时进度与无损 Details。
	input1 := json.RawMessage(`{"instruction":"按 R1 评审结论更新文档","title":"同步评审修订"}`)
	ts.AnnounceEngineCall("eng-call-1", canonical, input1)
	_, body1 := postJSONRPC(t, client, ep, map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "tools/call",
		"params": map[string]any{"name": wire, "arguments": map[string]any{"title": "同步评审修订", "instruction": "按 R1 评审结论更新文档"}},
	})
	if res := decodeCallResult(t, body1); res.IsError {
		t.Fatalf("tools/call #1 失败: %+v", res)
	}
	exec1, found1 := ts.ClaimHostExec("eng-call-1", canonical, input1)
	if !found1 || exec1.HostCallID != "eng-call-1" || exec1.EngineCallID != "eng-call-1" {
		t.Fatalf("常规时序应认领同一 CallID 并保留完整结果: found=%v exec=%+v", found1, exec1)
	}
	if !strings.Contains(string(exec1.Output.Details), `"taskId":"sctask-eng-call-1"`) || exec1.Output.Summary != "同步评审修订" {
		t.Fatalf("宿主输出 Details/Summary 丢失: %+v", exec1.Output)
	}
	if len(receivedCallIDs) != 1 || receivedCallIDs[0] != "eng-call-1" {
		t.Fatalf("插件应收到统一 CallID eng-call-1，got=%v", receivedCallIDs)
	}
	if len(progressChunks) != 1 || progressChunks[0] != "eng-call-1:preparing card..." {
		t.Fatalf("实时进度应沿统一 CallID 透传，got=%v", progressChunks)
	}

	// 3. 竞态时序：HTTP 先于 tool_start 完成时，分配宿主 HostCallID 并在 ClaimHostExec 返回供 TurnAcc 对齐。
	_, body2 := postJSONRPC(t, client, ep, map[string]any{
		"jsonrpc": "2.0", "id": 2, "method": "tools/call",
		"params": map[string]any{"name": wire, "arguments": map[string]any{"title": "二次派单", "instruction": "补跑单测"}},
	})
	if res := decodeCallResult(t, body2); res.IsError {
		t.Fatalf("tools/call #2 失败: %+v", res)
	}
	exec2, found2 := ts.ClaimHostExec("eng-late-2", canonical, json.RawMessage(`{"instruction":"补跑单测","title":"二次派单"}`))
	if !found2 || !strings.HasPrefix(exec2.HostCallID, "mcp-call-") {
		t.Fatalf("竞态时序应认领宿主 HostCallID 与完整结果: found=%v exec=%+v", found2, exec2)
	}
	if !strings.Contains(string(exec2.Output.Details), `"callId":"`+exec2.HostCallID+`"`) {
		t.Fatalf("竞态宿主结果 Details 应保留真实 HostCallID: %s", string(exec2.Output.Details))
	}
}
