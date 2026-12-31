// queue.go 负责会话待发送消息队列的无锁只读查询与原子入队、出队、移除及排序。
package session

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"time"

	"plume/internal/core/llm"
	"plume/internal/infra/locales"
	"plume/internal/infra/storage/sqlitedb"
)

// MaxSessionQueueLen 限制单个会话最多积压 64 条未受理消息，普通消息和插话共享额度。
const MaxSessionQueueLen = 64

// ErrQueueFull 表示会话待发队列已满，本次消息未入队。
var ErrQueueFull = errors.New("session queue full")

// QueueItem 是某个会话待发送队列里的一条消息（同时承载普通排队、步骤边界插话与已受理待补存恢复元数据）。
type QueueItem struct {
	ID                     string               `json:"id"`
	Text                   string               `json:"text"`
	Preview                string               `json:"preview,omitempty"`
	DisplayText            string               `json:"displayText,omitempty"`
	Steered                bool                 `json:"steered,omitempty"`
	AcceptedPendingPersist bool                 `json:"acceptedPendingPersist,omitempty"`
	AcceptedAnchorSeq      int                  `json:"acceptedAnchorSeq,omitempty"`
	AcceptedAt             int64                `json:"acceptedAt,omitempty"`
	Origin                 string               `json:"origin,omitempty"` // ""|"user"|"background"|"subagent"
	ChildID                string               `json:"childId,omitempty"`
	FromPlugin             string               `json:"fromPlugin,omitempty"`
	Delivery               *RecordDeliveryMeta  `json:"delivery,omitempty"`
	OutcomeReply           *RecordOutcomeReply  `json:"outcomeReply,omitempty"`
	Attachments            []llm.Content        `json:"attachments,omitempty"`
	FileRefs               []llm.FileAttachment `json:"fileRefs,omitempty"`
	CreatedAt              int64                `json:"createdAt"`
}

// ListQueue 经无锁只读 WAL 句柄返回会话的待发送排队消息（按 seq 升序，排除已由外部引擎受理待补存的恢复项），并在锁外解码 JSON。
func (s *Store) ListQueue(ctx context.Context, sessionID string) ([]QueueItem, error) {
	rows, err := s.eng.QueryRowsRO(ctx, "SELECT body FROM queue WHERE session_id = ? ORDER BY seq", sessionID)
	if err != nil {
		return nil, locales.Wrap(locales.SessionErrReadQueue(sessionID, err.Error()), err)
	}
	all, err := decodeQueueRows(rows.Values)
	if err != nil {
		return nil, err
	}
	return filterPendingQueueItems(all), nil
}

func filterPendingQueueItems(items []QueueItem) []QueueItem {
	out := make([]QueueItem, 0, len(items))
	for _, it := range items {
		if it.AcceptedPendingPersist {
			continue
		}
		out = append(out, it)
	}
	return out
}

func listQueueOn(ctx context.Context, db *sqlitedb.DB, sessionID string) ([]QueueItem, error) {
	rows, err := db.Query(ctx, "SELECT body FROM queue WHERE session_id = ? ORDER BY seq", sessionID)
	if err != nil {
		return nil, locales.Wrap(locales.SessionErrReadQueue(sessionID, err.Error()), err)
	}
	return decodeQueueRows(rows.Values)
}

