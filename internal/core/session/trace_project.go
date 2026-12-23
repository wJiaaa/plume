// trace_project.go 在单一只读 WAL 快照中将 records 原件与 trace_events 旁路元数据投影为统一有序的调用轨迹流。
package session

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"

	"plume/internal/core/llm"
	"plume/internal/infra/storage/sqlitedb"
)

// ProjectSessionTrace 在单一只读 WAL 快照中合并 records 原件与 trace_events 旁路元数据，
// 按 (record_seq, phase, seq) 生成严格有序、无重复拷贝正文且携带精确轮次与工具起止时间的统一轨迹列表。
func (s *Store) ProjectSessionTrace(ctx context.Context, sessionID string) ([]TraceEvent, string, error) {
	if s == nil || s.eng == nil {
		return nil, "", sqlitedb.ErrClosed
	}
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return nil, "", nil
	}
	var (
		recs         []Record
		rawTrace     []TraceEvent
		harness      string
		fallbackAtMs int64
	)
	err := s.eng.QueryRO(ctx, func(ro *sqlitedb.DB) error {
		var rErr error
		recs, rErr = recordsOn(ctx, ro, sid)
		if rErr != nil {
			return rErr
		}
		rawTrace, rErr = listRawTraceEventsOn(ctx, ro, sid)
		if rErr != nil {
			return rErr
		}
		if sum, _, sErr := readSummaryOn(ctx, ro, sid); sErr == nil {
			harness = strings.TrimSpace(sum.HarnessID)
			fallbackAtMs = sum.UpdatedAt
		}
		return nil
	})
	if err != nil {
		return nil, "", err
	}
	entries, engineID := projectRecordsAndTrace(sid, harness, fallbackAtMs, recs, rawTrace)
	return entries, engineID, nil
}

type projectedToolTiming struct {
	startedAt  int64
	finishedAt int64
	durationMs int64
	status     string
}

func traceRecordSeq(te TraceEvent) int {
	if te.RecordSeq == nil {
		return -1
	}
	return *te.RecordSeq
}

func traceSeqPtr(seq int) *int {
	v := seq
	return &v
}

func projectRecordsAndTrace(sessionID, fallbackEngine string, fallbackAtMs int64, recs []Record, rawTrace []TraceEvent) ([]TraceEvent, string) {
	if len(recs) == 0 && len(rawTrace) == 0 {
		return nil, fallbackEngine
	}
	if fallbackAtMs <= 0 {
		fallbackAtMs = 1
	}
	engineID := fallbackEngine
	traceByRec := make(map[int][]TraceEvent)
	var preRecordTrace []TraceEvent
	for _, te := range rawTrace {
		if engineID == "" && strings.TrimSpace(te.EngineID) != "" {
			engineID = strings.TrimSpace(te.EngineID)
		}
		rs := traceRecordSeq(te)
		if rs < 0 {
			preRecordTrace = append(preRecordTrace, te)
			continue
		}
		traceByRec[rs] = append(traceByRec[rs], te)
	}

	toolTimingByCall, toolNameByCall := collectRecordToolTimings(recs)
	out := make([]TraceEvent, 0, len(recs)*2+len(rawTrace))
	usedRecSeq := make(map[int]bool, len(recs))
	turn := 0
	stepInTurn := 0

	appendEv := func(ev TraceEvent) {
		if ev.SessionID == "" {
			ev.SessionID = sessionID
		}
		if ev.EngineID == "" {
			ev.EngineID = engineID
		}
		if ev.Turn <= 0 {
			ev.Turn = max(1, turn)
		}
		if ev.At <= 0 {
			ev.At = fallbackAtMs
		}
		out = append(out, ev)
	}

	for _, te := range preRecordTrace {
		if te.Turn <= 0 {
			te.Turn = 1
		}
		appendEv(te)
	}

	for _, rec := range recs {
		usedRecSeq[rec.Seq] = true
		msg := rec.Message
		side := traceByRec[rec.Seq]
		switch msg.Role {
		case llm.RoleUser:
			turn, stepInTurn = projectUserRecord(rec, side, turn, stepInTurn, toolNameByCall, appendEv)
		case llm.RoleAssistant:
			if turn == 0 {
				turn = 1
			}
			stepInTurn++
			projectAssistantRecord(rec, side, turn, stepInTurn, toolTimingByCall, appendEv)
		}
	}

	// 追加记录序号高于当前落盘范围或未命中任何 records.seq 的尾部旁路事件。
	for _, te := range rawTrace {
		rs := traceRecordSeq(te)
		if rs < 0 || usedRecSeq[rs] {
			continue
		}
		if te.Turn <= 0 {
			te.Turn = max(1, turn)
		} else if te.Turn > turn {
			turn = te.Turn
		}
		appendEv(te)
	}

	for i := range out {
		out[i].Seq = int64(i + 1)
	}
	return out, engineID
}

