// context_lifecycle_capture_test.go 使用可复用的多步/多轮 RichModel 捕获夹具，
// 验证 DefaultHarness 的轮中段补丁送达、隐私撤销净空与跨步/跨轮历史前缀字节稳定性。
package harness

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"

	"plume/internal/core/agent"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/llm"
	"plume/internal/core/workspace"
)

// multiStepCaptureModel 按脚本依次返回预设回复，并完整深拷贝捕获每一步实际发出的 System、Messages 与 Tools。
type multiStepCaptureModel struct {
	mu       sync.Mutex
	replies  []llm.Message
	systems  []string
	messages [][]llm.Message
	tools    [][]llm.ToolDefinition
}

func (m *multiStepCaptureModel) Stream(ctx context.Context, history []llm.Message, onText func(string)) (llm.Message, error) {
	return m.StreamWithOptions(ctx, history, llm.StreamOptions{}, llm.StreamCallbacks{OnText: onText})
}

func (m *multiStepCaptureModel) StreamWithOptions(_ context.Context, history []llm.Message, opts llm.StreamOptions, cb llm.StreamCallbacks) (llm.Message, error) {
	m.mu.Lock()
	idx := len(m.systems)
	m.systems = append(m.systems, llm.JoinSystemSegments(opts.System))
	m.messages = append(m.messages, agent.CloneLLMMessages(history))
	m.tools = append(m.tools, slices.Clone(opts.Tools))
	var reply llm.Message
	if idx < len(m.replies) {
		reply = m.replies[idx]
	} else {
		reply = llm.Message{
			Role:       llm.RoleAssistant,
			Content:    []llm.Content{{Type: "text", Text: "ok"}},
			StopReason: llm.StopDone,
		}
	}
	m.mu.Unlock()

	if cb.OnText != nil && reply.Text() != "" {
		cb.OnText(reply.Text())
	}
	return reply, nil
}

func serializeMessagesJSON(t *testing.T, msgs []llm.Message) string {
	t.Helper()
	raw, err := json.Marshal(msgs)
	if err != nil {
		t.Fatalf("marshal messages: %v", err)
	}
	return string(raw)
}

func TestHarnessMultiStepLoopPreservesMidTurnSectionDelta(t *testing.T) {
	ctx := context.Background()
	store, summary := openStore(t)
	reg := agent.NewRegistry()
	reg.RegisterTool(pluginTestTool{name: "read", readOnly: true})

	// 模拟侧聊插件：在多步工具循环的第 2 步（存在 tool_result）产生新主会话增量并推进内部水位。
	deltaPending := false
	deltaDeliveredOnce := false
	reg.RegisterPluginHook("plume.side-chat", agent.Hook{
		Name: "sidechat-delta-sim",
		TransformModelContext: func(_ context.Context, _ agent.ModelContextInput) (agent.ModelContextResult, error) {
			if !deltaPending || deltaDeliveredOnce {
				return agent.ModelContextResult{}, nil
			}
			deltaDeliveredOnce = true
			return agent.ModelContextResult{
				Upsert: []agent.ContextContribution{{
					Key:      "main_delta",
					Lifetime: agent.ContextLifetimeTurn,
					Text:     "<main-chat-delta>\nMAIN_DELTA_AFTER_TOOL_CALL\n</main-chat-delta>",
				}},
			}, nil
		},
	})

	k := agent.NewKernel(store, reg)
	k.SetPresetStore(prompt.NewPresetStore(t.TempDir(), nil))
	h := NewDefaultHarness(k)

	model := &multiStepCaptureModel{
		replies: []llm.Message{
			{
				Role: llm.RoleAssistant,
				Content: []llm.Content{{
					Type:  "tool_use",
					ID:    "call-read-1",
					Name:  "read",
					Input: json.RawMessage(`{}`),
				}},
				StopReason: llm.StopToolUse,
			},
			{
				Role:       llm.RoleAssistant,
				Content:    []llm.Content{{Type: "text", Text: "step 2 done"}},
				StopReason: llm.StopDone,
			},
		},
	}

	// 工具执行结束后主会话产生新消息，待第 2 步 model.context 注入。
	_, err := h.RunTurn(ctx, model, agent.TurnRequest{
		SessionID: summary.ID,
		Text:      "inspect and check updates",
		Scope:     workspace.Scope{CWD: t.TempDir()},
	}, agent.TurnCallbacks{
		OnToolDone: func(_ llm.Content, _ llm.Content) {
			deltaPending = true
		},
	})
	if err != nil {
		t.Fatalf("RunTurn failed: %v", err)
	}
	if len(model.systems) != 2 {
		t.Fatalf("expected 2 model steps in tool loop, got %d", len(model.systems))
	}

	step2Wire := model.systems[1] + "\n" + serializeMessagesJSON(t, model.messages[1])
	if !strings.Contains(step2Wire, "MAIN_DELTA_AFTER_TOOL_CALL") {
		t.Fatalf("mid-turn fast-path discarded model.context section delta on step 2 (never sent to model); step2 system len=%d", len(model.systems[1]))
	}
}

