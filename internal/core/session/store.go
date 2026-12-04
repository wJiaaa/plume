// store.go 定义 SQLite 会话库 Schema、Summary/Store 生命周期与会话元数据 CRUD。
package session

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/plugins/sqlite"

	"plume/internal/core/llm"
	"plume/internal/infra/locales"
)

// mygo 的 sqlite 建表与 PRAGMA user_version 校验定义在 schema.go。

// Summary 是会话列表里的一行。
type Summary struct {
	ID             string    `json:"id"`
	Title          string    `json:"title"`
	TitleEdited    bool      `json:"titleEdited,omitempty"`
	ProjectID      string    `json:"projectId,omitempty"`
	CWD            string    `json:"cwd,omitempty"`
	ForkedFrom     string    `json:"forkedFrom,omitempty"`
	SpawnedFrom    string    `json:"spawnedFrom,omitempty"`
	Pinned         bool      `json:"pinned,omitempty"`
	Archived       bool      `json:"archived,omitempty"`
	Unread         bool      `json:"unread,omitempty"`
	Model          string    `json:"model,omitempty"`
	ThinkingEffort string    `json:"thinkingEffort,omitempty"`
	Kind           string    `json:"kind,omitempty"` // ""|"top"（顶层会话）| "subagent" | "sidechat"
	Stop           *TurnStop `json:"stop,omitempty"`
	MessageCount   int       `json:"messageCount,omitempty"`
	// CreatedAt、UpdatedAt 是 Unix 毫秒。
	CreatedAt int64 `json:"createdAt"`
	UpdatedAt int64 `json:"updatedAt"`
}

// ParentID 返回派生来源会话 ID（优先 SpawnedFrom，其次 ForkedFrom）。
func (s Summary) ParentID() string {
	if s.SpawnedFrom != "" {
		return s.SpawnedFrom
	}
	return s.ForkedFrom
}

// IsSubsession 报告会话是否为派生的子代理会话（与用户主动分叉的独立顶层会话 ForkedFrom 严格区分）。
func (s Summary) IsSubsession() bool {
	return strings.TrimSpace(s.SpawnedFrom) != "" || strings.EqualFold(strings.TrimSpace(s.Kind), "subagent")
}

// Record 是会话里带数据库序号的一条消息，用于流式更新、撤回、编辑和分叉定位。
type Record struct {
	Seq     int
	Message llm.Message
}

// QueueItem 是某个会话待发送队列里的一条消息（同时承载普通排队与步骤边界插话元数据）。
type QueueItem struct {
	ID          string               `json:"id"`
	Text        string               `json:"text"`
	Preview     string               `json:"preview,omitempty"`
	DisplayText string               `json:"displayText,omitempty"`
	Steered     bool                 `json:"steered,omitempty"`
	Origin      string               `json:"origin,omitempty"` // ""|"user"|"background"|"subagent"
	ChildID     string               `json:"childId,omitempty"`
	FromPlugin  string               `json:"fromPlugin,omitempty"`
	Attachments []llm.Content        `json:"attachments,omitempty"`
	FileRefs    []llm.FileAttachment `json:"fileRefs,omitempty"`
	CreatedAt   int64                `json:"createdAt"`
}

// Usage 汇总一组 token 用量。
type Usage struct {
	Input      int
	Output     int
	CacheRead  int
	CacheWrite int
}

// Stats 是单个会话的消息与 token 统计。
type Stats struct {
	MessageCount int
	Turns        int
	Steps        int
	Input        int
	Output       int
	CacheRead    int
	CacheWrite   int
	// Reply 汇总主会话助手回复的 token 用量，用于计算主会话缓存命中率。
	Reply Usage
	// ByModel 按模型标识汇总 token 用量，供上层按供应商/目录价格表估算费用。
	ByModel map[string]Usage
}

// Store 是一个会话库，可以在任意 goroutine 里并发使用；写操作由 mu 串行化以防丢更新与序号冲突。
type Store struct {
	mu                sync.Mutex
	db                *sqlite.DB
	path              string
	closed            bool
	drafts            *draftManager
	walThresholdBytes int64
	hookMu            sync.RWMutex
	onDeleted         []func(sessionID string)
	onTruncated       []func(sessionID string, removedToolCallIDs []string)
}

func (s *Store) Path() string {
	return s.path
}

func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	// 先阻止新增 UpdateDraft 并停止定时器，再在同锁内一次性刷盘并关库，彻底消除丢草稿窗口。
	if s.drafts != nil {
		s.drafts.markClosing()
	}
	flushErr := s.flushAllDraftsLocked(context.Background())
	s.closed = true
	if s.drafts != nil {
		s.drafts.stopAll()
	}
	closeErr := s.db.Close()
	return errors.Join(flushErr, closeErr)
}

// Create 新建一个空会话。
func (s *Store) Create(ctx context.Context) (Summary, error) {
	return s.CreateInProject(ctx, "", "")
}

