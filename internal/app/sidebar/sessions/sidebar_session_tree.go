// sidebar_session_tree.go 实现侧栏会话分组 FNV 签名缓存、项目内排序、父子分叉树构建与组状态汇总。
package sessions

import (
	"fmt"
	"sort"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/core/session"
	"plume/internal/core/workspace/project"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func sidebarGroupsSignature(sessions []session.Summary, projects []project.Project, globalSort string) uint64 {
	h := uint64(14695981039346656037)
	h = kit.FnvMixString(h, globalSort)
	h = kit.FnvMixUint64(h, uint64(len(projects)))
	for i := range projects {
		pr := &projects[i]
		h = kit.FnvMixString(h, pr.ID)
		h = kit.FnvMixString(h, pr.SortMode)
		h = kit.FnvMixUint64(h, uint64(len(pr.SessionOrder)))
		for _, id := range pr.SessionOrder {
			h = kit.FnvMixString(h, id)
		}
	}
	h = kit.FnvMixUint64(h, uint64(len(sessions)))
	for i := range sessions {
		s := &sessions[i]
		h = kit.FnvMixString(h, s.ID)
		h = kit.FnvMixString(h, s.Title)
		h = kit.FnvMixString(h, s.ProjectID)
		h = kit.FnvMixString(h, s.ForkedFrom)
		h = kit.FnvMixString(h, s.SpawnedFrom)
		h = kit.FnvMixString(h, s.SpawnOriginID())
		h = kit.FnvMixString(h, s.ParentSessionID)
		h = kit.FnvMixString(h, s.Kind)
		h = kit.FnvMixBool(h, s.Pinned)
		h = kit.FnvMixBool(h, s.Archived)
		h = kit.FnvMixBool(h, s.Unread)
		h = kit.FnvMixUint64(h, uint64(s.MessageCount))
		h = kit.FnvMixUint64(h, uint64(s.CreatedAt))
		h = kit.FnvMixUint64(h, uint64(s.UpdatedAt))
	}
	return h
}

func sessionTreeRootIDs(nodes []state.SessionTreeNode) []string {
	if len(nodes) == 0 {
		return nil
	}
	ids := make([]string, len(nodes))
	for i, n := range nodes {
		ids[i] = n.Summary.ID
	}
	return ids
}

// sidebarGroups 返回带签名缓存的侧栏分组与父子会话树；会话/项目/排序方式未变化时直接复用。
func (a *view) sidebarGroups() *state.SidebarGroupsCache {
	globalSort := a.Prefs.ResolvedProjectSortMode()
	sig := sidebarGroupsSignature(a.Sessions, a.Projects, globalSort)
	sig = kit.FnvMixString(sig, a.CurrentID)
	paneVis := a.Composer.Panes.VisibleSessionIDs()
	sig = kit.FnvMixUint64(sig, uint64(len(paneVis)))
	for _, id := range paneVis {
		sig = kit.FnvMixString(sig, "pane:"+id)
	}
	if a.RT != nil && a.RT.Plugins != nil {
		stageVis := a.RT.Plugins.VisibleStageSessionIDs()
		sig = kit.FnvMixUint64(sig, uint64(len(stageVis)))
		for _, id := range stageVis {
			sig = kit.FnvMixString(sig, "stage:"+id)
		}
	}
	sig = kit.FnvMixUint64(sig, uint64(len(a.Drafts)))
	for _, s := range a.Sessions {
		if a.sessionIsActivelyRunningOrWaiting(s.ID) {
			sig = kit.FnvMixString(sig, "run:"+s.ID)
		}
	}
	c := &a.SessionList.GroupsCache
	if c.Valid && c.Sig == sig && c.SessionCount == len(a.Sessions) && c.ProjectCount == len(a.Projects) {
		return c
	}

	validProjects := make(map[string]*project.Project, len(a.Projects))
	for i := range a.Projects {
		validProjects[a.Projects[i].ID] = &a.Projects[i]
	}
	byProject := make(map[string][]session.Summary, len(a.Projects))
	var pinned, loose []session.Summary
	for _, s := range a.Sessions {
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
	projectTrees := make(map[string][]state.SessionTreeNode, len(byProject))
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
		tree := BuildSessionTree(list)
		projectTrees[pid] = tree
		projectRootIDs[pid] = sessionTreeRootIDs(tree)
	}
	sort.SliceStable(loose, func(i, j int) bool { return loose[i].UpdatedAt > loose[j].UpdatedAt })
	pinnedTree := BuildSessionTree(pinned)
	looseTree := BuildSessionTree(loose)
	var allProjectSessions []session.Summary
	for _, proj := range a.Projects {
		allProjectSessions = append(allProjectSessions, byProject[proj.ID]...)
	}

	*c = state.SidebarGroupsCache{
		Valid:              true,
		Sig:                sig,
		SessionCount:       len(a.Sessions),
		ProjectCount:       len(a.Projects),
		Pinned:             pinned,
		PinnedTree:         pinnedTree,
		PinnedRootIDs:      sessionTreeRootIDs(pinnedTree),
		ByProject:          byProject,
		ProjectTrees:       projectTrees,
		ProjectRootIDs:     projectRootIDs,
		AllProjectSessions: allProjectSessions,
		Loose:              loose,
		LooseTree:          looseTree,
		LooseRootIDs:       sessionTreeRootIDs(looseTree),
	}
	return c
}

// groupedSidebarSessions 把未归档会话分成「置顶」、各「项目」分组和未归属项目的「聊天」三段。
// 置顶和聊天按最近更新倒序排；项目内会话按项目自身或全局排序方式（最近更新 / 最近创建 / 手动顺序）排列。
func (a *view) groupedSidebarSessions() (pinned []session.Summary, byProject map[string][]session.Summary, loose []session.Summary) {
	g := a.sidebarGroups()
	return g.Pinned, g.ByProject, g.Loose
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
func BuildSessionTree(list []session.Summary) []state.SessionTreeNode {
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
	out := make([]state.SessionTreeNode, 0, len(roots))
	for _, r := range roots {
		children := childrenByRoot[r.ID]
		if len(children) > 1 {
			// 同分组内的分叉/顶层 SpawnedFrom 派生会话按创建时间升序嵌套展开。
			sort.SliceStable(children, func(i, j int) bool {
				if children[i].CreatedAt != children[j].CreatedAt {
					return children[i].CreatedAt < children[j].CreatedAt
				}
				return children[i].ID < children[j].ID
			})
		}
		out = append(out, state.SessionTreeNode{
			Summary:  r,
			Children: children,
		})
	}
	return out
}

// groupActivityOf 计算折叠分组标题右侧的状态摘要，汇聚会话及其隐藏子会话树，次序：waiting > running(含 background) > failed > done > none。
func (a *view) groupActivityOf(sessions []session.Summary) (mark GroupActivityMark, activeCount int) {
	approvalCount := 0
	runningCount := 0
	hasFailed := false
	hasDone := false
	for _, s := range sessions {
		st := a.sessionStatusRollup(s.ID)
		if st.WaitingCount > 0 {
			approvalCount++
		}
		if st.RunningCount > 0 {
			runningCount++
		}
		if st.HasFailed {
			hasFailed = true
		}
		if st.HasDone {
			hasDone = true
		}
	}
	switch {
	case approvalCount > 0:
		return GroupMarkApproval, approvalCount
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

func (a *view) buildGroupActivity(c *ui.Context, sessions []session.Summary, count int, countColor ui.Color, p theme.Palette) {
	m := locales.In(c.Locale())
	mark, activeCount := a.groupActivityOf(sessions)
	switch mark {
	case GroupMarkApproval:
		a.groupActivityDot(c, m.SidebarGroupApproval(activeCount), p.Warning)
	case groupMarkRunning:
		tip := m.SidebarGroupRunning(activeCount)
		ui.Box(c).Size(14, 14).Center().Label(tip).Tooltip(tip).Children(func() {
			anim.DrawActionSpinner(c, 14, p.Accent, a.ReduceMotion(c))
		})
	case groupMarkFailed:
		a.groupActivityDot(c, m.SidebarStatusFailedUnread(), p.Danger)
	case groupMarkDone:
		a.groupActivityDot(c, m.SidebarStatusDoneUnread(), p.Ok)
	default:
		if count > 0 {
			ui.Text(c, fmt.Sprintf("%d", count)).FontSize(12).TextColor(countColor).SingleLine()
		}
	}
}

func (a *view) groupActivityDot(c *ui.Context, tip string, col ui.Color) {
	ui.Box(c).Size(14, 14).Center().Label(tip).Tooltip(tip).Children(func() {
		kit.StatusDot(c, 7, col, false)
	})
}