type dynamicSectionFuncHook struct {
	fn func(agent.PromptHookContext) []prompt.Section
}

func (dynamicSectionFuncHook) StaticPromptSections(agent.PromptHookContext) []prompt.Section {
	return nil
}

func (h dynamicSectionFuncHook) DynamicPromptSections(ctx agent.PromptHookContext) []prompt.Section {
	if h.fn == nil {
		return nil
	}
	return h.fn(ctx)
}

func TestHarnessRevokedMemoryAndInstructionsRemovedFromSystemPrompt(t *testing.T) {
	ctx := context.Background()
	store, summary := openStore(t)
	cwd := t.TempDir()

	memActive := true
	reg := agent.NewRegistry()
	reg.RegisterHook(agent.Hook{
		Name: "memory-source",
		PromptHook: dynamicSectionFuncHook{
			fn: func(agent.PromptHookContext) []prompt.Section {
				if !memActive {
					return nil
				}
				return []prompt.Section{{
					ID:       "memory",
					Category: "memory",
					Text:     "<memory>\nPRIVATE_HEALTH_SECRET_8821\n</memory>",
				}}
			},
		},
	})

	k := agent.NewKernel(store, reg)
	k.SetPresetStore(prompt.NewPresetStore(t.TempDir(), nil))
	h := NewDefaultHarness(k)
	model := &multiStepCaptureModel{}

	// 第 1 轮：同时启用私有记忆与全局个人指令。
	if _, err := h.RunTurn(ctx, model, agent.TurnRequest{
		SessionID: summary.ID,
		Text:      "turn 1",
		Scope:     workspace.Scope{CWD: cwd},
		Prompt: agent.PromptConfig{
			CustomInstructions: "CONFIDENTIAL_INSTRUCTION_9943",
		},
	}, agent.TurnCallbacks{}); err != nil {
		t.Fatalf("turn 1 failed: %v", err)
	}
	if !strings.Contains(model.systems[0], "PRIVATE_HEALTH_SECRET_8821") || !strings.Contains(model.systems[0], "CONFIDENTIAL_INSTRUCTION_9943") {
		t.Fatalf("turn 1 system prompt should include initial memory and custom instructions")
	}

	// 第 2 轮前：用户删除了该条私有记忆并撤回了全局个人指令。
	memActive = false
	if _, err := h.RunTurn(ctx, model, agent.TurnRequest{
		SessionID: summary.ID,
		Text:      "turn 2 after revocation",
		Scope:     workspace.Scope{CWD: cwd},
		Prompt: agent.PromptConfig{
			CustomInstructions: "",
		},
	}, agent.TurnCallbacks{}); err != nil {
		t.Fatalf("turn 2 failed: %v", err)
	}

	if strings.Contains(model.systems[1], "PRIVATE_HEALTH_SECRET_8821") {
		t.Fatalf("deleted memory leaked in turn 2 System bytes")
	}
	if strings.Contains(model.systems[1], "CONFIDENTIAL_INSTRUCTION_9943") {
		t.Fatalf("revoked CustomInstructions leaked in turn 2 System bytes")
	}
}

