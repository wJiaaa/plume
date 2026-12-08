// compaction_recovery_test.go 验证 L1 热缓存分叉拒绝模型工具调用/截断残句并安全降级 L2，避免非摘要过渡语污染历史上下文。
package harness

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"plume/internal/core/agent"
	"plume/internal/core/agent/compaction"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace"
	"plume/internal/core/workspace/scratch"
)

type l1RejectThenL2Model struct {
	calls int
}

func (m *l1RejectThenL2Model) Stream(ctx context.Context, history []llm.Message, onText func(string)) (llm.Message, error) {
	return m.StreamWithOptions(ctx, history, llm.StreamOptions{}, llm.StreamCallbacks{OnText: onText})
}

func (m *l1RejectThenL2Model) StreamWithOptions(_ context.Context, _ []llm.Message, opts llm.StreamOptions, _ llm.StreamCallbacks) (llm.Message, error) {
	m.calls++
	// 第 1 次为 L1 热缓存分叉（携带 frozenTools）：模拟模型误发过渡语 + tool_use，必须被 callCompactionModel 拒绝！
	if len(opts.Tools) > 0 {
		return llm.Message{
			Role: llm.RoleAssistant,
			Content: []llm.Content{
				{Type: "text", Text: "我先读取相关文件确认一下"},
				{Type: "tool_use", ID: "bogus-tu", Name: "read", Input: json.RawMessage(`{"path":"a.go"}`)},
			},
			StopReason: llm.StopToolUse,
		}, nil
	}
	// 降级到 L2（不带 Tools）：返回合法 6 节摘要。
	return llm.Message{
		Role:       llm.RoleAssistant,
		Content:    []llm.Content{{Type: "text", Text: "## Goal\nL2 干净摘要"}},
		StopReason: llm.StopDone,
	}, nil
}

func TestCompactionL1RejectsToolUseAndFallsBackToL2(t *testing.T) {
	store := openGuardTestStore(t)
	ag := agent.NewKernel(store, nil)
	ctx := context.Background()
	s, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	for i := 0; i < 8; i++ {
		role := llm.RoleUser
		if i%2 == 1 {
			role = llm.RoleAssistant
		}
		_ = store.Append(ctx, s.ID, llm.Message{
			Role:      role,
			Content:   []llm.Content{{Type: "text", Text: strings.Repeat("历史记录正文 ", 300)}},
			Timestamp: now.Add(time.Duration(i) * time.Second).UnixMilli(),
		})
	}
	fpRaw, _ := json.Marshal(prompt.FrozenPrompt{
		Head:     1,
		Sections: []prompt.Section{{ID: "identity", Text: "Plume"}},
		Tools:    []llm.ToolDefinition{{Name: "read", Description: "read file"}},
	})
	_ = store.UpdateContext(ctx, s.ID, func(cur *session.ContextRecord) { cur.Prompt = fpRaw })

	mdl := &l1RejectThenL2Model{}
	// 1. IdleOnly 模式下 L1 试图调用工具必须直接撤回报错，绝不把过渡语当摘要落盘。
	if _, err := NewDefaultHarness(ag).Compact(ctx, mdl, CompactOptions{SessionID: s.ID, WindowTokens: 16_000, Manual: false, IdleOnly: true, Note: "", LastReqAt: now.Add(-30 * time.Second), OnCompaction: nil}); err == nil {
		t.Fatal("IdleOnly 下 L1 返回 tool_use 必须撤回报错")
	}

	// 2. 非 IdleOnly 模式下 L1 被拒后自动降级 L2 生成干净摘要，且不得包含工具过渡语。
	res, err := NewDefaultHarness(ag).Compact(ctx, mdl, CompactOptions{SessionID: s.ID, WindowTokens: 16_000, Manual: true, IdleOnly: false, Note: "", LastReqAt: now.Add(-30 * time.Second), OnCompaction: nil})
	if err != nil || !res.Compacted || res.Entry.Via != "independent" {
		t.Fatalf("L1 尝试调工具被拒后应降级到 L2 independent，got via=%q compacted=%v err=%v", res.Entry.Via, res.Compacted, err)
	}
	if strings.Contains(res.Entry.Summary, "我先读取相关文件") || !strings.Contains(res.Entry.Summary, "L2 干净摘要") {
		t.Fatalf("压缩摘要绝不能污染工具过渡语，got=%q", res.Entry.Summary)
	}
}

