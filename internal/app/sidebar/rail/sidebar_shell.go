// sidebar_shell.go 渲染侧栏常驻/抽屉容器、分组骨架与可折叠分组标题行。
package rail

import (
	"math"
	"slices"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/sidebar/projects"
	sidebarsess "plume/internal/app/sidebar/sessions"
	"plume/internal/app/state/anim"
	statenav "plume/internal/app/state/interaction/navigation"
	"plume/internal/app/state/kit"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/edgefade"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

func (a *view) buildSidebarFooter(keyPrefix string) {
	ui.Column().Key(keyPrefix+"sidebar-footer").Style(
		s.NoShrink(true), s.Width(s.Fill), s.Padding(4, 10, 10, 10),
	).Children(func() {
		a.settingsFooterRow(keyPrefix)
	})
}

// buildSidebarInner 采用三段式常驻骨架：顶部横向导航栏与底部系统栏永久常驻零重建，仅中部主体随插件自定义侧栏以方案 A 轻推淡入平滑切换。
func (a *view) buildSidebarInner(keyPrefix string, scroll *ui.ScrollState, stickyBg s.Color, vibrantOuter ui.Reader[bool], sidebarW func() float32) {
	m := locales.In(ui.Untrack(ui.Current().Locale))

	// 1. 顶部常驻段：入口一横向胶囊导航栏（切页/切插件侧栏 0 重建、0px 抖动、弹簧动画完整连贯）。
	a.buildSidebarTopNavOnly(keyPrefix, func() float32 { return max(float32(0), sidebarW()-20) })

	// 2. 中部独立切换段：主页默认侧栏与插件自定义侧栏（如 PR / 拍档）按导航顺序驱动方案 A 轻推淡入。
	a.buildSidebarBodySlide(m, sidebarBodySlideReq{
		keyPrefix: keyPrefix, sidebarW: sidebarW,
		scroll: scroll, stickyBg: stickyBg, vibrantOuter: vibrantOuter,
	})

	// 3. 底部常驻段：设置/通知/换肤 Footer（切页 0 重建、悬停态不丢失，且用量环已迁至顶栏保持底栏纯净）。
	a.buildSidebarFooter(keyPrefix)
}

func (a *view) buildSidebarDefaultChatBody(keyPrefix string, scroll *ui.ScrollState, _ s.Color, _ ui.Reader[bool]) {
	c := ui.Current()
	r := theme.Reader()
	reducedFn := func() bool { return a.app.ReduceMotion() || r.Get().Reduced }
	inkFaint := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })
	a.buildSidebarChatTopSubZone(keyPrefix)
	sticky := layout.NewTwoLevelStickyController(scroll, func() uint64 {
		sb := a.app.SidebarSignals()
		h := kit.FnvMixUint64(kit.FnvMixUint64(sb.WatchSessions(), sb.WatchProjects()), sb.WatchGroups())
		return kit.FnvMixBool(h, a.app.IsSessionGroupsEnabled())
	})
	timeTickSig := a.host.sessionsHost().TimeTickSignal()
	// 因为相对时间文本仅影响各行尾部局部读数，所以定时器只推进 timeTickSig 供行尾细粒度订阅，绝不触发整棵侧栏树重建。
	if timeTickSig != nil {
		kit.StartIntervalTicker(c, sidebarsess.SessionTimeRefreshStep, nil, func(_ time.Time) {
			timeTickSig.Set(timeTickSig.Peek() + 1)
		})
	}

	sectionOpen := func(secKey string) func() bool {
		return func() bool {
			sb := a.app.SidebarSignals()
			_, _, _ = sb.WatchSessions(), sb.WatchProjects(), sb.WatchGroups()
			return !sidebarsess.IsSectionCollapsed(a.app, secKey)
		}
	}
	registerL1 := func(secKey string, headEl, wrapEl ui.Element) {
		sticky.RegisterL1(secKey, headEl, wrapEl, 28, func() bool {
			return !ui.Untrack(func() bool { return sidebarsess.IsSectionCollapsed(a.app, secKey) })
		})
		c.Post(sticky.Sync)
		ui.OnCleanup(func() {
			sticky.UnregisterL1(secKey, wrapEl)
			// 因为 OnCleanup 可能在 ui.Show 卸载期同步触发，延后到下一帧同步吸顶状态避免 OwnedWrites。
			c.Post(sticky.Sync)
		})
	}
	groupSticky := sidebarsess.GroupStickyHooks{
		Register: func(groupID string, headEl, wrapEl ui.Element, height float32, isOpen, hasNext func() bool) {
			sticky.RegisterL2(statenav.SectionKeyGroups, groupID, headEl, wrapEl, height, isOpen, hasNext)
			c.Post(sticky.Sync)
		},
		Unregister: func(groupID string, wrapEl ui.Element) {
			sticky.UnregisterL2(statenav.SectionKeyGroups, groupID, wrapEl)
			c.Post(sticky.Sync)
		},
		IsCaptured: sticky.IsL2Captured,
	}
	projSticky := projects.ProjectStickyHooks{
		Register: func(projID string, headEl, wrapEl ui.Element, height float32, isOpen, hasNext func() bool) {
			sticky.RegisterL2(statenav.SectionKeyProjects, projID, headEl, wrapEl, height, isOpen, hasNext)
			c.Post(sticky.Sync)
		},
		Unregister: func(projID string, wrapEl ui.Element) {
			sticky.UnregisterL2(statenav.SectionKeyProjects, projID, wrapEl)
			c.Post(sticky.Sync)
		},
		IsCaptured: sticky.IsL2Captured,
	}

	groupsMemo := a.newSidebarGroupsMemo()
	hasPinnedMemo := ui.NewMemo(func() bool { return len(groupsMemo.Get().cache.Pinned) > 0 })
	groupsEnabledMemo := ui.NewMemo(a.app.IsSessionGroupsEnabled)
	hasLooseMemo := ui.NewMemo(func() bool { return len(groupsMemo.Get().cache.Loose) > 0 })
	groupIDsMemo := ui.NewMemoFunc(func() []string {
		_ = a.app.SidebarSignals().WatchGroups()
		if !a.app.IsSessionGroupsEnabled() {
			return nil
		}
		items := a.app.SessionList.Groups.Items
		if len(items) == 0 {
			return nil
		}
		ids := make([]string, len(items))
		for i, g := range items {
			ids[i] = g.ID
		}
		return ids
	}, slices.Equal)
	projectIDsMemo := ui.NewMemoFunc(func() []string {
		_ = a.app.SidebarSignals().WatchProjects()
		projs := a.app.Projects()
		if len(projs) == 0 {
			return nil
		}
		ids := make([]string, len(projs))
		for i, p := range projs {
			ids[i] = p.ID
		}
		return ids
	}, slices.Equal)
	isEmptyMemo := ui.NewMemo(func() bool {
		return !hasPinnedMemo.Get() && len(groupIDsMemo.Get()) == 0 && len(projectIDsMemo.Get()) == 0 && !hasLooseMemo.Get()
	})
	var now time.Time

	// 因为 8px 顶部留白若放在可滚 listCol 内部，起滚会先把首个分组头向上滚走 8px 再触发吸顶，所以这里固定在滚动容器外缘。
	ui.Box().Key(keyPrefix+"sidebar-scroll-host").Style(
		s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Margin(8, 0, 0, 0),
	).Children(func() {
		layout.NativeScroll(keyPrefix+"sidebar-scroll", scroll, layout.NativeScrollOptions{
			TopInset: 4, BottomInset: func() float32 { return 4 },
			Sticky: sticky,
			OnScrollElement: func(sc ui.Element) {
				sticky.AttachScroll(sc)
				edgefade.Attach(sc, func() edgefade.Spec {
					return edgefade.Spec{
						TopClear:   float32(math.Ceil(float64(sticky.TopClear.Get()))),
						TopFade:    sticky.TopFade.Get(),
						BottomFade: sticky.BotFade.Get(),
					}
				})
			},
		}, func() {
			// 常驻分区骨架 + 稳定 ID ui.For：会话重命名、增删、排序、切语言与翻页均不销毁重建外层分区或相邻会话行。
			listCol := ui.Column().Key(keyPrefix+"sidebar-tree-col").Style(s.Width(s.Fill), s.Padding(0, 10, 8, 10))
			listColSize := listCol.Size()
			listCol.Children(func() {
				ui.Show(hasPinnedMemo, func() {
					pinnedWrap := ui.Column().Key(keyPrefix + "sec-wrap-pinned").Style(s.Width(s.Fill))
					pinnedWrap.Children(func() {
						open := sectionOpen(statenav.SectionKeyPinned)
						pinnedHead := a.sectionHeader(
							keyPrefix+"sec-pinned",
							locales.SidebarSectionPinned,
							true,
							func() bool { return sticky.IsL1Captured(statenav.SectionKeyPinned) },
							open,
							func() ([]session.Summary, int) {
								g := groupsMemo.Get().cache
								return g.Pinned, len(g.Pinned)
							},
							func() { sidebarsess.ToggleSectionCollapsed(a.app, statenav.SectionKeyPinned) },
							nil,
							nil,
							nil,
							nil,
						)
						registerL1(statenav.SectionKeyPinned, pinnedHead, pinnedWrap)
						display.CollapseDynamic(keyPrefix+"col-pinned", open, reducedFn, func() {
							a.buildLiveSessionTree(keyPrefix+"pin-", "pinned", "", func() []sidebarsess.SessionTreeNode {
								return groupsMemo.Get().cache.PinnedTree
							}, false, now)
						})
					})
				})

				ui.Show(groupsEnabledMemo, func() {
					groupsWrap := ui.Column().Key(keyPrefix+"sec-wrap-groups").Style(
						s.Width(s.Fill),
						s.Dynamic(func() s.Attr {
							if hasPinnedMemo.Get() {
								return s.Padding(16, 0, 0, 0)
							}
							return s.Padding(0)
						}),
					)
					groupsWrap.Children(func() {
						open := sectionOpen(statenav.SectionKeyGroups)
						groupsHead := a.sectionHeader(
							keyPrefix+"sec-groups",
							locales.SidebarSectionGroups,
							true,
							func() bool { return sticky.IsL1Captured(statenav.SectionKeyGroups) },
							open,
							func() ([]session.Summary, int) {
								g := groupsMemo.Get().cache
								return g.AllGroupSessions, len(a.app.SessionList.Groups.Items)
							},
							func() { sidebarsess.ToggleSectionCollapsed(a.app, statenav.SectionKeyGroups) },
							locales.SidebarNewGroup,
							func() { sidebarsess.OpenGroupCreateDialog(a.app, "") },
							nil,
							nil,
						)
						registerL1(statenav.SectionKeyGroups, groupsHead, groupsWrap)
						display.CollapseDynamic(keyPrefix+"col-groups", open, reducedFn, func() {
							ui.Column().Style(s.Width(s.Fill)).Children(func() {
								ui.For(groupIDsMemo, func(id string) string { return id }, func(groupID string) {
									sidebarsess.BuildSidebarGroupBlock(
										a.app, a.host.Sessions,
										keyPrefix, groupID, groupSticky,
										func(treePrefix string, limit func() int) {
											a.buildLiveSessionTree(treePrefix, "group", groupID, func() []sidebarsess.SessionTreeNode {
												nodes := groupsMemo.Get().cache.GroupTrees[groupID]
												if limit != nil {
													return nodes[:min(len(nodes), limit())]
												}
												return nodes
											}, true, now)
										},
									)
								})
							})
						})
					})
				})

				projWrap := ui.Column().Key(keyPrefix+"sec-wrap-projects").Style(
					s.Width(s.Fill),
					s.Dynamic(func() s.Attr {
						if hasPinnedMemo.Get() || groupsEnabledMemo.Get() {
							return s.Padding(16, 0, 0, 0)
						}
						return s.Padding(0)
					}),
				)
				sessState := a.sessionsState()
				sessState.SetProjectsDropEl(projWrap)
				ui.OnCleanup(func() {
					sessState.ClearProjectsDropElIf(projWrap)
				})
				projWrap.Children(func() {
					open := sectionOpen(statenav.SectionKeyProjects)
					projHead := a.sectionHeader(
						keyPrefix+"sec-projects",
						locales.SidebarSectionProjects,
						true,
						func() bool { return sticky.IsL1Captured(statenav.SectionKeyProjects) },
						open,
						func() ([]session.Summary, int) {
							g := groupsMemo.Get().cache
							return g.AllProjectSessions, len(a.app.Projects())
						},
						func() { sidebarsess.ToggleSectionCollapsed(a.app, statenav.SectionKeyProjects) },
						locales.SidebarNewProject,
						func() { projects.OpenProjectCreateDialog(a.app) },
						func() { a.buildProjectSortAction(keyPrefix) },
						func() bool {
							_ = a.app.SidebarSignals().WatchDrag()
							d := a.app.SessionList.SessDrag()
							return a.app.IsSessionGroupsEnabled() && d.Started && d.HoverUngroup == "projects"
						},
					)
					registerL1(statenav.SectionKeyProjects, projHead, projWrap)
					display.CollapseDynamic(keyPrefix+"col-projects", open, reducedFn, func() {
						ui.Column().Style(s.Width(s.Fill)).Children(func() {
							ui.For(projectIDsMemo, func(id string) string { return id }, func(projID string) {
								projects.BuildSidebarProjectGroup(
									a.app, a.host.Projects,
									keyPrefix, projID, projSticky,
									func(treePrefix string, limit func() int) {
										a.buildLiveSessionTree(treePrefix, "project", projID, func() []sidebarsess.SessionTreeNode {
											nodes := groupsMemo.Get().cache.ProjectTrees[projID]
											if limit != nil {
												return nodes[:min(len(nodes), limit())]
											}
											return nodes
										}, true, now)
									},
								)
							})
						})
					})
				})

				ui.Show(hasLooseMemo, func() {
					recentWrap := ui.Column().Key(keyPrefix+"sec-wrap-recent").Style(s.Width(s.Fill), s.Padding(16, 0, 0, 0))
					sessState.SetLooseDropEl(recentWrap)
					ui.OnCleanup(func() {
						sessState.ClearLooseDropElIf(recentWrap)
					})
					recentWrap.Children(func() {
						open := sectionOpen(statenav.SectionKeyRecent)
						recentHead := a.sectionHeader(
							keyPrefix+"sec-recent",
							locales.SidebarSectionChats,
							true,
							func() bool { return sticky.IsL1Captured(statenav.SectionKeyRecent) },
							open,
							func() ([]session.Summary, int) {
								g := groupsMemo.Get().cache
								return g.Loose, len(g.Loose)
							},
							func() { sidebarsess.ToggleSectionCollapsed(a.app, statenav.SectionKeyRecent) },
							locales.SidebarNewLooseChat,
							a.openLooseNewChat,
							nil,
							func() bool {
								_ = a.app.SidebarSignals().WatchDrag()
								d := a.app.SessionList.SessDrag()
								return a.app.IsSessionGroupsEnabled() && d.Started && d.HoverUngroup == "loose"
							},
						)
						registerL1(statenav.SectionKeyRecent, recentHead, recentWrap)
						display.CollapseDynamic(keyPrefix+"col-recent", open, reducedFn, func() {
							a.buildLooseSessionList(keyPrefix, groupsMemo, sessState, r, now)
						})
					})
				})

				ui.Show(isEmptyMemo, func() {
					ui.Column().Key(keyPrefix+"sidebar-empty").Style(
						s.Width(s.Fill), s.Padding(24, 8), s.Align(s.Center), s.Justify(s.Center),
					).Children(func() {
						ui.Text(locales.SidebarEmptyLine1).Style(s.FontSize(13), s.LineHeight(1.625), s.TextColor(inkFaint))
						ui.Text(locales.SidebarEmptyLine2).Style(s.FontSize(13), s.LineHeight(1.625), s.TextColor(inkFaint))
					})
				})
			})
			ui.Watch(listColSize.Get, func(_, _ ui.Size) { sticky.Sync() })
			c.Post(sticky.Sync)
		})
		a.buildSidebarStickyOverlay(sticky, keyPrefix)
	})
}

