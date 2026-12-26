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
	"plume/internal/core/agent/prompt"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace/approval"
	"plume/internal/infra/locales"
)

// DefaultHarnessID 是 Plume 一号内置默认代理插件的稳定标识符。
const DefaultHarnessID = "plume.default-harness"

const defaultMaxSteps = guard.DefaultMaxSteps

// DefaultHarness 封装内置默认 LLM 推理循环、S0–S3 确定性分层编译、Persona 首句冻结与上下文压缩/超长恢复能力。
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
	perm := approval.NormalizeMode(req.Permission)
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
	var (
		pendingWakeBatch *delivery.Batch
		wakeSettled      bool
	)
	if !req.Continue && req.Collab != nil && !req.Collab.Empty() {
		cp := *req.Collab
		pendingWakeBatch = &cp
		defer func() {
			if !wakeSettled {
				if hub := k.CollabHub(); hub != nil {
					hub.Restore(*pendingWakeBatch, true, "turn_aborted")
				}
			}
		}()
	}
	promptAppendCtx, blockedReason, blocked := k.RunBeforePromptSubmit(ctx, &req, perm)
	if blocked {
		result.Stop = finishStop(session.StopReasonError, blockedReason)
		return result, nil
	}
	finalCWD := strings.TrimSpace(req.Scope.CWD)
	if req.LivePermission != nil && finalCWD != "" && finalCWD != origCWD {
		if res, _ := req.LivePermission(finalCWD); res.Mode != "" {
			perm = approval.NormalizeMode(res.Mode)
			req.Attendance = res.Attendance
			if res.Tightened || approval.Rank(perm) < approval.Rank(req.Permission) {
				req.PermissionTightened = true
			}
			if res.MaxGrant == approval.GrantOnce {
				req.DisableStandingGrants = true
			}
			req.Permission = perm
		}
	}
	if fcMgr := k.FileChangesManager(); fcMgr != nil {
		releasePrompt, lockErr := fcMgr.Lock.BeginPromptFor(req.Scope.CWD)
		if lockErr != nil {
			return result, lockErr
		}
		defer releasePrompt()
	}
	if !req.Continue {
		if pendingWakeBatch != nil {
			wakeSettled = true
			_, seq, err := delivery.InjectBatch(ctx, store, k.CollabHub(), *pendingWakeBatch, false)
			if err != nil {
				return result, err
			}
			result.UserSeq = seq
		} else {
			if req.LivePermission != nil {
				if res, _ := req.LivePermission(req.Scope.CWD); res.Mode != "" {
					perm = approval.NormalizeMode(res.Mode)
				}
			}
			h.drainHeldCollabIntoSession(ctx, req.SessionID, perm, cb)
			content := append([]llm.Content(nil), req.Attachments...)
			if req.Text != "" || len(content) == 0 {
				content = append(content, llm.Content{Type: "text", Text: req.Text})
			}
			user := llm.Message{
				Role:        llm.RoleUser,
				Content:     content,
				DisplayText: req.DisplayText,
				Synthetic:   req.Delivery != nil || req.Peer != nil,
				Timestamp:   time.Now().UnixMilli(),
				Attachments: append([]llm.FileAttachment(nil), req.FileRefs...),
			}
			rec := session.Record{
				Message:      user,
				Delivery:     req.Delivery,
				Peer:         req.Peer,
				OutcomeReply: req.OutcomeReply,
				Origin:       req.Origin,
				FromPlugin:   req.FromPlugin,
			}
			if rec.Delivery == nil && store != nil && req.SessionID != "" {
				if cRec, cErr := store.Context(ctx, req.SessionID); cErr == nil && cRec.PendingPlanHandoff != nil {
					rec.Delivery = cRec.PendingPlanHandoff
					if rec.Origin == "" {
						rec.Origin = workflow.PlanHandoffDeliveryKind
					}
					_ = store.UpdateContext(context.WithoutCancel(ctx), req.SessionID, func(cur *session.ContextRecord) {
						cur.PendingPlanHandoff = nil
					})
				}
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
	}
	turn = h.beginTurnObservation(ctx, &req, result.UserSeq)
	toolDefs, toolMetas, hooks := k.ResolveTurnTools(req, turn.isTopLevel)
	maxSteps := resolveTurnMaxSteps(req.MaxSteps, req.SessionID, hooks)

	initState, _ := k.ContextResolver().Resolve(ctx, agent.ResolveInput{
		SessionID:  req.SessionID,
		TurnID:     req.TurnID,
		Purpose:    agent.PurposeConversation,
		Request:    req,
		Permission: perm,
		Hooks:      hooks,
	})
	perm = initState.Scope.Permission
	effReadOnly := initState.Scope.EffectiveReadOnly()
	req.Prompt.ReadOnly = effReadOnly
	tc := k.NewTurnToolContext(ctx, &req, &perm, effReadOnly, turn.isTopLevel)
	tc.ScopeState = initState.Scope
	tc.Role = initState.Role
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
	staleRetries := 0
	stepEndContinues := 0
	lastPerm := perm
	lastReadOnly := tc.EffectiveReadOnly
	var thinkingOverride llm.ThinkingEffort
	var overflow compaction.OverflowState
	var lastReqAt time.Time

	syncLivePerm := func() {
		if tc.SyncPermission() {
			if initState.Role != nil && initState.Role.PermissionCeiling != "" {
				tc.Permission = agent.ClampPermission(tc.Permission, initState.Role.PermissionCeiling)
			}
			perm = tc.Permission
		}
	}

	for step := 0; step < maxSteps; step++ {
		tc.AssistantRecordSeq = nil
		var stepEvents []prompt.EventInput
		// 用户在这一轮里切了档或计划模式状态变化：投递轻量 H2 PolicyChanged 事件，零改动 S0–S3 前缀字节；
		// 同时严格按角色 PermissionCeiling 收紧，防止动态切档越权。
		syncLivePerm()
		if step > 0 && (perm != lastPerm || tc.EffectiveReadOnly != lastReadOnly) {
			ev := prompt.PolicyChangedEvent(string(lastPerm), string(perm), tc.EffectiveReadOnly, time.Now().UnixMilli())
			stepEvents = append(stepEvents, ev)
			lastPerm = perm
			lastReadOnly = tc.EffectiveReadOnly
		}
		rawRecords, err := store.Records(ctx, req.SessionID)
		if err != nil {
			result.Stop = finishStop(session.StopReasonError, err.Error())
			return result, err
		}
		history, ctxRec := h.projectRequestRecords(ctx, req.SessionID, rawRecords)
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
				history, ctxRec = h.projectRequestRecords(ctx, req.SessionID, rawRecords)
			}
		}
		var stepMidTurn []llm.Message
		if pendingContinue {
			history = append(history, syntheticMidTurnMessage(continuePromptText(req.Text)))
		} else if nextSyntheticNote != "" {
			noteMsg := syntheticMidTurnMessage(nextSyntheticNote)
			history = append(history, noteMsg)
			stepMidTurn = append(stepMidTurn, noteMsg)
		}
		now := time.Now()
		startedAt := now.UnixMilli()
		_, isRich := model.(agent.RichModel)
		prepared := h.prepareStepContextWithEvents(ctx, req, perm, isRich, history, toolDefs, toolMetas, hooks, promptAppendCtx, stepEvents, step, now)
		for _, ev := range stepEvents {
			if ev.Persist {
				stepMidTurn = append(stepMidTurn, prompt.RenderEventMessage(ev, now))
			}
		}
		if len(prepared.PendingMidTurn) > 0 {
			stepMidTurn = append(stepMidTurn, prepared.PendingMidTurn...)
		}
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
		if len(prepared.SystemSegments) > 0 {
			opts.System = prepared.SystemSegments
		}
		// 发包前经 RequestGate 串行核验上下文世代未因并发隐私撤销或策略收紧过期，严禁发出旧世代计划；
		// 准入通过后立即释放读锁，避免长流式请求阻塞并发撤销或导致流回调内同步撤销死锁。
		releaseGate, gateErr := k.RequestGate().Admit(ctx, req.SessionID, prepared.State.Version)
		if gateErr != nil {
			if errors.Is(gateErr, agent.ErrStaleContextVersion) && staleRetries < 2 {
				staleRetries++
				retryingStep = true
				step--
				continue
			}
			h.observeModelStep(&turn, step, startedAt, req, prepared, llm.Message{}, gateErr, ctx.Err(), nil)
			result.Stop = finishStop(session.StopReasonError, gateErr.Error())
			return result, gateErr
		}
		releaseGate()
		staleRetries = 0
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
		stepAccepted := modelErr == nil && ctx.Err() == nil
		if stepAccepted {
			lastReqAt = time.Now()
			overflow.Reset()
			k.RecordAcceptedPrefix(agent.AcceptedPrefixSnapshot{
				SessionID:      req.SessionID,
				Version:        prepared.State.Version,
				SystemSegments: opts.System,
				DirectTools:    opts.Tools,
			})
			// Step 9 受理推进：仅在模型成功受理本步请求后才更新记忆 LastPromptedAt，预览/编译/失败重试绝不污染。
			if lc := k.TurnLifecycle(); lc.OnStepAccepted != nil {
				lc.OnStepAccepted(req.SessionID, req.Scope.CWD, prepared.State.Identity.StepID, prepared.PromptedMemoryIDs)
			}
			// 两阶段提交：仅在模型受理本步后才把本轮 PanelContext 与 promptAppendCtx 绑定到首条用户记录，
			// 既保证溢出重试与错误回滚零脏写，又让后续步数与跨轮回放维持完全一致的前缀字节。
			if result.UserSeq >= 0 && store != nil && (strings.TrimSpace(req.PanelContext) != "" || strings.TrimSpace(promptAppendCtx) != "") {
				_ = store.SetRecordTurnContext(context.WithoutCancel(ctx), req.SessionID, result.UserSeq, &session.RecordTurnContext{
					PanelContext:        strings.TrimSpace(req.PanelContext),
					PromptAppendContext: strings.TrimSpace(promptAppendCtx),
					PromptAppendAt:      prepared.PromptAppendAt,
				})
				req.PanelContext = ""
			}
		}
		pendingContinue = false
		nextSyntheticNote = ""
		pendingSteering = delivery.SteeringNone
		promptAppendCtx = ""
		h.coerceReplyToolCalls(&reply)
		if stepAccepted {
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
		var interactionCard *session.RecordInteractionCard
		if stepAccepted && len(reply.ToolUses()) == 0 && prepared.State.Control.AllowChoices && !prepared.State.Scope.EffectiveReadOnly() {
			if tail := workflow.ResolveReplyTail(reply.Text()); tail.Choices != nil {
				cardID := workflow.BuildChoiceCardIDForStep(req.SessionID, prepared.State.Identity.StepID)
				interactionCard = workflow.NewInteractionCard(cardID, *tail.Choices)
			}
		}
		replySeq, err := h.persistStepReplyWithMidTurn(ctx, req.SessionID, stepAccepted, stepMidTurn, reply, interactionCard)
		if err != nil {
			h.observeModelStep(&turn, step, startedAt, req, prepared, reply, modelErr, ctx.Err(), nil)
			result.Stop = finishStop(session.StopReasonError, err.Error())
			return result, err
		}
		result.ReplySeq = replySeq
		result.InteractionCard = interactionCard
		seqCopy := replySeq
		tc.AssistantRecordSeq = &seqCopy
		h.observeModelStep(&turn, step, startedAt, req, prepared, reply, modelErr, ctx.Err(), &seqCopy)
		if cb.OnStepSaved != nil {
			var stepUsage *llm.Usage
			if reply.Usage != nil {
				u := *reply.Usage
				stepUsage = &u
			}
			cb.OnStepSaved(step, replySeq, stepUsage)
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
					syncLivePerm()
					h.consumeStepBoundary(ctx, req, perm, cb, false, repWatch, nil, nil, &pendingSteering, &nextSyntheticNote)
				}
				continue
			}
			result.Stop = finishStop(stopReason, stopErr)
			return result, nil
		}
		thinkingOverride = ""

		if reply.StopReason != llm.StopToolUse || len(calls) == 0 || k.Registry() == nil {
			h.recordStepSpend(ctx, req.SessionID, req.ProviderID, req.ModelID, req.Pricing, reply, thinkingMS, 0, 0, 0, stepSpend)
			syncLivePerm()
			if step+1 < maxSteps && h.consumeStepBoundary(ctx, req, perm, cb, true, repWatch, recovery, wfTrack, &pendingSteering, &nextSyntheticNote) {
				continue
			}
			if step+1 < maxSteps && k.Registry() != nil && !req.DisableTools {
				latestRaw, _ := store.Messages(ctx, req.SessionID)
				if nudge, need := wfTrack.OnNaturalFinish(tc.EffectiveReadOnly, prepared.State.Control.IsTopLevel, latestRaw); need {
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
			ctx, req, tc, prepared,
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
		if workflow.IsSilentTerminate(term) || term == "denied" {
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
		syncLivePerm()
		if step+1 >= maxSteps || !h.consumeStepBoundary(ctx, req, perm, cb, false, repWatch, nil, wfTrack, &pendingSteering, &nextSyntheticNote) {
			nextSyntheticNote = stepNote
		}
	}
	result.Stop = finishStop(session.StopReasonMaxTurns, locales.LoopMaxStepsLimit())
	return result, nil
}
