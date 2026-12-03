// queue.go 负责会话待发送消息队列的持久化入队、出队、移除与排序。
package session

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/egoist/mygo/plugins/sqlite"

	"plume/internal/infra/locales"
)

// ListQueue 返回会话的待发送排队消息，按 seq 升序。
func (s *Store) ListQueue(ctx context.Context, sessionID string) ([]QueueItem, error) {
	rows, err := s.db.Query(ctx, "SELECT body FROM queue WHERE session_id = ? ORDER BY seq", sessionID)
	if err != nil {
		return nil, locales.Wrap(locales.SessionErrReadQueue(sessionID, err.Error()), err)
	}
	items := make([]QueueItem, 0, len(rows.Values))
	for _, row := range rows.Values {
		raw, ok := row[0].(string)
		if !ok {
			continue
		}
		var item QueueItem
		if err := json.Unmarshal([]byte(raw), &item); err != nil {
			return nil, locales.Wrap(locales.SessionErrParseQueue(err.Error()), err)
		}
		items = append(items, item)
	}
	return items, nil
}

// Enqueue 把一条消息排进会话末尾。
func (s *Store) Enqueue(ctx context.Context, sessionID string, item QueueItem) (QueueItem, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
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
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.Query(ctx, "SELECT id, body FROM queue WHERE session_id = ? ORDER BY seq LIMIT 1", sessionID)
	if err != nil {
		return QueueItem{}, false, locales.Wrap(locales.SessionErrReadQueueHead(err.Error()), err)
	}
	if len(rows.Values) == 0 {
		return QueueItem{}, false, nil
	}
	id, okID := rows.Values[0][0].(string)
	body, okBody := rows.Values[0][1].(string)
	if !okID || !okBody {
		return QueueItem{}, false, errors.New(locales.SessionErrParseQueueHead("invalid queue row"))
	}
	var item QueueItem
	if err := json.Unmarshal([]byte(body), &item); err != nil {
		return QueueItem{}, false, locales.Wrap(locales.SessionErrParseQueueHead(err.Error()), err)
	}
	if _, err := s.db.Execute(ctx, "DELETE FROM queue WHERE id = ? AND session_id = ?", id, sessionID); err != nil {
		return QueueItem{}, false, locales.Wrap(locales.SessionErrRemoveQueueHead(err.Error()), err)
	}
	return item, true, nil
}

// RemoveQueueItem 删除指定 id 的排队消息。
func (s *Store) RemoveQueueItem(ctx context.Context, sessionID, itemID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.db.Execute(ctx, "DELETE FROM queue WHERE id = ? AND session_id = ?", itemID, sessionID); err != nil {
		return locales.Wrap(locales.SessionErrDeleteQueue(err.Error()), err)
	}
	return nil
}

// MoveQueueItem 将排队消息向上（delta < 0）或向下（delta > 0）移动指定步数，按顺序插入目标位并重排区间 seq。
func (s *Store) MoveQueueItem(ctx context.Context, sessionID, itemID string, delta int) error {
	if delta == 0 {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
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
	for _, r := range rows.Values {
		id, ok := r[0].(string)
		if !ok {
			continue
		}
		e := entry{id: id, seq: asInt(r[1])}
		if e.id == itemID {
			idx = len(entries)
		}
		entries = append(entries, e)
	}
	if idx < 0 {
		return nil
	}
	target := min(max(idx+delta, 0), len(entries)-1)
	if target == idx {
		return nil
	}
	// 保存原 seq 槽位，将目标项移出并顺移插入 target 位置后按新顺序写回 seq。
	seqs := make([]int, len(entries))
	for i, e := range entries {
		seqs[i] = e.seq
	}
	moved := entries[idx]
	reordered := make([]entry, 0, len(entries))
	reordered = append(reordered, entries[:idx]...)
	reordered = append(reordered, entries[idx+1:]...)
	reordered = append(reordered[:target], append([]entry{moved}, reordered[target:]...)...)
	lo, hi := min(idx, target), max(idx, target)
	stmts := make([]sqlite.Statement, 0, hi-lo+1)
	for i := lo; i <= hi; i++ {
		stmts = append(stmts, sqlite.Statement{
			SQL:  "UPDATE queue SET seq = ? WHERE id = ? AND session_id = ?",
			Args: []any{seqs[i], reordered[i].id, sessionID},
		})
	}
	_, err = s.db.Transaction(ctx, stmts)
	return err
}
