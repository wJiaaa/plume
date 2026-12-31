// turn_step.go 定义 DefaultHarness.RunTurn 的单步显式状态枚举与五阶段执行流水线。
// 覆盖上下文准入、模型流式执行、溢出重试、回复落盘以及非工具收尾/工具批处理派发。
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
	"plume/internal/core/agent/prompt"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
)

type stepAction uint8

const (
	stepContinue stepAction = iota
	stepRetry
	stepStop
)

type stepOutcome struct {
	action     stepAction
	stopReason session.TurnStopReason
	stopErr    string
	err        error
}

type stepState struct {
	step         int
	startedAt    int64
	history      []llm.Message
	ctxRec       session.ContextRecord
	stepMidTurn  []llm.Message
	prepared     preparedStepContext
	opts         llm.StreamOptions
	reply        llm.Message
	thinkingMS   int64
	stepSpend    *compaction.SpendStepContext
	modelErr     error
	textRepeated bool
	stepAccepted bool
}

func (r *turnRunner) runStep(ctx context.Context, step int) stepOutcome {
	st, out := r.prepareStep(ctx, step)
	if out.action != stepContinue {
		return out
	}
	if out = r.executeModelStep(ctx, &st); out.action != stepContinue {
		return out
	}
	if out = r.persistAndFinalizeReply(ctx, &st); out.action != stepContinue {
		return out
	}
	return r.dispatchReplyOutcome(ctx, &st)
}

func (r *turnRunner) prepareStep(ctx context.Context, step int) (stepState, stepOutcome) {
	st := stepState{step: step}
	r.tc.AssistantRecordSeq = nil
	var stepEvents []prompt.EventInput
	// 用户在这一轮里切了档或计划模式状态变化：投递轻量 H2 PolicyChanged 事件，零改动 S0–S3 前缀字节；
	// 同时严格按角色 PermissionCeiling 收紧，防止动态切档越权。
	r.syncLivePerm()
	if step > 0 && (r.perm != r.lastPerm || r.tc.EffectiveReadOnly != r.lastReadOnly) {
		ev := prompt.PolicyChangedEvent(string(r.lastPerm), string(r.perm), r.tc.EffectiveReadOnly, time.Now().UnixMilli())
		stepEvents = append(stepEvents, ev)
		r.lastPerm = r.perm
		r.lastReadOnly = r.tc.EffectiveReadOnly
	}
	rawRecords, err := r.store.Records(ctx, r.req.SessionID)
	if err != nil {
		return st, stepOutcome{action: stepStop, stopReason: session.StopReasonError, stopErr: err.Error(), err: err}
	}
	history, ctxRec, projErr := r.projectAndAutoCompact(ctx, rawRecords)
	if projErr != nil {
		if errors.Is(projErr, agent.ErrStaleContextVersion) && r.staleRetries < 2 {
			r.staleRetries++
			r.retryingStep = true
			return st, stepOutcome{action: stepRetry}
		}
		return st, stepOutcome{action: stepStop, stopReason: session.StopReasonError, stopErr: projErr.Error(), err: projErr}
	}
	st.history, st.ctxRec = history, ctxRec
	if r.pendingContinue {
		st.history = append(st.history, syntheticMidTurnMessage(continuePromptText(r.req.Text)))
	} else if r.nextSyntheticNote != "" {
		noteMsg := syntheticMidTurnMessage(r.nextSyntheticNote)
		st.history = append(st.history, noteMsg)
		st.stepMidTurn = append(st.stepMidTurn, noteMsg)
	}
	now := time.Now()
	st.startedAt = now.UnixMilli()
	_, isRich := r.model.(agent.RichModel)
	st.prepared = r.h.prepareStepContextWithEvents(
		ctx, r.req, r.perm, isRich, st.history, r.toolDefs, r.toolMetas, r.hooks, r.promptAppendCtx, stepEvents, step, now,
	)
	for _, ev := range stepEvents {
		if ev.Persist {
			st.stepMidTurn = append(st.stepMidTurn, prompt.RenderEventMessage(ev, now))
		}
	}
	if len(st.prepared.PendingMidTurn) > 0 {
		st.stepMidTurn = append(st.stepMidTurn, st.prepared.PendingMidTurn...)
	}
	st.prepared.Messages = r.repWatch.ReplaceRepeats(st.prepared.Messages, repeatExcludedOriginIDs(st.ctxRec))
	if r.pendingSteering != delivery.SteeringNone {
		st.prepared.Messages = delivery.WithSteeringNote(st.prepared.Messages, r.pendingSteering)
	}
	r.result.ReplySeq, r.result.Steps = -1, step+1
	if step > 0 && !r.retryingStep && r.cb.OnStepStart != nil {
		r.cb.OnStepStart(step, -1)
	}
	r.retryingStep = false
	st.opts = r.buildStepStreamOptions(st.prepared)
	return st, r.admitStepRequest(ctx, &st)
}

