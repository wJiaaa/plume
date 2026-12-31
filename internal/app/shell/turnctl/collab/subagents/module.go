// module.go 定义原生子智能体 L3 编排模块 Module、配置项 Options、嵌入 delivery.TaskRecord 的运行态记录、
// 原生声明式角色注册（SetNativeDeclaredRoles）、热停用及串行调度辅助。
package subagents

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"sync/atomic"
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
	reg          atomic.Pointer[agent.Registry]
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
	m.reg.Store(reg)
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

func mergeActiveRunRecord(rec delivery.TaskRecord, item *queuedTask) delivery.TaskRecord {
	merged := rec.Clone()
	merged.ToolCallID = cmp.Or(merged.ToolCallID, item.ToolCallID)
	merged.Description = cmp.Or(merged.Description, item.Description)
	merged.Prompt = cmp.Or(merged.Prompt, item.Prompt)
	merged.CWD = cmp.Or(merged.CWD, item.CWD)
	merged.Model = cmp.Or(merged.Model, item.Model)
	merged.Thinking = cmp.Or(merged.Thinking, item.Thinking)
	return merged
}

func newActiveRun(item *queuedTask, rec delivery.TaskRecord) *activeRun {
	return &activeRun{
		TaskRecord: rec,
		Role:       item.Role.Clone(),
		Epoch:      item.Epoch,
		Guard:      subagent.NewCheckpointGuard(subagent.ClampTurnSteps(item.Role.CheckpointTurns)),
	}
}

func removeRunningSlotLocked(st *schedState, parentID, taskID string) {
	if idx := slices.Index(st.runningByPar[parentID], taskID); idx >= 0 {
		st.runningByPar[parentID] = slices.Delete(st.runningByPar[parentID], idx, idx+1)
	}
}

func clearRunLocked(st *schedState, run *activeRun) {
	if run == nil {
		return
	}
	if run.ChildSessionID != "" && st.runBySession[run.ChildSessionID] == run {
		delete(st.runBySession, run.ChildSessionID)
	}
	if st.runsByTask[run.ID] == run {
		delete(st.runsByTask, run.ID)
	}
}

func cleanupPreRunLocked(st *schedState, parentID, itemID, mergedID string, itemEpoch uint64, preRun *activeRun) {
	sameEpoch := st.parentEpoch[parentID] == itemEpoch
	if preRun != nil {
		ownedItem := st.runsByTask[itemID] == preRun
		if ownedItem {
			delete(st.runsByTask, itemID)
		}
		ownedMerged := mergedID != "" && st.runsByTask[mergedID] == preRun
		if ownedMerged {
			delete(st.runsByTask, mergedID)
		}
		if preRun.ChildSessionID != "" && st.runBySession[preRun.ChildSessionID] == preRun {
			delete(st.runBySession, preRun.ChildSessionID)
		}
		// BeginCancelAllForParent 推进 parentEpoch 时已清空旧 runningByPar；
		// 仅在同 epoch 且 preRun 仍实际占着映射归属时才释放槽位，杜绝误杀随后原地续跑的新 run。
		if sameEpoch && ownedItem {
			removeRunningSlotLocked(st, parentID, itemID)
		}
		if sameEpoch && ownedMerged && mergedID != itemID {
			removeRunningSlotLocked(st, parentID, mergedID)
		}
		return
	}
	if sameEpoch && st.runsByTask[itemID] == nil {
		removeRunningSlotLocked(st, parentID, itemID)
	}
}