func TestHarnessMultiTurnPanelContextPreservesPriorUserMessage(t *testing.T) {
	ctx := context.Background()
	store, summary := openStore(t)
	cwd := t.TempDir()

	k := agent.NewKernel(store, agent.NewRegistry())
	k.SetPresetStore(prompt.NewPresetStore(t.TempDir(), nil))
	h := NewDefaultHarness(k)
	model := &multiStepCaptureModel{}

	const panelTurn1 = "<workspace_panel_state>\ntab=github-pr-101\n</workspace_panel_state>"
	const panelTurn2 = "<workspace_panel_state>\ntab=readme-preview\n</workspace_panel_state>"

	if _, err := h.RunTurn(ctx, model, agent.TurnRequest{
		SessionID:    summary.ID,
		Text:         "what is open in turn 1?",
		Scope:        workspace.Scope{CWD: cwd},
		PanelContext: panelTurn1,
	}, agent.TurnCallbacks{}); err != nil {
		t.Fatalf("turn 1 failed: %v", err)
	}
	if _, err := h.RunTurn(ctx, model, agent.TurnRequest{
		SessionID:    summary.ID,
		Text:         "what is open in turn 2?",
		Scope:        workspace.Scope{CWD: cwd},
		PanelContext: panelTurn2,
	}, agent.TurnCallbacks{}); err != nil {
		t.Fatalf("turn 2 failed: %v", err)
	}

	if len(model.messages) != 2 || len(model.messages[0]) == 0 || len(model.messages[1]) <= len(model.messages[0]) {
		t.Fatalf("unexpected captured turn messages: turn1=%d turn2=%d", len(model.messages[0]), len(model.messages[1]))
	}
	turn1Prefix := serializeMessagesJSON(t, model.messages[0])
	if !strings.Contains(turn1Prefix, "tab=github-pr-101") {
		t.Fatalf("turn 1 wire messages should contain turn 1 panel state, got %s", turn1Prefix)
	}
	// 第 2 轮重放第 1 轮消息前缀时，先前发出的第 1 轮面板上下文不得被搬走改写（否则击穿跨轮前缀缓存）。
	turn2Prefix := serializeMessagesJSON(t, model.messages[1][:len(model.messages[0])])
	if !strings.Contains(turn2Prefix, "tab=github-pr-101") || turn2Prefix != turn1Prefix {
		t.Fatalf("prior turn message prefix was rewritten when panel context moved on turn 2 (prefix cache bust):\nturn1 prefix=%s\nturn2 prefix=%s",
			turn1Prefix, turn2Prefix)
	}
}

