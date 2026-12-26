// sidebar_tree.go 以稳定会话 ID 驱动 ui.For 渲染侧栏父子会话树、组内拖拽落点线与动态拖拽索引。
package rail

import (
	"slices"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	sidebarsess "plume/internal/app/sidebar/sessions"
	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/core/session"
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

func (a *view) watchSidebarGroups() *state.SidebarGroupsCache {
	sb := a.app.SidebarSignals()
	_, _, _ = sb.WatchSessions(), sb.WatchProjects(), sb.WatchGroups()
	_ = a.app.WatchStageNav()
	_ = a.app.Composer.ComposerSignals().WatchDraftRev()
	if sec := a.app.Composer.Panes.Secondary; sec != nil {
		_ = sec.EnsureComposer().ComposerSignals().WatchDraftRev()
	}
	return sidebarsess.SidebarGroups(a.app, a.host.Sessions)
}

func sessionTreeIDs(nodes []state.SessionTreeNode) []string {
	if len(nodes) == 0 {
		return nil
	}
	ids := make([]string, len(nodes))
	for i, n := range nodes {
		ids[i] = n.Summary.ID
	}
	return ids
}

func findTreeNodeByID(nodes []state.SessionTreeNode, sid string) (state.SessionTreeNode, bool) {
	for _, n := range nodes {
		if n.Summary.ID == sid {
			return n, true
		}
	}
	return state.SessionTreeNode{}, false
}

// buildSessionTreeNodes 按静态父子嵌套树渲染一组会话，复用统一 ui.For 行构建路径。
func (a *view) buildSessionTreeNodes(
	keyPrefix, sourceKind, containerID string,
	nodes []state.SessionTreeNode,
	_ []string,
	draggable bool,
	now time.Time,
) {
	a.buildLiveSessionTree(keyPrefix, sourceKind, containerID, func() []state.SessionTreeNode {
		return nodes
	}, draggable, now)
}

// buildLiveSessionTree 以稳定会话 ID 驱动 ui.For 渲染父子嵌套会话树，支持组内拖拽排序与跨区拖拽入组/移出。
// 重命名、增删或重排单条会话时，其余保留行的节点实例与内部信号状态保持不变。
func (a *view) buildLiveSessionTree(
	keyPrefix, sourceKind, containerID string,
	nodesFn func() []state.SessionTreeNode,
	draggable bool,
	now time.Time,
) {
	r := theme.Reader()
	reducedFn := func() bool { return a.app.ReduceMotion() || r.Get().Reduced }
	rootIDsMemo := ui.NewMemoFunc(func() []string {
		return sessionTreeIDs(nodesFn())
	}, slices.Equal)
	canReorderZone := draggable && (sourceKind == "group" || sourceKind == "project")

	ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
		ui.For(rootIDsMemo, func(id string) string { return id }, func(sid string) {
			dropAt := func(before bool) func() bool {
				return func() bool {
					_ = a.app.SidebarSignals().WatchDrag()
					d := a.app.SessionList.SessDrag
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

			initNode := ui.Untrack(func() state.SessionTreeNode {
				n, ok := findTreeNodeByID(nodesFn(), sid)
				if !ok {
					return state.SessionTreeNode{Summary: session.Summary{ID: sid}}
				}
				return n
			})
			childrenFn := func() []session.Summary {
				n, ok := findTreeNodeByID(nodesFn(), sid)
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
					anim.PlumeCollapseDynamic(keyPrefix+"children-"+sid, func() bool {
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
