package main

import (
	"fmt"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/session"
)

// 侧栏开关和会话侧栏，取自 go-motion 验证 demo 的 sidebar.go（对齐旧 Plume 的 window-controls.tsx、Sidebar.tsx）。
// 布局是通高侧栏直接铺在窗口底色上，红绿灯和侧栏开关在侧栏顶行，右边是一整块圆角对话卡片。
// 还没有项目，侧栏只有「新对话」和「聊天」一组，底部是设置。

// sidebarWidthFor 给出当前窗口宽度下侧栏实际显示的宽度与拖拽上限；窗口变窄时只临时收窄，不改写偏好。
func (a *app) sidebarWidthFor(windowWidth float32) (width, maxWidth float32) {
	maxWidth = sidebarMaxWidth
	if windowWidth > 0 {
		maxWidth = max(sidebarMinWidth, min(sidebarMaxWidth, windowWidth-contentMinWidth))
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

// buildSidebarResizer 在侧栏与对话卡片交界处放一条无可见外观的拖拽热区：悬停切左右调宽光标，拖动即时改宽，双击回默认。
func (a *app) buildSidebarResizer(c *ui.Context, winW, sidebarW, maxSidebarW, openProgress float32) (width float32, active bool) {
	if !a.sidebarOpen || openProgress < 0.99 {
		a.finishSidebarDrag()
		return sidebarW, false
	}
	handle := ui.Box(c.Key("sidebar-resizer")).Absolute().Top(cardInset).Bottom(cardInset).Width(8).ZIndex(25).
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

	handle.Left(sidebarW - 3)
	return sidebarW, held || hovered
}

// buildSidebarToggle 画浮在顶行的侧栏开关：展开时在侧栏顶行右端，收起时退到后退/前进按钮右侧。
func (a *app) buildSidebarToggle(c *ui.Context, p palette, collapsedX, topBarH, sidebarW, openProgress float32) {
	openX := sidebarW - 10 - 28
	x := collapsedX + (openX-collapsedX)*openProgress
	tip := "收起侧边栏 (" + shortcutLabel("B") + ")"
	if !a.sidebarOpen {
		tip = "展开侧边栏 (" + shortcutLabel("B") + ")"
	}
	toggle := ui.ButtonBase(c.Key("sidebar-toggle")).Absolute().Left(x).Top((topBarH-28)/2).Size(28, 28).ZIndex(30).
		Radius(p.rBtn).Center().Cursor(ui.CursorPointer).Label(tip).Tooltip(tip)
	background := ui.Transparent
	foreground := p.inkFaint
	if toggle.Hovered() {
		background = p.cardHover
		foreground = p.ink
	}
	toggle.Background(background).Transition(motion.HoverColors()).TextColor(foreground)
	// 图标左侧那格随侧栏开合淡入淡出（对齐 window-controls.tsx 的 SidebarIcon）。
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

// buildNavButtons 画浮在顶行红绿灯右侧的后退和前进。
func (a *app) buildNavButtons(c *ui.Context, p palette, left, topBarH float32) {
	canBack := a.historyIdx > 0
	canForward := a.historyIdx < len(a.history)-1
	ui.Row(c.Key("nav-buttons")).Absolute().Left(left).Top((topBarH - 28) / 2).Height(28).ZIndex(30).
		AlignItems(ui.Center).Gap(4).Children(func() {
		a.toolbarIconButton(c, "nav-back", "后退", iconArrowLeft, !canBack, p, func() { a.stepHistory(-1) })
		a.toolbarIconButton(c, "nav-forward", "前进", iconArrowRight, !canForward, p, func() { a.stepHistory(1) })
	})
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

// buildSidebar 画能开合的通高侧栏：外壳按动画进度裁宽度，里面定宽，字不会被挤得重排（对齐旧 Plume 的 app.tsx）。
// 侧栏没有自己的底色和描边，直接透出窗口底色，和右边的对话卡片靠卡片描边分开。
func (a *app) buildSidebar(c *ui.Context, p palette, topBarH, sidebarW, openProgress float32) {
	width := sidebarW * openProgress
	if width < 0.5 && !a.sidebarOpen {
		// 收起时不占位，留一个 0 宽的节点，里面的状态不丢。
		ui.Box(c.Key("sidebar-shell")).Width(0).Shrink(0).FillHeight().Clip()
		return
	}
	ui.Row(c.Key("sidebar-shell")).Width(width).Shrink(0).FillHeight().AlignItems(ui.Stretch).Clip().Children(func() {
		ui.Column(c.Key("sidebar-body")).Width(sidebarW).Shrink(0).FillHeight().Children(func() {
			// 红绿灯和侧栏开关那一行，能拖窗口。
			ui.Box(c.Key("sidebar-top")).FillWidth().Height(topBarH).Shrink(0).DragWindow()

			// 内容随宽度淡入淡出，并向左挪 12px（对齐 app.tsx 的 -translate-x-3 opacity-0）。
			content := ui.Column(c.Key("sidebar-content")).Grow(1).FillWidth().MinHeight(0).
				Opacity(openProgress).Translate(-12*(1-openProgress), 0)
			if !a.sidebarOpen {
				content.IgnoreInput(true)
			}
			content.Children(func() {
				ui.Box(c).Shrink(0).Padding(4, 10, 4, 10).Children(func() {
					a.newChatRow(c, p)
				})
				ui.Scroll(c.Key("sidebar-scroll")).Grow(1).MinHeight(0).TrackScroll(&a.sidebarScroll).Children(func() {
					ui.Column(c).Padding(10, 10, 14, 10).Gap(2).Children(func() {
						a.sectionHeader(c, "sec-recent", "聊天", !a.recentCollapsed, p, func() {
							a.recentCollapsed = !a.recentCollapsed
						})
						a.collapsibleBlock(c, "col-recent", !a.recentCollapsed, func() {
							ui.Column(c).Gap(2).Children(func() {
								if len(a.sessions) == 0 {
									ui.Text(c, "还没有对话").FontSize(12).TextColor(p.inkFaint).Padding(4, 10)
								}
								now := c.Now()
								for _, summary := range a.sessions {
									a.sessionRow(c, summary, now, p)
								}
							})
						})
					})
				})
				ui.Box(c).Shrink(0).Padding(6, 10, 10, 10).Children(func() {
					a.openSettingsRow(c, p)
				})
			})
		})
	})
}

// openSettingsRow 是侧栏底部打开设置的那一行。
func (a *app) openSettingsRow(c *ui.Context, p palette) {
	tip := "设置 (" + shortcutLabel(",") + ")"
	row := ui.ButtonBase(c.Key("btn-settings")).FillWidth().Height(32).Padding(0, 8).Radius(p.rBtn).
		Cursor(ui.CursorPointer).Label("设置").Tooltip(tip)
	background := ui.Transparent
	foreground := p.inkMuted
	if a.settingsOpen || row.Hovered() {
		background = p.cardHover
		foreground = p.ink
	}
	row.Background(background).Transition(motion.HoverColors()).TextColor(foreground)
	row.Children(func() {
		ui.Row(c).FillWidth().Gap(9).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, iconSettings).Size(15, 15).TextColor(foreground)
			ui.Text(c, "设置").FontSize(13.5).TextColor(foreground).SingleLine()
		})
	})
	row.OnClick(func() { a.settingsOpen = !a.settingsOpen })
}

func (a *app) newChatRow(c *ui.Context, p palette) {
	active := a.currentID == ""
	row := ui.ButtonBase(c.Key("btn-new-chat")).FillWidth().Height(32).Padding(0, 8).Radius(p.rBtn).
		Cursor(ui.CursorPointer).Label("新对话").Tooltip("新对话 (" + shortcutLabel("N") + ")")
	background := ui.Transparent
	foreground := p.inkMuted
	if active || row.Hovered() {
		background = p.cardHover
		foreground = p.ink
	}
	row.Background(background).Transition(motion.HoverColors()).TextColor(foreground)
	row.Children(func() {
		ui.Row(c).FillWidth().Gap(9).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, iconSquarePen).Size(15, 15).TextColor(foreground)
			ui.Text(c, "新对话").FontSize(13.5).FontWeight(500).TextColor(foreground).SingleLine()
		})
	})
	row.OnClick(func() { a.openSession("") })
}