func TestHarnessMultiStepPromptInjectionPreservesPrefixBytes(t *testing.T) {
	ctx := context.Background()
	store, summary := openStore(t)
	reg := agent.NewRegistry()
	reg.RegisterTool(pluginTestTool{name: "read", readOnly: true})
	reg.RegisterPluginHook("vendor.context", agent.Hook{
		Name: "submit-note",
		BeforePromptSubmit: func(_ context.Context, _ agent.PromptSubmitInput) (agent.PromptSubmitResult, error) {
			return agent.PromptSubmitResult{AppendContext: "EPHEMERAL_GHOST_NOTE_STEP1"}, nil
		},
	})

	k := agent.NewKernel(store, reg)
	k.SetPresetStore(prompt.NewPresetStore(t.TempDir(), nil))
	h := NewDefaultHarness(k)

	model := &multiStepCaptureModel{
		replies: []llm.Message{
			{
				Role: llm.RoleAssistant,
				Content: []llm.Content{{
					Type:  "tool_use",
					ID:    "call-read-ghost",
					Name:  "read",
					Input: json.RawMessage(`{}`),
				}},
				StopReason: llm.StopToolUse,
			},
			{
				Role:       llm.RoleAssistant,
				Content:    []llm.Content{{Type: "text", Text: "finished"}},
				StopReason: llm.StopDone,
			},
		},
	}

	if _, err := h.RunTurn(ctx, model, agent.TurnRequest{
		SessionID: summary.ID,
		Text:      "read a file",
		Scope:     workspace.Scope{CWD: t.TempDir()},
	}, agent.TurnCallbacks{}); err != nil {
		t.Fatalf("RunTurn failed: %v", err)
	}
	if len(model.messages) != 2 {
		t.Fatalf("expected 2 steps, got %d", len(model.messages))
	}

	step1Len := len(model.messages[0])
	if step1Len == 0 || !strings.Contains(serializeMessagesJSON(t, model.messages[0]), "EPHEMERAL_GHOST_NOTE_STEP1") {
		t.Fatalf("step 1 should include prompt submit injection, got %+v", model.messages[0])
	}
	if len(model.messages[1]) < step1Len {
		t.Fatalf("step 2 message history shrank compared to step 1: step1=%d step2=%d", step1Len, len(model.messages[1]))
	}
	// 第 2 步的前缀消息 [0:step1Len] 必须与第 1 步发出的完整消息逐字节一致（不能因为幽灵注入消失而改写前缀）。
	step1Prefix := serializeMessagesJSON(t, model.messages[0])
	step2Prefix := serializeMessagesJSON(t, model.messages[1][:step1Len])
	if step1Prefix != step2Prefix {
		t.Fatalf("step 2 rewrote step 1 message prefix because mid-turn ghost injection vanished:\nstep1 prefix=%s\nstep2 prefix=%s",
			step1Prefix, step2Prefix)
	}
}

type failingRichModel struct {
	err error
}

func (m *failingRichModel) Stream(ctx context.Context, history []llm.Message, onText func(string)) (llm.Message, error) {
	return m.StreamWithOptions(ctx, history, llm.StreamOptions{}, llm.StreamCallbacks{OnText: onText})
}

func (m *failingRichModel) StreamWithOptions(_ context.Context, _ []llm.Message, _ llm.StreamOptions, _ llm.StreamCallbacks) (llm.Message, error) {
	return llm.Message{Role: llm.RoleAssistant, StopReason: llm.StopError, ErrorMessage: m.err.Error()}, m.err
}

