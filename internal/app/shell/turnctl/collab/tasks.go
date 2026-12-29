// tasks.go 实现 L3 协作任务账本全套读写（含插件归属权强制校验）、取消、基于 L1 rolepolicy 的只读工具清单过滤，
// 以及面向对话流任务状态胶囊与原生子智能体视图的只读 TaskProjection 投影。
package collab

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"

	chattranscript "plume/internal/app/chat/transcript"
	"plume/internal/app/state"
	"plume/internal/app/state/extensions/collabdata"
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

// IsSubagentCapsuleRecord 判断任务账本记录是否属于应在对话流任务胶囊展示的子智能体任务。
func IsSubagentCapsuleRecord(rec delivery.TaskRecord) bool {
	return rec.Origin == "" || rec.Origin == delivery.TaskOriginLocal || rec.Origin == delivery.TaskOriginProviderNative
}

// TaskProjection 将宿主 TaskLedger 以只读契约投影给对话流任务状态胶囊与原生协作视图，
// 并以纯 string 键 sync.Map 跟踪各父会话当前选中的子智能体任务 ID。
type TaskProjection struct {
	rt            *state.Runtime
	selectedTasks sync.Map // parentSessionID(string) -> taskID(string)
}

var _ chattranscript.TaskProjectionProvider = (*TaskProjection)(nil)

// NewTaskProjection 构造只读任务投影适配器。
func NewTaskProjection(rt *state.Runtime) *TaskProjection {
	return &TaskProjection{rt: rt}
}

func (p *TaskProjection) ledger() *delivery.TaskLedger {
	if p == nil || p.rt == nil || p.rt.Collab == nil {
		return nil
	}
	return p.rt.Collab.Tasks()
}

// Version 返回指定父会话在任务账本中的单调递增版本号。
func (p *TaskProjection) Version(parentID string) uint64 {
	return p.ledger().ParentVersion(parentID)
}

// ListTasks 返回指定父会话应渲染在对话流胶囊中的只读子智能体任务快照列表。
func (p *TaskProjection) ListTasks(parentID string) []chattranscript.TaskCapsuleItem {
	records := p.ledger().ListForParent(parentID)
	if len(records) == 0 {
		return nil
	}
	out := make([]chattranscript.TaskCapsuleItem, 0, len(records))
	for _, rec := range records {
		if !IsSubagentCapsuleRecord(rec) {
			continue
		}
		origin := ""
		if rec.IsProviderNative() {
			origin = chattranscript.TaskCapsuleOriginProviderNative
		}
		agentName := strings.TrimSpace(rec.Agent)
		if strings.HasPrefix(strings.ToLower(agentName), "eng-") {
			prov := strings.TrimSpace(rec.Provider)
			if prov != "" && !strings.HasPrefix(strings.ToLower(prov), "eng-") {
				agentName = prov
			} else if idx := strings.LastIndex(agentName, "-"); idx > 0 && idx+1 < len(agentName) {
				agentName = agentName[idx+1:]
			} else {
				agentName = "subagent"
			}
		}
		out = append(out, chattranscript.TaskCapsuleItem{
			ID: rec.ID, ParentID: rec.ParentSessionID, ChildSessionID: rec.ChildSessionID,
			ToolCallID: rec.ToolCallID, Origin: origin, Provider: rec.Provider,
			Agent: agentName, Description: rec.Description,
			State: chattranscript.TaskCapsuleState(rec.State), Error: rec.Error,
			CurrentActivity: rec.CurrentActivity, ToolCallCount: rec.ToolCallCount,
			CanStop:   !rec.IsProviderNative() && rec.State.IsActive(),
			CreatedAt: rec.CreatedAt, StartedAt: rec.StartedAt,
			UpdatedAt: rec.UpdatedAt, FinishedAt: rec.FinishedAt,
		})
	}
	return out
}

// ListCollabSnapshots 将指定父会话的协作任务直接投影为 collabdata.TaskSnapshot 切片，供原生协作视图消费。
func (p *TaskProjection) ListCollabSnapshots(parentID string) []collabdata.TaskSnapshot {
	records := p.ledger().ListForParent(parentID)
	if len(records) == 0 {
		return nil
	}
	return collabdata.TaskSnapshotsFromRecords(records)
}