func (r *turnRunner) projectAndAutoCompact(ctx context.Context, rawRecords []session.Record) ([]llm.Message, session.ContextRecord, error) {
	history, ctxRec, err := r.h.projectRequestRecords(ctx, r.req.SessionID, rawRecords)
	if err != nil {
		return nil, session.ContextRecord{}, err
	}
	budget := compaction.ComputeBudgetWithTiers(r.req.WindowTokens, compaction.PricingTiers(r.req.Pricing))
	usageSnap := compaction.ComputeContextUsageAfter(
		estimatedSystemTokens(ctxRec),
		compaction.EstimateToolsTokens(r.toolDefs),
		history,
		max(latestCompactedAt(ctxRec), ctxRec.ViewsAt),
	)
	if r.overflow.Stage == 0 && compaction.ShouldAutoCompact(usageSnap.UsedTokens, len(history), budget) {
		cRes, cErr := r.h.compactTurnSession(ctx, r.model, r.req, r.cb, r.turn.turnNo, r.lastReqAt, "auto")
		if cErr != nil {
			// 因为门禁拒绝或存储损坏必须阻断后续基于过期上下文的发包，所以向上传播而非吞错继续。
			if compaction.IsAbort(cErr) || errors.Is(cErr, agent.ErrStaleContextVersion) {
				return nil, session.ContextRecord{}, cErr
			}
		} else if cRes.Compacted {
			if cRes.Record.Estimate != nil && r.cb.OnContextEstimate != nil {
				r.cb.OnContextEstimate(*cRes.Record.Estimate)
			}
			history, ctxRec, err = r.h.projectRequestRecords(ctx, r.req.SessionID, rawRecords)
			if err != nil {
				return nil, session.ContextRecord{}, err
			}
		}
	}
	return history, ctxRec, nil
}

func (r *turnRunner) buildStepStreamOptions(prepared preparedStepContext) llm.StreamOptions {
	opts := r.req.Options
	if r.thinkingOverride != "" {
		opts.Thinking = r.thinkingOverride
	}
	if opts.SessionID == "" {
		opts.SessionID = r.req.SessionID
	}
	// 无论 prepared.Tools 是否为空（例如 model.context 显式裁剪为空集 []），均无条件覆盖 opts.Tools，
	// 杜绝非空 req.Options.Tools 绕过空集裁剪泄漏给模型。
	if !r.req.DisableTools {
		opts.Tools = prepared.Tools
	} else {
		opts.Tools = nil
	}
	if len(prepared.SystemSegments) > 0 {
		opts.System = prepared.SystemSegments
	}
	return opts
}

