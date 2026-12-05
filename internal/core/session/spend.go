// spend.go 实现独立无外键的 spend 费用与用量账本（完整 34 列可空字段、按会话与小时桶统计）。
package session

import (
	"context"
	"fmt"
	"strings"
	"time"

	"plume/internal/infra/locales"
)

// MinStreamMS 为计入有效吐字速度（stream_ms）的最小流式时长阈值（毫秒）。
const MinStreamMS int64 = 100

// CacheMissCause 枚举缓存前缀未命中原因（与旧版 spend.miss_cause 保持一致）。
type CacheMissCause string

const (
	MissCauseTools      CacheMissCause = "tools"
	MissCausePrompt     CacheMissCause = "prompt"
	MissCauseRewrite    CacheMissCause = "rewrite"
	MissCauseProvider   CacheMissCause = "provider"
	MissCauseUnknown    CacheMissCause = "unknown"
	MissCauseCompaction CacheMissCause = "compaction"
	MissCauseRewind     CacheMissCause = "rewind"
	MissCauseModel      CacheMissCause = "model"
)

// SpendParts 保存主请求提示词与输出各来源的 token 分摊估算（10 个可空列）。
type SpendParts struct {
	System         *float64
	Instructions   *float64
	Skills         *float64
	ToolDefs       *float64
	User           *float64
	Injected       *float64
	Assistant      *float64
	ToolResults    *float64
	OutputThinking *float64
	OutputReply    *float64
}

// SpendRecord 对应 spend 表的完整 34 列记录（无外键约束，删会话不删账本，非会话调用 SessionID 为空存 NULL）。
type SpendRecord struct {
	ID            int64
	SessionID     string
	Timestamp     int64
	Provider      string
	Model         string
	Input         int
	Output        int
	CacheRead     int
	CacheWrite    int
	Cost          float64
	Priced        bool
	AttemptOutput int
	StreamMS      *int64
	FirstTokenMS  *int64
	DurationMS    *int64
	ThinkingMS    *int64
	Prompt        *int
	Parts         SpendParts
	Turns         *int
	Tools         *int
	ToolErrors    *int
	ToolMS        *int64
	MissTokens    *int
	MissCost      *float64
	MissCause     *CacheMissCause
}

// SpendSummary 汇总单个会话或时间区间内的账本费用与用量统计。
type SpendSummary struct {
	Entries       int
	TotalCost     float64
	UnpricedCount int
	Usage         Usage
	ByModel       map[string]Usage
}

// HourlyUsageBucket 按 UTC 小时桶汇总全局 token 用量与花费（供使用统计图表直接消费）。
type HourlyUsageBucket struct {
	HourStartMs int64
	Entries     int
	TotalCost   float64
	Usage       Usage
}

const insertSpendSQL = `INSERT INTO spend (
	session_id, ts, provider, model, input, output, cache_read, cache_write,
	cost, priced, attempt_output, stream_ms, first_token_ms, duration_ms, thinking_ms,
	prompt, part_system, part_instructions, part_skills, part_tool_defs,
	part_user, part_injected, part_assistant, part_tool_results,
	part_output_thinking, part_output_reply,
	turns, tools, tool_errors, tool_ms, miss_tokens, miss_cost, miss_cause
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`

const selectSpendColumns = `id, session_id, ts, provider, model, input, output, cache_read, cache_write,
	cost, priced, attempt_output, stream_ms, first_token_ms, duration_ms, thinking_ms,
	prompt, part_system, part_instructions, part_skills, part_tool_defs,
	part_user, part_injected, part_assistant, part_tool_results,
	part_output_thinking, part_output_reply,
	turns, tools, tool_errors, tool_ms, miss_tokens, miss_cost, miss_cause`

// RecordSpend 追加一条账本记录至 spend 表；删除会话或截断消息均不影响已写入账本。
func (s *Store) RecordSpend(ctx context.Context, rec SpendRecord) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if rec.Timestamp == 0 {
		rec.Timestamp = time.Now().UnixMilli()
	}
	res, err := s.db.Execute(ctx, insertSpendSQL, spendArgs(rec)...)
	if err != nil {
		return 0, fmt.Errorf("session: record spend: %w", err)
	}
	s.maybeCheckpointWALLocked(ctx)
	return res.LastInsertID, nil
}

// ListSpend 返回指定会话的全部账本记录（按 id 升序）。
func (s *Store) ListSpend(ctx context.Context, sessionID string) ([]SpendRecord, error) {
	rows, err := s.db.Query(ctx, "SELECT "+selectSpendColumns+" FROM spend WHERE session_id = ? ORDER BY id ASC", sessionID)
	if err != nil {
		return nil, fmt.Errorf("session: list spend: %w", err)
	}
	return scanSpendRows(rows.Values), nil
}

