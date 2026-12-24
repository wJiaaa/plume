// step_observe.go 负责默认循环的脱敏遥测事件上报、步骤边界插话/协作保信消费、步数预算与 step.end 钩子结算。
package harness

import (
	"context"
	"fmt"
	"strings"
	"time"

	"plume/internal/core/agent"
	"plume/internal/core/agent/compaction"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/agent/guard"
	"plume/internal/core/agent/runtime/telemetry"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/infra/redact"
)

type turnTraceState struct {
	sessionID  string
	turnID     string
	turnNo     int
	isTopLevel bool
	startedAt  int64
	lastSystem string
}

func (h *DefaultHarness) beginTurnObservation(ctx context.Context, req *agent.TurnRequest, userSeq int) turnTraceState {
	k := h.kernel
	req.TurnID = agent.EnsureTurnID(req.TurnID)
	st := turnTraceState{
		sessionID:  req.SessionID,
		turnID:     req.TurnID,
		turnNo:     1,
		isTopLevel: k.IsTopLevelSession(ctx, *req),
		startedAt:  time.Now().UnixMilli(),
	}
	obs := k.Observer()
	if obs == nil || !obs.Enabled() || strings.TrimSpace(req.SessionID) == "" {
		return st
	}
	if store := k.Store(); store != nil {
		if msgs, err := store.Messages(ctx, req.SessionID); err == nil {
			n := 0
			for _, m := range msgs {
				if m.Role == llm.RoleUser && !m.IsToolResultOnly() && !m.Synthetic {
					n++
				}
			}
			if n > 0 {
				st.turnNo = n
			}
		}
	}
	var recSeq *int
	if userSeq >= 0 {
		v := userSeq
		recSeq = &v
	}
	summary := "turn start"
	if req.Continue {
		summary = "turn continue"
	}
	obs.Record(telemetry.Event{
		SessionID: req.SessionID,
		EngineID:  DefaultHarnessID,
		At:        st.startedAt,
		Source:    telemetry.SourceLifecycle,
		Status:    telemetry.StatusRunning,
		Turn:      st.turnNo,
		RecordSeq: recSeq,
		Summary:   summary,
		Detail:    redact.Text("turnId=" + req.TurnID),
		StartedAt: st.startedAt,
	})
	if !req.Continue && strings.TrimSpace(req.Text) != "" {
		src, sum := telemetry.SourceUser, "user message"
		if isBackgroundDeliveryPayload(req.Text) {
			src, sum = telemetry.SourceNotice, "background delivery"
		}
		obs.Record(telemetry.Event{
			SessionID: req.SessionID,
			EngineID:  DefaultHarnessID,
			At:        st.startedAt,
			Source:    src,
			Status:    telemetry.StatusDone,
			Turn:      st.turnNo,
			RecordSeq: recSeq,
			Summary:   sum,
			Input:     telemetry.SanitizeText(req.Text, telemetry.MaxSnippetRunes),
		})
	}
	return st
}

func (h *DefaultHarness) wrapStepCallbacks(turn turnTraceState, step int, cb agent.TurnCallbacks) agent.TurnCallbacks {
	obs := h.kernel.Observer()
	if obs == nil || !obs.Enabled() || strings.TrimSpace(turn.sessionID) == "" {
		return cb
	}
	wrapped := cb
	origOnRetry := cb.OnRetry
	wrapped.OnRetry = func(n llm.RetryNotice) {
		h.observeRetry(turn, step, n)
		if origOnRetry != nil {
			origOnRetry(n)
		}
	}
	return wrapped
}

func (h *DefaultHarness) observeRetry(turn turnTraceState, step int, n llm.RetryNotice) {
	obs := h.kernel.Observer()
	if obs == nil || !obs.Enabled() {
		return
	}
	reqID := fmt.Sprintf("%s-s%d", turn.turnID, step+1)
	telemetry.RecordRetry(obs, telemetry.RetryInput{
		EngineID:    DefaultHarnessID,
		SessionID:   turn.sessionID,
		Turn:        turn.turnNo,
		At:          time.Now().UnixMilli(),
		RequestID:   reqID,
		Track:       string(n.Track),
		Attempt:     n.Attempt,
		MaxAttempts: n.MaxAttempts,
		Infinite:    n.Infinite,
		DelayMs:     n.Delay.Milliseconds(),
		Reason:      n.Reason,
		Detail:      n.Detail,
	})
}

