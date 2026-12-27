// session_turn_anchor.go 定义发送消息后活跃回合单行最小高锚定状态、视口级触发原语、流式回复播尾交接门控与主线程零锁流式拼接缓冲。
package state

import (
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
)

// TranscriptTurnAnchor 保存发送人类消息后当前回合的最小高锚定态（仅在主线程读写）。
// 通过把最新回合包成单一 MinHeight=targetSpace 列表行，使流式未满屏期间高度恒定零抖动、
// 超出目标净高后直接由列表原生 FollowEnd 平滑跟底，无需额外留白行或每帧反推补丁。
type TranscriptTurnAnchor struct {
	// MsgID 为当前锚定的用户消息 ID（<=0 表示未激活）。
	MsgID int
	// MinHeight 为当前锚定回合容器的最小高度（DIP），未冻结时等于目标净高，用户上滚冻结后随滚离裁切归零。
	MinHeight float32
	// PendingScroll 标记发送瞬间待消费的一次推顶定位/滑行请求。
	PendingScroll bool
	// FromHistoryWindow 标记发送时视口位于历史分窗，需直接切回最新并定位而非跨窗长滑。
	FromHistoryWindow bool
	// Gliding 标记发送后的视口平滑上推滑行正在进行中。
	Gliding bool
	// GlideEndAt 为本次平滑上推滑行的预计截止时间。
	GlideEndAt time.Time
	// Frozen 标记用户手动上滚接管后冻结锚定，仅随上滚裁掉视口外多余高度。
	Frozen bool
}

// ClearTurnAnchor 清空当前视口的回合最小高锚定态。
func (vp *TranscriptViewport) ClearTurnAnchor() {
	if vp == nil {
		return
	}
	vp.TurnAnchor = TranscriptTurnAnchor{}
}

// IsAtBottom 报告视口当前是否停在最末窗口的真实底端（含尚未撑满一屏的短会话且无残余 Slack），
// 供底部交付卡区分「贴底向上张开」与「离底原地展开」。
// 因为 ui.List.AtEnd 读取的是延迟至下一帧 beforeLayout 刷新的信号，所以优先以 ScrollState 实时几何位置为第一事实源。
func (vp *TranscriptViewport) IsAtBottom() bool {
	if vp == nil || vp.ListEl == nil || !vp.ListEl.Valid() {
		return false
	}
	if vp.Returning || vp.Window.HasLater(vp.WindowTotalTurns) || vp.Slack > 0.5 {
		return false
	}
	if vp.ScrollState != nil {
		curY := ui.Untrack(vp.ScrollState.Y)
		curMax := ui.Untrack(vp.ScrollState.MaxY)
		return curMax <= 0.5 || curMax-curY <= 2
	}
	return ui.Untrack(vp.ListEl.AtEnd)
}

// ToggleBottomCardViewport 协调最末端交付卡展开/收起时的视口锚定策略：
// 滚动条已在底端时清掉旧 Hold 交由原生 FollowEnd 保持底缘钉底（向上张开并在收起时对称回落），无需手动再滚；
// 滚动条已离开底端时回退至 HoldTranscript 原地锚定，保持当前阅读位置不变。
func (vp *TranscriptViewport) ToggleBottomCardViewport(now time.Time, shrinking float32) {
	if vp == nil {
		return
	}
	if !vp.IsAtBottom() {
		vp.HoldTranscript(now, shrinking)
		return
	}
	vp.HoldUntil, vp.SlackHoldUntil, vp.Slack = time.Time{}, time.Time{}, 0
	if vp.ListEl != nil && vp.ListEl.Valid() {
		vp.ListEl.ScrollToEnd()
	}
}

// ToggleBottomCardViewportFor 按目标窗格协调最末端交付卡展开/收起时的视口锚定策略。
func (a *App) ToggleBottomCardViewportFor(cp *ChatPane, view *SessionView, now time.Time, shrinking float32) {
	if vp := a.TranscriptViewportFor(cp, view); vp != nil {
		vp.ToggleBottomCardViewport(now, shrinking)
	}
}

