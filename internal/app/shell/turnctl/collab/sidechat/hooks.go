// hooks.go 实现侧边聊天的三阶段 Agent 钩子（model.context、tool.execute、step.end）、
// Plan Mode 自动只读同步校验，以及轮次结束、会话截断与删除级联收敛逻辑。
package sidechat

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync"

	"plume/internal/app/shell/turnctl/collab"
	"plume/internal/app/state"
	"plume/internal/app/state/workflow/collabdata"
	"plume/internal/core/agent"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/llm"
	"plume/internal/core/session"
)

// Hook 返回挂载到 agent.Registry 的侧边聊天原生钩子（model.context / tool.execute / step.end）。
// 父会话 Plan Mode 同步属于计划继承只读（InheritedReadOnly），由 ContextResolver 经 Kernel 实时计划态与
// workflow.EffectiveReadOnlyWithLookup 统一归类，不会误升为策略只读 PolicyReadOnly。
func (m *Module) Hook() agent.Hook {
	return agent.Hook{
		Name:                  hookName,
		PluginID:              ModuleID,
		Origin:                "builtin",
		CanReadHistory:        true,
		Order:                 hookOrder,
		TransformModelContext: m.transformModelContext,
		BeforeTool:            m.beforeToolExecute,
		AfterStepEnd:          m.afterStepEnd,
	}
}

func (m *Module) transformModelContext(ctx context.Context, in agent.ModelContextInput) (agent.ModelContextResult, error) {
	if m == nil || m.store() == nil || strings.TrimSpace(in.SessionID) == "" {
		return agent.ModelContextResult{}, nil
	}
	sum, err := m.store().Get(ctx, strings.TrimSpace(in.SessionID))
	if err != nil {
		return agent.ModelContextResult{}, nil
	}
	if isSideChatSummary(sum) {
		return m.buildSideChildContextPatch(ctx, sum), nil
	}
	if !sum.IsChild() {
		return m.buildParentChangesPatch(ctx, sum), nil
	}
	return agent.ModelContextResult{}, nil
}

func (m *Module) buildSideChildContextPatch(ctx context.Context, side session.Summary) agent.ModelContextResult {
	parentID := strings.TrimSpace(side.ParentID())
	var upsert []agent.ContextContribution
	var remove []string
	if recs, err := m.store().Records(ctx, parentID); err == nil {
		m.ensureReadMarkHydrated(ctx, parentID, side.ID, recs)
		mark := ReadMark{ParentID: parentID, LastSeq: -1}
		if raw, ok := m.marks.Load(side.ID); ok {
			mark = raw.(ReadMark)
		}
		delta := ExtractMainDeltaRecords(recs, mark, MaxDeltaChars)
		// 两阶段送达确认：此处仅暂存水位，待 step.end 或 turn.finished 确认送达后再推进。
		m.pendingMarks.Store(side.ID, delta.NextMark)
		if delta.HasDelta {
			upsert = append(upsert, agent.ContextContribution{
				Key:      sectionDeltaKey,
				Lifetime: agent.ContextLifetimeTurn,
				Text:     "<main-chat-delta>\n" + collab.ClipContextUTF8(delta.Text, maxContextBytes-64) + "\n</main-chat-delta>",
			})
		} else {
			remove = append(remove, sectionDeltaKey)
		}
	} else {
		m.pendingMarks.Delete(side.ID)
		errText := "<main-chat-delta>\n[Automatic <main-chat-delta> sync failed: " +
			strings.TrimSpace(err.Error()) +
			"]\nCall `read_main_chat` if you need main-chat context.\n</main-chat-delta>"
		upsert = append(upsert, agent.ContextContribution{
			Key:      sectionDeltaKey,
			Lifetime: agent.ContextLifetimeTurn,
			Text:     collab.ClipContextUTF8(errText, maxContextBytes),
		})
	}
	if m.isParentPlanReadOnly(ctx, parentID) {
		upsert = append(upsert, agent.ContextContribution{
			Key:      sectionReadOnlyKey,
			Lifetime: agent.ContextLifetimeTurn,
			Text: "Read-Only Sync (Parent Plan Mode):\n" +
				"The parent main session is currently in Plan Mode (read-only). " +
				"You are automatically synced to read-only mode: do not create or modify workspace files or run mutating commands.",
		})
	} else {
		remove = append(remove, sectionReadOnlyKey)
	}
	return agent.ModelContextResult{Upsert: upsert, Remove: remove}
}

