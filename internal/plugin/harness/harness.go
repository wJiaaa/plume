// Package harness 实现 Plume 一号内置默认代理插件（plume.default-harness），零 GUI 依赖。
// harness.go 定义 DefaultHarness 入口、默认推理主循环（RunTurn）与极简文本对话包装（Send）。
package harness

import (
	"context"
	"errors"
	"strings"
	"time"

	"plume/internal/core/agent"
	"plume/internal/core/agent/compaction"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/agent/guard"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
)

// DefaultHarnessID 是 Plume 一号内置默认代理插件的稳定标识符。
const DefaultHarnessID = "plume.default-harness"

const defaultMaxSteps = guard.DefaultMaxSteps

// DefaultHarness 封装内置默认 LLM 推理循环、8 段提示词冻结与上下文压缩/超长恢复能力。
// 它是轻量级无状态调度壳，跨轮状态均收敛在注入的 *agent.Kernel 中。
type DefaultHarness struct {
	kernel *agent.Kernel
}

// NewDefaultHarness 基于微内核构造默认代理插件实例。
func NewDefaultHarness(k *agent.Kernel) *DefaultHarness {
	return &DefaultHarness{kernel: k}
}

// ID 返回默认代理插件标识符。
func (h *DefaultHarness) ID() string { return DefaultHarnessID }

// Kernel 返回关联的代理微内核。
func (h *DefaultHarness) Kernel() *agent.Kernel {
	if h == nil {
		return nil
	}
	return h.kernel
}

// Send 用 model 跑一轮纯文本对话。
func (h *DefaultHarness) Send(ctx context.Context, model agent.Model, sessionID, text string, onText func(string)) (llm.Message, error) {
	res, err := h.RunTurn(ctx, model, agent.TurnRequest{
		SessionID: sessionID,
		Text:      text,
	}, agent.TurnCallbacks{OnText: onText})
	return res.Reply, err
}

