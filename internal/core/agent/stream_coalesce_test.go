// stream_coalesce_test.go 验证 StreamDeltaCoalescer 的后台零唤醒、可见合批、首字零延迟与并发保序语义。
package agent

import (
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestStreamDeltaCoalescerBackgroundZeroDispatchAndOrderedSwitch(t *testing.T) {
	var flushCount atomic.Int32
	c := NewStreamDeltaCoalescer(15*time.Millisecond, false, func(_ StreamDeltaBatch, done func() StreamDeltaBatch) {
		flushCount.Add(1)
		_ = done()
	})
	defer c.Close()

	for i := range 200 {
		c.PushThinking(fmt.Sprintf("t%d ", i))
		c.PushText(fmt.Sprintf("w%d ", i))
		c.PushToolJSON("call-1", "a")
		c.PushToolOutput("call-1", "o")
	}
	time.Sleep(40 * time.Millisecond)
	if got := flushCount.Load(); got != 0 {
		t.Fatalf("后台不可见会话流式增量不得触发任何定时冲刷，got=%d", got)
	}

	batch := c.SyncVisible(true)
	if !strings.HasPrefix(batch.Text, "w0 w1 ") || !strings.HasSuffix(batch.Text, "w199 ") {
		t.Fatalf("同步冲刷正文顺序或完整性异常: len=%d", len(batch.Text))
	}
	if len(batch.ToolJSON) != 1 || len(batch.ToolJSON[0].Chunk) != 200 {
		t.Fatalf("ToolJSON 合并异常: %+v", batch.ToolJSON)
	}
	if len(batch.ToolOutput) != 1 || len(batch.ToolOutput[0].Chunk) != 200 {
		t.Fatalf("ToolOutput 合并异常: %+v", batch.ToolOutput)
	}
}

func TestStreamDeltaCoalescerStrictFIFOAcrossTimerAndStructuralDispatch(t *testing.T) {
	queue := make(chan func(), 256)
	var stepTexts []string
	var cur strings.Builder
	apply := func(b StreamDeltaBatch) {
		cur.WriteString(b.Text)
	}
	var flushCount atomic.Int32
	c := NewStreamDeltaCoalescer(5*time.Millisecond, true, func(b StreamDeltaBatch, done func() StreamDeltaBatch) {
		flushCount.Add(1)
		queue <- func() {
			defer func() {
				if extra := done(); !extra.Empty() {
					apply(extra)
				}
			}()
			apply(b)
		}
	})

	// 首字立即派发（0ms TTFT），后续片段在合批窗内合并，并在切步前严格按 FIFO 封存。
	c.PushText("s0-first-")
	if got := flushCount.Load(); got != 1 {
		t.Fatalf("可见会话首字应立即派发，got flushCount=%d", got)
	}

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for step := range 4 {
			for i := range 25 {
				c.PushText(fmt.Sprintf("[s%d:%d]", step, i))
				if i%7 == 0 {
					time.Sleep(2 * time.Millisecond)
				}
			}
			c.DispatchWithPending(func(fn func()) { queue <- fn }, true, func(b StreamDeltaBatch, done func() StreamDeltaBatch) {
				defer func() {
					if extra := done(); !extra.Empty() {
						apply(extra)
					}
				}()
				apply(b)
				stepTexts = append(stepTexts, cur.String())
				cur.Reset()
			})
		}
	}()
	wg.Wait()

	for len(queue) > 0 {
		(<-queue)()
	}
	if tail := c.Close(); !tail.Empty() {
		apply(tail)
	}
	if cur.Len() != 0 {
		t.Fatalf("所有增量应已归入各自步骤，不应残留尾段：%q", cur.String())
	}
	if len(stepTexts) != 4 {
		t.Fatalf("期望 4 步输出，got=%d", len(stepTexts))
	}
	for step, text := range stepTexts {
		for other := range 4 {
			marker := fmt.Sprintf("[s%d:0]", other)
			if other == step && !strings.Contains(text, marker) {
				t.Fatalf("第 %d 步缺少自身增量 %q: %q", step, marker, text)
			}
			if other != step && strings.Contains(text, marker) {
				t.Fatalf("第 %d 步发生跨步串流，混入 %q: %q", step, marker, text)
			}
		}
	}
}

