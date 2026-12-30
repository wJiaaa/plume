// context_plan.go 承载外部 CLI 回合的统一 ContextResolver + ContextCompiler 编译、外部提示词投影与 RequestGate 解析。
package engine

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"plume/internal/core/agent"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/session"
)

// ExternalCompiledContext 汇总外部 CLI 回合经统一 ContextResolver + ContextCompiler 编译后的静态前缀与动态回合投影结果。
type ExternalCompiledContext struct {
	State             agent.ExecutionState
	Plan              prompt.ContextPlan
	CorePrompt        string
	TurnContext       string
	AllowedTools      map[string]struct{}
	HasToolLimit      bool
	ToolSchemas       map[string]map[string]any
	PromptedMemoryIDs []string
}

// BuildSystemPromptAppend 按统一 ContextResolver + ContextCompiler 管线收集外部引擎应遵循的宿主上下文增量：
// 用户自建/覆写预设 + 自定义指令 + 非默认语气 -> 活跃 Hook/model.context -> 顶层 Plan 规划指引 -> 顶层非代管决策选择卡指引。
// 绝不将 Plume 未修改的内置默认预设系统提示词灌给外部执行引擎。
func BuildSystemPromptAppend(turnAgent *agent.Kernel, req agent.TurnRequest, effReadOnly bool) string {
	sysAppend, _, _ := PrepareExternalModelContext(turnAgent, req, effReadOnly, nil)
	return sysAppend
}

// PrepareExternalModelContext 在绑定外部引擎 MCP 工具桥之前统一执行宿主上下文编译与 model.context 拦截器，
// 返回系统提示词增量及单向收紧后的回合级宿主 MCP allowTools 集合（绝不放宽宿主/Plan/子会话/原生差集已排除的工具）。
func PrepareExternalModelContext(
	turnAgent *agent.Kernel,
	req agent.TurnRequest,
	effReadOnly bool,
	hostToolNames []string,
) (sysAppend string, allowedTools map[string]struct{}, hasToolLimit bool) {
	resolver := resolveContextResolver(turnAgent, nil)
	state, _ := resolver.Resolve(context.Background(), agent.ResolveInput{
		SessionID:      req.SessionID,
		TurnID:         req.TurnID,
		Purpose:        agent.PurposeConversation,
		Request:        req,
		Permission:     req.Permission,
		PersistPersona: strings.TrimSpace(req.SessionID) != "",
	})
	if effReadOnly && !state.Scope.EffectiveReadOnly() {
		if state.Control.IsTopLevel {
			state.Scope.PlanReadOnly = true
		} else {
			state.Scope.InheritedReadOnly = true
		}
	}
	compiled := CompileExternalContextPlan(turnAgent, state, req, hostToolNames)
	return TruncateUTF8ByBytes(compiled.CorePrompt, MaxSystemPromptAppendBytes, "\n...[truncated]"), compiled.AllowedTools, compiled.HasToolLimit
}

