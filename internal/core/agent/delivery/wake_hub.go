// wake_hub.go 实现多会话协作的 400ms 三档聚批唤醒中枢、因果链级（Chain）10 轮自动唤醒熔断、
// 策略分流写穿提交（Submit）、重启保信恢复（Rehydrate）与停止保信/关闭结清生命周期控制。
// 核心入口：CollabHub（NewCollabHub、Submit、Rehydrate、EnqueueReport/Letter/SpawnedReport、SetStopped、CancelSession、Close）。
package delivery

import (
	"cmp"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"
)

const maxTrackedWakeChains = 512

// CollabHubOptions 配置协作唤醒中枢的聚批窗口、可注入时钟/定时器、账本/因果联动与唤醒回调。
type CollabHubOptions struct {
	Window             time.Duration
	Clock              func() time.Time
	AfterFunc          func(d time.Duration, f func()) Timer
	Ledger             *LetterLedger
	Tasks              *TaskLedger
	Causes             *CauseTracker
	OnWake             func(sessionID string, kind ReadyKind)
	OnAutoWakeLimitHit func(sessionID string)
}

type hubSlot struct {
	coalesce []ReadyItem
	timer    Timer
	timerGen uint64
	ready    []ReadyItem
	held     []ReadyItem
	stopped  bool
	closed   bool
}

type chainQuotaState struct {
	count    int
	notified map[string]bool
}

// CollabHub 统一汇聚子任务回报、同级来信与派生汇报的 400ms 聚批唤醒、因果链级自动唤醒限流与三段式边界消费。
type CollabHub struct {
	mu     sync.Mutex
	closed bool
	opts   CollabHubOptions
	slots  map[string]*hubSlot
	// inflight 登记已领取、尚未结清或归还的有底投递，防止同一条在途时又被补送一遍。
	inflight   map[string]bool
	chainWakes map[string]*chainQuotaState
	chainOrder []string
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
	return &CollabHub{
		opts:       opts,
		slots:      map[string]*hubSlot{},
		inflight:   map[string]bool{},
		chainWakes: map[string]*chainQuotaState{},
	}
}

