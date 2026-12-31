// hydrate.go 实现无 KV 重启恢复（零 Schema 变更）：启动单次收敛僵尸 running 侧聊任务、
// 按会话惰性从 TaskLedger + 消息工具结果/父队列/子会话存在性反推派单终态，以及从 <main-chat-delta> 锚点或时间线反推阅读水位。
package sidechat

import (
	"cmp"
	"context"
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"plume/internal/app/shell/turnctl/collab"
	"plume/internal/app/state/workflow/collabdata"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/session"
)

var deltaSeqAnchorRE = regexp.MustCompile(`\[#(\d+)\s+(?:user|assistant|system|tool)\]`)

type hydrateWaiter struct {
	done chan struct{}
	ok   bool
}

// runHydrateSingleflight 保证同键 SQLite 惰性水合在并发调用方之间按 singleflight 串行收敛：
// 后到调用方阻塞等待首次水合落完内存索引再返回；若水合失败或 panic 则先摘除槽位再关闭 done，允许后续重试。
func runHydrateSingleflight(ctx context.Context, table *sync.Map, key string, hydrate func() bool) {
	for attempt := 0; attempt < 2; attempt++ {
		if ctx != nil && ctx.Err() != nil {
			return
		}
		w := &hydrateWaiter{done: make(chan struct{})}
		actual, loaded := table.LoadOrStore(key, w)
		if loaded {
			existing := actual.(*hydrateWaiter)
			if ctx != nil {
				select {
				case <-existing.done:
				case <-ctx.Done():
					return
				}
			} else {
				<-existing.done
			}
			if existing.ok {
				return
			}
			continue
		}
		ok := false
		defer func() {
			// 先摘除失败槽位再 close(w.done)，保证唤醒后的并发调用方重入 LoadOrStore 时不会再次拿到失败 waiter。
			if !ok {
				table.CompareAndDelete(key, w)
			}
			w.ok = ok
			close(w.done)
		}()
		ok = hydrate()
		return
	}
}

// ReconcileStartupTasks 在启动期单次将 TaskLedger 中残留的僵尸 running 侧聊任务收敛为 stopped。
func (m *Module) ReconcileStartupTasks(ctx context.Context) {
	if m == nil || m.svc == nil || !m.startupReconciled.CompareAndSwap(false, true) {
		return
	}
	tasks, _, err := m.svc.ListTasks(ctx, collab.ListTasksRequest{
		IncludeAll: true,
		State:      delivery.TaskRunning,
	})
	if err != nil {
		return
	}
	for _, task := range tasks {
		if !task.OwnedBy(ModuleID) && task.Origin != delivery.TaskOriginSidechat {
			continue
		}
		target := cmp.Or(strings.TrimSpace(task.ChildSessionID), strings.TrimSpace(task.ParentSessionID))
		if m.isSessionLive(target) {
			continue
		}
		_, _, _ = m.svc.UpdateTask(ctx, ModuleID, collab.UpdateTaskRequest{
			TaskID:     task.ID,
			State:      delivery.TaskStopped,
			StopReason: "app_restarted",
		})
	}
}

func (m *Module) isSessionLive(sessionID string) bool {
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return false
	}
	rt := m.cfg.Runtime
	if rt == nil && m.cfg.App != nil {
		rt = m.cfg.App.RT
	}
	if rt == nil || rt.Agent == nil {
		return false
	}
	st := rt.Agent.DeliveryBus().State(sid)
	return st == delivery.StateRunning || st == delivery.StateBackground
}