// AnchorSentMessage 在发送人类消息或运行中插话后激活本回合最小高锚定：
// 若当前位于历史分窗则切回最新窗口，清空瞬态跳转与旧 Slack，等待转录快照触发平滑上推与气泡落位弹出。
func (vp *TranscriptViewport) AnchorSentMessage(msgID int) {
	if vp == nil {
		return
	}
	if msgID <= 0 {
		vp.ResetToLatest()
		return
	}
	wasHistoryWindow := vp.Window.End > 0
	if wasHistoryWindow {
		vp.Window.End = 0
		vp.Window.Size = 0
	}
	vp.PendingJumpMsgID, vp.PendingAnchorKey, vp.PendingScrollToEnd = 0, "", false
	vp.JumpFlashMsgID = 0
	vp.Returning, vp.Slack, vp.ContentBelowView = false, 0, 0
	vp.SetUnreadWhileAway(0)
	vp.HoldUntil, vp.SlackHoldUntil = time.Time{}, time.Time{}
	vp.TurnAnchor = TranscriptTurnAnchor{
		MsgID:             msgID,
		PendingScroll:     true,
		FromHistoryWindow: wasHistoryWindow,
	}
}

// TriggerJumpFlash 登记一次历史跳转焦点闪光事件，通知对话流视口在目标气泡上播放外光环收光。
func (vp *TranscriptViewport) TriggerJumpFlash(msgID int) {
	if vp == nil || msgID <= 0 {
		return
	}
	vp.JumpFlashMsgID = msgID
	vp.JumpFlashGen++
	if vp.OnJumpFlash != nil {
		vp.OnJumpFlash(msgID, vp.JumpFlashGen)
	}
}

// AnchorSentMessage 在主视口激活指定用户消息的回合最小高锚定。
func (v *SessionView) AnchorSentMessage(msgID int) {
	if v == nil {
		return
	}
	v.TranscriptViewport.AnchorSentMessage(msgID)
}

// AnchorTranscriptToSentMessageForSession 同时为主视口与同会话独立窗口激活发送消息的回合最小高锚定。
func (a *App) AnchorTranscriptToSentMessageForSession(view *SessionView, msgID int) {
	if view == nil {
		return
	}
	view.TranscriptViewport.AnchorSentMessage(msgID)
	if a != nil && view.Id != "" && a.SessionWindows != nil {
		if sw := a.SessionWindows[view.Id]; sw != nil {
			sw.Viewport.AnchorSentMessage(msgID)
		}
	}
}

// ReplyRevealGate 追踪一条助手回复在前台可见流式视图中的播完状态与一次性交接等待者。
// 所有字段仅在 UI 主线程读写，避免 L1 引擎与 L3 渲染层之间引入互斥锁或跨层耦合。
type ReplyRevealGate struct {
	LiveMounts  int
	EverMounted bool
	Settled     bool
	FastTail    bool
	waiters     []func()
}

// RevealPumpState 记录会话在上一条回复播尾期间暂缓自动出队的代次与兜底定时器取消句柄。
type RevealPumpState struct {
	Pending     bool
	Gen         uint64
	CancelTimer func()
}

// HasAtEndTranscript 报告目标会话当前是否在主窗格或独立会话窗挂载了停在末尾的对话流列表，
// 用于识别刚收到首字、尚未经历下一帧渲染挂载的活跃流式回复。
func (a *App) HasAtEndTranscript(view *SessionView) bool {
	if view == nil {
		return false
	}
	if viewportAtEndLive(&view.TranscriptViewport) {
		return true
	}
	if a != nil && view.Id != "" && a.SessionWindows != nil {
		if sw := a.SessionWindows[view.Id]; sw != nil && viewportAtEndLive(&sw.Viewport) {
			return true
		}
	}
	return false
}

func viewportAtEndLive(vp *TranscriptViewport) bool {
	if vp == nil || vp.ListEl == nil {
		return false
	}
	// 因为本方法可能在非响应式主线程回调（如 Dispatch）中调用，所以必须用 ui.Untrack 读取列表与滚动信号。
	if ui.Untrack(vp.ListEl.AtEnd) {
		return true
	}
	return vp.ScrollState == nil || ui.Untrack(vp.ScrollState.MaxY) <= 1
}

