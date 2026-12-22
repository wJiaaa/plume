// engine_eval.go 实现单条钩子输出评估、退出码 0/2/非零语义、Stop 3 次上限控制、提权与写 <dataDir> 安全护栏及遥测轨迹上报。
package hooks

import (
	"maps"
	"strings"

	"plume/internal/core/agent/runtime/telemetry"
	"plume/internal/core/workspace"
	"plume/internal/infra/redact"
)

func (e *Engine) applyExecResult(
	res *DispatchResult,
	cand ResolvedHook,
	in DispatchInput,
	order int,
	slot ContextInjectionSlot,
	execRes ExecResult,
) (pass telemetry.HookPass, blockedNow bool, wantsStopContinue bool, stopWhy string) {
	pass = telemetry.HookPass{
		Plugin:  hookTracePlugin(cand),
		Order:   order,
		Outcome: "next",
	}
	rec := RunRecord{
		Timestamp:   e.nowFn().UnixMilli(),
		SessionID:   in.SessionID,
		TurnID:      in.TurnID,
		CallID:      in.CallID,
		Event:       in.Event,
		Scope:       cand.Scope,
		HookName:    hookDisplayName(cand.Definition),
		Matcher:     cand.Matcher,
		Fingerprint: cand.Fingerprint,
		Command:     RedactedCommandDisplay(cand.Definition),
		ExitCode:    execRes.ExitCode,
		DurationMs:  execRes.Duration.Milliseconds(),
	}

	// 1. 超时处理：记为非阻断超时告警。
	if execRes.TimedOut {
		rec.Status = RunStatusTimeout
		if execRes.Err != nil {
			rec.Error = execRes.Err.Error()
		}
		pass.Outcome = "failed"
		res.Records = append(res.Records, e.records.Append(rec))
		return pass, false, false, ""
	}

	// 2. 退出码 2：阻断错误（stderr 反馈给模型或拦截动作）；通知类事件不阻断。
	if execRes.ExitCode == 2 {
		reason := firstNonEmpty(strings.TrimSpace(string(execRes.Stderr)), strings.TrimSpace(string(execRes.Stdout)), "blocked by hook (exit code 2)")
		reason = redact.Text(reason)
		rec.Status = RunStatusBlocked
		rec.Summary = reason
		pass.Outcome = "answered"
		res.Records = append(res.Records, e.records.Append(rec))

		if IsNotificationOnlyEvent(in.Event) {
			return pass, false, false, ""
		}
		if in.Event == EventStop {
			return pass, false, true, reason
		}
		res.Blocked = true
		if res.BlockReason == "" {
			res.BlockReason = reason
		}
		if in.Event == EventPreToolUse || in.Event == EventPermissionRequest {
			res.PermissionDecision = DecisionDeny
			if res.PermissionReason == "" {
				res.PermissionReason = reason
			}
		}
		return pass, true, false, ""
	}

	// 3. 其他非零退出码或启动错误：非阻断告警，记入运行记录，主流程照常推进。
	if execRes.ExitCode != 0 || execRes.Err != nil {
		rec.Status = RunStatusFailed
		errText := strings.TrimSpace(string(execRes.Stderr))
		if errText == "" && execRes.Err != nil {
			errText = execRes.Err.Error()
		}
		rec.Error = errText
		pass.Outcome = "failed"
		res.Records = append(res.Records, e.records.Append(rec))
		return pass, false, false, ""
	}

	// 4. 退出码 0：通知类事件仅记录成功、不消费 stdout；其他事件解析双命名 JSON。
	rec.Status = RunStatusOK
	if IsNotificationOnlyEvent(in.Event) {
		res.Records = append(res.Records, e.records.Append(rec))
		return pass, false, false, ""
	}

	parsed, hasJSON, perr := ParseStdoutJSON(execRes.Stdout)
	if perr != nil {
		rec.Summary = "non-json stdout ignored"
		res.Records = append(res.Records, e.records.Append(rec))
		return pass, false, false, ""
	}
	if !hasJSON {
		res.Records = append(res.Records, e.records.Append(rec))
		return pass, false, false, ""
	}

	if parsed.SystemMessage != "" && res.SystemMessage == "" {
		res.SystemMessage = parsed.SystemMessage
	}
	if parsed.AdditionalContext != "" && slot != SlotNone {
		res.Injections = append(res.Injections, ContextInjection{
			Slot:     slot,
			Event:    in.Event,
			HookName: rec.HookName,
			Content:  parsed.AdditionalContext,
		})
		pass.ChangedOutput = true
	}

	blockedNow, wantsStopContinue, stopWhy = applyEventDecision(res, &rec, &pass, in.Event, parsed)
	res.Records = append(res.Records, e.records.Append(rec))
	return pass, blockedNow, wantsStopContinue, stopWhy
}

