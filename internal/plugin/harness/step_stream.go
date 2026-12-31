// step_stream.go 封装默认推理单步流式拉取、草稿快照、异常截断/空回复自愈以及向微内核提交的纯数值账本结算。
package harness

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"plume/internal/core/agent"
	"plume/internal/core/agent/compaction"
	"plume/internal/core/agent/guard"
	"plume/internal/core/llm"
	"plume/internal/core/session"
)

type stepStreamResult struct {
	reply        llm.Message
	thinkingMS   int64
	discardedOut int
	textRepeated bool
	modelErr     error
}

type stepStreamCollector struct {
	ctx               context.Context
	cancel            context.CancelFunc
	store             *session.Store
	sessionID         string
	head              session.DraftHead
	startedAt         int64
	cb                agent.TurnCallbacks
	mu                sync.Mutex
	partialText       strings.Builder
	partialThink      strings.Builder
	firstWordAt       int64
	thinkingStartedAt time.Time
	thinkingMS        int64
	discardedOut      int
	draftErrLogged    bool
	repeatGuard       *stepTextRepeatGuard
	newFilters        func() []agent.ReplyFilter
	filters           []agent.ReplyFilter
}

func (c *stepStreamCollector) recordDraftDeltaErr(kind string, err error) {
	c.mu.Lock()
	if err == nil {
		c.draftErrLogged = false
		c.mu.Unlock()
		return
	}
	shouldLog := !c.draftErrLogged
	c.draftErrLogged = true
	c.mu.Unlock()
	if shouldLog {
		logPersistErr("append "+kind+" draft delta", c.sessionID, err)
	}
}

func (c *stepStreamCollector) closeThinkLocked() {
	if !c.thinkingStartedAt.IsZero() && c.thinkingMS == 0 {
		c.thinkingMS = max(int64(1), time.Since(c.thinkingStartedAt).Milliseconds())
	}
}

func (c *stepStreamCollector) isRepeated() bool {
	c.mu.Lock()
	v := c.repeatGuard.repeated
	c.mu.Unlock()
	return v
}

func (c *stepStreamCollector) onText(delta string) {
	c.mu.Lock()
	if c.repeatGuard.repeated {
		c.mu.Unlock()
		return
	}
	c.closeThinkLocked()
	if c.firstWordAt == 0 && delta != "" {
		c.firstWordAt = time.Now().UnixMilli()
	}
	c.partialText.WriteString(delta)
	truncated, hitNow := c.repeatGuard.feed(delta, c.partialText.String())
	c.mu.Unlock()
	if hitNow {
		c.cancel()
		if c.cb.OnTextReplace != nil {
			c.cb.OnTextReplace(truncated)
		}
		return
	}
	if c.cb.OnText != nil {
		c.cb.OnText(delta)
	}
	if delta != "" && c.store != nil {
		// 草稿为崩溃恢复辅助，按步去重记录首次写入失败，避免流式逐块故障引发日志风暴。
		c.recordDraftDeltaErr("text", c.store.AppendDraftDelta(context.WithoutCancel(c.ctx), c.sessionID, c.head, "text", delta))
	}
}

func (c *stepStreamCollector) onThinking(delta string) {
	c.mu.Lock()
	if c.repeatGuard.repeated {
		c.mu.Unlock()
		return
	}
	if c.thinkingStartedAt.IsZero() && delta != "" {
		c.thinkingStartedAt = time.Now()
	}
	c.partialThink.WriteString(delta)
	c.mu.Unlock()
	if c.cb.OnThinking != nil {
		c.cb.OnThinking(delta)
	}
	if delta != "" && c.store != nil {
		c.recordDraftDeltaErr("thinking", c.store.AppendDraftDelta(context.WithoutCancel(c.ctx), c.sessionID, c.head, "thinking", delta))
	}
}

func (c *stepStreamCollector) onReset() {
	c.filters = c.newFilters()
	c.mu.Lock()
	c.discardedOut += compaction.EstimateTextTokens(c.partialText.String()) + compaction.EstimateTextTokens(c.partialThink.String())
	c.partialText.Reset()
	c.partialThink.Reset()
	c.firstWordAt = 0
	c.thinkingStartedAt = time.Time{}
	c.thinkingMS = 0
	c.draftErrLogged = false
	c.repeatGuard.reset()
	c.mu.Unlock()
	if c.store != nil {
		if err := c.store.DropDraft(context.WithoutCancel(c.ctx), c.sessionID); err != nil {
			logPersistErr("drop draft on reset", c.sessionID, err)
		}
	}
	if c.cb.OnReset != nil {
		c.cb.OnReset()
	}
}