// buildSidebarDrawer 在窄窗口（< compactWindowWidth）下把侧栏画成覆盖正文的浮层抽屉，不挤压对话列。
func (a *view) buildSidebarDrawer(topInset float32) {
	c := ui.Current()
	r := theme.Reader()
	winSize := c.Size()
	ui.Show(func() bool {
		_ = a.app.WatchSidebarOpen()
		winW := winSize.Get().Width
		return a.app.SidebarOpen && winW > 0 && winW < kit.CompactWindowWidth
	}, func() {
		drawerWFn := func() float32 {
			return min(kit.SidebarDefaultWidth, max(float32(220), winSize.Get().Width-kit.CardInset*2-36))
		}
		drawerHFn := func() float32 {
			return max(float32(0), winSize.Get().Height-topInset-kit.CardInset)
		}
		closeDrawer := func() {
			win := a.app.MainWindow()
			if (a.app.SessionList.Menu != nil && win.OwnsSharedConfirm(a.app.SessionList.Menu.WindowID)) ||
				win.HasSessionDialog() || a.app.Workspace.ProjectMenu != nil || a.app.SessionList.Groups.Menu != nil ||
				a.app.SessionList.ProjectSortMenuOpen ||
				a.app.SessionList.Shortcuts.HasOverlay() || a.app.HasProjectDialog() || a.app.HasGroupDialog() ||
				(a.host.WatchModalBackdropOpen != nil && ui.Untrack(a.host.WatchModalBackdropOpen)) {
				return
			}
			a.app.SetSidebarOpen(false)
		}

		ui.Overlay(func() {
			backdrop := theme.ApplyMotion(
				ui.Box().Key("sidebar-drawer-backdrop").Style(
					s.Position(s.Absolute), s.Left(0), s.Top(topInset), s.Right(0), s.Bottom(0),
					s.Background(theme.ColorOf(r, func(cur theme.Palette) s.Color {
						return s.RGBA(0, 0, 0, theme.Lerp(0.24, 0.40, cur.DarkMix))
					})),
				),
				motion.BackdropFadeSpec(),
			)
			backdrop.OnPress(func(down bool) {
				if down {
					closeDrawer()
				}
			})
			// 因为侧栏抽屉叠在 sidebar-drawer-backdrop.OnPress 之上，所以必须挂防穿透护盾拦截空白区点击，且不污染 RoleNavigation 无障碍动作。
			drawer := ui.Column().Key("sidebar-drawer").Style(
				s.Position(s.Absolute), s.Left(kit.CardInset), s.Top(topInset),
				s.Width(func() s.Length { return s.Px(drawerWFn()) }),
				s.Height(func() s.Length { return s.Px(drawerHFn()) }),
				s.BorderWidth(1), s.Overflow(s.Clip),
				overlay.BlockBackdropPointerAttr(),
				theme.StyleOf(r, func(cur theme.Palette) s.Attr {
					return s.Of(s.Radius(cur.RCard), s.Background(cur.SidebarSurface), s.BorderColor(cur.LineFloat))
				}),
			).Role(ui.RoleNavigation).Label(locales.SidebarNavLabel)
			theme.ApplyMotion(drawer, motion.DrawerSpec(false))
			drawer.Style(theme.LiveDialogShadow())
			drawer.OverlayShortcut(0, ui.KeyEscape, closeDrawer)
			drawer.Children(func() {
				a.buildSidebarInner("drawer-", a.host.ScrollState().Drawer(), r.Peek().SidebarSurface, nil, drawerWFn)
			})
		})
	})
}

