// prompt.go 组装系统提示词 8 段内容并驱动 sessions.context 的首轮冻结、跨轮 <system-update> 增量与 <env> 日期外置。
package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"plume/internal/core/agent/compaction"
	"plume/internal/core/agent/guard"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/llm"
	"plume/internal/core/session"
)

// PromptConfig 承载单轮对话所需的个性化、预设继承、临时目录与环境信息。
type PromptConfig struct {
	Tone               prompt.Tone
	CustomInstructions string
	ScratchDir         string
	ModelName          string
	ReadOnly           bool
	Shell              *prompt.ShellInfo
	ParentID           string
	IsSubsession       bool
	IsSidechat         bool
}

// BuildSystemPrompt 构造不带日期的 8 段基础系统提示词并拼入已注册钩子的附加段落（兼容既有直接调用）。
func BuildSystemPrompt(cwd string, extraRoots []string, mode PermissionMode, hasTools bool, hooks []Hook) string {
	persona, _ := prompt.BuiltinPersona("general")
	sh := prompt.DefaultShellInfo()
	var toolMetas []prompt.ToolMeta
	if hasTools {
		toolMetas = []prompt.ToolMeta{
			{Name: "read", Kind: prompt.ToolKindView, Builtin: true},
			{Name: "write", Kind: prompt.ToolKindCreate, Builtin: true},
			{Name: "edit", Kind: prompt.ToolKindModify, Builtin: true},
			{Name: "bash", Kind: prompt.ToolKindCommand, Builtin: true},
		}
	}
	sections := prompt.BuildSections(prompt.SystemPromptInput{
		CWD:                 cwd,
		ProjectRoots:        extraRoots,
		Shell:               &sh,
		Tools:               toolMetas,
		PermissionMode:      string(NormalizePermissionMode(mode)),
		IsGitRepo:           prompt.FindRepoRoot(cwd) != "",
		IsolatedWorktree:    prompt.IsIsolatedWorktree(cwd),
		ProjectInstructions: prompt.LoadProjectInstructions(cwd),
		Tone:                prompt.ToneFriendly,
		Persona:             persona,
	})
	sections = appendHookPromptSections(sections, cwd, extraRoots, hooks)
	return prompt.JoinSections(sections)
}

func appendHookPromptSections(sections []prompt.Section, cwd string, extraRoots []string, hooks []Hook) []prompt.Section {
	for i, h := range hooks {
		if h.SystemPrompt == nil {
			continue
		}
		if extra := strings.TrimSpace(h.SystemPrompt(cwd, extraRoots)); extra != "" {
			id := strings.TrimSpace(h.Name)
			if id == "" {
				id = fmt.Sprintf("hook_%d", i)
			}
			sections = append(sections, prompt.Section{ID: "hook:" + id, Text: extra})
		}
	}
	return sections
}

type preparedStepContext struct {
	System      string
	Messages    []llm.Message
	Tools       []llm.ToolDefinition
	ToolMetas   []prompt.ToolMeta
	Sections    []prompt.Section
	MemoryFiles []session.MemoryFileToken
}

// projectRequestMessages 按 sessions.context 投影有效窗口、清理空块并只读应用已持久化的剪枝视图与临时收起列表，
// 避免每步请求前变动历史内容破坏模型前缀缓存（剪枝与落盘统一收敛在压缩阶段执行）。
func (a *Agent) projectRequestMessages(ctx context.Context, sessionID string, raw []llm.Message) ([]llm.Message, session.ContextRecord) {
	if a.store == nil || sessionID == "" {
		return raw, session.ContextRecord{}
	}
	rec, _ := a.store.Context(ctx, sessionID)
	eff := compaction.EffectiveMessages(raw, rec)
	eff = compaction.DropUneventful(eff)
	eff = compaction.ApplyViews(eff, rec.Views)
	eff = compaction.ApplyWithheld(eff, rec.Withheld)
	return eff, rec
}

