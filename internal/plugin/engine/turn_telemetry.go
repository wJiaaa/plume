// turn_telemetry.go 封装外部执行引擎在回合起止、步进汇总、工具执行、重试与压缩节点的统一脱敏遥测发射逻辑。
package engine

import (
	"cmp"
	"fmt"
	"strings"
	"time"

	"plume/internal/core/agent"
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
	return func() {
		telemetry.RecordRequestMeta(obs, telemetry.RequestEventInput{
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
		})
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
		cost, _ := agent.ComputeSpendCost(*usage, effPricing)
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
		telemetry.RecordRequestMeta(obs, telemetry.RequestEventInput{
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
		})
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
