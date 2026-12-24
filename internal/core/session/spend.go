// spend.go 实现独立无外键的 spend 费用与用量账本（完整 34 列可空字段、无锁只读统计、根会话归约与标准化缓存归因枚举）。
package session

import (
	"context"
	"fmt"
	"strings"
	"time"

	"plume/internal/infra/locales"
	"plume/internal/infra/storage/sqlitedb"
)

// MinStreamMS 为计入有效吐字速度（stream_ms）的最小流式时长阈值（毫秒）。
const MinStreamMS int64 = 100

// CacheMissCause 枚举 spend 账本 miss_cause 列的 8 类汇总缓存未命中原因。
type CacheMissCause string

// MissCauseTools 等常量枚举 spend 账本表统计口径下的 8 类缓存未命中归因分类。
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

// SegmentLayer 标识上下文前缀段的逻辑分层（对齐 S0–S3 系统前缀、工具目录与对话历史分层）。
type SegmentLayer string

// SegmentLayerCharter 等常量枚举前缀分段的标准逻辑层级。
const (
	SegmentLayerCharter   SegmentLayer = "S0_charter"
	SegmentLayerPersona   SegmentLayer = "S1_persona_role"
	SegmentLayerWorkspace SegmentLayer = "S2_workspace_project"
	SegmentLayerKnowledge SegmentLayer = "S3_knowledge_index"
	SegmentLayerTools     SegmentLayer = "tools"
	SegmentLayerHistory   SegmentLayer = "H1_history"
)

// SegmentCategory 标识前缀语义段的归因分类，用于将首个分叉段映射至细粒度缓存失效原因。
type SegmentCategory string

// SegmentCategoryCharter 等常量枚举前缀语义段的标准化归因分类。
const (
	SegmentCategoryCharter   SegmentCategory = "charter"
	SegmentCategoryPersona   SegmentCategory = "persona"
	SegmentCategoryRole      SegmentCategory = "role"
	SegmentCategoryWorkspace SegmentCategory = "workspace"
	SegmentCategoryMemory    SegmentCategory = "memory"
	SegmentCategoryPrivacy   SegmentCategory = "privacy"
	SegmentCategorySkills    SegmentCategory = "skills"
	SegmentCategoryPlugin    SegmentCategory = "plugin"
	SegmentCategoryTools     SegmentCategory = "tools"
	SegmentCategoryHistory   SegmentCategory = "history"
	SegmentCategoryPrompt    SegmentCategory = "prompt"
)

// SegmentFingerprint 保存单个语义段的无明文指纹摘要（仅包含段 ID、分层、分类、内容摘要与字符数）。
type SegmentFingerprint struct {
	ID          string          `json:"id"`
	Layer       SegmentLayer    `json:"layer"`
	Category    SegmentCategory `json:"category"`
	ContentHash string          `json:"contentHash"`
	Runes       int             `json:"runes,omitempty"`
}

// CacheAttributionCause 枚举标准化细粒度缓存失效归因原因码（供 SpendPrefixTracker 与 trace_events 共用）。
type CacheAttributionCause string

// AttrCausePersonaChanged 等常量定义细粒度缓存失效原因码；
// 无缓存报表的外部 CLI 或模型供应商统一诚实标为 AttrCauseProviderUnknown。
const (
	AttrCausePersonaChanged     CacheAttributionCause = "persona_changed"
	AttrCauseRoleChanged        CacheAttributionCause = "role_changed"
	AttrCauseWorkspaceChanged   CacheAttributionCause = "workspace_changed"
	AttrCausePrivacyRevoked     CacheAttributionCause = "privacy_revoked"
	AttrCauseToolCatalogChanged CacheAttributionCause = "tool_catalog_changed"
	AttrCausePromptChanged      CacheAttributionCause = "prompt_changed"
	AttrCauseHistoryRewritten   CacheAttributionCause = "history_rewritten"
	AttrCauseCompaction         CacheAttributionCause = "compaction"
	AttrCauseModelChanged       CacheAttributionCause = "model_changed"
	AttrCauseRewind             CacheAttributionCause = "rewind"
	AttrCauseProviderEviction   CacheAttributionCause = "provider_eviction"
	AttrCauseProviderUnknown    CacheAttributionCause = "provider_unknown"
)

// SpendMissCause 将细粒度归因原因码确定性归约到 spend.miss_cause 表的 8 类汇总统计口径。
func (c CacheAttributionCause) SpendMissCause() CacheMissCause {
	switch c {
	case AttrCauseModelChanged:
		return MissCauseModel
	case AttrCauseCompaction:
		return MissCauseCompaction
	case AttrCauseRewind:
		return MissCauseRewind
	case AttrCauseToolCatalogChanged:
		return MissCauseTools
	case AttrCausePersonaChanged, AttrCauseRoleChanged, AttrCauseWorkspaceChanged, AttrCausePrivacyRevoked, AttrCausePromptChanged:
		return MissCausePrompt
	case AttrCauseHistoryRewritten:
		return MissCauseRewrite
	case AttrCauseProviderEviction:
		return MissCauseProvider
	default:
		return MissCauseUnknown
	}
}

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
	if rec.Timestamp == 0 {
		rec.Timestamp = time.Now().UnixMilli()
	}
	var lastID int64
	err := s.eng.ExecWrite(ctx, func(rw *sqlitedb.DB) error {
		res, err := rw.Execute(ctx, insertSpendSQL, spendArgs(rec)...)
		if err != nil {
			return fmt.Errorf("session: record spend: %w", err)
		}
		lastID = res.LastInsertID
		return nil
	})
	if err != nil {
		return 0, err
	}
	return lastID, nil
}

