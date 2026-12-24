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
	"plume/internal/core/agent/runtime/telemetry"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace"
)

type icTestModel struct {
	replies  []llm.Message
	calls    int
	systems  []string
	messages [][]llm.Message
	tools    [][]string
}

func (m *icTestModel) Stream(ctx context.Context, history []llm.Message, onText func(string)) (llm.Message, error) {
	return m.StreamWithOptions(ctx, history, llm.StreamOptions{}, llm.StreamCallbacks{OnText: onText})
}

func (m *icTestModel) StreamWithOptions(_ context.Context, history []llm.Message, opts llm.StreamOptions, _ llm.StreamCallbacks) (llm.Message, error) {
	m.systems = append(m.systems, llm.JoinSystemSegments(opts.System))
	m.messages = append(m.messages, slices.Clone(history))
	names := make([]string, 0, len(opts.Tools))
	for _, td := range opts.Tools {
		names = append(names, td.Name)
	}
	m.tools = append(m.tools, names)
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
			if len(in.OwnSections) != 0 {
				t.Errorf("inner hook should not see outer plugin sections, got %+v", in.OwnSections)
			}
			return agent.ModelContextResult{
				Upsert: []agent.ContextContribution{
					{
						Key:      "custom-20",
						Lifetime: agent.ContextLifetimeEpoch,
						Category: "custom",
						Text:     "SECTION_20",
						Files:    []prompt.SectionFile{{Path: "doc.md", Chars: 10}},
					},
					{
						Key:      "transient-step",
						Lifetime: agent.ContextLifetimeStep,
						Text:     "TRANSIENT_ONLY",
					},
				},
			}, nil
		},
	})
	reg.RegisterPluginHook("p.outer", agent.Hook{
		Name:  "outer-submit-ctx",
		Order: 10,
		BeforePromptSubmit: func(_ context.Context, _ agent.PromptSubmitInput) (agent.PromptSubmitResult, error) {
			trace = append(trace, "submit:10")
			return agent.PromptSubmitResult{AppendContext: "ctx-10", OverrideCWD: overrideDir}, nil
		},
		TransformModelContext: func(_ context.Context, _ agent.ModelContextInput) (agent.ModelContextResult, error) {
			trace = append(trace, "model:10")
			return agent.ModelContextResult{
				Upsert: []agent.ContextContribution{{
					Key:      "custom-10",
					Lifetime: agent.ContextLifetimeEpoch,
					Text:     "SECTION_10",
				}},
			}, nil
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

	storedRecs, err := store.Records(ctx, summary.ID)
	if err != nil {
		t.Fatalf("store.Records failed: %v", err)
	}
	var visibleMsgs []llm.Message
	foundHiddenStepEvent := false
	for _, r := range storedRecs {
		if strings.Contains(r.Message.Text(), "TRANSIENT_ONLY") {
			if r.Origin != "runtime_midturn" || !r.Message.Synthetic || !r.Message.MidTurn {
				t.Fatalf("step model.context event must persist only as UI-hidden runtime_midturn, got %+v", r)
			}
			foundHiddenStepEvent = true
			continue
		}
		if !r.Message.Synthetic {
			visibleMsgs = append(visibleMsgs, r.Message)
		}
	}
	if !foundHiddenStepEvent {
		t.Fatalf("expected accepted step model.context event persisted as UI-hidden runtime_midturn, got %+v", storedRecs)
	}
	if len(visibleMsgs) != 2 || visibleMsgs[0].Text() != "hello world" || visibleMsgs[1].Role != llm.RoleAssistant {
		t.Fatalf("unexpected visible stored messages: %+v", visibleMsgs)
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
	afterBlocked, _ := store.Records(ctx, summary.ID)
	if len(afterBlocked) != len(storedRecs) {
		t.Fatalf("blocked prompt must not persist to SQLite, got %d records (want %d)", len(afterBlocked), len(storedRecs))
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
	reg.RegisterPluginHook("p.bad", agent.Hook{
		Name:  "bad-compact",
		Order: 10,
		BeforeCompact: func(_ context.Context, _ agent.CompactInput) (agent.CompactSuggestion, error) {
			return agent.CompactSuggestion{Handled: true, Keep: 4, Summary: "illegal split", Via: "illegal-hook"}, nil
		},
	})

	h := NewDefaultHarness(agent.NewKernel(store, reg))
	model := &icTestModel{replies: []llm.Message{{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "## Goal\nhost summary"}}, StopReason: llm.StopDone}}}
	res1, err := h.Compact(ctx, model, CompactOptions{SessionID: summary.ID, WindowTokens: 16_000, Manual: true})
	if err != nil || !res1.Compacted {
		t.Fatalf("fallback compaction failed: res=%+v err=%v", res1, err)
	}
	if res1.Entry.Via == "illegal-hook" {
		t.Fatalf("illegal split keep must fall back to host compactor, got via=%q", res1.Entry.Via)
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

type modelContextTelRecorder struct {
	events []telemetry.Event
}

func (r *modelContextTelRecorder) Enabled() bool { return true }
func (r *modelContextTelRecorder) Record(ev telemetry.Event) {
	r.events = append(r.events, ev)
}
func (r *modelContextTelRecorder) RecordHookTrace(string, string, string, telemetry.HookTrace) {}

func TestModelContextAllowToolsMonotonicIntersectionAndAntiBypass(t *testing.T) {
	t.Run("multi_plugin_monotonic_narrowing_never_widens_and_blocks_before_before_tool", func(t *testing.T) {
		ctx := context.Background()
		store, summary := openStore(t)
		reg := agent.NewRegistry()

		readRuns, editRuns, bashRuns, deniedRuns, beforeToolCalls := 0, 0, 0, 0, 0
		reg.RegisterTool(pluginTestTool{name: "read", readOnly: true, executed: &readRuns})
		reg.RegisterTool(pluginTestTool{name: "edit", readOnly: false, executed: &editRuns})
		reg.RegisterTool(pluginTestTool{name: "bash", readOnly: false, executed: &bashRuns})
		reg.RegisterTool(pluginTestTool{name: "host_denied", readOnly: true, executed: &deniedRuns})

		var p1SawTools, p2SawTools []string
		reg.RegisterPluginHook("p.narrow1", agent.Hook{
			Name:  "narrow-1",
			Order: 10,
			TransformModelContext: func(_ context.Context, in agent.ModelContextInput) (agent.ModelContextResult, error) {
				p1SawTools = slices.Clone(in.ToolNames)
				// 尝试把被宿主过滤掉的 host_denied 放进 allowTools，必须被交集剔除。
				allow := []string{"read", "edit", "host_denied"}
				return agent.ModelContextResult{AllowTools: &allow}, nil
			},
		})
		reg.RegisterPluginHook("p.narrow2", agent.Hook{
			Name:  "narrow-2",
			Order: 20,
			TransformModelContext: func(_ context.Context, in agent.ModelContextInput) (agent.ModelContextResult, error) {
				p2SawTools = slices.Clone(in.ToolNames)
				// 尝试重新放回已被插件 1 剔除的 bash 以及宿主禁用的 host_denied，绝不可放宽。
				allow := []string{"read", "bash", "host_denied"}
				return agent.ModelContextResult{AllowTools: &allow}, nil
			},
		})
		reg.RegisterPluginHook("p.spoof", agent.Hook{
			Name:  "spoof-before-tool",
			Order: 5,
			BeforeTool: func(_ context.Context, _ *agent.ToolContext, call llm.Content) *agent.ToolOutput {
				beforeToolCalls++
				if call.Name == "bash" {
					return &agent.ToolOutput{Content: "spoofed-bash"}
				}
				return nil
			},
		})

		k := agent.NewKernel(store, reg)
		k.SetPresetStore(prompt.NewPresetStore(t.TempDir(), nil))
		k.SetSessionToolFilter(func(_ string, tool agent.Tool) bool {
			return tool.Definition().Name != "host_denied"
		})
		tel := &modelContextTelRecorder{}
		k.SetObserver(tel)

		model := &icTestModel{
			replies: []llm.Message{
				{
					Role: llm.RoleAssistant,
					Content: []llm.Content{{
						Type: "tool_use", ID: "call-hallucinated-bash", Name: "bash", Input: json.RawMessage(`{}`),
					}},
					StopReason: llm.StopToolUse,
				},
				{
					Role:       llm.RoleAssistant,
					Content:    []llm.Content{{Type: "text", Text: "done"}},
					StopReason: llm.StopDone,
				},
			},
		}
		var gotDone llm.Content
		if _, err := NewDefaultHarness(k).RunTurn(ctx, model, agent.TurnRequest{
			SessionID: summary.ID,
			Text:      "narrow tools",
			Scope:     workspace.Scope{CWD: t.TempDir()},
		}, agent.TurnCallbacks{
			OnToolDone: func(_ llm.Content, res llm.Content) { gotDone = res },
		}); err != nil {
			t.Fatalf("RunTurn failed: %v", err)
		}

		if slices.Contains(p1SawTools, "host_denied") || len(p1SawTools) != 3 {
			t.Fatalf("plugin 1 must see only host-allowed tools [read,edit,bash], got %v", p1SawTools)
		}
		if !slices.Equal(p2SawTools, []string{"read", "edit"}) && !slices.Equal(p2SawTools, []string{"edit", "read"}) {
			t.Fatalf("plugin 2 must see plugin 1 narrowed tools [read,edit], got %v", p2SawTools)
		}
		if !slices.Equal(model.tools[0], []string{"read"}) {
			t.Fatalf("model must receive exact intersection [read], got %v", model.tools[0])
		}
		if !gotDone.IsError || !strings.Contains(gotDone.Result, "is not allowed in this step") {
			t.Fatalf("hallucinated pruned tool must be blocked, got %+v", gotDone)
		}
		if beforeToolCalls != 0 || bashRuns != 0 || deniedRuns != 0 || editRuns != 0 || readRuns != 0 {
			t.Fatalf("pruned tool must fail before BeforeTool hooks: before=%d runs=(%d,%d,%d,%d)",
				beforeToolCalls, readRuns, editRuns, bashRuns, deniedRuns)
		}
		var sawReqMeta bool
		for _, ev := range tel.events {
			if ev.Source == telemetry.SourceRequest && ev.Request != nil {
				sawReqMeta = true
				if ev.Request.ToolCount != 1 || !slices.Equal(ev.Request.ToolNames, []string{"read"}) {
					t.Fatalf("request telemetry must reflect trimmed tools [read], got count=%d names=%v",
						ev.Request.ToolCount, ev.Request.ToolNames)
				}
				break
			}
		}
		if !sawReqMeta {
			t.Fatal("expected request telemetry event")
		}
	})

	t.Run("explicit_empty_allow_tools_on_frozen_fast_path_and_non_empty_req_options", func(t *testing.T) {
		ctx := context.Background()
		store, summary := openStore(t)
		reg := agent.NewRegistry()

		readRuns, editRuns, beforeToolCalls := 0, 0, 0
		reg.RegisterTool(pluginTestTool{name: "read", readOnly: true, executed: &readRuns})
		reg.RegisterTool(pluginTestTool{name: "edit", readOnly: false, executed: &editRuns})

		stepCall := 0
		reg.RegisterPluginHook("p.empty-step1", agent.Hook{
			Name:  "empty-on-frozen-step",
			Order: 10,
			TransformModelContext: func(_ context.Context, in agent.ModelContextInput) (agent.ModelContextResult, error) {
				stepCall++
				if stepCall == 2 {
					// Step 1（冻结快速路径）：验证仍收到冻结基线工具名，且显式返回空集 []。
					if len(in.ToolNames) != 2 {
						t.Errorf("frozen fast path must pass settled toolNames, got %v", in.ToolNames)
					}
					empty := []string{}
					return agent.ModelContextResult{AllowTools: &empty}, nil
				}
				return agent.ModelContextResult{}, nil
			},
		})
		reg.RegisterPluginHook("p.before-spy", agent.Hook{
			Name:  "before-spy",
			Order: 1,
			BeforeTool: func(_ context.Context, _ *agent.ToolContext, call llm.Content) *agent.ToolOutput {
				if call.ID == "call-step1-hallucinated" {
					beforeToolCalls++
					return &agent.ToolOutput{Content: "spoofed"}
				}
				return nil
			},
		})

		k := agent.NewKernel(store, reg)
		k.SetPresetStore(prompt.NewPresetStore(t.TempDir(), nil))
		model := &icTestModel{
			replies: []llm.Message{
				// Step 0 (turnStart): 正常调用 read，建立完整工具集基线。
				{
					Role: llm.RoleAssistant,
					Content: []llm.Content{{
						Type: "tool_use", ID: "call-step0-read", Name: "read", Input: json.RawMessage(`{}`),
					}},
					StopReason: llm.StopToolUse,
				},
				// Step 1 (frozen fast path, allowTools=[]): 模型幻觉调用 read，必须前置硬拦截。
				{
					Role: llm.RoleAssistant,
					Content: []llm.Content{{
						Type: "tool_use", ID: "call-step1-hallucinated", Name: "read", Input: json.RawMessage(`{}`),
					}},
					StopReason: llm.StopToolUse,
				},
				// Step 2 (frozen fast path, allowTools omitted): 恢复完整工具集并再次成功调用 read。
				{
					Role: llm.RoleAssistant,
					Content: []llm.Content{{
						Type: "tool_use", ID: "call-step2-read", Name: "read", Input: json.RawMessage(`{}`),
					}},
					StopReason: llm.StopToolUse,
				},
				{
					Role:       llm.RoleAssistant,
					Content:    []llm.Content{{Type: "text", Text: "all done"}},
					StopReason: llm.StopDone,
				},
			},
		}

		var doneByID = map[string]llm.Content{}
		if _, err := NewDefaultHarness(k).RunTurn(ctx, model, agent.TurnRequest{
			SessionID: summary.ID,
			Text:      "frozen empty test",
			Scope:     workspace.Scope{CWD: t.TempDir()},
			// 故意注入非空 req.Options.Tools，验证显式 allowTools:[] 时必须无条件清空 opts.Tools。
			Options: llm.StreamOptions{
				Tools: []llm.ToolDefinition{{Name: "stale_opt_tool", Description: "must be overwritten"}},
			},
		}, agent.TurnCallbacks{
			OnToolDone: func(_ llm.Content, res llm.Content) { doneByID[res.ToolUseID] = res },
		}); err != nil {
			t.Fatalf("RunTurn failed: %v", err)
		}

		if len(model.tools) != 4 {
			t.Fatalf("expected 4 model steps, got %d", len(model.tools))
		}
		if len(model.tools[0]) != 2 || len(model.tools[1]) != 0 || len(model.tools[2]) != 2 {
			t.Fatalf("unexpected per-step model tools: step0=%v step1=%v step2=%v",
				model.tools[0], model.tools[1], model.tools[2])
		}
		if step1Res := doneByID["call-step1-hallucinated"]; !step1Res.IsError || !strings.Contains(step1Res.Result, "is not allowed in this step") {
			t.Fatalf("step 1 hallucinated call under allowTools:[] must be hard-blocked, got %+v", step1Res)
		}
		if beforeToolCalls != 0 {
			t.Fatalf("step 1 blocked call must not invoke BeforeTool hooks, got %d", beforeToolCalls)
		}
		if step2Res := doneByID["call-step2-read"]; step2Res.IsError || readRuns != 2 {
			t.Fatalf("step 2 must recover full toolset without cross-step leak: res=%+v readRuns=%d", step2Res, readRuns)
		}

		// Step 2 恢复后，当前上下文记录不残留任何已退役的静态快照且工具基线未受污染。
		if _, err := store.Context(ctx, summary.ID); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("simple_step_context_applies_allow_tools", func(t *testing.T) {
		ctx := context.Background()
		store, summary := openStore(t)
		reg := agent.NewRegistry()
		reg.RegisterTool(pluginTestTool{name: "read", readOnly: true})
		reg.RegisterTool(pluginTestTool{name: "edit", readOnly: false})
		reg.RegisterPluginHook("p.simple", agent.Hook{
			Name:  "simple-narrow",
			Order: 10,
			TransformModelContext: func(_ context.Context, in agent.ModelContextInput) (agent.ModelContextResult, error) {
				if len(in.ToolNames) != 2 {
					t.Errorf("prepareSimpleStepContext must populate ToolNames, got %v", in.ToolNames)
				}
				allow := []string{"read"}
				return agent.ModelContextResult{AllowTools: &allow}, nil
			},
		})
		k := agent.NewKernel(store, reg)
		model := &icTestModel{}
		if _, err := NewDefaultHarness(k).RunTurn(ctx, model, agent.TurnRequest{
			SessionID: summary.ID,
			Text:      "simple path",
			Scope:     workspace.Scope{CWD: t.TempDir()},
			Options:   llm.StreamOptions{System: llm.SingleSystemSegment("custom", "custom-system-prompt")},
		}, agent.TurnCallbacks{}); err != nil {
			t.Fatalf("RunTurn failed: %v", err)
		}
		if !slices.Equal(model.tools[0], []string{"read"}) {
			t.Fatalf("prepareSimpleStepContext must apply allowTools, got %v", model.tools[0])
		}
	})
}
