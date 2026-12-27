// step_observe.go 负责默认循环的脱敏遥测事件上报、无明文语义段缓存归因采集、步骤边界插话/协作保信消费、步数预算与 step.end 钩子结算。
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
	sessionID      string
	turnID         string
	turnNo         int
	isTopLevel     bool
	startedAt      int64
	lastSystemHash string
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
		if delivery.IsBackgroundDeliveryRecord(session.Record{Origin: req.Origin, Delivery: req.Delivery}) {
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
		cost, _ := compaction.ComputeSpendCost(*reply.Usage, req.Pricing)
		usageSnap = &telemetry.UsageSnapshot{
			Input:      max(0, reply.Usage.Input),
			Output:     max(0, reply.Usage.Output),
			CacheRead:  max(0, reply.Usage.CacheRead),
			CacheWrite: max(0, reply.Usage.CacheWrite),
			CostUSD:    cost,
		}
	}
	reqID := fmt.Sprintf("%s-s%d", turn.turnID, step+1)
	attr := h.inspectStepCacheAttribution(turn.sessionID, provider, modelID, prepared, reply.Usage)
	if strings.TrimSpace(prepared.System) != "" && attr.SystemHash != turn.lastSystemHash {
		turn.lastSystemHash = attr.SystemHash
		emitSystemFingerprintEvent(obs, turn, recordSeq, startedAt, reqID, attr)
	}
	toolNames := make([]string, 0, len(prepared.Tools))
	for _, td := range prepared.Tools {
		if name := strings.TrimSpace(td.Name); name != "" {
			toolNames = append(toolNames, name)
		}
	}
	summary := fmt.Sprintf("request step %d (%d msgs, %d tools) -> %s",
		step+1, len(prepared.Messages), len(prepared.Tools), string(reply.StopReason))
	emitRequestEventWithAttribution(obs, telemetry.RequestEventInput{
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
	}, attr)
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

func (h *DefaultHarness) inspectStepCacheAttribution(
	sessionID, provider, modelID string,
	prepared preparedStepContext,
	usage *llm.Usage,
) session.TraceCacheAttribution {
	var ctxRec session.ContextRecord
	if store := h.kernel.Store(); store != nil && sessionID != "" {
		ctxRec, _ = store.Context(context.Background(), sessionID)
	}
	stepCtx := &compaction.SpendStepContext{
		System:           prepared.System,
		Sections:         sectionInputsFromPrepared(prepared),
		Tools:            prepared.Tools,
		Messages:         prepared.Messages,
		CompactionsCount: len(ctxRec.Compactions),
		ViewsAt:          ctxRec.ViewsAt,
		WithheldCount:    len(ctxRec.Withheld),
		RevocationGen:    ctxRec.State.RevocationGen,
	}
	return h.kernel.SpendTracker().InspectStep(sessionID, provider, modelID, stepCtx, usage)
}

func emitSystemFingerprintEvent(
	obs telemetry.Observer,
	turn *turnTraceState,
	recordSeq *int,
	startedAt int64,
	reqID string,
	attr session.TraceCacheAttribution,
) {
	// 系统前缀遥测只记录无明文语义段指纹与归因，绝不将原始提示词、记忆或隐私正文写入 trace_events。
	sysAttr := session.TraceCacheAttribution{
		Cause:                 attr.Cause,
		CacheMetricsAvailable: attr.CacheMetricsAvailable,
		SystemHash:            attr.SystemHash,
		ToolsHash:             attr.ToolsHash,
		FirstDivergedID:       attr.FirstDivergedID,
		FirstDivergedLayer:    attr.FirstDivergedLayer,
		FirstDivergedCategory: attr.FirstDivergedCategory,
		Segments:              attr.Segments,
	}
	summary := fmt.Sprintf("system prompt (%d segments, hash=%s)", len(attr.Segments), attr.SystemHash)
	if attr.FirstDivergedID != "" {
		summary += " [diverged=" + attr.FirstDivergedID + "]"
	}
	obs.Record(telemetry.Event{
		SessionID: turn.sessionID,
		EngineID:  DefaultHarnessID,
		At:        startedAt,
		Turn:      turn.turnNo,
		RecordSeq: cloneObserveIntPtr(recordSeq),
		Source:    telemetry.SourceSystem,
		Status:    telemetry.StatusDone,
		Summary:   telemetry.SanitizeText(summary, 240),
		Input:     session.MarshalTraceCacheAttribution(sysAttr),
		RequestID: strings.TrimSpace(reqID),
	})
}

