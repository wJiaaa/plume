// sidebar_shell.go 渲染侧栏常驻/抽屉容器、分组骨架与可折叠分组标题行。
package rail

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/app/sidebar/projects"
	sidebarsess "plume/internal/app/sidebar/sessions"
	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *view) sidebarTreeStructuralSig(groups *state.SidebarGroupsCache, tick uint64) uint64 {
	return sidebarsess.SidebarTreeStructuralSig(a.App, groups, tick)
}

func (a *view) buildProjectSortAction(keyPrefix string, m locales.Messages, p theme.Palette) {
	sortBtn := kit.SidebarSmallIconButton(keyPrefix+"sec-projects-sort", m.SidebarProjectListSettings(), m.SidebarProjectListSettings(), icons.ListFilter, a.SessionList.ProjectSortMenuOpen, p, func() {
		next := !a.SessionList.ProjectSortMenuOpen
		a.CloseTransientPopovers()
		a.SessionList.ProjectSortMenuOpen = next
		a.Signals.Notify(kit.DomainOverlays, kit.DomainSidebar)
	}, nil)
	if prev := a.SessionList.ProjectSortBtnHandle; prev != sortBtn {
		a.SessionList.ProjectSortBtnHandle = sortBtn
		if a.SessionList.ProjectSortMenuOpen {
			ui.Current().Post(func() { a.Signals.Notify(kit.DomainOverlays) })
		}
	}
}

func (a *view) buildSidebarFooter(p theme.Palette, keyPrefix string) {
	ui.Column().Key(keyPrefix+"sidebar-footer").Style(
		s.NoShrink(true), s.Width(s.Fill), s.Padding(4, 10, 10, 10),
	).Children(func() {
		a.buildSidebarMeters(p, keyPrefix)
		a.settingsFooterRow(p, keyPrefix)
	})
}

// buildSidebarInner 采用三段式常驻骨架：顶部横向导航栏与底部系统栏永久常驻零重建，仅中部主体随插件自定义侧栏优雅平滑切换。
func (a *view) buildSidebarInner(p theme.Palette, keyPrefix string, scroll *ui.ScrollState, stickyBg s.Color, vibrantOuter ui.Reader[bool], sidebarW func() float32) {
	ui.Effect(func() { sidebarsess.BeginSidebarHoverCardFrame(a.App, a.host.Sessions) })
	m := locales.In(ui.Current().Locale())
	reduced := a.ReduceMotion() || p.Reduced

	// 1. 顶部常驻段：入口一横向胶囊导航栏（切页/切插件侧栏 0 重建、0px 抖动、弹簧动画完整连贯）。
	a.buildSidebarTopNavOnly(p, keyPrefix, func() float32 { return max(float32(0), sidebarW()-20) })

	// 2. 中部独立切换段：仅在主页默认侧栏与插件自定义侧栏（如 SSH 主机）间轻量淡入轻移切换。
	mountedOnce := false
	ui.Column().Key(keyPrefix+"sidebar-body-stage").Style(
		s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Overflow(s.Clip),
	).Children(func() {
		ui.DynamicOn(func() string {
			_ = a.Signals.Watch(kit.DomainSidebar)
			_ = a.Signals.Watch(kit.DomainOverlays)
			_ = a.Signals.Watch(kit.DomainPlugins)
			if customSidebar, pageID := a.activePageSidebar(m); customSidebar != nil {
				return pageID
			}
			return ""
		}, func(customPageID string) {
			animateSwitch := mountedOnce && !reduced
			mountedOnce = true
			stageBody := ui.Column().Key(keyPrefix+"sidebar-stage-"+customPageID).Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Overflow(s.Clip))
			if animateSwitch {
				anim.AnimateArrivalFade(stageBody, anim.PlumeDurationBase, anim.EasePlumeOut, reduced)
			}
			stageBody.Children(func() {
				if customPageID != "" {
					if customSidebar, pageID := a.activePageSidebar(m); customSidebar != nil {
						a.SessionList.Shortcuts.ListMoreOpen = false
						customSidebar.BuildRailPageSidebar(p, m, state.PageSidebarReq{
							PageID: pageID, KeyPrefix: keyPrefix, Width: ui.Untrack(sidebarW),
							StickyBg: stickyBg, VibrantOuter: vibrantOuter != nil && vibrantOuter.Peek(), ReducedMotion: reduced,
						})
						return
					}
				}
				a.buildSidebarDefaultChatBody(p, m, keyPrefix, scroll, reduced)
			})
		})
	})

	// 3. 底部常驻段：配额指示器与设置/通知/换肤 Footer（切页 0 重建、悬停态不丢失）。
	a.buildSidebarFooter(p, keyPrefix)
}

