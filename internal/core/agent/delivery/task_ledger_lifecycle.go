// task_ledger_lifecycle.go 实现 TaskLedger 的任务取消、停止中瞬态标记、排队追问追加、终态续跑原子复位、
// 会话级联清理（截断/删除）与纯值三层轮次归属函数 GroupTasksByRound。
package delivery

import (
	"cmp"
	"fmt"
	"log"
	"slices"
	"strings"
)

// Cancel 将处于活跃态的单条任务置为 TaskStopped 并落盘，随后在锁外通知订阅者。
func (l *TaskLedger) Cancel(taskID, reason string) (TaskRecord, bool) {
	id := strings.TrimSpace(taskID)
	if l == nil || id == "" {
		return TaskRecord{}, false
	}
	stopReason := cmp.Or(strings.TrimSpace(reason), TaskStopAborted)

	l.writeMu.Lock()
	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		l.writeMu.Unlock()
		return TaskRecord{}, false
	}
	rec, ok := l.tasks[id]
	if !ok || !rec.State.IsActive() {
		l.mu.Unlock()
		l.writeMu.Unlock()
		if ok {
			return rec.Clone(), false
		}
		return TaskRecord{}, false
	}
	now := l.nowMsLocked()
	markTaskStopped(&rec, stopReason, now)
	l.tasks[id] = rec.Clone()
	l.invalidateParentsLocked(rec.ParentSessionID)
	subs := l.snapshotSubsLocked()
	result := rec.Clone()
	dirtyRev := l.dirty.rev(id)
	l.mu.Unlock()

	l.persistUpsertsBestEffortWriteLocked("cancel", taskPersistSnapshot{rec: result.Clone(), rev: dirtyRev})
	l.writeMu.Unlock()

	notifySubscribers(subs, []string{result.ParentSessionID})
	return result, true
}

// MarkStopping 在真实执行层已发出取消信号但子会话尚未退出前，将运行中任务在内存中标记为停止中并通知订阅者；
// 不触碰磁盘写锁，确保主线程零阻塞；已处于终态或排队态的任务返回 false。
func (l *TaskLedger) MarkStopping(taskID, reason string) (TaskRecord, bool) {
	id := strings.TrimSpace(taskID)
	if l == nil || id == "" {
		return TaskRecord{}, false
	}
	stopReason := cmp.Or(strings.TrimSpace(reason), TaskStopAborted)

	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		return TaskRecord{}, false
	}
	rec, ok := l.tasks[id]
	if !ok || rec.State != TaskRunning {
		l.mu.Unlock()
		if ok {
			return rec.Clone(), false
		}
		return TaskRecord{}, false
	}
	already := rec.Stopping
	rec.Stopping = true
	if !already || strings.TrimSpace(rec.StopReason) == "" {
		rec.StopReason = stopReason
	}
	rec.UpdatedAt = l.nowMsLocked()
	l.tasks[id] = rec.Clone()
	l.invalidateParentsLocked(rec.ParentSessionID)
	subs := l.snapshotSubsLocked()
	result := rec.Clone()
	l.mu.Unlock()

	notifySubscribers(subs, []string{result.ParentSessionID})
	return result, !already
}

// AppendQueuedPrompt 仅在任务仍处于 TaskQueued 排队态时，原子将补充指引追加至 Prompt 并落盘；
// 若任务不存在、已离队运行/终结、账本已关闭或 extra 为空白则返回 false（存在时附带当前只读快照）。
func (l *TaskLedger) AppendQueuedPrompt(taskID, extra string) (TaskRecord, bool) {
	id := strings.TrimSpace(taskID)
	extra = strings.TrimSpace(extra)
	if l == nil || id == "" || extra == "" {
		return TaskRecord{}, false
	}

	l.writeMu.Lock()
	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		l.writeMu.Unlock()
		return TaskRecord{}, false
	}
	rec, ok := l.tasks[id]
	if !ok || rec.State != TaskQueued {
		l.mu.Unlock()
		l.writeMu.Unlock()
		if ok {
			return rec.Clone(), false
		}
		return TaskRecord{}, false
	}
	if strings.TrimSpace(rec.Prompt) == "" {
		rec.Prompt = extra
	} else {
		rec.Prompt = strings.TrimRight(rec.Prompt, "\n") + "\n\n" + extra
	}
	rec.UpdatedAt = l.nowMsLocked()
	l.tasks[id] = rec.Clone()
	l.invalidateParentsLocked(rec.ParentSessionID)
	subs := l.snapshotSubsLocked()
	result := rec.Clone()
	dirtyRev := l.dirty.rev(id)
	l.mu.Unlock()

	l.persistUpsertsBestEffortWriteLocked("append_queued_prompt", taskPersistSnapshot{rec: result.Clone(), rev: dirtyRev})
	l.writeMu.Unlock()

	notifySubscribers(subs, []string{result.ParentSessionID})
	return result, true
}

