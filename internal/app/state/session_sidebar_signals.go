// session_sidebar_signals.go 定义单会话与侧栏域的细粒度主线程响应式信号集合，以及 App 级会话信号合流与侧栏信号访问入口。
package state

import (
	"strings"

	"github.com/egoist/mygo/ui"
)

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
	return watchExistingRev(s.MessagesRev)
}

// BumpMessages 递增本会话消息流修订号。
func (s *SessionReactiveSignals) BumpMessages() {
	if s != nil {
		bumpExistingRev(s.MessagesRev)
	}
}

// WatchRunning 响应式订阅本会话运行/压缩/截断/停止原因与工具步进修订号。
func (s *SessionReactiveSignals) WatchRunning() uint64 {
	if s == nil {
		return 0
	}
	return watchExistingRev(s.RunningRev)
}

// BumpRunning 递增本会话运行态修订号。
func (s *SessionReactiveSignals) BumpRunning() {
	if s != nil {
		bumpExistingRev(s.RunningRev)
	}
}

// WatchQueue 响应式订阅本会话待发队列与拖拽重排修订号。
func (s *SessionReactiveSignals) WatchQueue() uint64 {
	if s == nil {
		return 0
	}
	return watchExistingRev(s.QueueRev)
}

// BumpQueue 递增本会话待发队列修订号。
func (s *SessionReactiveSignals) BumpQueue() {
	if s != nil {
		bumpExistingRev(s.QueueRev)
	}
}

// WatchMeta 响应式订阅本会话上下文估算、选择卡、折叠展开、原地编辑与会话级模型档位等局部元状态修订号。
func (s *SessionReactiveSignals) WatchMeta() uint64 {
	if s == nil {
		return 0
	}
	return watchExistingRev(s.MetaRev)
}

// BumpMeta 递增本会话局部元状态修订号。
func (s *SessionReactiveSignals) BumpMeta() {
	if s != nil {
		bumpExistingRev(s.MetaRev)
	}
}

// WatchTodo 响应式订阅本会话待办卡展开态与时间线缓存修订号。
func (s *SessionReactiveSignals) WatchTodo() uint64 {
	if s == nil {
		return 0
	}
	return watchExistingRev(s.TodoRev)
}

// BumpTodo 递增本会话待办修订号。
func (s *SessionReactiveSignals) BumpTodo() {
	if s != nil {
		bumpExistingRev(s.TodoRev)
	}
}

// BumpLifecycle 在会话视图挂载合流、卸载或删除前统一唤醒本会话全部细粒度订阅者。
func (s *SessionReactiveSignals) BumpLifecycle() {
	if s == nil {
		return
	}
	bumpExistingRev(s.MessagesRev)
	bumpExistingRev(s.RunningRev)
	bumpExistingRev(s.QueueRev)
	bumpExistingRev(s.MetaRev)
	bumpExistingRev(s.TodoRev)
}

// Signals 惰性创建并返回本 SessionView 专属的细粒度响应式信号集合（主线程独占）。
func (v *SessionView) Signals() *SessionReactiveSignals {
	if v == nil {
		return nil
	}
	if v.signals == nil {
		v.signals = NewSessionReactiveSignals()
	}
	return v.signals
}

// SessionSignal 返回指定正式会话 ID 专属的细粒度响应式信号集合（主线程独占）。
// 空串或纯空白 ID 直接返回 nil 且绝不向 sessionSignals 表写入空键；若视图已存在则合流同一指针。
func (a *App) SessionSignal(sid string) *SessionReactiveSignals {
	sid = strings.TrimSpace(sid)
	if a == nil || sid == "" {
		return nil
	}
	if a.AgentRuntime.sessionSignals == nil {
		a.AgentRuntime.sessionSignals = map[string]*SessionReactiveSignals{}
	}
	if sig := a.AgentRuntime.sessionSignals[sid]; sig != nil {
		if v := a.Views[sid]; v != nil && v.signals == nil {
			v.signals = sig
		}
		return sig
	}
	var sig *SessionReactiveSignals
	if v := a.Views[sid]; v != nil {
		sig = v.Signals()
	} else {
		sig = NewSessionReactiveSignals()
	}
	a.AgentRuntime.sessionSignals[sid] = sig
	return sig
}

// ViewSignal 按目标会话 ID 与视图返回合流后的细粒度响应式信号：优先按非空 sid 绑定 App 槽位，草稿回退 view.Signals()。
func (a *App) ViewSignal(sid string, view *SessionView) *SessionReactiveSignals {
	if sid == "" && view != nil {
		sid = view.Id
	}
	if a != nil && strings.TrimSpace(sid) != "" {
		sig := a.SessionSignal(sid)
		if view != nil && view.signals == nil {
			view.signals = sig
		}
		return sig
	}
	if view != nil {
		return view.Signals()
	}
	return nil
}

