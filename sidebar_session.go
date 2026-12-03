// sidebar_session.go 定义侧栏会话活动态、菜单/弹窗/拖拽状态与分组折叠控制。
package main

import (
	"slices"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/session"
)

// 会话列表分组、活动记号、操作动作与浮层（会话菜单、重命名、删除确认），
// 对齐旧 Plume 的 grouping.ts、activity.ts、SessionMenu.tsx、Dialog.tsx、Confirm.tsx。

type sessionActivity string

const (
	activityNone   sessionActivity = ""
	activityDone   sessionActivity = "done"
	activityFailed sessionActivity = "failed"
)

type groupActivityMark string

const (
	groupMarkNone     groupActivityMark = ""
	groupMarkApproval groupActivityMark = "approval"
	groupMarkRunning  groupActivityMark = "running"
	groupMarkFailed   groupActivityMark = "failed"
	groupMarkDone     groupActivityMark = "done"
)

const (
	sectionKeyPinned = "§pinned"
	sectionKeyRecent = "§recent"

	sessionMenuWidth                 = popoverWidthCompact    // MENU_WIDTH.compact
	sessionMenuInset                 = popoverMenuInset       // --plume-menu-inset
	sessionMenuRowHeight             = popoverMenuRowH        // --plume-menu-row
	sessionRenameDialogW     float32 = 420                    // RENAME_DIALOG_WIDTH
	sessionDeleteDialogW     float32 = 400                    // CONFIRM_WIDTH
	sessionTimeRefreshStep           = 30 * time.Second       // TimeAgo TICK_MS
	sessionSubmenuLeaveDelay         = 160 * time.Millisecond // 对齐旧 Plume SessionMenu.tsx：离开后留 160ms 宽限，斜移进子菜单不误关
)

type sessionMenuState struct {
	sessionID           string
	anchorKey           string
	fromPoint           bool
	belowAnchor         bool
	point               ui.Point
	mode                string // "" 主菜单 | "projects" 原地切换的项目页
	openInSubmenu       bool
	openInAnchorHandle  ui.Handle
	openInLeaveAt       time.Time
	openInPointerInside bool
	openInRowWasHovered bool
}

type sessionRenameState struct {
	sessionID string
	draft     string
	saving    bool
	errText   string
	input     ui.Handle
}

type sessionDeleteState struct {
	sessionID   string
	title       string
	messages    int
	descendants []string
}

const sidebarDragThreshold = float32(4)

type sidebarProjectDragState struct {
	active   bool
	started  bool
	projID   string
	title    string
	from     int
	to       int
	startX   float32
	startY   float32
	deltaX   float32
	deltaY   float32
	pointerX float32
	pointerY float32
}

type sidebarSessionDragState struct {
	active    bool
	started   bool
	projectID string
	sessionID string
	title     string
	from      int
	to        int
	startX    float32
	startY    float32
	deltaX    float32
	deltaY    float32
	pointerX  float32
	pointerY  float32
	rootIDs   []string
}

type sessionTreeNode struct {
	summary  session.Summary
	children []session.Summary
}

// sidebarGroupsCache 缓存侧栏分组、排序与父子会话树，签名未变时每帧零排序零重分配。
type sidebarGroupsCache struct {
	valid              bool
	sig                uint64
	sessionCount       int
	projectCount       int
	pinned             []session.Summary
	pinnedTree         []sessionTreeNode
	pinnedRootIDs      []string
	byProject          map[string][]session.Summary
	projectTrees       map[string][]sessionTreeNode
	projectRootIDs     map[string][]string
	allProjectSessions []session.Summary
	loose              []session.Summary
	looseTree          []sessionTreeNode
	looseRootIDs       []string
}

type sessionListState struct {
	activity      map[string]sessionActivity
	menu          *sessionMenuState
	rename        *sessionRenameState
	confirmDelete *sessionDeleteState

	projectSortMenuOpen  bool
	projectSortBtnHandle ui.Handle
	shownByProject       map[string]int

	projDrag  sidebarProjectDragState
	sessDrag  sidebarSessionDragState
	projRects map[string]ui.Rect
	sessRects map[string]ui.Rect

	hoverCard   sidebarHoverCardState
	groupsCache sidebarGroupsCache
}

func newSessionListState() sessionListState {
	return sessionListState{
		activity:       map[string]sessionActivity{},
		shownByProject: map[string]int{},
		projRects:      map[string]ui.Rect{},
		sessRects:      map[string]ui.Rect{},
	}
}

func (a *app) hasSessionDialog() bool {
	return a.sessionList.rename != nil || a.sessionList.confirmDelete != nil
}

func (a *app) hasSessionOverlay() bool {
	return a.sessionList.menu != nil || a.hasSessionDialog()
}

func (a *app) findSession(id string) (session.Summary, bool) {
	for _, s := range a.sessions {
		if s.ID == id {
			return s, true
		}
	}
	return session.Summary{}, false
}

func (a *app) sessionActivity(id string) sessionActivity {
	if a.sessionList.activity == nil {
		return activityNone
	}
	return a.sessionList.activity[id]
}

func (a *app) setSessionActivity(id string, mark sessionActivity) {
	if id == "" {
		return
	}
	if a.sessionList.activity == nil {
		a.sessionList.activity = map[string]sessionActivity{}
	}
	if mark == activityNone {
		delete(a.sessionList.activity, id)
		return
	}
	a.sessionList.activity[id] = mark
}

// markSessionViewed 在用户主动打开某个会话时清除未查看记号与手动未读标记（对齐旧 Plume sessions.ts:select）。
func (a *app) markSessionViewed(id string) {
	if id == "" {
		return
	}
	a.setSessionActivity(id, activityNone)
	if s, ok := a.findSession(id); ok && s.Unread {
		a.setSessionUnread(id, false)
	}
}

func (a *app) isSectionCollapsed(key string) bool {
	return slices.Contains(a.prefs.CollapsedSections, key)
}

func (a *app) toggleSectionCollapsed(key string) {
	idx := slices.Index(a.prefs.CollapsedSections, key)
	if idx >= 0 {
		a.prefs.CollapsedSections = append(a.prefs.CollapsedSections[:idx], a.prefs.CollapsedSections[idx+1:]...)
	} else {
		a.prefs.CollapsedSections = append(a.prefs.CollapsedSections, key)
	}
	a.savePreferences()
}
