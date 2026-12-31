// module.go 定义原生子智能体 L3 编排模块 Module、配置项 Options、嵌入 delivery.TaskRecord 的运行态记录、
// 原生声明式角色注册（SetNativeDeclaredRoles）、热停用及串行调度辅助。
package subagents

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	"plume/internal/app/shell/turnctl/collab"
	"plume/internal/core/agent"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/agent/delivery/subagent"
	"plume/internal/core/llm"
	"plume/internal/core/workspace/resources"
	"plume/internal/infra/storage/actor"
)

// ModelEntry 描述暴露给 agent://models 资源的可用模型或外部引擎摘要。
type ModelEntry struct {
	ID               string `json:"id"`
	ModelID          string `json:"modelId,omitempty"`
	Name             string `json:"name,omitempty"`
	Provider         string `json:"provider,omitempty"`
	SupportsThinking bool   `json:"supportsThinking,omitempty"`
}

// Options 配置构造原生 subagents.Module 时的可选目录、历史消息加载与时钟回调。
type Options struct {
	ListModels   func() []ModelEntry
	LoadMessages func(ctx context.Context, sessionID string) ([]llm.Message, error)
	Clock        func() time.Time
}

type activeRun struct {
	delivery.TaskRecord
	Role          subagent.RoleSpec
	Epoch         uint64
	Cancelling    bool
	CancelReason  string
	Salvage       bool
	SalvageReason string
	YieldRetries  int
	YieldAccepted bool
	Guard         *subagent.CheckpointGuard
	LastTodo      subagent.TodoProgress
}

// CancelledRunTarget 描述被父级取消标记为停止中的单个在跑子智能体目标。
type CancelledRunTarget struct {
	TaskID         string
	ChildSessionID string
}

// ParentCancelPlan 汇总父级生命周期取消时从内存调度器中撤出的排队任务与待停跑子任务。
type ParentCancelPlan struct {
	QueuedTaskIDs []string
	RunningTasks  []CancelledRunTarget
}

type queuedTask struct {
	delivery.TaskRecord
	ResumeSessionID string
	Role            subagent.RoleSpec
	Epoch           uint64
}

type schedState struct {
	parentEpoch  map[string]uint64
	runningByPar map[string][]string
	queueByPar   map[string][]*queuedTask
	runsByTask   map[string]*activeRun
	runBySession map[string]*activeRun
	sessionCWD   map[string]string
	awaitSteps   map[string]int
}

// Module 承载原生 plume.subagents 工具、钩子、并发调度与角色存储（零 sync.Mutex，零插件 RPC）。
type Module struct {
	svc          *collab.Service
	roles        *subagent.RoleStore
	listModels   func() []ModelEntry
	loadMessages func(ctx context.Context, sessionID string) ([]llm.Message, error)
	nowFn        func() time.Time
	sched        *actor.SerialQueue
	schedState   schedState
}

// NewModule 构造原生子智能体模块，初始化 <dataDir>/subagent-roles.json 原子角色存储
// 并向 svc.RolePolicies().SetNativeDeclaredRoles 登记 8 类声明式角色（与外部插件目录物理隔离）。
func NewModule(svc *collab.Service, dataDir string, opts ...Options) *Module {
	var opt Options
	if len(opts) > 0 {
		opt = opts[0]
	}
	nowFn := opt.Clock
	if nowFn == nil {
		nowFn = time.Now
	}
	roles := subagent.NewRoleStore(dataDir, nowFn)
	if svc != nil && svc.RolePolicies() != nil {
		svc.RolePolicies().SetNativeDeclaredRoles(subagent.ModuleID, subagent.BuildDeclaredRoleSpecs())
	}
	return &Module{
		svc:          svc,
		roles:        roles,
		listModels:   opt.ListModels,
		loadMessages: opt.LoadMessages,
		nowFn:        nowFn,
		sched:        actor.NewSerialQueue(),
		schedState:   newSchedState(),
	}
}

func newSchedState() schedState {
	return schedState{
		parentEpoch:  map[string]uint64{},
		runningByPar: map[string][]string{},
		queueByPar:   map[string][]*queuedTask{},
		runsByTask:   map[string]*activeRun{},
		runBySession: map[string]*activeRun{},
		sessionCWD:   map[string]string{},
		awaitSteps:   map[string]int{},
	}
}

