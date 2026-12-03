// sidebar_shell.go 渲染顶部工具栏、侧栏常驻/抽屉容器、新建对话入口与可折叠分组标题行。
package main

import (
	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/locales"
	"plume/internal/session"
)

// buildTopToolbar 画浮在 macOS 顶行红绿灯右侧的后退、前进和侧栏开关：位置固定，不随侧栏开合移动。
func (a *app) buildTopToolbar(c *ui.Context, p palette, left, topBarH float32) {
	ui.Row(c.Key("top-toolbar")).Absolute().Left(left).Top((topBarH - 28) / 2).Height(28).ZIndex(30).
		AlignItems(ui.Center).Gap(2).Children(func() {
		a.buildTopToolbarControls(c, p)
	})
}

// buildTopToolbarControls 画顶行左端并排的后退、前进和侧栏开关，供 macOS 浮层顶行与 Windows/Linux 顶带共用。
func (a *app) buildTopToolbarControls(c *ui.Context, p palette) {
	m := locales.In(c.Locale())
	canBack := a.canStepHistory(-1)
	canForward := a.canStepHistory(1)
	ui.Row(c.Key("nav-buttons")).Height(28).AlignItems(ui.Center).Gap(6).Children(func() {
		a.toolbarIconButton(c, "nav-back", m.ToolbarBack(), iconArrowLeft, !canBack, p, func() { a.stepHistory(-1) })
		a.toolbarIconButton(c, "nav-forward", m.ToolbarForward(), iconArrowRight, !canForward, p, func() { a.stepHistory(1) })
	})
	a.buildSidebarToggleButton(c, p)
}

// buildSidebarToggleButton 画侧栏开关图标按钮，图标左侧那格随侧栏开合淡入淡出（对齐 window-controls.tsx 的 SidebarIcon）。
func (a *app) buildSidebarToggleButton(c *ui.Context, p palette) {
	m := locales.In(c.Locale())
	tip := m.ToolbarCollapseSidebar(shortcutLabel("B"))
	if !a.sidebarOpen {
		tip = m.ToolbarExpandSidebar(shortcutLabel("B"))
	}
	splitPaneToggleButton(c, "sidebar-toggle", tip, tip, a.sidebarOpen, false, a.reduceMotion(c), p, func() {
		a.sidebarOpen = !a.sidebarOpen
	})
}

func (a *app) toolbarIconButton(c *ui.Context, key, tip string, icon *ui.SVG, disabled bool, p palette, onClick func()) {
	iconButton(c, p, iconButtonSpec{
		key:      key,
		icon:     icon,
		label:    tip,
		tooltip:  tip,
		size:     28,
		iconSize: 15,
		radius:   p.rBtn,
		disabled: disabled,
		onClick:  onClick,
	})
}

// buildSidebarTopRow 画 macOS 顶行里侧栏上方的那一段：能拖窗口；右侧有对话标题时在右端画 20px 竖向分隔线，
// 与下方卡片内 1px 分隔线始终落在同一像素列（x = railWidth + innerW），离开顶行左侧按钮区（toolbarEndX + 10）后
// 随滑行进度同步淡入，既不扫过红绿灯和按钮，也不会等侧栏展开完再延迟出现。新对话无标题时不画这条分隔线。
func (a *app) buildSidebarTopRow(c *ui.Context, p palette, topBarH, sidebarW, openProgress, toolbarEndX float32, showDivider bool) {
	innerW := splitShellWidth(max(float32(0), sidebarW-1), openProgress)
	if innerW < 0.5 {
		ui.Box(c.Key("sidebar-top-row")).Width(0).Shrink(0).FillHeight()
		return
	}
	topRow := ui.Box(c.Key("sidebar-top-row")).Width(1 + innerW).Shrink(0).FillHeight().DragWindow()
	if !showDivider {
		return
	}
	dividerX := railWidth + innerW
	clearX := toolbarEndX + 10
	fadeEnd := min(railWidth+sidebarW-1, clearX+48)
	var alpha float32
	if dividerX > clearX {
		if span := fadeEnd - clearX; span > 0 {
			alpha = min(float32(1), (dividerX-clearX)/span)
		} else {
			alpha = 1
		}
	}
	if alpha > 0.005 {
		dividerColor := p.lineFloat.Alpha(alpha)
		topRow.Draw(func(painter *ui.Painter, r ui.Rect) {
			painter.Fill(ui.Rect{X: r.X + r.W - 1, Y: r.Y + (r.H-20)/2, W: 1, H: 20}, dividerColor, 0)
		})
	}
}