func collectRecordToolTimings(recs []Record) (map[string]projectedToolTiming, map[string]string) {
	timings := make(map[string]projectedToolTiming)
	names := make(map[string]string)
	for _, r := range recs {
		for _, blk := range r.Message.Content {
			switch blk.Type {
			case "tool_use":
				if blk.ID != "" && blk.Name != "" {
					names[blk.ID] = blk.Name
				}
			case "tool_result":
				if blk.ToolUseID == "" {
					continue
				}
				fin := r.Message.Timestamp
				if blk.StartedAt > 0 && blk.DurationMs > 0 {
					fin = blk.StartedAt + blk.DurationMs
				}
				start := blk.StartedAt
				if start <= 0 && fin > 0 && blk.DurationMs > 0 {
					start = fin - blk.DurationMs
				}
				timings[blk.ToolUseID] = projectedToolTiming{
					startedAt:  start,
					finishedAt: fin,
					durationMs: max(int64(0), blk.DurationMs),
					status:     projectToolStatus(blk.Status, blk.IsError),
				}
			}
		}
	}
	return timings, names
}

func projectUserRecord(
	rec Record,
	side []TraceEvent,
	turn, stepInTurn int,
	toolNames map[string]string,
	emit func(TraceEvent),
) (int, int) {
	msg := rec.Message
	if msg.IsToolResultOnly() {
		if turn == 0 {
			turn = 1
		}
		for _, blk := range msg.Content {
			if blk.Type != "tool_result" {
				continue
			}
			emit(projectToolResultEvent(rec.Seq, turn, msg.Timestamp, blk, toolNames[blk.ToolUseID]))
		}
		for _, te := range side {
			if te.Turn <= 0 {
				te.Turn = turn
			}
			emit(te)
		}
		return turn, stepInTurn
	}

	if !msg.Synthetic && !msg.Steered {
		turn++
		stepInTurn = 0
	} else if turn == 0 {
		turn = 1
	}
	for _, te := range side {
		if isUserLeadTraceEvent(te) {
			te.Turn = turn
			emit(te)
		}
	}
	if spoken := strings.TrimSpace(msg.SpokenText()); spoken != "" {
		src := "user"
		sum := firstTraceLine(spoken, 120)
		if msg.Synthetic {
			src = "context"
			if sum == "" {
				sum = "injected context"
			}
		} else if sum == "" {
			sum = "user message"
		}
		emit(TraceEvent{
			RecordSeq: traceSeqPtr(rec.Seq),
			At:        msg.Timestamp,
			Turn:      turn,
			Source:    src,
			Status:    "done",
			Summary:   sum,
			Input:     spoken,
		})
	}
	for _, te := range side {
		if !isUserLeadTraceEvent(te) {
			if te.Turn <= 0 {
				te.Turn = turn
			}
			emit(te)
		}
	}
	return turn, stepInTurn
}

func projectAssistantRecord(
	rec Record,
	side []TraceEvent,
	turn, stepInTurn int,
	timings map[string]projectedToolTiming,
	emit func(TraceEvent),
) {
	reqID, hasReq := resolveStepRequestID(side, turn, stepInTurn)
	for _, te := range side {
		if isAssistantPreTraceEvent(te) {
			if te.Turn <= 0 {
				te.Turn = turn
			}
			emit(te)
		}
	}
	if hasReq {
		for _, te := range side {
			if te.Source == "request" {
				if te.Turn <= 0 {
					te.Turn = turn
				}
				emit(te)
			}
		}
	} else if synth, ok := synthesizeRequestFromRecord(rec, turn, stepInTurn, reqID); ok {
		emit(synth)
	}
	projectAssistantContentEvents(rec, turn, reqID, timings, emit)
	for _, te := range side {
		if !isAssistantPreTraceEvent(te) && te.Source != "request" {
			if te.Turn <= 0 {
				te.Turn = turn
			}
			emit(te)
		}
	}
}

