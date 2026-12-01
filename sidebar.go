package main

import (
	"fmt"
	"math"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/project"
	"plume/internal/session"
)

// 活动栏、顶行控件与会话侧栏，对齐旧 Plume 的 Rail.tsx、window-controls.tsx、Sidebar.tsx。
// 最左侧是 48px 固定活动栏（顶部对话、底部设置），下方一整块圆角卡片同时包裹侧栏身子与对话区，
// 两者由 1px 分隔线隔开；后退、前进、侧栏开关固定排在顶行左端。
// 还没有项目，侧栏只有「新对话」和「聊天」一组。

// topToolbarWidth 是后退(28) + 6 + 前进(28) + 2 + 侧栏开关(28) 的固定总宽（对齐旧 Plume window-controls.tsx）。
const topToolbarWidth float32 = 28*3 + 6 + 2

// sidebarWidthFor 给出当前窗口宽度下侧栏实际显示的宽度与拖拽上限；窗口变窄时只临时收窄，不改写偏好。
func (a *app) sidebarWidthFor(windowWidth float32) (width, maxWidth float32) {
	maxWidth = sidebarMaxWidth
	if windowWidth > 0 {
		maxWidth = max(sidebarMinWidth, min(sidebarMaxWidth, windowWidth-railWidth-contentMinWidth))
	}
	preferred := normalizeSidebarWidth(a.prefs.SidebarWidth)
	return min(max(preferred, sidebarMinWidth), maxWidth), maxWidth
}

func (a *app) finishSidebarDrag() {
	a.sidebarResizer.finish(a.savePreferences)
}

// buildSidebarResizer 在侧栏与对话区交界处放一条无可见外观的拖拽热区：悬停切左右调宽光标，拖动即时改宽，双击回默认。
func (a *app) buildSidebarResizer(c *ui.Context, winW, sidebarW, maxSidebarW, openProgress, topInset float32) (width float32, active bool) {
	return buildEdgeResizer(c, &a.sidebarResizer, edgeResizerSpec{
		key:          "sidebar-resizer",
		label:        "调整侧边栏宽度",
		enabled:      a.sidebarOpen && openProgress >= 0.99,
		topInset:     topInset,
		curWidth:     sidebarW,
		minWidth:     sidebarMinWidth,
		maxWidth:     maxSidebarW,
		defaultWidth: sidebarDefaultWidth,
		prefWidth:    &a.prefs.SidebarWidth,
		leftX:        func(w float32) float32 { return railWidth + w - 3 },
		recompute: func() float32 {
			w, _ := a.sidebarWidthFor(winW)
			return w
		},
		onReset:  a.savePreferences,
		onCommit: a.savePreferences,
	})
}

// buildRail 画窗口最左端的 48px 活动栏（对齐旧 Plume 的 Rail.tsx）：不随侧栏开合移动，顶部放对话，底部放设置。
func (a *app) buildRail(c *ui.Context, p palette, topSpacerH float32) {
	ui.Column(c.Key("app-rail")).Width(railWidth).Shrink(0).FillHeight().AlignItems(ui.Center).Children(func() {
		if topSpacerH > 0 {
			ui.Box(c.Key("rail-top")).FillWidth().Height(topSpacerH).Shrink(0).DragWindow()
		}
		ui.Column(c.Key("rail-primary")).Grow(1).MinHeight(0).FillWidth().AlignItems(ui.Center).Padding(4, 0).Gap(6).Children(func() {
			a.railIconButton(c, "rail-chat", "对话", "对话", iconMessagesSquare, true, p, func() {
				a.settingsOpen = false
			})
		})
		ui.Column(c.Key("rail-bottom")).Shrink(0).FillWidth().AlignItems(ui.Center).Padding(6, 0, 8, 0).Gap(6).Children(func() {
			a.railIconButton(c, "rail-search", "搜索", "命令面板 ("+shortcutLabel("K")+")", iconSearch, a.cmdKOpen, p, func() {
				a.toggleCmdK(c)
			})
			a.buildRailNotifyButton(c, p)
			if a.hasUpdateIndicator() {
				a.buildRailUpdateButton(c, p)
			}
			a.buildRailThemeButton(c, p)
			a.railIconButton(c, "btn-settings", "设置", "设置 ("+shortcutLabel(",")+")", iconSettings, a.settingsOpen, p, func() {
				a.closeTransientPopovers()
				a.settingsOpen = !a.settingsOpen
			})
		})
	})
}

