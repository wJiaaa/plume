// wake_hub.go 实现多会话协作的 400ms 三档聚批唤醒中枢、10 轮自动唤醒熔断以及停止保信/关闭结清生命周期控制。
// 核心入口：CollabHub（NewCollabHub、EnqueueReport/Letter/SpawnedReport、RecordHumanTurn、SetStopped、CancelSession、Close）。
package delivery

import (
	"sort"
	"strings"
	"sync"
	"time"
)

// CollabHubOptions 配置协作唤醒中枢的聚批窗口、可注入时钟/定时器与生命周期回调。
type CollabHubOptions struct {
	Window             time.Duration
	Clock              func() time.Time
	AfterFunc          func(d time.Duration, f func()) Timer
	Ledger             *LetterLedger
	OnWake             func(sessionID string, kind ReadyKind)
	OnAutoWakeLimitHit func(sessionID string)
	OnLetterHeld       func(sessionID string, letters []PeerLetter)
	OnLetterClosed     func(sessionID string, letters []PeerLetter)
}

type hubSlot struct {
	coalesce        []ReadyItem
	timer           Timer
	timerGen        uint64
	ready           []ReadyItem
	held            []ReadyItem
	stopped         bool
	closed          bool
	cancelGen       uint64
	autoWakeCount   int
	limitNotified   bool
	inFlight        int
	invalidItems    map[string]bool
	invalidChildren map[string]bool
}

// CollabHub 统一汇聚子任务回报、同级来信与派生汇报的 400ms 聚批唤醒、自动唤醒限流与边界消费。
type CollabHub struct {
	mu     sync.Mutex
	closed bool
	opts   CollabHubOptions
	slots  map[string]*hubSlot
}

// NewCollabHub 创建协作唤醒中枢；未指定的窗口、时钟与定时器默认使用 400ms 与标准库 time。
func NewCollabHub(opts CollabHubOptions) *CollabHub {
	if opts.Window <= 0 {
		opts.Window = BackgroundCoalesceWindow
	}
	if opts.Clock == nil {
		opts.Clock = time.Now
	}
	if opts.AfterFunc == nil {
		opts.AfterFunc = func(d time.Duration, f func()) Timer { return time.AfterFunc(d, f) }
	}
	return &CollabHub{opts: opts, slots: map[string]*hubSlot{}}
}

func (h *CollabHub) slotLocked(sessionID string) *hubSlot {
	s := h.slots[sessionID]
	if s == nil {
		s = &hubSlot{}
		h.slots[sessionID] = s
	}
	return s
}

func (h *CollabHub) armTimerLocked(sessionID string, s *hubSlot) {
	if s.timer != nil {
		return
	}
	s.timerGen++
	gen := s.timerGen
	s.timer = h.opts.AfterFunc(h.opts.Window, func() { h.flushCoalesce(sessionID, gen) })
}

func (h *CollabHub) stopTimerLocked(s *hubSlot) {
	s.timerGen++
	if s.timer != nil {
		s.timer.Stop()
		s.timer = nil
	}
}

// EnqueueReport 投递本会话派出的子任务/子智能体回报（ReadyOther），进入 400ms 聚批窗口且无视自动唤醒上限。
func (h *CollabHub) EnqueueReport(item ReportItem) {
	if h == nil || strings.TrimSpace(item.SessionID) == "" || (strings.TrimSpace(item.Summary) == "" && strings.TrimSpace(item.Title) == "") {
		return
	}
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return
	}
	s := h.slotLocked(item.SessionID)
	if s.stopped {
		h.mu.Unlock()
		return
	}
	if item.QueuedAt.IsZero() {
		item.QueuedAt = h.opts.Clock()
	}
	cp := item
	s.coalesce = append(s.coalesce, ReadyItem{Kind: ReadyOther, Report: &cp})
	h.armTimerLocked(item.SessionID, s)
	h.mu.Unlock()
}

