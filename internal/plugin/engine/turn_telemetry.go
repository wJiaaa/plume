// turn_telemetry.go 封装外部执行引擎在回合起止、步进汇总、缓存归因标注、工具执行、重试与压缩节点的统一脱敏遥测发射逻辑。
package engine

import (
	"cmp"
	"fmt"
	"strings"
	"time"

	"plume/internal/core/agent"
	"plume/internal/core/agent/compaction"
	"plume/internal/core/agent/runtime/telemetry"
	"plume/internal/core/llm"
	"plume/internal/core/session"
)

func (e *PluginTurnEngine) resolveTelemetry(k *agent.Kernel) telemetry.Observer {
	if e.cfg.Deps.Telemetry != nil {
		return e.cfg.Deps.Telemetry
	}
	if k != nil && k.Observer() != nil {
		return k.Observer()
	}
	return nil
}

func (e *PluginTurnEngine) emitTurnStartTelemetry(obs telemetry.Observer, engineID string, req agent.TurnRequest, priorMsgs []llm.Message, userSeq int) int {
	if obs == nil || !obs.Enabled() || strings.TrimSpace(req.SessionID) == "" {
		return 1
	}
	turnNo := 0
	for _, m := range priorMsgs {
		if m.Role == llm.RoleUser && !m.IsToolResultOnly() && !m.Synthetic {
			turnNo++
		}
	}
	if !req.Continue {
		turnNo++
	}
	if turnNo <= 0 {
		turnNo = 1
	}
	nowMs := time.Now().UnixMilli()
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
		EngineID:  engineID,
		At:        nowMs,
		Turn:      turnNo,
		RecordSeq: recSeq,
		Source:    telemetry.SourceLifecycle,
		Status:    telemetry.StatusRunning,
		Summary:   summary,
		Detail:    telemetry.SanitizeText("turnId="+req.TurnID, telemetry.MaxSnippetRunes),
		StartedAt: nowMs,
	})
	if !req.Continue && strings.TrimSpace(req.Text) != "" {
		obs.Record(telemetry.Event{
			SessionID: req.SessionID,
			EngineID:  engineID,
			At:        nowMs,
			Turn:      turnNo,
			RecordSeq: recSeq,
			Source:    telemetry.SourceUser,
			Status:    telemetry.StatusDone,
			Summary:   "user message",
			Input:     telemetry.SanitizeText(req.Text, telemetry.MaxSnippetRunes),
		})
	}
	return turnNo
}

func (acc *TurnAcc) telemetryObserver() telemetry.Observer {
	if acc == nil {
		return nil
	}
	if acc.telemetry != nil {
		return acc.telemetry
	}
	if acc.deps.Telemetry != nil {
		return acc.deps.Telemetry
	}
	if acc.kernel != nil {
		return acc.kernel.Observer()
	}
	return nil
}

func (acc *TurnAcc) toolStartTelemetryPostFn(toolName, callID, rawInput string, startedMs int64) func() {
	obs := acc.telemetryObserver()
	if obs == nil || !obs.Enabled() || strings.TrimSpace(acc.sessionID) == "" {
		return nil
	}
	in := telemetry.ToolCallInput{
		EngineID:  acc.engineID,
		SessionID: acc.sessionID,
		Turn:      acc.turnNo,
		ToolName:  toolName,
		CallID:    callID,
		RawInput:  rawInput,
		StartedAt: startedMs,
	}
	return func() { telemetry.RecordToolCall(obs, in) }
}

func (acc *TurnAcc) toolDoneTelemetryPostFn(toolName, callID, resStatus string, isErr bool, summary, rawInput, output string, startedMs, durMs int64) func() {
	obs := acc.telemetryObserver()
	if obs == nil || !obs.Enabled() || strings.TrimSpace(acc.sessionID) == "" {
		return nil
	}
	in := telemetry.ToolResultInput{
		EngineID:   acc.engineID,
		SessionID:  acc.sessionID,
		Turn:       acc.turnNo,
		ToolName:   toolName,
		CallID:     callID,
		ResStatus:  resStatus,
		IsError:    isErr,
		Summary:    summary,
		RawInput:   rawInput,
		Output:     output,
		StartedAt:  startedMs,
		DurationMs: durMs,
	}
	return func() { telemetry.RecordToolResult(obs, in) }
}

