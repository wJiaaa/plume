// coordinator.go 将多会话协作所需的唤醒中枢、轮次来源、来信账本、派生汇报、子任务追踪与统一任务中心账本收敛为高内聚协调器。
// 核心入口：Coordinator（NewCoordinator、Hub/Causes/Ledger/SpawnedReports/ChildTasks/Tasks、SetStore、SetApprovalProbe、BeginTurn、FinishTurn、PromoteHumanSteer、OnSessionTruncated/Stopped/Archived/Deleted、ForgetSession、Close）。
package delivery

import (
	"cmp"
	"log"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"plume/internal/core/session"
)

// CoordinatorOptions 配置协作协调器的唤醒中枢选项、可选持久化任务账本、会话存储、审批探针与统一时钟。
// 若 Clock 非空，将自动同步注入给未单独指定时钟的 CollabHub、LetterLedger、SpawnedReportTracker、ChildTaskTracker 与 TaskLedger；
// 若 Hub.AfterFunc 非空，也将同步注入给 SpawnedReportTracker；
// 若 Hub.Ledger / Tasks 非空则复用外部实例，否则内部新建。
type CoordinatorOptions struct {
	Hub           CollabHubOptions
	Tasks         *TaskLedger
	Store         *session.Store
	ApprovalProbe ApprovalProbe
	Clock         func() time.Time
}

// Coordinator 是 L1 协作投递层的高内聚编排门面，统一持有并协调六个线程安全协作子组件：
// CollabHub（聚批唤醒与三段式边界投递）、CauseTracker（轮次防提权因果与已读集合）、LetterLedger（互通来信回执账本）、
// SpawnedReportTracker（派生汇报 CarryWake 与兄弟聚批）、ChildTaskTracker（父子任务生命周期）及 TaskLedger（宿主统一任务中心账本）。
//
// 并发契约：
//   - 六个子组件指针在 NewCoordinator 构造期一次性落定且永不变更，读取子组件句柄无锁并发安全；
//   - 各子组件内部各自维护互斥锁，Coordinator 自身不额外叠加外层大锁，杜绝跨组件回调重入导致的 ABBA 死锁；
//   - 关停状态由 closeOnce 与 atomic.Bool 共同保护，Close 幂等且可由任意协程安全并发调用；
//   - 跨包边界：Coordinator 直接通过 PendingSummary 满足 guard.PendingWaiters 契约，不反向依赖 core/agent/guard。
type Coordinator struct {
	hub            *CollabHub
	causes         *CauseTracker
	ledger         *LetterLedger
	spawnedReports *SpawnedReportTracker
	childTasks     *ChildTaskTracker
	tasks          *TaskLedger
	clock          func() time.Time
	store          atomic.Pointer[session.Store]

	closeOnce sync.Once
	closed    atomic.Bool
}

// NewCoordinator 创建并装配完整的协作协调器，确保 CollabHub 与外部查询共享同一份 LetterLedger、CauseTracker 与 TaskLedger 实例。
func NewCoordinator(opts CoordinatorOptions) *Coordinator {
	ledger := opts.Hub.Ledger
	if ledger == nil {
		ledger = NewLetterLedger()
	}
	causes := opts.Hub.Causes
	if causes == nil {
		causes = NewCauseTracker()
	}
	spawnedReports := NewSpawnedReportTracker()
	childTasks := NewChildTaskTracker()
	tasks := opts.Tasks
	if tasks == nil {
		tasks = NewTaskLedger()
	}

	clock := opts.Clock
	if clock == nil {
		clock = opts.Hub.Clock
	}
	if opts.Clock != nil {
		ledger.SetClock(opts.Clock)
		spawnedReports.SetClock(opts.Clock)
		childTasks.SetClock(opts.Clock)
		tasks.SetClock(opts.Clock)
		if opts.Hub.Clock == nil {
			opts.Hub.Clock = opts.Clock
		}
	}
	if opts.Hub.AfterFunc != nil {
		spawnedReports.SetAfterFunc(opts.Hub.AfterFunc)
	}
	if opts.ApprovalProbe != nil {
		spawnedReports.SetApprovalProbe(opts.ApprovalProbe)
	}

	hubOpts := opts.Hub
	hubOpts.Ledger = ledger
	hubOpts.Causes = causes
	hub := NewCollabHub(hubOpts)
	spawnedReports.SetEnqueue(hub.EnqueueSpawnedReport)

	c := &Coordinator{
		hub:            hub,
		causes:         causes,
		ledger:         ledger,
		spawnedReports: spawnedReports,
		childTasks:     childTasks,
		tasks:          tasks,
		clock:          clock,
	}
	if opts.Store != nil {
		c.store.Store(opts.Store)
	}
	return c
}