// CompileExternalContextPlan 复用与内置 DefaultHarness 同源的 ContextCompiler 编译只读 ContextPlan，
// 并将外部 CLI 所需的自定义人格覆写、角色职责、Hook/model.context 贡献、Plan 与选择卡规则投影为 CorePrompt。
func CompileExternalContextPlan(
	turnAgent *agent.Kernel,
	state agent.ExecutionState,
	req agent.TurnRequest,
	hostToolNames []string,
) ExternalCompiledContext {
	effReadOnly := state.Scope.EffectiveReadOnly()
	var hooks []agent.Hook
	if turnAgent != nil && turnAgent.Registry() != nil {
		hooks = turnAgent.Registry().Hooks()
	}
	memoryDenied := state.Role != nil && strings.EqualFold(strings.TrimSpace(state.Role.MemoryAccess), "none")
	extraSegs := collectExternalHookExtraSegments(hooks, state, memoryDenied)

	var planModeText string
	if effReadOnly && state.Control.IsTopLevel {
		plansDir := ""
		if sdir := strings.TrimSpace(state.Scope.ScratchDir); sdir != "" {
			plansDir = sdir + "/plans"
		}
		// 因为 Plan 模式可在同一会话中途开启并在审批续跑时退出，所以将其归入回合动态上下文而非静态系统前缀，避免击穿 Prompt Cache。
		planModeText = strings.TrimSpace(prompt.PlanModePrompt(plansDir))
	}
	// 因为决策选择卡（```choices）渲染与点击发送对所有引擎通用，且 Plan 模式可在同会话中途开关，
	// 所以仅按会话基态资格（忽略临时 PlanReadOnly 切换）决定是否编入静态前缀，避免切 Plan 击穿 Prompt Cache；
	// 规划回合实际的交互拦截仍由 TurnAcc.AllowChoices 与 TurnContext 中的 PlanModePrompt 双重保证。
	if externalSessionAllowsChoicesPrompt(state) {
		if choicesText := strings.TrimSpace(workflow.ChoicesPrompt); choicesText != "" {
			extraSegs = append(extraSegs, prompt.ExtraSegmentInput{
				ID:         "external:choices",
				Layer:      prompt.LayerKnowledgeIndex,
				Category:   "workflow",
				Origin:     "kernel",
				TrustLevel: "system",
				RawText:    choicesText,
				Priority:   3,
				PreEncoded: true,
			})
		}
	}

	var roleInput *prompt.RoleSectionInput
	if state.Role != nil {
		roleInput = &prompt.RoleSectionInput{
			ID:            state.Role.ID,
			Duty:          state.Role.Duty,
			ExtraRules:    state.Role.ExtraRules,
			PluginID:      state.Role.PluginID,
			Origin:        state.Role.Origin,
			PersonaPolicy: state.Role.PersonaPolicy,
		}
	}

	var personalInst *prompt.ProjectInstruction
	dataDir := cmp.Or(strings.TrimSpace(state.Scope.DataDir), strings.TrimSpace(req.Scope.DataDir))
	if !state.Scope.IsolatedContext && dataDir != "" {
		if pi, ok := prompt.LoadPersonalProjectInstruction(dataDir, state.Scope.CWD); ok {
			personalInst = &pi
		}
	}

	compiler := prompt.NewContextCompiler()
	compileIn := prompt.CompileInput{
		SessionID:                  state.SessionID,
		TurnID:                     state.TurnID,
		StepIndex:                  state.StepIndex,
		Version:                    state.Version,
		CWD:                        state.Scope.CWD,
		ChatWorkspace:              state.Scope.ChatWorkspace,
		ProjectRoots:               slices.Clone(state.Scope.ExtraRoots),
		IsolatedWorktree:           state.Scope.IsolatedWorktree,
		IsolatedContext:            state.Scope.IsolatedContext,
		ScratchDir:                 state.Scope.ScratchDir,
		Persona:                    state.Persona.Persona,
		PersonaPresetID:            state.Persona.PresetID,
		Tone:                       state.Persona.Tone,
		CustomInstructions:         state.Persona.CustomInstructions,
		Role:                       roleInput,
		PersonalProjectInstruction: personalInst,
		ExtraSegments:              extraSegs,
	}

	baseEditable := compiler.BuildEditableSegments(compileIn)
	patchState := applyExternalModelContextPatches(hooks, state, effReadOnly, baseEditable, hostToolNames)

	finalEditable := patchState.FinalSegments()
	if memoryDenied {
		finalEditable = filterDeniedMemorySegments(finalEditable)
	}
	allowedTools, hasToolLimit := patchState.AllowedTools()
	allowedTools, hasToolLimit = agent.ApplyRoleToolCeiling(state.Role, hostToolNames, allowedTools, hasToolLimit)

	compileIn.Events = patchState.EventInputs()
	plan := compiler.Finalize(compileIn, finalEditable)

	corePrompt := projectExternalCorePrompt(state, plan, patchState.RewroteSections())
	turnContext := projectExternalTurnContext(plan, planModeText)
	promptedMemIDs := collectExternalPromptedMemoryIDs(extraSegs, plan)
	recordExternalContextManifest(turnAgent, state, plan, hostToolNames, allowedTools, hasToolLimit)
	return ExternalCompiledContext{
		State:             state,
		Plan:              plan,
		CorePrompt:        corePrompt,
		TurnContext:       turnContext,
		AllowedTools:      allowedTools,
		HasToolLimit:      hasToolLimit,
		ToolSchemas:       patchState.ToolSchemas(),
		PromptedMemoryIDs: promptedMemIDs,
	}
}

