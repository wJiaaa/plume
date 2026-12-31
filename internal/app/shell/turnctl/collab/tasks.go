// tasks.go 实现 L3 协作任务账本全套读写（含插件归属权强制校验）、取消、基于 L1 rolepolicy 的只读工具清单过滤，
// 以及各父会话当前选中子智能体任务 ID 的无锁跟踪。
package collab

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"plume/internal/app/state/workflow/collabdata"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/agent/delivery/rolepolicy"
)

// UpdateTaskRequest 描述协作任务的增量更新参数（支持高频流式 MemoryOnly 与排队 Prompt 追加）。
type UpdateTaskRequest struct {
	TaskID          string
	ParentSessionID string
	ChildSessionID  string
	State           delivery.TaskState
	StopReason      string
	Error           *string
	ResultText      *string
	Yielded         json.RawMessage
	YieldWarnings   []string
	Resumable       *bool
	Reported        *bool
	ResumedCount    *int
	CurrentActivity *string
	ToolCallCount   *int
	ActivityLog     []string
	AppendActivity  []string
	AppendPrompt    string
	MemoryOnly      bool
}

// GetTaskRequest 描述按确定优先级（TaskID > ChildSessionID > ToolCallID > Query）查询任务的请求。
type GetTaskRequest struct {
	TaskID          string
	ParentSessionID string
	ChildSessionID  string
	ToolCallID      string
	Query           string
}

// ListTasksRequest 描述协作任务筛选查询条件。
type ListTasksRequest struct {
	ParentSessionID string
	Owner           string
	Origin          delivery.TaskOrigin
	State           delivery.TaskState
	ActiveOnly      bool
	IncludeAll      bool
}

// CancelTaskRequest 描述单条或按父会话批量取消任务的请求。
type CancelTaskRequest struct {
	TaskID          string
	ParentSessionID string
	ChildSessionID  string
	Reason          string
	StopSession     bool
	CancelAll       bool
}

// CancelTaskResult 汇总取消任务的数量、ID、末条快照与子会话停跑错误映射。
type CancelTaskResult struct {
	Cancelled    int
	CancelledIDs []string
	Task         *delivery.TaskRecord
	StopErrors   map[string]string
	Version      uint64
}

// ListToolsRequest 描述按只读硬收紧与黑白名单查询会话工具清单的条件。
type ListToolsRequest struct {
	SessionID  string
	ReadOnly   bool
	IncludeMCP bool
	Allowlist  []string
	Denylist   []string
}

// ToolInfo 描述经过 L1 rolepolicy 工具安全分类后的工具元数据条目。
type ToolInfo struct {
	Name     string
	Source   string
	PluginID string
	Category string
	ReadOnly bool
	Mutating bool
}

// SelectedTaskID 返回指定父会话当前选中的子智能体任务 ID。
func (s *Service) SelectedTaskID(parentID string) string {
	if pid := strings.TrimSpace(parentID); s != nil && pid != "" {
		raw, _ := s.selectedTasks.Load(pid)
		tid, _ := raw.(string)
		return tid
	}
	return ""
}

// SetSelectedTaskID 更新指定父会话当前选中的子智能体任务 ID，返回选中值是否发生变化。
func (s *Service) SetSelectedTaskID(parentID, taskID string) bool {
	if pid := strings.TrimSpace(parentID); s != nil && pid != "" {
		tid := strings.TrimSpace(taskID)
		prev, _ := s.selectedTasks.Swap(pid, tid)
		return prev != tid
	}
	return false
}

// SetSelectedSubagentTaskID 同步更新子智能体标签绑定器与协作服务的选中任务 ID，变化时经 PostUI 通知重绘。
func (s *Service) SetSelectedSubagentTaskID(parentID, taskID string) {
	if s == nil {
		return
	}
	pid, tid := strings.TrimSpace(parentID), strings.TrimSpace(taskID)
	if pid == "" {
		return
	}
	if s.subagentTabs != nil {
		s.subagentTabs.SetSelectedTask(pid, tid)
	}
	if s.SetSelectedTaskID(pid, tid) {
		bump := func() {
			if s.app != nil {
				if sig := s.app.SessionSignal(pid); sig != nil {
					sig.BumpMeta()
				}
				s.app.PanelSignals().BumpFrame()
			}
		}
		if s.rt != nil {
			s.rt.PostUI(bump)
		} else {
			bump()
		}
	}
}