func (r *turnRunner) admitStepRequest(ctx context.Context, st *stepState) stepOutcome {
	// 发包前经 RequestGate 串行核验上下文世代未因并发隐私撤销或策略收紧过期，严禁发出旧世代计划；
	// 准入通过后立即释放读锁，避免长流式请求阻塞并发撤销或导致流回调内同步撤销死锁。
	releaseGate, gateErr := r.k.RequestGate().Admit(ctx, r.req.SessionID, st.prepared.State.Version)
	if gateErr != nil {
		if errors.Is(gateErr, agent.ErrStaleContextVersion) && r.staleRetries < 2 {
			r.staleRetries++
			r.retryingStep = true
			return stepOutcome{action: stepRetry}
		}
		r.h.observeModelStep(&r.turn, st.step, st.startedAt, r.req, st.prepared, llm.Message{}, gateErr, ctx.Err(), nil)
		return stepOutcome{action: stepStop, stopReason: session.StopReasonError, stopErr: gateErr.Error(), err: gateErr}
	}
	releaseGate()
	r.staleRetries = 0
	return stepOutcome{action: stepContinue}
}

func (r *turnRunner) executeModelStep(ctx context.Context, st *stepState) stepOutcome {
	head := session.DraftHead{
		Provider: r.req.ProviderID, Model: r.req.ModelID, Timestamp: st.startedAt,
		TurnID: r.req.TurnID, CWD: r.req.Scope.CWD, Permission: string(r.perm),
	}
	stepCB := r.h.wrapStepCallbacks(r.turn, st.step, r.cb)
	streamRes := r.h.streamStep(
		ctx, r.model, r.req.SessionID, head, st.startedAt, st.prepared.Messages, st.opts, stepCB,
	)
	st.reply = streamRes.reply
	st.thinkingMS = streamRes.thinkingMS
	st.textRepeated = streamRes.textRepeated
	st.modelErr = streamRes.modelErr
	st.stepSpend = buildStepSpendContext(st.prepared, st.ctxRec, streamRes.discardedOut)
	if r.h.tryRecoverContextOverflow(ctx, r.model, r.req, r.cb, r.turn, st.step, st.history, &st.ctxRec, st.modelErr, &r.overflow) {
		r.h.observeModelStep(&r.turn, st.step, st.startedAt, r.req, st.prepared, st.reply, st.modelErr, ctx.Err(), nil)
		r.retryingStep = true
		return stepOutcome{action: stepRetry}
	}
	st.stepAccepted = st.modelErr == nil && ctx.Err() == nil
	if st.stepAccepted {
		r.commitAcceptedStep(ctx, st)
	}
	r.pendingContinue = false
	r.nextSyntheticNote = ""
	r.pendingSteering = delivery.SteeringNone
	r.promptAppendCtx = ""
	r.h.coerceReplyToolCalls(&st.reply)
	if st.stepAccepted {
		r.h.saveStepContextEstimate(ctx, r.req.SessionID, st.prepared, st.prepared.Tools, st.reply, r.cb)
	}
	return stepOutcome{action: stepContinue}
}

func (r *turnRunner) commitAcceptedStep(ctx context.Context, st *stepState) {
	r.lastReqAt = time.Now()
	r.overflow.Reset()
	r.k.RecordAcceptedPrefix(agent.AcceptedPrefixSnapshot{
		SessionID:         r.req.SessionID,
		ProviderID:        strings.TrimSpace(r.req.ProviderID),
		ModelID:           strings.TrimSpace(r.req.ModelID),
		Version:           st.prepared.State.Version,
		PrefixWireOptions: st.opts.PrefixWire(),
	})
	// Step 9 受理推进：仅在模型成功受理本步请求后才更新记忆 LastPromptedAt，预览/编译/失败重试绝不污染。
	if lc := r.k.TurnLifecycle(); lc.OnStepAccepted != nil {
		lc.OnStepAccepted(r.req.SessionID, r.req.Scope.CWD, st.prepared.State.Identity.StepID, st.prepared.PromptedMemoryIDs)
	}
	// 两阶段提交：仅在模型受理本步后才把本轮 PanelContext 与 promptAppendCtx 绑定到首条用户记录，
	// 既保证溢出重试与错误回滚零脏写，又让后续步数与跨轮回放维持完全一致的前缀字节。
	hasTurnCtx := strings.TrimSpace(r.req.PanelContext) != "" || strings.TrimSpace(r.promptAppendCtx) != ""
	if r.result.UserSeq >= 0 && r.store != nil && hasTurnCtx {
		if err := r.store.SetRecordTurnContext(context.WithoutCancel(ctx), r.req.SessionID, r.result.UserSeq, &session.RecordTurnContext{
			PanelContext:        strings.TrimSpace(r.req.PanelContext),
			PromptAppendContext: strings.TrimSpace(r.promptAppendCtx),
			PromptAppendAt:      st.prepared.PromptAppendAt,
		}); err != nil {
			logPersistErr("set record turn context", r.req.SessionID, err)
		}
		r.req.PanelContext = ""
	}
}