func TestHarnessTurnContextSkipsFailedStepCommitAndPersistsMidTurnDelta(t *testing.T) {
	ctx := context.Background()
	store, summary := openStore(t)
	reg := agent.NewRegistry()
	reg.RegisterTool(pluginTestTool{name: "read", readOnly: true})
	reg.RegisterPluginHook("vendor.submit", agent.Hook{
		Name: "submit-note-fail-guard",
		BeforePromptSubmit: func(_ context.Context, _ agent.PromptSubmitInput) (agent.PromptSubmitResult, error) {
			return agent.PromptSubmitResult{AppendContext: "MUST_NOT_COMMIT_ON_ERROR"}, nil
		},
	})

	k := agent.NewKernel(store, reg)
	k.SetPresetStore(prompt.NewPresetStore(t.TempDir(), nil))
	h := NewDefaultHarness(k)

	// 1. 首步上游报错未受理时，严禁提前提交 Record.TurnContext。
	_, err := h.RunTurn(ctx, &failingRichModel{err: errors.New("upstream 503")}, agent.TurnRequest{
		SessionID:    summary.ID,
		Text:         "turn that fails",
		Scope:        workspace.Scope{CWD: t.TempDir()},
		PanelContext: "<workspace_panel_state>tab=uncommitted</workspace_panel_state>",
	}, agent.TurnCallbacks{})
	if err == nil {
		t.Fatalf("expected failing model turn to return error")
	}
	recsAfterFail, rErr := store.Records(ctx, summary.ID)
	if rErr != nil || len(recsAfterFail) == 0 {
		t.Fatalf("read records after fail: %v len=%d", rErr, len(recsAfterFail))
	}
	if recsAfterFail[0].TurnContext != nil {
		t.Fatalf("unaccepted failed step must not commit TurnContext onto user record, got=%+v", recsAfterFail[0].TurnContext)
	}

	// 2. 三步工具循环中第 2 步收到轮中段增量后，第 3 步前缀必须与第 2 步逐字节一致，且落盘记录为 UI 隐藏 MidTurn。
	sum2, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	reg2 := agent.NewRegistry()
	reg2.RegisterTool(pluginTestTool{name: "read", readOnly: true})
	deltaReady := false
	deltaSent := false
	reg2.RegisterPluginHook("plume.side-chat", agent.Hook{
		Name: "sidechat-three-step",
		TransformModelContext: func(_ context.Context, _ agent.ModelContextInput) (agent.ModelContextResult, error) {
			if !deltaReady || deltaSent {
				return agent.ModelContextResult{}, nil
			}
			deltaSent = true
			return agent.ModelContextResult{
				Upsert: []agent.ContextContribution{{
					Key:      "main_delta",
					Lifetime: agent.ContextLifetimeTurn,
					Text:     "<main-chat-delta>\nDELTA_STEP2_STABLE\n</main-chat-delta>",
				}},
			}, nil
		},
	})
	k2 := agent.NewKernel(store, reg2)
	k2.SetPresetStore(prompt.NewPresetStore(t.TempDir(), nil))
	h2 := NewDefaultHarness(k2)
	model3 := &multiStepCaptureModel{
		replies: []llm.Message{
			{
				Role:       llm.RoleAssistant,
				Content:    []llm.Content{{Type: "tool_use", ID: "c1", Name: "read", Input: json.RawMessage(`{}`)}},
				StopReason: llm.StopToolUse,
			},
			{
				Role:       llm.RoleAssistant,
				Content:    []llm.Content{{Type: "tool_use", ID: "c2", Name: "read", Input: json.RawMessage(`{}`)}},
				StopReason: llm.StopToolUse,
			},
			{
				Role:       llm.RoleAssistant,
				Content:    []llm.Content{{Type: "text", Text: "all done"}},
				StopReason: llm.StopDone,
			},
		},
	}
	if _, err := h2.RunTurn(ctx, model3, agent.TurnRequest{
		SessionID: sum2.ID,
		Text:      "three step check",
		Scope:     workspace.Scope{CWD: t.TempDir()},
	}, agent.TurnCallbacks{
		OnToolDone: func(call llm.Content, _ llm.Content) {
			if call.ID == "c1" {
				deltaReady = true
			}
		},
	}); err != nil {
		t.Fatalf("3-step RunTurn failed: %v", err)
	}
	if len(model3.messages) != 3 {
		t.Fatalf("expected 3 steps, got %d", len(model3.messages))
	}
	step2Prefix := serializeMessagesJSON(t, model3.messages[1])
	step3Prefix := serializeMessagesJSON(t, model3.messages[2][:len(model3.messages[1])])
	if !strings.Contains(step2Prefix, "DELTA_STEP2_STABLE") || step2Prefix != step3Prefix {
		t.Fatalf("step 3 must preserve step 2 mid-turn delta prefix byte-for-byte:\nstep2=%s\nstep3=%s", step2Prefix, step3Prefix)
	}
	recs3, err := store.Records(ctx, sum2.ID)
	if err != nil {
		t.Fatal(err)
	}
	foundHiddenMidTurn := false
	for _, r := range recs3 {
		if r.Origin == "runtime_midturn" && r.Message.Synthetic && r.Message.MidTurn && r.Delivery == nil && r.Peer == nil && strings.Contains(r.Message.Text(), "DELTA_STEP2_STABLE") {
			foundHiddenMidTurn = true
		}
	}
	if !foundHiddenMidTurn {
		t.Fatalf("expected accepted mid-turn delta persisted as UI-hidden Synthetic+MidTurn record, got %+v", recs3)
	}
}