// buildSidebarInner 画侧栏内部的新对话按钮与可滚动会话列表，供常规卡片侧栏和窄窗抽屉共用。
func (a *app) buildSidebarInner(c *ui.Context, p palette, keyPrefix string, scroll *ui.ScrollState) {
	a.beginSidebarHoverCardFrame()
	if a.sessionList.projDrag.active {
		if _, idx := a.findProject(a.sessionList.projDrag.projID); idx < 0 || a.isSectionCollapsed(sectionKeyProjects) {
			a.sessionList.projDrag = sidebarProjectDragState{}
		}
	}
	if a.sessionList.sessDrag.active {
		if _, ok := a.findSession(a.sessionList.sessDrag.sessionID); !ok {
			a.sessionList.sessDrag = sidebarSessionDragState{}
		}
	}
	m := locales.In(c.Locale())
	ui.Box(c).Shrink(0).Padding(6, 10, 4, 10).Children(func() {
		a.newChatRow(c, p)
	})
	// 两头都不渐隐：顶上有吸顶的「聊天」标题盖住滚过去的行（对齐旧 Plume Sidebar.tsx）。
	reduced := a.reduceMotion(c)
	ui.Scroll(c.Key(keyPrefix + "sidebar-scroll")).Grow(1).MinHeight(0).TrackScroll(scroll).
		ScrollbarStyle(plumeSubtleScrollbarStyle(p, 8)).Children(func() {
		ui.Column(c).FillWidth().Padding(8, 10, 8, 10).Children(func() {
			groups := a.sidebarGroups()
			pinned, byProject, loose := groups.pinned, groups.byProject, groups.loose
			now := c.Now()
			c.After(sessionTimeRefreshStep)
			firstSection := true

			if len(pinned) > 0 {
				pinWrap := ui.Column(c.Key(keyPrefix + "sec-wrap-pinned")).FillWidth()
				if !firstSection {
					pinWrap.Padding(16, 0, 0, 0)
				}
				pinWrap.Children(func() {
					open := !a.isSectionCollapsed(sectionKeyPinned)
					a.sectionHeader(c, keyPrefix+"sec-pinned", m.SidebarSectionPinned(), true, false, open, pinned, len(pinned), p, func() {
						a.toggleSectionCollapsed(sectionKeyPinned)
					}, "", nil, nil)
					plumeCollapse(c, keyPrefix+"col-pinned", open, reduced, func() {
						a.buildSessionTreeNodes(c, keyPrefix+"pin-", "", groups.pinnedTree, groups.pinnedRootIDs, false, now, p)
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
					open := !a.isSectionCollapsed(sectionKeyProjects)
					a.sectionHeader(c, keyPrefix+"sec-projects", m.SidebarSectionProjects(), true, false, open, groups.allProjectSessions, len(a.projects), p, func() {
						a.toggleSectionCollapsed(sectionKeyProjects)
					}, m.SidebarNewProject(), a.openProjectCreateDialog, func() {
						sortBtn := a.sidebarSmallIconButton(c, keyPrefix+"sec-projects-sort", m.SidebarProjectListSettings(), m.SidebarProjectListSettings(), iconListFilter, a.sessionList.projectSortMenuOpen, p, func() {
							next := !a.sessionList.projectSortMenuOpen
							a.closeTransientPopovers()
							a.sessionList.projectSortMenuOpen = next
						}, nil)
						sortBtn.Bind(&a.sessionList.projectSortBtnHandle)
					})
					plumeCollapse(c, keyPrefix+"col-projects", open, reduced, func() {
						ui.Column(c).FillWidth().Children(func() {
							for idx, proj := range a.projects {
								a.buildSidebarProjectGroup(c, keyPrefix, idx, proj, byProject[proj.ID], groups.projectTrees[proj.ID], groups.projectRootIDs[proj.ID], now, p)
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
					open := !a.isSectionCollapsed(sectionKeyRecent)
					a.sectionHeader(c, keyPrefix+"sec-recent", m.SidebarSectionChats(), true, true, open, loose, len(loose), p, func() {
						a.toggleSectionCollapsed(sectionKeyRecent)
					}, m.SidebarNewLooseChat(), func() {
						a.openSession("")
					}, nil)
					plumeCollapse(c, keyPrefix+"col-recent", open, reduced, func() {
						a.buildSessionTreeNodes(c, keyPrefix+"sess-", "", groups.looseTree, groups.looseRootIDs, false, now, p)
					})
				})
			}

			if len(pinned) == 0 && len(a.projects) == 0 && len(loose) == 0 {
				ui.Column(c.Key(keyPrefix+"sidebar-empty")).FillWidth().Padding(24, 8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, m.SidebarEmptyLine1()).FontSize(13).LineHeight(1.625).TextColor(p.inkFaint)
					ui.Text(c, m.SidebarEmptyLine2()).FontSize(13).LineHeight(1.625).TextColor(p.inkFaint)
				})
			}
		})
	})
}

// buildSidebarDrawer 在窄窗口（< compactWindowWidth）下把侧栏画成覆盖正文的浮层抽屉，不挤压对话列。
func (a *app) buildSidebarDrawer(c *ui.Context, p palette, topInset float32) {
	winW, winH := c.Size()
	if !a.sidebarOpen || winW <= 0 || winW >= compactWindowWidth {
		return
	}
	m := locales.In(c.Locale())
	drawerW := min(sidebarDefaultWidth, max(float32(220), winW-railWidth-48))
	scrimAlpha := lerpFloat32(0.24, 0.40, p.darkMix)
	ui.Overlay(c, func() {
		backdrop := p.motion(
			ui.Box(c.Key("sidebar-drawer-backdrop")).Absolute().Left(railWidth).Top(topInset).Right(0).Bottom(0).
				Background(ui.RGBA(0, 0, 0, scrimAlpha)),
			motion.BackdropFade(),
		)
		backdropPressed := backdrop.Pressed()
		drawer := ui.Column(c.Key("sidebar-drawer")).Absolute().Left(railWidth).Top(topInset).
			Width(drawerW).Height(max(float32(0), winH-topInset-cardInset)).
			Radius(p.rCard).Background(p.sidebarSurface).Border(1, p.lineFloat).Clip().
			Role(ui.RoleNavigation).Label(m.SidebarNavLabel())
		p.motion(drawer, motion.Drawer(false))
		a.applyDialogShadow(drawer, p)
		hasTopOverlay := a.hasSessionOverlay() || a.projectMenu != nil || a.sessionList.projectSortMenuOpen || a.hasProjectDialog() || a.hasModalBackdropOpen()
		if !hasTopOverlay && (backdropPressed || drawer.OverlayShortcut(0, ui.KeyEscape)) {
			a.sidebarOpen = false
		}
		drawer.Children(func() {
			a.buildSidebarInner(c, p, "drawer-", &a.sidebarDrawerScroll)
		})
	})
}

// buildSidebar 画合体圆角卡片左半边的会话侧栏：外壳按动画进度裁宽度并画右侧 1px 分隔线，
// 里面定宽不重排，文字随进度淡入淡出并向左微移 12px（对齐旧 Plume 的 app.tsx、Sidebar.tsx、ProjectList.tsx）。
func (a *app) buildSidebar(c *ui.Context, p palette, innerSidebarW, openProgress float32) {
	width := splitShellWidth(innerSidebarW, openProgress)
	if width < 0.5 {
		// 收起时不占位，留一个 0 宽的节点，里面的状态不丢。
		ui.Box(c.Key("sidebar-shell")).Width(0).Shrink(0).FillHeight().Clip()
		return
	}
	bodyW := max(float32(0), innerSidebarW-1)

	ui.Row(c.Key("sidebar-shell")).Width(width).Shrink(0).FillHeight().AlignItems(ui.Stretch).
		Background(p.sidebarSurface).BorderWidth(0, 1, 0, 0).BorderColor(p.lineFloat).Clip().Children(func() {
		body := ui.Column(c.Key("sidebar-body")).Width(bodyW).Shrink(0).FillHeight()
		// 侧栏底色为不透明 sidebarSurface：在定宽 body 上叠同色 DrawOver 遮罩替代整组 Opacity，
		// 既盖住向左微移留出的右缘，又避免每帧分配离屏 Canvas/Metal 纹理。
		if openProgress < 0.999 {
			scrim := p.sidebarSurface.Alpha(1 - openProgress)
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
			if !a.sidebarOpen {
				content.IgnoreInput(true)
			}
			content.Children(func() {
				a.buildSidebarInner(c, p, "", &a.sidebarScroll)
			})
		})
	})
}

// newChatRow 对齐旧 Plume nav-item.tsx：新对话是动作而非选中态，无常亮底色，字色满色（p.ink）14px，按下 p.elevated。
func (a *app) newChatRow(c *ui.Context, p palette) {
	m := locales.In(c.Locale())
	row := ui.ButtonBase(c.Key("btn-new-chat")).FillWidth().Height(32).Padding(0, 10).Radius(p.rBtn).
		Cursor(ui.CursorPointer).Label(m.MenuNewChat()).Tooltip(m.SidebarNewChatTooltip(shortcutLabel("N")))
	background := ui.Transparent
	if row.Pressed() {
		background = p.elevated
	} else if row.Hovered() {
		background = p.cardHover
	}
	p.hover(row.Background(background).TextColor(p.ink))
	row.Children(func() {
		ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, iconSquarePen).Size(16, 16).TextColor(p.ink).Shrink(0)
			ui.Text(c, m.MenuNewChat()).FontSize(14).FontWeight(400).TextColor(p.ink).SingleLine()
		})
	})
	row.OnClick(func() { a.openSession("") })
}

// sectionHeader 对齐旧 Plume ProjectList.tsx 的 SectionLabel：
// 28px 高、13px medium、折叠箭头紧跟标题后悬停显示并旋转 90°；折起时右侧显示状态摘要或数量，悬停动作按钮出现时让位。
func (a *app) sectionHeader(
	c *ui.Context,
	key, title string,
	first, held, open bool,
	sessions []session.Summary,
	count int,
	p palette,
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
		wrap.Sticky().Top(0).ZIndex(20).Background(p.sidebarSurface)
	}
	hovered := wrap.Hovered()
	foreground := p.inkFaint
	if hovered {
		foreground = p.inkMuted
	}

	reduced := a.reduceMotion(c)
	collapsible := onToggle != nil
	wrap.Children(func() {
		renderContent := func() {
			ui.Row(c).FillWidth().Gap(4).AlignItems(ui.Center).Children(func() {
				ui.Text(c, title).FontSize(13).FontWeight(500).TextColor(foreground).SingleLine()
				if collapsible {
					// 紧跟标题后的小箭头：平时完全隐藏，悬停时出现，展开旋转 90°。
					rotatingChevronReveal(c, open, hovered, 12, foreground, reduced)
				}
				ui.Spacer(c)
				if !open {
					summaryAlpha := float32(1)
					if (onAction != nil || extraActions != nil) && hovered {
						summaryAlpha = 0
					}
					summaryBox := ui.Row(c.Key(key + "-summary")).MinWidth(20).Justify(ui.End).AlignItems(ui.Center)
					alpha := animateToOrJump(summaryBox, "alpha", summaryAlpha, hoverFadeAnimation(), reduced)
					summaryBox.Opacity(alpha).Children(func() {
						a.buildGroupActivity(c, sessions, count, foreground, p)
					})
				}
			})
		}
		if collapsible {
			header := ui.ButtonBase(c.Key(key)).FillWidth().Height(28).Padding(0, 8).Radius(p.rBtn).
				Cursor(ui.CursorPointer).Label(title)
			header.Children(renderContent)
			header.OnClick(onToggle)
		} else {
			ui.Row(c.Key(key)).FillWidth().Height(28).Padding(0, 8).AlignItems(ui.Center).Children(renderContent)
		}

		if (onAction != nil || extraActions != nil) && (hovered || (extraActions != nil && a.sessionList.projectSortMenuOpen)) {
			p.motion(
				ui.Row(c.Key(key+"-actions")).Absolute().Right(6).Bottom(0).Height(28).AlignItems(ui.Center).Gap(2),
				hoverRevealTransition(),
			).Children(func() {
				if extraActions != nil {
					extraActions()
				}
				if onAction != nil {
					a.sidebarSmallIconButton(c, key+"-add", actionLabel, actionLabel, iconPlus, false, p, onAction, nil)
				}
			})
		}
	})
}
