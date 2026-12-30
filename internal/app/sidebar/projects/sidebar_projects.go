// sidebar_projects.go 渲染侧栏项目分组块、1.0 OnPointer 拖拽重排交互、跟随胶囊与项目级快捷新建/菜单按钮。
package projects

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	sidebarsess "plume/internal/app/sidebar/sessions"
	"plume/internal/app/state/anim"
	statenav "plume/internal/app/state/interaction/navigation"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// bindProjectRowDrag 通过共享垂直拖拽 helper 在 MyGo 1.0 OnPointer 事件流上绑定项目行拖拽排序与右键菜单：
// 依托挂载期登记的 ProjEls 活体元素实时计算落点，移动期仅更新 DragY 信号（零每像素 DragRev 广播）。
func (a *view) bindProjectRowDrag(
	btn ui.Element,
	projID string,
	draggable bool,
	onRightClick func(ui.Point),
) (consumeSuppressed func() bool) {
	return sidebarsess.BindVerticalRowDrag(a.app, btn, a.app.SessionList.ProjDragRef(), sidebarsess.VerticalRowDragSpec{
		ItemID: projID,
		Title: func() string {
			if proj, _ := a.app.FindProject(projID); proj != nil {
				return proj.Name
			}
			return ""
		},
		CanDrag: func() bool {
			return draggable && len(a.app.Projects()) > 1
		},
		Index: func() int {
			_, idx := a.app.FindProject(projID)
			return idx
		},
		IDs: func() []string {
			projs := a.app.Projects()
			ids := make([]string, len(projs))
			for i, pr := range projs {
				ids[i] = pr.ID
			}
			return ids
		},
		Els: func() map[string]ui.Element {
			return a.host.ViewState().projEls
		},
		FallbackRects: func() map[string]ui.Rect {
			return a.host.ViewState().projRects
		},
		OnLeftPress: func(pt ui.Point) {
			sidebarsess.PressSidebarHoverCard(a.app, a.host.Sessions, statenav.HoverCardProject, projID, true, pt)
		},
		OnRightClick: onRightClick,
		OnMove:       a.moveProject,
	})
}

// buildSidebarProjectGroup 渲染侧栏单个常驻项目的折叠分组头与下属会话列表，支持项目拖拽排序与项目内会话拖拽排序。
func (a *view) buildSidebarProjectGroup(
	keyPrefix, projID string,
	sticky ProjectStickyHooks,
	renderTree func(keyPrefix string, limit func() int),
) {
	r := theme.Reader()
	accent := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Accent })
	reducedFn := func() bool { return a.app.ReduceMotion() || r.Get().Reduced }
	secKey := statenav.ProjectKeyPrefix + projID
	open := func() bool {
		_ = a.app.SidebarSignals().WatchProjects()
		return !sidebarsess.IsSectionCollapsed(a.app, secKey)
	}
	rowKey := keyPrefix + "proj-" + projID
	dropAt := func(before bool) func() bool {
		return func() bool {
			_ = a.app.SidebarSignals().WatchDrag()
			d := a.app.SessionList.ProjDrag()
			if !d.Started {
				return false
			}
			_, idx := a.app.FindProject(projID)
			if idx < 0 || d.To != idx {
				return false
			}
			if before {
				return d.From > idx
			}
			return d.From < idx
		}
	}

	ui.Show(dropAt(true), func() {
		ui.Box().Key(rowKey+"-drop-before").Style(s.Width(s.Fill), s.Height(2), s.Radius(1), s.Background(accent))
	})

	wrap := ui.Column().Key(rowKey+"-wrap").Style(
		s.Width(s.Fill),
		s.Margin(0, 0, 8, 0),
		s.Opacity(func() float32 {
			_ = a.app.SidebarSignals().WatchDrag()
			d := a.app.SessionList.ProjDrag()
			if d.Started && d.ItemID == projID {
				return 0.4
			}
			return 1
		}),
	)
	// 始终登记 ProjEls 句柄并在卸载时同步清理吸顶项，确保新增第二个项目后首项立即可拖拽且无死句柄。
	st := a.host.ViewState()
	if st.projEls == nil {
		st.projEls = map[string]ui.Element{}
	}
	st.projEls[projID] = wrap
	ui.OnCleanup(func() {
		if st.projEls != nil && st.projEls[projID] == wrap {
			delete(st.projEls, projID)
		}
		if sticky.Unregister != nil {
			sticky.Unregister(projID, wrap)
		}
	})

	hasSessions := ui.NewMemo(func() bool {
		sb := a.app.SidebarSignals()
		_, _, _ = sb.WatchSessions(), sb.WatchProjects(), sb.WatchGroups()
		_ = a.app.WatchStageNav()
		return len(sidebarsess.SidebarGroups(a.app, a.host.Sessions).ProjectTrees[projID]) > 0
	})

	wrap.Children(func() {
		headWrap := ui.Box().Key(rowKey+"-head").Style(
			s.Width(s.Fill), s.Height(32), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
		)
		if sticky.Register != nil {
			sticky.Register(
				projID,
				headWrap,
				wrap,
				32,
				func() bool {
					return !ui.Untrack(func() bool { return sidebarsess.IsSectionCollapsed(a.app, secKey) })
				},
				func() bool {
					_, idx := a.app.FindProject(projID)
					return idx >= 0 && idx < len(a.app.Projects())-1
				},
			)
		}
		showInline := func() bool {
			return sticky.IsCaptured == nil || !sticky.IsCaptured(projID)
		}
		headWrap.Children(func() {
			ui.Show(showInline, func() {
				a.buildProjectHeaderShell(rowKey, secKey, projID, open, true, nil)
			})
		})

		// 没有会话时不挂子节点：不显示空状态文案，也避免上内边距让空项目展开时多出高度（对齐旧 Plume ProjectList.tsx）。
		ui.Show(hasSessions, func() {
			display.CollapseDynamic(rowKey+"-children", open, reducedFn, func() {
				ui.Column().Style(s.Width(s.Fill), s.Padding(4, 0, 0, 0), s.Gap(2)).Children(func() {
					if renderTree != nil {
						renderTree(keyPrefix+"psess-", func() int {
							// 因为外层 groupsMemo 按分组树签名去重，分页条数变化不会改变树签名，
							// 所以这里必须订阅项目信号，驱动会话树按新上限重算。
							_ = a.app.SidebarSignals().WatchProjects()
							return a.projectShownCount(projID)
						})
					}
					type projShowMoreKey struct {
						hidden      int
						canCollapse bool
					}
					ui.DynamicOn(func() projShowMoreKey {
						sb := a.app.SidebarSignals()
						_, _, _ = sb.WatchSessions(), sb.WatchProjects(), sb.WatchGroups()
						_ = a.app.WatchStageNav()
						total := len(sidebarsess.SidebarGroups(a.app, a.host.Sessions).ProjectTrees[projID])
						visible := min(total, a.projectShownCount(projID))
						return projShowMoreKey{
							hidden:      total - visible,
							canCollapse: visible > sidebarSessionPage,
						}
					}, func(sk projShowMoreKey) {
						sidebarsess.BuildShowMore(
							rowKey+"-showmore", sk.hidden, sk.canCollapse, a.app.ReduceMotion() || r.Peek().Reduced,
							func() { a.expandProjectSessions(projID) },
							func() { a.collapseProjectSessions(projID) },
						)
					})
				})
			})
		})
	})

	ui.Show(dropAt(false), func() {
		ui.Box().Key(rowKey+"-drop-after").Style(s.Width(s.Fill), s.Height(2), s.Radius(1), s.Background(accent))
	})
}

