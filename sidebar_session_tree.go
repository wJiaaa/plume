// sidebar_session_tree.go 实现侧栏会话分组 FNV 签名缓存、项目内排序、父子分叉树构建与组状态汇总。
package main

import (
	"fmt"
	"sort"

	"github.com/egoist/mygo/ui"

	"plume/internal/locales"
	"plume/internal/project"
	"plume/internal/session"
)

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
	sig = fnvMixString(sig, a.currentID)
	sig = fnvMixUint64(sig, uint64(len(a.drafts)))
	for _, s := range a.sessions {
		if a.sessionIsActivelyRunningOrWaiting(s.ID) {
			sig = fnvMixString(sig, "run:"+s.ID)
		}
	}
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
		if s.Archived || !a.shouldShowSessionInSidebar(s) {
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

// groupActivityOf 计算折叠分组标题右侧的状态摘要，次序对齐 activity.ts：等批准 > 在跑 > 失败 > 完成 > 无。
func (a *app) groupActivityOf(sessions []session.Summary) (mark groupActivityMark, activeCount int) {
	approvalCount := 0
	runningCount := 0
	hasFailed := false
	hasDone := false
	for _, s := range sessions {
		if a.hasPendingApprovalForSession(s.ID) {
			approvalCount++
		}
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
	case approvalCount > 0:
		return groupMarkApproval, approvalCount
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

func (a *app) buildGroupActivity(c *ui.Context, sessions []session.Summary, count int, countColor ui.Color, p palette) {
	m := locales.In(c.Locale())
	mark, activeCount := a.groupActivityOf(sessions)
	switch mark {
	case groupMarkApproval:
		a.groupActivityDot(c, m.SidebarGroupApproval(activeCount), p.warning)
	case groupMarkRunning:
		tip := m.SidebarGroupRunning(activeCount)
		ui.Box(c).Size(14, 14).Center().Label(tip).Tooltip(tip).Children(func() {
			drawActionSpinner(c, 14, p.accent, a.reduceMotion(c))
		})
	case groupMarkFailed:
		a.groupActivityDot(c, m.SidebarStatusFailedUnread(), p.danger)
	case groupMarkDone:
		a.groupActivityDot(c, m.SidebarStatusDoneUnread(), p.ok)
	default:
		if count > 0 {
			ui.Text(c, fmt.Sprintf("%d", count)).FontSize(12).TextColor(countColor).SingleLine()
		}
	}
}

func (a *app) groupActivityDot(c *ui.Context, tip string, col ui.Color) {
	ui.Box(c).Size(14, 14).Center().Label(tip).Tooltip(tip).Children(func() {
		statusDot(c, 7, col, false)
	})
}
