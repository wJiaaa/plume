// letter_store.go 实现 LetterLedger 基于 L0 sqlitedb 的 <DataDir>/letters.db Schema v1 写穿持久化、
// 启动期状态收敛（queued -> held("restarted")、awaiting 保留、终态裁剪 500 条）、
// 人工审批放行/拒收/策略重判、精准已读回复结算、孤儿清理（PruneOrphans）与幂等关闭。
// 核心入口：OpenLetterLedger、OpenLetterLedgerAt、ApproveLetter、RefuseLetter、RejudgeAwaiting、MarkRepliedForReadLetters、CloseForSession、PruneOrphans、Close。
package delivery

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"plume/internal/infra/storage/sqlitedb"
)

const letterLedgerSQLiteSchemaVersion = 1

var letterLedgerSchemaSpec = sqlitedb.SchemaSpec{
	CurrentVersion: letterLedgerSQLiteSchemaVersion,
	BaselineDDL: []string{
		`CREATE TABLE IF NOT EXISTS letters (
			id              TEXT PRIMARY KEY,
			from_session_id TEXT NOT NULL,
			to_session_id   TEXT NOT NULL,
			fate            TEXT NOT NULL,
			reason          TEXT NOT NULL DEFAULT '',
			updated_at      INTEGER NOT NULL,
			payload         TEXT NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_letters_to   ON letters(to_session_id, fate)`,
		`CREATE INDEX IF NOT EXISTS idx_letters_from ON letters(from_session_id, updated_at DESC)`,
	},
}

const letterUpsertSQL = `INSERT INTO letters (
	id, from_session_id, to_session_id, fate, reason, updated_at, payload
) VALUES (?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(id) DO UPDATE SET
	from_session_id = excluded.from_session_id,
	to_session_id   = excluded.to_session_id,
	fate            = excluded.fate,
	reason          = excluded.reason,
	updated_at      = excluded.updated_at,
	payload         = excluded.payload`

// OpenLetterLedger 在指定数据目录下打开 <dataDir>/letters.db（Schema v1）并执行一次性启动收敛：
// 所有 queued 来信收敛为 held("restarted")，awaiting 原样保留，非未决记录裁剪至最新 500 条；
// 返回持久化账本句柄与待注入 CollabHub.Rehydrate 的全部 held 来信列表。
func OpenLetterLedger(dataDir string) (*LetterLedger, []PeerLetter, error) {
	dir := strings.TrimSpace(dataDir)
	if dir == "" {
		return nil, nil, fmt.Errorf("letter ledger requires non-empty dataDir")
	}
	return OpenLetterLedgerAt(filepath.Join(dir, "letters.db"))
}