func (c *Coordinator) now() time.Time {
	if c != nil && c.clock != nil {
		return c.clock()
	}
	return time.Now()
}

// SetStore 动态绑定或更新会话持久化存储（并发安全），供宿主轮末 FinishTurn 读取派生元信息与校验来源工具调用。
func (c *Coordinator) SetStore(store *session.Store) {
	if c == nil {
		return
	}
	c.store.Store(store)
}

// SetApprovalProbe 动态绑定兄弟审批状态实时探针（直读 AgentRuntime.Approvals）。
func (c *Coordinator) SetApprovalProbe(probe ApprovalProbe) {
	if c == nil || c.spawnedReports == nil {
		return
	}
	c.spawnedReports.SetApprovalProbe(probe)
}

// Hub 返回协作唤醒中枢句柄；协调器为 nil 时返回 nil。
func (c *Coordinator) Hub() *CollabHub {
	if c == nil {
		return nil
	}
	return c.hub
}

// Causes 返回轮次触发来源追踪器句柄；协调器为 nil 时返回 nil。
func (c *Coordinator) Causes() *CauseTracker {
	if c == nil {
		return nil
	}
	return c.causes
}

// Ledger 返回会话互通来信回执账本句柄；协调器为 nil 时返回 nil。
func (c *Coordinator) Ledger() *LetterLedger {
	if c == nil {
		return nil
	}
	return c.ledger
}

// SpawnedReports 返回派生会话汇报追踪器句柄；协调器为 nil 时返回 nil。
func (c *Coordinator) SpawnedReports() *SpawnedReportTracker {
	if c == nil {
		return nil
	}
	return c.spawnedReports
}

// ChildTasks 返回父子协作任务追踪器句柄；协调器为 nil 时返回 nil。
func (c *Coordinator) ChildTasks() *ChildTaskTracker {
	if c == nil {
		return nil
	}
	return c.childTasks
}

// Tasks 返回宿主统一任务中心账本句柄；协调器为 nil 时返回 nil。
func (c *Coordinator) Tasks() *TaskLedger {
	if c == nil {
		return nil
	}
	return c.tasks
}

// PendingSummary 统计父会话当前仍在排队或运行中的托管子任务数量与简要标题列表（按任务 ID 去重，排除外部引擎原生子任务），
// 直接实现 guard.PendingWaiters 契约而无需引入对 core/agent/guard 的依赖。
func (c *Coordinator) PendingSummary(parentID string) (int, string) {
	pid := strings.TrimSpace(parentID)
	if c == nil || pid == "" {
		return 0, ""
	}
	seen := make(map[string]bool)
	var labels []string
	count := 0

	if c.childTasks != nil {
		for _, task := range c.childTasks.ListForParent(pid) {
			if task.Status.IsTerminal() {
				continue
			}
			seen[task.ID] = true
			count++
			if len(labels) < 3 {
				labels = append(labels, cmp.Or(strings.TrimSpace(task.Title), task.ID))
			}
		}
	}
	if c.tasks != nil {
		for _, task := range c.tasks.ListForParent(pid) {
			if !task.State.IsActive() || task.IsProviderNative() || seen[task.ID] {
				continue
			}
			seen[task.ID] = true
			count++
			if len(labels) < 3 {
				labels = append(labels, formatPendingTaskLabel(task))
			}
		}
	}
	if count == 0 {
		return 0, ""
	}
	return count, strings.Join(labels, ", ")
}

