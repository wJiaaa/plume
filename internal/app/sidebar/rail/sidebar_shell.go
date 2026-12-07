// sidebar_shell.go 渲染顶部工具栏、侧栏常驻/抽屉容器、新建对话入口与可折叠分组标题行。
package rail

import (
	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"
	"plume/internal/app/state"

	"plume/internal/app/sidebar/projects"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"

	sidebarsess "plume/internal/app/sidebar/sessions"
)

// buildTopToolbar 画浮在 macOS 顶行红绿灯右侧的后退、前进和侧栏开关：位置固定，不随侧栏开合移动。
func (a *view) buildTopToolbar(c *ui.Context, p theme.Palette, left, topBarH float32) {
	a.buildTopToolbarForPage(c, p, left, topBarH, true, nil)
}

// buildTopToolbarForPage 画浮在 macOS 顶行红绿灯右侧的导航控制区；独立页隐藏侧栏开关但保留后退/前进，并在其后挂接 PageToolbar 扩展槽。
func (a *view) buildTopToolbarForPage(c *ui.Context, p theme.Palette, left, topBarH float32, showSidebarToggle bool, pageToolbar func()) {
	ui.Row(c.Key("top-toolbar")).Absolute().Left(left).Top((topBarH - 28) / 2).Height(28).ZIndex(30).
		AlignItems(ui.Center).Gap(2).Children(func() {
		a.buildTopToolbarControlsForPage(c, p, showSidebarToggle, pageToolbar)
	})
}

// buildTopToolbarControls 画顶行左端并排的后退、前进和侧栏开关，供 macOS 浮层顶行与 Windows/Linux 顶带共用。
func (a *view) buildTopToolbarControls(c *ui.Context, p theme.Palette) {
	a.buildTopToolbarControlsForPage(c, p, true, nil)
}

// buildTopToolbarControlsForPage 按 [侧栏开关] [后退] [前进] [搜索] 顺序渲染顶行左端导航控制区，并在其后挂接 PageToolbar 扩展槽。
func (a *view) buildTopToolbarControlsForPage(c *ui.Context, p theme.Palette, showSidebarToggle bool, pageToolbar func()) {
	m := locales.In(c.Locale())
	canBack := sidebarsess.CanStepHistory(a.App, -1)
	canForward := sidebarsess.CanStepHistory(a.App, 1)
	stepNav := func(delta int) {
		a.LeavePluginRailPage()
		a.AgentRuntime.LeaveExtensions()
		if a.host.StepHistory != nil {
			a.host.StepHistory(delta)
		}
	}
	if showSidebarToggle {
		a.buildSidebarToggleButton(c, p)
	}
	a.toolbarIconButton(c, "nav-back", m.ToolbarBack(), m.ToolbarBack(), icons.ArrowLeft, !canBack, false, p, func() { stepNav(-1) })
	a.toolbarIconButton(c, "nav-forward", m.ToolbarForward(), m.ToolbarForward(), icons.ArrowRight, !canForward, false, p, func() { stepNav(1) })
	a.toolbarIconButton(c, "top-search", m.RailSearch(), m.RailCommandPaletteTooltip(kit.ShortcutLabel("K")), icons.Search, false, a.Overlays.CmdKOpen, p, func() {
		if a.host.ToggleCmdK != nil {
			a.host.ToggleCmdK(c)
		}
	})
	if pageToolbar != nil {
		ui.Row(c.Key("page-toolbar-slot")).Height(28).Padding(0, 0, 0, 4).AlignItems(ui.Center).Gap(4).Children(pageToolbar)
	}
}

// buildSidebarToggleButton 画侧栏开关图标按钮，图标左侧那格随侧栏开合淡入淡出（对齐 window-controls.tsx 的 SidebarIcon）。
func (a *view) buildSidebarToggleButton(c *ui.Context, p theme.Palette) {
	m := locales.In(c.Locale())
	tip := m.ToolbarCollapseSidebar(kit.ShortcutLabel("B"))
	if !a.SidebarOpen {
		tip = m.ToolbarExpandSidebar(kit.ShortcutLabel("B"))
	}
	kit.SplitPaneToggleButton(c, "sidebar-toggle", tip, tip, a.SidebarOpen, false, a.ReduceMotion(c), p, func() {
		a.host.ToggleSidebarClean()
	})
}