func (r *turnRunner) persistAndFinalizeReply(ctx context.Context, st *stepState) stepOutcome {
	r.result.Reply = st.reply
	if ctx.Err() != nil && st.modelErr == nil && !hasReplyContent(st.reply) {
		// 用户在首字产生前取消且无报错内容时直接清草稿，避免落盘空白占位消息（清理失败记日志但不影响中止返回）。
		r.result.Reply.StopReason = llm.StopAborted
		if err := r.store.DropDraft(context.WithoutCancel(ctx), r.req.SessionID); err != nil {
			logPersistErr("drop aborted draft", r.req.SessionID, err)
		}
		r.h.observeModelStep(&r.turn, st.step, st.startedAt, r.req, st.prepared, st.reply, st.modelErr, ctx.Err(), nil)
		r.h.recordStepSpend(ctx, r.req.SessionID, r.req.ProviderID, r.req.ModelID, r.req.Pricing, st.reply, st.thinkingMS, 0, 0, 0, st.stepSpend)
		return stepOutcome{action: stepStop, stopReason: session.StopReasonAborted}
	}
	if st.reply.Role == "" {
		st.reply.Role = llm.RoleAssistant
	}
	if ctx.Err() != nil && st.modelErr == nil {
		// 因为落盘后下一轮打断说明需要读到前文中断标记，所以先置 StopAborted 再写库。
		st.reply.StopReason = llm.StopAborted
		r.result.Reply.StopReason = llm.StopAborted
	}
	interactionCard := buildReplyInteractionCard(r.req.SessionID, st)
	replySeq, err := r.h.persistStepReplyWithMidTurn(ctx, r.req.SessionID, st.stepAccepted, st.stepMidTurn, st.reply, interactionCard)
	if err != nil {
		r.h.observeModelStep(&r.turn, st.step, st.startedAt, r.req, st.prepared, st.reply, st.modelErr, ctx.Err(), nil)
		return stepOutcome{action: stepStop, stopReason: session.StopReasonError, stopErr: err.Error(), err: err}
	}
	r.result.ReplySeq = replySeq
	r.result.InteractionCard = interactionCard
	seqCopy := replySeq
	r.tc.AssistantRecordSeq = &seqCopy
	r.h.observeModelStep(&r.turn, st.step, st.startedAt, r.req, st.prepared, st.reply, st.modelErr, ctx.Err(), &seqCopy)
	if r.cb.OnStepSaved != nil {
		var stepUsage *llm.Usage
		if st.reply.Usage != nil {
			u := *st.reply.Usage
			stepUsage = &u
		}
		r.cb.OnStepSaved(st.step, replySeq, stepUsage)
	}
	if st.modelErr != nil || ctx.Err() != nil {
		return r.stopOnModelOrCancelError(ctx, st)
	}
	if st.textRepeated {
		r.h.recordStepSpend(ctx, r.req.SessionID, r.req.ProviderID, r.req.ModelID, r.req.Pricing, st.reply, st.thinkingMS, 0, 0, 0, st.stepSpend)
		return stepOutcome{action: stepStop, stopReason: session.StopReasonStalled, stopErr: locales.LoopTextRepeated()}
	}
	return stepOutcome{action: stepContinue}
}

