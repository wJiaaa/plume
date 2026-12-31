// parent_queue.go 实现 L3 父会话安全派单队列（SQLite 持久化、UI 队列同步与回滚、空闲推泵）
// 以及父/侧聊会话截断与删前捕获 ParentSessionID 的级联清理事务。
package collab

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"plume/internal/core/agent/delivery"
	"plume/internal/core/commands"
	"plume/internal/core/session"
)

const (
	// ParentDeliverModeEnqueue 表示排入父会话尾部队列。
	ParentDeliverModeEnqueue = "enqueue"
	// ParentDeliverModeSend 表示立即向父会话发送新消息。
	ParentDeliverModeSend = "send"
	// ParentDeliverModeSteer 表示向运行中的父会话发起实时插话。
	ParentDeliverModeSteer = "steer"
	// ParentDeliverModeSendNow 表示立即发出父会话中已排队的指定条目。
	ParentDeliverModeSendNow = "send_now"
	// ParentDeliverModeTransferToChild 表示将父会话排队项原子转发至侧聊子会话并在受理后移除源项。
	ParentDeliverModeTransferToChild = "transfer_to_child"

	maxParentEnqueueBytes = 1 << 20
)

// ParentEnqueueRequest 描述向父会话排单、发送、插话或转交队列项的参数。
type ParentEnqueueRequest struct {
	ParentSessionID string
	Text            string
	Title           string
	DisplayText     string
	Origin          string
	ChildID         string
	TaskID          string
	DeliverMode     string
	Steer           bool
	PumpIfIdle      bool
}

// ParentEnqueueResult 描述父会话队列写入或立即投递的结果。
type ParentEnqueueResult struct {
	ParentSessionID string
	QueueItemID     string
	TurnID          string
	Queued          bool
	Pumped          bool
	QueueLen        int
}

// ParentClearRequest 描述按可选条目/子会话/任务/来源条件清理父会话队列的参数。
type ParentClearRequest struct {
	ParentSessionID string
	QueueItemID     string
	ChildID         string
	TaskID          string
	Origin          string
}

// ParentClearResult 描述清理父会话队列后的结果汇总。
type ParentClearResult struct {
	ParentSessionID string
	Cleared         int
	RemovedIDs      []string
	QueueLen        int
}

// ParentListRequest 描述列举父会话待执行队列条目的过滤条件。
type ParentListRequest struct {
	ParentSessionID string
	ChildID         string
	Origin          string
}

// ParentListResult 返回匹配的父会话排队条目与总队列长度。
type ParentListResult struct {
	ParentSessionID string
	Items           []session.QueueItem
	QueueLen        int
}

// ParentCascadeResult 汇总父会话截断或删除级联清理事务取消/移除的任务、停跑与归档子会话以及清空的队列 ID。
type ParentCascadeResult struct {
	SessionID          string
	CancelledTaskIDs   []string
	RemovedTaskIDs     []string
	StoppedSessionIDs  []string
	ArchivedSessionIDs []string
	ClearedQueueIDs    []string
}

