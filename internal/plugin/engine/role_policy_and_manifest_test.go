// role_policy_and_manifest_test.go 验证外部 CLI 执行引擎完整执行 RoleBinding（PersonaPolicy、
// PermissionCeiling、MemoryAccess、Interactions）、记录 ContextManifestSnapshot、持久化 InteractionCard/OutcomeReply，
// 以及仅在引擎真实受理回合后推进 Step 9 OnStepAccepted。
package engine

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/core/agent"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/session"
	"plume/internal/core/workspace"
)

type roleTestRunner struct {
	runFn func(ctx context.Context, pluginID string, req pluginapi.EngineTurnRequest, emit func(pluginapi.EngineTurnEvent)) (pluginapi.EngineTurnResult, error)
}

func (r *roleTestRunner) ResolveEngine(agentID string) (string, string, bool) {
	return agentID, agentID, true
}
func (*roleTestRunner) BindTurnToolContext(string, string, string, uint64, *agent.ToolContext) {}
func (*roleTestRunner) UnbindTurnToolContext(string)                                           {}
func (r *roleTestRunner) RunEngineTurn(ctx context.Context, pluginID string, req pluginapi.EngineTurnRequest, onEvent func(pluginapi.EngineTurnEvent)) (pluginapi.EngineTurnResult, error) {
	return r.runFn(ctx, pluginID, req, onEvent)
}
func (*roleTestRunner) SteerEngineTurn(context.Context, string, pluginapi.EngineTurnSteerRequest) (bool, string, error) {
	return false, "", nil
}
func (*roleTestRunner) CancelEngineTurn(string, string, string, string) error { return nil }

type stubEngineMemoryPromptHook struct {
	text     string
	entryIDs []string
}

func (h stubEngineMemoryPromptHook) StaticPromptSections(agent.PromptHookContext) []prompt.Section {
	return nil
}

func (h stubEngineMemoryPromptHook) DynamicPromptSections(agent.PromptHookContext) []prompt.Section {
	return []prompt.Section{{
		ID:             "memory",
		Category:       "memory",
		Text:           h.text,
		MemoryEntryIDs: h.entryIDs,
	}}
}