// OpenLetterLedgerAt 在指定文件路径打开 letters.db（Schema v1）并执行启动状态收敛与终态裁剪。
func OpenLetterLedgerAt(dbPath string) (*LetterLedger, []PeerLetter, error) {
	ctx := context.Background()
	eng, err := sqlitedb.Open(ctx, sqlitedb.Config{
		Path:             dbPath,
		Schema:           letterLedgerSchemaSpec,
		WALCheckInterval: 16,
	})
	if err != nil {
		return nil, nil, fmt.Errorf("letter ledger open %q: %w", dbPath, err)
	}

	rows, err := eng.QueryRowsRO(ctx, `SELECT payload FROM letters ORDER BY updated_at ASC, id ASC`)
	if err != nil {
		_ = eng.Close()
		return nil, nil, fmt.Errorf("letter ledger load %q: %w", dbPath, err)
	}

	now := time.Now()
	loaded := make([]LetterReceipt, 0, len(rows.Values))
	var txStmts []sqlitedb.Statement
	for _, r := range rows.Values {
		raw := sqlitedb.RowOf(r).String(0)
		if strings.TrimSpace(raw) == "" {
			continue
		}
		var rec LetterReceipt
		if uErr := json.Unmarshal([]byte(raw), &rec); uErr != nil {
			log.Printf("plume: letter ledger skip malformed row: %v", uErr)
			continue
		}
		rec.Letter.ID = strings.TrimSpace(rec.Letter.ID)
		if rec.Letter.ID == "" {
			continue
		}
		// 历史未迁移的 dropped 字段在读入边界一次性折算为 refused，保持内存单轨。
		if rec.Fate == "dropped" {
			rec.Fate = LetterRefused
			stmt, sErr := buildLetterUpsertStmt(rec)
			if sErr != nil {
				_ = eng.Close()
				return nil, nil, sErr
			}
			txStmts = append(txStmts, stmt)
		}
		// 进程重启后上一实例内存调度队列已丢失，将 queued 统一收敛为 held("restarted") 防止重启偷跑唤醒。
		if rec.Fate == LetterQueued {
			rec.Fate = LetterHeld
			rec.Reason = "restarted"
			rec.UpdatedAt = now
			stmt, sErr := buildLetterUpsertStmt(rec)
			if sErr != nil {
				_ = eng.Close()
				return nil, nil, sErr
			}
			txStmts = append(txStmts, stmt)
		}
		loaded = append(loaded, rec)
	}

	// 启动期对非未决记录（read/replied/refused/closed）按 updated_at DESC 裁剪保留最新 FatesKept(500) 条。
	var nonPendingIdx []int
	for i, rec := range loaded {
		if !rec.Fate.IsPending() {
			nonPendingIdx = append(nonPendingIdx, i)
		}
	}
	dropIDs := map[string]struct{}{}
	if len(nonPendingIdx) > FatesKept {
		slices.SortStableFunc(nonPendingIdx, func(a, b int) int {
			ra, rb := loaded[a], loaded[b]
			// 优先保留未回复的 read，同类按 UpdatedAt 降序保留最新 FatesKept 条。
			if ra.Fate.IsTerminal() != rb.Fate.IsTerminal() {
				if !ra.Fate.IsTerminal() {
					return -1
				}
				return 1
			}
			ta, tb := ra.UpdatedAt.UnixNano(), rb.UpdatedAt.UnixNano()
			if ta != tb {
				if ta > tb {
					return -1
				}
				return 1
			}
			return strings.Compare(rb.Letter.ID, ra.Letter.ID)
		})
		for _, idx := range nonPendingIdx[FatesKept:] {
			id := loaded[idx].Letter.ID
			dropIDs[id] = struct{}{}
			txStmts = append(txStmts, sqlitedb.Statement{
				SQL:  `DELETE FROM letters WHERE id = ?`,
				Args: []any{id},
			})
		}
	}

	if len(txStmts) > 0 {
		if _, txErr := eng.Tx(ctx, txStmts); txErr != nil {
			_ = eng.Close()
			return nil, nil, fmt.Errorf("letter ledger startup convergence: %w", txErr)
		}
	}

	ledger := NewLetterLedger()
	ledger.eng = eng
	var rehydrated []PeerLetter
	for _, rec := range loaded {
		if _, dropped := dropIDs[rec.Letter.ID]; dropped {
			continue
		}
		ledger.byID[rec.Letter.ID] = rec
		ledger.order = append(ledger.order, rec.Letter.ID)
		ledger.startupIDs[rec.Letter.ID] = struct{}{}
		if rec.Fate == LetterHeld {
			rehydrated = append(rehydrated, rec.Letter)
		}
	}
	return ledger, rehydrated, nil
}