func (a *view) toolbarIconButton(c *ui.Context, key, label, tip string, icon *ui.SVG, disabled, active bool, p theme.Palette, onClick func()) {
	kit.IconButton(c, p, kit.IconButtonSpec{
		Key:              key,
		Icon:             icon,
		Label:            label,
		Tooltip:          tip,
		TooltipPlacement: kit.TooltipBottom,
		Size:             28,
		IconSize:         15,
		Radius:           p.RBtn,
		Disabled:         disabled,
		Active:           active,
		OnClick:          onClick,
	})
}

// buildSidebarInner 画固定顶栏导航、中部可滑动主体（默认会话列表或插件自定义侧栏）与底部「设置」栏，供常驻侧栏与窄窗抽屉共用。
func (a *view) buildSidebarInner(c *ui.Context, p theme.Palette, keyPrefix string, scroll *ui.ScrollState, stickyBg ui.Color, vibrantOuter bool, sidebarW float32) {
	sidebarsess.BeginSidebarHoverCardFrame(a.App, a.host.Sessions)
	if a.SessionList.ProjDrag.Active {
		if _, idx := a.FindProject(a.SessionList.ProjDrag.ProjID); idx < 0 || sidebarsess.IsSectionCollapsed(a.App, state.SectionKeyProjects) {
			a.SessionList.ProjDrag = state.SidebarProjectDragState{}
		}
	}
	if a.SessionList.SessDrag.Active {
		if _, ok := a.FindSession(a.SessionList.SessDrag.SessionID); !ok {
			a.SessionList.SessDrag = state.SidebarSessionDragState{}
		}
	}
	m := locales.In(c.Locale())
	reduced := p.Reduced || a.ReduceMotion(c)
	catalog := a.buildShortcutCatalog(m)
	topNavPinned, listPinned := a.resolveDualNavPinned(catalog)

	a.buildSidebarTopNavOnly(c, p, keyPrefix, max(float32(0), sidebarW-20), topNavPinned)
	customSidebar, pageID := a.activePageSidebar(m)
	if customSidebar != nil {
		// 切入自定义侧栏页时收起默认会话侧栏入口二编辑浮层，仅保留入口一顶部胶囊栏与底部系统栏。
		a.SessionList.Shortcuts.EditMode = false
		a.SessionList.Shortcuts.PickerOpen = false
		a.SessionList.Shortcuts.ListMoreOpen = false
	}
	a.buildSidebarBodySlide(c, p, m, sidebarBodySlideReq{
		keyPrefix: keyPrefix, sidebarW: sidebarW, reduced: reduced,
		scroll: scroll, stickyBg: stickyBg, vibrantOuter: vibrantOuter,
		catalog: catalog, topNavPinned: topNavPinned, listPinned: listPinned,
		customSidebar: customSidebar, pageID: pageID,
	})
	ui.Column(c.Key(keyPrefix+"sidebar-footer")).Shrink(0).FillWidth().Padding(4, 10, 10, 10).Children(func() {
		a.settingsFooterRow(c, p, keyPrefix)
	})
}

