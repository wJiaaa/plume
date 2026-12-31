// steer_recovery.go 实现外部引擎已受理插话的恢复依据持久化、跨表幂等去重清理与原位原子补存。
package session

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"time"

	"plume/internal/core/llm"
	"plume/internal/infra/locales"
	"plume/internal/infra/storage/sqlitedb"
)

// ReconcileQueueResult 报告单次会话队列对账恢复的补存、清理与仍待补存计数。
type ReconcileQueueResult struct {
	Recovered int
	Pruned    int
	Pending   int
}

// LatestRecordSeq 无锁只读返回会话当前已落盘的最大记录序号；无记录时返回 -1。
func (s *Store) LatestRecordSeq(ctx context.Context, sessionID string) (int, error) {
	if s == nil || sessionID == "" {
		return -1, nil
	}
	row, ok, err := s.eng.QueryRowRO(ctx, "SELECT COALESCE(MAX(seq), -1) FROM records WHERE session_id = ?", sessionID)
	if err != nil {
		return -1, locales.Wrap(locales.SessionErrReadSeq(sessionID, err.Error()), err)
	}
	if !ok {
		return -1, nil
	}
	return row.Int(0), nil
}

// ListAcceptedPendingSteers 无锁只读返回会话内所有已由外部引擎受理但尚未落盘到 records 的插话恢复项。
func (s *Store) ListAcceptedPendingSteers(ctx context.Context, sessionID string) ([]QueueItem, error) {
	rows, err := s.eng.QueryRowsRO(ctx, "SELECT body FROM queue WHERE session_id = ? ORDER BY seq", sessionID)
	if err != nil {
		return nil, locales.Wrap(locales.SessionErrReadQueue(sessionID, err.Error()), err)
	}
	all, err := decodeQueueRows(rows.Values)
	if err != nil {
		return nil, err
	}
	var pending []QueueItem
	for _, it := range all {
		if it.AcceptedPendingPersist {
			pending = append(pending, it)
		}
	}
	return pending, nil
}

// MarkQueueItemAccepted 在外部引擎已受理插话但 records 写盘失败时，将原队列项标记并落盘为待补存恢复依据。
// 若同会话 records 中已存在相同 ClientID，则直接幂等删除残留 queue 行而不再保留待补存项。
func (s *Store) MarkQueueItemAccepted(ctx context.Context, sessionID string, item QueueItem, anchorAfterSeq int) error {
	if s == nil || sessionID == "" || item.ID == "" {
		return nil
	}
	nowMs := time.Now().UnixMilli()
	item.Steered = true
	item.AcceptedPendingPersist = true
	item.AcceptedAnchorSeq = anchorAfterSeq
	item.AcceptedAt = cmp.Or(item.AcceptedAt, nowMs)
	item.CreatedAt = cmp.Or(item.CreatedAt, item.AcceptedAt)
	body, err := json.Marshal(item)
	if err != nil {
		return err
	}
	return s.eng.ExecWrite(ctx, func(rw *sqlitedb.DB) error {
		recs, err := recordsOn(ctx, rw, sessionID)
		if err != nil {
			return err
		}
		for _, r := range recs {
			if r.ClientID == item.ID {
				_, delErr := rw.Execute(ctx, "DELETE FROM queue WHERE id = ? AND session_id = ?", item.ID, sessionID)
				return delErr
			}
		}
		rows, err := rw.Query(ctx, "SELECT 1 FROM queue WHERE id = ? AND session_id = ? LIMIT 1", item.ID, sessionID)
		if err != nil {
			return locales.Wrap(locales.SessionErrWriteQueue(err.Error()), err)
		}
		if len(rows.Values) > 0 {
			if _, err := rw.Execute(ctx, "UPDATE queue SET body = ? WHERE id = ? AND session_id = ?", string(body), item.ID, sessionID); err != nil {
				return locales.Wrap(locales.SessionErrWriteQueue(err.Error()), err)
			}
			return nil
		}
		_, err = rw.Execute(ctx, `
			INSERT INTO queue (id, session_id, seq, body, created_at)
			VALUES (?, ?, (SELECT COALESCE(MAX(seq), -1) + 1 FROM queue WHERE session_id = ?), ?, ?)
		`, item.ID, sessionID, sessionID, string(body), item.CreatedAt)
		if err != nil {
			return locales.Wrap(locales.SessionErrWriteQueue(err.Error()), err)
		}
		return nil
	})
}