func (h *DefaultHarness) observeCompaction(turnNo int, ev compaction.ProgressEvent) {
	obs := h.kernel.Observer()
	if obs == nil || !obs.Enabled() {
		return
	}
	telemetry.RecordCompaction(obs, telemetry.CompactionInput{
		EngineID:   DefaultHarnessID,
		SessionID:  ev.SessionID,
		Turn:       turnNo,
		At:         time.Now().UnixMilli(),
		Stage:      string(ev.Stage),
		Via:        ev.Via,
		Reason:     ev.Reason,
		ErrText:    ev.Error,
		Manual:     ev.Manual,
		BeforeMsgs: ev.BeforeMsgs,
		AfterMsgs:  ev.AfterMsgs,
	})
}

func (h *DefaultHarness) observeModelStep(
	turn *turnTraceState,
	step int,
	startedAt int64,
	req agent.TurnRequest,
	prepared preparedStepContext,
	reply llm.Message,
	modelErr, ctxErr error,
	recordSeq *int,
) {
	obs := h.kernel.Observer()
	if obs == nil || !obs.Enabled() || turn == nil || strings.TrimSpace(turn.sessionID) == "" {
		return
	}
	finishedAt := reply.FinishedAt
	if finishedAt <= 0 {
		finishedAt = time.Now().UnixMilli()
	}
	status, detail := telemetry.StatusDone, ""
	if ctxErr != nil && modelErr == nil {
		status, detail = telemetry.StatusInterrupted, redact.Text(ctxErr.Error())
	} else if modelErr != nil {
		status, detail = telemetry.StatusError, redact.Text(modelErr.Error())
	}
	provider, modelID := strings.TrimSpace(reply.Provider), strings.TrimSpace(reply.Model)
	if provider == "" {
		provider = strings.TrimSpace(req.ProviderID)
	}
	if modelID == "" {
		modelID = strings.TrimSpace(req.ModelID)
	}
	var usageSnap *telemetry.UsageSnapshot
	if reply.Usage != nil {
		cost, _ := agent.ComputeSpendCost(*reply.Usage, req.Pricing)
		usageSnap = &telemetry.UsageSnapshot{
			Input:      max(0, reply.Usage.Input),
			Output:     max(0, reply.Usage.Output),
			CacheRead:  max(0, reply.Usage.CacheRead),
			CacheWrite: max(0, reply.Usage.CacheWrite),
			CostUSD:    cost,
		}
	}
	reqID := fmt.Sprintf("%s-s%d", turn.turnID, step+1)
	if strings.TrimSpace(prepared.System) != "" && prepared.System != turn.lastSystem {
		turn.lastSystem = prepared.System
		telemetry.RecordSystem(obs, telemetry.SystemInput{
			EngineID:     DefaultHarnessID,
			SessionID:    turn.sessionID,
			Turn:         turn.turnNo,
			RecordSeq:    recordSeq,
			At:           startedAt,
			RequestID:    reqID,
			SystemPrompt: prepared.System,
			SectionCount: len(prepared.Sections),
		})
	}
	toolNames := make([]string, 0, len(prepared.Tools))
	for _, td := range prepared.Tools {
		if name := strings.TrimSpace(td.Name); name != "" {
			toolNames = append(toolNames, name)
		}
	}
	summary := fmt.Sprintf("request step %d (%d msgs, %d tools) -> %s",
		step+1, len(prepared.Messages), len(prepared.Tools), string(reply.StopReason))
	telemetry.RecordRequestMeta(obs, telemetry.RequestEventInput{
		EngineID:     DefaultHarnessID,
		SessionID:    turn.sessionID,
		Turn:         turn.turnNo,
		RecordSeq:    recordSeq,
		RequestID:    reqID,
		Provider:     provider,
		Model:        modelID,
		StartedAt:    startedAt,
		FinishedAt:   finishedAt,
		DurationMs:   max(int64(0), finishedAt-startedAt),
		Status:       status,
		Summary:      summary,
		Detail:       detail,
		Usage:        usageSnap,
		MessageCount: len(prepared.Messages),
		ToolCount:    len(prepared.Tools),
		ToolNames:    toolNames,
		StopReason:   string(reply.StopReason),
	})
	if thinking := replyThinkingText(reply); thinking != "" {
		telemetry.RecordThinking(obs, telemetry.ThinkingInput{
			EngineID:   DefaultHarnessID,
			SessionID:  turn.sessionID,
			Turn:       turn.turnNo,
			RecordSeq:  recordSeq,
			StartedAt:  startedAt,
			FinishedAt: finishedAt,
			RequestID:  reqID,
			Provider:   provider,
			Model:      modelID,
			Thinking:   thinking,
		})
	}
	telemetry.RecordAssistant(obs, telemetry.AssistantInput{
		EngineID:   DefaultHarnessID,
		SessionID:  turn.sessionID,
		Turn:       turn.turnNo,
		RecordSeq:  recordSeq,
		StartedAt:  startedAt,
		FinishedAt: finishedAt,
		RequestID:  reqID,
		Provider:   provider,
		Model:      modelID,
		StopReason: string(reply.StopReason),
		Text:       reply.Text(),
		Status:     status,
		ErrDetail:  detail,
	})
}

