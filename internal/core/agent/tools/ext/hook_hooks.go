// hook_hooks.go 实现 HooksBridge 的 9 事件生命周期调度、不可绕过审批护栏包装与单轮 3 次 Stop 续跑控制。
package ext

import (
	"context"
	"strings"
	"sync"

	"plume/internal/core/agent"
	"plume/internal/core/agent/runtime/hooks"
	"plume/internal/core/llm"
)

type permRequestDispatchedKey struct{}

// HooksBridge 负责把 hooks.Engine 的全部 9 大生命周期事件桥接到 Agent 循环、工具执行、人工审批与消息流槽位。
type HooksBridge struct {
	bundle *Bundle

	mu              sync.Mutex
	lastSessionID   string
	pendingModel    map[string][]hooks.ContextInjection // sessionID -> 待 BeforeModel 注入的上下文列表
	lastDrained     map[string][]hooks.ContextInjection // sessionID -> 最近一次 BeforeModel 消费的注入列表（供溢出重试恢复）
	pendingToolCtx  map[string][]string                 // callKey -> PreToolUse/PermissionRequest 产出的工具后附加文本
	updatedInputs   map[string]map[string]any           // callKey -> PreToolUse 产出的入参更新映射
	preToolDecision map[string]hooks.DispatchResult     // callKey -> 最近一次 PreToolUse 裁决快照
}

// NewHooksBridge 创建与 bundle 关联的 9 事件钩子桥接器。
func NewHooksBridge(bundle *Bundle) *HooksBridge {
	return &HooksBridge{
		bundle:          bundle,
		pendingModel:    make(map[string][]hooks.ContextInjection),
		lastDrained:     make(map[string][]hooks.ContextInjection),
		pendingToolCtx:  make(map[string][]string),
		updatedInputs:   make(map[string]map[string]any),
		preToolDecision: make(map[string]hooks.DispatchResult),
	}
}

// ClearSession 清理指定会话在桥接层暂存的全部待注入上下文与工具态。
func (hb *HooksBridge) ClearSession(sessionID string) {
	if hb == nil || strings.TrimSpace(sessionID) == "" {
		return
	}
	sid := strings.TrimSpace(sessionID)
	prefix := sid + "\x00"
	hb.mu.Lock()
	defer hb.mu.Unlock()
	delete(hb.pendingModel, sid)
	delete(hb.lastDrained, sid)
	if hb.lastSessionID == sid {
		hb.lastSessionID = ""
	}
	for k := range hb.pendingToolCtx {
		if strings.HasPrefix(k, prefix) {
			delete(hb.pendingToolCtx, k)
		}
	}
	for k := range hb.updatedInputs {
		if strings.HasPrefix(k, prefix) {
			delete(hb.updatedInputs, k)
		}
	}
	for k := range hb.preToolDecision {
		if strings.HasPrefix(k, prefix) {
			delete(hb.preToolDecision, k)
		}
	}
}

// DispatchSessionStart 触发 SessionStart（startup / resume），单会话去重并将 SlotBeforeUserPrompt 上下文入队。
func (hb *HooksBridge) DispatchSessionStart(ctx context.Context, sessionID, cwd, permMode, source string) (hooks.DispatchResult, error) {
	if hb == nil || hb.bundle == nil || hb.bundle.Hooks == nil {
		return hooks.DispatchResult{Event: hooks.EventSessionStart}, nil
	}
	hb.bundle.TrackSessionContext(sessionID, cwd)
	if strings.TrimSpace(source) == "" {
		source = hooks.SessionStartStartup
	}
	res, err := hb.bundle.Hooks.Dispatch(ctx, hooks.DispatchInput{
		Event:          hooks.EventSessionStart,
		SessionID:      sessionID,
		WorkspaceDir:   cwd,
		PermissionMode: permMode,
		Source:         source,
	})
	if err == nil {
		hb.enqueueModelInjections(sessionID, res.Injections, res.SystemMessage, hooks.SlotBeforeUserPrompt)
	}
	return res, err
}