func (a *Agent) saveStepContextEstimate(ctx context.Context, sessionID string, prepared preparedStepContext, toolDefs []llm.ToolDefinition, reply llm.Message, cb TurnCallbacks) {
	if a.store == nil || sessionID == "" {
		return
	}
	measured := 0
	if reply.Usage != nil && reply.Usage.Total > 0 {
		measured = reply.Usage.Total
	}
	est := compaction.EstimateContext(buildContextBreakdownInput(prepared, toolDefs, measured, time.Now()))
	// 上下文估算属展示元数据，落盘失败不影响已推送给前端的实时估算。
	_ = a.store.UpdateContext(context.WithoutCancel(ctx), sessionID, func(cur *session.ContextRecord) {
		cp := est
		cur.Estimate = &cp
	})
	if cb.OnContextEstimate != nil {
		cb.OnContextEstimate(est)
	}
}

func repeatExcludedOriginIDs(rec session.ContextRecord) map[string]bool {
	if len(rec.Withheld) == 0 && len(rec.Views) == 0 {
		return nil
	}
	out := make(map[string]bool, len(rec.Withheld)+len(rec.Views))
	for _, id := range rec.Withheld {
		if id != "" {
			out[id] = true
		}
	}
	for id := range rec.Views {
		if id != "" {
			out[id] = true
		}
	}
	return out
}

func estimatedSystemTokens(rec session.ContextRecord) int {
	if rec.Estimate == nil {
		return 0
	}
	return rec.Estimate.SystemPrompt + rec.Estimate.Conventions + rec.Estimate.Memory + rec.Estimate.Skills
}

func latestCompactedAt(rec session.ContextRecord) int64 {
	if len(rec.Compactions) == 0 {
		return 0
	}
	return rec.Compactions[len(rec.Compactions)-1].At
}

