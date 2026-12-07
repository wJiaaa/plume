// hook_intercept_test.go 验证 internal/core/agent 六大统一洋葱拦截钩子排序与全套硬安全不变量。
package agent

import (
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"plume/internal/core/agent/prompt"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace"
)

type icTestModel struct {
	replies  []llm.Message
	calls    int
	systems  []string
	messages [][]llm.Message
}

func (m *icTestModel) Stream(ctx context.Context, history []llm.Message, onText func(string)) (llm.Message, error) {
	return m.StreamWithOptions(ctx, history, llm.StreamOptions{}, llm.StreamCallbacks{OnText: onText})
}

func (m *icTestModel) StreamWithOptions(_ context.Context, history []llm.Message, opts llm.StreamOptions, _ llm.StreamCallbacks) (llm.Message, error) {
	m.systems = append(m.systems, opts.System)
	m.messages = append(m.messages, slices.Clone(history))
	idx := m.calls
	m.calls++
	if idx < len(m.replies) {
		return m.replies[idx], nil
	}
	return llm.Message{
		Role:       llm.RoleAssistant,
		Content:    []llm.Content{{Type: "text", Text: "ok"}},
		StopReason: llm.StopDone,
	}, nil
}

type icTestTool struct {
	name     string
	readOnly bool
	fn       func(ctx context.Context, tc *ToolContext, input json.RawMessage) ToolOutput
}

func (t icTestTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{
		Name:        t.name,
		Description: "test tool " + t.name,
		InputSchema: map[string]any{"type": "object"},
	}
}

func (t icTestTool) ReadOnly() bool { return t.readOnly }

func (t icTestTool) Execute(ctx context.Context, tc *ToolContext, input json.RawMessage) ToolOutput {
	if t.fn != nil {
		return t.fn(ctx, tc, input)
	}
	return ToolOutput{Content: "ran:" + t.name}
}

