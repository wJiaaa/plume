// step_stream.go 封装默认推理单步流式拉取、草稿快照、异常截断/空回复自愈以及向微内核提交的纯数值账本结算。
package harness

import (
	"context"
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

func (h *DefaultHarness) streamStep(
	ctx context.Context,
	model agent.Model,
	sessionID string,
	head session.DraftHead,
	startedAt int64,
	history []llm.Message,
	opts llm.StreamOptions,
	cb agent.TurnCallbacks,
) (llm.Message, int64, int, error) {
	store := h.kernel.Store()
	var (
		mu                sync.Mutex
		partialText       strings.Builder
		partialThink      strings.Builder
		firstWordAt       int64
		thinkingStartedAt time.Time
		thinkingMS        int64
		discardedOut      int
		draftErrLogged    bool
	)
	recordDraftDeltaErr := func(kind string, err error) {
		mu.Lock()
		if err == nil {
			draftErrLogged = false
			mu.Unlock()
			return
		}
		shouldLog := !draftErrLogged
		draftErrLogged = true
		mu.Unlock()
		if shouldLog {
			logPersistErr("append "+kind+" draft delta", sessionID, err)
		}
	}
	closeThink := func() {
		if !thinkingStartedAt.IsZero() && thinkingMS == 0 {
			thinkingMS = max(int64(1), time.Since(thinkingStartedAt).Milliseconds())
		}
	}

	onText := func(delta string) {
		mu.Lock()
		closeThink()
		if firstWordAt == 0 && delta != "" {
			firstWordAt = time.Now().UnixMilli()
		}
		partialText.WriteString(delta)
		mu.Unlock()
		if cb.OnText != nil {
			cb.OnText(delta)
		}
		if delta != "" && store != nil {
			// 草稿为崩溃恢复辅助，按步去重记录首次写入失败，避免流式逐块故障引发日志风暴。
			recordDraftDeltaErr("text", store.AppendDraftDelta(context.WithoutCancel(ctx), sessionID, head, "text", delta))
		}
	}
	onThinking := func(delta string) {
		mu.Lock()
		if thinkingStartedAt.IsZero() && delta != "" {
			thinkingStartedAt = time.Now()
		}
		partialThink.WriteString(delta)
		mu.Unlock()
		if cb.OnThinking != nil {
			cb.OnThinking(delta)
		}
		if delta != "" && store != nil {
			recordDraftDeltaErr("thinking", store.AppendDraftDelta(context.WithoutCancel(ctx), sessionID, head, "thinking", delta))
		}
	}
	onReset := func() {
		mu.Lock()
		discardedOut += compaction.EstimateTextTokens(partialText.String()) + compaction.EstimateTextTokens(partialThink.String())
		partialText.Reset()
		partialThink.Reset()
		firstWordAt = 0
		thinkingStartedAt = time.Time{}
		thinkingMS = 0
		draftErrLogged = false
		mu.Unlock()
		if store != nil {
			if err := store.DropDraft(context.WithoutCancel(ctx), sessionID); err != nil {
				logPersistErr("drop draft on reset", sessionID, err)
			}
		}
		if cb.OnReset != nil {
			cb.OnReset()
		}
	}

	var reply llm.Message
	var modelErr error
	if rich, ok := model.(agent.RichModel); ok {
		reply, modelErr = rich.StreamWithOptions(ctx, history, opts, llm.StreamCallbacks{
			OnText:         onText,
			OnThinking:     onThinking,
			OnToolUseStart: cb.OnToolUseStart,
			OnToolUseDelta: cb.OnToolUseDelta,
			OnToolUse:      cb.OnToolUse,
			OnRetry:        cb.OnRetry,
			OnReset:        onReset,
		})
	} else {
		reply, modelErr = model.Stream(ctx, history, onText)
	}
	mu.Lock()
	closeThink()
	finalThinkingMS, finalFirstWord, finalDiscarded := thinkingMS, firstWordAt, discardedOut
	mu.Unlock()
	if reply.StartedAt == 0 {
		reply.StartedAt = startedAt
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
	return reply, finalThinkingMS, finalDiscarded, modelErr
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
func (h *DefaultHarness) projectRequestRecords(ctx context.Context, sessionID string, records []session.Record) ([]llm.Message, session.ContextRecord) {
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
		return expandRecordTurnContexts(rawMsgs, records, 0), session.ContextRecord{}
	}
	rec, _ := store.Context(ctx, sessionID)
	eff := compaction.EffectiveMessages(rawMsgs, rec)
	eff = expandRecordTurnContextsWithCompaction(eff, records, rec)
	eff = compaction.DropUneventful(eff)
	eff = compaction.ApplyViews(eff, rec.Views)
	eff = compaction.ApplyWithheld(eff, rec.Withheld)
	return eff, rec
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
