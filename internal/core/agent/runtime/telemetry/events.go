// events.go 提供统一遥测文本截断脱敏工具与各类执行事件的零开销短路采集辅助。
package telemetry

import (
	"fmt"
	"math"
	"strings"
	"time"
	"unicode/utf8"

	"plume/internal/infra/redact"
)

const (
	// MaxSnippetRunes 限制单条遥测事件正文/入出参预览的最大字符数。
	MaxSnippetRunes = 4096
	maxSummaryRunes = 240
	maxToolNames    = 512
	redactLookahead = 256
)

// ClipText 按字符数安全截断遥测预览文本，超长时在末尾附加省略号。
func ClipText(s string, maxRunes int) string {
	if s == "" || maxRunes <= 0 || utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	return string([]rune(s)[:maxRunes]) + "…"
}

// SanitizeText 将原始文本净化为合法 UTF-8、经 redact.Text 脱敏并按字符上限截断。
func SanitizeText(s string, maxRunes int) string {
	if s == "" {
		return ""
	}
	clean := s
	if !utf8.ValidString(clean) {
		clean = strings.ToValidUTF8(clean, "")
	}
	// 先截取有界窗口再脱敏，既避免对数 MB 工具出参做全量正则扫描，又能覆盖恰好跨截断边界的凭据。
	if maxRunes > 0 && utf8.RuneCountInString(clean) > maxRunes+redactLookahead {
		clean = string([]rune(clean)[:maxRunes+redactLookahead])
	}
	clean = redact.Text(clean)
	if maxRunes > 0 {
		clean = ClipText(clean, maxRunes)
	}
	return clean
}

// RequestEventInput 描述单次模型请求或外置引擎步骤汇总元数据采集入参。
type RequestEventInput struct {
	EngineID     string
	SessionID    string
	Turn         int
	RecordSeq    *int
	RequestID    string
	Provider     string
	Model        string
	StartedAt    int64
	FinishedAt   int64
	DurationMs   int64
	Status       Status
	Summary      string
	Detail       string
	Usage        *UsageSnapshot
	MessageCount int
	ToolCount    int
	ToolNames    []string
	StopReason   string
}

// ThinkingInput 描述模型单步思考遥测事件采集入参（不含思考签名）。
type ThinkingInput struct {
	EngineID   string
	SessionID  string
	Turn       int
	RecordSeq  *int
	StartedAt  int64
	FinishedAt int64
	RequestID  string
	Provider   string
	Model      string
	Thinking   string
}

// AssistantInput 描述助手正文回复遥测事件采集入参。
type AssistantInput struct {
	EngineID   string
	SessionID  string
	Turn       int
	RecordSeq  *int
	StartedAt  int64
	FinishedAt int64
	RequestID  string
	Provider   string
	Model      string
	StopReason string
	Text       string
	Status     Status
	ErrDetail  string
}

// RetryInput 描述模型请求或溢出恢复重试遥测事件采集入参。
type RetryInput struct {
	EngineID    string
	SessionID   string
	Turn        int
	At          int64
	RequestID   string
	Track       string
	Attempt     int
	MaxAttempts int
	Infinite    bool
	DelayMs     int64
	Reason      string
	Detail      string
}

// CompactionInput 描述上下文压缩阶段推进遥测事件采集入参。
type CompactionInput struct {
	EngineID   string
	SessionID  string
	Turn       int
	At         int64
	Stage      string
	Via        string
	Reason     string
	ErrText    string
	Manual     bool
	BeforeMsgs int
	AfterMsgs  int
}

// SystemInput 描述系统提示词摘要与脱敏预览遥测事件采集入参。
type SystemInput struct {
	EngineID     string
	SessionID    string
	Turn         int
	RecordSeq    *int
	At           int64
	RequestID    string
	SystemPrompt string
	SectionCount int
}

// ApprovalInput 描述单次工具审批结果遥测事件采集入参。
type ApprovalInput struct {
	EngineID   string
	SessionID  string
	Turn       int
	RecordSeq  *int
	ToolName   string
	CallID     string
	ReqSummary string
	Granted    bool
	Err        error
}