// ListSpend 经无锁只读 WAL 句柄返回指定会话的全部账本记录（按 id 升序）。
func (s *Store) ListSpend(ctx context.Context, sessionID string) ([]SpendRecord, error) {
	rows, err := s.eng.QueryRowsRO(ctx, "SELECT "+selectSpendColumns+" FROM spend WHERE session_id = ? ORDER BY id ASC", sessionID)
	if err != nil {
		return nil, fmt.Errorf("session: list spend: %w", err)
	}
	return scanSpendRows(rows.Values), nil
}

func listSpendOn(ctx context.Context, db *sqlitedb.DB, sessionID string) ([]SpendRecord, error) {
	rows, err := db.Query(ctx, "SELECT "+selectSpendColumns+" FROM spend WHERE session_id = ? ORDER BY id ASC", sessionID)
	if err != nil {
		return nil, fmt.Errorf("session: list spend: %w", err)
	}
	return scanSpendRows(rows.Values), nil
}

// QuerySpend 经无锁只读 WAL 句柄按时间区间 [fromMs, toMs] 查询全库账本记录（包含已删除会话与无 session_id 的调用）。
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
	rows, err := s.eng.QueryRowsRO(ctx, query, args...)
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

// UsageHourly 经无锁只读 WAL 句柄按小时桶聚合指定时间区间内的全库用量与花费（向下取整，兼容任意正负时间戳）。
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
	rows, err := s.eng.QueryRowsRO(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("session: query hourly usage: %w", err)
	}
	out := make([]HourlyUsageBucket, 0, len(rows.Values))
	for _, r := range rows.Values {
		row := sqlitedb.RowOf(r)
		if row.Len() < 7 {
			continue
		}
		out = append(out, HourlyUsageBucket{
			HourStartMs: row.Int64(0),
			Entries:     row.Int(1),
			TotalCost:   row.Float64(2),
			Usage: Usage{
				Input:      row.Int(3),
				Output:     row.Int(4),
				CacheRead:  row.Int(5),
				CacheWrite: row.Int(6),
			},
		})
	}
	return out, nil
}

// RootSessionID 经无锁只读 WAL 句柄沿 sessions.parent_id 向上归约到顶层会话 ID，用于将真子会话计费归入顶层会话；
// 顶层 SpawnedFrom 与普通 ForkedFrom 会话均返回自身 ID。
func (s *Store) RootSessionID(ctx context.Context, id string) (string, error) {
	cur := strings.TrimSpace(id)
	if cur == "" {
		return "", nil
	}
	err := s.eng.QueryRO(ctx, func(ro *sqlitedb.DB) error {
		visited := map[string]bool{cur: true}
		for depth := 0; depth < 16; depth++ {
			rows, err := ro.Query(ctx, "SELECT parent_id FROM sessions WHERE id = ?", cur)
			if err != nil {
				return locales.Wrap(locales.SessionErrRead(cur, err.Error()), err)
			}
			if len(rows.Values) == 0 {
				return nil
			}
			parent := strings.TrimSpace(sqlitedb.RowOf(rows.Values[0]).String(0))
			if parent == "" || visited[parent] {
				return nil
			}
			visited[parent] = true
			cur = parent
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	return cur, nil
}

func spendArgs(rec SpendRecord) []any {
	var sid any
	if rec.SessionID != "" {
		sid = rec.SessionID
	}
	priced := boolToInt(rec.Priced)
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
	for _, r := range rows {
		row := sqlitedb.RowOf(r)
		if row.Len() < 34 {
			continue
		}
		out = append(out, SpendRecord{
			ID:            row.Int64(0),
			SessionID:     row.String(1),
			Timestamp:     row.Int64(2),
			Provider:      row.String(3),
			Model:         row.String(4),
			Input:         row.Int(5),
			Output:        row.Int(6),
			CacheRead:     row.Int(7),
			CacheWrite:    row.Int(8),
			Cost:          row.Float64(9),
			Priced:        row.Bool(10),
			AttemptOutput: row.Int(11),
			StreamMS:      row.Int64Ptr(12),
			FirstTokenMS:  row.Int64Ptr(13),
			DurationMS:    row.Int64Ptr(14),
			ThinkingMS:    row.Int64Ptr(15),
			Prompt:        row.IntPtr(16),
			Parts: SpendParts{
				System:         row.Float64Ptr(17),
				Instructions:   row.Float64Ptr(18),
				Skills:         row.Float64Ptr(19),
				ToolDefs:       row.Float64Ptr(20),
				User:           row.Float64Ptr(21),
				Injected:       row.Float64Ptr(22),
				Assistant:      row.Float64Ptr(23),
				ToolResults:    row.Float64Ptr(24),
				OutputThinking: row.Float64Ptr(25),
				OutputReply:    row.Float64Ptr(26),
			},
			Turns:      row.IntPtr(27),
			Tools:      row.IntPtr(28),
			ToolErrors: row.IntPtr(29),
			ToolMS:     row.Int64Ptr(30),
			MissTokens: row.IntPtr(31),
			MissCost:   row.Float64Ptr(32),
			MissCause:  scanOptCause(row.Raw(33)),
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

func scanOptCause(v any) *CacheMissCause {
	s, ok := v.(string)
	if !ok || s == "" {
		return nil
	}
	c := CacheMissCause(s)
	return &c
}
