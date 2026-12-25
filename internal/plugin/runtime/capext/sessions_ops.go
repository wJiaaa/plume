// sessions_ops.go 实现后台任务跟踪（bgjobs.track）、唤醒调度（wakeups.schedule）、父队列透传、
// 会话权威状态推导与列表页装配，以及协作队列/任务 DTO 辅助转换。
package capext

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/session"
	"plume/internal/plugin/host/capgate"
	"plume/internal/plugin/runtime/capext/subsessions"
	"plume/internal/plugin/runtime/capimpl"
)

const (
	wakeupMaxPromptRunes  = 4000
	wakeupMaxReasonRunes  = 200
	wakeupMaxDelaySeconds = 86400
)

func (h *sessionHandler) decodeSessionAndRef(req capgate.Request, refName string) (SessionOps, string, string, error) {
	ops, err := h.requireOps()
	if err != nil {
		return nil, "", "", err
	}
	var in sessRefPayload
	if err := capimpl.DecodePayload(req.Payload, &in); err != nil {
		return nil, "", "", err
	}
	sid, err := resolveSessionID(in.SessionID, req.SessionID)
	if err != nil {
		return nil, "", "", err
	}
	rawRef := in.JobID
	if refName == "wakeupId" {
		rawRef = in.WakeupID
	}
	ref := strings.TrimSpace(rawRef)
	if !capimpl.IsSafeID(ref) {
		return nil, "", "", pluginapi.NewError(pluginapi.CodeInvalidArgument, refName+" is required")
	}
	return ops, sid, ref, nil
}

func (h *sessionHandler) readJobOutput(ctx context.Context, req capgate.Request) (json.RawMessage, error) {
	ops, sid, jobID, err := h.decodeSessionAndRef(req, "jobId")
	if err != nil {
		return nil, err
	}
	out, err := ops.JobOutput(ctx, sid, jobID)
	if err != nil {
		return nil, capimpl.MapErr(ctx, err)
	}
	return capimpl.MarshalJSON(map[string]any{"sessionId": sid, "jobId": jobID, "output": out})
}

func (h *sessionHandler) writeStopJob(ctx context.Context, req capgate.Request) (json.RawMessage, error) {
	ops, sid, jobID, err := h.decodeSessionAndRef(req, "jobId")
	if err != nil {
		return nil, err
	}
	if err := ops.StopJob(ctx, sid, jobID); err != nil {
		return nil, capimpl.MapErr(ctx, err)
	}
	return capimpl.MarshalJSON(map[string]any{"ok": true, "sessionId": sid, "jobId": jobID})
}

func (h *sessionHandler) writeCancelWakeup(ctx context.Context, req capgate.Request) (json.RawMessage, error) {
	ops, sid, wakeupID, err := h.decodeSessionAndRef(req, "wakeupId")
	if err != nil {
		return nil, err
	}
	if err := ops.CancelWakeup(ctx, sid, wakeupID); err != nil {
		return nil, capimpl.MapErr(ctx, err)
	}
	return capimpl.MarshalJSON(map[string]any{"ok": true, "sessionId": sid, "wakeupId": wakeupID})
}

