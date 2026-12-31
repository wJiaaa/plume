// stream_coalesce.go 提供零 GUI 依赖的流式增量合批器，按可见态与固定时间窗合并高频文本、思考与工具增量。
package agent

import (
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// StreamToolDelta 表示单次合批窗口内合并后的单个工具调用增量片段。
type StreamToolDelta struct {
	ID    string
	Chunk string
}

// StreamDeltaBatch 表示一次合批冲刷取出的正文、思考、工具入参与工具输出增量快照。
type StreamDeltaBatch struct {
	Text       string
	Thinking   string
	ToolJSON   []StreamToolDelta
	ToolOutput []StreamToolDelta
}

// Empty 报告该批次是否不包含任何待回写增量。
func (b StreamDeltaBatch) Empty() bool {
	return b.Text == "" && b.Thinking == "" && len(b.ToolJSON) == 0 && len(b.ToolOutput) == 0
}

// StreamDeltaCoalescer 按会话可见态与合批时间窗收束高频流式回调：
//   - 后台不可见会话仅在内存中累积增量，零定时唤醒、零外部调度投递；
//   - 可见会话首条正文/思考增量立即派发（0ms 首字延迟），后续增量按 interval 合批；
//   - 定时冲刷与结构化回调共用 enqueueMu -> mu 锁序，确保投递至外部 FIFO 调度队列严格保序；
//   - UI 主线程仅调用 SyncVisible/Close（只持 mu，永不拿 enqueueMu），在异步生产与同步单测下均零死锁。
type StreamDeltaCoalescer struct {
	interval time.Duration
	onFlush  func(batch StreamDeltaBatch, done func())

	enqueueMu sync.Mutex
	mu        sync.Mutex
	visible   bool
	closed    bool

	hadFirstText  bool
	hadFirstThink bool
	textBuf       strings.Builder
	thinkBuf      strings.Builder
	toolJSONOrder []string
	toolJSONBuf   map[string]*strings.Builder
	toolOutOrder  []string
	toolOutBuf    map[string]*strings.Builder
	timer         *time.Timer
	timerGen      uint64
	inFlight      atomic.Int64
}

// NewStreamDeltaCoalescer 创建一个按 interval 合批并经 onFlush 派发增量的流式合批器。
func NewStreamDeltaCoalescer(
	interval time.Duration,
	initialVisible bool,
	onFlush func(batch StreamDeltaBatch, done func()),
) *StreamDeltaCoalescer {
	return &StreamDeltaCoalescer{
		interval: interval,
		onFlush:  onFlush,
		visible:  initialVisible,
	}
}

// PushText 写入一段正文流式增量；不可见时仅缓存，可见时首字立即冲刷、后续按时间窗合批。
func (c *StreamDeltaCoalescer) PushText(delta string) {
	if c == nil || delta == "" {
		return
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.textBuf.WriteString(delta)
	immediate := c.visible && !c.hadFirstText
	if immediate {
		c.hadFirstText = true
		c.stopTimerLocked()
	} else if c.visible {
		c.armTimerLocked()
	}
	c.mu.Unlock()
	if immediate {
		c.flushNow()
	}
}

// PushThinking 写入一段思考过程流式增量；不可见时仅缓存，可见时首字立即冲刷、后续按时间窗合批。
func (c *StreamDeltaCoalescer) PushThinking(delta string) {
	if c == nil || delta == "" {
		return
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.thinkBuf.WriteString(delta)
	immediate := c.visible && !c.hadFirstThink
	if immediate {
		c.hadFirstThink = true
		c.stopTimerLocked()
	} else if c.visible {
		c.armTimerLocked()
	}
	c.mu.Unlock()
	if immediate {
		c.flushNow()
	}
}

// PushToolJSON 写入一段工具调用 JSON 入参增量，按工具调用 ID 合并并在可见时按时间窗冲刷。
func (c *StreamDeltaCoalescer) PushToolJSON(id, partialJSON string) {
	if c == nil || id == "" || partialJSON == "" {
		return
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	appendToolDeltaBuf(&c.toolJSONOrder, &c.toolJSONBuf, id, partialJSON)
	if c.visible {
		c.armTimerLocked()
	}
	c.mu.Unlock()
}

// PushToolOutput 写入一段工具实时输出增量，按工具调用 ID 合并并在可见时按时间窗冲刷。
func (c *StreamDeltaCoalescer) PushToolOutput(id, chunk string) {
	if c == nil || id == "" || chunk == "" {
		return
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	appendToolDeltaBuf(&c.toolOutOrder, &c.toolOutBuf, id, chunk)
	if c.visible {
		c.armTimerLocked()
	}
	c.mu.Unlock()
}

// DispatchWithPending 在投递结构化事件前原子摘取全部前置积压增量，并在同一把 enqueueMu 下投递至 dispatch，
// 确保结构化事件与定时冲刷在外部 FIFO 队列中严格按因果顺序执行。
func (c *StreamDeltaCoalescer) DispatchWithPending(
	dispatch func(func()),
	resetFirstFlags bool,
	onUI func(StreamDeltaBatch),
) {
	if dispatch == nil || onUI == nil {
		return
	}
	if c == nil {
		dispatch(func() { onUI(StreamDeltaBatch{}) })
		return
	}
	c.enqueueMu.Lock()
	defer c.enqueueMu.Unlock()

	c.mu.Lock()
	c.stopTimerLocked()
	batch := c.takeBatchLocked()
	if resetFirstFlags {
		c.hadFirstText = false
		c.hadFirstThink = false
	}
	c.mu.Unlock()

	c.inFlight.Add(1)
	dispatch(func() {
		defer c.inFlight.Add(-1)
		onUI(batch)
	})
}

// DispatchDiscarding 在投递重置或整段替换事件前丢弃过期的待发正文与工具增量（按需保留前置思考增量），
// 并重置首字标记，确保替换或重试后的新首字仍保持零延迟呈现。
func (c *StreamDeltaCoalescer) DispatchDiscarding(
	dispatch func(func()),
	keepThinking bool,
	onUI func(StreamDeltaBatch),
) {
	if dispatch == nil || onUI == nil {
		return
	}
	if c == nil {
		dispatch(func() { onUI(StreamDeltaBatch{}) })
		return
	}
	c.enqueueMu.Lock()
	defer c.enqueueMu.Unlock()

	c.mu.Lock()
	c.stopTimerLocked()
	taken := c.takeBatchLocked()
	c.hadFirstText = false
	var batch StreamDeltaBatch
	if keepThinking {
		batch.Thinking = taken.Thinking
	} else {
		c.hadFirstThink = false
	}
	c.mu.Unlock()

	c.inFlight.Add(1)
	dispatch(func() {
		defer c.inFlight.Add(-1)
		onUI(batch)
	})
}

// SyncVisible 在 UI 主线程更新可见态：
//   - 切为不可见时立即停用合批定时器；
//   - 切为可见且当前无在途 FIFO 闭包时，直接返回全部积压增量供主线程同步应用；
//   - 若仍有前序结构化闭包在 FIFO 队列等待执行，则不抢跑直取，而是返回 needAsyncFlush=true 由调用方排到队尾冲刷。
func (c *StreamDeltaCoalescer) SyncVisible(visible bool) (batch StreamDeltaBatch, needAsyncFlush bool) {
	if c == nil {
		return StreamDeltaBatch{}, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return StreamDeltaBatch{}, false
	}
	c.visible = visible
	if !visible {
		c.stopTimerLocked()
		return StreamDeltaBatch{}, false
	}
	if c.inFlight.Load() > 0 {
		return StreamDeltaBatch{}, c.hasPendingLocked()
	}
	c.stopTimerLocked()
	return c.takeBatchLocked(), false
}

// Closed 报告合批器是否已关闭。
func (c *StreamDeltaCoalescer) Closed() bool {
	if c == nil {
		return true
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.closed
}

// CloseAndEnqueue 在同一把 enqueueMu 下原子关闭合批器、停用定时器、取出全部残余增量，
// 并同步回调 enqueue(batch, done) 由调用方在锁保护期内投递至外部 FIFO 调度队列，
// 确保任意在途 onTimerFire 必然先于收尾闭包入队，杜绝轮末增量倒序落到 Done 之后。
func (c *StreamDeltaCoalescer) CloseAndEnqueue(enqueue func(batch StreamDeltaBatch, done func())) {
	if enqueue == nil {
		return
	}
	if c == nil {
		enqueue(StreamDeltaBatch{}, func() {})
		return
	}
	c.enqueueMu.Lock()
	defer c.enqueueMu.Unlock()

	c.mu.Lock()
	c.closed = true
	c.stopTimerLocked()
	batch := c.takeBatchLocked()
	c.mu.Unlock()

	c.inFlight.Add(1)
	enqueue(batch, func() { c.inFlight.Add(-1) })
}

// Close 标记合批器关闭、停止定时器并返回所有尚未落盘到视图的残余增量（供主线程兜底收尾同步冲刷）。
func (c *StreamDeltaCoalescer) Close() StreamDeltaBatch {
	if c == nil {
		return StreamDeltaBatch{}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closed = true
	c.stopTimerLocked()
	return c.takeBatchLocked()
}

func (c *StreamDeltaCoalescer) flushNow() {
	c.enqueueMu.Lock()
	defer c.enqueueMu.Unlock()

	c.mu.Lock()
	if c.closed || !c.visible {
		c.mu.Unlock()
		return
	}
	c.stopTimerLocked()
	batch := c.takeBatchLocked()
	c.mu.Unlock()

	if batch.Empty() || c.onFlush == nil {
		return
	}
	c.inFlight.Add(1)
	c.onFlush(batch, func() { c.inFlight.Add(-1) })
}

func (c *StreamDeltaCoalescer) onTimerFire(gen uint64) {
	c.enqueueMu.Lock()
	defer c.enqueueMu.Unlock()

	c.mu.Lock()
	// 若定时器在持锁前已被 stopTimerLocked 取消或重建，必须直接忽略，防止覆盖新定时器。
	if c.timerGen != gen {
		c.mu.Unlock()
		return
	}
	c.timer = nil
	if c.closed || !c.visible {
		c.mu.Unlock()
		return
	}
	batch := c.takeBatchLocked()
	c.mu.Unlock()

	if batch.Empty() || c.onFlush == nil {
		return
	}
	c.inFlight.Add(1)
	c.onFlush(batch, func() { c.inFlight.Add(-1) })
}

func (c *StreamDeltaCoalescer) armTimerLocked() {
	if c.timer != nil || c.interval <= 0 {
		return
	}
	c.timerGen++
	gen := c.timerGen
	c.timer = time.AfterFunc(c.interval, func() { c.onTimerFire(gen) })
}

func (c *StreamDeltaCoalescer) stopTimerLocked() {
	c.timerGen++
	if c.timer != nil {
		c.timer.Stop()
		c.timer = nil
	}
}

func (c *StreamDeltaCoalescer) hasPendingLocked() bool {
	return c.textBuf.Len() > 0 || c.thinkBuf.Len() > 0 || len(c.toolJSONOrder) > 0 || len(c.toolOutOrder) > 0
}

func (c *StreamDeltaCoalescer) takeBatchLocked() StreamDeltaBatch {
	var batch StreamDeltaBatch
	if c.textBuf.Len() > 0 {
		batch.Text = c.textBuf.String()
		c.textBuf.Reset()
	}
	if c.thinkBuf.Len() > 0 {
		batch.Thinking = c.thinkBuf.String()
		c.thinkBuf.Reset()
	}
	if len(c.toolJSONOrder) > 0 {
		batch.ToolJSON = drainToolDeltaBuf(&c.toolJSONOrder, c.toolJSONBuf)
	}
	if len(c.toolOutOrder) > 0 {
		batch.ToolOutput = drainToolDeltaBuf(&c.toolOutOrder, c.toolOutBuf)
	}
	return batch
}

func appendToolDeltaBuf(order *[]string, buf *map[string]*strings.Builder, id, chunk string) {
	if *buf == nil {
		*buf = make(map[string]*strings.Builder, 2)
	}
	b := (*buf)[id]
	if b == nil {
		b = &strings.Builder{}
		(*buf)[id] = b
		*order = append(*order, id)
	}
	b.WriteString(chunk)
}

func drainToolDeltaBuf(order *[]string, buf map[string]*strings.Builder) []StreamToolDelta {
	out := make([]StreamToolDelta, 0, len(*order))
	for _, id := range *order {
		if b := buf[id]; b != nil && b.Len() > 0 {
			out = append(out, StreamToolDelta{ID: id, Chunk: b.String()})
		}
		delete(buf, id)
	}
	*order = (*order)[:0]
	return out
}