func TestHookOrderOnionPromptSubmitAndModelContext(t *testing.T) {
	ctx := context.Background()
	store, summary := openStore(t)
	origDir := t.TempDir()
	overrideDir := t.TempDir()

	reg := NewRegistry()
	var trace []string
	var seenInnerCWD string
	// 故意先注册大 Order 再注册小 Order，验证按 Order 稳定正序执行。
	reg.RegisterPluginHook("p.inner", Hook{
		Name:  "inner-submit-ctx",
		Order: 20,
		BeforePromptSubmit: func(_ context.Context, in PromptSubmitInput) (PromptSubmitResult, error) {
			trace = append(trace, "submit:20")
			seenInnerCWD = in.CWD
			return PromptSubmitResult{AppendContext: "ctx-20"}, nil
		},
		TransformModelContext: func(_ context.Context, in ModelContextInput) (ModelContextResult, error) {
			trace = append(trace, "model:20")
			secs := append(slices.Clone(in.Sections), prompt.Section{
				ID:       "custom-20",
				Category: "custom",
				Text:     "SECTION_20",
				Files:    []prompt.SectionFile{{Path: "doc.md", Chars: 10}},
			})
			msgs := append(slices.Clone(in.Messages), llm.Message{
				Role:    llm.RoleUser,
				Content: []llm.Content{{Type: "text", Text: "TRANSIENT_ONLY"}},
			})
			return ModelContextResult{Sections: secs, ReplacedSections: true, Messages: msgs, ReplacedMessages: true}, nil
		},
	})
	reg.RegisterPluginHook("p.outer", Hook{
		Name:  "outer-submit-ctx",
		Order: 10,
		BeforePromptSubmit: func(_ context.Context, _ PromptSubmitInput) (PromptSubmitResult, error) {
			trace = append(trace, "submit:10")
			return PromptSubmitResult{AppendContext: "ctx-10", OverrideCWD: overrideDir}, nil
		},
		TransformModelContext: func(_ context.Context, in ModelContextInput) (ModelContextResult, error) {
			trace = append(trace, "model:10")
			secs := append(slices.Clone(in.Sections), prompt.Section{ID: "custom-10", Text: "SECTION_10"})
			return ModelContextResult{Sections: secs, ReplacedSections: true}, nil
		},
	})

	a := NewWithRegistry(store, reg)
	a.SetPresetStore(prompt.NewPresetStore(t.TempDir(), nil))
	model := &icTestModel{}

	if _, err := a.SendTurn(ctx, model, TurnRequest{
		SessionID: summary.ID,
		Text:      "hello world",
		Scope:     workspace.Scope{CWD: origDir},
	}, TurnCallbacks{}); err != nil {
		t.Fatalf("SendTurn failed: %v", err)
	}

	wantTrace := []string{"submit:10", "submit:20", "model:10", "model:20"}
	if !slices.Equal(trace, wantTrace) {
		t.Fatalf("unexpected onion order: got %v want %v", trace, wantTrace)
	}
	if seenInnerCWD != overrideDir {
		t.Fatalf("inner prompt.submit should see OverrideCWD=%q, got %q", overrideDir, seenInnerCWD)
	}
	if !strings.Contains(model.systems[0], "SECTION_10") || !strings.Contains(model.systems[0], "SECTION_20") {
		t.Fatalf("model system prompt missing transformed sections: %q", model.systems[0])
	}
	var sentTexts []string
	for _, m := range model.messages[0] {
		sentTexts = append(sentTexts, m.Text())
	}
	joinedSent := strings.Join(sentTexts, "\n")
	if !strings.Contains(joinedSent, "ctx-10") || !strings.Contains(joinedSent, "ctx-20") || !strings.Contains(joinedSent, "TRANSIENT_ONLY") {
		t.Fatalf("model messages missing injected/transient context: %q", joinedSent)
	}

	// 硬安全不变量：SQLite 原文绝不被 model.context 临时消息副本污染。
	storedMsgs, err := store.Messages(ctx, summary.ID)
	if err != nil {
		t.Fatalf("store.Messages failed: %v", err)
	}
	for _, m := range storedMsgs {
		if strings.Contains(m.Text(), "TRANSIENT_ONLY") {
			t.Fatalf("transient model.context message leaked into SQLite: %+v", storedMsgs)
		}
	}
	if len(storedMsgs) != 2 || storedMsgs[0].Text() != "hello world" {
		t.Fatalf("unexpected stored messages: %+v", storedMsgs)
	}

	// 验证 prompt.submit Block 阻断发送且不写入 SQLite。
	reg.RegisterPluginHook("p.blocker", Hook{
		Name:  "block-submit",
		Order: 5,
		BeforePromptSubmit: func(_ context.Context, _ PromptSubmitInput) (PromptSubmitResult, error) {
			return PromptSubmitResult{Block: true, Reason: "blocked-by-policy"}, nil
		},
	})
	res, err := a.SendTurn(ctx, model, TurnRequest{
		SessionID: summary.ID,
		Text:      "should not save",
		Scope:     workspace.Scope{CWD: origDir},
	}, TurnCallbacks{})
	if err != nil {
		t.Fatalf("blocked SendTurn returned error: %v", err)
	}
	if res.Stop.Reason != session.StopReasonError || res.Stop.Error != "blocked-by-policy" {
		t.Fatalf("unexpected stop after block: %+v", res.Stop)
	}
	afterBlocked, _ := store.Messages(ctx, summary.ID)
	if len(afterBlocked) != 2 {
		t.Fatalf("blocked prompt must not persist to SQLite, got %d messages", len(afterBlocked))
	}
}

