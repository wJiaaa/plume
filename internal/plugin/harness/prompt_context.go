// prompt_context.go 内聚私有 preparedStepContext、ContextResolver/ContextCompiler 单轨编译管线、洋葱 model.context 钩子与结构化上下文估算。
package harness

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"plume/internal/core/agent"
	"plume/internal/core/agent/compaction"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace/resources"
)

type preparedStepContext struct {
	Plan              prompt.ContextPlan
	State             agent.ExecutionState
	System            string
	SystemSegments    []llm.SystemSegment
	Messages          []llm.Message
	Tools             []llm.ToolDefinition
	ToolMetas         []prompt.ToolMeta
	Sections          []prompt.Section
	MemoryFiles       []session.MemoryFileToken
	StepAllowedTools  map[string]struct{}
	HasStepToolLimit  bool
	StepToolGens      map[string]uint64
	DeferredTools     map[string]agent.DeferredToolCandidate
	PromptAppendAt    int64
	PendingMidTurn    []llm.Message
	PromptedMemoryIDs []string
}

// projectRequestMessages 按 sessions.context 投影有效窗口、清理空块并只读应用已持久化的剪枝视图与临时收起列表，
// 避免每步请求前变动历史内容破坏模型前缀缓存（剪枝与落盘统一收敛在压缩阶段执行）；经 ContextStrict 严格解码防静默丢视图。
func (h *DefaultHarness) projectRequestMessages(ctx context.Context, sessionID string, raw []llm.Message) ([]llm.Message, session.ContextRecord, error) {
	store := h.kernel.Store()
	if store == nil || sessionID == "" {
		return raw, session.ContextRecord{}, nil
	}
	rec, err := store.ContextStrict(ctx, sessionID)
	if err != nil {
		return nil, session.ContextRecord{}, err
	}
	eff := compaction.EffectiveMessages(raw, rec)
	eff = compaction.DropUneventful(eff)
	eff = compaction.ApplyViews(eff, rec.Views)
	eff = compaction.ApplyWithheld(eff, rec.Withheld)
	return eff, rec, nil
}

func (h *DefaultHarness) saveStepContextEstimate(
	ctx context.Context,
	sessionID string,
	prepared preparedStepContext,
	toolDefs []llm.ToolDefinition,
	reply llm.Message,
	cb agent.TurnCallbacks,
) {
	store := h.kernel.Store()
	if store == nil || sessionID == "" {
		return
	}
	measured := 0
	if reply.Usage != nil && reply.Usage.Total > 0 {
		measured = reply.Usage.Total
	}
	est := compaction.EstimateContext(buildContextBreakdownInput(prepared, toolDefs, measured, time.Now()))
	// 上下文估算属展示元数据，落盘失败记日志但不影响已推送给前端的实时估算。
	if err := store.UpdateContext(context.WithoutCancel(ctx), sessionID, func(cur *session.ContextRecord) {
		cp := est
		cur.Estimate = &cp
	}); err != nil {
		logPersistErr("save context estimate", sessionID, err)
	}
	if cb.OnContextEstimate != nil {
		cb.OnContextEstimate(est)
	}
}

func buildContextBreakdownInput(prepared preparedStepContext, toolDefs []llm.ToolDefinition, measured int, now time.Time) compaction.BreakdownInput {
	secs := sectionInputsFromPrepared(prepared)
	metaByName := make(map[string]prompt.ToolMeta, len(prepared.ToolMetas))
	for _, m := range prepared.ToolMetas {
		metaByName[m.Name] = m
	}
	var builtinTools, mcpTools, subagentTools, pluginTools []llm.ToolDefinition
	for _, def := range toolDefs {
		m := metaByName[def.Name]
		switch {
		case m.Category == "mcp" || m.Plugin == "plume.mcp" || strings.HasPrefix(def.Name, "mcp__"):
			mcpTools = append(mcpTools, def)
		case m.Plugin == "plume.subagents":
			subagentTools = append(subagentTools, def)
		case !m.Builtin && m.Plugin != "":
			pluginTools = append(pluginTools, def)
		default:
			builtinTools = append(builtinTools, def)
		}
	}
	return compaction.BreakdownInput{
		Sections:      secs,
		MemoryFiles:   prepared.MemoryFiles,
		BuiltinTools:  builtinTools,
		MCPTools:      mcpTools,
		SubagentTools: subagentTools,
		PluginTools:   pluginTools,
		Messages:      prepared.Messages,
		MeasuredTot:   measured,
		Now:           now,
	}
}