// EnqueueParent 完成父会话 SQLite 排队落盘、UI 队列同步（失败回滚 SQLite）与空闲推泵。
func (s *Service) EnqueueParent(ctx context.Context, fromOwner string, req ParentEnqueueRequest) (ParentEnqueueResult, error) {
	if s == nil {
		return ParentEnqueueResult{}, fmt.Errorf("%w: collab service unavailable", ErrUnsupported)
	}
	parentID, text, err := validateParentEnqueue(req, "enqueue")
	if err != nil {
		return ParentEnqueueResult{}, err
	}
	mode := strings.ToLower(strings.TrimSpace(req.DeliverMode))
	if mode == ParentDeliverModeSend {
		return s.SendParent(ctx, fromOwner, req)
	}
	if mode == ParentDeliverModeSteer || req.Steer {
		return s.SteerParent(ctx, fromOwner, req)
	}
	st := s.store()
	if st == nil {
		return ParentEnqueueResult{}, fmt.Errorf("%w: session store is not configured", ErrUnsupported)
	}
	item := buildParentQueueItem(parentID, fromOwner, text, req, s.now().UnixMilli())
	saved, err := st.Enqueue(ctx, parentID, item)
	if err != nil {
		return ParentEnqueueResult{}, err
	}
	if err := s.syncQueueAppendOrRollback(ctx, st, parentID, saved); err != nil {
		return ParentEnqueueResult{}, err
	}
	pumped := false
	if req.PumpIfIdle && s.isParentIdle(ctx, parentID) {
		_, pumped = s.pumpIdleQueueHead(ctx, parentID)
	}
	qLen := 0
	if items, lErr := st.ListQueue(ctx, parentID); lErr == nil {
		qLen = len(items)
	}
	return ParentEnqueueResult{
		ParentSessionID: parentID, QueueItemID: saved.ID,
		Queued: true, Pumped: pumped, QueueLen: qLen,
	}, nil
}

// SendParent 向目标父会话立即发轮，或按 send_now / transfer_to_child 处理既有排队项。
func (s *Service) SendParent(ctx context.Context, _ string, req ParentEnqueueRequest) (ParentEnqueueResult, error) {
	if s == nil {
		return ParentEnqueueResult{}, fmt.Errorf("%w: collab service unavailable", ErrUnsupported)
	}
	origin := strings.ToLower(strings.TrimSpace(req.Origin))
	mode := strings.ToLower(strings.TrimSpace(req.DeliverMode))
	switch {
	case origin == ParentDeliverModeSendNow || mode == ParentDeliverModeSendNow:
		parentID, itemID := strings.TrimSpace(req.ParentSessionID), cmp.Or(strings.TrimSpace(req.TaskID), strings.TrimSpace(req.DisplayText))
		if !isSafeCollabID(parentID) || itemID == "" {
			return ParentEnqueueResult{}, fmt.Errorf("%w: send_now requires valid parentSessionId and itemId", ErrInvalidArgument)
		}
		if s.turns == nil {
			return ParentEnqueueResult{}, fmt.Errorf("%w: send_now handler is not configured", ErrUnsupported)
		}
		if err := s.turns.SendCollabQueueItemNow(ctx, parentID, itemID); err != nil {
			return ParentEnqueueResult{}, err
		}
		return ParentEnqueueResult{ParentSessionID: parentID, QueueItemID: itemID}, nil
	case origin == ParentDeliverModeTransferToChild || mode == ParentDeliverModeTransferToChild:
		parentID := strings.TrimSpace(req.ParentSessionID)
		childID := strings.TrimSpace(req.ChildID)
		itemID := cmp.Or(strings.TrimSpace(req.TaskID), strings.TrimSpace(req.DisplayText))
		if !isSafeCollabID(parentID) || !isSafeCollabID(childID) || itemID == "" {
			return ParentEnqueueResult{}, fmt.Errorf("%w: transfer_to_child requires parentSessionId, childId, and itemId", ErrInvalidArgument)
		}
		if s.turns == nil {
			return ParentEnqueueResult{}, fmt.Errorf("%w: transfer_to_child handler is not configured", ErrUnsupported)
		}
		if err := s.turns.TransferCollabQueueItem(ctx, parentID, childID, itemID); err != nil {
			return ParentEnqueueResult{}, err
		}
		return ParentEnqueueResult{ParentSessionID: parentID, QueueItemID: itemID}, nil
	}
	parentID, text, err := validateParentEnqueue(req, "send")
	if err != nil {
		return ParentEnqueueResult{}, err
	}
	if s.turns == nil {
		return ParentEnqueueResult{}, fmt.Errorf("%w: parent send handler is not configured", ErrUnsupported)
	}
	turnID, err := s.SendParentSync(ctx, parentID, text, commands.DeliveryFollowUp)
	if err != nil {
		return ParentEnqueueResult{}, err
	}
	return ParentEnqueueResult{ParentSessionID: parentID, TurnID: turnID}, nil
}