func (a *app) buildRailUpdateButton(c *ui.Context, p palette) {
	col := p.accent
	tip := fmt.Sprintf("发现新版本 v%s", a.upd.version)
	switch a.upd.status {
	case updateDownloading:
		pct := int(math.Round(float64(a.updateProgressRatio() * 100)))
		tip = fmt.Sprintf("正在下载 v%s（%d%%）", a.upd.version, pct)
	case updateReady:
		col = p.ok
		tip = fmt.Sprintf("v%s 已就绪，点击前往重启更新", a.upd.version)
	}
	btn := applyHoverColors(ui.ButtonBase(c.Key("rail-update")).Size(28, 28).Radius(14).Center().
		Cursor(ui.CursorPointer).Background(col.Alpha(0.16)).Border(1, col.Alpha(0.45)).
		Label("应用更新").Tooltip(tip), p)
	if btn.Hovered() {
		btn.Background(col.Alpha(0.26))
	}
	btn.Children(func() {
		ui.Icon(c, iconDownload).Size(14, 14).TextColor(col)
	})
	btn.OnClick(func() {
		a.closeTransientPopovers()
		a.cmdKOpen = false
		a.settingsSection = secAbout
		a.settingsOpen = true
	})
}

// buildRailThemeButton 画活动栏底部的快捷明暗主题切换按钮：
// 太阳与月亮图标随 p.darkMix 同步交叉旋转淡入淡出，点击即刻触发全屏丝滑 Oklab 主题过渡。
func (a *app) buildRailThemeButton(c *ui.Context, p palette) {
	isDark := a.resolvedDarkTarget(c)
	tip := "切换到深色主题"
	if isDark {
		tip = "切换到浅色主题"
	}
	if a.prefs.Theme == string(mygo.ThemeSystem) || a.prefs.Theme == "" {
		tip += "（当前跟随系统）"
	}
	btn := ui.ButtonBase(c.Key("rail-theme")).Size(32, 32).Radius(p.rBtn).Center().
		Cursor(ui.CursorPointer).Label("切换明暗主题").Tooltip(tip)
	bg := ui.Transparent
	fg := p.inkMuted
	if btn.Hovered() {
		bg = p.cardHover
		fg = p.ink
	}
	applyHoverColors(btn.Background(bg), p).TextColor(fg)
	reduced := a.reduceMotion(c)
	btn.Children(func() {
		if reduced {
			ic := iconSun
			if isDark {
				ic = iconMoon
			}
			ui.Icon(c.Key("rail-theme-icon"), ic).Size(17, 17).TextColor(fg)
			return
		}
		glyphAnim := ui.Animation{Duration: themeTransitionDuration, Ease: motion.EaseOutStrong, NonMotion: true}
		sunPose := ui.Pose{}
		moonPose := ui.Pose{Rotate: -90, Scale: 0.82, Fade: 1}
		if isDark {
			sunPose = ui.Pose{Rotate: 90, Scale: 0.82, Fade: 1}
			moonPose = ui.Pose{}
		}
		ui.Box(c.Key("rail-theme-glyph")).Size(17, 17).Center().Children(func() {
			ui.Icon(c.Key("rail-theme-sun"), iconSun).Absolute().Left(0).Top(0).Size(17, 17).
				TextColor(fg).AnimatePose(sunPose, glyphAnim)
			ui.Icon(c.Key("rail-theme-moon"), iconMoon).Absolute().Left(0).Top(0).Size(17, 17).
				TextColor(fg).AnimatePose(moonPose, glyphAnim)
		})
	})
	btn.OnClick(func() {
		if isDark {
			a.setThemeSource(mygo.ThemeLight)
			return
		}
		a.setThemeSource(mygo.ThemeDark)
	})
}

func (a *app) buildRailNotifyButton(c *ui.Context, p palette) {
	unread := a.unreadNotificationCount()
	tip := "通知"
	if unread > 0 {
		tip = fmt.Sprintf("通知（%d 条未查看）", unread)
	}
	button := ui.ButtonBase(c.Key("rail-notify")).Size(32, 32).Radius(p.rBtn).Center().
		Cursor(ui.CursorPointer).Label("通知").Tooltip(tip).Bind(&a.notifyBtnHandle)
	bg := ui.Transparent
	fg := p.inkMuted
	if a.notifyMenuOpen || button.Hovered() {
		bg = p.cardHover
		fg = p.ink
	}
	applyHoverColors(button.Background(bg), p).TextColor(fg)
	button.Children(func() {
		ui.Icon(c, iconBell).Size(17, 17).TextColor(fg)
		if unread > 0 {
			statusDot(c, 7, p.accent, false).Absolute().Right(5).Top(5)
		}
	})
	button.OnClick(func() {
		open := !a.notifyMenuOpen
		a.closeTransientPopovers()
		a.notifyMenuOpen = open
	})
}

func (a *app) railIconButton(c *ui.Context, key, label, tip string, icon *ui.SVG, active bool, p palette, onClick func()) {
	iconButton(c, p, iconButtonSpec{
		key:      key,
		icon:     icon,
		label:    label,
		tooltip:  tip,
		size:     32,
		iconSize: 17,
		radius:   p.rBtn,
		tone:     iconToneMuted,
		active:   active,
		onClick:  onClick,
	})
}

