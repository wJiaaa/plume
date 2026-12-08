// sidebar_projects.go 渲染侧栏项目分组块、1.0 OnPointer 拖拽重排交互与项目级快捷新建/菜单按钮。
package projects

import (
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	sidebarsess "plume/internal/app/sidebar/sessions"
	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/core/session"
	"plume/internal/core/workspace/project"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// bindProjectRowDrag 在 MyGo 1.0 OnPointer 事件流上绑定项目行拖拽排序与右键菜单，
// 保证按下→阈值判定→重排→松手/取消/卸载全路径清态，0px 原地单击绝不误抑点击。
func (a *view) bindProjectRowDrag(
	btn ui.Element,
	wrapFn func() ui.Element,
	projIdx int,
	proj project.Project,
	canDrag bool,
	onRightClick func(ui.Point),
) (consumeSuppressed func() bool) {
	suppressClick := false
	clearDrag := func(notify bool) {
		if a.SessionList.ProjDrag.Active && a.SessionList.ProjDrag.ProjID == proj.ID {
			a.SessionList.ProjDrag = state.SidebarProjectDragState{}
			if notify {
				a.Signals.Notify(kit.DomainSidebar, kit.DomainOverlays)
			}
		}
	}
	btn.OnPointer(func(ev ui.PointerEvent) {
		pd := &a.SessionList.ProjDrag
		switch ev.Kind {
		case ui.PointerPress:
			if ev.Button == 1 {
				if onRightClick != nil {
					onRightClick(ev.Window)
				}
				return
			}
			if ev.Button != 0 {
				return
			}
			a.DismissSidebarHoverCard()
			if !canDrag {
				return
			}
			suppressClick = false
			if wrapFn != nil {
				if w := wrapFn(); w != (ui.Element{}) {
					if a.SessionList.ProjRects == nil {
						a.SessionList.ProjRects = map[string]ui.Rect{}
					}
					a.SessionList.ProjRects[proj.ID] = w.Bounds()
				}
			}
			*pd = state.SidebarProjectDragState{
				Active: true, ProjID: proj.ID, Title: proj.Name, From: projIdx, To: projIdx,
				StartX: ev.Window.X, StartY: ev.Window.Y, PointerX: ev.Window.X, PointerY: ev.Window.Y,
			}
		case ui.PointerMove:
			if !canDrag || !pd.Active || pd.ProjID != proj.ID {
				return
			}
			pd.DeltaX, pd.DeltaY = ev.Window.X-pd.StartX, ev.Window.Y-pd.StartY
			pd.PointerX, pd.PointerY = ev.Window.X, ev.Window.Y
			if !pd.Started && float32(math.Abs(float64(pd.DeltaY))) >= state.SidebarDragThreshold {
				pd.Started = true
				a.DismissSidebarHoverCard()
				a.Signals.Notify(kit.DomainOverlays)
			}
			if pd.Started {
				projIDs := make([]string, len(a.Projects))
				for i, pr := range a.Projects {
					projIDs[i] = pr.ID
				}
				pd.To = kit.ComputeDropTargetIndex(projIDs, a.SessionList.ProjRects, "", pd.From, pd.PointerY)
				a.Signals.Notify(kit.DomainOverlays)
			}
		case ui.PointerRelease:
			if !canDrag || !pd.Active || pd.ProjID != proj.ID {
				return
			}
			snap := *pd
			*pd = state.SidebarProjectDragState{}
			if snap.Started {
				suppressClick = true
				if snap.From != snap.To {
					a.moveProject(snap.From, snap.To)
				}
				a.Signals.Notify(kit.DomainSidebar, kit.DomainOverlays)
			}
		case ui.PointerCancel:
			suppressClick = false
			clearDrag(pd.Started)
		}
	})
	ui.OnCleanup(func() { suppressClick = false; clearDrag(false) })
	return func() bool {
		if !suppressClick {
			return false
		}
		suppressClick = false
		return true
	}
}

// buildSidebarProjectGroup 画侧栏里单个项目的折叠分组头与下属会话列表，支持项目拖拽排序与项目内会话拖拽排序。
func (a *view) buildSidebarProjectGroup(
	keyPrefix string, projIdx int, proj project.Project, sessions []session.Summary,
	nodes []state.SessionTreeNode, rootIDs []string, now time.Time, p theme.Palette, sticky ProjectStickyHooks,
) {
	secKey := state.ProjectKeyPrefix + proj.ID
	open := func() bool {
		_ = a.Signals.Watch(kit.DomainSidebar)
		return !sidebarsess.IsSectionCollapsed(a.App, secKey)
	}
	rowKey := keyPrefix + "proj-" + proj.ID
	canDragProj := len(a.Projects) > 1
	reduced := a.ReduceMotion() || p.Reduced

	if canDragProj {
		ui.Show(func() bool {
			_ = a.Signals.Watch(kit.DomainOverlays)
			return a.SessionList.ProjDrag.Started && a.SessionList.ProjDrag.To == projIdx && a.SessionList.ProjDrag.From > projIdx
		}, func() {
			ui.Box().Key(rowKey+"-drop-before").Style(s.Width(s.Fill), s.Height(2), s.Radius(1), s.Background(p.Accent))
		})
	}

	wrapAttrs := []s.Attr{s.Width(s.Fill), s.Margin(0, 0, 8, 0)}
	if canDragProj {
		wrapAttrs = append(wrapAttrs, s.Opacity(func() float32 {
			_ = a.Signals.Watch(kit.DomainOverlays)
			if a.SessionList.ProjDrag.Started && a.SessionList.ProjDrag.ProjID == proj.ID {
				return 0.4
			}
			return 1
		}))
	}
	wrap := ui.Column().Key(rowKey + "-wrap").Style(wrapAttrs...)
	if canDragProj {
		wrap.Draw(func(_ *ui.Painter, r ui.Rect) {
			if r.H > 0 {
				if a.SessionList.ProjRects == nil {
					a.SessionList.ProjRects = map[string]ui.Rect{}
				}
				a.SessionList.ProjRects[proj.ID] = r
			}
		})
	}

	wrap.Children(func() {
		headWrap := ui.Box().Key(rowKey+"-head").Style(s.Width(s.Fill), s.Height(32), s.NoShrink(true))
		if sticky.Register != nil {
			sticky.Register(proj.ID, headWrap, wrap, 32, func() bool {
				return !sidebarsess.IsSectionCollapsed(a.App, secKey)
			}, projIdx < len(a.Projects)-1)
		}
		showInline := func() bool {
			return sticky.IsCaptured == nil || !sticky.IsCaptured(proj.ID)
		}
		headWrap.Children(func() {
			ui.Show(showInline, func() {
				a.buildProjectHeaderShell(rowKey, secKey, projIdx, proj, sessions, p, open, func() ui.Element { return wrap }, canDragProj, nil)
			})
		})

		// 没有会话时不挂子节点：不显示空状态文案，也避免上内边距让空项目展开时多出高度（对齐旧 Plume ProjectList.tsx）。
		if len(sessions) > 0 {
			anim.PlumeCollapse(rowKey+"-children", open, reduced, func() {
				shown := a.projectShownCount(proj.ID)
				visibleCount := min(len(nodes), shown)
				visibleNodes, visibleRootIDs := nodes[:visibleCount], rootIDs[:min(len(rootIDs), visibleCount)]
				hidden, canCollapse, pid := len(nodes)-visibleCount, visibleCount > sidebarSessionPage, proj.ID
				ui.Column().Style(s.Width(s.Fill), s.Padding(4, 0, 0, 0), s.Gap(2)).Children(func() {
					if a.host.BuildSessionTreeNodes != nil {
						a.host.BuildSessionTreeNodes(keyPrefix+"psess-", proj.ID, visibleNodes, visibleRootIDs, true, now, p)
					}
					a.buildProjectShowMore(rowKey+"-showmore", hidden, canCollapse, reduced, p,
						func() { a.expandProjectSessions(pid) },
						func() { a.collapseProjectSessions(pid) },
					)
				})
			})
		}
	})

	if canDragProj {
		ui.Show(func() bool {
			_ = a.Signals.Watch(kit.DomainOverlays)
			return a.SessionList.ProjDrag.Started && a.SessionList.ProjDrag.To == projIdx && a.SessionList.ProjDrag.From < projIdx
		}, func() {
			ui.Box().Key(rowKey+"-drop-after").Style(s.Width(s.Fill), s.Height(2), s.Radius(1), s.Background(p.Accent))
		})
	}
}

func (a *view) buildProjectHeaderShell(
	rowKey, secKey string, projIdx int, proj project.Project, sessions []session.Summary,
	p theme.Palette, open func() bool, wrapRef func() ui.Element, canDragProj bool, onAfterToggle func(),
) {
	m := locales.In(ui.Current().Locale())
	reduced := a.ReduceMotion() || p.Reduced
	hoveredSig, kbModeSig := ui.NewSignal(false), ui.NewSignal(false)
	menuOpenRaw := func() bool { return a.Workspace.ProjectMenu != nil && a.Workspace.ProjectMenu.ProjectID == proj.ID }
	menuOpen := func() bool { _ = a.Signals.Watch(kit.DomainOverlays); return menuOpenRaw() }

	// 2 颗 22px 按钮 + 2px 间距 + 6px 右内距 + 8px 呼吸缝 = 60px；按钮右侧内距 8px，让位 52px 防叠字。
	const controlsReserve float32 = 22*2 + 2 + 6 + 8

	openMenuAtPoint := func(pt ui.Point) {
		a.DismissSidebarHoverCard()
		a.openProjectMenuAtPoint(proj.ID, pt)
	}
	openMenuFromEl := func(src ui.Element) {
		b := src.Bounds()
		openMenuAtPoint(ui.Point{X: b.X + b.W/2, Y: b.Y + b.H})
	}

	var shell ui.Element
	revealMemo := ui.NewMemo(func() bool {
		if hoveredSig.Get() || menuOpen() {
			return true
		}
		return kbModeSig.Get() && shell != (ui.Element{}) && shell.FocusWithin()
	})

	shell = ui.Box().Key(rowKey).Style(
		s.Width(s.Fill), s.Height(32), s.Radius(p.RBtn),
		s.Background(func() s.Color {
			if revealMemo.Get() {
				return p.CardHover
			}
			return s.Transparent
		}),
		theme.HoverAttr(p.Animating),
	)
	shell.OnHover(func(in bool) {
		hoveredSig.Set(in)
		if in {
			if !menuOpenRaw() && !sidebarsess.IsSidebarDragging(a.App) {
				sidebarsess.TrackSidebarHoverCard(a.App, a.host.Sessions, state.HoverCardProject, proj.ID, shell.Bounds())
			}
			return
		}
		sidebarsess.LeaveSidebarHoverCard(a.App, a.host.Sessions, state.HoverCardProject, proj.ID)
	})
	shell.OnFocusLeave(func() { kbModeSig.Set(false) })

	shell.Children(func() {
		btn := ui.ButtonBase().Key(rowKey+"-btn").Style(
			s.Width(s.Fill), s.Height(32), s.Padding(0, 8, 0, 10), s.Radius(p.RBtn),
			s.Cursor(s.CursorPointer),
		).Label(m.SidebarProjectLabel(proj.Name))
		btn.OnPress(func(down bool) {
			if down {
				kbModeSig.Set(false)
				a.DismissSidebarHoverCard()
			}
		})
		btn.OnFocus(func(focused bool) {
			if focused && btn.FocusVisible() {
				kbModeSig.Set(true)
			}
		})
		consumeDrag := a.bindProjectRowDrag(btn, wrapRef, projIdx, proj, canDragProj, openMenuAtPoint)

		btn.Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Dynamic(func() {
					folderIcon := icons.Folder
					if open() {
						folderIcon = icons.FolderOpen
					}
					ui.Icon(folderIcon).Style(s.Width(16), s.Height(16), s.TextColor(p.InkMuted), s.NoShrink(true))
				})
				anim.PlumeScrollTextWithClear(
					rowKey+"-name", proj.Name, 14, theme.WeightRegular, p.InkMuted,
					func() bool { return hoveredSig.Get() && !menuOpen() },
					revealMemo, controlsReserve-8, reduced,
				)
				ui.Show(func() bool { return !open() && !revealMemo.Get() }, func() {
					sidebarsess.BuildGroupActivity(a.App, a.host.Sessions, sessions, len(sessions), p.InkFaint, p)
				})
			})
		})
		pid := proj.ID
		btn.OnClick(func() {
			if consumeDrag() {
				return
			}
			a.DismissSidebarHoverCard()
			sidebarsess.ToggleSectionCollapsed(a.App, secKey)
			if onAfterToggle != nil {
				onAfterToggle()
			}
		})

		ui.Show(revealMemo, func() {
			p.Motion(
				ui.Row().Key(rowKey+"-actions").Style(
					s.Position(s.Absolute), s.Right(6), s.Top(5), s.Height(22), s.Gap(2), s.Align(s.Center),
				),
				anim.HoverRevealTransition(),
			).Children(func() {
				newBtn := kit.SidebarSmallIconButton(rowKey+"-new", m.SidebarProjectNewSessionLabel(proj.Name), m.SidebarProjectNewSession(), icons.SquarePen, false, p, func() {
					a.newChatInProject(pid)
				}, openMenuFromEl)
				var moreBtn ui.Element
				moreBtn = kit.SidebarSmallIconButton(rowKey+"-more", m.SidebarProjectActionsLabel(proj.Name), m.SidebarProjectActions(), icons.MoreHorizontal, menuOpenRaw(), p, func() {
					if a.Workspace.ProjectMenu != nil && a.Workspace.ProjectMenu.ProjectID == pid && !a.Workspace.ProjectMenu.FromPoint {
						a.Workspace.ProjectMenu = nil
						a.Signals.Notify(kit.DomainOverlays, kit.DomainSidebar)
						return
					}
					a.Workspace.ProjectMenuAnchorHandle = moreBtn
					a.openProjectMenuAtAnchor(pid)
				}, openMenuFromEl)
				for _, b := range []ui.Element{newBtn, moreBtn} {
					el := b
					el.OnFocus(func(focused bool) {
						if focused && el.FocusVisible() {
							kbModeSig.Set(true)
						}
					})
					el.OnPress(func(down bool) {
						if down {
							kbModeSig.Set(false)
						}
					})
				}
				if menuOpenRaw() && !a.Workspace.ProjectMenu.FromPoint {
					a.Workspace.ProjectMenuAnchorHandle = moreBtn
				}
			})
		})
	})
}

