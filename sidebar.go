// 会话侧栏主容器、窄窗浮层抽屉、分组标题、新建对话行与父子会话树展开。
package main

import (
	"fmt"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/session"
)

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
		p.motion(
			ui.Box(c.Key("sidebar-drawer-backdrop")).Absolute().Left(railWidth).Top(topInset).Right(0).Bottom(0).
				Background(ui.RGBA(0, 0, 0, scrimAlpha)),
			motion.BackdropFade(),
		)
		drawer := ui.Column(c.Key("sidebar-drawer")).Absolute().Left(railWidth).Top(topInset).
			Width(drawerW).Height(max(float32(0), winH-topInset-cardInset)).
			Radius(p.rCard).Background(p.sidebarSurface).Border(1, p.lineFloat).Clip().
			Role(ui.RoleNavigation).Label("会话侧栏")
		p.motion(drawer, motion.Drawer(false))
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
	p.hover(row.Background(background).TextColor(p.ink))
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
