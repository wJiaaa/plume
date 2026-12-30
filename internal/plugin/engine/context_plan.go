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
	var (
		extraSegs    []prompt.ExtraSegmentInput
		eventInputs  []prompt.EventInput
		allowedTools map[string]struct{}
		hasToolLimit bool
	)

	if turnAgent != nil && turnAgent.Registry() != nil {
		hooks := turnAgent.Registry().Hooks()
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
		for hi, h := range hooks {
			if h.PromptHook == nil {
				continue
			}
			for si, sec := range h.PromptHook.StaticPromptSections(pctx) {
				if text := strings.TrimSpace(sec.Text); text != "" {
					extraSegs = append(extraSegs, prompt.ExtraSegmentInput{
						ID:             fmt.Sprintf("hook:static:%d:%d:%s", hi, si, strings.TrimSpace(sec.ID)),
						Layer:          prompt.LayerKnowledgeIndex,
						Category:       cmp.Or(strings.TrimSpace(sec.Category), "plugin"),
						Origin:         hookSectionOrigin(sec, h),
						PluginID:       h.PluginID,
						TrustLevel:     "untrusted_data",
						RawText:        text,
						MemoryEntryIDs: slices.Clone(sec.MemoryEntryIDs),
						Priority:       2,
					})
				}
			}
		}
		for hi, h := range hooks {
			if h.PromptHook == nil {
				continue
			}
			for si, sec := range h.PromptHook.DynamicPromptSections(pctx) {
				if text := strings.TrimSpace(sec.Text); text != "" {
					extraSegs = append(extraSegs, prompt.ExtraSegmentInput{
						ID:             fmt.Sprintf("hook:dynamic:%d:%d:%s", hi, si, strings.TrimSpace(sec.ID)),
						Layer:          prompt.LayerKnowledgeIndex,
						Category:       cmp.Or(strings.TrimSpace(sec.Category), "plugin"),
						Origin:         hookSectionOrigin(sec, h),
						PluginID:       h.PluginID,
						TrustLevel:     "untrusted_data",
						RawText:        text,
						MemoryEntryIDs: slices.Clone(sec.MemoryEntryIDs),
						Priority:       2,
					})
				}
			}
		}
		// 通用透传插件注册的 v2.13 InterceptModelContext（ModelContextPatch）：
		// 命名空间隔离的 epoch 贡献进 S3，turn/step 贡献进 H2，三态 AllowTools 按单向交集叠加；
		// 限制单钩子 800ms 超时与 panic 隔离。
		patchState := agent.NewModelContextPatchState(hostToolNames)
		nowMs := time.Now().UnixMilli()
		for _, h := range hooks {
			if h.TransformModelContext == nil {
				continue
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
			})
			if !ok {
				continue
			}
			patchState.Apply(h, res, nowMs)
		}
		extraSegs = append(extraSegs, patchState.EpochSegments()...)
		eventInputs = append(eventInputs, patchState.EventInputs()...)
		allowedTools, hasToolLimit = patchState.AllowedTools()
	}
	allowedTools, hasToolLimit = agent.ApplyRoleToolCeiling(state.Role, hostToolNames, allowedTools, hasToolLimit)
	if state.Role != nil && strings.EqualFold(strings.TrimSpace(state.Role.MemoryAccess), "none") {
		filtered := extraSegs[:0]
		for _, seg := range extraSegs {
			if strings.EqualFold(strings.TrimSpace(seg.Origin), "memory") ||
				strings.EqualFold(strings.TrimSpace(seg.Category), "memory") ||
				seg.ID == "memory" || strings.HasPrefix(seg.ID, "memory:") {
				continue
			}
			filtered = append(filtered, seg)
		}
		extraSegs = filtered
	}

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

	plan := prompt.NewContextCompiler().Compile(prompt.CompileInput{
		SessionID:          state.SessionID,
		TurnID:             state.TurnID,
		StepIndex:          state.StepIndex,
		Version:            state.Version,
		CWD:                state.Scope.CWD,
		ChatWorkspace:      state.Scope.ChatWorkspace,
		ProjectRoots:       slices.Clone(state.Scope.ExtraRoots),
		IsolatedWorktree:   state.Scope.IsolatedWorktree,
		IsolatedContext:    state.Scope.IsolatedContext,
		ScratchDir:         state.Scope.ScratchDir,
		Persona:            state.Persona.Persona,
		PersonaPresetID:    state.Persona.PresetID,
		Tone:               state.Persona.Tone,
		CustomInstructions: state.Persona.CustomInstructions,
		Role:               roleInput,
		ExtraSegments:      extraSegs,
		Events:             eventInputs,
	})

	corePrompt := projectExternalCorePrompt(state, plan)
	turnContext := projectExternalTurnContext(plan, planModeText)
	trimmed := make(map[string]bool, len(plan.TrimmedIDs))
	for _, id := range plan.TrimmedIDs {
		trimmed[id] = true
	}
	var promptedMemIDs []string
	seenMem := make(map[string]bool)
	for _, seg := range extraSegs {
		if trimmed[seg.ID] || len(seg.MemoryEntryIDs) == 0 {
			continue
		}
		for _, id := range seg.MemoryEntryIDs {
			clean := strings.TrimSpace(id)
			if clean == "" || seenMem[clean] {
				continue
			}
			seenMem[clean] = true
			promptedMemIDs = append(promptedMemIDs, clean)
		}
	}
	if turnAgent != nil && strings.TrimSpace(state.SessionID) != "" {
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
	return ExternalCompiledContext{
		State:             state,
		Plan:              plan,
		CorePrompt:        corePrompt,
		TurnContext:       turnContext,
		AllowedTools:      allowedTools,
		HasToolLimit:      hasToolLimit,
		PromptedMemoryIDs: promptedMemIDs,
	}
}

// projectExternalCorePrompt 将统一编译的 ContextPlan 投影为外部 CLI 的会话级静态系统提示词前缀：
// 绝不重复倾倒内置默认宪章、环境样板或未修改的内置默认预设，也不混入 H2 瞬时事件；仅保留自定义/覆写人格、
// 非默认语气、个人全局指令（隔离态与 PersonaPolicy=replace/none 自动抑制）、绑定角色职责、S3 静态/知识/epoch 插件段与选择卡规则。
func projectExternalCorePrompt(state agent.ExecutionState, plan prompt.ContextPlan) string {
	var parts []string
	personaPolicy := ""
	if state.Role != nil {
		personaPolicy = strings.ToLower(strings.TrimSpace(state.Role.PersonaPolicy))
	}
	if personaPolicy != "none" {
		var personaPtr *prompt.Persona
		customInst := state.Persona.CustomInstructions
		if personaPolicy == "replace" {
			customInst = ""
		} else if state.Persona.CustomOrOverridden {
			p := state.Persona.Persona
			personaPtr = &p
		}
		if userPrompt := strings.TrimSpace(prompt.BuildExternalUserPrompt(prompt.ExternalUserPromptInput{
			Persona:            personaPtr,
			CustomInstructions: customInst,
			Tone:               state.Persona.Tone,
		})); userPrompt != "" {
			parts = append(parts, userPrompt)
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
		strings.HasPrefix(src, "persona:") ||
		strings.HasPrefix(src, "tone:") ||
		src == "user:instructions" ||
		strings.HasPrefix(src, "workspace:") ||
		strings.HasPrefix(src, "project:")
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