func (m *Module) buildParentChangesPatch(ctx context.Context, parent session.Summary) agent.ModelContextResult {
	var upsert []agent.ContextContribution
	var remove []string
	if children, err := m.ListSideChatSessionsForParent(ctx, parent.ID); err == nil && len(children) > 0 {
		current := make(map[string]changeState, len(children))
		for _, ch := range children {
			if recs, rErr := m.store().Records(ctx, ch.ID); rErr == nil {
				current[ch.ID] = collectFileChanges(recs)
			}
		}
		if notice := m.changes.stageNotice(parent.ID, current); notice != "" {
			upsert = append(upsert, agent.ContextContribution{
				Key:      sectionChangesKey,
				Lifetime: agent.ContextLifetimeTurn,
				Text:     collab.ClipContextUTF8(notice, maxContextBytes),
			})
		} else {
			remove = append(remove, sectionChangesKey)
		}
	}
	if raw, ok := m.parentCancelNotes.Load(parent.ID); ok && strings.TrimSpace(raw.(cancelNote).text) != "" {
		note := raw.(cancelNote)
		m.pendingCancelGen.Store(parent.ID, note.gen)
		upsert = append(upsert, agent.ContextContribution{
			Key:      sectionCancelKey,
			Lifetime: agent.ContextLifetimeTurn,
			Text:     collab.ClipContextUTF8(note.text, maxContextBytes),
		})
	} else {
		m.pendingCancelGen.Delete(parent.ID)
		if len(upsert) > 0 {
			remove = append(remove, sectionCancelKey)
		}
	}
	if len(upsert) == 0 {
		return agent.ModelContextResult{}
	}
	return agent.ModelContextResult{Upsert: upsert, Remove: remove}
}

func (m *Module) beforeToolExecute(ctx context.Context, tc *agent.ToolContext, call llm.Content) *agent.ToolOutput {
	if m == nil || tc == nil || m.store() == nil {
		return nil
	}
	sum, err := m.store().Get(ctx, strings.TrimSpace(tc.SessionID))
	if err != nil || !isSideChatSummary(sum) || (!tc.EffectiveReadOnly && !m.isParentPlanReadOnly(ctx, sum.ParentID())) {
		return nil
	}
	tc.EffectiveReadOnly = true
	if isReadOnlySideChatCall(call.Name, call.Input) || agent.IsAllowedInPlanReadOnly(call.Name, m.registeredTool(call.Name), call.Input) {
		return nil
	}
	msg := "Parent main session is in Plan Mode (read-only); side-chat is automatically synced to read-only and blocked mutating tool " + call.Name + "."
	return &agent.ToolOutput{
		Content: msg,
		Summary: msg,
		IsError: true,
		Status:  "denied",
	}
}

func (m *Module) afterStepEnd(_ context.Context, in agent.StepEndInput) (agent.StepEndResult, error) {
	m.commitPendingDelivery(in.SessionID)
	return agent.StepEndResult{}, nil
}

func (m *Module) commitPendingDelivery(sessionID string) {
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return
	}
	if raw, ok := m.pendingMarks.LoadAndDelete(sid); ok {
		m.marks.Store(sid, raw.(ReadMark))
	}
	if rawGen, ok := m.pendingCancelGen.LoadAndDelete(sid); ok {
		if rawNote, exists := m.parentCancelNotes.Load(sid); exists && rawNote.(cancelNote).gen == rawGen.(uint64) {
			m.parentCancelNotes.Delete(sid)
		}
	}
	m.changes.commitPending(sid)
}

func (m *Module) discardPendingDelivery(sessionID string) {
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return
	}
	m.pendingMarks.Delete(sid)
	m.pendingCancelGen.Delete(sid)
	m.changes.discardPending(sid)
}

// registeredTool 按名字取已注册的工具，供统一只读判断按工具自己的声明和入参来定；查不到时返回 nil，按非只读处理。
func (m *Module) registeredTool(name string) agent.Tool {
	rt := m.runtime()
	if rt == nil || rt.Agent == nil {
		return nil
	}
	tool, _ := rt.Agent.Registry().Lookup(strings.TrimSpace(name))
	return tool
}

func (m *Module) runtime() *state.Runtime {
	if m.cfg.Runtime == nil && m.cfg.App != nil {
		return m.cfg.App.RT
	}
	return m.cfg.Runtime
}