// SteerParent 向运行中的父会话发起实时插话；无即时控制器时回落写入 SQLite Steered 队列并同步 UI。
func (s *Service) SteerParent(ctx context.Context, fromOwner string, req ParentEnqueueRequest) (ParentEnqueueResult, error) {
	if s == nil {
		return ParentEnqueueResult{}, fmt.Errorf("%w: collab service unavailable", ErrUnsupported)
	}
	parentID, text, err := validateParentEnqueue(req, "steer")
	if err != nil {
		return ParentEnqueueResult{}, err
	}
	switch {
	case s.turns != nil:
		if _, err := s.SendParentSync(ctx, parentID, text, commands.DeliverySteer); err != nil {
			return ParentEnqueueResult{}, err
		}
		return ParentEnqueueResult{ParentSessionID: parentID}, nil
	case s.store() != nil:
		st := s.store()
		item := buildParentQueueItem(parentID, fromOwner, text, req, s.now().UnixMilli())
		item.Steered = true
		saved, err := st.PushSteered(ctx, parentID, item)
		if err != nil {
			return ParentEnqueueResult{}, err
		}
		if err := s.syncQueueAppendOrRollback(ctx, st, parentID, saved); err != nil {
			return ParentEnqueueResult{}, err
		}
		items, _ := st.ListQueue(ctx, parentID)
		return ParentEnqueueResult{
			ParentSessionID: parentID, QueueItemID: saved.ID, Queued: true, QueueLen: len(items),
		}, nil
	default:
		return ParentEnqueueResult{}, fmt.Errorf("%w: parent steer handler is not configured", ErrUnsupported)
	}
}

// ClearParentQueue 按过滤条件清理父会话 SQLite 队列条目并同步 UI。
func (s *Service) ClearParentQueue(ctx context.Context, req ParentClearRequest) (ParentClearResult, error) {
	st := s.store()
	if s == nil || st == nil {
		return ParentClearResult{}, fmt.Errorf("%w: session store is not configured", ErrUnsupported)
	}
	parentID := strings.TrimSpace(req.ParentSessionID)
	if !isSafeCollabID(parentID) {
		return ParentClearResult{}, fmt.Errorf("%w: clear requires valid parentSessionId", ErrInvalidArgument)
	}
	removed, remaining, err := s.removeMatchingQueueItems(ctx, st, parentID, func(it session.QueueItem) bool {
		return matchQueueClearFilter(it, req)
	})
	if err != nil {
		return ParentClearResult{}, err
	}
	return ParentClearResult{
		ParentSessionID: parentID, Cleared: len(removed), RemovedIDs: removed, QueueLen: remaining,
	}, nil
}

// ListParentQueue 列举父会话待执行队列条目并支持按 ChildID/Origin 过滤。
func (s *Service) ListParentQueue(ctx context.Context, req ParentListRequest) (ParentListResult, error) {
	st := s.store()
	if s == nil || st == nil {
		return ParentListResult{}, fmt.Errorf("%w: session store is not configured", ErrUnsupported)
	}
	parentID := strings.TrimSpace(req.ParentSessionID)
	if !isSafeCollabID(parentID) {
		return ParentListResult{}, fmt.Errorf("%w: list requires valid parentSessionId", ErrInvalidArgument)
	}
	all, err := st.ListQueue(ctx, parentID)
	if err != nil {
		return ParentListResult{}, err
	}
	childFilter, originFilter := strings.TrimSpace(req.ChildID), strings.TrimSpace(req.Origin)
	out := make([]session.QueueItem, 0, len(all))
	for _, it := range all {
		if (childFilter != "" && it.ChildID != childFilter) || (originFilter != "" && it.Origin != originFilter) {
			continue
		}
		out = append(out, it)
	}
	return ParentListResult{ParentSessionID: parentID, Items: out, QueueLen: len(all)}, nil
}

