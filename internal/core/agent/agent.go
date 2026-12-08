// agent.go 定义 Agent 核心接口、对话轮次请求/回调契约以及流式推演主循环。
package agent

import (
	"context"
	"sync"
	"time"

	"plume/internal/core/agent/compaction"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/agent/guard"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace"
	"plume/internal/core/workspace/filechanges"
	"plume/internal/core/workspace/resources"
	"plume/internal/core/workspace/scratch"
	"plume/internal/infra/locales"
)

const defaultMaxSteps = guard.DefaultMaxSteps

// Model 是一轮用到的基础模型调用，`llm.Anthropic` 实现它，测试里换成假的。
type Model interface {
	Stream(ctx context.Context, history []llm.Message, onText func(string)) (llm.Message, error)
}

// RichModel 是支持思考块、图片、工具定义、系统提示词和重试通知的模型接口，`llm.Anthropic` 实现它。
type RichModel interface {
	StreamWithOptions(ctx context.Context, history []llm.Message, opts llm.StreamOptions, cb llm.StreamCallbacks) (llm.Message, error)
}

// TurnRequest 描述一轮对话的输入、工作区边界、权限档、审批与人工交互入口。
type TurnRequest struct {
	SessionID           string
	TurnID              string
	Text                string
	DisplayText         string
	Attachments         []llm.Content
	FileRefs            []llm.FileAttachment
	Delivery            *session.RecordDeliveryMeta
	Continue            bool
	Options             llm.StreamOptions
	Scope               workspace.Scope
	Permission          PermissionMode
	PermissionTightened bool // 项目配置已收紧权限时禁止在计划批准时自动提权至 auto
	Approver            Approver
	HumanRequester      workflow.HumanRequester
	LaunchPlanSession   workflow.PlanSessionLauncher
	OnPlanApproved      func(enableAuto bool)
	MaxSteps            int
	DisableTools        bool
	ToolFilter          SessionToolFilter
	ProviderID          string
	ModelID             string
	Pricing             *llm.ModelPricing
	Prompt              PromptConfig
	WindowTokens        int
	Waiters             guard.PendingWaiters
	ConsumeSteered      func() (session.QueueItem, func(), bool)
	RemoveQueueItem     func(itemID string)
}

// CompactionProgress 透出压缩阶段进度事件，便于上层直接订阅而无需额外引入 compaction 子包。
type CompactionProgress = compaction.ProgressEvent

// TurnCallbacks 接收一轮多步对话中的流式增量、工具起止、插话与上下文压缩通知。
type TurnCallbacks struct {
	OnStepStart          func(step int, replySeq int)
	OnStepSaved          func(step int, replySeq int)
	OnSteered            func(item session.QueueItem, seq int)
	OnDelivery           func(text string, meta *session.RecordDeliveryMeta, seq int)
	OnCompaction         func(run session.CompactionRun)
	OnCompactionProgress func(ev compaction.ProgressEvent)
	OnContextEstimate    func(est session.ContextEstimate)
	OnText               func(string)
	OnThinking           func(string)
	OnReset              func()
	OnToolUseStart       func(id, name string)
	OnToolUseDelta       func(id, partialJSON string)
	OnToolUse            func(llm.Content)
	OnToolStart          func(call llm.Content)
	OnToolOutputDelta    func(id, chunk string)
	OnToolDone           func(call llm.Content, result llm.Content)
	OnRetry              func(llm.RetryNotice)
	OnWarning            func(string)
}

// TurnResult 返回本轮写入数据库的首条用户序号、最后一条助手序号、停下原因与最终回复。
type TurnResult struct {
	UserSeq  int
	ReplySeq int
	Steps    int
	Stop     session.TurnStop
	Reply    llm.Message
}

