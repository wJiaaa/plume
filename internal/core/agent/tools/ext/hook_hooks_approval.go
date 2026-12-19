// hook_hooks_approval.go 实现 PreToolUse 的 allow / ask 权限裁决与安全护栏复核桥接。
package ext

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"plume/internal/core/agent"
	"plume/internal/core/agent/runtime/hooks"
	"plume/internal/core/llm"
)

type preToolAskBypassKey struct{}

// consumePreToolAllow 原子查询并消费同一次调用在 PreToolUse 阶段产出的 DecisionAllow 裁决。
// 返回 true 仅表示 PreToolUse 建议放行；外层 WrapApprover 仍必须基于具体 ApprovalRequest 复核不可绕过护栏。
func (hb *HooksBridge) consumePreToolAllow(sessionID, callID string) bool {
	if hb == nil || strings.TrimSpace(callID) == "" {
		return false
	}
	key := toolCallKey(sessionID, callID)
	hb.mu.Lock()
	res, ok := hb.preToolDecision[key]
	if ok && res.PermissionDecision == hooks.DecisionAllow && !res.BypassBlocked && !res.Blocked {
		delete(hb.preToolDecision, key)
		hb.mu.Unlock()
		return true
	}
	hb.mu.Unlock()
	return false
}

// handlePreToolAsk 在 PreToolUse 明确要求人工确认（DecisionAsk）时走统一审批：请求批准出卡，完全访问直接放行，帮我批准自动拦下。
// 返回非空 ToolOutput 表示被拒、被拦或审批失败，需阻断本次工具执行。
func (hb *HooksBridge) handlePreToolAsk(
	ctx context.Context,
	tc *agent.ToolContext,
	call llm.Content,
	res hooks.DispatchResult,
) *agent.ToolOutput {
	// 若 BypassBlocked=true，表示原 allow 裁决因命中不可绕过护栏被降级，应交回工具自身带完整 Diff/风险上下文的人工审批流单次确认，避免重复弹窗。
	if res.PermissionDecision != hooks.DecisionAsk || res.BypassBlocked {
		return nil
	}
	reason := firstNonEmptyStr(res.PermissionReason, "PreToolUse 钩子要求人工确认后方可执行")
	if tc == nil {
		return &agent.ToolOutput{
			Content: reason,
			IsError: true,
			Status:  "denied",
			Summary: fmt.Sprintf("%s: 钩子要求确认但审批通道不可用", call.Name),
		}
	}
	effInput := call.Input
	if len(tc.UpdatedToolInput) > 0 {
		effInput = tc.UpdatedToolInput
	}
	askCtx := ctx
	if askCtx == nil {
		askCtx = context.Background()
	}
	// 标记本次审批由 PreToolUse ask 直接触发，跳过 WrapApprover 里的 PermissionRequest 钩子避免递归/误放行。
	askCtx = context.WithValue(askCtx, preToolAskBypassKey{}, true)
	approved, err := tc.Approve(askCtx, agent.ApprovalRequest{
		CallID:      call.ID,
		SessionID:   tc.SessionID,
		ToolName:    call.Name,
		Title:       call.Name,
		Reason:      reason,
		Detail:      summarizeToolApprovalDetail(call.Name, effInput),
		ToolInput:   append(json.RawMessage(nil), effInput...),
		AllowAlways: false,
	})
	if err != nil || !approved {
		hb.cleanupToolCall(tc, call.ID)
		msg := reason
		if err != nil && strings.TrimSpace(err.Error()) != "" {
			msg = err.Error()
		}
		return &agent.ToolOutput{
			Content: msg,
			IsError: true,
			Status:  "denied",
			Summary: fmt.Sprintf("%s: 已拒绝执行", call.Name),
		}
	}
	// 用户已明确同意本次 PreToolUse ask，记为可消费的普通放行，避免 PermissionAsk 下工具再次弹窗；
	// WrapApprover 仍会基于最终 ApprovalRequest 复核不可绕过护栏。
	hb.markPreToolAskApproved(tc.SessionID, call.ID)
	return nil
}

func (hb *HooksBridge) markPreToolAskApproved(sessionID, callID string) {
	if hb == nil || strings.TrimSpace(callID) == "" {
		return
	}
	key := toolCallKey(sessionID, callID)
	hb.mu.Lock()
	res := hb.preToolDecision[key]
	res.PermissionDecision = hooks.DecisionAllow
	res.BypassBlocked = false
	res.Blocked = false
	hb.preToolDecision[key] = res
	hb.mu.Unlock()
}

func (hb *HooksBridge) cleanupToolCall(tc *agent.ToolContext, callID string) {
	if hb == nil || strings.TrimSpace(callID) == "" {
		return
	}
	sid := ""
	if tc != nil {
		sid = tc.SessionID
	}
	key := toolCallKey(sid, callID)
	hb.mu.Lock()
	delete(hb.pendingToolCtx, key)
	delete(hb.preToolDecision, key)
	delete(hb.updatedInputs, key)
	hb.mu.Unlock()
}

func summarizeToolApprovalDetail(toolName string, raw json.RawMessage) string {
	if len(raw) == 0 {
		return toolName
	}
	var m map[string]any
	if json.Unmarshal(raw, &m) == nil {
		for _, field := range []string{"command", "path", "file_path", "url", "pattern", "query"} {
			if s, ok := m[field].(string); ok && strings.TrimSpace(s) != "" {
				return strings.TrimSpace(s)
			}
		}
	}
	s := strings.TrimSpace(string(raw))
	if len(s) > 200 {
		return s[:200] + "…"
	}
	return s
}