// ToolCallInput 描述单个工具开始执行遥测事件采集入参。
type ToolCallInput struct {
	EngineID  string
	SessionID string
	Turn      int
	RecordSeq *int
	ToolName  string
	CallID    string
	RawInput  string
	StartedAt int64
}

// ToolResultInput 描述单个工具执行完成遥测事件采集入参。
type ToolResultInput struct {
	EngineID   string
	SessionID  string
	Turn       int
	RecordSeq  *int
	ToolName   string
	CallID     string
	ResStatus  string
	IsError    bool
	Summary    string
	RawInput   string
	Output     string
	Detail     string
	StartedAt  int64
	FinishedAt int64
	DurationMs int64
}

// RecordSystem 采集系统提示词摘要与脱敏预览事件。
func RecordSystem(obs Observer, in SystemInput) {
	if obs == nil || !obs.Enabled() {
		return
	}
	sid := strings.TrimSpace(in.SessionID)
	if sid == "" || strings.TrimSpace(in.SystemPrompt) == "" {
		return
	}
	at := in.At
	if at <= 0 {
		at = time.Now().UnixMilli()
	}
	chars := utf8.RuneCountInString(in.SystemPrompt)
	summary := fmt.Sprintf("system prompt (%d chars)", chars)
	if in.SectionCount > 0 {
		summary = fmt.Sprintf("system prompt (%d sections, %d chars)", in.SectionCount, chars)
	}
	obs.Record(Event{
		SessionID: sid,
		EngineID:  strings.TrimSpace(in.EngineID),
		At:        at,
		Turn:      max(0, in.Turn),
		RecordSeq: cloneIntPtr(in.RecordSeq),
		Source:    SourceSystem,
		Status:    StatusDone,
		Summary:   SanitizeText(summary, maxSummaryRunes),
		Input:     SanitizeText(in.SystemPrompt, MaxSnippetRunes),
		RequestID: strings.TrimSpace(in.RequestID),
	})
}

// RecordRequestMeta 采集单次模型请求或引擎回合的轻量元数据事件（不含原始大请求体与工具 Schema）。
func RecordRequestMeta(obs Observer, in RequestEventInput) {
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
		status = StatusDone
	}
	stopReason := strings.TrimSpace(in.StopReason)
	summary := strings.TrimSpace(in.Summary)
	if summary == "" {
		summary = fmt.Sprintf("request (%d msgs, %d tools)", max(0, in.MessageCount), max(0, in.ToolCount))
		if stopReason != "" {
			summary += " -> " + stopReason
		}
	}
	toolNames := sanitizeToolNames(in.ToolNames)
	toolCount := max(0, in.ToolCount)
	if toolCount == 0 && len(toolNames) > 0 {
		toolCount = len(toolNames)
	}
	obs.Record(Event{
		SessionID:  sid,
		EngineID:   strings.TrimSpace(in.EngineID),
		At:         finishedAt,
		Turn:       max(0, in.Turn),
		RecordSeq:  cloneIntPtr(in.RecordSeq),
		Source:     SourceRequest,
		Status:     status,
		Summary:    SanitizeText(summary, maxSummaryRunes),
		Detail:     SanitizeText(in.Detail, MaxSnippetRunes),
		RequestID:  strings.TrimSpace(in.RequestID),
		Provider:   strings.TrimSpace(in.Provider),
		Model:      strings.TrimSpace(in.Model),
		StartedAt:  startedAt,
		FinishedAt: finishedAt,
		DurationMs: max(int64(0), durMs),
		Usage:      cloneUsage(in.Usage),
		Request: &RequestMeta{
			MessageCount: max(0, in.MessageCount),
			ToolCount:    toolCount,
			ToolNames:    toolNames,
			StopReason:   stopReason,
		},
	})
}

