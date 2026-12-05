// latest_worker.go 实现防抖单工作协程：并发或高频触发时仅保留最新一份快照并在后台串行执行。
package actor

import "sync"

// LatestWorker 串行执行后台任务；当一轮执行期间收到多次 Trigger 时仅保留最新快照，当前轮结束后立即再跑一轮。
type LatestWorker[T any] struct {
	run     func(T)
	mu      sync.Mutex
	cond    *sync.Cond
	pending bool
	latest  T
	closed  bool
	done    chan struct{}
}

// NewLatestWorker 启动一个防抖后台工作协程；run 回调为空时 Trigger 为空操作。
func NewLatestWorker[T any](run func(T)) *LatestWorker[T] {
	w := &LatestWorker[T]{
		run:  run,
		done: make(chan struct{}),
	}
	w.cond = sync.NewCond(&w.mu)
	go w.loop()
	return w
}

func (w *LatestWorker[T]) loop() {
	defer close(w.done)
	var zero T
	for {
		w.mu.Lock()
		for !w.pending && !w.closed {
			w.cond.Wait()
		}
		if !w.pending && w.closed {
			w.mu.Unlock()
			return
		}
		snap := w.latest
		w.latest = zero
		w.pending = false
		w.mu.Unlock()
		if w.run != nil {
			w.run(snap)
		}
	}
}

// Trigger 提交最新快照并唤醒后台工作协程；已关闭后调用静默忽略。
func (w *LatestWorker[T]) Trigger(snapshot T) {
	if w == nil {
		return
	}
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return
	}
	w.latest = snapshot
	w.pending = true
	w.cond.Signal()
	w.mu.Unlock()
}

// Close 停止接收新触发并等待当前与最后一次待处理快照执行完毕；可安全重复或并发调用。
func (w *LatestWorker[T]) Close() {
	if w == nil {
		return
	}
	w.mu.Lock()
	if !w.closed {
		w.closed = true
		w.cond.Signal()
	}
	w.mu.Unlock()
	<-w.done
}
