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
	c := NewStreamDeltaCoalescer(15*time.Millisecond, false, func(_ StreamDeltaBatch, done func()) {
		flushCount.Add(1)
		done()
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

	batch, needAsync := c.SyncVisible(true)
	if needAsync {
		t.Fatal("无在途 FIFO 闭包时切入可见应直接同步返回积压增量")
	}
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
	c := NewStreamDeltaCoalescer(5*time.Millisecond, true, func(b StreamDeltaBatch, done func()) {
		flushCount.Add(1)
		queue <- func() {
			defer done()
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
			c.DispatchWithPending(func(fn func()) { queue <- fn }, true, func(b StreamDeltaBatch) {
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

	c := NewStreamDeltaCoalescer(5*time.Millisecond, true, func(batch StreamDeltaBatch, done func()) {
		if strings.Contains(batch.Text, "tail-delta") {
			close(enteredOnFlush)
			<-releaseEnqueue
		}
		queue <- func() {
			defer done()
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
		c.CloseAndEnqueue(func(batch StreamDeltaBatch, done func()) {
			queue <- func() {
				defer done()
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
