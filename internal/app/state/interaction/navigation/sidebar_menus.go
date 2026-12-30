// sidebar_menus.go 定义侧栏分区键常量、项目/会话/逻辑分组菜单与弹窗状态，以及侧栏拖拽排序状态模型。
package navigation

import (
	"github.com/egoist/mygo/ui"

	"plume/internal/core/session"
)

// 侧栏一级折叠分区键、分组/项目子分区键前缀与拖拽启动像素阈值。
const (
	SectionKeyPinned     = "§pinned"
	SectionKeyGroups     = "§groups"
	SectionKeyRecent     = "§recent"
	SectionKeyProjects   = "§projects"
	GroupKeyPrefix       = "grp:"
	ProjectKeyPrefix     = "proj:"
	SidebarDragThreshold = float32(4)
)

// ProjectMenuState 描述侧栏项目行的右键或更多操作菜单状态。
type ProjectMenuState struct {
	ProjectID string
	FromPoint bool
	Point     ui.Point
}

// ProjectRemoveState 描述侧栏移除项目二次确认弹窗状态。
type ProjectRemoveState struct {
	ProjectID string
	Name      string
	Path      string
}

// ProjectCreateState 描述新建项目弹窗的草稿名称、关联目录与输入框句柄状态。
type ProjectCreateState struct {
	Name      string
	Folders   []string
	NameInput ui.Element
}

// SessionActivity 标识侧栏会话行的后台完成或失败角标状态。
type SessionActivity string

// 侧栏会话行角标状态常量。
const (
	ActivityNone   SessionActivity = ""
	ActivityDone   SessionActivity = "done"
	ActivityFailed SessionActivity = "failed"
)

// SessionMenuState 描述侧栏与独立副窗会话菜单的锚点、模式与子菜单状态。
type SessionMenuState struct {
	SessionID          string
	AnchorKey          string
	FromPoint          bool
	BelowAnchor        bool
	Point              ui.Point
	WindowID           string // 归属窗口 ID（空串默认主窗口），用于隔离主窗与独立副窗会话菜单
	Mode               string // "" 主菜单 | "projects" 原地切换的项目页
	OpenInSubmenu      bool
	OpenInAnchorHandle ui.Element
}

// SessionRenameState 描述会话重命名弹窗的输入草稿、保存态与错误提示状态。
type SessionRenameState struct {
	SessionID string
	WindowID  string // 归属窗口 ID（空串兼容旧夹具按 TargetPaneID 归属）
	Draft     string
	Saving    bool
	ErrText   string
	Input     ui.Element
}

// SessionDeleteState 描述会话删除二次确认弹窗及后台工作树/工作区风险探测状态。
type SessionDeleteState struct {
	SessionID              string
	WindowID               string // 归属窗口 ID（空串兼容旧夹具按 TargetPaneID 归属）
	Title                  string
	Messages               int
	Descendants            []string
	HasWorktree            bool
	WorktreeBranch         string
	WorktreeUncommitted    []string
	WorktreeUnmerged       int
	HasChatWorkspace       bool
	ChatWorkspacePath      string
	ChatWorkspaceFileCount int
	DeleteChatWorkspace    bool
	// Probing 标记后台工作树与临时工作区风险探测仍在进行；
	// RiskRev 在后台回填结果变更后单调递增，供弹窗内层细粒度原位重绘而不重建外层 ModalDialog。
	Probing bool
	RiskRev uint64
}

// SidebarVerticalDragState 追踪侧栏项目行与逻辑分组头共用的垂直拖拽排序态。
type SidebarVerticalDragState struct {
	Active, Started                bool
	ItemID, Title                  string
	From, To                       int
	StartX, StartY, DeltaX, DeltaY float32
	PointerX, PointerY             float32
	DragY                          *ui.Signal[float32]
}

// ResetPreservingSignal 清空垂直拖拽瞬态字段并保留复用的 DragY 信号指针，避免切断已建立的视图订阅。
func (d *SidebarVerticalDragState) ResetPreservingSignal() {
	if d == nil {
		return
	}
	*d = SidebarVerticalDragState{DragY: d.DragY}
}

// SidebarSessionDragState 追踪侧栏会话行跨分组/项目/散落区的拖拽排序态。
type SidebarSessionDragState struct {
	Active, Started                bool
	SourceKind                     string // "group" | "project" | "loose"
	ProjectID, SessionID, Title    string
	HoverGroupID                   string
	HoverUngroup                   string // "" | "projects" | "loose"
	From, To                       int
	StartX, StartY, DeltaX, DeltaY float32
	PointerX, PointerY             float32
	RootIDs                        []string
	DragY                          *ui.Signal[float32]
}

// ResetPreservingSignal 清空会话拖拽瞬态字段并保留复用的 DragY 信号指针，避免切断已建立的视图订阅。
func (d *SidebarSessionDragState) ResetPreservingSignal() {
	if d == nil {
		return
	}
	*d = SidebarSessionDragState{DragY: d.DragY}
}

// SessionGroupMenuState 描述侧栏逻辑分组的右键或更多操作菜单状态。
type SessionGroupMenuState struct {
	GroupID   string
	FromPoint bool
	Point     ui.Point
}

// SessionGroupDialogState 描述逻辑分组的新建/重命名共用模态弹窗状态。
type SessionGroupDialogState struct {
	GroupID         string
	Draft           string
	AttachSessionID string
	Input           ui.Element
}

// SessionGroupDeleteState 描述删除逻辑分组二次确认弹窗状态（仅解散归类，不删不归档会话）。
type SessionGroupDeleteState struct {
	GroupID      string
	Name         string
	SessionCount int
}

// SessionGroupsState 汇聚主线程侧栏纯逻辑分组列表、菜单、弹窗与拖拽状态。
type SessionGroupsState struct {
	Items         []session.Group
	Menu          *SessionGroupMenuState
	Dialog        *SessionGroupDialogState
	DeleteConfirm *SessionGroupDeleteState
	Drag          SidebarVerticalDragState
}