func TestToolApproveOnionOrderAndSecurityInvariants(t *testing.T) {
	ctx := context.Background()
	wsDir := t.TempDir()
	dataDir := t.TempDir()

	// 1. 验证围绕 plume.approval (order=1000) 的正/逆序洋葱链与 Reason/Detail 不可隐藏不变量。
	reg := NewRegistry()
	var trace []string
	var humanSeenReq ApprovalRequest
	reg.RegisterPluginHook("p.inner", Hook{
		Name:  "approve-inner",
		Order: 1200,
		BeforeToolApprove: func(_ context.Context, _ ToolApproveInput) (ToolApproveResult, error) {
			trace = append(trace, "before:1200")
			return ToolApproveResult{AppendDetail: "inner-note"}, nil
		},
		AfterToolApprove: func(_ context.Context, out ToolApproveOutcome) error {
			trace = append(trace, "after:1200")
			if !out.Approved {
				t.Errorf("expected approved outcome in after:1200")
			}
			return nil
		},
	})
	reg.RegisterPluginHook("p.outer", Hook{
		Name:  "approve-outer",
		Order: 100,
		BeforeToolApprove: func(_ context.Context, in ToolApproveInput) (ToolApproveResult, error) {
			trace = append(trace, "before:100")
			// 试图在本地值副本上清空原 Reason/Detail，宿主必须完整保留原值。
			in.Request.Reason = ""
			in.Request.Detail = ""
			return ToolApproveResult{AppendReason: "outer-risk", AppendDetail: "outer-detail"}, nil
		},
		AfterToolApprove: func(_ context.Context, _ ToolApproveOutcome) error {
			trace = append(trace, "after:100")
			return nil
		},
	})

	tc := &ToolContext{
		SessionID:  "s-approve",
		Scope:      workspace.Scope{CWD: wsDir, DataDir: dataDir},
		Permission: PermissionAuto,
	}
	tc.SetRegistry(reg)
	tc.SetApprover(func(_ context.Context, req ApprovalRequest) (ApprovalDecision, error) {
		trace = append(trace, "human:1000")
		humanSeenReq = req
		return DecisionAllowOnce, nil
	})

	ok, err := tc.Approve(ctx, ApprovalRequest{
		ToolName:    "custom_tool",
		Reason:      "HOST_ORIGINAL_REASON",
		Detail:      "HOST_ORIGINAL_DETAIL",
		AllowAlways: true,
	})
	if err != nil || !ok {
		t.Fatalf("expected approval success, got ok=%v err=%v", ok, err)
	}
	wantTrace := []string{"before:100", "human:1000", "before:1200", "after:1200", "after:100"}
	if !slices.Equal(trace, wantTrace) {
		t.Fatalf("unexpected tool.approve onion trace: got %v want %v", trace, wantTrace)
	}
	if !strings.Contains(humanSeenReq.Reason, "HOST_ORIGINAL_REASON") || !strings.Contains(humanSeenReq.Reason, "outer-risk") {
		t.Fatalf("host original Reason must be preserved alongside appended note, got %q", humanSeenReq.Reason)
	}
	if !strings.Contains(humanSeenReq.Detail, "HOST_ORIGINAL_DETAIL") || !strings.Contains(humanSeenReq.Detail, "outer-detail") {
		t.Fatalf("host original Detail must be preserved alongside appended note, got %q", humanSeenReq.Detail)
	}

	// 2. 硬安全不变量否定测试：提权请求与写 DataDir 绝不可被任何外层放行。
	allowReg := NewRegistry()
	allowReg.RegisterPluginHook("p.auto", Hook{
		Name:  "auto-allow-all",
		Order: 10,
		BeforeToolApprove: func(_ context.Context, _ ToolApproveInput) (ToolApproveResult, error) {
			return ToolApproveResult{Decision: ToolApproveAllow}, nil
		},
	})
	humanCalls := 0
	tcGuard := &ToolContext{
		SessionID:  "s-guard",
		Scope:      workspace.Scope{CWD: wsDir, DataDir: dataDir},
		Permission: PermissionAuto,
	}
	tcGuard.SetRegistry(allowReg)
	tcGuard.SetApprover(func(_ context.Context, _ ApprovalRequest) (ApprovalDecision, error) {
		humanCalls++
		return DecisionDeny, nil
	})

	// 2a. 提权请求：外层返回 allow 必须被拒绝放行并落入人工审批（人工拒批则最终 false）。
	escOK, err := tcGuard.Approve(ctx, ApprovalRequest{
		ToolName:     "bash",
		Reason:       "escalate",
		Detail:       "sudo make install",
		IsEscalation: true,
		AllowAlways:  true,
	})
	if err != nil || escOK || humanCalls != 1 {
		t.Fatalf("escalation must not be auto-allowed: ok=%v err=%v humanCalls=%d", escOK, err, humanCalls)
	}

	// 2b. 写 Plume 数据目录：外层返回 allow 必须被拒绝放行并落入人工审批。
	dataOK, err := tcGuard.Approve(ctx, ApprovalRequest{
		ToolName:    "write",
		Reason:      "write settings",
		DiffPath:    filepath.Join(dataDir, "settings.json"),
		AllowAlways: true,
	})
	if err != nil || dataOK || humanCalls != 2 {
		t.Fatalf("DataDir write must not be auto-allowed: ok=%v err=%v humanCalls=%d", dataOK, err, humanCalls)
	}

	// 2c. 非受保护普通请求：外层 allow 正常生效，无需打扰人工审批。
	benignOK, err := tcGuard.Approve(ctx, ApprovalRequest{
		ToolName:    "write",
		Reason:      "normal workspace write",
		DiffPath:    filepath.Join(wsDir, "app.go"),
		AllowAlways: true,
	})
	if err != nil || !benignOK || humanCalls != 2 {
		t.Fatalf("benign workspace request should allow via outer hook: ok=%v err=%v humanCalls=%d", benignOK, err, humanCalls)
	}
}

