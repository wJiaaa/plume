// worktree_collab_parent_queue.go 实现受管工作树（workspace.worktree）网关路由、父会话安全派单队列（parent.enqueue）
// 以及父/侧聊会话截断与删除级联清理事务。
package capext

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/session"
	wt "plume/internal/core/workspace/gitutil/worktree"
	"plume/internal/plugin/host/capgate"
	"plume/internal/plugin/runtime/capimpl"
)

const (
	// ParentDeliverModeSendNow 表示立刻中断/发出父会话中已排队的指定条目（走 SendQueueItemNow）。
	ParentDeliverModeSendNow = "send_now"
	// ParentDeliverModeTransferToChild 表示将父会话排队项（含完整附件与文件引用）原子转发到侧聊子会话并在受理后清除源项。
	ParentDeliverModeTransferToChild = "transfer_to_child"
)

// ParentQueueOps 抽象宿主侧 parent.enqueue 能力的全部 5 个父队列投递/管理动作与父/侧聊会话截断/删除级联清理事务。
type ParentQueueOps interface {
	Enqueue(ctx context.Context, fromPlugin string, req pluginapi.ParentEnqueueRequest) (pluginapi.ParentEnqueueResponse, error)
	Send(ctx context.Context, fromPlugin string, req pluginapi.ParentEnqueueRequest) (pluginapi.ParentEnqueueResponse, error)
	Steer(ctx context.Context, fromPlugin string, req pluginapi.ParentEnqueueRequest) (pluginapi.ParentEnqueueResponse, error)
	Clear(ctx context.Context, req pluginapi.ParentEnqueueClearRequest) (pluginapi.ParentEnqueueClearResponse, error)
	List(ctx context.Context, req pluginapi.ParentEnqueueListRequest) (pluginapi.ParentEnqueueListResponse, error)
	CascadeParentTruncated(ctx context.Context, parentID string, removedToolCallIDs []string) (ParentCascadeResult, error)
	CascadeSideChatTruncated(ctx context.Context, parentID, childID string, removedToolCallIDs []string) (ParentCascadeResult, error)
	CascadeParentDeleted(ctx context.Context, sessionID string) (ParentCascadeResult, error)
}

// ParentCascadeResult 汇总父会话截断或删除级联清理事务取消/移除的任务、停跑与归档的子会话以及清空的队列条目 ID。
type ParentCascadeResult struct {
	SessionID          string
	CancelledTaskIDs   []string
	RemovedTaskIDs     []string
	StoppedSessionIDs  []string
	ArchivedSessionIDs []string
	ClearedQueueIDs    []string
}

// ParentQueueConfig 配置 DefaultParentQueueOps 所需的会话库、任务账本、UI 队列同步与空转推泵回调。
type ParentQueueConfig struct {
	Store             *session.Store
	TaskLedger        *delivery.TaskLedger
	SessionOps        SessionOps
	SyncQueueAppend   func(ctx context.Context, parentID string, item session.QueueItem) error
	SyncQueueRemove   func(ctx context.Context, parentID string, removedIDs []string) error
	IsParentIdle      func(ctx context.Context, parentID string) bool
	PumpIdleQueueHead func(ctx context.Context, parentID string) (startedItemID string, pumped bool)
	SendSession       func(ctx context.Context, parentID, text string) (turnID string, err error)
	SendQueueItemNow  func(ctx context.Context, parentID, itemID string) error
	TransferQueueItem func(ctx context.Context, parentID, childID, itemID string) error
	SteerSession      func(ctx context.Context, parentID, text string) error
	StopSession       func(ctx context.Context, sessionID string) error
	Clock             func() time.Time
}

// DefaultParentQueueOps 是 ParentQueueOps 的宿主默认实现，串联 SQLite 排队落盘、UI 同步、空转推泵与级联清理。
type DefaultParentQueueOps struct {
	cfg ParentQueueConfig
}

var _ ParentQueueOps = (*DefaultParentQueueOps)(nil)

// NewDefaultParentQueueOps 构造默认父会话排队与级联清理事务实现。
func NewDefaultParentQueueOps(cfg ParentQueueConfig) *DefaultParentQueueOps {
	return &DefaultParentQueueOps{cfg: cfg}
}

func (p *DefaultParentQueueOps) now() time.Time {
	if p != nil && p.cfg.Clock != nil {
		return p.cfg.Clock()
	}
	return time.Now()
}