// ForgetSessionSignal 在会话删除清理前先唤醒所有仍在订阅该槽位的组件，再从 sessionSignals 表内删除防泄漏。
func (a *App) ForgetSessionSignal(sid string) {
	sid = strings.TrimSpace(sid)
	if a == nil || sid == "" || a.AgentRuntime.sessionSignals == nil {
		return
	}
	if sig, ok := a.AgentRuntime.sessionSignals[sid]; ok {
		if sig != nil {
			sig.BumpLifecycle()
		}
		delete(a.AgentRuntime.sessionSignals, sid)
	}
}

// SidebarHoverCardKind 标识侧栏悬停详情卡片归属的目标类别。
type SidebarHoverCardKind int

const (
	HoverCardNone SidebarHoverCardKind = iota
	HoverCardSession
	HoverCardProject
	// HoverCardRow 是插件侧栏行（如拍档、群组）的悬停卡片，ID 是行的 Key。
	HoverCardRow
)

// SidebarReactiveSignals 封装侧栏会话列表、项目、分组、菜单、快捷导航、拖拽、配额环与悬停卡片的细粒度主线程响应式信号。
// DragRev 唯一归属本结构，严禁挂入 ProjDrag/SessDrag 等会被整结构体值覆写的拖拽态中。
type SidebarReactiveSignals struct {
	ListRev      *ui.Signal[uint64]
	SessionsRev  *ui.Signal[uint64]
	ProjectsRev  *ui.Signal[uint64]
	GroupsRev    *ui.Signal[uint64]
	MenusRev     *ui.Signal[uint64]
	ShortcutsRev *ui.Signal[uint64]
	DragRev      *ui.Signal[uint64]
	RailMeterRev *ui.Signal[uint64]

	HoverKind     *ui.Signal[SidebarHoverCardKind]
	HoverID       *ui.Signal[string]
	HoverRect     *ui.Signal[ui.Rect]
	HoverStatsRev *ui.Signal[uint64]
}

// NewSidebarReactiveSignals 创建侧栏域全部细粒度响应式信号集合。
func NewSidebarReactiveSignals() *SidebarReactiveSignals {
	return &SidebarReactiveSignals{
		ListRev:       ui.NewSignal(uint64(0)),
		SessionsRev:   ui.NewSignal(uint64(0)),
		ProjectsRev:   ui.NewSignal(uint64(0)),
		GroupsRev:     ui.NewSignal(uint64(0)),
		MenusRev:      ui.NewSignal(uint64(0)),
		ShortcutsRev:  ui.NewSignal(uint64(0)),
		DragRev:       ui.NewSignal(uint64(0)),
		RailMeterRev:  ui.NewSignal(uint64(0)),
		HoverKind:     ui.NewSignal(HoverCardNone),
		HoverID:       ui.NewSignal(""),
		HoverRect:     ui.NewSignal(ui.Rect{}),
		HoverStatsRev: ui.NewSignal(uint64(0)),
	}
}

// PeekList 非追踪读取会话列表纯结构修订号。
func (s *SidebarReactiveSignals) PeekList() uint64 {
	if s == nil || s.ListRev == nil {
		return 0
	}
	return s.ListRev.Peek()
}

// BumpList 仅在 4 个授权会话列表结构写原语提交时递增纯结构修订号，并同步推进 SessionsRev 唤醒侧栏视图。
func (s *SidebarReactiveSignals) BumpList() uint64 {
	if s == nil || s.ListRev == nil {
		return 0
	}
	next := s.ListRev.Peek() + 1
	s.ListRev.Set(next)
	s.BumpSessions()
	return next
}

// WatchSessions 响应式订阅侧栏会话列表修订号。
func (s *SidebarReactiveSignals) WatchSessions() uint64 { return watchExistingRev(s.SessionsRev) }

// PeekSessions 非追踪读取侧栏会话列表修订号。
func (s *SidebarReactiveSignals) PeekSessions() uint64 {
	if s == nil || s.SessionsRev == nil {
		return 0
	}
	return s.SessionsRev.Peek()
}

// BumpSessions 递增侧栏会话列表修订号并返回新值。
func (s *SidebarReactiveSignals) BumpSessions() uint64 {
	if s == nil || s.SessionsRev == nil {
		return 0
	}
	next := s.SessionsRev.Peek() + 1
	s.SessionsRev.Set(next)
	return next
}

// WatchProjects 响应式订阅侧栏项目列表与项目弹窗修订号。
func (s *SidebarReactiveSignals) WatchProjects() uint64 { return watchExistingRev(s.ProjectsRev) }

