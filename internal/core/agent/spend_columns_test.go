// spend_columns_test.go 验证 spend 账本新增 15 列（AttemptOutput、Prompt、10 类 Parts、Turns 与 8 类缓存未命中及 1024 噪声下限）完整落盘。
package agent

import (
	"context"
	"encoding/json"
	"math"
	"testing"

	"plume/internal/core/agent/compaction"
	"plume/internal/core/llm"
	"plume/internal/core/session"
)

func TestSpendAllFifteenExtendedColumns(t *testing.T) {
	ctx := context.Background()
	store, sum := openStore(t)
	reg := NewRegistry()
	pt := &probeTool{name: "echo_tool"}
	reg.RegisterTool(pt)
	a := NewWithRegistry(store, reg)

	crRate := 0.3
	cwRate := 3.75
	pricing := &llm.ModelPricing{
		Input:      3.0,
		Output:     15.0,
		CacheRead:  &crRate,
		CacheWrite: &cwRate,
	}

	step := 0
	model := &richFakeModel{
		fn: func(_ context.Context, _ []llm.Message, _ llm.StreamOptions, cb llm.StreamCallbacks) (llm.Message, error) {
			step++
			if step == 1 {
				// 触发一次 OnReset，检验 AttemptOutput 计入被丢弃的半截输出估算。
				if cb.OnThinking != nil {
					cb.OnThinking("先思考一截中文和英文分析 reasoning")
				}
				if cb.OnText != nil {
					cb.OnText("半截废弃输出")
				}
				if cb.OnReset != nil {
					cb.OnReset()
				}
				if cb.OnThinking != nil {
					cb.OnThinking("正式思考过程")
				}
				if cb.OnText != nil {
					cb.OnText("调用工具")
				}
				return llm.Message{
					Role:       llm.RoleAssistant,
					Provider:   "anthropic",
					Model:      "claude-sonnet-4",
					StopReason: llm.StopToolUse,
					Content: []llm.Content{
						{Type: "thinking", Thinking: "正式思考过程"},
						{Type: "text", Text: "调用工具"},
						{Type: "tool_use", ID: "c1", Name: "echo_tool", Input: json.RawMessage(`{}`)},
					},
					Usage: &llm.Usage{Input: 2000, CacheWrite: 1000, Output: 200},
				}, nil
			}
			// 第 2 步：预期前缀 3000，仅命中 500（漏命 2500 >= 1024），且模型/系统/工具/历史前缀未变 -> provider。
			return llm.Message{
				Role:       llm.RoleAssistant,
				Provider:   "anthropic",
				Model:      "claude-sonnet-4",
				StopReason: llm.StopDone,
				Content: []llm.Content{
					{Type: "thinking", Thinking: "总结结果"},
					{Type: "text", Text: "执行完成"},
				},
				Usage: &llm.Usage{Input: 2800, CacheRead: 500, CacheWrite: 200, Output: 120},
			}, nil
		},
	}

	if _, err := a.SendTurn(ctx, model, TurnRequest{
		SessionID:  sum.ID,
		Text:       "请调用工具并汇总结果",
		ProviderID: "anthropic",
		ModelID:    "claude-sonnet-4",
		Pricing:    pricing,
	}, TurnCallbacks{}); err != nil {
		t.Fatalf("SendTurn 失败: %v", err)
	}

	spends, err := store.ListSpend(ctx, sum.ID)
	if err != nil || len(spends) != 2 {
		t.Fatalf("期望 2 条 spend，got=%d err=%v", len(spends), err)
	}

	s0 := spends[0]
	if s0.AttemptOutput <= s0.Output {
		t.Fatalf("发生 OnReset 后 AttemptOutput 应大于 Output：attempt=%d out=%d", s0.AttemptOutput, s0.Output)
	}
	if s0.Prompt == nil || *s0.Prompt != 3000 {
		t.Fatalf("Prompt 期望 3000，got=%v", s0.Prompt)
	}
	if s0.Turns == nil || *s0.Turns != 1 {
		t.Fatalf("Turns 期望 1，got=%v", s0.Turns)
	}
	inSum := mustFloat(t, "System", s0.Parts.System) +
		mustFloat(t, "Instructions", s0.Parts.Instructions) +
		mustFloat(t, "Skills", s0.Parts.Skills) +
		mustFloat(t, "ToolDefs", s0.Parts.ToolDefs) +
		mustFloat(t, "User", s0.Parts.User) +
		mustFloat(t, "Injected", s0.Parts.Injected) +
		mustFloat(t, "Assistant", s0.Parts.Assistant) +
		mustFloat(t, "ToolResults", s0.Parts.ToolResults)
	if math.Abs(inSum-3000.0) > 0.01 {
		t.Fatalf("8 类输入 Parts 总和应等于 Prompt(3000)，got=%.4f", inSum)
	}
	outSum := mustFloat(t, "OutputThinking", s0.Parts.OutputThinking) +
		mustFloat(t, "OutputReply", s0.Parts.OutputReply)
	if math.Abs(outSum-200.0) > 0.01 {
		t.Fatalf("2 类输出 Parts 总和应等于 Output(200)，got=%.4f", outSum)
	}
	if s0.MissTokens != nil || s0.MissCause != nil {
		t.Fatalf("首步不应标记缓存未命中: %+v", s0)
	}

	s1 := spends[1]
	if s1.MissTokens == nil || *s1.MissTokens != 2500 {
		t.Fatalf("第 2 步 MissTokens 期望 2500，got=%v", s1.MissTokens)
	}
	if s1.MissCause == nil || *s1.MissCause != session.MissCauseProvider {
		t.Fatalf("第 2 步 MissCause 期望 provider，got=%v", s1.MissCause)
	}
	if s1.MissCost == nil || *s1.MissCost <= 0 {
		t.Fatalf("第 2 步 MissCost 期望 > 0，got=%v", s1.MissCost)
	}
	if s1.Parts.ToolResults == nil || *s1.Parts.ToolResults <= 0 {
		t.Fatalf("第 2 步包含 tool_result，Parts.ToolResults 应 > 0，got=%v", s1.Parts.ToolResults)
	}
}