// Subscribe 订阅任务账本变更并返回幂等取消函数。
func (p *TaskProjection) Subscribe(fn func(parentID string)) func() {
	if l := p.ledger(); l != nil {
		return l.Subscribe(fn)
	}
	return func() {}
}

// SelectedTaskID 返回指定父会话当前选中的子智能体任务 ID。
func (p *TaskProjection) SelectedTaskID(parentID string) string {
	if pid := strings.TrimSpace(parentID); p != nil && pid != "" {
		raw, _ := p.selectedTasks.Load(pid)
		tid, _ := raw.(string)
		return tid
	}
	return ""
}

// SetSelectedTaskID 更新指定父会话当前选中的子智能体任务 ID，返回选中值是否发生变化。
func (p *TaskProjection) SetSelectedTaskID(parentID, taskID string) bool {
	if pid := strings.TrimSpace(parentID); p != nil && pid != "" {
		tid := strings.TrimSpace(taskID)
		prev, _ := p.selectedTasks.Swap(pid, tid)
		return prev != tid
	}
	return false
}

// SetSelectedSubagentTaskID 同步更新子智能体标签绑定器与对话流任务胶囊的选中任务 ID，变化时经 PostUI 通知重绘。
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
	if s.projection != nil && s.projection.SetSelectedTaskID(pid, tid) {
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
	rec, changed := ledger.Cancel(existing.ID, reason)
	if rec.ID == "" {
		return CancelTaskResult{}, nil
	}
	var stopErrs map[string]string
	if req.StopSession && rec.ChildSessionID != "" {
		stopErrs = recordStopError(stopErrs, rec.ChildSessionID, s.StopSessionSync(ctx, rec.ChildSessionID))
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
	var cancelled []delivery.TaskRecord
	if caller != "" {
		for _, rec := range ledger.ListForParent(pid) {
			if !rec.State.IsActive() || !rec.OwnedBy(caller) {
				continue
			}
			if updated, changed := ledger.Cancel(rec.ID, reason); changed {
				cancelled = append(cancelled, updated)
			}
		}
	} else {
		cancelled = ledger.CancelForParent(pid, reason)
	}
	ids := make([]string, 0, len(cancelled))
	var stopErrs map[string]string
	for _, rec := range cancelled {
		ids = append(ids, rec.ID)
		if stopSession && rec.ChildSessionID != "" {
			stopErrs = recordStopError(stopErrs, rec.ChildSessionID, s.StopSessionSync(ctx, rec.ChildSessionID))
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
	filtered := make([]ToolInfo, 0, len(metas))
	for _, m := range metas {
		mut := rolepolicy.IsWriteOrExecTool(m.Name, m.Category) || strings.EqualFold(strings.TrimSpace(m.Kind), "edit")
		ro := !mut && rolepolicy.IsKnownReadOnlyTool(m.Name)
		info := ToolInfo{
			Name: m.Name, Source: m.Kind, PluginID: m.Plugin, Category: m.Category, ReadOnly: ro, Mutating: mut,
		}
		if !req.IncludeMCP && isMCPToolInfo(info) {
			continue
		}
		if req.ReadOnly && !rolepolicy.IsReadOnlyAllowedTool(rolepolicy.ToolDescriptor{
			Name: info.Name, Category: info.Category, PluginID: info.PluginID,
			ReadOnly: info.ReadOnly, Mutating: info.Mutating,
		}, deliveryTools) {
			continue
		}
		if len(req.Allowlist) > 0 && !rolepolicy.MatchesToolList(req.Allowlist, info.Name) {
			continue
		}
		if len(req.Denylist) > 0 && rolepolicy.MatchesToolList(req.Denylist, info.Name) {
			continue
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

func applyTaskUpdate(rec *delivery.TaskRecord, req UpdateTaskRequest, nowMs int64) {
	if pid := strings.TrimSpace(req.ParentSessionID); pid != "" {
		rec.ParentSessionID = pid
	}
	if cid := strings.TrimSpace(req.ChildSessionID); cid != "" {
		rec.ChildSessionID = cid
	}
	if req.State != "" {
		prevState := rec.State
		rec.State = req.State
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