// QuerySpend 按时间区间 [fromMs, toMs] 查询全库账本记录（包含已删除会话与无 session_id 的插件/标题调用）。
// 若 fromMs <= 0 表示不限下界；若 toMs <= 0 表示不限上界。
func (s *Store) QuerySpend(ctx context.Context, fromMs, toMs int64) ([]SpendRecord, error) {
	query := "SELECT " + selectSpendColumns + " FROM spend WHERE 1=1"
	var args []any
	if fromMs > 0 {
		query += " AND ts >= ?"
		args = append(args, fromMs)
	}
	if toMs > 0 {
		query += " AND ts <= ?"
		args = append(args, toMs)
	}
	query += " ORDER BY ts ASC, id ASC"
	rows, err := s.db.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("session: query spend: %w", err)
	}
	return scanSpendRows(rows.Values), nil
}

// SessionSpend 汇总单个会话的账本总费用、未定价条目数与按模型分桶用量。
func (s *Store) SessionSpend(ctx context.Context, sessionID string) (SpendSummary, error) {
	recs, err := s.ListSpend(ctx, sessionID)
	if err != nil {
		return SpendSummary{}, err
	}
	summary := SpendSummary{ByModel: make(map[string]Usage)}
	for _, r := range recs {
		summary.Entries++
		summary.TotalCost += r.Cost
		if !r.Priced {
			summary.UnpricedCount++
		}
		summary.Usage.Input += r.Input
		summary.Usage.Output += r.Output
		summary.Usage.CacheRead += r.CacheRead
		summary.Usage.CacheWrite += r.CacheWrite
		key := strings.TrimSpace(r.Model)
		if prov := strings.TrimSpace(r.Provider); prov != "" && key != "" && !strings.Contains(key, "/") {
			key = prov + "/" + key
		}
		cur := summary.ByModel[key]
		cur.Input += r.Input
		cur.Output += r.Output
		cur.CacheRead += r.CacheRead
		cur.CacheWrite += r.CacheWrite
		summary.ByModel[key] = cur
	}
	return summary, nil
}

// UsageHourly 按小时桶聚合指定时间区间内的全库用量与花费（向下取整，兼容任意正负时间戳）。
func (s *Store) UsageHourly(ctx context.Context, fromMs, toMs int64) ([]HourlyUsageBucket, error) {
	query := `SELECT
		CASE WHEN ts >= 0 THEN (ts / 3600000) * 3600000
		     ELSE ((ts - 3599999) / 3600000) * 3600000 END AS bucket,
		COUNT(*), COALESCE(SUM(cost), 0),
		COALESCE(SUM(input), 0), COALESCE(SUM(output), 0), COALESCE(SUM(cache_read), 0), COALESCE(SUM(cache_write), 0)
		FROM spend WHERE 1=1`
	var args []any
	if fromMs > 0 {
		query += " AND ts >= ?"
		args = append(args, fromMs)
	}
	if toMs > 0 {
		query += " AND ts <= ?"
		args = append(args, toMs)
	}
	query += " GROUP BY bucket ORDER BY bucket ASC"
	rows, err := s.db.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("session: query hourly usage: %w", err)
	}
	out := make([]HourlyUsageBucket, 0, len(rows.Values))
	for _, row := range rows.Values {
		if len(row) < 7 {
			continue
		}
		out = append(out, HourlyUsageBucket{
			HourStartMs: asInt64(row[0]),
			Entries:     asInt(row[1]),
			TotalCost:   asFloat64(row[2]),
			Usage: Usage{
				Input:      asInt(row[3]),
				Output:     asInt(row[4]),
				CacheRead:  asInt(row[5]),
				CacheWrite: asInt(row[6]),
			},
		})
	}
	return out, nil
}