func decodeQueueRows(values [][]any) ([]QueueItem, error) {
	items := make([]QueueItem, 0, len(values))
	for _, r := range values {
		raw, ok := sqlitedb.RowOf(r).Raw(0).(string)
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

type queueInsertOptions struct {
	beforeNormal bool
	bypassCap    bool
}

// Enqueue 把一条消息排进会话末尾。
func (s *Store) Enqueue(ctx context.Context, sessionID string, item QueueItem) (QueueItem, error) {
	return s.enqueue(ctx, sessionID, item, queueInsertOptions{})
}

// PushSteered 将插话排在已有插话之后、普通待发消息之前。
func (s *Store) PushSteered(ctx context.Context, sessionID string, item QueueItem) (QueueItem, error) {
	item.Steered = true
	return s.enqueue(ctx, sessionID, item, queueInsertOptions{beforeNormal: true})
}

// RestoreQueueItem 在启动失败回滚时将消息单事务放回其所在车道最前位置（插话排在已有插话后、普通项排在普通队首前），
// 不受 MaxSessionQueueLen 上限拦截，防止满队列退回项丢失。
func (s *Store) RestoreQueueItem(ctx context.Context, sessionID string, item QueueItem) (QueueItem, error) {
	return s.enqueue(ctx, sessionID, item, queueInsertOptions{beforeNormal: true, bypassCap: true})
}

func (s *Store) enqueue(ctx context.Context, sessionID string, item QueueItem, opts queueInsertOptions) (QueueItem, error) {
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
	// ExecWrite 仅串行化本实例，容量和插入位置都由同一条 SQL 在写事务内决定。
	// 与 filterPendingQueueItems 一致，缺省的 acceptedPendingPersist 视为 false。
	stmts := []sqlitedb.Statement{{
		SQL: `INSERT INTO queue (id, session_id, seq, body, created_at)
			SELECT ?, ?, COALESCE(
				MIN(seq) FILTER (WHERE ? AND NOT pending_persist AND NOT steered),
				MAX(seq) + 1, 0
			), ?, ?
			FROM (
				SELECT seq, COALESCE(json_extract(body, '$.acceptedPendingPersist'), 0) AS pending_persist,
					COALESCE(json_extract(body, '$.steered'), 0) AS steered
				FROM queue WHERE session_id = ?
			)
			HAVING ? OR COUNT(*) FILTER (WHERE NOT pending_persist) < ?`,
		Args: []any{item.ID, sessionID, boolToInt(opts.beforeNormal), string(body), item.CreatedAt,
			sessionID, boolToInt(opts.bypassCap || item.AcceptedPendingPersist), MaxSessionQueueLen},
	}}
	if opts.beforeNormal {
		// 只有插入成功才后移原有队尾，满队列拒绝时连序号也不改。
		stmts = append(stmts, sqlitedb.Statement{
			SQL: `UPDATE queue SET seq = seq + 1
				WHERE changes() = 1 AND session_id = ? AND id <> ?
				AND seq >= (SELECT seq FROM queue WHERE id = ?)`,
			Args: []any{sessionID, item.ID, item.ID},
		})
	}
	err = s.eng.ExecWrite(ctx, func(rw *sqlitedb.DB) error {
		results, err := rw.Transaction(ctx, stmts)
		if err != nil {
			return locales.Wrap(locales.SessionErrWriteQueue(err.Error()), err)
		}
		if results[0].Changes == 0 {
			return ErrQueueFull
		}
		return nil
	})
	if err != nil {
		return QueueItem{}, err
	}
	return item, nil
}

// Dequeue 弹出队首可执行待发消息（自动跳过已受理待补存的恢复项）；队列为空时 ok 为 false。
func (s *Store) Dequeue(ctx context.Context, sessionID string) (QueueItem, bool, error) {
	var (
		out QueueItem
		ok  bool
	)
	err := s.eng.ExecWrite(ctx, func(rw *sqlitedb.DB) error {
		rows, err := rw.Query(ctx, "SELECT id, body FROM queue WHERE session_id = ? ORDER BY seq", sessionID)
		if err != nil {
			return locales.Wrap(locales.SessionErrReadQueueHead(err.Error()), err)
		}
		for _, rawRow := range rows.Values {
			row := sqlitedb.RowOf(rawRow)
			id, okID := row.Raw(0).(string)
			body, okBody := row.Raw(1).(string)
			if !okID || !okBody {
				return errors.New(locales.SessionErrParseQueueHead("invalid queue row"))
			}
			var item QueueItem
			if err := json.Unmarshal([]byte(body), &item); err != nil {
				return locales.Wrap(locales.SessionErrParseQueueHead(err.Error()), err)
			}
			if item.AcceptedPendingPersist {
				continue
			}
			if _, err := rw.Execute(ctx, "DELETE FROM queue WHERE id = ? AND session_id = ?", id, sessionID); err != nil {
				return locales.Wrap(locales.SessionErrRemoveQueueHead(err.Error()), err)
			}
			out = item
			ok = true
			return nil
		}
		return nil
	})
	return out, ok, err
}

// RemoveQueueItem 删除指定 id 的排队消息。
func (s *Store) RemoveQueueItem(ctx context.Context, sessionID, itemID string) error {
	return s.eng.ExecWrite(ctx, func(rw *sqlitedb.DB) error {
		if _, err := rw.Execute(ctx, "DELETE FROM queue WHERE id = ? AND session_id = ?", itemID, sessionID); err != nil {
			return locales.Wrap(locales.SessionErrDeleteQueue(err.Error()), err)
		}
		return nil
	})
}

// SameQueuedMessage 按转交内容复核消息身份，插话和排序调整不改变消息（显式排除 Steered），已受理待补存的记录归恢复流程。
func (q QueueItem) SameQueuedMessage(accepted QueueItem) bool {
	return !q.AcceptedPendingPersist &&
		q.ID == accepted.ID &&
		q.CreatedAt == accepted.CreatedAt &&
		q.Text == accepted.Text &&
		q.DisplayText == accepted.DisplayText &&
		q.Origin == accepted.Origin &&
		q.ChildID == accepted.ChildID &&
		q.FromPlugin == accepted.FromPlugin &&
		recordDeliveryMetaEqual(q.Delivery, accepted.Delivery) &&
		recordOutcomeReplyEqual(q.OutcomeReply, accepted.OutcomeReply) &&
		slices.Equal(q.FileRefs, accepted.FileRefs) &&
		(len(q.Attachments) == 0 && len(accepted.Attachments) == 0 || reflect.DeepEqual(q.Attachments, accepted.Attachments))
}

func recordDeliveryMetaEqual(a, b *RecordDeliveryMeta) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.FromPlugin == b.FromPlugin &&
		a.Kind == b.Kind &&
		a.SourceSession == b.SourceSession &&
		a.TargetSession == b.TargetSession &&
		a.ToolCallID == b.ToolCallID &&
		a.Status == b.Status &&
		a.Summary == b.Summary &&
		bytes.Equal(a.Details, b.Details)
}

func recordOutcomeReplyEqual(a, b *RecordOutcomeReply) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}