type Agent struct {
	store    *session.Store
	registry *Registry
	// alwaysStore 为本机持久化的「以后不再问」存储；为空时退回按会话内存 map（供无盘单测）。
	alwaysStore *AlwaysAllowStore
	presets     *prompt.PresetStore
	scratchMgr  *scratch.Manager
	resources   *resources.Router
	fileChanges *filechanges.Manager
	deliveryBus *delivery.Bus
	collabHub   *delivery.CollabHub
	toolFilter  SessionToolFilter
	rt          runtimeHandles
	alwaysMu    sync.Mutex
	alwaysAllow map[string]map[string]bool
	repWatch    map[string]*guard.RepetitionWatch
	spendTrack  *compaction.SpendPrefixTracker
}

func New(store *session.Store) *Agent {
	return NewWithRegistry(store, nil)
}

func NewWithRegistry(store *session.Store, registry *Registry) *Agent {
	return &Agent{
		store:       store,
		registry:    registry,
		deliveryBus: delivery.NewBus(),
		alwaysAllow: map[string]map[string]bool{},
		repWatch:    map[string]*guard.RepetitionWatch{},
	}
}

// Send 用 model 跑一轮纯文本对话，保持简洁向后兼容。
func (a *Agent) Send(ctx context.Context, model Model, sessionID, text string, onText func(string)) (llm.Message, error) {
	res, err := a.SendTurn(ctx, model, TurnRequest{
		SessionID: sessionID,
		Text:      text,
	}, TurnCallbacks{OnText: onText})
	return res.Reply, err
}