// RegisterTask 向宿主 TaskLedger 登记协作任务并强制校验调用方归属权（禁止冒充他人 Owner 或覆盖他人任务）。
func (s *Service) RegisterTask(_ context.Context, callerOwner string, rec delivery.TaskRecord) (delivery.TaskRecord, uint64, error) {
	ledger := s.taskLedger()
	if ledger == nil {
		return delivery.TaskRecord{}, 0, fmt.Errorf("%w: task ledger is not configured", ErrUnsupported)
	}
	if !isSafeCollabID(strings.TrimSpace(rec.ID)) || !isSafeCollabID(strings.TrimSpace(rec.ParentSessionID)) {
		return delivery.TaskRecord{}, 0, fmt.Errorf("%w: register_task requires valid task.id and task.parentSessionId", ErrInvalidArgument)
	}
	if cid := strings.TrimSpace(rec.ChildSessionID); cid != "" && !isSafeCollabID(cid) {
		return delivery.TaskRecord{}, 0, fmt.Errorf("%w: invalid childSessionId", ErrInvalidArgument)
	}
	if rec.State != "" && !collabdata.ValidTaskState(rec.State) {
		return delivery.TaskRecord{}, 0, fmt.Errorf("%w: invalid task.state", ErrInvalidArgument)
	}
	if rec.Origin != "" && !collabdata.ValidTaskOrigin(rec.Origin) {
		return delivery.TaskRecord{}, 0, fmt.Errorf("%w: invalid task.origin", ErrInvalidArgument)
	}
	caller := strings.TrimSpace(callerOwner)
	if caller != "" {
		if reqOwner := strings.TrimSpace(rec.Owner); reqOwner != "" && !strings.EqualFold(reqOwner, caller) {
			return delivery.TaskRecord{}, 0, fmt.Errorf("%w: cannot register task under foreign owner %q", ErrPermissionDenied, reqOwner)
		}
		rec.Owner = caller
		if existing, exists := ledger.Get(strings.TrimSpace(rec.ID)); exists && !existing.OwnedBy(caller) {
			return delivery.TaskRecord{}, 0, fmt.Errorf("%w: cannot overwrite task owned by another plugin", ErrPermissionDenied)
		}
	}
	if err := ledger.Upsert(rec); err != nil {
		return delivery.TaskRecord{}, 0, err
	}
	saved, _ := ledger.Get(strings.TrimSpace(rec.ID))
	return saved, ledger.ParentVersion(saved.ParentSessionID), nil
}

// UpdateTask 增量更新协作任务状态、活动日志或产物，并强制校验调用方归属权（禁止跨插件篡改他人任务）。
func (s *Service) UpdateTask(_ context.Context, callerOwner string, req UpdateTaskRequest) (delivery.TaskRecord, uint64, error) {
	ledger := s.taskLedger()
	if ledger == nil {
		return delivery.TaskRecord{}, 0, fmt.Errorf("%w: task ledger is not configured", ErrUnsupported)
	}
	tid := strings.TrimSpace(req.TaskID)
	if !isSafeCollabID(tid) {
		return delivery.TaskRecord{}, 0, fmt.Errorf("%w: update_task requires valid taskId", ErrInvalidArgument)
	}
	if req.State != "" && !collabdata.ValidTaskState(req.State) {
		return delivery.TaskRecord{}, 0, fmt.Errorf("%w: invalid task state", ErrInvalidArgument)
	}
	rec, ok := ledger.Get(tid)
	if !ok {
		return delivery.TaskRecord{}, 0, fmt.Errorf("%w: task not found", ErrNotFound)
	}
	if caller := strings.TrimSpace(callerOwner); caller != "" && !rec.OwnedBy(caller) {
		return delivery.TaskRecord{}, 0, fmt.Errorf("%w: cannot update task owned by another plugin", ErrPermissionDenied)
	}
	if strings.TrimSpace(req.AppendPrompt) != "" {
		updated, appended := ledger.AppendQueuedPrompt(tid, req.AppendPrompt)
		if !appended {
			return delivery.TaskRecord{}, 0, fmt.Errorf("%w: task is no longer queued for prompt append", ErrInvalidArgument)
		}
		return updated, ledger.ParentVersion(updated.ParentSessionID), nil
	}
	// 终态任务在满并发时以排队态续跑：先经 BeginResume 清空旧终态产物并脱出终态，再落盘为 TaskQueued。
	if req.State == delivery.TaskQueued && rec.State.IsTerminal() {
		if resumed, began := ledger.BeginResume(tid, ""); began {
			rec = resumed
		}
	}
	applyTaskUpdate(&rec, req, s.now().UnixMilli())
	var err error
	if req.MemoryOnly {
		err = ledger.UpsertMemory(rec)
	} else {
		err = ledger.Upsert(rec)
	}
	if err != nil {
		return delivery.TaskRecord{}, 0, err
	}
	saved, _ := ledger.Get(tid)
	return saved, ledger.ParentVersion(saved.ParentSessionID), nil
}