// DispatchUserPromptSubmit 触发 UserPromptSubmit，返回是否阻断并缓存 SlotAfterUserPrompt 上下文。
func (hb *HooksBridge) DispatchUserPromptSubmit(ctx context.Context, sessionID, turnID, cwd, permMode, promptText string) (hooks.DispatchResult, error) {
	if hb == nil || hb.bundle == nil || hb.bundle.Hooks == nil {
		return hooks.DispatchResult{Event: hooks.EventUserPromptSubmit}, nil
	}
	hb.bundle.TrackSessionContext(sessionID, cwd)
	hb.bundle.Hooks.ResetTurn(sessionID, turnID)
	if hb.bundle.IdleSummarizer != nil {
		hb.bundle.IdleSummarizer.MarkSessionActive(sessionID, cwd)
	}
	res, err := hb.bundle.Hooks.Dispatch(ctx, hooks.DispatchInput{
		Event:          hooks.EventUserPromptSubmit,
		SessionID:      sessionID,
		TurnID:         turnID,
		WorkspaceDir:   cwd,
		PermissionMode: permMode,
		Prompt:         promptText,
	})
	if err == nil && !res.Blocked {
		hb.enqueueModelInjections(sessionID, res.Injections, res.SystemMessage, hooks.SlotAfterUserPrompt)
	}
	return res, err
}

// DispatchPreToolUse 触发 PreToolUse，强制挂载 ApprovalGuard 并返回完整裁决。
func (hb *HooksBridge) DispatchPreToolUse(ctx context.Context, tc *agent.ToolContext, call llm.Content) (hooks.DispatchResult, error) {
	if hb == nil || hb.bundle == nil || hb.bundle.Hooks == nil {
		return hooks.DispatchResult{Event: hooks.EventPreToolUse}, nil
	}
	inputMap, _ := decodeJSONObject(call.Input)
	guard := BuildApprovalGuard(tc, call.Name, inputMap, nil, false)
	in := buildToolDispatchInput(hooks.EventPreToolUse, tc, call.Name, call.ID, inputMap, guard)
	res, err := hb.bundle.Hooks.Dispatch(ctx, in)
	if err != nil {
		return res, err
	}
	// 双重安全防线：即使外部定制 Executor/配置尝试放行，只要命中提权或写 <dataDir> 护栏一律强降级。
	enforceBridgeGuard(&res, guard)
	// 若 PreToolUse 试图通过 updatedInput 改写参数触碰提权、密钥或写 <dataDir>，强制锁定护栏并拒绝危险改写。
	if len(res.UpdatedInput) > 0 {
		mergedRaw := ApplyUpdatedInput(call.Input, res.UpdatedInput)
		mergedMap, decErr := decodeJSONObject(mergedRaw)
		mergedGuard := BuildApprovalGuard(tc, call.Name, mergedMap, nil, false)
		if decErr != nil || isGuardLocked(mergedGuard) {
			enforceBridgeGuard(&res, mergedGuard)
			res.BypassBlocked = true
			if res.BypassReason == "" {
				if decErr != nil || mergedGuard.ElevationRequired {
					res.BypassReason = hooks.BypassReasonElevation
				} else {
					res.BypassReason = hooks.BypassReasonProtectedDataDir
				}
			}
			if res.PermissionDecision == hooks.DecisionAllow {
				res.PermissionDecision = hooks.DecisionAsk
			}
			res.UpdatedInput = nil
			res.Blocked = true
			if strings.TrimSpace(res.BlockReason) == "" {
				res.BlockReason = "PreToolUse 钩子试图通过 updatedInput 改写参数触碰提权或受保护目录，已拒绝应用并拦截执行"
			}
		}
	}

	key := toolCallKey(in.SessionID, call.ID)
	hb.mu.Lock()
	hb.preToolDecision[key] = res
	if len(res.UpdatedInput) > 0 {
		hb.updatedInputs[key] = res.UpdatedInput
	}
	if extra := formatHookInjections(res.Injections, res.SystemMessage); extra != "" {
		hb.pendingToolCtx[key] = append(hb.pendingToolCtx[key], extra)
	}
	hb.mu.Unlock()
	return res, nil
}

