// registry.go 实现子智能体并发调度器的核心数据结构、角色解析、派发/续跑（PinModel=true）与单父上限 4 的 FIFO 队列推进。
package subagents

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"plume/internal/core/agent/delivery"
	"plume/internal/core/agent/guard"
)

// CreateChildReq 描述调度器请求宿主创建子会话时的血缘、目录与模型锁定参数。
type CreateChildReq struct {
	ParentID, Owner, Title, CWD, Model, Thinking, ToolCallID string
	PinModel                                                 bool
}

// StartChildTurnReq 描述调度器启动或续跑单个子会话推理轮次的参数。
type StartChildTurnReq struct {
	TaskID, ParentID, SessionID, Prompt, Model, Thinking string
	MaxSteps                                             int
	IsContinue, IsSalvage                                bool
}

// Runner 抽象宿主执行子会话创建、启动轮次、取消与读取最新产出/清单进度的运行时边界。
type Runner interface {
	CreateChildSession(ctx context.Context, req CreateChildReq) (sessionID string, err error)
	StartChildTurn(ctx context.Context, req StartChildTurnReq) error
	StopChildSession(sessionID string)
	LatestChildOutput(sessionID string) (replyText string, todos guard.TodoProgress)
}

// DispatchRequest 描述一次 task 工具派发或 resume 续跑的入参。
type DispatchRequest struct {
	ParentID, CWD, ToolCallID, Agent, Description, Prompt, ResumeID string
	IsTopLevel                                                      bool
}

// YieldResult 返回 yield 工具提交结构化载荷后的校验、重试或收尾决断。
type YieldResult struct {
	Accepted, Retry, Rejected, Terminate bool
	Warnings                             []string
	Message                              string
}

// RegistryOptions 配置子智能体并发调度器的持久化库、协作送达总线、时钟与用户目录。
type RegistryOptions struct {
	Store       *Store
	CollabHub   *delivery.CollabHub
	ChildTasks  *delivery.ChildTaskTracker
	Runner      Runner
	UserHomeDir string
	MaxRunning  int
	Clock       func() time.Time
}

type taskRunState struct {
	taskID, parentID, sessionID, prompt      string
	role                                     RoleSpec
	epoch                                    uint64
	stepBudget                               int
	guard                                    *guard.CheckpointGuard
	started, salvageMode, yielded, cancelled bool
	yieldRaw                                 json.RawMessage
	warnings                                 []string
}

type launchJob struct {
	rec  TaskRecord
	run  *taskRunState
	req  StartChildTurnReq
	exec Runner
}

// Registry 线程安全地管理子智能体派发、FIFO 并发队列、世代号防迟到回写、检查点续段与结构化交接。
type Registry struct {
	mu            sync.Mutex
	store         *Store
	hub           *delivery.CollabHub
	childTasks    *delivery.ChildTaskTracker
	runner        Runner
	userHomeDir   string
	maxRunning    int
	clock         func() time.Time
	epochs        map[string]uint64
	runningByPar  map[string]int
	queue         []string
	runs          map[string]*taskRunState
	runBySession  map[string]*taskRunState
	onChange      func()
	toolsProvider func() []ToolOption
	defs          *DefinitionsManager
}

// NewRegistry 创建子智能体调度器；缺省 Store 退回纯内存模式，MaxRunning 默认 4。
func NewRegistry(opts RegistryOptions) *Registry {
	st := opts.Store
	if st == nil {
		st = NewMemoryStore()
	}
	maxRun := opts.MaxRunning
	if maxRun <= 0 {
		maxRun = MaxRunning
	}
	clk := opts.Clock
	if clk == nil {
		clk = time.Now
	}
	home := strings.TrimSpace(opts.UserHomeDir)
	return &Registry{
		store: st, hub: opts.CollabHub, childTasks: opts.ChildTasks, runner: opts.Runner,
		userHomeDir: home, maxRunning: maxRun, clock: clk,
		epochs: map[string]uint64{}, runningByPar: map[string]int{},
		runs: map[string]*taskRunState{}, runBySession: map[string]*taskRunState{},
		defs: NewDefinitionsManager(home),
	}
}