// Roles 返回绑定到 <DataDir>/subagent-roles.json 的 L1 原子角色存储。
func (m *Module) Roles() *subagent.RoleStore { return m.roles }

// ResourceHandler 返回供工作区资源路由器注册的 agent:// 只读处理器。
func (m *Module) ResourceHandler() resources.Handler {
	return &resourceHandler{mod: m}
}

// Tools 返回原生 task、stop_subagent、yield 三个 agent.Tool 实现。
func (m *Module) Tools() []agent.Tool {
	return []agent.Tool{
		&taskTool{mod: m},
		&stopTool{mod: m},
		&yieldTool{mod: m},
	}
}

// AgentHook 返回绑定到内核的 model.context、tool.execute 与分段步数上限钩子。
func (m *Module) AgentHook() agent.Hook {
	return agent.Hook{
		Name:                  subagent.ModuleID,
		PluginID:              subagent.ModuleID,
		Origin:                "builtin",
		Order:                 20,
		SessionMaxSteps:       m.sessionMaxSteps,
		TransformModelContext: m.transformModelContext,
		BeforeTool:            m.beforeToolExecute,
	}
}

// Register 将 3 个常驻子智能体核心工具与循环钩子永久注册至 agent.Registry。
func (m *Module) Register(reg *agent.Registry) {
	if m == nil || reg == nil {
		return
	}
	for _, t := range m.Tools() {
		reg.RegisterTool(t)
	}
	reg.RegisterHook(m.AgentHook())
}

// Close 停止内部调度队列与角色存储串行队列。
func (m *Module) Close() {
	if m == nil {
		return
	}
	if m.sched != nil {
		m.sched.Close()
	}
	if m.roles != nil {
		m.roles.Close()
	}
}

func (m *Module) withSched(fn func(st *schedState)) bool {
	if m == nil || m.sched == nil || fn == nil {
		return false
	}
	done := make(chan struct{})
	if !m.sched.Submit(func() {
		defer close(done)
		fn(&m.schedState)
	}) {
		return false
	}
	<-done
	return true
}

func (m *Module) recordSessionCWD(sessionID, cwd string) {
	sid, dir := strings.TrimSpace(sessionID), strings.TrimSpace(cwd)
	if sid == "" || dir == "" {
		return
	}
	m.withSched(func(st *schedState) { st.sessionCWD[sid] = dir })
}

func (m *Module) lookupSessionCWD(sessionID string) string {
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return ""
	}
	var dir string
	m.withSched(func(st *schedState) { dir = st.sessionCWD[sid] })
	return dir
}

func (m *Module) listModelsSnapshot() []ModelEntry {
	if m != nil && m.listModels != nil {
		return m.listModels()
	}
	return []ModelEntry{}
}

func (m *Module) registerActiveRun(item *queuedTask, rec delivery.TaskRecord) {
	merged := rec.Clone()
	merged.ToolCallID = cmp.Or(merged.ToolCallID, item.ToolCallID)
	merged.Description = cmp.Or(merged.Description, item.Description)
	merged.Prompt = cmp.Or(merged.Prompt, item.Prompt)
	merged.CWD = cmp.Or(merged.CWD, item.CWD)
	merged.Model = cmp.Or(merged.Model, item.Model)
	merged.Thinking = cmp.Or(merged.Thinking, item.Thinking)
	run := &activeRun{
		TaskRecord: merged,
		Role:       item.Role.Clone(),
		Epoch:      item.Epoch,
		Guard:      subagent.NewCheckpointGuard(subagent.ClampTurnSteps(item.Role.CheckpointTurns)),
	}
	m.withSched(func(st *schedState) {
		if merged.ID != item.ID {
			if idx := slices.Index(st.runningByPar[item.ParentSessionID], item.ID); idx >= 0 {
				st.runningByPar[item.ParentSessionID][idx] = merged.ID
			}
		}
		st.runsByTask[merged.ID] = run
		if merged.ChildSessionID != "" {
			st.runBySession[merged.ChildSessionID] = run
		}
	})
}