// BeginResume 仅在任务处于终态（done/failed/stopped）时，在开启新一轮续跑前原子切换至 TaskRunning，
// 清空上一轮残留的 ResultText/Yielded/YieldWarnings/Error/StopReason/CurrentActivity/FinishedAt 并重置 Reported=false；
// 同步持久化后在锁外通知订阅者，防止极快结束的新轮回传旧产物。
func (l *TaskLedger) BeginResume(taskID, prompt string) (TaskRecord, bool) {
	id := strings.TrimSpace(taskID)
	if l == nil || id == "" {
		return TaskRecord{}, false
	}

	l.writeMu.Lock()
	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		l.writeMu.Unlock()
		return TaskRecord{}, false
	}
	rec, ok := l.tasks[id]
	if !ok || !rec.State.IsTerminal() {
		l.mu.Unlock()
		l.writeMu.Unlock()
		if ok {
			return rec.Clone(), false
		}
		return TaskRecord{}, false
	}
	now := l.nowMsLocked()
	reported := false
	rec.State = TaskRunning
	rec.Stopping = false
	if p := strings.TrimSpace(prompt); p != "" {
		rec.Prompt = p
	}
	rec.StopReason = ""
	rec.Error = ""
	rec.ResultText = ""
	rec.Yielded = nil
	rec.YieldWarnings = nil
	rec.CurrentActivity = ""
	rec.Reported = &reported
	rec.FinishedAt = 0
	if rec.StartedAt == 0 {
		rec.StartedAt = now
	}
	rec.UpdatedAt = now
	l.tasks[id] = rec.Clone()
	l.invalidateParentsLocked(rec.ParentSessionID)
	subs := l.snapshotSubsLocked()
	result := rec.Clone()
	dirtyRev := l.dirty.rev(id)
	l.mu.Unlock()

	l.persistUpsertsBestEffortWriteLocked("begin_resume", taskPersistSnapshot{rec: result.Clone(), rev: dirtyRev})
	l.writeMu.Unlock()

	notifySubscribers(subs, []string{result.ParentSessionID})
	return result, true
}

// CancelForParent 批量取消指定父会话下全部活跃任务，单次原子落盘后在锁外通知订阅者。
func (l *TaskLedger) CancelForParent(parentID, reason string) []TaskRecord {
	pid := strings.TrimSpace(parentID)
	if l == nil || pid == "" {
		return nil
	}
	stopReason := cmp.Or(strings.TrimSpace(reason), TaskStopAborted)

	l.writeMu.Lock()
	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		l.writeMu.Unlock()
		return nil
	}
	now := l.nowMsLocked()
	var cancelled []TaskRecord
	var persistItems []taskPersistSnapshot
	for _, id := range l.order {
		rec, ok := l.tasks[id]
		if !ok || rec.ParentSessionID != pid || !rec.State.IsActive() {
			continue
		}
		markTaskStopped(&rec, stopReason, now)
		l.tasks[id] = rec.Clone()
		cp := rec.Clone()
		cancelled = append(cancelled, cp)
		persistItems = append(persistItems, taskPersistSnapshot{rec: cp, rev: l.dirty.rev(id)})
	}
	if len(cancelled) == 0 {
		l.mu.Unlock()
		l.writeMu.Unlock()
		return nil
	}
	l.invalidateParentsLocked(pid)
	subs := l.snapshotSubsLocked()
	l.mu.Unlock()

	l.persistUpsertsBestEffortWriteLocked("cancel_for_parent", persistItems...)
	l.writeMu.Unlock()

	notifySubscribers(subs, []string{pid})
	return cancelled
}