// ReconcileAcceptedQueue 在单写锁内对账指定会话的 queue 与 records 表：
// 1. 删除 ID 已存在于 records.ClientID 的残留队列项（防止删队列写败后重开复活重发）；
// 2. 将 AcceptedPendingPersist 项按原锚点顺序原子原位插入 records 并同事务移除 queue 恢复项。
func (s *Store) ReconcileAcceptedQueue(ctx context.Context, sessionID string) (ReconcileQueueResult, error) {
	if s == nil || sessionID == "" {
		return ReconcileQueueResult{}, nil
	}
	var res ReconcileQueueResult
	err := s.eng.ExecWrite(ctx, func(rw *sqlitedb.DB) error {
		var rErr error
		res, rErr = reconcileAcceptedQueueOn(ctx, rw, sessionID)
		return rErr
	})
	return res, err
}

func reconcileAllAcceptedQueuesOn(ctx context.Context, rw *sqlitedb.DB) error {
	rows, err := rw.Query(ctx, "SELECT DISTINCT session_id FROM queue")
	if err != nil {
		return err
	}
	var firstErr error
	for _, r := range rows.Values {
		sid := sqlitedb.RowOf(r).String(0)
		if sid == "" {
			continue
		}
		if _, rErr := reconcileAcceptedQueueOn(ctx, rw, sid); rErr != nil && firstErr == nil {
			firstErr = rErr
		}
	}
	return firstErr
}

func reconcileAcceptedQueueOn(ctx context.Context, rw *sqlitedb.DB, sessionID string) (ReconcileQueueResult, error) {
	var res ReconcileQueueResult
	qRows, err := rw.Query(ctx, "SELECT id, body FROM queue WHERE session_id = ? ORDER BY seq", sessionID)
	if err != nil {
		return res, locales.Wrap(locales.SessionErrReadQueue(sessionID, err.Error()), err)
	}
	if len(qRows.Values) == 0 {
		return res, nil
	}
	recs, err := recordsOn(ctx, rw, sessionID)
	if err != nil {
		return res, err
	}
	existingIDs := make(map[string]bool, len(recs))
	for _, r := range recs {
		if r.ClientID != "" {
			existingIDs[r.ClientID] = true
		}
	}

	var (
		pruneStmts []sqlitedb.Statement
		pending    []QueueItem
	)
	for _, rawRow := range qRows.Values {
		row := sqlitedb.RowOf(rawRow)
		id := row.String(0)
		if id != "" && existingIDs[id] {
			pruneStmts = append(pruneStmts, sqlitedb.Statement{
				SQL:  "DELETE FROM queue WHERE id = ? AND session_id = ?",
				Args: []any{id, sessionID},
			})
			continue
		}
		var item QueueItem
		if err := json.Unmarshal([]byte(row.String(1)), &item); err != nil || !item.AcceptedPendingPersist {
			continue
		}
		if item.ID == "" {
			item.ID = id
		}
		pending = append(pending, item)
	}

	var firstErr error
	if len(pruneStmts) > 0 {
		if _, err := rw.Transaction(ctx, pruneStmts); err != nil {
			firstErr = locales.Wrap(locales.SessionErrDeleteQueue(err.Error()), err)
		} else {
			res.Pruned += len(pruneStmts)
		}
	}

	for i := range pending {
		pruned, recErr := recoverOneAcceptedSteerOn(ctx, rw, sessionID, pending[i])
		if recErr != nil {
			res.Pending++
			if firstErr == nil {
				firstErr = recErr
			}
			continue
		}
		if pruned {
			res.Pruned++
			continue
		}
		res.Recovered++
		// 因为当前待补存项已插入在原锚点之后并令后续 records.seq 顺延 +1，
		// 所以同批尚未处理的同锚点或更晚锚点项需同步顺延 +1，确保多条连续插话保序。
		for j := i + 1; j < len(pending); j++ {
			if pending[j].AcceptedAnchorSeq >= pending[i].AcceptedAnchorSeq {
				pending[j].AcceptedAnchorSeq++
			}
		}
	}
	return res, firstErr
}