func buildReplyInteractionCard(sessionID string, st *stepState) *session.RecordInteractionCard {
	if !st.stepAccepted || st.textRepeated || len(st.reply.ToolUses()) > 0 {
		return nil
	}
	if !st.prepared.State.Control.AllowChoices || st.prepared.State.Scope.EffectiveReadOnly() {
		return nil
	}
	tail := workflow.ResolveReplyTail(st.reply.Text())
	if tail.Choices == nil {
		return nil
	}
	cardID := workflow.BuildChoiceCardIDForStep(sessionID, st.prepared.State.Identity.StepID)
	return workflow.NewInteractionCard(cardID, *tail.Choices)
}

func (r *turnRunner) stopOnModelOrCancelError(ctx context.Context, st *stepState) stepOutcome {
	r.h.recordStepSpend(ctx, r.req.SessionID, r.req.ProviderID, r.req.ModelID, r.req.Pricing, st.reply, st.thinkingMS, 0, 0, 0, st.stepSpend)
	if ctx.Err() != nil && st.modelErr == nil {
		r.result.Reply.StopReason = llm.StopAborted
		return stepOutcome{action: stepStop, stopReason: session.StopReasonAborted}
	}
	errText := ""
	if st.modelErr != nil {
		errText = st.modelErr.Error()
	}
	return stepOutcome{action: stepStop, stopReason: session.StopReasonError, stopErr: errText, err: st.modelErr}
}

func (r *turnRunner) dispatchReplyOutcome(ctx context.Context, st *stepState) stepOutcome {
	calls := st.reply.ToolUses()
	handled, cont, stopReason, stopErr, hErr := r.h.handleAbnormalReply(
		ctx, r.req, st.opts, st.reply, calls, st.thinkingMS, st.stepSpend, r.cb, r.recovery, &r.nextSyntheticNote, &r.thinkingOverride,
	)
	if handled {
		if hErr != nil {
			return stepOutcome{action: stepStop, stopReason: session.StopReasonError, stopErr: hErr.Error(), err: hErr}
		}
		if cont {
			if st.step+1 < r.maxSteps {
				r.syncLivePerm()
				r.h.consumeStepBoundary(ctx, r.req, r.perm, r.cb, false, r.repWatch, nil, nil, &r.pendingSteering, &r.nextSyntheticNote)
			}
			return stepOutcome{action: stepContinue}
		}
		return stepOutcome{action: stepStop, stopReason: stopReason, stopErr: stopErr}
	}
	r.thinkingOverride = ""

	if st.reply.StopReason != llm.StopToolUse || len(calls) == 0 || r.k.Registry() == nil {
		return r.finishNonToolStep(ctx, st)
	}
	return r.executeToolPhase(ctx, st, calls)
}

func (r *turnRunner) finishNonToolStep(ctx context.Context, st *stepState) stepOutcome {
	r.h.recordStepSpend(ctx, r.req.SessionID, r.req.ProviderID, r.req.ModelID, r.req.Pricing, st.reply, st.thinkingMS, 0, 0, 0, st.stepSpend)
	r.syncLivePerm()
	canContinue := st.step+1 < r.maxSteps
	if canContinue && r.h.consumeStepBoundary(ctx, r.req, r.perm, r.cb, true, r.repWatch, r.recovery, r.wfTrack, &r.pendingSteering, &r.nextSyntheticNote) {
		return stepOutcome{action: stepContinue}
	}
	if canContinue && r.k.Registry() != nil && !r.req.DisableTools {
		latestRaw, _ := r.store.Messages(ctx, r.req.SessionID)
		if nudge, need := r.wfTrack.OnNaturalFinish(r.tc.EffectiveReadOnly, st.prepared.State.Control.IsTopLevel, latestRaw); need {
			r.nextSyntheticNote = nudge
			return stepOutcome{action: stepContinue}
		}
	}
	cont, stopReason, stopErr, note := r.h.runAfterStepEnd(ctx, r.req, r.perm, st.step, st.reply, false, true, &r.stepEndContinues, canContinue)
	if cont {
		r.nextSyntheticNote = note
		return stepOutcome{action: stepContinue}
	}
	if stopReason != "" {
		return stepOutcome{action: stepStop, stopReason: stopReason, stopErr: stopErr}
	}
	return stepOutcome{action: stepStop, stopReason: session.StopReasonDone}
}

