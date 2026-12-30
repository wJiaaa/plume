// task_ledger_store.go 实现 TaskLedger 基于 L0 sqlitedb 的 tasks.db 持久化存储：
// 包含 Schema v1 建表、启动加载与活跃态收敛、mu 锁外串行单行/批量 UPSERT、删除失败对账重试、
// 启动孤儿（父+子会话）范围清理与按需事件驱动 1.5s 防抖刷盘（空载零唤醒、失败指数退避重试）。
package delivery

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"plume/internal/infra/storage/sqlitedb"
)

const (
	taskLedgerSQLiteSchemaVersion = 1
	taskLedgerDeltaFlushInterval  = 1500 * time.Millisecond
	taskLedgerMaxRetryBackoff     = 15 * time.Second
)

var taskLedgerSchemaSpec = sqlitedb.SchemaSpec{
	CurrentVersion: taskLedgerSQLiteSchemaVersion,
	BaselineDDL: []string{
		`CREATE TABLE IF NOT EXISTS tasks (
			id TEXT PRIMARY KEY,
			parent_session_id TEXT NOT NULL,
			child_session_id TEXT NOT NULL DEFAULT '',
			origin TEXT NOT NULL DEFAULT 'local',
			state TEXT NOT NULL,
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL,
			payload TEXT NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_tasks_parent ON tasks(parent_session_id, created_at, id)`,
		`CREATE INDEX IF NOT EXISTS idx_tasks_child ON tasks(child_session_id) WHERE child_session_id != ''`,
	},
}

const taskUpsertSQL = `INSERT INTO tasks (
	id, parent_session_id, child_session_id, origin, state, created_at, updated_at, payload
) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(id) DO UPDATE SET
	parent_session_id = excluded.parent_session_id,
	child_session_id  = excluded.child_session_id,
	origin            = excluded.origin,
	state             = excluded.state,
	created_at        = excluded.created_at,
	updated_at        = excluded.updated_at,
	payload           = excluded.payload`

func buildTaskUpsertStmt(rec TaskRecord) (sqlitedb.Statement, error) {
	body, err := json.Marshal(rec)
	if err != nil {
		return sqlitedb.Statement{}, fmt.Errorf("task ledger marshal %q: %w", rec.ID, err)
	}
	return sqlitedb.Statement{
		SQL: taskUpsertSQL,
		Args: []any{
			rec.ID,
			rec.ParentSessionID,
			rec.ChildSessionID,
			string(rec.Origin),
			string(rec.State),
			rec.CreatedAt,
			rec.UpdatedAt,
			string(body),
		},
	}, nil
}

func openTaskLedgerDB(dbPath string) (*sqlitedb.Engine, []TaskRecord, error) {
	ctx := context.Background()
	eng, err := sqlitedb.Open(ctx, sqlitedb.Config{
		Path:             dbPath,
		Schema:           taskLedgerSchemaSpec,
		WALCheckInterval: 16,
	})
	if err != nil {
		return nil, nil, fmt.Errorf("task ledger open %q: %w", dbPath, err)
	}

	rows, err := eng.QueryRowsRO(ctx, `SELECT payload FROM tasks ORDER BY created_at ASC, id ASC`)
	if err != nil {
		_ = eng.Close()
		return nil, nil, fmt.Errorf("task ledger load %q: %w", dbPath, err)
	}

	loaded := make([]TaskRecord, 0, len(rows.Values))
	for _, r := range rows.Values {
		raw := sqlitedb.RowOf(r).String(0)
		if strings.TrimSpace(raw) == "" {
			continue
		}
		var rec TaskRecord
		if uErr := json.Unmarshal([]byte(raw), &rec); uErr != nil {
			log.Printf("plume: task ledger skip malformed row: %v", uErr)
			continue
		}
		rec = normalizeTaskRecord(rec)
		if rec.ID == "" {
			continue
		}
		loaded = append(loaded, rec)
	}

	now := time.Now().UnixMilli()
	var settleStmts []sqlitedb.Statement
	for i := range loaded {
		if !loaded[i].State.IsActive() {
			continue
		}
		// 进程重启后上一实例留下的排队/运行态子任务在物理上均已终止，启动期统一收敛为 stopped/interrupted。
		markTaskStopped(&loaded[i], TaskStopInterrupted, now)
		stmt, sErr := buildTaskUpsertStmt(loaded[i])
		if sErr != nil {
			_ = eng.Close()
			return nil, nil, sErr
		}
		settleStmts = append(settleStmts, stmt)
	}
	if len(settleStmts) > 0 {
		if _, txErr := eng.Tx(ctx, settleStmts); txErr != nil {
			_ = eng.Close()
			return nil, nil, fmt.Errorf("task ledger settle active rows: %w", txErr)
		}
	}
	return eng, loaded, nil
}