// GetTask 按 TaskID > ChildSessionID > ToolCallID > Query 优先级查询单条协作任务。
func (s *Service) GetTask(_ context.Context, req GetTaskRequest) (delivery.TaskRecord, bool, error) {
	ledger := s.taskLedger()
	if ledger == nil {
		return delivery.TaskRecord{}, false, fmt.Errorf("%w: task ledger is not configured", ErrUnsupported)
	}
	tid := strings.TrimSpace(req.TaskID)
	pid := strings.TrimSpace(req.ParentSessionID)
	cid := strings.TrimSpace(req.ChildSessionID)
	callID, query := strings.TrimSpace(req.ToolCallID), strings.TrimSpace(req.Query)
	if tid == "" && cid == "" && callID == "" && query == "" {
		return delivery.TaskRecord{}, false, fmt.Errorf("%w: get_task requires taskId, childSessionId, toolCallId, or query", ErrInvalidArgument)
	}
	if tid != "" {
		if r, found := ledger.Get(tid); found && (pid == "" || r.ParentSessionID == pid) {
			return r, true, nil
		}
	}
	if cid != "" {
		if r, found := ledger.FindBySession(cid); found && (pid == "" || r.ParentSessionID == pid) {
			return r, true, nil
		}
	}
	if callID != "" {
		if r, found := ledger.FindByToolCall(pid, callID); found {
			return r, true, nil
		}
	}
	if query != "" {
		if r, found := ledger.ResolveTask(pid, query); found {
			return r, true, nil
		}
	}
	return delivery.TaskRecord{}, false, nil
}

// ListTasks 按父会话、归属模块、来源与状态筛选协作任务记录列表并返回账本版本号。
func (s *Service) ListTasks(_ context.Context, req ListTasksRequest) ([]delivery.TaskRecord, uint64, error) {
	ledger := s.taskLedger()
	if ledger == nil {
		return nil, 0, fmt.Errorf("%w: task ledger is not configured", ErrUnsupported)
	}
	if req.State != "" && !collabdata.ValidTaskState(req.State) {
		return nil, 0, fmt.Errorf("%w: invalid state filter", ErrInvalidArgument)
	}
	if req.Origin != "" && !collabdata.ValidTaskOrigin(req.Origin) {
		return nil, 0, fmt.Errorf("%w: invalid origin filter", ErrInvalidArgument)
	}
	pid := strings.TrimSpace(req.ParentSessionID)
	var raw []delivery.TaskRecord
	var ver uint64
	if req.IncludeAll || pid == "" {
		raw, ver = ledger.ListAll(), ledger.Version()
	} else {
		raw, ver = ledger.ListForParent(pid), ledger.ParentVersion(pid)
	}
	owner := strings.TrimSpace(req.Owner)
	out := make([]delivery.TaskRecord, 0, len(raw))
	for _, r := range raw {
		if (owner != "" && !r.OwnedBy(owner)) ||
			(req.Origin != "" && r.Origin != req.Origin) ||
			(req.State != "" && r.State != req.State) ||
			(req.ActiveOnly && !r.State.IsActive()) {
			continue
		}
		out = append(out, r)
	}
	return out, ver, nil
}

