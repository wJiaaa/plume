// persist.go 封装流式草稿快照拼装、空回复判定以及单步与标题生成的 spend 费用账本写入。
package agent

import (
	"context"
	"strings"
	"sync"
	"time"

	"plume/internal/core/agent/compaction"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/agent/guard"
	"plume/internal/core/llm"
	"plume/internal/core/llm/catalog"
	"plume/internal/core/session"
)

func (a *Agent) sessionAlwaysMap(sessionID string) map[string]bool {
	a.alwaysMu.Lock()
	defer a.alwaysMu.Unlock()
	m := a.alwaysAllow[sessionID]
	if m == nil {
		m = map[string]bool{}
		a.alwaysAllow[sessionID] = m
	}
	return m
}

func (a *Agent) sessionRepetitionWatch(sessionID string, reset bool) *guard.RepetitionWatch {
	a.alwaysMu.Lock()
	defer a.alwaysMu.Unlock()
	if a.repWatch == nil {
		a.repWatch = map[string]*guard.RepetitionWatch{}
	}
	w := a.repWatch[sessionID]
	if w == nil {
		w = guard.NewRepetitionWatch()
		a.repWatch[sessionID] = w
	} else if reset {
		w.ResetForNewUserTurn()
	}
	return w
}

// ResetRepetitionWatch 在撤回或截断会话后清除重复调用检测器历史，避免被截断轮次误触发后续熔断。
func (a *Agent) ResetRepetitionWatch(sessionID string) {
	if a == nil || sessionID == "" {
		return
	}
	a.alwaysMu.Lock()
	delete(a.repWatch, sessionID)
	a.alwaysMu.Unlock()
}

// ForgetSession 释放指定会话在内存中的重复检测、投递总线、缓存前缀追踪与会话级授权状态。
func (a *Agent) ForgetSession(sessionID string) {
	a.alwaysMu.Lock()
	delete(a.alwaysAllow, sessionID)
	delete(a.repWatch, sessionID)
	bus, tracker := a.deliveryBus, a.spendTrack
	a.alwaysMu.Unlock()
	if bus != nil {
		bus.ForgetSession(sessionID)
	}
	if tracker != nil {
		tracker.Forget(sessionID)
	}
}

func (a *Agent) spendTracker() *compaction.SpendPrefixTracker {
	a.alwaysMu.Lock()
	defer a.alwaysMu.Unlock()
	if a.spendTrack == nil {
		a.spendTrack = compaction.NewSpendPrefixTracker()
	}
	return a.spendTrack
}

func buildStepSpendContext(prepared preparedStepContext, ctxRec session.ContextRecord, discardedOut int) *compaction.SpendStepContext {
	secs := make([]compaction.SectionInput, 0, len(prepared.Sections))
	for _, s := range prepared.Sections {
		secs = append(secs, compaction.SectionInput{ID: s.ID, Text: s.Text})
	}
	return &compaction.SpendStepContext{
		System:           prepared.System,
		Sections:         secs,
		Tools:            prepared.Tools,
		Messages:         prepared.Messages,
		CompactionsCount: len(ctxRec.Compactions),
		ViewsAt:          ctxRec.ViewsAt,
		WithheldCount:    len(ctxRec.Withheld),
		DiscardedOutput:  discardedOut,
	}
}

func (a *Agent) finishTurnStop(ctx context.Context, sessionID string, reason session.TurnStopReason, errMsg string) session.TurnStop {
	st := session.TurnStop{Reason: reason, Error: errMsg}
	if a.store != nil && sessionID != "" {
		// 停机标记持久化失败时仍将结果通过 TurnResult 返回给内存视图。
		_ = a.store.SetTurnStop(context.WithoutCancel(ctx), sessionID, &st)
	}
	a.observeTurnEnd(sessionID, reason, errMsg)
	return st
}

func syntheticMidTurnMessage(text string) llm.Message {
	return llm.Message{
		Role:      llm.RoleUser,
		Content:   []llm.Content{{Type: "text", Text: text}},
		Timestamp: time.Now().UnixMilli(),
		Synthetic: true,
		MidTurn:   true,
	}
}

func (a *Agent) appendToolResults(ctx context.Context, sessionID string, results []llm.Content) error {
	toolMsg := llm.Message{
		Role:      llm.RoleUser,
		Content:   results,
		Timestamp: time.Now().UnixMilli(),
	}
	_, err := a.store.AppendReturningSeq(context.WithoutCancel(ctx), sessionID, toolMsg)
	return err
}

func draftContentSnapshot(thinking, text string) []llm.Content {
	var blocks []llm.Content
	if thinking != "" {
		blocks = append(blocks, llm.Content{Type: "thinking", Thinking: thinking})
	}
	if text != "" {
		blocks = append(blocks, llm.Content{Type: "text", Text: text})
	}
	return blocks
}

