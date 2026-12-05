// events.go 封装 5 类运行期轻量诊断事件（system / thinking / assistant / retry / compaction）的脱敏采集辅助。
package diagnostics

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"plume/internal/infra/redact"
)

// MaxSnippetRunes 单条轻量观测事件保留的文本预览上限（字符数）。
const MaxSnippetRunes = 4096

// ClipText 按字符数安全截断诊断预览文本。
func ClipText(s string, maxRunes int) string {
	if s == "" || maxRunes <= 0 || utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	return string([]rune(s)[:maxRunes]) + "…"
}

// RecordSystem 采集一次模型请求携带的系统提示词元数据事件（仅落轻量摘要，不落原始大工具表）。
func RecordSystem(obs Observer, sessionID string, turn int, at int64, requestID, systemPrompt string, sectionCount int) {
	if obs == nil || strings.TrimSpace(sessionID) == "" || strings.TrimSpace(systemPrompt) == "" {
		return
	}
	if at <= 0 {
		at = time.Now().UnixMilli()
	}
	chars := utf8.RuneCountInString(systemPrompt)
	summary := fmt.Sprintf("system prompt (%d chars)", chars)
	if sectionCount > 0 {
		summary = fmt.Sprintf("system prompt (%d sections, %d chars)", sectionCount, chars)
	}
	obs.RecordObservation(Observation{
		SessionID: sessionID,
		At:        at,
		Source:    SourceSystem,
		Status:    StatusDone,
		Turn:      turn,
		Summary:   redact.Text(summary),
		Input:     redact.Text(ClipText(systemPrompt, MaxSnippetRunes)),
		RequestID: requestID,
	})
}

// RecordThinking 采集模型单步思考内容（脱敏预览，不含签名）。
func RecordThinking(obs Observer, sessionID string, turn int, startedAt, finishedAt int64, requestID, provider, model, thinking string) {
	if obs == nil || strings.TrimSpace(sessionID) == "" || strings.TrimSpace(thinking) == "" {
		return
	}
	if finishedAt <= 0 {
		finishedAt = time.Now().UnixMilli()
	}
	obs.RecordObservation(Observation{
		SessionID:  sessionID,
		At:         finishedAt,
		Source:     SourceThinking,
		Status:     StatusDone,
		Turn:       turn,
		Summary:    fmt.Sprintf("thinking (%d chars)", utf8.RuneCountInString(thinking)),
		Output:     redact.Text(ClipText(thinking, MaxSnippetRunes)),
		RequestID:  requestID,
		Provider:   provider,
		Model:      model,
		StartedAt:  startedAt,
		FinishedAt: finishedAt,
		DurationMs: max(int64(0), finishedAt-startedAt),
	})
}

// RecordAssistant 采集模型单步助手正文回复事件。
func RecordAssistant(obs Observer, sessionID string, turn int, startedAt, finishedAt int64, requestID, provider, model, stopReason, text string, status Status, errDetail string) {
	if obs == nil || strings.TrimSpace(sessionID) == "" {
		return
	}
	if strings.TrimSpace(text) == "" && strings.TrimSpace(errDetail) == "" {
		return
	}
	if finishedAt <= 0 {
		finishedAt = time.Now().UnixMilli()
	}
	if status == "" {
		status = StatusDone
	}
	summary := "assistant reply"
	if stopReason != "" {
		summary = fmt.Sprintf("assistant reply (%s)", stopReason)
	}
	obs.RecordObservation(Observation{
		SessionID:  sessionID,
		At:         finishedAt,
		Source:     SourceAssistant,
		Status:     status,
		Turn:       turn,
		Summary:    redact.Text(summary),
		Detail:     redact.Text(ClipText(errDetail, MaxSnippetRunes)),
		Output:     redact.Text(ClipText(text, MaxSnippetRunes)),
		RequestID:  requestID,
		Provider:   provider,
		Model:      model,
		StartedAt:  startedAt,
		FinishedAt: finishedAt,
		DurationMs: max(int64(0), finishedAt-startedAt),
	})
}

// RecordRetry 采集模型重试或超长恢复重试事件。
func RecordRetry(obs Observer, sessionID string, turn int, at int64, requestID, track string, attempt, maxAttempts int, infinite bool, delayMs int64, reason, detail string) {
	if obs == nil || strings.TrimSpace(sessionID) == "" {
		return
	}
	if at <= 0 {
		at = time.Now().UnixMilli()
	}
	scope := fmt.Sprintf("#%d", attempt)
	if !infinite && maxAttempts > 0 {
		scope = fmt.Sprintf("#%d/%d", attempt, maxAttempts)
	}
	tLabel := strings.TrimSpace(track)
	if tLabel == "" {
		tLabel = "request"
	}
	summary := fmt.Sprintf("retry %s %s", tLabel, scope)
	if r := strings.TrimSpace(reason); r != "" {
		summary += ": " + r
	}
	obs.RecordObservation(Observation{
		SessionID:  sessionID,
		At:         at,
		Source:     SourceRetry,
		Status:     StatusRunning,
		Turn:       turn,
		Summary:    redact.Text(ClipText(summary, 240)),
		Detail:     redact.Text(ClipText(detail, MaxSnippetRunes)),
		RequestID:  requestID,
		DurationMs: max(int64(0), delayMs),
	})
}