func TestSpendCacheMissCausesAndNoiseFloor(t *testing.T) {
	cr := 0.3
	cw := 3.75
	pricing := &llm.ModelPricing{Input: 3.0, Output: 15.0, CacheRead: &cr, CacheWrite: &cw}

	baseStep := func() *compaction.SpendStepContext {
		return &compaction.SpendStepContext{
			System: "sys-v1",
			Sections: []compaction.SectionInput{
				{ID: "core", Text: "system core"},
				{ID: "projectInstructions", Text: "project rules"},
				{ID: "skills", Text: "skill list"},
			},
			Tools: []llm.ToolDefinition{{Name: "read", Description: "read file"}},
			Messages: []llm.Message{
				{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "hi"}}},
				{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "hello"}}},
			},
		}
	}

	// 1. 噪声下限 < 1024 不应写入 MissTokens/MissCause。
	trNoise := compaction.NewSpendPrefixTracker()
	r1 := session.SpendRecord{SessionID: "s1", Provider: "p", Model: "m1", Input: 2000, Output: 10}
	trNoise.PopulateSpendRecord(&r1, baseStep(), llm.Message{}, pricing)
	r2 := session.SpendRecord{SessionID: "s1", Provider: "p", Model: "m1", Input: 1200, CacheRead: 1100, Output: 10}
	trNoise.PopulateSpendRecord(&r2, baseStep(), llm.Message{}, pricing)
	if r2.MissTokens != nil || r2.MissCause != nil {
		t.Fatalf("漏命 900 < 1024 应被噪声下限过滤: tokens=%v cause=%v", r2.MissTokens, r2.MissCause)
	}

	// 2. 逐一验证全部 7 种明确原因归类（model / compaction / rewind / tools / prompt / rewrite / provider）。
	cases := []struct {
		name   string
		mutate func(step *compaction.SpendStepContext, rec *session.SpendRecord)
		want   session.CacheMissCause
	}{
		{
			name: "model",
			mutate: func(_ *compaction.SpendStepContext, rec *session.SpendRecord) {
				rec.Model = "m2"
			},
			want: session.MissCauseModel,
		},
		{
			name: "compaction",
			mutate: func(step *compaction.SpendStepContext, _ *session.SpendRecord) {
				step.CompactionsCount = 1
			},
			want: session.MissCauseCompaction,
		},
		{
			name: "rewind",
			mutate: func(step *compaction.SpendStepContext, _ *session.SpendRecord) {
				step.Messages = step.Messages[:1]
			},
			want: session.MissCauseRewind,
		},
		{
			name: "tools",
			mutate: func(step *compaction.SpendStepContext, _ *session.SpendRecord) {
				step.Tools = append(step.Tools, llm.ToolDefinition{Name: "write", Description: "write file"})
			},
			want: session.MissCauseTools,
		},
		{
			name: "prompt",
			mutate: func(step *compaction.SpendStepContext, _ *session.SpendRecord) {
				step.System = "sys-v2"
			},
			want: session.MissCausePrompt,
		},
		{
			name: "rewrite",
			mutate: func(step *compaction.SpendStepContext, _ *session.SpendRecord) {
				step.Messages[0].Content[0].Text = "edited-hi"
			},
			want: session.MissCauseRewrite,
		},
		{
			name: "provider",
			mutate: func(step *compaction.SpendStepContext, _ *session.SpendRecord) {
				step.Messages = append(step.Messages, llm.Message{
					Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "next"}},
				})
			},
			want: session.MissCauseProvider,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tr := compaction.NewSpendPrefixTracker()
			first := session.SpendRecord{SessionID: "sess", Provider: "p", Model: "m1", Input: 3000, Output: 10}
			tr.PopulateSpendRecord(&first, baseStep(), llm.Message{}, pricing)

			nextStep := baseStep()
			second := session.SpendRecord{SessionID: "sess", Provider: "p", Model: "m1", Input: 2800, CacheRead: 200, CacheWrite: 500, Output: 10}
			tc.mutate(nextStep, &second)
			tr.PopulateSpendRecord(&second, nextStep, llm.Message{}, pricing)

			if second.MissCause == nil || *second.MissCause != tc.want {
				t.Fatalf("%s: 期望 MissCause=%q, got=%v", tc.name, tc.want, second.MissCause)
			}
			if second.MissTokens == nil || *second.MissTokens != 2800 {
				t.Fatalf("%s: 期望 MissTokens=2800, got=%v", tc.name, second.MissTokens)
			}
			if second.MissCost == nil || *second.MissCost <= 0 {
				t.Fatalf("%s: 期望 MissCost > 0, got=%v", tc.name, second.MissCost)
			}
		})
	}
}

func mustFloat(t *testing.T, name string, p *float64) float64 {
	t.Helper()
	if p == nil {
		t.Fatalf("Parts.%s 不应为 nil", name)
	}
	return *p
}
