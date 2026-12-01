package main

import (
	"fmt"
	"math"
	"time"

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
	if !a.sidebarDragging && !a.sidebarDragDirty {
		return
	}
	dirty := a.sidebarDragDirty
	a.sidebarDragging = false
	a.sidebarDragDirty = false
	a.sidebarDragOvershoot = 0
	if dirty {
		a.savePreferences()
	}
}

// buildSidebarResizer 在侧栏与对话区交界处放一条无可见外观的拖拽热区：悬停切左右调宽光标，拖动即时改宽，双击回默认。
func (a *app) buildSidebarResizer(c *ui.Context, winW, sidebarW, maxSidebarW, openProgress, topInset float32) (width float32, active bool) {
	if !a.sidebarOpen || openProgress < 0.99 {
		a.finishSidebarDrag()
		return sidebarW, false
	}
	handle := ui.Box(c.Key("sidebar-resizer")).Absolute().Top(topInset).Bottom(cardInset).Width(8).ZIndex(25).
		Cursor(ui.CursorResizeColumn).Role(ui.RoleSplitter).Label("调整侧边栏宽度")
	hovered := handle.Hovered()
	doubleClicked := handle.DoubleClicked()
	dx, _, held := handle.Dragged()

	if doubleClicked {
		a.sidebarDragging = false
		a.sidebarDragDirty = false
		a.sidebarDragOvershoot = 0
		if a.prefs.SidebarWidth != sidebarDefaultWidth {
			a.prefs.SidebarWidth = sidebarDefaultWidth
			a.savePreferences()
		}
		sidebarW, _ = a.sidebarWidthFor(winW)
	} else if held {
		if !a.sidebarDragging {
			a.sidebarDragging = true
			a.sidebarDragOvershoot = 0
		}
		if dx != 0 {
			want := sidebarW + dx + a.sidebarDragOvershoot
			clamped := min(max(want, sidebarMinWidth), maxSidebarW)
			a.sidebarDragOvershoot = want - clamped
			if clamped != a.prefs.SidebarWidth {
				a.prefs.SidebarWidth = clamped
				a.sidebarDragDirty = true
			}
			sidebarW, _ = a.sidebarWidthFor(winW)
		}
	} else if a.sidebarDragging {
		a.finishSidebarDrag()
	}

	handle.Left(railWidth + sidebarW - 3)
	return sidebarW, held || hovered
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
	btn := ui.ButtonBase(c.Key("rail-update")).Size(28, 28).Radius(14).Center().
		Cursor(ui.CursorPointer).Background(col.Alpha(0.16)).Border(1, col.Alpha(0.45)).
		Label("应用更新").Tooltip(tip).Transition(motion.HoverColors())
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
	button.Background(bg).Transition(motion.HoverColors()).TextColor(fg)
	button.Children(func() {
		ui.Icon(c, iconBell).Size(17, 17).TextColor(fg)
		if unread > 0 {
			ui.Box(c).Absolute().Right(5).Top(5).Size(7, 7).Radius(3.5).Background(p.accent)
		}
	})
	button.OnClick(func() {
		open := !a.notifyMenuOpen
		a.closeTransientPopovers()
		a.notifyMenuOpen = open
	})
}

