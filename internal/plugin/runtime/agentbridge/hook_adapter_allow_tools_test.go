// hook_adapter_allow_tools_test.go 验证 model.context allowTools（省略/空集/非空与超限 256 KiB 回退）、
// context.compact 取消 ShortCircuit 兼容、单插件双阶段 tool.approve(before+prompt) 及非法阶段过滤。
package agentbridge

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/core/agent"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/agent/runtime/telemetry"
	"plume/internal/core/llm"
)

func TestHookAdapterModelContextAllowToolsAndOversizeFallback(t *testing.T) {
	ctx := context.Background()

	t.Run("omitted vs explicit empty allowTools and HookPass telemetry", func(t *testing.T) {
		var (
			mu        sync.Mutex
			respPatch json.RawMessage
			seenTools []string
			traces    []telemetry.HookTrace
		)
		inv := &haTestInvoker{
			fn: func(_ context.Context, _ string, req pluginapi.HookInterceptRequest) (pluginapi.HookInterceptResponse, error) {
				var body struct {
					ToolNames []string `json:"toolNames"`
				}
				_ = json.Unmarshal(req.Payload, &body)
				mu.Lock()
				seenTools = body.ToolNames
				patch := respPatch
				mu.Unlock()
				return pluginapi.HookInterceptResponse{Patch: patch}, nil
			},
		}
		reg := agent.NewRegistry()
		adapter := NewHookAdapter(reg, inv, nil)
		adapter.SetTelemetryObserver(&v210SpyTelemetry{
			onTrace: func(tr telemetry.HookTrace) {
				mu.Lock()
				traces = append(traces, tr)
				mu.Unlock()
			},
		})
		adapter.SyncPluginInterceptors("vendor.ctx", []pluginapi.InterceptorDecl{
			{Hook: pluginapi.InterceptModelContext, Phase: pluginapi.PhaseBefore, Order: 10},
		})
		fn := reg.Hooks()[0].TransformModelContext

		// 1. 省略 allowTools：AllowTools 必须为 nil。
		mu.Lock()
		respPatch = json.RawMessage(`{}`)
		mu.Unlock()
		resOmit, err := fn(ctx, agent.ModelContextInput{SessionID: "s1", ToolNames: []string{"read", "bash"}})
		if err != nil || resOmit.AllowTools != nil {
			t.Fatalf("omitted allowTools must yield nil AllowTools, got %+v err=%v", resOmit, err)
		}
		if !slices.Equal(seenTools, []string{"read", "bash"}) {
			t.Fatalf("expected toolNames forwarded in model.context payload, got %v", seenTools)
		}

		// 2. 显式空集 allowTools=[]：AllowTools 非 nil 且 len==0，同时 isEmptyInterceptResponse 为 false（上报 HookPass）。
		mu.Lock()
		respPatch = json.RawMessage(`{"allowTools":[]}`)
		mu.Unlock()
		resEmpty, err := fn(ctx, agent.ModelContextInput{SessionID: "s1", ToolNames: []string{"read", "bash"}})
		if err != nil || resEmpty.AllowTools == nil || len(*resEmpty.AllowTools) != 0 {
			t.Fatalf("explicit empty allowTools must yield non-nil empty AllowTools, got %+v err=%v", resEmpty, err)
		}
		if isEmptyInterceptResponse(pluginapi.HookInterceptResponse{Patch: respPatch}) {
			t.Fatal("isEmptyInterceptResponse must return false for explicit allowTools:[] patch")
		}
		mu.Lock()
		gotTraces := len(traces)
		changedIn := gotTraces > 0 && traces[0].Layers[0].ChangedInput
		mu.Unlock()
		if gotTraces != 1 || !changedIn {
			t.Fatalf("expected 1 HookTrace with ChangedInput=true for allowTools:[], got count=%d changedIn=%v", gotTraces, changedIn)
		}
	})

	t.Run("oversize >256KiB messages falls back to metadata with toolNames and still applies allowTools", func(t *testing.T) {
		var sawFallback map[string]any
		inv := &haTestInvoker{
			fn: func(_ context.Context, _ string, req pluginapi.HookInterceptRequest) (pluginapi.HookInterceptResponse, error) {
				if len(req.Payload) > pluginapi.MaxPayloadBytes {
					t.Errorf("model.context fallback payload exceeded 256 KiB: %d", len(req.Payload))
				}
				_ = json.Unmarshal(req.Payload, &sawFallback)
				return pluginapi.HookInterceptResponse{Patch: json.RawMessage(`{"allowTools":["read"]}`)}, nil
			},
		}
		reg := agent.NewRegistry()
		adapter := NewHookAdapter(reg, inv, nil)
		adapter.SetPluginMeta("vendor.ctx", PluginMeta{
			Origin:       "market",
			Capabilities: []pluginapi.CapabilityGrant{{Name: pluginapi.CapSessionsRead}},
		})
		adapter.SyncPluginInterceptors("vendor.ctx", []pluginapi.InterceptorDecl{
			{Hook: pluginapi.InterceptModelContext, Phase: pluginapi.PhaseBefore, Order: 10},
		})
		fn := reg.Hooks()[0].TransformModelContext

		hugeMsgs := []llm.Message{{
			Role:    llm.RoleUser,
			Content: []llm.Content{{Type: "text", Text: strings.Repeat("M", 300*1024)}},
		}}
		res, err := fn(ctx, agent.ModelContextInput{
			SessionID:   "s-huge",
			TurnID:      "turn-huge-42",
			OwnSections: []prompt.Section{{ID: "plugin/vendor.ctx/sec-1", Category: "plugin", Text: "prompt"}},
			Messages:    hugeMsgs,
			ToolNames:   []string{"read", "bash"},
		})
		if err != nil || res.AllowTools == nil || !slices.Equal(*res.AllowTools, []string{"read"}) {
			t.Fatalf("oversize model.context must still apply allowTools via fallback, got %+v err=%v", res, err)
		}
		if sawFallback["inputTruncated"] != true {
			t.Fatalf("expected inputTruncated=true in oversize fallback payload, got %+v", sawFallback)
		}
		if sawFallback["turnId"] != "turn-huge-42" {
			t.Fatalf("expected turnId preserved in oversize fallback payload, got %+v", sawFallback["turnId"])
		}
		rawTools, ok := sawFallback["toolNames"].([]any)
		if !ok || len(rawTools) != 2 || rawTools[0] != "read" || rawTools[1] != "bash" {
			t.Fatalf("expected toolNames preserved in oversize fallback payload, got %+v", sawFallback["toolNames"])
		}
	})
}