func (l *TaskLedger) startDeltaFlushWorker() {
	if l.eng == nil || l.stopCh == nil || l.workerDone == nil || l.flushWakeCh == nil {
		return
	}
	interval := l.flushInterval
	if interval <= 0 {
		interval = taskLedgerDeltaFlushInterval
	}
	maxBackoff := max(interval*10, taskLedgerMaxRetryBackoff)
	go func() {
		defer close(l.workerDone)
		var timer *time.Timer
		var timerC <-chan time.Time
		var retryBackoff time.Duration
		defer stopTaskFlushTimer(&timer, &timerC)

		for {
			select {
			case <-l.stopCh:
				return
			case <-l.flushWakeCh:
				// 仅在尚未安排定时且确有待落盘项时启动单次防抖定时器，避免高频增量写入无限延后刷盘。
				if timerC == nil && l.hasPendingFlush() {
					armTaskFlushTimer(&timer, &timerC, interval)
				}
			case <-timerC:
				timerC = nil
				if !l.hasPendingFlush() {
					retryBackoff = 0
					continue
				}
				err := l.flushPending("delta_tick")
				if !l.hasPendingFlush() {
					retryBackoff = 0
					continue
				}
				if err != nil {
					retryBackoff = nextTaskFlushBackoff(retryBackoff, interval, maxBackoff)
					armTaskFlushTimer(&timer, &timerC, retryBackoff)
					continue
				}
				retryBackoff = 0
				armTaskFlushTimer(&timer, &timerC, interval)
			}
		}
	}()
}

func stopTaskFlushTimer(timer **time.Timer, timerC *<-chan time.Time) {
	if *timer != nil {
		(*timer).Stop()
	}
	*timerC = nil
}

func armTaskFlushTimer(timer **time.Timer, timerC *<-chan time.Time, d time.Duration) {
	if d <= 0 {
		d = time.Millisecond
	}
	if *timer == nil {
		*timer = time.NewTimer(d)
	} else {
		(*timer).Reset(d)
	}
	*timerC = (*timer).C
}

func nextTaskFlushBackoff(prev, base, maxBackoff time.Duration) time.Duration {
	if prev <= 0 {
		return base
	}
	next := prev * 2
	if next > maxBackoff {
		return maxBackoff
	}
	return next
}

func (l *TaskLedger) signalFlushWake() {
	if l == nil || l.flushWakeCh == nil {
		return
	}
	select {
	case l.flushWakeCh <- struct{}{}:
	default:
	}
}

func (l *TaskLedger) hasPendingFlush() bool {
	if l == nil {
		return false
	}
	l.mu.RLock()
	pending := !l.closed && (l.dirty.len() > 0 || len(l.pendingDeleteIDs) > 0 || len(l.pendingDeleteSessions) > 0)
	l.mu.RUnlock()
	return pending
}

// Close 停止增量刷盘协程、标记已关闭拒绝后续写入、排空待落盘脏记录与待重试删除，并合并上报刷盘与关库错误。
func (l *TaskLedger) Close() error {
	if l == nil {
		return nil
	}
	var closeErr error
	l.closeOnce.Do(func() {
		if l.stopCh != nil {
			close(l.stopCh)
		}
		if l.workerDone != nil {
			<-l.workerDone
		}
		l.writeMu.Lock()
		l.mu.Lock()
		l.closed = true
		l.mu.Unlock()
		flushErr := l.flushPendingWriteLocked("close")
		eng := l.eng
		l.eng = nil
		l.mu.Lock()
		l.dirty.clearAll()
		clear(l.pendingDeleteSessions)
		clear(l.pendingDeleteIDs)
		l.mu.Unlock()
		l.writeMu.Unlock()

		var engErr error
		if eng != nil {
			engErr = eng.Close()
		}
		closeErr = errors.Join(flushErr, engErr)
	})
	return closeErr
}

