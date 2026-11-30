// Package session 把会话存进 SQLite：每个会话一行摘要，消息只往后追加。
//
// 表名、列名和旧实现 `packages/core/agent/src/session-db.ts` 的 `sessions`、`records` 一致，摘要和消息的 JSON
// 也沿用旧字段名，但不读写旧库：库在新的数据目录里，只建了这两张表。
package session

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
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
}

// Summary 是会话列表里的一行。
type Summary struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	// CreatedAt、UpdatedAt 是 Unix 毫秒。
	CreatedAt int64 `json:"createdAt"`
	UpdatedAt int64 `json:"updatedAt"`
}

// Store 是一个会话库，可以在任意 goroutine 里用。
type Store struct {
	db *sqlite.DB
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
	return &Store{db: db}, nil
}

func (s *Store) Close() error {
	return s.db.Close()
}

// Create 新建一个空会话。
func (s *Store) Create(ctx context.Context) (Summary, error) {
	now := time.Now().UnixMilli()
	summary := Summary{ID: newID(), CreatedAt: now, UpdatedAt: now}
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

// List 按最近更新在前返回全部会话。
func (s *Store) List(ctx context.Context) ([]Summary, error) {
	rows, err := s.db.Query(ctx, "SELECT summary FROM sessions ORDER BY updated_at DESC")
	if err != nil {
		return nil, fmt.Errorf("读会话列表：%w", err)
	}
	summaries := make([]Summary, 0, len(rows.Values))
	for _, row := range rows.Values {
		var summary Summary
		if err := json.Unmarshal([]byte(row[0].(string)), &summary); err != nil {
			return nil, fmt.Errorf("读会话摘要：%w", err)
		}
		summaries = append(summaries, summary)
	}
	return summaries, nil
}

// Messages 按顺序返回会话的全部消息。
func (s *Store) Messages(ctx context.Context, sessionID string) ([]llm.Message, error) {
	rows, err := s.db.Query(ctx, "SELECT body FROM records WHERE session_id = ? ORDER BY seq", sessionID)
	if err != nil {
		return nil, fmt.Errorf("读会话 %s 的消息：%w", sessionID, err)
	}
	messages := make([]llm.Message, 0, len(rows.Values))
	for _, row := range rows.Values {
		var message llm.Message
		if err := json.Unmarshal([]byte(row[0].(string)), &message); err != nil {
			return nil, fmt.Errorf("读会话 %s 的消息：%w", sessionID, err)
		}
		messages = append(messages, message)
	}
	return messages, nil
}

// Append 把一条消息接在会话末尾，同一个事务里更新摘要：第一条人发的消息拿来当标题。
func (s *Store) Append(ctx context.Context, sessionID string, message llm.Message) error {
	rows, err := s.db.Query(ctx, "SELECT summary FROM sessions WHERE id = ?", sessionID)
	if err != nil {
		return fmt.Errorf("读会话 %s：%w", sessionID, err)
	}
	if len(rows.Values) == 0 {
		return fmt.Errorf("没有会话 %s", sessionID)
	}
	var summary Summary
	if err := json.Unmarshal([]byte(rows.Values[0][0].(string)), &summary); err != nil {
		return fmt.Errorf("读会话 %s 的摘要：%w", sessionID, err)
	}
	summary.UpdatedAt = time.Now().UnixMilli()
	if summary.Title == "" && message.Role == llm.RoleUser {
		summary.Title = titleOf(message.Text())
	}

	summaryBody, err := json.Marshal(summary)
	if err != nil {
		return err
	}
	messageBody, err := json.Marshal(message)
	if err != nil {
		return err
	}
	_, err = s.db.Transaction(ctx, []sqlite.Statement{
		{
			SQL:  "INSERT INTO records (session_id, seq, body) VALUES (?, (SELECT COALESCE(MAX(seq), -1) + 1 FROM records WHERE session_id = ?), ?)",
			Args: []any{sessionID, sessionID, string(messageBody)},
		},
		{
			SQL:  "UPDATE sessions SET updated_at = ?, summary = ? WHERE id = ?",
			Args: []any{summary.UpdatedAt, string(summaryBody), sessionID},
		},
	})
	if err != nil {
		return fmt.Errorf("往会话 %s 里写消息：%w", sessionID, err)
	}
	return nil
}

// titleOf 取第一行的前 40 个字。
func titleOf(text string) string {
	const limit = 40
	runes := []rune(text)
	for i, r := range runes {
		if r == '\n' {
			runes = runes[:i]
			break
		}
	}
	if len(runes) > limit {
		return string(runes[:limit]) + "…"
	}
	return string(runes)
}

// newID 生成一个 UUID v4，和旧实现的会话 id 同一种格式。
func newID() string {
	var b [16]byte
	rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}
