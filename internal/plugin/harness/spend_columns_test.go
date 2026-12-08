// spend_columns_test.go 验证 spend 账本新增 15 列（AttemptOutput、Prompt、10 类 Parts、Turns 与 8 类缓存未命中及 1024 噪声下限）完整落盘。
package harness

import (
	"context"
	"encoding/json"
	"math"
	"testing"

	"plume/internal/core/agent"
	"plume/internal/core/agent/compaction"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/llm"
	llmops "plume/internal/core/llm/ops"
	"plume/internal/core/session"
)

func TestSpendAllFifteenExtendedColumns(t *testing.T) {
	ctx := context.Background()
	store, sum := openStore(t)
	reg := agent.NewRegistry()
	pt := &probeTool{name: "echo_tool"}
	reg.RegisterTool(pt)
	a := agent.NewKernel(store, reg)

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

	if _, err := NewDefaultHarness(a).RunTurn(ctx, model, agent.TurnRequest{
		SessionID:  sum.ID,
		Text:       "请调用工具并汇总结果",
		ProviderID: "anthropic",
		ModelID:    "claude-sonnet-4",
		Pricing:    pricing,
	}, agent.TurnCallbacks{}); err != nil {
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

func TestSpendConcurrentAuxCallNoStealAndNoResidual(t *testing.T) {
	ctx := context.Background()
	store, sum := openStore(t)
	reg := agent.NewRegistry()

	cr := 0.3
	cw := 3.75
	pricing := &llm.ModelPricing{Input: 3.0, Output: 15.0, CacheRead: &cr, CacheWrite: &cw}

	var a *agent.Kernel
	// 模拟标题辅助调用在主对话步骤执行工具期间并发落盘，验证绝不偷走主步骤上下文。
	toolEntered := make(chan struct{})
	auxDone := make(chan struct{})
	reg.RegisterTool(&callbackTool{
		name: "blocking_tool",
		exec: func(ctx context.Context, _ *agent.ToolContext, _ json.RawMessage) agent.ToolOutput {
			close(toolEntered)
			<-auxDone
			return agent.ToolOutput{Content: "ok"}
		},
	})
	a = agent.NewKernel(store, reg)

	auxModel := &richFakeModel{
		fn: func(_ context.Context, _ []llm.Message, _ llm.StreamOptions, _ llm.StreamCallbacks) (llm.Message, error) {
			return llm.Message{
				Role:       llm.RoleAssistant,
				Provider:   "anthropic",
				Model:      "claude-haiku",
				StopReason: llm.StopDone,
				Content:    []llm.Content{{Type: "text", Text: "并发标题"}},
				Usage:      &llm.Usage{Input: 100, Output: 10},
			}, nil
		},
	}

	step := 0
	mainModel := &richFakeModel{
		fn: func(_ context.Context, _ []llm.Message, _ llm.StreamOptions, _ llm.StreamCallbacks) (llm.Message, error) {
			step++
			switch step {
			case 1:
				return llm.Message{
					Role:       llm.RoleAssistant,
					Provider:   "anthropic",
					Model:      "claude-sonnet-4",
					StopReason: llm.StopToolUse,
					Content: []llm.Content{
						{Type: "text", Text: "先跑工具"},
						{Type: "tool_use", ID: "c1", Name: "blocking_tool", Input: json.RawMessage(`{}`)},
					},
					Usage: &llm.Usage{Input: 2000, CacheWrite: 1000, Output: 120},
				}, nil
			case 2:
				// 无 Usage 响应不应残留任何上下文污染后续辅助调用。
				return llm.Message{
					Role:       llm.RoleAssistant,
					Provider:   "anthropic",
					Model:      "claude-sonnet-4",
					StopReason: llm.StopDone,
					Content:    []llm.Content{{Type: "text", Text: "完成"}},
					Usage:      nil,
				}, nil
			}
			return llm.Message{Role: llm.RoleAssistant, StopReason: llm.StopDone}, nil
		},
	}

	go func() {
		<-toolEntered
		_, _, _ = workflow.GenerateTitleWithMeta(ctx, store, auxModel, sum.ID, "这是一个足够长用于触发自动标题生成的测试消息", "anthropic", "claude-haiku", pricing, func(rctx context.Context, sid, prov, mdl string, pr *llm.ModelPricing, reply llm.Message) {
			_ = a.RecordSpend(rctx, agent.SpendRecordFromReply(sid, prov, mdl, pr, reply))
		})
		close(auxDone)
	}()

	if _, err := NewDefaultHarness(a).RunTurn(ctx, mainModel, agent.TurnRequest{
		SessionID:  sum.ID,
		Text:       "请调用工具并汇报结果",
		ProviderID: "anthropic",
		ModelID:    "claude-sonnet-4",
		Pricing:    pricing,
	}, agent.TurnCallbacks{}); err != nil {
		t.Fatalf("SendTurn 失败: %v", err)
	}

	// 再发起一次 commit message 辅助调用，验证前一步 Usage==nil 没有残留上下文。
	_, commitReply, commitErr := llmops.GenerateCommitMessage(ctx, auxModel, sum.ID, "diff --git a/a.go b/a.go\n+ok", "staged", "zh")
	_ = a.RecordSpend(ctx, agent.SpendRecordFromReply(sum.ID, "anthropic", "claude-haiku", pricing, commitReply))
	if commitErr != nil {
		t.Fatalf("GenerateCommitMessage 失败: %v", commitErr)
	}

	spends, err := store.ListSpend(ctx, sum.ID)
	if err != nil || len(spends) != 3 {
		t.Fatalf("期望 3 条 spend（标题+主步1+提交信息），got=%d err=%v", len(spends), err)
	}
	var mainRec *session.SpendRecord
	auxCount := 0
	for i := range spends {
		sp := &spends[i]
		if sp.Model == "claude-sonnet-4" {
			mainRec = sp
		} else {
			auxCount++
			if sp.Turns != nil {
				t.Fatalf("辅助调用不应被赋予主对话 Turns：%+v", sp)
			}
			if sp.Parts.ToolDefs != nil && *sp.Parts.ToolDefs > 0 {
				t.Fatalf("辅助调用不应偷走主对话 ToolDefs 分摊：%+v", sp.Parts)
			}
		}
	}
	if auxCount != 2 || mainRec == nil {
		t.Fatalf("账本归属不符：aux=%d main=%v", auxCount, mainRec)
	}
	if mainRec.Turns == nil || *mainRec.Turns != 1 || mainRec.Tools == nil || *mainRec.Tools != 1 {
		t.Fatalf("主步骤被并发辅助调用偷走了扩展上下文：%+v", mainRec)
	}
}

func TestSpendCacheMissBoundedNoCacheModelAndUnknownReachable(t *testing.T) {
	cr := 0.3
	cw := 3.75
	pricing := &llm.ModelPricing{Input: 3.0, Output: 15.0, CacheRead: &cr, CacheWrite: &cw}
	mkStep := func(sys string) *compaction.SpendStepContext {
		return &compaction.SpendStepContext{
			System: sys,
			Messages: []llm.Message{
				{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "hello"}}},
			},
		}
	}

	// 1. 压缩/回退导致当前 promptTotal < prev.PromptTokens 时，missed 受 min(prev, cur) 约束，绝不大于 cur prompt。
	trBound := compaction.NewSpendPrefixTracker()
	r1 := session.SpendRecord{SessionID: "s-bound", Provider: "anthropic", Model: "claude-4", Input: 5000, CacheWrite: 5000, Output: 50}
	trBound.PopulateSpendRecord(&r1, mkStep("sys"), llm.Message{}, pricing)
	step2 := mkStep("sys")
	step2.CompactionsCount = 1
	r2 := session.SpendRecord{SessionID: "s-bound", Provider: "anthropic", Model: "claude-4", Input: 2300, CacheRead: 200, Output: 50}
	trBound.PopulateSpendRecord(&r2, step2, llm.Message{}, pricing)
	if r2.MissTokens == nil || *r2.MissTokens != 2300 {
		t.Fatalf("压缩后 missed 应为 min(10000, 2500)-200=2300，got=%v", r2.MissTokens)
	}
	if r2.MissCause == nil || *r2.MissCause != session.MissCauseCompaction {
		t.Fatalf("期望 compaction 原因，got=%v", r2.MissCause)
	}

	// 2. 全程无缓存能力模型（连续未见 CacheRead/CacheWrite）必须跳过缓存未命中归因。
	trNoCache := compaction.NewSpendPrefixTracker()
	nc1 := session.SpendRecord{SessionID: "s-nocache", Provider: "ollama", Model: "qwen2.5", Input: 4000, Output: 100}
	trNoCache.PopulateSpendRecord(&nc1, mkStep("sys-1"), llm.Message{}, pricing)
	nc2 := session.SpendRecord{SessionID: "s-nocache", Provider: "ollama", Model: "qwen2.5", Input: 4500, Output: 100}
	trNoCache.PopulateSpendRecord(&nc2, mkStep("sys-2"), llm.Message{}, pricing)
	if nc2.MissTokens != nil || nc2.MissCause != nil {
		t.Fatalf("无缓存能力模型不应伪报缓存未命中：tokens=%v cause=%v", nc2.MissTokens, nc2.MissCause)
	}

	// 3. MissCauseUnknown 在缺乏上一步前缀指纹（全空快照）时必须真实可达。
	trUnknown := compaction.NewSpendPrefixTracker()
	u1 := session.SpendRecord{SessionID: "s-unk", Provider: "anthropic", Model: "claude-4", Input: 1000, CacheWrite: 2000, Output: 50}
	trUnknown.PopulateSpendRecord(&u1, &compaction.SpendStepContext{}, llm.Message{}, pricing)
	u2 := session.SpendRecord{SessionID: "s-unk", Provider: "anthropic", Model: "claude-4", Input: 2800, CacheRead: 200, Output: 50}
	trUnknown.PopulateSpendRecord(&u2, &compaction.SpendStepContext{}, llm.Message{}, pricing)
	if u2.MissCause == nil || *u2.MissCause != session.MissCauseUnknown {
		t.Fatalf("全空前序指纹应真实归类为 MissCauseUnknown，got=%v", u2.MissCause)
	}
}

type callbackTool struct {
	name string
	exec func(ctx context.Context, tc *agent.ToolContext, input json.RawMessage) agent.ToolOutput
}

func (c *callbackTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{Name: c.name, Description: "test callback tool", InputSchema: map[string]any{"type": "object"}}
}
func (c *callbackTool) ReadOnly() bool { return false }
func (c *callbackTool) Execute(ctx context.Context, tc *agent.ToolContext, input json.RawMessage) agent.ToolOutput {
	return c.exec(ctx, tc, input)
}
