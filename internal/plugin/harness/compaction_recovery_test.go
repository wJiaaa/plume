// compaction_recovery_test.go 验证 L1 热缓存分叉拒绝模型工具调用/截断残句并安全降级 L2，避免非摘要过渡语污染历史上下文。
package harness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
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
	reg := agent.NewRegistry()
	reg.RegisterTool(pluginTestTool{name: "read", readOnly: true})
	ag := agent.NewKernel(store, reg)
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
	proj, rec, err := h.projectRequestMessages(ctx, s.ID, raw)
	if err != nil {
		t.Fatalf("projectRequestMessages 意外失败: %v", err)
	}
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
	proj2, _, err := h.projectRequestMessages(ctx, s.ID, raw)
	if err != nil {
		t.Fatalf("二次 projectRequestMessages 意外失败: %v", err)
	}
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
	if strings.Contains(llm.JoinSystemSegments(opts.System), "## Constraints") {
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

type forkPrefixCaptureModel struct {
	segments [][]llm.SystemSegment
	tools    [][]llm.ToolDefinition
	messages [][]llm.Message
}

func (m *forkPrefixCaptureModel) Stream(ctx context.Context, history []llm.Message, onText func(string)) (llm.Message, error) {
	return m.StreamWithOptions(ctx, history, llm.StreamOptions{}, llm.StreamCallbacks{OnText: onText})
}

func (m *forkPrefixCaptureModel) StreamWithOptions(_ context.Context, history []llm.Message, opts llm.StreamOptions, _ llm.StreamCallbacks) (llm.Message, error) {
	m.segments = append(m.segments, slices.Clone(opts.System))
	m.tools = append(m.tools, slices.Clone(opts.Tools))
	m.messages = append(m.messages, slices.Clone(history))
	last := ""
	if len(history) > 0 {
		last = history[len(history)-1].Text()
	}
	replyText := strings.Repeat("Detailed assistant reply content for compaction prefix parity verification. ", 180)
	if strings.Contains(last, "## Goal") || strings.Contains(last, "summarizing") || strings.Contains(last, "Summarize") {
		replyText = "## Goal\nKeep cache warm\n## Constraints\nNone\n## Progress\nDone\n## Decisions\nReuse prefix\n## Next Steps\nContinue\n## Important Context\nVerified"
	}
	return llm.Message{
		Role:       llm.RoleAssistant,
		Content:    []llm.Content{{Type: "text", Text: replyText}},
		Usage:      &llm.Usage{Input: 1000, Output: 120, Total: 1120},
		StopReason: llm.StopDone,
	}, nil
}

func TestCompactionL1ForkReusesMainPrefixAndTools(t *testing.T) {
	ctx := context.Background()
	store := openGuardTestStore(t)
	cwd := t.TempDir()
	if err := os.WriteFile(filepath.Join(cwd, "PLUME.md"), []byte("Always preserve cache prefix parity."), 0o600); err != nil {
		t.Fatal(err)
	}

	reg := agent.NewRegistry()
	reg.RegisterTool(experimentStubTool{name: "read", pluginID: "plume.tools", desc: "Read file", readOnly: true})
	reg.RegisterTool(experimentStubTool{name: agent.ProxyToolSearch, pluginID: "plume.tools", desc: "Search deferred tools", readOnly: true})
	reg.RegisterTool(experimentStubTool{name: agent.ProxyToolCall, pluginID: "plume.tools", desc: "Invoke deferred tool", readOnly: false})
	for i := 0; i < 32; i++ {
		reg.RegisterPluginTool("ext.big", experimentStubTool{
			name:     fmt.Sprintf("ext_heavy_tool_%02d", i),
			pluginID: "ext.big",
			desc:     strings.Repeat("Detailed external plugin tool description for deferred threshold testing. ", 6),
			schema:   map[string]any{"type": "object", "properties": map[string]any{"input": map[string]any{"type": "string"}}},
		})
	}
	reg.RegisterHook(agent.NewNativeUIHook(agent.NewNativeUIDiagnostics(), func() bool { return true }, nil))

	ag := agent.NewKernel(store, reg)
	ag.SetPresetStore(prompt.NewPresetStore(t.TempDir(), nil))
	ag.SetScratchManager(scratch.NewManager(t.TempDir()))
	sum, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.SetCWD(ctx, sum.ID, cwd); err != nil {
		t.Fatal(err)
	}

	h := NewDefaultHarness(ag)
	mdl := &forkPrefixCaptureModel{}
	for i := 0; i < 4; i++ {
		panelCtx := ""
		if i == 0 {
			panelCtx = "<workspace_panel_state>open_file=main.go</workspace_panel_state>"
		}
		if _, err := h.RunTurn(ctx, mdl, agent.TurnRequest{
			SessionID:    sum.ID,
			Text:         fmt.Sprintf("Turn %d: %s", i, strings.Repeat("working context ", 60)),
			PanelContext: panelCtx,
			WindowTokens: 32_000,
			Scope:        workspace.Scope{CWD: cwd},
		}, agent.TurnCallbacks{}); err != nil {
			t.Fatalf("turn %d failed: %v", i, err)
		}
	}

	mainIdx := len(mdl.segments) - 1
	mainSystem := mdl.segments[mainIdx]
	mainTools := mdl.tools[mainIdx]
	if len(mainTools) >= 10 {
		t.Fatalf("expected deferred pool to fold 32 heavy tools, got %d direct tools", len(mainTools))
	}

	res, err := h.Compact(ctx, mdl, CompactOptions{
		SessionID:    sum.ID,
		WindowTokens: 16_000,
		Manual:       true,
		LastReqAt:    time.Now().Add(-20 * time.Second),
	})
	if err != nil || !res.Compacted || res.Entry.Via != "fork" {
		t.Fatalf("expected hot-cache L1 fork compaction, got via=%q compacted=%v err=%v", res.Entry.Via, res.Compacted, err)
	}

	forkIdx := len(mdl.segments) - 1
	if !slices.Equal(mdl.segments[forkIdx], mainSystem) {
		t.Fatalf("L1 fork SystemSegments drifted from main turn:\nmain=%+v\nfork=%+v", mainSystem, mdl.segments[forkIdx])
	}
	forkToolNames := make([]string, len(mdl.tools[forkIdx]))
	mainToolNames := make([]string, len(mainTools))
	for i, td := range mdl.tools[forkIdx] {
		forkToolNames[i] = td.Name
	}
	for i, td := range mainTools {
		mainToolNames[i] = td.Name
	}
	if !slices.Equal(forkToolNames, mainToolNames) {
		t.Fatalf("L1 fork DirectTools drifted from main turn: main=%v fork=%v", mainToolNames, forkToolNames)
	}
	foundPanel, foundEnv := false, false
	for _, msg := range mdl.messages[forkIdx] {
		if strings.Contains(msg.Text(), "<workspace_panel_state>open_file=main.go</workspace_panel_state>") {
			foundPanel = true
		}
		if msg.Synthetic && strings.Contains(msg.Text(), "<env>") {
			foundEnv = true
		}
	}
	if !foundPanel || !foundEnv {
		t.Fatalf("L1 fork history must preserve accepted PanelContext and <env> date: panel=%v env=%v", foundPanel, foundEnv)
	}

	// 隐私撤销后必须立即失效缓存的已受理前缀快照，防止旧前缀被后续压缩误复用。
	if err := ag.RevokeSessionPrivacy(ctx, sum.ID, nil, "revoked"); err != nil {
		t.Fatalf("RevokeSessionPrivacy failed: %v", err)
	}
	if _, ok := ag.AcceptedPrefix(sum.ID); ok {
		t.Fatal("RevokeSessionPrivacy must invalidate cached AcceptedPrefixSnapshot")
	}
}
