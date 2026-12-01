// 会话列表活跃态、拖拽/菜单状态模型、分组排序与父子会话树构建。
package main

import (
	"slices"
	"sort"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/project"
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
	groupMarkNone    groupActivityMark = ""
	groupMarkRunning groupActivityMark = "running"
	groupMarkFailed  groupActivityMark = "failed"
	groupMarkDone    groupActivityMark = "done"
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
	sessionID         string
	fromPoint         bool
	belowAnchor       bool
	point             ui.Point
	moveAnchorHandle  ui.Handle
	moveLeaveAt       time.Time
	movePointerInside bool
	moveRowWasHovered bool
}

type sessionRenameState struct {
	sessionID string
	draft     string
	saving    bool
	errText   string
	input     ui.Handle
}

type sessionDeleteState struct {
	sessionID string
	title     string
	messages  int
}

const sidebarDragThreshold = float32(4)

type sidebarProjectDragState struct {
	active  bool
	started bool
	projID  string
	from    int
	to      int
	startY  float32
	deltaY  float32
}

type sidebarSessionDragState struct {
	active    bool
	started   bool
	projectID string
	sessionID string
	from      int
	to        int
	startY    float32
	deltaY    float32
	rootIDs   []string
}

type sessionTreeNode struct {
	summary  session.Summary
	children []session.Summary
}

type sessionListState struct {
	activity         map[string]sessionActivity
	menu             *sessionMenuState
	rename           *sessionRenameState
	confirmDelete    *sessionDeleteState
	collapsedParents map[string]bool

	projectSortMenuOpen  bool
	projectSortBtnHandle ui.Handle

	projDrag          sidebarProjectDragState
	sessDrag          sidebarSessionDragState
	projRects         map[string]ui.Rect
	sessRects         map[string]ui.Rect
	suppressNextClick bool
}