func (c *stepStreamCollector) streamCallbacks() llm.StreamCallbacks {
	return llm.StreamCallbacks{
		OnText:     c.onRawText,
		OnThinking: c.onThinking,
		OnToolUseStart: func(id, name string) {
			if !c.isRepeated() && c.cb.OnToolUseStart != nil {
				c.cb.OnToolUseStart(id, name)
			}
		},
		OnToolUseDelta: func(id, partial string) {
			if !c.isRepeated() && c.cb.OnToolUseDelta != nil {
				c.cb.OnToolUseDelta(id, partial)
			}
		},
		OnToolUse: func(call llm.Content) {
			if !c.isRepeated() && c.cb.OnToolUse != nil {
				c.cb.OnToolUse(call)
			}
		},
		OnRetry: c.cb.OnRetry,
		OnReset: c.onReset,
	}
}

func (c *stepStreamCollector) finish(reply llm.Message, modelErr error) stepStreamResult {
	c.mu.Lock()
	c.closeThinkLocked()
	finalThinkingMS, finalFirstWord, finalDiscarded := c.thinkingMS, c.firstWordAt, c.discardedOut
	hitRepeated, finalTruncated := c.repeatGuard.repeated, c.repeatGuard.truncated
	c.mu.Unlock()
	if reply.StartedAt == 0 {
		reply.StartedAt = c.startedAt
	}
	if reply.FirstWordAt == 0 && finalFirstWord != 0 {
		reply.FirstWordAt = finalFirstWord
	}
	if reply.FinishedAt == 0 {
		reply.FinishedAt = time.Now().UnixMilli()
	}
	if reply.Timestamp == 0 {
		reply.Timestamp = reply.FinishedAt
	}
	// 仅在父上下文未被用户主动取消时才将主动截停归因为正文复读，确保用户手动停止优先级更高；
	// 但只要已触发复读截停，界面已替换为截短正文，存盘也必须同步截短保持一致。
	textRepeated := hitRepeated && c.ctx.Err() == nil
	if hitRepeated {
		applyTruncatedReplyText(&reply, finalTruncated)
		if textRepeated {
			modelErr = nil
		} else {
			reply.StopReason = llm.StopAborted
			reply.ErrorMessage = ""
			if errors.Is(modelErr, context.Canceled) {
				modelErr = nil
			}
		}
	}
	return stepStreamResult{
		reply:        reply,
		thinkingMS:   finalThinkingMS,
		discardedOut: finalDiscarded,
		textRepeated: textRepeated,
		modelErr:     modelErr,
	}
}

func (h *DefaultHarness) streamStep(
	ctx context.Context,
	model agent.Model,
	sessionID string,
	head session.DraftHead,
	startedAt int64,
	history []llm.Message,
	opts llm.StreamOptions,
	cb agent.TurnCallbacks,
) stepStreamResult {
	stepCtx, cancelStep := context.WithCancel(ctx)
	defer cancelStep()
	col := &stepStreamCollector{
		ctx:         ctx,
		cancel:      cancelStep,
		store:       h.kernel.Store(),
		sessionID:   sessionID,
		head:        head,
		startedAt:   startedAt,
		cb:          cb,
		repeatGuard: newStepTextRepeatGuard(),
		newFilters:  h.replyFilters,
		filters:     h.replyFilters(),
	}
	var reply llm.Message
	var modelErr error
	if rich, ok := model.(agent.RichModel); ok {
		reply, modelErr = rich.StreamWithOptions(stepCtx, history, opts, col.streamCallbacks())
	} else {
		reply, modelErr = model.Stream(stepCtx, history, col.onRawText)
	}
	col.closeFilters(&reply)
	return col.finish(reply, modelErr)
}