// ReleasePendingRevealWaiters 在对话流列表卸载时释放仍在等待首帧挂载的播尾等待者，
// 避免用户在回复首帧渲染前就切走会话时交互卡干等兜底超时。
func (v *SessionView) ReleasePendingRevealWaiters(post func(func())) {
	if v == nil {
		return
	}
	for i := len(v.Messages) - 1; i >= 0; i-- {
		m := v.Messages[i]
		if m == nil {
			continue
		}
		if m.Mine {
			break
		}
		if m.RevealGate.LiveMounts <= 0 {
			m.notifyRevealWaiters(post)
		}
	}
}

// AcquireLiveRevealMount 在前台流式回复组件挂载时登记活跃引用计数。
func (m *ChatMessage) AcquireLiveRevealMount() {
	if m == nil {
		return
	}
	m.RevealGate.EverMounted = true
	m.RevealGate.LiveMounts++
}

// ReleaseLiveRevealMount 在前台流式回复组件卸载时递减计数；当全部挂载退出时立即唤醒等待交接的回调。
func (m *ChatMessage) ReleaseLiveRevealMount(post func(func())) {
	if m == nil {
		return
	}
	if m.RevealGate.LiveMounts > 0 {
		m.RevealGate.LiveMounts--
	}
	if m.RevealGate.LiveMounts == 0 {
		m.notifyRevealWaiters(post)
	}
}

// SetLiveRevealSettled 更新前台显影完成态；转为已完成时通过 post 异步释放所有交接等待者，避免同步触发 OwnedWrites。
func (m *ChatMessage) SetLiveRevealSettled(settled bool, post func(func())) {
	if m == nil {
		return
	}
	m.RevealGate.Settled = settled
	if settled {
		m.notifyRevealWaiters(post)
	}
}

// NeedsRevealHandoff 报告该回复是否正在前台播尾，或已写入非空正文并正等待停底活跃对话流的首帧挂载。
func (m *ChatMessage) NeedsRevealHandoff(reduced, atEndTranscript bool) bool {
	if m == nil || reduced || strings.TrimSpace(m.Text) == "" {
		return false
	}
	if m.RevealGate.LiveMounts > 0 {
		return !m.RevealGate.Settled || m.Pace != nil || m.RevealedPrefix < len(m.Text)
	}
	// 刚收到首字但尚未经历下一帧渲染挂载的活跃流式回复同样需等待首帧挂载完成快收尾，
	// 已挂载后被卸载（EverMounted==true）或后台/滚离底部视图（!atEndTranscript）则直接放行。
	return atEndTranscript && !m.RevealGate.EverMounted && (!m.Done || m.Pace != nil) && !m.RevealGate.Settled && m.RevealedPrefix == 0
}

// ArmFastTailReveal 标记本条回复进入快收尾交接模式并同步开启现有 StreamPace 的快收尾窗口。
func (m *ChatMessage) ArmFastTailReveal() {
	if m == nil {
		return
	}
	m.RevealGate.FastTail = true
	if m.Pace != nil {
		m.Pace.EnableFastTail()
	}
}

// AddRevealWaiter 登记一个主线程一次性播完回调；若已显影完毕或不再处于活跃/待首帧快收尾态则立即触发。
func (m *ChatMessage) AddRevealWaiter(fn func()) {
	if m == nil || fn == nil {
		return
	}
	settled := m.RevealGate.Settled && m.Pace == nil && m.RevealedPrefix >= len(m.Text)
	awaitingFirstMount := !m.RevealGate.EverMounted && m.RevealGate.FastTail && (!m.Done || m.Pace != nil)
	if settled || (m.RevealGate.LiveMounts <= 0 && !awaitingFirstMount) {
		fn()
		return
	}
	m.RevealGate.waiters = append(m.RevealGate.waiters, fn)
}

// FlushReveal 立即把残留的流式播放进度刷到全文末尾并释放等待者，防止强制切轮时出现双回复并发打字。
func (m *ChatMessage) FlushReveal() {
	if m == nil {
		return
	}
	m.Pace = nil
	if len(m.Text) > m.RevealedPrefix {
		m.RevealedPrefix = len(m.Text)
	}
	m.RevealGate.Settled = true
	m.notifyRevealWaiters(nil)
}