func TestProjectRequestMessagesDoesNotPrunePerStepAndViewsAtSuppressesOldUsage(t *testing.T) {
	store := openGuardTestStore(t)
	ag := agent.NewKernel(store, nil)
	ag.SetScratchManager(scratch.NewManager(t.TempDir()))
	ctx := context.Background()
	s, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	big := strings.Repeat("BIG_TOOL_BODY_", 900) // > 8 KiB
	_ = store.Append(ctx, s.ID, llm.Message{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "u0"}}, Timestamp: now.UnixMilli()})
	_ = store.Append(ctx, s.ID, llm.Message{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "tool_use", ID: "tu-big", Name: "bash"}}, Timestamp: now.Add(time.Second).UnixMilli()})
	_ = store.Append(ctx, s.ID, llm.Message{Role: llm.RoleUser, Content: []llm.Content{{Type: "tool_result", ToolUseID: "tu-big", Name: "bash", Result: big}}, Timestamp: now.Add(2 * time.Second).UnixMilli()})
	for i := 0; i < 8; i++ {
		role := llm.RoleAssistant
		if i%2 == 1 {
			role = llm.RoleUser
		}
		_ = store.Append(ctx, s.ID, llm.Message{
			Role: role, Content: []llm.Content{{Type: "text", Text: "msg"}},
			Timestamp: now.Add(time.Duration(3+i) * time.Second).UnixMilli(),
			Usage:     &llm.Usage{Input: 29_500, Output: 500, Total: 30_000},
		})
	}

	raw, _ := store.Messages(ctx, s.ID)
	h := NewDefaultHarness(ag)
	proj, rec := h.projectRequestMessages(ctx, s.ID, raw)
	if len(rec.Views) != 0 {
		t.Fatalf("每步 projectRequestMessages 不应主动剪枝写入 Views，got=%v", rec.Views)
	}
	if proj[2].Content[0].Result != big {
		t.Fatal("无持久化 Views 时每步请求不得改写历史工具输出以破坏前缀缓存")
	}
	if arts, _ := ag.ArtifactStore().List(s.ID); len(arts) != 0 {
		t.Fatalf("每步投影不得写入 artifact://，got=%d", len(arts))
	}

	// 写入已持久化 Views 与 ViewsAt 后，projectRequestMessages 仅只读应用，且 ViewsAt 屏蔽旧实测 Usage 防止误触发自动压缩。
	viewsAt := now.Add(30 * time.Second).UnixMilli()
	_ = store.UpdateContext(ctx, s.ID, func(cur *session.ContextRecord) {
		cur.Views = map[string][]string{"tu-big": {"[persisted pruned view]"}}
		cur.ViewsAt = viewsAt
	})
	proj2, _ := h.projectRequestMessages(ctx, s.ID, raw)
	if proj2[2].Content[0].Result != "[persisted pruned view]" {
		t.Fatalf("应只读应用已持久化的 Views，got=%q", proj2[2].Content[0].Result)
	}
	compactCalled := false
	mdl := &scriptedRichModel{steps: []llm.Message{
		{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "ok"}}, StopReason: llm.StopDone},
	}}
	_, err = NewDefaultHarness(ag).RunTurn(ctx, mdl, agent.TurnRequest{
		SessionID: s.ID, Text: "继续", WindowTokens: 32_000, Scope: workspace.Scope{CWD: t.TempDir()},
	}, agent.TurnCallbacks{
		OnCompaction: func(session.CompactionRun) { compactCalled = true },
	})
	if err != nil {
		t.Fatal(err)
	}
	if compactCalled {
		t.Fatal("ViewsAt 之后的请求应忽略剪枝前残留的 30000 旧 Usage，不得误触发自动压缩")
	}
}

type overflowOrderModel struct {
	calls          int
	failAll        bool
	seenHistories  [][]llm.Message
	sawCompaction  bool
	sawWithheld    bool
	compactionCall int
}

func (m *overflowOrderModel) Stream(ctx context.Context, history []llm.Message, onText func(string)) (llm.Message, error) {
	return m.StreamWithOptions(ctx, history, llm.StreamOptions{}, llm.StreamCallbacks{OnText: onText})
}

