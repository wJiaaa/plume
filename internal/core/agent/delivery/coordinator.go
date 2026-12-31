// coordinator.go 编排协作唤醒、轮次来源、来信回执、派生汇报与任务账本的会话生命周期。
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
// 若 Clock 非空，将自动同步注入给未单独指定时钟的 CollabHub、LetterLedger、SpawnedReportTracker 与 TaskLedger；
// 若 Hub.AfterFunc 非空，也将同步注入给 SpawnedReportTracker；
// 若 Hub.Ledger / Tasks 非空则复用外部实例，否则内部新建。
type CoordinatorOptions struct {
	Hub           CollabHubOptions
	Tasks         *TaskLedger
	Store         *session.Store
	ApprovalProbe ApprovalProbe
	Clock         func() time.Time
}

// Coordinator 是 L1 协作投递层的高内聚编排门面，统一持有并协调五个线程安全协作子组件：
// CollabHub（聚批唤醒与三段式边界投递）、CauseTracker（轮次防提权因果与已读集合）、LetterLedger（互通来信回执账本）、
// SpawnedReportTracker（派生汇报 CarryWake 与兄弟聚批）及 TaskLedger（宿主统一任务中心账本）。
//
// 并发契约：
//   - 五个子组件指针在 NewCoordinator 构造期一次性落定且永不变更，读取子组件句柄无锁并发安全；
//   - 各子组件内部各自维护互斥锁，Coordinator 自身不额外叠加外层大锁，杜绝跨组件回调重入导致的 ABBA 死锁；
//   - 关停状态由 closeOnce 与 atomic.Bool 共同保护，Close 幂等且可由任意协程安全并发调用；
//   - 跨包边界：Coordinator 直接通过 PendingSummary 满足 guard.PendingWaiters 契约，不反向依赖 core/agent/guard。
type Coordinator struct {
	hub            *CollabHub
	causes         *CauseTracker
	ledger         *LetterLedger
	spawnedReports *SpawnedReportTracker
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
	hubOpts.Tasks = tasks
	hubOpts.Causes = causes
	hub := NewCollabHub(hubOpts)
	spawnedReports.SetEnqueue(hub.EnqueueSpawnedReport)

	c := &Coordinator{
		hub:            hub,
		causes:         causes,
		ledger:         ledger,
		spawnedReports: spawnedReports,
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

// Tasks 返回宿主统一任务中心账本句柄；协调器为 nil 时返回 nil。
func (c *Coordinator) Tasks() *TaskLedger {
	if c == nil {
		return nil
	}
	return c.tasks
}

// PendingSummary 为等待守护提供托管子任务摘要，原生任务由外部引擎自行等待。
func (c *Coordinator) PendingSummary(parentID string) (int, string) {
	return c.Tasks().PendingSummary(parentID)
}

// PendingSummary 按登记顺序统计活跃托管任务（排除外部原生与已进入停止中的任务），最多列出三个标题。
func (l *TaskLedger) PendingSummary(parentID string) (int, string) {
	var labels []string
	count := 0
	for _, task := range l.ListForParent(parentID) {
		if !task.State.IsActive() || task.Stopping || task.IsProviderNative() {
			continue
		}
		count++
		if len(labels) < 3 {
			labels = append(labels, formatPendingTaskLabel(task))
		}
	}
	return count, strings.Join(labels, ", ")
}

// ActiveParentIDs 返回存在活跃托管子任务的全部父会话 ID。
func (c *Coordinator) ActiveParentIDs() map[string]struct{} {
	return c.Tasks().ActiveManagedParentIDs()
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
		c.resumeAfterHumanInput(sid)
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
		c.resumeAfterHumanInput(sid)
	}
}

// 队列项没有跨会话链令牌，真实人类输入开启新链时同步重置该会话的缺省额度。
func (c *Coordinator) resumeAfterHumanInput(sid string) {
	h := c.hub
	h.SetStopped(sid, false)
	h.mu.Lock()
	if quota := h.chainWakes[batchWakeChain(sid, nil)]; quota != nil {
		quota.count = 0
		clear(quota.notified)
	}
	h.mu.Unlock()
}

// TryQueueWake 为非人类队首预占一次自动唤醒额度，锁外启动，拒启时归还额度。
func (c *Coordinator) TryQueueWake(sessionID string, start func() bool) bool {
	h := c.Hub()
	if h == nil || start == nil {
		return false
	}
	key := batchWakeChain(sessionID, nil)
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return false
	}
	if s := h.slots[strings.TrimSpace(sessionID)]; s != nil && (s.stopped || s.closed) {
		h.mu.Unlock()
		return false
	}
	if h.chainCountLocked(key) >= AutoWakeLimit {
		notify := h.markChainNotifiedLocked(key, sessionID)
		onLimit := h.opts.OnAutoWakeLimitHit
		h.mu.Unlock()
		if notify && onLimit != nil {
			onLimit(sessionID)
		}
		return false
	}
	h.incChainCountLocked(key)
	h.mu.Unlock()

	if start() {
		return true
	}
	h.mu.Lock()
	h.decChainCountLocked(key)
	h.mu.Unlock()
	return false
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

// OnSessionTruncated 在父会话撤回或编辑截断时级联取消全部活跃任务，包括原生任务。
func (c *Coordinator) OnSessionTruncated(sessionID string) []TaskRecord {
	return c.Tasks().OnSessionTruncated(sessionID)
}

// OnSessionStopped 在会话被用户停止时通知协作中枢保留来信并丢弃普通回报；
// 托管子智能体的真实停跑与账本收敛由 L3 控制层先发取消再由回合收尾投影，L1 账本绝不抢先伪造终态。
func (c *Coordinator) OnSessionStopped(sessionID string) {
	sid := strings.TrimSpace(sessionID)
	if c == nil || sid == "" {
		return
	}
	if c.hub != nil {
		c.hub.SetStopped(sid, true)
	}
}

// OnSessionArchived 在会话归档时结清在途投递与未读来信（保留活跃任务自然收尾与历史记录，仅关闭自动唤醒）。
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

// OnSessionDeleted 在会话永久删除时原子级顺序清理全部五个协作组件中的会话状态。
func (c *Coordinator) OnSessionDeleted(sessionID string) []LetterReceipt {
	return c.ForgetSession(sessionID, "session_deleted")
}

// ForgetSession 释放指定会话在全部五个协作组件中的状态并结清发往该会话的未读来信。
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
	c.Tasks().OnSessionDeleted(sid)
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