// Enqueue 一次完成父会话 SQLite 队列落盘、UI SessionView.Queue 同步回调以及空闲时 PumpIdleQueueHead 推泵。
func (p *DefaultParentQueueOps) Enqueue(ctx context.Context, fromPlugin string, req pluginapi.ParentEnqueueRequest) (pluginapi.ParentEnqueueResponse, error) {
	if p == nil {
		return pluginapi.ParentEnqueueResponse{}, pluginapi.NewError(pluginapi.CodeUnsupported, "parent queue ops not configured")
	}
	parentID, text, err := validateParentEnqueueRequest(req, "enqueue")
	if err != nil {
		return pluginapi.ParentEnqueueResponse{}, err
	}
	if req.DeliverMode == pluginapi.ParentDeliverModeSend {
		return p.Send(ctx, fromPlugin, req)
	}
	if req.DeliverMode == pluginapi.ParentDeliverModeSteer || req.Steer {
		return p.Steer(ctx, fromPlugin, req)
	}
	if p.cfg.Store == nil {
		return pluginapi.ParentEnqueueResponse{}, pluginapi.NewError(pluginapi.CodeUnsupported, "session store is not configured")
	}
	item := buildParentQueueItem(parentID, fromPlugin, text, req, p.now().UnixMilli())
	saved, err := p.cfg.Store.Enqueue(ctx, parentID, item)
	if err != nil {
		return pluginapi.ParentEnqueueResponse{}, capimpl.MapErr(ctx, err)
	}
	if err := p.syncQueueAppendOrRollback(ctx, parentID, saved); err != nil {
		return pluginapi.ParentEnqueueResponse{}, err
	}
	pumped := false
	if req.PumpIfIdle && p.cfg.PumpIdleQueueHead != nil && (p.cfg.IsParentIdle == nil || p.cfg.IsParentIdle(ctx, parentID)) {
		_, pumped = p.cfg.PumpIdleQueueHead(ctx, parentID)
	}
	qLen := 0
	if items, lErr := p.cfg.Store.ListQueue(ctx, parentID); lErr == nil {
		qLen = len(items)
	}
	return pluginapi.ParentEnqueueResponse{
		OK: true, ParentSessionID: parentID, SessionID: parentID,
		QueueItemID: saved.ID, Queued: true, Pumped: pumped, QueueLen: qLen,
	}, nil
}

func (p *DefaultParentQueueOps) syncQueueAppendOrRollback(ctx context.Context, parentID string, saved session.QueueItem) error {
	if p.cfg.SyncQueueAppend == nil {
		return nil
	}
	if err := p.cfg.SyncQueueAppend(ctx, parentID, saved); err != nil {
		// UI 同步失败时立即回滚 SQLite 排队条目，防止磁盘与内存队列分裂。
		cleanCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		if rbErr := p.cfg.Store.RemoveQueueItem(cleanCtx, parentID, saved.ID); rbErr != nil {
			log.Printf("plume: capext rollback parent queue item (session=%q, item=%q) failed: %v", parentID, saved.ID, rbErr)
		}
		cancel()
		return capimpl.MapErr(ctx, err)
	}
	return nil
}