// handleAbnormalReply 处理输出截断（纯文本续写/纯思考收敛降档/工具调用截断拆小）与完全空回复自愈。
func (h *DefaultHarness) handleAbnormalReply(
	ctx context.Context, req agent.TurnRequest, stepOpts llm.StreamOptions, reply llm.Message, calls []llm.Content,
	thinkingMS int64, stepSpend *compaction.SpendStepContext, cb agent.TurnCallbacks,
	recovery *guard.RecoveryTracker, nextNote *string, thinkingOverride *llm.ThinkingEffort,
) (handled, cont bool, stopReason session.TurnStopReason, stopErr string, err error) {
	if reply.StopReason == llm.StopLength {
		h.recordStepSpend(ctx, req.SessionID, req.ProviderID, req.ModelID, req.Pricing, reply, thinkingMS, 0, 0, 0, stepSpend)
		if len(calls) > 0 {
			note, exhausted, reason := recovery.OnTruncatedToolCalls()
			errRes := rejectedBatchResults(calls, "Tool call arguments were truncated at max_tokens.")
			emitRejectedToolBatch(calls, errRes, cb)
			if aErr := h.appendToolResults(ctx, req.SessionID, errRes); aErr != nil {
				return true, false, session.StopReasonError, aErr.Error(), aErr
			}
			if exhausted {
				return true, false, session.StopReasonError, reason, nil
			}
			*nextNote = note
			return true, true, "", "", nil
		}
		if isThinkingOnlyReply(reply) {
			note, exhausted, reason := recovery.OnThinkingMaxTokens()
			if exhausted {
				return true, false, session.StopReasonMaxTurns, reason, nil
			}
			if thinkingOverride != nil {
				supportsThinking := stepOpts.SupportsThinking == nil || *stepOpts.SupportsThinking
				curEffort := llm.EffectiveThinking(stepOpts.Thinking, supportsThinking, stepOpts.ThinkingOptions)
				if stepped := llm.StepDownThinkingEffort(curEffort, stepOpts.ThinkingOptions); stepped != "" && stepped != curEffort {
					*thinkingOverride = stepped
				}
			}
			*nextNote = note
			return true, true, "", "", nil
		}
		note, exhausted, reason := recovery.OnMaxTokens()
		if exhausted {
			return true, false, session.StopReasonMaxTurns, reason, nil
		}
		*nextNote = note
		return true, true, "", "", nil
	}
	if !hasDeliverableContent(reply) {
		h.recordStepSpend(ctx, req.SessionID, req.ProviderID, req.ModelID, req.Pricing, reply, thinkingMS, 0, 0, 0, stepSpend)
		note, exhausted, reason := recovery.OnEmptyReply(guard.EmptyReplyHint(req.SessionID, req.Waiters))
		if exhausted {
			return true, false, session.StopReasonError, reason, nil
		}
		*nextNote = note
		return true, true, "", "", nil
	}
	return false, false, "", "", nil
}

func buildStepSpendContext(prepared preparedStepContext, ctxRec session.ContextRecord, discardedOut int) *compaction.SpendStepContext {
	return &compaction.SpendStepContext{
		System:           prepared.System,
		Sections:         sectionInputsFromPrepared(prepared),
		Tools:            prepared.Tools,
		Messages:         prepared.Messages,
		CompactionsCount: len(ctxRec.Compactions),
		ViewsAt:          ctxRec.ViewsAt,
		WithheldCount:    len(ctxRec.Withheld),
		RevocationGen:    ctxRec.State.RevocationGen,
		DiscardedOutput:  discardedOut,
	}
}

func (h *DefaultHarness) recordStepSpend(
	ctx context.Context,
	sessionID, fallbackProvider, fallbackModel string,
	pricing *llm.ModelPricing,
	reply llm.Message,
	thinkingMS int64,
	toolsCount, toolErrors int,
	toolMS int64,
	stepCtx *compaction.SpendStepContext,
) {
	if h == nil || h.kernel == nil || h.kernel.Store() == nil || reply.Usage == nil {
		return
	}
	u := *reply.Usage
	u.Input = max(0, u.Input)
	u.Output = max(0, u.Output)
	u.CacheRead = max(0, u.CacheRead)
	u.CacheWrite = max(0, u.CacheWrite)
	if u.Input+u.Output+u.CacheRead+u.CacheWrite == 0 {
		return
	}
	provider := strings.TrimSpace(reply.Provider)
	if provider == "" {
		provider = strings.TrimSpace(fallbackProvider)
	}
	modelID := strings.TrimSpace(reply.Model)
	if modelID == "" {
		modelID = strings.TrimSpace(fallbackModel)
	}
	effPricing := agent.ResolveEffectivePricing(provider, modelID, pricing)
	cost, priced := compaction.ComputeSpendCost(u, effPricing)
	tmp := session.SpendRecord{
		SessionID: sessionID, Provider: provider, Model: modelID,
		Input: u.Input, Output: u.Output, CacheRead: u.CacheRead, CacheWrite: u.CacheWrite,
		Cost: cost, Priced: priced,
	}
	h.kernel.SpendTracker().PopulateSpendRecord(&tmp, stepCtx, reply, effPricing)
	ts := reply.FinishedAt
	if ts == 0 {
		ts = reply.Timestamp
	}
	tmp.Timestamp = ts
	if thinkingMS > 0 {
		tms := thinkingMS
		tmp.ThinkingMS = &tms
	}
	if toolsCount > 0 {
		tc, te, tm := toolsCount, toolErrors, toolMS
		tmp.Tools, tmp.ToolErrors, tmp.ToolMS = &tc, &te, &tm
	}
	// 账本落盘为辅助计量，失败记录日志但不覆盖主对话返回错误。
	if err := h.kernel.RecordSpend(ctx, agent.TurnSpendInput{
		Record:      tmp,
		StartedAt:   reply.StartedAt,
		FirstWordAt: reply.FirstWordAt,
		FinishedAt:  reply.FinishedAt,
		Pricing:     effPricing,
		HasParts:    true,
	}); err != nil {
		logPersistErr("record step spend", sessionID, err)
	}
}