func (a *view) buildSidebarDefaultChatBody(p theme.Palette, m locales.Messages, keyPrefix string, scroll *ui.ScrollState, reduced bool) {
	a.buildSidebarChatTopSubZone(p, keyPrefix)
	sticky := anim.NewTwoLevelStickyController(scroll, func() uint64 { return a.Signals.Watch(kit.DomainSidebar) })
	timeTickSig, c := ui.NewSignal[uint64](0), ui.Current()
	var cancelTick func()
	var armTick func()
	armTick = func() {
		cancelTick = c.After(sidebarsess.SessionTimeRefreshStep, func() { timeTickSig.Set(timeTickSig.Peek() + 1); armTick() })
	}
	armTick()
	ui.OnCleanup(func() {
		if cancelTick != nil {
			cancelTick()
			cancelTick = nil
		}
	})

	ui.Box().Key(keyPrefix+"sidebar-scroll-host").Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
		anim.NativeScroll(p, keyPrefix+"sidebar-scroll", scroll, anim.NativeScrollOptions{
			Reduced: reduced, TopInset: 4, BottomInset: 4,
			OnScrollElement: sticky.AttachScroll,
		}, func() {
			// 用结构签名保活子树：拖拽期间不销毁正在按住的节点，避免指针捕获中断。
			ui.DynamicOn(func() uint64 {
				_ = a.Signals.Watch(kit.DomainSidebar)
				tick := timeTickSig.Get()
				return a.sidebarTreeStructuralSig(sidebarsess.SidebarGroups(a.App, a.host.Sessions), tick)
			}, func(_ uint64) {
				sticky.ResetEntries()
				groups := sidebarsess.SidebarGroups(a.App, a.host.Sessions)
				pinned, byProject, loose := groups.Pinned, groups.ByProject, groups.Loose
				now := kit.WallNow(ui.Current())
				firstSection := true
				sectionWrapAttrs := func() []s.Attr {
					if firstSection {
						return []s.Attr{s.Width(s.Fill)}
					}
					return []s.Attr{s.Width(s.Fill), s.Padding(16, 0, 0, 0)}
				}

				sectionOpen := func(secKey string) func() bool {
					return func() bool {
						_ = a.Signals.Watch(kit.DomainSidebar)
						return !sidebarsess.IsSectionCollapsed(a.App, secKey)
					}
				}
				projSticky := projects.ProjectStickyHooks{
					Register: func(projID string, headEl, wrapEl ui.Element, height float32, isOpen func() bool, hasNext bool) {
						sticky.RegisterL2(state.SectionKeyProjects, projID, headEl, wrapEl, height, isOpen, hasNext)
					},
					IsCaptured: sticky.IsL2Captured,
				}
				sectionOpenUntracked := func(secKey string) func() bool {
					return func() bool { return !sidebarsess.IsSectionCollapsed(a.App, secKey) }
				}

				listCol := ui.Column().Style(s.Width(s.Fill), s.Padding(8, 10))
				listColSize := listCol.Size()
				listCol.Children(func() {
					if len(pinned) > 0 {
						pinnedWrap := ui.Column().Key(keyPrefix + "sec-wrap-pinned").Style(sectionWrapAttrs()...)
						pinnedWrap.Children(func() {
							open := sectionOpen(state.SectionKeyPinned)
							pinnedHead := a.sectionHeader(keyPrefix+"sec-pinned", m.SidebarSectionPinned(), true, func() bool { return sticky.IsL1Captured(state.SectionKeyPinned) }, open, pinned, len(pinned), p, func() { sidebarsess.ToggleSectionCollapsed(a.App, state.SectionKeyPinned) }, "", nil, nil)
							sticky.RegisterL1(state.SectionKeyPinned, pinnedHead, pinnedWrap, 28, sectionOpenUntracked(state.SectionKeyPinned))
							anim.PlumeCollapse(keyPrefix+"col-pinned", open, reduced, func() {
								a.buildSessionTreeNodes(keyPrefix+"pin-", "", groups.PinnedTree, groups.PinnedRootIDs, false, now, p)
							})
						})
						firstSection = false
					}
					projWrap := ui.Column().Key(keyPrefix + "sec-wrap-projects").Style(sectionWrapAttrs()...)
					projWrap.Children(func() {
						open := sectionOpen(state.SectionKeyProjects)
						projHead := a.sectionHeader(keyPrefix+"sec-projects", m.SidebarSectionProjects(), true, func() bool { return sticky.IsL1Captured(state.SectionKeyProjects) }, open, groups.AllProjectSessions, len(a.Projects), p, func() { sidebarsess.ToggleSectionCollapsed(a.App, state.SectionKeyProjects) }, m.SidebarNewProject(), func() { projects.OpenProjectCreateDialog(a.App) }, func() { a.buildProjectSortAction(keyPrefix, m, p) })
						sticky.RegisterL1(state.SectionKeyProjects, projHead, projWrap, 28, sectionOpenUntracked(state.SectionKeyProjects))
						anim.PlumeCollapse(keyPrefix+"col-projects", open, reduced, func() {
							ui.Column().Style(s.Width(s.Fill)).Children(func() {
								for idx, proj := range a.Projects {
									projects.BuildSidebarProjectGroup(a.App, a.host.Projects, keyPrefix, idx, proj, byProject[proj.ID], groups.ProjectTrees[proj.ID], groups.ProjectRootIDs[proj.ID], now, p, projSticky)
								}
							})
						})
					})
					firstSection = false
					if len(loose) > 0 {
						recentWrap := ui.Column().Key(keyPrefix + "sec-wrap-recent").Style(sectionWrapAttrs()...)
						recentWrap.Children(func() {
							open := sectionOpen(state.SectionKeyRecent)
							recentHead := a.sectionHeader(keyPrefix+"sec-recent", m.SidebarSectionChats(), true, func() bool { return sticky.IsL1Captured(state.SectionKeyRecent) }, open, loose, len(loose), p, func() { sidebarsess.ToggleSectionCollapsed(a.App, state.SectionKeyRecent) }, m.SidebarNewLooseChat(), a.openLooseNewChat, nil)
							sticky.RegisterL1(state.SectionKeyRecent, recentHead, recentWrap, 28, sectionOpenUntracked(state.SectionKeyRecent))
							anim.PlumeCollapse(keyPrefix+"col-recent", open, reduced, func() {
								a.buildSessionTreeNodes(keyPrefix+"sess-", "", groups.LooseTree, groups.LooseRootIDs, false, now, p)
							})
						})
					}

					if len(pinned) == 0 && len(a.Projects) == 0 && len(loose) == 0 {
						ui.Column().Key(keyPrefix+"sidebar-empty").Style(
							s.Width(s.Fill), s.Padding(24, 8), s.Align(s.Center),
						).Children(func() {
							ui.Text(m.SidebarEmptyLine1()).Style(s.FontSize(13), s.LineHeight(1.625), s.TextColor(p.InkFaint))
							ui.Text(m.SidebarEmptyLine2()).Style(s.FontSize(13), s.LineHeight(1.625), s.TextColor(p.InkFaint))
						})
					}
				})
				ui.Watch(listColSize.Get, func(_, _ ui.Size) { sticky.Sync() })
				c.Post(sticky.Sync)
			})
		})
		a.buildSidebarStickyOverlay(sticky, p, m, keyPrefix)
	})
}