// FlushPending 立即将待重试删除与待落盘脏记录批量写入 tasks.db（供测试与显式排空调用）。
func (l *TaskLedger) FlushPending() error {
	if l == nil {
		return nil
	}
	return l.flushPending("explicit_flush")
}

func (l *TaskLedger) flushPending(op string) error {
	l.writeMu.Lock()
	defer l.writeMu.Unlock()
	if l.closed {
		return nil
	}
	return l.flushPendingWriteLocked(op)
}

// taskDirtyTracker 为每个待刷盘任务维护单调递增的脏修订号，确保后台 SQLite 刷盘 I/O 期间到达的新增量不会被误清。
type taskDirtyTracker struct {
	revs          map[string]uint64
	seq           uint64
	beforePersist func()
}

type dirtyRevSnapshot struct {
	id  string
	rev uint64
}

type taskPersistSnapshot struct {
	rec TaskRecord
	rev uint64
}

func newTaskDirtyTracker() taskDirtyTracker {
	return taskDirtyTracker{revs: make(map[string]uint64)}
}

func (t *taskDirtyTracker) mark(id string) uint64 {
	if t.revs == nil {
		t.revs = make(map[string]uint64)
	}
	t.seq++
	t.revs[id] = t.seq
	return t.seq
}

func (t *taskDirtyTracker) rev(id string) uint64 {
	return t.revs[id]
}

func (t *taskDirtyTracker) clearIfRev(id string, rev uint64) {
	if cur, ok := t.revs[id]; ok && cur == rev {
		delete(t.revs, id)
	}
}

func (t *taskDirtyTracker) delete(id string) {
	delete(t.revs, id)
}

func (t *taskDirtyTracker) clearAll() {
	clear(t.revs)
}

func (t *taskDirtyTracker) len() int {
	return len(t.revs)
}

func (l *TaskLedger) markDirtyLocked(taskIDs ...string) {
	if l.eng == nil {
		return
	}
	marked := false
	for _, id := range taskIDs {
		if id != "" {
			l.dirty.mark(id)
			marked = true
		}
	}
	if marked {
		l.signalFlushWake()
	}
}

func (l *TaskLedger) clearDirtySnapshotsLocked(snaps []dirtyRevSnapshot) {
	for _, snap := range snaps {
		l.dirty.clearIfRev(snap.id, snap.rev)
	}
}

func (l *TaskLedger) runBeforeDirtyPersistHook() {
	l.mu.RLock()
	hook := l.dirty.beforePersist
	l.mu.RUnlock()
	if hook != nil {
		hook()
	}
}

