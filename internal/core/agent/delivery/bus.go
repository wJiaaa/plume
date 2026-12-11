// Package delivery 实现统一消息投递总线（Steer 步骤边界插话、FollowUp 排队、Background 聚合通知与 Idle 空闲作业抢占）。
// bus.go 维护每个会话的三态状态机（idle/running/background）及延迟确认式插话消费。
package delivery

import (
	"context"
	"strings"
	"sync"
	"time"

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
	state       SessionState
	steered     []session.QueueItem
	turnGen     uint64
	idleGen     uint64
	idleCancel  context.CancelFunc
	idleHooks   []func()
	bgNotices   []SystemNotice
	bgCoalesce  []SystemNotice
	bgTimer     *time.Timer
	bgRetracted map[string]struct{}
}

// Bus 统一协调每个会话的前台推演、步骤边界插话队列、系统后台通知槽与可抢占后台空闲作业（如空闲压缩）。
type Bus struct {
	mu        sync.Mutex
	slots     map[string]*sessionSlot
	bgWindow  time.Duration
	onBgFlush func(sessionID string)
}

// NewBus 创建新的投递总线实例（默认启用 400ms 后台通知聚合窗口）。
func NewBus() *Bus {
	return &Bus{
		slots:    map[string]*sessionSlot{},
		bgWindow: BackgroundCoalesceWindow,
	}
}

// SetBackgroundCoalesceWindow 配置系统后台通知的聚合窗口时长（<=0 表示立即就绪，默认 400ms）。
func (b *Bus) SetBackgroundCoalesceWindow(d time.Duration) {
	if d < 0 {
		d = 0
	}
	b.mu.Lock()
	b.bgWindow = d
	b.mu.Unlock()
}

