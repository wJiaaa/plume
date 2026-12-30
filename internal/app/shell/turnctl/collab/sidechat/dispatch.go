// dispatch.go 实现侧边聊天无锁派单存储、直连父队列的 send_now 与 A003 两阶段转交
// （彻底告别 parent.enqueue 协议隧道）以及派单卡与任务条的全部去向动作。
package sidechat

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"plume/internal/app/shell/turnctl/collab"
	"plume/internal/app/state/extensions/collabdata"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/commands"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
)

type dispatchRecord struct {
	Item             collabdata.SideChatDispatchItem
	Mode             string
	Dismissed        bool
	LedgerRegistered bool
	Seq              uint64
}

type dispatchStore struct {
	items sync.Map
	seq   atomic.Uint64
}

func (ds *dispatchStore) upsert(rec dispatchRecord, nowMs int64) dispatchRecord {
	key := cmp.Or(strings.TrimSpace(rec.Item.TaskID), strings.TrimSpace(rec.Item.CallID))
	if key == "" {
		return rec
	}
	rec.Item.TaskID = cmp.Or(strings.TrimSpace(rec.Item.TaskID), key)
	rec.Item.UpdatedAt = nowMs
	if prev, ok := ds.items.Load(key); ok {
		rec.Seq = prev.(dispatchRecord).Seq
	} else {
		rec.Seq = ds.seq.Add(1)
	}
	ds.items.Store(key, rec)
	if all := ds.snapshotSorted(); len(all) > maxDispatches {
		for _, old := range all[:len(all)-maxDispatches] {
			ds.items.Delete(old.Item.TaskID)
		}
	}
	return rec
}

func (ds *dispatchStore) find(taskID, callID string) (dispatchRecord, bool) {
	if tid := strings.TrimSpace(taskID); tid != "" {
		if raw, ok := ds.items.Load(tid); ok {
			return raw.(dispatchRecord), true
		}
	}
	cid := strings.TrimSpace(callID)
	if cid == "" {
		return dispatchRecord{}, false
	}
	if raw, ok := ds.items.Load(cid); ok {
		return raw.(dispatchRecord), true
	}
	var found dispatchRecord
	ok := false
	ds.items.Range(func(_, v any) bool {
		rec := v.(dispatchRecord)
		if rec.Item.CallID == cid && (!ok || rec.Seq > found.Seq) {
			found = rec
			ok = true
		}
		return true
	})
	return found, ok
}

func (ds *dispatchStore) snapshotSorted() []dispatchRecord {
	var out []dispatchRecord
	ds.items.Range(func(_, v any) bool {
		out = append(out, v.(dispatchRecord))
		return true
	})
	slices.SortFunc(out, func(a, b dispatchRecord) int {
		return cmp.Compare(a.Seq, b.Seq)
	})
	return out
}

func (ds *dispatchStore) visibleForChild(childID string) []collabdata.SideChatDispatchItem {
	cid := strings.TrimSpace(childID)
	if cid == "" {
		return nil
	}
	var active []collabdata.SideChatDispatchItem
	var terminal []collabdata.SideChatDispatchItem
	for _, rec := range ds.snapshotSorted() {
		if rec.Item.ChildSessionID != cid || rec.Dismissed {
			continue
		}
		switch rec.Item.Status {
		case collabdata.DispatchQueued, collabdata.DispatchRunning:
			active = append(active, rec.Item)
		case collabdata.DispatchDone, collabdata.DispatchFailed, collabdata.DispatchStopped:
			terminal = append(terminal, rec.Item)
		}
	}
	if len(terminal) > recentDoneKeep {
		terminal = terminal[len(terminal)-recentDoneKeep:]
	}
	return append(terminal, active...)
}

// SendParentQueueItemNow 直接经 *turnctl.Controller 立即派发父会话排队项，彻底淘汰 parent.enqueue 协议隧道。
func (m *Module) SendParentQueueItemNow(ctx context.Context, parentID, itemID string) error {
	if m == nil || m.svc == nil {
		return fmt.Errorf("%w: side-chat service unavailable", collab.ErrUnsupported)
	}
	pid := strings.TrimSpace(parentID)
	iid := strings.TrimSpace(itemID)
	if !isSafeID(pid) || iid == "" {
		return fmt.Errorf("%w: send_now requires valid parentSessionId and itemId", collab.ErrInvalidArgument)
	}
	if m.cfg.Turns == nil {
		return fmt.Errorf("%w: turn controller unavailable for send_now", collab.ErrUnsupported)
	}
	return m.cfg.Turns.SendCollabQueueItemNow(ctx, pid, iid)
}

