// sidebar.go 渲染左侧活动栏（含快捷明暗主题切换、更新与通知按钮）及侧栏宽度拖拽控制。
package rail

import (
	"fmt"
	"math"
	"strconv"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	sidebarext "plume/internal/app/sidebar/extensions"
	"plume/internal/app/state"
	stateext "plume/internal/app/state/extensions"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// 活动栏、顶行控件与会话侧栏，对齐旧 Plume 的 Rail.tsx、window-controls.tsx、Sidebar.tsx。
// 最左侧是 48px 固定活动栏（顶部对话、底部设置），下方一整块圆角卡片同时包裹侧栏身子与对话区，
// 两者由 1px 分隔线隔开；后退、前进、侧栏开关固定排在顶行左端。
// 还没有项目，侧栏只有「新对话」和「聊天」一组。

// topToolbarWidth 是后退(28) + 6 + 前进(28) + 2 + 侧栏开关(28) 的固定总宽（对齐旧 Plume window-controls.tsx）。
const TopToolbarWidth float32 = 28*3 + 6 + 2

// sidebarWidthFor 给出当前窗口宽度下侧栏实际显示的宽度与拖拽上限；窗口变窄时只临时收窄，不改写偏好。
func (a *view) sidebarWidthFor(windowWidth float32) (width, maxWidth float32) {
	maxWidth = kit.SidebarMaxWidth
	if windowWidth > 0 {
		maxWidth = max(kit.SidebarMinWidth, min(kit.SidebarMaxWidth, windowWidth-kit.RailWidth-kit.ContentMinWidth))
	}
	preferred := state.NormalizeSidebarWidth(a.Prefs.SidebarWidth)
	return min(max(preferred, kit.SidebarMinWidth), maxWidth), maxWidth
}

func (a *view) finishSidebarDrag() {
	a.SidebarResizer.Finish(a.SavePreferences)
}

// buildSidebarResizer 在侧栏与对话区交界处放一条无可见外观的拖拽热区：悬停切左右调宽光标，拖动即时改宽，双击回默认。
func (a *view) buildSidebarResizer(c *ui.Context, winW, sidebarW, maxSidebarW, openProgress, topInset float32) (width float32, active bool) {
	m := locales.In(c.Locale())
	return kit.BuildEdgeResizer(c, &a.SidebarResizer, kit.EdgeResizerSpec{
		Key:          "sidebar-resizer",
		Label:        m.SidebarResizeLabel(),
		Enabled:      a.SidebarOpen && openProgress >= 0.99,
		TopInset:     topInset,
		CurWidth:     sidebarW,
		MinWidth:     kit.SidebarMinWidth,
		MaxWidth:     maxSidebarW,
		DefaultWidth: kit.SidebarDefaultWidth,
		PrefWidth:    &a.Prefs.SidebarWidth,
		LeftX:        func(w float32) float32 { return kit.RailWidth + w - 3 },
		Recompute: func() float32 {
			w, _ := a.sidebarWidthFor(winW)
			return w
		},
		OnReset:  a.SavePreferences,
		OnCommit: a.SavePreferences,
	})
}

// buildRail 画窗口最左端的 48px 活动栏（对齐旧 Plume 的 Rail.tsx）：不随侧栏开合移动，顶部放对话，底部放设置。
func (a *view) buildRail(c *ui.Context, p theme.Palette, topSpacerH float32) {
	m := locales.In(c.Locale())
	ui.Column(c.Key("app-rail")).Width(kit.RailWidth).Shrink(0).FillHeight().AlignItems(ui.Center).Children(func() {
		if topSpacerH > 0 {
			ui.Box(c.Key("rail-top")).FillWidth().Height(topSpacerH).Shrink(0).DragWindow()
		}
		ui.Column(c.Key("rail-primary")).Grow(1).MinHeight(0).FillWidth().AlignItems(ui.Center).Padding(4, 0).Gap(6).Children(func() {
			extActive := !a.Settings.SettingsOpen && a.Overlays.ActivePluginRailPage == "" && a.AgentRuntime.SidebarNav.IsExtensions()
			extBadge := 0
			if !extActive {
				extBadge = a.extensionsPendingBadgeCount()
			}
			sidebarext.BuildRailNavItems(c, p, &a.AgentRuntime.SidebarNav, sidebarext.RailNavHost{
				SettingsOpen:    a.Settings.SettingsOpen || a.Overlays.ActivePluginRailPage != "",
				ExtensionsBadge: extBadge,
				OnSelectPage: func(_ stateext.SidebarPage) {
					a.LeavePluginRailPage()
					a.Settings.SettingsOpen = false
					a.Overlays.CmdKOpen = false
					a.CloseTransientPopovers()
				},
			})
			a.buildRailPluginPages(c, p, m)
		})
		ui.Column(c.Key("rail-bottom")).Shrink(0).FillWidth().AlignItems(ui.Center).Padding(6, 0, 8, 0).Gap(6).Children(func() {
			a.railIconButton(c, "rail-search", m.RailSearch(), m.RailCommandPaletteTooltip(kit.ShortcutLabel("K")), icons.Search, a.Overlays.CmdKOpen, p, func() {
				a.host.ToggleCmdK(c)
			})
			a.buildRailNotifyButton(c, p)
			if a.host.HasUpdateIndicator() {
				a.buildRailUpdateButton(c, p)
			}
			a.buildRailThemeButton(c, p)
			a.railIconButton(c, "btn-settings", m.SettingsTitle(), m.RailSettingsTooltip(kit.ShortcutLabel(",")), icons.Settings, a.Settings.SettingsOpen, p, func() {
				a.CloseTransientPopovers()
				a.Overlays.CmdKOpen = false
				a.Settings.SettingsOpen = true
			})
		})
	})
}

func (a *view) buildRailUpdateButton(c *ui.Context, p theme.Palette) {
	m := locales.In(c.Locale())
	col := p.Accent
	tip := m.SettingsAboutStatusAvailable(a.Host.Upd.Version)
	switch a.Host.Upd.Status {
	case state.UpdateDownloading:
		ratio := float32(0)
		if a.host.UpdateProgressRatio != nil {
			ratio = a.host.UpdateProgressRatio()
		}
		pct := int(math.Round(float64(ratio * 100)))
		tip = m.SettingsAboutStatusDownloading(a.Host.Upd.Version, pct)
	case state.UpdatePaused:
		col = p.Warning
		ratio := float32(0)
		if a.host.UpdateProgressRatio != nil {
			ratio = a.host.UpdateProgressRatio()
		}
		pct := int(math.Round(float64(ratio * 100)))
		tip = fmt.Sprintf("更新 v%s 已暂停（%d%%）", a.Host.Upd.Version, pct)
	case state.UpdateReady:
		col = p.Ok
		tip = m.RailUpdateReadyTooltip(a.Host.Upd.Version)
	}
	btn := ui.ButtonBase(c.Key("rail-update")).Size(28, 28).Radius(14).Center().
		Cursor(ui.CursorPointer).Label(m.RailUpdateLabel())
	theme.AttachTooltip(c, btn, tip, theme.TooltipRight)
	hovered := btn.Hovered()
	bg := col.Alpha(0.16)
	if hovered {
		bg = col.Alpha(0.26)
	}
	p.Hover(btn.Background(bg).Border(1, col.Alpha(0.45)))
	reduced := a.ReduceMotion(c)
	btn.Children(func() {
		kit.AnimatedIcon(c, "rail-update-icon", icons.Download, 14, col, hovered, reduced)
	})
	btn.OnClick(func() {
		a.CloseTransientPopovers()
		a.Overlays.CmdKOpen = false
		if a.host.OpenUpdateDialog != nil {
			a.host.OpenUpdateDialog()
			return
		}
		a.Settings.SettingsSection = state.SecAbout
		a.Settings.SettingsOpen = true
	})
}

// buildRailThemeButton 画活动栏底部的快捷明暗主题切换按钮：
// 太阳与月亮图标随 p.darkMix 同步交叉旋转淡入淡出，点击即刻触发全屏丝滑 Oklab 主题过渡。
func (a *view) buildRailThemeButton(c *ui.Context, p theme.Palette) {
	m := locales.In(c.Locale())
	isDark := a.host.EffectiveDarkTarget(c)
	tip := m.RailThemeSwitchToDark()
	if isDark {
		tip = m.RailThemeSwitchToLight()
	}
	if (a.host.HasActiveStudioSkin == nil || !a.host.HasActiveStudioSkin()) && (a.Prefs.Theme == string(mygo.ThemeSystem) || a.Prefs.Theme == "") {
		tip = m.RailThemeFollowingSystem(tip)
	}
	btn := ui.ButtonBase(c.Key("rail-theme")).Size(32, 32).Radius(p.RBtn).Center().
		Cursor(ui.CursorPointer).Label(m.RailThemeToggleLabel())
	theme.AttachTooltip(c, btn, tip, theme.TooltipRight)
	hovered := btn.Hovered()
	bg := ui.Transparent
	fg := p.InkMuted
	if hovered {
		bg = p.CardHover
		fg = p.Ink
	}
	p.Hover(btn.Background(bg)).TextColor(fg)
	reduced := a.ReduceMotion(c)
	btn.Children(func() {
		if reduced {
			ic := icons.Sun
			if isDark {
				ic = icons.Moon
			}
			ui.Icon(c.Key("rail-theme-icon"), ic).Size(17, 17).TextColor(fg)
			return
		}
		glyphAnim := ui.Animation{Duration: kit.ThemeTransitionDuration, Ease: motion.EaseOutStrong, NonMotion: true}
		sunPose := ui.Pose{}
		moonPose := ui.Pose{Rotate: -90, Scale: 0.82, Fade: 1}
		if isDark {
			sunPose = ui.Pose{Rotate: 90, Scale: 0.82, Fade: 1}
			moonPose = ui.Pose{}
			if hovered {
				moonPose = ui.Pose{Rotate: -16, Scale: 1.07}
			}
		} else if hovered {
			sunPose = ui.Pose{Rotate: 22, Scale: 1.07}
		}
		ui.Box(c.Key("rail-theme-glyph")).Size(17, 17).Center().Children(func() {
			ui.Icon(c.Key("rail-theme-sun"), icons.Sun).Absolute().Left(0).Top(0).Size(17, 17).
				TextColor(fg).AnimatePose(sunPose, glyphAnim)
			ui.Icon(c.Key("rail-theme-moon"), icons.Moon).Absolute().Left(0).Top(0).Size(17, 17).
				TextColor(fg).AnimatePose(moonPose, glyphAnim)
		})
	})
	btn.OnClick(func() {
		if isDark {
			a.host.ChooseSkinStudioSystemTheme(mygo.ThemeLight)
			return
		}
		a.host.ChooseSkinStudioSystemTheme(mygo.ThemeDark)
	})
}

func (a *view) buildRailNotifyButton(c *ui.Context, p theme.Palette) {
	m := locales.In(c.Locale())
	unread := a.host.UnreadNotificationCount()
	tip := m.RailNotifications()
	if unread > 0 {
		tip = m.RailNotificationsUnread(unread)
	}
	button := ui.ButtonBase(c.Key("rail-notify")).Size(32, 32).Radius(p.RBtn).Center().
		Cursor(ui.CursorPointer).Label(m.RailNotifications()).Bind(&a.Overlays.NotifyBtnHandle)
	theme.AttachTooltip(c, button, tip, theme.TooltipRight)
	hovered := button.Hovered()
	bg := ui.Transparent
	fg := p.InkMuted
	if a.Overlays.NotifyMenuOpen || hovered {
		bg = p.CardHover
		fg = p.Ink
	}
	p.Hover(button.Background(bg)).TextColor(fg)
	reduced := a.ReduceMotion(c)
	button.Children(func() {
		kit.AnimatedIcon(c, "rail-notify-icon", icons.Bell, 17, fg, hovered, reduced)
		if unread > 0 {
			kit.StatusDot(c, 7, p.Accent, false).Absolute().Right(5).Top(5)
		}
	})
	button.OnClick(func() {
		open := !a.Overlays.NotifyMenuOpen
		a.CloseTransientPopovers()
		a.Overlays.NotifyMenuOpen = open
	})
}

func (a *view) railIconButton(c *ui.Context, key, label, tip string, icon *ui.SVG, active bool, p theme.Palette, onClick func()) {
	kit.IconButton(c, p, kit.IconButtonSpec{
		Key:              key,
		Icon:             icon,
		Label:            label,
		Tooltip:          tip,
		TooltipPlacement: kit.TooltipRight,
		AnimatedIcon:     true,
		Size:             32,
		IconSize:         17,
		Radius:           p.RBtn,
		Tone:             kit.IconToneMuted,
		Active:           active,
		OnClick:          onClick,
	})
}

// buildRailPluginPages 在活动栏主区渲染已启用插件贡献的独立页入口按钮（按 Order 排序，支持未读红点徽标与再次点击切回聊天）。
func (a *view) buildRailPluginPages(c *ui.Context, p theme.Palette, m locales.Messages) {
	if a.RT == nil || a.RT.Plugins == nil {
		return
	}
	pages := a.RT.Plugins.RailPages(m)
	if len(pages) == 0 {
		return
	}
	seen := make(map[string]struct{}, len(pages))
	for _, spec := range pages {
		pageID := spec.ID
		if pageID == "" {
			continue
		}
		if _, dup := seen[pageID]; dup {
			continue
		}
		seen[pageID] = struct{}{}

		label := spec.Title
		if label == "" {
			label = pageID
		}
		tip := spec.Tooltip
		if tip == "" {
			tip = label
		}
		ic := spec.Icon
		if ic == nil {
			ic = icons.Layers
		}
		active := !a.Settings.SettingsOpen && a.Overlays.ActivePluginRailPage == pageID
		btn := ui.ButtonBase(c.Key("rail-plugin-page-"+pageID)).Size(32, 32).Radius(p.RBtn).Center().
			Cursor(ui.CursorPointer).Label(label)
		theme.AttachTooltip(c, btn, tip, theme.TooltipRight)
		hovered := btn.Hovered()
		bg := ui.Transparent
		fg := p.InkMuted
		switch {
		case btn.Pressed():
			bg = p.Elevated
			fg = p.Ink
		case active || hovered:
			bg = p.CardHover
			fg = p.Ink
		}
		p.Hover(btn.Background(bg)).TextColor(fg)
		reduced := a.ReduceMotion(c)
		btn.Children(func() {
			kit.AnimatedIcon(c, "rail-plugin-icon-"+pageID, ic, 17, fg, hovered, reduced)
			if !active && spec.BadgeCount > 0 {
				buildRailBadgePill(c, "rail-plugin-badge-"+pageID, spec.BadgeCount, p)
			}
		})
		btn.OnClick(func() {
			if active {
				a.Overlays.CmdKOpen = false
				a.CloseTransientPopovers()
				a.LeavePluginRailPage()
				return
			}
			a.OpenPluginRailPage(pageID)
		})
	}
}

func (a *view) extensionsPendingBadgeCount() int {
	return a.AgentRuntime.PendingHooks.PendingCount()
}

func formatRailBadgeCount(n int) string {
	if n <= 0 {
		return ""
	}
	if n > 99 {
		return "99+"
	}
	return strconv.Itoa(n)
}

func buildRailBadgePill(c *ui.Context, key string, count int, p theme.Palette) {
	label := formatRailBadgeCount(count)
	if label == "" {
		return
	}
	ui.Box(c.Key(key)).Absolute().Right(1).Top(1).MinWidth(14).Height(14).Padding(0, 3).Radius(7).
		Background(p.Danger).Center().IgnoreInput(true).Children(func() {
		ui.Text(c, label).Font("monospace").FontSize(9).FontWeight(600).LineHeight(1).
			FontFeatures("tnum").TextColor(p.OnAccent).SingleLine()
	})
}