// buildSidebarDrawer 在窄窗口（< compactWindowWidth）下把侧栏画成覆盖正文的浮层抽屉，不挤压对话列。
func (a *view) buildSidebarDrawer(p theme.Palette, topInset float32) {
	c := ui.Current()
	winSize := c.Size()
	ui.Show(func() bool {
		_ = a.Signals.Watch(kit.DomainLayout)
		_ = a.Signals.Watch(kit.DomainSidebar)
		winW := winSize.Get().Width
		return a.SidebarOpen && winW > 0 && winW < kit.CompactWindowWidth
	}, func() {
		sz := winSize.Peek()
		m := locales.In(c.Locale())
		drawerW := min(kit.SidebarDefaultWidth, max(float32(220), sz.Width-kit.CardInset*2-36))
		scrimAlpha := kit.LerpFloat32(0.24, 0.40, p.DarkMix)
		closeDrawer := func() {
			if a.HasSessionOverlay() || a.Workspace.ProjectMenu != nil || a.SessionList.ProjectSortMenuOpen ||
				a.SessionList.Shortcuts.HasOverlay() || a.HasProjectDialog() ||
				(a.host.HasModalBackdropOpen != nil && a.host.HasModalBackdropOpen()) {
				return
			}
			a.SidebarOpen = false
			a.Signals.Notify(kit.DomainLayout, kit.DomainSidebar)
		}

		ui.Overlay(func() {
			backdrop := p.Motion(
				ui.Box().Key("sidebar-drawer-backdrop").Style(
					s.Position(s.Absolute), s.Left(0), s.Top(topInset), s.Right(0), s.Bottom(0),
					s.Background(s.RGBA(0, 0, 0, scrimAlpha)),
				),
				motion.BackdropFadeSpec(),
			)
			backdrop.OnPress(func(down bool) {
				if down {
					closeDrawer()
				}
			})

			drawer := ui.Column().Key("sidebar-drawer").Style(
				s.Position(s.Absolute), s.Left(kit.CardInset), s.Top(topInset),
				s.Width(drawerW), s.Height(max(float32(0), sz.Height-topInset-kit.CardInset)),
				s.Radius(p.RCard), s.Background(p.SidebarSurface), s.BorderWidth(1), s.BorderColor(p.LineFloat),
				s.Overflow(s.Clip),
			).Role(ui.RoleNavigation).Label(m.SidebarNavLabel())
			p.Motion(drawer, motion.DrawerSpec(false))
			kit.ApplyDialogShadow(drawer, p)
			drawer.OverlayShortcut(0, ui.KeyEscape, closeDrawer)
			drawer.Children(func() {
				a.buildSidebarInner(p, "drawer-", kit.EnsureScroll(&a.SidebarDrawerScroll), p.SidebarSurface, nil, func() float32 { return drawerW })
			})
		})
	})
}