func (acc *TurnAcc) retryTelemetryPostFn(stepIdx int, n llm.RetryNotice) func() {
	obs := acc.telemetryObserver()
	if obs == nil || !obs.Enabled() || strings.TrimSpace(acc.sessionID) == "" {
		return nil
	}
	in := telemetry.RetryInput{
		EngineID:    acc.engineID,
		SessionID:   acc.sessionID,
		Turn:        acc.turnNo,
		At:          time.Now().UnixMilli(),
		RequestID:   fmt.Sprintf("%s-s%d", acc.turnID, stepIdx+1),
		Track:       string(n.Track),
		Attempt:     n.Attempt,
		MaxAttempts: n.MaxAttempts,
		Infinite:    n.Infinite,
		DelayMs:     n.Delay.Milliseconds(),
		Reason:      n.Reason,
		Detail:      n.Detail,
	}
	return func() { telemetry.RecordRetry(obs, in) }
}

func (acc *TurnAcc) compactionTelemetryPostFn(atMs int64, stage, errText string) func() {
	obs := acc.telemetryObserver()
	if obs == nil || !obs.Enabled() || strings.TrimSpace(acc.sessionID) == "" {
		return nil
	}
	in := telemetry.CompactionInput{
		EngineID:  acc.engineID,
		SessionID: acc.sessionID,
		Turn:      acc.turnNo,
		At:        atMs,
		Stage:     stage,
		Via:       "engine",
		ErrText:   errText,
	}
	return func() { telemetry.RecordCompaction(obs, in) }
}

func (acc *TurnAcc) stepTelemetryPostFn(
	snap *engineStepSnap,
	stopReason string,
	status telemetry.Status,
	errDetail string,
	usage *telemetry.UsageSnapshot,
	recordSeq int,
) func() {
	obs := acc.telemetryObserver()
	if obs == nil || !obs.Enabled() || snap == nil || strings.TrimSpace(acc.sessionID) == "" {
		return nil
	}
	var recSeqPtr *int
	if recordSeq >= 0 {
		v := recordSeq
		recSeqPtr = &v
	}
	toolNames := make([]string, 0, len(snap.toolOrder))
	for _, id := range snap.toolOrder {
		if tc := snap.tools[id]; tc != nil && strings.TrimSpace(tc.name) != "" {
			toolNames = append(toolNames, tc.name)
		}
	}
	reqID := fmt.Sprintf("%s-s%d", acc.turnID, snap.stepIdx+1)
	startedAt, finishedAt := snap.startedAt, cmp.Or(snap.finishedAt, time.Now().UnixMilli())
	thinking, text := snap.thinking, snap.text
	provider, modelID := acc.agentID, acc.model.ModelID
	engineID, sid, turnNo := acc.engineID, acc.sessionID, acc.turnNo
	summary := fmt.Sprintf("engine step %d (%d tools)", snap.stepIdx+1, len(toolNames))
	if stopReason != "" {
		summary += " -> " + stopReason
	}
	attr := buildExternalEngineCacheAttribution(turnNo, usage)
	return func() {
		emitEngineRequestTelemetry(obs, telemetry.RequestEventInput{
			EngineID:   engineID,
			SessionID:  sid,
			Turn:       turnNo,
			RecordSeq:  recSeqPtr,
			RequestID:  reqID,
			Provider:   provider,
			Model:      modelID,
			StartedAt:  startedAt,
			FinishedAt: finishedAt,
			DurationMs: max(int64(0), finishedAt-startedAt),
			Status:     status,
			Summary:    summary,
			Detail:     errDetail,
			Usage:      usage,
			ToolCount:  len(toolNames),
			ToolNames:  toolNames,
			StopReason: stopReason,
		}, attr)
		if strings.TrimSpace(thinking) != "" {
			telemetry.RecordThinking(obs, telemetry.ThinkingInput{
				EngineID:   engineID,
				SessionID:  sid,
				Turn:       turnNo,
				RecordSeq:  recSeqPtr,
				StartedAt:  startedAt,
				FinishedAt: finishedAt,
				RequestID:  reqID,
				Provider:   provider,
				Model:      modelID,
				Thinking:   thinking,
			})
		}
		if strings.TrimSpace(text) != "" || strings.TrimSpace(errDetail) != "" {
			telemetry.RecordAssistant(obs, telemetry.AssistantInput{
				EngineID:   engineID,
				SessionID:  sid,
				Turn:       turnNo,
				RecordSeq:  recSeqPtr,
				StartedAt:  startedAt,
				FinishedAt: finishedAt,
				RequestID:  reqID,
				Provider:   provider,
				Model:      modelID,
				StopReason: stopReason,
				Text:       text,
				Status:     status,
				ErrDetail:  errDetail,
			})
		}
	}
}

