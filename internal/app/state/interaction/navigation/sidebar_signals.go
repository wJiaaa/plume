// sidebar_signals.go 定义侧栏悬停卡片类别（SidebarHoverCardKind）与侧栏域细粒度主线程响应式信号集（SidebarReactiveSignals）。
package navigation

import (
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
)

// SidebarHoverCardKind 标识侧栏悬停详情卡片归属的目标类别。
type SidebarHoverCardKind int

// 侧栏悬停详情卡片目标类别常量。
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

// BumpList 仅在授权会话列表结构写原语提交时递增纯结构修订号，并同步推进 SessionsRev 唤醒侧栏视图。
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
func (s *SidebarReactiveSignals) WatchSessions() uint64 {
	if s == nil {
		return 0
	}
	return kit.WatchExistingRev(s.SessionsRev)
}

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
func (s *SidebarReactiveSignals) WatchProjects() uint64 {
	if s == nil {
		return 0
	}
	return kit.WatchExistingRev(s.ProjectsRev)
}

// BumpProjects 递增侧栏项目列表修订号。
func (s *SidebarReactiveSignals) BumpProjects() {
	if s != nil {
		kit.BumpExistingRev(s.ProjectsRev)
	}
}

// WatchGroups 响应式订阅侧栏逻辑分组列表与分组弹窗修订号。
func (s *SidebarReactiveSignals) WatchGroups() uint64 {
	if s == nil {
		return 0
	}
	return kit.WatchExistingRev(s.GroupsRev)
}

// BumpGroups 递增侧栏逻辑分组修订号。
func (s *SidebarReactiveSignals) BumpGroups() {
	if s != nil {
		kit.BumpExistingRev(s.GroupsRev)
	}
}

// WatchMenus 响应式订阅侧栏菜单与会话重命名/删除弹窗修订号。
func (s *SidebarReactiveSignals) WatchMenus() uint64 {
	if s == nil {
		return 0
	}
	return kit.WatchExistingRev(s.MenusRev)
}

// BumpMenus 递增侧栏菜单与对话框修订号。
func (s *SidebarReactiveSignals) BumpMenus() {
	if s != nil {
		kit.BumpExistingRev(s.MenusRev)
	}
}

// WatchShortcuts 响应式订阅侧栏快捷导航区修订号。
func (s *SidebarReactiveSignals) WatchShortcuts() uint64 {
	if s == nil {
		return 0
	}
	return kit.WatchExistingRev(s.ShortcutsRev)
}

// BumpShortcuts 递增侧栏快捷导航区修订号。
func (s *SidebarReactiveSignals) BumpShortcuts() {
	if s != nil {
		kit.BumpExistingRev(s.ShortcutsRev)
	}
}

// WatchDrag 响应式订阅侧栏拖拽排序状态修订号。
func (s *SidebarReactiveSignals) WatchDrag() uint64 {
	if s == nil {
		return 0
	}
	return kit.WatchExistingRev(s.DragRev)
}

// BumpDrag 递增侧栏拖拽排序状态修订号。
func (s *SidebarReactiveSignals) BumpDrag() {
	if s != nil {
		kit.BumpExistingRev(s.DragRev)
	}
}

// WatchRailMeter 响应式订阅顶栏环形配额指标浮层修订号。
func (s *SidebarReactiveSignals) WatchRailMeter() uint64 {
	if s == nil {
		return 0
	}
	return kit.WatchExistingRev(s.RailMeterRev)
}

// BumpRailMeter 递增顶栏环形配额指标浮层修订号。
func (s *SidebarReactiveSignals) BumpRailMeter() {
	if s != nil {
		kit.BumpExistingRev(s.RailMeterRev)
	}
}

// WatchHoverStats 响应式订阅侧栏悬停卡片异步统计数据修订号。
func (s *SidebarReactiveSignals) WatchHoverStats() uint64 {
	if s == nil {
		return 0
	}
	return kit.WatchExistingRev(s.HoverStatsRev)
}

// BumpHoverStats 递增侧栏悬停卡片统计修订号。
func (s *SidebarReactiveSignals) BumpHoverStats() {
	if s != nil {
		kit.BumpExistingRev(s.HoverStatsRev)
	}
}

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
	// 因为卸载卡片时须先将 HoverKind 置空再更新 ID/Rect，而展示卡片时须先备齐 ID/Rect 再置位 HoverKind，
	// 所以按两段顺序分别提交 HoverKind，避免渲染层在切换瞬间读到旧坐标配新目标的半提交态。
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
