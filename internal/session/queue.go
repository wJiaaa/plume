// 会话待发送消息队列（queue 表）持久化与基础辅助函数。
package session

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/plugins/sqlite"
)

// ListQueue 返回会话的待发送排队消息，按 seq 升序。
func (s *Store) ListQueue(ctx context.Context, sessionID string) ([]QueueItem, error) {
	rows, err := s.db.Query(ctx, "SELECT body FROM queue WHERE session_id = ? ORDER BY seq", sessionID)
	if err != nil {
		return nil, fmt.Errorf("读会话 %s 队列：%w", sessionID, err)
	}
	items := make([]QueueItem, 0, len(rows.Values))
	for _, row := range rows.Values {
		var item QueueItem
		if err := json.Unmarshal([]byte(row[0].(string)), &item); err != nil {
			return nil, fmt.Errorf("解析排队消息：%w", err)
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
		return QueueItem{}, fmt.Errorf("写入排队消息：%w", err)
	}
	return item, nil
}

// Dequeue 弹出队首消息；队列为空时 ok 为 false。
func (s *Store) Dequeue(ctx context.Context, sessionID string) (QueueItem, bool, error) {
	rows, err := s.db.Query(ctx, "SELECT id, body FROM queue WHERE session_id = ? ORDER BY seq LIMIT 1", sessionID)
	if err != nil {
		return QueueItem{}, false, fmt.Errorf("读取队首消息：%w", err)
	}
	if len(rows.Values) == 0 {
		return QueueItem{}, false, nil
	}
	id := rows.Values[0][0].(string)
	var item QueueItem
	if err := json.Unmarshal([]byte(rows.Values[0][1].(string)), &item); err != nil {
		return QueueItem{}, false, fmt.Errorf("解析队首消息：%w", err)
	}
	if _, err := s.db.Execute(ctx, "DELETE FROM queue WHERE id = ? AND session_id = ?", id, sessionID); err != nil {
		return QueueItem{}, false, fmt.Errorf("移除队首消息：%w", err)
	}
	return item, true, nil
}

// RemoveQueueItem 删除指定 id 的排队消息。
func (s *Store) RemoveQueueItem(ctx context.Context, sessionID, itemID string) error {
	if _, err := s.db.Execute(ctx, "DELETE FROM queue WHERE id = ? AND session_id = ?", itemID, sessionID); err != nil {
		return fmt.Errorf("删除排队消息：%w", err)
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
		return fmt.Errorf("读排队顺序：%w", err)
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
	_, _ = rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}