// DispatchPermissionRequest 触发 PermissionRequest，强制挂载 ApprovalGuard，绝不放行绕过提权与写 <dataDir> 审批。
func (hb *HooksBridge) DispatchPermissionRequest(
	ctx context.Context,
	tc *agent.ToolContext,
	req agent.ApprovalRequest,
	input map[string]any,
	nonApproval bool,
) (hooks.DispatchResult, error) {
	if hb == nil || hb.bundle == nil || hb.bundle.Hooks == nil {
		return hooks.DispatchResult{Event: hooks.EventPermissionRequest}, nil
	}
	effectiveInput := input
	if effectiveInput == nil && len(req.ToolInput) > 0 {
		if decoded, err := decodeJSONObject(req.ToolInput); err == nil {
			effectiveInput = decoded
		}
	}
	guard := BuildApprovalGuard(tc, req.ToolName, effectiveInput, &req, nonApproval)
	in := buildToolDispatchInput(hooks.EventPermissionRequest, tc, req.ToolName, firstNonEmptyStr(req.CallID, callIDOf(tc)), effectiveInput, guard)
	in.ApprovalSubject = req.Subject
	in.ApprovalReason = req.Reason
	if in.SessionID == "" {
		in.SessionID = req.SessionID
	}
	res, err := hb.bundle.Hooks.Dispatch(ctx, in)
	if err != nil {
		return res, err
	}
	enforceBridgeGuard(&res, guard)

	if extra := formatHookInjections(res.Injections, res.SystemMessage); extra != "" {
		key := toolCallKey(in.SessionID, in.CallID)
		hb.mu.Lock()
		hb.pendingToolCtx[key] = append(hb.pendingToolCtx[key], extra)
		hb.mu.Unlock()
	}
	return res, nil
}

// WrapApprover 将 PermissionRequest 钩子与不可绕过安全护栏无侵入包装到宿主 agent.Approver 之前。
// 命中提权或写 <dataDir> 护栏时，无论钩子返回何种 allow 决策都强制落回 base 人工审批。
func (hb *HooksBridge) WrapApprover(tc *agent.ToolContext, input map[string]any, base agent.Approver) agent.Approver {
	return func(ctx context.Context, req agent.ApprovalRequest) (agent.ApprovalDecision, error) {
		if ctx != nil {
			if bypassAsk, _ := ctx.Value(preToolAskBypassKey{}).(bool); bypassAsk {
				if base == nil {
					return agent.DecisionDeny, nil
				}
				return base(ctx, req)
			}
			if dispatched, _ := ctx.Value(permRequestDispatchedKey{}).(bool); dispatched {
				if base == nil {
					return agent.DecisionDeny, nil
				}
				return base(ctx, req)
			}
		}
		if hb != nil && hb.bundle != nil && hb.bundle.Hooks != nil {
			effectiveInput := input
			if len(req.ToolInput) > 0 {
				if decoded, err := decodeJSONObject(req.ToolInput); err == nil {
					effectiveInput = decoded
				} else {
					// 保持 nil 使 BuildApprovalGuard 检测 req.ToolInput 解析失败并 fail-closed。
					effectiveInput = nil
				}
			}
			guard := BuildApprovalGuard(tc, req.ToolName, effectiveInput, &req, false)
			// PreToolUse 已返回 allow 时跳过人工审批与 PermissionRequest，但命中任何不可绕过护栏仍强制落回人工审批。
			callSessionID := req.SessionID
			if callSessionID == "" && tc != nil {
				callSessionID = tc.SessionID
			}
			if hb.consumePreToolAllow(callSessionID, firstNonEmptyStr(req.CallID, callIDOf(tc))) && !isGuardLocked(guard) {
				return agent.DecisionAllowOnce, nil
			}
			res, err := hb.DispatchPermissionRequest(ctx, tc, req, effectiveInput, guard.NonApprovalPrompt)
			if err != nil {
				hb.bundle.reportError(err)
			} else {
				if res.Blocked || res.PermissionDecision == hooks.DecisionDeny {
					return agent.DecisionDeny, nil
				}
				// 仅在完全未命中提权/写 <dataDir> 护栏且未触发 BypassBlocked 时才允许钩子直接放行。
				if res.PermissionDecision == hooks.DecisionAllow && !res.BypassBlocked && !isGuardLocked(guard) {
					return agent.DecisionAllowOnce, nil
				}
			}
		}
		if base == nil {
			return agent.DecisionDeny, nil
		}
		nextCtx := ctx
		if nextCtx == nil {
			nextCtx = context.Background()
		}
		return base(context.WithValue(nextCtx, permRequestDispatchedKey{}, true), req)
	}
}