// SetBackgroundFlushHook 注册系统后台通知聚合就绪后的唤醒回调（通常接线到主线程调度器）。
func (b *Bus) SetBackgroundFlushHook(fn func(sessionID string)) {
	b.mu.Lock()
	b.onBgFlush = fn
	b.mu.Unlock()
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

// PushBackgroundNotice 将一条系统后台通知（按 sessionID+sourceID 键控幂等去重）压入后台通知槽。
// 若已配置聚合窗口则经 400ms 聚合窗口缓冲后再触发 onBgFlush；窗口内仍可被步骤边界立即 Drain 或被 Retract 撤回。
func (b *Bus) PushBackgroundNotice(n SystemNotice) {
	n.SessionID = strings.TrimSpace(n.SessionID)
	n.Payload = strings.TrimSpace(n.Payload)
	if n.SessionID == "" || n.Payload == "" {
		return
	}
	if n.SourceID == "" || n.Kind == "" {
		extractedID, extractedKind := ExtractBackgroundSourceID(n.Payload)
		if n.SourceID == "" {
			n.SourceID = extractedID
		}
		if n.Kind == "" {
			n.Kind = extractedKind
		}
	}
	if n.At.IsZero() {
		n.At = time.Now()
	}

	b.mu.Lock()
	s := b.slotLocked(n.SessionID)
	if n.SourceID != "" {
		if _, retracted := s.bgRetracted[n.SourceID]; retracted {
			b.mu.Unlock()
			return
		}
	}
	if b.bgWindow > 0 {
		s.bgCoalesce = upsertSystemNotice(s.bgCoalesce, n)
		if s.bgTimer == nil {
			sid := n.SessionID
			s.bgTimer = time.AfterFunc(b.bgWindow, func() { b.flushBackgroundCoalesce(sid) })
		}
		b.mu.Unlock()
		return
	}
	s.bgNotices = upsertSystemNotice(s.bgNotices, n)
	hook := b.onBgFlush
	b.mu.Unlock()
	if hook != nil {
		hook(n.SessionID)
	}
}

func (b *Bus) flushBackgroundCoalesce(sessionID string) {
	b.mu.Lock()
	s := b.slots[sessionID]
	if s == nil {
		b.mu.Unlock()
		return
	}
	s.bgTimer = nil
	if len(s.bgCoalesce) == 0 {
		b.mu.Unlock()
		return
	}
	for _, n := range s.bgCoalesce {
		if n.SourceID != "" {
			if _, retracted := s.bgRetracted[n.SourceID]; retracted {
				continue
			}
		}
		s.bgNotices = upsertSystemNotice(s.bgNotices, n)
	}
	s.bgCoalesce = nil
	hasReady := len(s.bgNotices) > 0
	hook := b.onBgFlush
	b.mu.Unlock()
	if hasReady && hook != nil {
		hook(sessionID)
	}
}

// RetractBackgroundNotice 按 (sessionID, sourceID) 撤回尚未被模型消费的后台系统通知（含聚合窗口内与已就绪队列），
// 并记入撤回集合以封死 bash_output 读取终态与子进程收尾回调之间的乱序竞态。
func (b *Bus) RetractBackgroundNotice(sessionID, sourceID string) bool {
	sid, src := strings.TrimSpace(sessionID), strings.TrimSpace(sourceID)
	if sid == "" || src == "" {
		return false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	s := b.slotLocked(sid)
	if s.bgRetracted == nil {
		s.bgRetracted = map[string]struct{}{}
	}
	s.bgRetracted[src] = struct{}{}
	var rmReady, rmCoalesce bool
	s.bgNotices, rmReady = removeSystemNotice(s.bgNotices, src)
	s.bgCoalesce, rmCoalesce = removeSystemNotice(s.bgCoalesce, src)
	if len(s.bgCoalesce) == 0 && s.bgTimer != nil {
		s.bgTimer.Stop()
		s.bgTimer = nil
	}
	return rmReady || rmCoalesce
}

// DrainBackgroundNotices 原子取出并清空指定会话的全部待消费系统后台通知（含尚未到期的聚合窗口批次）。
func (b *Bus) DrainBackgroundNotices(sessionID string) []SystemNotice {
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	s := b.slots[sid]
	if s == nil {
		return nil
	}
	if s.bgTimer != nil {
		s.bgTimer.Stop()
		s.bgTimer = nil
	}
	if len(s.bgNotices) == 0 && len(s.bgCoalesce) == 0 {
		return nil
	}
	out := make([]SystemNotice, 0, len(s.bgNotices)+len(s.bgCoalesce))
	for _, n := range s.bgNotices {
		out = upsertSystemNotice(out, n)
	}
	for _, n := range s.bgCoalesce {
		if n.SourceID != "" {
			if _, retracted := s.bgRetracted[n.SourceID]; retracted {
				continue
			}
		}
		out = upsertSystemNotice(out, n)
	}
	s.bgNotices = nil
	s.bgCoalesce = nil
	return out
}

// RestoreBackgroundNotices 在落库失败或外部引擎拒收插话时，将尚未被撤回的通知放回待消费槽队首。
func (b *Bus) RestoreBackgroundNotices(sessionID string, notices []SystemNotice) {
	sid := strings.TrimSpace(sessionID)
	if sid == "" || len(notices) == 0 {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	s := b.slotLocked(sid)
	var merged []SystemNotice
	for _, n := range notices {
		if n.SourceID != "" {
			if _, retracted := s.bgRetracted[n.SourceID]; retracted {
				continue
			}
		}
		merged = upsertSystemNotice(merged, n)
	}
	for _, existing := range s.bgNotices {
		merged = upsertSystemNotice(merged, existing)
	}
	s.bgNotices = merged
}

// PendingBackgroundNoticeCount 返回指定会话当前待消费的系统后台通知数（已就绪 + 聚合窗口内去重计数）。
func (b *Bus) PendingBackgroundNoticeCount(sessionID string) int {
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return 0
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	s := b.slots[sid]
	if s == nil || (len(s.bgNotices) == 0 && len(s.bgCoalesce) == 0) {
		return 0
	}
	seen := make(map[string]struct{}, len(s.bgNotices)+len(s.bgCoalesce))
	count := 0
	for _, list := range [][]SystemNotice{s.bgNotices, s.bgCoalesce} {
		for _, n := range list {
			if n.SourceID == "" {
				count++
				continue
			}
			if _, ok := seen[n.SourceID]; !ok {
				seen[n.SourceID] = struct{}{}
				count++
			}
		}
	}
	return count
}

// ClearBackgroundNotices 清空指定会话尚未消费的后台系统通知并停止聚合定时器。
func (b *Bus) ClearBackgroundNotices(sessionID string) {
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if s := b.slots[sid]; s != nil {
		if s.bgTimer != nil {
			s.bgTimer.Stop()
			s.bgTimer = nil
		}
		s.bgNotices = nil
		s.bgCoalesce = nil
	}
}

// ForgetSession 释放指定会话在投递总线中的所有内存状态、聚合定时器与后台取消器。
func (b *Bus) ForgetSession(sessionID string) {
	b.mu.Lock()
	s := b.slots[sessionID]
	delete(b.slots, sessionID)
	if s != nil && s.bgTimer != nil {
		s.bgTimer.Stop()
		s.bgTimer = nil
	}
	b.mu.Unlock()
	if s != nil && s.idleCancel != nil {
		s.idleCancel()
	}
}
