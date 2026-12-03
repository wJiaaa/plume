// sidebar_projects.go 渲染侧栏项目分组块、拖拽重排交互与项目级快捷新建/菜单按钮。
package main

import (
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

	wrap := ui.Column(c.Key(rowKey+"-wrap")).FillWidth().Margin(0, 0, 8, 0)
	if canDragProj {
		if r := wrap.Bounds(); r.H > 0 {
			a.sessionList.projRects[proj.ID] = r
		}
	}
	if draggingThis {
		wrap.Opacity(0.4)
	}
	reduced := a.reduceMotion(c)
	wrap.Children(func() {
		headWrap := ui.Box(c.Key(rowKey + "-head")).FillWidth().Sticky().Top(0).ZIndex(20).Background(p.sidebarSurface)
		headWrap.Children(func() {
			shell := ui.Box(c.Key(rowKey)).FillWidth().Height(32).Radius(p.rBtn)
			hovered := shell.Hovered()
			focusWithin := shell.FocusWithin()
			projKBMode := ui.Local(shell, "proj-kb-focus", func() bool { return false })
			if !focusWithin {
				*projKBMode = false
			}
			menuOpen := a.projectMenu != nil && a.projectMenu.projectID == proj.ID

			// 2 颗 22px 按钮 + 2px 间距 + 6px 右内距 + 8px 呼吸缝 = 60px；按钮右侧内距 8px，让位 52px 防叠字。
			const controlsReserve float32 = 22*2 + 2 + 6 + 8

			openMenuAtPoint := func(src ui.Element) {
				a.dismissSidebarHoverCard()
				px, py, _ := src.PointerPosition()
				b := src.Bounds()
				a.openProjectMenuAtPoint(proj.ID, ui.Point{X: b.X + px, Y: b.Y + py})
			}

			if hovered && !menuOpen && !draggingThis && !a.isSidebarDragging() {
				a.trackSidebarHoverCard(c, hoverCardProject, proj.ID, shell.Bounds())
			}

			reveal := hovered || menuOpen
			shell.Children(func() {
				btn := ui.ButtonBase(c.Key(rowKey+"-btn")).FillWidth().Height(32).Padding(0, 8, 0, 10).Radius(p.rBtn).
					Cursor(ui.CursorPointer).Label(m.SidebarProjectLabel(proj.Name))
				if btn.Pressed() {
					*projKBMode = false
					a.dismissSidebarHoverCard()
				}
				if btn.FocusVisible() {
					*projKBMode = true
				}
				kbFocused := btn.FocusVisible() || (focusWithin && *projKBMode)
				reveal = hovered || kbFocused || menuOpen
				hoverClear := float32(0)
				if reveal {
					hoverClear = controlsReserve - 8
				}
				if btn.RightClicked() {
					openMenuAtPoint(btn)
				}
				dragSuppressed := false
				if canDragProj {
					dx, dy, held := btn.Dragged()
					if held {
						pd := &a.sessionList.projDrag
						if !pd.active {
							b := shell.Bounds()
							px, py, ok := btn.PointerPosition()
							startX, startY := b.X+b.W/2, b.Y+b.H/2
							if ok {
								startX, startY = b.X+px, b.Y+py
							}
							pd.active = true
							pd.started = false
							pd.projID = proj.ID
							pd.title = proj.Name
							pd.from = projIdx
							pd.to = projIdx
							pd.startX = startX
							pd.startY = startY
							pd.deltaX = 0
							pd.deltaY = 0
							pd.pointerX = startX
							pd.pointerY = startY
						}
						if pd.projID == proj.ID {
							pd.deltaX += dx
							pd.deltaY += dy
							pd.pointerX = pd.startX + pd.deltaX
							pd.pointerY = pd.startY + pd.deltaY
							if !pd.started && float32(math.Abs(float64(pd.deltaY))) >= sidebarDragThreshold {
								pd.started = true
							}
							if pd.started {
								projIDs := make([]string, len(a.projects))
								for i, pr := range a.projects {
									projIDs[i] = pr.ID
								}
								pd.to = computeDropTargetIndex(projIDs, a.sessionList.projRects, "", pd.from, pd.pointerY)
							}
						}
					} else if a.sessionList.projDrag.active && a.sessionList.projDrag.projID == proj.ID {
						pd := a.sessionList.projDrag
						a.sessionList.projDrag = sidebarProjectDragState{}
						if _, _, ended := btn.DragEnded(); ended && pd.started {
							dragSuppressed = true
							if pd.from != pd.to {
								a.moveProject(pd.from, pd.to)
							}
						}
					}
					if btn.PressCanceled() && a.sessionList.projDrag.active && a.sessionList.projDrag.projID == proj.ID {
						a.sessionList.projDrag = sidebarProjectDragState{}
					}
				}
				btn.Children(func() {
					ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
						folderIcon := iconFolder
						if open {
							folderIcon = iconFolderOpen
						}
						ui.Icon(c, folderIcon).Size(16, 16).TextColor(p.inkMuted).Shrink(0)
						plumeScrollTextWithClear(c, rowKey+"-name", proj.Name, 14, 400, p.inkMuted, hovered && !menuOpen, reveal, hoverClear, reduced)
						if !open && !reveal {
							a.buildGroupActivity(c, sessions, len(sessions), p.inkFaint, p)
						}
					})
				})
				pid := proj.ID
				if !dragSuppressed && btn.Clicked() {
					a.dismissSidebarHoverCard()
					a.toggleSectionCollapsed(secKey)
				}

				if reveal {
					p.motion(
						ui.Row(c.Key(rowKey+"-actions")).Absolute().Right(6).Top(5).Height(22).Gap(2).AlignItems(ui.Center),
						hoverRevealTransition(),
					).Children(func() {
						newBtn := a.sidebarSmallIconButton(c, rowKey+"-new", m.SidebarProjectNewSessionLabel(proj.Name), m.SidebarProjectNewSession(), iconSquarePen, false, p, func() {
							a.newChatInProject(pid)
						}, openMenuAtPoint)
						moreBtn := a.sidebarSmallIconButton(c, rowKey+"-more", m.SidebarProjectActionsLabel(proj.Name), m.SidebarProjectActions(), iconMoreHorizontal, menuOpen, p, nil, openMenuAtPoint)
						if newBtn.FocusVisible() || moreBtn.FocusVisible() {
							*projKBMode = true
						}
						if newBtn.Pressed() || moreBtn.Pressed() {
							*projKBMode = false
						}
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

			bg := ui.Transparent
			if reveal {
				bg = p.cardHover
			}
			p.hover(shell.Background(bg))
		})

		// 没有会话时不挂子节点：不显示空状态文案，也避免上内边距让空项目展开时多出高度（对齐旧 Plume ProjectList.tsx）。
		if len(sessions) > 0 {
			plumeCollapse(c, rowKey+"-children", open, reduced, func() {
				shown := a.projectShownCount(proj.ID)
				visibleCount := min(len(nodes), shown)
				visibleNodes := nodes[:visibleCount]
				visibleRootIDs := rootIDs[:min(len(rootIDs), visibleCount)]
				hidden := len(nodes) - visibleCount
				canCollapse := visibleCount > sidebarSessionPage
				pid := proj.ID
				ui.Column(c).FillWidth().Padding(4, 0, 0, 0).Gap(2).Children(func() {
					a.buildSessionTreeNodes(c, keyPrefix+"psess-", proj.ID, visibleNodes, visibleRootIDs, true, now, p)
					a.buildProjectShowMore(c, rowKey+"-showmore", hidden, canCollapse, reduced, p, func() {
						a.expandProjectSessions(pid)
					}, func() {
						a.collapseProjectSessions(pid)
					})
				})
			})
		}
	})

	if dropAfter {
		ui.Box(c.Key(rowKey + "-drop-after")).FillWidth().Height(2).Radius(1).Background(p.accent)
	}
}

// buildSidebarCarriedPill 在拖拽侧栏项目或会话时绘制跟随指针的标题胶囊（对齐旧版 DropIndicator.tsx CarriedPill）。
func (a *app) buildSidebarCarriedPill(c *ui.Context, p palette) {
	var title string
	var isProject bool
	var px, py float32
	switch {
	case a.sessionList.projDrag.started:
		title = a.sessionList.projDrag.title
		isProject = true
		px, py = a.sessionList.projDrag.pointerX, a.sessionList.projDrag.pointerY
	case a.sessionList.sessDrag.started:
		title = a.sessionList.sessDrag.title
		px, py = a.sessionList.sessDrag.pointerX, a.sessionList.sessDrag.pointerY
	default:
		return
	}
	if title == "" {
		return
	}
	winW, winH := c.Size()
	x := px + 12
	y := py + 12
	if winW > 0 {
		x = min(max(float32(8), x), max(float32(8), winW-208))
	}
	if winH > 0 {
		y = min(max(float32(8), y), max(float32(8), winH-40))
	}
	ic := iconMessageSquare
	if isProject {
		ic = iconFolder
	}
	ui.Overlay(c, func() {
		pill := ui.Row(c.Key("sidebar-carried-pill")).Absolute().Left(x).Top(y).MaxWidth(200).
			Padding(6, 10).Gap(8).AlignItems(ui.Center).Radius(p.rBtn).
			Background(p.float).Border(1, p.lineSoft).IgnoreInput(true)
		p.core.ApplyPopoverShadow(pill)
		pill.Children(func() {
			ui.Icon(c, ic).Size(14, 14).TextColor(p.accent).Shrink(0)
			ui.Text(c, title).FontSize(13).FontWeight(500).TextColor(p.ink).SingleLine().Shrink(1).MinWidth(0)
		})
	})
}
