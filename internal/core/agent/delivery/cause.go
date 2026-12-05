// cause.go 追踪每个会话当前轮次的触发来源（TurnCause），实现防提权控制与等待自有后台任务返回时的来源继承。
// 核心入口：CauseTracker（SetCause、PromoteHuman、MarkWaitingOwnWork、ConsumeForWake、Clear、CanAutoSpawn）。
package delivery

import "sync"

// TurnCauseKind 标识触发一次会话推演轮次的根来源类型。
type TurnCauseKind string

const (
	// CauseHuman 表示由人类用户直接发送消息或步间插话触发的轮次，唯一具备自动派生权限。
	CauseHuman TurnCauseKind = "human"
	// CauseSteward 表示由后台守护/定时调度插件触发的轮次。
	CauseSteward TurnCauseKind = "steward"
	// CauseLaunch 表示派生顶层会话或子智能体启动时的首轮执行。
	CauseLaunch TurnCauseKind = "launch"
	// CausePeer 表示由同级会话互通来信唤醒的轮次。
	CausePeer TurnCauseKind = "peer"
	// CauseReport 表示由后台子任务或关联会话汇报唤醒的轮次。
	CauseReport TurnCauseKind = "report"
	// CauseRuntime 表示由宿主运行时内部机制或未知重启后恢复触发的轮次（绝不视为 human）。
	CauseRuntime TurnCauseKind = "runtime"
)

// TurnCause 描述单轮执行的触发来源与可选来源会话/插件标识。
type TurnCause struct {
	By       TurnCauseKind `json:"by"`
	SourceID string        `json:"sourceId,omitempty"`
	PluginID string        `json:"pluginId,omitempty"`
}

// IsZero 报告来源是否尚未赋值。
func (c TurnCause) IsZero() bool {
	return c.By == ""
}

// IsHuman 报告该轮是否由人类用户直接触发。
func (c TurnCause) IsHuman() bool {
	return c.By == CauseHuman
}

type causeSlot struct {
	current        TurnCause
	waitingOwnWork bool
	preserved      TurnCause
}

// CauseTracker 线程安全地维护每个会话的轮次触发来源及自有后台任务等待态。
// 进程重启或调用 Clear 后缺失记录绝不视为 CauseHuman，防止意外提权自动派生。
type CauseTracker struct {
	mu    sync.RWMutex
	slots map[string]*causeSlot
}

// NewCauseTracker 创建新的轮次来源追踪器。
func NewCauseTracker() *CauseTracker {
	return &CauseTracker{
		slots: map[string]*causeSlot{},
	}
}

func (t *CauseTracker) slotLocked(sessionID string) *causeSlot {
	s := t.slots[sessionID]
	if s == nil {
		s = &causeSlot{}
		t.slots[sessionID] = s
	}
	return s
}

// SetCause 记录指定会话当前轮次的触发来源。
// 传入零值 By 时会归一化为 CauseRuntime，确保未标明来源不会被误判为人类触发。
func (t *CauseTracker) SetCause(sessionID string, cause TurnCause) {
	if t == nil || sessionID == "" {
		return
	}
	if cause.By == "" {
		cause.By = CauseRuntime
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	s := t.slotLocked(sessionID)
	s.current = cause
	s.waitingOwnWork = false
	s.preserved = TurnCause{}
}

// Current 返回指定会话当前记录的轮次触发来源。
func (t *CauseTracker) Current(sessionID string) (TurnCause, bool) {
	if t == nil || sessionID == "" {
		return TurnCause{}, false
	}
	t.mu.RLock()
	defer t.mu.RUnlock()
	s := t.slots[sessionID]
	if s == nil || s.current.IsZero() {
		return TurnCause{}, false
	}
	return s.current, true
}

// PromoteHuman 在步骤边界收到人类插话时，将当前轮次升格为 CauseHuman。
// 若该会话同时已标记等待自有后台任务返回，则一并将继承来源升格为 CauseHuman。
func (t *CauseTracker) PromoteHuman(sessionID string) {
	if t == nil || sessionID == "" {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	s := t.slotLocked(sessionID)
	human := TurnCause{By: CauseHuman}
	s.current = human
	if s.waitingOwnWork {
		s.preserved = human
	}
}

// MarkWaitingOwnWork 标记该会话正在等待自己派出的后台任务返回，快照保留当前轮次来源供唤醒时沿用。
// 若当前没有有效来源（例如重启丢失），保留 CauseRuntime 而绝不伪造 CauseHuman。
func (t *CauseTracker) MarkWaitingOwnWork(sessionID string) {
	if t == nil || sessionID == "" {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	s := t.slotLocked(sessionID)
	s.waitingOwnWork = true
	if !s.current.IsZero() {
		s.preserved = s.current
	} else if s.preserved.IsZero() {
		s.preserved = TurnCause{By: CauseRuntime}
	}
}

// FinishTurn 在一轮结束时清除当前活动来源，但保留尚未消费的自有后台任务等待态。
func (t *CauseTracker) FinishTurn(sessionID string) {
	if t == nil || sessionID == "" {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	s := t.slots[sessionID]
	if s == nil {
		return
	}
	s.current = TurnCause{}
	if !s.waitingOwnWork {
		delete(t.slots, sessionID)
	}
}

// ConsumeForWake 在会话被唤醒开启新一轮时解析并设置生效来源：
// 当 fallback 为空、CauseReport 或 CauseRuntime（代表自有后台任务返回）且存在等待态时，沿用原 Cause 并消费等待标记；
// 对于 CausePeer/CauseSteward/CauseLaunch 等外部来源，严禁借用原 CauseHuman 提权；
// 若等待态不存在（含重启/Clear 后丢失），一律按 fallback（空则归一化为 CauseRuntime）落定，绝不视为 human。
func (t *CauseTracker) ConsumeForWake(sessionID string, fallback TurnCause) TurnCause {
	if fallback.By == "" {
		fallback.By = CauseRuntime
	}
	if t == nil || sessionID == "" {
		return fallback
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	s := t.slotLocked(sessionID)

	if fallback.By == CauseHuman {
		s.current = fallback
		if s.waitingOwnWork {
			s.preserved = fallback
		}
		return s.current
	}

	// 仅自有后台回报或通用运行时唤醒可继承 MarkWaitingOwnWork 保存的原来源。
	if (fallback.By == CauseReport || fallback.By == CauseRuntime) && s.waitingOwnWork {
		inherited := s.preserved
		if inherited.IsZero() {
			inherited = CauseRuntimeTurn()
		}
		s.waitingOwnWork = false
		s.preserved = TurnCause{}
		s.current = inherited
		return s.current
	}

	s.current = fallback
	return s.current
}

// Clear 清除指定会话的全部来源与等待态（用于会话关闭、重置或模拟重启丢失）；清除后不视为 CauseHuman。
func (t *CauseTracker) Clear(sessionID string) {
	if t == nil || sessionID == "" {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.slots, sessionID)
}

// CanAutoSpawn 报告指定会话当前是否允许触发自动派生（offer / user_asked / hand_off_to_session）。
// 仅当当前轮次明确为 CauseHuman 时返回 true，缺失或其它来源一律返回 false。
func (t *CauseTracker) CanAutoSpawn(sessionID string) bool {
	if t == nil || sessionID == "" {
		return false
	}
	t.mu.RLock()
	defer t.mu.RUnlock()
	s := t.slots[sessionID]
	return s != nil && s.current.By == CauseHuman
}

// CauseRuntimeTurn 返回默认的运行时触发来源。
func CauseRuntimeTurn() TurnCause {
	return TurnCause{By: CauseRuntime}
}