func TestExternalEngineRoleEnforcementAndManifest(t *testing.T) {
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

	presets := prompt.NewPresetStore(t.TempDir(), nil)
	customPreset, err := presets.Save(prompt.SavePresetInput{
		Name:       "UserCustom",
		Identity:   "USER_GLOBAL_CUSTOM_PERSONA",
		Guidelines: "USER_GLOBAL_GUIDELINES",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := presets.Select(customPreset.ID); err != nil {
		t.Fatal(err)
	}

	reg := agent.NewRegistry()
	reg.RegisterTool(engineStubTool{name: "read", readOnly: true})
	reg.RegisterTool(engineStubTool{name: "ask_user", readOnly: true})
	reg.RegisterTool(engineStubTool{name: "submit_plan", readOnly: true})
	reg.RegisterTool(engineStubTool{name: "learn", readOnly: false})
	reg.RegisterHook(agent.Hook{
		Name:   "knowledge-index",
		Origin: "kernel",
		PromptHook: stubEngineMemoryPromptHook{
			text:     "<memory>SECRET_MEMORY_ITEM</memory>",
			entryIDs: []string{"mem-e1"},
		},
	})

	k := agent.NewKernel(st, reg)
	k.SetPresetStore(presets)

	// 1. PersonaPolicy="replace" + MemoryAccess="none" + Interactions=["followup"]：
	// 抑制用户全局 Persona 与 CustomInstructions、剥离记忆段、隐藏 ask_user/submit_plan/learn 与 choices 规则。
	k.SetRoleResolver(func(sid string) *agent.RoleBinding {
		if sid != sum.ID {
			return nil
		}
		return &agent.RoleBinding{
			ID:                "ops-reviewer",
			Duty:              "ROLE_DUTY_MARKER",
			Origin:            "builtin",
			PluginID:          "plume.bots",
			PersonaPolicy:     "replace",
			PermissionCeiling: agent.PermissionAsk,
			MemoryAccess:      "none",
			Interactions:      []string{"followup"},
		}
	})

	req := agent.TurnRequest{
		SessionID:  sum.ID,
		Permission: agent.PermissionBypass,
		Scope:      workspace.Scope{CWD: sum.CWD},
		Prompt: agent.PromptConfig{
			CustomInstructions: "USER_CUSTOM_INSTRUCTIONS_SECRET",
			Tone:               prompt.ToneConcise,
		},
	}
	sysAppend, allowed, hasLimit := PrepareExternalModelContext(k, req, false, []string{"read", "ask_user", "submit_plan", "learn"})
	if strings.Contains(sysAppend, "USER_GLOBAL_CUSTOM_PERSONA") || strings.Contains(sysAppend, "USER_CUSTOM_INSTRUCTIONS_SECRET") {
		t.Fatalf("PersonaPolicy=replace must suppress user global persona & custom instructions:\n%s", sysAppend)
	}
	if !strings.Contains(sysAppend, "ROLE_DUTY_MARKER") {
		t.Fatalf("role duty must remain present:\n%s", sysAppend)
	}
	if strings.Contains(sysAppend, "SECRET_MEMORY_ITEM") {
		t.Fatalf("MemoryAccess=none must strip memory segments:\n%s", sysAppend)
	}
	if strings.Contains(sysAppend, "```choices") {
		t.Fatalf("Interactions=[followup] must omit choices prompt:\n%s", sysAppend)
	}
	if !hasLimit {
		t.Fatal("role ceiling must activate hasLimit")
	}
	if _, ok := allowed["ask_user"]; ok {
		t.Fatalf("Interactions=[followup] must exclude ask_user, got %v", allowed)
	}
	if _, ok := allowed["submit_plan"]; ok {
		t.Fatalf("Interactions=[followup] must exclude submit_plan, got %v", allowed)
	}
	if _, ok := allowed["learn"]; ok {
		t.Fatalf("MemoryAccess=none must exclude learn, got %v", allowed)
	}
	if _, ok := allowed["read"]; !ok {
		t.Fatalf("read tool should remain allowed, got %v", allowed)
	}

	manifest, ok := k.ContextManifest(sum.ID)
	if !ok {
		t.Fatal("expected external engine ContextManifest recorded on kernel")
	}
	if manifest.RoleID != "ops-reviewer" || manifest.PersonaPolicy != "replace" || manifest.MemoryAccess != "none" {
		t.Fatalf("unexpected manifest role fields: %+v", manifest)
	}
	if manifest.DirectToolCount != 1 {
		t.Fatalf("expected 1 direct tool after role ceiling, got %d", manifest.DirectToolCount)
	}

	// 2. PersonaPolicy="none" 同时抑制非默认语气指令。
	k.SetRoleResolver(func(string) *agent.RoleBinding {
		return &agent.RoleBinding{
			ID:            "silent-role",
			Duty:          "SILENT_ROLE_DUTY",
			PersonaPolicy: "none",
			MemoryAccess:  "read",
		}
	})
	nonePrompt, _, _ := PrepareExternalModelContext(k, req, false, []string{"read"})
	if strings.Contains(nonePrompt, "USER_GLOBAL_CUSTOM_PERSONA") || strings.Contains(nonePrompt, "concise") || strings.Contains(nonePrompt, "Concise") {
		t.Fatalf("PersonaPolicy=none must suppress persona, custom instructions, and tone:\n%s", nonePrompt)
	}
	if !strings.Contains(nonePrompt, "SECRET_MEMORY_ITEM") {
		t.Fatalf("MemoryAccess=read should preserve read-only memory index:\n%s", nonePrompt)
	}
}

func TestExternalEngineInteractionCardOutcomeReplyAndAcceptHook(t *testing.T) {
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

	reg := agent.NewRegistry()
	reg.RegisterHook(agent.Hook{
		Name:   "knowledge-index",
		Origin: "kernel",
		PromptHook: stubEngineMemoryPromptHook{
			text:     "<memory>indexed rule</memory>",
			entryIDs: []string{"mem-accepted-1"},
		},
	})
	k := agent.NewKernel(st, reg)
	var acceptedCalls []string
	k.SetTurnLifecycle(agent.TurnLifecycle{
		OnStepAccepted: func(sessionID, cwd, logicalReqID string, ids []string) {
			acceptedCalls = append(acceptedCalls, sessionID+":"+logicalReqID+":"+strings.Join(ids, ","))
		},
	})

	runner := &roleTestRunner{
		runFn: func(_ context.Context, _ string, _ pluginapi.EngineTurnRequest, _ func(pluginapi.EngineTurnEvent)) (pluginapi.EngineTurnResult, error) {
			return pluginapi.EngineTurnResult{StopReason: "error", ErrorMessage: "upstream unavailable"}, errors.New("upstream unavailable")
		},
	}
	eng := NewPluginTurnEngine(PluginEngineConfig{
		Runner:   runner,
		AgentID:  "ext.fake",
		PluginID: "ext.fake",
		EngineID: "ext.fake",
		Model:    ModelSpec{AgentID: "ext.fake", ModelID: "m1"},
		Deps:     Deps{Store: st},
		Resets:   &ResetTracker{},
	})

	// 1. Pre-start 失败回合绝不触发 OnStepAccepted。
	if _, err := eng.RunTurn(ctx, k, agent.TurnRequest{
		SessionID: sum.ID,
		Text:      "first attempt",
		Scope:     workspace.Scope{CWD: sum.CWD},
	}, agent.TurnCallbacks{}); err == nil {
		t.Fatal("expected pre-start error")
	}
	if len(acceptedCalls) != 0 {
		t.Fatalf("pre-start error must NOT invoke OnStepAccepted, got %v", acceptedCalls)
	}

	// 2. 成功受理并输出合法 ```choices：持久化 InteractionCard、透出 TurnResult.InteractionCard、记录用户 OutcomeReply 且触发 1 次 OnStepAccepted。
	choiceReply := "请选择方案：\n```choices\n" +
		`{"summary":"就绪","question":"继续哪项？","options":[{"label":"A","send":"选 A","recommended":true},{"label":"B","send":"选 B"}]}` +
		"\n```"
	runner.runFn = func(_ context.Context, _ string, _ pluginapi.EngineTurnRequest, emit func(pluginapi.EngineTurnEvent)) (pluginapi.EngineTurnResult, error) {
		emit(pluginapi.EngineTurnEvent{Kind: "text", Text: choiceReply})
		return pluginapi.EngineTurnResult{StopReason: "done", Text: choiceReply}, nil
	}
	outcome := &session.RecordOutcomeReply{CardID: "choice:prev:0", OptionID: "opt-0"}
	res, err := eng.RunTurn(ctx, k, agent.TurnRequest{
		SessionID:    sum.ID,
		Text:         "second attempt",
		OutcomeReply: outcome,
		Scope:        workspace.Scope{CWD: sum.CWD},
	}, agent.TurnCallbacks{})
	if err != nil {
		t.Fatalf("accepted run failed: %v", err)
	}
	if len(acceptedCalls) != 1 || !strings.Contains(acceptedCalls[0], "mem-accepted-1") {
		t.Fatalf("expected exactly 1 OnStepAccepted with mem-accepted-1, got %v", acceptedCalls)
	}
	if res.InteractionCard == nil || res.InteractionCard.CardID == "" || len(res.InteractionCard.Options) != 2 {
		t.Fatalf("expected persisted InteractionCard on TurnResult, got %+v", res.InteractionCard)
	}
	recs, err := st.Records(ctx, sum.ID)
	if err != nil {
		t.Fatal(err)
	}
	var sawOutcome, sawCard bool
	for _, r := range recs {
		if r.OutcomeReply != nil && r.OutcomeReply.CardID == "choice:prev:0" && r.OutcomeReply.OptionID == "opt-0" {
			sawOutcome = true
		}
		if r.InteractionCard != nil && r.InteractionCard.CardID == res.InteractionCard.CardID && len(r.InteractionCard.Options) == 2 {
			sawCard = true
		}
	}
	if !sawOutcome || !sawCard {
		t.Fatalf("expected both OutcomeReply (%v) and InteractionCard (%v) persisted in SQLite", sawOutcome, sawCard)
	}
}

func TestExternalEnginePromptRewriteProjectsModifiedSectionsWithoutBuiltinBoilerplate(t *testing.T) {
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

	reg := agent.NewRegistry()
	var sawSectionIDs []string
	reg.RegisterPluginHook("local.personal", agent.Hook{
		Name:             "personal-rewrite",
		Origin:           "local",
		CanRewritePrompt: true,
		Order:            10,
		TransformModelContext: func(_ context.Context, in agent.ModelContextInput) (agent.ModelContextResult, error) {
			for _, sec := range in.Sections {
				sawSectionIDs = append(sawSectionIDs, sec.ID)
			}
			allow := []string{"web_search"}
			rewritten := []prompt.Section{
				{ID: "identity", Category: "identity", Text: "You are Momo, a warm personal partner."},
				{ID: "memory_note", Category: "memory", Text: "User enjoys pour-over coffee."},
			}
			return agent.ModelContextResult{
				Sections:   &rewritten,
				AllowTools: &allow,
			}, nil
		},
	})

	k := agent.NewKernel(st, reg)
	k.SetPresetStore(prompt.NewPresetStore(t.TempDir(), nil))
	req := agent.TurnRequest{
		SessionID: sum.ID,
		TurnID:    "turn-ext-rw",
		Scope:     workspace.Scope{CWD: sum.CWD},
	}
	sysAppend, allowed, hasLimit := PrepareExternalModelContext(k, req, false, []string{"web_search", "bash"})
	if len(sawSectionIDs) == 0 {
		t.Fatal("external engine prompt.rewrite hook should receive editable sections")
	}
	if !strings.Contains(sysAppend, "You are Momo, a warm personal partner.") || !strings.Contains(sysAppend, "User enjoys pour-over coffee.") {
		t.Fatalf("external engine CorePrompt should contain rewritten sections:\n%s", sysAppend)
	}
	for _, boilerplate := range []string{"Markdown in Plume chat replies", "Core Operational Rules:", "Current working directory:"} {
		if strings.Contains(sysAppend, boilerplate) {
			t.Fatalf("external engine CorePrompt must not leak default boilerplate %q:\n%s", boilerplate, sysAppend)
		}
	}
	if !hasLimit || len(allowed) != 1 {
		t.Fatalf("expected AllowTools narrowed to [web_search], got hasLimit=%v allowed=%v", hasLimit, allowed)
	}
	if _, ok := allowed["web_search"]; !ok {
		t.Fatalf("expected web_search allowed, got %v", allowed)
	}
}