// buildSidebarLive 响应式渲染无框极简常驻侧栏：拖拽调宽与滑行期间零重建，仅更新外框/内框宽、淡隐遮罩与水平微移。
func (a *view) buildSidebarLive(p theme.Palette, live SidebarLiveLayout) {
	readF := func(fn func() float32) float32 {
		if fn != nil {
			return fn()
		}
		return 0
	}
	metricsMemo := ui.NewMemo(func() [3]float32 {
		sw, op := readF(live.SidebarW), readF(live.OpenProgress)
		return [3]float32{sw, op, kit.SplitShellWidth(sw, op)}
	})
	visibleMemo := ui.NewMemo(func() bool { return metricsMemo.Get()[2] >= 0.5 })
	ui.DynamicOn(visibleMemo.Get, func(visible bool) {
		if !visible {
			a.closeAnchoredSidebarMenus()
			ui.Box().Key("sidebar-shell").Style(s.Width(0), s.NoShrink(true), s.Height(s.Fill), s.Overflow(s.Clip))
			return
		}
		vibrancy := ui.Current().Vibrancy()
		ui.Column().Key("sidebar-shell").Style(
			s.Width(func() s.Length { return s.Px(metricsMemo.Get()[2]) }), s.NoShrink(true), s.Height(s.Fill), s.Overflow(s.Clip),
		).Children(func() {
			if live.TopSpacerH > 0 {
				ui.Box().Key("sidebar-top-spacer").Style(s.Width(s.Fill), s.Height(live.TopSpacerH), s.NoShrink(true)).DragWindow()
			}
			body := ui.Column().Key("sidebar-body").Style(s.Width(func() s.Length { return s.Px(metricsMemo.Get()[0]) }), s.Grow(1), s.MinHeight(0), s.NoShrink(true))
			body.DrawOver(func(painter *ui.Painter, r ui.Rect) {
				if op := metricsMemo.Peek()[1]; op < 0.999 {
					painter.Fill(r, p.WindowOuterColor(vibrancy.Peek()).Alpha(1-op), 0)
				}
			})
			ui.Watch(func() float32 { return metricsMemo.Get()[1] }, func(_, _ float32) { body.Repaint() })
			body.Children(func() {
				ui.Column().Key("sidebar-content").Style(
					s.Grow(1), s.Width(s.Fill), s.MinHeight(0),
					ui.LivePose(func() s.Transform {
						if op := metricsMemo.Get()[1]; op < 0.999 {
							return s.Transform{X: -12 * (1 - op)}
						}
						return s.Transform{}
					}),
				).IgnoreInput(func() bool {
					_ = a.Signals.Watch(kit.DomainSidebar)
					return !a.SidebarOpen
				}).Children(func() {
					a.buildSidebarInner(p, "", kit.EnsureScroll(&a.SidebarScroll), p.WindowBg, vibrancy, func() float32 { return metricsMemo.Get()[0] })
				})
			})
		})
	})
}