func (h *CollabHub) now() time.Time {
	if h != nil && h.opts.Clock != nil {
		return h.opts.Clock()
	}
	return time.Now()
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

func (h *CollabHub) chainStateLocked(chainKey string) *chainQuotaState {
	st := h.chainWakes[chainKey]
	if st != nil {
		return st
	}
	st = &chainQuotaState{notified: map[string]bool{}}
	h.chainWakes[chainKey] = st
	h.chainOrder = append(h.chainOrder, chainKey)
	for len(h.chainOrder) > maxTrackedWakeChains {
		oldest := h.chainOrder[0]
		h.chainOrder = h.chainOrder[1:]
		delete(h.chainWakes, oldest)
	}
	return st
}

func (h *CollabHub) chainCountLocked(chainKey string) int {
	if st := h.chainWakes[chainKey]; st != nil {
		return st.count
	}
	return 0
}

func (h *CollabHub) incChainCountLocked(chainKey string) {
	h.chainStateLocked(chainKey).count++
}

func (h *CollabHub) decChainCountLocked(chainKey string) {
	if st := h.chainWakes[chainKey]; st != nil && st.count > 0 {
		st.count--
	}
}

func (h *CollabHub) markChainNotifiedLocked(chainKey, sessionID string) bool {
	st := h.chainStateLocked(chainKey)
	if st.notified[sessionID] {
		return false
	}
	st.notified[sessionID] = true
	return true
}

func batchWakeChain(sessionID string, items []ReadyItem) string {
	for _, it := range items {
		if it.Kind == ReadyLetter && it.Letter != nil {
			if ch := strings.TrimSpace(it.Letter.Chain); ch != "" {
				return ch
			}
		}
	}
	for _, it := range items {
		if it.Kind == ReadySpawned && it.Spawned != nil {
			if ch := strings.TrimSpace(it.Spawned.Chain); ch != "" {
				return ch
			}
		}
	}
	return "session:" + strings.TrimSpace(sessionID)
}

// Submit 按入站裁决结果执行「先写穿账本、后入调度」的跨会话来信提交：
//   - VerdictRefuse：仅写穿记录为 LetterRefused，绝不入 Hub 队列；
//   - VerdictAwait：仅写穿记录为 LetterAwaiting，物理不进 Hub ready/held 队列；
//   - VerdictQueue：写穿记录为 LetterQueued 成功后才进入 Hub 400ms 聚批队列；
//   - 当收件会话未决来信达到 200 封上限时，记录为 LetterRefused("inbox_full") 并返回 ErrRecipientInboxFull。
func (h *CollabHub) Submit(letter PeerLetter, verdict InboundVerdict, reason string) (LetterReceipt, error) {
	if h == nil {
		return LetterReceipt{}, errors.New("delivery: collab hub unavailable")
	}
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return LetterReceipt{}, ErrLedgerClosed
	}
	ledger := h.opts.Ledger
	if letter.SentAt.IsZero() {
		letter.SentAt = h.opts.Clock()
	}
	h.mu.Unlock()

	if ledger == nil {
		if verdict == VerdictQueue {
			h.EnqueueLetter(letter)
			return LetterReceipt{Letter: letter, Fate: LetterQueued, UpdatedAt: letter.SentAt}, nil
		}
		if verdict == VerdictAwait {
			return LetterReceipt{Letter: letter, Fate: LetterAwaiting, Reason: strings.TrimSpace(reason), UpdatedAt: letter.SentAt}, nil
		}
		return LetterReceipt{Letter: letter, Fate: LetterRefused, Reason: cmp.Or(strings.TrimSpace(reason), "refused_by_policy"), UpdatedAt: letter.SentAt}, nil
	}

	switch verdict {
	case VerdictRefuse:
		return ledger.Record(letter, LetterRefused, cmp.Or(strings.TrimSpace(reason), "refused_by_policy"))
	case VerdictAwait:
		rec, err := ledger.Record(letter, LetterAwaiting, cmp.Or(strings.TrimSpace(reason), "mode_parity"))
		if errors.Is(err, ErrRecipientInboxFull) {
			refRec, _ := ledger.Record(letter, LetterRefused, "inbox_full")
			return refRec, ErrRecipientInboxFull
		}
		return rec, err
	default:
		rec, err := ledger.Record(letter, LetterQueued, "")
		if errors.Is(err, ErrRecipientInboxFull) {
			refRec, _ := ledger.Record(letter, LetterRefused, "inbox_full")
			return refRec, ErrRecipientInboxFull
		}
		if err != nil {
			return LetterReceipt{}, err
		}
		h.EnqueueLetter(rec.Letter)
		return rec, nil
	}
}

// Rehydrate 在进程启动加载 letters.db 后，将收敛得到的 held 来信幂等装入各收件会话的 held 队列；
// 绝不进入 ready/coalesce 且绝不触发自动唤醒，待目标会话下次人类轮首 ClaimTurnStart 时注入。
func (h *CollabHub) Rehydrate(letters []PeerLetter) {
	if h == nil || len(letters) == 0 {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return
	}
	for _, letter := range letters {
		sid := strings.TrimSpace(letter.ToSessionID)
		if sid == "" || strings.TrimSpace(letter.Text) == "" {
			continue
		}
		s := h.slotLocked(sid)
		if s.closed {
			continue
		}
		dup := false
		if letter.ID != "" {
			for _, existing := range s.held {
				if existing.Kind == ReadyLetter && existing.Letter != nil && existing.Letter.ID == letter.ID {
					dup = true
					break
				}
			}
		}
		if dup {
			continue
		}
		cp := letter
		s.held = append(s.held, ReadyItem{Kind: ReadyLetter, Letter: &cp})
	}
}