func (acc *TurnAcc) emitFinalizeTelemetry(
	finalSnap *engineStepSnap,
	stepIdx int,
	savedSeq int,
	turnStartedAt, nowMs int64,
	llmStop string,
	stopReason session.TurnStopReason,
	stopErr string,
	usage *llm.Usage,
) {
	obs := acc.telemetryObserver()
	if obs == nil || !obs.Enabled() || strings.TrimSpace(acc.sessionID) == "" {
		return
	}
	endStatus := telemetry.StatusDone
	switch stopReason {
	case session.StopReasonError, session.StopReasonStalled, session.StopReasonMaxTurns:
		endStatus = telemetry.StatusError
	case session.StopReasonAborted:
		endStatus = telemetry.StatusInterrupted
	}
	var usageSnap *telemetry.UsageSnapshot
	if usage != nil {
		effPricing := agent.ResolveEffectivePricing(acc.agentID, acc.model.ModelID, acc.pricing)
		cost, _ := compaction.ComputeSpendCost(*usage, effPricing)
		usageSnap = &telemetry.UsageSnapshot{
			Input:      max(0, usage.Input),
			Output:     max(0, usage.Output),
			CacheRead:  max(0, usage.CacheRead),
			CacheWrite: max(0, usage.CacheWrite),
			CostUSD:    cost,
		}
	}
	errDetail := ""
	if stopReason == session.StopReasonError {
		errDetail = stopErr
	}
	if finalSnap != nil {
		finalSnap.finishedAt = nowMs
		if post := acc.stepTelemetryPostFn(finalSnap, llmStop, endStatus, errDetail, usageSnap, savedSeq); post != nil {
			post()
		}
	} else {
		var recSeqPtr *int
		if savedSeq >= 0 {
			v := savedSeq
			recSeqPtr = &v
		}
		emitEngineRequestTelemetry(obs, telemetry.RequestEventInput{
			EngineID:   acc.engineID,
			SessionID:  acc.sessionID,
			Turn:       acc.turnNo,
			RecordSeq:  recSeqPtr,
			RequestID:  fmt.Sprintf("%s-s%d", acc.turnID, stepIdx+1),
			Provider:   acc.agentID,
			Model:      acc.model.ModelID,
			StartedAt:  turnStartedAt,
			FinishedAt: nowMs,
			DurationMs: max(int64(0), nowMs-turnStartedAt),
			Status:     endStatus,
			Detail:     stopErr,
			Usage:      usageSnap,
			StopReason: llmStop,
		}, buildExternalEngineCacheAttribution(acc.turnNo, usageSnap))
	}
	obs.Record(telemetry.Event{
		SessionID:  acc.sessionID,
		EngineID:   acc.engineID,
		At:         nowMs,
		Turn:       acc.turnNo,
		Source:     telemetry.SourceLifecycle,
		Status:     endStatus,
		Summary:    telemetry.SanitizeText("turn end: "+string(stopReason), telemetry.MaxSnippetRunes),
		Detail:     telemetry.SanitizeText(stopErr, telemetry.MaxSnippetRunes),
		StartedAt:  turnStartedAt,
		FinishedAt: nowMs,
		DurationMs: max(int64(0), nowMs-turnStartedAt),
	})
}