// ApproveLetter 将处于 LetterAwaiting 的来信人工放行迁至 LetterQueued 并标记 Trusted=true，写穿落盘后返回更新后的来信。
func (l *LetterLedger) ApproveLetter(letterID string) (PeerLetter, bool) {
	id := strings.TrimSpace(letterID)
	if l == nil || id == "" {
		return PeerLetter{}, false
	}
	l.writeMu.Lock()
	l.mu.RLock()
	if l.closed {
		l.mu.RUnlock()
		l.writeMu.Unlock()
		return PeerLetter{}, false
	}
	rec, ok := l.byID[id]
	if !ok || rec.Fate != LetterAwaiting {
		l.mu.RUnlock()
		l.writeMu.Unlock()
		return PeerLetter{}, false
	}
	rec.Fate = LetterQueued
	rec.Reason = ""
	rec.Letter.Trusted = true
	rec.UpdatedAt = l.nowLocked()
	l.mu.RUnlock()

	cb, err := l.commitReceiptsWriteLocked(rec)
	l.writeMu.Unlock()
	if err != nil {
		return PeerLetter{}, false
	}
	if cb != nil {
		cb(rec)
	}
	return rec.Letter, true
}

// RefuseLetter 将处于 LetterAwaiting 的来信拒收迁至 LetterRefused，缺省原因为 "refused_by_user"。
func (l *LetterLedger) RefuseLetter(letterID, reason string) bool {
	id := strings.TrimSpace(letterID)
	if l == nil || id == "" {
		return false
	}
	l.mu.RLock()
	rec, ok := l.byID[id]
	l.mu.RUnlock()
	if !ok || rec.Fate != LetterAwaiting {
		return false
	}
	_, updated := l.Transition(id, LetterRefused, cmp.Or(strings.TrimSpace(reason), "refused_by_user"))
	return updated
}

// RejudgeAwaiting 在目标会话切换权限档位或来信策略后，重判该会话全部 LetterAwaiting 来信：
// 符合新策略放行的迁至 LetterQueued 并返回供调用方入队 Hub；新策略改为 refuse 的迁至 LetterRefused。
func (l *LetterLedger) RejudgeAwaiting(sessionID string, policy InboundPolicy, toMode string) []PeerLetter {
	sid := strings.TrimSpace(sessionID)
	if l == nil || sid == "" {
		return nil
	}
	l.writeMu.Lock()
	l.mu.RLock()
	if l.closed {
		l.mu.RUnlock()
		l.writeMu.Unlock()
		return nil
	}
	now := l.nowLocked()
	var changed []LetterReceipt
	var promoted []PeerLetter
	for _, id := range l.order {
		rec, ok := l.byID[id]
		if !ok || rec.Letter.ToSessionID != sid || rec.Fate != LetterAwaiting {
			continue
		}
		verdict := DecideInbound(policy, rec.Letter.FromMode, toMode)
		switch verdict {
		case VerdictQueue:
			rec.Fate = LetterQueued
			rec.Reason = ""
			rec.UpdatedAt = now
			changed = append(changed, rec)
			promoted = append(promoted, rec.Letter)
		case VerdictRefuse:
			rec.Fate = LetterRefused
			rec.Reason = "refused_by_policy"
			rec.UpdatedAt = now
			changed = append(changed, rec)
		}
	}
	l.mu.RUnlock()

	if len(changed) == 0 {
		l.writeMu.Unlock()
		return nil
	}
	cb, err := l.commitReceiptsWriteLocked(changed...)
	l.writeMu.Unlock()
	if err != nil {
		return nil
	}
	if cb != nil {
		for _, rec := range changed {
			cb(rec)
		}
	}
	return promoted
}