func collectExternalHookExtraSegments(hooks []agent.Hook, state agent.ExecutionState, memoryDenied bool) []prompt.ExtraSegmentInput {
	if len(hooks) == 0 {
		return nil
	}
	pctx := agent.PromptHookContext{
		SessionID:       state.SessionID,
		CWD:             state.Scope.CWD,
		ParentID:        state.Control.ParentSessionID,
		IsChild:         !state.Control.IsTopLevel || state.Control.ParentSessionID != "",
		IsolatedContext: state.Scope.IsolatedContext,
		ExtraRoots:      slices.Clone(state.Scope.ExtraRoots),
	}
	if state.Role != nil {
		pctx.RoleID = state.Role.ID
		pctx.MemoryAccess = state.Role.MemoryAccess
	}
	var extraSegs []prompt.ExtraSegmentInput
	appendHookSecs := func(prefix string, fetch func(agent.SessionPromptHook) []prompt.Section) {
		for hi, h := range hooks {
			if h.PromptHook == nil {
				continue
			}
			for si, sec := range fetch(h.PromptHook) {
				text := strings.TrimSpace(sec.Text)
				if text == "" {
					continue
				}
				seg := prompt.ExtraSegmentInput{
					ID:             fmt.Sprintf("hook:%s:%d:%d:%s", prefix, hi, si, strings.TrimSpace(sec.ID)),
					Layer:          prompt.LayerKnowledgeIndex,
					Category:       cmp.Or(strings.TrimSpace(sec.Category), "plugin"),
					Origin:         hookSectionOrigin(sec, h),
					PluginID:       h.PluginID,
					TrustLevel:     "untrusted_data",
					RawText:        text,
					MemoryEntryIDs: slices.Clone(sec.MemoryEntryIDs),
					Priority:       2,
				}
				if memoryDenied && isExternalMemorySegmentMeta(seg.Origin, seg.Category, seg.ID) {
					continue
				}
				extraSegs = append(extraSegs, seg)
			}
		}
	}
	appendHookSecs("static", func(ph agent.SessionPromptHook) []prompt.Section { return ph.StaticPromptSections(pctx) })
	appendHookSecs("dynamic", func(ph agent.SessionPromptHook) []prompt.Section { return ph.DynamicPromptSections(pctx) })
	return extraSegs
}

func applyExternalModelContextPatches(
	hooks []agent.Hook,
	state agent.ExecutionState,
	effReadOnly bool,
	baseEditable []prompt.Segment,
	hostToolNames []string,
) *agent.ModelContextPatchState {
	allowRewrite := !state.Scope.IsolatedContext && state.Role == nil
	patchState := agent.NewModelContextPatchState(baseEditable, hostToolNames, allowRewrite)
	nowMs := time.Now().UnixMilli()
	for _, h := range agent.SortHooksStable(hooks) {
		if h.TransformModelContext == nil {
			continue
		}
		var hookSections []prompt.Section
		if allowRewrite && h.CanRewritePrompt {
			hookSections = patchState.EditableSections()
		}
		res, ok := invokeModelContextHookSafe(h.TransformModelContext, agent.ModelContextInput{
			SessionID:       state.SessionID,
			SessionOwner:    state.Control.Owner,
			TurnID:          state.TurnID,
			Scope:           state.Scope.CWD,
			CWD:             state.Scope.CWD,
			PermissionMode:  state.Scope.Permission,
			ReadOnly:        effReadOnly,
			IsolatedContext: state.Scope.IsolatedContext,
			ToolNames:       patchState.ToolNames(),
			OwnSections:     patchState.OwnSections(h),
			Sections:        hookSections,
		})
		if !ok {
			continue
		}
		patchState.Apply(h, res, nowMs)
	}
	return patchState
}

func filterDeniedMemorySegments(segs []prompt.Segment) []prompt.Segment {
	filtered := segs[:0]
	for _, seg := range segs {
		if isExternalMemorySegmentMeta(seg.Prov.Origin, seg.Category, seg.ID) {
			continue
		}
		filtered = append(filtered, seg)
	}
	return filtered
}