func (m *overflowOrderModel) StreamWithOptions(_ context.Context, history []llm.Message, opts llm.StreamOptions, _ llm.StreamCallbacks) (llm.Message, error) {
	m.calls++
	// 识别压缩模型调用（L2 携带 SummaryPromptSystem）
	if strings.Contains(opts.System, "## Constraints") {
		m.sawCompaction = true
		m.compactionCall = m.calls
		return llm.Message{
			Role: llm.RoleAssistant, Provider: "anthropic", Model: "claude-test",
			Content:    []llm.Content{{Type: "text", Text: "## Goal\nCompacted summary"}},
			Usage:      &llm.Usage{Input: 500, Output: 120, Total: 620},
			StopReason: llm.StopDone,
		}, nil
	}
	cp := append([]llm.Message(nil), history...)
	m.seenHistories = append(m.seenHistories, cp)
	hasWithheld := false
	for _, msg := range history {
		for _, c := range msg.Content {
			if c.Type == "tool_result" && strings.Contains(c.Result, "temporarily withheld") {
				hasWithheld = true
			}
		}
	}
	if hasWithheld {
		m.sawWithheld = true
	}
	if m.failAll || !hasWithheld {
		return llm.Message{Role: llm.RoleAssistant, StopReason: llm.StopError}, errors.New("context_length_exceeded: prompt is too long")
	}
	return llm.Message{
		Role: llm.RoleAssistant, Provider: "anthropic", Model: "claude-test",
		Content:    []llm.Content{{Type: "text", Text: "recovered after stage 2"}},
		StopReason: llm.StopDone,
	}, nil
}

func TestOverflowRecoveryOrderCompactFirstThenWithholdAndUndoOnFail(t *testing.T) {
	setupSession := func(t *testing.T) (*session.Store, *agent.Kernel, string) {
		t.Helper()
		store := openGuardTestStore(t)
		ag := agent.NewKernel(store, nil)
		ctx := context.Background()
		s, err := store.Create(ctx)
		if err != nil {
			t.Fatal(err)
		}
		now := time.Now()
		for i := 0; i < 4; i++ {
			_ = store.Append(ctx, s.ID, llm.Message{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: strings.Repeat("历史问题 ", 220)}}, Timestamp: now.Add(time.Duration(i*2) * time.Second).UnixMilli()})
			_ = store.Append(ctx, s.ID, llm.Message{Role: llm.RoleAssistant, Provider: "anthropic", Model: "claude-test", Content: []llm.Content{{Type: "text", Text: strings.Repeat("历史回答 ", 220)}}, Timestamp: now.Add(time.Duration(i*2+1) * time.Second).UnixMilli(), StopReason: llm.StopDone})
		}
		// 同一模型上一次成功接受后新进来的大工具结果（应在第 1 级压缩时保留，在第 2 级收起）
		_ = store.Append(ctx, s.ID, llm.Message{Role: llm.RoleAssistant, Provider: "anthropic", Model: "claude-test", Content: []llm.Content{{Type: "tool_use", ID: "fresh-huge", Name: "bash"}}, Timestamp: now.Add(10 * time.Second).UnixMilli(), StopReason: llm.StopToolUse})
		_ = store.Append(ctx, s.ID, llm.Message{Role: llm.RoleUser, Content: []llm.Content{{Type: "tool_result", ToolUseID: "fresh-huge", Name: "bash", Result: strings.Repeat("HUGE_NEW_", 600)}}, Timestamp: now.Add(11 * time.Second).UnixMilli()})
		return store, ag, s.ID
	}

	// 1. 验证顺序：先第 1 级强制压缩（保留刚回来的 fresh-huge 且未收起），重发仍超长后再进入第 2 级收起并成功；同时验证压缩费用入账与进度回调。
	store1, ag1, sid1 := setupSession(t)
	m1 := &overflowOrderModel{}
	var progressStages []compaction.ProgressStage
	res, err := NewDefaultHarness(ag1).RunTurn(context.Background(), m1, agent.TurnRequest{
		SessionID: sid1, Continue: true, ProviderID: "anthropic", ModelID: "claude-test",
		WindowTokens: 32_000, Pricing: &llm.ModelPricing{Input: 3, Output: 15},
		Scope: workspace.Scope{CWD: t.TempDir()},
	}, agent.TurnCallbacks{
		OnCompactionProgress: func(ev compaction.ProgressEvent) {
			progressStages = append(progressStages, ev.Stage)
		},
	})
	if err != nil || res.Reply.Text() != "recovered after stage 2" {
		t.Fatalf("两级超长恢复应成功，got reply=%q err=%v", res.Reply.Text(), err)
	}
	if !m1.sawCompaction || len(m1.seenHistories) != 3 {
		t.Fatalf("期望主模型共调用 3 次（初试 -> 第1级压缩后重试 -> 第2级收起后成功），got=%d sawCompact=%v", len(m1.seenHistories), m1.sawCompaction)
	}
	// 检查第 2 次主模型调用（第 1 级压缩后）：fresh-huge 必须完整保留且尚未被 withheld。
	foundFreshFull := false
	for _, msg := range m1.seenHistories[1] {
		for _, c := range msg.Content {
			if c.ToolUseID == "fresh-huge" && strings.Contains(c.Result, "HUGE_NEW_") {
				foundFreshFull = true
			}
		}
	}
	if !foundFreshFull {
		t.Fatal("第 1 级强制压缩重发时必须保留最新刚回来的大工具结果")
	}
	// 检查压缩进度回调（running -> done）与压缩请求费用已写入会话账本。
	if len(progressStages) < 2 || progressStages[0] != compaction.ProgressRunning || progressStages[len(progressStages)-1] != compaction.ProgressDone {
		t.Fatalf("压缩进度回调应包含 running 与 done，got=%v", progressStages)
	}
	spends, err := store1.ListSpend(context.Background(), sid1)
	if err != nil {
		t.Fatal(err)
	}
	var totalIn, totalOut int
	for _, sp := range spends {
		totalIn += sp.Input
		totalOut += sp.Output
	}
	if totalIn < 500 || totalOut < 120 {
		t.Fatalf("压缩模型调用 Usage 应记入会话账本，got spends=%+v", spends)
	}

	// 2. 验证第 2 级收起后重试仍失败时，必须撤销该次临时收起。
	store2, ag2, sid2 := setupSession(t)
	m2 := &overflowOrderModel{failAll: true}
	if _, err := NewDefaultHarness(ag2).RunTurn(context.Background(), m2, agent.TurnRequest{
		SessionID: sid2, Continue: true, ProviderID: "anthropic", ModelID: "claude-test",
		WindowTokens: 32_000, Scope: workspace.Scope{CWD: t.TempDir()},
	}, agent.TurnCallbacks{}); err == nil {
		t.Fatal("全失败场景应返回错误")
	}
	if !m2.sawWithheld {
		t.Fatal("全失败场景应尝试过第 2 级临时收起")
	}
	recAfter, _ := store2.Context(context.Background(), sid2)
	if len(recAfter.Withheld) != 0 {
		t.Fatalf("第 2 级临时收起后重发仍失败必须撤销 Withheld，got=%v", recAfter.Withheld)
	}
}