// ListTaskSnapshots 返回与 ListTasks 同条件的 collabdata.TaskSnapshot 投影切片，供原生协作视图直读。
func (s *Service) ListTaskSnapshots(ctx context.Context, req ListTasksRequest) ([]collabdata.TaskSnapshot, uint64, error) {
	recs, ver, err := s.ListTasks(ctx, req)
	if err != nil {
		return nil, 0, err
	}
	return collabdata.TaskSnapshotsFromRecords(recs), ver, nil
}

// cancelSingleTaskOnUI 须在 UI 主线程调用：对存在活跃后台轮次的运行中子会话先标停止中再同步发停，
// 其余排队态或无活跃后台协程的任务立即落为 TaskStopped，杜绝「账本先停、子会话照跑」或永久卡在停止中。
func (s *Service) cancelSingleTaskOnUI(
	ledger *delivery.TaskLedger,
	existing delivery.TaskRecord,
	reason string,
	stopSession bool,
) (delivery.TaskRecord, bool) {
	cid := strings.TrimSpace(existing.ChildSessionID)
	canStopChild := stopSession && cid != "" && cid != strings.TrimSpace(existing.ParentSessionID) && s.turns != nil
	if canStopChild && existing.State == delivery.TaskRunning && s.turns.HasLiveTurn(cid) {
		rec, marked := ledger.MarkStopping(existing.ID, reason)
		s.turns.StopSession(cid)
		return rec, marked
	}
	rec, changed := ledger.Cancel(existing.ID, reason)
	if canStopChild {
		s.turns.StopSession(cid)
	}
	return rec, changed
}

// CancelTask 取消单条协作任务或批量取消父会话下活跃任务，并在 StopSession 为真时停跑关联子会话。
func (s *Service) CancelTask(ctx context.Context, callerOwner string, req CancelTaskRequest) (CancelTaskResult, error) {
	ledger := s.taskLedger()
	if ledger == nil {
		return CancelTaskResult{}, fmt.Errorf("%w: task ledger is not configured", ErrUnsupported)
	}
	pid := strings.TrimSpace(req.ParentSessionID)
	tid := strings.TrimSpace(req.TaskID)
	cid := strings.TrimSpace(req.ChildSessionID)
	reason, caller := strings.TrimSpace(req.Reason), strings.TrimSpace(callerOwner)
	if req.CancelAll {
		return s.cancelAllTasksForParent(ctx, ledger, pid, caller, reason, req.StopSession)
	}
	if tid == "" && cid == "" {
		return CancelTaskResult{}, fmt.Errorf("%w: cancel_task requires taskId, childSessionId, or cancelAll", ErrInvalidArgument)
	}
	existing, found := s.lookupTask(tid, cid)
	if !found {
		return CancelTaskResult{}, nil
	}
	if caller != "" && !existing.OwnedBy(caller) {
		return CancelTaskResult{}, fmt.Errorf("%w: cannot cancel task owned by another plugin", ErrPermissionDenied)
	}
	if strings.EqualFold(reason, "stopped_by_parent") && existing.ChildSessionID != "" && s.IsSessionWaitingApprovalSync(ctx, existing.ChildSessionID) {
		return CancelTaskResult{}, fmt.Errorf("%w: cannot stop subagent while it is waiting for human approval", ErrPermissionDenied)
	}
	var (
		rec      delivery.TaskRecord
		changed  bool
		stopErrs map[string]string
	)
	if req.StopSession && existing.ChildSessionID != "" && existing.State == delivery.TaskRunning && s.turns != nil {
		if err := s.callUISync(ctx, func() {
			rec, changed = s.cancelSingleTaskOnUI(ledger, existing, reason, true)
		}); err != nil {
			// UI 调度不可达时回退直接标停账本并上报停跑失败，避免静默吞错。
			rec, changed = ledger.Cancel(existing.ID, reason)
			stopErrs = recordStopError(stopErrs, existing.ChildSessionID, err)
		}
	} else {
		rec, changed = ledger.Cancel(existing.ID, reason)
		if rec.ID != "" && req.StopSession && rec.ChildSessionID != "" {
			stopErrs = recordStopError(stopErrs, rec.ChildSessionID, s.StopSessionSync(ctx, rec.ChildSessionID))
		}
	}
	if rec.ID == "" {
		return CancelTaskResult{}, nil
	}
	cp := rec.Clone()
	res := CancelTaskResult{Task: &cp, StopErrors: stopErrs, Version: ledger.ParentVersion(cp.ParentSessionID)}
	if changed {
		res.Cancelled = 1
		res.CancelledIDs = []string{cp.ID}
	}
	return res, nil
}