// RecordThinking 采集模型单步思考脱敏预览事件（不含思考签名）。
func RecordThinking(obs Observer, in ThinkingInput) {
	if obs == nil || !obs.Enabled() {
		return
	}
	sid := strings.TrimSpace(in.SessionID)
	if sid == "" || strings.TrimSpace(in.Thinking) == "" {
		return
	}
	finishedAt := in.FinishedAt
	if finishedAt <= 0 {
		finishedAt = time.Now().UnixMilli()
	}
	start := max(int64(0), in.StartedAt)
	dur := int64(0)
	if start > 0 && finishedAt >= start {
		dur = finishedAt - start
	}
	obs.Record(Event{
		SessionID:  sid,
		EngineID:   strings.TrimSpace(in.EngineID),
		At:         finishedAt,
		Turn:       max(0, in.Turn),
		RecordSeq:  cloneIntPtr(in.RecordSeq),
		Source:     SourceThinking,
		Status:     StatusDone,
		Summary:    fmt.Sprintf("thinking (%d chars)", utf8.RuneCountInString(in.Thinking)),
		Output:     SanitizeText(in.Thinking, MaxSnippetRunes),
		RequestID:  strings.TrimSpace(in.RequestID),
		Provider:   strings.TrimSpace(in.Provider),
		Model:      strings.TrimSpace(in.Model),
		StartedAt:  start,
		FinishedAt: finishedAt,
		DurationMs: dur,
	})
}

// RecordAssistant 采集模型单步助手正文回复遥测事件。
func RecordAssistant(obs Observer, in AssistantInput) {
	if obs == nil || !obs.Enabled() {
		return
	}
	sid := strings.TrimSpace(in.SessionID)
	if sid == "" {
		return
	}
	if strings.TrimSpace(in.Text) == "" && strings.TrimSpace(in.ErrDetail) == "" {
		return
	}
	finishedAt := in.FinishedAt
	if finishedAt <= 0 {
		finishedAt = time.Now().UnixMilli()
	}
	start := max(int64(0), in.StartedAt)
	dur := int64(0)
	if start > 0 && finishedAt >= start {
		dur = finishedAt - start
	}
	status := in.Status
	if status == "" {
		status = StatusDone
	}
	summary := "assistant reply"
	if sr := strings.TrimSpace(in.StopReason); sr != "" {
		summary = fmt.Sprintf("assistant reply (%s)", sr)
	}
	obs.Record(Event{
		SessionID:  sid,
		EngineID:   strings.TrimSpace(in.EngineID),
		At:         finishedAt,
		Turn:       max(0, in.Turn),
		RecordSeq:  cloneIntPtr(in.RecordSeq),
		Source:     SourceAssistant,
		Status:     status,
		Summary:    SanitizeText(summary, maxSummaryRunes),
		Detail:     SanitizeText(in.ErrDetail, MaxSnippetRunes),
		Output:     SanitizeText(in.Text, MaxSnippetRunes),
		RequestID:  strings.TrimSpace(in.RequestID),
		Provider:   strings.TrimSpace(in.Provider),
		Model:      strings.TrimSpace(in.Model),
		StartedAt:  start,
		FinishedAt: finishedAt,
		DurationMs: dur,
	})
}

// RecordRetry 采集模型重试或超长恢复重试遥测事件。
func RecordRetry(obs Observer, in RetryInput) {
	if obs == nil || !obs.Enabled() {
		return
	}
	sid := strings.TrimSpace(in.SessionID)
	if sid == "" {
		return
	}
	at := in.At
	if at <= 0 {
		at = time.Now().UnixMilli()
	}
	scope := fmt.Sprintf("#%d", in.Attempt)
	if !in.Infinite && in.MaxAttempts > 0 {
		scope = fmt.Sprintf("#%d/%d", in.Attempt, in.MaxAttempts)
	}
	track := strings.TrimSpace(in.Track)
	if track == "" {
		track = "request"
	}
	summary := fmt.Sprintf("retry %s %s", track, scope)
	if r := strings.TrimSpace(in.Reason); r != "" {
		summary += ": " + r
	}
	obs.Record(Event{
		SessionID:  sid,
		EngineID:   strings.TrimSpace(in.EngineID),
		At:         at,
		Turn:       max(0, in.Turn),
		Source:     SourceRetry,
		Status:     StatusRunning,
		Summary:    SanitizeText(summary, maxSummaryRunes),
		Detail:     SanitizeText(in.Detail, MaxSnippetRunes),
		RequestID:  strings.TrimSpace(in.RequestID),
		DurationMs: max(int64(0), in.DelayMs),
	})
}