// prepareStepContext 在每一步模型请求前完成：读取冻结快照 -> 回放历史增量 -> 注入 <env> 日期 -> 跑 BeforeModel -> 结算首冻/跨轮增量并落盘。
func (a *Agent) prepareStepContext(
	ctx context.Context,
	req TurnRequest,
	perm PermissionMode,
	isRich bool,
	history []llm.Message,
	toolDefs []llm.ToolDefinition,
	toolMetas []prompt.ToolMeta,
	hooks []Hook,
	promptAppendCtx string,
	now time.Time,
) preparedStepContext {
	lc := a.turnLifecycle()
	if lc.FilterTools != nil && !req.DisableTools {
		toolDefs, toolMetas = lc.FilterTools(toolDefs, toolMetas, req.SessionID, req.Scope.CWD)
	}
	modelCtx := ctx
	if lc.PrepareModelCtx != nil {
		modelCtx = lc.PrepareModelCtx(ctx, req.SessionID)
	}
	// 仅面向支持 System/Tools 的 RichModel（全部生产模型）启用系统提示词冻结与 <env> 外置管线；
	// 极简基础 Model 接口不接收 System/Tools，且调用方显式指定 System 时仅跑 BeforeModel。
	if strings.TrimSpace(req.Options.System) != "" || !isRich {
		return a.prepareSimpleStepContext(modelCtx, req, perm, history, toolDefs, toolMetas, promptAppendCtx, hooks)
	}

	var stored *prompt.FrozenPrompt
	if a.store != nil && req.SessionID != "" {
		if rec, err := a.store.Context(ctx, req.SessionID); err == nil && len(rec.Prompt) > 0 {
			var fp prompt.FrozenPrompt
			if uErr := json.Unmarshal(rec.Prompt, &fp); uErr == nil && fp.Head > 0 {
				stored = &fp
			}
		}
	}

	a.alwaysMu.Lock()
	presets := a.presets
	a.alwaysMu.Unlock()

	var persona prompt.Persona
	if presets != nil {
		persona = presets.ForRequest(req.SessionID, req.Prompt.ParentID, len(history) > 0)
	} else {
		persona, _ = prompt.BuiltinPersona("general")
	}

	sh := req.Prompt.Shell
	if sh == nil {
		def := prompt.DefaultShellInfo()
		sh = &def
	}
	modelName := strings.TrimSpace(req.Prompt.ModelName)
	if modelName == "" {
		modelName = strings.TrimSpace(req.ModelID)
	}
	projInsts := prompt.LoadProjectInstructions(req.Scope.CWD)
	var memFiles []session.MemoryFileToken
	for _, pi := range projInsts {
		memFiles = append(memFiles, session.MemoryFileToken{
			Path:   pi.Path,
			Kind:   "conventions",
			Chars:  len([]rune(pi.Content)),
			Tokens: compaction.EstimateTextTokens(pi.Content),
		})
	}
	if lc.MemoryFiles != nil {
		memFiles = append(memFiles, lc.MemoryFiles(req.SessionID, req.Scope.CWD)...)
	}
	var resourceSchemes []prompt.ResourceSchemeInfo
	if router := a.ResourceRouter(); router != nil {
		for _, info := range router.Schemes() {
			resourceSchemes = append(resourceSchemes, prompt.ResourceSchemeInfo{
				Scheme: info.Scheme, Description: info.Description, Writable: info.Writable,
			})
		}
	}
	freshSections := prompt.BuildSections(prompt.SystemPromptInput{
		CWD:                 req.Scope.CWD,
		ChatWorkspace:       req.Scope.ChatWorkspace,
		ProjectRoots:        req.Scope.ExtraRoots,
		DataDir:             req.Scope.DataDir,
		Shell:               sh,
		Tools:               toolMetas,
		ResourceSchemes:     resourceSchemes,
		ModelName:           modelName,
		PermissionMode:      string(perm),
		ReadOnly:            req.Prompt.ReadOnly,
		IsGitRepo:           prompt.FindRepoRoot(req.Scope.CWD) != "",
		IsolatedWorktree:    prompt.IsIsolatedWorktree(req.Scope.CWD),
		ProjectInstructions: projInsts,
		Tone:                req.Prompt.Tone,
		CustomInstructions:  req.Prompt.CustomInstructions,
		ScratchDir:          req.Prompt.ScratchDir,
		Persona:             persona,
	})
	pctx := buildPromptHookContext(req)
	freshSections = appendHookPromptSections(freshSections, req.Scope.CWD, req.Scope.ExtraRoots, hooks)
	freshSections = appendSessionPromptSections(freshSections, pctx, hooks, false)
	isTopLevel := !req.Prompt.IsSubsession && !req.Prompt.IsSidechat
	if isTopLevel {
		freshSections = append(freshSections, prompt.Section{ID: "choices", Text: workflow.ChoicesPrompt})
	}
	if req.Prompt.ReadOnly && isTopLevel {
		plansDir := ""
		if strings.TrimSpace(req.Prompt.ScratchDir) != "" {
			plansDir = req.Prompt.ScratchDir + "/plans"
		}
		freshSections = append(freshSections, prompt.Section{ID: "planMode", Text: workflow.PlanSectionPrompt(plansDir)})
	}
	freshSections = appendSessionPromptSections(freshSections, pctx, hooks, true)

	// 严格按序：先回放历史 <system-update> -> 再外置 <env> 日期 -> 再执行 BeforeModel/model.context 钩子 -> 最后结算首冻或新轮增量。
	prep, msgs := prompt.Prepare(stored, history)
	msgs = prompt.WithEnvironmentDate(msgs, now)
	freshSections, msgs, _ = a.applyStepModelHooks(modelCtx, req, perm, freshSections, msgs, promptAppendCtx, hooks)
	settled := prep.Settle(freshSections, msgs, toolDefs)

	if settled.Changed && settled.Next != nil && a.store != nil && req.SessionID != "" {
		if rawPrompt, err := json.Marshal(settled.Next); err == nil {
			// 冻结快照落盘失败时本轮已携带完整段，下轮会重新冻结。
			_ = a.store.UpdateContext(context.WithoutCancel(ctx), req.SessionID, func(cur *session.ContextRecord) {
				cur.Prompt = rawPrompt
			})
		}
	}

	return preparedStepContext{
		System:      prompt.JoinSections(settled.Sections),
		Messages:    settled.Messages,
		Tools:       settled.Tools,
		ToolMetas:   toolMetas,
		Sections:    settled.Sections,
		MemoryFiles: memFiles,
	}
}

func applyBeforeModelHooks(ctx context.Context, history []llm.Message, hooks []Hook) []llm.Message {
	msgs := history
	for _, h := range hooks {
		if h.BeforeModel != nil {
			msgs = h.BeforeModel(ctx, msgs)
		}
	}
	return msgs
}