// SendParentSync 经受控 UI 同步调用 turnctl.Controller.SendToSession 向父会话投递消息。
func (s *Service) SendParentSync(ctx context.Context, parentID, text string, deliver commands.Delivery) (string, error) {
	if s == nil || s.turns == nil {
		return "", fmt.Errorf("%w: turn controller unavailable", ErrUnsupported)
	}
	if err := s.ensureHydratedSession(ctx, parentID); err != nil {
		return "", err
	}
	var (
		turnID  string
		sendErr error
	)
	if err := s.callUISync(ctx, func() {
		turnID, sendErr = s.turns.SendToSession(parentID, text, deliver)
	}); err != nil {
		return "", err
	}
	return turnID, sendErr
}

// CascadeParentTruncated 在父会话撤回/编辑截断时联动清理撤回任务、归档对应本地子会话、停跑其余活跃子会话并清协作排队项。
func (s *Service) CascadeParentTruncated(ctx context.Context, parentID string, removedToolCallIDs []string) (ParentCascadeResult, error) {
	pid := strings.TrimSpace(parentID)
	res := ParentCascadeResult{SessionID: pid}
	if s == nil || pid == "" {
		return res, nil
	}
	if s.deps.OnParentLifecycle != nil {
		s.deps.OnParentLifecycle(pid, delivery.TaskStopParentTruncated)
	}
	st := s.store()
	if ledger := s.taskLedger(); ledger != nil {
		var toStop []delivery.TaskRecord
		if len(removedToolCallIDs) > 0 {
			removed := ledger.PruneTruncatedToolCalls(pid, removedToolCallIDs)
			archivedSeen := map[string]bool{}
			for _, rec := range removed {
				res.RemovedTaskIDs = append(res.RemovedTaskIDs, rec.ID)
				if rec.StopReason == delivery.TaskStopParentTruncated {
					toStop = append(toStop, rec)
				}
				cid := strings.TrimSpace(rec.ChildSessionID)
				if s.isSideChatTaskRecord(rec) {
					continue
				}
				if cid != "" && !rec.IsProviderNative() && !archivedSeen[cid] && st != nil {
					archivedSeen[cid] = true
					if _, archErr := st.SetArchived(ctx, cid, true); archErr == nil {
						res.ArchivedSessionIDs = append(res.ArchivedSessionIDs, cid)
					}
				}
			}
		}
		cancelled := ledger.OnSessionTruncated(pid)
		toStop = append(toStop, cancelled...)
		var stopTargets []delivery.TaskRecord
		for _, rec := range toStop {
			// 侧聊子会话是独立并行会话，父会话截断仅收敛账本记录，不得停跑或归档独立侧聊子会话。
			if s.isSideChatTaskRecord(rec) {
				res.CancelledTaskIDs = append(res.CancelledTaskIDs, rec.ID)
				continue
			}
			stopTargets = append(stopTargets, rec)
		}
		stoppedIDs, stopped := s.stopTasksChildren(ctx, stopTargets, "")
		res.CancelledTaskIDs = append(res.CancelledTaskIDs, stoppedIDs...)
		res.StoppedSessionIDs = stopped
	}
	if st != nil {
		removed, _, err := s.removeMatchingQueueItems(ctx, st, pid, isCollabQueueItem)
		if err != nil {
			return res, err
		}
		res.ClearedQueueIDs = removed
	}
	return res, nil
}

