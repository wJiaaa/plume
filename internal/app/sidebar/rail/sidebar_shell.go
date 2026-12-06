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

// buildTopToolbarControlsForPage 画顶行左端的后退/前进、可选侧栏开关与独立页 PageToolbar 扩展槽。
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
	ui.Row(c.Key("nav-buttons")).Height(28).AlignItems(ui.Center).Gap(6).Children(func() {
		a.toolbarIconButton(c, "nav-back", m.ToolbarBack(), icons.ArrowLeft, !canBack, p, func() { stepNav(-1) })
		a.toolbarIconButton(c, "nav-forward", m.ToolbarForward(), icons.ArrowRight, !canForward, p, func() { stepNav(1) })
	})
	if showSidebarToggle {
		a.buildSidebarToggleButton(c, p)
	}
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

func (a *view) toolbarIconButton(c *ui.Context, key, tip string, icon *ui.SVG, disabled bool, p theme.Palette, onClick func()) {
	kit.IconButton(c, p, kit.IconButtonSpec{
		Key:              key,
		Icon:             icon,
		Label:            tip,
		Tooltip:          tip,
		TooltipPlacement: kit.TooltipBottom,
		Size:             28,
		IconSize:         15,
		Radius:           p.RBtn,
		Disabled:         disabled,
		OnClick:          onClick,
	})
}

// buildSidebarTopRow 画 macOS 顶行里侧栏上方的那一段：能拖窗口；右侧有对话标题时在右端画 20px 竖向分隔线，
// 与下方卡片内 1px 分隔线始终落在同一像素列（x = railWidth + innerW），离开顶行左侧按钮区（toolbarEndX + 10）后
// 随滑行进度同步淡入，既不扫过红绿灯和按钮，也不会等侧栏展开完再延迟出现。新对话无标题时不画这条分隔线。
func (a *view) buildSidebarTopRow(c *ui.Context, p theme.Palette, topBarH, sidebarW, openProgress, toolbarEndX float32, showDivider bool) {
	innerW := kit.SplitShellWidth(max(float32(0), sidebarW-1), openProgress)
	if innerW < 0.5 {
		ui.Box(c.Key("sidebar-top-row")).Width(0).Shrink(0).FillHeight()
		return
	}
	topRow := ui.Box(c.Key("sidebar-top-row")).Width(1 + innerW).Shrink(0).FillHeight().DragWindow()
	if !showDivider {
		return
	}
	dividerX := kit.RailWidth + innerW
	clearX := toolbarEndX + 10
	fadeEnd := min(kit.RailWidth+sidebarW-1, clearX+48)
	var alpha float32
	if dividerX > clearX {
		if span := fadeEnd - clearX; span > 0 {
			alpha = min(float32(1), (dividerX-clearX)/span)
		} else {
			alpha = 1
		}
	}
	if alpha > 0.005 {
		dividerColor := p.LineFloat.Alpha(alpha)
		topRow.Draw(func(painter *ui.Painter, r ui.Rect) {
			painter.Fill(ui.Rect{X: r.X + r.W - 1, Y: r.Y + (r.H-20)/2, W: 1, H: 20}, dividerColor, 0)
		})
	}
}