// Send 向目标父会话立即发送一条新消息，或按 DeliverMode 执行排队项立即发出（send_now）/原子转发至子会话（transfer_to_child）。
func (p *DefaultParentQueueOps) Send(ctx context.Context, _ string, req pluginapi.ParentEnqueueRequest) (pluginapi.ParentEnqueueResponse, error) {
	if p == nil {
		return pluginapi.ParentEnqueueResponse{}, pluginapi.NewError(pluginapi.CodeUnsupported, "parent queue ops not configured")
	}
	origin := strings.ToLower(strings.TrimSpace(req.Origin))
	mode := strings.ToLower(strings.TrimSpace(req.DeliverMode))
	switch {
	case origin == ParentDeliverModeSendNow || mode == ParentDeliverModeSendNow:
		parentID, itemID := pickFirst(req.ParentSessionID, req.SessionID), pickFirst(req.TaskID, req.DisplayText)
		if !capimpl.IsSafeID(parentID) || strings.TrimSpace(itemID) == "" {
			return pluginapi.ParentEnqueueResponse{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "send_now requires valid parentSessionId and itemId")
		}
		if p.cfg.SendQueueItemNow == nil {
			return pluginapi.ParentEnqueueResponse{}, pluginapi.NewError(pluginapi.CodeUnsupported, "send_now handler is not configured")
		}
		if err := p.cfg.SendQueueItemNow(ctx, parentID, itemID); err != nil {
			return pluginapi.ParentEnqueueResponse{}, capimpl.MapErr(ctx, err)
		}
		return pluginapi.ParentEnqueueResponse{OK: true, ParentSessionID: parentID, SessionID: parentID, QueueItemID: itemID}, nil
	case origin == ParentDeliverModeTransferToChild || mode == ParentDeliverModeTransferToChild:
		parentID := pickFirst(req.ParentSessionID, req.SessionID)
		childID := strings.TrimSpace(req.ChildID)
		itemID := pickFirst(req.TaskID, req.DisplayText)
		if !capimpl.IsSafeID(parentID) || !capimpl.IsSafeID(childID) || strings.TrimSpace(itemID) == "" {
			return pluginapi.ParentEnqueueResponse{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "transfer_to_child requires parentSessionId, childId, and itemId")
		}
		if p.cfg.TransferQueueItem == nil {
			return pluginapi.ParentEnqueueResponse{}, pluginapi.NewError(pluginapi.CodeUnsupported, "transfer_to_child handler is not configured")
		}
		if err := p.cfg.TransferQueueItem(ctx, parentID, childID, itemID); err != nil {
			return pluginapi.ParentEnqueueResponse{}, capimpl.MapErr(ctx, err)
		}
		return pluginapi.ParentEnqueueResponse{OK: true, ParentSessionID: parentID, SessionID: parentID, QueueItemID: itemID}, nil
	}
	parentID, text, err := validateParentEnqueueRequest(req, "send")
	if err != nil {
		return pluginapi.ParentEnqueueResponse{}, err
	}
	var turnID string
	switch {
	case p.cfg.SendSession != nil:
		turnID, err = p.cfg.SendSession(ctx, parentID, text)
	case p.cfg.SessionOps != nil:
		turnID, err = p.cfg.SessionOps.SendSession(ctx, parentID, text)
	default:
		return pluginapi.ParentEnqueueResponse{}, pluginapi.NewError(pluginapi.CodeUnsupported, "parent send handler is not configured")
	}
	if err != nil {
		return pluginapi.ParentEnqueueResponse{}, capimpl.MapErr(ctx, err)
	}
	return pluginapi.ParentEnqueueResponse{OK: true, ParentSessionID: parentID, SessionID: parentID, TurnID: turnID}, nil
}

// Steer 向运行中的父会话发起插话纠偏；未提供即时插话回调时回落写入 SQLite Steered 队列并同步 UI。
func (p *DefaultParentQueueOps) Steer(ctx context.Context, fromPlugin string, req pluginapi.ParentEnqueueRequest) (pluginapi.ParentEnqueueResponse, error) {
	if p == nil {
		return pluginapi.ParentEnqueueResponse{}, pluginapi.NewError(pluginapi.CodeUnsupported, "parent queue ops not configured")
	}
	parentID, text, err := validateParentEnqueueRequest(req, "steer")
	if err != nil {
		return pluginapi.ParentEnqueueResponse{}, err
	}
	switch {
	case p.cfg.SteerSession != nil:
		if err := p.cfg.SteerSession(ctx, parentID, text); err != nil {
			return pluginapi.ParentEnqueueResponse{}, capimpl.MapErr(ctx, err)
		}
		return pluginapi.ParentEnqueueResponse{OK: true, ParentSessionID: parentID, SessionID: parentID}, nil
	case p.cfg.SessionOps != nil:
		if err := p.cfg.SessionOps.SteerSession(ctx, parentID, text); err != nil {
			return pluginapi.ParentEnqueueResponse{}, capimpl.MapErr(ctx, err)
		}
		return pluginapi.ParentEnqueueResponse{OK: true, ParentSessionID: parentID, SessionID: parentID}, nil
	case p.cfg.Store != nil:
		item := buildParentQueueItem(parentID, fromPlugin, text, req, p.now().UnixMilli())
		item.Steered = true
		saved, err := p.cfg.Store.PushSteered(ctx, parentID, item)
		if err != nil {
			return pluginapi.ParentEnqueueResponse{}, capimpl.MapErr(ctx, err)
		}
		if err := p.syncQueueAppendOrRollback(ctx, parentID, saved); err != nil {
			return pluginapi.ParentEnqueueResponse{}, err
		}
		items, _ := p.cfg.Store.ListQueue(ctx, parentID)
		return pluginapi.ParentEnqueueResponse{
			OK: true, ParentSessionID: parentID, SessionID: parentID,
			QueueItemID: saved.ID, Queued: true, QueueLen: len(items),
		}, nil
	default:
		return pluginapi.ParentEnqueueResponse{}, pluginapi.NewError(pluginapi.CodeUnsupported, "parent steer handler is not configured")
	}
}