// CascadeSideChatTruncated 在侧聊子会话截断时仅精准取消关联工具调用的任务与父队列项，不误伤无关任务。
func (s *Service) CascadeSideChatTruncated(ctx context.Context, parentID, childID string, removedToolCallIDs []string) (ParentCascadeResult, error) {
	pid, cid := strings.TrimSpace(parentID), strings.TrimSpace(childID)
	res := ParentCascadeResult{SessionID: cid}
	if s == nil || pid == "" || cid == "" || len(removedToolCallIDs) == 0 {
		return res, nil
	}
	cancelledTaskIDs := map[string]bool{}
	if ledger := s.taskLedger(); ledger != nil {
		for _, rec := range ledger.ListForParent(pid) {
			if rec.ChildSessionID != cid || !slices.Contains(removedToolCallIDs, rec.ToolCallID) {
				continue
			}
			if _, changed := ledger.Cancel(rec.ID, delivery.TaskStopParentTruncated); changed {
				res.CancelledTaskIDs = append(res.CancelledTaskIDs, rec.ID)
			}
			cancelledTaskIDs[rec.ID] = true
		}
	}
	if st := s.store(); st != nil {
		removed, _, err := s.removeMatchingQueueItems(ctx, st, pid, func(it session.QueueItem) bool {
			tid := queueItemTaskID(it)
			return it.ChildID == cid && (cancelledTaskIDs[tid] || cancelledTaskIDs[it.ID] || slices.Contains(removedToolCallIDs, tid))
		})
		if err != nil {
			return res, err
		}
		res.ClearedQueueIDs = removed
	}
	return res, nil
}

// CascadeParentDeleted 在会话永久删除时清除关联 TaskLedger 记录、停跑活跃子会话并清净自身与父会话中的关联排队项。
// parentSessionID 应由 session.Store.OnDeletedWithInfo 在 SQL DELETE 前捕获传入，避免删后回查不到父会话。
func (s *Service) CascadeParentDeleted(ctx context.Context, sessionID, parentSessionID string) (ParentCascadeResult, error) {
	sid := strings.TrimSpace(sessionID)
	res := ParentCascadeResult{SessionID: sid}
	if s == nil || sid == "" {
		return res, nil
	}
	if s.deps.OnParentLifecycle != nil {
		s.deps.OnParentLifecycle(sid, delivery.TaskStopParentDeleted)
	}
	st := s.store()
	parentOfDeleted := strings.TrimSpace(parentSessionID)
	if parentOfDeleted == "" && st != nil {
		if sum, err := st.Get(ctx, sid); err == nil {
			parentOfDeleted = strings.TrimSpace(sum.ParentSessionID)
		}
	}
	if ledger := s.taskLedger(); ledger != nil {
		removed := ledger.OnSessionDeleted(sid)
		var stopped []delivery.TaskRecord
		for _, rec := range removed {
			if rec.StopReason == delivery.TaskStopParentDeleted {
				stopped = append(stopped, rec)
			}
		}
		res.CancelledTaskIDs, res.StoppedSessionIDs = s.stopTasksChildren(ctx, stopped, sid)
	}
	if hub := s.collabHub(); hub != nil && parentOfDeleted != "" {
		hub.InvalidateChild(parentOfDeleted, sid)
	}
	if st != nil {
		ownRemoved, _, err := s.removeMatchingQueueItems(ctx, st, sid, func(session.QueueItem) bool { return true })
		if err != nil {
			return res, err
		}
		res.ClearedQueueIDs = append(res.ClearedQueueIDs, ownRemoved...)
		if parentOfDeleted != "" && parentOfDeleted != sid {
			parentRemoved, _, pErr := s.removeMatchingQueueItems(ctx, st, parentOfDeleted, func(it session.QueueItem) bool {
				return it.ChildID == sid
			})
			if pErr != nil {
				return res, pErr
			}
			res.ClearedQueueIDs = append(res.ClearedQueueIDs, parentRemoved...)
		}
	}
	return res, nil
}