// MarkRepliedForReadLetters 精准结清目标会话收到的已读来信：
// 仅迁移当前严格处于 LetterRead、且发件方为 fromSessionID、收件方为 toSessionID 的来信（letterIDs 非空时进一步限定在该集合内）；
// 绝不误触 awaiting / queued / held 等尚未读取的新来信。
func (l *LetterLedger) MarkRepliedForReadLetters(toSessionID, fromSessionID string, letterIDs []string, replyRef string) int {
	toID := strings.TrimSpace(toSessionID)
	fromID := strings.TrimSpace(fromSessionID)
	if l == nil || toID == "" || fromID == "" {
		return 0
	}
	var allowed map[string]struct{}
	if len(letterIDs) > 0 {
		allowed = make(map[string]struct{}, len(letterIDs))
		for _, id := range letterIDs {
			if trimmed := strings.TrimSpace(id); trimmed != "" {
				allowed[trimmed] = struct{}{}
			}
		}
		if len(allowed) == 0 {
			return 0
		}
	}

	l.writeMu.Lock()
	l.mu.RLock()
	if l.closed {
		l.mu.RUnlock()
		l.writeMu.Unlock()
		return 0
	}
	now := l.nowLocked()
	var updated []LetterReceipt
	for _, id := range l.order {
		if allowed != nil {
			if _, hit := allowed[id]; !hit {
				continue
			}
		}
		rec, ok := l.byID[id]
		if !ok || rec.Fate != LetterRead {
			continue
		}
		if rec.Letter.ToSessionID != toID || rec.Letter.FromSessionID != fromID {
			continue
		}
		rec.Fate = LetterReplied
		rec.ReplyLetterID = strings.TrimSpace(replyRef)
		rec.Reason = ""
		rec.UpdatedAt = now
		updated = append(updated, rec)
	}
	l.mu.RUnlock()

	if len(updated) == 0 {
		l.writeMu.Unlock()
		return 0
	}
	cb, err := l.commitReceiptsWriteLocked(updated...)
	l.writeMu.Unlock()
	if err != nil {
		return 0
	}
	if cb != nil {
		for _, rec := range updated {
			cb(rec)
		}
	}
	return len(updated)
}

// CloseForSession 将所有发往指定会话且仍处于未决态（queued/awaiting/held）的来信结清为 LetterClosed。
func (l *LetterLedger) CloseForSession(sessionID, reason string) []LetterReceipt {
	sid := strings.TrimSpace(sessionID)
	if l == nil || sid == "" {
		return nil
	}
	l.writeMu.Lock()
	l.mu.RLock()
	if l.closed {
		l.mu.RUnlock()
		l.writeMu.Unlock()
		return nil
	}
	now := l.nowLocked()
	cleanReason := strings.TrimSpace(reason)
	var updated []LetterReceipt
	for _, id := range l.order {
		rec, ok := l.byID[id]
		if !ok || rec.Letter.ToSessionID != sid || !rec.Fate.IsPending() {
			continue
		}
		rec.Fate = LetterClosed
		rec.Reason = cleanReason
		rec.UpdatedAt = now
		updated = append(updated, rec)
	}
	l.mu.RUnlock()

	if len(updated) == 0 {
		l.writeMu.Unlock()
		return nil
	}
	cb, err := l.commitReceiptsWriteLocked(updated...)
	l.writeMu.Unlock()
	if err != nil {
		return nil
	}
	if cb != nil {
		for _, rec := range updated {
			cb(rec)
		}
	}
	return updated
}

// Close 幂等关闭底层 letters.db 引擎并阻止后续写操作。
func (l *LetterLedger) Close() error {
	if l == nil {
		return nil
	}
	var closeErr error
	l.closeOnce.Do(func() {
		l.writeMu.Lock()
		l.mu.Lock()
		l.closed = true
		eng := l.eng
		l.eng = nil
		l.mu.Unlock()
		l.writeMu.Unlock()
		if eng != nil {
			closeErr = eng.Close()
		}
	})
	return closeErr
}