// DeleteForSession 清除指定会话（作为父会话或子会话）关联的全部任务并原子落盘，锁外通知受影响父会话。
func (l *TaskLedger) DeleteForSession(sessionID string) ([]TaskRecord, error) {
	sid := strings.TrimSpace(sessionID)
	if l == nil || sid == "" {
		return nil, nil
	}

	l.writeMu.Lock()
	l.mu.RLock()
	if l.closed {
		l.mu.RUnlock()
		l.writeMu.Unlock()
		return nil, ErrTaskLedgerClosed
	}
	var removed []TaskRecord
	var affectedParents []string
	seenParent := make(map[string]bool)
	for _, id := range l.order {
		rec, ok := l.tasks[id]
		if !ok {
			continue
		}
		if rec.ParentSessionID == sid || (rec.ChildSessionID != "" && rec.ChildSessionID == sid) {
			removed = append(removed, rec.Clone())
			if !seenParent[rec.ParentSessionID] {
				seenParent[rec.ParentSessionID] = true
				affectedParents = append(affectedParents, rec.ParentSessionID)
			}
		}
	}
	l.mu.RUnlock()

	if len(removed) == 0 {
		l.writeMu.Unlock()
		return nil, nil
	}
	// 先在 mu 锁外从 SQLite 按父/子会话原子删除，失败时保持原内存完整不变。
	if err := l.persistDeleteBySessionWriteLocked(sid); err != nil {
		l.writeMu.Unlock()
		return nil, err
	}

	removeSet := make(map[string]struct{}, len(removed))
	for _, rec := range removed {
		removeSet[rec.ID] = struct{}{}
	}
	l.mu.Lock()
	keptIDs := make([]string, 0, len(l.order))
	for _, id := range l.order {
		if _, rm := removeSet[id]; rm {
			delete(l.tasks, id)
			l.dirty.delete(id)
			delete(l.startupIDs, id)
			delete(l.pendingDeleteIDs, id)
			continue
		}
		keptIDs = append(keptIDs, id)
	}
	l.order = keptIDs
	delete(l.pendingDeleteSessions, sid)
	l.invalidateParentsLocked(affectedParents...)
	subs := l.snapshotSubsLocked()
	l.mu.Unlock()
	l.writeMu.Unlock()

	notifySubscribers(subs, affectedParents)
	return removed, nil
}

// OnSessionTruncated 在父会话撤回或编辑截断时，取消该父会话下全部活跃任务（StopReason="parent_truncated"）。
func (l *TaskLedger) OnSessionTruncated(parentID string) []TaskRecord {
	return l.CancelForParent(parentID, TaskStopParentTruncated)
}

// PruneTruncatedToolCalls 清除父会话回退撤回的 removedToolCallIDs 关联的全部任务（含已完结/失败/停止记录），
// 其中仍活跃的任务会先标为 stopped/parent_truncated 返回给上层停跑；删库失败时登记待重试删除队列防分歧。
func (l *TaskLedger) PruneTruncatedToolCalls(parentID string, removedToolCallIDs []string) []TaskRecord {
	pid := strings.TrimSpace(parentID)
	if l == nil || pid == "" || len(removedToolCallIDs) == 0 {
		return nil
	}
	callSet := make(map[string]struct{}, len(removedToolCallIDs))
	for _, cid := range removedToolCallIDs {
		if trimmed := strings.TrimSpace(cid); trimmed != "" {
			callSet[trimmed] = struct{}{}
		}
	}
	if len(callSet) == 0 {
		return nil
	}

	l.writeMu.Lock()
	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		l.writeMu.Unlock()
		return nil
	}
	now := l.nowMsLocked()
	var removed []TaskRecord
	var removeIDs []string
	var keptIDs []string
	for _, id := range l.order {
		rec, ok := l.tasks[id]
		if !ok {
			continue
		}
		if rec.ParentSessionID == pid && rec.ToolCallID != "" {
			if _, hit := callSet[rec.ToolCallID]; hit {
				if rec.State.IsActive() {
					markTaskStopped(&rec, TaskStopParentTruncated, now)
				}
				removed = append(removed, rec.Clone())
				removeIDs = append(removeIDs, id)
				delete(l.tasks, id)
				l.dirty.delete(id)
				delete(l.startupIDs, id)
				continue
			}
		}
		keptIDs = append(keptIDs, id)
	}
	if len(removed) == 0 {
		l.mu.Unlock()
		l.writeMu.Unlock()
		return nil
	}
	l.order = keptIDs
	l.invalidateParentsLocked(pid)
	subs := l.snapshotSubsLocked()
	l.mu.Unlock()

	if err := l.persistDeleteIDsWriteLocked(removeIDs); err != nil {
		log.Printf("plume: task ledger delete (prune_truncated_tool_calls) failed, queued for retry: %v", err)
		l.mu.Lock()
		for _, id := range removeIDs {
			l.pendingDeleteIDs[id] = struct{}{}
		}
		l.mu.Unlock()
		l.signalFlushWake()
	}
	l.writeMu.Unlock()

	notifySubscribers(subs, []string{pid})
	return removed
}