// isReadOnlySideChatCall 只认侧聊自己的两种只读用法：查看主会话状态，和只出确认卡、不直接投递的派任务。
// 其他工具一律走主会话计划模式用的 agent.IsAllowedInPlanReadOnly，不在这里另列名单。
func isReadOnlySideChatCall(name string, input json.RawMessage) bool {
	trimmed := strings.TrimSpace(name)
	if pid, local, ok := strings.Cut(trimmed, "/"); ok && local != "" && strings.EqualFold(pid, ModuleID) {
		trimmed = local
	}
	switch trimmed {
	case ToolControlMain:
		var args struct {
			Action string `json:"action"`
		}
		return json.Unmarshal(input, &args) == nil && strings.EqualFold(strings.TrimSpace(args.Action), "status")
	case ToolDispatchTask:
		var args struct {
			Direct bool `json:"direct"`
		}
		return json.Unmarshal(input, &args) == nil && !args.Direct
	default:
		return false
	}
}

func (m *Module) isParentPlanReadOnly(ctx context.Context, parentID string) bool {
	pid := strings.TrimSpace(parentID)
	if pid == "" {
		return false
	}
	if m.cfg.IsParentPlanMode != nil && m.cfg.IsParentPlanMode(ctx, pid) {
		return true
	}
	rt := m.runtime()
	// 直接查询微内核的统一实时计划只读源（内存快照 + SQLite 兜底），避免后台跨线程 Dispatch 回主线程。
	if rt != nil && rt.Agent != nil {
		return rt.Agent.IsEffectivePlanReadOnly(ctx, pid)
	}
	if st := m.store(); st != nil {
		if ctxRec, err := st.Context(ctx, pid); err == nil && ctxRec.PlanMode {
			return true
		}
	}
	return false
}

// OnTurnStarted 在父会话真实出队启动新一轮时，将已离队的 DispatchQueued 派单推进为 DispatchRunning。
func (m *Module) OnTurnStarted(ctx context.Context, sessionID, _ string) {
	sid := strings.TrimSpace(sessionID)
	if m == nil || m.svc == nil || sid == "" {
		return
	}
	stillQueued, queueListed := m.listQueuedItemKeys(ctx, sid)
	if !queueListed {
		return
	}
	now := m.now().UnixMilli()
	changed := false
	for _, rec := range m.dispatches.snapshotSorted() {
		if rec.Item.ParentSessionID != sid || rec.Item.Status != collabdata.DispatchQueued {
			continue
		}
		qid := cmp.Or(rec.Item.QueueItemID, rec.Item.TaskID)
		if qid == "" || stillQueued[qid] {
			continue
		}
		rec.Item.Status = collabdata.DispatchRunning
		m.dispatches.upsert(rec, now)
		changed = true
		if rec.LedgerRegistered || rec.Mode == "direct" {
			_, _, _ = m.svc.UpdateTask(ctx, ModuleID, collab.UpdateTaskRequest{
				TaskID: rec.Item.TaskID,
				State:  delivery.TaskRunning,
			})
		}
	}
	if changed {
		m.notifyListeners(sid)
	}
}

// OnSessionArchived 在会话归档时清除未读并中止关联未结派单，避免归档后遗留虚假活跃任务条。
func (m *Module) OnSessionArchived(ctx context.Context, sessionID string, archived bool) {
	sid := strings.TrimSpace(sessionID)
	if m == nil || sid == "" || !archived {
		return
	}
	m.unreadBySide.Delete(sid)
	affected := map[string]bool{sid: true}
	var stoppedIDs []string
	now := m.now().UnixMilli()
	for _, rec := range m.dispatches.snapshotSorted() {
		if rec.Item.ParentSessionID != sid && rec.Item.ChildSessionID != sid && rec.Item.TargetSessionID != sid {
			continue
		}
		if rec.Item.Status != collabdata.DispatchPending &&
			rec.Item.Status != collabdata.DispatchQueued &&
			rec.Item.Status != collabdata.DispatchRunning {
			continue
		}
		rec.Item.Status = collabdata.DispatchStopped
		m.dispatches.upsert(rec, now)
		affected[rec.Item.ParentSessionID] = true
		if (rec.LedgerRegistered || rec.Mode == "direct") && rec.Item.TaskID != "" {
			stoppedIDs = append(stoppedIDs, rec.Item.TaskID)
		}
	}
	if m.svc != nil {
		for _, tid := range stoppedIDs {
			_, _ = m.svc.CancelTask(ctx, ModuleID, collab.CancelTaskRequest{
				TaskID: tid,
				Reason: "session_archived",
			})
		}
	}
	for pid := range affected {
		m.notifyListeners(pid)
	}
}