func (a *view) buildProjectHeaderShell(
	rowKey, secKey, pid string,
	open func() bool,
	draggable bool,
	onAfterToggle func(),
) {
	c := ui.Current()
	r := theme.Reader()
	inkMuted := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })
	hoveredSig, kbModeSig := ui.NewSignal(false), ui.NewSignal(false)
	projName := func() string {
		_ = a.app.SidebarSignals().WatchProjects()
		if proj, _ := a.app.FindProject(pid); proj != nil {
			return proj.Name
		}
		return ""
	}
	menuOpenRaw := func() bool {
		return a.app.Workspace.ProjectMenu != nil && a.app.Workspace.ProjectMenu.ProjectID == pid
	}
	menuOpen := func() bool {
		_ = a.app.SidebarSignals().WatchMenus()
		return menuOpenRaw()
	}

	const controlsReserve float32 = 22*2 + 2 + 6 + 8

	openMenuAtPoint := func(pt ui.Point) {
		a.app.DismissSidebarHoverCard()
		a.openProjectMenuAtPoint(pid, pt)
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
		s.Width(s.Fill), s.Height(32), s.Align(s.Center), s.Justify(s.Center),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			bg := s.Transparent
			if revealMemo.Get() {
				bg = cur.CardHover
			}
			return s.Of(s.Radius(cur.RBtn), s.Background(bg), theme.HoverAttr(cur.Animating))
		}),
	)
	shell.OnHover(func(in bool) {
		hoveredSig.Set(in)
		if in {
			if !menuOpenRaw() && !sidebarsess.IsSidebarDragging(a.app) {
				sidebarsess.TrackSidebarHoverCard(a.app, a.host.Sessions, statenav.HoverCardProject, pid, shell.Bounds())
			}
			return
		}
		sidebarsess.LeaveSidebarHoverCard(a.app, a.host.Sessions, statenav.HoverCardProject, pid)
	})
	shell.OnPointerMove(func(x, y float32) {
		if !menuOpenRaw() && !sidebarsess.IsSidebarDragging(a.app) {
			b := shell.Bounds()
			sidebarsess.MoveSidebarHoverCard(
				a.app, a.host.Sessions,
				statenav.HoverCardProject, pid, b, ui.Point{X: b.X + x, Y: b.Y + y},
			)
		}
	})
	shell.OnFocusLeave(func() { kbModeSig.Set(false) })

	shell.Children(func() {
		var consumeDrag func() bool
		btn := primitive.ClickableBox(primitive.ClickableBoxSpec{
			Key:        rowKey + "-btn",
			Label:      func() string { return locales.SidebarProjectLabel(projName()) },
			Tone:       primitive.ToneBare,
			Radius:     primitive.RadiusBtn,
			FillWidth:  true,
			Align:      s.Center,
			Padding:    s.Padding(0, 8, 0, 10),
			ExtraStyle: []s.Attr{s.Height(s.Fill)},
			OnClick: func() {
				if consumeDrag != nil && consumeDrag() {
					return
				}
				sidebarsess.PressSidebarHoverCard(a.app, a.host.Sessions, statenav.HoverCardProject, pid, false, ui.Point{})
				sidebarsess.ToggleSectionCollapsed(a.app, secKey)
				if onAfterToggle != nil {
					onAfterToggle()
				}
			},
			Children: func(_ primitive.InteractiveState) {
				ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
					ui.DynamicOn(open, func(isOpen bool) {
						folderIcon := icons.Folder
						if isOpen {
							folderIcon = icons.FolderOpen
						}
						ui.Icon(folderIcon).Style(s.Width(16), s.Height(16), s.TextColor(s.Palette.TextMuted), s.NoShrink(true))
					})
					anim.PlumeScrollTextWithClear(
						rowKey+"-name", projName, 14, theme.WeightRegular, inkMuted,
						func() bool { return hoveredSig.Get() && !menuOpen() },
						revealMemo, controlsReserve-8, false,
					)
					ui.Show(func() bool { return !open() && !revealMemo.Get() }, func() {
						type projSummaryKey struct {
							mark          sidebarsess.GroupActivityMark
							active, count int
						}
						ui.DynamicOn(func() projSummaryKey {
							sb := a.app.SidebarSignals()
							_, _, _ = sb.WatchSessions(), sb.WatchProjects(), sb.WatchGroups()
							list := sidebarsess.SidebarGroups(a.app, a.host.Sessions).ByProject[pid]
							mark, active := sidebarsess.GroupActivityOf(a.app, a.host.Sessions, list)
							return projSummaryKey{mark: mark, active: active, count: len(list)}
						}, func(sk projSummaryKey) {
							sidebarsess.BuildGroupActivityResolved(a.app, sk.mark, sk.active, sk.count, s.Color{})
						})
					})
				})
			},
		})
		btn.OnPress(func(down bool) {
			if down {
				kbModeSig.Set(false)
				sidebarsess.PressSidebarHoverCard(a.app, a.host.Sessions, statenav.HoverCardProject, pid, false, ui.Point{})
			}
		})
		btn.OnFocus(func(focused bool) {
			if focused && btn.FocusVisible() {
				kbModeSig.Set(true)
			}
		})
		consumeDrag = a.bindProjectRowDrag(btn, pid, draggable, openMenuAtPoint)

		ui.Show(revealMemo, func() {
			theme.ApplyMotion(
				ui.Row().Key(rowKey+"-actions").Style(
					s.Position(s.Absolute), s.Top(0), s.Bottom(0), s.Right(4), s.Gap(2), s.Align(s.Center),
				),
				anim.HoverRevealTransition(),
			).Children(func() {
				newBtn := kit.SidebarSmallIconButton(
					rowKey+"-new",
					func() string { return locales.SidebarProjectNewSessionLabel(projName()) },
					locales.SidebarProjectNewSession,
					icons.SquarePen,
					false,
					func() {
						a.newChatInProject(pid)
					},
					openMenuFromEl,
				)
				var moreBtn ui.Element
				moreBtn = kit.SidebarSmallMenuButton(
					rowKey+"-more",
					func() string { return locales.SidebarProjectActionsLabel(projName()) },
					locales.SidebarProjectActions,
					icons.MoreHorizontal,
					menuOpenRaw,
					func() {
						if a.app.Workspace.ProjectMenu != nil && a.app.Workspace.ProjectMenu.ProjectID == pid && !a.app.Workspace.ProjectMenu.FromPoint {
							a.app.Workspace.ProjectMenu = nil
							a.app.SidebarSignals().BumpMenus()
							return
						}
						a.host.ViewState().projectMenuAnchorHandle = moreBtn
						a.openProjectMenuAtAnchor(pid)
					},
					openMenuFromEl,
				)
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
				ui.Effect(func() {
					st := a.host.ViewState()
					if menuOpen() && a.app.Workspace.ProjectMenu != nil && !a.app.Workspace.ProjectMenu.FromPoint && st.projectMenuAnchorHandle != moreBtn {
						st.projectMenuAnchorHandle = moreBtn
						c.Post(a.app.SidebarSignals().BumpMenus)
					}
				})
				ui.OnCleanup(func() {
					st := a.host.ViewState()
					if st.projectMenuAnchorHandle == moreBtn {
						st.projectMenuAnchorHandle = ui.Element{}
					}
				})
			})
		})
	})
}