func newSessionListState() sessionListState {
	return sessionListState{
		activity:         map[string]sessionActivity{},
		collapsedParents: map[string]bool{},
		projRects:        map[string]ui.Rect{},
		sessRects:        map[string]ui.Rect{},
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

// groupedSidebarSessions 把未归档会话分成「置顶」、各「项目」分组和未归属项目的「聊天」三段。
// 置顶和聊天按最近更新倒序排；项目内会话按项目自身或全局排序方式（最近更新 / 最近创建 / 手动顺序）排列。
func (a *app) groupedSidebarSessions() (pinned []session.Summary, byProject map[string][]session.Summary, loose []session.Summary) {
	validProjects := make(map[string]*project.Project, len(a.projects))
	for i := range a.projects {
		validProjects[a.projects[i].ID] = &a.projects[i]
	}
	byProject = make(map[string][]session.Summary, len(a.projects))
	for _, s := range a.sessions {
		if s.Archived {
			continue
		}
		if s.Pinned {
			pinned = append(pinned, s)
			continue
		}
		if s.ProjectID != "" && validProjects[s.ProjectID] != nil {
			byProject[s.ProjectID] = append(byProject[s.ProjectID], s)
			continue
		}
		loose = append(loose, s)
	}
	sort.SliceStable(pinned, func(i, j int) bool { return pinned[i].UpdatedAt > pinned[j].UpdatedAt })
	globalSort := a.prefs.projectSortMode()
	for pid := range byProject {
		list := byProject[pid]
		proj := validProjects[pid]
		mode := globalSort
		if proj != nil && proj.SortMode != "" {
			mode = proj.SortMode
		}
		sortProjectSessions(list, mode, proj)
		byProject[pid] = list
	}
	sort.SliceStable(loose, func(i, j int) bool { return loose[i].UpdatedAt > loose[j].UpdatedAt })
	return pinned, byProject, loose
}

func sortProjectSessions(list []session.Summary, mode string, proj *project.Project) {
	switch mode {
	case "created":
		sort.SliceStable(list, func(i, j int) bool { return list[i].CreatedAt > list[j].CreatedAt })
	case "manual":
		orderIdx := map[string]int{}
		if proj != nil {
			for idx, id := range proj.SessionOrder {
				orderIdx[id] = idx
			}
		}
		sort.SliceStable(list, func(i, j int) bool {
			oi, hasI := orderIdx[list[i].ID]
			oj, hasJ := orderIdx[list[j].ID]
			switch {
			case !hasI && !hasJ:
				// 新会话排在手动顺序最前，按创建时间倒序。
				return list[i].CreatedAt > list[j].CreatedAt
			case !hasI:
				return true
			case !hasJ:
				return false
			default:
				return oi < oj
			}
		})
	default:
		sort.SliceStable(list, func(i, j int) bool { return list[i].UpdatedAt > list[j].UpdatedAt })
	}
}

// buildSessionTree 把同组内的分叉/派生会话（ForkedFrom / SpawnedFrom）折叠到同组根会话下，统一缩进一层。
// 若来源不在同组（被置顶、归档、移出项目或删除），子会话自动作为独立根会话显示。
func buildSessionTree(list []session.Summary) []sessionTreeNode {
	if len(list) == 0 {
		return nil
	}
	byID := make(map[string]session.Summary, len(list))
	for _, s := range list {
		byID[s.ID] = s
	}
	rootOf := func(id string) string {
		cur := id
		visited := map[string]bool{cur: true}
		for {
			s, ok := byID[cur]
			if !ok {
				return id
			}
			pid := s.ParentID()
			if pid == "" {
				return cur
			}
			if _, exists := byID[pid]; !exists || visited[pid] {
				return cur
			}
			visited[pid] = true
			cur = pid
		}
	}

	childrenByRoot := map[string][]session.Summary{}
	roots := make([]session.Summary, 0, len(list))
	for _, s := range list {
		r := rootOf(s.ID)
		if r == s.ID {
			roots = append(roots, s)
		} else {
			childrenByRoot[r] = append(childrenByRoot[r], s)
		}
	}
	out := make([]sessionTreeNode, 0, len(roots))
	for _, r := range roots {
		out = append(out, sessionTreeNode{
			summary:  r,
			children: childrenByRoot[r.ID],
		})
	}
	return out
}

func (a *app) isParentSessionCollapsed(parentID string) bool {
	if a.sessionList.collapsedParents == nil {
		return false
	}
	return a.sessionList.collapsedParents[parentID]
}

func (a *app) toggleParentSessionCollapsed(parentID string) {
	if a.sessionList.collapsedParents == nil {
		a.sessionList.collapsedParents = map[string]bool{}
	}
	if a.sessionList.collapsedParents[parentID] {
		delete(a.sessionList.collapsedParents, parentID)
	} else {
		a.sessionList.collapsedParents[parentID] = true
	}
}

func (a *app) expandParentForSession(sessionID string) {
	if sessionID == "" || len(a.sessionList.collapsedParents) == 0 {
		return
	}
	cur := sessionID
	visited := map[string]bool{cur: true}
	for {
		s, ok := a.findSession(cur)
		if !ok {
			return
		}
		pid := s.ParentID()
		if pid == "" || visited[pid] {
			return
		}
		delete(a.sessionList.collapsedParents, pid)
		visited[pid] = true
		cur = pid
	}
}

// groupActivityOf 计算折叠分组标题右侧的状态摘要，次序对齐 activity.ts：在跑 > 失败 > 完成 > 无。
func (a *app) groupActivityOf(sessions []session.Summary) (mark groupActivityMark, runningCount int) {
	hasFailed := false
	hasDone := false
	for _, s := range sessions {
		if a.isRunning(s.ID) {
			runningCount++
		}
		switch a.sessionActivity(s.ID) {
		case activityFailed:
			hasFailed = true
		case activityDone:
			hasDone = true
		}
	}
	switch {
	case runningCount > 0:
		return groupMarkRunning, runningCount
	case hasFailed:
		return groupMarkFailed, 0
	case hasDone:
		return groupMarkDone, 0
	default:
		return groupMarkNone, 0
	}
}