// buildSidebarDefaultBody 渲染默认会话侧栏主体：顶部「新对话」与快捷列表 + 下方原生滚动会话树。
func (a *view) buildSidebarDefaultBody(c *ui.Context, p theme.Palette, m locales.Messages, req sidebarBodySlideReq) {
	keyPrefix, scroll, stickyBg, vibrantOuter, reduced := req.keyPrefix, req.scroll, req.stickyBg, req.vibrantOuter, req.reduced
	a.buildSidebarDefaultTopArea(c, p, keyPrefix, req.catalog, req.listPinned)
	// 两头都不渐隐：顶上有吸顶的「聊天」标题盖住滚过去的行（对齐旧 Plume Sidebar.tsx）。
	var scrollTopY float32
	applyStickyBg := func(el ui.Element) {
		if !vibrantOuter {
			el.Background(stickyBg)
			return
		}
		// 毛玻璃外置侧栏：未滚动/未吸顶时保持完全透明（像素级零色差）；
		// 仅当滚动后该标题实际吸顶压住下方会话行时，柔和淡入圆角半透明底板避免叠字。
		pinned := false
		if scroll != nil && scroll.Y > 1 {
			if r := el.Bounds(); r.H > 0 && r.Y <= scrollTopY+14 {
				pinned = true
			}
		}
		target := float32(0)
		if pinned {
			target = 1
		}
		alpha := anim.AnimateToOrJump(el, "sticky-pin-bg", target, anim.HoverFadeAnimation(), reduced)
		if alpha > 0.005 {
			el.Radius(p.RBtn).Background(p.WindowBg.Alpha(theme.Lerp(0.84, 0.86, p.DarkMix) * alpha))
		}
	}
	anim.NativeScroll(c, p, keyPrefix+"sidebar-scroll", scroll, anim.NativeScrollOptions{
		Reduced:         reduced,
		TopInset:        4,
		BottomInset:     4,
		OnScrollElement: func(sc ui.Element) { scrollTopY = sc.Bounds().Y },
	}, func() {
		ui.Column(c).FillWidth().Padding(8, 10, 8, 10).Children(func() {
			groups := sidebarsess.SidebarGroups(a.App, a.host.Sessions)
			pinned, byProject, loose := groups.Pinned, groups.ByProject, groups.Loose
			now := c.Now()
			c.After(sidebarsess.SessionTimeRefreshStep)
			firstSection := true

			if len(pinned) > 0 {
				pinWrap := ui.Column(c.Key(keyPrefix + "sec-wrap-pinned")).FillWidth()
				if !firstSection {
					pinWrap.Padding(16, 0, 0, 0)
				}
				pinWrap.Children(func() {
					open := !sidebarsess.IsSectionCollapsed(a.App, state.SectionKeyPinned)
					a.sectionHeader(c, keyPrefix+"sec-pinned", m.SidebarSectionPinned(), true, false, open, pinned, len(pinned), p, applyStickyBg, func() {
						sidebarsess.ToggleSectionCollapsed(a.App, state.SectionKeyPinned)
					}, "", nil, nil)
					anim.PlumeCollapse(c, keyPrefix+"col-pinned", open, reduced, func() {
						a.buildSessionTreeNodes(c, keyPrefix+"pin-", "", groups.PinnedTree, groups.PinnedRootIDs, false, now, p)
					})
				})
				firstSection = false
			}

			// 「项目」分区在没有项目时也保留，创建第一个项目不必离开侧栏（对齐旧 Plume ProjectList.tsx）。
			{
				projWrap := ui.Column(c.Key(keyPrefix + "sec-wrap-projects")).FillWidth()
				if !firstSection {
					projWrap.Padding(16, 0, 0, 0)
				}
				projWrap.Children(func() {
					open := !sidebarsess.IsSectionCollapsed(a.App, state.SectionKeyProjects)
					a.sectionHeader(c, keyPrefix+"sec-projects", m.SidebarSectionProjects(), true, false, open, groups.AllProjectSessions, len(a.Projects), p, applyStickyBg, func() {
						sidebarsess.ToggleSectionCollapsed(a.App, state.SectionKeyProjects)
					}, m.SidebarNewProject(), func() { projects.OpenProjectCreateDialog(a.App) }, func() {
						sortBtn := kit.SidebarSmallIconButton(c, keyPrefix+"sec-projects-sort", m.SidebarProjectListSettings(), m.SidebarProjectListSettings(), icons.ListFilter, a.SessionList.ProjectSortMenuOpen, p, func() {
							next := !a.SessionList.ProjectSortMenuOpen
							a.CloseTransientPopovers()
							a.SessionList.ProjectSortMenuOpen = next
						}, nil)
						sortBtn.Bind(&a.SessionList.ProjectSortBtnHandle)
					})
					anim.PlumeCollapse(c, keyPrefix+"col-projects", open, reduced, func() {
						ui.Column(c).FillWidth().Children(func() {
							for idx, proj := range a.Projects {
								projects.BuildSidebarProjectGroup(a.App, a.host.Projects, c, keyPrefix, idx, proj, byProject[proj.ID], groups.ProjectTrees[proj.ID], groups.ProjectRootIDs[proj.ID], now, p, applyStickyBg)
							}
						})
					})
				})
				firstSection = false
			}

			if len(loose) > 0 {
				looseWrap := ui.Column(c.Key(keyPrefix + "sec-wrap-recent")).FillWidth()
				if !firstSection {
					looseWrap.Padding(16, 0, 0, 0)
				}
				looseWrap.Children(func() {
					open := !sidebarsess.IsSectionCollapsed(a.App, state.SectionKeyRecent)
					a.sectionHeader(c, keyPrefix+"sec-recent", m.SidebarSectionChats(), true, true, open, loose, len(loose), p, applyStickyBg, func() {
						sidebarsess.ToggleSectionCollapsed(a.App, state.SectionKeyRecent)
					}, m.SidebarNewLooseChat(), func() {
						a.openLooseNewChat()
					}, nil)
					anim.PlumeCollapse(c, keyPrefix+"col-recent", open, reduced, func() {
						a.buildSessionTreeNodes(c, keyPrefix+"sess-", "", groups.LooseTree, groups.LooseRootIDs, false, now, p)
					})
				})
			}

			if len(pinned) == 0 && len(a.Projects) == 0 && len(loose) == 0 {
				ui.Column(c.Key(keyPrefix+"sidebar-empty")).FillWidth().Padding(24, 8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, m.SidebarEmptyLine1()).FontSize(13).LineHeight(1.625).TextColor(p.InkFaint)
					ui.Text(c, m.SidebarEmptyLine2()).FontSize(13).LineHeight(1.625).TextColor(p.InkFaint)
				})
			}
		})
	})
}