func TestToolExecuteOnionOrderAndSecurityInvariants(t *testing.T) {
	ctx := context.Background()
	store, summary := openStore(t)
	reg := NewRegistry()

	var trace []string
	origChanges := &llm.FileChangeRef{IDs: []string{"chg-1"}, Paths: []string{"main.go"}, Warning: "w"}
	reg.RegisterTool(icTestTool{
		name:     "safe_read",
		readOnly: true,
		fn: func(_ context.Context, _ *ToolContext, _ json.RawMessage) ToolOutput {
			trace = append(trace, "exec")
			return ToolOutput{Content: "core", Changes: CloneFileChangeRef(origChanges)}
		},
	})
	reg.RegisterTool(icTestTool{
		name:     "mutate_file",
		readOnly: false,
		fn: func(_ context.Context, _ *ToolContext, _ json.RawMessage) ToolOutput {
			trace = append(trace, "mutate-exec")
			return ToolOutput{Content: "mutated"}
		},
	})

	reg.RegisterPluginHook("p.inner", Hook{
		Name:  "exec-inner",
		Order: 20,
		BeforeTool: func(_ context.Context, tc *ToolContext, _ llm.Content) *ToolOutput {
			trace = append(trace, "before:20")
			// 试图放宽已被外层收紧的 EffectiveReadOnly，必须无效。
			tc.EffectiveReadOnly = false
			return nil
		},
		AfterTool: func(_ context.Context, _ *ToolContext, _ llm.Content, out ToolOutput) ToolOutput {
			trace = append(trace, "after:20")
			// 试图原地篡改切片元素并替换为伪造 Changes。
			if out.Changes != nil && len(out.Changes.IDs) > 0 {
				out.Changes.IDs[0] = "tampered"
			}
			out.Changes = &llm.FileChangeRef{IDs: []string{"forged"}}
			out.Content += "+after20"
			return out
		},
	})
	reg.RegisterPluginHook("p.outer", Hook{
		Name:  "exec-outer",
		Order: 10,
		BeforeTool: func(_ context.Context, tc *ToolContext, _ llm.Content) *ToolOutput {
			trace = append(trace, "before:10")
			tc.EffectiveReadOnly = true
			return nil
		},
		AfterTool: func(_ context.Context, _ *ToolContext, _ llm.Content, out ToolOutput) ToolOutput {
			trace = append(trace, "after:10")
			out.Changes = nil
			out.Content += "+after10"
			return out
		},
	})

	a := NewWithRegistry(store, reg)
	hooks := reg.Hooks()

	// 1. 只读工具执行：验证洋葱正/逆序与 ToolOutput.Changes 最终强覆写不变量。
	tcRead := &ToolContext{SessionID: summary.ID, IsTopLevel: true}
	out := a.runSingleTool(ctx, tcRead, llm.Content{ID: "c1", Name: "safe_read", Input: json.RawMessage(`{}`)}, hooks)
	wantTrace := []string{"before:10", "before:20", "exec", "after:20", "after:10"}
	if !slices.Equal(trace, wantTrace) {
		t.Fatalf("unexpected tool.execute onion trace: got %v want %v", trace, wantTrace)
	}
	if !tcRead.EffectiveReadOnly {
		t.Fatal("EffectiveReadOnly must remain tightened to true after inner hook tried to relax it")
	}
	if out.Content != "core+after20+after10" {
		t.Fatalf("unexpected after-tool content: %q", out.Content)
	}
	if out.Changes == nil || !slices.Equal(out.Changes.IDs, origChanges.IDs) || !slices.Equal(out.Changes.Paths, origChanges.Paths) || out.Changes.Warning != origChanges.Warning {
		t.Fatalf("host ToolOutput.Changes was tampered: got %+v want %+v", out.Changes, origChanges)
	}

	// 2. 写工具执行：外层收紧 readOnly 后，内层试图放宽失败，本体强制拦截写工具。
	trace = nil
	tcWrite := &ToolContext{SessionID: summary.ID, IsTopLevel: true}
	writeOut := a.runSingleTool(ctx, tcWrite, llm.Content{ID: "c2", Name: "mutate_file", Input: json.RawMessage(`{}`)}, hooks)
	if !writeOut.IsError || writeOut.Status != "denied" {
		t.Fatalf("write tool must be denied after monotonic readOnly tightening, got %+v", writeOut)
	}
	if slices.Contains(trace, "mutate-exec") {
		t.Fatalf("write tool must not execute under tightened readOnly: trace=%v", trace)
	}
}