func isUserLeadTraceEvent(te TraceEvent) bool {
	if te.Source == "hook" && te.CallID == "" && te.RequestID == "" {
		return true
	}
	return te.Source == "lifecycle" &&
		(te.Status == "running" || strings.HasPrefix(te.Summary, "turn start") || strings.HasPrefix(te.Summary, "turn continue"))
}

func isAssistantPreTraceEvent(te TraceEvent) bool {
	if te.Source == "hook" && te.RequestID != "" && te.CallID == "" {
		return true
	}
	return te.Source == "system" || te.Source == "retry" || te.Source == "compaction"
}

func resolveStepRequestID(side []TraceEvent, turn, stepInTurn int) (string, bool) {
	for _, te := range side {
		if te.Source == "request" {
			if te.RequestID != "" {
				return te.RequestID, true
			}
			return fmt.Sprintf("rec-t%d-s%d", turn, stepInTurn), true
		}
	}
	return fmt.Sprintf("rec-t%d-s%d", turn, stepInTurn), false
}

func synthesizeRequestFromRecord(rec Record, turn, stepInTurn int, reqID string) (TraceEvent, bool) {
	msg := rec.Message
	hasTools := len(msg.ToolUses()) > 0
	if msg.Text() == "" && msg.ThinkingText() == "" && msg.ErrorMessage == "" && !hasTools && msg.Usage == nil && msg.StopReason == "" {
		return TraceEvent{}, false
	}
	ts := msg.FinishedAt
	if ts <= 0 {
		ts = msg.Timestamp
	}
	started := msg.StartedAt
	if started <= 0 {
		started = ts
	}
	dur := int64(0)
	if ts > started {
		dur = ts - started
	}
	sum := fmt.Sprintf("request step %d", stepInTurn)
	if msg.StopReason != "" {
		sum = fmt.Sprintf("request step %d -> %s", stepInTurn, string(msg.StopReason))
	}
	var meta *TraceRequestMeta
	if msg.StopReason != "" {
		meta = &TraceRequestMeta{StopReason: string(msg.StopReason)}
	}
	return TraceEvent{
		RecordSeq:  traceSeqPtr(rec.Seq),
		At:         ts,
		Turn:       turn,
		Source:     "request",
		Status:     projectAssistantStatus(msg),
		Summary:    sum,
		Detail:     strings.TrimSpace(msg.ErrorMessage),
		RequestID:  reqID,
		Provider:   msg.Provider,
		Model:      msg.Model,
		StartedAt:  started,
		FinishedAt: ts,
		DurationMs: dur,
		Usage:      projectMessageUsage(msg.Usage),
		Request:    meta,
	}, true
}

func projectAssistantContentEvents(
	rec Record,
	turn int,
	reqID string,
	timings map[string]projectedToolTiming,
	emit func(TraceEvent),
) {
	msg := rec.Message
	ts := msg.FinishedAt
	if ts <= 0 {
		ts = msg.Timestamp
	}
	started := msg.StartedAt
	if started <= 0 {
		started = ts
	}
	dur := int64(0)
	if ts > started {
		dur = ts - started
	}
	status := projectAssistantStatus(msg)

	if thinking := strings.TrimSpace(msg.ThinkingText()); thinking != "" {
		emit(TraceEvent{
			RecordSeq:  traceSeqPtr(rec.Seq),
			At:         ts,
			Turn:       turn,
			Source:     "thinking",
			Status:     "done",
			Summary:    fmt.Sprintf("thinking (%d chars)", utf8.RuneCountInString(thinking)),
			Output:     thinking,
			RequestID:  reqID,
			Provider:   msg.Provider,
			Model:      msg.Model,
			StartedAt:  started,
			FinishedAt: ts,
			DurationMs: dur,
		})
	}
	if body, errMsg := strings.TrimSpace(msg.Text()), strings.TrimSpace(msg.ErrorMessage); body != "" || errMsg != "" {
		sum := "assistant reply"
		if msg.StopReason != "" {
			sum = fmt.Sprintf("assistant reply (%s)", string(msg.StopReason))
		}
		// 因为单步 Token/费用已由同步 request 条目承载，所以 assistant 正文条目不再重复附带 Usage，避免下游汇总双计。
		emit(TraceEvent{
			RecordSeq:  traceSeqPtr(rec.Seq),
			At:         ts,
			Turn:       turn,
			Source:     "assistant",
			Status:     status,
			Summary:    sum,
			Detail:     errMsg,
			Output:     body,
			RequestID:  reqID,
			Provider:   msg.Provider,
			Model:      msg.Model,
			StartedAt:  started,
			FinishedAt: ts,
			DurationMs: dur,
		})
	}
	for _, blk := range msg.Content {
		if blk.Type != "tool_use" {
			continue
		}
		tStart := ts
		tFin := int64(0)
		tDur := int64(0)
		tStatus := "running"
		if tm, ok := timings[blk.ID]; ok {
			if tm.startedAt > 0 {
				tStart = tm.startedAt
			}
			tFin = tm.finishedAt
			tDur = tm.durationMs
			tStatus = tm.status
		}
		emit(TraceEvent{
			RecordSeq:  traceSeqPtr(rec.Seq),
			At:         tStart,
			Turn:       turn,
			Source:     "tool-call",
			Status:     tStatus,
			Summary:    "tool " + blk.Name,
			Input:      formatProjectedToolInput(blk),
			ToolName:   blk.Name,
			CallID:     blk.ID,
			RequestID:  reqID,
			Provider:   msg.Provider,
			Model:      msg.Model,
			StartedAt:  tStart,
			FinishedAt: tFin,
			DurationMs: tDur,
		})
	}
}

