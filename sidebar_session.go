package main

import (
	"context"
	"math"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/locales"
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

	groupsCache sidebarGroupsCache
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

func fnvMixUint64(h, v uint64) uint64 {
	const prime = 1099511628211
	h ^= v
	return h * prime
}

func fnvMixString(h uint64, s string) uint64 {
	const prime = 1099511628211
	h = fnvMixUint64(h, uint64(len(s)))
	for i := 0; i < len(s); i++ {
		h ^= uint64(s[i])
		h *= prime
	}
	return h
}

func fnvMixBool(h uint64, b bool) uint64 {
	if b {
		return fnvMixUint64(h, 1)
	}
	return fnvMixUint64(h, 0)
}

func sidebarGroupsSignature(sessions []session.Summary, projects []project.Project, globalSort string) uint64 {
	h := uint64(14695981039346656037)
	h = fnvMixString(h, globalSort)
	h = fnvMixUint64(h, uint64(len(projects)))
	for i := range projects {
		pr := &projects[i]
		h = fnvMixString(h, pr.ID)
		h = fnvMixString(h, pr.SortMode)
		h = fnvMixUint64(h, uint64(len(pr.SessionOrder)))
		for _, id := range pr.SessionOrder {
			h = fnvMixString(h, id)
		}
	}
	h = fnvMixUint64(h, uint64(len(sessions)))
	for i := range sessions {
		s := &sessions[i]
		h = fnvMixString(h, s.ID)
		h = fnvMixString(h, s.Title)
		h = fnvMixString(h, s.ProjectID)
		h = fnvMixString(h, s.ForkedFrom)
		h = fnvMixString(h, s.SpawnedFrom)
		h = fnvMixBool(h, s.Pinned)
		h = fnvMixBool(h, s.Archived)
		h = fnvMixBool(h, s.Unread)
		h = fnvMixUint64(h, uint64(s.MessageCount))
		h = fnvMixUint64(h, uint64(s.CreatedAt))
		h = fnvMixUint64(h, uint64(s.UpdatedAt))
	}
	return h
}

func sessionTreeRootIDs(nodes []sessionTreeNode) []string {
	if len(nodes) == 0 {
		return nil
	}
	ids := make([]string, len(nodes))
	for i, n := range nodes {
		ids[i] = n.summary.ID
	}
	return ids
}

// sidebarGroups 返回带签名缓存的侧栏分组与父子会话树；会话/项目/排序方式未变化时直接复用。
func (a *app) sidebarGroups() *sidebarGroupsCache {
	globalSort := a.prefs.projectSortMode()
	sig := sidebarGroupsSignature(a.sessions, a.projects, globalSort)
	c := &a.sessionList.groupsCache
	if c.valid && c.sig == sig && c.sessionCount == len(a.sessions) && c.projectCount == len(a.projects) {
		return c
	}

	validProjects := make(map[string]*project.Project, len(a.projects))
	for i := range a.projects {
		validProjects[a.projects[i].ID] = &a.projects[i]
	}
	byProject := make(map[string][]session.Summary, len(a.projects))
	var pinned, loose []session.Summary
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
	projectTrees := make(map[string][]sessionTreeNode, len(byProject))
	projectRootIDs := make(map[string][]string, len(byProject))
	for pid := range byProject {
		list := byProject[pid]
		proj := validProjects[pid]
		mode := globalSort
		if proj != nil && proj.SortMode != "" {
			mode = proj.SortMode
		}
		sortProjectSessions(list, mode, proj)
		byProject[pid] = list
		tree := buildSessionTree(list)
		projectTrees[pid] = tree
		projectRootIDs[pid] = sessionTreeRootIDs(tree)
	}
	sort.SliceStable(loose, func(i, j int) bool { return loose[i].UpdatedAt > loose[j].UpdatedAt })
	pinnedTree := buildSessionTree(pinned)
	looseTree := buildSessionTree(loose)
	var allProjectSessions []session.Summary
	for _, proj := range a.projects {
		allProjectSessions = append(allProjectSessions, byProject[proj.ID]...)
	}

	*c = sidebarGroupsCache{
		valid:              true,
		sig:                sig,
		sessionCount:       len(a.sessions),
		projectCount:       len(a.projects),
		pinned:             pinned,
		pinnedTree:         pinnedTree,
		pinnedRootIDs:      sessionTreeRootIDs(pinnedTree),
		byProject:          byProject,
		projectTrees:       projectTrees,
		projectRootIDs:     projectRootIDs,
		allProjectSessions: allProjectSessions,
		loose:              loose,
		looseTree:          looseTree,
		looseRootIDs:       sessionTreeRootIDs(looseTree),
	}
	return c
}

// groupedSidebarSessions 把未归档会话分成「置顶」、各「项目」分组和未归属项目的「聊天」三段。
// 置顶和聊天按最近更新倒序排；项目内会话按项目自身或全局排序方式（最近更新 / 最近创建 / 手动顺序）排列。
func (a *app) groupedSidebarSessions() (pinned []session.Summary, byProject map[string][]session.Summary, loose []session.Summary) {
	g := a.sidebarGroups()
	return g.pinned, g.byProject, g.loose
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
	var visited map[string]bool
	rootOf := func(s session.Summary) string {
		pid := s.ParentID()
		if pid == "" {
			return s.ID
		}
		if _, exists := byID[pid]; !exists {
			return s.ID
		}
		if visited == nil {
			visited = make(map[string]bool, 4)
		} else {
			clear(visited)
		}
		cur := s.ID
		visited[cur] = true
		for {
			item, ok := byID[cur]
			if !ok {
				return s.ID
			}
			parent := item.ParentID()
			if parent == "" {
				return cur
			}
			if _, exists := byID[parent]; !exists || visited[parent] {
				return cur
			}
			visited[parent] = true
			cur = parent
		}
	}

	var childrenByRoot map[string][]session.Summary
	roots := make([]session.Summary, 0, len(list))
	for _, s := range list {
		r := rootOf(s)
		if r == s.ID {
			roots = append(roots, s)
		} else {
			if childrenByRoot == nil {
				childrenByRoot = map[string][]session.Summary{}
			}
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

// buildProjectSortMenu 画「项目」标题右侧的列表排序与展开/收起菜单。
func (a *app) buildProjectSortMenu(c *ui.Context, p palette) {
	if !a.sessionList.projectSortMenuOpen {
		return
	}
	m := locales.In(c.Locale())
	curMode := a.prefs.projectSortMode()
	a.buildPopover(c, p, popoverSpec{
		key:          "project-sort-menu",
		anchorHandle: a.sessionList.projectSortBtnHandle,
		placement:    popoverBottom,
		align:        popoverAlignEnd,
		width:        popoverWidthCompact,
		role:         ui.RoleMenu,
		label:        m.ProjectSortMenuLabel(),
		onClose:      func() { a.sessionList.projectSortMenuOpen = false },
		body: func(_ ui.Element) {
			sortOpts := []struct {
				mode  string
				label string
			}{
				{"updated", m.ProjectSortUpdated()},
				{"created", m.ProjectSortCreated()},
				{"manual", m.ProjectSortManual()},
			}
			for _, opt := range sortOpts {
				mode := opt.mode
				popoverMenuItem(c, p, popoverMenuItemSpec{
					key:      "psort-" + mode,
					icon:     iconListOrdered,
					title:    opt.label,
					selected: curMode == mode,
					onClick: func() {
						a.sessionList.projectSortMenuOpen = false
						a.setGlobalProjectSortMode(mode)
					},
				})
			}
			popoverMenuSeparator(c, p)
			popoverMenuItem(c, p, popoverMenuItemSpec{
				key:   "psort-expand-all",
				icon:  iconFolderOpen,
				title: m.ProjectExpandAll(),
				onClick: func() {
					a.sessionList.projectSortMenuOpen = false
					a.setAllProjectsCollapsed(false)
				},
			})
			popoverMenuItem(c, p, popoverMenuItemSpec{
				key:   "psort-collapse-all",
				icon:  iconFolder,
				title: m.ProjectCollapseAll(),
				onClick: func() {
					a.sessionList.projectSortMenuOpen = false
					a.setAllProjectsCollapsed(true)
				},
			})
		},
	})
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

func (a *app) replaceSessionSummary(updated session.Summary) {
	for i := range a.sessions {
		if a.sessions[i].ID == updated.ID {
			a.sessions[i] = updated
			return
		}
	}
}

func (a *app) closeSessionMenu() {
	a.sessionList.menu = nil
	a.sessionMoveSubmenu = false
}

func (a *app) openSessionMenuAtAnchor(sessionID string) {
	a.closeTransientPopovers()
	a.sessionList.menu = &sessionMenuState{
		sessionID: sessionID,
	}
}

func (a *app) openSessionMenuBelowAnchor(sessionID string) {
	a.closeTransientPopovers()
	a.sessionList.menu = &sessionMenuState{
		sessionID:   sessionID,
		belowAnchor: true,
	}
}

func (a *app) openSessionMenuAtPoint(sessionID string, pt ui.Point) {
	a.closeTransientPopovers()
	a.sessionList.menu = &sessionMenuState{
		sessionID: sessionID,
		fromPoint: true,
		point:     pt,
	}
}

func (a *app) openSessionRename(c *ui.Context, s session.Summary) {
	a.closeSessionMenu()
	state := &sessionRenameState{
		sessionID: s.ID,
		draft:     s.Title,
	}
	a.sessionList.rename = state
	state.input.SelectAll(c)
}

func (a *app) openSessionDeleteConfirm(s session.Summary) {
	a.closeSessionMenu()
	title := s.Title
	if title == "" {
		title = locales.TrayNewSessionFallback()
	}
	count := s.MessageCount
	if view := a.views[s.ID]; view != nil && len(view.messages) > count {
		count = len(view.messages)
	}
	a.sessionList.confirmDelete = &sessionDeleteState{
		sessionID: s.ID,
		title:     title,
		messages:  count,
	}
}

func (a *app) setSessionPinned(id string, pinned bool) {
	for i := range a.sessions {
		if a.sessions[i].ID == id {
			a.sessions[i].Pinned = pinned
			break
		}
	}
	if a.store == nil {
		return
	}
	store, update := a.store, a.update
	go func() {
		updated, err := store.SetPinned(context.Background(), id, pinned)
		update(func() {
			if err != nil {
				a.errorText = err.Error()
				a.reloadSessions()
				return
			}
			a.replaceSessionSummary(updated)
		})
	}()
}

func (a *app) setSessionUnread(id string, unread bool) {
	for i := range a.sessions {
		if a.sessions[i].ID == id {
			a.sessions[i].Unread = unread
			break
		}
	}
	if a.store == nil {
		return
	}
	store, update := a.store, a.update
	go func() {
		updated, err := store.SetUnread(context.Background(), id, unread)
		update(func() {
			if err != nil {
				a.errorText = err.Error()
				a.reloadSessions()
				return
			}
			a.replaceSessionSummary(updated)
		})
	}()
}

func (a *app) setSessionArchived(id string, archived bool) {
	wasArchived := false
	for i := range a.sessions {
		if a.sessions[i].ID == id {
			wasArchived = a.sessions[i].Archived
			a.sessions[i].Archived = archived
			break
		}
	}
	if archived {
		if view := a.views[id]; view != nil && view.cancel != nil {
			view.cancel()
		}
		a.syncKeepAwake()
		a.setSessionActivity(id, activityNone)
		if a.sessionList.menu != nil && a.sessionList.menu.sessionID == id {
			a.closeSessionMenu()
		}
		a.onSessionArchivedOrDeleted(id, false, wasArchived)
		// 刚从未归档变成归档且正停在它上面：切回新对话（对齐旧 Plume sessions.ts）。
		if !wasArchived && a.currentID == id {
			a.currentID = ""
			a.welcomeShown++
			if a.historyIdx >= 0 && a.historyIdx < len(a.history) && a.history[a.historyIdx] == id {
				a.history[a.historyIdx] = ""
			}
			a.restoreSessionPanelState("")
		}
	}
	if a.refreshTray != nil {
		a.refreshTray()
	}
	if a.store == nil {
		return
	}
	store, update := a.store, a.update
	go func() {
		updated, err := store.SetArchived(context.Background(), id, archived)
		update(func() {
			if err != nil {
				a.errorText = err.Error()
				a.reloadSessions()
				return
			}
			a.replaceSessionSummary(updated)
		})
	}()
}

func (a *app) submitSessionRename() {
	st := a.sessionList.rename
	if st == nil || st.saving {
		return
	}
	trimmed := strings.TrimSpace(st.draft)
	if trimmed == "" {
		return
	}
	id := st.sessionID
	if a.store == nil {
		for i := range a.sessions {
			if a.sessions[i].ID == id {
				a.sessions[i].Title = trimmed
				a.sessions[i].TitleEdited = true
				break
			}
		}
		a.sessionList.rename = nil
		return
	}
	st.saving = true
	st.errText = ""
	store, update := a.store, a.update
	go func() {
		updated, err := store.Rename(context.Background(), id, trimmed)
		update(func() {
			if err != nil {
				if a.sessionList.rename == st {
					st.saving = false
					st.errText = err.Error()
				}
				return
			}
			a.replaceSessionSummary(updated)
			if a.refreshTray != nil {
				a.refreshTray()
			}
			if a.sessionList.rename == st {
				a.sessionList.rename = nil
			}
		})
	}()
}

func (a *app) deleteSession(id string) {
	if view := a.views[id]; view != nil {
		if view.cancel != nil {
			view.cancel()
		}
		delete(a.views, id)
	}
	delete(a.drafts, id)
	a.syncKeepAwake()
	a.setSessionActivity(id, activityNone)
	if a.sessionList.menu != nil && a.sessionList.menu.sessionID == id {
		a.closeSessionMenu()
	}

	filtered := a.sessions[:0]
	for _, s := range a.sessions {
		if s.ID != id {
			filtered = append(filtered, s)
		}
	}
	a.sessions = filtered

	a.onSessionArchivedOrDeleted(id, true, false)
	a.pruneHistorySession(id)
	if a.currentID == id {
		a.currentID = ""
		a.welcomeShown++
		if len(a.history) == 0 || a.history[a.historyIdx] != "" {
			if a.historyIdx < len(a.history)-1 {
				a.history = a.history[:a.historyIdx+1]
			}
			a.history = append(a.history, "")
			a.historyIdx = len(a.history) - 1
		}
		a.restoreSessionPanelState("")
	}
	if a.refreshTray != nil {
		a.refreshTray()
	}

	if a.store == nil {
		return
	}
	store, update := a.store, a.update
	go func() {
		err := store.Delete(context.Background(), id)
		update(func() {
			if err != nil {
				a.errorText = err.Error()
				a.reloadSessions()
			}
		})
	}()
}

func (a *app) pruneHistorySession(deletedID string) {
	cleaned := make([]string, 0, len(a.history))
	newIdx := 0
	for i, id := range a.history {
		if id == deletedID {
			continue
		}
		if len(cleaned) > 0 && cleaned[len(cleaned)-1] == id {
			if i <= a.historyIdx {
				newIdx = len(cleaned) - 1
			}
			continue
		}
		cleaned = append(cleaned, id)
		if i <= a.historyIdx {
			newIdx = len(cleaned) - 1
		}
	}
	if len(cleaned) == 0 {
		cleaned = []string{""}
		newIdx = 0
	}
	a.history = cleaned
	a.historyIdx = min(max(0, newIdx), len(cleaned)-1)
}

func (a *app) historyStepTarget(delta int) (idx int, ok bool) {
	if delta == 0 {
		return 0, false
	}
	step := 1
	if delta < 0 {
		step = -1
	}
	for i := a.historyIdx + step; i >= 0 && i < len(a.history); i += step {
		id := a.history[i]
		if id == "" {
			return i, true
		}
		if _, exists := a.findSession(id); exists {
			return i, true
		}
	}
	return 0, false
}

func (a *app) canStepHistory(delta int) bool {
	_, ok := a.historyStepTarget(delta)
	return ok
}

// buildSessionMenu 画对齐旧 Plume SessionMenu.tsx + Popover.tsx 的 190px 动作菜单。
func (a *app) buildSessionMenu(c *ui.Context, p palette) {
	menu := a.sessionList.menu
	if menu == nil {
		return
	}
	summary, ok := a.findSession(menu.sessionID)
	if !ok {
		a.closeSessionMenu()
		return
	}
	m := locales.In(c.Locale())

	hasMoveSubmenu := !summary.Archived && len(a.projects) > 0
	if !hasMoveSubmenu {
		a.sessionMoveSubmenu = false
		menu.moveLeaveAt = time.Time{}
		menu.movePointerInside = false
		menu.moveRowWasHovered = false
	} else if a.sessionMoveSubmenu && !menu.moveLeaveAt.IsZero() && c.Now().Sub(menu.moveLeaveAt) >= sessionSubmenuLeaveDelay {
		a.sessionMoveSubmenu = false
		menu.moveLeaveAt = time.Time{}
		menu.movePointerInside = false
	}

	spec := popoverSpec{
		key:       "session-menu-" + summary.ID,
		placement: popoverRight,
		align:     popoverAlignStart,
		width:     sessionMenuWidth,
		role:      ui.RoleMenu,
		label:     m.SessionMenuLabel(),
		onClose:   func() { a.closeSessionMenu() },
	}
	switch {
	case menu.fromPoint:
		spec.fromPoint = true
		spec.point = menu.point
		spec.placement = popoverBottom
	case menu.belowAnchor:
		spec.anchorHandle = a.chatTitleMenuHandle
		spec.columnHandle = a.chatPaneHandle
		spec.placement = popoverBottom
		spec.handleEscape = true
		spec.onCard = func(card ui.Element) {
			if card.OverlayShortcut(0, ui.KeyEscape) {
				a.closeSessionMenu()
				a.chatTitleMenuHandle.Focus(c)
			}
		}
	default:
		spec.anchorHandle = a.sessionMenuAnchorHandle
	}

	var parentCardHovered bool
	prevOnCard := spec.onCard
	spec.onCard = func(card ui.Element) {
		parentCardHovered = card.Hovered()
		if prevOnCard != nil {
			prevOnCard(card)
		}
	}

	var moveRowHovered bool
	rowRadius := popoverRowRadius(p)
	spec.body = func(_ ui.Element) {
		if !summary.Archived {
			pinIcon, pinLabel := iconPin, m.SessionMenuPin()
			if summary.Pinned {
				pinIcon, pinLabel = iconPinOff, m.SessionMenuUnpin()
			}
			a.sessionMenuItem(c, "smenu-pin", pinIcon, pinLabel, false, rowRadius, p, func() {
				a.closeSessionMenu()
				a.setSessionPinned(summary.ID, !summary.Pinned)
			})
		}
		a.sessionMenuItem(c, "smenu-rename", iconPencil, m.SessionMenuRename(), false, rowRadius, p, func() {
			a.openSessionRename(c, summary)
		})
		archiveIcon, archiveLabel := iconArchive, m.SessionMenuArchive()
		if summary.Archived {
			archiveIcon, archiveLabel = iconArchiveRestore, m.SettingsArchivedRestore()
		}
		a.sessionMenuItem(c, "smenu-archive", archiveIcon, archiveLabel, false, rowRadius, p, func() {
			a.closeSessionMenu()
			a.setSessionArchived(summary.ID, !summary.Archived)
		})
		if !summary.Archived {
			readIcon, readLabel := iconMail, m.SessionMenuMarkUnread()
			if summary.Unread {
				readIcon, readLabel = iconMailOpen, m.SessionMenuMarkRead()
			}
			a.sessionMenuItem(c, "smenu-unread", readIcon, readLabel, false, rowRadius, p, func() {
				a.closeSessionMenu()
				a.setSessionUnread(summary.ID, !summary.Unread)
			})
			if hasMoveSubmenu {
				moveBtn := popoverMenuItem(c, p, popoverMenuItemSpec{
					key:           "smenu-move-toggle",
					icon:          iconFolderInput,
					title:         m.SessionMenuMoveToProject(),
					active:        a.sessionMoveSubmenu,
					trailingIcon:  iconChevron,
					trailingSize:  13,
					trailingColor: p.inkFaint,
					anchor:        &menu.moveAnchorHandle,
					onClick: func() {
						a.sessionMoveSubmenu = true
						menu.moveLeaveAt = time.Time{}
						menu.movePointerInside = moveRowHovered
					},
				})
				moveRowHovered = moveBtn.Hovered()
				if moveRowHovered {
					if !menu.moveRowWasHovered {
						a.sessionMoveSubmenu = true
					}
					if a.sessionMoveSubmenu {
						menu.moveLeaveAt = time.Time{}
						menu.movePointerInside = true
					}
				}
				menu.moveRowWasHovered = moveRowHovered
			}
		}

		popoverMenuSeparator(c, p)
		a.sessionMenuItem(c, "smenu-open-window", iconExternalLink, m.SessionMenuOpenInNewWindow(), false, rowRadius, p, func() {
			a.closeSessionMenu()
			a.openSessionWindow(summary.ID)
		})

		popoverMenuSeparator(c, p)
		a.sessionMenuItem(c, "smenu-export-md", iconFileText, m.SessionMenuExportMarkdown(), false, rowRadius, p, func() {
			a.closeSessionMenu()
			a.exportSessionMarkdown(summary.ID)
		})
		a.sessionMenuItem(c, "smenu-export-db", iconDownload, m.SessionMenuExportSQLite(), false, rowRadius, p, func() {
			a.closeSessionMenu()
			a.exportSessionSQLite(summary.ID)
		})
		a.sessionMenuItem(c, "smenu-copy-id", iconCopy, m.SessionMenuCopyID(), false, rowRadius, p, func() {
			c.WriteClipboard(summary.ID)
			a.closeSessionMenu()
			a.pushToast(ui.Toast{Title: m.SessionMenuCopiedIDToast(), Type: "success"})
		})

		popoverMenuSeparator(c, p)
		a.sessionMenuItem(c, "smenu-delete", iconTrash2, m.CommonDelete(), true, rowRadius, p, func() {
			a.openSessionDeleteConfirm(summary)
		})
	}
	a.buildPopover(c, p, spec)

	if a.sessionList.menu != menu || !hasMoveSubmenu || !a.sessionMoveSubmenu {
		return
	}

	var submenuHovered bool
	a.buildPopover(c, p, popoverSpec{
		key:          "session-move-submenu-" + summary.ID,
		anchorHandle: menu.moveAnchorHandle,
		placement:    popoverRight,
		align:        popoverAlignStart,
		width:        sessionMenuWidth,
		maxHeight:    popoverMaxHeight,
		role:         ui.RoleMenu,
		label:        m.SessionMoveTargetLabel(),
		onClose: func() {
			a.sessionMoveSubmenu = false
			menu.moveLeaveAt = time.Time{}
			menu.movePointerInside = false
		},
		onCard: func(card ui.Element) {
			submenuHovered = card.Hovered()
		},
		body: func(_ ui.Element) {
			popoverMenuItem(c, p, popoverMenuItemSpec{
				key:          "smenu-move-none",
				icon:         iconMessagesSquare,
				title:        m.SessionMoveNoProject(),
				selected:     summary.ProjectID == "",
				trailingSize: 14,
				onClick: func() {
					a.closeSessionMenu()
					a.moveSessionToProject(summary.ID, "")
				},
			})
			for _, proj := range a.projects {
				prj := proj
				popoverMenuItem(c, p, popoverMenuItemSpec{
					key:          "smenu-move-" + prj.ID,
					icon:         iconFolderOpen,
					title:        prj.Name,
					selected:     summary.ProjectID == prj.ID,
					trailingSize: 14,
					onClick: func() {
						a.closeSessionMenu()
						a.moveSessionToProject(summary.ID, prj.ID)
					},
				})
			}
		},
	})

	if a.sessionList.menu != menu || !a.sessionMoveSubmenu {
		return
	}
	if moveRowHovered || submenuHovered {
		menu.movePointerInside = true
		menu.moveLeaveAt = time.Time{}
	} else if menu.movePointerInside || parentCardHovered {
		if menu.moveLeaveAt.IsZero() {
			menu.moveLeaveAt = c.Now()
			c.After(sessionSubmenuLeaveDelay)
		} else if elapsed := c.Now().Sub(menu.moveLeaveAt); elapsed < sessionSubmenuLeaveDelay {
			c.After(sessionSubmenuLeaveDelay - elapsed)
		}
	}
}

func (a *app) sessionMenuItem(c *ui.Context, key string, icon *ui.SVG, label string, danger bool, _ float32, p palette, onClick func()) {
	popoverMenuItem(c, p, popoverMenuItemSpec{
		key:     key,
		icon:    icon,
		title:   label,
		danger:  danger,
		onClick: onClick,
	})
}

// buildSessionRenameDialog 画对齐旧 Plume SessionMenu.tsx + Dialog.tsx 的 420px 重命名弹窗。
func (a *app) buildSessionRenameDialog(c *ui.Context, p palette) {
	st := a.sessionList.rename
	if st == nil {
		return
	}
	m := locales.In(c.Locale())
	estH := float32(196)
	if st.errText != "" {
		estH = 220
	}
	canSave := !st.saving && strings.TrimSpace(st.draft) != ""

	a.buildModalDialog(c, p, modalDialogSpec{
		backdropKey: "rename-backdrop",
		dialogKey:   "rename-dialog",
		label:       m.SessionRenameTitle(),
		width:       sessionRenameDialogW,
		estHeight:   estH,
		blockClose:  st.saving,
		onClose:     func() { a.sessionList.rename = nil },
		body: func() {
			ui.Column(c).FillWidth().Padding(20, 20, 0, 20).Children(func() {
				ui.Text(c, m.SessionRenameTitle()).FontSize(14).FontWeight(500).TextColor(p.ink)
			})
			ui.Column(c).FillWidth().Padding(16, 20, 0, 20).Gap(6).Children(func() {
				ui.Text(c, m.SessionRenameFieldLabel()).FontSize(13).FontWeight(500).TextColor(p.ink)
				field := ui.Row(c.Key("rename-input-box")).FillWidth().Height(34).Padding(0, 12).Radius(p.rBtn).AlignItems(ui.Center)
				borderCol := p.lineFloat
				if st.errText != "" {
					borderCol = p.danger
				} else if st.input.Focused(c) || field.Hovered() {
					borderCol = p.inkFaint.Alpha(0.55)
				}
				field.Border(1, borderCol).Transition(motion.FieldFocus()).Children(func() {
					prev := st.draft
					in := ui.TextInputBase(c.Key("rename-input"), &st.draft).
						Label(m.SessionRenameFieldLabel()).Placeholder(m.SessionRenamePlaceholder()).PlaceholderColor(p.inkFaint).
						FontSize(14).TextColor(p.ink).Grow(1).MinWidth(0).
						Disabled(st.saving).Bind(&st.input)
					in.OnTextKey(func(k ui.TextKey) bool {
						if k.Mods == 0 && k.Key == ui.KeyEnter {
							a.submitSessionRename()
							return true
						}
						if k.Mods == 0 && k.Key == ui.KeyEscape && !st.saving {
							a.sessionList.rename = nil
							return true
						}
						return false
					})
					if st.draft != prev && st.errText != "" {
						st.errText = ""
					}
				})
				if st.errText != "" {
					ui.Text(c, st.errText).FontSize(12).TextColor(p.danger)
				}
			})
			ui.Row(c).FillWidth().Padding(20).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Spacer(c)
				a.dialogActionButton(c, "rename-cancel", m.CommonCancel(), dialogToneSecondary, st.saving, p, func() {
					a.sessionList.rename = nil
				})
				a.dialogActionButton(c, "rename-save", m.CommonSave(), dialogTonePrimary, !canSave, p, func() {
					a.submitSessionRename()
				})
			})
		},
	})
}

// buildSessionDeleteDialog 画对齐旧 Plume Confirm.tsx + delete-session.tsx 的 400px 删除确认框。
func (a *app) buildSessionDeleteDialog(c *ui.Context, p palette) {
	st := a.sessionList.confirmDelete
	if st == nil {
		return
	}
	m := locales.In(c.Locale())
	sessionID := st.sessionID
	a.buildConfirmDialog(c, p, confirmDialogSpec{
		backdropKey:  "delete-backdrop",
		dialogKey:    "delete-dialog",
		width:        sessionDeleteDialogW,
		estHeight:    168,
		icon:         iconTriangleAlert,
		iconSize:     20,
		iconColor:    p.danger,
		title:        m.SessionDeleteTitle(),
		detail:       m.SessionDeleteDetail(st.title, st.messages),
		detailSize:   14,
		detailLH:     1.55,
		cancelKey:    "delete-cancel",
		confirmKey:   "delete-confirm",
		confirmLabel: m.CommonDelete(),
		confirmTone:  dialogToneDanger,
		onCancel:     func() { a.sessionList.confirmDelete = nil },
		onConfirm: func() {
			a.sessionList.confirmDelete = nil
			a.deleteSession(sessionID)
		},
	})
}

func sessionExactTime(at time.Time) string {
	return at.Local().Format("2006/01/02 15:04")
}

// sessionAge 对齐旧 Plume relative-time.ts 的 shortRelativeTime：分钟/小时/天/个月/年，不带「前」。
func sessionAge(at, now time.Time) string {
	return sessionAgeFor(locales.In(i18n.Locale()), at, now)
}

func sessionAgeFor(m locales.Messages, at, now time.Time) string {
	minutes := int(math.Round(now.Sub(at).Minutes()))
	if minutes < 1 {
		return m.RelativeTimeJustNow()
	}
	if minutes < 60 {
		return m.RelativeTimeMinutes(minutes)
	}
	hours := int(math.Round(float64(minutes) / 60.0))
	if hours < 24 {
		return m.RelativeTimeHours(hours)
	}
	days := int(math.Round(float64(hours) / 24.0))
	if days < 30 {
		return m.RelativeTimeDays(days)
	}
	months := int(math.Round(float64(days) / 30.0))
	if months < 12 {
		return m.RelativeTimeMonths(months)
	}
	years := int(math.Round(float64(months) / 12.0))
	return m.RelativeTimeYears(years)
}