// RecordCompaction 采集上下文压缩阶段推进事件（running / retrying / fallback_local / failed / canceled / done）。
func RecordCompaction(obs Observer, sessionID string, at int64, stage, via, reason, errText string, manual bool, beforeMsgs, afterMsgs int) {
	if obs == nil || strings.TrimSpace(sessionID) == "" {
		return
	}
	if at <= 0 {
		at = time.Now().UnixMilli()
	}
	status := StatusRunning
	switch stage {
	case "done":
		status = StatusDone
	case "failed":
		status = StatusError
	case "canceled", "cancelled":
		status = StatusCancelled
	}
	mode := "auto"
	if manual {
		mode = "manual"
	}
	summary := fmt.Sprintf("compaction %s (%s)", stage, mode)
	if strings.TrimSpace(via) != "" {
		summary += " via " + strings.TrimSpace(via)
	}
	var detailParts []string
	if r := strings.TrimSpace(reason); r != "" {
		detailParts = append(detailParts, "reason="+r)
	}
	if beforeMsgs > 0 || afterMsgs > 0 {
		detailParts = append(detailParts, fmt.Sprintf("msgs=%d->%d", beforeMsgs, afterMsgs))
	}
	if e := strings.TrimSpace(errText); e != "" {
		detailParts = append(detailParts, e)
	}
	obs.RecordObservation(Observation{
		SessionID: sessionID,
		At:        at,
		Source:    SourceCompaction,
		Status:    status,
		Summary:   redact.Text(ClipText(summary, 240)),
		Detail:    redact.Text(ClipText(strings.Join(detailParts, " · "), MaxSnippetRunes)),
	})
}

// RecordNotice 采集后台命令完工、monitor 批次或定时唤醒等通知类事件。
func RecordNotice(obs Observer, sessionID, callID, summary, detail string) {
	if obs == nil || strings.TrimSpace(sessionID) == "" {
		return
	}
	sum := strings.TrimSpace(summary)
	if sum == "" {
		sum = "background delivery"
	}
	obs.RecordObservation(Observation{
		SessionID: sessionID,
		At:        time.Now().UnixMilli(),
		Source:    SourceNotice,
		Status:    StatusDone,
		Summary:   redact.Text(ClipText(sum, 240)),
		Detail:    redact.Text(ClipText(detail, MaxSnippetRunes)),
		CallID:    strings.TrimSpace(callID),
	})
}

// RecordToolCall 采集单个工具开始执行的诊断轨迹。
func RecordToolCall(obs Observer, sessionID, toolName, callID, rawInput string, startedAt int64) {
	if obs == nil || strings.TrimSpace(sessionID) == "" {
		return
	}
	obs.RecordObservation(Observation{
		SessionID: sessionID, At: startedAt, Source: SourceToolCall,
		Status: StatusRunning, Summary: redact.Text("tool " + toolName),
		Input: redact.Text(ClipText(rawInput, MaxSnippetRunes)), ToolName: toolName, CallID: callID, StartedAt: startedAt,
	})
}

// RecordToolResult 采集单个工具执行完成的诊断轨迹。
func RecordToolResult(obs Observer, sessionID, toolName, callID, resStatus string, isError bool, summary, rawInput, output string, startedAt, durationMs int64) {
	if obs == nil || strings.TrimSpace(sessionID) == "" {
		return
	}
	fin := time.Now().UnixMilli()
	status := StatusDone
	switch resStatus {
	case "stopped":
		status = StatusInterrupted
	case "denied":
		status = StatusCancelled
	default:
		if isError {
			status = StatusError
		}
	}
	sum := strings.TrimSpace(summary)
	if sum == "" {
		sum = fmt.Sprintf("%s %s", toolName, status)
	}
	obs.RecordObservation(Observation{
		SessionID: sessionID, At: fin, Source: SourceToolResult, Status: status,
		Summary: redact.Text(ClipText(sum, 240)), Input: redact.Text(ClipText(rawInput, MaxSnippetRunes)),
		Output: redact.Text(ClipText(output, MaxSnippetRunes)), ToolName: toolName, CallID: callID,
		StartedAt: startedAt, FinishedAt: fin, DurationMs: durationMs,
	})
}

// RecordApproval 采集单次工具审批结果的诊断轨迹。
func RecordApproval(obs Observer, sessionID, toolName, callID, reqSummary string, granted bool, err error) {
	if obs == nil || strings.TrimSpace(sessionID) == "" {
		return
	}
	status, outcome := StatusDone, "approved"
	if err != nil {
		status, outcome = StatusInterrupted, "error: "+err.Error()
	} else if !granted {
		status, outcome = StatusCancelled, "denied"
	}
	obs.RecordObservation(Observation{
		SessionID: sessionID, At: time.Now().UnixMilli(), Source: SourceApproval, Status: status,
		Summary: redact.Text(fmt.Sprintf("approval %s: %s", toolName, outcome)),
		Detail:  redact.Text(ClipText(reqSummary, 400)), ToolName: toolName, CallID: callID,
	})
}
