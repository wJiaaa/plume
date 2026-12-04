// context.go 管理 sessions.context 列的持久化读写（Prompt 冻结快照、上下文压缩记录与估算分段）及撤回/分叉裁剪。
package session

import (
	"context"
	"encoding/json"
	"strings"

	"plume/internal/core/llm"
	"plume/internal/infra/locales"
)

// TurnStopReason 标识一轮对话结束的精确原因，供停机恢复条（ResumeRow）与诊断使用。
type TurnStopReason string

const (
	StopReasonDone        TurnStopReason = "done"
	StopReasonAborted     TurnStopReason = "aborted"
	StopReasonError       TurnStopReason = "error"
	StopReasonMaxTurns    TurnStopReason = "max_turns"
	StopReasonStalled     TurnStopReason = "stalled"
	StopReasonInterrupted TurnStopReason = "interrupted"
)

// TurnStop 持久化最近一轮对话的停下原因与可选错误说明。
type TurnStop struct {
	Reason TurnStopReason `json:"reason"`
	Error  string         `json:"error,omitempty"`
}

// MemoryFileToken 记录单份项目指令或记忆文件在上下文中的字符与 token 估算。
type MemoryFileToken struct {
	Path   string `json:"path"`
	Kind   string `json:"kind"` // "conventions" | "memory"
	Chars  int    `json:"chars"`
	Tokens int    `json:"tokens"`
}

// ContextEstimate 持久化最近一次主请求各组成段落的 token 估算，供重开应用后立即展示多色用量条。
type ContextEstimate struct {
	SystemPrompt int               `json:"systemPrompt,omitempty"`
	Conventions  int               `json:"conventions,omitempty"`
	Memory       int               `json:"memory,omitempty"`
	Tools        int               `json:"tools,omitempty"`
	MCPTools     int               `json:"mcpTools,omitempty"`
	Skills       int               `json:"skills,omitempty"`
	Messages     int               `json:"messages,omitempty"`
	Overhead     int               `json:"overhead,omitempty"`
	MemoryFiles  []MemoryFileToken `json:"memoryFiles,omitempty"`
	At           int64             `json:"at,omitempty"`
	Compacted    bool              `json:"compacted,omitempty"`
}

// CompactionEntry 记录一次已生效的上下文压缩边界与替换头部消息。
type CompactionEntry struct {
	At              int64         `json:"at"`
	KeptFrom        int           `json:"keptFrom"`
	KeptStamp       int64         `json:"keptStamp"`
	RetiredCount    int           `json:"retiredCount"`
	Head            []llm.Message `json:"head"`
	Via             string        `json:"via,omitempty"` // "fork" | "independent" | "fallback" | "dropped"
	Summary         string        `json:"summary,omitempty"`
	ReadFiles       []string      `json:"readFiles,omitempty"`
	WrittenFiles    []string      `json:"writtenFiles,omitempty"`
	PreviousHeadLen int           `json:"previousHeadLen,omitempty"`
}

// CompactionRun 记录展示在转录流中的压缩执行状态行。
type CompactionRun struct {
	ID         string `json:"id"`
	At         int64  `json:"at"`
	AfterSeq   int    `json:"afterSeq"`
	AfterStamp int64  `json:"afterStamp,omitempty"`
	Manual     bool   `json:"manual,omitempty"`
	Note       string `json:"note,omitempty"`
	Status     string `json:"status"` // "running" | "done" | "failed" | "cancelled"
	Via        string `json:"via,omitempty"`
	Code       string `json:"code,omitempty"`
	Error      string `json:"error,omitempty"`
	BeforeMsgs int    `json:"beforeMsgs,omitempty"`
	AfterMsgs  int    `json:"afterMsgs,omitempty"`
	Retries    int    `json:"retries,omitempty"`
}