func replyThinkingText(reply llm.Message) string {
	var parts []string
	for _, c := range reply.Content {
		if c.Type == "thinking" && strings.TrimSpace(c.Thinking) != "" {
			parts = append(parts, c.Thinking)
		}
	}
	return strings.Join(parts, "\n")
}

func isBackgroundDeliveryPayload(text string) bool {
	return strings.Contains(text, "<background_job ") ||
		strings.Contains(text, "<background_monitor ") ||
		strings.Contains(text, "<scheduled_wakeup ")
}

func (h *DefaultHarness) drainHeldCollabIntoSession(ctx context.Context, sessionID string, cb agent.TurnCallbacks) {
	hub, store := h.kernel.CollabHub(), h.kernel.Store()
	if hub == nil || store == nil || sessionID == "" {
		return
	}
	batch := hub.DrainHeld(sessionID)
	if batch.Empty() {
		return
	}
	msg := llm.Message{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: batch.Text}}, Synthetic: true, Timestamp: time.Now().UnixMilli()}
	meta := batchDeliveryMeta(batch)
	seq, err := store.AppendRecord(context.WithoutCancel(ctx), sessionID, session.Record{Message: msg, Delivery: meta})
	if err != nil {
		hub.RestoreHeld(sessionID, batch)
		return
	}
	if meta != nil && cb.OnDelivery != nil {
		cb.OnDelivery(batch.Text, meta, seq)
	}
}

func (h *DefaultHarness) consumeCollabBoundary(ctx context.Context, sessionID string, ending bool, cb agent.TurnCallbacks) bool {
	store := h.kernel.Store()
	if ctx.Err() != nil || store == nil || sessionID == "" {
		return false
	}
	hub := h.kernel.CollabHub()
	if hub == nil {
		return false
	}
	batch, ok := hub.ConsumeBoundary(sessionID, ending, nil, true)
	if !ok || batch.Empty() {
		return false
	}
	if ctx.Err() != nil {
		hub.RestoreHeld(sessionID, batch)
		return false
	}
	msg := llm.Message{
		Role:      llm.RoleUser,
		Content:   []llm.Content{{Type: "text", Text: batch.Text}},
		Synthetic: true,
		MidTurn:   true,
		Timestamp: time.Now().UnixMilli(),
	}
	meta := batchDeliveryMeta(batch)
	seq, err := store.AppendRecord(context.WithoutCancel(ctx), sessionID, session.Record{Message: msg, Delivery: meta})
	if err != nil {
		hub.RestoreHeld(sessionID, batch)
		return false
	}
	if meta != nil && cb.OnDelivery != nil {
		cb.OnDelivery(batch.Text, meta, seq)
	}
	return true
}