// TransferParentQueueItemToSideChat 优先复用目标或最早侧聊标签（无则新建），直接经 A003 两阶段转交父队列条目，
// 完整保留附件、文件引用与未水合视图保护，彻底告别 parent.enqueue(transfer_to_child) 隧道。
func (m *Module) TransferParentQueueItemToSideChat(ctx context.Context, parentID, childID, itemID string) (string, error) {
	if m == nil || m.svc == nil {
		return "", fmt.Errorf("%w: side-chat service unavailable", collab.ErrUnsupported)
	}
	pid := strings.TrimSpace(parentID)
	cid := strings.TrimSpace(childID)
	iid := strings.TrimSpace(itemID)
	if !isSafeID(pid) || iid == "" {
		return "", fmt.Errorf("%w: transfer_to_child requires valid parentSessionId and itemId", collab.ErrInvalidArgument)
	}
	if cid == "" {
		if existing, _ := m.ListSideChatSessionsForParent(ctx, pid); len(existing) > 0 {
			cid = existing[0].ID
		} else {
			created, err := m.CreateSideChatSession(ctx, pid, "")
			if err != nil {
				return "", err
			}
			cid = created.ID
		}
	}
	if m.cfg.Turns != nil {
		if err := m.cfg.Turns.TransferCollabQueueItem(ctx, pid, cid, iid); err != nil {
			return "", err
		}
		m.notifyListeners(pid)
		return cid, nil
	}
	st := m.store()
	if st == nil {
		return "", fmt.Errorf("%w: session store unavailable", collab.ErrUnsupported)
	}
	items, err := st.ListQueue(ctx, pid)
	if err != nil {
		return "", err
	}
	idx := slices.IndexFunc(items, func(it session.QueueItem) bool {
		return it.ID == iid
	})
	if idx < 0 {
		return "", fmt.Errorf("%w: queue item not found", collab.ErrNotFound)
	}
	if _, err := m.svc.Start(ctx, collab.StartRequest{
		CallerOwner: ModuleID,
		SessionID:   cid,
		Prompt:      cmp.Or(items[idx].Text, items[idx].DisplayText),
	}); err != nil {
		return "", err
	}
	if err := st.RemoveTransferredQueueItem(context.WithoutCancel(ctx), pid, items[idx]); err != nil {
		return "", err
	}
	m.notifyListeners(pid)
	return cid, nil
}

// ExecuteDispatchAction 执行派单卡与任务条的全部去向动作并同步 TaskLedger 与订阅者。
func (m *Module) ExecuteDispatchAction(
	ctx context.Context,
	req collabdata.SideChatDispatchActionRequest,
) (collabdata.SideChatDispatchActionResult, error) {
	if m == nil || m.svc == nil {
		return collabdata.SideChatDispatchActionResult{}, fmt.Errorf("%w: side-chat service unavailable", collab.ErrUnsupported)
	}
	rec, found := m.dispatches.find(req.TaskID, req.CallID)
	if !found {
		rec = dispatchRecord{
			Item: collabdata.SideChatDispatchItem{
				TaskID:          cmp.Or(strings.TrimSpace(req.TaskID), strings.TrimSpace(req.CallID), newRandomID("sctask")),
				CallID:          strings.TrimSpace(req.CallID),
				ParentSessionID: strings.TrimSpace(req.ParentSessionID),
				ChildSessionID:  strings.TrimSpace(req.ChildSessionID),
				Status:          collabdata.DispatchPending,
			},
			Mode: "card",
		}
	}
	rec.Item.Title = cmp.Or(strings.TrimSpace(req.Title), rec.Item.Title)
	rec.Item.Instruction = cmp.Or(strings.TrimSpace(req.Instruction), rec.Item.Instruction)
	act := strings.ToLower(strings.TrimSpace(req.Action))
	draft, err := m.applyDispatchAction(ctx, act, &rec, req)
	if err != nil {
		return collabdata.SideChatDispatchActionResult{}, err
	}
	rec = m.dispatches.upsert(rec, m.now().UnixMilli())
	m.syncDispatchLedger(ctx, rec, act)
	m.notifyListeners(rec.Item.ParentSessionID)
	return collabdata.SideChatDispatchActionResult{
		Item:  rec.Item,
		Draft: draft,
	}, nil
}

