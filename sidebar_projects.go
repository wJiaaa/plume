// sidebar_projects.go 渲染侧栏项目分组块、拖拽重排交互与项目级快捷新建/菜单按钮。
package main

import (
	"fmt"
	"math"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/locales"
	"plume/internal/project"
	"plume/internal/session"
)

// buildSidebarProjectGroup 画侧栏里单个项目的折叠分组头与下属会话列表，支持项目拖拽排序与项目内会话拖拽排序。
func (a *app) buildSidebarProjectGroup(
	c *ui.Context,
	keyPrefix string,
	projIdx int,
	proj project.Project,
	sessions []session.Summary,
	nodes []sessionTreeNode,
	rootIDs []string,
	now time.Time,
	p palette,
) {
	m := locales.In(c.Locale())
	secKey := projectKeyPrefix + proj.ID
	open := !a.isSectionCollapsed(secKey)
	rowKey := keyPrefix + "proj-" + proj.ID
	canDragProj := len(a.projects) > 1

	dropBefore := canDragProj && a.sessionList.projDrag.started && a.sessionList.projDrag.to == projIdx && a.sessionList.projDrag.from > projIdx
	dropAfter := canDragProj && a.sessionList.projDrag.started && a.sessionList.projDrag.to == projIdx && a.sessionList.projDrag.from < projIdx
	draggingThis := canDragProj && a.sessionList.projDrag.started && a.sessionList.projDrag.projID == proj.ID

	if dropBefore {
		ui.Box(c.Key(rowKey + "-drop-before")).FillWidth().Height(2).Radius(1).Background(p.accent)
	}

	wrap := ui.Column(c.Key(rowKey + "-wrap")).FillWidth().Gap(2)
	if canDragProj {
		if r := wrap.Bounds(); r.H > 0 {
			a.sessionList.projRects[proj.ID] = r
		}
	}
	if draggingThis {
		wrap.Opacity(0.55)
	}
	wrap.Children(func() {
		// 外层吸顶容器保持实心不透明无圆角，滚过下方会话行时零透底、零四角漏底。
		stickyWrap := ui.Box(c.Key(rowKey + "-sticky")).FillWidth().Sticky().Top(0).ZIndex(10).Background(p.sidebarSurface)
		stickyWrap.Children(func() {
			shell := ui.Box(c.Key(rowKey)).FillWidth().Height(30).Radius(p.rBtn)
			hovered := shell.Hovered()
			menuOpen := a.projectMenu != nil && a.projectMenu.projectID == proj.ID
			reveal := hovered || menuOpen
			bg := ui.Transparent
			if reveal {
				bg = p.cardHover
			}
			p.hover(shell.Background(bg))

			openMenuAtPoint := func(src ui.Element) {
				px, py, _ := src.PointerPosition()
				b := src.Bounds()
				a.openProjectMenuAtPoint(proj.ID, ui.Point{X: b.X + px, Y: b.Y + py})
			}

			shell.Children(func() {
				btn := ui.ButtonBase(c.Key(rowKey+"-btn")).FillWidth().Height(30).Padding(0, 8, 0, 8).Radius(p.rBtn).
					Cursor(ui.CursorPointer).Label(m.SidebarProjectLabel(proj.Name)).Tooltip(projectHoverDetail(m, proj, len(sessions)))
				if btn.RightClicked() {
					openMenuAtPoint(btn)
				}
				if canDragProj {
					if _, dy, ok := btn.Dragged(); ok {
						pd := &a.sessionList.projDrag
						if !pd.active {
							b := shell.Bounds()
							pd.active = true
							pd.started = false
							pd.projID = proj.ID
							pd.from = projIdx
							pd.to = projIdx
							pd.startY = b.Y + b.H/2
							pd.deltaY = 0
						}
						if pd.projID == proj.ID {
							pd.deltaY += dy
							if !pd.started && float32(math.Abs(float64(pd.deltaY))) >= sidebarDragThreshold {
								pd.started = true
							}
							if pd.started {
								projIDs := make([]string, len(a.projects))
								for i, pr := range a.projects {
									projIDs[i] = pr.ID
								}
								pd.to = computeDropTargetIndex(projIDs, a.sessionList.projRects, "", pd.from, pd.startY+pd.deltaY)
							}
						}
					}
					if _, _, ended := btn.DragEnded(); ended && a.sessionList.projDrag.active && a.sessionList.projDrag.projID == proj.ID {
						pd := a.sessionList.projDrag
						a.sessionList.projDrag = sidebarProjectDragState{}
						if pd.started {
							a.sessionList.suppressNextClick = true
							if pd.from != pd.to {
								a.moveProject(pd.from, pd.to)
							}
						}
					}
				}
				btn.Children(func() {
					ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
						folderIcon := iconFolder
						if open {
							folderIcon = iconFolderOpen
						}
						ui.Icon(c, folderIcon).Size(14, 14).TextColor(p.inkMuted).Shrink(0)
						ui.Text(c, proj.Name).FontSize(13.5).FontWeight(500).TextColor(p.ink).SingleLine().Grow(1).MinWidth(0)
						if len(proj.Folders) > 1 && !reveal {
							ui.Text(c, fmt.Sprintf("+%d", len(proj.Folders)-1)).FontSize(11).TextColor(p.inkFaint).SingleLine().Shrink(0)
						}
						if !open && !reveal {
							a.buildGroupActivity(c, sessions, p.inkFaint, p)
						}
					})
				})
				pid := proj.ID
				btn.OnClick(func() {
					if a.sessionList.suppressNextClick {
						return
					}
					a.toggleSectionCollapsed(secKey)
				})

				if reveal {
					p.motion(
						ui.Row(c.Key(rowKey+"-actions")).Absolute().Right(4).Top(4).Height(22).Gap(2).AlignItems(ui.Center),
						hoverRevealTransition(),
					).Children(func() {
						a.sidebarSmallIconButton(c, rowKey+"-new", m.SidebarProjectNewSessionLabel(proj.Name), m.SidebarProjectNewSession(), iconPlus, false, p, func() {
							a.newChatInProject(pid)
						}, openMenuAtPoint)
						moreBtn := a.sidebarSmallIconButton(c, rowKey+"-more", m.SidebarProjectActionsLabel(proj.Name), m.SidebarProjectActions(), iconMoreHorizontal, menuOpen, p, nil, openMenuAtPoint)
						if menuOpen && !a.projectMenu.fromPoint {
							moreBtn.Bind(&a.projectMenuAnchorHandle)
						}
						moreBtn.OnClick(func() {
							if a.projectMenu != nil && a.projectMenu.projectID == pid && !a.projectMenu.fromPoint {
								a.projectMenu = nil
								return
							}
							a.openProjectMenuAtAnchor(pid)
						})
					})
				}
			})
		})

		// 没有会话时不挂子节点：不显示空状态文案，也避免 Gap 让空项目展开时多出高度（对齐旧 Plume ProjectList.tsx）。
		if len(sessions) > 0 {
			plumeCollapsibleBlock(c, rowKey+"-children", open, a.reduceMotion(c), func() {
				ui.Column(c).FillWidth().Padding(0, 0, 0, 8).Children(func() {
					a.buildSessionTreeNodes(c, keyPrefix+"psess-", proj.ID, nodes, rootIDs, true, now, p)
				})
			})
		}
	})

	if dropAfter {
		ui.Box(c.Key(rowKey + "-drop-after")).FillWidth().Height(2).Radius(1).Background(p.accent)
	}
}