// RecordCompaction 采集上下文压缩阶段推进遥测事件。
func RecordCompaction(obs Observer, in CompactionInput) {
	if obs == nil || !obs.Enabled() {
		return
	}
	sid := strings.TrimSpace(in.SessionID)
	if sid == "" {
		return
	}
	at := in.At
	if at <= 0 {
		at = time.Now().UnixMilli()
	}
	status := StatusRunning
	switch in.Stage {
	case "done":
		status = StatusDone
	case "failed":
		status = StatusError
	case "canceled", "cancelled":
		status = StatusCancelled
	}
	mode := "auto"
	if in.Manual {
		mode = "manual"
	}
	summary := fmt.Sprintf("compaction %s (%s)", in.Stage, mode)
	if via := strings.TrimSpace(in.Via); via != "" {
		summary += " via " + via
	}
	var detailParts []string
	if r := strings.TrimSpace(in.Reason); r != "" {
		detailParts = append(detailParts, "reason="+r)
	}
	if in.BeforeMsgs > 0 || in.AfterMsgs > 0 {
		detailParts = append(detailParts, fmt.Sprintf("msgs=%d->%d", in.BeforeMsgs, in.AfterMsgs))
	}
	if e := strings.TrimSpace(in.ErrText); e != "" {
		detailParts = append(detailParts, e)
	}
	obs.Record(Event{
		SessionID: sid,
		EngineID:  strings.TrimSpace(in.EngineID),
		At:        at,
		Turn:      max(0, in.Turn),
		Source:    SourceCompaction,
		Status:    status,
		Summary:   SanitizeText(summary, maxSummaryRunes),
		Detail:    SanitizeText(strings.Join(detailParts, " · "), MaxSnippetRunes),
	})
}

// RecordNotice 采集后台命令完工、monitor 批次或定时唤醒等通知类遥测事件。
func RecordNotice(obs Observer, engineID, sessionID, callID, summary, detail string) {
	if obs == nil || !obs.Enabled() {
		return
	}
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return
	}
	sum := strings.TrimSpace(summary)
	if sum == "" {
		sum = "background delivery"
	}
	obs.Record(Event{
		SessionID: sid,
		EngineID:  strings.TrimSpace(engineID),
		At:        time.Now().UnixMilli(),
		Source:    SourceNotice,
		Status:    StatusDone,
		Summary:   SanitizeText(sum, maxSummaryRunes),
		Detail:    SanitizeText(detail, MaxSnippetRunes),
		CallID:    strings.TrimSpace(callID),
	})
}

// RecordToolCall 采集单个工具开始执行的脱敏遥测事件。
func RecordToolCall(obs Observer, in ToolCallInput) {
	if obs == nil || !obs.Enabled() {
		return
	}
	sid := strings.TrimSpace(in.SessionID)
	if sid == "" {
		return
	}
	startedAt := in.StartedAt
	if startedAt <= 0 {
		startedAt = time.Now().UnixMilli()
	}
	toolName := strings.TrimSpace(in.ToolName)
	obs.Record(Event{
		SessionID: sid,
		EngineID:  strings.TrimSpace(in.EngineID),
		At:        startedAt,
		Turn:      max(0, in.Turn),
		RecordSeq: cloneIntPtr(in.RecordSeq),
		Source:    SourceToolCall,
		Status:    StatusRunning,
		Summary:   SanitizeText("tool "+toolName, maxSummaryRunes),
		Input:     SanitizeText(in.RawInput, MaxSnippetRunes),
		ToolName:  toolName,
		CallID:    strings.TrimSpace(in.CallID),
		StartedAt: startedAt,
	})
}