func (m *Module) applyDispatchAction(
	ctx context.Context,
	act string,
	rec *dispatchRecord,
	req collabdata.SideChatDispatchActionRequest,
) (string, error) {
	text := cmp.Or(strings.TrimSpace(rec.Item.Instruction), strings.TrimSpace(rec.Item.Title))
	switch act {
	case "enqueue", "queue", "main", "retry":
		return "", m.dispatchToMainEnqueue(ctx, rec, text)
	case "steer":
		if rec.Item.ParentSessionID == "" || text == "" {
			return "", fmt.Errorf("%w: steer requires parentSessionId and instruction", collab.ErrInvalidArgument)
		}
		res, err := m.svc.SteerParent(ctx, ModuleID, collab.ParentEnqueueRequest{
			ParentSessionID: rec.Item.ParentSessionID,
			ChildID:         rec.Item.ChildSessionID,
			TaskID:          rec.Item.TaskID,
			Origin:          "child",
			Title:           rec.Item.Title,
			Text:            text,
			DisplayText:     text,
			Steer:           true,
			DeliverMode:     collab.ParentDeliverModeSteer,
		})
		if err != nil {
			return "", err
		}
		rec.Item.QueueItemID = cmp.Or(res.QueueItemID, rec.Item.QueueItemID)
		rec.Item.Destination = "main"
		rec.Item.TargetSessionID = rec.Item.ParentSessionID
		rec.Item.Status = collabdata.DispatchRunning
		m.ensureDispatchRegistered(ctx, rec, delivery.TaskRunning)
		return "", nil
	case "send", "send_now", "immediate", "run_now":
		return "", m.dispatchToMainSendOrRunNow(ctx, act, rec, text)
	case "dismiss", "ignore":
		rec.Dismissed = true
		rec.Item.Status = collabdata.DispatchDismissed
		return "", nil
	case "cancel", "withdraw":
		if rec.Item.ParentSessionID != "" {
			if _, err := m.svc.ClearParentQueue(ctx, collab.ParentClearRequest{
				ParentSessionID: rec.Item.ParentSessionID,
				QueueItemID:     cmp.Or(rec.Item.QueueItemID, rec.Item.TaskID),
			}); err != nil {
				return "", err
			}
		}
		rec.Item.Status = collabdata.DispatchStopped
		rec.Dismissed = true
		if act == "withdraw" {
			return text, nil
		}
		return "", nil
	case "here", "do_here":
		if rec.Item.ChildSessionID == "" || text == "" {
			return "", fmt.Errorf("%w: do_here requires childSessionId and instruction", collab.ErrInvalidArgument)
		}
		if _, err := m.svc.Start(ctx, collab.StartRequest{
			CallerOwner: ModuleID,
			SessionID:   rec.Item.ChildSessionID,
			Prompt:      text,
		}); err != nil {
			return "", err
		}
		rec.Item.Destination = "here"
		rec.Item.TargetSessionID = rec.Item.ChildSessionID
		rec.Item.Status = collabdata.DispatchRunning
		m.ensureDispatchRegistered(ctx, rec, delivery.TaskRunning)
		return "", nil
	case "new", "new_session":
		return "", m.dispatchToNewSession(ctx, rec, text, req)
	case "peer", "existing":
		target := strings.TrimSpace(req.Target)
		if target == "" || rec.Item.ParentSessionID == "" || text == "" {
			return "", fmt.Errorf("%w: peer dispatch requires target, parentSessionId, and instruction", collab.ErrInvalidArgument)
		}
		res, err := m.svc.PeerSend(ctx, rec.Item.ParentSessionID, ModuleID, collab.PeerSendRequest{
			To:              target,
			Message:         text,
			FromLabelSuffix: locales.ChatFromSideChat(),
		})
		if err != nil {
			return "", err
		}
		rec.Item.Destination = "existing"
		rec.Item.TargetSessionID = cmp.Or(res.ToSession, target)
		rec.Item.TargetTitle = cmp.Or(res.ToLabel, res.ToName, rec.Item.TargetSessionID)
		rec.Item.Status = collabdata.DispatchDone
		return "", nil
	default:
		return "", fmt.Errorf("%w: unsupported dispatch action %q", collab.ErrInvalidArgument, act)
	}
}