// buildSidebarInner 画侧栏内部的新对话按钮与可滚动会话列表，供常规卡片侧栏和窄窗抽屉共用。
func (a *view) buildSidebarInner(c *ui.Context, p theme.Palette, keyPrefix string, scroll *ui.ScrollState) {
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
	ui.Box(c).Shrink(0).Padding(6, 10, 4, 10).Children(func() {
		a.newChatRow(c, p)
	})
	// 两头都不渐隐：顶上有吸顶的「聊天」标题盖住滚过去的行（对齐旧 Plume Sidebar.tsx）。
	reduced := a.ReduceMotion(c)
	anim.NativeScroll(c, p, keyPrefix+"sidebar-scroll", scroll, anim.NativeScrollOptions{
		Reduced:     reduced,
		TopInset:    4,
		BottomInset: 4,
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
					a.sectionHeader(c, keyPrefix+"sec-pinned", m.SidebarSectionPinned(), true, false, open, pinned, len(pinned), p, func() {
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
					a.sectionHeader(c, keyPrefix+"sec-projects", m.SidebarSectionProjects(), true, false, open, groups.AllProjectSessions, len(a.Projects), p, func() {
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
								projects.BuildSidebarProjectGroup(a.App, a.host.Projects, c, keyPrefix, idx, proj, byProject[proj.ID], groups.ProjectTrees[proj.ID], groups.ProjectRootIDs[proj.ID], now, p)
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
					a.sectionHeader(c, keyPrefix+"sec-recent", m.SidebarSectionChats(), true, true, open, loose, len(loose), p, func() {
						sidebarsess.ToggleSectionCollapsed(a.App, state.SectionKeyRecent)
					}, m.SidebarNewLooseChat(), func() {
						a.host.OpenSession("")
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
	if a.AgentRuntime.SidebarNav.IsExtensions() || a.Overlays.ActivePluginRailPage != "" {
		return
	}
	winW, winH := c.Size()
	if !a.SidebarOpen || winW <= 0 || winW >= kit.CompactWindowWidth {
		return
	}
	m := locales.In(c.Locale())
	drawerW := min(kit.SidebarDefaultWidth, max(float32(220), winW-kit.RailWidth-48))
	scrimAlpha := kit.LerpFloat32(0.24, 0.40, p.DarkMix)
	ui.Overlay(c, func() {
		backdrop := p.Motion(
			ui.Box(c.Key("sidebar-drawer-backdrop")).Absolute().Left(kit.RailWidth).Top(topInset).Right(0).Bottom(0).
				Background(ui.RGBA(0, 0, 0, scrimAlpha)),
			motion.BackdropFade(),
		)
		backdropPressed := backdrop.Pressed()
		drawer := ui.Column(c.Key("sidebar-drawer")).Absolute().Left(kit.RailWidth).Top(topInset).
			Width(drawerW).Height(max(float32(0), winH-topInset-kit.CardInset)).
			Radius(p.RCard).Background(p.SidebarSurface).Border(1, p.LineFloat).Clip().
			Role(ui.RoleNavigation).Label(m.SidebarNavLabel())
		p.Motion(drawer, motion.Drawer(false))
		kit.ApplyDialogShadow(drawer, p)
		hasTopOverlay := a.HasSessionOverlay() || a.Workspace.ProjectMenu != nil || a.SessionList.ProjectSortMenuOpen || a.HasProjectDialog() || a.host.HasModalBackdropOpen()
		if !hasTopOverlay && (backdropPressed || drawer.OverlayShortcut(0, ui.KeyEscape)) {
			a.SidebarOpen = false
		}
		drawer.Children(func() {
			a.buildSidebarInner(c, p, "drawer-", &a.SidebarDrawerScroll)
		})
	})
}

// buildSidebar 画合体圆角卡片左半边的会话侧栏：外壳按动画进度裁宽度并画右侧 1px 分隔线，
// 里面定宽不重排，文字随进度淡入淡出并向左微移 12px（对齐旧 Plume 的 app.tsx、Sidebar.tsx、ProjectList.tsx）。
func (a *view) buildSidebar(c *ui.Context, p theme.Palette, innerSidebarW, openProgress float32) {
	width := kit.SplitShellWidth(innerSidebarW, openProgress)
	if width < 0.5 {
		// 收起时不占位，留一个 0 宽的节点，里面的状态不丢。
		ui.Box(c.Key("sidebar-shell")).Width(0).Shrink(0).FillHeight().Clip()
		return
	}
	bodyW := max(float32(0), innerSidebarW-1)

	ui.Row(c.Key("sidebar-shell")).Width(width).Shrink(0).FillHeight().AlignItems(ui.Stretch).
		Background(p.SidebarSurface).BorderWidth(0, 1, 0, 0).BorderColor(p.LineFloat).Clip().Children(func() {
		body := ui.Column(c.Key("sidebar-body")).Width(bodyW).Shrink(0).FillHeight()
		// 侧栏底色为不透明 sidebarSurface：在定宽 body 上叠同色 DrawOver 遮罩替代整组 Opacity，
		// 既盖住向左微移留出的右缘，又避免每帧分配离屏 Canvas/Metal 纹理。
		if openProgress < 0.999 {
			scrim := p.SidebarSurface.Alpha(1 - openProgress)
			body.DrawOver(func(painter *ui.Painter, r ui.Rect) {
				painter.Fill(r, scrim, 0)
			})
		}
		body.Children(func() {
			// 内容随宽度淡入淡出，并向左挪 12px（对齐 app.tsx 的 -translate-x-3 opacity-0）。
			content := ui.Column(c.Key("sidebar-content")).Grow(1).FillWidth().MinHeight(0)
			if openProgress < 0.999 {
				content.Translate(-12*(1-openProgress), 0)
			}
			if !a.SidebarOpen {
				content.IgnoreInput(true)
			}
			content.Children(func() {
				a.buildSidebarInner(c, p, "", &a.SidebarScroll)
			})
		})
	})
}

// newChatRow 对齐旧 Plume nav-item.tsx：新对话是动作而非选中态，无常亮底色，字色满色（p.ink）14px，按下 p.elevated。
func (a *view) newChatRow(c *ui.Context, p theme.Palette) {
	m := locales.In(c.Locale())
	row := ui.ButtonBase(c.Key("btn-new-chat")).FillWidth().Height(32).Padding(0, 10).Radius(p.RBtn).
		Cursor(ui.CursorPointer).Label(m.MenuNewChat())
	theme.AttachTooltip(c, row, m.SidebarNewChatTooltip(kit.ShortcutLabel("N")), theme.TooltipBottom)
	background := ui.Transparent
	if row.Pressed() {
		background = p.Elevated
	} else if row.Hovered() {
		background = p.CardHover
	}
	p.Hover(row.Background(background).TextColor(p.Ink))
	row.Children(func() {
		ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, icons.SquarePen).Size(16, 16).TextColor(p.Ink).Shrink(0)
			ui.Text(c, m.MenuNewChat()).FontSize(14).FontWeight(400).TextColor(p.Ink).SingleLine()
		})
	})
	row.OnClick(func() { a.host.OpenSession("") })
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
		wrap.Sticky().Top(0).ZIndex(20).Background(p.SidebarSurface)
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
