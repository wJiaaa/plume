// role_and_manifest_test.go 验证 DefaultHarness 运行时对 RoleBinding（PersonaPolicy、PermissionCeiling、
// MemoryAccess、Interactions）、ContextManifestSnapshot、InteractionCard/OutcomeReply 持久化、
// submit_plan 新会话交接失败即时终结、AppendCompactionAtomic 并发撤销中止、Step 9 受理推进 LastPromptedAt
// 以及 read 工具 memory:// 角色权限隔离的端到端行为。
package harness

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"plume/internal/core/agent"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/agent/tools"
	"plume/internal/core/agent/tools/ext"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/commands/memory"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace"
	"plume/internal/core/workspace/approval"
	"plume/internal/core/workspace/scratch"
)

type roleCaptureRichModel struct {
	mu        sync.Mutex
	calls     int
	systems   []string
	toolNames [][]string
	replyFn   func(callIdx int, msgs []llm.Message, opts llm.StreamOptions) (llm.Message, error)
}

func (m *roleCaptureRichModel) Stream(_ context.Context, _ []llm.Message, _ func(string)) (llm.Message, error) {
	return llm.Message{Role: llm.RoleAssistant, StopReason: llm.StopDone, Content: []llm.Content{{Type: "text", Text: "ok"}}}, nil
}

func (m *roleCaptureRichModel) StreamWithOptions(_ context.Context, msgs []llm.Message, opts llm.StreamOptions, _ llm.StreamCallbacks) (llm.Message, error) {
	m.mu.Lock()
	idx := m.calls
	m.calls++
	m.systems = append(m.systems, llm.JoinSystemSegments(opts.System))
	names := make([]string, len(opts.Tools))
	for i, td := range opts.Tools {
		names[i] = td.Name
	}
	m.toolNames = append(m.toolNames, names)
	fn := m.replyFn
	m.mu.Unlock()
	if fn != nil {
		return fn(idx, msgs, opts)
	}
	return llm.Message{
		Role:       llm.RoleAssistant,
		StopReason: llm.StopDone,
		Content:    []llm.Content{{Type: "text", Text: "ok"}},
		Usage:      &llm.Usage{Input: 100, Output: 10, CacheRead: 80},
	}, nil
}

type roleCheckTool struct {
	name      string
	readOnly  bool
	seenPerms []agent.PermissionMode
	seenRoles []*agent.RoleBinding
	mu        sync.Mutex
}

func (t *roleCheckTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{Name: t.name, Description: t.name, InputSchema: map[string]any{"type": "object"}}
}
func (t *roleCheckTool) ReadOnly() bool { return t.readOnly }
func (t *roleCheckTool) Execute(_ context.Context, tc *agent.ToolContext, _ json.RawMessage) agent.ToolOutput {
	t.mu.Lock()
	t.seenPerms = append(t.seenPerms, tc.Permission)
	t.seenRoles = append(t.seenRoles, tc.Role)
	t.mu.Unlock()
	return agent.ToolOutput{Content: "done"}
}

type roleMemoryHook struct {
	text     string
	entryIDs []string
}

func (roleMemoryHook) StaticPromptSections(agent.PromptHookContext) []prompt.Section { return nil }
func (h roleMemoryHook) DynamicPromptSections(agent.PromptHookContext) []prompt.Section {
	return []prompt.Section{{ID: "memory", Category: "memory", Text: h.text, MemoryEntryIDs: h.entryIDs}}
}

