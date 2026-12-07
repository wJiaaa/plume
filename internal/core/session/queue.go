// queue.go 负责会话待发送消息队列的持久化入队、出队、移除与排序。
package session

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/egoist/mygo/plugins/sqlite"

	"plume/internal/core/llm"
	"plume/internal/infra/locales"
)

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
	Delivery    *RecordDeliveryMeta  `json:"delivery,omitempty"`
	Attachments []llm.Content        `json:"attachments,omitempty"`
	FileRefs    []llm.FileAttachment `json:"fileRefs,omitempty"`
	CreatedAt   int64                `json:"createdAt"`
}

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
// Steered 插话项不可拖动，普通项也不能越过 Steered 插话区。
func (s *Store) MoveQueueItem(ctx context.Context, sessionID, itemID string, delta int) error {
	if delta == 0 {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.Query(ctx, "SELECT id, seq, body FROM queue WHERE session_id = ? ORDER BY seq", sessionID)
	if err != nil {
		return locales.Wrap(locales.SessionErrReadQueueOrder(err.Error()), err)
	}
	type entry struct {
		id      string
		seq     int
		steered bool
	}
	entries := make([]entry, 0, len(rows.Values))
	idx := -1
	steeredCount := 0
	for _, r := range rows.Values {
		id, ok := r[0].(string)
		if !ok {
			continue
		}
		var item QueueItem
		if raw, ok := r[2].(string); ok {
			// 历史坏载荷按非插话项保底参与排序，避免单条损坏锁死整条队列重排。
			_ = json.Unmarshal([]byte(raw), &item)
		}
		e := entry{id: id, seq: asInt(r[1]), steered: item.Steered}
		if e.steered {
			steeredCount++
		}
		if e.id == itemID {
			idx = len(entries)
		}
		entries = append(entries, e)
	}
	if idx < 0 || entries[idx].steered {
		return nil
	}
	target := min(max(idx+delta, steeredCount), len(entries)-1)
	if target == idx {
		return nil
	}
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

// PushSteered 将一条步骤边界插话消息排在所有已有 Steered 项之后、所有普通 followUp 项之前。
func (s *Store) PushSteered(ctx context.Context, sessionID string, item QueueItem) (QueueItem, error) {
	item.Steered = true
	saved, err := s.Enqueue(ctx, sessionID, item)
	if err != nil {
		return QueueItem{}, err
	}
	if err := s.PromoteQueueItem(ctx, sessionID, saved.ID, true); err != nil {
		return saved, err
	}
	return saved, nil
}

// PeekSteered 查看队首第一条 Steered 插话项而不移除，确保“先落库推转录、再撤排队条”。
func (s *Store) PeekSteered(ctx context.Context, sessionID string) (QueueItem, bool, error) {
	items, err := s.ListQueue(ctx, sessionID)
	if err != nil {
		return QueueItem{}, false, err
	}
	for _, it := range items {
		if it.Steered {
			return it, true, nil
		}
	}
	return QueueItem{}, false, nil
}

// PromoteQueueItem 将队列中指定项提升至插话区末尾（steer=true）或普通队列队首（steer=false）。
func (s *Store) PromoteQueueItem(ctx context.Context, sessionID, itemID string, steer bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.Query(ctx, "SELECT id, seq, body FROM queue WHERE session_id = ? ORDER BY seq", sessionID)
	if err != nil {
		return err
	}
	type rowItem struct {
		id   string
		seq  int
		item QueueItem
	}
	var list []rowItem
	idx := -1
	for _, r := range rows.Values {
		id, ok := r[0].(string)
		if !ok {
			continue
		}
		raw, _ := r[2].(string)
		var it QueueItem
		if err := json.Unmarshal([]byte(raw), &it); err != nil {
			continue
		}
		if id == itemID {
			idx = len(list)
		}
		list = append(list, rowItem{id: id, seq: asInt(r[1]), item: it})
	}
	if idx < 0 {
		return nil
	}
	seqs := make([]int, len(list))
	for i, e := range list {
		seqs[i] = e.seq
	}
	targetRow := list[idx]
	targetRow.item.Steered = steer
	rest := make([]rowItem, 0, len(list)-1)
	rest = append(rest, list[:idx]...)
	rest = append(rest, list[idx+1:]...)

	insertAt := 0
	for insertAt < len(rest) && rest[insertAt].item.Steered {
		insertAt++
	}
	reordered := make([]rowItem, 0, len(list))
	reordered = append(reordered, rest[:insertAt]...)
	reordered = append(reordered, targetRow)
	reordered = append(reordered, rest[insertAt:]...)

	stmts := make([]sqlite.Statement, 0, len(reordered))
	for i, e := range reordered {
		body, mErr := json.Marshal(e.item)
		if mErr != nil {
			return mErr
		}
		stmts = append(stmts, sqlite.Statement{
			SQL:  "UPDATE queue SET seq = ?, body = ? WHERE id = ? AND session_id = ?",
			Args: []any{seqs[i], string(body), e.id, sessionID},
		})
	}
	_, err = s.db.Transaction(ctx, stmts)
	return err
}

// DemoteSteered 在单事务内按原相对顺序洗白指定会话全部 Steered 项，并按 moveToTail 统一置队首或队尾。
func (s *Store) DemoteSteered(ctx context.Context, sessionID string, moveToTail bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.Query(ctx, "SELECT id, seq, body FROM queue WHERE session_id = ? ORDER BY seq", sessionID)
	if err != nil {
		return err
	}
	type rowItem struct {
		id   string
		seq  int
		item QueueItem
	}
	var demoted, normal []rowItem
	seqs := make([]int, 0, len(rows.Values))
	for _, r := range rows.Values {
		id, ok := r[0].(string)
		if !ok {
			continue
		}
		raw, _ := r[2].(string)
		var it QueueItem
		if err := json.Unmarshal([]byte(raw), &it); err != nil {
			continue
		}
		e := rowItem{id: id, seq: asInt(r[1]), item: it}
		seqs = append(seqs, e.seq)
		if e.item.Steered {
			e.item.Steered = false
			demoted = append(demoted, e)
		} else {
			normal = append(normal, e)
		}
	}
	if len(demoted) == 0 {
		return nil
	}
	var reordered []rowItem
	if moveToTail {
		reordered = append(normal, demoted...)
	} else {
		reordered = append(demoted, normal...)
	}
	stmts := make([]sqlite.Statement, 0, len(reordered))
	for i, e := range reordered {
		body, mErr := json.Marshal(e.item)
		if mErr != nil {
			return mErr
		}
		stmts = append(stmts, sqlite.Statement{
			SQL:  "UPDATE queue SET seq = ?, body = ? WHERE id = ? AND session_id = ?",
			Args: []any{seqs[i], string(body), e.id, sessionID},
		})
	}
	_, err = s.db.Transaction(ctx, stmts)
	return err
}

// UnsteerAll 在冷启动时洗白所有残留的 Steered 插话标记为普通排队消息，避免崩溃重开后误触发插话状态。
func (s *Store) UnsteerAll(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.Query(ctx, "SELECT id, session_id, body FROM queue")
	if err != nil {
		return err
	}
	var stmts []sqlite.Statement
	for _, r := range rows.Values {
		if len(r) < 3 {
			continue
		}
		id, _ := r[0].(string)
		sid, _ := r[1].(string)
		raw, _ := r[2].(string)
		var it QueueItem
		if err := json.Unmarshal([]byte(raw), &it); err != nil || !it.Steered {
			continue
		}
		it.Steered = false
		body, mErr := json.Marshal(it)
		if mErr != nil {
			continue
		}
		stmts = append(stmts, sqlite.Statement{
			SQL:  "UPDATE queue SET body = ? WHERE id = ? AND session_id = ?",
			Args: []any{string(body), id, sid},
		})
	}
	if len(stmts) == 0 {
		return nil
	}
	_, err = s.db.Transaction(ctx, stmts)
	return err
}
