// Package delivery 实现统一消息投递总线（Steer 步骤边界插话、FollowUp 排队、Background 聚合通知与 Idle 空闲作业抢占）。
// bus.go 维护每个会话的三态状态机（idle/running/background）及延迟确认式插话消费。
package delivery

import (
	"context"
	"sync"

	"plume/internal/core/session"
)

// SessionState 表示单个会话在投递总线上的活动态。
type SessionState string

const (
	// StateIdle 表示会话当前空闲，允许挂载可被用户输入抢占的后台空闲作业。
	StateIdle SessionState = "idle"
	// StateRunning 表示会话正在执行前台推演轮次。
	StateRunning SessionState = "running"
	// StateBackground 表示会话正在执行可抢占的后台空闲作业（如热缓存空闲压缩）。
	StateBackground SessionState = "background"
)

type sessionSlot struct {
	state      SessionState
	steered    []session.QueueItem
	turnGen    uint64
	idleGen    uint64
	idleCancel context.CancelFunc
	idleHooks  []func()
}

// Bus 统一协调每个会话的前台推演、步骤边界插话队列与可抢占后台空闲作业（如空闲压缩）。
type Bus struct {
	mu    sync.Mutex
	slots map[string]*sessionSlot
}

// NewBus 创建新的投递总线实例。
func NewBus() *Bus {
	return &Bus{slots: map[string]*sessionSlot{}}
}

func (b *Bus) slotLocked(sessionID string) *sessionSlot {
	s := b.slots[sessionID]
	if s == nil {
		s = &sessionSlot{state: StateIdle}
		b.slots[sessionID] = s
	}
	return s
}

// State 返回会话当前在总线上的运行状态。
func (b *Bus) State(sessionID string) SessionState {
	b.mu.Lock()
	defer b.mu.Unlock()
	if s := b.slots[sessionID]; s != nil {
		return s.state
	}
	return StateIdle
}

// BeginTurn 标记会话进入前台运行态，并立即抢占取消正在进行的后台空闲任务（如空闲压缩）。
// 返回带单调世代保护的结束回调，防止旧轮滞后结束将新轮状态误改回 StateIdle。
func (b *Bus) BeginTurn(sessionID string) func() {
	b.mu.Lock()
	s := b.slotLocked(sessionID)
	cancel := s.idleCancel
	s.idleCancel = nil
	s.turnGen++
	gen := s.turnGen
	s.state = StateRunning
	b.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	return func() { b.endTurnGen(sessionID, gen) }
}

// EndTurn 结束前台运行态并回到空闲，随后按注册顺序唤醒一次性空闲钩子（兼容无世代调用）。
func (b *Bus) EndTurn(sessionID string) {
	b.endTurnGen(sessionID, 0)
}

func (b *Bus) endTurnGen(sessionID string, gen uint64) {
	b.mu.Lock()
	s := b.slotLocked(sessionID)
	if gen != 0 && s.turnGen != gen {
		b.mu.Unlock()
		return
	}
	if s.state == StateRunning {
		s.state = StateIdle
	}
	hooks := s.idleHooks
	s.idleHooks = nil
	b.mu.Unlock()
	for _, fn := range hooks {
		if fn != nil {
			fn()
		}
	}
}