func TestHarnessRequestGateBlocksStaleCompiledPlanOnConcurrentRevocation(t *testing.T) {
	ctx := context.Background()
	store, summary := openStore(t)
	cwd := t.TempDir()

	memActive := true
	revokedOnce := false
	reg := agent.NewRegistry()
	var k *agent.Kernel
	reg.RegisterHook(agent.Hook{
		Name: "volatile-memory",
		PromptHook: dynamicSectionFuncHook{
			fn: func(agent.PromptHookContext) []prompt.Section {
				if !memActive {
					return nil
				}
				return []prompt.Section{{
					ID:       "memory",
					Category: "memory",
					Text:     "<memory>\nSECRET_REVOKED_INFLIGHT_7731\n</memory>",
				}}
			},
		},
		ObserveModelEvents: func(_ context.Context, _ []llm.Message) []prompt.EventInput {
			// 在首步编译完成之后、发包进入 RequestGate.Admit 之前触发并发隐私撤销，
			// 验证 RequestGate 拦截旧世代计划并触发干净重编译，绝不将已删隐私发给模型。
			if !revokedOnce {
				revokedOnce = true
				memActive = false
				_ = k.RevokeSessionPrivacy(ctx, summary.ID, nil, "")
			}
			return nil
		},
	})

	k = agent.NewKernel(store, reg)
	k.SetPresetStore(prompt.NewPresetStore(t.TempDir(), nil))
	model := &multiStepCaptureModel{}

	if _, err := NewDefaultHarness(k).RunTurn(ctx, model, agent.TurnRequest{
		SessionID: summary.ID,
		Text:      "check gate safety",
		Scope:     workspace.Scope{CWD: cwd},
	}, agent.TurnCallbacks{}); err != nil {
		t.Fatalf("RunTurn failed: %v", err)
	}
	if len(model.systems) != 1 {
		t.Fatalf("expected stale plan rejected before wire send and exactly 1 clean send, got %d", len(model.systems))
	}
	if strings.Contains(model.systems[0], "SECRET_REVOKED_INFLIGHT_7731") {
		t.Fatalf("RequestGate failed to block stale plan carrying revoked secret:\n%s", model.systems[0])
	}
}

type callbackStreamModel struct {
	mu      sync.Mutex
	systems []string
	onCall  func(step int, opts llm.StreamOptions) (llm.Message, error)
}

func (m *callbackStreamModel) Stream(ctx context.Context, history []llm.Message, onText func(string)) (llm.Message, error) {
	return m.StreamWithOptions(ctx, history, llm.StreamOptions{}, llm.StreamCallbacks{OnText: onText})
}

func (m *callbackStreamModel) StreamWithOptions(_ context.Context, _ []llm.Message, opts llm.StreamOptions, _ llm.StreamCallbacks) (llm.Message, error) {
	m.mu.Lock()
	step := len(m.systems)
	m.systems = append(m.systems, llm.JoinSystemSegments(opts.System))
	m.mu.Unlock()
	return m.onCall(step, opts)
}

type mixedStaticMemoryHook struct{}

func (mixedStaticMemoryHook) StaticPromptSections(agent.PromptHookContext) []prompt.Section {
	return []prompt.Section{
		{ID: "memory", Category: "memory", Text: "mem-slot"},
		{ID: "role:custom", Category: "role", Text: "static-role-after-mem"},
	}
}

func (mixedStaticMemoryHook) DynamicPromptSections(agent.PromptHookContext) []prompt.Section {
	return nil
}

