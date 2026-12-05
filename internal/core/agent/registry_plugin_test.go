// registry_plugin_test.go 验证按插件热启停、按会话维度工具过滤、SessionPromptHook 与首轮冻结兼容及并发安全。
package agent

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"testing"

	"plume/internal/core/agent/prompt"
	"plume/internal/core/llm"
	"plume/internal/core/workspace"
)

type pluginTestTool struct {
	name     string
	readOnly bool
	meta     *prompt.ToolMeta
	executed *int
}

func (t pluginTestTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{
		Name:        t.name,
		Description: "test tool " + t.name,
		InputSchema: map[string]any{"type": "object"},
	}
}

func (t pluginTestTool) ReadOnly() bool { return t.readOnly }

func (t pluginTestTool) Meta() prompt.ToolMeta {
	if t.meta != nil {
		return *t.meta
	}
	return prompt.ToolMeta{Name: t.name}
}

func (t pluginTestTool) Execute(_ context.Context, _ *ToolContext, _ json.RawMessage) ToolOutput {
	if t.executed != nil {
		*t.executed++
	}
	return ToolOutput{Content: "ok:" + t.name}
}

type dynamicPromptHook struct {
	mu      sync.Mutex
	static  string
	dynamic string
	seenCtx []PromptHookContext
}

func (h *dynamicPromptHook) StaticPromptSections(ctx PromptHookContext) []prompt.Section {
	h.mu.Lock()
	h.seenCtx = append(h.seenCtx, ctx)
	text := h.static
	h.mu.Unlock()
	if text == "" {
		return nil
	}
	return []prompt.Section{{ID: "collab-static", Text: text}}
}

