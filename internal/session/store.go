// Package session 把会话存进 SQLite：每个会话一行摘要，消息只往后追加，支持流式增量更新、截断、分叉、排队与导出。
//
// 表名、列名和旧实现 `packages/core/agent/src/session-db.ts` 的 `sessions`、`records` 一致，摘要和消息的 JSON
// 也沿用旧字段名，但不读写旧库：库在新的数据目录里。
package session

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/plugins/sqlite"

	"plume/internal/llm"
	"plume/internal/locales"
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
		return nil, locales.Wrap(locales.SessionErrOpenDB(path, err.Error()), err)
	}
	for _, statement := range setup {
		// PRAGMA journal_mode 会返回一行，Execute 不收返回行的语句，统一用 Query。
		if _, err := db.Query(ctx, statement); err != nil {
			db.Close()
			return nil, locales.Wrap(locales.SessionErrInitDB(path, err.Error()), err)
		}
	}
	return &Store{db: db, path: path}, nil
}

func (s *Store) Path() string {
	return s.path
}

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
		SELECT s.summary, (SELECT COUNT(*) FROM records r WHERE r.session_id = s.id)
		FROM sessions s
		ORDER BY s.updated_at DESC, s.rowid DESC
	`)
	if err != nil {
		return nil, locales.Wrap(locales.SessionErrList(err.Error()), err)
	}
	summaries := make([]Summary, 0, len(rows.Values))
	for _, row := range rows.Values {
		var summary Summary
		if err := json.Unmarshal([]byte(row[0].(string)), &summary); err != nil {
			return nil, locales.Wrap(locales.SessionErrReadSummary(err.Error()), err)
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

// Delete 永久删除会话及其全部消息与队列记录（由外键 ON DELETE CASCADE 级联清理）。
func (s *Store) Delete(ctx context.Context, sessionID string) error {
	if _, err := s.db.Execute(ctx, "DELETE FROM sessions WHERE id = ?", sessionID); err != nil {
		return locales.Wrap(locales.SessionErrDelete(sessionID, err.Error()), err)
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
		return Summary{}, 0, locales.Wrap(locales.SessionErrRead(sessionID, err.Error()), err)
	}
	if len(rows.Values) == 0 {
		return Summary{}, 0, errors.New(locales.SessionErrNotFound(sessionID))
	}
	var summary Summary
	if err := json.Unmarshal([]byte(rows.Values[0][0].(string)), &summary); err != nil {
		return Summary{}, 0, locales.Wrap(locales.SessionErrReadSessionSummary(sessionID, err.Error()), err)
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
		return Summary{}, locales.Wrap(locales.SessionErrUpdate(sessionID, err.Error()), err)
	}
	return summary, nil
}

// Records 按顺序返回会话的全部消息记录及序号。
func (s *Store) Records(ctx context.Context, sessionID string) ([]Record, error) {
	rows, err := s.db.Query(ctx, "SELECT seq, body FROM records WHERE session_id = ? ORDER BY seq", sessionID)
	if err != nil {
		return nil, locales.Wrap(locales.SessionErrReadMessages(sessionID, err.Error()), err)
	}
	records := make([]Record, 0, len(rows.Values))
	for _, row := range rows.Values {
		var message llm.Message
		if err := json.Unmarshal([]byte(row[1].(string)), &message); err != nil {
			return nil, locales.Wrap(locales.SessionErrReadMessages(sessionID, err.Error()), err)
		}
		records = append(records, Record{Seq: asInt(row[0]), Message: message})
	}
	return records, nil
}

// Messages 按顺序返回会话的全部消息。
func (s *Store) Messages(ctx context.Context, sessionID string) ([]llm.Message, error) {
	records, err := s.Records(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	messages := make([]llm.Message, len(records))
	for i, r := range records {
		messages[i] = r.Message
	}
	return messages, nil
}

// Append 把一条消息接在会话末尾，同一个事务里更新摘要：第一条人发的消息拿来当标题。
func (s *Store) Append(ctx context.Context, sessionID string, message llm.Message) error {
	_, err := s.AppendReturningSeq(ctx, sessionID, message)
	return err
}

// AppendReturningSeq 追加消息并返回分配的 seq 序号，供流式增量落盘与编辑截断定位。
func (s *Store) AppendReturningSeq(ctx context.Context, sessionID string, message llm.Message) (int, error) {
	summary, count, err := s.readSummary(ctx, sessionID)
	if err != nil {
		return 0, err
	}
	seqRows, err := s.db.Query(ctx, "SELECT COALESCE(MAX(seq), -1) + 1 FROM records WHERE session_id = ?", sessionID)
	if err != nil {
		return 0, locales.Wrap(locales.SessionErrReadSeq(sessionID, err.Error()), err)
	}
	seq := 0
	if len(seqRows.Values) > 0 {
		seq = asInt(seqRows.Values[0][0])
	}

	summary.UpdatedAt = time.Now().UnixMilli()
	summary.MessageCount = count + 1
	if !summary.TitleEdited && summary.Title == "" && message.Role == llm.RoleUser {
		title := titleOf(message.Text())
		if title == "" && len(message.Images()) > 0 {
			title = locales.ChatImageMessageFallback()
		}
		summary.Title = title
	}

	summaryBody, err := json.Marshal(summary)
	if err != nil {
		return 0, err
	}
	messageBody, err := json.Marshal(message)
	if err != nil {
		return 0, err
	}
	_, err = s.db.Transaction(ctx, []sqlite.Statement{
		{
			SQL:  "INSERT INTO records (session_id, seq, body) VALUES (?, ?, ?)",
			Args: []any{sessionID, seq, string(messageBody)},
		},
		{
			SQL:  "UPDATE sessions SET updated_at = ?, summary = ? WHERE id = ?",
			Args: []any{summary.UpdatedAt, string(summaryBody), sessionID},
		},
	})
	if err != nil {
		return 0, locales.Wrap(locales.SessionErrAppendMessage(sessionID, err.Error()), err)
	}
	return seq, nil
}

// UpdateRecord 原地更新指定 seq 的消息体（用于流式回复增量落盘与收尾写入）。
func (s *Store) UpdateRecord(ctx context.Context, sessionID string, seq int, message llm.Message) error {
	summary, count, err := s.readSummary(ctx, sessionID)
	if err != nil {
		return err
	}
	summary.UpdatedAt = time.Now().UnixMilli()
	summary.MessageCount = count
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
			SQL:  "UPDATE records SET body = ? WHERE session_id = ? AND seq = ?",
			Args: []any{string(messageBody), sessionID, seq},
		},
		{
			SQL:  "UPDATE sessions SET updated_at = ?, summary = ? WHERE id = ?",
			Args: []any{summary.UpdatedAt, string(summaryBody), sessionID},
		},
	})
	if err != nil {
		return locales.Wrap(locales.SessionErrUpdateMessage(sessionID, seq, err.Error()), err)
	}
	return nil
}

// TruncateFrom 删除会话里 seq >= fromSeq 的全部消息（用于撤回与编辑重发）。
func (s *Store) TruncateFrom(ctx context.Context, sessionID string, fromSeq int) (Summary, error) {
	summary, _, err := s.readSummary(ctx, sessionID)
	if err != nil {
		return Summary{}, err
	}
	if _, err := s.db.Execute(ctx, "DELETE FROM records WHERE session_id = ? AND seq >= ?", sessionID, fromSeq); err != nil {
		return Summary{}, locales.Wrap(locales.SessionErrTruncate(sessionID, err.Error()), err)
	}
	_, count, err := s.readSummary(ctx, sessionID)
	if err != nil {
		return Summary{}, err
	}
	summary.UpdatedAt = time.Now().UnixMilli()
	summary.MessageCount = count
	body, err := json.Marshal(summary)
	if err != nil {
		return Summary{}, err
	}
	if _, err := s.db.Execute(ctx, "UPDATE sessions SET updated_at = ?, summary = ? WHERE id = ?", summary.UpdatedAt, string(body), sessionID); err != nil {
		return Summary{}, locales.Wrap(locales.SessionErrUpdateTruncated(sessionID, err.Error()), err)
	}
	return summary, nil
}

// Fork 复制会话截至 throughSeq（含）的全部消息到一个新会话。
func (s *Store) Fork(ctx context.Context, sessionID string, throughSeq int) (Summary, error) {
	srcSummary, _, err := s.readSummary(ctx, sessionID)
	if err != nil {
		return Summary{}, err
	}
	records, err := s.Records(ctx, sessionID)
	if err != nil {
		return Summary{}, err
	}
	copied := make([]llm.Message, 0, len(records))
	for _, r := range records {
		if r.Seq <= throughSeq {
			copied = append(copied, r.Message)
		}
	}

	now := time.Now().UnixMilli()
	title := strings.TrimSpace(srcSummary.Title)
	if title == "" {
		title = locales.TrayNewSessionFallback()
	}
	suffix := locales.SessionForkSuffix()
	if !strings.HasSuffix(title, suffix) {
		title += suffix
	}
	forkSummary := Summary{
		ID:           newID(),
		Title:        title,
		TitleEdited:  srcSummary.TitleEdited,
		ProjectID:    srcSummary.ProjectID,
		CWD:          srcSummary.CWD,
		ForkedFrom:   sessionID,
		MessageCount: len(copied),
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	summaryBody, err := json.Marshal(forkSummary)
	if err != nil {
		return Summary{}, err
	}
	stmts := make([]sqlite.Statement, 0, len(copied)+1)
	stmts = append(stmts, sqlite.Statement{
		SQL:  "INSERT INTO sessions (id, updated_at, summary) VALUES (?, ?, ?)",
		Args: []any{forkSummary.ID, now, string(summaryBody)},
	})
	for i, msg := range copied {
		msgBody, err := json.Marshal(msg)
		if err != nil {
			return Summary{}, err
		}
		stmts = append(stmts, sqlite.Statement{
			SQL:  "INSERT INTO records (session_id, seq, body) VALUES (?, ?, ?)",
			Args: []any{forkSummary.ID, i, string(msgBody)},
		})
	}
	if _, err := s.db.Transaction(ctx, stmts); err != nil {
		return Summary{}, locales.Wrap(locales.SessionErrFork(sessionID, err.Error()), err)
	}
	return forkSummary, nil
}

// ListQueue 返回会话的待发送排队消息，按 seq 升序。
func (s *Store) ListQueue(ctx context.Context, sessionID string) ([]QueueItem, error) {
	rows, err := s.db.Query(ctx, "SELECT body FROM queue WHERE session_id = ? ORDER BY seq", sessionID)
	if err != nil {
		return nil, locales.Wrap(locales.SessionErrReadQueue(sessionID, err.Error()), err)
	}
	items := make([]QueueItem, 0, len(rows.Values))
	for _, row := range rows.Values {
		var item QueueItem
		if err := json.Unmarshal([]byte(row[0].(string)), &item); err != nil {
			return nil, locales.Wrap(locales.SessionErrParseQueue(err.Error()), err)
		}
		items = append(items, item)
	}
	return items, nil
}

// Enqueue 把一条消息排进会话末尾。
func (s *Store) Enqueue(ctx context.Context, sessionID string, item QueueItem) (QueueItem, error) {
	if item.ID == "" {
		item.ID = newID()
	}
	if item.CreatedAt == 0 {
		item.CreatedAt = time.Now().UnixMilli()
	}
	body, err := json.Marshal(item)
	if err != nil {
		return QueueItem{}, err
	}
	_, err = s.db.Execute(ctx, `
		INSERT INTO queue (id, session_id, seq, body, created_at)
		VALUES (?, ?, (SELECT COALESCE(MAX(seq), -1) + 1 FROM queue WHERE session_id = ?), ?, ?)
	`, item.ID, sessionID, sessionID, string(body), item.CreatedAt)
	if err != nil {
		return QueueItem{}, locales.Wrap(locales.SessionErrWriteQueue(err.Error()), err)
	}
	return item, nil
}

// Dequeue 弹出队首消息；队列为空时 ok 为 false。
func (s *Store) Dequeue(ctx context.Context, sessionID string) (QueueItem, bool, error) {
	rows, err := s.db.Query(ctx, "SELECT id, body FROM queue WHERE session_id = ? ORDER BY seq LIMIT 1", sessionID)
	if err != nil {
		return QueueItem{}, false, locales.Wrap(locales.SessionErrReadQueueHead(err.Error()), err)
	}
	if len(rows.Values) == 0 {
		return QueueItem{}, false, nil
	}
	id := rows.Values[0][0].(string)
	var item QueueItem
	if err := json.Unmarshal([]byte(rows.Values[0][1].(string)), &item); err != nil {
		return QueueItem{}, false, locales.Wrap(locales.SessionErrParseQueueHead(err.Error()), err)
	}
	if _, err := s.db.Execute(ctx, "DELETE FROM queue WHERE id = ? AND session_id = ?", id, sessionID); err != nil {
		return QueueItem{}, false, locales.Wrap(locales.SessionErrRemoveQueueHead(err.Error()), err)
	}
	return item, true, nil
}

// RemoveQueueItem 删除指定 id 的排队消息。
func (s *Store) RemoveQueueItem(ctx context.Context, sessionID, itemID string) error {
	if _, err := s.db.Execute(ctx, "DELETE FROM queue WHERE id = ? AND session_id = ?", itemID, sessionID); err != nil {
		return locales.Wrap(locales.SessionErrDeleteQueue(err.Error()), err)
	}
	return nil
}

// MoveQueueItem 将排队消息上移（delta < 0）或下移（delta > 0）一位。
func (s *Store) MoveQueueItem(ctx context.Context, sessionID, itemID string, delta int) error {
	if delta == 0 {
		return nil
	}
	rows, err := s.db.Query(ctx, "SELECT id, seq FROM queue WHERE session_id = ? ORDER BY seq", sessionID)
	if err != nil {
		return locales.Wrap(locales.SessionErrReadQueueOrder(err.Error()), err)
	}
	type entry struct {
		id  string
		seq int
	}
	entries := make([]entry, 0, len(rows.Values))
	idx := -1
	for i, r := range rows.Values {
		e := entry{id: r[0].(string), seq: asInt(r[1])}
		if e.id == itemID {
			idx = i
		}
		entries = append(entries, e)
	}
	if idx < 0 {
		return nil
	}
	target := idx + 1
	if delta < 0 {
		target = idx - 1
	}
	if target < 0 || target >= len(entries) {
		return nil
	}
	a, b := entries[idx], entries[target]
	_, err = s.db.Transaction(ctx, []sqlite.Statement{
		{SQL: "UPDATE queue SET seq = ? WHERE id = ?", Args: []any{b.seq, a.id}},
		{SQL: "UPDATE queue SET seq = ? WHERE id = ?", Args: []any{a.seq, b.id}},
	})
	return err
}

func asInt(v any) int {
	switch n := v.(type) {
	case int64:
		return int(n)
	case int:
		return n
	case float64:
		return int(n)
	default:
		return 0
	}
}

// titleOf 取第一行的前 40 个字。
func titleOf(text string) string {
	const limit = 40
	runes := []rune(strings.TrimSpace(text))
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