func TestHookAdapterCompactNoShortCircuitFallbackAndDualToolApprovePhases(t *testing.T) {
	ctx := context.Background()

	// 1. context.compact 返回 ShortCircuit（无 Patch）绝不再被当成 Patch 处理。
	invCompact := &haTestInvoker{
		fn: func(_ context.Context, _ string, _ pluginapi.HookInterceptRequest) (pluginapi.HookInterceptResponse, error) {
			return pluginapi.HookInterceptResponse{
				ShortCircuit: json.RawMessage(`{"keep":1,"summary":"legacy-sc-summary"}`),
			}, nil
		},
	}
	regCompact := agent.NewRegistry()
	NewHookAdapter(regCompact, invCompact, nil).SyncPluginInterceptors("vendor.compact", []pluginapi.InterceptorDecl{
		{Hook: pluginapi.InterceptContextCompact, Phase: pluginapi.PhaseBefore, Order: 10},
	})
	sugg, err := regCompact.Hooks()[0].BeforeCompact(ctx, agent.CompactInput{
		SessionID: "s1",
		Messages: []llm.Message{
			{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "u0"}}},
			{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "a1"}}},
		},
	})
	if err != nil || sugg.Handled {
		t.Fatalf("context.compact ShortCircuit must no longer be treated as Patch, got %+v err=%v", sugg, err)
	}

	// 2. 单插件同时声明 tool.approve(before) 与 tool.approve(prompt) 均精准触发，同时非法阶段声明被静默过滤。
	var phases []pluginapi.InterceptorPhase
	invApprove := &haTestInvoker{
		fn: func(_ context.Context, _ string, req pluginapi.HookInterceptRequest) (pluginapi.HookInterceptResponse, error) {
			phases = append(phases, req.Phase)
			return pluginapi.HookInterceptResponse{Action: "pass"}, nil
		},
	}
	regApprove := agent.NewRegistry()
	NewHookAdapter(regApprove, invApprove, nil).SyncPluginInterceptors("vendor.dual", []pluginapi.InterceptorDecl{
		{Hook: pluginapi.InterceptToolApprove, Phase: pluginapi.PhaseBefore, Order: 10},
		{Hook: pluginapi.InterceptToolApprove, Phase: pluginapi.PhasePrompt, Order: 20},
		// 以下均为退役/非法 (hook, phase) 组合，必须被 ValidInterceptorDeclPhase 过滤。
		{Hook: pluginapi.InterceptToolApprove, Phase: pluginapi.PhaseAfter, Order: 30},
		{Hook: pluginapi.InterceptContextCompact, Phase: pluginapi.PhaseAfter, Order: 30},
		{Hook: pluginapi.InterceptPromptSubmit, Phase: pluginapi.PhaseAfter, Order: 30},
		{Hook: pluginapi.InterceptModelContext, Phase: pluginapi.PhaseAfter, Order: 30},
		{Hook: pluginapi.InterceptStepEnd, Phase: pluginapi.PhaseBefore, Order: 30},
	})
	if gotHooks := len(regApprove.Hooks()); gotHooks != 2 {
		t.Fatalf("expected only 2 valid hooks (tool.approve before+prompt), got %d", gotHooks)
	}
	tc := &agent.ToolContext{SessionID: "s-dual", Permission: agent.PermissionAsk}
	tc.SetRegistry(regApprove)
	tc.SetApprover(func(_ context.Context, _ agent.ApprovalRequest) (agent.ApprovalDecision, error) {
		return agent.ApprovalDecision{Verdict: agent.VerdictAllowOnce, Source: agent.SourceHuman}, nil
	})
	if dec, err := tc.Approve(ctx, agent.ApprovalRequest{ToolName: "write", Reason: "confirm"}); err != nil || !dec.Approved() {
		t.Fatalf("Approve failed: dec=%+v err=%v", dec, err)
	}
	if !slices.Equal(phases, []pluginapi.InterceptorPhase{pluginapi.PhaseBefore, pluginapi.PhasePrompt}) {
		t.Fatalf("expected both before and prompt phases invoked for single plugin, got %v", phases)
	}
}