// flushPendingWriteLocked 须在持有 l.writeMu 且未持有 l.mu 时调用：先补齐待删记录，再批量 UPSERT 脏记录。
func (l *TaskLedger) flushPendingWriteLocked(op string) error {
	if l.eng == nil {
		return nil
	}
	var errs []error

	// 1. 先重试先前失败的会话级与单行删除，绝不允许后续脏写把已删除任务复活回磁盘。
	l.mu.RLock()
	delSessions := make([]string, 0, len(l.pendingDeleteSessions))
	for sid := range l.pendingDeleteSessions {
		delSessions = append(delSessions, sid)
	}
	delIDs := make([]string, 0, len(l.pendingDeleteIDs))
	for id := range l.pendingDeleteIDs {
		delIDs = append(delIDs, id)
	}
	l.mu.RUnlock()

	for _, sid := range delSessions {
		if err := l.persistDeleteBySessionWriteLocked(sid); err != nil {
			log.Printf("plume: task ledger retry delete session (%s, %q) failed: %v", op, sid, err)
			errs = append(errs, err)
			continue
		}
		l.mu.Lock()
		delete(l.pendingDeleteSessions, sid)
		l.mu.Unlock()
	}
	if len(delIDs) > 0 {
		if err := l.persistDeleteIDsWriteLocked(delIDs); err != nil {
			log.Printf("plume: task ledger retry delete ids (%s, %d) failed: %v", op, len(delIDs), err)
			errs = append(errs, err)
		} else {
			l.mu.Lock()
			for _, id := range delIDs {
				delete(l.pendingDeleteIDs, id)
			}
			l.mu.Unlock()
		}
	}

	// 2. 批量落盘所有仍存活在内存中的脏任务记录，并按快照时的脏修订号做条件清理，避免吞掉刷盘 I/O 期间的新增量。
	l.mu.RLock()
	recs := make([]TaskRecord, 0, l.dirty.len())
	flushed := make([]dirtyRevSnapshot, 0, l.dirty.len())
	var staleDirty []dirtyRevSnapshot
	for id, rev := range l.dirty.revs {
		rec, ok := l.tasks[id]
		if !ok {
			staleDirty = append(staleDirty, dirtyRevSnapshot{id: id, rev: rev})
			continue
		}
		if _, blocked := l.pendingDeleteIDs[id]; blocked {
			continue
		}
		if _, blocked := l.pendingDeleteSessions[rec.ParentSessionID]; blocked {
			continue
		}
		if rec.ChildSessionID != "" {
			if _, blocked := l.pendingDeleteSessions[rec.ChildSessionID]; blocked {
				continue
			}
		}
		flushed = append(flushed, dirtyRevSnapshot{id: id, rev: rev})
		recs = append(recs, rec.Clone())
	}
	l.mu.RUnlock()

	if len(staleDirty) > 0 {
		l.mu.Lock()
		l.clearDirtySnapshotsLocked(staleDirty)
		l.mu.Unlock()
	}
	if len(recs) > 0 {
		l.runBeforeDirtyPersistHook()
		if err := l.persistUpsertsWriteLocked(recs); err != nil {
			log.Printf("plume: task ledger dirty flush (%s) failed: %v", op, err)
			errs = append(errs, err)
		} else {
			l.mu.Lock()
			l.clearDirtySnapshotsLocked(flushed)
			l.mu.Unlock()
		}
	}
	return errors.Join(errs...)
}

func (l *TaskLedger) persistUpsertWriteLocked(rec TaskRecord) error {
	if l.eng == nil {
		return nil
	}
	stmt, err := buildTaskUpsertStmt(rec)
	if err != nil {
		return err
	}
	if _, err := l.eng.Tx(context.Background(), []sqlitedb.Statement{stmt}); err != nil {
		return fmt.Errorf("task ledger upsert %q: %w", rec.ID, err)
	}
	return nil
}

func (l *TaskLedger) persistUpsertsWriteLocked(recs []TaskRecord) error {
	if l.eng == nil || len(recs) == 0 {
		return nil
	}
	stmts := make([]sqlitedb.Statement, 0, len(recs))
	for _, rec := range recs {
		stmt, err := buildTaskUpsertStmt(rec)
		if err != nil {
			return err
		}
		stmts = append(stmts, stmt)
	}
	if _, err := l.eng.Tx(context.Background(), stmts); err != nil {
		return fmt.Errorf("task ledger batch upsert (%d): %w", len(recs), err)
	}
	return nil
}

// persistUpsertsBestEffortWriteLocked 须在持有 l.writeMu 且未持有 l.mu 时调用；
// 落盘失败时将对应存活任务重新标脏交由后台周期与 Close 重试，成功时仅在脏修订号未变的前提下清除脏标，避免吞掉并发 delta。
func (l *TaskLedger) persistUpsertsBestEffortWriteLocked(op string, items ...taskPersistSnapshot) {
	if l.eng == nil || len(items) == 0 {
		return
	}
	recs := make([]TaskRecord, 0, len(items))
	snaps := make([]dirtyRevSnapshot, 0, len(items))
	for _, item := range items {
		recs = append(recs, item.rec)
		snaps = append(snaps, dirtyRevSnapshot{id: item.rec.ID, rev: item.rev})
	}
	if err := l.persistUpsertsWriteLocked(recs); err != nil {
		log.Printf("plume: task ledger persist (%s) failed, queued for retry: %v", op, err)
		l.mu.Lock()
		for _, snap := range snaps {
			if _, ok := l.tasks[snap.id]; ok {
				l.markDirtyLocked(snap.id)
			}
		}
		l.mu.Unlock()
		return
	}
	l.mu.Lock()
	l.clearDirtySnapshotsLocked(snaps)
	l.mu.Unlock()
}