// OnSessionDeleted 在会话永久删除时，标停其作为父/子会话关联的活跃任务快照并彻底清除全部关联记录；
// SQLite 删除失败时记录待重试会话键交由周期刷盘与 Close 补删，避免内存与数据库长期分歧。
func (l *TaskLedger) OnSessionDeleted(sessionID string) []TaskRecord {
	sid := strings.TrimSpace(sessionID)
	if l == nil || sid == "" {
		return nil
	}

	l.writeMu.Lock()
	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		l.writeMu.Unlock()
		return nil
	}
	now := l.nowMsLocked()
	var removed []TaskRecord
	var keptIDs []string
	var affectedParents []string
	seenParent := make(map[string]bool)

	for _, id := range l.order {
		rec, ok := l.tasks[id]
		if !ok {
			continue
		}
		if rec.ParentSessionID == sid || (rec.ChildSessionID != "" && rec.ChildSessionID == sid) {
			if rec.State.IsActive() {
				markTaskStopped(&rec, TaskStopParentDeleted, now)
			}
			removed = append(removed, rec.Clone())
			delete(l.tasks, id)
			l.dirty.delete(id)
			delete(l.startupIDs, id)
			delete(l.pendingDeleteIDs, id)
			if !seenParent[rec.ParentSessionID] {
				seenParent[rec.ParentSessionID] = true
				affectedParents = append(affectedParents, rec.ParentSessionID)
			}
			continue
		}
		keptIDs = append(keptIDs, id)
	}
	if len(removed) == 0 {
		l.mu.Unlock()
		l.writeMu.Unlock()
		return nil
	}
	l.order = keptIDs
	l.invalidateParentsLocked(affectedParents...)
	subs := l.snapshotSubsLocked()
	l.mu.Unlock()

	if err := l.persistDeleteBySessionWriteLocked(sid); err != nil {
		log.Printf("plume: task ledger delete (on_session_deleted) failed, queued for retry: %v", err)
		l.mu.Lock()
		l.pendingDeleteSessions[sid] = struct{}{}
		l.mu.Unlock()
		l.signalFlushWake()
	}
	l.writeMu.Unlock()

	notifySubscribers(subs, affectedParents)
	return removed
}

func markTaskStopped(rec *TaskRecord, reason string, now int64) {
	reported := false
	rec.State = TaskStopped
	rec.Stopping = false
	rec.StopReason = reason
	rec.CurrentActivity = ""
	rec.Reported = &reported
	rec.FinishedAt = now
	rec.UpdatedAt = now
}

// TaskRoundWindow 描述对话流中单个回合的索引、工具调用集合与毫秒时间起止窗口。
type TaskRoundWindow struct {
	RoundIdx    int
	ToolCallIDs []string
	StartMs     int64
	EndMs       int64
}

// RoundTaskGroup 表示归属于某个对话回合的一组任务（RoundIdx < 0 表示未提供回合窗口时的尾区聚合）。
type RoundTaskGroup struct {
	RoundIdx int
	GroupKey string
	TaskIDs  []string
}

