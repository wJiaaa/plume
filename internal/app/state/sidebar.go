// sidebar.go 定义左侧项目菜单、会话列表树、悬停卡片、拖拽与分屏共享状态模型。
package state

import (
	"context"
	"path/filepath"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/core/session"
	"plume/internal/core/workspace/project"
)

// chatSplitState 跟踪分栏开合动画的列宽缓存以及当前帧对话列净宽。
type ChatSplitState struct {
	ColumnSig [6]float32
	// stageW 是当前帧对话主区的实际布局宽（主区扣除侧栏、面板与插件停靠区后的净宽），
	// 让消息流和输入框当帧就拿到准确留白，不必滞后一帧读 Bounds()。
	StageW float32
	// Share 记录当前内存态分屏左屏占比（仅用于同帧布局签名检测，不持久化落盘）。
	Share float32
}

type ProjectMenuState struct {
	ProjectID string
	FromPoint bool
	Point     ui.Point
}

type ProjectRemoveState struct {
	ProjectID string
	Name      string
	Path      string
}

// projectCreateState 是「创建项目」对话框的草稿：名称可空（空时用主文件夹名），第一个源文件夹是主文件夹。
type ProjectCreateState struct {
	Name      string
	Folders   []string
	NameInput ui.Handle
}

type SessionActivity string

const (
	ActivityNone   SessionActivity = ""
	ActivityDone   SessionActivity = "done"
	ActivityFailed SessionActivity = "failed"
)

type SessionMenuState struct {
	SessionID           string
	AnchorKey           string
	FromPoint           bool
	BelowAnchor         bool
	Point               ui.Point
	Mode                string // "" 主菜单 | "projects" 原地切换的项目页
	OpenInSubmenu       bool
	OpenInAnchorHandle  ui.Handle
	OpenInLeaveAt       time.Time
	OpenInPointerInside bool
	OpenInRowWasHovered bool
}

type SessionRenameState struct {
	SessionID string
	Draft     string
	Saving    bool
	ErrText   string
	Input     ui.Handle
}

type SessionDeleteState struct {
	SessionID           string
	Title               string
	Messages            int
	Descendants         []string
	HasWorktree         bool
	WorktreeBranch      string
	WorktreeUncommitted []string
	WorktreeUnmerged    int
}

type SidebarProjectDragState struct {
	Active, Started                bool
	ProjID, Title                  string
	From, To                       int
	StartX, StartY, DeltaX, DeltaY float32
	PointerX, PointerY             float32
}

type SidebarSessionDragState struct {
	Active, Started                bool
	ProjectID, SessionID, Title    string
	From, To                       int
	StartX, StartY, DeltaX, DeltaY float32
	PointerX, PointerY             float32
	RootIDs                        []string
}

type SessionTreeNode struct {
	Summary  session.Summary
	Children []session.Summary
}

// sidebarGroupsCache 缓存侧栏分组、排序与父子会话树，签名未变时每帧零排序零重分配。
type SidebarGroupsCache struct {
	Valid              bool
	Sig                uint64
	SessionCount       int
	ProjectCount       int
	Pinned             []session.Summary
	PinnedTree         []SessionTreeNode
	PinnedRootIDs      []string
	ByProject          map[string][]session.Summary
	ProjectTrees       map[string][]SessionTreeNode
	ProjectRootIDs     map[string][]string
	AllProjectSessions []session.Summary
	Loose              []session.Summary
	LooseTree          []SessionTreeNode
	LooseRootIDs       []string
}

type SessionListState struct {
	Activity      map[string]SessionActivity
	Menu          *SessionMenuState
	Rename        *SessionRenameState
	ConfirmDelete *SessionDeleteState

	ProjectSortMenuOpen  bool
	ProjectSortBtnHandle ui.Handle
	ShownByProject       map[string]int

	ProjDrag  SidebarProjectDragState
	SessDrag  SidebarSessionDragState
	ProjRects map[string]ui.Rect
	SessRects map[string]ui.Rect

	HoverCard   SidebarHoverCardState
	Shortcuts   SidebarShortcutsUIState
	RailMeter   RailMeterPopoverState
	GroupsCache SidebarGroupsCache
}