// Clear 按父会话与可选条目/子会话/任务/来源维度的过滤条件清理 SQLite 队列条目并同步 UI。
func (p *DefaultParentQueueOps) Clear(ctx context.Context, req pluginapi.ParentEnqueueClearRequest) (pluginapi.ParentEnqueueClearResponse, error) {
	if p == nil || p.cfg.Store == nil {
		return pluginapi.ParentEnqueueClearResponse{}, pluginapi.NewError(pluginapi.CodeUnsupported, "session store is not configured")
	}
	parentID := pickFirst(req.ParentSessionID, req.SessionID)
	if !capimpl.IsSafeID(parentID) {
		return pluginapi.ParentEnqueueClearResponse{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "parent.enqueue clear requires valid parentSessionId")
	}
	removed, remaining, err := p.removeMatchingQueueItems(ctx, parentID, func(it session.QueueItem) bool {
		return matchQueueClearFilter(it, req)
	})
	if err != nil {
		return pluginapi.ParentEnqueueClearResponse{}, capimpl.MapErr(ctx, err)
	}
	return pluginapi.ParentEnqueueClearResponse{
		OK: true, ParentSessionID: parentID, SessionID: parentID,
		Cleared: len(removed), RemovedIDs: removed, QueueLen: remaining,
	}, nil
}

// List 列举父会话待执行队列条目并支持按 ChildID/Origin 过滤。
func (p *DefaultParentQueueOps) List(ctx context.Context, req pluginapi.ParentEnqueueListRequest) (pluginapi.ParentEnqueueListResponse, error) {
	if p == nil || p.cfg.Store == nil {
		return pluginapi.ParentEnqueueListResponse{}, pluginapi.NewError(pluginapi.CodeUnsupported, "session store is not configured")
	}
	parentID := pickFirst(req.ParentSessionID, req.SessionID)
	if !capimpl.IsSafeID(parentID) {
		return pluginapi.ParentEnqueueListResponse{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "parent.enqueue list requires valid parentSessionId")
	}
	all, err := p.cfg.Store.ListQueue(ctx, parentID)
	if err != nil {
		return pluginapi.ParentEnqueueListResponse{}, capimpl.MapErr(ctx, err)
	}
	childFilter, originFilter := strings.TrimSpace(req.ChildID), strings.TrimSpace(req.Origin)
	out := make([]pluginapi.ParentEnqueueItem, 0, len(all))
	for _, it := range all {
		if (childFilter != "" && it.ChildID != childFilter) || (originFilter != "" && it.Origin != originFilter) {
			continue
		}
		out = append(out, queueItemToAPI(it))
	}
	return pluginapi.ParentEnqueueListResponse{
		ParentSessionID: parentID, SessionID: parentID, Items: out, QueueLen: len(all),
	}, nil
}