// ContextRecord 对应 sessions.context 列内的统一 JSON 结构，同时承载 Prompt 冻结、停机原因与上下文压缩状态。
type ContextRecord struct {
	Prompt      json.RawMessage     `json:"prompt,omitempty"`
	Stop        *TurnStop           `json:"stop,omitempty"`
	Compactions []CompactionEntry   `json:"compactions,omitempty"`
	Withheld    []string            `json:"withheld,omitempty"`
	Views       map[string][]string `json:"views,omitempty"`
	ViewsAt     int64               `json:"viewsAt,omitempty"`
	Runs        []CompactionRun     `json:"runs,omitempty"`
	Estimate    *ContextEstimate    `json:"estimate,omitempty"`
}

// IsEmpty 报告上下文记录是否不含任何需要落盘的数据。
func (r ContextRecord) IsEmpty() bool {
	return len(r.Prompt) == 0 &&
		r.Stop == nil &&
		len(r.Compactions) == 0 &&
		len(r.Withheld) == 0 &&
		len(r.Views) == 0 &&
		len(r.Runs) == 0 &&
		r.Estimate == nil
}

// Context 读取会话的 sessions.context 记录；为空或损坏时安全回退空记录。
func (s *Store) Context(ctx context.Context, sessionID string) (ContextRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	raw, err := s.readContextRawLocked(ctx, sessionID)
	if err != nil {
		return ContextRecord{}, err
	}
	return parseContextRecord(raw), nil
}

// SaveContext 将更新后的上下文记录原子写回 sessions.context 列。
func (s *Store) SaveContext(ctx context.Context, sessionID string, rec ContextRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.saveContextLocked(ctx, sessionID, rec)
}

// UpdateContext 在持有 Store 互斥锁的前提下原子读取、修改并写回 sessions.context，杜绝多协程并发覆盖局部字段。
func (s *Store) UpdateContext(ctx context.Context, sessionID string, mutate func(*ContextRecord)) error {
	if mutate == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	raw, err := s.readContextRawLocked(ctx, sessionID)
	if err != nil {
		return err
	}
	rec := parseContextRecord(raw)
	mutate(&rec)
	return s.saveContextLocked(ctx, sessionID, rec)
}

func (s *Store) saveContextLocked(ctx context.Context, sessionID string, rec ContextRecord) error {
	if rec.IsEmpty() {
		if _, err := s.db.Execute(ctx, "UPDATE sessions SET context = NULL WHERE id = ?", sessionID); err != nil {
			return locales.Wrap(locales.SessionErrUpdate(sessionID, err.Error()), err)
		}
		return nil
	}
	body, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	if _, err := s.db.Execute(ctx, "UPDATE sessions SET context = ? WHERE id = ?", string(body), sessionID); err != nil {
		return locales.Wrap(locales.SessionErrUpdate(sessionID, err.Error()), err)
	}
	return nil
}

// SetTurnStop 原子更新 sessions.context 中的最近一轮停机原因（传入 nil 清空）。
func (s *Store) SetTurnStop(ctx context.Context, sessionID string, stop *TurnStop) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	raw, err := s.readContextRawLocked(ctx, sessionID)
	if err != nil {
		return err
	}
	rec := parseContextRecord(raw)
	if stop == nil {
		rec.Stop = nil
	} else {
		cp := *stop
		rec.Stop = &cp
	}
	if rec.IsEmpty() {
		_, err = s.db.Execute(ctx, "UPDATE sessions SET context = NULL WHERE id = ?", sessionID)
		return err
	}
	body, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	_, err = s.db.Execute(ctx, "UPDATE sessions SET context = ? WHERE id = ?", string(body), sessionID)
	return err
}