func TestAutoCompactionUsesPricingTierThresholdOnLargeWindow(t *testing.T) {
	store := openGuardTestStore(t)
	ag := agent.NewKernel(store, nil)
	ctx := context.Background()
	s, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	for i := 0; i < 6; i++ {
		_ = store.Append(ctx, s.ID, llm.Message{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: strings.Repeat("历史问题详细背景 ", 800)}}, Timestamp: now.Add(time.Duration(i*2) * time.Second).UnixMilli()})
		_ = store.Append(ctx, s.ID, llm.Message{
			Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: strings.Repeat("历史答复详细说明 ", 800)}},
			Timestamp: now.Add(time.Duration(i*2+1) * time.Second).UnixMilli(),
			Usage:     &llm.Usage{Input: 170_000, Output: 5_000, Total: 175_000}, // > 200k 分档触发线(165,254)，远低于 1M 触发线(885,254)
		})
	}
	mdl := &scriptedRichModel{steps: []llm.Message{
		{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "## Goal\nTier compacted"}}, Usage: &llm.Usage{Input: 300, Output: 80, Total: 380}, StopReason: llm.StopDone},
		{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "final ok"}}, StopReason: llm.StopDone},
	}}
	compacted := false
	_, err = NewDefaultHarness(ag).RunTurn(ctx, mdl, agent.TurnRequest{
		SessionID:    s.ID,
		Text:         "继续",
		WindowTokens: 1_000_000,
		Pricing: &llm.ModelPricing{
			Input:  3,
			Output: 15,
			Tiers:  []llm.PricingTier{{AboveTokens: 200_000, Input: 6, Output: 22.5}},
		},
		Scope: workspace.Scope{CWD: t.TempDir()},
	}, agent.TurnCallbacks{
		OnCompaction: func(r session.CompactionRun) {
			if r.Status == "done" {
				compacted = true
			}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !compacted {
		t.Fatal("1M 窗口但带 200k 分档价的模型在 175k 用量时应按分档线提前触发自动压缩")
	}
}
