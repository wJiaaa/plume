// sidebar.go 渲染左侧活动栏（含快捷明暗主题切换、更新与通知按钮）及侧栏宽度拖拽控制。
package main

import (
	"math"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/locales"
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
	a.sidebarResizer.Finish(a.savePreferences)
}

// buildSidebarResizer 在侧栏与对话区交界处放一条无可见外观的拖拽热区：悬停切左右调宽光标，拖动即时改宽，双击回默认。
func (a *app) buildSidebarResizer(c *ui.Context, winW, sidebarW, maxSidebarW, openProgress, topInset float32) (width float32, active bool) {
	m := locales.In(c.Locale())
	return buildEdgeResizer(c, &a.sidebarResizer, edgeResizerSpec{
		key:          "sidebar-resizer",
		label:        m.SidebarResizeLabel(),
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
	m := locales.In(c.Locale())
	ui.Column(c.Key("app-rail")).Width(railWidth).Shrink(0).FillHeight().AlignItems(ui.Center).Children(func() {
		if topSpacerH > 0 {
			ui.Box(c.Key("rail-top")).FillWidth().Height(topSpacerH).Shrink(0).DragWindow()
		}
		ui.Column(c.Key("rail-primary")).Grow(1).MinHeight(0).FillWidth().AlignItems(ui.Center).Padding(4, 0).Gap(6).Children(func() {
			a.railIconButton(c, "rail-chat", m.RailChat(), m.RailChat(), iconMessagesSquare, true, p, func() {
				a.settingsOpen = false
			})
		})
		ui.Column(c.Key("rail-bottom")).Shrink(0).FillWidth().AlignItems(ui.Center).Padding(6, 0, 8, 0).Gap(6).Children(func() {
			a.railIconButton(c, "rail-search", m.RailSearch(), m.RailCommandPaletteTooltip(shortcutLabel("K")), iconSearch, a.cmdKOpen, p, func() {
				a.toggleCmdK(c)
			})
			a.buildRailNotifyButton(c, p)
			if a.hasUpdateIndicator() {
				a.buildRailUpdateButton(c, p)
			}
			a.buildRailThemeButton(c, p)
			a.railIconButton(c, "btn-settings", m.SettingsTitle(), m.RailSettingsTooltip(shortcutLabel(",")), iconSettings, a.settingsOpen, p, func() {
				a.closeTransientPopovers()
				a.cmdKOpen = false
				a.settingsOpen = true
			})
		})
	})
}

func (a *app) buildRailUpdateButton(c *ui.Context, p palette) {
	m := locales.In(c.Locale())
	col := p.accent
	tip := m.SettingsAboutStatusAvailable(a.upd.version)
	switch a.upd.status {
	case updateDownloading:
		pct := int(math.Round(float64(a.updateProgressRatio() * 100)))
		tip = m.SettingsAboutStatusDownloading(a.upd.version, pct)
	case updateReady:
		col = p.ok
		tip = m.RailUpdateReadyTooltip(a.upd.version)
	}
	btn := p.hover(ui.ButtonBase(c.Key("rail-update")).Size(28, 28).Radius(14).Center().
		Cursor(ui.CursorPointer).Background(col.Alpha(0.16)).Border(1, col.Alpha(0.45)).
		Label(m.RailUpdateLabel()).Tooltip(tip))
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
	m := locales.In(c.Locale())
	isDark := a.effectiveDarkTarget(c)
	tip := m.RailThemeSwitchToDark()
	if isDark {
		tip = m.RailThemeSwitchToLight()
	}
	if _, hasSkin := a.activeStudioSkin(); !hasSkin && (a.prefs.Theme == string(mygo.ThemeSystem) || a.prefs.Theme == "") {
		tip = m.RailThemeFollowingSystem(tip)
	}
	btn := ui.ButtonBase(c.Key("rail-theme")).Size(32, 32).Radius(p.rBtn).Center().
		Cursor(ui.CursorPointer).Label(m.RailThemeToggleLabel()).Tooltip(tip)
	bg := ui.Transparent
	fg := p.inkMuted
	if btn.Hovered() {
		bg = p.cardHover
		fg = p.ink
	}
	p.hover(btn.Background(bg)).TextColor(fg)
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
			a.chooseSkinStudioSystemTheme(mygo.ThemeLight)
			return
		}
		a.chooseSkinStudioSystemTheme(mygo.ThemeDark)
	})
}

func (a *app) buildRailNotifyButton(c *ui.Context, p palette) {
	m := locales.In(c.Locale())
	unread := a.unreadNotificationCount()
	tip := m.RailNotifications()
	if unread > 0 {
		tip = m.RailNotificationsUnread(unread)
	}
	button := ui.ButtonBase(c.Key("rail-notify")).Size(32, 32).Radius(p.rBtn).Center().
		Cursor(ui.CursorPointer).Label(m.RailNotifications()).Tooltip(tip).Bind(&a.notifyBtnHandle)
	bg := ui.Transparent
	fg := p.inkMuted
	if a.notifyMenuOpen || button.Hovered() {
		bg = p.cardHover
		fg = p.ink
	}
	p.hover(button.Background(bg)).TextColor(fg)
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