// OnTurnFinished 处理任意会话轮次结束：兜底提交或丢弃两阶段送达、更新未读并收敛派单与账本终态。
func (m *Module) OnTurnFinished(ctx context.Context, sessionID, outcome string) {
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return
	}
	normOut := strings.ToLower(strings.TrimSpace(outcome))
	if normOut == "failed" || normOut == "cancelled" {
		m.discardPendingDelivery(sid)
	} else {
		m.commitPendingDelivery(sid)
	}
	affected := map[string]bool{}
	if st := m.store(); st != nil {
		if sum, err := st.Get(ctx, sid); err == nil && isSideChatSummary(sum) {
			pid := strings.TrimSpace(sum.ParentID())
			if m.cfg.IsSideVisible == nil || !m.cfg.IsSideVisible(pid, sid) {
				m.unreadBySide.Store(sid, true)
			}
			affected[pid] = true
		}
	}
	m.reconcileDispatchesOnTurnFinished(ctx, sid, normOut, affected)
	for pid := range affected {
		m.notifyListeners(pid)
	}
}

// OnSessionTruncated 对齐 collab.Service.AttachRuntime 的 TruncateCallback，处理父/侧聊会话截断的水位回退与派单撤回。
func (m *Module) OnSessionTruncated(
	ctx context.Context,
	sessionID, parentID, childID string,
	isSideChat bool,
	removedToolCallIDs []string,
) {
	if isSideChat {
		cid := cmp.Or(strings.TrimSpace(childID), strings.TrimSpace(sessionID))
		pid := strings.TrimSpace(parentID)
		m.changes.onSideTruncated(pid, cid)
		now := m.now().UnixMilli()
		for _, rec := range m.dispatches.snapshotSorted() {
			if rec.Item.ChildSessionID == cid && slices.Contains(removedToolCallIDs, strings.TrimSpace(rec.Item.CallID)) {
				rec.Item.Status = collabdata.DispatchStopped
				rec.Dismissed = true
				m.dispatches.upsert(rec, now)
			}
		}
		m.notifyListeners(pid)
		return
	}
	pid := cmp.Or(strings.TrimSpace(parentID), strings.TrimSpace(sessionID))
	if pid == "" {
		return
	}
	if st := m.store(); st != nil {
		if remaining, err := st.Records(ctx, pid); err == nil {
			m.rewindMarksForParent(pid, remaining)
		}
	}
	now := m.now().UnixMilli()
	for _, rec := range m.dispatches.snapshotSorted() {
		if rec.Item.ParentSessionID != pid {
			continue
		}
		// 父会话截断仅撤回目标为 main 的派单，独立发往 new / here / existing 的派单不受影响。
		if dest := strings.ToLower(strings.TrimSpace(rec.Item.Destination)); dest != "" && dest != "main" {
			continue
		}
		if rec.Item.Status == collabdata.DispatchPending ||
			rec.Item.Status == collabdata.DispatchQueued ||
			rec.Item.Status == collabdata.DispatchRunning {
			rec.Item.Status = collabdata.DispatchStopped
			rec.Dismissed = true
			m.dispatches.upsert(rec, now)
		}
	}
	m.notifyListeners(pid)
}

// OnSessionDeleted 清理已删除会话关联的水位、变更追踪、未读与派单状态。
func (m *Module) OnSessionDeleted(_ context.Context, sessionID string) {
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return
	}
	m.marks.Delete(sid)
	m.pendingMarks.Delete(sid)
	for _, sm := range []*sync.Map{&m.marks, &m.pendingMarks} {
		sm.Range(func(k, v any) bool {
			if v.(ReadMark).ParentID == sid {
				sm.Delete(k)
			}
			return true
		})
	}
	m.changes.forgetSession(sid)
	m.dispatches.items.Range(func(_, v any) bool {
		rec := v.(dispatchRecord)
		if rec.Item.ParentSessionID == sid || rec.Item.ChildSessionID == sid {
			m.dispatches.deleteRecord(rec)
		}
		return true
	})
	m.hydratedSides.Delete(sid)
	m.hydratedMarks.Delete(sid)
	m.parentCancelNotes.Delete(sid)
	m.pendingCancelGen.Delete(sid)
	m.unreadBySide.Delete(sid)
	m.spawnedBySide.Range(func(k, _ any) bool {
		if strings.HasPrefix(k.(string), sid+"\x00") {
			m.spawnedBySide.Delete(k)
		}
		return true
	})
	m.notifyListeners(sid)
}