func isExternalMemorySegmentMeta(origin, category, id string) bool {
	return strings.EqualFold(strings.TrimSpace(origin), "memory") ||
		strings.EqualFold(strings.TrimSpace(category), "memory") ||
		id == "memory" || strings.HasPrefix(id, "memory:")
}

func collectExternalPromptedMemoryIDs(extraSegs []prompt.ExtraSegmentInput, plan prompt.ContextPlan) []string {
	trimmed := make(map[string]bool, len(plan.TrimmedIDs))
	for _, id := range plan.TrimmedIDs {
		trimmed[id] = true
	}
	kept := make(map[string]bool, len(plan.PrefixSegments))
	for _, seg := range plan.PrefixSegments {
		kept[seg.ID] = true
	}
	var out []string
	seen := make(map[string]bool)
	for _, seg := range extraSegs {
		if trimmed[seg.ID] || !kept[seg.ID] || len(seg.MemoryEntryIDs) == 0 {
			continue
		}
		for _, id := range seg.MemoryEntryIDs {
			clean := strings.TrimSpace(id)
			if clean == "" || seen[clean] {
				continue
			}
			seen[clean] = true
			out = append(out, clean)
		}
	}
	return out
}

func recordExternalContextManifest(
	turnAgent *agent.Kernel,
	state agent.ExecutionState,
	plan prompt.ContextPlan,
	hostToolNames []string,
	allowedTools map[string]struct{},
	hasToolLimit bool,
) {
	if turnAgent == nil || strings.TrimSpace(state.SessionID) == "" {
		return
	}
	directCount := len(hostToolNames)
	if hasToolLimit {
		directCount = 0
		for _, name := range hostToolNames {
			if _, ok := allowedTools[name]; ok {
				directCount++
			}
		}
	}
	var lastAttrPtr *session.TraceCacheAttribution
	if la, ok := turnAgent.SpendTracker().LastAttribution(state.SessionID); ok {
		lastAttrPtr = &la
	}
	turnAgent.RecordContextManifest(agent.BuildContextManifest(state, plan, directCount, 0, lastAttrPtr, time.Now()))
}

// projectExternalCorePrompt 将统一编译的 ContextPlan 投影为外部 CLI 的会话级静态系统提示词前缀：
// 绝不重复倾倒内置默认宪章、环境样板或未修改的内置默认预设，也不混入 H2 瞬时事件；仅保留自定义/覆写人格（未由 prompt.rewrite 插件接管时）、
// 非默认语气、个人全局指令（隔离态与 PersonaPolicy=replace/none 自动抑制）、绑定角色职责、获授 prompt.rewrite 改写段、S3 插件段与选择卡规则。
func projectExternalCorePrompt(state agent.ExecutionState, plan prompt.ContextPlan, rewroteSections bool) string {
	var parts []string
	personaPolicy := ""
	if state.Role != nil {
		personaPolicy = strings.ToLower(strings.TrimSpace(state.Role.PersonaPolicy))
	}
	if personaPolicy != "none" {
		var personaPtr *prompt.Persona
		customInst := state.Persona.CustomInstructions
		tone := state.Persona.Tone
		if personaPolicy == "replace" {
			customInst = ""
		} else if !rewroteSections && state.Persona.CustomOrOverridden {
			p := state.Persona.Persona
			personaPtr = &p
		}
		if rewroteSections {
			// 插件已接管人格与风格段，但用户手写的全局指令（userInstructions）属受保护段仍照常保留。
			tone = ""
		}
		if userPrompt := strings.TrimSpace(prompt.BuildExternalUserPrompt(prompt.ExternalUserPromptInput{
			Persona:            personaPtr,
			CustomInstructions: customInst,
			Tone:               tone,
		})); userPrompt != "" {
			parts = append(parts, userPrompt)
		}
		if personaPolicy != "replace" && !state.Scope.IsolatedContext {
			for _, seg := range plan.PrefixSegments {
				if seg.ID == "personalProjectInstructions" {
					if text := strings.TrimSpace(seg.RenderedText); text != "" {
						parts = append(parts, text)
					}
					break
				}
			}
		}
	}

	for _, seg := range plan.PrefixSegments {
		if isBuiltinCompilerSegment(seg) {
			continue
		}
		if text := strings.TrimSpace(seg.RenderedText); text != "" {
			parts = append(parts, text)
		}
	}
	return strings.Join(parts, "\n\n")
}

