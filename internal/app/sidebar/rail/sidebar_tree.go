// sidebar_tree.go 以稳定会话 ID 驱动 ui.For 渲染侧栏父子会话树、组内拖拽落点线与动态拖拽索引。
package rail

import (
	"slices"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	sidebarsess "plume/internal/app/sidebar/sessions"
	"plume/internal/core/session"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/tokens/theme"
)

func sessionDropLine(key string, r ui.Reader[theme.Palette]) {
	ui.Box().Key(key).Style(
		s.Width(s.Fill),
		s.Height(2),
		s.Radius(1),
		s.Background(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Accent })),
	)
}

type sidebarGroupsSnap struct {
	sig   uint64
	sCnt  int
	gCnt  int
	pCnt  int
	cache *sidebarsess.SidebarGroupsCache
}

type sessionTreeSnap struct {
	nodes []sidebarsess.SessionTreeNode
	byID  map[string]sidebarsess.SessionTreeNode
}

func sessionTreeSnapEqual(a, b sessionTreeSnap) bool {
	if len(a.nodes) != len(b.nodes) {
		return false
	}
	for i := range a.nodes {
		if !a.nodes[i].Summary.Equal(b.nodes[i].Summary) {
			return false
		}
		if !slices.EqualFunc(a.nodes[i].Children, b.nodes[i].Children, session.Summary.Equal) {
			return false
		}
	}
	return true
}

func (a *view) watchSidebarGroups() *sidebarsess.SidebarGroupsCache {
	sb := a.app.SidebarSignals()
	_, _, _ = sb.WatchSessions(), sb.WatchProjects(), sb.WatchGroups()
	_ = a.app.WatchStageNav()
	_ = a.app.Composer.ComposerSignals().WatchDraftRev()
	if sec := a.app.Composer.Panes.Secondary; sec != nil {
		_ = sec.EnsureComposer().ComposerSignals().WatchDraftRev()
	}
	return sidebarsess.SidebarGroups(a.app, a.host.sessionsHost())
}

// newSidebarGroupsMemo 在侧栏根作用域收口分组树订阅与缓存签名快照，
// 避免单次会话变更或时间刷新时每个已挂载会话行各自重算全量 FNV 签名（O(N²)）。
func (a *view) newSidebarGroupsMemo() *ui.Memo[sidebarGroupsSnap] {
	return ui.NewMemo(func() sidebarGroupsSnap {
		g := a.watchSidebarGroups()
		return sidebarGroupsSnap{
			sig:   g.Sig,
			sCnt:  g.SessionCount,
			gCnt:  g.GroupCount,
			pCnt:  g.ProjectCount,
			cache: g,
		}
	})
}

func sessionTreeIDs(nodes []sidebarsess.SessionTreeNode) []string {
	if len(nodes) == 0 {
		return nil
	}
	ids := make([]string, len(nodes))
	for i, n := range nodes {
		ids[i] = n.Summary.ID
	}
	return ids
}