func (s *Service) syncQueueAppendOrRollback(ctx context.Context, st *session.Store, parentID string, saved session.QueueItem) error {
	if s.app == nil || s.rt == nil {
		return nil
	}
	err := s.callUISync(ctx, func() {
		v := s.app.Views[parentID]
		if v == nil || slices.ContainsFunc(v.Queue, func(cur session.QueueItem) bool { return cur.ID == saved.ID }) {
			return
		}
		if saved.Steered {
			v.Queue = delivery.InsertSteeredInSlice(v.Queue, saved)
		} else {
			v.Queue = append(v.Queue, saved)
		}
		v.QueueOpGen++
		if s.turns != nil {
			s.turns.NotifyQueueChanged()
		}
	})
	if err != nil {
		cleanCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		if rbErr := st.RemoveQueueItem(cleanCtx, parentID, saved.ID); rbErr != nil {
			log.Printf("plume: collab rollback parent queue item (session=%q, item=%q) failed: %v", parentID, saved.ID, rbErr)
		}
		cancel()
		return err
	}
	return nil
}

func (s *Service) syncQueueRemoveUI(ctx context.Context, parentID string, removedIDs []string) error {
	if len(removedIDs) == 0 || s.app == nil || s.rt == nil || !s.rt.HasDispatch() {
		return nil
	}
	return s.callUISync(ctx, func() {
		if v := s.app.Views[parentID]; v != nil {
			before := len(v.Queue)
			v.Queue = slices.DeleteFunc(v.Queue, func(cur session.QueueItem) bool {
				return slices.Contains(removedIDs, cur.ID)
			})
			if len(v.Queue) != before {
				v.QueueOpGen++
				if s.turns != nil {
					s.turns.NotifyQueueChanged()
				}
			}
		}
	})
}

func (s *Service) isParentIdle(ctx context.Context, parentID string) bool {
	if s.app == nil || s.rt == nil {
		return true
	}
	var idle bool
	return s.callUISync(ctx, func() {
		v := s.app.Views[parentID]
		idle = v == nil || (v.Cancel == nil && !v.Loading && !v.Truncating && !v.Compacting)
	}) == nil && idle
}

func (s *Service) pumpIdleQueueHead(ctx context.Context, parentID string) (string, bool) {
	if s.turns == nil || s.app == nil || s.rt == nil {
		return "", false
	}
	itemID, pumped := "", false
	// 推泵失败仅视为本轮未启动，交由上层保持排队状态。
	_ = s.callUISync(ctx, func() {
		if v := s.app.Views[parentID]; v != nil {
			itemID, pumped = s.turns.PumpIdleQueueHead(v)
		}
	})
	return itemID, pumped
}

func (s *Service) removeMatchingQueueItems(ctx context.Context, st *session.Store, parentID string, match func(session.QueueItem) bool) ([]string, int, error) {
	items, err := st.ListQueue(ctx, parentID)
	if err != nil {
		return nil, 0, err
	}
	var removed []string
	remaining := 0
	for _, it := range items {
		if !match(it) {
			remaining++
			continue
		}
		if err := st.RemoveQueueItem(ctx, parentID, it.ID); err != nil {
			return removed, remaining, err
		}
		removed = append(removed, it.ID)
	}
	if len(removed) > 0 {
		if err := s.syncQueueRemoveUI(ctx, parentID, removed); err != nil {
			return removed, remaining, err
		}
	}
	return removed, remaining, nil
}

func (s *Service) isSideChatTaskRecord(rec delivery.TaskRecord) bool {
	if rec.Origin == delivery.TaskOriginSidechat {
		return true
	}
	return s.deps.IsSideChatOwner != nil && s.deps.IsSideChatOwner(rec.Owner)
}