// prepareActiveRunBeforeLaunch 在调用 Start/Launch 前在串行调度队列内清理旧脏 activeRun 并预注册新运行态，
// 确保快速子回合在 Launch/Start 返回前触发钩子或 HandleTurnFinished 时绝不误读旧 Cancelling 态。
func (m *Module) prepareActiveRunBeforeLaunch(item *queuedTask, childSID string) (*activeRun, bool) {
	var (
		run *activeRun
		ok  bool
	)
	m.withSched(func(st *schedState) {
		if st.parentEpoch[item.ParentSessionID] != item.Epoch {
			// BeginCancelAllForParent 递增 epoch 时已清空旧 runningByPar，此处绝不删可能属于新 epoch 续跑的槽位。
			return
		}
		if old := st.runsByTask[item.ID]; old != nil {
			clearRunLocked(st, old)
		}
		if childSID != "" {
			if old := st.runBySession[childSID]; old != nil {
				clearRunLocked(st, old)
			}
		}
		base := item.TaskRecord.Clone()
		if childSID != "" {
			base.ChildSessionID = childSID
		}
		run = newActiveRun(item, base)
		st.runsByTask[item.ID] = run
		if childSID != "" {
			st.runBySession[childSID] = run
		}
		ok = true
	})
	return run, ok
}

// releaseOwnedRun 仅在 preRun 仍归属当前调用（且同 epoch 才撤槽）时清理失败启动预注册态，防止误杀同名新续跑。
func (m *Module) releaseOwnedRun(item *queuedTask, preRun *activeRun) {
	if m == nil || item == nil {
		return
	}
	m.withSched(func(st *schedState) {
		cleanupPreRunLocked(st, item.ParentSessionID, item.ID, "", item.Epoch, preRun)
	})
}

type activeRunRegResult struct {
	registered         bool
	cancelling         bool
	cancelReason       string
	epochMismatch      bool
	shouldCancelOrphan bool
}

// registerActiveRun 在调度锁内校验 parentEpoch 与账本非终态后再绑定/刷新 activeRun，
// 防止父级取消或快速回合先行终结后反向写入僵尸运行态，且在已被新续跑接管时阻止旧退出路径误杀新任务。
func (m *Module) registerActiveRun(
	ctx context.Context,
	item *queuedTask,
	rec delivery.TaskRecord,
	preRun *activeRun,
) activeRunRegResult {
	merged := mergeActiveRunRecord(rec, item)
	var out activeRunRegResult
	m.withSched(func(st *schedState) {
		if st.parentEpoch[item.ParentSessionID] != item.Epoch {
			out.epochMismatch = true
			superseded := (st.runsByTask[merged.ID] != nil && st.runsByTask[merged.ID] != preRun) ||
				(merged.ChildSessionID != "" && st.runBySession[merged.ChildSessionID] != nil && st.runBySession[merged.ChildSessionID] != preRun)
			out.shouldCancelOrphan = !superseded
			cleanupPreRunLocked(st, item.ParentSessionID, item.ID, merged.ID, item.Epoch, preRun)
			return
		}
		if preRun != nil && st.runsByTask[item.ID] != preRun {
			// 预注册运行态已在 Start/Launch 期间被快速完成的 HandleTurnFinished 摘除，不再回写僵尸态。
			return
		}
		if m.svc != nil {
			if latest, found, gErr := m.svc.GetTask(ctx, collab.GetTaskRequest{TaskID: merged.ID}); gErr == nil && found {
				if latest.State.IsTerminal() {
					cleanupPreRunLocked(st, item.ParentSessionID, item.ID, merged.ID, item.Epoch, preRun)
					return
				}
				merged = mergeActiveRunRecord(latest, item)
			}
		}
		if merged.State.IsTerminal() {
			cleanupPreRunLocked(st, item.ParentSessionID, item.ID, merged.ID, item.Epoch, preRun)
			return
		}
		if merged.ID != item.ID {
			if idx := slices.Index(st.runningByPar[item.ParentSessionID], item.ID); idx >= 0 {
				st.runningByPar[item.ParentSessionID][idx] = merged.ID
			}
			if preRun != nil && st.runsByTask[item.ID] == preRun {
				delete(st.runsByTask, item.ID)
			}
		}
		run := preRun
		if run != nil {
			run.TaskRecord = merged
		} else {
			run = newActiveRun(item, merged)
		}
		st.runsByTask[merged.ID] = run
		if merged.ChildSessionID != "" {
			st.runBySession[merged.ChildSessionID] = run
		}
		out.registered = true
		out.cancelling = run.Cancelling
		out.cancelReason = run.CancelReason
	})
	return out
}