// Store 返回底层持久化存储句柄。
func (r *Registry) Store() *Store { return r.store }

// Definitions 返回 Markdown 角色定义 CRUD 管理器。
func (r *Registry) Definitions() *DefinitionsManager { return r.defs }

// SetToolsProvider 注册宿主已注册工具表提供器，供内置角色按 ToolKind 动态解析可用工具。
func (r *Registry) SetToolsProvider(fn func() []ToolOption) {
	r.mu.Lock()
	r.toolsProvider = fn
	r.mu.Unlock()
}

func (r *Registry) currentTools() []ToolOption {
	r.mu.Lock()
	fn := r.toolsProvider
	r.mu.Unlock()
	if fn == nil {
		return nil
	}
	return fn()
}

// SetRunner 替换或清空子会话执行器。
func (r *Registry) SetRunner(runner Runner) {
	r.mu.Lock()
	r.runner = runner
	r.mu.Unlock()
}

// SetOnChange 注册任务状态变更回调（始终在解锁后调用，供 L3 触发界面重绘）。
func (r *Registry) SetOnChange(fn func()) {
	r.mu.Lock()
	r.onChange = fn
	r.mu.Unlock()
}

// NotifyChanged 主动触发任务变更回调以驱动 UI 重绘（供外部原生子智能体观测投影调用）。
func (r *Registry) NotifyChanged() { r.notifyChanged() }

func (r *Registry) notifyChanged() {
	r.mu.Lock()
	fn := r.onChange
	r.mu.Unlock()
	if fn != nil {
		fn()
	}
}

// RolesFor 返回指定工作目录下合并后的全部角色列表及用户/项目目录摘要。
func (r *Registry) RolesFor(cwd string) ([]RoleSpec, RoleCatalogSummary) {
	return LoadRolesForTools(cwd, r.userHomeDir, r.currentTools())
}

// EnabledRolesFor 返回指定工作目录下所有未被禁用的角色列表。
func (r *Registry) EnabledRolesFor(cwd string) []RoleSpec {
	roles, _ := LoadRolesForTools(cwd, r.userHomeDir, r.currentTools())
	out := make([]RoleSpec, 0, len(roles))
	for _, role := range roles {
		if !r.store.IsDisabled(role.Name) {
			out = append(out, role)
		}
	}
	return out
}

// ResolveRole 按名称查找角色（空名默认 general）。
func (r *Registry) ResolveRole(cwd, name string) (RoleSpec, bool) {
	target := normalizeRoleName(name)
	if target == "" {
		target = "general"
	}
	roles, _ := LoadRolesForTools(cwd, r.userHomeDir, r.currentTools())
	for _, role := range roles {
		if role.Name == target {
			return role, true
		}
	}
	return RoleSpec{}, false
}