func (m *Module) epochMatches(parentID string, want uint64) bool {
	var cur uint64
	m.withSched(func(st *schedState) { cur = st.parentEpoch[parentID] })
	return cur == want
}

func (m *Module) releaseRunningSlot(parentID, taskID string) {
	m.withSched(func(st *schedState) {
		if idx := slices.Index(st.runningByPar[parentID], taskID); idx >= 0 {
			st.runningByPar[parentID] = slices.Delete(st.runningByPar[parentID], idx, idx+1)
		}
		if run := st.runsByTask[taskID]; run != nil {
			delete(st.runBySession, run.ChildSessionID)
			delete(st.runsByTask, taskID)
		}
	})
}

// BeginCancelAllForParent 原子递增父会话代际、清空排队队列并标记全部在跑子任务为停止中（纯内存零锁等待，不调 UI）；
// 保留 runBySession 引用直至 HandleTurnFinished 真实退场，确保终态写回保留准确的取消原因且杜绝检查点续跑与复活。
func (m *Module) BeginCancelAllForParent(parentID, reason string) ParentCancelPlan {
	pid := strings.TrimSpace(parentID)
	if m == nil || pid == "" {
		return ParentCancelPlan{}
	}
	stopReason := cmp.Or(strings.TrimSpace(reason), delivery.TaskStopAborted)
	var plan ParentCancelPlan
	m.withSched(func(st *schedState) {
		st.parentEpoch[pid]++
		for _, q := range st.queueByPar[pid] {
			if q != nil && q.ID != "" {
				plan.QueuedTaskIDs = append(plan.QueuedTaskIDs, q.ID)
			}
		}
		delete(st.queueByPar, pid)
		delete(st.awaitSteps, pid)
		for _, tid := range st.runningByPar[pid] {
			run := st.runsByTask[tid]
			if run == nil {
				continue
			}
			run.Cancelling = true
			if strings.TrimSpace(run.CancelReason) == "" {
				run.CancelReason = stopReason
			}
			plan.RunningTasks = append(plan.RunningTasks, CancelledRunTarget{
				TaskID:         run.ID,
				ChildSessionID: run.ChildSessionID,
			})
		}
		delete(st.runningByPar, pid)
	})
	return plan
}

// ClearParentScheduler 在父会话截断或删除时递增代际、清空待发队列与等待计数，并标记在途子运行为停止中，
// 防止已撤回或已删除会话的排队项继续出队或由晚到完成回调复活。
func (m *Module) ClearParentScheduler(parentID, reason string) {
	pid := strings.TrimSpace(parentID)
	if m == nil || pid == "" {
		return
	}
	_ = m.BeginCancelAllForParent(pid, reason)
	if strings.EqualFold(strings.TrimSpace(reason), delivery.TaskStopParentDeleted) {
		m.withSched(func(st *schedState) {
			delete(st.sessionCWD, pid)
		})
	}
}

func (m *Module) markTaskCancelling(parentID, taskID, reason string) (wasQueued bool, childSID string) {
	pid, tid := strings.TrimSpace(parentID), strings.TrimSpace(taskID)
	if m == nil || tid == "" {
		return false, ""
	}
	stopReason := cmp.Or(strings.TrimSpace(reason), delivery.TaskStopAborted)
	m.withSched(func(st *schedState) {
		if pid != "" {
			list := st.queueByPar[pid]
			if idx := slices.IndexFunc(list, func(q *queuedTask) bool { return q.ID == tid }); idx >= 0 {
				st.queueByPar[pid] = slices.Delete(list, idx, idx+1)
				wasQueued = true
				return
			}
		}
		if run := st.runsByTask[tid]; run != nil {
			run.Cancelling = true
			if strings.TrimSpace(run.CancelReason) == "" {
				run.CancelReason = stopReason
			}
			childSID = run.ChildSessionID
			par := cmp.Or(pid, run.ParentSessionID)
			if idx := slices.Index(st.runningByPar[par], tid); idx >= 0 {
				st.runningByPar[par] = slices.Delete(st.runningByPar[par], idx, idx+1)
			}
		}
	})
	return wasQueued, childSID
}