// RunTurn 执行一轮完整多步推理对话（有注册工具且模型返回 tool_use 时自动多步循环）。
func (h *DefaultHarness) RunTurn(ctx context.Context, model agent.Model, req agent.TurnRequest, cb agent.TurnCallbacks) (result agent.TurnResult, runErr error) {
	result = agent.TurnResult{UserSeq: -1, ReplySeq: -1}
	if h == nil || h.kernel == nil {
		return result, errors.New("agent kernel unavailable")
	}
	k := h.kernel
	store := k.Store()
	req.TurnID = agent.EnsureTurnID(req.TurnID)
	origCWD := strings.TrimSpace(req.Scope.CWD)
	perm := agent.NormalizePermissionMode(req.Permission)
	var turn turnTraceState
	finishStop := func(reason session.TurnStopReason, errMsg string) session.TurnStop {
		return k.FinishTurnStop(ctx, req.SessionID, DefaultHarnessID, turn.turnNo, reason, errMsg)
	}
	// 所有停轮分支在返回时统一补全持久化停机原因，确保首字前取消、护栏停轮与早期错误均落盘一致。
	defer func() {
		if ctx.Err() != nil && (result.Stop.Reason == session.StopReasonAborted || runErr != nil) {
			reason := session.StopReasonAborted
			if errors.Is(context.Cause(ctx), agent.ErrTurnInterrupted) {
				reason = session.StopReasonInterrupted
			}
			result.Stop = finishStop(reason, "")
		} else if result.Stop.Reason == "" && runErr != nil {
			result.Stop = finishStop(session.StopReasonError, runErr.Error())
		}
	}()
	promptAppendCtx, blockedReason, blocked := k.RunBeforePromptSubmit(ctx, &req, perm)
	if blocked {
		result.Stop = finishStop(session.StopReasonError, blockedReason)
		return result, nil
	}
	finalCWD := strings.TrimSpace(req.Scope.CWD)
	if req.RecomputePermission != nil && finalCWD != "" && finalCWD != origCWD {
		rePerm, reTight := req.RecomputePermission(finalCWD)
		if rePerm != "" {
			perm = agent.NormalizePermissionMode(rePerm)
		}
		if reTight || perm != agent.NormalizePermissionMode(req.Permission) {
			req.PermissionTightened = true
		}
		req.Permission = perm
	}
	if fcMgr := k.FileChangesManager(); fcMgr != nil {
		releasePrompt, lockErr := fcMgr.Lock.BeginPromptFor(req.Scope.CWD)
		if lockErr != nil {
			return result, lockErr
		}
		defer releasePrompt()
	}
	if !req.Continue {
		h.drainHeldCollabIntoSession(ctx, req.SessionID, cb)
		content := append([]llm.Content(nil), req.Attachments...)
		if req.Text != "" || len(content) == 0 {
			content = append(content, llm.Content{Type: "text", Text: req.Text})
		}
		user := llm.Message{
			Role:        llm.RoleUser,
			Content:     content,
			DisplayText: req.DisplayText,
			Synthetic:   req.Delivery != nil,
			Timestamp:   time.Now().UnixMilli(),
			Attachments: append([]llm.FileAttachment(nil), req.FileRefs...),
		}
		rec := session.Record{
			Message:    user,
			Delivery:   req.Delivery,
			Origin:     req.Origin,
			FromPlugin: req.FromPlugin,
		}
		if rec.FromPlugin == "" && req.Delivery != nil {
			rec.FromPlugin = req.Delivery.FromPlugin
		}
		seq, err := store.AppendRecord(ctx, req.SessionID, rec)
		if err != nil {
			return result, err
		}
		result.UserSeq = seq
	}
	turn = h.beginTurnObservation(ctx, &req, result.UserSeq)
	toolDefs, toolMetas, hooks := k.ResolveTurnTools(req, turn.isTopLevel)
	maxSteps := resolveTurnMaxSteps(req.MaxSteps, req.SessionID, hooks)

	effReadOnly := workflow.EffectiveReadOnly(ctx, store, req.SessionID, req.Prompt.ReadOnly)
	req.Prompt.ReadOnly = effReadOnly
	tc := k.NewTurnToolContext(ctx, &req, &perm, effReadOnly, turn.isTopLevel)
	tc.EngineID = DefaultHarnessID
	tc.TurnNo = turn.turnNo

	if store != nil && req.SessionID != "" {
		_ = store.SetTurnStop(context.WithoutCancel(ctx), req.SessionID, nil)
	}
	initMsgs, _ := store.Messages(ctx, req.SessionID)
	wfTrack := workflow.NewTurnTracker(initMsgs)
	repWatch := k.SessionRepetitionWatch(req.SessionID, !req.Continue)
	recovery := guard.NewRecoveryTracker()
	awaitWatch := guard.NewAwaitWatch()
	var nextSyntheticNote string
	pendingContinue := req.Continue
	pendingSteering := delivery.SteeringNone
	if req.InterruptedPrev {
		pendingSteering = delivery.SteeringInterrupted
	}
	retryingStep := false
	stepEndContinues := 0
	var thinkingOverride llm.ThinkingEffort
	var overflow compaction.OverflowState
	var lastReqAt time.Time

	for step := 0; step < maxSteps; step++ {
		tc.AssistantRecordSeq = nil
		// 用户在这一轮里切了档：从这一步起按新档位走（同一批里的工具调用在执行前还会各自再对一次）。
		if tc.SyncPermission() {
			perm = tc.Permission
		}
		rawHistory, err := store.Messages(ctx, req.SessionID)
		if err != nil {
			result.Stop = finishStop(session.StopReasonError, err.Error())
			return result, err
		}
		history, ctxRec := h.projectRequestMessages(ctx, req.SessionID, rawHistory)
		budget := compaction.ComputeBudgetWithTiers(req.WindowTokens, compaction.PricingTiers(req.Pricing))
		usageSnap := compaction.ComputeContextUsageAfter(
			estimatedSystemTokens(ctxRec),
			compaction.EstimateToolsTokens(toolDefs),
			history,
			max(latestCompactedAt(ctxRec), ctxRec.ViewsAt),
		)
		if overflow.Stage == 0 && compaction.ShouldAutoCompact(usageSnap.UsedTokens, len(history), budget) {
			if cRes, cErr := h.compactTurnSession(ctx, model, req, cb, turn.turnNo, lastReqAt, "auto"); cErr == nil && cRes.Compacted {
				if cRes.Record.Estimate != nil && cb.OnContextEstimate != nil {
					cb.OnContextEstimate(*cRes.Record.Estimate)
				}
				history, ctxRec = h.projectRequestMessages(ctx, req.SessionID, rawHistory)
			}
		}
		if pendingContinue {
			history = append(history, syntheticMidTurnMessage(continuePromptText(req.Text)))
		} else if nextSyntheticNote != "" {
			history = append(history, syntheticMidTurnMessage(nextSyntheticNote))
		}
		now := time.Now()
		startedAt := now.UnixMilli()
		_, isRich := model.(agent.RichModel)
		prepared := h.prepareStepContext(ctx, req, perm, isRich, history, toolDefs, toolMetas, hooks, promptAppendCtx, now)
		prepared.Messages = repWatch.ReplaceRepeats(prepared.Messages, repeatExcludedOriginIDs(ctxRec))
		if pendingSteering != delivery.SteeringNone {
			prepared.Messages = delivery.WithSteeringNote(prepared.Messages, pendingSteering)
		}
		result.ReplySeq, result.Steps = -1, step+1
		if step > 0 && !retryingStep && cb.OnStepStart != nil {
			cb.OnStepStart(step, -1)
		}
		retryingStep = false

		opts := req.Options
		if thinkingOverride != "" {
			opts.Thinking = thinkingOverride
		}
		if opts.SessionID == "" {
			opts.SessionID = req.SessionID
		}
		// 无论 prepared.Tools 是否为空（例如 model.context 显式裁剪为空集 []），均无条件覆盖 opts.Tools，
		// 杜绝非空 req.Options.Tools 绕过空集裁剪泄漏给模型。
		if !req.DisableTools {
			opts.Tools = prepared.Tools
		} else {
			opts.Tools = nil
		}
		if prepared.System != "" {
			opts.System = prepared.System
		}
		head := session.DraftHead{
			Provider: req.ProviderID, Model: req.ModelID, Timestamp: startedAt,
			TurnID: req.TurnID, CWD: req.Scope.CWD, Permission: string(perm),
		}
		stepCB := h.wrapStepCallbacks(turn, step, cb)
		reply, thinkingMS, discardedOut, modelErr := h.streamStep(ctx, model, req.SessionID, head, startedAt, prepared.Messages, opts, stepCB)
		stepSpend := buildStepSpendContext(prepared, ctxRec, discardedOut)
		if h.tryRecoverContextOverflow(ctx, model, req, cb, turn, step, history, &ctxRec, modelErr, &overflow) {
			h.observeModelStep(&turn, step, startedAt, req, prepared, reply, modelErr, ctx.Err(), nil)
			retryingStep = true
			step--
			continue
		}
		if modelErr == nil && ctx.Err() == nil {
			lastReqAt = time.Now()
			overflow.Reset()
		}
		pendingContinue = false
		nextSyntheticNote = ""
		pendingSteering = delivery.SteeringNone
		promptAppendCtx = ""
		h.coerceReplyToolCalls(&reply)
		if modelErr == nil && ctx.Err() == nil {
			h.saveStepContextEstimate(ctx, req.SessionID, prepared, prepared.Tools, reply, cb)
		}
		result.Reply = reply
		if ctx.Err() != nil && modelErr == nil && !hasReplyContent(reply) {
			// 用户在首字产生前取消且无报错内容时直接清草稿，避免落盘空白占位消息（清理失败不影响本次中止返回）。
			result.Reply.StopReason = llm.StopAborted
			_ = store.DropDraft(context.WithoutCancel(ctx), req.SessionID)
			h.observeModelStep(&turn, step, startedAt, req, prepared, reply, modelErr, ctx.Err(), nil)
			h.recordStepSpend(ctx, req.SessionID, req.ProviderID, req.ModelID, req.Pricing, reply, thinkingMS, 0, 0, 0, stepSpend)
			result.Stop = finishStop(session.StopReasonAborted, "")
			return result, nil
		}
		if reply.Role == "" {
			reply.Role = llm.RoleAssistant
		}
		if ctx.Err() != nil && modelErr == nil {
			// 因为落盘后下一轮打断说明需要读到前文中断标记，所以先置 StopAborted 再写库。
			reply.StopReason = llm.StopAborted
			result.Reply.StopReason = llm.StopAborted
		}
		replySeq, err := store.AppendReturningSeq(context.WithoutCancel(ctx), req.SessionID, reply)
		if err != nil {
			h.observeModelStep(&turn, step, startedAt, req, prepared, reply, modelErr, ctx.Err(), nil)
			result.Stop = finishStop(session.StopReasonError, err.Error())
			return result, err
		}
		result.ReplySeq = replySeq
		seqCopy := replySeq
		tc.AssistantRecordSeq = &seqCopy
		h.observeModelStep(&turn, step, startedAt, req, prepared, reply, modelErr, ctx.Err(), &seqCopy)
		if cb.OnStepSaved != nil {
			cb.OnStepSaved(step, replySeq)
		}
		if modelErr != nil || ctx.Err() != nil {
			errText := ""
			if ctx.Err() != nil && modelErr == nil {
				result.Reply.StopReason, errText = llm.StopAborted, "aborted"
				result.Stop = finishStop(session.StopReasonAborted, "")
			} else {
				if modelErr != nil {
					errText = modelErr.Error()
				}
				result.Stop = finishStop(session.StopReasonError, errText)
			}
			h.recordStepSpend(ctx, req.SessionID, req.ProviderID, req.ModelID, req.Pricing, reply, thinkingMS, 0, 0, 0, stepSpend)
			return result, modelErr
		}

		calls := reply.ToolUses()
		handled, cont, stopReason, stopErr, hErr := h.handleAbnormalReply(
			ctx, req, opts, reply, calls, thinkingMS, stepSpend, cb, recovery, &nextSyntheticNote, &thinkingOverride,
		)
		if handled {
			if hErr != nil {
				result.Stop = finishStop(session.StopReasonError, hErr.Error())
				return result, hErr
			}
			if cont {
				if step+1 < maxSteps {
					h.consumeStepBoundary(ctx, req, cb, false, repWatch, nil, nil, &pendingSteering, &nextSyntheticNote)
				}
				continue
			}
			result.Stop = finishStop(stopReason, stopErr)
			return result, nil
		}
		thinkingOverride = ""

		if reply.StopReason != llm.StopToolUse || len(calls) == 0 || k.Registry() == nil {
			h.recordStepSpend(ctx, req.SessionID, req.ProviderID, req.ModelID, req.Pricing, reply, thinkingMS, 0, 0, 0, stepSpend)
			if step+1 < maxSteps && h.consumeStepBoundary(ctx, req, cb, true, repWatch, recovery, wfTrack, &pendingSteering, &nextSyntheticNote) {
				continue
			}
			if step+1 < maxSteps && k.Registry() != nil && !req.DisableTools {
				latestRaw, _ := store.Messages(ctx, req.SessionID)
				if nudge, need := wfTrack.OnNaturalFinish(tc.EffectiveReadOnly, !req.Prompt.IsSubsession, latestRaw); need {
					nextSyntheticNote = nudge
					continue
				}
			}
			if cont, stopReason, stopErr, note := h.runAfterStepEnd(ctx, req, perm, step, reply, false, true, &stepEndContinues, step+1 < maxSteps); cont {
				nextSyntheticNote = note
				continue
			} else if stopReason != "" {
				result.Stop = finishStop(stopReason, stopErr)
				return result, nil
			}
			result.Stop = finishStop(session.StopReasonDone, "")
			return result, nil
		}

		// 自愈 4：批量 ≥2 个工具同时缺失 required 必填参数时整批拦截不执行，并回调 OnToolDone 避免界面卡死。
		if guard.IsArgumentsLost(calls, h.toolSchemaOf) {
			h.recordStepSpend(ctx, req.SessionID, req.ProviderID, req.ModelID, req.Pricing, reply, thinkingMS, 0, 0, 0, stepSpend)
			note, exhausted, reason := recovery.OnArgumentsLost()
			errRes := rejectedBatchResults(calls, "Missing required tool arguments; batch skipped.")
			emitRejectedToolBatch(calls, errRes, cb)
			if err := h.appendToolResults(ctx, req.SessionID, errRes); err != nil {
				return result, err
			}
			if exhausted {
				result.Stop = finishStop(session.StopReasonError, reason)
				return result, nil
			}
			nextSyntheticNote = note
			continue
		}
		recovery.ResetNormalProgress()
		stalledReason, stepNote, term, err := h.runAndRecordToolStep(
			ctx, req, tc, prepared.StepAllowedTools, prepared.HasStepToolLimit,
			reply, calls, hooks, cb, thinkingMS, stepSpend, repWatch, awaitWatch, recovery, wfTrack,
		)
		if err != nil {
			result.Stop = finishStop(session.StopReasonError, err.Error())
			return result, err
		}
		if ctx.Err() != nil {
			result.Reply.StopReason = llm.StopAborted
			result.Stop = finishStop(session.StopReasonAborted, "")
			return result, nil
		}
		if workflow.IsSilentTerminate(term) {
			result.Stop = finishStop(session.StopReasonDone, "")
			return result, nil
		}
		if stalledReason != "" {
			// 若会话仍有活跃子智能体或后台任务等待自动回传，轮询触及重复上限属于等待回调的自然收尾，
			// 按正常完成结束本轮，严禁误标 StopReasonStalled 误导用户。
			if req.Waiters != nil {
				if cnt, _ := req.Waiters.PendingSummary(req.SessionID); cnt > 0 {
					result.Stop = finishStop(session.StopReasonDone, "")
					return result, nil
				}
			}
			result.Stop = finishStop(session.StopReasonStalled, stalledReason)
			return result, nil
		}
		if cont, stopReason, stopErr, note := h.runAfterStepEnd(ctx, req, perm, step, reply, true, false, &stepEndContinues, step+1 < maxSteps); stopReason != "" {
			result.Stop = finishStop(stopReason, stopErr)
			return result, nil
		} else if cont && note != "" {
			stepNote = joinStepNote(stepNote, note)
		}
		if step+1 >= maxSteps || !h.consumeStepBoundary(ctx, req, cb, false, repWatch, nil, wfTrack, &pendingSteering, &nextSyntheticNote) {
			nextSyntheticNote = stepNote
		}
	}
	result.Stop = finishStop(session.StopReasonMaxTurns, locales.LoopMaxStepsLimit())
	return result, nil
}