// Dispatch 派发新的子智能体任务或按 ResumeID 续跑已有子任务；立即返回任务 ID 并后台按 FIFO 推进（单父上限 4）。
func (r *Registry) Dispatch(ctx context.Context, req DispatchRequest) (TaskRecord, error) {
	if !req.IsTopLevel {
		return TaskRecord{}, errors.New("subagents: task can only be dispatched from a top-level session")
	}
	parentID := strings.TrimSpace(req.ParentID)
	promptText := strings.TrimSpace(req.Prompt)
	if parentID == "" {
		return TaskRecord{}, errors.New("subagents: missing parent session id")
	}
	if promptText == "" {
		return TaskRecord{}, errors.New("subagents: prompt is required")
	}
	if strings.TrimSpace(req.ResumeID) != "" {
		return r.dispatchResume(parentID, req)
	}
	role, ok := r.ResolveRole(req.CWD, req.Agent)
	if !ok {
		return TaskRecord{}, fmt.Errorf("subagents: unknown subagent_type %q", req.Agent)
	}
	if r.store.IsDisabled(role.Name) {
		return TaskRecord{}, fmt.Errorf("subagents: role %q is disabled", role.Name)
	}
	desc := strings.TrimSpace(req.Description)
	if desc == "" {
		desc = firstSummaryLine(promptText, 72)
	}
	modelID, thinking := r.effectiveRoleModel(role)
	r.mu.Lock()
	runner, epoch := r.runner, r.epochs[parentID]
	r.mu.Unlock()

	sessionID := ""
	if runner != nil {
		sid, err := runner.CreateChildSession(ctx, CreateChildReq{
			ParentID: parentID, Owner: PluginID, Title: fmt.Sprintf("@%s · %s", role.Name, desc),
			CWD: req.CWD, Model: modelID, Thinking: thinking, PinModel: true, ToolCallID: req.ToolCallID,
		})
		if err != nil {
			return TaskRecord{}, fmt.Errorf("subagents: create child session: %w", err)
		}
		sessionID = strings.TrimSpace(sid)
	}
	if sessionID == "" {
		sessionID = "subsess-" + randomHex(6)
	}
	now := r.clock().UnixMilli()
	rec := TaskRecord{
		ID: "sa-" + randomHex(6), ParentID: parentID, SessionID: sessionID,
		ToolCallID: strings.TrimSpace(req.ToolCallID), Agent: role.Name, Description: desc,
		Prompt: promptText, CWD: req.CWD, Model: modelID, Thinking: thinking,
		PinModel: true, State: TaskQueued, Resumable: true, CreatedAt: now, UpdatedAt: now,
	}
	if err := r.store.SaveTask(rec); err != nil {
		return TaskRecord{}, err
	}
	return r.enqueueAndPump(rec, role, epoch, promptText, nil)
}

func (r *Registry) dispatchResume(parentID string, req DispatchRequest) (TaskRecord, error) {
	id := strings.TrimSpace(req.ResumeID)
	r.mu.Lock()
	if existing := r.runs[id]; existing != nil && !existing.cancelled {
		r.mu.Unlock()
		return TaskRecord{}, fmt.Errorf("subagents: task %q is already active", id)
	}
	rec, ok := r.store.GetTask(id)
	if !ok {
		r.mu.Unlock()
		return TaskRecord{}, fmt.Errorf("subagents: task %q not found", req.ResumeID)
	}
	if rec.ParentID != parentID || rec.State.IsActive() || !rec.Resumable || strings.TrimSpace(rec.SessionID) == "" {
		r.mu.Unlock()
		if rec.ParentID != parentID {
			return TaskRecord{}, fmt.Errorf("subagents: task %q belongs to another session", rec.ID)
		}
		if rec.State.IsActive() {
			return TaskRecord{}, fmt.Errorf("subagents: task %q is already %s", rec.ID, rec.State)
		}
		return TaskRecord{}, fmt.Errorf("subagents: task %q is not resumable", rec.ID)
	}
	placeholder := &taskRunState{taskID: rec.ID, parentID: parentID, sessionID: rec.SessionID}
	r.runs[rec.ID] = placeholder
	epoch := r.epochs[parentID]
	r.mu.Unlock()
	releasePlaceholder := func() {
		r.mu.Lock()
		if r.runs[rec.ID] == placeholder {
			delete(r.runs, rec.ID)
		}
		r.mu.Unlock()
	}

	role, ok := r.ResolveRole(firstNonEmpty(rec.CWD, req.CWD), rec.Agent)
	if !ok {
		role = fallbackReadOnlyRole(rec.Agent)
	}
	if desc := strings.TrimSpace(req.Description); desc != "" {
		rec.Description = desc
	}
	rec.Prompt = strings.TrimSpace(req.Prompt)
	if req.ToolCallID != "" {
		rec.ToolCallID = strings.TrimSpace(req.ToolCallID)
	}
	rec.State, rec.StopReason, rec.Error, rec.FinishedAt, rec.PinModel = TaskQueued, StopNone, "", 0, true
	rec.ResumedCount++
	if err := r.store.SaveTask(rec); err != nil {
		releasePlaceholder()
		return TaskRecord{}, err
	}
	return r.enqueueAndPump(rec, role, epoch, rec.Prompt, placeholder)
}