// projectExternalTurnContext 提取单回合动态事件段（H2 EventSegments 与可动态切换的 Plan 模式指引），
// 经独立 TurnContext 通道按 append-only 投递给外部引擎，避免改写系统前缀击穿模型缓存。
func projectExternalTurnContext(plan prompt.ContextPlan, planModeText string) string {
	var parts []string
	if text := strings.TrimSpace(planModeText); text != "" {
		parts = append(parts, text)
	}
	for _, ev := range plan.EventSegments {
		if text := strings.TrimSpace(ev.RenderedText); text != "" {
			parts = append(parts, text)
		}
	}
	return strings.Join(parts, "\n\n")
}

// isBuiltinCompilerSegment 按权威 Source.ID 识别 ContextCompiler 内置默认段，避免仅按裸段名误过滤插件同名段（如 identity）。
// externalSessionAllowsChoicesPrompt 判断会话基态是否允许编入静态 choices 提示词：
// 排除可随时开关的临时 PlanReadOnly 影响以保前缀缓存，同时严格遵守角色、隔离、代管、子会话、无人值守与永久只读限制。
func externalSessionAllowsChoicesPrompt(state agent.ExecutionState) bool {
	if state.Control.Interactions.Allows(workflow.InteractionChoices) {
		return true
	}
	if !state.Scope.PlanReadOnly || state.Scope.PolicyReadOnly || state.Scope.IsolationReadOnly || state.Scope.InheritedReadOnly {
		return false
	}
	unattended := state.Purpose == agent.PurposeBackgroundTask || !state.Control.Interactions.AllowAskUser
	var roleAllowed []string
	if state.Role != nil {
		roleAllowed = state.Role.Interactions
	}
	base := workflow.ResolveInteractionPolicy(workflow.InteractionPolicyInput{
		IsTopLevel:      state.Control.IsTopLevel,
		IsolatedContext: state.Scope.IsolatedContext,
		Stewarded:       state.Control.Kind == agent.ControlSteward,
		Unattended:      unattended,
		RoleAllowed:     roleAllowed,
	})
	return base.Allows(workflow.InteractionChoices)
}

func isBuiltinCompilerSegment(seg prompt.Segment) bool {
	src := seg.Source.ID
	return src == "kernel:charter" ||
		strings.HasPrefix(src, "default:") ||
		strings.HasPrefix(src, "persona:") ||
		strings.HasPrefix(src, "tone:") ||
		src == "user:instructions" ||
		strings.HasPrefix(src, "workspace:") ||
		strings.HasPrefix(src, "project:") ||
		strings.HasPrefix(src, "project_personal:")
}

func hookSectionOrigin(sec prompt.Section, h agent.Hook) string {
	id := strings.TrimSpace(sec.ID)
	if strings.EqualFold(strings.TrimSpace(sec.Category), "memory") || id == "memory" || strings.HasPrefix(id, "memory:") {
		return "memory"
	}
	if o := strings.TrimSpace(h.Origin); o != "" {
		return o
	}
	return "plugin"
}

func resolveContextResolver(turnAgent *agent.Kernel, store *session.Store) *agent.ContextResolver {
	if turnAgent != nil {
		if store == nil || turnAgent.Store() == store {
			return turnAgent.ContextResolver()
		}
		return agent.NewContextResolver(store, turnAgent.PresetStore(), turnAgent.EnabledHooks).
			WithRoleLookup(turnAgent.RoleResolver()).
			WithPolicyReadOnlyLookup(turnAgent.PolicyReadOnlyResolver()).
			WithPlanModeLookup(turnAgent.LivePlanMode)
	}
	return agent.NewContextResolver(store, nil, nil)
}

func resolveRequestGate(explicit agent.RequestGate, turnAgent *agent.Kernel, store *session.Store) agent.RequestGate {
	if explicit != nil {
		return explicit
	}
	if turnAgent != nil && (store == nil || turnAgent.Store() == store) {
		return turnAgent.RequestGate()
	}
	if store != nil {
		return agent.NewSerialRequestGate(store)
	}
	return nil
}
