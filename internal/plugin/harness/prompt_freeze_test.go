// prompt_freeze_test.go 端到端验证 DefaultHarness.RunTurn 的首轮冻结、跨轮 <system-update> 增量、会话工具过滤与 SessionPromptHook。
package harness

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"plume/internal/core/agent"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/llm"
	"plume/internal/core/workspace"
)

type captureRichModel struct {
	systems  []string
	messages [][]llm.Message
	tools    [][]llm.ToolDefinition
}

func (m *captureRichModel) Stream(ctx context.Context, history []llm.Message, onText func(string)) (llm.Message, error) {
	return m.StreamWithOptions(ctx, history, llm.StreamOptions{}, llm.StreamCallbacks{OnText: onText})
}

func (m *captureRichModel) StreamWithOptions(_ context.Context, history []llm.Message, opts llm.StreamOptions, cb llm.StreamCallbacks) (llm.Message, error) {
	m.systems = append(m.systems, opts.System)
	m.messages = append(m.messages, append([]llm.Message(nil), history...))
	m.tools = append(m.tools, append([]llm.ToolDefinition(nil), opts.Tools...))
	if cb.OnText != nil {
		cb.OnText("ok")
	}
	return llm.Message{
		Role:       llm.RoleAssistant,
		Content:    []llm.Content{{Type: "text", Text: "ok"}},
		StopReason: llm.StopDone,
	}, nil
}

type pluginTestTool struct {
	name     string
	readOnly bool
	executed *int
}

func (t pluginTestTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{Name: t.name, Description: "test tool " + t.name, InputSchema: map[string]any{"type": "object"}}
}
func (t pluginTestTool) ReadOnly() bool { return t.readOnly }
func (t pluginTestTool) Execute(_ context.Context, _ *agent.ToolContext, _ json.RawMessage) agent.ToolOutput {
	if t.executed != nil {
		*t.executed++
	}
	return agent.ToolOutput{Content: "ok:" + t.name}
}

type dynamicPromptHook struct {
	mu      sync.Mutex
	static  string
	dynamic string
	seenCtx []agent.PromptHookContext
}

func (h *dynamicPromptHook) StaticPromptSections(ctx agent.PromptHookContext) []prompt.Section {
	h.mu.Lock()
	h.seenCtx = append(h.seenCtx, ctx)
	text := h.static
	h.mu.Unlock()
	if text == "" {
		return nil
	}
	return []prompt.Section{{ID: "collab-static", Text: text}}
}

func (h *dynamicPromptHook) DynamicPromptSections(_ agent.PromptHookContext) []prompt.Section {
	h.mu.Lock()
	text := h.dynamic
	h.mu.Unlock()
	if text == "" {
		return nil
	}
	return []prompt.Section{{ID: "collab-linked", Text: text}}
}

func (h *dynamicPromptHook) setDynamic(s string) {
	h.mu.Lock()
	h.dynamic = s
	h.mu.Unlock()
}

type scriptedToolCallModel struct {
	calls     int
	toolName  string
	seenTools [][]string
}

func (m *scriptedToolCallModel) Stream(ctx context.Context, history []llm.Message, onText func(string)) (llm.Message, error) {
	return m.StreamWithOptions(ctx, history, llm.StreamOptions{}, llm.StreamCallbacks{OnText: onText})
}

func (m *scriptedToolCallModel) StreamWithOptions(_ context.Context, _ []llm.Message, opts llm.StreamOptions, _ llm.StreamCallbacks) (llm.Message, error) {
	m.calls++
	names := make([]string, len(opts.Tools))
	for i, td := range opts.Tools {
		names[i] = td.Name
	}
	m.seenTools = append(m.seenTools, names)
	if m.calls == 1 {
		return llm.Message{
			Role: llm.RoleAssistant,
			Content: []llm.Content{{
				Type: "tool_use", ID: "call-1", Name: m.toolName, Input: json.RawMessage(`{}`),
			}},
			StopReason: llm.StopToolUse,
		}, nil
	}
	return llm.Message{
		Role:       llm.RoleAssistant,
		Content:    []llm.Content{{Type: "text", Text: "done"}},
		StopReason: llm.StopDone,
	}, nil
}

