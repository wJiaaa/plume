// sidebar_session_tree.go 实现侧栏会话分组 FNV 签名缓存、项目内排序、父子分叉树、1.0 拖拽排序与组状态汇总。
package sessions

import (
	"math"
	"sort"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/session"
	"plume/internal/core/workspace/project"
)

func sidebarGroupsSignature(sessions []session.Summary, groups []session.Group, projects []project.Project, globalSort string, groupsEnabled bool) uint64 {
	h := uint64(14695981039346656037)
	h = kit.FnvMixString(h, globalSort)
	h = kit.FnvMixBool(h, groupsEnabled)
	if groupsEnabled {
		h = kit.FnvMixUint64(h, uint64(len(groups)))
		for i := range groups {
			g := &groups[i]
			h = kit.FnvMixString(h, g.ID)
			h = kit.FnvMixString(h, g.SortMode)
			h = kit.FnvMixUint64(h, uint64(len(g.SessionOrder)))
			for _, id := range g.SessionOrder {
				h = kit.FnvMixString(h, id)
			}
		}
	}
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
		item := sessions[i]
		for _, v := range []string{item.ID, item.Title, item.GroupID, item.ProjectID, item.ForkedFrom, item.SpawnOriginID(), item.ParentSessionID, item.Owner} {
			h = kit.FnvMixString(h, v)
		}
		h = kit.FnvMixBool(kit.FnvMixBool(kit.FnvMixBool(h, item.Pinned), item.Archived), item.Unread)
		h = kit.FnvMixUint64(kit.FnvMixUint64(kit.FnvMixUint64(h, uint64(item.MessageCount)), uint64(item.CreatedAt)), uint64(item.UpdatedAt))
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

// sidebarGroups 返回带签名缓存的侧栏分组与父子会话树；会话/逻辑分组/项目/排序方式未变化时直接复用。
func (a *view) sidebarGroups() *state.SidebarGroupsCache {
	sessions := a.app.Sessions
	groupsEnabled := a.app.IsSessionGroupsEnabled()
	grps := a.app.SessionList.Groups.Items
	projs := a.app.Projects
	globalSort := a.app.Prefs.ResolvedProjectSortMode()
	sig := sidebarGroupsSignature(sessions, grps, projs, globalSort, groupsEnabled)
	sig = kit.FnvMixString(sig, a.app.CurrentID)
	paneVis := a.app.Composer.Panes.VisibleSessionIDs()
	sig = kit.FnvMixUint64(sig, uint64(len(paneVis)))
	for _, id := range paneVis {
		sig = kit.FnvMixString(sig, "pane:"+id)
	}
	stageVis := a.app.VisibleStageSessionIDs()
	sig = kit.FnvMixUint64(sig, uint64(len(stageVis)))
	for _, id := range stageVis {
		sig = kit.FnvMixString(sig, "stage:"+id)
	}
	sig = kit.FnvMixUint64(sig, uint64(a.app.SavedDraftCount()))
	for _, item := range sessions {
		if a.sessionIsActivelyRunningOrWaiting(item.ID) {
			sig = kit.FnvMixString(sig, "run:"+item.ID)
		}
	}
	c := &a.app.SessionList.GroupsCache
	if c.Valid && c.Sig == sig && c.SessionCount == len(sessions) && c.GroupCount == len(grps) && c.ProjectCount == len(projs) {
		return c
	}

	validGroups := make(map[string]*session.Group, len(grps))
	for i := range grps {
		validGroups[grps[i].ID] = &grps[i]
	}
	validProjects := make(map[string]*project.Project, len(projs))
	for i := range projs {
		validProjects[projs[i].ID] = &projs[i]
	}
	byGroup := make(map[string][]session.Summary, len(grps))
	byProject := make(map[string][]session.Summary, len(projs))
	var pinned, loose []session.Summary
	for _, item := range sessions {
		if item.Archived || !a.shouldShowSessionInSidebar(item) {
			continue
		}
		if item.Pinned {
			pinned = append(pinned, item)
			continue
		}
		if groupsEnabled && item.GroupID != "" && validGroups[item.GroupID] != nil {
			byGroup[item.GroupID] = append(byGroup[item.GroupID], item)
			continue
		}
		if item.ProjectID != "" && validProjects[item.ProjectID] != nil {
			byProject[item.ProjectID] = append(byProject[item.ProjectID], item)
			continue
		}
		loose = append(loose, item)
	}
	sort.SliceStable(pinned, func(i, j int) bool { return pinned[i].UpdatedAt > pinned[j].UpdatedAt })
	groupTrees := make(map[string][]state.SessionTreeNode, len(byGroup))
	groupRootIDs := make(map[string][]string, len(byGroup))
	for gid := range byGroup {
		list := byGroup[gid]
		sortGroupSessions(list, validGroups[gid])
		byGroup[gid] = list
		tree := BuildSessionTree(list)
		groupTrees[gid] = tree
		groupRootIDs[gid] = sessionTreeRootIDs(tree)
	}
	var allGroupSessions []session.Summary
	for _, grp := range grps {
		allGroupSessions = append(allGroupSessions, byGroup[grp.ID]...)
	}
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
	for _, proj := range projs {
		allProjectSessions = append(allProjectSessions, byProject[proj.ID]...)
	}

	*c = state.SidebarGroupsCache{
		Valid: true, Sig: sig, SessionCount: len(sessions), GroupCount: len(grps), ProjectCount: len(projs),
		Pinned: pinned, PinnedTree: pinnedTree, PinnedRootIDs: sessionTreeRootIDs(pinnedTree),
		ByGroup: byGroup, GroupTrees: groupTrees, GroupRootIDs: groupRootIDs, AllGroupSessions: allGroupSessions,
		ByProject: byProject, ProjectTrees: projectTrees, ProjectRootIDs: projectRootIDs,
		AllProjectSessions: allProjectSessions, Loose: loose, LooseTree: looseTree, LooseRootIDs: sessionTreeRootIDs(looseTree),
	}
	return c
}

func sortGroupSessions(list []session.Summary, grp *session.Group) {
	if grp != nil && grp.SortMode == "manual" {
		orderIdx := make(map[string]int, len(grp.SessionOrder))
		for idx, id := range grp.SessionOrder {
			orderIdx[id] = idx
		}
		sort.SliceStable(list, func(i, j int) bool {
			oi, hasI := orderIdx[list[i].ID]
			oj, hasJ := orderIdx[list[j].ID]
			switch {
			case !hasI && !hasJ:
				return list[i].UpdatedAt > list[j].UpdatedAt
			case !hasI:
				return true
			case !hasJ:
				return false
			default:
				return oi < oj
			}
		})
		return
	}
	sort.SliceStable(list, func(i, j int) bool { return list[i].UpdatedAt > list[j].UpdatedAt })
}

// groupedSidebarSessions 把未归档会话分成「置顶」、各「项目」分组和未归属项目的「聊天」三段。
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

// BuildSessionTree 把同组内的分叉/派生会话（ForkedFrom / SpawnedFrom）折叠到同组根会话下，统一缩进一层。
// 若来源不在同组（被置顶、归档、移出项目或删除），子会话自动作为独立根会话显示。
func BuildSessionTree(list []session.Summary) []state.SessionTreeNode {
	if len(list) == 0 {
		return nil
	}
	byID := make(map[string]session.Summary, len(list))
	for _, item := range list {
		byID[item.ID] = item
	}
	var visited map[string]bool
	rootOf := func(item session.Summary) string {
		pid := item.ParentID()
		if pid == "" {
			return item.ID
		}
		if _, exists := byID[pid]; !exists {
			return item.ID
		}
		if visited == nil {
			visited = make(map[string]bool, 4)
		} else {
			clear(visited)
		}
		cur := item.ID
		visited[cur] = true
		for {
			node, ok := byID[cur]
			if !ok {
				return item.ID
			}
			parent := node.ParentID()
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
	for _, item := range list {
		r := rootOf(item)
		if r == item.ID {
			roots = append(roots, item)
		} else {
			if childrenByRoot == nil {
				childrenByRoot = map[string][]session.Summary{}
			}
			childrenByRoot[r] = append(childrenByRoot[r], item)
		}
	}
	out := make([]state.SessionTreeNode, 0, len(roots))
	for _, r := range roots {
		children := childrenByRoot[r.ID]
		if len(children) > 1 {
			sort.SliceStable(children, func(i, j int) bool {
				if children[i].CreatedAt != children[j].CreatedAt {
					return children[i].CreatedAt < children[j].CreatedAt
				}
				return children[i].ID < children[j].ID
			})
		}
		out = append(out, state.SessionTreeNode{Summary: r, Children: children})
	}
	return out
}

// SessionRowDragSpec 描述侧栏会话行基于 MyGo 1.0 OnPointer 事件流的组内重排与跨区拖拽入组/移出参数。
type SessionRowDragSpec struct {
	SourceKind string // "group" | "project" | "loose"（空串兼容旧调用视为 "project"）
	ProjectID  string
	SessionID  string
	Title      string
	Index      int
	RootIDs    []string
	// Live 非 nil 时在按下那一刻取这一行的位置与整组 ID，取代 Index 与 RootIDs：插件侧栏的行常驻在列表里，顺序会变。
	Live          func() (index int, rootIDs []string)
	Shell         func() ui.Element
	OnReorder     func(containerID string, rootIDs []string, from, to int)
	OnMoveToGroup func(sessionID, groupID string)
	OnUngroup     func(sessionID string)
}

func sessionDragKeyPrefix(sourceKind, containerID string) string {
	if sourceKind == "" || sourceKind == "project" {
		return containerID + ":"
	}
	return sourceKind + ":" + containerID + ":"
}

func hitDropRect(b ui.Rect, ptr ui.Point, extraBottom float32) bool {
	if b.W <= 0 || b.H <= 0 {
		return false
	}
	return ptr.X >= b.X-24 && ptr.X <= b.X+b.W+36 && ptr.Y >= b.Y && ptr.Y <= b.Y+b.H+extraBottom
}

func resolveSessionCrossDrop(
	a *state.App,
	sd *state.SidebarSessionDragState,
	keyPrefix string,
	ptr ui.Point,
) (nextTo int, hoverGroupID string, hoverUngroup string) {
	nextTo = sd.From
	// 1. 优先命中逻辑分组容器：同组内走组内排序，异组走跨区挪入高亮。
	if a.IsSessionGroupsEnabled() && len(a.SessionList.Groups.Items) > 0 && len(a.SessionList.Groups.Els) > 0 {
		for _, grp := range a.SessionList.Groups.Items {
			el, ok := a.SessionList.Groups.Els[grp.ID]
			if !ok || !el.Valid() || !hitDropRect(el.Bounds(), ptr, 0) {
				continue
			}
			if sd.SourceKind == "group" && sd.ProjectID == grp.ID {
				if len(sd.RootIDs) > 1 {
					nextTo = ComputeDropTargetFromEls(sd.RootIDs, a.SessionList.SessEls, a.SessionList.SessRects, keyPrefix, sd.From, ptr.Y)
				}
				return nextTo, "", ""
			}
			return sd.From, grp.ID, ""
		}
	}
	// 2. 未命中任何逻辑分组：分组内会话拖入下方「项目」或「聊天」区即触发移出分组提示。
	if a.IsSessionGroupsEnabled() && sd.SourceKind == "group" {
		if el := a.SessionList.Groups.ProjectsDropEl; el.Valid() && hitDropRect(el.Bounds(), ptr, 0) {
			return sd.From, "", "projects"
		}
		if el := a.SessionList.Groups.LooseDropEl; el.Valid() && hitDropRect(el.Bounds(), ptr, 48) {
			return sd.From, "", "loose"
		}
		return sd.From, "", ""
	}
	// 3. 项目内会话保持原有同项目上下拖拽重排。
	if (sd.SourceKind == "" || sd.SourceKind == "project") && len(sd.RootIDs) > 1 {
		nextTo = ComputeDropTargetFromEls(sd.RootIDs, a.SessionList.SessEls, a.SessionList.SessRects, keyPrefix, sd.From, ptr.Y)
	}
	return nextTo, "", ""
}

// BindSessionRowDrag 在 MyGo 1.0 OnPointer 事件流上绑定会话行拖拽排序与跨区拖拽入组/移出，
// 返回 consumeSuppressed 供行 OnClick 判断是否应抑制紧随真实拖拽松手后的单击（0px 原地点击绝不误抑）。
func BindSessionRowDrag(a *state.App, el ui.Element, spec SessionRowDragSpec) (consumeSuppressed func() bool) {
	if a == nil || el == (ui.Element{}) {
		return func() bool { return false }
	}
	keyPrefix := sessionDragKeyPrefix(spec.SourceKind, spec.ProjectID)
	regKey := keyPrefix + spec.SessionID
	regEl := el
	if spec.Shell != nil {
		if sh := spec.Shell(); sh != (ui.Element{}) {
			regEl = sh
		}
	}
	if spec.SessionID != "" {
		if a.SessionList.SessEls == nil {
			a.SessionList.SessEls = map[string]ui.Element{}
		}
		a.SessionList.SessEls[regKey] = regEl
	}
	suppressClick := false
	clearDrag := func(notify bool) {
		if a.SessionList.SessDrag.Active && a.SessionList.SessDrag.SessionID == spec.SessionID {
			dragY := a.SessionList.SessDrag.DragY
			a.SessionList.SessDrag = state.SidebarSessionDragState{DragY: dragY}
			if notify {
				a.Signals.Notify(kit.DomainSidebar, kit.DomainOverlays)
			}
		}
	}
	el.OnPointer(func(ev ui.PointerEvent) {
		sd := &a.SessionList.SessDrag
		switch ev.Kind {
		case ui.PointerPress:
			if ev.Button != 0 {
				return
			}
			suppressClick = false
			if spec.Shell != nil {
				if sh := spec.Shell(); sh != (ui.Element{}) && spec.SessionID != "" {
					if a.SessionList.SessEls == nil {
						a.SessionList.SessEls = map[string]ui.Element{}
					}
					a.SessionList.SessEls[regKey] = sh
					regEl = sh
				}
			}
			from, rootIDs := spec.Index, spec.RootIDs
			if spec.Live != nil {
				if from, rootIDs = spec.Live(); from < 0 {
					return
				}
			}
			dragTitle := spec.Title
			if cur, ok := a.FindSession(spec.SessionID); ok && cur.Title != "" {
				dragTitle = cur.Title
			}
			dragY := EnsureDragY(&sd.DragY, ev.Window.Y)
			*sd = state.SidebarSessionDragState{
				Active: true, Started: false, SourceKind: spec.SourceKind, ProjectID: spec.ProjectID,
				SessionID: spec.SessionID, Title: dragTitle,
				From: from, To: from, StartX: ev.Window.X, StartY: ev.Window.Y,
				PointerX: ev.Window.X, PointerY: ev.Window.Y, RootIDs: rootIDs, DragY: dragY,
			}
		case ui.PointerMove:
			if !sd.Active || sd.SessionID != spec.SessionID {
				return
			}
			sd.DeltaX, sd.DeltaY = ev.Window.X-sd.StartX, ev.Window.Y-sd.StartY
			sd.PointerX, sd.PointerY = ev.Window.X, ev.Window.Y
			dragY := EnsureDragY(&sd.DragY, ev.Window.Y)
			movedEnough := float32(math.Abs(float64(sd.DeltaY))) >= state.SidebarDragThreshold ||
				float32(math.Abs(float64(sd.DeltaX))) >= state.SidebarDragThreshold
			if !sd.Started && movedEnough {
				sd.Started = true
				dragY.Set(ev.Window.Y)
				a.DismissSidebarHoverCard()
				a.Signals.Notify(kit.DomainSidebar, kit.DomainOverlays)
			}
			if sd.Started {
				dragY.Set(ev.Window.Y)
				nextTo, nextHoverGrp, nextHoverUngrp := resolveSessionCrossDrop(a, sd, keyPrefix, ev.Window)
				hoverChanged := nextHoverGrp != sd.HoverGroupID || nextHoverUngrp != sd.HoverUngroup
				toChanged := nextTo != sd.To
				if hoverChanged || toChanged {
					sd.To = nextTo
					sd.HoverGroupID = nextHoverGrp
					sd.HoverUngroup = nextHoverUngrp
					if hoverChanged {
						a.Signals.Notify(kit.DomainSidebar, kit.DomainOverlays)
					} else {
						a.Signals.Notify(kit.DomainSidebar)
					}
				}
			}
		case ui.PointerRelease:
			if !sd.Active || sd.SessionID != spec.SessionID {
				return
			}
			snap := *sd
			dragY := sd.DragY
			*sd = state.SidebarSessionDragState{DragY: dragY}
			if snap.Started {
				suppressClick = true
				switch {
				case snap.HoverGroupID != "" && spec.OnMoveToGroup != nil:
					spec.OnMoveToGroup(snap.SessionID, snap.HoverGroupID)
				case snap.HoverUngroup != "" && spec.OnUngroup != nil:
					spec.OnUngroup(snap.SessionID)
				case snap.From != snap.To && spec.OnReorder != nil:
					spec.OnReorder(snap.ProjectID, snap.RootIDs, snap.From, snap.To)
				}
				a.Signals.Notify(kit.DomainSidebar, kit.DomainOverlays)
			}
		case ui.PointerCancel:
			suppressClick = false
			clearDrag(sd.Started)
		}
	})
	ui.OnCleanup(func() {
		if a.SessionList.SessEls != nil && a.SessionList.SessEls[regKey] == regEl {
			delete(a.SessionList.SessEls, regKey)
		}
		suppressClick = false
		clearDrag(false)
	})
	return func() bool {
		if !suppressClick {
			return false
		}
		suppressClick = false
		return true
	}
}

// groupActivityOf 计算折叠分组标题右侧的状态摘要，汇聚会话及其隐藏子会话树，次序：waiting > running(含 background) > failed > done > none。
func (a *view) groupActivityOf(sessions []session.Summary) (mark GroupActivityMark, activeCount int) {
	approvalCount, runningCount, hasFailed, hasDone := 0, 0, false, false
	for _, item := range sessions {
		st := a.sessionStatusRollup(item.ID)
		if st.WaitingCount > 0 {
			approvalCount++
		}
		if st.RunningCount > 0 {
			runningCount++
		}
		hasFailed, hasDone = hasFailed || st.HasFailed, hasDone || st.HasDone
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
