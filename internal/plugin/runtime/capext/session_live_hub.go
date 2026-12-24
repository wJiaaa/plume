// session_live_hub.go 实现强类型会话实时运行态中心 SessionLiveHub 的核心状态机、每会话串行锁、
// 状态头差量同步（UpdateStatus / SyncStatusBatch）、新就绪观察者初态补发（SyncReadyObservers）与定时刷出/删除清理。
package capext

import (
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

const (
	// DefaultLiveDeltaInterval 是实时文本增量按会话节流合批的默认时间窗口（50ms）。
	DefaultLiveDeltaInterval = 50 * time.Millisecond
	// maxLiveTextDeltaBytes 限制单帧 TextDelta 原始字节数（32 KiB）：即便在 Go json.Marshal 6 倍转义
	// （如 <、>、& 展开为 \u003c）最坏情形下，整帧仍严格低于 256 KiB MaxPayloadBytes 上限。
	maxLiveTextDeltaBytes = 32 * 1024
)

// LiveStatusInput 描述单个会话当前由 UI 侧采集的不可变状态头输入。
type LiveStatusInput struct {
	Running      bool
	WaitingCount int
	Done         bool
	Active       bool
	StartedAtMs  int64
	FinishedAtMs int64
}

// ReadyLiveObserver 描述宿主当前已 Ready 且通过观察权限核验的会话实时流观察者快照。
type ReadyLiveObserver struct {
	PluginID    string
	InstGen     uint64
	Observe     pluginapi.StewardObserveScope
	AllowDrafts bool
}

// SessionLiveEmitFunc 向目标插件指定实例代际异步投递一帧强类型实时帧。
// 实现必须非阻塞、不冷启休眠插件且绝不回调 SessionLiveHub，防止锁序反转。
type SessionLiveEmitFunc func(pluginID string, instGen uint64, frame pluginapi.SessionLiveFrame, trustedOwner string)

type liveTimer interface {
	Stop() bool
}

type liveClock interface {
	Now() time.Time
	AfterFunc(d time.Duration, fn func()) liveTimer
}

type realLiveClock struct{}

func (realLiveClock) Now() time.Time { return time.Now() }
func (realLiveClock) AfterFunc(d time.Duration, fn func()) liveTimer {
	return time.AfterFunc(d, fn)
}

type liveSessionSlot struct {
	// emitMu 严格位于 h.mu 外层，仅串行化同一 sessionID 的 seq 递增与出站投递顺序。
	emitMu sync.Mutex
}

type liveSessionState struct {
	seq                    uint64
	turnID                 string
	stepIndex              int
	streamGen              uint64
	running                bool
	waitingCount           int
	done                   bool
	active                 bool
	startedAtMs            int64
	finishedAtMs           int64
	streaming              bool
	thinking               bool
	compacting             bool
	tools                  []pluginapi.LiveToolSlot
	toolsTotal             int
	retry                  *pluginapi.LiveRetryState
	deltaBuf               strings.Builder
	deltaTimer             liveTimer
	deltaGen               uint64
	headerDirtyForNonDraft bool
	hasStatus              bool
}

type pendingLiveEmit struct {
	frame              pluginapi.SessionLiveFrame
	includeNonDraftObs bool
}

// SessionLiveHub 管理全部会话的实时运行态快照、每会话单调 seq、50ms 文本增量合批与观察者有序分发。
// 内部仅操作不可变值，绝不触碰 UI 主线程状态，也绝不持锁访问 SQLite 或执行跨进程 RPC。
type SessionLiveHub struct {
	readyObservers func() []ReadyLiveObserver
	emit           SessionLiveEmitFunc
	interval       time.Duration
	clock          liveClock

	mu          sync.Mutex
	closed      bool
	ownerLookup func(ctx context.Context, sessionID string) string
	slots       map[string]*liveSessionSlot
	sessions    map[string]*liveSessionState
	lastBatch   map[string]LiveStatusInput
	seenReady   map[string]uint64
}

// NewSessionLiveHub 构造带默认 50ms 文本增量合批窗口的会话实时运行态中心。
func NewSessionLiveHub(readyObservers func() []ReadyLiveObserver, emit SessionLiveEmitFunc) *SessionLiveHub {
	return newSessionLiveHubWithClock(readyObservers, emit, DefaultLiveDeltaInterval, realLiveClock{})
}

func newSessionLiveHubWithClock(
	readyObservers func() []ReadyLiveObserver,
	emit SessionLiveEmitFunc,
	interval time.Duration,
	clock liveClock,
) *SessionLiveHub {
	if interval <= 0 {
		interval = DefaultLiveDeltaInterval
	}
	if clock == nil {
		clock = realLiveClock{}
	}
	return &SessionLiveHub{
		readyObservers: readyObservers,
		emit:           emit,
		interval:       interval,
		clock:          clock,
		slots:          make(map[string]*liveSessionSlot),
		sessions:       make(map[string]*liveSessionState),
		lastBatch:      make(map[string]LiveStatusInput),
		seenReady:      make(map[string]uint64),
	}
}

// SetSessionOwnerLookup 绑定持久化可信会话归属查询，供 observe="owned" 观察者按会话 owner 过滤投递。
func (h *SessionLiveHub) SetSessionOwnerLookup(fn func(ctx context.Context, sessionID string) string) {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.ownerLookup = fn
	h.mu.Unlock()
}

// Close 关闭实时中心，停止全部 50ms 节流定时器并清空内存态，之后所有调用均为安全 no-op。
func (h *SessionLiveHub) Close() {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.closed = true
	for _, st := range h.sessions {
		st.deltaGen++
		if st.deltaTimer != nil {
			st.deltaTimer.Stop()
			st.deltaTimer = nil
		}
		st.deltaBuf.Reset()
	}
	clear(h.sessions)
	clear(h.lastBatch)
	clear(h.seenReady)
	h.mu.Unlock()
}

// withSession 在单会话串行锁（slot.emitMu）与内部状态锁（h.mu）顺序下执行变更，并在释放 h.mu 后有序派发出站帧。
func (h *SessionLiveHub) withSession(sessionID string, mutate func(sid string, st *liveSessionState) []pendingLiveEmit) {
	sid := strings.TrimSpace(sessionID)
	if h == nil || sid == "" {
		return
	}
	slot, ok := h.slotFor(sid)
	if !ok {
		return
	}
	slot.emitMu.Lock()
	defer slot.emitMu.Unlock()

	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return
	}
	st := h.ensureSessionLocked(sid)
	emits := mutate(sid, st)
	h.mu.Unlock()

	h.dispatchEmits(sid, emits)
}