// RemoveTransferredQueueItem 在写队列内复核原消息，防止转交重试误删同 ID 的新项。
func (s *Store) RemoveTransferredQueueItem(ctx context.Context, sessionID string, accepted QueueItem) error {
	return s.eng.ExecWrite(ctx, func(rw *sqlitedb.DB) error {
		rows, err := rw.Query(ctx, "SELECT body FROM queue WHERE session_id = ? AND id = ? AND created_at = ?", sessionID, accepted.ID, accepted.CreatedAt)
		if err != nil || len(rows.Values) == 0 {
			return err
		}
		body, ok := sqlitedb.RowOf(rows.Values[0]).Raw(0).(string)
		if !ok {
			return errors.New(locales.SessionErrParseQueue("invalid queue row"))
		}
		var item QueueItem
		if err := json.Unmarshal([]byte(body), &item); err != nil {
			return locales.Wrap(locales.SessionErrParseQueue(err.Error()), err)
		}
		if !item.SameQueuedMessage(accepted) {
			return nil
		}
		_, err = rw.Execute(ctx, "DELETE FROM queue WHERE id = ? AND session_id = ? AND body = ?", accepted.ID, sessionID, body)
		if err != nil {
			return locales.Wrap(locales.SessionErrDeleteQueue(err.Error()), err)
		}
		return nil
	})
}

// MoveQueueItem 将排队消息向上（delta < 0）或向下（delta > 0）移动指定步数，按顺序插入目标位并重排区间 seq。
// Steered 插话项不可拖动，普通项也不能越过 Steered 插话区。
func (s *Store) MoveQueueItem(ctx context.Context, sessionID, itemID string, delta int) error {
	if delta == 0 {
		return nil
	}
	return s.eng.ExecWrite(ctx, func(rw *sqlitedb.DB) error {
		rows, err := rw.Query(ctx, "SELECT id, seq, body FROM queue WHERE session_id = ? ORDER BY seq", sessionID)
		if err != nil {
			return locales.Wrap(locales.SessionErrReadQueueOrder(err.Error()), err)
		}
		type entry struct {
			id      string
			seq     int
			steered bool
			locked  bool
		}
		entries := make([]entry, 0, len(rows.Values))
		idx := -1
		pinnedCount := 0
		for _, r := range rows.Values {
			row := sqlitedb.RowOf(r)
			id := row.String(0)
			if id == "" {
				continue
			}
			var item QueueItem
			if raw := row.String(2); raw != "" {
				// 历史坏载荷按非插话项保底参与排序，避免单条损坏锁死整条队列重排。
				_ = json.Unmarshal([]byte(raw), &item)
			}
			if item.AcceptedPendingPersist {
				continue
			}
			e := entry{id: id, seq: row.Int(1), steered: item.Steered, locked: item.Steered}
			if e.locked {
				pinnedCount++
			}
			if e.id == itemID {
				idx = len(entries)
			}
			entries = append(entries, e)
		}
		if idx < 0 || entries[idx].locked {
			return nil
		}
		target := min(max(idx+delta, pinnedCount), len(entries)-1)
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
		lo := min(idx, target)
		hi := max(idx, target)
		stmts := make([]sqlitedb.Statement, 0, hi-lo+1)
		for i := lo; i <= hi; i++ {
			stmts = append(stmts, sqlitedb.Statement{
				SQL:  "UPDATE queue SET seq = ? WHERE id = ? AND session_id = ?",
				Args: []any{seqs[i], reordered[i].id, sessionID},
			})
		}
		_, err = rw.Transaction(ctx, stmts)
		return err
	})
}

