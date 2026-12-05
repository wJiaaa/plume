// Package actor 提供纯标准库、零 GUI 依赖的后台串行执行原语（FIFO 串行队列与最新快照防抖协程），
// 供持久化写盘、媒体孤儿 GC 等后台 I/O 统一复用，消除散落的手工 Mutex/Cond 状态机。
package actor

import "sync"

// SerialQueue 保证提交的任务按 FIFO 顺序在单一后台协程中执行；Close 后排空在途队列并阻塞返回。
type SerialQueue struct {
	mu     sync.Mutex
	cond   *sync.Cond
	tasks  []func()
	closed bool
	done   chan struct{}
}

// NewSerialQueue 创建并启动一个 FIFO 串行任务队列。
func NewSerialQueue() *SerialQueue {
	q := &SerialQueue{
		done: make(chan struct{}),
	}
	q.cond = sync.NewCond(&q.mu)
	go q.loop()
	return q
}

func (q *SerialQueue) loop() {
	defer close(q.done)
	for {
		q.mu.Lock()
		for len(q.tasks) == 0 && !q.closed {
			q.cond.Wait()
		}
		if len(q.tasks) == 0 && q.closed {
			q.mu.Unlock()
			return
		}
		fn := q.tasks[0]
		q.tasks[0] = nil // 及时释放队头闭包引用
		q.tasks = q.tasks[1:]
		if len(q.tasks) == 0 && cap(q.tasks) > 64 {
			q.tasks = nil
		}
		q.mu.Unlock()
		fn()
	}
}

// Submit 将任务追加到 FIFO 队列末尾；队列为 nil、任务为 nil 或队列已关闭时返回 false。
func (q *SerialQueue) Submit(fn func()) bool {
	if q == nil || fn == nil {
		return false
	}
	q.mu.Lock()
	if q.closed {
		q.mu.Unlock()
		return false
	}
	q.tasks = append(q.tasks, fn)
	q.cond.Signal()
	q.mu.Unlock()
	return true
}

// Flush 阻塞直到此前已提交的全部任务执行完毕；若队列已关闭则等待排空结束。
func (q *SerialQueue) Flush() {
	if q == nil {
		return
	}
	ch := make(chan struct{})
	if !q.Submit(func() { close(ch) }) {
		<-q.done
		return
	}
	<-ch
}

// Close 关闭队列并等待所有已提交任务顺序执行完毕；可安全重复或并发调用。
func (q *SerialQueue) Close() {
	if q == nil {
		return
	}
	q.mu.Lock()
	if !q.closed {
		q.closed = true
		q.cond.Signal()
	}
	q.mu.Unlock()
	<-q.done
}