// BumpProjects 递增侧栏项目列表修订号。
func (s *SidebarReactiveSignals) BumpProjects() { bumpExistingRev(s.ProjectsRev) }

// WatchGroups 响应式订阅侧栏逻辑分组列表与分组弹窗修订号。
func (s *SidebarReactiveSignals) WatchGroups() uint64 { return watchExistingRev(s.GroupsRev) }

// BumpGroups 递增侧栏逻辑分组修订号。
func (s *SidebarReactiveSignals) BumpGroups() { bumpExistingRev(s.GroupsRev) }

// WatchMenus 响应式订阅侧栏菜单与会话重命名/删除弹窗修订号。
func (s *SidebarReactiveSignals) WatchMenus() uint64 { return watchExistingRev(s.MenusRev) }

// BumpMenus 递增侧栏菜单与对话框修订号。
func (s *SidebarReactiveSignals) BumpMenus() { bumpExistingRev(s.MenusRev) }

// WatchShortcuts 响应式订阅侧栏快捷导航区修订号。
func (s *SidebarReactiveSignals) WatchShortcuts() uint64 { return watchExistingRev(s.ShortcutsRev) }

// BumpShortcuts 递增侧栏快捷导航区修订号。
func (s *SidebarReactiveSignals) BumpShortcuts() { bumpExistingRev(s.ShortcutsRev) }

// WatchDrag 响应式订阅侧栏拖拽排序状态修订号。
func (s *SidebarReactiveSignals) WatchDrag() uint64 { return watchExistingRev(s.DragRev) }

// BumpDrag 递增侧栏拖拽排序状态修订号。
func (s *SidebarReactiveSignals) BumpDrag() { bumpExistingRev(s.DragRev) }

// WatchRailMeter 响应式订阅顶栏环形配额指标浮层修订号。
func (s *SidebarReactiveSignals) WatchRailMeter() uint64 { return watchExistingRev(s.RailMeterRev) }

// BumpRailMeter 递增顶栏环形配额指标浮层修订号。
func (s *SidebarReactiveSignals) BumpRailMeter() { bumpExistingRev(s.RailMeterRev) }

// WatchHoverStats 响应式订阅侧栏悬停卡片异步统计数据修订号。
func (s *SidebarReactiveSignals) WatchHoverStats() uint64 {
	return watchExistingRev(s.HoverStatsRev)
}

// BumpHoverStats 递增侧栏悬停卡片统计修订号。
func (s *SidebarReactiveSignals) BumpHoverStats() { bumpExistingRev(s.HoverStatsRev) }

// WatchHoverKind 响应式订阅当前悬停详情卡片类别。
func (s *SidebarReactiveSignals) WatchHoverKind() SidebarHoverCardKind {
	if s == nil || s.HoverKind == nil {
		return HoverCardNone
	}
	return s.HoverKind.Get()
}

// WatchHoverID 响应式订阅当前悬停详情卡片目标 ID。
func (s *SidebarReactiveSignals) WatchHoverID() string {
	if s == nil || s.HoverID == nil {
		return ""
	}
	return s.HoverID.Get()
}

// WatchHoverRect 响应式订阅当前悬停详情卡片锚点矩形。
func (s *SidebarReactiveSignals) WatchHoverRect() ui.Rect {
	if s == nil || s.HoverRect == nil {
		return ui.Rect{}
	}
	return s.HoverRect.Get()
}

// ApplyHoverCard 按安全顺序差量发布悬停卡片的展示种类、目标 ID 与锚点矩形，防止卸载/切换瞬间暴露半提交态。
func (s *SidebarReactiveSignals) ApplyHoverCard(kind SidebarHoverCardKind, id string, rect ui.Rect) {
	if s == nil {
		return
	}
	if kind == HoverCardNone && s.HoverKind != nil && s.HoverKind.Peek() != HoverCardNone {
		s.HoverKind.Set(HoverCardNone)
	}
	if s.HoverID != nil && s.HoverID.Peek() != id {
		s.HoverID.Set(id)
	}
	if s.HoverRect != nil && s.HoverRect.Peek() != rect {
		s.HoverRect.Set(rect)
	}
	if kind != HoverCardNone && s.HoverKind != nil && s.HoverKind.Peek() != kind {
		s.HoverKind.Set(kind)
	}
}

// SidebarSignals 惰性创建并返回侧栏域细粒度主线程响应式信号集合。
func (a *App) SidebarSignals() *SidebarReactiveSignals {
	if a == nil {
		return nil
	}
	if a.SessionList.Reactive == nil {
		a.SessionList.Reactive = NewSidebarReactiveSignals()
	}
	return a.SessionList.Reactive
}
