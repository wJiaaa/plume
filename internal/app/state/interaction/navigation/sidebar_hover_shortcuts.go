// sidebar_hover_shortcuts.go 定义侧栏自定义快捷导航交互态（SidebarShortcutsUIState）与侧栏悬停详情卡片状态（SidebarHoverCardState）。
package navigation

import (
	"context"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/core/session"
)

// SidebarShortcutDragState 追踪侧栏顶部自定义功能行的拖拽排序态。
type SidebarShortcutDragState struct {
	Active, Started                bool
	ItemID, Title                  string
	From, To                       int
	StartX, StartY, DeltaX, DeltaY float32
	PointerX, PointerY             float32
	IDs                            []string
	DragY                          *ui.Signal[float32]
}

// SidebarShortcutMenuState 描述右键快捷项、顶部导航项或「新对话」时在指针处弹出的上下文菜单。
type SidebarShortcutMenuState struct {
	ItemID, ItemTitle, Slot string
	Point                   ui.Point
}

// SidebarShortcutsUIState 聚合侧栏两套完全独立的自定义导航交互（顶部胶囊栏 + 下方快捷列表）状态。
type SidebarShortcutsUIState struct {
	EditMode, PickerOpen, ListMoreOpen                bool
	TopNavEditMode, TopNavPickerOpen, TopMoreOpen     bool
	LongPressFired                                    bool
	LongPressID, LongPressSlot                        string
	PickerClosedAt, TopNavPickerClosedAt              time.Time
	TopMoreClosedAt, ListMoreClosedAt, LongPressSince time.Time
	ContextMenu                                       *SidebarShortcutMenuState
	Drag, TopNavDrag                                  SidebarShortcutDragState
}

// HasOverlay 报告两套自定义导航入口是否存在打开中的自定义浮层、右键菜单或溢出「更多」菜单。
func (s SidebarShortcutsUIState) HasOverlay() bool {
	return s.PickerOpen || s.TopNavPickerOpen || s.ContextMenu != nil || s.TopMoreOpen || s.ListMoreOpen
}

// HasAnyEditMode 报告两套自定义导航入口中是否存在任一编辑态。
func (s SidebarShortcutsUIState) HasAnyEditMode() bool {
	return s.EditMode || s.TopNavEditMode
}

// CloseTransient 统一关闭两套自定义导航入口的全部临时浮层与溢出菜单（不退出编辑态）。
func (s *SidebarShortcutsUIState) CloseTransient() {
	if s == nil {
		return
	}
	s.PickerOpen = false
	s.TopNavPickerOpen = false
	s.TopMoreOpen = false
	s.ListMoreOpen = false
	s.ContextMenu = nil
}

// ExitAllEditModes 退出两套自定义导航的编辑态并清空拖拽状态。
func (s *SidebarShortcutsUIState) ExitAllEditModes() {
	if s == nil {
		return
	}
	s.EditMode = false
	s.TopNavEditMode = false
	s.Drag = SidebarShortcutDragState{}
	s.TopNavDrag = SidebarShortcutDragState{}
}

// CachedSessionStats 缓存单个会话的统计信息与消费汇总，供侧栏悬停详情卡片按更新时间复用。
type CachedSessionStats struct {
	UpdatedAt int64
	Stats     session.Stats
	Spend     session.SpendSummary
	HasSpend  bool
	Loaded    bool
}

// SidebarHoverCardState 追踪侧栏悬停详情卡片的悬停意图、点击抑制、淡出退场与异步统计加载态。
type SidebarHoverCardState struct {
	// 悬停意图层：仅描述当前鼠标指向、等待打开或等待跨行接力的目标；
	// 退场定时器到期时严禁清空本层，彻底杜绝旧行退场误杀新行打开。
	HoverKind  SidebarHoverCardKind
	HoverID    string
	HoverRect  ui.Rect
	HoverSince time.Time
	HoverGen   uint64

	// 光标驻留与点击抑制层：记录光标当前所在行与点击瞬间保护，
	// 防止点击收起后卡片立刻弹回遮挡点击反馈，同时允许微移或再悬停正常恢复。
	PointerKind         SidebarHoverCardKind
	PointerID           string
	PointerRect         ui.Rect
	ClickSuppressedKind SidebarHoverCardKind
	ClickSuppressedID   string
	ClickSuppressedAt   time.Time
	ClickPressPoint     ui.Point
	HasClickPressPoint  bool

	// 展示与退场层：描述当前已挂载的悬停卡片及淡出状态；
	// 淡出/关闭期间严禁清零 ShownRect、严禁清零 MeasuredHSig、严禁将 LeavingSig 反转回 false。
	ShownKind  SidebarHoverCardKind
	ShownID    string
	ShownRect  ui.Rect
	Leaving    bool
	LeaveSince time.Time
	LeaveGen   uint64
	DismissGen uint64

	SeenThisFrame     bool
	LastScrollY       float32
	LastDrawerScrollY float32
	MeasuredH         float32
	MeasuredHSig      *ui.Signal[float32]
	LeavingSig        *ui.Signal[bool]
	StatsCache        map[string]CachedSessionStats
	StatsLoading      map[string]int64
	LoadCancel        context.CancelFunc
}

// CancelLoad 取消当前在途的悬停卡片异步统计加载任务并清空取消句柄。
func (hc *SidebarHoverCardState) CancelLoad() {
	if hc == nil || hc.LoadCancel == nil {
		return
	}
	hc.LoadCancel()
	hc.LoadCancel = nil
}