func (m *Module) dispatchToMainEnqueue(ctx context.Context, rec *dispatchRecord, text string) error {
	if rec.Item.ParentSessionID == "" || text == "" {
		return fmt.Errorf("%w: enqueue requires parentSessionId and instruction", collab.ErrInvalidArgument)
	}
	res, err := m.svc.EnqueueParent(ctx, ModuleID, collab.ParentEnqueueRequest{
		ParentSessionID: rec.Item.ParentSessionID,
		ChildID:         rec.Item.ChildSessionID,
		TaskID:          rec.Item.TaskID,
		Origin:          "child",
		Title:           rec.Item.Title,
		Text:            text,
		DisplayText:     text,
		DeliverMode:     collab.ParentDeliverModeEnqueue,
		PumpIfIdle:      true,
	})
	if err != nil {
		return err
	}
	if res.QueueItemID != "" {
		rec.Item.QueueItemID = res.QueueItemID
		if !rec.LedgerRegistered {
			rec.Item.TaskID = res.QueueItemID
		}
	}
	rec.Item.Destination = "main"
	rec.Item.TargetSessionID = rec.Item.ParentSessionID
	rec.Dismissed = false
	rec.Item.Status = collabdata.DispatchQueued
	taskState := delivery.TaskQueued
	if res.Pumped {
		rec.Item.Status = collabdata.DispatchRunning
		taskState = delivery.TaskRunning
	}
	m.ensureDispatchRegistered(ctx, rec, taskState)
	return nil
}

func (m *Module) dispatchToMainSendOrRunNow(ctx context.Context, act string, rec *dispatchRecord, text string) error {
	if rec.Item.ParentSessionID == "" || text == "" {
		return fmt.Errorf("%w: send requires parentSessionId and instruction", collab.ErrInvalidArgument)
	}
	qid := cmp.Or(rec.Item.QueueItemID, rec.Item.TaskID)
	if act != "send" || (rec.Item.Status == collabdata.DispatchQueued && qid != "") {
		if err := m.SendParentQueueItemNow(ctx, rec.Item.ParentSessionID, qid); err != nil {
			return err
		}
	} else if _, err := m.svc.SendParentSync(ctx, rec.Item.ParentSessionID, text, commands.DeliveryFollowUp); err != nil {
		return err
	}
	rec.Item.Destination = "main"
	rec.Item.TargetSessionID = rec.Item.ParentSessionID
	rec.Item.Status = collabdata.DispatchRunning
	m.ensureDispatchRegistered(ctx, rec, delivery.TaskRunning)
	return nil
}

func (m *Module) dispatchToNewSession(
	ctx context.Context,
	rec *dispatchRecord,
	text string,
	req collabdata.SideChatDispatchActionRequest,
) error {
	if text == "" {
		return fmt.Errorf("%w: new_session requires instruction", collab.ErrInvalidArgument)
	}
	var parent session.Summary
	if st := m.store(); st != nil && rec.Item.ParentSessionID != "" {
		parent, _ = st.Get(ctx, rec.Item.ParentSessionID)
	}
	res, err := m.svc.Launch(ctx, collab.LaunchRequest{
		CallerOwner:     ModuleID,
		ParentSessionID: rec.Item.ParentSessionID,
		ProjectID:       parent.ProjectID,
		CWD:             parent.CWD,
		Kind:            "spawn",
		Title:           rec.Item.Title,
		Prompt:          text,
		StartTurn:       true,
		Model:           strings.TrimSpace(req.Model),
		ThinkingEffort:  cmp.Or(strings.TrimSpace(req.ThinkingEffort), parent.ThinkingEffort),
		ReportBack:      req.ReportBack,
		CallIn:          rec.Item.ChildSessionID,
		ToolCallID:      rec.Item.CallID,
	})
	if err != nil {
		return err
	}
	rec.Item.Destination = "new"
	rec.Item.TargetSessionID = res.SessionID
	rec.Item.TargetTitle = cmp.Or(res.Title, rec.Item.Title)
	rec.Item.Status = collabdata.DispatchRunning
	if rec.Item.ChildSessionID != "" && res.SessionID != "" {
		m.spawnedBySide.Store(rec.Item.ChildSessionID+"\x00"+res.SessionID, res.SessionID)
	}
	m.ensureDispatchRegistered(ctx, rec, delivery.TaskRunning)
	return nil
}

