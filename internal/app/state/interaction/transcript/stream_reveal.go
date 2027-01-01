// stream_reveal.go 定义流式热路径细粒度信号 StreamSignals、零锁增量拼接缓冲以及前台回复播尾交接门控。
package transcript

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
)

// StreamSignals 承载单条流式助手消息的高频热路径细粒度信号，
// 使模型逐 token 输出仅重绘当前 Markdown/Thinking 视图，不影响侧栏、面板与历史消息。
type StreamSignals struct {
	Text        *ui.Signal[string]
	Thinking    *ui.Signal[string]
	HasText     *ui.Signal[bool]
	HasThinking *ui.Signal[bool]
	Done        *ui.Signal[bool]
	Progress    *ui.Signal[uint64]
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

// ReplyRevealGate 追踪一条助手回复在前台可见流式视图中的播完状态与一次性交接等待者。
// 所有字段仅在 UI 主线程读写，避免 L1 引擎与 L3 渲染层之间引入互斥锁或跨层耦合。
type ReplyRevealGate struct {
	LiveMounts  int
	EverMounted bool
	Settled     bool
	FastTail    bool
	waiters     []func()
}

// RevealPumpState 记录会话在上一条回复播尾期间暂缓自动出队的代次、兜底定时器取消句柄与待补收尾上下文。
type RevealPumpState struct {
	Pending     bool
	Gen         uint64
	CancelTimer func()
	Reply       *ChatMessage
	Failed      bool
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
		m.NotifyRevealWaiters(post)
	}
}

// SetLiveRevealSettled 更新前台显影完成态；转为已完成时通过 post 异步释放所有交接等待者，避免同步触发 OwnedWrites。
func (m *ChatMessage) SetLiveRevealSettled(settled bool, post func(func())) {
	if m == nil {
		return
	}
	m.RevealGate.Settled = settled
	if settled {
		m.NotifyRevealWaiters(post)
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
	m.NotifyRevealWaiters(nil)
}

// NotifyRevealWaiters 取出并执行当前挂起的全部播尾交接等待者；post 非空时异步投递至下一主线程循环，避免同步触发 OwnedWrites。
func (m *ChatMessage) NotifyRevealWaiters(post func(func())) {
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