func (m *Module) finalizeLaunchedRun(
	ctx context.Context,
	item *queuedTask,
	rec delivery.TaskRecord,
	preRun *activeRun,
) (delivery.TaskRecord, error) {
	regRes := m.registerActiveRun(ctx, item, rec, preRun)
	if !regRes.registered {
		if regRes.epochMismatch {
			if regRes.shouldCancelOrphan && m.svc != nil {
				_, _ = m.svc.CancelTask(ctx, subagent.ModuleID, collab.CancelTaskRequest{
					TaskID: rec.ID, ParentSessionID: item.ParentSessionID,
					ChildSessionID: rec.ChildSessionID, StopSession: true, Reason: "parent_epoch_advanced",
				})
			}
			return delivery.TaskRecord{}, context.Canceled
		}
		if m.svc != nil {
			if latest, ok, _ := m.svc.GetTask(ctx, collab.GetTaskRequest{TaskID: rec.ID}); ok {
				return latest, nil
			}
		}
		return rec, nil
	}
	if regRes.cancelling && rec.ChildSessionID != "" && m.svc != nil {
		res, cErr := m.svc.CancelTask(ctx, subagent.ModuleID, collab.CancelTaskRequest{
			TaskID: rec.ID, ParentSessionID: item.ParentSessionID,
			ChildSessionID: rec.ChildSessionID, StopSession: true,
			Reason: cmp.Or(strings.TrimSpace(regRes.cancelReason), delivery.TaskStopAborted),
		})
		// 若单任务取消在无活跃轮次下当场收敛为终态，立即释放刚绑定的 Cancelling 运行态避免泄漏。
		if cErr == nil && (res.Task == nil || res.Task.State.IsTerminal()) {
			m.releaseCancellingRun(item.ParentSessionID, rec.ID)
		}
		if res.Task != nil && res.Task.ID != "" {
			return *res.Task, nil
		}
	}
	return rec, nil
}

func (m *Module) epochMatches(parentID string, want uint64) bool {
	var cur uint64
	m.withSched(func(st *schedState) { cur = st.parentEpoch[parentID] })
	return cur == want
}

func (m *Module) releaseRunningSlot(parentID, taskID string) {
	m.withSched(func(st *schedState) {
		removeRunningSlotLocked(st, parentID, taskID)
		if run := st.runsByTask[taskID]; run != nil {
			clearRunLocked(st, run)
		}
	})
}

// ReleaseCancelledRuns 释放批量暂停中已立即落入终态的旧取消中运行态，绝不误删随后原地续跑建立的新 activeRun。
func (m *Module) ReleaseCancelledRuns(parentID string, taskIDs []string) {
	pid := strings.TrimSpace(parentID)
	if m == nil || len(taskIDs) == 0 {
		return
	}
	for _, raw := range taskIDs {
		if tid := strings.TrimSpace(raw); tid != "" {
			m.releaseCancellingRun(pid, tid)
		}
	}
}

func (m *Module) releaseCancellingRun(parentID, taskID string) {
	m.withSched(func(st *schedState) {
		run := st.runsByTask[taskID]
		if run == nil || !run.Cancelling {
			return
		}
		removeRunningSlotLocked(st, cmp.Or(parentID, run.ParentSessionID), taskID)
		clearRunLocked(st, run)
	})
}

func (m *Module) releaseTerminalCancelledRuns(ctx context.Context, parentID string, targets []CancelledRunTarget) {
	if m == nil || m.svc == nil || len(targets) == 0 {
		return
	}
	for _, rt := range targets {
		if rt.TaskID == "" {
			continue
		}
		rec, ok, _ := m.svc.GetTask(ctx, collab.GetTaskRequest{TaskID: rt.TaskID})
		if !ok || rec.State.IsTerminal() {
			m.releaseCancellingRun(parentID, rt.TaskID)
		}
	}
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
