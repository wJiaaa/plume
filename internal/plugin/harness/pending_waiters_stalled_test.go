// pending_waiters_stalled_test.go 验证内核层活跃等待者对停滞判定的抑制语义：
// 当会话存在活跃子智能体/后台任务等待自动回传（PendingSummary > 0）时，
// 轮询触发重复工具上限应按正常 StopReasonDone 结束等待回调，严禁误标 StopReasonStalled；
// 无活跃等待者时仍严格触发 StopReasonStalled 保护。
package harness

import (
	"context"
	"encoding/json"
	"testing"

	"plume/internal/core/agent"
	"plume/internal/core/llm"
	"plume/internal/core/session"
)

type stubPendingWaiters struct {
	count   int
	summary string
}

func (s stubPendingWaiters) PendingSummary(string) (int, string) {
	return s.count, s.summary
}

func TestPendingWaitersSuppressFalseStalled(t *testing.T) {
	store := openGuardTestStore(t)
	ctx := context.Background()

	buildRepeatedModel := func(n int) *scriptedRichModel {
		steps := make([]llm.Message, 0, n+1)
		for i := 0; i < n; i++ {
			steps = append(steps, llm.Message{
				Role: llm.RoleAssistant,
				Content: []llm.Content{{
					Type:  "tool_use",
					ID:    "poll-call",
					Name:  "strict_echo",
					Input: json.RawMessage(`{"path":"status.json","count":1}`),
				}},
				StopReason: llm.StopToolUse,
			})
		}
		steps = append(steps, llm.Message{
			Role:       llm.RoleAssistant,
			Content:    []llm.Content{{Type: "text", Text: "waiting"}},
			StopReason: llm.StopDone,
		})
		return &scriptedRichModel{steps: steps}
	}

	// 1. 存在 2 个活跃子智能体等待回传时，触及重复上限不得误标 StopReasonStalled，应按 StopReasonDone 正常结束。
	sessWait, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	regWait := agent.NewRegistry()
	regWait.RegisterTool(&strictEchoTool{})
	agWait := agent.NewKernel(store, regWait)
	resWait, err := NewDefaultHarness(agWait).RunTurn(ctx, buildRepeatedModel(12), agent.TurnRequest{
		SessionID: sessWait.ID,
		Text:      "wait for subagents",
		Waiters:   stubPendingWaiters{count: 2, summary: "2 active subagents"},
		Approver: func(context.Context, agent.ApprovalRequest) (agent.ApprovalDecision, error) {
			return agent.ApprovalDecision{Verdict: agent.VerdictAllowOnce}, nil
		},
	}, agent.TurnCallbacks{})
	if err != nil {
		t.Fatalf("RunTurn with active waiters failed: %v", err)
	}
	if resWait.Stop.Reason != session.StopReasonDone {
		t.Fatalf("存在活跃子智能体等待回传时应按 StopReasonDone 收尾而非误报 stalled，got=%+v", resWait.Stop)
	}
	if resWait.Stop.Error != "" {
		t.Fatalf("正常等待回调收尾不应携带停滞错误文案，got=%q", resWait.Stop.Error)
	}

	// 2. 无活跃等待者时，同等重复调用必须正常触发 StopReasonStalled 防死循环。
	sessNoWait, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	regNoWait := agent.NewRegistry()
	regNoWait.RegisterTool(&strictEchoTool{})
	agNoWait := agent.NewKernel(store, regNoWait)
	resNoWait, err := NewDefaultHarness(agNoWait).RunTurn(ctx, buildRepeatedModel(12), agent.TurnRequest{
		SessionID: sessNoWait.ID,
		Text:      "real stall without waiters",
		Waiters:   stubPendingWaiters{count: 0},
		Approver: func(context.Context, agent.ApprovalRequest) (agent.ApprovalDecision, error) {
			return agent.ApprovalDecision{Verdict: agent.VerdictAllowOnce}, nil
		},
	}, agent.TurnCallbacks{})
	if err != nil {
		t.Fatalf("RunTurn without waiters failed: %v", err)
	}
	if resNoWait.Stop.Reason != session.StopReasonStalled {
		t.Fatalf("无活跃等待者时重复死循环必须触发 StopReasonStalled，got=%+v", resNoWait.Stop)
	}
}