func (m *Module) ensureChildHydrated(ctx context.Context, childID, parentID string) {
	st := m.store()
	cid := strings.TrimSpace(childID)
	if m == nil || st == nil || cid == "" {
		return
	}
	runHydrateSingleflight(ctx, &m.hydratedSides, cid, func() bool {
		recs, err := st.Records(ctx, cid)
		if err != nil {
			return false
		}
		pid := strings.TrimSpace(parentID)
		if pid == "" {
			if sum, gErr := st.Get(ctx, cid); gErr == nil {
				pid = strings.TrimSpace(sum.ParentID())
			}
		}
		queuedIDs := map[string]bool{}
		if pid != "" {
			queuedIDs, _ = m.listQueuedItemKeys(ctx, pid)
		}
		spawnedByCall, sessionsByID := m.indexSessionsForHydration(ctx, st, cid)
		ledgerByCall, ledgerByTask := m.indexLedgerForHydration(ctx, pid)
		calls := extractDispatchCalls(recs, pid, cid)
		now := m.now().UnixMilli()
		for _, rec := range calls {
			if _, exists := m.dispatches.find(rec.Item.TaskID, rec.Item.CallID); exists {
				continue
			}
			if spawned, ok := spawnedByCall[rec.Item.CallID]; ok {
				rec.Item.Destination = "new"
				rec.Item.TargetSessionID = spawned.ID
				rec.Item.TargetTitle = cmp.Or(strings.TrimSpace(spawned.Title), spawned.ID)
			}
			taskRec, hasLedger := lookupHydratedLedger(rec.Item, ledgerByCall, ledgerByTask)
			rec.LedgerRegistered = hasLedger
			rec.Item.Status = m.resolveHydratedStatus(rec, taskRec, hasLedger, queuedIDs, sessionsByID)
			m.dispatches.upsert(rec, now)
		}
		return true
	})
}

func (m *Module) indexSessionsForHydration(
	ctx context.Context,
	st *session.Store,
	childID string,
) (spawnedByCall map[string]session.Summary, byID map[string]session.Summary) {
	spawnedByCall = map[string]session.Summary{}
	byID = map[string]session.Summary{}
	all, err := st.List(ctx)
	if err != nil {
		return spawnedByCall, byID
	}
	for _, sum := range all {
		byID[sum.ID] = sum
		if sum.SpawnedFromMeta == nil || strings.TrimSpace(sum.SpawnedFromMeta.CallIn) != childID {
			continue
		}
		m.spawnedBySide.Store(childID+"\x00"+sum.ID, sum.ID)
		if callID := strings.TrimSpace(sum.SpawnedFromMeta.ToolCallID); callID != "" {
			spawnedByCall[callID] = sum
		}
	}
	return spawnedByCall, byID
}

func (m *Module) indexLedgerForHydration(
	ctx context.Context,
	parentID string,
) (byCall map[string]delivery.TaskRecord, byTask map[string]delivery.TaskRecord) {
	byCall = map[string]delivery.TaskRecord{}
	byTask = map[string]delivery.TaskRecord{}
	if m.svc == nil {
		return byCall, byTask
	}
	tasks, _, err := m.svc.ListTasks(ctx, collab.ListTasksRequest{
		ParentSessionID: parentID,
		IncludeAll:      parentID == "",
	})
	if err != nil {
		return byCall, byTask
	}
	for _, task := range tasks {
		if !task.OwnedBy(ModuleID) && task.Origin != delivery.TaskOriginSidechat {
			continue
		}
		if task.ID != "" {
			byTask[task.ID] = task
		}
		if callID := strings.TrimSpace(task.ToolCallID); callID != "" {
			byCall[callID] = task
		}
	}
	return byCall, byTask
}