// buildSidebarCarriedPill 在拖拽侧栏项目或会话时绘制跟随指针的标题胶囊（对齐旧版 DropIndicator.tsx CarriedPill）。
func (a *view) buildSidebarCarriedPill(p theme.Palette) {
	ui.Dynamic(func() {
		_ = a.Signals.Watch(kit.DomainOverlays)
		_ = a.Signals.Watch(kit.DomainSidebar)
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
		winSz := ui.Current().Size().Get()
		x, y := px+12, py+12
		if winSz.Width > 0 {
			x = min(max(float32(8), x), max(float32(8), winSz.Width-208))
		}
		if winSz.Height > 0 {
			y = min(max(float32(8), y), max(float32(8), winSz.Height-40))
		}
		ic := icons.MessageSquare
		if isProject {
			ic = icons.Folder
		}
		ui.Overlay(func() {
			pill := ui.Row().Key("sidebar-carried-pill").Style(
				s.Position(s.Absolute), s.Left(x), s.Top(y), s.MaxWidth(200),
				s.Padding(6, 10), s.Gap(8), s.Align(s.Center), s.Radius(p.RBtn),
				s.Background(p.Float), s.BorderWidth(1), s.BorderColor(p.LineSoft),
			).IgnoreInput(true)
			p.ApplyPopoverShadow(pill)
			pill.Children(func() {
				ui.Icon(ic).Style(s.Width(14), s.Height(14), s.TextColor(p.Accent), s.NoShrink(true))
				ui.Text(title).Style(s.FontSize(13), s.FontWeight(theme.WeightMedium), s.TextColor(p.Ink), s.SingleLine(true), s.Shrink(1), s.MinWidth(0))
			})
		})
	})
}