func recoverOneAcceptedSteerOn(ctx context.Context, rw *sqlitedb.DB, sessionID string, item QueueItem) (pruned bool, err error) {
	summary, _, err := readSummaryOn(ctx, rw, sessionID)
	if err != nil {
		return false, err
	}
	recs, err := recordsOn(ctx, rw, sessionID)
	if err != nil {
		return false, err
	}
	for _, r := range recs {
		if item.ID != "" && r.ClientID == item.ID {
			if _, delErr := rw.Execute(ctx, "DELETE FROM queue WHERE id = ? AND session_id = ?", item.ID, sessionID); delErr != nil {
				return false, locales.Wrap(locales.SessionErrDeleteQueue(delErr.Error()), delErr)
			}
			return true, nil
		}
	}

	insertSeq := 0
	if len(recs) > 0 {
		maxSeq := recs[len(recs)-1].Seq
		if item.AcceptedAnchorSeq >= 0 {
			insertSeq = min(item.AcceptedAnchorSeq+1, maxSeq+1)
		}
	}
	insertIdx := len(recs)
	needShift := false
	for idx, r := range recs {
		if r.Seq >= insertSeq {
			insertIdx = idx
			needShift = true
			break
		}
	}

	content := append([]llm.Content(nil), item.Attachments...)
	if item.Text != "" || len(content) == 0 {
		content = append(content, llm.Content{Type: "text", Text: item.Text})
	}
	nowMs := time.Now().UnixMilli()
	msg := llm.Message{
		Role:        llm.RoleUser,
		Content:     content,
		DisplayText: item.DisplayText,
		Attachments: append([]llm.FileAttachment(nil), item.FileRefs...),
		Timestamp:   cmp.Or(item.AcceptedAt, item.CreatedAt, nowMs),
		Steered:     true,
	}
	rec := Record{
		Seq:        insertSeq,
		ClientID:   item.ID,
		Message:    msg,
		Origin:     item.Origin,
		FromPlugin: item.FromPlugin,
	}
	msgBody, err := marshalRecordBody(rec)
	if err != nil {
		return false, err
	}

	stmts := make([]sqlitedb.Statement, 0, 12)
	if needShift {
		var shiftErr error
		stmts, shiftErr = appendSteerShiftStatementsOn(ctx, rw, sessionID, insertSeq, insertIdx, stmts)
		if shiftErr != nil {
			return false, shiftErr
		}
	}
	stmts = append(stmts, sqlitedb.Statement{
		SQL:  "INSERT INTO records (session_id, seq, body) VALUES (?, ?, ?)",
		Args: []any{sessionID, insertSeq, string(msgBody)},
	})
	stmts = appendRecordFTSInsert(stmts, sessionID, insertSeq, msg, nil)
	stmts = appendMediaRefInserts(stmts, sessionID, msg, nowMs)
	summary.UpdatedAt = nowMs
	summary.MessageCount = len(recs) + 1
	updateSum, err := updateSummaryStatement(sessionID, summary)
	if err != nil {
		return false, err
	}
	stmts = append(stmts, updateSum)
	stmts = append(stmts, sqlitedb.Statement{
		SQL:  "DELETE FROM queue WHERE id = ? AND session_id = ?",
		Args: []any{item.ID, sessionID},
	})
	if _, err := rw.Transaction(ctx, stmts); err != nil {
		return false, locales.Wrap(locales.SessionErrAppendMessage(sessionID, err.Error()), err)
	}
	return false, nil
}

func appendSteerShiftStatementsOn(
	ctx context.Context,
	rw *sqlitedb.DB,
	sessionID string,
	insertSeq, insertIdx int,
	stmts []sqlitedb.Statement,
) ([]sqlitedb.Statement, error) {
	// 因为 records 有 UNIQUE(session_id, seq) 约束且 SQLite 逐行校验，
	// 所以先映射至严格负区间再翻回正数，避免顺延 +1 时与尚未更新的相邻行冲突。
	stmts = append(stmts,
		sqlitedb.Statement{
			SQL:  "UPDATE records SET seq = -(seq + 1) WHERE session_id = ? AND seq >= ?",
			Args: []any{sessionID, insertSeq},
		},
		sqlitedb.Statement{
			SQL:  "UPDATE records SET seq = -seq WHERE session_id = ? AND seq < 0",
			Args: []any{sessionID},
		},
		sqlitedb.Statement{
			SQL:  "UPDATE trace_events SET record_seq = record_seq + 1 WHERE session_id = ? AND record_seq >= ?",
			Args: []any{sessionID, insertSeq},
		},
	)
	uiStmts, err := shiftedNativeUIStateStatementsOn(ctx, rw, sessionID, insertSeq)
	if err != nil {
		return nil, err
	}
	stmts = append(stmts, uiStmts...)
	ctxStmt, err := shiftedContextStatementOn(ctx, rw, sessionID, insertSeq, insertIdx)
	if err != nil {
		return nil, err
	}
	if ctxStmt != nil {
		stmts = append(stmts, *ctxStmt)
	}
	return stmts, nil
}