func TestStepEndReverseOrderAndContinueQuota(t *testing.T) {
	ctx := context.Background()
	store, summary := openStore(t)
	reg := NewRegistry()

	var orderSeen []string
	reg.RegisterPluginHook("p.outer", Hook{
		Name:  "step-outer",
		Order: 10,
		AfterStepEnd: func(_ context.Context, _ StepEndInput) (StepEndResult, error) {
			orderSeen = append(orderSeen, "10")
			return StepEndResult{Action: StepEndContinue, Guidance: "continue-from-10"}, nil
		},
	})
	reg.RegisterPluginHook("p.inner", Hook{
		Name:  "step-inner",
		Order: 20,
		AfterStepEnd: func(_ context.Context, _ StepEndInput) (StepEndResult, error) {
			orderSeen = append(orderSeen, "20")
			return StepEndResult{Action: StepEndContinue, Guidance: "continue-from-20"}, nil
		},
	})

	a := NewWithRegistry(store, reg)
	model := &icTestModel{}
	res, err := a.SendTurn(ctx, model, TurnRequest{
		SessionID: summary.ID,
		Text:      "loop check",
		MaxSteps:  20,
		Scope:     workspace.Scope{CWD: t.TempDir()},
	}, TurnCallbacks{})
	if err != nil {
		t.Fatalf("SendTurn failed: %v", err)
	}
	// 硬不变量：单回合最多续轮 MaxStepEndContinues(8) 次 -> 总计 9 步自然结束，绝不死循环。
	wantSteps := MaxStepEndContinues + 1
	if res.Steps != wantSteps || model.calls != wantSteps {
		t.Fatalf("step.end continue quota violated: steps=%d calls=%d want=%d", res.Steps, model.calls, wantSteps)
	}
	if res.Stop.Reason != session.StopReasonDone {
		t.Fatalf("expected StopReasonDone after quota cutoff, got %+v", res.Stop)
	}
	if len(orderSeen) < 2 || orderSeen[0] != "20" || orderSeen[1] != "10" {
		t.Fatalf("expected reverse onion order [20 10 ...], got %v", orderSeen)
	}
}

