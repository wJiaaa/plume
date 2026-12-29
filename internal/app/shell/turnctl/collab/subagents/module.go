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
	Salvage       bool
	YieldRetries  int
	YieldAccepted bool
	Guard         *subagent.CheckpointGuard
	LastTodo      subagent.TodoProgress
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

// HotDisable 同步热停用子智能体模块：清空本地等待队列、递增全部父会话 epoch 并调用 Service.HotDisableModule。
func (m *Module) HotDisable(ctx context.Context) collab.HotDisableResult {
	if m.svc != nil && !m.svc.MatchesDisableToken(ctx, subagent.ModuleID) {
		return collab.HotDisableResult{ModuleID: subagent.ModuleID}
	}
	m.withSched(func(st *schedState) {
		for pid := range st.parentEpoch {
			st.parentEpoch[pid]++
		}
		for pid := range st.runningByPar {
			st.parentEpoch[pid]++
		}
		for pid := range st.queueByPar {
			st.parentEpoch[pid]++
		}
		clear(st.runningByPar)
		clear(st.queueByPar)
		clear(st.runsByTask)
		clear(st.runBySession)
		clear(st.awaitSteps)
	})
	if m.svc == nil {
		return collab.HotDisableResult{ModuleID: subagent.ModuleID}
	}
	return m.svc.HotDisableModule(ctx, subagent.ModuleID)
}

// Enable 重新启用子智能体模块。
func (m *Module) Enable() {
	if m != nil && m.svc != nil {
		m.svc.EnableModule(subagent.ModuleID)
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