func (a *app) railIconButton(c *ui.Context, key, label, tip string, icon *ui.SVG, active bool, p palette, onClick func()) {
	button := ui.ButtonBase(c.Key(key)).Size(32, 32).Radius(p.rBtn).Center().Cursor(ui.CursorPointer).Label(label).Tooltip(tip)
	background := ui.Transparent
	foreground := p.inkMuted
	if active || button.Hovered() {
		background = p.cardHover
		foreground = p.ink
	}
	button.Background(background).Transition(motion.HoverColors()).TextColor(foreground)
	button.Children(func() {
		ui.Icon(c, icon).Size(17, 17).TextColor(foreground)
	})
	button.OnClick(onClick)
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
	toggle := ui.ButtonBase(c.Key("sidebar-toggle")).Size(28, 28).Radius(p.rBtn).Center().Cursor(ui.CursorPointer).Label(tip).Tooltip(tip)
	background := ui.Transparent
	foreground := p.inkFaint
	if toggle.Hovered() {
		background = p.cardHover
		foreground = p.ink
	}
	toggle.Background(background).Transition(motion.HoverColors()).TextColor(foreground)
	fillTarget := float32(0)
	if a.sidebarOpen {
		fillTarget = 0.55
	}
	fillAlpha := toggle.AnimateTo("fill", fillTarget, ui.Animation{Duration: motion.DurationSmall, Ease: motion.EaseInOut})
	iconColor := foreground
	toggle.Draw(func(painter *ui.Painter, r ui.Rect) {
		iconWidth, iconHeight := float32(15), float32(12.5)
		iconX := r.X + (r.W-iconWidth)/2
		iconY := r.Y + (r.H-iconHeight)/2
		if fillAlpha > 0.01 {
			painter.Fill(ui.Rect{X: iconX + 0.8, Y: iconY + 0.8, W: 4.8, H: iconHeight - 1.6}, iconColor.Alpha(fillAlpha), 1.5)
		}
		painter.Stroke(ui.Rect{X: iconX, Y: iconY, W: iconWidth, H: iconHeight}, iconColor, 2.4, 1.4)
		painter.Line(iconX+5.4, iconY+0.7, iconX+5.4, iconY+iconHeight-0.7, 1.3, iconColor)
	})
	toggle.OnClick(func() { a.sidebarOpen = !a.sidebarOpen })
}