// ActiveParentIDs 一次性返回存在活跃托管子任务的全部父会话 ID 集合（含本地 ChildTasks 与非原生 TaskLedger）。
func (c *Coordinator) ActiveParentIDs() map[string]struct{} {
	if c == nil {
		return nil
	}
	parents := c.childTasks.ActiveParentIDs()
	for pid := range c.tasks.ActiveManagedParentIDs() {
		if parents == nil {
			parents = make(map[string]struct{})
		}
		parents[pid] = struct{}{}
	}
	return parents
}

func formatPendingTaskLabel(task TaskRecord) string {
	agent := strings.TrimSpace(task.Agent)
	desc := strings.TrimSpace(task.Description)
	if agent != "" && desc != "" {
		return "@" + strings.TrimPrefix(agent, "@") + " · " + desc
	}
	return cmp.Or(desc, agent, task.ID)
}

// IsClosed 报告协调器是否已调用过 Close 关停。
func (c *Coordinator) IsClosed() bool {
	if c == nil {
		return true
	}
	return c.closed.Load()
}

// SetHubCallbacks 线程安全地动态绑定协作唤醒中枢回调；协调器为 nil 或已关停时静默忽略。
func (c *Coordinator) SetHubCallbacks(cb CollabHubCallbacks) {
	if c == nil || c.closed.Load() || c.hub == nil {
		return
	}
	c.hub.SetCallbacks(cb)
}

// BeginTurn 在单轮通过启动守卫后绑定唯一 (sessionID, turnID) 与必填触发来源；
// 传入空 By 时强制归一化为 CauseRuntime，绝不默认提权为 CauseHuman。
// 当来源为 CauseHuman 时，自动签发全新因果链令牌并解除会话停止态。
func (c *Coordinator) BeginTurn(sessionID, turnID string, cause TurnCause) TurnCause {
	if cause.By == "" {
		cause.By = CauseRuntime
	}
	sid := strings.TrimSpace(sessionID)
	tid := strings.TrimSpace(turnID)
	if c == nil || sid == "" || c.closed.Load() {
		return cause
	}
	if c.causes != nil {
		cause = c.causes.Begin(sid, tid, cause)
	}
	if cause.By == CauseHuman && c.hub != nil {
		c.hub.SetStopped(sid, false)
	}
	return cause
}

// PromoteHumanSteer 在人类于运行中发出插话或提升排队项为 Steer 时，将当前活跃轮次升格为 CauseHuman、签发新链令牌并解除停止态。
func (c *Coordinator) PromoteHumanSteer(sessionID string) {
	sid := strings.TrimSpace(sessionID)
	if c == nil || sid == "" || c.closed.Load() {
		return
	}
	if c.causes != nil {
		c.causes.PromoteHuman(sid)
	}
	if c.hub != nil {
		c.hub.SetStopped(sid, false)
	}
}

// ApproveLetter 人工放行一封处于 LetterAwaiting 状态的跨会话来信（Trusted=true）并送入 CollabHub 调度。
func (c *Coordinator) ApproveLetter(letterID string) (PeerLetter, bool) {
	if c == nil || c.closed.Load() || c.ledger == nil {
		return PeerLetter{}, false
	}
	letter, ok := c.ledger.ApproveLetter(letterID)
	if !ok {
		return PeerLetter{}, false
	}
	if c.hub != nil {
		c.hub.EnqueueLetter(letter)
	}
	return letter, true
}

// RefuseLetter 人工拒收一封处于 LetterAwaiting 状态的跨会话来信。
func (c *Coordinator) RefuseLetter(letterID, reason string) bool {
	if c == nil || c.closed.Load() || c.ledger == nil {
		return false
	}
	return c.ledger.RefuseLetter(letterID, reason)
}

// RejudgeAwaiting 在会话切换权限档位或来信策略后，重判全部 awaiting 来信并将新放行项送入 CollabHub。
func (c *Coordinator) RejudgeAwaiting(sessionID string, policy InboundPolicy, toMode string) []PeerLetter {
	if c == nil || c.closed.Load() || c.ledger == nil {
		return nil
	}
	promoted := c.ledger.RejudgeAwaiting(sessionID, policy, toMode)
	if c.hub != nil {
		for _, letter := range promoted {
			c.hub.EnqueueLetter(letter)
		}
	}
	return promoted
}

