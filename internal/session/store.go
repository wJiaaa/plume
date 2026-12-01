// Package session 把会话存进 SQLite：每个会话一行摘要，消息只往后追加，支持流式增量更新、截断、分叉、排队与导出。
// 本文件负责表结构初始化、会话摘要 CRUD 与统计查询；消息记录见 records.go，待发送队列见 queue.go。
package session

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/plugins/sqlite"

	"plume/internal/llm"
)

// mygo 的 sqlite 一次只执行一条语句，所以按条列。
var setup = []string{
	"PRAGMA foreign_keys = ON",
	"PRAGMA journal_mode = WAL",
	`CREATE TABLE IF NOT EXISTS sessions (
		id TEXT PRIMARY KEY,
		updated_at INTEGER NOT NULL,
		summary TEXT NOT NULL,
		context TEXT
	)`,
	`CREATE TABLE IF NOT EXISTS records (
		id INTEGER PRIMARY KEY,
		session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
		seq INTEGER NOT NULL,
		body TEXT NOT NULL,
		UNIQUE (session_id, seq)
	)`,
	`CREATE TABLE IF NOT EXISTS queue (
		id TEXT PRIMARY KEY,
		session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
		seq INTEGER NOT NULL,
		body TEXT NOT NULL,
		created_at INTEGER NOT NULL
	)`,
}

// Summary 是会话列表里的一行。
type Summary struct {
	ID           string `json:"id"`
	Title        string `json:"title"`
	TitleEdited  bool   `json:"titleEdited,omitempty"`
	ProjectID    string `json:"projectId,omitempty"`
	CWD          string `json:"cwd,omitempty"`
	ForkedFrom   string `json:"forkedFrom,omitempty"`
	SpawnedFrom  string `json:"spawnedFrom,omitempty"`
	Pinned       bool   `json:"pinned,omitempty"`
	Archived     bool   `json:"archived,omitempty"`
	Unread       bool   `json:"unread,omitempty"`
	MessageCount int    `json:"messageCount,omitempty"`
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

// Record 是会话里带数据库序号的一条消息，用于流式更新、撤回、编辑和分叉定位。
type Record struct {
	Seq     int
	Message llm.Message
}

// QueueItem 是某个会话待发送队列里的一条消息。
type QueueItem struct {
	ID          string        `json:"id"`
	Text        string        `json:"text"`
	Attachments []llm.Content `json:"attachments,omitempty"`
	CreatedAt   int64         `json:"createdAt"`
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
}

// Store 是一个会话库，可以在任意 goroutine 里用。
type Store struct {
	db   *sqlite.DB
	path string
}

// Open 打开 path 的会话库，没有就建；path 所在的目录要已经存在。
func Open(ctx context.Context, path string) (*Store, error) {
	db, err := sqlite.Open(ctx, path, sqlite.OpenOptions{})
	if err != nil {
		return nil, fmt.Errorf("打不开会话库 %s：%w", path, err)
	}
	for _, statement := range setup {
		// PRAGMA journal_mode 会返回一行，Execute 不收返回行的语句，统一用 Query。
		if _, err := db.Query(ctx, statement); err != nil {
			db.Close()
			return nil, fmt.Errorf("初始化会话库 %s：%w", path, err)
		}
	}
	return &Store{db: db, path: path}, nil
}

// Path 返回底层 SQLite 数据库文件路径。
func (s *Store) Path() string {
	return s.path
}

// Close 关闭底层 SQLite 连接。
func (s *Store) Close() error {
	return s.db.Close()
}

// Create 新建一个空会话。
func (s *Store) Create(ctx context.Context) (Summary, error) {
	return s.CreateInProject(ctx, "", "")
}

// CreateInProject 新建一个绑定项目与工作目录的空会话。
func (s *Store) CreateInProject(ctx context.Context, projectID, cwd string) (Summary, error) {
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
		return Summary{}, fmt.Errorf("新建会话：%w", err)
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
		SELECT s.summary, (SELECT COUNT(*) FROM records r WHERE r.session_id = s.id)
		FROM sessions s
		ORDER BY s.updated_at DESC, s.rowid DESC
	`)
	if err != nil {
		return nil, fmt.Errorf("读会话列表：%w", err)
	}
	summaries := make([]Summary, 0, len(rows.Values))
	for _, row := range rows.Values {
		var summary Summary
		if err := json.Unmarshal([]byte(row[0].(string)), &summary); err != nil {
			return nil, fmt.Errorf("读会话摘要：%w", err)
		}
		summary.MessageCount = asInt(row[1])
		summaries = append(summaries, summary)
	}
	return summaries, nil
}

// Rename 修改会话标题并记为手动命名，之后自动标题不再覆盖；不改变排序用的 updatedAt。
func (s *Store) Rename(ctx context.Context, sessionID, title string) (Summary, error) {
	trimmed := strings.TrimSpace(title)
	if trimmed == "" {
		return Summary{}, fmt.Errorf("会话标题不能为空")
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

// Delete 永久删除会话及其全部消息与队列记录（由外键 ON DELETE CASCADE 级联清理）。
func (s *Store) Delete(ctx context.Context, sessionID string) error {
	if _, err := s.db.Execute(ctx, "DELETE FROM sessions WHERE id = ?", sessionID); err != nil {
		return fmt.Errorf("删除会话 %s：%w", sessionID, err)
	}
	return nil
}

// Stats 统计单个会话的消息数、轮次、步数与已记录的 token 用量。
func (s *Store) Stats(ctx context.Context, sessionID string) (Stats, error) {
	messages, err := s.Messages(ctx, sessionID)
	if err != nil {
		return Stats{}, err
	}
	var stats Stats
	for _, m := range messages {
		if m.IsToolResultOnly() {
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
		}
	}
	return stats, nil
}

func (s *Store) readSummary(ctx context.Context, sessionID string) (Summary, int, error) {
	rows, err := s.db.Query(ctx, `
		SELECT s.summary, (SELECT COUNT(*) FROM records r WHERE r.session_id = s.id)
		FROM sessions s
		WHERE s.id = ?
	`, sessionID)
	if err != nil {
		return Summary{}, 0, fmt.Errorf("读会话 %s：%w", sessionID, err)
	}
	if len(rows.Values) == 0 {
		return Summary{}, 0, fmt.Errorf("没有会话 %s", sessionID)
	}
	var summary Summary
	if err := json.Unmarshal([]byte(rows.Values[0][0].(string)), &summary); err != nil {
		return Summary{}, 0, fmt.Errorf("读会话 %s 的摘要：%w", sessionID, err)
	}
	return summary, asInt(rows.Values[0][1]), nil
}

func (s *Store) updateSummary(ctx context.Context, sessionID string, mutate func(*Summary)) (Summary, error) {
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
		return Summary{}, fmt.Errorf("更新会话 %s：%w", sessionID, err)
	}
	return summary, nil
}