// UpdateStatus 更新单个会话的 UI 侧状态头，仅在状态实际变化时递增 seq 并广播最新状态头帧。
func (h *SessionLiveHub) UpdateStatus(sessionID string, status LiveStatusInput) {
	_ = h.updateStatus(sessionID, status)
}

func (h *SessionLiveHub) updateStatus(sessionID string, status LiveStatusInput) bool {
	status.WaitingCount = max(0, status.WaitingCount)
	emitted := false
	h.withSession(sessionID, func(sid string, st *liveSessionState) []pendingLiveEmit {
		if st.hasStatus &&
			st.running == status.Running &&
			st.waitingCount == status.WaitingCount &&
			st.done == status.Done &&
			st.active == status.Active &&
			st.startedAtMs == status.StartedAtMs &&
			st.finishedAtMs == status.FinishedAtMs {
			return nil
		}
		var emits []pendingLiveEmit
		if !status.Running && st.deltaBuf.Len() > 0 {
			emits = append(emits, h.drainDeltaLocked(sid, st)...)
		}
		st.running = status.Running
		st.waitingCount = status.WaitingCount
		st.done = status.Done
		st.active = status.Active
		st.startedAtMs = status.StartedAtMs
		st.finishedAtMs = status.FinishedAtMs
		if !status.Running {
			st.streaming = false
			st.thinking = false
			st.compacting = false
			st.tools = nil
			st.toolsTotal = 0
			st.retry = nil
		}
		st.hasStatus = true
		emitted = true
		return append(emits, pendingLiveEmit{
			frame:              h.nextHeaderFrameLocked(sid, st, false),
			includeNonDraftObs: true,
		})
	})
	return emitted
}

// SyncStatusBatch 将 UI 主线程新采样的全量状态映射与上次基线做差量比对，
// 对新增/变化会话广播最新状态头，对离开活跃集的会话调用 fallbackTimes 补齐时间戳后广播清零态。
func (h *SessionLiveHub) SyncStatusBatch(
	cur map[string]LiveStatusInput,
	fallbackTimes func(sessionID string) (startedAtMs, finishedAtMs int64),
) {
	_ = h.syncStatusBatchTracked(cur, fallbackTimes)
}

func (h *SessionLiveHub) syncStatusBatchTracked(
	cur map[string]LiveStatusInput,
	fallbackTimes func(sessionID string) (startedAtMs, finishedAtMs int64),
) map[string]struct{} {
	if h == nil {
		return nil
	}
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return nil
	}
	var changed []string
	nextBatch := make(map[string]LiveStatusInput, len(cur))
	for rawSID, st := range cur {
		sid := strings.TrimSpace(rawSID)
		if sid == "" {
			continue
		}
		st.WaitingCount = max(0, st.WaitingCount)
		nextBatch[sid] = st
		if prev, ok := h.lastBatch[sid]; !ok || prev != st {
			changed = append(changed, sid)
		}
	}
	for sid := range h.lastBatch {
		if _, ok := nextBatch[sid]; !ok {
			changed = append(changed, sid)
		}
	}
	h.lastBatch = nextBatch
	h.mu.Unlock()

	if len(changed) == 0 {
		return nil
	}
	slices.Sort(changed)
	emitted := make(map[string]struct{}, len(changed))
	for _, sid := range changed {
		st, ok := nextBatch[sid]
		if !ok && fallbackTimes != nil {
			st.StartedAtMs, st.FinishedAtMs = fallbackTimes(sid)
		}
		if h.updateStatus(sid, st) {
			emitted[sid] = struct{}{}
		}
	}
	return emitted
}