// buildSidebarDrawer 在窄窗口（< compactWindowWidth）下把侧栏画成覆盖正文的浮层抽屉，不挤压对话列。
func (a *view) buildSidebarDrawer(c *ui.Context, p theme.Palette, topInset float32) {
	winW, winH := c.Size()
	if !a.SidebarOpen || winW <= 0 || winW >= kit.CompactWindowWidth {
		return
	}
	m := locales.In(c.Locale())
	drawerW := min(kit.SidebarDefaultWidth, max(float32(220), winW-kit.CardInset*2-36))
	scrimAlpha := kit.LerpFloat32(0.24, 0.40, p.DarkMix)
	ui.Overlay(c, func() {
		backdrop := p.Motion(
			ui.Box(c.Key("sidebar-drawer-backdrop")).Absolute().Left(0).Top(topInset).Right(0).Bottom(0).
				Background(ui.RGBA(0, 0, 0, scrimAlpha)),
			motion.BackdropFade(),
		)
		backdropPressed := backdrop.Pressed()
		drawer := ui.Column(c.Key("sidebar-drawer")).Absolute().Left(kit.CardInset).Top(topInset).
			Width(drawerW).Height(max(float32(0), winH-topInset-kit.CardInset)).
			Radius(p.RCard).Background(p.SidebarSurface).Border(1, p.LineFloat).Clip().
			Role(ui.RoleNavigation).Label(m.SidebarNavLabel())
		p.Motion(drawer, motion.Drawer(false))
		kit.ApplyDialogShadow(drawer, p)
		hasTopOverlay := a.HasSessionOverlay() || a.Workspace.ProjectMenu != nil || a.SessionList.ProjectSortMenuOpen || a.SessionList.Shortcuts.HasOverlay() || a.HasProjectDialog() || (a.host.HasModalBackdropOpen != nil && a.host.HasModalBackdropOpen())
		if !hasTopOverlay && (backdropPressed || drawer.OverlayShortcut(0, ui.KeyEscape)) {
			a.SidebarOpen = false
		}
		drawer.Children(func() {
			a.buildSidebarInner(c, p, "drawer-", &a.SidebarDrawerScroll, p.SidebarSurface, false, drawerW)
		})
	})
}

