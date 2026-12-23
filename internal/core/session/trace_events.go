// trace_events.go 实现 sessions.db v9 轻量运行遥测旁路表（trace_events）的原子写入、
// 去重持久化、只读查询与分叉复制语句构造。
package session

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"plume/internal/infra/storage/sqlitedb"
)

// TraceUsage 描述单次模型请求的 Token 消耗与费用摘要。
type TraceUsage struct {
	Input      int     `json:"input,omitempty"`
	Output     int     `json:"output,omitempty"`
	CacheRead  int     `json:"cacheRead,omitempty"`
	CacheWrite int     `json:"cacheWrite,omitempty"`
	CostUSD    float64 `json:"costUsd,omitempty"`
}

// TraceHookPass 描述单层同步钩子/拦截器的执行摘要。
type TraceHookPass struct {
	Plugin        string `json:"plugin"`
	Order         int    `json:"order,omitempty"`
	Outcome       string `json:"outcome"`
	ChangedInput  bool   `json:"changedInput,omitempty"`
	ChangedOutput bool   `json:"changedOutput,omitempty"`
}

// TraceHookTrace 描述单次同步钩子管线的分层经过记录。
type TraceHookTrace struct {
	Hook   string          `json:"hook"`
	Layers []TraceHookPass `json:"layers,omitempty"`
	Inner  string          `json:"inner,omitempty"`
}

// TraceRequestMeta 描述单次模型请求的轻量结构元数据。
type TraceRequestMeta struct {
	MessageCount int      `json:"messageCount,omitempty"`
	ToolCount    int      `json:"toolCount,omitempty"`
	ToolNames    []string `json:"toolNames,omitempty"`
	StopReason   string   `json:"stopReason,omitempty"`
}

// TraceEvent 描述单条持久化旁路遥测记录或合并投影后的调用轨迹条目。
// 持久化至 trace_events 表时仅记录 records 表中不存在的轻量运行元数据，绝不重复拷贝对话与工具大正文。
type TraceEvent struct {
	Seq        int64             `json:"seq,omitempty"`
	SessionID  string            `json:"sessionId"`
	EngineID   string            `json:"engineId,omitempty"`
	At         int64             `json:"at"`
	Turn       int               `json:"turn,omitempty"`
	RecordSeq  *int              `json:"recordSeq,omitempty"`
	Source     string            `json:"source"`
	Status     string            `json:"status,omitempty"`
	Summary    string            `json:"summary"`
	Detail     string            `json:"detail,omitempty"`
	Input      string            `json:"input,omitempty"`
	Output     string            `json:"output,omitempty"`
	ToolName   string            `json:"toolName,omitempty"`
	CallID     string            `json:"callId,omitempty"`
	RequestID  string            `json:"requestId,omitempty"`
	Provider   string            `json:"provider,omitempty"`
	Model      string            `json:"model,omitempty"`
	StartedAt  int64             `json:"startedAt,omitempty"`
	FinishedAt int64             `json:"finishedAt,omitempty"`
	DurationMs int64             `json:"durationMs,omitempty"`
	Usage      *TraceUsage       `json:"usage,omitempty"`
	HookTrace  *TraceHookTrace   `json:"hookTrace,omitempty"`
	Request    *TraceRequestMeta `json:"request,omitempty"`
}

type storedTraceBody struct {
	Summary    string            `json:"summary"`
	Detail     string            `json:"detail,omitempty"`
	Input      string            `json:"input,omitempty"`
	ToolName   string            `json:"toolName,omitempty"`
	Provider   string            `json:"provider,omitempty"`
	Model      string            `json:"model,omitempty"`
	StartedAt  int64             `json:"startedAt,omitempty"`
	FinishedAt int64             `json:"finishedAt,omitempty"`
	DurationMs int64             `json:"durationMs,omitempty"`
	Usage      *TraceUsage       `json:"usage,omitempty"`
	HookTrace  *TraceHookTrace   `json:"hookTrace,omitempty"`
	Request    *TraceRequestMeta `json:"request,omitempty"`
}