// EnqueueReport 投递本会话派出的子任务/子智能体回报（ReadyOther），进入 400ms 聚批窗口。
// 有底的条目按 ID 去重；会话已停止时转入 held，不唤醒也不丢。用户本人点出来的答复不等窗口，立即投递。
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
	if item.QueuedAt.IsZero() {
		item.QueuedAt = h.opts.Clock()
	}
	cp := item
	ready := ReadyItem{Kind: ReadyOther, Report: &cp}
	if h.hasReportLocked(s, ready) {
		h.mu.Unlock()
		return
	}
	if s.stopped {
		if ready.survivesStop() {
			s.held = append(s.held, ready)
		}
		h.mu.Unlock()
		return
	}
	s.coalesce = append(s.coalesce, ready)
	if !item.ByPerson {
		h.armTimerLocked(item.SessionID, s)
		h.mu.Unlock()
		return
	}
	h.stopTimerLocked(s)
	gen := s.timerGen
	h.mu.Unlock()
	h.flushCoalesce(item.SessionID, gen)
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
		h.markLettersHeld([]PeerLetter{cp}, "session_stopped")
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
			if !it.survivesStop() {
				continue
			}
			s.held = append(s.held, it)
			if it.Kind == ReadyLetter && it.Letter != nil {
				heldLetters = append(heldLetters, *it.Letter)
			}
		}
		heldReason = "session_stopped"
		h.mu.Unlock()
		h.markLettersHeld(heldLetters, heldReason)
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
		chainKey := batchWakeChain(sessionID, autoItems)
		if h.chainCountLocked(chainKey) >= AutoWakeLimit {
			s.held = append(s.held, autoItems...)
			heldLetters = collectLetters(autoItems)
			heldReason = "chain_quota"
			limitHit = h.markChainNotifiedLocked(chainKey, sessionID)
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

	h.markLettersHeld(heldLetters, heldReason)
	if limitHit && onLimit != nil {
		onLimit(sessionID)
	}
	if shouldWake && onWake != nil {
		onWake(sessionID, wakeKind)
	}
}

// SetStopped 切换会话停止标记；置为 true 时按 CancelStopped 把不能丢的条目转入 held。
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
// CancelStopped 只丢弃没有账本保底的 ReadyOther，其余转入 held；
// CancelClosed 清空全部队列并将未决信结清为 LetterClosed。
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
		h.stopTimerLocked(s)
		moved := moveSurvivorsToHeld(s)
		heldLetters = collectLetters(moved)
		h.mu.Unlock()
		h.markLettersHeld(heldLetters, "session_stopped")
		return
	}
	if s != nil {
		s.closed = true
		h.stopTimerLocked(s)
		closedLetters = append(closedLetters, collectLetters(s.coalesce)...)
		closedLetters = append(closedLetters, collectLetters(s.ready)...)
		closedLetters = append(closedLetters, collectLetters(s.held)...)
		s.coalesce, s.ready, s.held = nil, nil, nil
		delete(h.slots, sessionID)
	}
	h.mu.Unlock()
	h.markLettersClosed(closedLetters, "session_closed")
}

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
	clear(h.inflight)
	clear(h.chainWakes)
	h.chainOrder = nil
	h.mu.Unlock()
}

func (h *CollabHub) markLettersHeld(letters []PeerLetter, reason string) {
	if len(letters) == 0 {
		return
	}
	h.mu.Lock()
	ledger := h.opts.Ledger
	h.mu.Unlock()
	if ledger != nil {
		for _, l := range letters {
			ledger.Transition(l.ID, LetterHeld, reason)
		}
	}
}

func (h *CollabHub) markLettersClosed(letters []PeerLetter, reason string) {
	if len(letters) == 0 {
		return
	}
	h.mu.Lock()
	ledger := h.opts.Ledger
	h.mu.Unlock()
	if ledger != nil {
		for _, l := range letters {
			ledger.Transition(l.ID, LetterClosed, reason)
		}
	}
}