func (h *DefaultHarness) appendToolResults(ctx context.Context, sessionID string, results []llm.Content) error {
	toolMsg := llm.Message{
		Role:      llm.RoleUser,
		Content:   results,
		Timestamp: time.Now().UnixMilli(),
	}
	_, err := h.kernel.Store().AppendReturningSeq(context.WithoutCancel(ctx), sessionID, toolMsg)
	return err
}

func syntheticMidTurnMessage(text string) llm.Message {
	return syntheticMidTurnMessageAt(text, time.Now().UnixMilli())
}

func syntheticMidTurnMessageAt(text string, timestamp int64) llm.Message {
	if timestamp <= 0 {
		timestamp = time.Now().UnixMilli()
	}
	return llm.Message{
		Role:      llm.RoleUser,
		Content:   []llm.Content{{Type: "text", Text: text}},
		Timestamp: timestamp,
		Synthetic: true,
		MidTurn:   true,
	}
}

// appendPanelContextToLastUserMsg 将主线程拍齐的 <workspace_panel_state> 附加到发往模型的
// 最新一条非 tool_result、非运行时合成（如 <env>/<plume:event>/MidTurn）的用户消息副本末尾，
// 保持静态 S0–S3 前缀稳定并在多步工具调用与跨轮重放中维持字节一致。
func appendPanelContextToLastUserMsg(msgs []llm.Message, panelCtx string) []llm.Message {
	panelCtx = strings.TrimSpace(panelCtx)
	if panelCtx == "" {
		return msgs
	}
	target := -1
	fallback := -1
	for i := len(msgs) - 1; i >= 0; i-- {
		m := msgs[i]
		if m.Role != llm.RoleUser || m.IsToolResultOnly() {
			continue
		}
		if !m.Synthetic {
			target = i
			break
		}
		if fallback < 0 && !m.MidTurn && !isRuntimeInjectedSynthetic(m) {
			fallback = i
		}
	}
	if target < 0 {
		target = fallback
	}
	out := slices.Clone(msgs)
	if target < 0 {
		return append(out, syntheticMidTurnMessage(panelCtx))
	}
	msgCopy := out[target]
	msgCopy.Content = append(slices.Clone(msgCopy.Content), llm.Content{Type: "text", Text: panelCtx})
	out[target] = msgCopy
	return out
}

func isRuntimeInjectedSynthetic(m llm.Message) bool {
	text := strings.TrimSpace(m.Text())
	return strings.HasPrefix(text, "<env>") || strings.HasPrefix(text, "<plume:event")
}

// projectRequestRecords 基于持久化 Record（含已受理提交的 TurnContext）投影发往模型的有效消息序列：
// 先按原始记录下标应用压缩窗口（保证 KeptFrom 精确对齐），再回放各轮 PanelContext 与 PromptAppendContext。
// 因为该函数决定模型实际可见上下文，所以经 ContextStrict 严格解码，损坏 JSON 时 fail-closed 报错而非静默丢弃脱敏与撤回视图。
func (h *DefaultHarness) projectRequestRecords(ctx context.Context, sessionID string, records []session.Record) ([]llm.Message, session.ContextRecord, error) {
	rawMsgs := make([]llm.Message, len(records))
	for i, r := range records {
		msg := r.Message
		if r.TurnContext != nil && strings.TrimSpace(r.TurnContext.PanelContext) != "" {
			msg.Content = append(slices.Clone(msg.Content), llm.Content{
				Type: "text",
				Text: strings.TrimSpace(r.TurnContext.PanelContext),
			})
		}
		rawMsgs[i] = msg
	}
	store := h.kernel.Store()
	if store == nil || sessionID == "" {
		return expandRecordTurnContexts(rawMsgs, records, 0), session.ContextRecord{}, nil
	}
	rec, err := store.ContextStrict(ctx, sessionID)
	if err != nil {
		return nil, session.ContextRecord{}, err
	}
	eff := compaction.EffectiveMessages(rawMsgs, rec)
	eff = expandRecordTurnContextsWithCompaction(eff, records, rec)
	eff = compaction.DropUneventful(eff)
	eff = compaction.ApplyViews(eff, rec.Views)
	eff = compaction.ApplyWithheld(eff, rec.Withheld)
	return eff, rec, nil
}