func (l *TaskLedger) persistDeleteBySessionWriteLocked(sid string) error {
	if l.eng == nil || sid == "" {
		return nil
	}
	stmt := sqlitedb.Statement{
		SQL:  `DELETE FROM tasks WHERE parent_session_id = ? OR child_session_id = ?`,
		Args: []any{sid, sid},
	}
	if _, err := l.eng.Tx(context.Background(), []sqlitedb.Statement{stmt}); err != nil {
		return fmt.Errorf("task ledger delete session %q: %w", sid, err)
	}
	return nil
}

func (l *TaskLedger) persistDeleteIDsWriteLocked(ids []string) error {
	if l.eng == nil || len(ids) == 0 {
		return nil
	}
	stmts := make([]sqlitedb.Statement, 0, len(ids))
	for _, id := range ids {
		stmts = append(stmts, sqlitedb.Statement{
			SQL:  `DELETE FROM tasks WHERE id = ?`,
			Args: []any{id},
		})
	}
	if _, err := l.eng.Tx(context.Background(), stmts); err != nil {
		return fmt.Errorf("task ledger delete ids (%d): %w", len(ids), err)
	}
	return nil
}

// PruneOrphans 仅对启动加载的存量任务核验父会话及非空子会话是否仍在 keepSessionIDs 中，
// 清除指向已删父/子会话的孤儿记录（保留无本地子会话的 provider_native 与合法未建子会话记录），
// 绝不误删启动后异步窗口内新建的会话任务。
func (l *TaskLedger) PruneOrphans(keepSessionIDs map[string]bool) int {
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
	var removeIDs []string
	var affectedParents []string
	seenParent := make(map[string]bool)
	for _, id := range l.order {
		if _, fromStartup := l.startupIDs[id]; !fromStartup {
			continue
		}
		rec, ok := l.tasks[id]
		if !ok {
			continue
		}
		parentMissing := rec.ParentSessionID != "" && !keepSessionIDs[rec.ParentSessionID]
		childMissing := rec.ChildSessionID != "" && !keepSessionIDs[rec.ChildSessionID]
		if parentMissing || childMissing {
			removeIDs = append(removeIDs, id)
			if !seenParent[rec.ParentSessionID] {
				seenParent[rec.ParentSessionID] = true
				affectedParents = append(affectedParents, rec.ParentSessionID)
			}
		}
	}
	l.mu.RUnlock()

	if len(removeIDs) == 0 {
		l.writeMu.Unlock()
		return 0
	}
	if err := l.persistDeleteIDsWriteLocked(removeIDs); err != nil {
		log.Printf("plume: task ledger prune orphans failed: %v", err)
		l.writeMu.Unlock()
		return 0
	}

	removeSet := make(map[string]struct{}, len(removeIDs))
	for _, id := range removeIDs {
		removeSet[id] = struct{}{}
	}
	l.mu.Lock()
	keptIDs := make([]string, 0, len(l.order))
	for _, id := range l.order {
		if _, rm := removeSet[id]; rm {
			delete(l.tasks, id)
			l.dirty.delete(id)
			delete(l.startupIDs, id)
			continue
		}
		keptIDs = append(keptIDs, id)
	}
	l.order = keptIDs
	l.invalidateParentsLocked(affectedParents...)
	subs := l.snapshotSubsLocked()
	l.mu.Unlock()
	l.writeMu.Unlock()

	notifySubscribers(subs, affectedParents)
	return len(removeIDs)
}
