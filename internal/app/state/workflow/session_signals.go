// session_signals.go 定义单会话细粒度主线程响应式信号集合与工作流确认弹窗修订信号（零兄弟 state/* 导入、零锁）。
package workflow

import "github.com/egoist/mygo/ui"

// SessionReactiveSignals 封装单个会话视图的消息流、运行态、队列、会话元状态与待办细粒度主线程响应式信号。
type SessionReactiveSignals struct {
	MessagesRev *ui.Signal[uint64]
	RunningRev  *ui.Signal[uint64]
	QueueRev    *ui.Signal[uint64]
	MetaRev     *ui.Signal[uint64]
	TodoRev     *ui.Signal[uint64]
}

// NewSessionReactiveSignals 创建单会话全套细粒度主线程响应式信号集合。
func NewSessionReactiveSignals() *SessionReactiveSignals {
	return &SessionReactiveSignals{
		MessagesRev: ui.NewSignal(uint64(0)),
		RunningRev:  ui.NewSignal(uint64(0)),
		QueueRev:    ui.NewSignal(uint64(0)),
		MetaRev:     ui.NewSignal(uint64(0)),
		TodoRev:     ui.NewSignal(uint64(0)),
	}
}

// WatchMessages 响应式订阅本会话的消息流结构、工具生命周期、重试、压缩与加载修订号。
func (s *SessionReactiveSignals) WatchMessages() uint64 {
	if s == nil {
		return 0
	}
	return watchU64(s.MessagesRev)
}

// BumpMessages 递增本会话消息流修订号。
func (s *SessionReactiveSignals) BumpMessages() {
	if s != nil {
		bumpU64(s.MessagesRev)
	}
}

// WatchRunning 响应式订阅本会话运行/压缩/截断/停止原因与工具步进修订号。
func (s *SessionReactiveSignals) WatchRunning() uint64 {
	if s == nil {
		return 0
	}
	return watchU64(s.RunningRev)
}

// BumpRunning 递增本会话运行态修订号。
func (s *SessionReactiveSignals) BumpRunning() {
	if s != nil {
		bumpU64(s.RunningRev)
	}
}

// WatchQueue 响应式订阅本会话待发队列与拖拽重排修订号。
func (s *SessionReactiveSignals) WatchQueue() uint64 {
	if s == nil {
		return 0
	}
	return watchU64(s.QueueRev)
}

// BumpQueue 递增本会话待发队列修订号。
func (s *SessionReactiveSignals) BumpQueue() {
	if s != nil {
		bumpU64(s.QueueRev)
	}
}

// WatchMeta 响应式订阅本会话上下文估算、选择卡、折叠展开、原地编辑与会话级模型档位等局部元状态修订号。
func (s *SessionReactiveSignals) WatchMeta() uint64 {
	if s == nil {
		return 0
	}
	return watchU64(s.MetaRev)
}

// BumpMeta 递增本会话局部元状态修订号。
func (s *SessionReactiveSignals) BumpMeta() {
	if s != nil {
		bumpU64(s.MetaRev)
	}
}

// WatchTodo 响应式订阅本会话待办卡展开态与时间线缓存修订号。
func (s *SessionReactiveSignals) WatchTodo() uint64 {
	if s == nil {
		return 0
	}
	return watchU64(s.TodoRev)
}

// BumpTodo 递增本会话待办修订号。
func (s *SessionReactiveSignals) BumpTodo() {
	if s != nil {
		bumpU64(s.TodoRev)
	}
}

// BumpLifecycle 在会话视图挂载合流、卸载或删除前统一唤醒本会话全部细粒度订阅者。
func (s *SessionReactiveSignals) BumpLifecycle() {
	if s == nil {
		return
	}
	bumpU64(s.MessagesRev)
	bumpU64(s.RunningRev)
	bumpU64(s.QueueRev)
	bumpU64(s.MetaRev)
	bumpU64(s.TodoRev)
}

// WatchRevertModalRev 响应式订阅连文件撤回确认弹窗的显隐与状态变化修订号。
func (r *Runtime) WatchRevertModalRev() uint64 {
	if r == nil {
		return 0
	}
	if r.revertModalRev == nil {
		r.revertModalRev = ui.NewSignal(uint64(0))
	}
	return r.revertModalRev.Get()
}

// BumpRevertModal 在连文件撤回确认弹窗打开、进度刷新或关闭时递增修订号。
func (r *Runtime) BumpRevertModal() {
	if r == nil {
		return
	}
	if r.revertModalRev == nil {
		r.revertModalRev = ui.NewSignal(uint64(0))
	}
	r.revertModalRev.Set(r.revertModalRev.Peek() + 1)
}

// WatchUndoConfirmRev 响应式订阅交付卡文件撤销二次确认弹窗的显隐与状态变化修订号。
func (r *Runtime) WatchUndoConfirmRev() uint64 {
	if r == nil {
		return 0
	}
	if r.undoConfirmRev == nil {
		r.undoConfirmRev = ui.NewSignal(uint64(0))
	}
	return r.undoConfirmRev.Get()
}

// BumpUndoConfirm 在交付卡文件撤销二次确认弹窗打开或关闭时递增修订号。
func (r *Runtime) BumpUndoConfirm() {
	if r == nil {
		return
	}
	if r.undoConfirmRev == nil {
		r.undoConfirmRev = ui.NewSignal(uint64(0))
	}
	r.undoConfirmRev.Set(r.undoConfirmRev.Peek() + 1)
}