func TestStreamDeltaCoalescerCloseAndEnqueueOrdersAfterInFlightTimerFlush(t *testing.T) {
	queue := make(chan func(), 16)
	enteredOnFlush := make(chan struct{})
	releaseEnqueue := make(chan struct{})
	var events []string
	var buf strings.Builder

	c := NewStreamDeltaCoalescer(5*time.Millisecond, true, func(batch StreamDeltaBatch, done func() StreamDeltaBatch) {
		if strings.Contains(batch.Text, "tail-delta") {
			close(enteredOnFlush)
			<-releaseEnqueue
		}
		queue <- func() {
			defer func() {
				if extra := done(); !extra.Empty() {
					buf.WriteString(extra.Text)
					events = append(events, "drain:"+extra.Text)
				}
			}()
			buf.WriteString(batch.Text)
			events = append(events, "flush:"+batch.Text)
		}
	})

	// 首字立即派发消耗 hadFirstText，使后续增量走定时冲刷路径。
	c.PushText("head-")
	c.PushText("tail-delta")

	select {
	case <-enteredOnFlush:
	case <-time.After(2 * time.Second):
		t.Fatal("等待 onTimerFire 进入 onFlush 超时")
	}

	closeDone := make(chan struct{})
	go func() {
		defer close(closeDone)
		c.CloseAndEnqueue(func(batch StreamDeltaBatch, done func() StreamDeltaBatch) {
			queue <- func() {
				defer func() { _ = done() }()
				if !batch.Empty() {
					buf.WriteString(batch.Text)
					events = append(events, "close-tail:"+batch.Text)
				}
				events = append(events, "finish")
			}
		})
	}()

	time.Sleep(15 * time.Millisecond)
	select {
	case <-closeDone:
		t.Fatal("onTimerFire 尚未完成入队前，CloseAndEnqueue 不得越队提前投递收尾闭包")
	default:
	}

	close(releaseEnqueue)
	select {
	case <-closeDone:
	case <-time.After(2 * time.Second):
		t.Fatal("等待 CloseAndEnqueue 完成超时")
	}

	for len(queue) > 0 {
		(<-queue)()
	}
	if buf.String() != "head-tail-delta" {
		t.Fatalf("轮末内容丢失或乱序，got=%q", buf.String())
	}
	if len(events) == 0 || events[len(events)-1] != "finish" {
		t.Fatalf("finish 收尾闭包必须严格排在所有定时冲刷之后，got events=%v", events)
	}
}

func TestStreamDeltaCoalescerSyncVisibleDefersBehindInFlightTimer(t *testing.T) {
	queue := make(chan func(), 16)
	enteredFlush := make(chan struct{})
	releaseFlush := make(chan struct{})
	var flushCalls atomic.Int32
	var out strings.Builder

	c := NewStreamDeltaCoalescer(5*time.Millisecond, true, func(batch StreamDeltaBatch, done func() StreamDeltaBatch) {
		flushCalls.Add(1)
		if batch.Text == "Hello" {
			close(enteredFlush)
			<-releaseFlush
		}
		queue <- func() {
			out.WriteString(batch.Text)
			if extra := done(); !extra.Empty() {
				out.WriteString(extra.Text)
			}
		}
	})
	defer c.Close()

	// 先消耗首字直通，确保 "Hello" 走后台定时冲刷路径。
	c.PushText("Init-")
	if fn := <-queue; fn != nil {
		fn()
	}

	c.PushText("Hello")
	select {
	case <-enteredFlush:
	case <-time.After(2 * time.Second):
		t.Fatal("等待 onTimerFire 进入 onFlush 超时")
	}

	// onTimerFire 已摘取 "Hello" 并原子置位 inFlight，但尚未入队；此时追加 " World" 并在 UI 线程调 SyncVisible(true)。
	c.PushText(" World")
	if immediate := c.SyncVisible(true); !immediate.Empty() {
		t.Fatalf("存在在途定时冲刷时 SyncVisible(true) 不得越序提前返回后续增量，got=%+v", immediate)
	}

	// 放行 onTimerFire 入队并在 UI 线程消费：先写 "Hello"，再由 done() 尾沿同步带走 " World"，零异步重排。
	close(releaseFlush)
	select {
	case fn := <-queue:
		fn()
	case <-time.After(2 * time.Second):
		t.Fatal("等待在途批次入队超时")
	}

	if got := out.String(); got != "Init-Hello World" {
		t.Fatalf("在途批次与尾沿排空顺序异常：got=%q want=%q", got, "Init-Hello World")
	}
	if got := flushCalls.Load(); got != 2 {
		t.Fatalf("尾沿排空应在 UI 线程同步完成而非二次异步入队：flushCalls=%d want=2", got)
	}
}

func TestStreamDeltaCoalescerSynchronousFlushNoRecursion(t *testing.T) {
	var out strings.Builder
	var activeDepth atomic.Int32
	var maxDepth atomic.Int32
	var c *StreamDeltaCoalescer

	c = NewStreamDeltaCoalescer(5*time.Millisecond, true, func(batch StreamDeltaBatch, done func() StreamDeltaBatch) {
		depth := activeDepth.Add(1)
		for {
			cur := maxDepth.Load()
			if depth <= cur || maxDepth.CompareAndSwap(cur, depth) {
				break
			}
		}
		defer activeDepth.Add(-1)

		out.WriteString(batch.Text)
		// 模拟同步单测环境中在途期间再次调用 SyncVisible(true) 并推入增量，done() 应直接同步返回且不重入 onFlush。
		if batch.Text == "first-" {
			if imm := c.SyncVisible(true); !imm.Empty() {
				t.Errorf("同步在途期间 SyncVisible(true) 不应越序返回：%q", imm.Text)
			}
			c.PushText("second")
		}
		if extra := done(); !extra.Empty() {
			out.WriteString(extra.Text)
		}
		// 幂等校验：重复调用 done() 不得重复扣减或二次产出。
		if extra2 := done(); !extra2.Empty() {
			t.Errorf("重复调用 done() 应返回空批次，got=%+v", extra2)
		}
	})
	defer c.Close()

	c.PushText("first-")
	if got := out.String(); got != "first-second" {
		t.Fatalf("同步派发下尾沿排空结果异常：got=%q want=%q", got, "first-second")
	}
	if got := maxDepth.Load(); got != 1 {
		t.Fatalf("同步派发下 done() 绝不得递归重入 onFlush，maxDepth=%d", got)
	}
}