func (h *sessionHandler) writeScheduleWakeup(ctx context.Context, req capgate.Request) (json.RawMessage, error) {
	ops, err := h.requireOps()
	if err != nil {
		return nil, err
	}
	var in struct {
		SessionID    *string `json:"sessionId,omitempty"`
		Prompt       string  `json:"prompt"`
		Text         string  `json:"text,omitempty"`
		Reason       string  `json:"reason,omitempty"`
		DelaySeconds int     `json:"delaySeconds,omitempty"`
		DelaySec     int     `json:"delay_seconds,omitempty"`
		DelayMs      int64   `json:"delayMs,omitempty"`
		Cron         string  `json:"cron,omitempty"`
		CronExpr     string  `json:"cronExpr,omitempty"`
		Recurring    bool    `json:"recurring,omitempty"`
	}
	if err := capimpl.DecodePayload(req.Payload, &in); err != nil {
		return nil, err
	}
	sid, err := resolveSessionID(in.SessionID, req.SessionID)
	if err != nil {
		return nil, err
	}
	prompt, err := validateText(pickFirst(in.Prompt, in.Text), "wakeups.schedule")
	if err != nil {
		return nil, err
	}
	if utf8.RuneCountInString(prompt) > wakeupMaxPromptRunes {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "wakeup prompt exceeds 4000 runes")
	}
	reason := strings.TrimSpace(in.Reason)
	if !utf8.ValidString(reason) || strings.ContainsRune(reason, 0) || utf8.RuneCountInString(reason) > wakeupMaxReasonRunes {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid wakeup reason")
	}
	if in.DelaySeconds < 0 || in.DelaySec < 0 || in.DelayMs < 0 {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "wakeup delay must be non-negative")
	}
	delaySec := in.DelaySeconds
	if delaySec == 0 {
		delaySec = in.DelaySec
	}
	if delaySec == 0 && in.DelayMs > 0 {
		delaySec = int((in.DelayMs + 999) / 1000)
	}
	cronExpr := pickFirst(in.Cron, in.CronExpr)
	if cronExpr != "" && delaySec > 0 {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "wakeups.schedule cannot specify both cron and delaySeconds")
	}
	if cronExpr == "" && delaySec == 0 {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "wakeups.schedule requires delaySeconds or cron")
	}
	if delaySec > wakeupMaxDelaySeconds {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "delaySeconds exceeds 86400s (24h) limit")
	}
	if cronExpr != "" && (strings.ContainsRune(cronExpr, 0) || len(strings.Fields(cronExpr)) != 5) {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "cron must be a valid 5-field expression")
	}

	info, err := ops.ScheduleWakeup(ctx, WakeupScheduleRequest{
		SessionID: sid, CallID: req.CallID, Prompt: prompt, Reason: reason,
		DelaySeconds: delaySec, CronExpr: cronExpr, Recurring: in.Recurring,
	})
	if err != nil {
		return nil, capimpl.MapErr(ctx, err)
	}
	if strings.TrimSpace(info.SessionID) == "" {
		info.SessionID = sid
	}
	return capimpl.MarshalJSON(map[string]any{"ok": true, "sessionId": sid, "wakeupId": info.ID, "wakeup": info})
}

func (h *sessionHandler) handleBgJobsTrack(ctx context.Context, req capgate.Request) (json.RawMessage, error) {
	if err := capgate.ContextError(ctx); err != nil {
		return nil, err
	}
	if _, err := h.requireOps(); err != nil {
		return nil, err
	}
	switch strings.ToLower(strings.TrimSpace(req.Action)) {
	case "", "list":
		return h.readSessionOp(ctx, req, "jobs", func(ops SessionOps, sid string) (any, error) { return ops.ListJobs(ctx, sid) })
	case "output", "joboutput", "job_output":
		return h.readJobOutput(ctx, req)
	case "stop", "stopjob", "stop_job":
		return h.writeStopJob(ctx, req)
	default:
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("unknown bgjobs.track action %q", req.Action))
	}
}

func (h *sessionHandler) readActiveSession(ctx context.Context) (json.RawMessage, error) {
	ops, err := h.requireOps()
	if err != nil {
		return nil, err
	}
	active, err := ops.ActiveSession(ctx)
	if err != nil {
		return nil, capimpl.MapErr(ctx, err)
	}
	return capimpl.MarshalJSON(active)
}

func (h *sessionHandler) handleWakeupsSchedule(ctx context.Context, req capgate.Request) (json.RawMessage, error) {
	if err := capgate.ContextError(ctx); err != nil {
		return nil, err
	}
	if _, err := h.requireOps(); err != nil {
		return nil, err
	}
	switch strings.ToLower(strings.TrimSpace(req.Action)) {
	case "", "list":
		return h.readSessionOp(ctx, req, "wakeups", func(ops SessionOps, sid string) (any, error) { return ops.ListWakeups(ctx, sid) })
	case "schedule", "create":
		return h.writeScheduleWakeup(ctx, req)
	case "cancel", "cancelwakeup", "cancel_wakeup":
		return h.writeCancelWakeup(ctx, req)
	default:
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("unknown wakeups.schedule action %q", req.Action))
	}
}