// buildSidebarLive 响应式渲染无框极简常驻侧栏：收起时以 Hidden 保留子树零拆建，滑行/拖拽期间仅更新外框宽与淡隐层。
func (a *view) buildSidebarLive(live SidebarLiveLayout) {
	r := theme.Reader()
	readF := func(fn func() float32) float32 {
		if fn != nil {
			return fn()
		}
		return 0
	}
	sidebarWMemo := ui.NewMemo(func() float32 { return float32(math.Round(float64(readF(live.SidebarW)))) })
	metricsMemo := ui.NewMemo(func() [3]float32 {
		sw, op := sidebarWMemo.Get(), readF(live.OpenProgress)
		return [3]float32{sw, op, kit.SplitShellWidth(sw, op)}
	})
	visibleMemo := ui.NewMemo(func() bool { return metricsMemo.Get()[2] >= 0.5 })
	ui.Watch(visibleMemo.Get, func(visible, _ bool) {
		if !visible {
			a.closeAnchoredSidebarMenus()
		}
	})
	rawVibrancy := ui.Current().Vibrancy()
	vibrancy := ui.NewMemo(func() bool {
		return rawVibrancy.Get() && !a.app.MainWindow().Intro.WatchOuterOpaque()
	})
	ui.Column().Key("sidebar-shell").Hidden(func() bool { return !visibleMemo.Get() }).Style(
		s.Width(func() s.Length { return s.Px(metricsMemo.Get()[2]) }), s.NoShrink(true), s.Height(s.Fill), s.Align(s.End), s.Overflow(s.Clip),
	).Children(func() {
		ui.Show(func() bool { return readF(live.TopSpacerH) > 0 }, func() {
			ui.Box().Key("sidebar-top-spacer").Style(
				s.Width(s.Fill), s.Height(func() s.Length { return s.Px(readF(live.TopSpacerH)) }), s.NoShrink(true),
			).DragWindow()
		})
		body := ui.Column().Key("sidebar-body").Style(s.Width(func() s.Length { return s.Px(sidebarWMemo.Get()) }), s.Grow(1), s.MinHeight(0), s.NoShrink(true))
		body.DrawOver(func(painter *ui.Painter, rect ui.Rect) {
			if vibrancy.Peek() {
				return
			}
			if op := metricsMemo.Peek()[1]; op < 0.999 {
				painter.Fill(rect, r.Peek().WindowOuterColor(false).Alpha(1-op), 0)
			}
		})
		theme.RepaintOn(body, r)
		ui.Watch(func() [2]float32 {
			v := float32(0)
			if vibrancy.Get() {
				v = 1
			}
			return [2]float32{metricsMemo.Get()[1], v}
		}, func(_, _ [2]float32) {
			if visibleMemo.Peek() {
				body.Repaint()
			}
		})
		body.Children(func() {
			ui.Column().Key("sidebar-content").Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0)).IgnoreInput(func() bool {
				_ = a.app.WatchSidebarOpen()
				return !a.app.SidebarOpen
			}).Children(func() {
				a.buildSidebarInner("", a.host.ScrollState().Main(), r.Peek().WindowBg, vibrancy, sidebarWMemo.Get)
			})
		})
	})
}