func (m *ChatMessage) notifyRevealWaiters(post func(func())) {
	if m == nil || len(m.RevealGate.waiters) == 0 {
		return
	}
	waiters := m.RevealGate.waiters
	m.RevealGate.waiters = nil
	run := func() {
		for _, fn := range waiters {
			if fn != nil {
				fn()
			}
		}
	}
	// 因为此通知常由 ui.Watch 或 ui.OnCleanup 触发，所以优先经 c.Post 投递到下一主线程循环，避免同步触发 OwnedWrites。
	if post != nil {
		post(run)
		return
	}
	run()
}

const streamBufTrimSlackBytes = 4096

type streamTextBuf struct {
	builder  strings.Builder
	cached   string
	runes    int
	nonSpace bool
	valid    bool
}

type chatMessageStreamBuf struct {
	text     streamTextBuf
	thinking streamTextBuf
}

func (b *streamTextBuf) syncMetrics(s string) (runes int, nonSpace bool) {
	if s == "" {
		b.cached = ""
		b.runes = 0
		b.nonSpace = false
		b.valid = true
		return 0, false
	}
	// 当 s 未被外部改写时，b.cached 与 s 共享同一底层指针与长度，Go 字符串 == 在 O(1) 内短路命中。
	if b.valid && b.cached == s {
		return b.runes, b.nonSpace
	}
	b.cached = s
	b.runes = utf8.RuneCountInString(s)
	b.nonSpace = hasNonSpaceBytes(s)
	b.valid = true
	return b.runes, b.nonSpace
}

func (b *streamTextBuf) appendDelta(field *string, delta string) {
	if delta == "" {
		return
	}
	cur := *field
	if !b.valid || b.cached != cur || b.builder.Len() != len(cur) {
		runes, nonSpace := b.syncMetrics(cur)
		b.builder.Reset()
		if cur != "" {
			b.builder.Grow(len(cur) + len(delta))
			b.builder.WriteString(cur)
		}
		b.runes = runes
		b.nonSpace = nonSpace
	}
	b.builder.WriteString(delta)
	// 因为 strings.Builder.WriteString 仅向 [oldLen:newLen) 追加、绝不改写已返回的 [0:oldLen) 字节，
	// 所以主线程单写者复用 Builder.String() 零拷贝安全且既有字符串切片保持不可变。
	next := b.builder.String()
	*field = next
	b.cached = next
	b.runes += utf8.RuneCountInString(delta)
	if !b.nonSpace {
		b.nonSpace = hasNonSpaceBytes(delta)
	}
	b.valid = true
}

func (b *streamTextBuf) finish(field *string) {
	if b.builder.Cap() == 0 {
		return
	}
	cur := *field
	// 当底层扩容留白超过阈值且当前字段仍指向缓冲时，收尾一次性克隆紧缩内存，同时保留字数/非空缓存。
	if cur != "" && b.valid && b.cached == cur && b.builder.Cap()-b.builder.Len() > streamBufTrimSlackBytes {
		trimmed := strings.Clone(cur)
		*field = trimmed
		b.cached = trimmed
	}
	b.builder.Reset()
}