func TestHarnessStreamCallbackRevocationDoesNotDeadlockAndUpdatesNextStep(t *testing.T) {
	ctx := context.Background()
	store, summary := openStore(t)
	cwd := t.TempDir()

	// 1. 验证 collectSessionHookExtraSegments 在遇到 memory 段后不会污染后续静态段的 S1 层归属。
	extraSegs := collectSessionHookExtraSegments(agent.PromptHookContext{SessionID: summary.ID, CWD: cwd}, []agent.Hook{
		{Name: "mixed-hook", PromptHook: mixedStaticMemoryHook{}},
	}, false)
	if len(extraSegs) != 2 || extraSegs[0].Layer != prompt.LayerKnowledgeIndex || extraSegs[1].Layer != prompt.LayerPersonaRole {
		t.Fatalf("memory section must not corrupt subsequent static section layer: %+v", extraSegs)
	}

	// 2. 在 StreamWithOptions 同步回调内调用 RevokeSessionPrivacy：不得与 RequestGate 死锁，且下一步看到推进后的 Epoch 并净空旧记忆。
	var memActive sync.Mutex
	includeMem := true
	reg := agent.NewRegistry()
	reg.RegisterTool(pluginTestTool{name: "read", readOnly: true})
	reg.RegisterHook(agent.Hook{
		Name: "stream-revocation-mem",
		PromptHook: dynamicSectionFuncHook{
			fn: func(agent.PromptHookContext) []prompt.Section {
				memActive.Lock()
				on := includeMem
				memActive.Unlock()
				if !on {
					return nil
				}
				return []prompt.Section{{
					ID:       "memory",
					Category: "memory",
					Text:     "<memory>\nSECRET_STREAM_CALLBACK_REVOKED\n</memory>",
				}}
			},
		},
	})

	k := agent.NewKernel(store, reg)
	k.SetPresetStore(prompt.NewPresetStore(t.TempDir(), nil))
	model := &callbackStreamModel{
		onCall: func(step int, _ llm.StreamOptions) (llm.Message, error) {
			if step == 0 {
				memActive.Lock()
				includeMem = false
				memActive.Unlock()
				if err := k.RevokeSessionPrivacy(ctx, summary.ID, nil, ""); err != nil {
					return llm.Message{}, err
				}
				return llm.Message{
					Role:       llm.RoleAssistant,
					Content:    []llm.Content{{Type: "tool_use", ID: "c-stream-rev", Name: "read", Input: json.RawMessage(`{}`)}},
					StopReason: llm.StopToolUse,
				}, nil
			}
			return llm.Message{
				Role:       llm.RoleAssistant,
				Content:    []llm.Content{{Type: "text", Text: "clean next step"}},
				StopReason: llm.StopDone,
			}, nil
		},
	}

	if _, err := NewDefaultHarness(k).RunTurn(ctx, model, agent.TurnRequest{
		SessionID: summary.ID,
		Text:      "revoke during stream",
		Scope:     workspace.Scope{CWD: cwd},
	}, agent.TurnCallbacks{}); err != nil {
		t.Fatalf("RunTurn failed (or deadlocked): %v", err)
	}
	if len(model.systems) != 2 {
		t.Fatalf("expected 2 steps, got %d", len(model.systems))
	}
	if !strings.Contains(model.systems[0], "SECRET_STREAM_CALLBACK_REVOKED") {
		t.Fatalf("step 0 should contain initial memory before revocation")
	}
	if strings.Contains(model.systems[1], "SECRET_STREAM_CALLBACK_REVOKED") {
		t.Fatalf("step 1 must reflect post-revocation state without leaked memory:\n%s", model.systems[1])
	}
	rec, err := store.Context(ctx, summary.ID)
	if err != nil || rec.State.Epoch < 1 || rec.State.RevocationGen < 1 {
		t.Fatalf("expected bumped epoch & revocationGen after stream callback revocation, got=%+v err=%v", rec.State, err)
	}
}