func (a *app) toolbarIconButton(c *ui.Context, key, tip string, icon *ui.SVG, disabled bool, p palette, onClick func()) {
	button := ui.ButtonBase(c.Key(key)).Size(28, 28).Radius(p.rBtn).Center().Label(tip).Tooltip(tip).Disabled(disabled)
	if !disabled {
		button.Cursor(ui.CursorPointer)
	}
	background := ui.Transparent
	foreground := p.inkFaint
	if disabled {
		foreground = p.inkFaint.Alpha(0.50)
	} else if button.Hovered() {
		background = p.cardHover
		foreground = p.ink
	}
	button.Background(background).Transition(motion.HoverColors()).TextColor(foreground)
	button.Children(func() {
		ui.Icon(c, icon).Size(15, 15)
	})
	button.OnClick(onClick)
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
	ui.Scroll(c.Key(keyPrefix + "sidebar-scroll")).Grow(1).MinHeight(0).TrackScroll(scroll).
		ScrollbarStyle(ui.ScrollbarStyle{
			TrackWidth: 8,
			ThumbWidth: 4,
			MinLength:  24,
			Thumb:      p.ink.Alpha(0.18),
			Hover:      p.ink.Alpha(0.36),
			Active:     p.ink.Alpha(0.50),
		}).Children(func() {
		ui.Column(c).FillWidth().Padding(8, 10, 8, 10).Children(func() {
			pinned, byProject, loose := a.groupedSidebarSessions()
			if len(a.projects) == 0 && len(pinned) == 0 && len(loose) == 0 {
				ui.Column(c.Key(keyPrefix+"sidebar-empty")).FillWidth().Padding(24, 8).AlignItems(ui.Center).Gap(2).Children(func() {
					ui.Text(c, "还没有会话。").FontSize(13).LineHeight(1.55).TextColor(p.inkFaint)
					ui.Text(c, "点击「新对话」开始。").FontSize(13).LineHeight(1.55).TextColor(p.inkFaint)
					ui.Box(c).Height(10)
					addProj := ui.ButtonBase(c.Key(keyPrefix+"empty-add-project")).Height(28).Padding(0, 10).Radius(p.rBtn).
						AlignItems(ui.Center).Cursor(ui.CursorPointer).Label("添加项目").Border(1, p.lineSoft).
						Transition(motion.HoverColors())
					bg := p.card
					if addProj.Hovered() {
						bg = p.cardHover
					}
					addProj.Background(bg).Children(func() {
						ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
							ui.Icon(c, iconFolderPlus).Size(13.5, 13.5).TextColor(p.inkMuted)
							ui.Text(c, "添加项目").FontSize(12.5).TextColor(p.inkMuted).SingleLine()
						})
					})
					addProj.OnClick(a.addProjectFromDialog)
				})
				return
			}

			now := c.Now()
			c.After(sessionTimeRefreshStep)
			firstSection := true

			if len(pinned) > 0 {
				open := !a.isSectionCollapsed(sectionKeyPinned)
				a.sectionHeader(c, keyPrefix+"sec-pinned", "置顶", firstSection, false, open, pinned, p, func() {
					a.toggleSectionCollapsed(sectionKeyPinned)
				}, "", nil)
				a.collapsibleBlock(c, keyPrefix+"col-pinned", open, func() {
					ui.Column(c).FillWidth().Gap(2).Children(func() {
						for _, summary := range pinned {
							a.sessionRow(c, keyPrefix+"pin-", summary, now, p)
						}
					})
				})
				firstSection = false
			}

			if len(a.projects) > 0 {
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
					}, "添加项目", a.addProjectFromDialog)
					a.collapsibleBlock(c, keyPrefix+"col-projects", open, func() {
						ui.Column(c).FillWidth().Gap(4).Children(func() {
							for _, proj := range a.projects {
								a.buildSidebarProjectGroup(c, keyPrefix, proj, byProject[proj.ID], now, p)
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
					})
					a.collapsibleBlock(c, keyPrefix+"col-recent", open, func() {
						ui.Column(c).FillWidth().Gap(2).Children(func() {
							for _, summary := range loose {
								a.sessionRow(c, keyPrefix+"sess-", summary, now, p)
							}
						})
					})
				})
			}

			if len(a.projects) == 0 {
				ui.Box(c).FillWidth().Padding(14, 0, 4, 0).Children(func() {
					addBtn := ui.ButtonBase(c.Key(keyPrefix+"sidebar-add-project")).FillWidth().Height(28).Padding(0, 8).Radius(p.rBtn).
						AlignItems(ui.Center).Cursor(ui.CursorPointer).Label("添加项目").Transition(motion.HoverColors())
					fg := p.inkFaint
					if addBtn.Hovered() {
						addBtn.Background(p.cardHover)
						fg = p.ink
					}
					addBtn.Children(func() {
						ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
							ui.Icon(c, iconFolderPlus).Size(13.5, 13.5).TextColor(fg).Shrink(0)
							ui.Text(c, "添加项目").FontSize(12.5).TextColor(fg).SingleLine()
						})
					})
					addBtn.OnClick(a.addProjectFromDialog)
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
	drawerW := min(sidebarDefaultWidth, max(float32(220), winW-railWidth-48))
	scrimAlpha := float32(0.24)
	if p.dark {
		scrimAlpha = 0.40
	}
	ui.Overlay(c, func() {
		ui.Box(c.Key("sidebar-drawer-backdrop")).Absolute().Left(railWidth).Top(topInset).Right(0).Bottom(0).
			Background(ui.RGBA(0, 0, 0, scrimAlpha)).Transition(motion.BackdropFade())
		drawer := ui.Column(c.Key("sidebar-drawer")).Absolute().Left(railWidth).Top(topInset).
			Width(drawerW).Height(max(float32(0), winH-topInset-cardInset)).
			Radius(p.rCard).Background(p.sidebarSurface).Border(1, p.lineFloat).Clip().
			Transition(motion.Drawer(false)).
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

	wrap.Children(func() {
		header := ui.ButtonBase(c.Key(key)).FillWidth().Height(28).Padding(0, 8).Radius(p.rBtn).
			Cursor(ui.CursorPointer).Label(title)
		header.Children(func() {
			ui.Row(c).FillWidth().Gap(4).AlignItems(ui.Center).Children(func() {
				ui.Text(c, title).FontSize(13).FontWeight(500).TextColor(foreground).SingleLine()
				// 紧跟标题后的小箭头：平时完全隐藏，悬停时出现，展开旋转 90°。
				pose := ui.Pose{Fade: 1}
				if open {
					pose.Rotate = 90
				}
				if hovered {
					pose.Fade = 0
				}
				ui.Icon(c, iconChevron).Size(12, 12).TextColor(foreground).Shrink(0).
					AnimatePose(pose, ui.Animation{Duration: motion.DurationSmall, Ease: motion.EaseOutStrong})
				ui.Spacer(c)
				if !open {
					summaryAlpha := float32(1)
					if onAction != nil && hovered {
						summaryAlpha = 0
					}
					summaryBox := ui.Row(c.Key(key + "-summary")).MinWidth(20).Justify(ui.End).AlignItems(ui.Center)
					alpha := summaryBox.AnimateTo("alpha", summaryAlpha, ui.Animation{Duration: motion.DurationInstant, Ease: motion.EaseOut})
					summaryBox.Opacity(alpha).Children(func() {
						a.buildGroupActivity(c, sessions, foreground, p)
					})
				}
			})
		})
		header.OnClick(onToggle)

		if onAction != nil && hovered {
			ui.Row(c.Key(key + "-actions")).Absolute().Right(6).Bottom(0).Height(28).AlignItems(ui.Center).Gap(2).
				Transition(hoverRevealTransition()).Children(func() {
				a.sidebarSmallIconButton(c, key+"-add", actionLabel, "新对话", iconPlus, false, p, onAction, nil)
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
	ui.Box(c).Size(14, 14).Center().Label(tip).Tooltip(tip).Draw(func(painter *ui.Painter, r ui.Rect) {
		cx, cy := r.X+r.W/2, r.Y+r.H/2
		painter.Fill(ui.Rect{X: cx - 3.5, Y: cy - 3.5, W: 7, H: 7}, col, 3.5)
	})
}

// sessionRow 对齐旧 Plume SessionRow.tsx + HoverRow.tsx：
// 外层行承载悬停与底色（含按下 p.elevated）；标题 14px 常规字重满色（选中不加粗），悬停时右侧浮出置顶、归档、更多三颗图标按钮，
// 行尾时间淡出、标题右缘自动清空让位并在读不全时延迟 300ms 滚两遍；支持右键打开会话菜单。
func (a *app) sessionRow(c *ui.Context, keyPrefix string, summary session.Summary, now time.Time, p palette) {
	selected := a.currentID == summary.ID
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

	pressed := false
	shell.Children(func() {
		mainBtn := ui.ButtonBase(c.Key(rowKey+"-btn")).FillWidth().Height(32).Padding(0, 6, 0, 10).Radius(p.rBtn).
			Cursor(ui.CursorPointer).Label(title)
		pressed = mainBtn.Pressed()
		if mainBtn.RightClicked() {
			openContextMenu(mainBtn)
		}
		mainBtn.Children(func() {
			ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
				a.sessionStatusMark(c, summary, p)
				tb := plumeScrollTextWithClear(c, rowKey+"-title", title, 14, 400, p.ink, hovered && !menuOpen, reveal, hoverClear, a.reduceMotion(c))
				if tb.W > 0 {
					*prevTitleRight = tb.X + tb.W
				}
				tailTarget := float32(1)
				if reveal {
					tailTarget = 0
				}
				tailBox := ui.Box(c.Key(rowKey + "-tail")).Shrink(0)
				tailAlpha := tailBox.AnimateTo("op", tailTarget, ui.Animation{Duration: motion.DurationInstant, Ease: motion.EaseOut})
				tailBox.Opacity(tailAlpha).Children(func() {
					at := time.UnixMilli(summary.UpdatedAt)
					ui.Text(c, sessionAge(at, now)).FontSize(12).TextColor(p.inkMuted).SingleLine().Tooltip(sessionExactTime(at))
				})
			})
		})
		sessionID := summary.ID
		mainBtn.OnClick(func() { a.openSession(sessionID) })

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
		slot.Tooltip("已完成 · 未查看").Draw(func(painter *ui.Painter, r ui.Rect) {
			cx, cy := r.X+r.W/2, r.Y+r.H/2
			painter.Fill(ui.Rect{X: cx - 3.5, Y: cy - 3.5, W: 7, H: 7}, p.ok, 3.5)
		})
	case act == activityFailed:
		slot.Tooltip("执行失败 · 未查看").Draw(func(painter *ui.Painter, r ui.Rect) {
			cx, cy := r.X+r.W/2, r.Y+r.H/2
			painter.Fill(ui.Rect{X: cx - 3.5, Y: cy - 3.5, W: 7, H: 7}, p.danger, 3.5)
		})
	case summary.Unread:
		slot.Tooltip("未读").Draw(func(painter *ui.Painter, r ui.Rect) {
			cx, cy := r.X+r.W/2, r.Y+r.H/2
			painter.Fill(ui.Rect{X: cx - 3.5, Y: cy - 3.5, W: 7, H: 7}, p.accent, 3.5)
		})
	default:
		slot.Draw(func(painter *ui.Painter, r ui.Rect) {
			cx, cy := r.X+r.W/2, r.Y+r.H/2
			painter.Stroke(ui.Rect{X: cx - 3.5, Y: cy - 3.5, W: 7, H: 7}, p.lineFloat, 3.5, 1.2)
		})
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
	btn := ui.ButtonBase(c.Key(key)).Size(22, 22).Radius(p.rBtn).Center().
		Cursor(ui.CursorPointer).Label(label).Tooltip(tip)
	bg := ui.Transparent
	fg := p.inkFaint
	if btn.Pressed() {
		bg = p.elevated
		fg = p.ink
	} else if active || btn.Hovered() {
		bg = p.cardHover
		fg = p.ink
	}
	btn.Background(bg).Transition(motion.HoverColors())
	btn.Children(func() {
		ui.Icon(c, icon).Size(13, 13).TextColor(fg)
	})
	if onRightClick != nil && btn.RightClicked() {
		onRightClick(btn)
	}
	if onClick != nil {
		btn.OnClick(onClick)
	}
	return btn
}

// collapsibleBlock 用 satin 的折叠过渡做分组的展开收起；里面增删会话时高度也跟着过渡。
func (a *app) collapsibleBlock(c *ui.Context, key string, open bool, body func()) {
	transition := motion.Collapse()
	transition.Height = true
	ui.Column(c.Key(key)).FillWidth().Clip().Children(func() {
		if open {
			ui.Column(c.Key(key + "-inner")).FillWidth().Transition(transition).Children(body)
		}
	})
}

// buildSidebarProjectGroup 画侧栏里单个项目的折叠分组头与下属会话列表。
func (a *app) buildSidebarProjectGroup(c *ui.Context, keyPrefix string, proj project.Project, sessions []session.Summary, now time.Time, p palette) {
	secKey := projectKeyPrefix + proj.ID
	open := !a.isSectionCollapsed(secKey)
	rowKey := keyPrefix + "proj-" + proj.ID

	ui.Column(c.Key(rowKey + "-wrap")).FillWidth().Gap(2).Children(func() {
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
			btn.OnClick(func() { a.toggleSectionCollapsed(secKey) })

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

		a.collapsibleBlock(c, rowKey+"-children", open, func() {
			if len(sessions) == 0 {
				ui.Box(c).FillWidth().Padding(4, 8, 4, 24).Children(func() {
					ui.Text(c, "暂无会话").FontSize(12).TextColor(p.inkFaint)
				})
				return
			}
			ui.Column(c).FillWidth().Padding(0, 0, 0, 8).Gap(2).Children(func() {
				for _, summary := range sessions {
					a.sessionRow(c, keyPrefix+"psess-", summary, now, p)
				}
			})
		})
	})
}