// SidebarShortcutDragState 追踪侧栏顶部自定义功能行的拖拽排序态。
type SidebarShortcutDragState struct {
	Active, Started                bool
	ItemID, Title                  string
	From, To                       int
	StartX, StartY, DeltaX, DeltaY float32
	PointerX, PointerY             float32
	IDs                            []string
}

// SidebarShortcutMenuState 描述右键快捷项或「新对话」时在指针处弹出的上下文菜单。
type SidebarShortcutMenuState struct {
	ItemID, ItemTitle string
	Point             ui.Point
}

// SidebarShortcutsUIState 聚合侧栏顶部快捷区的编辑态、稳锚自定义浮层、右键菜单、长按蓄力与进退场保活状态。
type SidebarShortcutsUIState struct {
	EditMode, PickerOpen bool
	PickerClosedAt       time.Time
	TopAnchorHandle      ui.Handle
	ContextMenu          *SidebarShortcutMenuState
	LongPressID          string
	LongPressSince       time.Time
	LongPressFired       bool
	Drag                 SidebarShortcutDragState
	ItemRects            map[string]ui.Rect
	OrderTrack           []string
	LeavingCollapses     map[string]bool
}

type SidebarHoverCardKind int

const (
	HoverCardNone SidebarHoverCardKind = iota
	HoverCardSession
	HoverCardProject
)

type CachedSessionStats struct {
	UpdatedAt int64
	Stats     session.Stats
	Spend     session.SpendSummary
	HasSpend  bool
	Loaded    bool
}

// SessionPluginUsagePart 记录子会话按归属插件汇总的 Token 用量（主线程独占，零锁）。
type SessionPluginUsagePart struct {
	Owner  string
	Tokens int
}

// HoverPluginPartsEntry 缓存会话悬停卡的插件用量汇总结果（主线程独占）。
type HoverPluginPartsEntry struct {
	Sig   uint64
	Parts []SessionPluginUsagePart
}

type SidebarHoverCardState struct {
	HoverKind  SidebarHoverCardKind
	HoverID    string
	HoverRect  ui.Rect
	HoverSince time.Time

	ShownKind  SidebarHoverCardKind
	ShownID    string
	ShownRect  ui.Rect
	Leaving    bool
	LeaveSince time.Time

	SeenThisFrame     bool
	LastScrollY       float32
	LastDrawerScrollY float32
	MeasuredH         float32

	StatsCache       map[string]CachedSessionStats
	StatsLoading     map[string]int64
	PluginPartsCache map[string]HoverPluginPartsEntry
	LoadCancel       context.CancelFunc
}

func (hc *SidebarHoverCardState) CancelLoad() {
	if hc.LoadCancel != nil {
		hc.LoadCancel()
		hc.LoadCancel = nil
	}
}

// DismissSidebarHoverCard 清空侧栏会话/项目悬停预览卡状态。
func (a *App) DismissSidebarHoverCard() {
	hc := &a.SessionList.HoverCard
	hc.HoverKind = HoverCardNone
	hc.HoverID = ""
	hc.HoverSince = time.Time{}
	hc.ShownKind = HoverCardNone
	hc.ShownID = ""
	hc.Leaving = false
	hc.LeaveSince = time.Time{}
	hc.MeasuredH = 0
	rm := &a.SessionList.RailMeter
	rm.ShownID = ""
	rm.HoverSince = time.Time{}
	rm.LeaveSince = time.Time{}
}

// CloseSessionMenu 关闭侧栏会话右键菜单。
func (a *App) CloseSessionMenu() {
	a.SessionList.Menu = nil
}

// HasSessionDialog 判断是否存在打开中的会话重命名或删除确认框。
func (a *App) HasSessionDialog() bool {
	return a.SessionList.Rename != nil || a.SessionList.ConfirmDelete != nil
}

