// prompt_freeze_test.go 端到端验证 DefaultHarness.RunTurn 的确定性分层编译、跨轮重编译与 S0 稳定性、会话工具过滤与 SessionPromptHook。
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
	"plume/internal/core/session"
	"plume/internal/core/workspace"
	"plume/internal/core/workspace/approval"
)

type captureRichModel struct {
	systems  []string
	segments [][]llm.SystemSegment
	messages [][]llm.Message
	tools    [][]llm.ToolDefinition
}

func (m *captureRichModel) Stream(ctx context.Context, history []llm.Message, onText func(string)) (llm.Message, error) {
	return m.StreamWithOptions(ctx, history, llm.StreamOptions{}, llm.StreamCallbacks{OnText: onText})
}

func (m *captureRichModel) StreamWithOptions(_ context.Context, history []llm.Message, opts llm.StreamOptions, cb llm.StreamCallbacks) (llm.Message, error) {
	m.systems = append(m.systems, llm.JoinSystemSegments(opts.System))
	m.segments = append(m.segments, slices.Clone(opts.System))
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
	if len(model.segments) < 2 || len(model.segments[0]) == 0 || len(model.segments[1]) == 0 || model.segments[1][0] != model.segments[0][0] {
		t.Fatalf("第 2 轮 S0_charter 稳定层与缓存断点必须保持逐字节不变")
	}
	if !strings.Contains(model.systems[1], "rule-beta") || strings.Contains(model.systems[1], "rule-alpha") {
		t.Fatalf("第 2 轮应按最新磁盘项目指令 rule-beta 确定性重编译 S2，且不残留旧 rule-alpha")
	}
	for _, m := range model.messages[1] {
		if strings.Contains(m.Text(), "<system-update>") {
			t.Fatalf("新单轨编译器不得再注入已退役的 <system-update> 补丁消息：%q", m.Text())
		}
	}

	savedMsgs, err := store.Messages(ctx, summary.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, sm := range savedMsgs {
		if sm.Synthetic {
			t.Fatalf("隐藏 <env> 不应写入正式 records：%q", sm.Text())
		}
	}

	forked, err := store.Fork(ctx, summary.ID, 3)
	if err != nil {
		t.Fatal(err)
	}
	forkCtx, err := store.Context(ctx, forked.ID)
	if err != nil || forkCtx.EngineBinding != nil || forkCtx.State.Epoch != 0 {
		t.Fatalf("分叉会话应拥有干净初始上下文世代且不继承父会话引擎绑定，err=%v ctx=%+v", err, forkCtx)
	}

	if _, err := store.TruncateFrom(ctx, summary.ID, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := h.RunTurn(ctx, model, agent.TurnRequest{
		SessionID: summary.ID,
		Text:      "fresh after revert",
		Scope:     workspace.Scope{CWD: cwd},
	}, agent.TurnCallbacks{}); err != nil {
		t.Fatalf("撤回重编轮失败: %v", err)
	}
	if !strings.Contains(model.systems[2], "rule-beta") || strings.Contains(model.systems[2], "rule-alpha") {
		t.Fatalf("撤回至首条后应按最新磁盘内容 rule-beta 确定性编译系统提示词")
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
		Prompt:    agent.PromptConfig{ParentID: "parent-9", Control: agent.ControlChild},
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
		Prompt:    agent.PromptConfig{ParentID: "parent-9", Control: agent.ControlChild},
	}, agent.TurnCallbacks{}); err != nil {
		t.Fatalf("turn 2 failed: %v", err)
	}
	if model.segments[1][0] != model.segments[0][0] {
		t.Fatal("turn 2 must preserve S0_charter segment byte-for-byte")
	}
	if !strings.Contains(model.systems[1], "Linked sessions: [A, B]") {
		t.Fatalf("turn 2 expected updated dynamic section in compiled S3, got %q", model.systems[1])
	}

	reg.SetPluginEnabled("plume.sessions", false)
	if _, err := h.RunTurn(ctx, model, agent.TurnRequest{
		SessionID: summary.ID,
		Text:      "turn 3",
		Scope:     workspace.Scope{CWD: cwd, ExtraRoots: []string{extra}},
		Prompt:    agent.PromptConfig{ParentID: "parent-9", Control: agent.ControlChild},
	}, agent.TurnCallbacks{}); err != nil {
		t.Fatalf("turn 3 failed: %v", err)
	}
	if model.segments[2][0] != model.segments[0][0] {
		t.Fatal("turn 3 must preserve S0_charter segment byte-for-byte after plugin disable")
	}
	if strings.Contains(model.systems[2], "Linked sessions:") || strings.Contains(model.systems[2], "Subagent collaboration rules v1") {
		t.Fatalf("turn 3 must immediately remove disabled plugin sections without stale remnants, got %q", model.systems[2])
	}
}

func TestHarnessPermissionAndModelSwitchPreserveSystemPrefixAndEmitPolicyEvent(t *testing.T) {
	ctx := context.Background()
	store, summary := openStore(t)
	cwd := t.TempDir()
	_ = os.WriteFile(filepath.Join(cwd, "PLUME.md"), []byte("keep prefix stable"), 0o600)

	reg := agent.NewRegistry()
	reg.RegisterTool(pluginTestTool{name: "read", readOnly: true})
	k := agent.NewKernel(store, reg)
	k.SetPresetStore(prompt.NewPresetStore(t.TempDir(), nil))
	h := NewDefaultHarness(k)

	// 1. 跨轮切换权限档位（ask -> full）与模型名称（sonnet -> opus）：S0..S3 系统段与双断点逐字节完全一致。
	model := &captureRichModel{}
	if _, err := h.RunTurn(ctx, model, agent.TurnRequest{
		SessionID:  summary.ID,
		Text:       "turn ask",
		Scope:      workspace.Scope{CWD: cwd},
		Permission: agent.PermissionAsk,
		ModelID:    "claude-sonnet-4",
		Prompt:     agent.PromptConfig{ModelName: "claude-sonnet-4"},
	}, agent.TurnCallbacks{}); err != nil {
		t.Fatalf("turn 1 failed: %v", err)
	}
	if _, err := h.RunTurn(ctx, model, agent.TurnRequest{
		SessionID:  summary.ID,
		Text:       "turn full",
		Scope:      workspace.Scope{CWD: cwd},
		Permission: agent.PermissionBypass,
		ModelID:    "claude-opus-4-1",
		Prompt:     agent.PromptConfig{ModelName: "claude-opus-4-1"},
	}, agent.TurnCallbacks{}); err != nil {
		t.Fatalf("turn 2 failed: %v", err)
	}
	if !slices.Equal(model.segments[0], model.segments[1]) {
		t.Fatalf("permission and model switch must keep S0..S3 segments byte-identical:\nturn1=%+v\nturn2=%+v",
			model.segments[0], model.segments[1])
	}
	if len(model.segments[0]) < 2 || !model.segments[0][0].CacheBreak || !model.segments[0][len(model.segments[0])-1].CacheBreak {
		t.Fatalf("expected dual CacheBreak markers on S0 and trailing S1..S3 segment, got %+v", model.segments[0])
	}

	// 2. 轮中动态切档（ask -> auto）：S0..S3 保持逐字节不变，并在第 2 步 H2 注入 <plume:event kind="policy_changed">。
	sum2, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var permRev uint64
	curPerm := agent.PermissionAsk
	stepModel := &multiStepCaptureModel{
		replies: []llm.Message{
			{
				Role:       llm.RoleAssistant,
				Content:    []llm.Content{{Type: "tool_use", ID: "c-perm-1", Name: "read", Input: json.RawMessage(`{}`)}},
				StopReason: llm.StopToolUse,
			},
			{
				Role:       llm.RoleAssistant,
				Content:    []llm.Content{{Type: "text", Text: "done after switch"}},
				StopReason: llm.StopDone,
			},
		},
	}
	if _, err := h.RunTurn(ctx, stepModel, agent.TurnRequest{
		SessionID:  sum2.ID,
		Text:       "switch permission mid-turn",
		Scope:      workspace.Scope{CWD: cwd},
		Permission: agent.PermissionAsk,
		LivePermission: func(string) (approval.PermissionResolution, uint64) {
			return approval.PermissionResolution{Mode: curPerm, MaxGrant: approval.GrantAlways}, permRev
		},
	}, agent.TurnCallbacks{
		OnToolDone: func(_ llm.Content, _ llm.Content) {
			curPerm = agent.PermissionAuto
			permRev++
		},
	}); err != nil {
		t.Fatalf("mid-turn permission switch failed: %v", err)
	}
	if len(stepModel.systems) != 2 || stepModel.systems[0] != stepModel.systems[1] {
		t.Fatalf("mid-turn permission switch must not change S0..S3 bytes")
	}
	foundPolicyEvent := false
	for _, m := range stepModel.messages[1] {
		if m.Synthetic && m.MidTurn && strings.Contains(m.Text(), `<plume:event kind="policy_changed">`) && strings.Contains(m.Text(), "ask -> auto") {
			foundPolicyEvent = true
		}
	}
	if !foundPolicyEvent {
		t.Fatalf("mid-turn permission switch should emit H2 policy_changed event, got=%+v", stepModel.messages[1])
	}
}

func TestHarnessRestartRecompilesByteIdenticalSystemPrefix(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "sessions.db")
	presetDir := t.TempDir()
	cwd := t.TempDir()
	_ = os.WriteFile(filepath.Join(cwd, "PLUME.md"), []byte("restart invariant rule"), 0o600)

	// 实例 1：运行首轮并关闭存储，模拟进程退出。
	store1, err := session.Open(ctx, dbPath)
	if err != nil {
		t.Fatal(err)
	}
	sum, err := store1.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	k1 := agent.NewKernel(store1, agent.NewRegistry())
	k1.SetPresetStore(prompt.NewPresetStore(presetDir, nil))
	m1 := &captureRichModel{}
	if _, err := NewDefaultHarness(k1).RunTurn(ctx, m1, agent.TurnRequest{
		SessionID: sum.ID,
		Text:      "before restart",
		Scope:     workspace.Scope{CWD: cwd},
		Prompt:    agent.PromptConfig{CustomInstructions: "Always be concise."},
	}, agent.TurnCallbacks{}); err != nil {
		t.Fatalf("pre-restart turn failed: %v", err)
	}
	if err := store1.Close(); err != nil {
		t.Fatalf("close store1: %v", err)
	}

	// 实例 2：全新打开数据库与 PresetStore/Kernel，模拟应用重启后继续同一会话。
	store2, err := session.Open(ctx, dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store2.Close() }()
	k2 := agent.NewKernel(store2, agent.NewRegistry())
	k2.SetPresetStore(prompt.NewPresetStore(presetDir, nil))
	m2 := &captureRichModel{}
	if _, err := NewDefaultHarness(k2).RunTurn(ctx, m2, agent.TurnRequest{
		SessionID: sum.ID,
		Text:      "after restart",
		Scope:     workspace.Scope{CWD: cwd},
		Prompt:    agent.PromptConfig{CustomInstructions: "Always be concise."},
	}, agent.TurnCallbacks{}); err != nil {
		t.Fatalf("post-restart turn failed: %v", err)
	}
	if !slices.Equal(m1.segments[0], m2.segments[0]) {
		t.Fatalf("restart must recompile byte-identical S0..S3 prefix:\nbefore=%+v\nafter=%+v", m1.segments[0], m2.segments[0])
	}
}