// buildLiveSessionTree 以稳定会话 ID 驱动 ui.For 渲染父子嵌套会话树，支持组内拖拽排序与跨区拖拽入组/移出。
// 重命名、增删或重排单条会话时，其余保留行的节点实例与内部信号状态保持不变。
func (a *view) buildLiveSessionTree(
	keyPrefix, sourceKind, containerID string,
	nodesFn func() []sidebarsess.SessionTreeNode,
	draggable bool,
	now time.Time,
) {
	r := theme.Reader()
	reducedFn := func() bool { return a.app.ReduceMotion() || r.Get().Reduced }
	// treeSnapMemo 在当前分组树作用域内单次读取 nodesFn 并建 O(1) 索引，
	// 防止每行 childIDsMemo 与尾标回调各自触发 O(N) 线性扫描或重复求值。
	treeSnapMemo := ui.NewMemoFunc(func() sessionTreeSnap {
		nodes := nodesFn()
		var byID map[string]sidebarsess.SessionTreeNode
		if len(nodes) > 0 {
			byID = make(map[string]sidebarsess.SessionTreeNode, len(nodes))
			for _, n := range nodes {
				byID[n.Summary.ID] = n
			}
		}
		return sessionTreeSnap{nodes: nodes, byID: byID}
	}, sessionTreeSnapEqual)
	rootIDsMemo := ui.NewMemoFunc(func() []string {
		return sessionTreeIDs(treeSnapMemo.Get().nodes)
	}, slices.Equal)
	canReorderZone := draggable && (sourceKind == "group" || sourceKind == "project")

	ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
		ui.For(rootIDsMemo, func(id string) string { return id }, func(sid string) {
			dropAt := func(before bool) func() bool {
				return func() bool {
					_ = a.app.SidebarSignals().WatchDrag()
					d := a.app.SessionList.SessDrag()
					if !d.Started || d.HoverGroupID != "" || d.HoverUngroup != "" ||
						d.SourceKind != sourceKind || d.ProjectID != containerID ||
						d.To < 0 || d.To >= len(d.RootIDs) || d.RootIDs[d.To] != sid {
						return false
					}
					if before {
						return d.From > d.To
					}
					return d.From < d.To
				}
			}
			if canReorderZone {
				ui.Show(dropAt(true), func() { sessionDropLine(keyPrefix+"drop-before-"+sid, r) })
			}

			initNode := ui.Untrack(func() sidebarsess.SessionTreeNode {
				if n, ok := treeSnapMemo.Get().byID[sid]; ok {
					return n
				}
				return sidebarsess.SessionTreeNode{Summary: session.Summary{ID: sid}}
			})
			childrenFn := func() []session.Summary {
				n, ok := treeSnapMemo.Get().byID[sid]
				if !ok {
					return nil
				}
				return n.Children
			}
			childIDsMemo := ui.NewMemoFunc(func() []string {
				kids := childrenFn()
				if len(kids) == 0 {
					return nil
				}
				ids := make([]string, len(kids))
				for i, ch := range kids {
					ids[i] = ch.ID
				}
				return ids
			}, slices.Equal)
			hasKidsFn := func() bool { return len(childIDsMemo.Get()) > 0 }
			liveDragFn := func() (int, []string) {
				rids := ui.Untrack(rootIDsMemo.Get)
				idx := slices.Index(rids, sid)
				if idx < 0 {
					return -1, nil
				}
				hasGroups := ui.Untrack(a.app.IsSessionGroupsEnabled) && len(a.app.SessionList.Groups.Items) > 0
				switch sourceKind {
				case "group":
					if containerID == "" {
						return -1, nil
					}
				case "project":
					if containerID == "" || (len(rids) <= 1 && !hasGroups) {
						return -1, nil
					}
				case "loose":
					if !hasGroups {
						return -1, nil
					}
				default:
					return -1, nil
				}
				return idx, rids
			}

			nodeWrap := ui.Column().Key(keyPrefix + "node-" + sid).Style(s.Width(s.Fill))
			nodeWrap.Children(func() {
				a.sessionRow(keyPrefix, initNode.Summary, now, sessionRowOpts{
					childrenFn: childrenFn,
					hasKidsFn:  hasKidsFn,
					sourceKind: sourceKind,
					projectID:  containerID,
					canDrag:    draggable,
					liveDrag:   liveDragFn,
					dragHost:   nodeWrap,
				})
				ui.Show(hasKidsFn, func() {
					display.CollapseDynamic(keyPrefix+"children-"+sid, func() bool {
						_ = a.app.SidebarSignals().WatchSessions()
						return !sidebarsess.IsParentSessionCollapsed(a.app, sid)
					}, reducedFn, func() {
						ui.Column().Style(s.Width(s.Fill), s.Padding(2, 0, 0, 0), s.Gap(2)).Children(func() {
							ui.For(childIDsMemo, func(id string) string { return id }, func(childID string) {
								initChild := ui.Untrack(func() session.Summary {
									for _, ch := range childrenFn() {
										if ch.ID == childID {
											return ch
										}
									}
									return session.Summary{ID: childID}
								})
								a.sessionRow(keyPrefix+"child-", initChild, now, sessionRowOpts{nested: true, sourceKind: sourceKind})
							})
						})
					})
				})
			})

			if canReorderZone {
				ui.Show(dropAt(false), func() { sessionDropLine(keyPrefix+"drop-after-"+sid, r) })
			}
		})
	})
}

const sidebarLooseSessionPage = 20

// buildLooseSessionList 分页渲染侧栏「聊天」散聊区会话树及「展开显示/收起」控制行，复用侧栏公共翻页契约避免大列表全量挂载。
func (a *view) buildLooseSessionList(
	keyPrefix string,
	groupsMemo *ui.Memo[sidebarGroupsSnap],
	sessState *sidebarsess.ViewState,
	r ui.Reader[theme.Palette],
	now time.Time,
) {
	a.buildLiveSessionTree(keyPrefix+"sess-", "loose", "", func() []sidebarsess.SessionTreeNode {
		_ = a.app.SidebarSignals().WatchSessions()
		nodes := groupsMemo.Get().cache.LooseTree
		limit := sessState.LooseShownCount(sidebarLooseSessionPage)
		if len(nodes) > limit {
			return nodes[:limit]
		}
		return nodes
	}, true, now)
	type looseShowMoreKey struct {
		hidden      int
		canCollapse bool
	}
	ui.DynamicOn(func() looseShowMoreKey {
		_ = a.app.SidebarSignals().WatchSessions()
		total := len(groupsMemo.Get().cache.LooseTree)
		visible := min(total, sessState.LooseShownCount(sidebarLooseSessionPage))
		return looseShowMoreKey{
			hidden:      total - visible,
			canCollapse: visible > sidebarLooseSessionPage,
		}
	}, func(sk looseShowMoreKey) {
		sidebarsess.BuildShowMore(
			keyPrefix+"loose-showmore", sk.hidden, sk.canCollapse, a.app.ReduceMotion() || r.Peek().Reduced,
			func() {
				sessState.SetLooseShownCount(sessState.LooseShownCount(sidebarLooseSessionPage) + sidebarLooseSessionPage)
				a.app.SidebarSignals().BumpSessions()
			},
			func() {
				sessState.SetLooseShownCount(sidebarLooseSessionPage)
				a.app.SidebarSignals().BumpSessions()
			},
		)
	})
}