// buildTopToolbar 画浮在 macOS 顶行红绿灯右侧的后退、前进和侧栏开关：位置固定，不随侧栏开合移动。
func (a *app) buildTopToolbar(c *ui.Context, p palette, left, topBarH float32) {
	ui.Row(c.Key("top-toolbar")).Absolute().Left(left).Top((topBarH - 28) / 2).Height(28).ZIndex(30).
		AlignItems(ui.Center).Gap(2).Children(func() {
		a.buildTopToolbarControls(c, p)
	})
}

// buildTopToolbarControls 画顶行左端并排的后退、前进和侧栏开关，供 macOS 浮层顶行与 Windows/Linux 顶带共用。
func (a *app) buildTopToolbarControls(c *ui.Context, p palette) {
	canBack := a.canStepHistory(-1)
	canForward := a.canStepHistory(1)
	ui.Row(c.Key("nav-buttons")).Height(28).AlignItems(ui.Center).Gap(6).Children(func() {
		a.toolbarIconButton(c, "nav-back", "后退", iconArrowLeft, !canBack, p, func() { a.stepHistory(-1) })
		a.toolbarIconButton(c, "nav-forward", "前进", iconArrowRight, !canForward, p, func() { a.stepHistory(1) })
	})
	a.buildSidebarToggleButton(c, p)
}