func extractDispatchCalls(recs []session.Record, parentID, childID string) []dispatchRecord {
	var order []string
	byCall := map[string]dispatchRecord{}
	for _, rec := range recs {
		for _, part := range rec.Message.Content {
			switch part.Type {
			case "tool_use":
				if !isDispatchToolName(part.Name) || strings.TrimSpace(part.ID) == "" {
					continue
				}
				cid := strings.TrimSpace(part.ID)
				var args struct {
					Title       string `json:"title"`
					Instruction string `json:"instruction"`
					Direct      bool   `json:"direct"`
				}
				_ = json.Unmarshal(part.Input, &args)
				dr := dispatchRecord{
					Item: collabdata.SideChatDispatchItem{
						CallID:          cid,
						TaskID:          cid,
						ParentSessionID: parentID,
						ChildSessionID:  childID,
						Title:           strings.TrimSpace(args.Title),
						Instruction:     strings.TrimSpace(args.Instruction),
						Status:          collabdata.DispatchPending,
					},
					Mode: "card",
				}
				if args.Direct {
					dr.Mode = "direct"
					dr.Item.Destination = "main"
					dr.Item.TargetSessionID = parentID
				}
				if _, seen := byCall[cid]; !seen {
					order = append(order, cid)
				}
				byCall[cid] = dr
			case "tool_result":
				if !isDispatchToolName(part.Name) && part.ToolUseID == "" {
					continue
				}
				cid := strings.TrimSpace(part.ToolUseID)
				dr, exists := byCall[cid]
				if !exists {
					continue
				}
				var det DispatchDetails
				if len(part.Details) == 0 || json.Unmarshal(part.Details, &det) != nil {
					if part.IsError {
						dr.Item.Status = collabdata.DispatchFailed
						byCall[cid] = dr
					}
					continue
				}
				dr.Mode = cmp.Or(strings.TrimSpace(det.Mode), dr.Mode)
				dr.Item.TaskID = cmp.Or(strings.TrimSpace(det.TaskID), dr.Item.TaskID, cid)
				dr.Item.QueueItemID = cmp.Or(strings.TrimSpace(det.QueueItemID), dr.Item.QueueItemID)
				dr.Item.ParentSessionID = cmp.Or(strings.TrimSpace(det.ParentSessionID), dr.Item.ParentSessionID)
				dr.Item.ChildSessionID = cmp.Or(strings.TrimSpace(det.ChildSessionID), dr.Item.ChildSessionID)
				dr.Item.Title = cmp.Or(strings.TrimSpace(det.Title), dr.Item.Title)
				dr.Item.Instruction = cmp.Or(strings.TrimSpace(det.Instruction), dr.Item.Instruction)
				dr.Item.Destination = cmp.Or(strings.ToLower(strings.TrimSpace(det.Destination)), dr.Item.Destination)
				dr.Item.TargetSessionID = cmp.Or(strings.TrimSpace(det.TargetSessionID), dr.Item.TargetSessionID)
				dr.Item.TargetTitle = cmp.Or(strings.TrimSpace(det.TargetTitle), dr.Item.TargetTitle)
				if strings.TrimSpace(string(det.Status)) != "" {
					dr.Item.Status = collabdata.NormalizeDispatchStatus(string(det.Status))
				} else if part.IsError {
					dr.Item.Status = collabdata.DispatchFailed
				}
				byCall[cid] = dr
			}
		}
	}
	out := make([]dispatchRecord, 0, len(order))
	for _, cid := range order {
		out = append(out, byCall[cid])
	}
	return out
}

func isDispatchToolName(name string) bool {
	trimmed := strings.TrimSpace(name)
	if pid, local, ok := strings.Cut(trimmed, "/"); ok && local != "" && strings.EqualFold(pid, ModuleID) {
		trimmed = local
	}
	return trimmed == ToolDispatchTask
}

func lookupHydratedLedger(
	item collabdata.SideChatDispatchItem,
	byCall, byTask map[string]delivery.TaskRecord,
) (delivery.TaskRecord, bool) {
	if item.CallID != "" {
		if rec, ok := byCall[item.CallID]; ok {
			return rec, true
		}
	}
	if item.TaskID != "" {
		if rec, ok := byTask[item.TaskID]; ok {
			return rec, true
		}
	}
	return delivery.TaskRecord{}, false
}