// sectionHeader 对齐旧 Plume ProjectList.tsx 的 SectionLabel：
// 28px 高、13px medium、折叠箭头紧跟标题后悬停显示并旋转 90°；折起时右侧动态展示状态摘要或数量，悬停动作按钮出现时让位。
func (a *view) sectionHeader(
	key string, title func() string, first bool, captured func() bool, open func() bool,
	summaryFn func() ([]session.Summary, int),
	onToggle func(), actionLabel func() string, onAction, extraActions func(),
	ungroupActive func() bool,
) ui.Element {
	r := theme.Reader()
	wrapAttrs := []s.Attr{s.Width(s.Fill), s.Height(28), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)}
	var actionTop float32
	if !first {
		actionTop = 16
		wrapAttrs = append(wrapAttrs, s.Padding(16, 0, 0, 0), s.Height(44))
	}
	isUngroup := func() bool { return ungroupActive != nil && ungroupActive() }
	if ungroupActive != nil {
		wrapAttrs = append(wrapAttrs, theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			if isUngroup() {
				return s.Of(
					s.Radius(cur.RBtn), s.Background(cur.AccentDim),
					s.BorderWidth(1), s.BorderColor(cur.Accent.Alpha(0.55)),
				)
			}
			return s.Of(s.Background(s.Transparent), s.BorderWidth(0))
		}))
	}
	wrap := ui.Box().Key("box-" + key).Style(wrapAttrs...)
	hoveredSig := ui.NewSignal(false)
	wrap.OnHover(func(in bool) { hoveredSig.Set(in) })
	fgColor := func() s.Color {
		cur := r.Get()
		if isUngroup() {
			return cur.Accent
		}
		if hoveredSig.Get() {
			return cur.InkMuted
		}
		return cur.InkFaint
	}
	inkMuted := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })
	reducedFn := func() bool { return a.app.ReduceMotion() || r.Get().Reduced }
	collapsible := onToggle != nil
	showSelf := func() bool { return captured == nil || !captured() }
	wrap.Children(func() {
		ui.Show(showSelf, func() {
			renderContent := func() {
				ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Gap(4), s.Align(s.Center)).Children(func() {
					ui.Text(title).Style(
						s.FontSize(13), s.LineHeight(1.2), s.FontWeight(theme.WeightMedium), s.TextColor(fgColor), s.SingleLine(true),
					)
					if collapsible {
						anim.RotatingChevronReveal(open, func() bool { return !open() || hoveredSig.Get() }, 12, inkMuted, false)
					}
					ui.Spacer()
					ui.Show(isUngroup, func() {
						ui.Text(locales.SidebarGroupDropUngroupHint).Style(
							s.FontSize(11), s.FontWeight(theme.WeightMedium), s.Padding(1, 6),
							s.SingleLine(true), s.NoShrink(true),
							theme.StyleOf(r, func(cur theme.Palette) s.Attr {
								return s.Of(
									s.TextColor(cur.Accent), s.Radius(cur.RPill),
									s.Background(cur.Shell), s.BorderWidth(1), s.BorderColor(cur.Accent.Alpha(0.45)),
								)
							}),
						)
					})
					ui.Show(func() bool { return !open() && !isUngroup() }, func() {
						summaryRow := ui.Row().Key(key+"-summary").Style(
							s.Height(s.Fill), s.MinWidth(20), s.Justify(s.End), s.Align(s.Center),
						)
						if onAction != nil || extraActions != nil {
							alpha := theme.AnimateToOrJump(func() float32 {
								if hoveredSig.Get() {
									return 0
								}
								return 1
							}, theme.HoverFadeAnimation(), reducedFn)
							summaryRow.Style(ui.LiveOpacity(alpha))
						}
						type summaryKey struct {
							mark          sidebarsess.GroupActivityMark
							active, count int
						}
						summaryRow.Children(func() {
							ui.DynamicOn(func() summaryKey {
								sb := a.app.SidebarSignals()
								_, _, _ = sb.WatchSessions(), sb.WatchProjects(), sb.WatchGroups()
								list, cnt := summaryFn()
								mark, active := sidebarsess.GroupActivityOf(a.app, a.host.Sessions, list)
								return summaryKey{mark: mark, active: active, count: cnt}
							}, func(sk summaryKey) {
								sidebarsess.BuildGroupActivityResolved(a.app, sk.mark, sk.active, sk.count, s.Color{})
							})
						})
					})
				})
			}
			if collapsible {
				primitive.ClickableBox(primitive.ClickableBoxSpec{
					Key: key, Label: title, Tone: primitive.ToneBare,
					FillWidth: true, Padding: s.Padding(0, 8), Radius: primitive.RadiusBtn,
					ExtraStyle: []s.Attr{s.Height(s.Fill)}, OnClick: onToggle,
				}).Children(renderContent)
			} else {
				ui.Row().Key(key).Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(0, 8), s.Align(s.Center)).Children(renderContent)
			}
			if onAction != nil || extraActions != nil {
				ui.Show(func() bool {
					_ = a.app.SidebarSignals().WatchMenus()
					return hoveredSig.Get() || (extraActions != nil && a.app.SessionList.ProjectSortMenuOpen)
				}, func() {
					theme.ApplyMotion(
						ui.Row().Key(key+"-actions").Style(
							s.Position(s.Absolute), s.Top(actionTop), s.Bottom(0), s.Right(4), s.Align(s.Center), s.Gap(2),
						),
						anim.HoverRevealTransition(),
					).Children(func() {
						if extraActions != nil {
							extraActions()
						}
						if onAction != nil {
							action.IconButton(action.IconSpec{
								Key:      key + "-add",
								Icon:     icons.Plus,
								Label:    actionLabel,
								Tooltip:  actionLabel,
								Size:     22,
								IconSize: 13,
								Radius:   theme.Peek().RBtn,
								OnClick:  onAction,
							})
						}
					})
				})
			}
		})
	})
	return wrap
}