// buildSidebarToggleButton 画侧栏开关图标按钮，图标左侧那格随侧栏开合淡入淡出（对齐 window-controls.tsx 的 SidebarIcon）。
func (a *app) buildSidebarToggleButton(c *ui.Context, p palette) {
	tip := "收起侧边栏 (" + shortcutLabel("B") + ")"
	if !a.sidebarOpen {
		tip = "展开侧边栏 (" + shortcutLabel("B") + ")"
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
	innerW := max(float32(0), (sidebarW-1)*openProgress)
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
	ui.Box(c).Shrink(0).Padding(6, 10, 4, 10).Children(func() {
		a.newChatRow(c, p)
	})
	// 两头都不渐隐：顶上有吸顶的「聊天」标题盖住滚过去的行（对齐旧 Plume Sidebar.tsx）。
	reduced := a.reduceMotion(c)
	ui.Scroll(c.Key(keyPrefix + "sidebar-scroll")).Grow(1).MinHeight(0).TrackScroll(scroll).
		ScrollbarStyle(plumeSubtleScrollbarStyle(p, 8)).Children(func() {
		ui.Column(c).FillWidth().Padding(8, 10, 8, 10).Children(func() {
			pinned, byProject, loose := a.groupedSidebarSessions()
			now := c.Now()
			c.After(sessionTimeRefreshStep)
			firstSection := true

			if len(pinned) > 0 {
				open := !a.isSectionCollapsed(sectionKeyPinned)
				a.sectionHeader(c, keyPrefix+"sec-pinned", "置顶", firstSection, false, open, pinned, p, func() {
					a.toggleSectionCollapsed(sectionKeyPinned)
				}, "", nil, nil)
				plumeCollapsibleBlock(c, keyPrefix+"col-pinned", open, reduced, func() {
					a.buildSessionTreeRows(c, keyPrefix+"pin-", "", pinned, false, now, p)
				})
				firstSection = false
			}

			// 「项目」分区在没有项目时也保留，创建第一个项目不必离开侧栏（对齐旧 Plume ProjectList.tsx）。
			{
				var allProjectSessions []session.Summary
				for _, proj := range a.projects {
					allProjectSessions = append(allProjectSessions, byProject[proj.ID]...)
				}
				projWrap := ui.Column(c.Key(keyPrefix + "sec-wrap-projects")).FillWidth()
				if !firstSection {
					projWrap.Padding(16, 0, 0, 0)
				}
				projWrap.Children(func() {
					open := !a.isSectionCollapsed(sectionKeyProjects)
					a.sectionHeader(c, keyPrefix+"sec-projects", "项目", true, false, open, allProjectSessions, p, func() {
						a.toggleSectionCollapsed(sectionKeyProjects)
					}, "新建项目", a.openProjectCreateDialog, func() {
						sortBtn := a.sidebarSmallIconButton(c, keyPrefix+"sec-projects-sort", "列表设置", "列表设置", iconListFilter, a.sessionList.projectSortMenuOpen, p, func() {
							next := !a.sessionList.projectSortMenuOpen
							a.closeTransientPopovers()
							a.sessionList.projectSortMenuOpen = next
						}, nil)
						sortBtn.Bind(&a.sessionList.projectSortBtnHandle)
					})
					plumeCollapsibleBlock(c, keyPrefix+"col-projects", open, reduced, func() {
						ui.Column(c).FillWidth().Gap(4).Children(func() {
							for idx, proj := range a.projects {
								a.buildSidebarProjectGroup(c, keyPrefix, idx, proj, byProject[proj.ID], now, p)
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
					a.sectionHeader(c, keyPrefix+"sec-recent", "聊天", true, true, open, loose, p, func() {
						a.toggleSectionCollapsed(sectionKeyRecent)
					}, "新建聊天", func() {
						a.openSession("")
					}, nil)
					plumeCollapsibleBlock(c, keyPrefix+"col-recent", open, reduced, func() {
						a.buildSessionTreeRows(c, keyPrefix+"sess-", "", loose, false, now, p)
					})
				})
			}

			if len(pinned) == 0 && len(a.projects) == 0 && len(loose) == 0 {
				ui.Column(c.Key(keyPrefix+"sidebar-empty")).FillWidth().Padding(24, 8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, "还没有会话。").FontSize(13).LineHeight(1.625).TextColor(p.inkFaint)
					ui.Text(c, "点击「新对话」开始。").FontSize(13).LineHeight(1.625).TextColor(p.inkFaint)
				})
			}
		})
	})
	a.sessionList.suppressNextClick = false
}

// buildSidebarDrawer 在窄窗口（< compactWindowWidth）下把侧栏画成覆盖正文的浮层抽屉，不挤压对话列。
func (a *app) buildSidebarDrawer(c *ui.Context, p palette, topInset float32) {
	winW, winH := c.Size()
	if !a.sidebarOpen || winW <= 0 || winW >= compactWindowWidth {
		return
	}
	drawerW := min(sidebarDefaultWidth, max(float32(220), winW-railWidth-48))
	scrimAlpha := lerpFloat32(0.24, 0.40, p.darkMix)
	ui.Overlay(c, func() {
		ui.Box(c.Key("sidebar-drawer-backdrop")).Absolute().Left(railWidth).Top(topInset).Right(0).Bottom(0).
			Background(ui.RGBA(0, 0, 0, scrimAlpha)).Transition(motion.BackdropFade())
		drawer := ui.Column(c.Key("sidebar-drawer")).Absolute().Left(railWidth).Top(topInset).
			Width(drawerW).Height(max(float32(0), winH-topInset-cardInset)).
			Radius(p.rCard).Background(p.sidebarSurface).Border(1, p.lineFloat).Clip().
			Transition(withoutColorLag(motion.Drawer(false))).
			Role(ui.RoleNavigation).Label("会话侧栏")
		a.applyDialogShadow(drawer, p)
		if !a.hasSessionOverlay() && (drawer.PressedOutside() || drawer.OverlayShortcut(0, ui.KeyEscape)) {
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
	width := max(float32(0), innerSidebarW*openProgress)
	if width < 0.5 {
		// 收起时不占位，留一个 0 宽的节点，里面的状态不丢。
		ui.Box(c.Key("sidebar-shell")).Width(0).Shrink(0).FillHeight().Clip()
		return
	}
	bodyW := max(float32(0), innerSidebarW-1)

	ui.Row(c.Key("sidebar-shell")).Width(width).Shrink(0).FillHeight().AlignItems(ui.Stretch).
		Background(p.sidebarSurface).BorderWidth(0, 1, 0, 0).BorderColor(p.lineFloat).Clip().Children(func() {
		ui.Column(c.Key("sidebar-body")).Width(bodyW).Shrink(0).FillHeight().Children(func() {
			// 内容随宽度淡入淡出，并向左挪 12px（对齐 app.tsx 的 -translate-x-3 opacity-0）。
			content := ui.Column(c.Key("sidebar-content")).Grow(1).FillWidth().MinHeight(0).
				Opacity(openProgress).Translate(-12*(1-openProgress), 0)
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
	row := ui.ButtonBase(c.Key("btn-new-chat")).FillWidth().Height(32).Padding(0, 10).Radius(p.rBtn).
		Cursor(ui.CursorPointer).Label("新对话").Tooltip("新对话 (" + shortcutLabel("N") + ")")
	background := ui.Transparent
	if row.Pressed() {
		background = p.elevated
	} else if row.Hovered() {
		background = p.cardHover
	}
	row.Background(background).Transition(motion.HoverColors()).TextColor(p.ink)
	row.Children(func() {
		ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, iconSquarePen).Size(16, 16).TextColor(p.ink).Shrink(0)
			ui.Text(c, "新对话").FontSize(14).FontWeight(400).TextColor(p.ink).SingleLine()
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
	wrap.Children(func() {
		header := ui.ButtonBase(c.Key(key)).FillWidth().Height(28).Padding(0, 8).Radius(p.rBtn).
			Cursor(ui.CursorPointer).Label(title)
		header.Children(func() {
			ui.Row(c).FillWidth().Gap(4).AlignItems(ui.Center).Children(func() {
				ui.Text(c, title).FontSize(13).FontWeight(500).TextColor(foreground).SingleLine()
				// 紧跟标题后的小箭头：平时完全隐藏，悬停时出现，展开旋转 90°。
				rotatingChevronReveal(c, open, hovered, 12, foreground, reduced)
				ui.Spacer(c)
				if !open {
					summaryAlpha := float32(1)
					if (onAction != nil || extraActions != nil) && hovered {
						summaryAlpha = 0
					}
					summaryBox := ui.Row(c.Key(key + "-summary")).MinWidth(20).Justify(ui.End).AlignItems(ui.Center)
					alpha := summaryBox.AnimateTo("alpha", summaryAlpha, hoverFadeAnimation(reduced))
					summaryBox.Opacity(alpha).Children(func() {
						a.buildGroupActivity(c, sessions, foreground, p)
					})
				}
			})
		})
		header.OnClick(onToggle)

		if (onAction != nil || extraActions != nil) && (hovered || (extraActions != nil && a.sessionList.projectSortMenuOpen)) {
			ui.Row(c.Key(key + "-actions")).Absolute().Right(6).Bottom(0).Height(28).AlignItems(ui.Center).Gap(2).
				Transition(hoverRevealTransition()).Children(func() {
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

func (a *app) buildGroupActivity(c *ui.Context, sessions []session.Summary, countColor ui.Color, p palette) {
	mark, runCount := a.groupActivityOf(sessions)
	switch mark {
	case groupMarkRunning:
		tip := fmt.Sprintf("%d 个会话正在执行", runCount)
		ui.Box(c).Size(14, 14).Center().Label(tip).Tooltip(tip).Children(func() {
			drawActionSpinner(c, 14, p.accent, a.reduceMotion(c))
		})
	case groupMarkFailed:
		a.groupActivityDot(c, "执行失败 · 未查看", p.danger)
	case groupMarkDone:
		a.groupActivityDot(c, "已完成 · 未查看", p.ok)
	default:
		if len(sessions) > 0 {
			ui.Text(c, fmt.Sprintf("%d", len(sessions))).FontSize(12).TextColor(countColor).SingleLine()
		}
	}
}

func (a *app) groupActivityDot(c *ui.Context, tip string, col ui.Color) {
	ui.Box(c).Size(14, 14).Center().Label(tip).Tooltip(tip).Children(func() {
		statusDot(c, 7, col, false)
	})
}

// buildSessionTreeRows 按父子嵌套树渲染一组会话，项目分组内支持顶层会话拖拽排序。
func (a *app) buildSessionTreeRows(
	c *ui.Context,
	keyPrefix string,
	projectID string,
	list []session.Summary,
	draggable bool,
	now time.Time,
	p palette,
) {
	nodes := buildSessionTree(list)
	rootIDs := make([]string, len(nodes))
	for i, n := range nodes {
		rootIDs[i] = n.summary.ID
	}
	canDrag := draggable && projectID != "" && len(nodes) > 1
	ui.Column(c).FillWidth().Gap(2).Children(func() {
		for idx, node := range nodes {
			n := node
			i := idx
			dragTargetBefore := canDrag && a.sessionList.sessDrag.started &&
				a.sessionList.sessDrag.projectID == projectID &&
				a.sessionList.sessDrag.to == i && a.sessionList.sessDrag.from > i
			dragTargetAfter := canDrag && a.sessionList.sessDrag.started &&
				a.sessionList.sessDrag.projectID == projectID &&
				a.sessionList.sessDrag.to == i && a.sessionList.sessDrag.from < i

			if dragTargetBefore {
				ui.Box(c.Key(keyPrefix + "drop-before-" + n.summary.ID)).FillWidth().Height(2).Radius(1).Background(p.accent)
			}

			nodeWrap := ui.Column(c.Key(keyPrefix + "node-" + n.summary.ID)).FillWidth().Gap(2)
			if canDrag {
				if r := nodeWrap.Bounds(); r.H > 0 {
					a.sessionList.sessRects[projectID+":"+n.summary.ID] = r
				}
			}
			nodeWrap.Children(func() {
				a.sessionRow(c, keyPrefix, n.summary, now, p, sessionRowOpts{
					childCount: len(n.children),
					projectID:  projectID,
					dragIndex:  i,
					canDrag:    canDrag,
					rootIDs:    rootIDs,
				})
				if len(n.children) > 0 && !a.isParentSessionCollapsed(n.summary.ID) {
					ui.Column(c.Key(keyPrefix+"children-"+n.summary.ID)).FillWidth().
						Padding(0, 0, 2, 14).Gap(2).
						BorderWidth(0, 0, 0, 1).BorderColor(p.lineSoft).Children(func() {
						for _, child := range n.children {
							a.sessionRow(c, keyPrefix+"child-", child, now, p, sessionRowOpts{
								nested: true,
							})
						}
					})
				}
			})

			if dragTargetAfter {
				ui.Box(c.Key(keyPrefix + "drop-after-" + n.summary.ID)).FillWidth().Height(2).Radius(1).Background(p.accent)
			}
		}
	})
}

type sessionRowOpts struct {
	nested     bool
	childCount int
	projectID  string
	dragIndex  int
	canDrag    bool
	rootIDs    []string
}

func computeDropTargetIndex(ids []string, rects map[string]ui.Rect, keyPrefix string, from int, pointerY float32) int {
	target := from
	for idx, id := range ids {
		r, ok := rects[keyPrefix+id]
		if !ok || r.H <= 0 {
			continue
		}
		mid := r.Y + r.H/2
		if pointerY < mid {
			if idx < from {
				return idx
			}
			if idx > from {
				return idx - 1
			}
			return from
		}
		target = idx
	}
	return target
}

// sessionRow 对齐旧 Plume SessionRow.tsx + HoverRow.tsx：
// 外层行承载悬停与底色（含按下 p.elevated）；标题 14px 常规字重满色（选中不加粗），悬停时右侧浮出置顶、归档、更多三颗图标按钮，
// 行尾时间淡出、标题右缘自动清空让位并在读不全时延迟 300ms 滚两遍；支持右键打开会话菜单与项目内拖拽排序。
func (a *app) sessionRow(c *ui.Context, keyPrefix string, summary session.Summary, now time.Time, p palette, opts sessionRowOpts) {
	selected := a.isSessionHighlightedInSidebar(summary.ID)
	title := summary.Title
	if title == "" {
		title = "新会话"
	}
	rowKey := keyPrefix + summary.ID
	shell := ui.Box(c.Key(rowKey)).FillWidth().Height(32).Radius(p.rBtn)
	hovered := shell.Hovered()
	menuOpen := a.sessionList.menu != nil && a.sessionList.menu.sessionID == summary.ID && !a.sessionList.menu.belowAnchor
	reveal := hovered || menuOpen
	shellBounds := shell.Bounds()
	prevTitleRight := ui.Local(shell, "title-r", func() float32 { return 0 })

	// 3 颗 22px 按钮 + 2 处 2px 间距 + 6px 右内距 + 8px 左侧呼吸缝 = 84px。
	const controlsReserve float32 = 22*3 + 2*2 + 6 + 8
	hoverClear := float32(0)
	if shellBounds.W > 0 && *prevTitleRight > 0 {
		controlsLeft := shellBounds.X + shellBounds.W - controlsReserve
		hoverClear = max(float32(0), *prevTitleRight-controlsLeft)
	}

	openContextMenu := func(src ui.Element) {
		px, py, _ := src.PointerPosition()
		b := src.Bounds()
		a.openSessionMenuAtPoint(summary.ID, ui.Point{X: b.X + px, Y: b.Y + py})
	}

	draggingThis := opts.canDrag && a.sessionList.sessDrag.started && a.sessionList.sessDrag.sessionID == summary.ID
	if draggingThis {
		shell.Opacity(0.55)
	}

	pressed := false
	shell.Children(func() {
		mainBtn := ui.ButtonBase(c.Key(rowKey+"-btn")).FillWidth().Height(32).Padding(0, 6, 0, 10).Radius(p.rBtn).
			Cursor(ui.CursorPointer).Label(title)
		pressed = mainBtn.Pressed()
		if mainBtn.RightClicked() {
			openContextMenu(mainBtn)
		}
		if opts.canDrag {
			if _, dy, ok := mainBtn.Dragged(); ok {
				sd := &a.sessionList.sessDrag
				if !sd.active {
					b := shell.Bounds()
					sd.active = true
					sd.started = false
					sd.projectID = opts.projectID
					sd.sessionID = summary.ID
					sd.from = opts.dragIndex
					sd.to = opts.dragIndex
					sd.startY = b.Y + b.H/2
					sd.deltaY = 0
					sd.rootIDs = opts.rootIDs
				}
				if sd.sessionID == summary.ID {
					sd.deltaY += dy
					if !sd.started && float32(math.Abs(float64(sd.deltaY))) >= sidebarDragThreshold {
						sd.started = true
					}
					if sd.started {
						sd.to = computeDropTargetIndex(opts.rootIDs, a.sessionList.sessRects, opts.projectID+":", sd.from, sd.startY+sd.deltaY)
					}
				}
			}
			if _, _, ended := mainBtn.DragEnded(); ended && a.sessionList.sessDrag.active && a.sessionList.sessDrag.sessionID == summary.ID {
				sd := a.sessionList.sessDrag
				a.sessionList.sessDrag = sidebarSessionDragState{}
				if sd.started {
					a.sessionList.suppressNextClick = true
					if sd.from != sd.to {
						a.reorderProjectSession(sd.projectID, sd.rootIDs, sd.from, sd.to)
					}
				}
			}
		}
		reduced := a.reduceMotion(c)
		mainBtn.Children(func() {
			ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
				a.sessionStatusMark(c, summary, p)
				fontSize := float32(14)
				if opts.nested {
					fontSize = 13.5
				}
				tb := plumeScrollTextWithClear(c, rowKey+"-title", title, fontSize, 400, p.ink, hovered && !menuOpen, reveal, hoverClear, reduced)
				if tb.W > 0 {
					*prevTitleRight = tb.X + tb.W
				}
				if opts.childCount > 0 && !reveal {
					collapsed := a.isParentSessionCollapsed(summary.ID)
					tip := fmt.Sprintf("收起 %d 个衍生会话", opts.childCount)
					if collapsed {
						tip = fmt.Sprintf("展开 %d 个衍生会话", opts.childCount)
					}
					badge := ui.ButtonBase(c.Key(rowKey+"-children-toggle")).Height(18).Padding(0, 5).Radius(p.rSM).
						Center().Cursor(ui.CursorPointer).Background(p.card).Border(1, p.lineSoft).
						Label(tip).Tooltip(tip).Shrink(0)
					badge.Children(func() {
						ui.Row(c).AlignItems(ui.Center).Gap(2).Children(func() {
							ui.Icon(c, iconGitFork).Size(10.5, 10.5).TextColor(p.inkFaint)
							ui.Text(c, fmt.Sprintf("%d", opts.childCount)).FontSize(11).TextColor(p.inkFaint).SingleLine()
						})
					})
					sid := summary.ID
					badge.OnClick(func() { a.toggleParentSessionCollapsed(sid) })
				}
				tailTarget := float32(1)
				if reveal {
					tailTarget = 0
				}
				tailBox := ui.Box(c.Key(rowKey + "-tail")).Shrink(0)
				tailAlpha := tailBox.AnimateTo("op", tailTarget, hoverFadeAnimation(reduced))
				tailBox.Opacity(tailAlpha).Children(func() {
					at := time.UnixMilli(summary.UpdatedAt)
					ui.Text(c, sessionAge(at, now)).FontSize(12).TextColor(p.inkMuted).SingleLine().Tooltip(sessionExactTime(at))
				})
			})
		})
		sessionID := summary.ID
		mainBtn.OnClick(func() {
			if a.sessionList.suppressNextClick {
				return
			}
			a.openSession(sessionID)
		})

		if reveal {
			ui.Row(c.Key(rowKey + "-actions")).Absolute().Right(6).Top(5).Height(22).Gap(2).AlignItems(ui.Center).
				Transition(hoverRevealTransition()).Children(func() {
				pinIcon := iconPin
				pinTip := "置顶会话"
				pinLabel := fmt.Sprintf("置顶会话「%s」", title)
				if summary.Pinned {
					pinIcon = iconPinOff
					pinTip = "取消置顶"
					pinLabel = fmt.Sprintf("取消置顶「%s」", title)
				}
				a.sidebarSmallIconButton(c, rowKey+"-pin", pinLabel, pinTip, pinIcon, false, p, func() {
					a.setSessionPinned(sessionID, !summary.Pinned)
				}, openContextMenu)

				a.sidebarSmallIconButton(c, rowKey+"-archive", fmt.Sprintf("归档会话「%s」", title), "归档会话", iconArchive, false, p, func() {
					a.setSessionArchived(sessionID, true)
				}, openContextMenu)

				moreBtn := a.sidebarSmallIconButton(c, rowKey+"-more", fmt.Sprintf("「%s」的会话操作", title), "会话操作", iconMoreHorizontal, menuOpen, p, nil, openContextMenu)
				if menuOpen && !a.sessionList.menu.fromPoint {
					moreBtn.Bind(&a.sessionMenuAnchorHandle)
				}
				moreBtn.OnClick(func() {
					if a.sessionList.menu != nil && a.sessionList.menu.sessionID == sessionID && !a.sessionList.menu.belowAnchor && !a.sessionList.menu.fromPoint {
						a.closeSessionMenu()
						return
					}
					a.openSessionMenuAtAnchor(sessionID)
				})
			})
		}
	})

	background := ui.Transparent
	if pressed {
		background = p.elevated
	} else if selected || reveal {
		background = p.cardHover
	}
	shell.Background(background).Transition(motion.HoverColors())
}

// sessionStatusMark 画对齐旧 Plume SessionStatus 的 14×14 状态槽：
// 在跑是 12px 呼吸点；跑完没看是 7px 绿点；出错没看是 7px 红点；手动未读是 7px 强调色点；空闲是 7px lineFloat 空心圈。
func (a *app) sessionStatusMark(c *ui.Context, summary session.Summary, p palette) {
	running := a.isRunning(summary.ID)
	act := a.sessionActivity(summary.ID)
	slot := ui.Box(c).Size(14, 14).Shrink(0).Center()
	switch {
	case running:
		reduced := a.reduceMotion(c)
		slot.Tooltip("正在执行").Children(func() {
			if a.prefs.runningIndicatorStyle() == "spinner" {
				drawActionSpinner(c, 12, p.accent, reduced)
				return
			}
			drawPlumeBreathe(c, 12, p.accent, p.violet, reduced)
		})
	case act == activityDone:
		slot.Tooltip("已完成 · 未查看").Children(func() { statusDot(c, 7, p.ok, false) })
	case act == activityFailed:
		slot.Tooltip("执行失败 · 未查看").Children(func() { statusDot(c, 7, p.danger, false) })
	case summary.Unread:
		slot.Tooltip("未读").Children(func() { statusDot(c, 7, p.accent, false) })
	default:
		slot.Children(func() { statusDot(c, 7, p.lineFloat, true) })
	}
}

// sidebarSmallIconButton 对齐旧 Plume IconButton size="sm"（22×22、rounded-lg、13px 图标、按下 p.elevated）。
func (a *app) sidebarSmallIconButton(
	c *ui.Context,
	key, label, tip string,
	icon *ui.SVG,
	active bool,
	p palette,
	onClick func(),
	onRightClick func(ui.Element),
) ui.Element {
	return iconButton(c, p, iconButtonSpec{
		key:          key,
		icon:         icon,
		label:        label,
		tooltip:      tip,
		size:         22,
		iconSize:     13,
		radius:       p.rBtn,
		active:       active,
		onClick:      onClick,
		onRightClick: onRightClick,
	})
}

// buildSidebarProjectGroup 画侧栏里单个项目的折叠分组头与下属会话列表，支持项目拖拽排序与项目内会话拖拽排序。
func (a *app) buildSidebarProjectGroup(
	c *ui.Context,
	keyPrefix string,
	projIdx int,
	proj project.Project,
	sessions []session.Summary,
	now time.Time,
	p palette,
) {
	secKey := projectKeyPrefix + proj.ID
	open := !a.isSectionCollapsed(secKey)
	rowKey := keyPrefix + "proj-" + proj.ID
	canDragProj := len(a.projects) > 1
	projIDs := make([]string, len(a.projects))
	for i, pr := range a.projects {
		projIDs[i] = pr.ID
	}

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
		shell := ui.Box(c.Key(rowKey)).FillWidth().Height(30).Radius(p.rBtn)
		hovered := shell.Hovered()
		menuOpen := a.projectMenu != nil && a.projectMenu.projectID == proj.ID
		reveal := hovered || menuOpen
		bg := ui.Transparent
		if reveal {
			bg = p.cardHover.Alpha(0.75)
		}
		shell.Background(bg).Transition(motion.HoverColors())

		openMenuAtPoint := func(src ui.Element) {
			px, py, _ := src.PointerPosition()
			b := src.Bounds()
			a.openProjectMenuAtPoint(proj.ID, ui.Point{X: b.X + px, Y: b.Y + py})
		}

		shell.Children(func() {
			btn := ui.ButtonBase(c.Key(rowKey+"-btn")).FillWidth().Height(30).Padding(0, 8, 0, 8).Radius(p.rBtn).
				Cursor(ui.CursorPointer).Label("项目 " + proj.Name).Tooltip(shortenHomePath(proj.Path))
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
				ui.Row(c.Key(rowKey + "-actions")).Absolute().Right(4).Top(4).Height(22).Gap(2).AlignItems(ui.Center).
					Transition(hoverRevealTransition()).Children(func() {
					a.sidebarSmallIconButton(c, rowKey+"-new", fmt.Sprintf("在「%s」新建会话", proj.Name), "新建会话", iconPlus, false, p, func() {
						a.newChatInProject(pid)
					}, openMenuAtPoint)
					moreBtn := a.sidebarSmallIconButton(c, rowKey+"-more", fmt.Sprintf("「%s」的项目操作", proj.Name), "项目操作", iconMoreHorizontal, menuOpen, p, nil, openMenuAtPoint)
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

		// 没有会话时不挂子节点：不显示空状态文案，也避免 Gap 让空项目展开时多出高度（对齐旧 Plume ProjectList.tsx）。
		if len(sessions) > 0 {
			plumeCollapsibleBlock(c, rowKey+"-children", open, a.reduceMotion(c), func() {
				ui.Column(c).FillWidth().Padding(0, 0, 0, 8).Children(func() {
					a.buildSessionTreeRows(c, keyPrefix+"psess-", proj.ID, sessions, true, now, p)
				})
			})
		}
	})

	if dropAfter {
		ui.Box(c.Key(rowKey + "-drop-after")).FillWidth().Height(2).Radius(1).Background(p.accent)
	}
}