func (r *Registry) enqueueAndPump(rec TaskRecord, role RoleSpec, epoch uint64, promptText string, placeholder *taskRunState) (TaskRecord, error) {
	r.mu.Lock()
	aborted := r.epochs[rec.ParentID] != epoch || (placeholder != nil && (placeholder.cancelled || r.runs[rec.ID] != placeholder))
	cur, ok := r.store.GetTask(rec.ID)
	if aborted || !ok || cur.State != TaskQueued {
		if placeholder != nil && r.runs[rec.ID] == placeholder {
			delete(r.runs, rec.ID)
		}
		r.mu.Unlock()
		if ok && cur.State == TaskQueued {
			now := r.clock().UnixMilli()
			cur.State, cur.StopReason, cur.FinishedAt, cur.UpdatedAt = TaskStopped, StopAborted, now, now
			_ = r.store.SaveTask(cur)
		}
		if latest, exists := r.store.GetTask(rec.ID); exists {
			return latest, nil
		}
		return rec, nil
	}
	run := &taskRunState{
		taskID: rec.ID, parentID: rec.ParentID, sessionID: rec.SessionID, role: role,
		epoch: epoch, guard: guard.NewCheckpointGuard(role.EffectiveCheckpointTurns()), prompt: promptText,
	}
	r.runs[rec.ID] = run
	r.runBySession[rec.SessionID] = run
	r.queue = append(r.queue, rec.ID)
	toStart := r.popStartableLocked()
	r.mu.Unlock()

	if r.childTasks != nil {
		r.childTasks.Enqueue(delivery.ChildTask{
			ID: rec.ID, ParentID: rec.ParentID, ChildID: rec.SessionID,
			Title: fmt.Sprintf("@%s · %s", rec.Agent, rec.Description), Instruction: promptText, Status: delivery.ChildTaskQueued,
		})
	}
	r.launchTasks(toStart)
	r.notifyChanged()
	if latest, ok := r.store.GetTask(rec.ID); ok {
		return latest, nil
	}
	return rec, nil
}

func (r *Registry) popStartableLocked() []launchJob {
	var jobs []launchJob
	kept := r.queue[:0]
	for _, id := range r.queue {
		run := r.runs[id]
		if run == nil || run.cancelled {
			continue
		}
		if r.runningByPar[run.parentID] >= r.maxRunning {
			kept = append(kept, id)
			continue
		}
		rec, ok := r.store.GetTask(id)
		if !ok || rec.State != TaskQueued {
			delete(r.runs, id)
			delete(r.runBySession, run.sessionID)
			continue
		}
		now := r.clock().UnixMilli()
		rec.State, rec.UpdatedAt = TaskRunning, now
		if rec.StartedAt == 0 {
			rec.StartedAt = now
		}
		_ = r.store.SaveTask(rec)
		run.started = true
		run.stepBudget = run.guard.SegmentSteps()
		r.runningByPar[run.parentID]++
		jobs = append(jobs, launchJob{
			rec: rec, run: run, exec: r.runner,
			req: StartChildTurnReq{
				TaskID: rec.ID, ParentID: rec.ParentID, SessionID: rec.SessionID,
				Prompt: run.prompt, Model: rec.Model, Thinking: rec.Thinking, MaxSteps: run.guard.SegmentSteps(),
			},
		})
	}
	r.queue = kept
	return jobs
}