// SyncReadyObservers 检测新进入 Ready 态（含热重启换代）的 observe="all" 与 observe="owned" 观察者，
// 仅向这些新就绪实例按每会话单调 seq 屏障定向补发当前活跃/待审批/已完成会话的初始状态头（绝不携带 TextDelta）。
// 若提供了 snapshotFn，先按正常差量路径同步至全部已就绪观察者（避免静默吞掉已有观察者的状态变化），再向新就绪实例补发其余未广播会话。
func (h *SessionLiveHub) SyncReadyObservers(snapshotFn func() map[string]LiveStatusInput) {
	if h == nil || h.readyObservers == nil || h.emit == nil {
		return
	}
	obsList := h.readyObservers()

	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return
	}
	nextSeen := make(map[string]uint64, len(obsList))
	var newlyReady []ReadyLiveObserver
	for _, obs := range obsList {
		if obs.PluginID == "" || obs.InstGen == 0 {
			continue
		}
		nextSeen[obs.PluginID] = obs.InstGen
		if h.seenReady[obs.PluginID] != obs.InstGen {
			newlyReady = append(newlyReady, obs)
		}
	}
	h.seenReady = nextSeen
	h.mu.Unlock()

	if len(newlyReady) == 0 {
		return
	}
	var emittedByDiff map[string]struct{}
	if snapshotFn != nil {
		emittedByDiff = h.syncStatusBatchTracked(snapshotFn(), nil)
	}

	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return
	}
	sids := make([]string, 0, len(h.sessions))
	for sid, st := range h.sessions {
		if _, alreadySent := emittedByDiff[sid]; alreadySent {
			continue
		}
		if st.running || st.waitingCount > 0 || st.done || st.active || st.compacting || len(st.tools) > 0 {
			sids = append(sids, sid)
		}
	}
	h.mu.Unlock()

	slices.Sort(sids)
	needOwner := slices.ContainsFunc(newlyReady, func(obs ReadyLiveObserver) bool {
		return obs.Observe == pluginapi.StewardObserveOwned
	})
	for _, sid := range sids {
		owner := ""
		if needOwner {
			owner = h.resolveSessionOwner(sid)
		}
		slot, ok := h.slotFor(sid)
		if !ok {
			continue
		}
		slot.emitMu.Lock()
		h.mu.Lock()
		if h.closed {
			h.mu.Unlock()
			slot.emitMu.Unlock()
			return
		}
		st := h.sessions[sid]
		if st == nil {
			h.mu.Unlock()
			slot.emitMu.Unlock()
			continue
		}
		if st.seq == 0 {
			st.seq = 1
		}
		frame := h.buildFrameLocked(sid, st, false, "")
		h.mu.Unlock()

		for _, obs := range newlyReady {
			if obs.Observe == pluginapi.StewardObserveOwned && (owner == "" || !strings.EqualFold(owner, obs.PluginID)) {
				continue
			}
			h.emit(obs.PluginID, obs.InstGen, frame, owner)
		}
		slot.emitMu.Unlock()
	}
}

// DeleteSession 立即作废待发 50ms 定时器并清理全部每会话运行态，杜绝陈旧定时器复活已删除会话。
func (h *SessionLiveHub) DeleteSession(sessionID string) {
	sid := strings.TrimSpace(sessionID)
	if h == nil || sid == "" {
		return
	}
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return
	}
	slot := h.slots[sid]
	if slot == nil {
		delete(h.sessions, sid)
		delete(h.lastBatch, sid)
		h.mu.Unlock()
		return
	}
	h.mu.Unlock()

	slot.emitMu.Lock()
	h.mu.Lock()
	if st := h.sessions[sid]; st != nil {
		st.deltaGen++
		if st.deltaTimer != nil {
			st.deltaTimer.Stop()
			st.deltaTimer = nil
		}
		st.deltaBuf.Reset()
		delete(h.sessions, sid)
	}
	delete(h.lastBatch, sid)
	delete(h.slots, sid)
	h.mu.Unlock()
	slot.emitMu.Unlock()
}

func (h *SessionLiveHub) hasReadyDraftObservers() bool {
	if h == nil || h.readyObservers == nil {
		return false
	}
	for _, obs := range h.readyObservers() {
		if obs.AllowDrafts {
			return true
		}
	}
	return false
}

func (h *SessionLiveHub) resolveSessionOwner(sessionID string) string {
	h.mu.Lock()
	fn := h.ownerLookup
	h.mu.Unlock()
	if fn == nil || sessionID == "" {
		return ""
	}
	return strings.TrimSpace(fn(context.Background(), sessionID))
}

func (h *SessionLiveHub) slotFor(sid string) (*liveSessionSlot, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return nil, false
	}
	slot := h.slots[sid]
	if slot == nil {
		slot = &liveSessionSlot{}
		h.slots[sid] = slot
	}
	return slot, true
}

func (h *SessionLiveHub) ensureSessionLocked(sid string) *liveSessionState {
	st := h.sessions[sid]
	if st == nil {
		st = &liveSessionState{}
		h.sessions[sid] = st
	}
	return st
}