// RecordToolResult 采集单个工具执行完成的脱敏遥测事件。
func RecordToolResult(obs Observer, in ToolResultInput) {
	if obs == nil || !obs.Enabled() {
		return
	}
	sid := strings.TrimSpace(in.SessionID)
	if sid == "" {
		return
	}
	fin := in.FinishedAt
	if fin <= 0 {
		fin = time.Now().UnixMilli()
	}
	status := StatusDone
	switch in.ResStatus {
	case "stopped":
		status = StatusInterrupted
	case "denied":
		status = StatusCancelled
	default:
		if in.IsError {
			status = StatusError
		}
	}
	toolName := strings.TrimSpace(in.ToolName)
	sum := strings.TrimSpace(in.Summary)
	if sum == "" {
		sum = fmt.Sprintf("%s %s", toolName, status)
	}
	start := max(int64(0), in.StartedAt)
	dur := in.DurationMs
	if dur <= 0 && start > 0 && fin >= start {
		dur = fin - start
	}
	obs.Record(Event{
		SessionID:  sid,
		EngineID:   strings.TrimSpace(in.EngineID),
		At:         fin,
		Turn:       max(0, in.Turn),
		RecordSeq:  cloneIntPtr(in.RecordSeq),
		Source:     SourceToolResult,
		Status:     status,
		Summary:    SanitizeText(sum, maxSummaryRunes),
		Input:      SanitizeText(in.RawInput, MaxSnippetRunes),
		Output:     SanitizeText(in.Output, MaxSnippetRunes),
		Detail:     SanitizeText(in.Detail, MaxSnippetRunes),
		ToolName:   toolName,
		CallID:     strings.TrimSpace(in.CallID),
		StartedAt:  start,
		FinishedAt: fin,
		DurationMs: max(int64(0), dur),
	})
}

// RecordApproval 采集单次工具审批结果的脱敏遥测事件。
func RecordApproval(obs Observer, in ApprovalInput) {
	if obs == nil || !obs.Enabled() {
		return
	}
	sid := strings.TrimSpace(in.SessionID)
	if sid == "" {
		return
	}
	status, outcome := StatusDone, "approved"
	if in.Err != nil {
		status, outcome = StatusInterrupted, "error: "+in.Err.Error()
	} else if !in.Granted {
		status, outcome = StatusCancelled, "denied"
	}
	name := strings.TrimSpace(in.ToolName)
	obs.Record(Event{
		SessionID: sid,
		EngineID:  strings.TrimSpace(in.EngineID),
		At:        time.Now().UnixMilli(),
		Turn:      max(0, in.Turn),
		RecordSeq: cloneIntPtr(in.RecordSeq),
		Source:    SourceApproval,
		Status:    status,
		Summary:   SanitizeText(fmt.Sprintf("approval %s: %s", name, outcome), maxSummaryRunes),
		Detail:    SanitizeText(in.ReqSummary, 400),
		ToolName:  name,
		CallID:    strings.TrimSpace(in.CallID),
	})
}

func cloneIntPtr(p *int) *int {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func cloneUsage(u *UsageSnapshot) *UsageSnapshot {
	if u == nil {
		return nil
	}
	cost := u.CostUSD
	if math.IsNaN(cost) || math.IsInf(cost, 0) || cost < 0 {
		cost = 0
	}
	return &UsageSnapshot{
		Input:      max(0, u.Input),
		Output:     max(0, u.Output),
		CacheRead:  max(0, u.CacheRead),
		CacheWrite: max(0, u.CacheWrite),
		CostUSD:    cost,
	}
}

func sanitizeToolNames(names []string) []string {
	if len(names) == 0 {
		return nil
	}
	limit := min(len(names), maxToolNames)
	out := make([]string, 0, limit)
	for _, raw := range names[:limit] {
		name := strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(raw, "\r", " "), "\n", " "))
		if name == "" {
			continue
		}
		out = append(out, ClipText(name, 128))
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