// CreateInProject 新建一个绑定项目与工作目录的空会话。
func (s *Store) CreateInProject(ctx context.Context, projectID, cwd string) (Summary, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now().UnixMilli()
	summary := Summary{
		ID:        newID(),
		ProjectID: projectID,
		CWD:       cwd,
		CreatedAt: now,
		UpdatedAt: now,
	}
	body, err := json.Marshal(summary)
	if err != nil {
		return Summary{}, err
	}
	_, err = s.db.Execute(ctx, "INSERT INTO sessions (id, updated_at, summary) VALUES (?, ?, ?)", summary.ID, now, string(body))
	if err != nil {
		return Summary{}, locales.Wrap(locales.SessionErrCreate(err.Error()), err)
	}
	return summary, nil
}

// MoveToProject 将会话移入指定项目并切换工作目录，或移出项目（projectID 为空时保留原工作目录）。
func (s *Store) MoveToProject(ctx context.Context, sessionID, projectID, cwd string) (Summary, error) {
	return s.updateSummary(ctx, sessionID, func(summary *Summary) {
		summary.ProjectID = projectID
		if projectID != "" && cwd != "" {
			summary.CWD = cwd
		}
	})
}

// List 按最近更新在前返回全部会话（含已归档），并附带实际消息数。
func (s *Store) List(ctx context.Context) ([]Summary, error) {
	rows, err := s.db.Query(ctx, `
		SELECT s.id, s.updated_at, s.summary, (SELECT COUNT(*) FROM records r WHERE r.session_id = s.id)
		FROM sessions s
		ORDER BY s.updated_at DESC, s.rowid DESC
	`)
	if err != nil {
		return nil, locales.Wrap(locales.SessionErrList(err.Error()), err)
	}
	summaries := make([]Summary, 0, len(rows.Values))
	for _, row := range rows.Values {
		id, _ := row[0].(string)
		updatedAt := asInt64(row[1])
		rawSummary, _ := row[2].(string)
		var summary Summary
		if err := json.Unmarshal([]byte(rawSummary), &summary); err != nil {
			// 单条损坏摘要降级为只读占位，不拖垮整个会话列表加载。
			summary = Summary{
				ID:        id,
				Title:     locales.SessionRecordCorrupted(),
				UpdatedAt: updatedAt,
				CreatedAt: updatedAt,
			}
		}
		if summary.ID == "" {
			summary.ID = id
		}
		summary.MessageCount = asInt(row[3])
		summaries = append(summaries, summary)
	}
	return summaries, nil
}

// Rename 修改会话标题并记为手动命名，之后自动标题不再覆盖；不改变排序用的 updatedAt。
func (s *Store) Rename(ctx context.Context, sessionID, title string) (Summary, error) {
	trimmed := strings.TrimSpace(title)
	if trimmed == "" {
		return Summary{}, errors.New(locales.SessionErrEmptyTitle())
	}
	return s.updateSummary(ctx, sessionID, func(summary *Summary) {
		summary.Title = trimmed
		summary.TitleEdited = true
	})
}

// SetAutoTitle 写入智能标题：仅当会话未被手动改名时生效，不改变 updatedAt。
func (s *Store) SetAutoTitle(ctx context.Context, sessionID, title string) (Summary, bool, error) {
	trimmed := strings.TrimSpace(title)
	if trimmed == "" {
		return Summary{}, false, nil
	}
	updated := false
	summary, err := s.updateSummary(ctx, sessionID, func(cur *Summary) {
		if cur.TitleEdited {
			return
		}
		cur.Title = trimmed
		updated = true
	})
	return summary, updated, err
}

// SetPinned 设置或取消会话置顶；不改变 updatedAt。
func (s *Store) SetPinned(ctx context.Context, sessionID string, pinned bool) (Summary, error) {
	return s.updateSummary(ctx, sessionID, func(summary *Summary) {
		summary.Pinned = pinned
	})
}

// SetArchived 设置或取消会话归档；归档保留置顶标记，取消归档后回到置顶区。
func (s *Store) SetArchived(ctx context.Context, sessionID string, archived bool) (Summary, error) {
	return s.updateSummary(ctx, sessionID, func(summary *Summary) {
		summary.Archived = archived
	})
}

// SetUnread 设置或清除手动未读标记；不改变 updatedAt。
func (s *Store) SetUnread(ctx context.Context, sessionID string, unread bool) (Summary, error) {
	return s.updateSummary(ctx, sessionID, func(summary *Summary) {
		summary.Unread = unread
	})
}

// SetModelAndThinking 持久化单个会话独立记忆的模型 ID 与思考档位（不改变 updatedAt）。
func (s *Store) SetModelAndThinking(ctx context.Context, sessionID, model, effort string) (Summary, error) {
	return s.updateSummary(ctx, sessionID, func(summary *Summary) {
		if model != "" {
			summary.Model = model
		}
		if effort != "" {
			summary.ThinkingEffort = effort
		}
	})
}