func (h *DefaultHarness) consumeBackgroundNoticeBoundary(ctx context.Context, sessionID string, cb agent.TurnCallbacks) bool {
	store := h.kernel.Store()
	if ctx.Err() != nil || store == nil || sessionID == "" {
		return false
	}
	bus := h.kernel.DeliveryBus()
	if bus == nil {
		return false
	}
	notices := bus.DrainBackgroundNotices(sessionID)
	if len(notices) == 0 {
		return false
	}
	if ctx.Err() != nil {
		bus.RestoreBackgroundNotices(sessionID, notices)
		return false
	}
	body, meta := delivery.FormatSystemNoticesBatch(notices)
	if strings.TrimSpace(body) == "" {
		return false
	}
	msg := llm.Message{
		Role:      llm.RoleUser,
		Content:   []llm.Content{{Type: "text", Text: body}},
		Synthetic: true,
		MidTurn:   true,
		Timestamp: time.Now().UnixMilli(),
	}
	seq, err := store.AppendRecord(context.WithoutCancel(ctx), sessionID, session.Record{Message: msg, Delivery: meta})
	if err != nil {
		bus.RestoreBackgroundNotices(sessionID, notices)
		return false
	}
	if meta != nil && cb.OnDelivery != nil {
		cb.OnDelivery(body, meta, seq)
	}
	return true
}

func (h *DefaultHarness) consumeSteeredBoundary(ctx context.Context, req agent.TurnRequest, cb agent.TurnCallbacks) bool {
	if ctx.Err() != nil {
		return false
	}
	store := h.kernel.Store()
	consumer := req.ConsumeSteered
	if consumer == nil && req.SessionID != "" {
		bus := h.kernel.DeliveryBus()
		consumer = func() (session.QueueItem, func(), bool) {
			return bus.PeekSteered(req.SessionID)
		}
	}
	if consumer == nil {
		return false
	}
	item, confirmRemoved, ok := consumer()
	if !ok {
		return false
	}
	var content []llm.Content
	content = append(content, item.Attachments...)
	if item.Text != "" || len(content) == 0 {
		content = append(content, llm.Content{Type: "text", Text: item.Text})
	}
	msg := llm.Message{
		Role:        llm.RoleUser,
		Content:     content,
		DisplayText: item.DisplayText,
		Attachments: append([]llm.FileAttachment(nil), item.FileRefs...),
		Timestamp:   time.Now().UnixMilli(),
		Steered:     true,
	}
	seq, err := store.AppendRecord(context.WithoutCancel(ctx), req.SessionID, session.Record{
		ClientID:   item.ID,
		Origin:     item.Origin,
		FromPlugin: item.FromPlugin,
		Message:    msg,
	})
	if err != nil {
		return false
	}
	// 落库成功后立即清理 SQLite queue 表：优先经宿主串行 FIFO 通道，杜绝与异步 Enqueue/PushSteered 乱序复活。
	if item.ID != "" && req.SessionID != "" {
		if req.RemoveQueueItem != nil {
			req.RemoveQueueItem(item.ID)
		} else if store != nil {
			if rErr := store.RemoveQueueItem(context.WithoutCancel(ctx), req.SessionID, item.ID); rErr != nil {
				// 兜底直删失败不阻断对话推进。
				_ = rErr
			}
		}
	}
	if cb.OnSteered != nil {
		cb.OnSteered(item, seq)
	}
	if confirmRemoved != nil {
		confirmRemoved()
	}
	return true
}

func (h *DefaultHarness) consumeStepBoundary(
	ctx context.Context,
	req agent.TurnRequest,
	cb agent.TurnCallbacks,
	ending bool,
	repWatch *guard.RepetitionWatch,
	recovery *guard.RecoveryTracker,
	wfTrack *workflow.TurnTracker,
	pendingSteering *delivery.SteeringMode,
	nextSyntheticNote *string,
) bool {
	if h.consumeSteeredBoundary(ctx, req, cb) {
		if recovery != nil {
			recovery.ResetNormalProgress()
		}
		if repWatch != nil {
			repWatch.ResetForNewUserTurn()
		}
		if wfTrack != nil {
			wfTrack.ResetForSteer()
		}
		*pendingSteering = delivery.SteeringInline
		*nextSyntheticNote = ""
		return true
	}
	if h.consumeCollabBoundary(ctx, req.SessionID, ending, cb) {
		if recovery != nil {
			recovery.ResetNormalProgress()
		}
		*nextSyntheticNote = ""
		return true
	}
	if h.consumeBackgroundNoticeBoundary(ctx, req.SessionID, cb) {
		if recovery != nil {
			recovery.ResetNormalProgress()
		}
		*nextSyntheticNote = ""
		return true
	}
	return false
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