func (s *Service) cancelAllTasksForParent(
	ctx context.Context,
	ledger *delivery.TaskLedger,
	pid, caller, reason string,
	stopSession bool,
) (CancelTaskResult, error) {
	if !isSafeCollabID(pid) {
		return CancelTaskResult{}, fmt.Errorf("%w: cancel_task with cancelAll requires valid parentSessionId", ErrInvalidArgument)
	}
	var targets []delivery.TaskRecord
	for _, rec := range ledger.ListForParent(pid) {
		if !rec.State.IsActive() {
			continue
		}
		if caller != "" && !rec.OwnedBy(caller) {
			continue
		}
		targets = append(targets, rec)
	}
	if len(targets) == 0 {
		return CancelTaskResult{Version: ledger.ParentVersion(pid)}, nil
	}
	ids := make([]string, 0, len(targets))
	var stopErrs map[string]string
	if stopSession && s.turns != nil {
		if err := s.callUISync(ctx, func() {
			for _, rec := range targets {
				if updated, changed := s.cancelSingleTaskOnUI(ledger, rec, reason, true); changed && updated.ID != "" {
					ids = append(ids, updated.ID)
				}
			}
		}); err != nil {
			for _, rec := range targets {
				if updated, changed := ledger.Cancel(rec.ID, reason); changed {
					ids = append(ids, updated.ID)
				}
				if rec.ChildSessionID != "" {
					stopErrs = recordStopError(stopErrs, rec.ChildSessionID, err)
				}
			}
		}
	} else {
		var cancelled []delivery.TaskRecord
		if caller != "" {
			for _, rec := range targets {
				if updated, changed := ledger.Cancel(rec.ID, reason); changed {
					cancelled = append(cancelled, updated)
				}
			}
		} else {
			cancelled = ledger.CancelForParent(pid, reason)
		}
		for _, rec := range cancelled {
			ids = append(ids, rec.ID)
			if stopSession && rec.ChildSessionID != "" {
				stopErrs = recordStopError(stopErrs, rec.ChildSessionID, s.StopSessionSync(ctx, rec.ChildSessionID))
			}
		}
	}
	return CancelTaskResult{
		Cancelled: len(ids), CancelledIDs: ids, StopErrors: stopErrs, Version: ledger.ParentVersion(pid),
	}, nil
}