// buildSidebar 画外置于右侧白卡左方的无框极简侧栏：与窗口外圈顶栏融为一体（透出柔和浅灰/毛玻璃画布），
// 内部定宽不重排，随开合进度同步淡入淡出并水平微移 12px。
func (a *view) buildSidebar(c *ui.Context, p theme.Palette, sidebarW, openProgress, topSpacerH float32) {
	width := kit.SplitShellWidth(sidebarW, openProgress)
	if width < 0.5 {
		// 收起时不占位，留一个 0 宽节点保持状态树稳定。
		ui.Box(c.Key("sidebar-shell")).Width(0).Shrink(0).FillHeight().Clip()
		return
	}
	outerBg := p.WindowOuterColor(c.Vibrancy())
	stickyBg := p.WindowBg

	ui.Column(c.Key("sidebar-shell")).Width(width).Shrink(0).FillHeight().Clip().Children(func() {
		if topSpacerH > 0 {
			ui.Box(c.Key("sidebar-top-spacer")).FillWidth().Height(topSpacerH).Shrink(0).DragWindow()
		}
		body := ui.Column(c.Key("sidebar-body")).Width(sidebarW).Grow(1).MinHeight(0).Shrink(0)
		if openProgress < 0.999 {
			scrim := outerBg.Alpha(1 - openProgress)
			body.DrawOver(func(painter *ui.Painter, r ui.Rect) {
				painter.Fill(r, scrim, 0)
			})
		}
		body.Children(func() {
			content := ui.Column(c.Key("sidebar-content")).Grow(1).FillWidth().MinHeight(0)
			if openProgress < 0.999 {
				content.Translate(-12*(1-openProgress), 0)
			}
			if !a.SidebarOpen {
				content.IgnoreInput(true)
			}
			content.Children(func() {
				a.buildSidebarInner(c, p, "", &a.SidebarScroll, stickyBg, c.Vibrancy(), sidebarW)
			})
		})
	})
}

// sectionHeader 对齐旧 Plume ProjectList.tsx 的 SectionLabel：
// 28px 高、13px medium、折叠箭头紧跟标题后悬停显示并旋转 90°；折起时右侧显示状态摘要或数量，悬停动作按钮出现时让位。
func (a *view) sectionHeader(
	c *ui.Context,
	key, title string,
	first, held, open bool,
	sessions []session.Summary,
	count int,
	p theme.Palette,
	applyStickyBg func(ui.Element),
	onToggle func(),
	actionLabel string,
	onAction func(),
	extraActions func(),
) {
	wrap := ui.Box(c.Key("box-" + key)).FillWidth()
	if !first {
		wrap.Padding(16, 0, 0, 0)
	}
	if held {
		wrap.Sticky().Top(0).ZIndex(20)
		if applyStickyBg != nil {
			applyStickyBg(wrap)
		}
	}
	hovered := wrap.Hovered()
	foreground := p.InkFaint
	if hovered {
		foreground = p.InkMuted
	}

	reduced := a.ReduceMotion(c)
	collapsible := onToggle != nil
	wrap.Children(func() {
		renderContent := func() {
			ui.Row(c).FillWidth().Gap(4).AlignItems(ui.Center).Children(func() {
				ui.Text(c, title).FontSize(13).FontWeight(500).TextColor(foreground).SingleLine()
				if collapsible {
					// 紧跟标题后的小箭头：平时完全隐藏，悬停时出现，展开旋转 90°。
					anim.RotatingChevronReveal(c, open, hovered, 12, foreground, reduced)
				}
				ui.Spacer(c)
				if !open {
					summaryAlpha := float32(1)
					if (onAction != nil || extraActions != nil) && hovered {
						summaryAlpha = 0
					}
					summaryBox := ui.Row(c.Key(key + "-summary")).MinWidth(20).Justify(ui.End).AlignItems(ui.Center)
					alpha := anim.AnimateToOrJump(summaryBox, "alpha", summaryAlpha, anim.HoverFadeAnimation(), reduced)
					summaryBox.Opacity(alpha).Children(func() {
						sidebarsess.BuildGroupActivity(a.App, a.host.Sessions, c, sessions, count, foreground, p)
					})
				}
			})
		}
		if collapsible {
			header := ui.ButtonBase(c.Key(key)).FillWidth().Height(28).Padding(0, 8).Radius(p.RBtn).
				Cursor(ui.CursorPointer).Label(title)
			header.Children(renderContent)
			header.OnClick(onToggle)
		} else {
			ui.Row(c.Key(key)).FillWidth().Height(28).Padding(0, 8).AlignItems(ui.Center).Children(renderContent)
		}

		if (onAction != nil || extraActions != nil) && (hovered || (extraActions != nil && a.SessionList.ProjectSortMenuOpen)) {
			p.Motion(
				ui.Row(c.Key(key+"-actions")).Absolute().Right(6).Bottom(0).Height(28).AlignItems(ui.Center).Gap(2),
				anim.HoverRevealTransition(),
			).Children(func() {
				if extraActions != nil {
					extraActions()
				}
				if onAction != nil {
					kit.SidebarSmallIconButton(c, key+"-add", actionLabel, actionLabel, icons.Plus, false, p, onAction, nil)
				}
			})
		}
	})
}