func (r *turnRunner) executeToolPhase(ctx context.Context, st *stepState, calls []llm.Content) stepOutcome {
	// 自愈 4：批量 ≥2 个工具同时缺失 required 必填参数时整批拦截不执行，并回调 OnToolDone 避免界面卡死。
	if guard.IsArgumentsLost(calls, r.h.toolSchemaOf) {
		r.h.recordStepSpend(ctx, r.req.SessionID, r.req.ProviderID, r.req.ModelID, r.req.Pricing, st.reply, st.thinkingMS, 0, 0, 0, st.stepSpend)
		note, exhausted, reason := r.recovery.OnArgumentsLost()
		errRes := rejectedBatchResults(calls, "Missing required tool arguments; batch skipped.")
		emitRejectedToolBatch(calls, errRes, r.cb)
		if err := r.h.appendToolResults(ctx, r.req.SessionID, errRes); err != nil {
			return stepOutcome{action: stepStop, err: err}
		}
		if exhausted {
			return stepOutcome{action: stepStop, stopReason: session.StopReasonError, stopErr: reason}
		}
		r.nextSyntheticNote = note
		return stepOutcome{action: stepContinue}
	}
	r.recovery.ResetNormalProgress()
	stalledReason, stepNote, term, err := r.h.runAndRecordToolStep(
		ctx, r.req, r.tc, st.prepared,
		st.reply, calls, r.hooks, r.cb, st.thinkingMS, st.stepSpend, r.repWatch, r.awaitWatch, r.recovery, r.wfTrack,
	)
	if err != nil {
		return stepOutcome{action: stepStop, stopReason: session.StopReasonError, stopErr: err.Error(), err: err}
	}
	if ctx.Err() != nil {
		r.result.Reply.StopReason = llm.StopAborted
		return stepOutcome{action: stepStop, stopReason: session.StopReasonAborted}
	}
	if workflow.IsSilentTerminate(term) || term == "denied" {
		return stepOutcome{action: stepStop, stopReason: session.StopReasonDone}
	}
	if stalledReason != "" {
		// 若会话仍有活跃子智能体或后台任务等待自动回传，轮询触及重复上限属于等待回调的自然收尾，
		// 按正常完成结束本轮，严禁误标 StopReasonStalled 误导用户。
		if r.req.Waiters != nil {
			if cnt, _ := r.req.Waiters.PendingSummary(r.req.SessionID); cnt > 0 {
				return stepOutcome{action: stepStop, stopReason: session.StopReasonDone}
			}
		}
		return stepOutcome{action: stepStop, stopReason: session.StopReasonStalled, stopErr: stalledReason}
	}
	canContinue := st.step+1 < r.maxSteps
	if cont, stopReason, stopErr, note := r.h.runAfterStepEnd(ctx, r.req, r.perm, st.step, st.reply, true, false, &r.stepEndContinues, canContinue); stopReason != "" {
		return stepOutcome{action: stepStop, stopReason: stopReason, stopErr: stopErr}
	} else if cont && note != "" {
		stepNote = joinStepNote(stepNote, note)
	}
	r.syncLivePerm()
	// 因为步间插话/后台通知可能伴随本步提醒（如 AfterStepEnd 引导），所以消费成功时合并保留而非丢弃 stepNote。
	if canContinue && r.h.consumeStepBoundary(ctx, r.req, r.perm, r.cb, false, r.repWatch, nil, r.wfTrack, &r.pendingSteering, &r.nextSyntheticNote) {
		if stepNote != "" {
			r.nextSyntheticNote = joinStepNote(r.nextSyntheticNote, stepNote)
		}
	} else {
		r.nextSyntheticNote = stepNote
	}
	return stepOutcome{action: stepContinue}
}