// ListTools 复用 L1 delivery/rolepolicy 唯一工具安全分类表按只读收紧与黑白名单过滤可用工具清单。
func (s *Service) ListTools(ctx context.Context, req ListToolsRequest) ([]ToolInfo, error) {
	sid := strings.TrimSpace(req.SessionID)
	if sid != "" && !isSafeCollabID(sid) {
		return nil, fmt.Errorf("%w: invalid sessionId", ErrInvalidArgument)
	}
	listFn := s.listToolsCallback()
	if listFn == nil {
		return []ToolInfo{}, nil
	}
	metas, err := listFn(ctx, sid)
	if err != nil {
		return nil, err
	}
	deliveryTools := DeliveryToolsFromAllowlist(req.Allowlist)
	var specPtr *rolepolicy.RoleSpec
	if req.ReadOnly || len(req.Allowlist) > 0 || len(req.Denylist) > 0 {
		spec := rolepolicy.RoleSpec{
			ReadOnly:      req.ReadOnly,
			DenyTools:     req.Denylist,
			DeliveryTools: deliveryTools,
		}
		if len(req.Allowlist) > 0 {
			allow := slices.Clone(req.Allowlist)
			spec.AllowTools = &allow
		}
		specPtr = &spec
	}
	filtered := make([]ToolInfo, 0, len(metas))
	for _, m := range metas {
		isEdit := strings.EqualFold(strings.TrimSpace(m.Kind), "edit")
		mut := rolepolicy.IsWriteOrExecTool(m.Name, m.Category) || isEdit
		ro := !mut && rolepolicy.IsKnownReadOnlyTool(m.Name)
		info := ToolInfo{
			Name: m.Name, Source: m.Kind, PluginID: m.Plugin, Category: m.Category, ReadOnly: ro, Mutating: mut,
		}
		if !req.IncludeMCP && isMCPToolInfo(info) {
			continue
		}
		if specPtr != nil {
			pid := strings.ToLower(strings.TrimSpace(m.Plugin))
			desc := rolepolicy.ToolDescriptor{
				Name: info.Name, Category: info.Category, PluginID: info.PluginID,
				Builtin: pid == "" || pid == "plume.tools", ReadOnly: info.ReadOnly, Mutating: isEdit,
			}
			if !rolepolicy.AllowsTool(specPtr, desc, rolepolicy.SessionContext{SessionID: sid}) {
				continue
			}
		}
		filtered = append(filtered, info)
	}
	return filtered, nil
}

func (s *Service) lookupTask(taskID, sessionID string) (delivery.TaskRecord, bool) {
	ledger := s.taskLedger()
	if ledger == nil {
		return delivery.TaskRecord{}, false
	}
	if taskID != "" {
		if rec, ok := ledger.Get(taskID); ok {
			return rec, true
		}
	}
	if sessionID != "" {
		return ledger.FindBySession(sessionID)
	}
	return delivery.TaskRecord{}, false
}

func applyTaskStateTransition(rec *delivery.TaskRecord, nextState delivery.TaskState, stopReason string, nowMs int64) {
	prevState := rec.State
	rec.State = nextState
	if prevState.IsTerminal() && rec.State.IsActive() {
		rec.StopReason = ""
		rec.Error = ""
		rec.FinishedAt = 0
		rec.ResultText = ""
		rec.CurrentActivity = ""
		rec.Yielded, rec.YieldWarnings = nil, nil
	}
	if rec.State == delivery.TaskRunning && rec.StartedAt == 0 {
		rec.StartedAt = nowMs
	}
	if rec.State.IsTerminal() || rec.State == delivery.TaskQueued {
		rec.Stopping = false
	}
	if rec.State.IsTerminal() {
		if !prevState.IsTerminal() || rec.FinishedAt == 0 {
			rec.FinishedAt = nowMs
		}
		if rec.State == delivery.TaskDone && strings.TrimSpace(stopReason) == "" {
			rec.StopReason = delivery.TaskStopDone
		}
	}
}

func applyTaskUpdate(rec *delivery.TaskRecord, req UpdateTaskRequest, nowMs int64) {
	if pid := strings.TrimSpace(req.ParentSessionID); pid != "" {
		rec.ParentSessionID = pid
	}
	if cid := strings.TrimSpace(req.ChildSessionID); cid != "" {
		rec.ChildSessionID = cid
	}
	if req.State != "" {
		applyTaskStateTransition(rec, req.State, req.StopReason, nowMs)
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

func isMCPToolInfo(t ToolInfo) bool {
	return strings.EqualFold(strings.TrimSpace(t.Source), "mcp") ||
		strings.HasPrefix(strings.ToLower(strings.TrimSpace(t.Name)), "mcp__")
}

func recordStopError(errs map[string]string, sessionID string, err error) map[string]string {
	if err == nil {
		return errs
	}
	if errs == nil {
		errs = map[string]string{}
	}
	errs[sessionID] = err.Error()
	return errs
}

// ClearParentStopped 解除父会话在 CollabHub 上的停止锁，供用户主动原地续跑子智能体时恢复后续自动回投。
func (s *Service) ClearParentStopped(parentID string) {
	if hub := s.collabHub(); hub != nil {
		if pid := strings.TrimSpace(parentID); pid != "" {
			hub.SetStopped(pid, false)
		}
	}
}