// TurnStop 返回指定会话持久化保存的最近一轮停机原因。
func (s *Store) TurnStop(ctx context.Context, sessionID string) (*TurnStop, error) {
	rec, err := s.Context(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	if rec.Stop == nil {
		return nil, nil
	}
	cp := *rec.Stop
	return &cp, nil
}

// SettleStaleCompactionRuns 在冷启动时将所有遗留在磁盘上 status=="running" 的压缩行收敛为 cancelled。
func (s *Store) SettleStaleCompactionRuns(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.Query(ctx, "SELECT id, context FROM sessions WHERE context IS NOT NULL AND context != ''")
	if err != nil {
		return err
	}
	for _, row := range rows.Values {
		if len(row) < 2 {
			continue
		}
		sid, _ := row[0].(string)
		raw, _ := row[1].(string)
		if sid == "" || !strings.Contains(raw, `"running"`) {
			continue
		}
		rec := parseContextRecord(raw)
		changed := false
		for i := range rec.Runs {
			if rec.Runs[i].Status == "running" {
				rec.Runs[i].Status = "cancelled"
				if rec.Runs[i].Code == "" {
					rec.Runs[i].Code = "cancelled"
				}
				changed = true
			}
		}
		if !changed {
			continue
		}
		body, err := json.Marshal(rec)
		if err != nil {
			continue
		}
		_, _ = s.db.Execute(ctx, "UPDATE sessions SET context = ? WHERE id = ?", string(body), sid)
	}
	return nil
}

func (s *Store) readContextRawLocked(ctx context.Context, sessionID string) (string, error) {
	rows, err := s.db.Query(ctx, "SELECT COALESCE(context, '') FROM sessions WHERE id = ?", sessionID)
	if err != nil {
		return "", locales.Wrap(locales.SessionErrRead(sessionID, err.Error()), err)
	}
	if len(rows.Values) == 0 || len(rows.Values[0]) == 0 {
		return "", nil
	}
	raw, _ := rows.Values[0][0].(string)
	return raw, nil
}

func parseContextRecord(raw string) ContextRecord {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ContextRecord{}
	}
	var rec ContextRecord
	if err := json.Unmarshal([]byte(trimmed), &rec); err != nil {
		return ContextRecord{}
	}
	return rec
}

// KeptContextRecord 根据截断或分叉后仍存活的消息列表，裁剪指向已删除消息的压缩边界、剪枝视图、拒收列表与运行记录。
// 截断/分叉后一律清空过期的 Estimate，由视图与下次请求重新计算。
func KeptContextRecord(rec ContextRecord, remaining []llm.Message) ContextRecord {
	if len(remaining) == 0 {
		return ContextRecord{}
	}
	out := ContextRecord{
		Prompt:  rec.Prompt,
		ViewsAt: rec.ViewsAt,
	}
	// 收集存活消息中的 toolUseID 集合，用于裁剪 withheld 与 views。
	aliveTools := map[string]bool{}
	for _, m := range remaining {
		for _, part := range m.Content {
			if part.Type == "tool_result" && part.ToolUseID != "" {
				aliveTools[part.ToolUseID] = true
			}
		}
	}
	for _, entry := range rec.Compactions {
		if entry.KeptFrom >= 0 && entry.KeptFrom < len(remaining) && remaining[entry.KeptFrom].Timestamp == entry.KeptStamp {
			out.Compactions = append(out.Compactions, entry)
		}
	}
	for _, id := range rec.Withheld {
		if aliveTools[id] {
			out.Withheld = append(out.Withheld, id)
		}
	}
	if len(rec.Views) > 0 {
		for id, texts := range rec.Views {
			if aliveTools[id] {
				if out.Views == nil {
					out.Views = map[string][]string{}
				}
				out.Views[id] = texts
			}
		}
	}
	for _, run := range rec.Runs {
		if run.AfterSeq < 0 {
			out.Runs = append(out.Runs, run)
			continue
		}
		if run.AfterSeq < len(remaining) && (run.AfterStamp == 0 || remaining[run.AfterSeq].Timestamp == run.AfterStamp) {
			out.Runs = append(out.Runs, run)
		}
	}
	return out
}