func buildExternalEngineCacheAttribution(turnNo int, usage *telemetry.UsageSnapshot) session.TraceCacheAttribution {
	hasCacheMetrics := usage != nil && (usage.CacheRead > 0 || usage.CacheWrite > 0)
	if !hasCacheMetrics {
		// 外部 CLI 未提供缓存读写指标时，诚实标为 provider_unknown，绝不猜测或伪造前缀失效归因。
		return session.TraceCacheAttribution{
			Cause:                 session.AttrCauseProviderUnknown,
			CacheMetricsAvailable: false,
		}
	}
	attr := session.TraceCacheAttribution{
		CacheMetricsAvailable: true,
	}
	// 外部 CLI 自行组装内部提示词前缀；非首轮若未读中缓存且输入超噪声下限，诚实标为 provider_unknown。
	if turnNo > 1 && usage.CacheRead == 0 && usage.Input >= compaction.CacheMissNoiseFloor {
		attr.Cause = session.AttrCauseProviderUnknown
		attr.MissTokens = usage.Input
	}
	return attr
}

func emitEngineRequestTelemetry(obs telemetry.Observer, in telemetry.RequestEventInput, attr session.TraceCacheAttribution) {
	if obs == nil || !obs.Enabled() {
		return
	}
	sid := strings.TrimSpace(in.SessionID)
	if sid == "" {
		return
	}
	finishedAt := in.FinishedAt
	if finishedAt <= 0 {
		finishedAt = time.Now().UnixMilli()
	}
	startedAt := max(int64(0), in.StartedAt)
	durMs := in.DurationMs
	if durMs <= 0 && startedAt > 0 && finishedAt >= startedAt {
		durMs = finishedAt - startedAt
	}
	status := in.Status
	if status == "" {
		status = telemetry.StatusDone
	}
	stopReason := strings.TrimSpace(in.StopReason)
	summary := strings.TrimSpace(in.Summary)
	if summary == "" {
		summary = fmt.Sprintf("request (%d msgs, %d tools)", max(0, in.MessageCount), max(0, in.ToolCount))
		if stopReason != "" {
			summary += " -> " + stopReason
		}
	}
	if attr.Cause != "" {
		summary += " [cache:" + string(attr.Cause) + "]"
	}
	var recCopy *int
	if in.RecordSeq != nil {
		v := *in.RecordSeq
		recCopy = &v
	}
	obs.Record(telemetry.Event{
		SessionID:  sid,
		EngineID:   strings.TrimSpace(in.EngineID),
		At:         finishedAt,
		Turn:       max(0, in.Turn),
		RecordSeq:  recCopy,
		Source:     telemetry.SourceRequest,
		Status:     status,
		Summary:    telemetry.SanitizeText(summary, 240),
		Detail:     telemetry.SanitizeText(in.Detail, telemetry.MaxSnippetRunes),
		Input:      session.MarshalTraceCacheAttribution(attr),
		RequestID:  strings.TrimSpace(in.RequestID),
		Provider:   strings.TrimSpace(in.Provider),
		Model:      strings.TrimSpace(in.Model),
		StartedAt:  startedAt,
		FinishedAt: finishedAt,
		DurationMs: max(int64(0), durMs),
		Usage:      in.Usage,
		Request: &telemetry.RequestMeta{
			MessageCount: max(0, in.MessageCount),
			ToolCount:    max(0, in.ToolCount),
			ToolNames:    in.ToolNames,
			StopReason:   stopReason,
		},
	})
}