func hasNonSpaceBytes(s string) bool {
	for i := 0; i < len(s); {
		c := s[i]
		if c < utf8.RuneSelf {
			if c != ' ' && c != '\t' && c != '\n' && c != '\v' && c != '\f' && c != '\r' {
				return true
			}
			i++
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		if !unicode.IsSpace(r) {
			return true
		}
		i += size
	}
	return false
}

func (m *ChatMessage) ensureStreamBuf() *chatMessageStreamBuf {
	if m.streamBuf == nil {
		m.streamBuf = &chatMessageStreamBuf{}
	}
	return m.streamBuf
}

// AppendText 以均摊 O(len(delta)) 将正文流式增量追加到 ChatMessage.Text 并同步更新字数与非空缓存（须在 UI 主线程调用）。
func (m *ChatMessage) AppendText(delta string) {
	if m == nil || delta == "" {
		return
	}
	m.ensureStreamBuf().text.appendDelta(&m.Text, delta)
}

// AppendThinking 以均摊 O(len(delta)) 将思考流式增量追加到 ChatMessage.Thinking 并同步更新字数与非空缓存（须在 UI 主线程调用）。
func (m *ChatMessage) AppendThinking(delta string) {
	if m == nil || delta == "" {
		return
	}
	m.ensureStreamBuf().thinking.appendDelta(&m.Thinking, delta)
}

// ResetStreamBuffers 清空消息的增量拼接缓冲与字数缓存，供步骤重置（OnReset）时复用同一消息对象（须在 UI 主线程调用）。
func (m *ChatMessage) ResetStreamBuffers() {
	if m == nil {
		return
	}
	m.streamBuf = nil
}

// FinishStreamBuffers 在本步流式输出收尾时释放拼接缓冲的冗余扩容容量，并保留已缓存的字数与非空统计（须在 UI 主线程调用）。
func (m *ChatMessage) FinishStreamBuffers() {
	if m == nil || m.streamBuf == nil {
		return
	}
	m.streamBuf.text.finish(&m.Text)
	m.streamBuf.thinking.finish(&m.Thinking)
}

// TextMetrics 返回正文的 Unicode 字符数与是否含非空白字符；未发生外部改写时以 O(1) 命中缓存（须在 UI 主线程调用）。
func (m *ChatMessage) TextMetrics() (runes int, nonSpace bool) {
	if m == nil || m.Text == "" {
		return 0, false
	}
	return m.ensureStreamBuf().text.syncMetrics(m.Text)
}

// ThinkingMetrics 返回思考过程的 Unicode 字符数与是否含非空白字符；未发生外部改写时以 O(1) 命中缓存（须在 UI 主线程调用）。
func (m *ChatMessage) ThinkingMetrics() (runes int, nonSpace bool) {
	if m == nil || m.Thinking == "" {
		return 0, false
	}
	return m.ensureStreamBuf().thinking.syncMetrics(m.Thinking)
}

// TextRunes 返回正文 m.Text 的 Unicode 字符数；未发生外部改写时以 O(1) 命中缓存（须在 UI 主线程调用）。
func (m *ChatMessage) TextRunes() int {
	n, _ := m.TextMetrics()
	return n
}

// ThinkingRunes 返回思考内容 m.Thinking 的 Unicode 字符数；未发生外部改写时以 O(1) 命中缓存（须在 UI 主线程调用）。
func (m *ChatMessage) ThinkingRunes() int {
	n, _ := m.ThinkingMetrics()
	return n
}

// HasNonSpaceText 报告正文 m.Text 是否包含至少一个非空白字符；未发生外部改写时以 O(1) 命中缓存（须在 UI 主线程调用）。
func (m *ChatMessage) HasNonSpaceText() bool {
	_, nonSpace := m.TextMetrics()
	return nonSpace
}

// HasNonSpaceThinking 报告思考内容 m.Thinking 是否包含至少一个非空白字符；未发生外部改写时以 O(1) 命中缓存（须在 UI 主线程调用）。
func (m *ChatMessage) HasNonSpaceThinking() bool {
	_, nonSpace := m.ThinkingMetrics()
	return nonSpace
}

// TurnFooterStats 汇总一轮对话的墙钟耗时、模型耗时、纯出字耗时、Token 分布、缓存命中、请求数与估算费用。
type TurnFooterStats struct {
	TotalDuration    time.Duration
	ModelDuration    time.Duration
	DecodeDuration   time.Duration
	InputTokens      int
	OutputTokens     int
	CacheReadTokens  int
	CacheWriteTokens int
	TotalTokens      int
	RequestCount     int
	CostUSD          float64
	HasCost          bool
}

// IsGroupOpen 返回指定工具组或思考块在本会话视图内的展开状态。
func (v *SessionView) IsGroupOpen(key string) bool {
	if v == nil || v.GroupExpanded == nil {
		return false
	}
	return v.GroupExpanded[key]
}

// SetGroupOpen 设置指定工具组或思考块在本会话视图内的展开状态。
func (v *SessionView) SetGroupOpen(key string, open bool) {
	if v == nil {
		return
	}
	if v.GroupExpanded == nil {
		v.GroupExpanded = map[string]bool{}
	}
	v.GroupExpanded[key] = open
}

// RecordUnreadIfAway 在主视口滚离底端时递增本会话未读计数并同步原生信号。
func (v *SessionView) RecordUnreadIfAway() {
	if v == nil {
		return
	}
	v.TranscriptViewport.RecordUnreadIfAway()
}

// WatchUnreadWhileAway 响应式订阅本视口离底期间累计的新消息条数。
func (vp *TranscriptViewport) WatchUnreadWhileAway() int {
	if vp == nil {
		return 0
	}
	return watchLazySignal(&vp.unreadSig, vp.UnreadWhileAway)
}

// SetUnreadWhileAway 在主线程更新本视口离底未读计数并同步原生信号。
func (vp *TranscriptViewport) SetUnreadWhileAway(n int) {
	if vp != nil {
		setLazySignal(&vp.UnreadWhileAway, &vp.unreadSig, n)
	}
}

// NewStreamSignals 按当前快照初始化单条消息的流式响应式信号组（含双向 HasText/HasThinking 门控信号）。
func NewStreamSignals(text, thinking string, done bool) *StreamSignals {
	return &StreamSignals{
		Text:        ui.NewSignal(text),
		Thinking:    ui.NewSignal(thinking),
		HasText:     ui.NewSignal(hasNonSpaceBytes(text)),
		HasThinking: ui.NewSignal(thinking != ""),
		Done:        ui.NewSignal(done),
		Progress:    ui.NewSignal[uint64](0),
	}
}

// Sync 将文本、思考与完成态增量同步到信号，双向维护 HasText/HasThinking（兼容 OnReset 重试），并按需递增局部进度修订号。
func (st *StreamSignals) Sync(text, thinking string, done bool, bumpProgress bool) {
	if st == nil {
		return
	}
	st.syncWithNonSpace(text, hasNonSpaceBytes(text), thinking, done, bumpProgress)
}

func (st *StreamSignals) syncWithNonSpace(text string, hasText bool, thinking string, done bool, bumpProgress bool) {
	if st == nil {
		return
	}
	if st.Text != nil && st.Text.Peek() != text {
		st.Text.Set(text)
	}
	if st.HasText != nil && st.HasText.Peek() != hasText {
		st.HasText.Set(hasText)
	}
	if st.Thinking != nil && st.Thinking.Peek() != thinking {
		st.Thinking.Set(thinking)
	}
	// 因为思考块在收到任意非空字符（含空白）即应立即挂载，所以 HasThinking 严格使用 thinking != "" 而非 TrimSpace。
	hasThinking := thinking != ""
	if st.HasThinking != nil && st.HasThinking.Peek() != hasThinking {
		st.HasThinking.Set(hasThinking)
	}
	if st.Done != nil && st.Done.Peek() != done {
		st.Done.Set(done)
	}
	if bumpProgress && st.Progress != nil {
		st.Progress.Set(st.Progress.Peek() + 1)
	}
}

// EnsureDeltaRev 惰性初始化并返回单条工具调用的参数流/实时输出增量修订号信号。
func (tc *ToolCallEntry) EnsureDeltaRev() *ui.Signal[uint64] {
	if tc == nil {
		return nil
	}
	if tc.deltaRev == nil {
		tc.deltaRev = ui.NewSignal(uint64(0))
	}
	return tc.deltaRev
}

// WatchDeltaRev 响应式订阅单条工具调用的参数流与实时输出增量修订号。
func (tc *ToolCallEntry) WatchDeltaRev() uint64 {
	if tc == nil {
		return 0
	}
	return tc.EnsureDeltaRev().Get()
}

// BumpDelta 递增单条工具调用的参数流/实时输出增量修订号（仅唤醒挂载了该工具行的细粒度消费者）。
func (tc *ToolCallEntry) BumpDelta() {
	if tc != nil && tc.deltaRev != nil {
		tc.deltaRev.Set(tc.deltaRev.Peek() + 1)
	}
}

// TranscriptToolGroupMeta 保存剥离后工具组行对应的只读成员快照，供转录列表缓存直接复用。
type TranscriptToolGroupMeta struct {
	Members  []ToolGroupMember
	TailLive bool
}

// TranscriptTailMeta 保存对话流末尾运行/续写尾槽的只读元数据快照。
type TranscriptTailMeta struct {
	TurnMsgs  []*ChatMessage
	LastReply *ChatMessage
	Running   bool
}

// TranscriptRoundCacheEntry 缓存单个已结算历史回合的渲染条目与跨轮衔接状态，避免尾轮工具变更时全量重算。
type TranscriptRoundCacheEntry struct {
	Sig         uint64
	EndTime     time.Time
	EndModel    string
	EmittedRuns []int
	Items       []TranscriptItem
}