// IsPersistedTraceSource 报告 source 是否属于写入 trace_events 旁路表的轻量运行元数据来源。
// user / context / thinking / assistant / tool-call / tool-result 已存在 records 原件，绝不重复落盘。
func IsPersistedTraceSource(source string) bool {
	switch source {
	case "system", "request", "retry", "hook", "approval", "compaction", "lifecycle", "notice":
		return true
	default:
		return false
	}
}

// AppendTraceEvent 将单条轻量运行旁路事件原子写入 trace_events 表并返回分配的会话单调序号。
// 当 source 属于 records 已有正文类别、会话不存在或 system 提示词与本会话上一条完全相同时跳过写入并返回 stored=false。
func (s *Store) AppendTraceEvent(ctx context.Context, ev TraceEvent) (int64, bool, error) {
	if s == nil || s.eng == nil {
		return 0, false, sqlitedb.ErrClosed
	}
	sid := strings.TrimSpace(ev.SessionID)
	src := strings.TrimSpace(ev.Source)
	if sid == "" || !IsPersistedTraceSource(src) {
		return 0, false, nil
	}
	bodyRaw, err := json.Marshal(storedTraceBody{
		Summary:    ev.Summary,
		Detail:     ev.Detail,
		Input:      ev.Input,
		ToolName:   ev.ToolName,
		Provider:   ev.Provider,
		Model:      ev.Model,
		StartedAt:  ev.StartedAt,
		FinishedAt: ev.FinishedAt,
		DurationMs: ev.DurationMs,
		Usage:      ev.Usage,
		HookTrace:  ev.HookTrace,
		Request:    ev.Request,
	})
	if err != nil {
		return 0, false, err
	}

	at := ev.At
	if at <= 0 {
		at = time.Now().UnixMilli()
	}

	var (
		assignedSeq int64
		stored      bool
	)
	err = s.eng.ExecWrite(ctx, func(rw *sqlitedb.DB) error {
		existsRows, qErr := rw.Query(ctx, "SELECT 1 FROM sessions WHERE id = ? LIMIT 1", sid)
		if qErr != nil || len(existsRows.Values) == 0 {
			return qErr
		}
		if src == "system" && ev.Input != "" {
			prevRows, pErr := rw.Query(
				ctx,
				"SELECT body FROM trace_events WHERE session_id = ? AND source = 'system' ORDER BY seq DESC LIMIT 1",
				sid,
			)
			if pErr == nil && len(prevRows.Values) > 0 {
				var prevBody storedTraceBody
				if json.Unmarshal([]byte(sqlitedb.RowOf(prevRows.Values[0]).String(0)), &prevBody) == nil && prevBody.Input == ev.Input {
					return nil
				}
			}
		}

		recordSeq := -1
		if ev.RecordSeq != nil {
			recordSeq = *ev.RecordSeq
		} else {
			maxRecRows, rErr := rw.Query(ctx, "SELECT COALESCE(MAX(seq), -1) FROM records WHERE session_id = ?", sid)
			if rErr != nil {
				return rErr
			}
			if len(maxRecRows.Values) > 0 {
				recordSeq = sqlitedb.RowOf(maxRecRows.Values[0]).Int(0)
			}
		}

		var nextSeq int64 = 1
		maxSeqRows, sErr := rw.Query(ctx, "SELECT COALESCE(MAX(seq), 0) FROM trace_events WHERE session_id = ?", sid)
		if sErr != nil {
			return sErr
		}
		if len(maxSeqRows.Values) > 0 {
			nextSeq = sqlitedb.RowOf(maxSeqRows.Values[0]).Int64(0) + 1
		}

		stmt := sqlitedb.Statement{
			SQL: `INSERT INTO trace_events
				(session_id, seq, turn, record_seq, at, engine_id, source, status, call_id, request_id, body)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			Args: []any{
				sid,
				nextSeq,
				max(0, ev.Turn),
				recordSeq,
				at,
				strings.TrimSpace(ev.EngineID),
				src,
				strings.TrimSpace(ev.Status),
				strings.TrimSpace(ev.CallID),
				strings.TrimSpace(ev.RequestID),
				string(bodyRaw),
			},
		}
		if _, txErr := rw.Transaction(ctx, []sqlitedb.Statement{stmt}); txErr != nil {
			return txErr
		}
		assignedSeq = nextSeq
		stored = true
		return nil
	})
	return assignedSeq, stored, err
}

// ListRawTraceEvents 经只读 WAL 句柄按 seq 正序返回指定会话持久化的全部原始旁路事件。
func (s *Store) ListRawTraceEvents(ctx context.Context, sessionID string) ([]TraceEvent, error) {
	if s == nil || s.eng == nil {
		return nil, sqlitedb.ErrClosed
	}
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return nil, nil
	}
	var out []TraceEvent
	err := s.eng.QueryRO(ctx, func(ro *sqlitedb.DB) error {
		var qErr error
		out, qErr = listRawTraceEventsOn(ctx, ro, sid)
		return qErr
	})
	return out, err
}

func listRawTraceEventsOn(ctx context.Context, db *sqlitedb.DB, sessionID string) ([]TraceEvent, error) {
	rows, err := db.Query(
		ctx,
		`SELECT seq, turn, record_seq, at, engine_id, source, status, call_id, request_id, body
		 FROM trace_events WHERE session_id = ? ORDER BY seq ASC`,
		sessionID,
	)
	if err != nil {
		return nil, err
	}
	out := make([]TraceEvent, 0, len(rows.Values))
	for _, r := range rows.Values {
		row := sqlitedb.RowOf(r)
		var body storedTraceBody
		_ = json.Unmarshal([]byte(row.String(9)), &body)
		recSeq := row.Int(2)
		out = append(out, TraceEvent{
			Seq:        row.Int64(0),
			SessionID:  sessionID,
			Turn:       row.Int(1),
			RecordSeq:  &recSeq,
			At:         row.Int64(3),
			EngineID:   row.String(4),
			Source:     row.String(5),
			Status:     row.String(6),
			CallID:     row.String(7),
			RequestID:  row.String(8),
			Summary:    body.Summary,
			Detail:     body.Detail,
			Input:      body.Input,
			ToolName:   body.ToolName,
			Provider:   body.Provider,
			Model:      body.Model,
			StartedAt:  body.StartedAt,
			FinishedAt: body.FinishedAt,
			DurationMs: body.DurationMs,
			Usage:      body.Usage,
			HookTrace:  body.HookTrace,
			Request:    body.Request,
		})
	}
	return out, nil
}

func buildForkTraceEventStatementsOn(
	ctx context.Context,
	rw *sqlitedb.DB,
	srcSessionID, dstSessionID string,
	throughSeq int,
	seqMap map[int]int,
) ([]sqlitedb.Statement, error) {
	rows, err := rw.Query(
		ctx,
		`SELECT seq, turn, record_seq, at, engine_id, source, status, call_id, request_id, body
		 FROM trace_events WHERE session_id = ? AND record_seq <= ? ORDER BY seq ASC`,
		srcSessionID, throughSeq,
	)
	if err != nil || len(rows.Values) == 0 {
		return nil, err
	}
	stmts := make([]sqlitedb.Statement, 0, len(rows.Values))
	for i, r := range rows.Values {
		row := sqlitedb.RowOf(r)
		oldRecSeq := row.Int(2)
		newRecSeq := oldRecSeq
		if mapped, ok := seqMap[oldRecSeq]; ok {
			newRecSeq = mapped
		}
		stmts = append(stmts, sqlitedb.Statement{
			SQL: `INSERT INTO trace_events
				(session_id, seq, turn, record_seq, at, engine_id, source, status, call_id, request_id, body)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			Args: []any{
				dstSessionID,
				int64(i + 1),
				row.Int(1),
				newRecSeq,
				row.Int64(3),
				row.String(4),
				row.String(5),
				row.String(6),
				row.String(7),
				row.String(8),
				row.String(9),
			},
		})
	}
	return stmts, nil
}