func (m *Module) reconcileDispatchesOnTurnFinished(ctx context.Context, sid, outcome string, affected map[string]bool) {
	nextStatus := collabdata.DispatchDone
	nextState := delivery.TaskDone
	stopReason := "completed"
	if outcome == "failed" {
		nextStatus = collabdata.DispatchFailed
		nextState = delivery.TaskFailed
		stopReason = "parent_turn_failed"
	} else if outcome == "cancelled" {
		nextStatus = collabdata.DispatchStopped
		nextState = delivery.TaskStopped
		stopReason = "parent_turn_cancelled"
	}
	stillQueued, queueListed := m.listQueuedItemKeys(ctx, sid)
	now := m.now().UnixMilli()
	for _, rec := range m.dispatches.snapshotSorted() {
		if dispatchTargetSID(rec.Item) != sid {
			continue
		}
		switch rec.Item.Status {
		case collabdata.DispatchRunning:
			rec.Item.Status = nextStatus
			m.dispatches.upsert(rec, now)
			affected[rec.Item.ParentSessionID] = true
			if rec.LedgerRegistered || rec.Mode == "direct" {
				_, _, _ = m.svc.UpdateTask(ctx, ModuleID, collab.UpdateTaskRequest{
					TaskID:     rec.Item.TaskID,
					State:      nextState,
					StopReason: stopReason,
				})
			}
		case collabdata.DispatchQueued:
			// Queued -> Running 统一由 OnTurnStarted 在真实出队启动时触发，此处仅收敛取消且已离队的条目。
			qid := cmp.Or(rec.Item.QueueItemID, rec.Item.TaskID)
			if outcome != "cancelled" || rec.Item.ParentSessionID != sid || !queueListed || qid == "" || stillQueued[qid] {
				continue
			}
			rec.Item.Status = collabdata.DispatchStopped
			m.dispatches.upsert(rec, now)
			affected[rec.Item.ParentSessionID] = true
			if rec.LedgerRegistered || rec.Mode == "direct" {
				_, _, _ = m.svc.UpdateTask(ctx, ModuleID, collab.UpdateTaskRequest{
					TaskID:     rec.Item.TaskID,
					State:      delivery.TaskStopped,
					StopReason: stopReason,
				})
			}
		}
	}
}

func (m *Module) listQueuedItemKeys(ctx context.Context, parentID string) (map[string]bool, bool) {
	stillQueued := map[string]bool{}
	listRes, err := m.svc.ListParentQueue(ctx, collab.ParentListRequest{ParentSessionID: parentID})
	if err != nil {
		return stillQueued, false
	}
	for _, it := range listRes.Items {
		stillQueued[it.ID] = true
		if it.Delivery != nil {
			if tid := strings.TrimSpace(it.Delivery.ToolCallID); tid != "" {
				stillQueued[tid] = true
			}
		}
	}
	return stillQueued, true
}

func (m *Module) rewindMarksForParent(parentID string, remaining []session.Record) {
	maxSeq := -1
	for i, rec := range remaining {
		maxSeq = max(maxSeq, recordEffectiveSeq(i, rec))
	}
	m.pendingMarks.Range(func(k, v any) bool {
		if v.(ReadMark).ParentID == parentID {
			m.pendingMarks.Delete(k)
		}
		return true
	})
	m.marks.Range(func(k, v any) bool {
		mk := v.(ReadMark)
		if mk.ParentID != parentID || mk.LastSeq < 0 {
			return true
		}
		if maxSeq < mk.LastSeq || (mk.LastDigest != "" && computeRecordsDigest(remaining, mk.LastSeq) != mk.LastDigest) {
			nextSeq := min(mk.LastSeq, maxSeq)
			if nextSeq >= 0 && mk.LastDigest != "" && maxSeq >= mk.LastSeq && computeRecordsDigest(remaining, nextSeq) != mk.LastDigest {
				nextSeq = -1
			}
			nextDigest := ""
			nextCount := 0
			if nextSeq >= 0 {
				nextDigest = computeRecordsDigest(remaining, nextSeq)
				for i, rec := range remaining {
					if recordEffectiveSeq(i, rec) <= nextSeq {
						nextCount++
					}
				}
			}
			m.marks.Store(k, ReadMark{
				ParentID:   parentID,
				LastSeq:    nextSeq,
				LastCount:  nextCount,
				LastDigest: nextDigest,
			})
		}
		return true
	})
}

func dispatchTargetSID(item collabdata.SideChatDispatchItem) string {
	switch strings.ToLower(strings.TrimSpace(item.Destination)) {
	case "here":
		return cmp.Or(item.TargetSessionID, item.ChildSessionID)
	case "new", "existing":
		return strings.TrimSpace(item.TargetSessionID)
	default:
		return cmp.Or(item.TargetSessionID, item.ParentSessionID)
	}
}
