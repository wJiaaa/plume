// hook_intercept_test.go 验证 DefaultHarness 驱动下的 prompt.submit、model.context、step.end 与 context.compact 洋葱钩子与安全不变量。
package harness

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"plume/internal/core/agent"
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

func TestHookOrderOnionPromptSubmitAndModelContext(t *testing.T) {
	ctx := context.Background()
	store, summary := openStore(t)
	origDir := t.TempDir()
	overrideDir := t.TempDir()

	reg := agent.NewRegistry()
	var trace []string
	var seenInnerCWD string
	reg.RegisterPluginHook("p.inner", agent.Hook{
		Name:  "inner-submit-ctx",
		Order: 20,
		BeforePromptSubmit: func(_ context.Context, in agent.PromptSubmitInput) (agent.PromptSubmitResult, error) {
			trace = append(trace, "submit:20")
			seenInnerCWD = in.CWD
			return agent.PromptSubmitResult{AppendContext: "ctx-20"}, nil
		},
		TransformModelContext: func(_ context.Context, in agent.ModelContextInput) (agent.ModelContextResult, error) {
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
			return agent.ModelContextResult{Sections: secs, ReplacedSections: true, Messages: msgs, ReplacedMessages: true}, nil
		},
	})
	reg.RegisterPluginHook("p.outer", agent.Hook{
		Name:  "outer-submit-ctx",
		Order: 10,
		BeforePromptSubmit: func(_ context.Context, _ agent.PromptSubmitInput) (agent.PromptSubmitResult, error) {
			trace = append(trace, "submit:10")
			return agent.PromptSubmitResult{AppendContext: "ctx-10", OverrideCWD: overrideDir}, nil
		},
		TransformModelContext: func(_ context.Context, in agent.ModelContextInput) (agent.ModelContextResult, error) {
			trace = append(trace, "model:10")
			secs := append(slices.Clone(in.Sections), prompt.Section{ID: "custom-10", Text: "SECTION_10"})
			return agent.ModelContextResult{Sections: secs, ReplacedSections: true}, nil
		},
	})

	k := agent.NewKernel(store, reg)
	k.SetPresetStore(prompt.NewPresetStore(t.TempDir(), nil))
	h := NewDefaultHarness(k)
	model := &icTestModel{}

	if _, err := h.RunTurn(ctx, model, agent.TurnRequest{
		SessionID: summary.ID,
		Text:      "hello world",
		Scope:     workspace.Scope{CWD: origDir},
	}, agent.TurnCallbacks{}); err != nil {
		t.Fatalf("RunTurn failed: %v", err)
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

	reg.RegisterPluginHook("p.blocker", agent.Hook{
		Name:  "block-submit",
		Order: 5,
		BeforePromptSubmit: func(_ context.Context, _ agent.PromptSubmitInput) (agent.PromptSubmitResult, error) {
			return agent.PromptSubmitResult{Block: true, Reason: "blocked-by-policy"}, nil
		},
	})
	res, err := h.RunTurn(ctx, model, agent.TurnRequest{
		SessionID: summary.ID,
		Text:      "should not save",
		Scope:     workspace.Scope{CWD: origDir},
	}, agent.TurnCallbacks{})
	if err != nil {
		t.Fatalf("blocked RunTurn returned error: %v", err)
	}
	if res.Stop.Reason != session.StopReasonError || res.Stop.Error != "blocked-by-policy" {
		t.Fatalf("unexpected stop after block: %+v", res.Stop)
	}
	afterBlocked, _ := store.Messages(ctx, summary.ID)
	if len(afterBlocked) != 2 {
		t.Fatalf("blocked prompt must not persist to SQLite, got %d messages", len(afterBlocked))
	}
}

func TestStepEndReverseOrderAndContinueQuota(t *testing.T) {
	ctx := context.Background()
	store, summary := openStore(t)
	reg := agent.NewRegistry()

	var orderSeen []string
	reg.RegisterPluginHook("p.outer", agent.Hook{
		Name:  "step-outer",
		Order: 10,
		AfterStepEnd: func(_ context.Context, _ agent.StepEndInput) (agent.StepEndResult, error) {
			orderSeen = append(orderSeen, "10")
			return agent.StepEndResult{Action: agent.StepEndContinue, Guidance: "continue-from-10"}, nil
		},
	})
	reg.RegisterPluginHook("p.inner", agent.Hook{
		Name:  "step-inner",
		Order: 20,
		AfterStepEnd: func(_ context.Context, _ agent.StepEndInput) (agent.StepEndResult, error) {
			orderSeen = append(orderSeen, "20")
			return agent.StepEndResult{Action: agent.StepEndContinue, Guidance: "continue-from-20"}, nil
		},
	})

	h := NewDefaultHarness(agent.NewKernel(store, reg))
	model := &icTestModel{}
	res, err := h.RunTurn(ctx, model, agent.TurnRequest{
		SessionID: summary.ID,
		Text:      "loop check",
		MaxSteps:  20,
		Scope:     workspace.Scope{CWD: t.TempDir()},
	}, agent.TurnCallbacks{})
	if err != nil {
		t.Fatalf("RunTurn failed: %v", err)
	}
	wantSteps := agent.MaxStepEndContinues + 1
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

	reg := agent.NewRegistry()
	var afterOrder []string
	var lastOutcome agent.CompactOutcome
	reg.RegisterPluginHook("p.bad", agent.Hook{
		Name:  "bad-compact",
		Order: 10,
		BeforeCompact: func(_ context.Context, _ agent.CompactInput) (agent.CompactSuggestion, error) {
			return agent.CompactSuggestion{Handled: true, Keep: 4, Summary: "illegal split", Via: "illegal-hook"}, nil
		},
		AfterCompact: func(_ context.Context, out agent.CompactOutcome) error {
			afterOrder = append(afterOrder, "10")
			lastOutcome = out
			return nil
		},
	})
	reg.RegisterPluginHook("p.obs", agent.Hook{
		Name:  "obs-compact",
		Order: 20,
		AfterCompact: func(_ context.Context, _ agent.CompactOutcome) error {
			afterOrder = append(afterOrder, "20")
			return nil
		},
	})

	h := NewDefaultHarness(agent.NewKernel(store, reg))
	model := &icTestModel{replies: []llm.Message{{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "## Goal\nhost summary"}}, StopReason: llm.StopDone}}}
	res1, err := h.Compact(ctx, model, CompactOptions{SessionID: summary.ID, WindowTokens: 16_000, Manual: true})
	if err != nil || !res1.Compacted {
		t.Fatalf("fallback compaction failed: res=%+v err=%v", res1, err)
	}
	if res1.Entry.Via == "illegal-hook" || lastOutcome.FromHook {
		t.Fatalf("illegal split keep must fall back to host compactor, got via=%q outcome=%+v", res1.Entry.Via, lastOutcome)
	}
	if !slices.Equal(afterOrder, []string{"20", "10"}) {
		t.Fatalf("AfterCompact must execute in reverse order [20 10], got %v", afterOrder)
	}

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

	reg.RegisterPluginHook("p.bad", agent.Hook{
		Name:  "bad-compact",
		Order: 10,
		BeforeCompact: func(_ context.Context, _ agent.CompactInput) (agent.CompactSuggestion, error) {
			return agent.CompactSuggestion{Handled: true, Keep: prevKept, Summary: "stale head", Via: "stale-hook"}, nil
		},
	})
	validKeep := prevKept + 2
	if validKeep == 4 {
		validKeep = 5
	}
	reg.RegisterPluginHook("p.good", agent.Hook{
		Name:  "good-compact",
		Order: 15,
		BeforeCompact: func(_ context.Context, _ agent.CompactInput) (agent.CompactSuggestion, error) {
			return agent.CompactSuggestion{Handled: true, Keep: validKeep, Summary: "## Goal\ncustom valid", Via: "custom-plugin"}, nil
		},
	})
	res2, err := h.Compact(ctx, model, CompactOptions{SessionID: summary.ID, WindowTokens: 16_000, Manual: true})
	if err != nil || !res2.Compacted {
		t.Fatalf("valid hook compaction failed: res=%+v err=%v", res2, err)
	}
	if res2.Entry.Via != "custom-plugin" || res2.Entry.KeptFrom != validKeep {
		t.Fatalf("expected custom-plugin compaction at keep=%d, got via=%q keep=%d", validKeep, res2.Entry.Via, res2.Entry.KeptFrom)
	}
}