// GroupTasksByRound 按确定性三层规则将任务列表纯值归属到各对话回合：
//  1. 优先通过 ToolCallID 精准命中对应回合；
//  2. 缺失或未命中 ToolCallID 时，按 CreatedAt（回退 StartedAt）落入的回合时间窗归属；
//  3. 仍无法匹配的孤立记录：活跃任务落入最新回合，已终结历史任务落入首回合（绝不漂移到后续新回合）。
func GroupTasksByRound(tasks []TaskRecord, rounds []TaskRoundWindow) []RoundTaskGroup {
	if len(tasks) == 0 {
		return nil
	}
	if len(rounds) == 0 {
		ids := make([]string, 0, len(tasks))
		for _, t := range tasks {
			ids = append(ids, t.ID)
		}
		return []RoundTaskGroup{{RoundIdx: -1, TaskIDs: ids}}
	}

	callToRound := make(map[string]int, len(rounds)*2)
	hasTiming := false
	for _, r := range rounds {
		if r.StartMs > 0 {
			hasTiming = true
		}
		for _, cid := range r.ToolCallIDs {
			if id := strings.TrimSpace(cid); id != "" {
				callToRound[id] = r.RoundIdx
			}
		}
	}

	firstRoundIdx := rounds[0].RoundIdx
	lastRoundIdx := rounds[len(rounds)-1].RoundIdx
	byRound := make(map[int][]string, len(rounds))

	for _, t := range tasks {
		roundIdx, matched := matchTaskToRound(t, rounds, callToRound, hasTiming)
		if !matched {
			if t.State.IsActive() {
				roundIdx = lastRoundIdx
			} else {
				roundIdx = firstRoundIdx
			}
		}
		byRound[roundIdx] = append(byRound[roundIdx], t.ID)
	}

	roundOrder := make([]int, 0, len(byRound))
	for rIdx := range byRound {
		roundOrder = append(roundOrder, rIdx)
	}
	slices.Sort(roundOrder)

	out := make([]RoundTaskGroup, 0, len(roundOrder))
	for _, rIdx := range roundOrder {
		ids := byRound[rIdx]
		if len(ids) == 0 {
			continue
		}
		out = append(out, RoundTaskGroup{
			RoundIdx: rIdx,
			GroupKey: fmt.Sprintf("r%d", rIdx),
			TaskIDs:  ids,
		})
	}
	return out
}

func matchTaskToRound(t TaskRecord, rounds []TaskRoundWindow, callToRound map[string]int, hasTiming bool) (int, bool) {
	if cid := strings.TrimSpace(t.ToolCallID); cid != "" {
		if rIdx, ok := callToRound[cid]; ok {
			return rIdx, true
		}
	}
	if !hasTiming {
		return -1, false
	}
	ts := t.CreatedAt
	if ts <= 0 {
		ts = t.StartedAt
	}
	if ts <= 0 {
		return -1, false
	}
	matchedIdx := -1
	for _, r := range rounds {
		if r.StartMs <= 0 {
			continue
		}
		if ts >= r.StartMs && (r.EndMs <= 0 || ts < r.EndMs) {
			matchedIdx = r.RoundIdx
		}
	}
	if matchedIdx >= 0 {
		return matchedIdx, true
	}
	// 早于首轮带时间戳的消息时按时间先后归入首轮，防止历史任务向后漂移。
	if rounds[0].StartMs > 0 && ts < rounds[0].StartMs {
		return rounds[0].RoundIdx, true
	}
	return -1, false
}

func normalizeTaskRecord(rec TaskRecord) TaskRecord {
	rec.ID = strings.TrimSpace(rec.ID)
	rec.ParentSessionID = strings.TrimSpace(rec.ParentSessionID)
	rec.ChildSessionID = strings.TrimSpace(rec.ChildSessionID)
	rec.ToolCallID = strings.TrimSpace(rec.ToolCallID)
	if rec.State == "" {
		rec.State = TaskQueued
	}
	if rec.Origin == "" {
		rec.Origin = TaskOriginLocal
	}
	return rec
}

func collectDistinctParents(oldParent, newParent string) []string {
	if oldParent == "" || oldParent == newParent {
		return []string{newParent}
	}
	return []string{oldParent, newParent}
}

func notifySubscribers(subs []func(parentID string), parentIDs []string) {
	if len(subs) == 0 || len(parentIDs) == 0 {
		return
	}
	for _, pid := range parentIDs {
		for _, fn := range subs {
			fn(pid)
		}
	}
}