func projectToolResultEvent(recSeq, turn int, msgTS int64, blk llm.Content, fallbackName string) TraceEvent {
	name := strings.TrimSpace(blk.Name)
	if name == "" {
		name = fallbackName
	}
	st := projectToolStatus(blk.Status, blk.IsError)
	sum := strings.TrimSpace(blk.Summary)
	if sum == "" {
		if name != "" {
			sum = fmt.Sprintf("%s %s", name, st)
		} else {
			sum = "tool result " + st
		}
	}
	fin := msgTS
	if blk.StartedAt > 0 && blk.DurationMs > 0 {
		fin = blk.StartedAt + blk.DurationMs
	}
	start := blk.StartedAt
	if start <= 0 && fin > 0 && blk.DurationMs > 0 {
		start = fin - blk.DurationMs
	}
	return TraceEvent{
		RecordSeq:  traceSeqPtr(recSeq),
		At:         fin,
		Turn:       turn,
		Source:     "tool-result",
		Status:     st,
		Summary:    sum,
		Output:     blk.Result,
		ToolName:   name,
		CallID:     blk.ToolUseID,
		StartedAt:  start,
		FinishedAt: fin,
		DurationMs: max(int64(0), blk.DurationMs),
	}
}

func projectToolStatus(resStatus string, isErr bool) string {
	switch resStatus {
	case "stopped":
		return "interrupted"
	case "denied":
		return "cancelled"
	default:
		if isErr {
			return "error"
		}
		return "done"
	}
}

func projectAssistantStatus(msg llm.Message) string {
	switch msg.StopReason {
	case llm.StopError:
		return "error"
	case llm.StopAborted:
		return "cancelled"
	default:
		if strings.TrimSpace(msg.ErrorMessage) != "" {
			return "error"
		}
		return "done"
	}
}

func projectMessageUsage(u *llm.Usage) *TraceUsage {
	if u == nil {
		return nil
	}
	return &TraceUsage{
		Input:      max(0, u.Input),
		Output:     max(0, u.Output),
		CacheRead:  max(0, u.CacheRead),
		CacheWrite: max(0, u.CacheWrite),
	}
}

func firstTraceLine(text string, maxRunes int) string {
	line := strings.TrimSpace(text)
	if idx := strings.IndexAny(line, "\r\n"); idx >= 0 {
		line = strings.TrimSpace(line[:idx])
	}
	if maxRunes <= 0 || utf8.RuneCountInString(line) <= maxRunes {
		return line
	}
	n := 0
	for idx := range line {
		if n == maxRunes-1 {
			return line[:idx] + "…"
		}
		n++
	}
	return line
}

func formatProjectedToolInput(blk llm.Content) string {
	trimmed := bytes.TrimSpace(blk.Input)
	if len(trimmed) > 0 && string(trimmed) != "null" {
		var pretty bytes.Buffer
		if err := json.Indent(&pretty, trimmed, "", "  "); err == nil {
			return pretty.String()
		}
		return string(trimmed)
	}
	return strings.TrimSpace(blk.RawInput)
}
