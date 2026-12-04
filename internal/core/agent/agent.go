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
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace"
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

// TurnRequest 描述一轮对话的输入、工作区边界、权限档与审批入口。
type TurnRequest struct {
	SessionID   string
	Text        string
	Attachments []llm.Content
	// FileRefs 记录用户消息附带的本地文件来源路径，随用户消息落盘供环境卡片引用分节展示。
	FileRefs []llm.FileAttachment
	// Continue 为真时不追加新的用户消息，而是用内部续写提示接着上一条中断的回复继续生成。
	Continue   bool
	Options    llm.StreamOptions
	Scope      workspace.Scope
	Permission PermissionMode
	Approver   Approver
	// MaxSteps 控制单轮最多执行多少步模型调用（<=0 使用默认 200）。
	MaxSteps int
	// DisableTools 为真时不向模型暴露工具（如纯聊天或无工作区模式）。
	DisableTools bool
	// ProviderID 与 ModelID 为费用账本与流式草稿头的兜底标识（响应缺失时使用）。
	ProviderID string
	ModelID    string
	// Pricing 为当前模型已解析定价（如 ZeroPricing 或目录/自定义单价），供 spend 账本入账。
	Pricing *llm.ModelPricing
	// Prompt 承载本轮个性化语气、全局指令、临时目录、预设来源等系统提示词配置。
	Prompt PromptConfig
	// WindowTokens 为当前模型的上下文窗口上限（<=0 默认 128k），用于 90% 自动压缩与预算分档。
	WindowTokens int
	// Waiters 可选查询当前会话挂起的后台任务，用于空回复与连续只读轮询守护。
	Waiters guard.PendingWaiters
	// ConsumeSteered 在步骤边界查看待消费插话消息而不立即移除；落库推转录后再调用 confirm 移除。
	ConsumeSteered func() (session.QueueItem, func(), bool)
	// RemoveQueueItem 可选由宿主注入的串行队列删库回调，确保与异步入库共用 FIFO 通道防止 SQLite 复活竞态。
	RemoveQueueItem func(itemID string)
}