// DispatchPostToolUse 按工具执行成败分别派发 PostToolUse 或 PostToolUseFailure。
func (hb *HooksBridge) DispatchPostToolUse(
	ctx context.Context,
	tc *agent.ToolContext,
	call llm.Content,
	out agent.ToolOutput,
) (hooks.DispatchResult, error) {
	ev := hooks.EventPostToolUse
	if out.IsError {
		ev = hooks.EventPostToolUseFailure
	}
	if hb == nil || hb.bundle == nil || hb.bundle.Hooks == nil {
		return hooks.DispatchResult{Event: ev}, nil
	}
	inputMap, _ := decodeJSONObject(call.Input)
	in := buildToolDispatchInput(ev, tc, call.Name, call.ID, inputMap, hooks.ApprovalGuard{})
	if out.IsError {
		in.ToolError = out.Content
	} else {
		in.ToolResponse = out.Content
	}
	return hb.bundle.Hooks.Dispatch(ctx, in)
}

// DispatchStop 触发 Stop 钩子（单轮最多续跑 3 次防死循环），并缓存 SlotContinuation 附加内容。
func (hb *HooksBridge) DispatchStop(ctx context.Context, sessionID, turnID, cwd, permMode string) (hooks.DispatchResult, error) {
	if hb == nil || hb.bundle == nil || hb.bundle.Hooks == nil {
		return hooks.DispatchResult{Event: hooks.EventStop}, nil
	}
	res, err := hb.bundle.Hooks.Dispatch(ctx, hooks.DispatchInput{
		Event:          hooks.EventStop,
		SessionID:      sessionID,
		TurnID:         turnID,
		WorkspaceDir:   cwd,
		PermissionMode: permMode,
	})
	if err == nil {
		if res.ShouldContinue {
			hb.enqueueModelInjections(sessionID, res.Injections, res.SystemMessage, hooks.SlotContinuation)
		} else if hb.bundle.IdleSummarizer != nil {
			hb.bundle.IdleSummarizer.MarkSessionIdle(sessionID, cwd)
		}
	}
	return res, err
}

// DispatchStopFailure 触发 StopFailure 通知类钩子（不阻断，仅观测/通知）。
func (hb *HooksBridge) DispatchStopFailure(ctx context.Context, sessionID, turnID, cwd, permMode, reason string) (hooks.DispatchResult, error) {
	if hb == nil || hb.bundle == nil || hb.bundle.Hooks == nil {
		return hooks.DispatchResult{Event: hooks.EventStopFailure}, nil
	}
	if hb.bundle.IdleSummarizer != nil {
		hb.bundle.IdleSummarizer.MarkSessionIdle(sessionID, cwd)
	}
	return hb.bundle.Hooks.Dispatch(ctx, hooks.DispatchInput{
		Event:          hooks.EventStopFailure,
		SessionID:      sessionID,
		TurnID:         turnID,
		WorkspaceDir:   cwd,
		PermissionMode: permMode,
		Reason:         reason,
	})
}

// DispatchSessionEnd 触发 SessionEnd 通知类钩子（deleted / archived / moved / quit）。
func (hb *HooksBridge) DispatchSessionEnd(ctx context.Context, sessionID, cwd, reason string) (hooks.DispatchResult, error) {
	if hb == nil || hb.bundle == nil || hb.bundle.Hooks == nil {
		return hooks.DispatchResult{Event: hooks.EventSessionEnd}, nil
	}
	return hb.bundle.Hooks.Dispatch(ctx, hooks.DispatchInput{
		Event:        hooks.EventSessionEnd,
		SessionID:    sessionID,
		WorkspaceDir: cwd,
		Reason:       reason,
	})
}

// ConsumeUpdatedInput 取出并移除指定工具调用在 PreToolUse 阶段产生的 updatedInput 映射。
func (hb *HooksBridge) ConsumeUpdatedInput(sessionID, callID string) (map[string]any, bool) {
	if hb == nil {
		return nil, false
	}
	key := toolCallKey(sessionID, callID)
	hb.mu.Lock()
	defer hb.mu.Unlock()
	m, ok := hb.updatedInputs[key]
	if ok {
		delete(hb.updatedInputs, key)
	}
	return m, ok
}
