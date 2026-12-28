// notifier.go 实现零互斥锁、同帧自动合并的跨线程 UI 局部刷新通知器 UINotifier，
// 防止多 Agent 高频步进或页面元数据更新向主线程堆积重复回调或触发外层框架重排。
package panelctrl

import (
	"sync/atomic"

	"github.com/egoist/mygo/ui"
)

type uiWatcher struct {
	id      uint64
	ctx     *ui.Context
	fn      func()
	pending *atomic.Bool
}

// UINotifier 提供零互斥锁、同帧 CAS 合并的跨线程 UI 局部刷新通知。
type UINotifier struct {
	rev      atomic.Uint64
	seq      atomic.Uint64
	watchers atomic.Pointer[[]uiWatcher]
}

// Version 返回当前单调递增的局部通知版本号。
func (n *UINotifier) Version() uint64 {
	if n == nil {
		return 0
	}
	return n.rev.Load()
}

// Watch 在指定 UI 上下文注册刷新回调，同帧多次 Notify 自动合并为单次主线程投递，返回幂等反注册函数。
func (n *UINotifier) Watch(c *ui.Context, fn func()) func() {
	if n == nil || c == nil || fn == nil {
		return func() {}
	}
	id := n.seq.Add(1)
	w := uiWatcher{id: id, ctx: c, fn: fn, pending: &atomic.Bool{}}
	for {
		cur := n.watchers.Load()
		var next []uiWatcher
		if cur != nil {
			next = make([]uiWatcher, len(*cur)+1)
			copy(next, *cur)
			next[len(*cur)] = w
		} else {
			next = []uiWatcher{w}
		}
		if n.watchers.CompareAndSwap(cur, &next) {
			break
		}
	}
	return func() {
		for {
			cur := n.watchers.Load()
			if cur == nil || len(*cur) == 0 {
				return
			}
			next := make([]uiWatcher, 0, len(*cur))
			removed := false
			for _, item := range *cur {
				if item.id == id {
					removed = true
					continue
				}
				next = append(next, item)
			}
			if !removed || n.watchers.CompareAndSwap(cur, &next) {
				return
			}
		}
	}
}

// Notify 递增局部版本号并向全部已注册监听者合并投递刷新回调（并发安全、零互斥锁）。
func (n *UINotifier) Notify() {
	if n == nil {
		return
	}
	n.rev.Add(1)
	cur := n.watchers.Load()
	if cur == nil {
		return
	}
	for _, w := range *cur {
		if w.ctx == nil || w.fn == nil || w.pending == nil {
			continue
		}
		// 因为高频并发 Agent 步进会在单帧内触发数十次状态更新，所以以 CAS 同帧合并投递。
		if !w.pending.CompareAndSwap(false, true) {
			continue
		}
		watcher := w
		watcher.ctx.Post(func() { n.drainWatcher(watcher) })
	}
}

func (n *UINotifier) drainWatcher(w uiWatcher) {
	seen := n.rev.Load()
	w.pending.Store(false)
	w.fn()
	if n.rev.Load() != seen && w.pending.CompareAndSwap(false, true) {
		w.ctx.Post(func() { n.drainWatcher(w) })
	}
}

// Clear 清空全部已注册的局部监听者（在停用或关闭时调用）。
func (n *UINotifier) Clear() {
	if n != nil {
		n.watchers.Store(nil)
	}
}