// CascadeParentTruncated 在父会话撤回/编辑截断时联动移除被撤回回合的历史及活跃任务（按 removedToolCallIDs）、
// 归档对应本地子会话避免起始面板兜底回显、取消其余活跃任务（并停跑子会话）+ 清空父会话关联协作排队项。
func (p *DefaultParentQueueOps) CascadeParentTruncated(ctx context.Context, parentID string, removedToolCallIDs []string) (ParentCascadeResult, error) {
	pid := strings.TrimSpace(parentID)
	res := ParentCascadeResult{SessionID: pid}
	if p == nil || pid == "" {
		return res, nil
	}
	if p.cfg.TaskLedger != nil {
		var toStop []delivery.TaskRecord
		if len(removedToolCallIDs) > 0 {
			removed := p.cfg.TaskLedger.PruneTruncatedToolCalls(pid, removedToolCallIDs)
			archivedSeen := map[string]bool{}
			for _, rec := range removed {
				res.RemovedTaskIDs = append(res.RemovedTaskIDs, rec.ID)
				if rec.StopReason == delivery.TaskStopParentTruncated {
					toStop = append(toStop, rec)
				}
				cid := strings.TrimSpace(rec.ChildSessionID)
				if cid != "" && !rec.IsProviderNative() && !archivedSeen[cid] && p.cfg.Store != nil {
					archivedSeen[cid] = true
					if _, archErr := p.cfg.Store.SetArchived(ctx, cid, true); archErr == nil {
						res.ArchivedSessionIDs = append(res.ArchivedSessionIDs, cid)
					}
				}
			}
		}
		cancelled := p.cfg.TaskLedger.OnSessionTruncated(pid)
		toStop = append(toStop, cancelled...)
		res.CancelledTaskIDs, res.StoppedSessionIDs = p.stopTasksChildren(ctx, toStop, "")
	}
	if p.cfg.Store != nil {
		removed, _, err := p.removeMatchingQueueItems(ctx, pid, isCollabQueueItem)
		if err != nil {
			return res, err
		}
		res.ClearedQueueIDs = removed
	}
	return res, nil
}