// HasSessionOverlay 判断侧栏会话菜单或会话弹窗是否打开。
func (a *App) HasSessionOverlay() bool {
	return a.SessionList.Menu != nil || a.HasSessionDialog()
}

// HasProjectDialog 判断项目目录编辑、移除或新建弹窗是否打开。
func (a *App) HasProjectDialog() bool {
	return a.Workspace.ProjectFoldersModal != "" || a.Workspace.ProjectRemoveConfirm != nil || a.Workspace.ProjectCreate != nil
}

// CurrentView 返回当前激活会话（或欢迎页草稿）对应的 SessionView。
func (a *App) CurrentView() *SessionView {
	if a.CurrentID == "" {
		return a.Draft
	}
	return a.Views[a.CurrentID]
}

// IsRunning 判断指定会话是否正在执行模型推理轮次。
func (a *App) IsRunning(sessionID string) bool {
	view := a.Views[sessionID]
	return view != nil && view.Cancel != nil
}

// FindSession 按 ID 查找会话摘要。
func (a *App) FindSession(id string) (session.Summary, bool) {
	for _, s := range a.Sessions {
		if s.ID == id {
			return s, true
		}
	}
	return session.Summary{}, false
}

// SessionActivity 返回会话的完成/失败角标状态。
func (a *App) SessionActivity(id string) SessionActivity {
	if a.SessionList.Activity == nil {
		return ActivityNone
	}
	return a.SessionList.Activity[id]
}

// FindProject 按 ID 查找项目配置及下标。
func (a *App) FindProject(id string) (*project.Project, int) {
	if id == "" {
		return nil, -1
	}
	for i := range a.Projects {
		if a.Projects[i].ID == id {
			return &a.Projects[i], i
		}
	}
	return nil, -1
}

// FindProjectByPath 按归一化主目录路径查找项目配置及下标。
func (a *App) FindProjectByPath(dir string) (*project.Project, int) {
	clean := filepath.Clean(dir)
	for i := range a.Projects {
		if filepath.Clean(a.Projects[i].Path) == clean {
			return &a.Projects[i], i
		}
	}
	return nil, -1
}

// ProjectForSession 返回指定会话（空 ID 表示欢迎页草稿）关联的项目。
func (a *App) ProjectForSession(sessionID string) *project.Project {
	if sessionID != "" {
		if s, ok := a.FindSession(sessionID); ok {
			if p, _ := a.FindProject(s.ProjectID); p != nil {
				return p
			}
			if s.CWD != "" {
				if p, _ := a.FindProjectByPath(s.CWD); p != nil {
					return p
				}
			}
			return nil
		}
	}
	if a.Prefs.SelectedProjectID != "" {
		if p, _ := a.FindProject(a.Prefs.SelectedProjectID); p != nil {
			return p
		}
	}
	return nil
}

// CurrentProject 返回当前会话或新对话关联的项目。
func (a *App) CurrentProject() *project.Project {
	return a.ProjectForSession(a.CurrentID)
}

// SessionCWD 返回指定会话所属的工作目录。
func (a *App) SessionCWD(sessionID string) string {
	if sessionID != "" {
		if s, ok := a.FindSession(sessionID); ok {
			if s.CWD != "" {
				return s.CWD
			}
			if p, _ := a.FindProject(s.ProjectID); p != nil {
				return p.Path
			}
			return ""
		}
	}
	if p := a.ProjectForSession(sessionID); p != nil {
		return p.Path
	}
	return ""
}

// CurrentSessionCWD 返回当前会话或新对话所处的工作目录。
func (a *App) CurrentSessionCWD() string {
	return a.SessionCWD(a.CurrentID)
}

// 侧栏分区折叠键与拖拽阈值常量。
const (
	SectionKeyPinned     = "§pinned"
	SectionKeyRecent     = "§recent"
	SectionKeyProjects   = "§projects"
	ProjectKeyPrefix     = "proj:"
	SidebarDragThreshold = float32(4)
)