func sectionInputsFromPrepared(prepared preparedStepContext) []compaction.SectionInput {
	if len(prepared.Plan.PrefixSegments) > 0 {
		out := make([]compaction.SectionInput, 0, len(prepared.Plan.PrefixSegments))
		for _, seg := range prepared.Plan.PrefixSegments {
			text := seg.RawText
			if text == "" {
				text = seg.RenderedText
			}
			out = append(out, compaction.SectionInput{
				ID:       seg.ID,
				Layer:    string(seg.Layer),
				Category: seg.Category,
				Origin:   seg.Prov.Origin,
				Text:     text,
			})
		}
		return out
	}
	out := make([]compaction.SectionInput, 0, len(prepared.Sections))
	for _, s := range prepared.Sections {
		out = append(out, compaction.SectionInput{ID: s.ID, Category: s.Category, Text: s.Text})
	}
	return out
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

// prepareStepContext 按默认单轨编译管线为单步推理组装权威上下文与结构化系统段。
func (h *DefaultHarness) prepareStepContext(
	ctx context.Context,
	req agent.TurnRequest,
	perm agent.PermissionMode,
	isRich bool,
	history []llm.Message,
	toolDefs []llm.ToolDefinition,
	toolMetas []prompt.ToolMeta,
	hooks []agent.Hook,
	promptAppendCtx string,
	now time.Time,
) preparedStepContext {
	return h.prepareStepContextWithEvents(ctx, req, perm, isRich, history, toolDefs, toolMetas, hooks, promptAppendCtx, nil, 0, now)
}

// prepareStepContextWithEvents 在每一步模型请求前完成：
// 解析五维 ExecutionState -> 收集授权工作区与钩子段 -> 运行 ObserveModelEvents 与 v2.13 model.context 补丁 ->
// 切分统一延迟工具池 -> 经 ContextCompiler 确定性编译 S0..S3 & H1..H2（绝不写回持久化状态）。
func (h *DefaultHarness) prepareStepContextWithEvents(
	ctx context.Context,
	req agent.TurnRequest,
	perm agent.PermissionMode,
	isRich bool,
	history []llm.Message,
	toolDefs []llm.ToolDefinition,
	toolMetas []prompt.ToolMeta,
	hooks []agent.Hook,
	promptAppendCtx string,
	events []prompt.EventInput,
	stepIndex int,
	now time.Time,
) preparedStepContext {
	k := h.kernel
	lc := k.TurnLifecycle()
	if lc.FilterTools != nil && !req.DisableTools {
		toolDefs, toolMetas = lc.FilterTools(toolDefs, toolMetas, req.SessionID, req.Scope.CWD)
	}
	modelCtx := ctx
	if lc.PrepareModelCtx != nil {
		modelCtx = lc.PrepareModelCtx(ctx, req.SessionID)
	}

	execState, _ := k.ContextResolver().Resolve(ctx, agent.ResolveInput{
		SessionID:      req.SessionID,
		TurnID:         req.TurnID,
		StepIndex:      stepIndex,
		Purpose:        agent.PurposeConversation,
		Request:        req,
		Permission:     perm,
		PersistPersona: len(history) > 0,
		Hooks:          hooks,
	})
	effPerm := execState.Scope.Permission

	// 调用方显式指定 SystemSegments 或使用基础非 RichModel 时走精简管线。
	if len(req.Options.System) > 0 || !isRich {
		return h.prepareSimpleStepContext(modelCtx, req, execState, effPerm, history, toolDefs, toolMetas, promptAppendCtx, events, now, hooks)
	}

	isolated := execState.Scope.IsolatedContext
	memoryAllowed := execState.Role == nil || !strings.EqualFold(strings.TrimSpace(execState.Role.MemoryAccess), "none")
	projInsts, personalInst, memFiles := loadBuiltinProjectInstructions(isolated, req.Scope.DataDir, req.Scope.CWD)
	if !isolated && memoryAllowed && lc.MemoryFiles != nil {
		memFiles = append(memFiles, lc.MemoryFiles(req.SessionID, req.Scope.CWD)...)
	}

	var resourceSchemes []prompt.ResourceSchemeInfo
	if router := k.ResourceRouter(); router != nil {
		resCtx, resScope := buildPromptResourceAuthScope(modelCtx, req, execState, lc.MemoryEnabled)
		for _, info := range router.Schemes() {
			if router.AuthorizeScheme(resCtx, info.Scheme, resScope) != nil {
				continue
			}
			resourceSchemes = append(resourceSchemes, prompt.ResourceSchemeInfo{
				Scheme: info.Scheme, Description: info.Description, Writable: info.Writable,
			})
		}
	}

	sh := req.Prompt.Shell
	if sh == nil {
		def := prompt.DefaultShellInfo()
		sh = &def
	}

	pctx := buildPromptHookContext(req, execState)
	extraSegs := collectSessionHookExtraSegments(pctx, hooks, false)
	if execState.Control.Interactions.Allows(workflow.InteractionChoices) {
		extraSegs = append(extraSegs, prompt.ExtraSegmentInput{
			ID:         "choices",
			Layer:      prompt.LayerKnowledgeIndex,
			Category:   "workflow",
			Origin:     "kernel",
			TrustLevel: "system",
			RawText:    workflow.ChoicesPrompt,
			Priority:   2,
			PreEncoded: true,
		})
	}
	if execState.Control.Interactions.Allows(workflow.InteractionSubmitPlan) {
		plansDir := ""
		if strings.TrimSpace(req.Prompt.ScratchDir) != "" {
			plansDir = req.Prompt.ScratchDir + "/plans"
		}
		extraSegs = append(extraSegs, prompt.ExtraSegmentInput{
			ID:         "planMode",
			Layer:      prompt.LayerKnowledgeIndex,
			Category:   "workflow",
			Origin:     "kernel",
			TrustLevel: "system",
			RawText:    prompt.PlanModePrompt(plansDir),
			Priority:   1,
			PreEncoded: true,
		})
	}
	extraSegs = append(extraSegs, collectSessionHookExtraSegments(pctx, hooks, true)...)
	if !memoryAllowed {
		extraSegs = stripMemoryExtraSegments(extraSegs)
	}

	var compileTools []llm.ToolDefinition
	if !req.DisableTools {
		compileTools = toolDefs
	}

	baseHistory := history
	if strings.TrimSpace(req.PanelContext) != "" {
		baseHistory = appendPanelContextToLastUserMsg(baseHistory, req.PanelContext)
	}
	var appendAt int64
	if trimmedAppend := strings.TrimSpace(promptAppendCtx); trimmedAppend != "" {
		appendAt = now.UnixMilli()
		if appendAt <= 0 {
			appendAt = time.Now().UnixMilli()
		}
		baseHistory = append(slices.Clone(baseHistory), syntheticMidTurnMessageAt(trimmedAppend, appendAt))
	}

	var roleInput *prompt.RoleSectionInput
	if execState.Role != nil {
		roleInput = &prompt.RoleSectionInput{
			ID:            execState.Role.ID,
			Duty:          execState.Role.Duty,
			ExtraRules:    execState.Role.ExtraRules,
			PluginID:      execState.Role.PluginID,
			Origin:        execState.Role.Origin,
			PersonaPolicy: execState.Role.PersonaPolicy,
		}
	}

	compiler := prompt.NewContextCompiler()
	compileIn := prompt.CompileInput{
		SessionID:                  req.SessionID,
		TurnID:                     execState.TurnID,
		StepIndex:                  stepIndex,
		Version:                    execState.Version,
		CWD:                        req.Scope.CWD,
		ChatWorkspace:              req.Scope.ChatWorkspace,
		ProjectRoots:               req.Scope.ExtraRoots,
		Shell:                      sh,
		IsGitRepo:                  prompt.FindRepoRoot(req.Scope.CWD) != "",
		IsolatedWorktree:           execState.Scope.IsolatedWorktree,
		IsolatedContext:            isolated,
		ScratchDir:                 req.Prompt.ScratchDir,
		Persona:                    execState.Persona.Persona,
		PersonaPresetID:            execState.Persona.PresetID,
		Tone:                       execState.Persona.Tone,
		CustomInstructions:         execState.Persona.CustomInstructions,
		Role:                       roleInput,
		ProjectInstructions:        projInsts,
		PersonalProjectInstruction: personalInst,
		ResourceSchemes:            resourceSchemes,
		ExtraSegments:              extraSegs,
		History:                    baseHistory,
		Now:                        now,
		ToolMetas:                  toolMetas,
		PrefixBudgetBytes:          computePrefixBudgetBytes(execState.Target.WindowTokens),
	}

	baseEditable := compiler.BuildEditableSegments(compileIn)
	observedEvents := collectObservedModelEvents(modelCtx, baseHistory, hooks)
	patchState := h.applyStepModelContextPatches(modelCtx, req, execState, effPerm, baseEditable, baseHistory, compileTools, now, hooks)
	compileTools = patchState.ApplyToolSchemaOverrides(compileTools)

	stepAllowed, hasStepLimit := patchState.AllowedTools()
	stepAllowed, hasStepLimit = agent.ApplyRoleToolCeiling(execState.Role, extractToolNames(compileTools), stepAllowed, hasStepLimit)

	// 统一延迟工具池单轨切分：覆盖声明 Defer 的工具、外部第三方插件工具与非常驻 MCP 工具，
	// 严格遵循 SessionToolFilter/Role.DenyTools，并在 AllowTools=&[]{} 或无延迟工具时隐藏代理入口。
	poolDefs, poolMetas := compileTools, toolMetas
	if !req.DisableTools {
		effFilter := k.EffectiveToolFilter(req.ToolFilter)
		poolDefs, poolMetas = appendProxyCandidates(
			compileTools, toolMetas, k.Registry(), req.SessionID, execState.Control.IsTopLevel, effFilter, execState.Role,
		)
	}
	forceDeferred := lc.IsSessionDeferred != nil && lc.IsSessionDeferred(req.SessionID)
	var pinnedTools map[string]bool
	if lc.IsPluginToolsPinned != nil {
		pinnedTools = collectPinnedPluginTools(poolDefs, poolMetas, k.Registry(), lc.IsPluginToolsPinned)
	}
	pool := agent.PlanToolPool(agent.ToolPoolInput{
		SessionID:     req.SessionID,
		ContextEpoch:  execState.Version.Epoch,
		EligibleDefs:  poolDefs,
		EligibleMetas: poolMetas,
		Registry:      k.Registry(),
		HasToolLimit:  hasStepLimit,
		AllowedTools:  stepAllowed,
		PinnedTools:   pinnedTools,
		ForceDeferred: forceDeferred,
	})
	if pool.AutoDeferred && !forceDeferred && lc.MarkSessionDeferred != nil && req.SessionID != "" {
		lc.MarkSessionDeferred(req.SessionID)
	}

	finalEditable := patchState.FinalSegments()
	if !memoryAllowed {
		finalEditable = stripMemorySegments(finalEditable)
	}
	effTools, effMetas := pool.DirectDefs, pool.DirectMetas
	if pool.ExposeProxy && pool.CatalogSection != "" {
		finalEditable = append(finalEditable, prompt.Segment{
			ID:       "deferred_tools",
			Layer:    prompt.LayerKnowledgeIndex,
			Category: "tools",
			Source:   prompt.SourceRef{ID: "deferred_tools", Revision: execState.Version.Epoch},
			Prov:     prompt.Provenance{Origin: "kernel", TrustLevel: "system"},
			RawText:  pool.CatalogSection,
			Priority: 3,
		})
		if hasStepLimit {
			stepAllowed[agent.ProxyToolSearch] = struct{}{}
			stepAllowed[agent.ProxyToolCall] = struct{}{}
		}
	}

	hookEvents := append(observedEvents, patchState.EventInputs()...)
	allEvents := append(slices.Clone(events), hookEvents...)
	pendingMidTurn := collectPersistedMidTurnMessages(hookEvents, now)

	compileIn.Events = allEvents
	compileIn.DirectTools = effTools
	compileIn.ToolMetas = effMetas
	compileIn.EligibleTools = pool.Eligible
	plan := compiler.Finalize(compileIn, finalEditable)

	effSections := sectionsFromPlan(plan.PrefixSegments)
	promptedMemIDs := collectPromptedMemoryIDs(extraSegs, plan.PrefixSegments, plan.TrimmedIDs)
	var lastAttrPtr *session.TraceCacheAttribution
	if la, ok := k.SpendTracker().LastAttribution(req.SessionID); ok {
		lastAttrPtr = &la
	}
	k.RecordContextManifest(agent.BuildContextManifest(execState, plan, len(plan.DirectTools), len(pool.Deferred), lastAttrPtr, now))
	return preparedStepContext{
		Plan:              plan,
		State:             execState,
		System:            llm.JoinSystemSegments(plan.RenderedSystem),
		SystemSegments:    plan.RenderedSystem,
		Messages:          plan.History,
		Tools:             plan.DirectTools,
		ToolMetas:         plan.ToolMetas,
		Sections:          effSections,
		MemoryFiles:       memFiles,
		StepAllowedTools:  stepAllowed,
		HasStepToolLimit:  hasStepLimit,
		StepToolGens:      pool.StepToolGens,
		DeferredTools:     pool.DeferredByName,
		PromptAppendAt:    appendAt,
		PendingMidTurn:    pendingMidTurn,
		PromptedMemoryIDs: promptedMemIDs,
	}
}

func (h *DefaultHarness) prepareSimpleStepContext(
	ctx context.Context, req agent.TurnRequest, execState agent.ExecutionState, perm agent.PermissionMode,
	history []llm.Message, toolDefs []llm.ToolDefinition, toolMetas []prompt.ToolMeta,
	promptAppendCtx string, events []prompt.EventInput, now time.Time, hooks []agent.Hook,
) preparedStepContext {
	var baseEditable []prompt.Segment
	for i, seg := range req.Options.System {
		if strings.TrimSpace(seg.Text) == "" {
			continue
		}
		id := strings.TrimSpace(seg.ID)
		if id == "" {
			id = fmt.Sprintf("system:%d", i)
		}
		baseEditable = append(baseEditable, prompt.Segment{
			ID:      id,
			Layer:   prompt.LayerPersonaRole,
			Source:  prompt.SourceRef{ID: id},
			Prov:    prompt.Provenance{Origin: "kernel", TrustLevel: "system"},
			RawText: seg.Text,
		})
	}
	var baseTools []llm.ToolDefinition
	if !req.DisableTools {
		baseTools = toolDefs
	}
	msgs := history
	if strings.TrimSpace(req.PanelContext) != "" {
		msgs = appendPanelContextToLastUserMsg(msgs, req.PanelContext)
	}
	var appendAt int64
	if trimmedAppend := strings.TrimSpace(promptAppendCtx); trimmedAppend != "" {
		appendAt = now.UnixMilli()
		if appendAt <= 0 {
			appendAt = time.Now().UnixMilli()
		}
		msgs = append(slices.Clone(msgs), syntheticMidTurnMessageAt(trimmedAppend, appendAt))
	}
	observed := collectObservedModelEvents(ctx, msgs, hooks)
	patchState := h.applyStepModelContextPatches(ctx, req, execState, perm, baseEditable, msgs, baseTools, now, hooks)
	baseTools = patchState.ApplyToolSchemaOverrides(baseTools)
	stepAllowed, hasStepLimit := patchState.AllowedTools()
	stepAllowed, hasStepLimit = agent.ApplyRoleToolCeiling(execState.Role, extractToolNames(baseTools), stepAllowed, hasStepLimit)
	effTools, effMetas := filterStepTools(baseTools, toolMetas, stepAllowed, hasStepLimit)

	hookEvents := append(observed, patchState.EventInputs()...)
	allEvents := append(slices.Clone(events), hookEvents...)
	for _, ev := range allEvents {
		if strings.TrimSpace(ev.RawText) == "" {
			continue
		}
		msgs = append(slices.Clone(msgs), prompt.RenderEventMessage(ev, now))
	}
	finalSegs := patchState.FinalSegments()
	baseSecs := make([]prompt.Section, 0, len(finalSegs))
	sysSegs := make([]llm.SystemSegment, 0, len(finalSegs))
	simpleSegs := make([]prompt.Segment, 0, len(finalSegs))
	for _, seg := range finalSegs {
		rendered := seg.RawText
		if strings.TrimSpace(seg.Prov.PluginID) != "" && seg.Prov.TrustLevel != "authorized_instruction" {
			rendered = prompt.RenderPluginContextBlock(seg.Prov.PluginID, seg.Prov.Origin, seg.RawText)
		} else if seg.Prov.Origin != "kernel" {
			rendered = resources.EscapeBoundaryText(seg.RawText)
		}
		baseSecs = append(baseSecs, prompt.Section{ID: seg.ID, Category: seg.Category, Text: rendered, Files: seg.Files})
		sysSegs = append(sysSegs, llm.SystemSegment{ID: seg.ID, Text: rendered})
		seg.RenderedText = rendered
		simpleSegs = append(simpleSegs, seg)
	}
	var lastAttrPtr *session.TraceCacheAttribution
	if la, ok := h.kernel.SpendTracker().LastAttribution(req.SessionID); ok {
		lastAttrPtr = &la
	}
	h.kernel.RecordContextManifest(agent.BuildContextManifest(execState, prompt.ContextPlan{
		SessionID:      req.SessionID,
		TurnID:         execState.TurnID,
		StepIndex:      execState.StepIndex,
		Version:        execState.Version,
		PrefixSegments: simpleSegs,
		History:        msgs,
		DirectTools:    effTools,
	}, len(effTools), 0, lastAttrPtr, now))
	return preparedStepContext{
		State:            execState,
		System:           llm.JoinSystemSegments(sysSegs),
		SystemSegments:   sysSegs,
		Messages:         msgs,
		Tools:            effTools,
		ToolMetas:        effMetas,
		Sections:         baseSecs,
		StepAllowedTools: stepAllowed,
		HasStepToolLimit: hasStepLimit,
		PromptAppendAt:   appendAt,
		PendingMidTurn:   collectPersistedMidTurnMessages(hookEvents, now),
	}
}

func (h *DefaultHarness) applyStepModelContextPatches(
	ctx context.Context, req agent.TurnRequest, execState agent.ExecutionState, perm agent.PermissionMode,
	baseEditable []prompt.Segment, msgs []llm.Message, baseTools []llm.ToolDefinition, now time.Time, hooks []agent.Hook,
) *agent.ModelContextPatchState {
	// 隔离上下文与绑定协作角色（子代理/拍档/侧聊）会话禁止触发 prompt.rewrite，防止子会话被主聊天插件夺舍。
	allowRewrite := !execState.Scope.IsolatedContext && execState.Role == nil
	patchState := agent.NewModelContextPatchState(baseEditable, extractToolNames(baseTools), allowRewrite)
	active := hooks
	if len(active) == 0 {
		active = h.kernel.EnabledHooks()
	}
	nowMs := now.UnixMilli()
	if nowMs <= 0 {
		nowMs = time.Now().UnixMilli()
	}
	for _, hk := range agent.SortHooksStable(active) {
		if hk.TransformModelContext == nil {
			continue
		}
		var hookMsgs []llm.Message
		if !execState.Scope.IsolatedContext && hk.AllowsHistoryForSession(execState.Control.Owner) {
			hookMsgs = llm.CloneMessages(msgs)
		}
		var hookSections []prompt.Section
		if allowRewrite && hk.CanRewritePrompt {
			hookSections = patchState.EditableSections()
		}
		res, err := hk.TransformModelContext(ctx, agent.ModelContextInput{
			SessionID:       req.SessionID,
			SessionOwner:    execState.Control.Owner,
			TurnID:          execState.TurnID,
			Scope:           req.Scope.CWD,
			CWD:             req.Scope.CWD,
			PermissionMode:  perm,
			ReadOnly:        execState.Scope.EffectiveReadOnly(),
			IsolatedContext: execState.Scope.IsolatedContext,
			ToolNames:       patchState.ToolNames(),
			OwnSections:     patchState.OwnSections(hk),
			Sections:        hookSections,
			Messages:        hookMsgs,
		})
		if err != nil {
			continue
		}
		patchState.Apply(hk, res, nowMs)
	}
	return patchState
}

// collectPinnedPluginTools 将已开启常驻直曝的外部插件下未显式声明 Defer 的合规工具收集为 PinnedTools 集合；
// SessionToolFilter 与 Role.DenyTools/AllowedTools 仍由外层过滤与 PlanToolPool 严格裁决。
func collectPinnedPluginTools(
	defs []llm.ToolDefinition,
	metas []prompt.ToolMeta,
	reg *agent.Registry,
	isPinned func(pluginID string) bool,
) map[string]bool {
	if isPinned == nil || len(defs) == 0 {
		return nil
	}
	metaByName := make(map[string]prompt.ToolMeta, len(metas))
	for _, m := range metas {
		if m.Name != "" {
			metaByName[m.Name] = m
		}
	}
	var out map[string]bool
	for _, def := range defs {
		name := strings.TrimSpace(def.Name)
		if name == "" || name == agent.ProxyToolSearch || name == agent.ProxyToolCall {
			continue
		}
		meta := metaByName[name]
		// 显式声明 Defer: true 或 MCP 工具保留各自边界，不因插件级常驻越权直曝。
		if meta.Defer || strings.HasPrefix(name, "mcp__") || meta.Category == "mcp" {
			continue
		}
		pid := strings.TrimSpace(meta.Plugin)
		if pid == "" && reg != nil {
			if regMeta, ok := reg.ToolRegistrationMeta(name); ok {
				pid = strings.TrimSpace(regMeta.PluginID)
			}
		}
		if pid == "" || !isPinned(pid) {
			continue
		}
		if out == nil {
			out = make(map[string]bool)
		}
		out[name] = true
	}
	return out
}
