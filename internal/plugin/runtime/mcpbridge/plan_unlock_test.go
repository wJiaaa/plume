// plan_unlock_test.go 验证 mcpbridge 在规划回合批准 Plan 后保持严格只读（零未观测写窗）、附注续跑提示、
// 续跑重绑后放行写工具以及并发读写的零数据竞态。
package mcpbridge

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"plume/internal/core/agent"
	"plume/internal/core/llm"
)

type dynamicPlanStubTool struct {
	name string
	exec func(ctx context.Context, tc *agent.ToolContext, raw json.RawMessage) agent.ToolOutput
}

func (t *dynamicPlanStubTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{Name: t.name, Description: t.name}
}
func (t *dynamicPlanStubTool) ReadOnly() bool { return false }
func (t *dynamicPlanStubTool) Execute(ctx context.Context, tc *agent.ToolContext, raw json.RawMessage) agent.ToolOutput {
	return t.exec(ctx, tc, raw)
}

func TestBridgeKeepsPlanningRoundReadOnlyAfterPlanApprovedAndRebindsWritable(t *testing.T) {
	reg := agent.NewRegistry()
	reg.RegisterTool(&stubTool{name: "read_only_tool", readOnly: true})
	var lastWritePerm atomic.Value
	reg.RegisterTool(&dynamicPlanStubTool{
		name: "custom_write",
		exec: func(_ context.Context, tc *agent.ToolContext, _ json.RawMessage) agent.ToolOutput {
			if tc != nil {
				lastWritePerm.Store(tc.Permission)
			}
			return agent.ToolOutput{Content: "write-ok"}
		},
	})
	reg.RegisterTool(&dynamicPlanStubTool{
		name: "submit_plan",
		exec: func(_ context.Context, tc *agent.ToolContext, raw json.RawMessage) agent.ToolOutput {
			var in struct {
				Mode       string `json:"mode"`
				EnableAuto bool   `json:"enableAuto"`
			}
			_ = json.Unmarshal(raw, &in)
			switch in.Mode {
			case "approve":
				if tc != nil && tc.OnPlanApproved != nil {
					tc.OnPlanApproved(in.EnableAuto)
				}
				return agent.ToolOutput{Content: "Plan approved by user."}
			case "handoff":
				return agent.ToolOutput{Content: "Handed off to new session.", Terminate: "done"}
			default:
				return agent.ToolOutput{Content: "Keep planning."}
			}
		},
	})

	srv := NewServer(ServerConfig{Registry: reg})
	t.Cleanup(func() { _ = srv.Close(context.Background()) })
	client := newLoopbackHTTPClient()

	var outerApproved atomic.Bool
	var outerEnableAuto atomic.Bool
	tc := &agent.ToolContext{
		SessionID:         "s-plan-ro",
		TurnID:            "t-plan-1",
		IsTopLevel:        true,
		Permission:        agent.PermissionAsk,
		EffectiveReadOnly: true,
		OnPlanApproved: func(enableAuto bool) {
			outerApproved.Store(true)
			outerEnableAuto.Store(enableAuto)
		},
	}

	ep, ok, err := srv.BindTurn(TurnBinding{
		SessionID:  "s-plan-ro",
		TurnID:     "t-plan-1",
		IsTopLevel: true,
		ReadOnly:   true,
		PlanMode:   true,
		ToolCtx:    tc,
	})
	if err != nil || !ok {
		t.Fatalf("BindTurn failed: ok=%v err=%v", ok, err)
	}

	// 1. 批准前：custom_write 不可见且不可调用；submit_plan 走 Keep planning / Handoff 不附加续跑提示。
	_, body := postJSONRPC(t, client, ep, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list"})
	for _, tl := range decodeToolList(t, body) {
		if tl.Name == "custom_write" {
			t.Fatal("批准前 custom_write 不应出现在只读 Plan tools/list 中")
		}
	}
	_, body = postJSONRPC(t, client, ep, map[string]any{
		"jsonrpc": "2.0", "id": 2, "method": "tools/call",
		"params": map[string]any{"name": "submit_plan", "arguments": map[string]any{"mode": "keep"}},
	})
	keepRes := decodeCallResult(t, body)
	if keepRes.IsError || strings.Contains(string(body), externalPlanApprovedContinuationNote) {
		t.Fatalf("Keep planning 不应附注续跑提示：%s", body)
	}
	_, body = postJSONRPC(t, client, ep, map[string]any{
		"jsonrpc": "2.0", "id": 3, "method": "tools/call",
		"params": map[string]any{"name": "submit_plan", "arguments": map[string]any{"mode": "handoff"}},
	})
	if strings.Contains(string(body), externalPlanApprovedContinuationNote) {
		t.Fatalf("Handoff 新会话执行不应附注同会话续跑提示：%s", body)
	}

	// 2. 同会话批准 Plan：附注续跑提示并透传 OnPlanApproved(true)，但不原地改写共享 tc 也不在本回合解锁写工具。
	_, body = postJSONRPC(t, client, ep, map[string]any{
		"jsonrpc": "2.0", "id": 4, "method": "tools/call",
		"params": map[string]any{"name": "submit_plan", "arguments": map[string]any{"mode": "approve", "enableAuto": true}},
	})
	approveRes := decodeCallResult(t, body)
	if approveRes.IsError || !strings.Contains(string(body), externalPlanApprovedContinuationNote) {
		t.Fatalf("同会话批准 Plan 必须附注结束规划回合提示，got=%s", body)
	}
	if !outerApproved.Load() || !outerEnableAuto.Load() {
		t.Fatalf("期望上层 tc.OnPlanApproved(true) 被转发触发：approved=%v enableAuto=%v", outerApproved.Load(), outerEnableAuto.Load())
	}
	if !tc.EffectiveReadOnly || tc.Permission != agent.PermissionAsk {
		t.Fatalf("调用方共享的 *agent.ToolContext 不得被原地改写：ro=%v perm=%q", tc.EffectiveReadOnly, tc.Permission)
	}

	// 3. 仍处规划回合内（尚未重绑）：tools/list 与 tools/call 均必须继续拒绝写工具，消除未启 FileObserver 的写窗。
	_, body = postJSONRPC(t, client, ep, map[string]any{"jsonrpc": "2.0", "id": 5, "method": "tools/list"})
	for _, tl := range decodeToolList(t, body) {
		if tl.Name == "custom_write" {
			t.Fatalf("规划回合结束重绑前 tools/list 严禁暴露 custom_write：%s", body)
		}
	}
	_, body = postJSONRPC(t, client, ep, map[string]any{
		"jsonrpc": "2.0", "id": 6, "method": "tools/call",
		"params": map[string]any{"name": "custom_write", "arguments": map[string]any{}},
	})
	if env := decodeRPCReply(t, body); env.Error == nil {
		t.Fatalf("规划回合结束重绑前 custom_write 必须被拒绝：%s", body)
	}

	// 4. 上层引擎收敛规划回合后开启可写续跑回合重绑 MCP：写工具可见、可执行且使用续跑回合权限。
	ep2, ok, err := srv.BindTurn(TurnBinding{
		SessionID:  "s-plan-ro",
		TurnID:     "t-plan-2",
		IsTopLevel: true,
		ReadOnly:   false,
		PlanMode:   false,
		ToolCtx: &agent.ToolContext{
			SessionID:         "s-plan-ro",
			TurnID:            "t-plan-2",
			IsTopLevel:        true,
			Permission:        agent.PermissionAuto,
			EffectiveReadOnly: false,
		},
	})
	if err != nil || !ok {
		t.Fatalf("BindTurn round 2 failed: ok=%v err=%v", ok, err)
	}
	_, body = postJSONRPC(t, client, ep2, map[string]any{"jsonrpc": "2.0", "id": 7, "method": "tools/list"})
	foundWrite := false
	for _, tl := range decodeToolList(t, body) {
		if tl.Name == "custom_write" {
			foundWrite = true
			break
		}
	}
	if !foundWrite {
		t.Fatalf("可写续跑回合重绑后 tools/list 应开放 custom_write：%s", body)
	}
	_, body = postJSONRPC(t, client, ep2, map[string]any{
		"jsonrpc": "2.0", "id": 8, "method": "tools/call",
		"params": map[string]any{"name": "custom_write", "arguments": map[string]any{}},
	})
	if env := decodeRPCReply(t, body); env.Error != nil {
		t.Fatalf("可写续跑回合 custom_write 不应报 RPC 错误：%s", body)
	}
	if res := decodeCallResult(t, body); res.IsError {
		t.Fatalf("可写续跑回合 custom_write 应允许执行，got=%s", body)
	}
	if gotPerm, _ := lastWritePerm.Load().(agent.PermissionMode); gotPerm != agent.PermissionAuto {
		t.Fatalf("可写续跑回合写工具权限应为 auto，got=%q", gotPerm)
	}
}

func TestBridgeConcurrentPlanApprovalMaintainsReadOnlyAndSharedToolContextRace(t *testing.T) {
	reg := agent.NewRegistry()
	reg.RegisterTool(&stubTool{name: "read_only_tool", readOnly: true})
	reg.RegisterTool(&stubTool{name: "custom_write", readOnly: false})
	approveEntered := make(chan struct{})
	releaseApprove := make(chan struct{})
	reg.RegisterTool(&dynamicPlanStubTool{
		name: "submit_plan",
		exec: func(_ context.Context, tc *agent.ToolContext, _ json.RawMessage) agent.ToolOutput {
			close(approveEntered)
			<-releaseApprove
			if tc != nil && tc.OnPlanApproved != nil {
				tc.OnPlanApproved(true)
			}
			return agent.ToolOutput{Content: "Plan approved concurrently."}
		},
	})

	kernel := agent.NewKernel(nil, reg)
	var approvedCount atomic.Int32
	sharedTC := kernel.NewExternalToolContext(context.Background(), agent.TurnRequest{
		SessionID:  "s-race-plan",
		TurnID:     "t-race-1",
		Permission: agent.PermissionAsk,
		Prompt:     agent.PromptConfig{ReadOnly: true},
		OnPlanApproved: func(_ bool) {
			approvedCount.Add(1)
		},
	}, true, true)

	srv := NewServer(ServerConfig{Registry: reg, ToolExecutor: kernel.ExecuteExternalTool})
	t.Cleanup(func() { _ = srv.Close(context.Background()) })
	ep, ok, err := srv.BindTurn(TurnBinding{
		SessionID:  "s-race-plan",
		TurnID:     "t-race-1",
		IsTopLevel: true,
		ReadOnly:   true,
		PlanMode:   true,
		ToolCtx:    sharedTC,
	})
	if err != nil || !ok {
		t.Fatalf("BindTurn failed: ok=%v err=%v", ok, err)
	}

	stopReaders := make(chan struct{})
	var readerWG sync.WaitGroup

	// 并发 HTTP 协程持续请求 tools/list 与 tools/call（只读与写工具），写工具全程必须被拒绝。
	for g := range 3 {
		readerWG.Add(1)
		go func(workerID int) {
			defer readerWG.Done()
			cli := newLoopbackHTTPClient()
			for i := 0; ; i++ {
				select {
				case <-stopReaders:
					return
				default:
				}
				switch (workerID + i) % 3 {
				case 0:
					_, _ = postJSONRPC(t, cli, ep, map[string]any{"jsonrpc": "2.0", "id": i + 1, "method": "tools/list"})
				case 1:
					_, _ = postJSONRPC(t, cli, ep, map[string]any{
						"jsonrpc": "2.0", "id": i + 1, "method": "tools/call",
						"params": map[string]any{"name": "read_only_tool", "arguments": map[string]any{}},
					})
				default:
					_, body := postJSONRPC(t, cli, ep, map[string]any{
						"jsonrpc": "2.0", "id": i + 1, "method": "tools/call",
						"params": map[string]any{"name": "custom_write", "arguments": map[string]any{}},
					})
					if env := decodeRPCReply(t, body); env.Error == nil {
						t.Errorf("planning round custom_write must remain blocked under concurrent approval: %s", body)
						return
					}
				}
			}
		}(g)
	}

	// 模拟 capimpl 并发无锁读取共享 *agent.ToolContext。
	readerWG.Add(1)
	go func() {
		defer readerWG.Done()
		for {
			select {
			case <-stopReaders:
				return
			default:
				cp := *sharedTC
				if !cp.EffectiveReadOnly || cp.Permission != agent.PermissionAsk {
					t.Errorf("共享 external ToolContext 必须保持只读不可变，got ro=%v perm=%q", cp.EffectiveReadOnly, cp.Permission)
					return
				}
			}
		}
	}()

	approveDone := make(chan string, 1)
	go func() {
		cli := newLoopbackHTTPClient()
		_, body := postJSONRPC(t, cli, ep, map[string]any{
			"jsonrpc": "2.0", "id": 999, "method": "tools/call",
			"params": map[string]any{"name": "submit_plan", "arguments": map[string]any{}},
		})
		approveDone <- string(body)
	}()

	<-approveEntered
	close(releaseApprove)
	approveBody := <-approveDone
	close(stopReaders)
	readerWG.Wait()

	if approvedCount.Load() != 1 {
		t.Fatalf("expected OnPlanApproved called once, got %d", approvedCount.Load())
	}
	if !strings.Contains(approveBody, externalPlanApprovedContinuationNote) {
		t.Fatalf("concurrent submit_plan approval missing continuation note: %s", approveBody)
	}

	// 规划回合结束前写工具仍必须被拒绝。
	cli := newLoopbackHTTPClient()
	_, body := postJSONRPC(t, cli, ep, map[string]any{
		"jsonrpc": "2.0", "id": 1000, "method": "tools/call",
		"params": map[string]any{"name": "custom_write", "arguments": map[string]any{}},
	})
	if env := decodeRPCReply(t, body); env.Error == nil {
		t.Fatalf("post-approval planning round must keep custom_write blocked until continuation rebind: %s", body)
	}
}