func (m *Module) markParentDispatchesStopped(parentID string, matchStatuses ...collabdata.SideChatDispatchStatus) []string {
	var stoppedIDs []string
	now := m.now().UnixMilli()
	for _, rec := range m.dispatches.snapshotSorted() {
		if rec.Item.ParentSessionID == parentID && slices.Contains(matchStatuses, rec.Item.Status) {
			rec.Item.Status = collabdata.DispatchStopped
			m.dispatches.upsert(rec, now)
			if (rec.LedgerRegistered || rec.Mode == "direct") && rec.Item.TaskID != "" {
				stoppedIDs = append(stoppedIDs, rec.Item.TaskID)
			}
		}
	}
	return stoppedIDs
}

func (m *Module) cancelOwnedParentTasks(
	ctx context.Context,
	parentID string,
	stateFilter delivery.TaskState,
	knownIDs []string,
	reason string,
) int {
	seen := map[string]bool{}
	var targets []string
	add := func(id string) {
		if id = strings.TrimSpace(id); id != "" && !seen[id] {
			seen[id] = true
			targets = append(targets, id)
		}
	}
	if tasks, _, err := m.svc.ListTasks(ctx, collab.ListTasksRequest{
		ParentSessionID: parentID,
		Owner:           ModuleID,
		Origin:          delivery.TaskOriginSidechat,
		State:           stateFilter,
		ActiveOnly:      stateFilter == "",
	}); err == nil {
		for _, task := range tasks {
			if task.OwnedBy(ModuleID) && (task.Origin == "" || task.Origin == delivery.TaskOriginSidechat) {
				add(task.ID)
			}
		}
	}
	for _, id := range knownIDs {
		add(id)
	}
	cancelled := 0
	for _, tid := range targets {
		if res, err := m.svc.CancelTask(ctx, ModuleID, collab.CancelTaskRequest{
			TaskID:          tid,
			ParentSessionID: parentID,
			Reason:          reason,
		}); err == nil {
			cancelled += max(res.Cancelled, 1)
		}
	}
	return cancelled
}

func (m *Module) ensureDispatchRegistered(ctx context.Context, rec *dispatchRecord, st delivery.TaskState) {
	if rec == nil || rec.LedgerRegistered || rec.Item.TaskID == "" || rec.Item.ParentSessionID == "" {
		return
	}
	saved, _, err := m.svc.RegisterTask(ctx, ModuleID, delivery.TaskRecord{
		ID:              rec.Item.TaskID,
		ParentSessionID: rec.Item.ParentSessionID,
		ChildSessionID:  rec.Item.ChildSessionID,
		ToolCallID:      rec.Item.CallID,
		Owner:           ModuleID,
		Origin:          delivery.TaskOriginSidechat,
		Description:     rec.Item.Title,
		Prompt:          cmp.Or(rec.Item.Instruction, rec.Item.Title),
		State:           st,
	})
	if err == nil {
		rec.LedgerRegistered = true
		rec.Item.TaskID = cmp.Or(saved.ID, rec.Item.TaskID)
	}
}

func (m *Module) syncDispatchLedger(ctx context.Context, rec dispatchRecord, action string) {
	if (!rec.LedgerRegistered && rec.Mode != "direct") || rec.Item.TaskID == "" {
		return
	}
	switch rec.Item.Status {
	case collabdata.DispatchQueued:
		_, _, _ = m.svc.UpdateTask(ctx, ModuleID, collab.UpdateTaskRequest{
			TaskID: rec.Item.TaskID,
			State:  delivery.TaskQueued,
		})
	case collabdata.DispatchRunning:
		_, _, _ = m.svc.UpdateTask(ctx, ModuleID, collab.UpdateTaskRequest{
			TaskID: rec.Item.TaskID,
			State:  delivery.TaskRunning,
		})
	case collabdata.DispatchStopped, collabdata.DispatchDismissed:
		_, _ = m.svc.CancelTask(ctx, ModuleID, collab.CancelTaskRequest{
			TaskID:          rec.Item.TaskID,
			ParentSessionID: rec.Item.ParentSessionID,
			Reason:          "sidechat_" + action,
		})
	}
}