// PromoteQueueItem 将队列中指定项提升至插话区末尾（steer=true）或普通队列队首（steer=false）。
func (s *Store) PromoteQueueItem(ctx context.Context, sessionID, itemID string, steer bool) error {
	return s.eng.ExecWrite(ctx, func(rw *sqlitedb.DB) error {
		rows, err := rw.Query(ctx, "SELECT id, seq, body FROM queue WHERE session_id = ? ORDER BY seq", sessionID)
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
			row := sqlitedb.RowOf(r)
			id := row.String(0)
			if id == "" {
				continue
			}
			var it QueueItem
			if err := json.Unmarshal([]byte(row.String(2)), &it); err != nil {
				continue
			}
			if it.AcceptedPendingPersist {
				continue
			}
			if id == itemID {
				idx = len(list)
			}
			list = append(list, rowItem{id: id, seq: row.Int(1), item: it})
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

		stmts := make([]sqlitedb.Statement, 0, len(reordered))
		for i, e := range reordered {
			body, mErr := json.Marshal(e.item)
			if mErr != nil {
				return mErr
			}
			stmts = append(stmts, sqlitedb.Statement{
				SQL:  "UPDATE queue SET seq = ?, body = ? WHERE id = ? AND session_id = ?",
				Args: []any{seqs[i], string(body), e.id, sessionID},
			})
		}
		_, err = rw.Transaction(ctx, stmts)
		return err
	})
}

// DemoteSteered 在单事务内按原相对顺序洗白指定会话全部 Steered 项，并按 moveToTail 统一置队首或队尾。
func (s *Store) DemoteSteered(ctx context.Context, sessionID string, moveToTail bool) error {
	return s.eng.ExecWrite(ctx, func(rw *sqlitedb.DB) error {
		rows, err := rw.Query(ctx, "SELECT id, seq, body FROM queue WHERE session_id = ? ORDER BY seq", sessionID)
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
			row := sqlitedb.RowOf(r)
			id := row.String(0)
			if id == "" {
				continue
			}
			var it QueueItem
			if err := json.Unmarshal([]byte(row.String(2)), &it); err != nil {
				continue
			}
			// 已由外部引擎受理待补存的恢复项严禁在轮末被洗白为普通排队项。
			if it.AcceptedPendingPersist {
				continue
			}
			e := rowItem{id: id, seq: row.Int(1), item: it}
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
		stmts := make([]sqlitedb.Statement, 0, len(reordered))
		for i, e := range reordered {
			body, mErr := json.Marshal(e.item)
			if mErr != nil {
				return mErr
			}
			stmts = append(stmts, sqlitedb.Statement{
				SQL:  "UPDATE queue SET seq = ?, body = ? WHERE id = ? AND session_id = ?",
				Args: []any{seqs[i], string(body), e.id, sessionID},
			})
		}
		_, err = rw.Transaction(ctx, stmts)
		return err
	})
}

// UnsteerAll 在冷启动时先对账清理已落盘残留并补存引擎已受理但未落盘的插话，
// 再将剩余真正未受理的 Steered 插话标记洗白为普通排队消息，避免崩溃重开后误触发插话状态或重复发送。
func (s *Store) UnsteerAll(ctx context.Context) error {
	return s.eng.ExecWrite(ctx, func(rw *sqlitedb.DB) error {
		reconcileErr := reconcileAllAcceptedQueuesOn(ctx, rw)
		rows, err := rw.Query(ctx, "SELECT id, session_id, body FROM queue")
		if err != nil {
			return err
		}
		var stmts []sqlitedb.Statement
		for _, r := range rows.Values {
			row := sqlitedb.RowOf(r)
			if row.Len() < 3 {
				continue
			}
			id := row.String(0)
			sid := row.String(1)
			var it QueueItem
			if err := json.Unmarshal([]byte(row.String(2)), &it); err != nil || !it.Steered || it.AcceptedPendingPersist {
				continue
			}
			it.Steered = false
			body, mErr := json.Marshal(it)
			if mErr != nil {
				continue
			}
			stmts = append(stmts, sqlitedb.Statement{
				SQL:  "UPDATE queue SET body = ? WHERE id = ? AND session_id = ?",
				Args: []any{string(body), id, sid},
			})
		}
		if len(stmts) > 0 {
			if _, err = rw.Transaction(ctx, stmts); err != nil {
				return err
			}
		}
		return reconcileErr
	})
}
