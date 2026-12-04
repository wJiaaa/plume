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
	StateIdle       SessionState = "idle"
	StateRunning    SessionState = "running"
	StateBackground SessionState = "background"
)

type sessionSlot struct {
	state      SessionState
	steered    []session.QueueItem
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
func (b *Bus) BeginTurn(sessionID string) {
	b.mu.Lock()
	s := b.slotLocked(sessionID)
	cancel := s.idleCancel
	s.idleCancel = nil
	s.state = StateRunning
	b.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// EndTurn 结束前台运行态并回到空闲，随后按注册顺序唤醒一次性空闲钩子。
func (b *Bus) EndTurn(sessionID string) {
	b.mu.Lock()
	s := b.slotLocked(sessionID)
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
	if fn == nil {
		return
	}
	b.mu.Lock()
	s := b.slotLocked(sessionID)
	if s.state == StateIdle {
		b.mu.Unlock()
		fn()
		return
	}
	s.idleHooks = append(s.idleHooks, fn)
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