func (s *Service) stopTasksChildren(ctx context.Context, tasks []delivery.TaskRecord, skipSessionID string) ([]string, []string) {
	var taskIDs, stopped []string
	seen := map[string]bool{}
	for _, rec := range tasks {
		taskIDs = append(taskIDs, rec.ID)
		cid := strings.TrimSpace(rec.ChildSessionID)
		if cid == "" || cid == skipSessionID || seen[cid] {
			continue
		}
		seen[cid] = true
		if err := s.StopSessionSync(ctx, cid); err != nil {
			logCollabErr("collab stop child session", cid, err)
		}
		stopped = append(stopped, cid)
	}
	return taskIDs, stopped
}

func validateParentEnqueue(req ParentEnqueueRequest, action string) (string, string, error) {
	parentID := strings.TrimSpace(req.ParentSessionID)
	if !isSafeCollabID(parentID) {
		return "", "", fmt.Errorf("%w: parent.enqueue %s requires valid parentSessionId", ErrInvalidArgument, action)
	}
	text := strings.TrimSpace(req.Text)
	if text == "" || !utf8.ValidString(text) || strings.ContainsRune(text, 0) || len(text) > maxParentEnqueueBytes {
		return "", "", fmt.Errorf("%w: parent.enqueue %s requires valid non-empty text", ErrInvalidArgument, action)
	}
	if mode := strings.ToLower(strings.TrimSpace(req.DeliverMode)); mode != "" &&
		mode != ParentDeliverModeEnqueue && mode != ParentDeliverModeSend && mode != ParentDeliverModeSteer {
		return "", "", fmt.Errorf("%w: parent.enqueue %s has invalid deliverMode", ErrInvalidArgument, action)
	}
	return parentID, text, nil
}

func buildParentQueueItem(parentID, fromOwner, text string, req ParentEnqueueRequest, createdAtMs int64) session.QueueItem {
	item := session.QueueItem{
		ID: newCollabQueueID(), Text: text, Preview: strings.TrimSpace(req.Title),
		DisplayText: cmp.Or(strings.TrimSpace(req.DisplayText), text),
		Origin:      cmp.Or(strings.TrimSpace(req.Origin), "child"),
		ChildID:     strings.TrimSpace(req.ChildID), FromPlugin: strings.TrimSpace(fromOwner),
		Steered: req.Steer, CreatedAt: createdAtMs,
	}
	if tid := strings.TrimSpace(req.TaskID); tid != "" || item.ChildID != "" || item.FromPlugin != "" {
		kind := ""
		if strings.EqualFold(item.Origin, "subagent") {
			kind = "subagent"
		}
		item.Delivery = &session.RecordDeliveryMeta{
			Kind:          kind,
			FromPlugin:    item.FromPlugin,
			SourceSession: item.ChildID,
			TargetSession: parentID,
			ToolCallID:    tid,
			Summary:       item.Preview,
		}
	}
	return item
}

func queueItemTaskID(it session.QueueItem) string {
	if it.Delivery == nil {
		return ""
	}
	return strings.TrimSpace(it.Delivery.ToolCallID)
}

func matchQueueClearFilter(it session.QueueItem, req ParentClearRequest) bool {
	qid, cid := strings.TrimSpace(req.QueueItemID), strings.TrimSpace(req.ChildID)
	tid, origin := strings.TrimSpace(req.TaskID), strings.TrimSpace(req.Origin)
	if qid == "" && cid == "" && tid == "" && origin == "" {
		return true
	}
	if qid != "" && it.ID != qid {
		return false
	}
	if cid != "" && it.ChildID != cid {
		return false
	}
	if tid != "" && queueItemTaskID(it) != tid {
		return false
	}
	if origin != "" && it.Origin != origin {
		return false
	}
	return true
}

func isCollabQueueItem(it session.QueueItem) bool {
	if strings.TrimSpace(it.ChildID) != "" || strings.TrimSpace(it.FromPlugin) != "" {
		return true
	}
	orig := strings.ToLower(strings.TrimSpace(it.Origin))
	return orig != "" && orig != "user"
}

func newCollabQueueID() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return "pq-" + hex.EncodeToString(b[:])
}