// OnSessionTruncated 在父会话撤回或编辑截断时，级联取消 TaskLedger 与 ChildTaskTracker 下全部活跃任务。
func (c *Coordinator) OnSessionTruncated(sessionID string) []TaskRecord {
	sid := strings.TrimSpace(sessionID)
	if c == nil || sid == "" {
		return nil
	}
	if c.childTasks != nil {
		c.childTasks.CancelForParent(sid, TaskStopParentTruncated)
	}
	if c.tasks != nil {
		return c.tasks.OnSessionTruncated(sid)
	}
	return nil
}

// OnSessionStopped 在会话被用户停止时同步通知协作中枢保留来信/丢弃普通回报，并级联取消该父会话下全部活跃任务。
func (c *Coordinator) OnSessionStopped(sessionID string) []ChildTask {
	sid := strings.TrimSpace(sessionID)
	if c == nil || sid == "" {
		return nil
	}
	if c.hub != nil {
		c.hub.SetStopped(sid, true)
	}
	if c.tasks != nil {
		c.tasks.OnSessionStopped(sid)
	}
	if c.childTasks != nil {
		return c.childTasks.CancelByParentStop(sid)
	}
	return nil
}

// OnSessionArchived 在会话归档时结清协作中枢在途投递与来信账本中发往该会话的未读来信。
func (c *Coordinator) OnSessionArchived(sessionID string) []LetterReceipt {
	sid := strings.TrimSpace(sessionID)
	if c == nil || sid == "" {
		return nil
	}
	if c.hub != nil {
		c.hub.CancelSession(sid, CancelClosed)
	}
	if c.ledger != nil {
		return c.ledger.CloseForSession(sid, "session_archived")
	}
	return nil
}

// OnSessionDeleted 在会话永久删除时原子级顺序清理全部六个协作组件中的会话状态。
func (c *Coordinator) OnSessionDeleted(sessionID string) []LetterReceipt {
	return c.ForgetSession(sessionID, "session_deleted")
}

// ForgetSession 释放指定会话在全部六个协作组件中的状态并结清发往该会话的未读来信。
// reason 为空时默认使用 "session_closed"。
func (c *Coordinator) ForgetSession(sessionID, reason string) []LetterReceipt {
	sid := strings.TrimSpace(sessionID)
	if c == nil || sid == "" {
		return nil
	}
	if strings.TrimSpace(reason) == "" {
		reason = "session_closed"
	}
	if c.hub != nil {
		c.hub.CancelSession(sid, CancelClosed)
	}
	var closed []LetterReceipt
	if c.ledger != nil {
		closed = c.ledger.CloseForSession(sid, reason)
	}
	if c.tasks != nil {
		c.tasks.OnSessionDeleted(sid)
	}
	if c.childTasks != nil {
		c.childTasks.ForgetSession(sid)
	}
	if c.causes != nil {
		c.causes.Clear(sid)
	}
	if c.spawnedReports != nil {
		c.spawnedReports.ForgetSession(sid)
	}
	return closed
}

// Close 幂等关停协作协调器，停止 CollabHub 与 SpawnedReportTracker 在途定时器、排空并关闭持久化 TaskLedger，并阻断后续写操作与回调绑定。
// 多次或并发调用均安全无副作用。
func (c *Coordinator) Close() {
	if c == nil {
		return
	}
	c.closeOnce.Do(func() {
		c.closed.Store(true)
		if c.spawnedReports != nil {
			c.spawnedReports.Close()
		}
		if c.hub != nil {
			c.hub.Close()
		}
		if c.ledger != nil {
			if err := c.ledger.Close(); err != nil {
				log.Printf("plume: close letter ledger failed: %v", err)
			}
		}
		if c.tasks != nil {
			if err := c.tasks.Close(); err != nil {
				log.Printf("plume: close task ledger failed: %v", err)
			}
		}
	})
}