func TestRunTurnFreezesPromptEmitsUpdateAndRefreezesOnTruncate(t *testing.T) {
	ctx := context.Background()
	store, summary := openStore(t)
	cwd := t.TempDir()
	_ = os.WriteFile(filepath.Join(cwd, "PLUME.md"), []byte("rule-alpha"), 0o600)

	presets := prompt.NewPresetStore(t.TempDir(), nil)
	k := agent.NewKernel(store, nil)
	k.SetPresetStore(presets)
	h := NewDefaultHarness(k)
	model := &captureRichModel{}

	if _, err := h.RunTurn(ctx, model, agent.TurnRequest{
		SessionID: summary.ID,
		Text:      "first turn",
		Scope:     workspace.Scope{CWD: cwd},
	}, agent.TurnCallbacks{}); err != nil {
		t.Fatalf("第 1 轮失败: %v", err)
	}
	if !strings.Contains(model.systems[0], "rule-alpha") {
		t.Fatalf("首轮系统提示词应包含项目指令 rule-alpha")
	}
	if strings.Contains(model.systems[0], "当前日期") {
		t.Fatalf("系统提示词中严禁出现日期以保护跨日前缀缓存")
	}
	hasEnv := false
	for _, msg := range model.messages[0] {
		if msg.Synthetic && strings.Contains(msg.Text(), "<env>") {
			hasEnv = true
		}
	}
	if !hasEnv {
		t.Fatalf("首轮消息流应包含 <env> 日期消息")
	}

	_ = os.WriteFile(filepath.Join(cwd, "PLUME.md"), []byte("rule-beta"), 0o600)
	if _, err := h.RunTurn(ctx, model, agent.TurnRequest{
		SessionID: summary.ID,
		Text:      "second turn",
		Scope:     workspace.Scope{CWD: cwd},
	}, agent.TurnCallbacks{}); err != nil {
		t.Fatalf("第 2 轮失败: %v", err)
	}
	if model.systems[1] != model.systems[0] {
		t.Fatalf("第 2 轮系统提示词前缀必须保持冻结不变")
	}
	lastSent := model.messages[1][len(model.messages[1])-1]
	if !lastSent.Synthetic || !strings.Contains(lastSent.Text(), "<system-update>") || !strings.Contains(lastSent.Text(), "rule-beta") {
		t.Fatalf("第 2 轮应在消息流末尾注入 <system-update> 包含 rule-beta，got=%q", lastSent.Text())
	}

	savedMsgs, err := store.Messages(ctx, summary.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, sm := range savedMsgs {
		if sm.Synthetic {
			t.Fatalf("隐藏 <env>/<system-update> 不应写入正式 records：%q", sm.Text())
		}
	}

	forked, err := store.Fork(ctx, summary.ID, 3)
	if err != nil {
		t.Fatal(err)
	}
	forkCtx, err := store.Context(ctx, forked.ID)
	if err != nil || len(forkCtx.Prompt) == 0 {
		t.Fatalf("分叉会话应继承冻结 Prompt 上下文，err=%v", err)
	}

	if _, err := store.TruncateFrom(ctx, summary.ID, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := h.RunTurn(ctx, model, agent.TurnRequest{
		SessionID: summary.ID,
		Text:      "fresh after revert",
		Scope:     workspace.Scope{CWD: cwd},
	}, agent.TurnCallbacks{}); err != nil {
		t.Fatalf("撤回重冻轮失败: %v", err)
	}
	if !strings.Contains(model.systems[2], "rule-beta") || strings.Contains(model.systems[2], "rule-alpha") {
		t.Fatalf("撤回至首条后应按最新磁盘内容 rule-beta 重冻系统提示词")
	}
}

func TestRunTurnSessionToolFilterBlocksHiddenToolExecution(t *testing.T) {
	ctx := context.Background()
	store, summary := openStore(t)
	reg := agent.NewRegistry()

	taskRuns := 0
	reg.RegisterTool(pluginTestTool{name: "read", readOnly: true})
	reg.RegisterPluginTool("plume.subagents", pluginTestTool{name: "task", readOnly: false, executed: &taskRuns})

	k := agent.NewKernel(store, reg)
	k.SetSessionToolFilter(func(sessionID string, tool agent.Tool) bool {
		return !(sessionID == summary.ID && tool.Definition().Name == "task")
	})

	model := &scriptedToolCallModel{toolName: "task"}
	var gotToolDone llm.Content
	_, err := NewDefaultHarness(k).RunTurn(ctx, model, agent.TurnRequest{
		SessionID: summary.ID,
		Text:      "try calling task",
		Scope:     workspace.Scope{CWD: t.TempDir()},
	}, agent.TurnCallbacks{
		OnToolDone: func(_ llm.Content, res llm.Content) { gotToolDone = res },
	})
	if err != nil {
		t.Fatalf("RunTurn failed: %v", err)
	}
	if slices.Contains(model.seenTools[0], "task") {
		t.Fatalf("model should not receive filtered tool task, got %v", model.seenTools[0])
	}
	if taskRuns != 0 {
		t.Fatalf("filtered tool must not execute, runs=%d", taskRuns)
	}
	if !gotToolDone.IsError {
		t.Fatalf("expected error tool_result for hidden tool, got %+v", gotToolDone)
	}
}

func TestSessionPromptHookPreservesFirstTurnFreeze(t *testing.T) {
	ctx := context.Background()
	store, summary := openStore(t)
	cwd := t.TempDir()
	extra := t.TempDir()

	reg := agent.NewRegistry()
	ph := &dynamicPromptHook{static: "Subagent collaboration rules v1", dynamic: "Linked sessions: [A]"}
	reg.RegisterPluginHook("plume.sessions", agent.Hook{Name: "sessions-prompt", PromptHook: ph})

	k := agent.NewKernel(store, reg)
	k.SetPresetStore(prompt.NewPresetStore(t.TempDir(), nil))
	h := NewDefaultHarness(k)
	model := &captureRichModel{}

	if _, err := h.RunTurn(ctx, model, agent.TurnRequest{
		SessionID: summary.ID,
		Text:      "turn 1",
		Scope:     workspace.Scope{CWD: cwd, ExtraRoots: []string{extra}},
		Prompt:    agent.PromptConfig{ParentID: "parent-9", IsSubsession: true},
	}, agent.TurnCallbacks{}); err != nil {
		t.Fatalf("turn 1 failed: %v", err)
	}
	if !strings.Contains(model.systems[0], "Subagent collaboration rules v1") || !strings.Contains(model.systems[0], "Linked sessions: [A]") {
		t.Fatalf("turn 1 system prompt missing hook sections: %q", model.systems[0])
	}
	ph.mu.Lock()
	gotCtx := ph.seenCtx[0]
	ph.mu.Unlock()
	if gotCtx.SessionID != summary.ID || gotCtx.CWD != cwd || gotCtx.ParentID != "parent-9" || !gotCtx.IsChild || !slices.Equal(gotCtx.ExtraRoots, []string{extra}) {
		t.Fatalf("unexpected PromptHookContext: %+v", gotCtx)
	}

	ph.setDynamic("Linked sessions: [A, B]")
	if _, err := h.RunTurn(ctx, model, agent.TurnRequest{
		SessionID: summary.ID,
		Text:      "turn 2",
		Scope:     workspace.Scope{CWD: cwd, ExtraRoots: []string{extra}},
		Prompt:    agent.PromptConfig{ParentID: "parent-9", IsSubsession: true},
	}, agent.TurnCallbacks{}); err != nil {
		t.Fatalf("turn 2 failed: %v", err)
	}
	if model.systems[1] != model.systems[0] {
		t.Fatal("turn 2 must preserve frozen system prompt bytes")
	}
	last2 := model.messages[1][len(model.messages[1])-1]
	if !last2.Synthetic || !strings.Contains(last2.Text(), "<system-update>") || !strings.Contains(last2.Text(), "Linked sessions: [A, B]") {
		t.Fatalf("turn 2 expected <system-update> with updated dynamic section, got %q", last2.Text())
	}

	reg.SetPluginEnabled("plume.sessions", false)
	if _, err := h.RunTurn(ctx, model, agent.TurnRequest{
		SessionID: summary.ID,
		Text:      "turn 3",
		Scope:     workspace.Scope{CWD: cwd, ExtraRoots: []string{extra}},
		Prompt:    agent.PromptConfig{ParentID: "parent-9", IsSubsession: true},
	}, agent.TurnCallbacks{}); err != nil {
		t.Fatalf("turn 3 failed: %v", err)
	}
	if model.systems[2] != model.systems[0] {
		t.Fatal("turn 3 must preserve frozen system prompt bytes after plugin disable")
	}
	last3 := model.messages[2][len(model.messages[2])-1]
	if !last3.Synthetic || !strings.Contains(last3.Text(), `id="collab-linked" removed="true"`) {
		t.Fatalf("turn 3 expected removed section update, got %q", last3.Text())
	}
}