// TurnCallbacks 接收一轮多步对话中的流式增量、工具起止、插话与上下文压缩通知。
type TurnCallbacks struct {
	// OnStepStart 在第 2 步及之后的模型调用开始时触发（第 1 步由界面预先建好占位回复）。
	OnStepStart func(step int, replySeq int)
	// OnStepSaved 在某一步助手回复写入正式 records 后回调其真实 seq。
	OnStepSaved func(step int, replySeq int)
	// OnSteered 在步骤边界将一条插话消息正式落库后立即回调，早于移除排队条，避免界面出现真空闪烁。
	OnSteered func(item session.QueueItem, seq int)
	// OnCompaction 在自动或应急上下文压缩完成时回调最新压缩行供转录更新。
	OnCompaction func(run session.CompactionRun)
	// OnContextEstimate 在每步模型调用后回调最新 7 段上下文估算。
	OnContextEstimate func(est session.ContextEstimate)
	OnText            func(string)
	OnThinking        func(string)
	OnReset           func()
	OnToolUseStart    func(id, name string)
	OnToolUseDelta    func(id, partialJSON string)
	OnToolUse         func(llm.Content)
	OnToolStart       func(call llm.Content)
	OnToolOutputDelta func(id, chunk string)
	OnToolDone        func(call llm.Content, result llm.Content)
	OnRetry           func(llm.RetryNotice)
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
	deliveryBus *delivery.Bus
	alwaysMu    sync.Mutex
	alwaysAllow map[string]map[string]bool
	repWatch    map[string]*guard.RepetitionWatch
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

// DeliveryBus、SetAlwaysAllowStore、SetPresetStore、SetScratchManager 与 Registry 访问器见 extension.go。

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
	if !req.Continue {
		var content []llm.Content
		content = append(content, req.Attachments...)
		if req.Text != "" || len(content) == 0 {
			content = append(content, llm.Content{Type: "text", Text: req.Text})
		}
		user := llm.Message{
			Role:      llm.RoleUser,
			Content:   content,
			Timestamp: time.Now().UnixMilli(),
		}
		if len(req.FileRefs) > 0 {
			user.Attachments = append([]llm.FileAttachment(nil), req.FileRefs...)
		}
		seq, err := a.store.AppendReturningSeq(ctx, req.SessionID, user)
		if err != nil {
			return result, err
		}
		result.UserSeq = seq
	}

	maxSteps := req.MaxSteps
	if maxSteps <= 0 {
		maxSteps = defaultMaxSteps
	}
	perm := NormalizePermissionMode(req.Permission)
	var toolDefs []llm.ToolDefinition
	var toolMetas []prompt.ToolMeta
	var hooks []Hook
	if a.registry != nil && !req.DisableTools {
		toolDefs = a.registry.Definitions()
		toolMetas = a.registry.ToolMetas()
		hooks = a.registry.Hooks()
	}

	a.alwaysMu.Lock()
	alwaysStore := a.alwaysStore
	a.alwaysMu.Unlock()

	tc := &ToolContext{
		SessionID:   req.SessionID,
		Scope:       req.Scope,
		Permission:  perm,
		Store:       a.store,
		Artifacts:   a.artifactStore(),
		Resources:   a.resourceRouter(),
		approver:    req.Approver,
		alwaysStore: alwaysStore,
		alwaysMu:    &a.alwaysMu,
		alwaysAllow: a.sessionAlwaysMap(req.SessionID),
	}

	// 新一轮启动先清旧停机标记；清除失败不阻断本轮继续执行，轮末会再次覆盖。
	if a.store != nil && req.SessionID != "" {
		_ = a.store.SetTurnStop(context.WithoutCancel(ctx), req.SessionID, nil)
	}
	repWatch := a.sessionRepetitionWatch(req.SessionID, !req.Continue)
	recovery := guard.NewRecoveryTracker()
	awaitWatch := guard.NewAwaitWatch()
	var nextSyntheticNote string
	pendingContinue := req.Continue
	steeredInTurn := false
	overflowStage := 0 // 0=未触发, 1=已临时收起老工具输出, 2=已回退并执行紧急压缩
	retryingStep := false
	var lastReqAt time.Time

	for step := 0; step < maxSteps; step++ {
		rawHistory, err := a.store.Messages(ctx, req.SessionID)
		if err != nil {
			result.Stop = a.finishTurnStop(ctx, req.SessionID, session.StopReasonError, err.Error())
			return result, err
		}
		history, ctxRec := a.projectRequestMessages(ctx, req.SessionID, rawHistory)
		budget := compaction.ComputeBudget(req.WindowTokens)
		usageSnap := compaction.ComputeContextUsageAfter(estimatedSystemTokens(ctxRec), compaction.EstimateToolsTokens(toolDefs), history, latestCompactedAt(ctxRec))
		if compaction.ShouldAutoCompact(usageSnap.UsedTokens, len(history), budget) {
			if cRes, cErr := a.CompactSession(ctx, model, req.SessionID, req.WindowTokens, false, false, "", lastReqAt, cb.OnCompaction); cErr == nil && cRes.Compacted {
				if cRes.Record.Estimate != nil && cb.OnContextEstimate != nil {
					cb.OnContextEstimate(*cRes.Record.Estimate)
				}
				history, ctxRec = a.projectRequestMessages(ctx, req.SessionID, rawHistory)
			}
		}
		if pendingContinue {
			history = append(history, syntheticMidTurnMessage("请接着刚才中断的地方继续回答，不要重复已经写过的内容。"))
		} else if nextSyntheticNote != "" {
			history = append(history, syntheticMidTurnMessage(nextSyntheticNote))
		}

		now := time.Now()
		startedAt := now.UnixMilli()
		_, isRich := model.(RichModel)
		prepared := a.prepareStepContext(ctx, req, perm, isRich, history, toolDefs, toolMetas, hooks, now)
		prepared.Messages = repWatch.ReplaceRepeats(prepared.Messages, repeatExcludedOriginIDs(ctxRec))
		if steeredInTurn {
			prepared.Messages = delivery.WithSteeringNote(prepared.Messages, false)
		}

		result.ReplySeq = -1
		result.Steps = step + 1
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

		head := session.DraftHead{
			Provider:  req.ProviderID,
			Model:     req.ModelID,
			Timestamp: startedAt,
		}
		reply, thinkingMS, modelErr := a.streamStep(ctx, model, req.SessionID, head, startedAt, prepared.Messages, opts, cb)
		if a.tryRecoverContextOverflow(ctx, model, req, cb, history, &ctxRec, lastReqAt, modelErr, &overflowStage) {
			// 原位重试当前步：不递增 step、不触发 OnStepStart、不丢失 pendingContinue/nextSyntheticNote/steeredInTurn。
			retryingStep = true
			step--
			continue
		}
		if modelErr == nil && ctx.Err() == nil {
			lastReqAt = time.Now()
			overflowStage = 0
		}
		pendingContinue = false
		nextSyntheticNote = ""
		steeredInTurn = false
		a.coerceReplyToolCalls(&reply)
		if modelErr == nil && ctx.Err() == nil {
			a.saveStepContextEstimate(ctx, req.SessionID, prepared, toolDefs, reply, cb)
		}
		result.Reply = reply
		if ctx.Err() != nil && modelErr == nil && !hasReplyContent(reply) {
			// 用户在首字产生前取消且无报错内容时直接清草稿，避免落盘空白占位消息（清理失败不影响本次中止返回）。
			result.Reply.StopReason = llm.StopAborted
			_ = a.store.DropDraft(context.WithoutCancel(ctx), req.SessionID)
			a.recordStepSpend(ctx, req.SessionID, req.ProviderID, req.ModelID, req.Pricing, reply, thinkingMS, 0, 0, 0)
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
			if ctx.Err() != nil && modelErr == nil {
				result.Reply.StopReason = llm.StopAborted
				result.Stop = a.finishTurnStop(ctx, req.SessionID, session.StopReasonAborted, "")
			} else {
				errText := ""
				if modelErr != nil {
					errText = modelErr.Error()
				}
				result.Stop = a.finishTurnStop(ctx, req.SessionID, session.StopReasonError, errText)
			}
			a.recordStepSpend(ctx, req.SessionID, req.ProviderID, req.ModelID, req.Pricing, reply, thinkingMS, 0, 0, 0)
			return result, modelErr
		}

		calls := reply.ToolUses()
		if handled, cont, stopReason, stopErr, hErr := a.handleAbnormalReply(ctx, req, reply, calls, thinkingMS, cb, recovery, &nextSyntheticNote); handled {
			if hErr != nil {
				result.Stop = a.finishTurnStop(ctx, req.SessionID, session.StopReasonError, hErr.Error())
				return result, hErr
			}
			if cont {
				if step+1 < maxSteps && a.consumeSteeredBoundary(ctx, req, cb) {
					repWatch.ResetForNewUserTurn()
					steeredInTurn = true
					nextSyntheticNote = ""
				}
				continue
			}
			result.Stop = a.finishTurnStop(ctx, req.SessionID, stopReason, stopErr)
			return result, nil
		}

		if reply.StopReason != llm.StopToolUse || len(calls) == 0 || a.registry == nil {
			a.recordStepSpend(ctx, req.SessionID, req.ProviderID, req.ModelID, req.Pricing, reply, thinkingMS, 0, 0, 0)
			if step+1 < maxSteps && a.consumeSteeredBoundary(ctx, req, cb) {
				recovery.ResetNormalProgress()
				repWatch.ResetForNewUserTurn()
				steeredInTurn = true
				nextSyntheticNote = ""
				continue
			}
			result.Stop = a.finishTurnStop(ctx, req.SessionID, session.StopReasonDone, "")
			return result, nil
		}

		// 自愈 4：批量 ≥2 个工具同时缺失 required 必填参数时整批拦截不执行，并回调 OnToolDone 避免界面卡死。
		if guard.IsArgumentsLost(calls, a.toolSchemaOf) {
			a.recordStepSpend(ctx, req.SessionID, req.ProviderID, req.ModelID, req.Pricing, reply, thinkingMS, 0, 0, 0)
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
		stalledReason, stepNote, err := a.runAndRecordToolStep(ctx, req, tc, reply, calls, hooks, cb, thinkingMS, repWatch, awaitWatch, recovery)
		if err != nil {
			result.Stop = a.finishTurnStop(ctx, req.SessionID, session.StopReasonError, err.Error())
			return result, err
		}
		if ctx.Err() != nil {
			result.Reply.StopReason = llm.StopAborted
			result.Stop = a.finishTurnStop(ctx, req.SessionID, session.StopReasonAborted, "")
			return result, nil
		}
		if stalledReason != "" {
			result.Stop = a.finishTurnStop(ctx, req.SessionID, session.StopReasonStalled, stalledReason)
			return result, nil
		}
		if step+1 < maxSteps && a.consumeSteeredBoundary(ctx, req, cb) {
			repWatch.ResetForNewUserTurn()
			steeredInTurn = true
			nextSyntheticNote = ""
		} else {
			nextSyntheticNote = stepNote
		}
	}
	result.Stop = a.finishTurnStop(ctx, req.SessionID, session.StopReasonMaxTurns, locales.LoopOutputLimit())
	return result, nil
}
