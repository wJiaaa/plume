// tasks.go 实现协作子会话协调器的任务账本五动作（register/update/get/list/cancel_task）、
// 只读安全工具清单过滤（ListTools）以及 TaskRecord 与契约快照双向转换。
package subsessions

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/session"
	"plume/internal/plugin/runtime/capimpl"
)

// RegisterTask 向宿主 TaskLedger 登记一条协作任务（允许 ChildSessionID 为空以兼容 provider_native 任务）。
func (c *DefaultCollabSubsessionCoordinator) RegisterTask(
	ctx context.Context,
	req pluginapi.SubsessionRegisterTaskRequest,
) (pluginapi.SubsessionRegisterTaskResponse, error) {
	if c == nil || c.cfg.TaskLedger == nil {
		return pluginapi.SubsessionRegisterTaskResponse{}, pluginapi.NewError(pluginapi.CodeUnsupported, "task ledger is not configured")
	}
	t := req.Task
	if !capimpl.IsSafeID(strings.TrimSpace(t.ID)) || !capimpl.IsSafeID(strings.TrimSpace(t.ParentSessionID)) {
		return pluginapi.SubsessionRegisterTaskResponse{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "register_task requires valid task.id and task.parentSessionId")
	}
	if cid := strings.TrimSpace(t.ChildSessionID); cid != "" && !capimpl.IsSafeID(cid) {
		return pluginapi.SubsessionRegisterTaskResponse{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid childSessionId")
	}
	if t.State != "" && !pluginapi.ValidCollabTaskState(t.State) {
		return pluginapi.SubsessionRegisterTaskResponse{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid task.state")
	}
	if t.Origin != "" && !pluginapi.ValidCollabTaskOrigin(t.Origin) {
		return pluginapi.SubsessionRegisterTaskResponse{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid task.origin")
	}
	rec := snapshotToTaskRecord(t)
	if err := c.cfg.TaskLedger.Upsert(rec); err != nil {
		return pluginapi.SubsessionRegisterTaskResponse{}, capimpl.MapErr(ctx, err)
	}
	saved, _ := c.cfg.TaskLedger.Get(rec.ID)
	return pluginapi.SubsessionRegisterTaskResponse{
		Task: taskRecordToSnapshot(saved), Version: c.cfg.TaskLedger.ParentVersion(saved.ParentSessionID),
	}, nil
}

// UpdateTask 增量更新已登记协作任务的状态、活动日志、结构化产出或终态摘要（支持 MemoryOnly 高频流式增量写）。
func (c *DefaultCollabSubsessionCoordinator) UpdateTask(
	ctx context.Context,
	req pluginapi.SubsessionUpdateTaskRequest,
) (pluginapi.SubsessionUpdateTaskResponse, error) {
	if c == nil || c.cfg.TaskLedger == nil {
		return pluginapi.SubsessionUpdateTaskResponse{}, pluginapi.NewError(pluginapi.CodeUnsupported, "task ledger is not configured")
	}
	tid := strings.TrimSpace(req.TaskID)
	if !capimpl.IsSafeID(tid) {
		return pluginapi.SubsessionUpdateTaskResponse{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "update_task requires valid taskId")
	}
	if req.State != "" && !pluginapi.ValidCollabTaskState(req.State) {
		return pluginapi.SubsessionUpdateTaskResponse{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid task state")
	}
	if strings.TrimSpace(req.AppendPrompt) != "" {
		updated, appended := c.cfg.TaskLedger.AppendQueuedPrompt(tid, req.AppendPrompt)
		if !appended {
			return pluginapi.SubsessionUpdateTaskResponse{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "task is no longer queued for prompt append")
		}
		return pluginapi.SubsessionUpdateTaskResponse{
			Task: taskRecordToSnapshot(updated), Version: c.cfg.TaskLedger.ParentVersion(updated.ParentSessionID),
		}, nil
	}
	rec, ok := c.cfg.TaskLedger.Get(tid)
	if !ok {
		return pluginapi.SubsessionUpdateTaskResponse{}, pluginapi.NewError(pluginapi.CodeNotFound, "task not found")
	}
	applyTaskUpdate(&rec, req, c.now().UnixMilli())
	var err error
	if req.MemoryOnly {
		err = c.cfg.TaskLedger.UpsertMemory(rec)
	} else {
		err = c.cfg.TaskLedger.Upsert(rec)
	}
	if err != nil {
		return pluginapi.SubsessionUpdateTaskResponse{}, capimpl.MapErr(ctx, err)
	}
	saved, _ := c.cfg.TaskLedger.Get(tid)
	return pluginapi.SubsessionUpdateTaskResponse{
		Task: taskRecordToSnapshot(saved), Version: c.cfg.TaskLedger.ParentVersion(saved.ParentSessionID),
	}, nil
}

// GetTask 按 TaskID > ChildSessionID > ToolCallID > Query 优先级查询单条协作任务快照。
func (c *DefaultCollabSubsessionCoordinator) GetTask(
	_ context.Context,
	req pluginapi.SubsessionGetTaskRequest,
) (pluginapi.SubsessionGetTaskResponse, error) {
	if c == nil || c.cfg.TaskLedger == nil {
		return pluginapi.SubsessionGetTaskResponse{}, pluginapi.NewError(pluginapi.CodeUnsupported, "task ledger is not configured")
	}
	tid := strings.TrimSpace(req.TaskID)
	pid := strings.TrimSpace(req.ParentSessionID)
	cid := strings.TrimSpace(req.ChildSessionID)
	callID := strings.TrimSpace(req.ToolCallID)
	query := strings.TrimSpace(req.Query)
	if tid == "" && cid == "" && callID == "" && query == "" {
		return pluginapi.SubsessionGetTaskResponse{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "get_task requires taskId, childSessionId, toolCallId, or query")
	}
	var rec delivery.TaskRecord
	var ok bool
	// 按确定优先级（TaskID > ChildSessionID > ToolCallID > Query）依次查找，
	// 避免调用方同时传 TaskID 与 Query（如仅知 toolCallId 时）在首项未命中后提前失败。
	if tid != "" {
		if r, found := c.cfg.TaskLedger.Get(tid); found && (pid == "" || r.ParentSessionID == pid) {
			rec, ok = r, true
		}
	}
	if !ok && cid != "" {
		if r, found := c.cfg.TaskLedger.FindBySession(cid); found && (pid == "" || r.ParentSessionID == pid) {
			rec, ok = r, true
		}
	}
	if !ok && callID != "" {
		rec, ok = c.cfg.TaskLedger.FindByToolCall(pid, callID)
	}
	if !ok && query != "" {
		rec, ok = c.cfg.TaskLedger.ResolveTask(pid, query)
	}
	if !ok {
		return pluginapi.SubsessionGetTaskResponse{Found: false}, nil
	}
	snap := taskRecordToSnapshot(rec)
	return pluginapi.SubsessionGetTaskResponse{Found: true, Task: &snap}, nil
}

// ListTasks 按父会话、归属插件、来源与状态筛选协作任务列表并返回账本版本号。
func (c *DefaultCollabSubsessionCoordinator) ListTasks(
	_ context.Context,
	req pluginapi.SubsessionListTasksRequest,
) (pluginapi.SubsessionListTasksResponse, error) {
	if c == nil || c.cfg.TaskLedger == nil {
		return pluginapi.SubsessionListTasksResponse{}, pluginapi.NewError(pluginapi.CodeUnsupported, "task ledger is not configured")
	}
	if req.State != "" && !pluginapi.ValidCollabTaskState(req.State) {
		return pluginapi.SubsessionListTasksResponse{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid state filter")
	}
	if req.Origin != "" && !pluginapi.ValidCollabTaskOrigin(req.Origin) {
		return pluginapi.SubsessionListTasksResponse{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid origin filter")
	}
	pid := strings.TrimSpace(req.ParentSessionID)
	var raw []delivery.TaskRecord
	var ver uint64
	if req.IncludeAll || pid == "" {
		raw, ver = c.cfg.TaskLedger.ListAll(), c.cfg.TaskLedger.Version()
	} else {
		raw, ver = c.cfg.TaskLedger.ListForParent(pid), c.cfg.TaskLedger.ParentVersion(pid)
	}
	owner := strings.TrimSpace(req.Owner)
	out := make([]pluginapi.CollabTaskSnapshot, 0, len(raw))
	for _, r := range raw {
		if (owner != "" && r.Owner != owner) || (req.Origin != "" && string(r.Origin) != string(req.Origin)) ||
			(req.State != "" && string(r.State) != string(req.State)) || (req.ActiveOnly && !r.State.IsActive()) {
			continue
		}
		out = append(out, taskRecordToSnapshot(r))
	}
	return pluginapi.SubsessionListTasksResponse{ParentSessionID: pid, Tasks: out, Version: ver}, nil
}

// CancelTask 取消单条协作任务或批量取消父会话下活跃任务，并在 StopSession 为真时停跑关联子会话。
// 当上下文携带调用方插件身份时严格按 Owner 隔离，禁止跨插件取消其他插件任务或误停其子会话。
func (c *DefaultCollabSubsessionCoordinator) CancelTask(
	ctx context.Context,
	req pluginapi.SubsessionCancelTaskRequest,
) (pluginapi.SubsessionCancelTaskResponse, error) {
	if c == nil || c.cfg.TaskLedger == nil {
		return pluginapi.SubsessionCancelTaskResponse{}, pluginapi.NewError(pluginapi.CodeUnsupported, "task ledger is not configured")
	}
	pid := strings.TrimSpace(req.ParentSessionID)
	tid := strings.TrimSpace(req.TaskID)
	cid := strings.TrimSpace(req.ChildSessionID)
	reason := strings.TrimSpace(req.Reason)
	callerOwner := CollabCallerPluginFromContext(ctx)
	if req.CancelAll {
		if !capimpl.IsSafeID(pid) {
			return pluginapi.SubsessionCancelTaskResponse{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "cancel_task with cancelAll requires valid parentSessionId")
		}
		var cancelled []delivery.TaskRecord
		if callerOwner != "" {
			// 插件侧批量取消仅作用于本插件归属的活跃任务，防止跨插件误杀其他协作插件的任务与子会话。
			for _, rec := range c.cfg.TaskLedger.ListForParent(pid) {
				if !rec.State.IsActive() || strings.TrimSpace(rec.Owner) != callerOwner {
					continue
				}
				if updated, changed := c.cfg.TaskLedger.Cancel(rec.ID, reason); changed {
					cancelled = append(cancelled, updated)
				}
			}
		} else {
			cancelled = c.cfg.TaskLedger.CancelForParent(pid, reason)
		}
		ids := make([]string, 0, len(cancelled))
		var stopErrs map[string]string
		for _, rec := range cancelled {
			ids = append(ids, rec.ID)
			if req.StopSession && rec.ChildSessionID != "" {
				stopErrs = recordChildStopError(stopErrs, rec.ChildSessionID, c.stopChildSession(ctx, rec.ChildSessionID))
			}
		}
		return pluginapi.SubsessionCancelTaskResponse{
			OK: true, Cancelled: len(ids), CancelledIDs: ids, StopErrors: stopErrs, Version: c.cfg.TaskLedger.ParentVersion(pid),
		}, nil
	}
	if tid == "" && cid == "" {
		return pluginapi.SubsessionCancelTaskResponse{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "cancel_task requires taskId, childSessionId, or cancelAll")
	}
	existing, found := c.lookupTask(tid, cid)
	if !found {
		return pluginapi.SubsessionCancelTaskResponse{OK: true, Cancelled: 0}, nil
	}
	if callerOwner != "" && strings.TrimSpace(existing.Owner) != "" && strings.TrimSpace(existing.Owner) != callerOwner {
		return pluginapi.SubsessionCancelTaskResponse{}, pluginapi.NewError(pluginapi.CodePermissionDenied, "cannot cancel task owned by another plugin")
	}
	if strings.EqualFold(reason, "stopped_by_parent") && c.cfg.IsWaitingApproval != nil && existing.ChildSessionID != "" && c.cfg.IsWaitingApproval(ctx, existing.ChildSessionID) {
		return pluginapi.SubsessionCancelTaskResponse{}, pluginapi.NewError(
			pluginapi.CodePermissionDenied,
			"cannot stop subagent while it is waiting for human approval; ask the user to respond in the approval panel",
		)
	}
	rec, changed := c.cfg.TaskLedger.Cancel(existing.ID, reason)
	if rec.ID == "" {
		return pluginapi.SubsessionCancelTaskResponse{OK: true, Cancelled: 0}, nil
	}
	var stopErrs map[string]string
	if req.StopSession && rec.ChildSessionID != "" {
		stopErrs = recordChildStopError(stopErrs, rec.ChildSessionID, c.stopChildSession(ctx, rec.ChildSessionID))
	}
	snap := taskRecordToSnapshot(rec)
	resp := pluginapi.SubsessionCancelTaskResponse{
		OK: true, Task: &snap, StopErrors: stopErrs, Version: c.cfg.TaskLedger.ParentVersion(rec.ParentSessionID),
	}
	if changed {
		resp.Cancelled = 1
		resp.CancelledIDs = []string{rec.ID}
	}
	return resp, nil
}

// ListTools 按只读硬收紧（ReadOnly 始终优先于 Allowlist）与黑白名单过滤会话可用工具清单。
func (c *DefaultCollabSubsessionCoordinator) ListTools(
	ctx context.Context,
	req pluginapi.SubsessionListToolsRequest,
) (pluginapi.SubsessionListToolsResponse, error) {
	sid := strings.TrimSpace(req.SessionID)
	if sid != "" && !capimpl.IsSafeID(sid) {
		return pluginapi.SubsessionListToolsResponse{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid sessionId")
	}
	if c == nil || c.cfg.ListTools == nil {
		return pluginapi.SubsessionListToolsResponse{Tools: []pluginapi.SubsessionToolInfo{}}, nil
	}
	all, err := c.cfg.ListTools(ctx, sid)
	if err != nil {
		return pluginapi.SubsessionListToolsResponse{}, capimpl.MapErr(ctx, err)
	}
	allow := makeToolNameSet(req.Allowlist)
	deny := makeToolNameSet(req.Denylist)
	filtered := make([]pluginapi.SubsessionToolInfo, 0, len(all))
	for _, tool := range all {
		if !req.IncludeMCP && isMCPTool(tool) {
			continue
		}
		if req.ReadOnly && !isToolSafeReadOnly(tool) {
			continue
		}
		if len(allow) > 0 && !matchesToolSet(tool.Name, allow) {
			continue
		}
		if len(deny) > 0 && matchesToolSet(tool.Name, deny) {
			continue
		}
		filtered = append(filtered, tool)
	}
	return pluginapi.SubsessionListToolsResponse{Tools: filtered}, nil
}

func (c *DefaultCollabSubsessionCoordinator) stopChildSession(ctx context.Context, sessionID string) error {
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return nil
	}
	if c.cfg.StopSession != nil {
		return c.cfg.StopSession(ctx, sid)
	}
	if c.cfg.SessionOps != nil {
		return c.cfg.SessionOps.StopSession(ctx, sid)
	}
	return nil
}

func (c *DefaultCollabSubsessionCoordinator) lookupTask(taskID, sessionID string) (delivery.TaskRecord, bool) {
	if c == nil || c.cfg.TaskLedger == nil {
		return delivery.TaskRecord{}, false
	}
	if taskID != "" {
		if rec, ok := c.cfg.TaskLedger.Get(taskID); ok {
			return rec, true
		}
	}
	if sessionID != "" {
		return c.cfg.TaskLedger.FindBySession(sessionID)
	}
	return delivery.TaskRecord{}, false
}

func buildLaunchTaskRecord(created session.Summary, req pluginapi.SubsessionLaunchRequest) delivery.TaskRecord {
	origin := delivery.TaskOriginLocal
	switch {
	case strings.EqualFold(req.Kind, "spawn") || created.SpawnedFromMeta != nil:
		origin = delivery.TaskOriginSpawn
	case strings.Contains(strings.ToLower(req.Owner), "side-chat") || strings.EqualFold(req.Kind, "sidechat"):
		origin = delivery.TaskOriginSidechat
	}
	st := delivery.TaskQueued
	if req.StartTurn {
		st = delivery.TaskRunning
	}
	return delivery.TaskRecord{
		ID: req.TaskID, ParentSessionID: req.ParentSessionID, ChildSessionID: created.ID,
		ToolCallID: req.ToolCallID, Owner: req.Owner, Origin: origin, Agent: req.Role,
		Description: cmp.Or(req.Description, req.Title), Prompt: req.Prompt, CWD: created.CWD,
		Model: created.Model, Thinking: created.ThinkingEffort, PinModel: created.PinModel,
		State: st, Resumable: true,
	}
}

func applyTaskUpdate(rec *delivery.TaskRecord, req pluginapi.SubsessionUpdateTaskRequest, nowMs int64) {
	if pid := strings.TrimSpace(req.ParentSessionID); pid != "" {
		rec.ParentSessionID = pid
	}
	if cid := strings.TrimSpace(req.ChildSessionID); cid != "" {
		rec.ChildSessionID = cid
	}
	if req.State != "" {
		prevState := rec.State
		nextState := delivery.TaskState(req.State)
		rec.State = nextState
		if prevState.IsTerminal() && nextState.IsActive() {
			// 从终态（如重启中断 stopped/interrupted 或 failed）续跑回活跃态时，清空上一轮终态残留字段。
			rec.StopReason = ""
			rec.Error = ""
			rec.FinishedAt = 0
			rec.ResultText = ""
			rec.Yielded = nil
			rec.YieldWarnings = nil
			rec.CurrentActivity = ""
		}
		if rec.State == delivery.TaskRunning && rec.StartedAt == 0 {
			rec.StartedAt = nowMs
		}
		if rec.State.IsTerminal() {
			if !prevState.IsTerminal() || rec.FinishedAt == 0 {
				rec.FinishedAt = nowMs
			}
			if rec.State == delivery.TaskDone && strings.TrimSpace(req.StopReason) == "" {
				rec.StopReason = delivery.TaskStopDone
			}
		}
	}
	if r := strings.TrimSpace(req.StopReason); r != "" {
		rec.StopReason = r
	}
	if req.Error != nil {
		rec.Error = *req.Error
	}
	if req.ResultText != nil {
		rec.ResultText = *req.ResultText
	}
	if len(req.Yielded) > 0 {
		rec.Yielded = slices.Clone(req.Yielded)
	}
	if req.YieldWarnings != nil {
		rec.YieldWarnings = slices.Clone(req.YieldWarnings)
	}
	if req.Resumable != nil {
		rec.Resumable = *req.Resumable
	}
	if req.Reported != nil {
		v := *req.Reported
		rec.Reported = &v
	}
	if req.ResumedCount != nil {
		rec.ResumedCount = *req.ResumedCount
	}
	if req.CurrentActivity != nil {
		rec.CurrentActivity = *req.CurrentActivity
	}
	if req.ToolCallCount != nil {
		rec.ToolCallCount = *req.ToolCallCount
	}
	if req.ActivityLog != nil {
		rec.ActivityLog = slices.Clone(req.ActivityLog)
	}
	if len(req.AppendActivity) > 0 {
		rec.ActivityLog = append(rec.ActivityLog, req.AppendActivity...)
	}
}

func taskRecordToSnapshot(r delivery.TaskRecord) pluginapi.CollabTaskSnapshot {
	cp := r.Clone()
	return pluginapi.CollabTaskSnapshot{
		ID: cp.ID, ParentSessionID: cp.ParentSessionID, ChildSessionID: cp.ChildSessionID,
		ToolCallID: cp.ToolCallID, Owner: cp.Owner, Origin: pluginapi.CollabTaskOrigin(cp.Origin),
		Agent: cp.Agent, Description: cp.Description, Prompt: cp.Prompt, CWD: cp.CWD,
		Model: cp.Model, Thinking: cp.Thinking, PinModel: cp.PinModel, State: pluginapi.CollabTaskState(cp.State),
		StopReason: cp.StopReason, Error: cp.Error, ResultText: cp.ResultText, Yielded: cp.Yielded,
		YieldWarnings: cp.YieldWarnings, Resumable: cp.Resumable, Reported: cp.Reported,
		ResumedCount: cp.ResumedCount, Provider: cp.Provider, NativeID: cp.NativeID,
		NativeTurnID: cp.NativeTurnID, CurrentActivity: cp.CurrentActivity, ToolCallCount: cp.ToolCallCount,
		ActivityLog: cp.ActivityLog, CreatedAt: cp.CreatedAt, StartedAt: cp.StartedAt,
		UpdatedAt: cp.UpdatedAt, FinishedAt: cp.FinishedAt,
	}
}

func snapshotToTaskRecord(s pluginapi.CollabTaskSnapshot) delivery.TaskRecord {
	var rep *bool
	if s.Reported != nil {
		v := *s.Reported
		rep = &v
	}
	return delivery.TaskRecord{
		ID: s.ID, ParentSessionID: s.ParentSessionID, ChildSessionID: s.ChildSessionID,
		ToolCallID: s.ToolCallID, Owner: s.Owner, Origin: delivery.TaskOrigin(s.Origin),
		Agent: s.Agent, Description: s.Description, Prompt: s.Prompt, CWD: s.CWD,
		Model: s.Model, Thinking: s.Thinking, PinModel: s.PinModel, State: delivery.TaskState(s.State),
		StopReason: s.StopReason, Error: s.Error, ResultText: s.ResultText,
		Yielded: slices.Clone(s.Yielded), YieldWarnings: slices.Clone(s.YieldWarnings),
		Resumable: s.Resumable, Reported: rep, ResumedCount: s.ResumedCount, Provider: s.Provider,
		NativeID: s.NativeID, NativeTurnID: s.NativeTurnID, CurrentActivity: s.CurrentActivity,
		ToolCallCount: s.ToolCallCount, ActivityLog: slices.Clone(s.ActivityLog),
		CreatedAt: s.CreatedAt, StartedAt: s.StartedAt, UpdatedAt: s.UpdatedAt, FinishedAt: s.FinishedAt,
	}
}

func recordChildStopError(errs map[string]string, sessionID string, err error) map[string]string {
	if err == nil {
		return errs
	}
	if errs == nil {
		errs = map[string]string{}
	}
	errs[sessionID] = err.Error()
	return errs
}