func (h *sessionHandler) handleDeliverySend(ctx context.Context, req capgate.Request) (json.RawMessage, error) {
	if err := capgate.ContextError(ctx); err != nil {
		return nil, err
	}
	if _, err := h.requireOps(); err != nil {
		return nil, err
	}
	switch strings.ToLower(strings.TrimSpace(req.Action)) {
	case "", "send":
		return h.writeSend(ctx, req, false)
	case "report":
		return h.subReport(ctx, req)
	default:
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("unknown delivery.send action %q", req.Action))
	}
}

func (h *sessionHandler) resolveParentQueueOps() ParentQueueOps {
	if h.deps.ParentQueueOps != nil {
		return h.deps.ParentQueueOps
	}
	if h.deps.Store == nil {
		return nil
	}
	return NewDefaultParentQueueOps(ParentQueueConfig{
		Store:      h.deps.Store,
		TaskLedger: h.deps.TaskLedger,
		SessionOps: h.deps.SessionOps,
	})
}

func (h *sessionHandler) handleParentEnqueue(ctx context.Context, req capgate.Request) (json.RawMessage, error) {
	if err := capgate.ContextError(ctx); err != nil {
		return nil, err
	}
	action := strings.ToLower(strings.TrimSpace(req.Action))
	if pq := h.resolveParentQueueOps(); pq != nil {
		switch action {
		case "", pluginapi.ParentEnqueueActionEnqueue:
			return invokeWorktreeOp(ctx, req.Payload, func(c context.Context, in pluginapi.ParentEnqueueRequest) (pluginapi.ParentEnqueueResponse, error) {
				if strings.TrimSpace(in.ParentSessionID) == "" && strings.TrimSpace(in.SessionID) == "" {
					in.ParentSessionID = strings.TrimSpace(req.SessionID)
				}
				return pq.Enqueue(c, req.Caller.PluginID, in)
			})
		case pluginapi.ParentEnqueueActionSend:
			return invokeWorktreeOp(ctx, req.Payload, func(c context.Context, in pluginapi.ParentEnqueueRequest) (pluginapi.ParentEnqueueResponse, error) {
				if strings.TrimSpace(in.ParentSessionID) == "" && strings.TrimSpace(in.SessionID) == "" {
					in.ParentSessionID = strings.TrimSpace(req.SessionID)
				}
				return pq.Send(c, req.Caller.PluginID, in)
			})
		case pluginapi.ParentEnqueueActionSteer:
			return invokeWorktreeOp(ctx, req.Payload, func(c context.Context, in pluginapi.ParentEnqueueRequest) (pluginapi.ParentEnqueueResponse, error) {
				if strings.TrimSpace(in.ParentSessionID) == "" && strings.TrimSpace(in.SessionID) == "" {
					in.ParentSessionID = strings.TrimSpace(req.SessionID)
				}
				return pq.Steer(c, req.Caller.PluginID, in)
			})
		case pluginapi.ParentEnqueueActionClear:
			return invokeWorktreeOp(ctx, req.Payload, func(c context.Context, in pluginapi.ParentEnqueueClearRequest) (pluginapi.ParentEnqueueClearResponse, error) {
				if strings.TrimSpace(in.ParentSessionID) == "" && strings.TrimSpace(in.SessionID) == "" {
					in.ParentSessionID = strings.TrimSpace(req.SessionID)
				}
				return pq.Clear(c, in)
			})
		case pluginapi.ParentEnqueueActionList:
			return invokeWorktreeOp(ctx, req.Payload, func(c context.Context, in pluginapi.ParentEnqueueListRequest) (pluginapi.ParentEnqueueListResponse, error) {
				if strings.TrimSpace(in.ParentSessionID) == "" && strings.TrimSpace(in.SessionID) == "" {
					in.ParentSessionID = strings.TrimSpace(req.SessionID)
				}
				return pq.List(c, in)
			})
		default:
			return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("unknown parent.enqueue action %q", req.Action))
		}
	}
	if action == pluginapi.ParentEnqueueActionClear || action == pluginapi.ParentEnqueueActionList {
		return nil, pluginapi.NewError(pluginapi.CodeUnsupported, "parent queue store is not configured")
	}
	ops, err := h.requireOps()
	if err != nil {
		return nil, err
	}
	var in struct {
		SessionID       *string `json:"sessionId,omitempty"`
		ParentSessionID *string `json:"parentSessionId,omitempty"`
		Text            string  `json:"text"`
	}
	if err := capimpl.DecodePayload(req.Payload, &in); err != nil {
		return nil, err
	}
	target := in.SessionID
	if target == nil {
		target = in.ParentSessionID
	}
	sid, err := resolveSessionID(target, req.SessionID)
	if err != nil {
		return nil, err
	}
	text, err := validateText(in.Text, "parent.enqueue")
	if err != nil {
		return nil, err
	}
	var turnID string
	switch action {
	case "", "enqueue", "steer":
		err = ops.SteerSession(ctx, sid, text)
	case "send":
		turnID, err = ops.SendSession(ctx, sid, text)
	default:
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("unknown parent.enqueue action %q", req.Action))
	}
	if err != nil {
		return nil, capimpl.MapErr(ctx, err)
	}
	res := map[string]any{"ok": true, "sessionId": sid}
	if turnID != "" {
		res["turnId"] = turnID
	}
	return capimpl.MarshalJSON(res)
}