// hasDeliverableContent 判断助手回复是否包含对用户或后续步骤可见的实际内容（排除纯 thinking，供空回复自愈判定）。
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

func computeSpendCost(u llm.Usage, pricing *llm.ModelPricing) (float64, bool) {
	return compaction.ComputeSpendCost(u, pricing)
}

func (a *Agent) recordStepSpend(
	ctx context.Context,
	sessionID, fallbackProvider, fallbackModel string,
	pricing *llm.ModelPricing,
	reply llm.Message,
	thinkingMS int64,
	toolsCount, toolErrors int,
	toolMS int64,
	stepCtx *compaction.SpendStepContext,
) {
	if a.store == nil || reply.Usage == nil {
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
	effPricing := pricing
	if effPricing == nil {
		if provider == "chatgpt" {
			effPricing = llm.ZeroPricing()
		} else if entry, ok := catalog.CatalogModelFor("", modelID); ok {
			effPricing = catalog.CatalogPricing(entry.Model)
		}
	}
	cost, priced := computeSpendCost(u, effPricing)
	ts := reply.FinishedAt
	if ts == 0 {
		ts = reply.Timestamp
	}
	if ts == 0 {
		ts = time.Now().UnixMilli()
	}
	rec := session.SpendRecord{
		SessionID:  sessionID,
		Timestamp:  ts,
		Provider:   provider,
		Model:      modelID,
		Input:      u.Input,
		Output:     u.Output,
		CacheRead:  u.CacheRead,
		CacheWrite: u.CacheWrite,
		Cost:       cost,
		Priced:     priced,
	}
	if reply.StartedAt > 0 && reply.FinishedAt >= reply.StartedAt {
		dur := reply.FinishedAt - reply.StartedAt
		rec.DurationMS = &dur
	}
	if reply.StartedAt > 0 && reply.FirstWordAt >= reply.StartedAt {
		ttft := reply.FirstWordAt - reply.StartedAt
		rec.FirstTokenMS = &ttft
		if reply.FinishedAt >= reply.FirstWordAt {
			streamMS := reply.FinishedAt - reply.FirstWordAt
			if streamMS >= session.MinStreamMS {
				rec.StreamMS = &streamMS
			}
		}
	}
	if thinkingMS > 0 {
		tms := thinkingMS
		rec.ThinkingMS = &tms
	}
	if toolsCount > 0 {
		tc, te, tm := toolsCount, toolErrors, toolMS
		rec.Tools = &tc
		rec.ToolErrors = &te
		rec.ToolMS = &tm
	}
	a.spendTracker().PopulateSpendRecord(&rec, stepCtx, reply, effPricing)
	// 账本落盘为辅助计量，不覆盖主对话返回错误。
	_, _ = a.store.RecordSpend(context.WithoutCancel(ctx), rec)
}

func (a *Agent) streamStep(
	ctx context.Context,
	model Model,
	sessionID string,
	head session.DraftHead,
	startedAt int64,
	history []llm.Message,
	opts llm.StreamOptions,
	cb TurnCallbacks,
) (llm.Message, int64, int, error) {
	var (
		mu                sync.Mutex
		partialText       strings.Builder
		partialThink      strings.Builder
		firstWordAt       int64
		thinkingStartedAt time.Time
		thinkingMS        int64
		discardedOut      int
	)
	updateDraft := func() {
		mu.Lock()
		blocks := draftContentSnapshot(partialThink.String(), partialText.String())
		mu.Unlock()
		if len(blocks) == 0 {
			return
		}
		// 草稿为崩溃恢复辅助，单次写入失败由下一次增量重试覆盖。
		_ = a.store.UpdateDraft(context.WithoutCancel(ctx), sessionID, head, blocks)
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
		updateDraft()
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
		updateDraft()
	}
	onReset := func() {
		mu.Lock()
		discardedOut += compaction.EstimateTextTokens(partialText.String()) + compaction.EstimateTextTokens(partialThink.String())
		partialText.Reset()
		partialThink.Reset()
		firstWordAt = 0
		thinkingStartedAt = time.Time{}
		thinkingMS = 0
		mu.Unlock()
		_ = a.store.DropDraft(context.WithoutCancel(ctx), sessionID)
		if cb.OnReset != nil {
			cb.OnReset()
		}
	}

	var reply llm.Message
	var modelErr error
	if rich, ok := model.(RichModel); ok {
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

func ensureTurnID(id string) string {
	if strings.TrimSpace(id) != "" {
		return id
	}
	return newTurnID()
}

func batchDeliveryMeta(batch delivery.Batch) *session.RecordDeliveryMeta {
	sum, ok := batch.DeliverySummary()
	if !ok {
		return nil
	}
	return &session.RecordDeliveryMeta{
		Kind: sum.Kind, SourceSession: sum.SourceSession,
		Status: sum.Status, Summary: sum.Summary, Details: sum.Details,
	}
}
