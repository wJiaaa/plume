// coordinator.go 将多会话协作所需的唤醒中枢、轮次来源、来信账本、派生汇报与子任务追踪收敛为高内聚协调器。
// 核心入口：Coordinator（NewCoordinator、Hub/Causes/Ledger/SpawnedReports/ChildTasks、RecordHumanTurnStart、PromoteHumanSteer、OnSessionStopped/Archived/Deleted、ForgetSession、Close）。
package delivery

import (
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// CoordinatorOptions 配置协作协调器的唤醒中枢选项与可选统一时钟。
// 若 Clock 非空，将自动同步注入给未单独指定时钟的 CollabHub、LetterLedger、SpawnedReportTracker 与 ChildTaskTracker；
// 若 Hub.Ledger 非空则复用外部账本实例，否则内部新建并绑定到 CollabHub。
type CoordinatorOptions struct {
	Hub   CollabHubOptions
	Clock func() time.Time
}

// Coordinator 是 L1 协作投递层的高内聚编排门面，统一持有并协调五个线程安全协作子组件：
// CollabHub（聚批唤醒）、CauseTracker（轮次防提权来源）、LetterLedger（互通来信回执账本）、
// SpawnedReportTracker（派生汇报 Linger 与兄弟聚批）及 ChildTaskTracker（父子任务生命周期）。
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
	childTasks     *ChildTaskTracker

	closeOnce sync.Once
	closed    atomic.Bool
}

// NewCoordinator 创建并装配完整的协作协调器，确保 CollabHub 与外部查询共享同一份 LetterLedger 实例。
func NewCoordinator(opts CoordinatorOptions) *Coordinator {
	ledger := opts.Hub.Ledger
	if ledger == nil {
		ledger = NewLetterLedger()
	}
	causes := NewCauseTracker()
	spawnedReports := NewSpawnedReportTracker()
	childTasks := NewChildTaskTracker()

	if opts.Clock != nil {
		ledger.SetClock(opts.Clock)
		spawnedReports.SetClock(opts.Clock)
		childTasks.SetClock(opts.Clock)
		if opts.Hub.Clock == nil {
			opts.Hub.Clock = opts.Clock
		}
	}

	hubOpts := opts.Hub
	hubOpts.Ledger = ledger

	return &Coordinator{
		hub:            NewCollabHub(hubOpts),
		causes:         causes,
		ledger:         ledger,
		spawnedReports: spawnedReports,
		childTasks:     childTasks,
	}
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

// PendingSummary 统计父会话当前仍在排队或运行中的子任务数量与简要标题列表，
// 直接实现 guard.PendingWaiters 契约而无需引入对 core/agent/guard 的依赖。
func (c *Coordinator) PendingSummary(parentID string) (int, string) {
	if c == nil || c.childTasks == nil {
		return 0, ""
	}
	return c.childTasks.PendingSummary(parentID)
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

// RecordHumanTurnStart 记录人类直接触发新一轮对话：设置 CauseHuman、解除停止态并清零连续自动唤醒计数。
func (c *Coordinator) RecordHumanTurnStart(sessionID string) {
	sid := strings.TrimSpace(sessionID)
	if c == nil || sid == "" || c.closed.Load() {
		return
	}
	if c.causes != nil {
		c.causes.SetCause(sid, TurnCause{By: CauseHuman})
	}
	if c.hub != nil {
		c.hub.SetStopped(sid, false)
		c.hub.RecordHumanTurn(sid)
	}
}

// PromoteHumanSteer 在人类于运行中发出插话或提升排队项为 Steer 时，将当前轮次升格为 CauseHuman 并复位自动唤醒计数。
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
		c.hub.RecordHumanTurn(sid)
	}
}

// EnsureTurnCauseForStart 在启动单轮前核对轮次触发源：若尚未预设非人类触发源，则按人类轮次记账。
func (c *Coordinator) EnsureTurnCauseForStart(sessionID string) {
	sid := strings.TrimSpace(sessionID)
	if c == nil || sid == "" || c.closed.Load() {
		return
	}
	if c.causes != nil {
		if cur, ok := c.causes.Current(sid); ok && !cur.IsHuman() {
			return
		}
	}
	c.RecordHumanTurnStart(sid)
}

// ConsumeBackgroundWakeCause 在后台任务、定时或汇报唤醒触发会话续跑时解析生效触发来源；
// 若 fallback 为零值则归一化为 CauseReport，仅自有等待态可继承原来源，绝不提权。
func (c *Coordinator) ConsumeBackgroundWakeCause(sessionID string, fallback TurnCause) TurnCause {
	if fallback.By == "" {
		fallback.By = CauseReport
	}
	sid := strings.TrimSpace(sessionID)
	if c == nil || sid == "" || c.causes == nil {
		return fallback
	}
	return c.causes.ConsumeForWake(sid, fallback)
}

// FinishTurn 在单轮结束时清除当前活动来源，保留等待自有后台任务返回时的继承快照。
func (c *Coordinator) FinishTurn(sessionID string) {
	sid := strings.TrimSpace(sessionID)
	if c == nil || sid == "" || c.causes == nil {
		return
	}
	c.causes.FinishTurn(sid)
}

// OnSessionStopped 在会话被用户停止时同步通知协作中枢保留来信/丢弃普通回报，并取消该父会话下全部未终结子任务。
func (c *Coordinator) OnSessionStopped(sessionID string) []ChildTask {
	sid := strings.TrimSpace(sessionID)
	if c == nil || sid == "" {
		return nil
	}
	if c.hub != nil {
		c.hub.SetStopped(sid, true)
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

// Close 幂等关停协作协调器，停止 CollabHub 全部在途聚批定时器并阻断后续写操作与回调绑定。
// 多次或并发调用均安全无副作用。
func (c *Coordinator) Close() {
	if c == nil {
		return
	}
	c.closeOnce.Do(func() {
		c.closed.Store(true)
		if c.hub != nil {
			c.hub.Close()
		}
	})
}
