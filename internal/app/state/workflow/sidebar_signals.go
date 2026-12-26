// sidebar_signals.go 定义侧栏域的细粒度主线程响应式信号与悬停卡片种类枚举（零兄弟 state/* 导入、零锁）。
package workflow

import "github.com/egoist/mygo/ui"

// SidebarHoverCardKind 标识侧栏悬停详情卡片归属的目标类别（纯整型枚举，零兄弟 state/* 依赖）。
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

func (s *SidebarReactiveSignals) WatchSessions() uint64 { return watchU64(s.SessionsRev) }

func (s *SidebarReactiveSignals) PeekSessions() uint64 {
	if s == nil || s.SessionsRev == nil {
		return 0
	}
	return s.SessionsRev.Peek()
}

func (s *SidebarReactiveSignals) BumpSessions() uint64 {
	if s == nil || s.SessionsRev == nil {
		return 0
	}
	next := s.SessionsRev.Peek() + 1
	s.SessionsRev.Set(next)
	return next
}

func (s *SidebarReactiveSignals) WatchProjects() uint64   { return watchU64(s.ProjectsRev) }
func (s *SidebarReactiveSignals) BumpProjects()           { bumpU64(s.ProjectsRev) }
func (s *SidebarReactiveSignals) WatchGroups() uint64     { return watchU64(s.GroupsRev) }
func (s *SidebarReactiveSignals) BumpGroups()             { bumpU64(s.GroupsRev) }
func (s *SidebarReactiveSignals) WatchMenus() uint64      { return watchU64(s.MenusRev) }
func (s *SidebarReactiveSignals) BumpMenus()              { bumpU64(s.MenusRev) }
func (s *SidebarReactiveSignals) WatchShortcuts() uint64  { return watchU64(s.ShortcutsRev) }
func (s *SidebarReactiveSignals) BumpShortcuts()          { bumpU64(s.ShortcutsRev) }
func (s *SidebarReactiveSignals) WatchDrag() uint64       { return watchU64(s.DragRev) }
func (s *SidebarReactiveSignals) BumpDrag()               { bumpU64(s.DragRev) }
func (s *SidebarReactiveSignals) WatchRailMeter() uint64  { return watchU64(s.RailMeterRev) }
func (s *SidebarReactiveSignals) BumpRailMeter()          { bumpU64(s.RailMeterRev) }
func (s *SidebarReactiveSignals) WatchHoverStats() uint64 { return watchU64(s.HoverStatsRev) }
func (s *SidebarReactiveSignals) BumpHoverStats()         { bumpU64(s.HoverStatsRev) }

func (s *SidebarReactiveSignals) WatchHoverKind() SidebarHoverCardKind {
	if s == nil || s.HoverKind == nil {
		return HoverCardNone
	}
	return s.HoverKind.Get()
}

func (s *SidebarReactiveSignals) WatchHoverID() string {
	if s == nil || s.HoverID == nil {
		return ""
	}
	return s.HoverID.Get()
}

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