// EnqueueLetter 投递同级会话来信（ReadyLetter）；若目标会话已停止则直接保信至 held 队列不丢失。
func (h *CollabHub) EnqueueLetter(letter PeerLetter) {
	if h == nil || strings.TrimSpace(letter.ToSessionID) == "" || strings.TrimSpace(letter.Text) == "" {
		return
	}
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return
	}
	if letter.SentAt.IsZero() {
		letter.SentAt = h.opts.Clock()
	}
	cp := letter
	s := h.slotLocked(letter.ToSessionID)
	if s.stopped {
		s.held = append(s.held, ReadyItem{Kind: ReadyLetter, Letter: &cp})
		h.mu.Unlock()
		h.notifyLettersHeld(letter.ToSessionID, []PeerLetter{cp}, "session_stopped")
		return
	}
	s.coalesce = append(s.coalesce, ReadyItem{Kind: ReadyLetter, Letter: &cp})
	h.armTimerLocked(letter.ToSessionID, s)
	h.mu.Unlock()
}

// EnqueueSpawnedReport 投递派生会话汇报（ReadySpawned）；stopped 或 Wake=false 时进入 held 队列而不触发唤醒。
func (h *CollabHub) EnqueueSpawnedReport(item SpawnedReportItem) {
	if h == nil || strings.TrimSpace(item.OriginID) == "" || (strings.TrimSpace(item.Body) == "" && strings.TrimSpace(item.Title) == "") {
		return
	}
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return
	}
	if item.QueuedAt.IsZero() {
		item.QueuedAt = h.opts.Clock()
	}
	cp := item
	s := h.slotLocked(item.OriginID)
	if s.stopped || !cp.Wake {
		s.held = append(s.held, ReadyItem{Kind: ReadySpawned, Spawned: &cp})
		h.mu.Unlock()
		return
	}
	s.coalesce = append(s.coalesce, ReadyItem{Kind: ReadySpawned, Spawned: &cp})
	h.armTimerLocked(item.OriginID, s)
	h.mu.Unlock()
}

func (h *CollabHub) flushCoalesce(sessionID string, gen uint64) {
	var (
		wakeKind    ReadyKind
		shouldWake  bool
		limitHit    bool
		heldLetters []PeerLetter
		heldReason  string
	)
	h.mu.Lock()
	s := h.slots[sessionID]
	if h.closed || s == nil || s.closed || s.timerGen != gen {
		h.mu.Unlock()
		return
	}
	s.timer = nil
	items := s.coalesce
	s.coalesce = nil
	if len(items) == 0 {
		h.mu.Unlock()
		return
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].Kind < items[j].Kind })

	if s.stopped {
		for _, it := range items {
			if it.Kind == ReadyOther {
				continue
			}
			s.held = append(s.held, it)
			if it.Kind == ReadyLetter && it.Letter != nil {
				heldLetters = append(heldLetters, *it.Letter)
			}
		}
		heldReason = "session_stopped"
		h.mu.Unlock()
		h.notifyLettersHeld(sessionID, heldLetters, heldReason)
		return
	}

	var others, autoItems []ReadyItem
	for _, it := range items {
		switch it.Kind {
		case ReadyOther:
			others = append(others, it)
		case ReadyLetter:
			autoItems = append(autoItems, it)
		case ReadySpawned:
			if it.Spawned != nil && it.Spawned.Wake {
				autoItems = append(autoItems, it)
			} else {
				s.held = append(s.held, it)
			}
		}
	}

	if len(others) > 0 {
		s.ready = append(s.ready, others...)
		shouldWake = true
		wakeKind = ReadyOther
	}
	if len(autoItems) > 0 {
		if s.autoWakeCount >= AutoWakeLimit {
			s.held = append(s.held, autoItems...)
			heldLetters = collectLetters(autoItems)
			heldReason = "auto_wake_limit"
			if !s.limitNotified {
				s.limitNotified = true
				limitHit = true
			}
		} else {
			s.ready = append(s.ready, autoItems...)
			if !shouldWake {
				shouldWake = true
				wakeKind = autoItems[0].Kind
			}
		}
	}
	onLimit, onWake := h.opts.OnAutoWakeLimitHit, h.opts.OnWake
	h.mu.Unlock()

	h.notifyLettersHeld(sessionID, heldLetters, heldReason)
	if limitHit && onLimit != nil {
		onLimit(sessionID)
	}
	if shouldWake && onWake != nil {
		onWake(sessionID, wakeKind)
	}
}

