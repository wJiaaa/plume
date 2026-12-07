// sidebar_projects.go 渲染侧栏项目分组块、拖拽重排交互与项目级快捷新建/菜单按钮。
package projects

import (
	"math"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"time"

	"github.com/egoist/mygo/ui"

	sidebarsess "plume/internal/app/sidebar/sessions"
	"plume/internal/app/state/anim"
	"plume/internal/core/session"
	"plume/internal/core/workspace/project"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// buildSidebarProjectGroup 画侧栏里单个项目的折叠分组头与下属会话列表，支持项目拖拽排序与项目内会话拖拽排序。
func (a *view) buildSidebarProjectGroup(
	c *ui.Context,
	keyPrefix string,
	projIdx int,
	proj project.Project,
	sessions []session.Summary,
	nodes []state.SessionTreeNode,
	rootIDs []string,
	now time.Time,
	p theme.Palette,
	applyStickyBg func(ui.Element),
) {
	m := locales.In(c.Locale())
	secKey := state.ProjectKeyPrefix + proj.ID
	open := !sidebarsess.IsSectionCollapsed(a.App, secKey)
	rowKey := keyPrefix + "proj-" + proj.ID
	canDragProj := len(a.Projects) > 1

	dropBefore := canDragProj && a.SessionList.ProjDrag.Started && a.SessionList.ProjDrag.To == projIdx && a.SessionList.ProjDrag.From > projIdx
	dropAfter := canDragProj && a.SessionList.ProjDrag.Started && a.SessionList.ProjDrag.To == projIdx && a.SessionList.ProjDrag.From < projIdx
	draggingThis := canDragProj && a.SessionList.ProjDrag.Started && a.SessionList.ProjDrag.ProjID == proj.ID

	if dropBefore {
		ui.Box(c.Key(rowKey + "-drop-before")).FillWidth().Height(2).Radius(1).Background(p.Accent)
	}

	wrap := ui.Column(c.Key(rowKey+"-wrap")).FillWidth().Margin(0, 0, 8, 0)
	if canDragProj {
		if r := wrap.Bounds(); r.H > 0 {
			a.SessionList.ProjRects[proj.ID] = r
		}
	}
	if draggingThis {
		wrap.Opacity(0.4)
	}
	reduced := a.ReduceMotion(c)
	wrap.Children(func() {
		headWrap := ui.Box(c.Key(rowKey + "-head")).FillWidth().Sticky().Top(0).ZIndex(20)
		if applyStickyBg != nil {
			applyStickyBg(headWrap)
		} else {
			headWrap.Background(p.SidebarSurface)
		}
		headWrap.Children(func() {
			shell := ui.Box(c.Key(rowKey)).FillWidth().Height(32).Radius(p.RBtn)
			hovered := shell.Hovered()
			focusWithin := shell.FocusWithin()
			projKBMode := ui.Local(shell, "proj-kb-focus", func() bool { return false })
			if !focusWithin {
				*projKBMode = false
			}
			menuOpen := a.Workspace.ProjectMenu != nil && a.Workspace.ProjectMenu.ProjectID == proj.ID

			// 2 颗 22px 按钮 + 2px 间距 + 6px 右内距 + 8px 呼吸缝 = 60px；按钮右侧内距 8px，让位 52px 防叠字。
			const controlsReserve float32 = 22*2 + 2 + 6 + 8

			openMenuAtPoint := func(src ui.Element) {
				a.DismissSidebarHoverCard()
				px, py, _ := src.PointerPosition()
				b := src.Bounds()
				a.openProjectMenuAtPoint(proj.ID, ui.Point{X: b.X + px, Y: b.Y + py})
			}

			if hovered && !menuOpen && !draggingThis && !sidebarsess.IsSidebarDragging(a.App) {
				sidebarsess.TrackSidebarHoverCard(a.App, a.host.Sessions, c, state.HoverCardProject, proj.ID, shell.Bounds())
			}

			reveal := hovered || menuOpen
			shell.Children(func() {
				btn := ui.ButtonBase(c.Key(rowKey+"-btn")).FillWidth().Height(32).Padding(0, 8, 0, 10).Radius(p.RBtn).
					Cursor(ui.CursorPointer).Label(m.SidebarProjectLabel(proj.Name))
				if btn.Pressed() {
					*projKBMode = false
					a.DismissSidebarHoverCard()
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
						pd := &a.SessionList.ProjDrag
						if !pd.Active {
							b := shell.Bounds()
							px, py, ok := btn.PointerPosition()
							startX, startY := b.X+b.W/2, b.Y+b.H/2
							if ok {
								startX, startY = b.X+px, b.Y+py
							}
							pd.Active = true
							pd.Started = false
							pd.ProjID = proj.ID
							pd.Title = proj.Name
							pd.From = projIdx
							pd.To = projIdx
							pd.StartX = startX
							pd.StartY = startY
							pd.DeltaX = 0
							pd.DeltaY = 0
							pd.PointerX = startX
							pd.PointerY = startY
						}
						if pd.ProjID == proj.ID {
							pd.DeltaX += dx
							pd.DeltaY += dy
							pd.PointerX = pd.StartX + pd.DeltaX
							pd.PointerY = pd.StartY + pd.DeltaY
							if !pd.Started && float32(math.Abs(float64(pd.DeltaY))) >= state.SidebarDragThreshold {
								pd.Started = true
							}
							if pd.Started {
								projIDs := make([]string, len(a.Projects))
								for i, pr := range a.Projects {
									projIDs[i] = pr.ID
								}
								pd.To = kit.ComputeDropTargetIndex(projIDs, a.SessionList.ProjRects, "", pd.From, pd.PointerY)
							}
						}
					} else if a.SessionList.ProjDrag.Active && a.SessionList.ProjDrag.ProjID == proj.ID {
						pd := a.SessionList.ProjDrag
						a.SessionList.ProjDrag = state.SidebarProjectDragState{}
						if _, _, ended := btn.DragEnded(); ended && pd.Started {
							dragSuppressed = true
							if pd.From != pd.To {
								a.moveProject(pd.From, pd.To)
							}
						}
					}
					if btn.PressCanceled() && a.SessionList.ProjDrag.Active && a.SessionList.ProjDrag.ProjID == proj.ID {
						a.SessionList.ProjDrag = state.SidebarProjectDragState{}
					}
				}
				btn.Children(func() {
					ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
						folderIcon := icons.Folder
						if open {
							folderIcon = icons.FolderOpen
						}
						ui.Icon(c, folderIcon).Size(16, 16).TextColor(p.InkMuted).Shrink(0)
						anim.PlumeScrollTextWithClear(c, rowKey+"-name", proj.Name, 14, 400, p.InkMuted, hovered && !menuOpen, reveal, hoverClear, reduced)
						if !open && !reveal {
							sidebarsess.BuildGroupActivity(a.App, a.host.Sessions, c, sessions, len(sessions), p.InkFaint, p)
						}
					})
				})
				pid := proj.ID
				if !dragSuppressed && btn.Clicked() {
					a.DismissSidebarHoverCard()
					sidebarsess.ToggleSectionCollapsed(a.App, secKey)
				}

				if reveal {
					p.Motion(
						ui.Row(c.Key(rowKey+"-actions")).Absolute().Right(6).Top(5).Height(22).Gap(2).AlignItems(ui.Center),
						anim.HoverRevealTransition(),
					).Children(func() {
						newBtn := kit.SidebarSmallIconButton(c, rowKey+"-new", m.SidebarProjectNewSessionLabel(proj.Name), m.SidebarProjectNewSession(), icons.SquarePen, false, p, func() {
							a.newChatInProject(pid)
						}, openMenuAtPoint)
						moreBtn := kit.SidebarSmallIconButton(c, rowKey+"-more", m.SidebarProjectActionsLabel(proj.Name), m.SidebarProjectActions(), icons.MoreHorizontal, menuOpen, p, nil, openMenuAtPoint)
						if newBtn.FocusVisible() || moreBtn.FocusVisible() {
							*projKBMode = true
						}
						if newBtn.Pressed() || moreBtn.Pressed() {
							*projKBMode = false
						}
						if menuOpen && !a.Workspace.ProjectMenu.FromPoint {
							moreBtn.Bind(&a.Workspace.ProjectMenuAnchorHandle)
						}
						moreBtn.OnClick(func() {
							if a.Workspace.ProjectMenu != nil && a.Workspace.ProjectMenu.ProjectID == pid && !a.Workspace.ProjectMenu.FromPoint {
								a.Workspace.ProjectMenu = nil
								return
							}
							a.openProjectMenuAtAnchor(pid)
						})
					})
				}
			})

			bg := ui.Transparent
			if reveal {
				bg = p.CardHover
			}
			p.Hover(shell.Background(bg))
		})

		// 没有会话时不挂子节点：不显示空状态文案，也避免上内边距让空项目展开时多出高度（对齐旧 Plume ProjectList.tsx）。
		if len(sessions) > 0 {
			anim.PlumeCollapse(c, rowKey+"-children", open, reduced, func() {
				shown := a.projectShownCount(proj.ID)
				visibleCount := min(len(nodes), shown)
				visibleNodes := nodes[:visibleCount]
				visibleRootIDs := rootIDs[:min(len(rootIDs), visibleCount)]
				hidden := len(nodes) - visibleCount
				canCollapse := visibleCount > sidebarSessionPage
				pid := proj.ID
				ui.Column(c).FillWidth().Padding(4, 0, 0, 0).Gap(2).Children(func() {
					a.host.BuildSessionTreeNodes(c, keyPrefix+"psess-", proj.ID, visibleNodes, visibleRootIDs, true, now, p)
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
		ui.Box(c.Key(rowKey + "-drop-after")).FillWidth().Height(2).Radius(1).Background(p.Accent)
	}
}

// buildSidebarCarriedPill 在拖拽侧栏项目或会话时绘制跟随指针的标题胶囊（对齐旧版 DropIndicator.tsx CarriedPill）。
func (a *view) buildSidebarCarriedPill(c *ui.Context, p theme.Palette) {
	var title string
	var isProject bool
	var px, py float32
	switch {
	case a.SessionList.ProjDrag.Started:
		title = a.SessionList.ProjDrag.Title
		isProject = true
		px, py = a.SessionList.ProjDrag.PointerX, a.SessionList.ProjDrag.PointerY
	case a.SessionList.SessDrag.Started:
		title = a.SessionList.SessDrag.Title
		px, py = a.SessionList.SessDrag.PointerX, a.SessionList.SessDrag.PointerY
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
	ic := icons.MessageSquare
	if isProject {
		ic = icons.Folder
	}
	ui.Overlay(c, func() {
		pill := ui.Row(c.Key("sidebar-carried-pill")).Absolute().Left(x).Top(y).MaxWidth(200).
			Padding(6, 10).Gap(8).AlignItems(ui.Center).Radius(p.RBtn).
			Background(p.Float).Border(1, p.LineSoft).IgnoreInput(true)
		p.ApplyPopoverShadow(pill)
		pill.Children(func() {
			ui.Icon(c, ic).Size(14, 14).TextColor(p.Accent).Shrink(0)
			ui.Text(c, title).FontSize(13).FontWeight(500).TextColor(p.Ink).SingleLine().Shrink(1).MinWidth(0)
		})
	})
}