// Delete 永久删除会话及其全部消息、草稿与队列记录（由外键 ON DELETE CASCADE 级联清理，但保留 spend 账本）。
func (s *Store) Delete(ctx context.Context, sessionID string) error {
	s.mu.Lock()
	if s.drafts != nil {
		s.drafts.dropMem(sessionID)
	}
	if _, err := s.db.Execute(ctx, "DELETE FROM sessions WHERE id = ?", sessionID); err != nil {
		s.mu.Unlock()
		return locales.Wrap(locales.SessionErrDelete(sessionID, err.Error()), err)
	}
	s.reclaimAfterDeleteLocked(ctx)
	s.mu.Unlock()
	s.fireDeleted(sessionID)
	return nil
}

// ComputeStats 从消息切片计算消息数、轮次、步数、主回复用量及按模型聚合的 token 用量。
func ComputeStats(messages []llm.Message) Stats {
	var stats Stats
	for _, m := range messages {
		if m.IsToolResultOnly() || m.Synthetic {
			continue
		}
		stats.MessageCount++
		if m.Role == llm.RoleUser {
			stats.Turns++
		} else if m.Role == llm.RoleAssistant {
			stats.Steps++
		}
		if m.Usage != nil {
			stats.Input += m.Usage.Input
			stats.Output += m.Usage.Output
			stats.CacheRead += m.Usage.CacheRead
			stats.CacheWrite += m.Usage.CacheWrite
			if m.Role == llm.RoleAssistant {
				stats.Reply.Input += m.Usage.Input
				stats.Reply.Output += m.Usage.Output
				stats.Reply.CacheRead += m.Usage.CacheRead
				stats.Reply.CacheWrite += m.Usage.CacheWrite
			}
			modelKey := strings.TrimSpace(m.Model)
			if prov := strings.TrimSpace(m.Provider); prov != "" && modelKey != "" && !strings.Contains(modelKey, "/") {
				modelKey = prov + "/" + modelKey
			}
			if stats.ByModel == nil {
				stats.ByModel = map[string]Usage{}
			}
			cur := stats.ByModel[modelKey]
			cur.Input += m.Usage.Input
			cur.Output += m.Usage.Output
			cur.CacheRead += m.Usage.CacheRead
			cur.CacheWrite += m.Usage.CacheWrite
			stats.ByModel[modelKey] = cur
		}
	}
	return stats
}

// Get 读取单个会话的摘要元数据（包含 SpawnedFrom / ForkedFrom 派生关系）。
func (s *Store) Get(ctx context.Context, sessionID string) (Summary, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sum, count, err := s.readSummary(ctx, sessionID)
	if err != nil {
		return Summary{}, err
	}
	sum.MessageCount = count
	return sum, nil
}

// Stats 统计单个会话的消息数、轮次、步数与已记录的 token 用量。
func (s *Store) Stats(ctx context.Context, sessionID string) (Stats, error) {
	messages, err := s.Messages(ctx, sessionID)
	if err != nil {
		return Stats{}, err
	}
	return ComputeStats(messages), nil
}

func (s *Store) readSummary(ctx context.Context, sessionID string) (Summary, int, error) {
	rows, err := s.db.Query(ctx, `
		SELECT s.summary, (SELECT COUNT(*) FROM records r WHERE r.session_id = s.id)
		FROM sessions s
		WHERE s.id = ?
	`, sessionID)
	if err != nil {
		return Summary{}, 0, locales.Wrap(locales.SessionErrRead(sessionID, err.Error()), err)
	}
	if len(rows.Values) == 0 {
		return Summary{}, 0, errors.New(locales.SessionErrNotFound(sessionID))
	}
	rawSummary, ok := rows.Values[0][0].(string)
	if !ok {
		return Summary{}, 0, errors.New(locales.SessionErrReadSessionSummary(sessionID, "invalid summary column"))
	}
	var summary Summary
	if err := json.Unmarshal([]byte(rawSummary), &summary); err != nil {
		return Summary{}, 0, locales.Wrap(locales.SessionErrReadSessionSummary(sessionID, err.Error()), err)
	}
	return summary, asInt(rows.Values[0][1]), nil
}

func (s *Store) updateSummary(ctx context.Context, sessionID string, mutate func(*Summary)) (Summary, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	summary, count, err := s.readSummary(ctx, sessionID)
	if err != nil {
		return Summary{}, err
	}
	mutate(&summary)
	summary.MessageCount = count
	body, err := json.Marshal(summary)
	if err != nil {
		return Summary{}, err
	}
	if _, err := s.db.Execute(ctx, "UPDATE sessions SET updated_at = ?, summary = ? WHERE id = ?", summary.UpdatedAt, string(body), sessionID); err != nil {
		return Summary{}, locales.Wrap(locales.SessionErrUpdate(sessionID, err.Error()), err)
	}
	return summary, nil
}