// sectionHeader 对齐旧 Plume ProjectList.tsx 的 SectionLabel：
// 28px 高、13px medium、折叠箭头紧跟标题后悬停显示并旋转 90°；折起时右侧显示状态摘要或数量，悬停动作按钮出现时让位。
func (a *view) sectionHeader(
	key, title string, first bool, captured func() bool, open func() bool, sessions []session.Summary, count int,
	p theme.Palette, onToggle func(), actionLabel string, onAction, extraActions func(),
) ui.Element {
	wrapAttrs := []s.Attr{s.Width(s.Fill), s.Height(28), s.NoShrink(true)}
	if !first {
		wrapAttrs = append(wrapAttrs, s.Padding(16, 0, 0, 0), s.Height(44))
	}
	wrap := ui.Box().Key("box-" + key).Style(wrapAttrs...)
	hoveredSig := ui.NewSignal(false)
	wrap.OnHover(func(in bool) { hoveredSig.Set(in) })
	fgColor := func() s.Color {
		if hoveredSig.Get() {
			return p.InkMuted
		}
		return p.InkFaint
	}

	reduced := a.ReduceMotion() || p.Reduced
	collapsible := onToggle != nil
	showSelf := func() bool { return captured == nil || !captured() }
	wrap.Children(func() {
		ui.Show(showSelf, func() {
			renderContent := func() {
				ui.Row().Style(s.Width(s.Fill), s.Gap(4), s.Align(s.Center)).Children(func() {
					ui.Text(title).Style(s.FontSize(13), s.FontWeight(theme.WeightMedium), s.TextColor(fgColor), s.SingleLine(true))
					if collapsible {
						anim.RotatingChevronReveal(open, func() bool { return !open() || hoveredSig.Get() }, 12, p.InkMuted, reduced)
					}
					ui.Spacer()
					ui.Show(func() bool { return !open() }, func() {
						alpha := anim.AnimateToOrJump(func() float32 {
							if (onAction != nil || extraActions != nil) && hoveredSig.Get() {
								return 0
							}
							return 1
						}, anim.HoverFadeAnimation(), func() bool { return reduced })
						ui.Row().Key(key+"-summary").Style(
							s.MinWidth(20), s.Justify(s.End), s.Align(s.Center), ui.LiveOpacity(alpha),
						).Children(func() { sidebarsess.BuildGroupActivity(a.App, a.host.Sessions, sessions, count, p.InkFaint, p) })
					})
				})
			}
			if collapsible {
				header := ui.ButtonBase().Key(key).Style(
					s.Width(s.Fill), s.Height(28), s.Padding(0, 8), s.Radius(p.RBtn), s.Cursor(s.CursorPointer),
				).Label(title)
				header.Children(renderContent)
				header.OnClick(onToggle)
			} else {
				ui.Row().Key(key).Style(s.Width(s.Fill), s.Height(28), s.Padding(0, 8), s.Align(s.Center)).Children(renderContent)
			}

			if onAction != nil || extraActions != nil {
				ui.Show(func() bool {
					_ = a.Signals.Watch(kit.DomainOverlays)
					return hoveredSig.Get() || (extraActions != nil && a.SessionList.ProjectSortMenuOpen)
				}, func() {
					p.Motion(
						ui.Row().Key(key+"-actions").Style(
							s.Position(s.Absolute), s.Right(6), s.Bottom(0), s.Height(28), s.Align(s.Center), s.Gap(2),
						),
						anim.HoverRevealTransition(),
					).Children(func() {
						if extraActions != nil {
							extraActions()
						}
						if onAction != nil {
							kit.SidebarSmallIconButton(key+"-add", actionLabel, actionLabel, icons.Plus, false, p, onAction, nil)
						}
					})
				})
			}
		})
	})
	return wrap
}