func (h *dynamicPromptHook) DynamicPromptSections(_ PromptHookContext) []prompt.Section {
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
				Type:  "tool_use",
				ID:    "call-1",
				Name:  m.toolName,
				Input: json.RawMessage(`{}`),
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

func TestRegistryPluginEnableDisableAndSessionFilter(t *testing.T) {
	reg := NewRegistry()
	if !reg.IsPluginEnabled("plume.subagents") {
		t.Fatal("unset plugin should default to enabled")
	}

	reg.RegisterTool(pluginTestTool{name: "read", readOnly: true})
	reg.RegisterPluginTool("plume.subagents", pluginTestTool{name: "task", readOnly: false})
	reg.RegisterPluginTool("plume.sessions", pluginTestTool{name: "send_message", readOnly: false})
	reg.RegisterPluginHook("plume.subagents", Hook{Name: "subagents-hook"})
	reg.RegisterHook(Hook{Name: "core-hook"})

	// 默认全启用。
	if _, ok := reg.Lookup("task"); !ok {
		t.Fatal("expected task tool enabled by default")
	}
	if len(reg.Hooks()) != 2 {
		t.Fatalf("expected 2 enabled hooks, got %d", len(reg.Hooks()))
	}

	// 热停用 plume.subagents：工具与钩子同时不可见，核心与其它插件不受影响。
	reg.SetPluginEnabled("plume.subagents", false)
	if reg.IsPluginEnabled("plume.subagents") {
		t.Fatal("expected plume.subagents disabled")
	}
	if _, ok := reg.Lookup("task"); ok {
		t.Fatal("disabled plugin tool must not be returned by Lookup")
	}
	for _, d := range reg.Definitions() {
		if d.Name == "task" {
			t.Fatal("disabled plugin tool must not appear in Definitions")
		}
	}
	for _, m := range reg.ToolMetas() {
		if m.Name == "task" {
			t.Fatal("disabled plugin tool must not appear in ToolMetas")
		}
	}
	hooks := reg.Hooks()
	if len(hooks) != 1 || hooks[0].Name != "core-hook" {
		t.Fatalf("expected only core-hook after disabling subagents, got %+v", hooks)
	}

	// 空 pluginID（核心）不可被停用。
	reg.SetPluginEnabled("", false)
	if _, ok := reg.Lookup("read"); !ok {
		t.Fatal("core tool must stay enabled")
	}

	// 重新热启用 plume.subagents。
	reg.SetPluginEnabled("plume.subagents", true)
	if _, ok := reg.Lookup("task"); !ok {
		t.Fatal("re-enabled plugin tool must be visible again")
	}

	// 按会话维度过滤工具：子会话 child-1 禁用 task，顶层会话 top-1 放行。
	filter := func(sessionID string, tool Tool) bool {
		if sessionID == "child-1" && tool.Definition().Name == "task" {
			return false
		}
		return true
	}
	if _, ok := reg.LookupFor("child-1", "task", filter); ok {
		t.Fatal("child-1 should not see task")
	}
	if _, ok := reg.LookupFor("top-1", "task", filter); !ok {
		t.Fatal("top-1 should see task")
	}
	childDefs := reg.DefinitionsForSession("child-1", true, filter)
	for _, d := range childDefs {
		if d.Name == "task" {
			t.Fatal("DefinitionsForSession(child-1) must exclude task")
		}
	}
	childMetas := reg.ToolMetasForSession("child-1", true, filter)
	for _, m := range childMetas {
		if m.Name == "task" {
			t.Fatal("ToolMetasForSession(child-1) must exclude task")
		}
	}
}

func TestSendTurnSessionToolFilterBlocksHiddenToolExecution(t *testing.T) {
	ctx := context.Background()
	store, summary := openStore(t)
	reg := NewRegistry()

	taskRuns := 0
	reg.RegisterTool(pluginTestTool{name: "read", readOnly: true})
	reg.RegisterPluginTool("plume.subagents", pluginTestTool{name: "task", readOnly: false, executed: &taskRuns})

	a := NewWithRegistry(store, reg)
	a.SetSessionToolFilter(func(sessionID string, tool Tool) bool {
		return !(sessionID == summary.ID && tool.Definition().Name == "task")
	})

	// 即使模型强行幻觉调用被会话过滤掉的 task，执行阶段也必须拦截为未注册工具。
	model := &scriptedToolCallModel{toolName: "task"}
	var gotToolDone llm.Content
	_, err := a.SendTurn(ctx, model, TurnRequest{
		SessionID: summary.ID,
		Text:      "try calling task",
		Scope:     workspace.Scope{CWD: t.TempDir()},
	}, TurnCallbacks{
		OnToolDone: func(_ llm.Content, res llm.Content) {
			gotToolDone = res
		},
	})
	if err != nil {
		t.Fatalf("SendTurn failed: %v", err)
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

	reg := NewRegistry()
	ph := &dynamicPromptHook{
		static:  "Subagent collaboration rules v1",
		dynamic: "Linked sessions: [A]",
	}
	reg.RegisterPluginHook("plume.sessions", Hook{
		Name:       "sessions-prompt",
		PromptHook: ph,
	})

	a := NewWithRegistry(store, reg)
	a.SetPresetStore(prompt.NewPresetStore(t.TempDir(), nil))
	model := &captureRichModel{}

	// 第 1 轮：首冻静态段与初始动态段，并核对 PromptHookContext 字段传递完整。
	if _, err := a.SendTurn(ctx, model, TurnRequest{
		SessionID: summary.ID,
		Text:      "turn 1",
		Scope:     workspace.Scope{CWD: cwd, ExtraRoots: []string{extra}},
		Prompt:    PromptConfig{ParentID: "parent-9", IsSubsession: true},
	}, TurnCallbacks{}); err != nil {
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

	// 第 2 轮：动态段变为 [A, B]，首轮系统提示词必须保持字节级冻结，增量经 <system-update> 注入。
	ph.setDynamic("Linked sessions: [A, B]")
	if _, err := a.SendTurn(ctx, model, TurnRequest{
		SessionID: summary.ID,
		Text:      "turn 2",
		Scope:     workspace.Scope{CWD: cwd, ExtraRoots: []string{extra}},
		Prompt:    PromptConfig{ParentID: "parent-9", IsSubsession: true},
	}, TurnCallbacks{}); err != nil {
		t.Fatalf("turn 2 failed: %v", err)
	}
	if model.systems[1] != model.systems[0] {
		t.Fatal("turn 2 must preserve frozen system prompt bytes")
	}
	last2 := model.messages[1][len(model.messages[1])-1]
	if !last2.Synthetic || !strings.Contains(last2.Text(), "<system-update>") || !strings.Contains(last2.Text(), "Linked sessions: [A, B]") {
		t.Fatalf("turn 2 expected <system-update> with updated dynamic section, got %q", last2.Text())
	}

	// 第 3 轮：热停用插件后，系统提示词依然冻结，并在 <system-update> 中标记段已移除。
	reg.SetPluginEnabled("plume.sessions", false)
	if _, err := a.SendTurn(ctx, model, TurnRequest{
		SessionID: summary.ID,
		Text:      "turn 3",
		Scope:     workspace.Scope{CWD: cwd, ExtraRoots: []string{extra}},
		Prompt:    PromptConfig{ParentID: "parent-9", IsSubsession: true},
	}, TurnCallbacks{}); err != nil {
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

func TestRegistryPluginRaceSafety(t *testing.T) {
	reg := NewRegistry()
	reg.RegisterTool(pluginTestTool{name: "core_read", readOnly: true})
	reg.RegisterPluginTool("plume.collab", pluginTestTool{name: "collab_send", readOnly: false})
	reg.RegisterPluginHook("plume.collab", Hook{Name: "collab-hook"})

	var wg sync.WaitGroup
	for g := 0; g < 6; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 60; i++ {
				reg.SetPluginEnabled("plume.collab", (i+id)%2 == 0)
				_ = reg.IsPluginEnabled("plume.collab")
				_ = reg.DefinitionsForSession("s1", true, func(_ string, tl Tool) bool { return tl.Definition().Name != "" })
				_ = reg.ToolMetasForSession("s1", true, nil)
				_ = reg.DefinitionsFor(false)
				_, _ = reg.LookupFor("s1", "collab_send", nil)
				_ = reg.Hooks()
			}
		}(g)
	}
	wg.Wait()
}

type pluginTopLevelTool struct {
	pluginTestTool
}

func (pluginTopLevelTool) TopLevelOnly() bool { return true }

func TestRegistryTopLevelAndPluginFilterParity(t *testing.T) {
	reg := NewRegistry()
	reg.RegisterTool(pluginTopLevelTool{pluginTestTool: pluginTestTool{name: "monitor", readOnly: true}})
	reg.RegisterPluginTool("plume.subagents", pluginTestTool{name: "task", readOnly: false})
	reg.SyncPrefixedTools("mcp__", []Tool{pluginTestTool{name: "mcp__s__ping", readOnly: true}})

	// 非顶层会话隐藏 TopLevelOnly，但保留其他已启用工具与 MCP 前缀工具。
	subDefs := reg.DefinitionsFor(false)
	var subNames []string
	for _, d := range subDefs {
		subNames = append(subNames, d.Name)
	}
	if slices.Contains(subNames, "monitor") || !slices.Contains(subNames, "task") || !slices.Contains(subNames, "mcp__s__ping") {
		t.Fatalf("unexpected non-top-level definitions: %v", subNames)
	}

	// SyncPrefixedTools 覆写原插件前缀工具时必须清除旧插件归属，防止被旧插件停用态误伤。
	reg.RegisterPluginTool("plume.subagents", pluginTestTool{name: "mcp__s__ping", readOnly: true})
	reg.SetPluginEnabled("plume.subagents", false)
	reg.SyncPrefixedTools("mcp__", []Tool{pluginTestTool{name: "mcp__s__ping", readOnly: true}})
	if _, ok := reg.Lookup("mcp__s__ping"); !ok {
		t.Fatal("SyncPrefixedTools refreshed tool must remain enabled even when prior plugin is disabled")
	}
	if _, ok := reg.Lookup("task"); ok {
		t.Fatal("disabled plugin tool task must remain hidden after SyncPrefixedTools")
	}
}