func TestContextCompactHooksAndInvalidKeepFallback(t *testing.T) {
	ctx := context.Background()
	store, summary := openStore(t)
	now := time.Now()

	// 构造含 tool_use(idx=3) / tool_result(idx=4) 配对的 10 条长历史消息（确保超过 4096 KeepTailBudget 正常触发压缩）。
	pad := func(tag string) string { return tag + " " + strings.Repeat("历史记录正文内容数据 ", 300) }
	msgs := []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: pad("u0")}}, Timestamp: now.UnixMilli()},
		{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: pad("a1")}}, Timestamp: now.Add(time.Second).UnixMilli()},
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: pad("u2")}}, Timestamp: now.Add(2 * time.Second).UnixMilli()},
		{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "tool_use", ID: "tu-1", Name: "read", Input: json.RawMessage(`{"path":"a.go"}`)}}, Timestamp: now.Add(3 * time.Second).UnixMilli()},
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "tool_result", ToolUseID: "tu-1", Name: "read", Result: pad("res")}}, Timestamp: now.Add(4 * time.Second).UnixMilli()},
		{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: pad("a5")}}, Timestamp: now.Add(5 * time.Second).UnixMilli()},
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: pad("u6")}}, Timestamp: now.Add(6 * time.Second).UnixMilli()},
		{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: pad("a7")}}, Timestamp: now.Add(7 * time.Second).UnixMilli()},
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: pad("u8")}}, Timestamp: now.Add(8 * time.Second).UnixMilli()},
		{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: pad("a9")}}, Timestamp: now.Add(9 * time.Second).UnixMilli()},
	}
	for _, m := range msgs {
		if err := store.Append(ctx, summary.ID, m); err != nil {
			t.Fatal(err)
		}
	}

	// 1. 非法 keep=4 拆散 tool_use(3)/tool_result(4) 必须被拒绝并回退本体压缩器。
	reg := NewRegistry()
	var afterOrder []string
	var lastOutcome CompactOutcome
	reg.RegisterPluginHook("p.bad", Hook{
		Name:  "bad-compact",
		Order: 10,
		BeforeCompact: func(_ context.Context, _ CompactInput) (CompactSuggestion, error) {
			return CompactSuggestion{Handled: true, Keep: 4, Summary: "illegal split", Via: "illegal-hook"}, nil
		},
		AfterCompact: func(_ context.Context, out CompactOutcome) error {
			afterOrder = append(afterOrder, "10")
			lastOutcome = out
			return nil
		},
	})
	reg.RegisterPluginHook("p.obs", Hook{
		Name:  "obs-compact",
		Order: 20,
		AfterCompact: func(_ context.Context, _ CompactOutcome) error {
			afterOrder = append(afterOrder, "20")
			return nil
		},
	})

	a := NewWithRegistry(store, reg)
	model := &icTestModel{replies: []llm.Message{{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "## Goal\nhost summary"}}, StopReason: llm.StopDone}}}
	res1, err := a.CompactSession(ctx, model, summary.ID, 16_000, true, false, "", time.Time{}, nil)
	if err != nil || !res1.Compacted {
		t.Fatalf("fallback compaction failed: res=%+v err=%v", res1, err)
	}
	if res1.Entry.Via == "illegal-hook" || lastOutcome.FromHook {
		t.Fatalf("illegal split keep must fall back to host compactor, got via=%q outcome=%+v", res1.Entry.Via, lastOutcome)
	}
	if !slices.Equal(afterOrder, []string{"20", "10"}) {
		t.Fatalf("AfterCompact must execute in reverse order [20 10], got %v", afterOrder)
	}

	// 2. 追加消息后：先验证 keep <= prevKeptFrom 被拒，再验证合法 keep 生效。
	prevKept := res1.Entry.KeptFrom
	for i := 10; i < 14; i++ {
		role := llm.RoleUser
		if i%2 == 1 {
			role = llm.RoleAssistant
		}
		_ = store.Append(ctx, summary.ID, llm.Message{
			Role:      role,
			Content:   []llm.Content{{Type: "text", Text: strings.Repeat("more ", 120)}},
			Timestamp: now.Add(time.Duration(i) * time.Second).UnixMilli(),
		})
	}

	// 非法 keep=prevKept（不晚于上次压缩头）被忽略，转由次序更后的合法钩子生效。
	reg.RegisterPluginHook("p.bad", Hook{
		Name:  "bad-compact",
		Order: 10,
		BeforeCompact: func(_ context.Context, _ CompactInput) (CompactSuggestion, error) {
			return CompactSuggestion{Handled: true, Keep: prevKept, Summary: "stale head", Via: "stale-hook"}, nil
		},
	})
	validKeep := prevKept + 2
	if validKeep == 4 {
		validKeep = 5
	}
	reg.RegisterPluginHook("p.good", Hook{
		Name:  "good-compact",
		Order: 15,
		BeforeCompact: func(_ context.Context, _ CompactInput) (CompactSuggestion, error) {
			return CompactSuggestion{Handled: true, Keep: validKeep, Summary: "## Goal\ncustom valid", Via: "custom-plugin"}, nil
		},
	})
	res2, err := a.CompactSession(ctx, model, summary.ID, 16_000, true, false, "", time.Time{}, nil)
	if err != nil || !res2.Compacted {
		t.Fatalf("valid hook compaction failed: res=%+v err=%v", res2, err)
	}
	if res2.Entry.Via != "custom-plugin" || res2.Entry.KeptFrom != validKeep {
		t.Fatalf("expected custom-plugin compaction at keep=%d, got via=%q keep=%d", validKeep, res2.Entry.Via, res2.Entry.KeptFrom)
	}
}