func TestRoleBindingRuntimeEnforcementAndManifest(t *testing.T) {
	ctx := context.Background()
	st, err := session.Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	cwd := t.TempDir()
	sum, err := st.CreateWithOptions(ctx, session.CreateOptions{CWD: cwd})
	if err != nil {
		t.Fatal(err)
	}

	presets := prompt.NewPresetStore(t.TempDir(), nil)
	custom, err := presets.Save(prompt.SavePresetInput{
		Name:       "PersonalPersona",
		Identity:   "USER_PERSONA_IDENTITY_TEXT",
		Guidelines: "USER_PERSONA_GUIDELINE_TEXT",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := presets.Select(custom.ID); err != nil {
		t.Fatal(err)
	}

	probeTool := &roleCheckTool{name: "probe_action", readOnly: true}
	reg := agent.NewRegistry()
	reg.RegisterTool(probeTool)
	reg.RegisterTool(&roleCheckTool{name: "ask_user", readOnly: true})
	reg.RegisterTool(&roleCheckTool{name: "submit_plan", readOnly: true})
	reg.RegisterTool(&roleCheckTool{name: "learn", readOnly: false})
	reg.RegisterHook(agent.Hook{
		Name:   "knowledge-index",
		Origin: "kernel",
		PromptHook: roleMemoryHook{
			text:     "<memory>FORBIDDEN_MEMORY_TEXT</memory>",
			entryIDs: []string{"entry-a"},
		},
	})

	k := agent.NewKernel(st, reg)
	k.SetPresetStore(presets)
	curRole := &agent.RoleBinding{
		ID:                "strict-auditor",
		Duty:              "AUDITOR_DUTY_RULE",
		Origin:            "builtin",
		PluginID:          "plume.bots",
		PersonaPolicy:     "replace",
		PermissionCeiling: agent.PermissionAsk,
		MemoryAccess:      "none",
		Interactions:      []string{"followup"},
	}
	k.SetRoleResolver(func(sid string) *agent.RoleBinding {
		if sid != sum.ID {
			return nil
		}
		return curRole
	})

	var liveGen uint64
	model := &roleCaptureRichModel{
		replyFn: func(callIdx int, _ []llm.Message, _ llm.StreamOptions) (llm.Message, error) {
			if callIdx == 0 {
				liveGen++
				return llm.Message{
					Role:       llm.RoleAssistant,
					StopReason: llm.StopToolUse,
					Content:    []llm.Content{{Type: "tool_use", ID: "call-1", Name: "probe_action", Input: json.RawMessage(`{}`)}},
					Usage:      &llm.Usage{Input: 200, Output: 20, CacheRead: 100},
				}, nil
			}
			return llm.Message{
				Role:       llm.RoleAssistant,
				StopReason: llm.StopDone,
				Content:    []llm.Content{{Type: "text", Text: "audit complete"}},
				Usage:      &llm.Usage{Input: 240, Output: 15, CacheRead: 200},
			}, nil
		},
	}

	h := NewDefaultHarness(k)
	_, err = h.RunTurn(ctx, model, agent.TurnRequest{
		SessionID:  sum.ID,
		Text:       "audit workspace",
		Scope:      workspace.Scope{CWD: cwd},
		Permission: agent.PermissionBypass,
		LivePermission: func(string) (approval.PermissionResolution, uint64) {
			// 尝试在轮中切到 bypass 档，必须被 Role.PermissionCeiling=ask 强制压回。
			return approval.PermissionResolution{Mode: agent.PermissionBypass, MaxGrant: approval.GrantAlways}, liveGen
		},
		Prompt: agent.PromptConfig{
			CustomInstructions: "USER_CUSTOM_INSTRUCTIONS_TEXT",
			Tone:               prompt.ToneConcise,
		},
	}, agent.TurnCallbacks{})
	if err != nil {
		t.Fatalf("RunTurn failed: %v", err)
	}

	sys0 := model.systems[0]
	if strings.Contains(sys0, "USER_PERSONA_IDENTITY_TEXT") || strings.Contains(sys0, "USER_CUSTOM_INSTRUCTIONS_TEXT") {
		t.Fatalf("PersonaPolicy=replace must suppress global persona and custom instructions:\n%s", sys0)
	}
	if !strings.Contains(sys0, "AUDITOR_DUTY_RULE") {
		t.Fatalf("expected role duty in S1:\n%s", sys0)
	}
	if strings.Contains(sys0, "FORBIDDEN_MEMORY_TEXT") {
		t.Fatalf("MemoryAccess=none must omit S3 memory:\n%s", sys0)
	}
	if strings.Contains(sys0, "```choices") {
		t.Fatalf("Interactions=[followup] must omit choices instructions:\n%s", sys0)
	}
	if slices.Contains(model.toolNames[0], "ask_user") || slices.Contains(model.toolNames[0], "submit_plan") || slices.Contains(model.toolNames[0], "learn") {
		t.Fatalf("role ceiling must hide ask_user, submit_plan, and learn, got %v", model.toolNames[0])
	}
	if len(probeTool.seenPerms) == 0 || probeTool.seenPerms[0] != agent.PermissionAsk {
		t.Fatalf("expected PermissionCeiling=ask enforced on tool context, got %v", probeTool.seenPerms)
	}
	if len(probeTool.seenRoles) == 0 || probeTool.seenRoles[0] == nil || probeTool.seenRoles[0].ID != "strict-auditor" {
		t.Fatalf("expected tc.Role populated with strict-auditor, got %+v", probeTool.seenRoles)
	}

	manifest, ok := k.ContextManifest(sum.ID)
	if !ok {
		t.Fatal("expected ContextManifest recorded on kernel")
	}
	if manifest.RoleID != "strict-auditor" || manifest.PersonaPolicy != "replace" || manifest.MemoryAccess != "none" {
		t.Fatalf("unexpected manifest role metadata: %+v", manifest)
	}
	if manifest.DirectToolCount != 1 || len(manifest.Segments) == 0 {
		t.Fatalf("unexpected manifest tools/segments: direct=%d segs=%d", manifest.DirectToolCount, len(manifest.Segments))
	}

	// 切换为 PersonaPolicy="none"：验证同时抑制 Tone。
	curRole = &agent.RoleBinding{
		ID:            "no-persona-role",
		Duty:          "MINIMAL_DUTY",
		PersonaPolicy: "none",
		MemoryAccess:  "read",
	}
	model.replyFn = nil
	_, err = h.RunTurn(ctx, model, agent.TurnRequest{
		SessionID: sum.ID,
		Text:      "second turn",
		Scope:     workspace.Scope{CWD: cwd},
		Prompt:    agent.PromptConfig{CustomInstructions: "USER_CUSTOM_INSTRUCTIONS_TEXT", Tone: prompt.ToneHumorous},
	}, agent.TurnCallbacks{})
	if err != nil {
		t.Fatalf("second turn failed: %v", err)
	}
	sysNone := model.systems[len(model.systems)-1]
	if strings.Contains(sysNone, "USER_PERSONA_IDENTITY_TEXT") || strings.Contains(sysNone, "USER_CUSTOM_INSTRUCTIONS_TEXT") || strings.Contains(strings.ToLower(sysNone), "humor") {
		t.Fatalf("PersonaPolicy=none must suppress persona, custom instructions, and tone:\n%s", sysNone)
	}
	if !strings.Contains(sysNone, "FORBIDDEN_MEMORY_TEXT") {
		t.Fatalf("MemoryAccess=read must allow read-only S3 memory segment:\n%s", sysNone)
	}
}

func TestChoiceCardPersistenceAndStructuredOutcomeReply(t *testing.T) {
	ctx := context.Background()
	st, err := session.Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	sum, err := st.CreateWithOptions(ctx, session.CreateOptions{CWD: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}

	k := agent.NewKernel(st, agent.NewRegistry())
	k.SetPresetStore(prompt.NewPresetStore(t.TempDir(), nil))
	h := NewDefaultHarness(k)

	choiceText := "已给出两个方案。\n```choices\n" +
		`{"summary":"对比完毕","question":"下一步选哪项？","options":[{"label":"方案一","send":"执行方案一","recommended":true},{"label":"方案二","send":"执行方案二"}]}` +
		"\n```"
	model := &roleCaptureRichModel{
		replyFn: func(callIdx int, _ []llm.Message, _ llm.StreamOptions) (llm.Message, error) {
			if callIdx == 0 {
				return llm.Message{Role: llm.RoleAssistant, StopReason: llm.StopDone, Content: []llm.Content{{Type: "text", Text: choiceText}}}, nil
			}
			return llm.Message{Role: llm.RoleAssistant, StopReason: llm.StopDone, Content: []llm.Content{{Type: "text", Text: "收到，按方案二执行。"}}}, nil
		},
	}

	res1, err := h.RunTurn(ctx, model, agent.TurnRequest{
		SessionID: sum.ID,
		Text:      "帮我对比方案",
		Scope:     workspace.Scope{CWD: sum.CWD},
	}, agent.TurnCallbacks{})
	if err != nil {
		t.Fatalf("turn 1 failed: %v", err)
	}
	if res1.InteractionCard == nil || res1.InteractionCard.CardID == "" || len(res1.InteractionCard.Options) != 2 {
		t.Fatalf("expected InteractionCard persisted and returned on TurnResult, got %+v", res1.InteractionCard)
	}

	// 第二轮附带结构化 OutcomeReply{CardID, OptionID} 点击第二个选项。
	picked := &session.RecordOutcomeReply{
		CardID:   res1.InteractionCard.CardID,
		OptionID: res1.InteractionCard.Options[1].OptionID,
	}
	if _, err := h.RunTurn(ctx, model, agent.TurnRequest{
		SessionID:    sum.ID,
		Text:         res1.InteractionCard.Options[1].Send,
		OutcomeReply: picked,
		Scope:        workspace.Scope{CWD: sum.CWD},
	}, agent.TurnCallbacks{}); err != nil {
		t.Fatalf("turn 2 failed: %v", err)
	}

	recs, err := st.Records(ctx, sum.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) < 4 {
		t.Fatalf("expected >=4 persisted records, got %d", len(recs))
	}
	cardBlock, ok := workflow.ChoicesBlockFromCard(recs[1].InteractionCard)
	if !ok {
		t.Fatalf("expected assistant record[1] to persist InteractionCard, got %+v", recs[1].InteractionCard)
	}
	if recs[2].OutcomeReply == nil || *recs[2].OutcomeReply != *picked {
		t.Fatalf("expected user record[2] to persist OutcomeReply %+v, got %+v", picked, recs[2].OutcomeReply)
	}
	out, idx := workflow.ResolveChoiceOutcome(cardBlock, []workflow.ChoiceFollowupTurn{{
		Text:         recs[2].Message.Text(),
		OutcomeReply: recs[2].OutcomeReply,
	}})
	if out != workflow.ChoicePicked || idx != 1 {
		t.Fatalf("expected ChoicePicked idx=1 from persisted records, got out=%v idx=%d", out, idx)
	}
}

func TestSubmitPlanHandoffFailureTerminatesSourceSession(t *testing.T) {
	ctx := context.Background()
	st, err := session.Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	cwd := t.TempDir()
	sum, err := st.CreateWithOptions(ctx, session.CreateOptions{CWD: cwd})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.UpdateContext(ctx, sum.ID, func(cur *session.ContextRecord) { cur.PlanMode = true }); err != nil {
		t.Fatal(err)
	}

	reg := agent.NewRegistry()
	tools.RegisterBuiltins(reg)
	k := agent.NewKernel(st, reg)
	k.SetPresetStore(prompt.NewPresetStore(t.TempDir(), nil))
	h := NewDefaultHarness(k)

	planInput := json.RawMessage(`{"title":"重构计划","goal":"完成解耦","steps":[{"id":"s1","title":"实施核心改动"}]}`)
	model := &roleCaptureRichModel{
		replyFn: func(callIdx int, _ []llm.Message, _ llm.StreamOptions) (llm.Message, error) {
			if callIdx > 0 {
				t.Errorf("model must NOT be called again after submit_plan handoff failure (callIdx=%d)", callIdx)
			}
			return llm.Message{
				Role:       llm.RoleAssistant,
				StopReason: llm.StopToolUse,
				Content:    []llm.Content{{Type: "tool_use", ID: "plan-call-1", Name: "submit_plan", Input: planInput}},
			}, nil
		},
	}

	res, err := h.RunTurn(ctx, model, agent.TurnRequest{
		SessionID: sum.ID,
		Text:      "制定重构计划",
		Scope:     workspace.Scope{CWD: cwd, ScratchDirs: []string{t.TempDir()}},
		Prompt:    agent.PromptConfig{ReadOnly: true, ScratchDir: t.TempDir()},
		HumanRequester: func(_ context.Context, _ workflow.HumanRequest) (workflow.HumanResponse, error) {
			raw, _ := json.Marshal(workflow.PlanReply{Accept: true, Action: workflow.PlanDecisionApprove, Handoff: true})
			return workflow.HumanResponse{Payload: raw}, nil
		},
		LaunchPlanSession: func(_ context.Context, _ workflow.PlanHandoffRequest) (string, error) {
			return "", errors.New("handoff engine offline")
		},
	}, agent.TurnCallbacks{})
	if err != nil {
		t.Fatalf("handoff failure should terminate source session cleanly, got err=%v", err)
	}
	if res.Stop.Reason != session.StopReasonDone {
		t.Fatalf("expected source session terminal StopReasonDone, got %+v", res.Stop)
	}
	if model.calls != 1 {
		t.Fatalf("source session must stop immediately after handoff failure without continuing, model.calls=%d", model.calls)
	}
}

func TestCompactionAbortsOnConcurrentPrivacyRevocation(t *testing.T) {
	ctx := context.Background()
	st, err := session.Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	sum, err := st.CreateWithOptions(ctx, session.CreateOptions{CWD: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	baseTS := time.Now().UnixMilli()
	for i := 0; i < 12; i++ {
		role := llm.RoleUser
		if i%2 == 1 {
			role = llm.RoleAssistant
		}
		_, _ = st.AppendReturningSeq(ctx, sum.ID, llm.Message{
			Role:      role,
			Content:   []llm.Content{{Type: "text", Text: strings.Repeat("历史内容片段 ", 80)}},
			Timestamp: baseTS + int64(i*1000),
		})
	}

	k := agent.NewKernel(st, agent.NewRegistry())
	h := NewDefaultHarness(k)

	// 在压缩摘要模型调用期间并发撤销隐私（递增 RevocationGen）：AppendCompactionAtomic 必须拒绝提交过期摘要。
	revokeModel := &roleCaptureRichModel{
		replyFn: func(_ int, _ []llm.Message, _ llm.StreamOptions) (llm.Message, error) {
			if err := k.RevokeSessionPrivacy(ctx, sum.ID, nil, ""); err != nil {
				return llm.Message{}, err
			}
			return llm.Message{
				Role:       llm.RoleAssistant,
				StopReason: llm.StopDone,
				Content:    []llm.Content{{Type: "text", Text: "<task-context>stale summary containing deleted memory</task-context>"}},
			}, nil
		},
	}

	_, err = h.Compact(ctx, revokeModel, CompactOptions{
		SessionID:    sum.ID,
		WindowTokens: 4000,
		Manual:       true,
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected compaction aborted with context.Canceled on concurrent RevocationGen bump, got err=%v", err)
	}
	rec, err := st.Context(ctx, sum.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(rec.Compactions) != 0 {
		t.Fatalf("stale compaction must NOT persist after concurrent privacy revocation, got %d compactions", len(rec.Compactions))
	}
}

func TestMemoryLastPromptedAcceptOnlyAndResourceReadAuth(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	cwd := t.TempDir()
	st, err := session.Open(ctx, filepath.Join(dataDir, "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	sum, err := st.CreateWithOptions(ctx, session.CreateOptions{CWD: cwd})
	if err != nil {
		t.Fatal(err)
	}

	memStore := memory.NewStore(dataDir, nil)
	if _, err := memStore.AddUserEntry("Prefer minimal idiomatic Go interfaces."); err != nil {
		t.Fatal(err)
	}
	bundle := &ext.Bundle{Memory: memStore, DataDir: dataDir}

	reg := agent.NewRegistry()
	tools.RegisterBuiltins(reg)
	ext.RegisterTools(reg, bundle)
	ext.RegisterHooks(reg, bundle)

	k := agent.NewKernel(st, reg)
	k.SetPresetStore(prompt.NewPresetStore(t.TempDir(), nil))
	k.SetScratchManager(scratch.NewManager(t.TempDir()))
	if err := ext.RegisterResources(k.ResourceRouter(), bundle, cwd, nil); err != nil {
		t.Fatalf("RegisterResources: %v", err)
	}
	ext.BindAgentLifecycle(k, bundle)

	// 1. 纯编译预览（BuildTurnContext）绝不推进 LastPromptedAt。
	preview := ext.BuildTurnContext(bundle, sum.ID, cwd)
	if len(preview.PromptedMemoryIDs) == 0 {
		t.Fatal("expected prompted memory IDs in preview")
	}
	entries, err := memStore.ListEntries(ctx, cwd, memory.EntryFilter{Scope: memory.ScopeUser})
	if err != nil || len(entries) == 0 {
		t.Fatalf("ListEntries failed: err=%v entries=%v", err, entries)
	}
	if entries[0].LastPromptedAt != 0 {
		t.Fatalf("preview/compile must NEVER mutate LastPromptedAt, got %d", entries[0].LastPromptedAt)
	}

	// 2. 失败的模型请求（未受理）绝不推进 LastPromptedAt。
	h := NewDefaultHarness(k)
	failModel := &roleCaptureRichModel{
		replyFn: func(_ int, _ []llm.Message, _ llm.StreamOptions) (llm.Message, error) {
			return llm.Message{}, errors.New("upstream 503")
		},
	}
	if _, err := h.RunTurn(ctx, failModel, agent.TurnRequest{
		SessionID: sum.ID,
		Text:      "will fail",
		Scope:     workspace.Scope{CWD: cwd},
	}, agent.TurnCallbacks{}); err == nil {
		t.Fatal("expected upstream error")
	}
	entries, _ = memStore.ListEntries(ctx, cwd, memory.EntryFilter{Scope: memory.ScopeUser})
	if entries[0].LastPromptedAt != 0 {
		t.Fatalf("rejected/failed model request must NEVER mutate LastPromptedAt, got %d", entries[0].LastPromptedAt)
	}

	// 3. 真实被模型受理的请求：Step 9 推进 LastPromptedAt > 0。
	okModel := &roleCaptureRichModel{}
	if _, err := h.RunTurn(ctx, okModel, agent.TurnRequest{
		SessionID: sum.ID,
		Text:      "accepted turn",
		Scope:     workspace.Scope{CWD: cwd},
	}, agent.TurnCallbacks{}); err != nil {
		t.Fatalf("accepted turn failed: %v", err)
	}
	entries, _ = memStore.ListEntries(ctx, cwd, memory.EntryFilter{Scope: memory.ScopeUser})
	if entries[0].LastPromptedAt == 0 {
		t.Fatal("accepted turn must advance LastPromptedAt via OnStepAccepted")
	}

	// 4. 验证 read 工具经 resourceAuthScope 访问 memory://user 时正确强制 Role.MemoryAccess。
	readTool, ok := reg.Lookup("read")
	if !ok {
		t.Fatal("missing builtin read tool")
	}
	perm := agent.PermissionAsk
	req := agent.TurnRequest{SessionID: sum.ID, Scope: workspace.Scope{CWD: cwd}}
	tcAllow := k.NewTurnToolContext(ctx, &req, &perm, false, true)
	tcAllow.Role = &agent.RoleBinding{ID: "reader", MemoryAccess: "read"}
	outAllow := readTool.Execute(ctx, tcAllow, json.RawMessage(`{"path":"memory://user"}`))
	if outAllow.IsError || !strings.Contains(outAllow.Content, "Prefer minimal idiomatic Go interfaces.") {
		t.Fatalf("MemoryAccess=read should read memory://user, got err=%v content=%q", outAllow.IsError, outAllow.Content)
	}

	tcDeny := k.NewTurnToolContext(ctx, &req, &perm, false, true)
	tcDeny.Role = &agent.RoleBinding{ID: "blocked", MemoryAccess: "none"}
	outDeny := readTool.Execute(ctx, tcDeny, json.RawMessage(`{"path":"memory://user"}`))
	if !outDeny.IsError {
		t.Fatalf("MemoryAccess=none must deny memory://user read, got %q", outDeny.Content)
	}
}

func TestForkCompactionHonorsRolePersonaPolicy(t *testing.T) {
	ctx := context.Background()
	st, err := session.Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	cwd := t.TempDir()
	sum, err := st.CreateWithOptions(ctx, session.CreateOptions{CWD: cwd})
	if err != nil {
		t.Fatal(err)
	}
	baseTS := time.Now().UnixMilli()
	for i := 0; i < 12; i++ {
		role := llm.RoleUser
		if i%2 == 1 {
			role = llm.RoleAssistant
		}
		_, _ = st.AppendReturningSeq(ctx, sum.ID, llm.Message{
			Role:      role,
			Content:   []llm.Content{{Type: "text", Text: strings.Repeat("历史记录正文 ", 70)}},
			Timestamp: baseTS + int64(i*1000),
		})
	}

	presets := prompt.NewPresetStore(t.TempDir(), nil)
	custom, err := presets.Save(prompt.SavePresetInput{
		Name:       "UserPersonaForFork",
		Identity:   "USER_GLOBAL_PERSONA_FOR_FORK",
		Guidelines: "USER_GLOBAL_GUIDELINE_FOR_FORK",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := presets.Select(custom.ID); err != nil {
		t.Fatal(err)
	}

	k := agent.NewKernel(st, agent.NewRegistry())
	k.SetPresetStore(presets)
	k.SetRoleResolver(func(sid string) *agent.RoleBinding {
		if sid != sum.ID {
			return nil
		}
		return &agent.RoleBinding{
			ID:            "fork-role",
			Duty:          "FORK_COMPACTION_ROLE_DUTY",
			PersonaPolicy: "replace",
		}
	})
	h := NewDefaultHarness(k)

	capModel := &roleCaptureRichModel{
		replyFn: func(_ int, _ []llm.Message, _ llm.StreamOptions) (llm.Message, error) {
			return llm.Message{
				Role:       llm.RoleAssistant,
				StopReason: llm.StopDone,
				Content:    []llm.Content{{Type: "text", Text: "<task-context>compact summary ok</task-context>"}},
			}, nil
		},
	}

	// 传入刚发生请求的 LastReqAt 触发 L1 热缓存分叉压缩路径，核验系统段尊重 Role.PersonaPolicy=replace。
	res, err := h.Compact(ctx, capModel, CompactOptions{
		SessionID:    sum.ID,
		WindowTokens: 4000,
		Manual:       true,
		LastReqAt:    time.Now(),
	})
	if err != nil || !res.Compacted {
		t.Fatalf("expected fork compaction succeeded, compacted=%v err=%v", res.Compacted, err)
	}
	if len(capModel.systems) == 0 {
		t.Fatal("expected compaction model to be invoked")
	}
	sys := capModel.systems[0]
	if strings.Contains(sys, "USER_GLOBAL_PERSONA_FOR_FORK") {
		t.Fatalf("fork compaction must suppress global user persona under PersonaPolicy=replace:\n%s", sys)
	}
	if !strings.Contains(sys, "FORK_COMPACTION_ROLE_DUTY") {
		t.Fatalf("fork compaction must include bound role duty:\n%s", sys)
	}
}

func TestResourceSchemesFilteredByAuthorizeSchemeAndPrefixBudgetTrimsS3(t *testing.T) {
	ctx := context.Background()
	st, err := session.Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	cwd := t.TempDir()

	normalSum, err := st.CreateWithOptions(ctx, session.CreateOptions{CWD: cwd, Title: "normal"})
	if err != nil {
		t.Fatal(err)
	}
	isolatedSum, err := st.CreateWithOptions(ctx, session.CreateOptions{CWD: cwd, Title: "isolated", IsolatedContext: true})
	if err != nil {
		t.Fatal(err)
	}
	noMemRoleSum, err := st.CreateWithOptions(ctx, session.CreateOptions{CWD: cwd, Title: "nomem-role"})
	if err != nil {
		t.Fatal(err)
	}

	reg := agent.NewRegistry()
	reg.RegisterHook(agent.Hook{
		Name: "large-s3-hook",
		PromptHook: dynamicSectionFuncHook{
			fn: func(agent.PromptHookContext) []prompt.Section {
				return []prompt.Section{{
					ID:       "large-s3-dump",
					Category: "plugin",
					Text:     strings.Repeat("OVERSIZED_S3_LINE\n", 1200),
				}}
			},
		},
	})

	bundle, err := ext.NewBundle(ext.BundleConfig{
		DataDir:                   t.TempDir(),
		DisableIdleSummarizerLoop: true,
	})
	if err != nil {
		t.Fatalf("ext.NewBundle: %v", err)
	}
	defer func() { _ = bundle.Close(context.Background()) }()
	k := agent.NewKernel(st, reg)
	k.SetPresetStore(prompt.NewPresetStore(t.TempDir(), nil))
	k.SetScratchManager(scratch.NewManager(t.TempDir()))
	if err := ext.RegisterResources(k.ResourceRouter(), bundle, cwd, nil); err != nil {
		t.Fatalf("RegisterResources: %v", err)
	}
	ext.BindAgentLifecycle(k, bundle)
	k.SetRoleResolver(func(sid string) *agent.RoleBinding {
		if sid == noMemRoleSum.ID {
			return &agent.RoleBinding{ID: "no-mem", Duty: "UNIQUE_NO_MEM_DUTY", MemoryAccess: "none"}
		}
		return nil
	})
	h := NewDefaultHarness(k)

	// 1. 正常会话（MemoryEnabled=true）：S2 resources 应宣告 memory:// 与 scratch://。
	normalPrep := h.prepareStepContext(
		ctx,
		agent.TurnRequest{SessionID: normalSum.ID, Scope: workspace.Scope{CWD: cwd}},
		agent.PermissionAuto, true, nil, nil, nil, reg.Hooks(), "", time.Now(),
	)
	if !strings.Contains(normalPrep.System, "`memory://`") || !strings.Contains(normalPrep.System, "`scratch://`") {
		t.Fatalf("normal authorized session should advertise memory:// and scratch:// in S2:\n%s", normalPrep.System)
	}

	// 2. 隔离会话：S2 resources 绝不可宣告 memory://（但仍保留 scratch://）。
	isoPrep := h.prepareStepContext(
		ctx,
		agent.TurnRequest{SessionID: isolatedSum.ID, Scope: workspace.Scope{CWD: cwd}},
		agent.PermissionAuto, true, nil, nil, nil, reg.Hooks(), "", time.Now(),
	)
	if strings.Contains(isoPrep.System, "`memory://`") || !strings.Contains(isoPrep.System, "`scratch://`") {
		t.Fatalf("isolated session must filter memory:// out of S2 resources while keeping scratch://:\n%s", isoPrep.System)
	}

	// 3. Role.MemoryAccess=none 会话：S2 resources 绝不可宣告 memory://，且角色职责仅出现一次。
	noMemPrep := h.prepareStepContext(
		ctx,
		agent.TurnRequest{SessionID: noMemRoleSum.ID, Scope: workspace.Scope{CWD: cwd}},
		agent.PermissionAuto, true, nil, nil, nil, reg.Hooks(), "", time.Now(),
	)
	if strings.Contains(noMemPrep.System, "`memory://`") {
		t.Fatalf("MemoryAccess=none role must filter memory:// out of S2 resources:\n%s", noMemPrep.System)
	}
	if cnt := strings.Count(noMemPrep.System, "UNIQUE_NO_MEM_DUTY"); cnt != 1 {
		t.Fatalf("bound role duty must appear exactly once in compiled system prompt, got %d", cnt)
	}

	// 4. 小窗口（WindowTokens=4096）配合超大 S3 段：必须触发编码前预算裁剪并写入 ContextManifest.TrimmedSegmentIDs。
	smallPrep := h.prepareStepContext(
		ctx,
		agent.TurnRequest{SessionID: normalSum.ID, WindowTokens: 4096, Scope: workspace.Scope{CWD: cwd}},
		agent.PermissionAuto, true, nil, nil, nil, reg.Hooks(), "", time.Now(),
	)
	if !strings.Contains(smallPrep.System, "Instruction Priority Charter") {
		t.Fatalf("P0 charter must survive pre-encode prefix budget trimming")
	}
	manifest, ok := k.ContextManifest(normalSum.ID)
	if !ok || !slices.Contains(manifest.TrimmedSegmentIDs, "large-s3-dump") {
		t.Fatalf("expected small WindowTokens to trim overflowing S3 segment and record TrimmedSegmentIDs, ok=%v trimmed=%+v", ok, manifest.TrimmedSegmentIDs)
	}
}