func expandRecordTurnContextsWithCompaction(eff []llm.Message, records []session.Record, ctxRec session.ContextRecord) []llm.Message {
	keptFrom := 0
	for i := len(ctxRec.Compactions) - 1; i >= 0; i-- {
		e := ctxRec.Compactions[i]
		if e.KeptFrom < 0 || e.KeptFrom >= len(records) {
			continue
		}
		if e.KeptStamp > 0 && records[e.KeptFrom].Message.Timestamp != e.KeptStamp {
			continue
		}
		keptFrom = e.KeptFrom
		break
	}
	tailRecords := records[keptFrom:]
	tailLen := len(tailRecords)
	if tailLen == 0 || len(eff) < tailLen {
		return eff
	}
	headLen := len(eff) - tailLen
	return expandRecordTurnContexts(eff, tailRecords, headLen)
}

func expandRecordTurnContexts(eff []llm.Message, tailRecords []session.Record, headLen int) []llm.Message {
	hasAppend := false
	for _, r := range tailRecords {
		if r.TurnContext != nil && strings.TrimSpace(r.TurnContext.PromptAppendContext) != "" {
			hasAppend = true
			break
		}
	}
	if !hasAppend {
		return eff
	}
	out := make([]llm.Message, 0, len(eff)+len(tailRecords))
	out = append(out, eff[:headLen]...)
	for i, r := range tailRecords {
		out = append(out, eff[headLen+i])
		if r.TurnContext == nil {
			continue
		}
		if text := strings.TrimSpace(r.TurnContext.PromptAppendContext); text != "" {
			out = append(out, syntheticMidTurnMessageAt(text, r.TurnContext.PromptAppendAt))
		}
	}
	return out
}

// persistStepReplyWithMidTurn 在模型受理后原子落盘本步待提交的 UI 隐藏 MidTurn 附注与助手回复，
// 同步持久化一次解析好的决策选择卡（InteractionCard）并返回最终助手消息的 seq。未受理路径绝不落盘 MidTurn 附注。
func (h *DefaultHarness) persistStepReplyWithMidTurn(
	ctx context.Context,
	sessionID string,
	accepted bool,
	midTurn []llm.Message,
	reply llm.Message,
	interactionCard *session.RecordInteractionCard,
) (int, error) {
	store := h.kernel.Store()
	if !accepted || len(midTurn) == 0 {
		return store.AppendRecord(context.WithoutCancel(ctx), sessionID, session.Record{
			Message:         reply,
			InteractionCard: interactionCard,
		})
	}
	recs := make([]session.Record, 0, len(midTurn)+1)
	for _, m := range midTurn {
		recs = append(recs, session.Record{
			Message: m,
			Origin:  "runtime_midturn",
		})
	}
	recs = append(recs, session.Record{Message: reply, InteractionCard: interactionCard})
	firstSeq, err := store.AppendRecords(context.WithoutCancel(ctx), sessionID, recs)
	if err != nil {
		return 0, err
	}
	return firstSeq + len(midTurn), nil
}

func hasDeliverableContent(m llm.Message) bool {
	if strings.TrimSpace(m.ErrorMessage) != "" {
		return true
	}
	for _, b := range m.Content {
		switch b.Type {
		case "text":
			if strings.TrimSpace(b.Text) != "" {
				return true
			}
		case "tool_use":
			return true
		case "image":
			if b.Data != "" || b.Path != "" {
				return true
			}
		}
	}
	return false
}

func isThinkingOnlyReply(m llm.Message) bool {
	if hasDeliverableContent(m) {
		return false
	}
	for _, b := range m.Content {
		if b.Type == "thinking" && strings.TrimSpace(b.Thinking) != "" {
			return true
		}
	}
	return false
}

func hasReplyContent(m llm.Message) bool {
	if strings.TrimSpace(m.ErrorMessage) != "" {
		return true
	}
	for _, b := range m.Content {
		switch b.Type {
		case "text":
			if b.Text != "" {
				return true
			}
		case "thinking":
			if b.Thinking != "" {
				return true
			}
		case "tool_use":
			return true
		case "image":
			if b.Data != "" || b.Path != "" {
				return true
			}
		}
	}
	return false
}

func continuePromptText(custom string) string {
	if s := strings.TrimSpace(custom); s != "" {
		return s
	}
	return "Continue from where your previous response was interrupted without repeating content you already wrote."
}