// RecordHumanTurn 在人类发送非 synthetic 消息后清零连续自动唤醒计数并重置熔断通知标记。
func (h *CollabHub) RecordHumanTurn(sessionID string) {
	if h == nil || sessionID == "" {
		return
	}
	h.mu.Lock()
	s := h.slotLocked(sessionID)
	s.autoWakeCount = 0
	s.limitNotified = false
	h.mu.Unlock()
}

// AutoWakeCount 返回指定会话当前累计的无人类介入连续自动唤醒次数。
func (h *CollabHub) AutoWakeCount(sessionID string) int {
	if h == nil || sessionID == "" {
		return 0
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if s := h.slots[sessionID]; s != nil {
		return s.autoWakeCount
	}
	return 0
}

// SetStopped 切换会话停止标记；置为 true 时按 CancelStopped 取消 ReadyOther 并保留来信/派生汇报至 held。
func (h *CollabHub) SetStopped(sessionID string, stopped bool) {
	if h == nil || sessionID == "" {
		return
	}
	if stopped {
		h.CancelSession(sessionID, CancelStopped)
		return
	}
	h.mu.Lock()
	if s := h.slots[sessionID]; s != nil {
		s.stopped = false
	}
	h.mu.Unlock()
}

// CancelSession 按指定模式取消会话在途投递：
// CancelStopped 丢弃 ReadyOther 但保留 ReadyLetter/ReadySpawned 至 held；
// CancelClosed 清空全部队列并回调将未读信结清为 LetterClosed。
func (h *CollabHub) CancelSession(sessionID string, mode CancelMode) {
	if h == nil || sessionID == "" {
		return
	}
	var heldLetters, closedLetters []PeerLetter
	h.mu.Lock()
	s := h.slots[sessionID]
	if mode == CancelStopped {
		if s == nil {
			s = h.slotLocked(sessionID)
		}
		s.stopped = true
		s.cancelGen++
		h.stopTimerLocked(s)
		moved := moveNonOtherToHeld(s)
		heldLetters = collectLetters(moved)
		h.mu.Unlock()
		h.notifyLettersHeld(sessionID, heldLetters, "session_stopped")
		return
	}
	if s != nil {
		s.closed = true
		s.cancelGen++
		h.stopTimerLocked(s)
		closedLetters = append(closedLetters, collectLetters(s.coalesce)...)
		closedLetters = append(closedLetters, collectLetters(s.ready)...)
		closedLetters = append(closedLetters, collectLetters(s.held)...)
		s.coalesce, s.ready, s.held = nil, nil, nil
		delete(h.slots, sessionID)
	}
	h.mu.Unlock()
	h.notifyLettersClosed(sessionID, closedLetters, "session_closed")
}

// ForgetSession 释放已删除或归档会话的全部队列状态并结清未读来信。
func (h *CollabHub) ForgetSession(sessionID string) { h.CancelSession(sessionID, CancelClosed) }

// Close 停止全部在途聚批定时器并阻止后续入队，避免进程或测试退出时资源泄漏。
func (h *CollabHub) Close() {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.closed = true
	for sid, s := range h.slots {
		s.closed = true
		h.stopTimerLocked(s)
		delete(h.slots, sid)
	}
	h.mu.Unlock()
}

func (h *CollabHub) notifyLettersHeld(sessionID string, letters []PeerLetter, reason string) {
	if len(letters) == 0 {
		return
	}
	h.mu.Lock()
	ledger, onHeld := h.opts.Ledger, h.opts.OnLetterHeld
	h.mu.Unlock()
	if ledger != nil {
		for _, l := range letters {
			ledger.SetFate(l.ID, LetterHeld, reason)
		}
	}
	if onHeld != nil {
		onHeld(sessionID, letters)
	}
}

func (h *CollabHub) notifyLettersClosed(sessionID string, letters []PeerLetter, reason string) {
	if len(letters) == 0 {
		return
	}
	h.mu.Lock()
	ledger, onClosed := h.opts.Ledger, h.opts.OnLetterClosed
	h.mu.Unlock()
	if ledger != nil {
		for _, l := range letters {
			ledger.SetFate(l.ID, LetterClosed, reason)
		}
	}
	if onClosed != nil {
		onClosed(sessionID, letters)
	}
}