type nativeUIKeyShift struct {
	oldSeq int
	oldKey string
	newKey string
}

func shiftedNativeUIStateStatementsOn(ctx context.Context, rw *sqlitedb.DB, sessionID string, insertSeq int) ([]sqlitedb.Statement, error) {
	rows, err := rw.Query(ctx, "SELECT block_key FROM native_ui_states WHERE session_id = ? AND block_key LIKE 'seq:%'", sessionID)
	if err != nil {
		return nil, err
	}
	var shifts []nativeUIKeyShift
	for _, r := range rows.Values {
		oldKey := sqlitedb.RowOf(r).String(0)
		newKey, oldSeq, ok := shiftNativeUIStateKey(oldKey, insertSeq)
		if ok {
			shifts = append(shifts, nativeUIKeyShift{oldSeq: oldSeq, oldKey: oldKey, newKey: newKey})
		}
	}
	if len(shifts) == 0 {
		return nil, nil
	}
	// 按原 seq 严格降序更新 block_key，避免同后缀相邻序号递增 +1 时撞击 PRIMARY KEY(session_id, block_key)。
	slices.SortFunc(shifts, func(a, b nativeUIKeyShift) int {
		if c := cmp.Compare(b.oldSeq, a.oldSeq); c != 0 {
			return c
		}
		return cmp.Compare(b.oldKey, a.oldKey)
	})
	stmts := make([]sqlitedb.Statement, 0, len(shifts))
	for _, s := range shifts {
		stmts = append(stmts, sqlitedb.Statement{
			SQL:  "UPDATE native_ui_states SET block_key = ? WHERE session_id = ? AND block_key = ?",
			Args: []any{s.newKey, sessionID, s.oldKey},
		})
	}
	return stmts, nil
}

func shiftNativeUIStateKey(blockKey string, insertSeq int) (string, int, bool) {
	if !strings.HasPrefix(blockKey, "seq:") {
		return "", 0, false
	}
	rest := blockKey[len("seq:"):]
	sep := strings.IndexByte(rest, ':')
	if sep <= 0 {
		return "", 0, false
	}
	seq, err := strconv.Atoi(rest[:sep])
	if err != nil || seq < insertSeq {
		return "", 0, false
	}
	return "seq:" + strconv.Itoa(seq+1) + rest[sep:], seq, true
}

func shiftedContextStatementOn(ctx context.Context, rw *sqlitedb.DB, sessionID string, insertSeq, insertIdx int) (*sqlitedb.Statement, error) {
	rawCtx, err := readContextRawOn(ctx, rw, sessionID)
	if err != nil || strings.TrimSpace(rawCtx) == "" {
		return nil, err
	}
	cur, err := parseContextRecordStrict(rawCtx)
	if err != nil {
		return nil, locales.Wrap(locales.SessionErrUpdate(sessionID, err.Error()), err)
	}
	changed := false
	for i := range cur.Runs {
		if cur.Runs[i].AfterSeq >= insertSeq {
			cur.Runs[i].AfterSeq++
			changed = true
		}
	}
	for i := range cur.Compactions {
		if cur.Compactions[i].KeptFrom >= insertIdx {
			cur.Compactions[i].KeptFrom++
			changed = true
		}
	}
	if !changed {
		return nil, nil
	}
	body, err := json.Marshal(cur)
	if err != nil {
		return nil, err
	}
	return &sqlitedb.Statement{
		SQL:  "UPDATE sessions SET context = ? WHERE id = ?",
		Args: []any{string(body), sessionID},
	}, nil
}

// BumpContextPolicy 原子递增策略修订号；tighten=true（策略收紧/隔离变更）时同时递增 Epoch 并置外部引擎待重置。
func (s *Store) BumpContextPolicy(ctx context.Context, sessionID string, tighten bool) (ContextState, error) {
	if s == nil || s.eng == nil || strings.TrimSpace(sessionID) == "" {
		return ContextState{}, nil
	}
	var out ContextState
	err := s.UpdateContext(ctx, sessionID, func(cur *ContextRecord) {
		cur.State.PolicyRevision++
		if tighten {
			cur.State.Epoch++
			if !cur.EngineBinding.IsZero() {
				cur.EngineBinding.PendingReset = true
			}
		}
		out = cur.State
	})
	return out, err
}