func applyEventDecision(
	res *DispatchResult,
	rec *RunRecord,
	pass *telemetry.HookPass,
	ev Event,
	parsed ParsedOutput,
) (blockedNow bool, wantsStopContinue bool, stopWhy string) {
	switch ev {
	case EventUserPromptSubmit:
		if parsed.Decision == "block" || (parsed.ContinueSet && !parsed.Continue) {
			reason := firstNonEmpty(parsed.Reason, parsed.StopReason, "blocked by UserPromptSubmit hook")
			rec.Status = RunStatusBlocked
			rec.Summary = reason
			pass.Outcome = "answered"
			res.Blocked = true
			res.BlockReason = reason
			return true, false, ""
		}
	case EventPreToolUse:
		if len(parsed.UpdatedInput) > 0 {
			if res.UpdatedInput == nil {
				res.UpdatedInput = map[string]any{}
			}
			maps.Copy(res.UpdatedInput, parsed.UpdatedInput)
			pass.ChangedInput = true
		}
		dec := parsed.PermissionDecision
		if parsed.ContinueSet && !parsed.Continue {
			dec = DecisionDeny
		}
		if dec != DecisionNone {
			res.PermissionDecision = stricterPermission(res.PermissionDecision, dec)
			if reason := firstNonEmpty(parsed.PermissionDecisionReason, parsed.Reason, parsed.StopReason); reason != "" {
				res.PermissionReason = reason
			}
			if res.PermissionDecision == DecisionDeny {
				rec.Status = RunStatusBlocked
				rec.Summary = firstNonEmpty(res.PermissionReason, "denied by PreToolUse hook")
				pass.Outcome = "answered"
				res.Blocked = true
				res.BlockReason = rec.Summary
				return true, false, ""
			}
		}
	case EventPermissionRequest:
		dec := parsed.PermissionDecision
		if parsed.ContinueSet && !parsed.Continue {
			dec = DecisionDeny
		}
		if dec == DecisionAllow || dec == DecisionDeny || dec == DecisionAsk {
			res.PermissionDecision = stricterPermission(res.PermissionDecision, dec)
			if reason := firstNonEmpty(parsed.PermissionDecisionReason, parsed.Reason, parsed.StopReason); reason != "" {
				res.PermissionReason = reason
			}
			if res.PermissionDecision == DecisionDeny {
				rec.Status = RunStatusBlocked
				rec.Summary = firstNonEmpty(res.PermissionReason, "denied by PermissionRequest hook")
				pass.Outcome = "answered"
				res.Blocked = true
				res.BlockReason = rec.Summary
				return true, false, ""
			}
			if res.PermissionDecision == DecisionAllow {
				pass.Outcome = "answered"
			}
		}
	case EventStop:
		if parsed.Decision == "block" {
			why := firstNonEmpty(parsed.Reason, parsed.StopReason, "hook requested continuation")
			rec.Status = RunStatusBlocked
			rec.Summary = why
			pass.Outcome = "answered"
			return false, true, why
		}
	case EventPostToolUse, EventPostToolUseFailure:
		if parsed.Decision == "block" {
			reason := firstNonEmpty(parsed.Reason, parsed.StopReason, "blocked by post-tool hook")
			rec.Status = RunStatusBlocked
			rec.Summary = reason
			res.Blocked = true
			res.BlockReason = reason
		}
	}
	return false, false, ""
}

func (e *Engine) applyStopContinuation(res *DispatchResult, in DispatchInput, reason string) {
	key := stopTurnKey(in.SessionID, in.TurnID)
	e.stateMu.Lock()
	cur := e.stopCounts[key]
	if cur < e.maxStop {
		cur++
		e.stopCounts[key] = cur
		e.stateMu.Unlock()
		res.Blocked = true
		res.BlockReason = reason
		res.ShouldContinue = true
		res.ContinuationCount = cur
		return
	}
	e.stateMu.Unlock()

	// 达到单轮最大续跑次数上限（3 次），强制放行停止，彻底杜绝死循环。
	res.Blocked = false
	res.ShouldContinue = false
	res.StopLimitReached = true
	res.ContinuationCount = cur
}

// enforceApprovalGuard 强制执行绝对安全铁律：无论钩子返回何种 allow 放行决策，
// 严禁跳过提权审批（ElevationRequired）与写受保护 <dataDir> 审批（ProtectedDataDirWrite）。
func enforceApprovalGuard(res *DispatchResult, guard ApprovalGuard) {
	protectedDataDir := guard.ProtectedDataDirWrite
	if !protectedDataDir && guard.DataDir != "" && guard.TargetPath != "" {
		if workspace.IsDataDirPath(guard.DataDir, guard.TargetPath) && !workspace.IsScratchPath(guard.ScratchDirs, guard.TargetPath) {
			protectedDataDir = true
		}
	}
	if !guard.ElevationRequired && !protectedDataDir {
		return
	}
	if res.PermissionDecision != DecisionAllow {
		return
	}
	res.PermissionDecision = DecisionAsk
	res.BypassBlocked = true
	if guard.ElevationRequired {
		res.BypassReason = BypassReasonElevation
	} else {
		res.BypassReason = BypassReasonProtectedDataDir
	}
}

func (e *Engine) emitTrace(in DispatchInput, layers []telemetry.HookPass, stopped bool) {
	if len(layers) == 0 {
		return
	}
	obsActive := e.observer != nil && e.observer.Enabled()
	if e.onTrace == nil && !obsActive {
		return
	}
	trace := BuildDiagnosticTrace(in.Event, layers, stopped)
	if e.onTrace != nil {
		e.onTrace(in.SessionID, in.CallID, in.RequestID, trace)
	}
	if obsActive {
		e.observer.RecordHookTrace(in.SessionID, in.CallID, in.RequestID, trace)
	}
}

func stopTurnKey(sessionID, turnID string) string {
	return sessionID + "\x00" + turnID
}

func hookDisplayName(h HookDefinition) string {
	if strings.TrimSpace(h.Name) != "" {
		return strings.TrimSpace(h.Name)
	}
	if strings.TrimSpace(h.ID) != "" {
		return strings.TrimSpace(h.ID)
	}
	return RedactedCommandDisplay(h)
}

func hookTracePlugin(cand ResolvedHook) string {
	if cand.Scope == ScopeProject {
		return "hooks.project"
	}
	return "hooks.user"
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			return trimmed
		}
	}
	return ""
}