func (m *Module) resolveHydratedStatus(
	rec dispatchRecord,
	taskRec delivery.TaskRecord,
	hasLedger bool,
	queuedIDs map[string]bool,
	sessionsByID map[string]session.Summary,
) collabdata.SideChatDispatchStatus {
	if hasLedger {
		switch taskRec.State {
		case delivery.TaskDone:
			return collabdata.DispatchDone
		case delivery.TaskFailed:
			return collabdata.DispatchFailed
		case delivery.TaskStopped:
			return collabdata.DispatchStopped
		case delivery.TaskQueued:
			return collabdata.DispatchQueued
		case delivery.TaskRunning:
			if m.isSessionLive(cmp.Or(taskRec.ChildSessionID, taskRec.ParentSessionID)) {
				return collabdata.DispatchRunning
			}
			return collabdata.DispatchStopped
		}
	}
	if qid := cmp.Or(rec.Item.QueueItemID, rec.Item.TaskID); qid != "" && queuedIDs[qid] {
		return collabdata.DispatchQueued
	}
	if rec.Item.Status == collabdata.DispatchFailed || rec.Item.Status == collabdata.DispatchStopped {
		return rec.Item.Status
	}
	dest := strings.ToLower(strings.TrimSpace(rec.Item.Destination))
	if rec.Mode == "direct" || dest != "" {
		if dest == "new" && rec.Item.TargetSessionID != "" {
			if _, ok := sessionsByID[rec.Item.TargetSessionID]; ok && m.isSessionLive(rec.Item.TargetSessionID) {
				return collabdata.DispatchRunning
			}
		}
		return collabdata.DispatchDone
	}
	return rec.Item.Status
}

func (m *Module) ensureReadMarkHydrated(ctx context.Context, parentID, sideID string, parentRecs []session.Record) {
	st := m.store()
	sid := strings.TrimSpace(sideID)
	pid := strings.TrimSpace(parentID)
	if m == nil || st == nil || sid == "" || pid == "" {
		return
	}
	if _, exists := m.marks.Load(sid); exists {
		return
	}
	runHydrateSingleflight(ctx, &m.hydratedMarks, sid, func() bool {
		sideRecs, err := st.Records(ctx, sid)
		if err != nil {
			return false
		}
		maxParentSeq := -1
		for i, rec := range parentRecs {
			maxParentSeq = max(maxParentSeq, recordEffectiveSeq(i, rec))
		}
		lastSeq := findDeltaAnchorSeq(sideRecs, maxParentSeq)
		if lastSeq < 0 {
			lastSeq = alignReadMarkByTimeline(sideRecs, parentRecs)
		}
		if lastSeq < 0 {
			return true
		}
		count := 0
		for i, rec := range parentRecs {
			if recordEffectiveSeq(i, rec) <= lastSeq {
				count++
			}
		}
		m.marks.Store(sid, ReadMark{
			ParentID:   pid,
			LastSeq:    lastSeq,
			LastCount:  count,
			LastDigest: computeRecordsDigest(parentRecs, lastSeq),
		})
		return true
	})
}

func findDeltaAnchorSeq(sideRecs []session.Record, maxParentSeq int) int {
	if maxParentSeq < 0 {
		return -1
	}
	for i := len(sideRecs) - 1; i >= 0; i-- {
		text := sideRecs[i].Message.Text()
		if !strings.Contains(text, "<main-chat-delta>") {
			continue
		}
		matches := deltaSeqAnchorRE.FindAllStringSubmatch(text, -1)
		best := -1
		for _, match := range matches {
			seq, err := strconv.Atoi(match[1])
			if err == nil && seq > best && seq <= maxParentSeq {
				best = seq
			}
		}
		if best >= 0 {
			return best
		}
	}
	return -1
}

func alignReadMarkByTimeline(sideRecs, parentRecs []session.Record) int {
	var lastSideTs int64
	for i := len(sideRecs) - 1; i >= 0; i-- {
		if ts := sideRecs[i].Message.Timestamp; ts > 0 {
			lastSideTs = ts
			break
		}
	}
	if lastSideTs <= 0 {
		return -1
	}
	best := -1
	for i, rec := range parentRecs {
		if ts := rec.Message.Timestamp; ts > 0 && ts <= lastSideTs {
			best = max(best, recordEffectiveSeq(i, rec))
		}
	}
	return best
}