func validateParentEnqueueRequest(req pluginapi.ParentEnqueueRequest, action string) (string, string, error) {
	parentID := pickFirst(req.ParentSessionID, req.SessionID)
	if !capimpl.IsSafeID(parentID) {
		return "", "", pluginapi.NewError(pluginapi.CodeInvalidArgument, "parent.enqueue "+action+" requires valid parentSessionId")
	}
	text, err := validateText(req.Text, "parent.enqueue")
	if err != nil {
		return "", "", err
	}
	if req.DeliverMode != "" && !pluginapi.ValidParentDeliverMode(req.DeliverMode) {
		return "", "", pluginapi.NewError(pluginapi.CodeInvalidArgument, "parent.enqueue "+action+" has invalid deliverMode")
	}
	return parentID, text, nil
}

func buildParentQueueItem(parentID, fromPlugin, text string, req pluginapi.ParentEnqueueRequest, createdAtMs int64) session.QueueItem {
	item := session.QueueItem{
		ID: newCollabQueueID(), Text: text, Preview: strings.TrimSpace(req.Title),
		DisplayText: cmp.Or(strings.TrimSpace(req.DisplayText), text),
		Origin:      cmp.Or(strings.TrimSpace(req.Origin), "child"),
		ChildID:     strings.TrimSpace(req.ChildID), FromPlugin: strings.TrimSpace(fromPlugin),
		Steered: req.Steer, CreatedAt: createdAtMs,
	}
	if tid := strings.TrimSpace(req.TaskID); tid != "" || item.ChildID != "" || item.FromPlugin != "" {
		kind := ""
		if strings.EqualFold(item.Origin, "subagent") || item.FromPlugin == "plume.subagents" {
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

func queueItemToAPI(it session.QueueItem) pluginapi.ParentEnqueueItem {
	return pluginapi.ParentEnqueueItem{
		QueueItemID: it.ID, Text: it.Text, Title: it.Preview, DisplayText: it.DisplayText,
		Origin: it.Origin, ChildID: it.ChildID, TaskID: queueItemTaskID(it),
		FromPlugin: it.FromPlugin, Steered: it.Steered, CreatedAt: it.CreatedAt,
	}
}

func matchQueueClearFilter(it session.QueueItem, req pluginapi.ParentEnqueueClearRequest) bool {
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
	_, _ = rand.Read(b[:]) // crypto/rand 失败仅在 OS 熵源异常时发生，全零回退仍由 Store 保证行唯一
	return "pq-" + hex.EncodeToString(b[:])
}

func (h *sessionHandler) enforceOwnedRead(ctx context.Context, req capgate.Request, action string) error {
	if capgate.CapabilityScope(req.Caller, pluginapi.CapSessionsRead) != "owned" {
		return nil
	}
	switch action {
	case "models", "projects":
		return nil
	case "get", "messages", "approval":
		sid, err := resolvePayloadSessionID(req.Payload, req.SessionID)
		if err != nil {
			return err
		}
		return requireOwnedSessionByStore(ctx, h.deps.Store, req.Caller, sid)
	default:
		return pluginapi.NewError(pluginapi.CodePermissionDenied, fmt.Sprintf("sessions.read action %q denied under owned scope", action))
	}
}

func (h *sessionHandler) enforceOwnedWrite(ctx context.Context, req capgate.Request, action string) error {
	if capgate.CapabilityScope(req.Caller, pluginapi.CapSessionsWrite) != "owned-lifecycle" {
		return nil
	}
	if action != "stop" && action != "archive" && action != "setpeerinbound" && action != "set_peer_inbound" {
		return pluginapi.NewError(pluginapi.CodePermissionDenied, fmt.Sprintf("sessions.write action %q denied under owned-lifecycle scope", action))
	}
	sid, err := resolvePayloadSessionID(req.Payload, req.SessionID)
	if err != nil {
		return err
	}
	return requireOwnedSessionByStore(ctx, h.deps.Store, req.Caller, sid)
}

func (h *sessionHandler) writeSetPeerInbound(ctx context.Context, req capgate.Request) (json.RawMessage, error) {
	store, err := h.requireStore()
	if err != nil {
		return nil, err
	}
	var in struct {
		SessionID   *string `json:"sessionId,omitempty"`
		PeerInbound string  `json:"peerInbound"`
	}
	if err := capimpl.DecodePayload(req.Payload, &in); err != nil {
		return nil, err
	}
	sid, err := resolveSessionID(in.SessionID, req.SessionID)
	if err != nil {
		return nil, err
	}
	policy, err := subsessions.NormalizePluginPeerInbound(in.PeerInbound)
	if err != nil {
		return nil, err
	}
	updated, err := store.SetPeerInbound(ctx, sid, policy)
	if err != nil {
		return nil, capimpl.MapErr(ctx, err)
	}
	if h.deps.LetterLedger != nil {
		effPolicy := delivery.NormalizeInboundPolicy(updated.PeerInbound)
		toMode := ""
		if h.deps.PeerOps != nil {
			live := h.deps.PeerOps.LiveStatuses(ctx, []string{sid})[sid]
			toMode = strings.TrimSpace(live.Permission)
		}
		promoted := h.deps.LetterLedger.RejudgeAwaiting(sid, effPolicy, toMode)
		if h.deps.CollabHub != nil {
			for _, lt := range promoted {
				h.deps.CollabHub.EnqueueLetter(lt)
			}
		}
	}
	cp := updated
	h.committed(SessionWrite{Updated: &cp})
	return capimpl.MarshalJSON(map[string]any{"ok": true, "session": updated})
}

func captureTreeDeleteSnapshots(ctx context.Context, store *session.Store, rootSum session.Summary) map[string]DeletedSessionSnapshot {
	snapByID := map[string]DeletedSessionSnapshot{
		rootSum.ID: {
			SessionID: rootSum.ID,
			Owner:     strings.TrimSpace(rootSum.Owner),
			CWD:       strings.TrimSpace(rootSum.CWD),
		},
	}
	if store == nil {
		return snapByID
	}
	if children, err := store.ListChildren(ctx, rootSum.ID); err == nil {
		for _, ch := range children {
			snapByID[ch.ID] = DeletedSessionSnapshot{
				SessionID: ch.ID,
				Owner:     strings.TrimSpace(ch.Owner),
				CWD:       strings.TrimSpace(ch.CWD),
			}
		}
	}
	return snapByID
}

func alignDeletedSnapshots(deletedIDs []string, snapByID map[string]DeletedSessionSnapshot) []DeletedSessionSnapshot {
	snaps := make([]DeletedSessionSnapshot, 0, len(deletedIDs))
	for _, id := range deletedIDs {
		if snap, ok := snapByID[id]; ok {
			snaps = append(snaps, snap)
		} else {
			snaps = append(snaps, DeletedSessionSnapshot{SessionID: id})
		}
	}
	return snaps
}

type sessionListEntry struct {
	session.Summary
	Status          string `json:"status,omitempty"`
	Running         bool   `json:"running,omitempty"`
	WaitingApproval bool   `json:"waitingApproval,omitempty"`
	StopReason      string `json:"stopReason,omitempty"`
}

// deriveSessionStatus 按单一权威优先级（archived > waiting > running > 持久化停机原因 > 消息有无）推导会话状态。
func deriveSessionStatus(sum session.Summary, live PeerLiveInfo, stopReason session.TurnStopReason) (string, bool, session.TurnStopReason) {
	resolvedStop := session.TurnStopReason(strings.TrimSpace(string(stopReason)))
	if sum.Archived {
		return "archived", false, resolvedStop
	}
	if live.WaitingApproval {
		return "waiting", true, resolvedStop
	}
	if live.Running {
		return "running", false, resolvedStop
	}
	switch resolvedStop {
	case session.StopReasonAborted:
		return "stopped", false, resolvedStop
	case session.StopReasonError, session.StopReasonMaxTurns, session.StopReasonStalled, session.StopReasonInterrupted:
		return "failed", false, resolvedStop
	case session.StopReasonDone:
		return "done", false, resolvedStop
	}
	if sum.MessageCount > 0 {
		return "done", false, resolvedStop
	}
	return "started", false, resolvedStop
}

func (h *sessionHandler) buildSessionListPage(
	ctx context.Context,
	store *session.Store,
	filtered []session.Summary,
	offset, limit int,
) ([]json.RawMessage, error) {
	total := len(filtered)
	if offset >= total || limit <= 0 {
		return []json.RawMessage{}, nil
	}
	end := min(total, offset+limit)
	window := filtered[offset:end]
	ids := make([]string, 0, len(window))
	for _, s := range window {
		ids = append(ids, s.ID)
	}
	// 停机原因查询失败不阻断会话列表返回，退化为按运行态与消息计数推导。
	stopReasons, _ := store.TurnStopReasons(ctx, ids)
	var liveMap map[string]PeerLiveInfo
	if h.deps.PeerOps != nil {
		liveMap = h.deps.PeerOps.LiveStatuses(ctx, ids)
	}
	page := make([]json.RawMessage, 0, len(window))
	usedBytes := sessMessagesHeaderReserve
	for _, sum := range window {
		live := liveMap[sum.ID]
		status, waiting, stopReason := deriveSessionStatus(sum, live, stopReasons[sum.ID])
		entry := sessionListEntry{
			Summary:         sum,
			Status:          status,
			Running:         live.Running,
			WaitingApproval: waiting,
			StopReason:      string(stopReason),
		}
		item, mErr := json.Marshal(entry)
		if mErr != nil {
			return nil, pluginapi.NewError(pluginapi.CodeHandlerError, "failed to encode session summary")
		}
		if len(page) > 0 && usedBytes+len(item)+1 > sessMessagesPageByteBudget {
			break
		}
		page = append(page, json.RawMessage(item))
		usedBytes += len(item) + 1
	}
	return page, nil
}