// CascadeSideChatTruncated 在侧聊子会话撤回/编辑截断时仅精准取消关联工具调用的任务与父队列项，不误伤其他子会话或无关任务。
func (p *DefaultParentQueueOps) CascadeSideChatTruncated(ctx context.Context, parentID, childID string, removedToolCallIDs []string) (ParentCascadeResult, error) {
	pid, cid := strings.TrimSpace(parentID), strings.TrimSpace(childID)
	res := ParentCascadeResult{SessionID: cid}
	if p == nil || pid == "" || cid == "" || len(removedToolCallIDs) == 0 {
		return res, nil
	}
	cancelledTaskIDs := map[string]bool{}
	if p.cfg.TaskLedger != nil {
		for _, rec := range p.cfg.TaskLedger.ListForParent(pid) {
			if rec.ChildSessionID != cid || !slices.Contains(removedToolCallIDs, rec.ToolCallID) {
				continue
			}
			if _, changed := p.cfg.TaskLedger.Cancel(rec.ID, delivery.TaskStopParentTruncated); changed {
				res.CancelledTaskIDs = append(res.CancelledTaskIDs, rec.ID)
			}
			cancelledTaskIDs[rec.ID] = true
		}
	}
	if p.cfg.Store != nil {
		removed, _, err := p.removeMatchingQueueItems(ctx, pid, func(it session.QueueItem) bool {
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

// CascadeParentDeleted 在会话永久删除时联动取消并清除 TaskLedger 关联任务（并停跑活跃子会话）+ 清空其关联排队项。
func (p *DefaultParentQueueOps) CascadeParentDeleted(ctx context.Context, sessionID string) (ParentCascadeResult, error) {
	sid := strings.TrimSpace(sessionID)
	res := ParentCascadeResult{SessionID: sid}
	if p == nil || sid == "" {
		return res, nil
	}
	parentOfDeleted := ""
	if p.cfg.Store != nil {
		if sum, err := p.cfg.Store.Get(ctx, sid); err == nil {
			parentOfDeleted = strings.TrimSpace(sum.ParentSessionID)
		}
	}
	if p.cfg.TaskLedger != nil {
		removed := p.cfg.TaskLedger.OnSessionDeleted(sid)
		var stopped []delivery.TaskRecord
		for _, rec := range removed {
			if rec.StopReason == delivery.TaskStopParentDeleted {
				stopped = append(stopped, rec)
			}
		}
		res.CancelledTaskIDs, res.StoppedSessionIDs = p.stopTasksChildren(ctx, stopped, sid)
	}
	if p.cfg.Store != nil {
		ownRemoved, _, err := p.removeMatchingQueueItems(ctx, sid, func(session.QueueItem) bool { return true })
		if err != nil {
			return res, err
		}
		res.ClearedQueueIDs = append(res.ClearedQueueIDs, ownRemoved...)
		if parentOfDeleted != "" && parentOfDeleted != sid {
			parentRemoved, _, pErr := p.removeMatchingQueueItems(ctx, parentOfDeleted, func(it session.QueueItem) bool {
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

func (p *DefaultParentQueueOps) removeMatchingQueueItems(ctx context.Context, parentID string, match func(session.QueueItem) bool) ([]string, int, error) {
	items, err := p.cfg.Store.ListQueue(ctx, parentID)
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
		if err := p.cfg.Store.RemoveQueueItem(ctx, parentID, it.ID); err != nil {
			return removed, remaining, err
		}
		removed = append(removed, it.ID)
	}
	if len(removed) > 0 && p.cfg.SyncQueueRemove != nil {
		if err := p.cfg.SyncQueueRemove(ctx, parentID, removed); err != nil {
			return removed, remaining, err
		}
	}
	return removed, remaining, nil
}

func (p *DefaultParentQueueOps) stopTasksChildren(ctx context.Context, tasks []delivery.TaskRecord, skipSessionID string) ([]string, []string) {
	var taskIDs, stopped []string
	seen := map[string]bool{}
	for _, rec := range tasks {
		taskIDs = append(taskIDs, rec.ID)
		cid := strings.TrimSpace(rec.ChildSessionID)
		if cid == "" || cid == skipSessionID || seen[cid] {
			continue
		}
		seen[cid] = true
		if p.cfg.StopSession != nil {
			_ = p.cfg.StopSession(ctx, cid) // 级联停跑子会话，单个失败不阻断其余清理
			stopped = append(stopped, cid)
		} else if p.cfg.SessionOps != nil {
			_ = p.cfg.SessionOps.StopSession(ctx, cid) // 经 SessionOps 停跑子会话
			stopped = append(stopped, cid)
		}
	}
	return taskIDs, stopped
}

func registerWorktreeCollabHandlers(r *capimpl.Router, deps Deps) {
	if r == nil {
		return
	}
	registerAudited(r, deps, pluginapi.CapWorktree, func(ctx context.Context, req capgate.Request) (json.RawMessage, error) {
		return handleWorktreeAction(ctx, deps, req)
	})
}

func invokeWorktreeOp[Req any, Resp any](ctx context.Context, raw json.RawMessage, fn func(context.Context, Req) (Resp, error)) (json.RawMessage, error) {
	var in Req
	if err := capimpl.DecodePayload(raw, &in); err != nil {
		return nil, err
	}
	res, err := fn(ctx, in)
	if err != nil {
		return nil, mapWorktreeCollabErr(ctx, err)
	}
	return capimpl.MarshalJSON(res)
}

func resolveWorktreeSID(explicit, fallback, action string) (string, error) {
	sid := pickFirst(explicit, fallback)
	if !capimpl.IsSafeID(sid) {
		return "", pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("workspace.worktree %s requires valid sessionId", action))
	}
	return sid, nil
}

func handleWorktreeAction(ctx context.Context, deps Deps, req capgate.Request) (json.RawMessage, error) {
	ops := deps.WorktreeOps
	if err := capgate.ContextError(ctx); err != nil {
		return nil, err
	}
	if ops == nil {
		return nil, pluginapi.NewError(pluginapi.CodeUnsupported, "workspace.worktree capability is not configured")
	}
	action := strings.ToLower(strings.TrimSpace(req.Action))
	ownedScope := capgate.CapabilityScope(req.Caller, pluginapi.CapWorktree) == "owned"
	if ownedScope && action != pluginapi.WorktreeActionStatus && action != pluginapi.WorktreeActionList && action != pluginapi.WorktreeActionRemove {
		return nil, pluginapi.NewError(pluginapi.CodePermissionDenied, fmt.Sprintf("workspace.worktree action %q denied under owned scope", req.Action))
	}
	switch action {
	case pluginapi.WorktreeActionStatus:
		return invokeWorktreeOp(ctx, req.Payload, func(c context.Context, in pluginapi.WorktreeStatusRequest) (pluginapi.WorktreeStatusResponse, error) {
			in.SessionID, in.ProjectID = strings.TrimSpace(in.SessionID), strings.TrimSpace(in.ProjectID)
			if in.SessionID == "" && in.ProjectID == "" {
				in.SessionID = strings.TrimSpace(req.SessionID)
			}
			if in.SessionID != "" && !capimpl.IsSafeID(in.SessionID) {
				return pluginapi.WorktreeStatusResponse{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid sessionId")
			}
			if in.ProjectID != "" && !capimpl.IsSafeID(in.ProjectID) {
				return pluginapi.WorktreeStatusResponse{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid projectId")
			}
			if ownedScope {
				if in.SessionID == "" {
					return pluginapi.WorktreeStatusResponse{}, pluginapi.NewError(pluginapi.CodePermissionDenied, "workspace.worktree status requires owned sessionId")
				}
				if err := requireOwnedSessionByStore(c, deps.Store, req.Caller, in.SessionID); err != nil {
					return pluginapi.WorktreeStatusResponse{}, err
				}
			}
			return ops.Status(c, in)
		})
	case pluginapi.WorktreeActionList:
		if !ownedScope {
			return invokeWorktreeOp(ctx, req.Payload, ops.List)
		}
		return invokeWorktreeOp(ctx, req.Payload, func(c context.Context, in pluginapi.WorktreeListRequest) (pluginapi.WorktreeListResponse, error) {
			res, err := ops.List(c, in)
			if err != nil {
				return res, err
			}
			return filterOwnedWorktreeList(c, deps.Store, req.Caller, res), nil
		})
	case pluginapi.WorktreeActionGetConfig:
		return invokeWorktreeOp(ctx, req.Payload, func(c context.Context, _ pluginapi.WorktreeGetConfigRequest) (pluginapi.WorktreeConfigResponse, error) {
			return ops.GetConfig(c)
		})
	case pluginapi.WorktreeActionSaveConfig:
		return invokeWorktreeOp(ctx, req.Payload, ops.SaveConfig)
	case pluginapi.WorktreeActionSetProjectPick:
		return invokeWorktreeOp(ctx, req.Payload, func(c context.Context, in pluginapi.WorktreeSetProjectPickRequest) (pluginapi.WorktreeSetProjectPickResponse, error) {
			if in.ProjectID = strings.TrimSpace(in.ProjectID); !capimpl.IsSafeID(in.ProjectID) {
				return pluginapi.WorktreeSetProjectPickResponse{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "workspace.worktree set_project_pick requires valid projectId")
			}
			return ops.SetProjectPick(c, in)
		})
	case pluginapi.WorktreeActionSync:
		return invokeWorktreeOp(ctx, req.Payload, func(c context.Context, in pluginapi.WorktreeSyncRequest) (pluginapi.WorktreeSyncResponse, error) {
			var err error
			if in.SessionID, err = resolveWorktreeSID(in.SessionID, req.SessionID, "sync"); err != nil {
				return pluginapi.WorktreeSyncResponse{}, err
			}
			return ops.Sync(c, in)
		})
	case pluginapi.WorktreeActionMerge:
		return invokeWorktreeOp(ctx, req.Payload, func(c context.Context, in pluginapi.WorktreeMergeRequest) (pluginapi.WorktreeMergeResponse, error) {
			var err error
			if in.SessionID, err = resolveWorktreeSID(in.SessionID, req.SessionID, "merge"); err != nil {
				return pluginapi.WorktreeMergeResponse{}, err
			}
			return ops.Merge(c, in)
		})
	case pluginapi.WorktreeActionRemove:
		return invokeWorktreeOp(ctx, req.Payload, func(c context.Context, in pluginapi.WorktreeRemoveRequest) (pluginapi.WorktreeRemoveResponse, error) {
			var err error
			if in.SessionID, err = resolveWorktreeSID(in.SessionID, req.SessionID, "remove"); err != nil {
				return pluginapi.WorktreeRemoveResponse{}, err
			}
			if ownedScope {
				if err := requireOwnedSessionByStore(c, deps.Store, req.Caller, in.SessionID); err != nil {
					return pluginapi.WorktreeRemoveResponse{}, err
				}
			}
			return ops.Remove(c, in)
		})
	case pluginapi.WorktreeActionClean:
		return invokeWorktreeOp(ctx, req.Payload, ops.Clean)
	default:
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("unknown workspace.worktree action %q", req.Action))
	}
}

func mapWorktreeCollabErr(ctx context.Context, err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, wt.ErrWorktreeMissing), errors.Is(err, wt.ErrBaseMissing):
		return pluginapi.NewError(pluginapi.CodeNotFound, err.Error())
	case errors.Is(err, wt.ErrSessionRunning), errors.Is(err, wt.ErrMainRepoBusy):
		return pluginapi.NewError(pluginapi.CodeBusy, err.Error())
	case errors.Is(err, wt.ErrGitTooOldForMergeTree):
		return pluginapi.NewError(pluginapi.CodeUnsupported, err.Error())
	default:
		return capimpl.MapErr(ctx, err)
	}
}