func (a *app) sectionHeader(c *ui.Context, key, title string, open bool, p palette, onToggle func()) {
	header := ui.ButtonBase(c.Key(key)).FillWidth().Height(26).Padding(0, 8).Radius(p.rSM).Cursor(ui.CursorPointer).Label(title)
	foreground := p.inkFaint
	if header.Hovered() {
		foreground = p.inkMuted
	}
	header.Children(func() {
		ui.Row(c).FillWidth().Gap(4).AlignItems(ui.Center).Children(func() {
			ui.Text(c, title).FontSize(12).FontWeight(500).TextColor(foreground).SingleLine()
			ui.Spacer(c)
			// 悬停或收起时显示小箭头，展开时转 90°。用姿态做，转动和淡入只重绘。
			pose := ui.Pose{Fade: 1}
			if open {
				pose.Rotate = 90
			}
			if header.Hovered() || !open {
				pose.Fade = 0.15
			}
			ui.Icon(c, iconChevron).Size(12, 12).TextColor(foreground).
				AnimatePose(pose, ui.Animation{Duration: motion.DurationSmall, Ease: motion.EaseOutStrong})
		})
	})
	header.OnClick(onToggle)
}

func (a *app) sessionRow(c *ui.Context, summary session.Summary, now time.Time, p palette) {
	selected := a.currentID == summary.ID
	title := summary.Title
	if title == "" {
		title = "新对话"
	}
	row := ui.ButtonBase(c.Key("sess-"+summary.ID)).FillWidth().Height(32).Padding(0, 8).Radius(p.rBtn).
		Cursor(ui.CursorPointer).Label(title)
	hovered := row.Hovered()
	background := ui.Transparent
	foreground := p.inkMuted
	if selected || hovered {
		background = p.cardHover
		foreground = p.ink
	}
	row.Background(background).Transition(motion.HoverColors())
	row.Children(func() {
		ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
			// 左边的圆点：在跑时是 .plume-breathe 的呼吸波纹，闲着时是细空心圆。
			if a.isRunning(summary.ID) {
				drawPlumeBreathe(c, 13, p.accent, p.violet)
			} else {
				dotColor := p.inkFaint.Alpha(0.55)
				if selected {
					dotColor = p.inkMuted
				}
				ui.Box(c).Size(12, 12).Shrink(0).Draw(func(painter *ui.Painter, r ui.Rect) {
					cx, cy := r.X+r.W/2, r.Y+r.H/2
					painter.Stroke(ui.Rect{X: cx - 3.2, Y: cy - 3.2, W: 6.4, H: 6.4}, dotColor, 3.2, 1.15)
				})
			}
			weight := 400
			if selected {
				weight = 500
			}
			plumeScrollText(c, "smq-"+summary.ID, title, 13.5, weight, foreground, hovered)
			ui.Text(c, sessionAge(time.UnixMilli(summary.UpdatedAt), now)).FontSize(11.5).TextColor(p.inkFaint).Shrink(0)
		})
	})
	sessionID := summary.ID
	row.OnClick(func() { a.openSession(sessionID) })
}

// sessionAge 是侧栏上会话旁边那个多久以前。
func sessionAge(at, now time.Time) string {
	elapsed := now.Sub(at)
	switch {
	case elapsed < time.Minute:
		return "刚刚"
	case elapsed < time.Hour:
		return fmt.Sprintf("%d 分钟", int(elapsed.Minutes()))
	case elapsed < 24*time.Hour:
		return fmt.Sprintf("%d 小时", int(elapsed.Hours()))
	case elapsed < 7*24*time.Hour:
		return fmt.Sprintf("%d 天", int(elapsed.Hours()/24))
	case at.Year() == now.Year():
		return fmt.Sprintf("%d月%d日", at.Month(), at.Day())
	}
	return fmt.Sprintf("%d年%d月", at.Year(), at.Month())
}

// collapsibleBlock 用 satin 的折叠过渡做分组的展开收起；里面增删会话时高度也跟着过渡。
func (a *app) collapsibleBlock(c *ui.Context, key string, open bool, body func()) {
	transition := motion.Collapse()
	transition.Height = true
	ui.Column(c.Key(key)).Clip().Children(func() {
		if open {
			ui.Column(c.Key(key + "-inner")).Transition(transition).Children(body)
		}
	})
}