// RootSessionID 沿 sessions.parent_id 向上归约到顶层会话 ID，用于将真子会话计费归入顶层会话；
// 顶层 SpawnedFrom 与普通 ForkedFrom 会话均返回自身 ID。
func (s *Store) RootSessionID(ctx context.Context, id string) (string, error) {
	cur := strings.TrimSpace(id)
	if cur == "" {
		return "", nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	visited := map[string]bool{cur: true}
	for depth := 0; depth < 16; depth++ {
		rows, err := s.db.Query(ctx, "SELECT parent_id FROM sessions WHERE id = ?", cur)
		if err != nil {
			return "", locales.Wrap(locales.SessionErrRead(cur, err.Error()), err)
		}
		if len(rows.Values) == 0 || len(rows.Values[0]) == 0 {
			return cur, nil
		}
		parent, _ := rows.Values[0][0].(string)
		parent = strings.TrimSpace(parent)
		if parent == "" || visited[parent] {
			return cur, nil
		}
		visited[parent] = true
		cur = parent
	}
	return cur, nil
}

func spendArgs(rec SpendRecord) []any {
	var sid any
	if rec.SessionID != "" {
		sid = rec.SessionID
	}
	priced := 0
	if rec.Priced {
		priced = 1
	}
	var streamMS any
	if rec.StreamMS != nil && *rec.StreamMS >= MinStreamMS {
		streamMS = *rec.StreamMS
	}
	var missCause any
	if rec.MissCause != nil && *rec.MissCause != "" {
		missCause = string(*rec.MissCause)
	}
	return []any{
		sid, rec.Timestamp, rec.Provider, rec.Model,
		rec.Input, rec.Output, rec.CacheRead, rec.CacheWrite,
		rec.Cost, priced, rec.AttemptOutput,
		streamMS, optInt64(rec.FirstTokenMS), optInt64(rec.DurationMS), optInt64(rec.ThinkingMS),
		optInt(rec.Prompt),
		optFloat64(rec.Parts.System), optFloat64(rec.Parts.Instructions),
		optFloat64(rec.Parts.Skills), optFloat64(rec.Parts.ToolDefs),
		optFloat64(rec.Parts.User), optFloat64(rec.Parts.Injected),
		optFloat64(rec.Parts.Assistant), optFloat64(rec.Parts.ToolResults),
		optFloat64(rec.Parts.OutputThinking), optFloat64(rec.Parts.OutputReply),
		optInt(rec.Turns), optInt(rec.Tools), optInt(rec.ToolErrors), optInt64(rec.ToolMS),
		optInt(rec.MissTokens), optFloat64(rec.MissCost), missCause,
	}
}

func scanSpendRows(rows [][]any) []SpendRecord {
	out := make([]SpendRecord, 0, len(rows))
	for _, row := range rows {
		if len(row) < 34 {
			continue
		}
		sid, _ := row[1].(string)
		prov, _ := row[3].(string)
		model, _ := row[4].(string)
		out = append(out, SpendRecord{
			ID:            asInt64(row[0]),
			SessionID:     sid,
			Timestamp:     asInt64(row[2]),
			Provider:      prov,
			Model:         model,
			Input:         asInt(row[5]),
			Output:        asInt(row[6]),
			CacheRead:     asInt(row[7]),
			CacheWrite:    asInt(row[8]),
			Cost:          asFloat64(row[9]),
			Priced:        asInt(row[10]) != 0,
			AttemptOutput: asInt(row[11]),
			StreamMS:      scanOptInt64(row[12]),
			FirstTokenMS:  scanOptInt64(row[13]),
			DurationMS:    scanOptInt64(row[14]),
			ThinkingMS:    scanOptInt64(row[15]),
			Prompt:        scanOptInt(row[16]),
			Parts: SpendParts{
				System:         scanOptFloat64(row[17]),
				Instructions:   scanOptFloat64(row[18]),
				Skills:         scanOptFloat64(row[19]),
				ToolDefs:       scanOptFloat64(row[20]),
				User:           scanOptFloat64(row[21]),
				Injected:       scanOptFloat64(row[22]),
				Assistant:      scanOptFloat64(row[23]),
				ToolResults:    scanOptFloat64(row[24]),
				OutputThinking: scanOptFloat64(row[25]),
				OutputReply:    scanOptFloat64(row[26]),
			},
			Turns:      scanOptInt(row[27]),
			Tools:      scanOptInt(row[28]),
			ToolErrors: scanOptInt(row[29]),
			ToolMS:     scanOptInt64(row[30]),
			MissTokens: scanOptInt(row[31]),
			MissCost:   scanOptFloat64(row[32]),
			MissCause:  scanOptCause(row[33]),
		})
	}
	return out
}

func optInt(p *int) any {
	if p == nil {
		return nil
	}
	return *p
}

func optInt64(p *int64) any {
	if p == nil {
		return nil
	}
	return *p
}

func optFloat64(p *float64) any {
	if p == nil {
		return nil
	}
	return *p
}

func scanOptInt(v any) *int {
	if v == nil {
		return nil
	}
	n := asInt(v)
	return &n
}

func scanOptInt64(v any) *int64 {
	if v == nil {
		return nil
	}
	n := asInt64(v)
	return &n
}

func scanOptFloat64(v any) *float64 {
	if v == nil {
		return nil
	}
	f := asFloat64(v)
	return &f
}

func scanOptCause(v any) *CacheMissCause {
	s, ok := v.(string)
	if !ok || s == "" {
		return nil
	}
	c := CacheMissCause(s)
	return &c
}