func (a *Agent) newTurnToolContext(ctx context.Context, req *TurnRequest, perm *PermissionMode, effReadOnly, isTopLevel bool) *ToolContext {
	a.alwaysMu.Lock()
	alwaysStore := a.alwaysStore
	a.alwaysMu.Unlock()
	tc := &ToolContext{
		SessionID:         req.SessionID,
		Scope:             req.Scope,
		Permission:        *perm,
		EffectiveReadOnly: effReadOnly,
		Store:             a.store,
		Artifacts:         a.artifactStore(),
		Resources:         a.resourceRouter(),
		FileChanges:       a.FileChangesManager(),
		HumanRequester:    req.HumanRequester,
		LaunchPlanSession: req.LaunchPlanSession,
		approver:          req.Approver,
		alwaysStore:       alwaysStore,
		alwaysMu:          &a.alwaysMu,
		alwaysAllow:       a.sessionAlwaysMap(req.SessionID),
		toolFilter:        a.effectiveToolFilter(req.ToolFilter),
		registry:          a.registry,
	}
	a.populateRuntimeToolContext(tc, req, isTopLevel)
	tc.OnPlanApproved = func(enableAuto bool) {
		tc.EffectiveReadOnly = false
		req.Prompt.ReadOnly = false
		if enableAuto && !req.PermissionTightened && tc.Permission == PermissionAsk {
			tc.Permission = PermissionAuto
			*perm = PermissionAuto
		}
		if a.store != nil && req.SessionID != "" {
			_ = a.store.UpdateContext(context.WithoutCancel(ctx), req.SessionID, func(cur *session.ContextRecord) {
				cur.PlanMode = false
			})
		}
		if req.OnPlanApproved != nil {
			req.OnPlanApproved(enableAuto)
		}
	}
	return tc
}

// NewExternalToolContext 为外部执行引擎构造与原生 SendTurn 等价的工具执行上下文（含注册表、永久授权、产物库与计划审批联动）。
func (a *Agent) NewExternalToolContext(ctx context.Context, req TurnRequest, effReadOnly, isTopLevel bool) *ToolContext {
	if a == nil {
		return nil
	}
	perm := NormalizePermissionMode(req.Permission)
	return a.newTurnToolContext(ctx, &req, &perm, effReadOnly, isTopLevel)
}

// handleAbnormalReply 处理输出截断（纯文本续写/工具调用截断拆小）与完全空回复自愈。
func (a *Agent) handleAbnormalReply(
	ctx context.Context, req TurnRequest, reply llm.Message, calls []llm.Content,
	thinkingMS int64, stepSpend *compaction.SpendStepContext, cb TurnCallbacks,
	recovery *guard.RecoveryTracker, nextNote *string,
) (handled, cont bool, stopReason session.TurnStopReason, stopErr string, err error) {
	if reply.StopReason == llm.StopLength {
		a.recordStepSpend(ctx, req.SessionID, req.ProviderID, req.ModelID, req.Pricing, reply, thinkingMS, 0, 0, 0, stepSpend)
		if len(calls) > 0 {
			note, exhausted, reason := recovery.OnTruncatedToolCalls()
			errRes := rejectedBatchResults(calls, "Tool call arguments were truncated at max_tokens.")
			emitRejectedToolBatch(calls, errRes, cb)
			if aErr := a.appendToolResults(ctx, req.SessionID, errRes); aErr != nil {
				return true, false, session.StopReasonError, aErr.Error(), aErr
			}
			if exhausted {
				return true, false, session.StopReasonError, reason, nil
			}
			*nextNote = note
			return true, true, "", "", nil
		}
		note, exhausted, reason := recovery.OnMaxTokens()
		if exhausted {
			return true, false, session.StopReasonMaxTurns, reason, nil
		}
		*nextNote = note
		return true, true, "", "", nil
	}
	if !hasDeliverableContent(reply) {
		a.recordStepSpend(ctx, req.SessionID, req.ProviderID, req.ModelID, req.Pricing, reply, thinkingMS, 0, 0, 0, stepSpend)
		note, exhausted, reason := recovery.OnEmptyReply(guard.EmptyReplyHint(req.SessionID, req.Waiters))
		if exhausted {
			return true, false, session.StopReasonError, reason, nil
		}
		*nextNote = note
		return true, true, "", "", nil
	}
	return false, false, "", "", nil
}

// continuePromptText 返回 Continue 续跑使用的合成提示词：调用方显式传入自定义话术时优先使用，否则回退默认续写提示。
func continuePromptText(custom string) string {
	if s := strings.TrimSpace(custom); s != "" {
		return s
	}
	return "请接着刚才中断的地方继续回答，不要重复已经写过的内容。"
}