// SendTurn 执行一轮完整对话（有注册工具且模型返回 tool_use 时自动多步循环）。
func (a *Agent) SendTurn(ctx context.Context, model Model, req TurnRequest, cb TurnCallbacks) (TurnResult, error) {
	result := TurnResult{UserSeq: -1, ReplySeq: -1}
	if fcMgr := a.FileChangesManager(); fcMgr != nil {
		releasePrompt, lockErr := fcMgr.Lock.BeginPromptFor(req.Scope.CWD)
		if lockErr != nil {
			return result, lockErr
		}
		defer releasePrompt()
	}
	req.TurnID = ensureTurnID(req.TurnID)
	perm := NormalizePermissionMode(req.Permission)
	lc := a.turnLifecycle()
	if lc.OnSessionStart != nil {
		lc.OnSessionStart(ctx, req.SessionID, req.Scope.CWD, string(perm), req.Continue)
	}
	promptAppendCtx, blockedReason, blocked := a.runBeforePromptSubmit(ctx, lc, &req, perm)
	if blocked {
		result.Stop = a.finishTurnStop(ctx, req.SessionID, session.StopReasonError, blockedReason)
		return result, nil
	}
	if !req.Continue {
		a.drainHeldCollabIntoSession(ctx, req.SessionID, cb)
		content := append([]llm.Content(nil), req.Attachments...)
		if req.Text != "" || len(content) == 0 {
			content = append(content, llm.Content{Type: "text", Text: req.Text})
		}
		user := llm.Message{Role: llm.RoleUser, Content: content, DisplayText: req.DisplayText, Synthetic: req.Delivery != nil, Timestamp: time.Now().UnixMilli(), Attachments: append([]llm.FileAttachment(nil), req.FileRefs...)}
		seq, err := a.store.AppendRecord(ctx, req.SessionID, session.Record{Message: user, Delivery: req.Delivery})
		if err != nil {
			return result, err
		}
		result.UserSeq = seq
	}
	turn := a.beginTurnObservation(ctx, &req)
	toolDefs, toolMetas, hooks := a.resolveTurnTools(req, turn.isTopLevel)
	maxSteps := resolveTurnMaxSteps(req.MaxSteps, req.SessionID, hooks)

	effReadOnly := workflow.EffectiveReadOnly(ctx, a.store, req.SessionID, req.Prompt.ReadOnly)
	req.Prompt.ReadOnly = effReadOnly
	tc := a.newTurnToolContext(ctx, &req, &perm, effReadOnly, turn.isTopLevel)

	if a.store != nil && req.SessionID != "" {
		_ = a.store.SetTurnStop(context.WithoutCancel(ctx), req.SessionID, nil)
	}
	initMsgs, _ := a.store.Messages(ctx, req.SessionID)
	wfTrack := workflow.NewTurnTracker(initMsgs)
	repWatch := a.sessionRepetitionWatch(req.SessionID, !req.Continue)
	recovery := guard.NewRecoveryTracker()
	awaitWatch := guard.NewAwaitWatch()
	var nextSyntheticNote string
	pendingContinue, steeredInTurn, retryingStep, stepEndContinues := req.Continue, false, false, 0
	var overflow compaction.OverflowState
	var lastReqAt time.Time

	for step := 0; step < maxSteps; step++ {
		rawHistory, err := a.store.Messages(ctx, req.SessionID)
		if err != nil {
			result.Stop = a.finishTurnStop(ctx, req.SessionID, session.StopReasonError, err.Error())
			return result, err
		}
		history, ctxRec := a.projectRequestMessages(ctx, req.SessionID, rawHistory)
		budget := compaction.ComputeBudgetWithTiers(req.WindowTokens, compaction.PricingTiers(req.Pricing))
		usageSnap := compaction.ComputeContextUsageAfter(estimatedSystemTokens(ctxRec), compaction.EstimateToolsTokens(toolDefs), history, max(latestCompactedAt(ctxRec), ctxRec.ViewsAt))
		if overflow.Stage == 0 && compaction.ShouldAutoCompact(usageSnap.UsedTokens, len(history), budget) {
			if cRes, cErr := a.compactTurnSession(ctx, model, req, cb, lastReqAt, "auto"); cErr == nil && cRes.Compacted {
				if cRes.Record.Estimate != nil && cb.OnContextEstimate != nil {
					cb.OnContextEstimate(*cRes.Record.Estimate)
				}
				history, ctxRec = a.projectRequestMessages(ctx, req.SessionID, rawHistory)
			}
		}
		if pendingContinue {
			history = append(history, syntheticMidTurnMessage(continuePromptText(req.Text)))
		} else if nextSyntheticNote != "" {
			history = append(history, syntheticMidTurnMessage(nextSyntheticNote))
		}
		now := time.Now()
		startedAt := now.UnixMilli()
		_, isRich := model.(RichModel)
		prepared := a.prepareStepContext(ctx, req, perm, isRich, history, toolDefs, toolMetas, hooks, promptAppendCtx, now)
		prepared.Messages = repWatch.ReplaceRepeats(prepared.Messages, repeatExcludedOriginIDs(ctxRec))
		if steeredInTurn {
			prepared.Messages = delivery.WithSteeringNote(prepared.Messages, false)
		}
		result.ReplySeq, result.Steps = -1, step+1
		if step > 0 && !retryingStep && cb.OnStepStart != nil {
			cb.OnStepStart(step, -1)
		}
		retryingStep = false

		opts := req.Options
		if opts.SessionID == "" {
			opts.SessionID = req.SessionID
		}
		if len(prepared.Tools) > 0 {
			opts.Tools = prepared.Tools
		}
		if prepared.System != "" {
			opts.System = prepared.System
		}
		head := session.DraftHead{Provider: req.ProviderID, Model: req.ModelID, Timestamp: startedAt}
		stepCB := a.wrapStepCallbacks(turn, step, cb)
		reply, thinkingMS, discardedOut, modelErr := a.streamStep(ctx, model, req.SessionID, head, startedAt, prepared.Messages, opts, stepCB)
		stepSpend := buildStepSpendContext(prepared, ctxRec, discardedOut)
		a.observeModelStep(&turn, step, startedAt, req, prepared, reply, modelErr, ctx.Err())
		if a.tryRecoverContextOverflow(ctx, model, req, cb, turn, step, history, &ctxRec, modelErr, &overflow) {
			if lc.OnStepRetry != nil {
				lc.OnStepRetry(req.SessionID)
			}
			retryingStep = true
			step--
			continue
		}
		if modelErr == nil && ctx.Err() == nil {
			lastReqAt = time.Now()
			overflow.Reset()
		}
		pendingContinue, nextSyntheticNote, steeredInTurn, promptAppendCtx = false, "", false, ""
		a.coerceReplyToolCalls(&reply)
		if modelErr == nil && ctx.Err() == nil {
			a.saveStepContextEstimate(ctx, req.SessionID, prepared, prepared.Tools, reply, cb)
		}
		result.Reply = reply
		if ctx.Err() != nil && modelErr == nil && !hasReplyContent(reply) {
			// 用户在首字产生前取消且无报错内容时直接清草稿，避免落盘空白占位消息（清理失败不影响本次中止返回）。
			result.Reply.StopReason = llm.StopAborted
			_ = a.store.DropDraft(context.WithoutCancel(ctx), req.SessionID)
			a.recordStepSpend(ctx, req.SessionID, req.ProviderID, req.ModelID, req.Pricing, reply, thinkingMS, 0, 0, 0, stepSpend)
			result.Stop = a.finishTurnStop(ctx, req.SessionID, session.StopReasonAborted, "")
			return result, nil
		}
		if reply.Role == "" {
			reply.Role = llm.RoleAssistant
		}
		replySeq, err := a.store.AppendReturningSeq(context.WithoutCancel(ctx), req.SessionID, reply)
		if err != nil {
			result.Stop = a.finishTurnStop(ctx, req.SessionID, session.StopReasonError, err.Error())
			return result, err
		}
		result.ReplySeq = replySeq
		if cb.OnStepSaved != nil {
			cb.OnStepSaved(step, replySeq)
		}
		if modelErr != nil || ctx.Err() != nil {
			errText := ""
			if ctx.Err() != nil && modelErr == nil {
				result.Reply.StopReason, errText = llm.StopAborted, "aborted"
				result.Stop = a.finishTurnStop(ctx, req.SessionID, session.StopReasonAborted, "")
			} else {
				if modelErr != nil {
					errText = modelErr.Error()
				}
				result.Stop = a.finishTurnStop(ctx, req.SessionID, session.StopReasonError, errText)
			}
			if lc.OnStopFailure != nil {
				lc.OnStopFailure(ctx, req.SessionID, req.TurnID, req.Scope.CWD, string(perm), errText)
			}
			a.recordStepSpend(ctx, req.SessionID, req.ProviderID, req.ModelID, req.Pricing, reply, thinkingMS, 0, 0, 0, stepSpend)
			return result, modelErr
		}

		calls := reply.ToolUses()
		if handled, cont, stopReason, stopErr, hErr := a.handleAbnormalReply(ctx, req, reply, calls, thinkingMS, stepSpend, cb, recovery, &nextSyntheticNote); handled {
			if hErr != nil {
				result.Stop = a.finishTurnStop(ctx, req.SessionID, session.StopReasonError, hErr.Error())
				return result, hErr
			}
			if cont {
				if step+1 < maxSteps {
					a.consumeStepBoundary(ctx, req, cb, false, repWatch, nil, nil, &steeredInTurn, &nextSyntheticNote)
				}
				continue
			}
			result.Stop = a.finishTurnStop(ctx, req.SessionID, stopReason, stopErr)
			return result, nil
		}

		if reply.StopReason != llm.StopToolUse || len(calls) == 0 || a.registry == nil {
			a.recordStepSpend(ctx, req.SessionID, req.ProviderID, req.ModelID, req.Pricing, reply, thinkingMS, 0, 0, 0, stepSpend)
			if step+1 < maxSteps && a.consumeStepBoundary(ctx, req, cb, true, repWatch, recovery, wfTrack, &steeredInTurn, &nextSyntheticNote) {
				continue
			}
			if step+1 < maxSteps && a.registry != nil && !req.DisableTools {
				latestRaw, _ := a.store.Messages(ctx, req.SessionID)
				if nudge, need := wfTrack.OnNaturalFinish(tc.EffectiveReadOnly, !req.Prompt.IsSubsession, latestRaw); need {
					nextSyntheticNote = nudge
					continue
				}
			}
			if step+1 < maxSteps && lc.OnStop != nil {
				if cont, note := lc.OnStop(ctx, req.SessionID, req.TurnID, req.Scope.CWD, string(perm)); cont {
					nextSyntheticNote = note
					continue
				}
			}
			if cont, stopReason, stopErr, note := a.runAfterStepEnd(ctx, req, perm, step, reply, false, true, &stepEndContinues, step+1 < maxSteps); cont {
				nextSyntheticNote = note
				continue
			} else if stopReason != "" {
				result.Stop = a.finishTurnStop(ctx, req.SessionID, stopReason, stopErr)
				return result, nil
			}
			result.Stop = a.finishTurnStop(ctx, req.SessionID, session.StopReasonDone, "")
			return result, nil
		}

		// 自愈 4：批量 ≥2 个工具同时缺失 required 必填参数时整批拦截不执行，并回调 OnToolDone 避免界面卡死。
		if guard.IsArgumentsLost(calls, a.toolSchemaOf) {
			a.recordStepSpend(ctx, req.SessionID, req.ProviderID, req.ModelID, req.Pricing, reply, thinkingMS, 0, 0, 0, stepSpend)
			note, exhausted, reason := recovery.OnArgumentsLost()
			errRes := rejectedBatchResults(calls, "Missing required tool arguments; batch skipped.")
			emitRejectedToolBatch(calls, errRes, cb)
			if err := a.appendToolResults(ctx, req.SessionID, errRes); err != nil {
				return result, err
			}
			if exhausted {
				result.Stop = a.finishTurnStop(ctx, req.SessionID, session.StopReasonError, reason)
				return result, nil
			}
			nextSyntheticNote = note
			continue
		}
		recovery.ResetNormalProgress()
		stalledReason, stepNote, term, err := a.runAndRecordToolStep(ctx, req, tc, reply, calls, hooks, cb, thinkingMS, stepSpend, repWatch, awaitWatch, recovery, wfTrack)
		if err != nil {
			result.Stop = a.finishTurnStop(ctx, req.SessionID, session.StopReasonError, err.Error())
			return result, err
		}
		if ctx.Err() != nil {
			result.Reply.StopReason = llm.StopAborted
			result.Stop = a.finishTurnStop(ctx, req.SessionID, session.StopReasonAborted, "")
			return result, nil
		}
		if workflow.IsSilentTerminate(term) {
			result.Stop = a.finishTurnStop(ctx, req.SessionID, session.StopReasonDone, "")
			return result, nil
		}
		if stalledReason != "" {
			result.Stop = a.finishTurnStop(ctx, req.SessionID, session.StopReasonStalled, stalledReason)
			return result, nil
		}
		if cont, stopReason, stopErr, note := a.runAfterStepEnd(ctx, req, perm, step, reply, true, false, &stepEndContinues, step+1 < maxSteps); stopReason != "" {
			result.Stop = a.finishTurnStop(ctx, req.SessionID, stopReason, stopErr)
			return result, nil
		} else if cont && note != "" {
			stepNote = joinStepNote(stepNote, note)
		}
		if step+1 >= maxSteps || !a.consumeStepBoundary(ctx, req, cb, false, repWatch, nil, wfTrack, &steeredInTurn, &nextSyntheticNote) {
			nextSyntheticNote = stepNote
		}
	}
	result.Stop = a.finishTurnStop(ctx, req.SessionID, session.StopReasonMaxTurns, locales.LoopOutputLimit())
	return result, nil
}