func emitRequestEventWithAttribution(obs telemetry.Observer, in telemetry.RequestEventInput, attr session.TraceCacheAttribution) {
	summary := strings.TrimSpace(in.Summary)
	if attr.Cause != "" {
		tag := " [cache:" + string(attr.Cause)
		if attr.FirstDivergedID != "" {
			tag += ":" + attr.FirstDivergedID
		}
		summary += tag + "]"
	}
	status := in.Status
	if status == "" {
		status = telemetry.StatusDone
	}
	toolNames := sanitizeObserveToolNames(in.ToolNames)
	toolCount := max(0, in.ToolCount)
	if toolCount == 0 && len(toolNames) > 0 {
		toolCount = len(toolNames)
	}
	obs.Record(telemetry.Event{
		SessionID:  strings.TrimSpace(in.SessionID),
		EngineID:   strings.TrimSpace(in.EngineID),
		At:         in.FinishedAt,
		Turn:       max(0, in.Turn),
		RecordSeq:  cloneObserveIntPtr(in.RecordSeq),
		Source:     telemetry.SourceRequest,
		Status:     status,
		Summary:    telemetry.SanitizeText(summary, 240),
		Detail:     telemetry.SanitizeText(in.Detail, telemetry.MaxSnippetRunes),
		Input:      session.MarshalTraceCacheAttribution(attr),
		RequestID:  strings.TrimSpace(in.RequestID),
		Provider:   strings.TrimSpace(in.Provider),
		Model:      strings.TrimSpace(in.Model),
		StartedAt:  max(int64(0), in.StartedAt),
		FinishedAt: in.FinishedAt,
		DurationMs: max(int64(0), in.DurationMs),
		Usage:      in.Usage,
		Request: &telemetry.RequestMeta{
			MessageCount: max(0, in.MessageCount),
			ToolCount:    toolCount,
			ToolNames:    toolNames,
			StopReason:   strings.TrimSpace(in.StopReason),
		},
	})
}

func cloneObserveIntPtr(p *int) *int {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func sanitizeObserveToolNames(names []string) []string {
	if len(names) == 0 {
		return nil
	}
	limit := min(len(names), 512)
	out := make([]string, 0, limit)
	for _, raw := range names[:limit] {
		name := strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(raw, "\r", " "), "\n", " "))
		if name == "" {
			continue
		}
		out = append(out, telemetry.ClipText(name, 128))
	}
	if len(out) == 0 {
		return nil
	}
	return out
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

func (h *DefaultHarness) resolveSessionInboundPolicy(ctx context.Context, sessionID string) delivery.InboundPolicy {
	store := h.kernel.Store()
	if store == nil || strings.TrimSpace(sessionID) == "" {
		return delivery.InboundPolicyModeParity
	}
	sum, err := store.Get(ctx, sessionID)
	if err != nil {
		return delivery.InboundPolicyModeParity
	}
	return delivery.NormalizeInboundPolicy(sum.PeerInbound)
}

func (h *DefaultHarness) drainHeldCollabIntoSession(ctx context.Context, sessionID string, perm agent.PermissionMode, cb agent.TurnCallbacks) {
	hub, store := h.kernel.CollabHub(), h.kernel.Store()
	if hub == nil || store == nil || sessionID == "" {
		return
	}
	policy := h.resolveSessionInboundPolicy(ctx, sessionID)
	batch, ok := hub.Claim(sessionID, delivery.ClaimTurnStart, policy, string(perm))
	if !ok || batch.Empty() {
		return
	}
	rec, seq, err := delivery.InjectBatch(ctx, store, hub, batch, false)
	if err != nil {
		return
	}
	if cb.OnDelivery != nil && (rec.Delivery != nil || rec.Peer != nil) {
		cb.OnDelivery(rec, seq)
	}
}

func (h *DefaultHarness) consumeCollabBoundary(ctx context.Context, sessionID string, perm agent.PermissionMode, ending bool, cb agent.TurnCallbacks) bool {
	store := h.kernel.Store()
	if ctx.Err() != nil || store == nil || sessionID == "" {
		return false
	}
	hub := h.kernel.CollabHub()
	if hub == nil {
		return false
	}
	mode := delivery.ClaimStep
	if ending {
		mode = delivery.ClaimTurnEnd
	}
	policy := h.resolveSessionInboundPolicy(ctx, sessionID)
	batch, ok := hub.Claim(sessionID, mode, policy, string(perm))
	if !ok || batch.Empty() {
		return false
	}
	rec, seq, err := delivery.InjectBatch(ctx, store, hub, batch, true)
	if err != nil {
		return false
	}
	if cb.OnDelivery != nil && (rec.Delivery != nil || rec.Peer != nil) {
		cb.OnDelivery(rec, seq)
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
	rec := session.Record{Message: msg, Delivery: meta}
	seq, err := store.AppendRecord(context.WithoutCancel(ctx), sessionID, rec)
	if err != nil {
		bus.RestoreBackgroundNotices(sessionID, notices)
		return false
	}
	rec.Seq = seq
	if meta != nil && cb.OnDelivery != nil {
		cb.OnDelivery(rec, seq)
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
		ClientID:     item.ID,
		Origin:       item.Origin,
		FromPlugin:   item.FromPlugin,
		OutcomeReply: item.OutcomeReply,
		Message:      msg,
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
				logPersistErr("remove steered queue item", req.SessionID, rErr)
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
	perm agent.PermissionMode,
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
	if h.consumeCollabBoundary(ctx, req.SessionID, perm, ending, cb) {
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