// CancelIdle 抢占取消指定会话正在运行的后台空闲作业（用于撤回、手动压缩或启动新轮前的同步防冲突）。
func (b *Bus) CancelIdle(sessionID string) {
	if sessionID == "" {
		return
	}
	b.mu.Lock()
	s := b.slots[sessionID]
	var cancel context.CancelFunc
	if s != nil {
		cancel = s.idleCancel
		s.idleCancel = nil
		s.idleHooks = nil
		if s.state == StateBackground {
			s.state = StateIdle
		}
	}
	b.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// AcquireIdleJob 仅在会话处于 StateIdle 时启动一个可被用户输入抢占的后台作业。
// 若会话正忙或已在跑后台作业，返回 nil, false；通过单调世代 idleGen 防止旧作业滞后 release 误清后续作业。
func (b *Bus) AcquireIdleJob(parent context.Context, sessionID string) (context.Context, func(), bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	s := b.slotLocked(sessionID)
	if s.state != StateIdle || len(s.steered) > 0 {
		return nil, nil, false
	}
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithCancel(parent)
	s.idleGen++
	gen := s.idleGen
	s.state = StateBackground
	s.idleCancel = cancel
	release := func() {
		cancel()
		var hooks []func()
		b.mu.Lock()
		if cur := b.slots[sessionID]; cur == s && cur.idleGen == gen {
			cur.idleCancel = nil
			if cur.state == StateBackground {
				cur.state = StateIdle
				hooks = cur.idleHooks
				cur.idleHooks = nil
			}
		}
		b.mu.Unlock()
		for _, fn := range hooks {
			if fn != nil {
				fn()
			}
		}
	}
	return ctx, release, true
}

// OnIdle 注册一个会话回到空闲态时执行的一次性回调；若当前已空闲立即执行。
func (b *Bus) OnIdle(sessionID string, fn func()) {
	b.OnIdleOrDefer(sessionID, fn, fn)
}

// OnIdleOrDefer 在持有总线锁时判定会话当前是否已空闲：
// 若已空闲，放锁后在调用者线程同步执行 syncFn；否则将 deferredFn 挂入等待队列，待会话回空闲时触发。
// 这样调用方无需维护额外共享布尔标志，彻底杜绝跨协程 DATA RACE。
func (b *Bus) OnIdleOrDefer(sessionID string, syncFn, deferredFn func()) {
	if syncFn == nil && deferredFn == nil {
		return
	}
	b.mu.Lock()
	s := b.slotLocked(sessionID)
	if s.state == StateIdle {
		b.mu.Unlock()
		if syncFn != nil {
			syncFn()
		}
		return
	}
	if deferredFn != nil {
		s.idleHooks = append(s.idleHooks, deferredFn)
	}
	b.mu.Unlock()
}

// PushSteered 将一条插话消息压入该会话的步骤边界插话队列末尾（并抢占任何后台空闲作业）。
func (b *Bus) PushSteered(sessionID string, item session.QueueItem) {
	item.Steered = true
	b.mu.Lock()
	s := b.slotLocked(sessionID)
	cancel := s.idleCancel
	s.idleCancel = nil
	if s.state == StateBackground {
		s.state = StateIdle
	}
	for i := range s.steered {
		if s.steered[i].ID == item.ID && item.ID != "" {
			s.steered[i] = item
			b.mu.Unlock()
			if cancel != nil {
				cancel()
			}
			return
		}
	}
	s.steered = append(s.steered, item)
	b.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// RemoveSteered 从内存插话队列移除指定项（用于用户手动删条或改回普通队列）。
func (b *Bus) RemoveSteered(sessionID, itemID string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	s := b.slots[sessionID]
	if s == nil {
		return false
	}
	for i := range s.steered {
		if s.steered[i].ID == itemID {
			s.steered = append(s.steered[:i], s.steered[i+1:]...)
			return true
		}
	}
	return false
}

// PeekSteered 查看队首待消费的插话项但不出队，同时返回 confirm 回调用于落库成功后再安全移除。
func (b *Bus) PeekSteered(sessionID string) (session.QueueItem, func(), bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	s := b.slots[sessionID]
	if s == nil || len(s.steered) == 0 {
		return session.QueueItem{}, nil, false
	}
	head := s.steered[0]
	confirm := func() {
		b.RemoveSteered(sessionID, head.ID)
	}
	return head, confirm, true
}

// ClearSteered 清空指定会话在投递总线中残留的全部未消费插话项（用于停机、中断与轮末洗白防重复投递）。
func (b *Bus) ClearSteered(sessionID string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if s := b.slots[sessionID]; s != nil {
		s.steered = nil
	}
}

// ForgetSession 释放指定会话在投递总线中的所有内存状态与后台取消器。
func (b *Bus) ForgetSession(sessionID string) {
	b.mu.Lock()
	s := b.slots[sessionID]
	delete(b.slots, sessionID)
	b.mu.Unlock()
	if s != nil && s.idleCancel != nil {
		s.idleCancel()
	}
}