// PruneOrphans 仅对启动加载的存量来信核验关联会话是否仍在 liveSessionIDs 中：
// 收件会话已删/归档的未决来信结清为 LetterClosed("session_deleted")；
// 收发双方均已不存在的终态来信从数据库与内存清除；绝不误清启动后异步新建会话的来信。
func (l *LetterLedger) PruneOrphans(liveSessionIDs map[string]bool) int {
	if l == nil {
		return 0
	}
	l.writeMu.Lock()
	l.mu.RLock()
	if l.closed {
		l.mu.RUnlock()
		l.writeMu.Unlock()
		return 0
	}
	now := l.nowLocked()
	var toClose []LetterReceipt
	var toDelete []string
	for _, id := range l.order {
		if _, fromStartup := l.startupIDs[id]; !fromStartup {
			continue
		}
		rec, ok := l.byID[id]
		if !ok {
			continue
		}
		toLive := liveSessionIDs[rec.Letter.ToSessionID]
		fromLive := liveSessionIDs[rec.Letter.FromSessionID]
		if rec.Fate.IsPending() && !toLive {
			rec.Fate = LetterClosed
			rec.Reason = "session_deleted"
			rec.UpdatedAt = now
			toClose = append(toClose, rec)
			continue
		}
		if rec.Fate.IsTerminal() && !toLive && !fromLive {
			toDelete = append(toDelete, id)
		}
	}
	l.mu.RUnlock()

	if len(toClose) == 0 && len(toDelete) == 0 {
		l.writeMu.Unlock()
		return 0
	}

	if l.eng != nil {
		stmts := make([]sqlitedb.Statement, 0, len(toClose)+len(toDelete))
		for _, rec := range toClose {
			stmt, err := buildLetterUpsertStmt(rec)
			if err != nil {
				log.Printf("plume: letter ledger prune marshal failed: %v", err)
				l.writeMu.Unlock()
				return 0
			}
			stmts = append(stmts, stmt)
		}
		for _, id := range toDelete {
			stmts = append(stmts, sqlitedb.Statement{
				SQL:  `DELETE FROM letters WHERE id = ?`,
				Args: []any{id},
			})
		}
		if _, err := l.eng.Tx(context.Background(), stmts); err != nil {
			log.Printf("plume: letter ledger prune orphans failed: %v", err)
			l.writeMu.Unlock()
			return 0
		}
	}

	l.mu.Lock()
	for _, rec := range toClose {
		l.byID[rec.Letter.ID] = rec
		delete(l.startupIDs, rec.Letter.ID)
	}
	l.deleteIDsLocked(toDelete)
	cb := l.onChange
	l.mu.Unlock()
	l.writeMu.Unlock()

	if cb != nil {
		for _, rec := range toClose {
			cb(rec)
		}
	}
	return len(toClose) + len(toDelete)
}

func buildLetterUpsertStmt(rec LetterReceipt) (sqlitedb.Statement, error) {
	body, err := json.Marshal(rec)
	if err != nil {
		return sqlitedb.Statement{}, fmt.Errorf("letter ledger marshal %q: %w", rec.Letter.ID, err)
	}
	return sqlitedb.Statement{
		SQL: letterUpsertSQL,
		Args: []any{
			rec.Letter.ID,
			rec.Letter.FromSessionID,
			rec.Letter.ToSessionID,
			string(rec.Fate),
			rec.Reason,
			rec.UpdatedAt.UnixMilli(),
			string(body),
		},
	}, nil
}

func (l *LetterLedger) persistUpsertsWriteLocked(recs ...LetterReceipt) error {
	if l.eng == nil || len(recs) == 0 {
		return nil
	}
	stmts := make([]sqlitedb.Statement, 0, len(recs))
	for _, rec := range recs {
		stmt, err := buildLetterUpsertStmt(rec)
		if err != nil {
			return err
		}
		stmts = append(stmts, stmt)
	}
	if _, err := l.eng.Tx(context.Background(), stmts); err != nil {
		return fmt.Errorf("letter ledger upsert (%d): %w", len(recs), err)
	}
	return nil
}

func (l *LetterLedger) persistDeleteIDsWriteLocked(ids []string) error {
	if l.eng == nil || len(ids) == 0 {
		return nil
	}
	stmts := make([]sqlitedb.Statement, 0, len(ids))
	for _, id := range ids {
		stmts = append(stmts, sqlitedb.Statement{
			SQL:  `DELETE FROM letters WHERE id = ?`,
			Args: []any{id},
		})
	}
	if _, err := l.eng.Tx(context.Background(), stmts); err != nil {
		return fmt.Errorf("letter ledger delete (%d): %w", len(ids), err)
	}
	return nil
}