// BumpContextEpoch 原子递增上下文 Epoch，并按需标记已绑定的外部执行引擎需开干净新会话重置。
func (s *Store) BumpContextEpoch(ctx context.Context, sessionID string, markEngineReset bool) (ContextState, error) {
	if s == nil || s.eng == nil || strings.TrimSpace(sessionID) == "" {
		return ContextState{}, nil
	}
	var out ContextState
	err := s.UpdateContext(ctx, sessionID, func(cur *ContextRecord) {
		cur.State.Epoch++
		if markEngineReset && !cur.EngineBinding.IsZero() {
			cur.EngineBinding.PendingReset = true
		}
		out = cur.State
	})
	return out, err
}

// MarkEnginePendingReset 在外部引擎执行重置前持久化 PendingReset=true，确保重启或中途失败后下一轮必重试干净重置。
func (s *Store) MarkEnginePendingReset(ctx context.Context, sessionID, engineID, instanceGen string) (EngineBinding, error) {
	if s == nil || s.eng == nil || strings.TrimSpace(sessionID) == "" {
		return EngineBinding{}, nil
	}
	var out EngineBinding
	err := s.UpdateContext(ctx, sessionID, func(cur *ContextRecord) {
		if cur.EngineBinding == nil {
			cur.EngineBinding = &EngineBinding{}
		}
		if id := strings.TrimSpace(engineID); id != "" {
			cur.EngineBinding.EngineID = id
		}
		if gen := strings.TrimSpace(instanceGen); gen != "" {
			cur.EngineBinding.InstanceGeneration = gen
		}
		cur.EngineBinding.PendingReset = true
		out = *cur.EngineBinding
	})
	return out, err
}

// ConfirmEngineBinding 仅在外部引擎确认受理干净会话后落盘绑定并清除 PendingReset；
// 若在途期间会话 Epoch 已被并发撤销推进，则保留 PendingReset=true 绝不提前放行。
func (s *Store) ConfirmEngineBinding(ctx context.Context, sessionID, engineID, instanceGen string, contextEpoch uint64) (EngineBinding, error) {
	if s == nil || s.eng == nil || strings.TrimSpace(sessionID) == "" {
		return EngineBinding{}, nil
	}
	var out EngineBinding
	err := s.UpdateContext(ctx, sessionID, func(cur *ContextRecord) {
		if cur.EngineBinding == nil {
			cur.EngineBinding = &EngineBinding{}
		}
		if id := strings.TrimSpace(engineID); id != "" {
			cur.EngineBinding.EngineID = id
		}
		cur.EngineBinding.InstanceGeneration = strings.TrimSpace(instanceGen)
		cur.EngineBinding.ContextEpoch = contextEpoch
		cur.EngineBinding.PendingReset = contextEpoch < cur.State.Epoch
		out = *cur.EngineBinding
	})
	return out, err
}

// RevokeContextPrivacy 原子推进隐私撤销代际与上下文 Epoch、标记外部引擎待重置，并通过 Views 视图遮蔽已撤销工具结果，
// 确保在途旧世代计划被 RequestGate 拦截且后续请求立即停止携带已撤销内容。
func (s *Store) RevokeContextPrivacy(ctx context.Context, sessionID string, toolUseIDs []string, maskNote string) error {
	if s == nil || s.eng == nil || strings.TrimSpace(sessionID) == "" {
		return nil
	}
	note := strings.TrimSpace(maskNote)
	if note == "" {
		note = "[privacy revoked]"
	}
	return s.UpdateContext(ctx, sessionID, func(cur *ContextRecord) {
		cur.State.RevocationGen++
		cur.State.Epoch++
		cur.State.PolicyRevision++
		if !cur.EngineBinding.IsZero() {
			cur.EngineBinding.PendingReset = true
		}
		var masked bool
		for _, rawID := range toolUseIDs {
			id := strings.TrimSpace(rawID)
			if id == "" {
				continue
			}
			if cur.Views == nil {
				cur.Views = map[string][]string{}
			}
			cur.Views[id] = []string{note}
			masked = true
		}
		if masked {
			cur.ViewsAt = time.Now().UnixMilli()
		}
	})
}
