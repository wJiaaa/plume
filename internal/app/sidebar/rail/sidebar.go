// sidebar.go 负责侧栏顶部「新对话」行、左下角底栏（设置、通知、换肤工坊与更新）与双导航编辑态动作控件渲染。
package rail

import (
	"fmt"
	"math"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	sidebarext "plume/internal/app/sidebar/extensions"
	"plume/internal/app/sidebar/projects"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// newChatRow 渲染侧栏顶部柔和轻底「新对话」主操作行，对齐极简工作台胶囊按钮风格。
func (a *view) newChatRow(p theme.Palette) {
	m := locales.In(ui.Current().Locale())
	reduced := p.Reduced || a.ReduceMotion()
	baseBg := p.Ink.Alpha(theme.Lerp(0.045, 0.06, p.DarkMix))
	hoverBg := p.Ink.Alpha(theme.Lerp(0.08, 0.11, p.DarkMix))

	chargeSig := ui.NewSignal[float32](0)
	var row ui.Element
	row = ui.ButtonBase().Key("btn-new-chat").Group().Style(
		s.Width(s.Fill), s.Height(32), s.Padding(0, 10), s.Radius(p.RBtn),
		s.Cursor(s.CursorPointer), s.Background(baseBg), s.TextColor(p.Ink),
		s.Hover(s.Background(hoverBg)), s.Pressed(s.Background(p.Elevated)),
		theme.HoverAttr(p.Animating),
	).Label(m.MenuNewChat())
	theme.AttachTooltip(row, m.SidebarNewChatTooltip(kit.ShortcutLabel("N")), theme.TooltipBottom)
	theme.ApplyPressMotion(row, reduced)
	row.DrawOver(func(painter *ui.Painter, r ui.Rect) {
		if prog := chargeSig.Peek(); prog > 0.01 {
			drawLongPressRingOverlay(painter, r, p.RBtn, prog, p.Accent)
		}
	})
	row.Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
			kit.AnimatedIconGroup("btn-new-chat-plus", icons.Plus, 15, p.Ink, reduced)
			ui.Text(m.MenuNewChat()).Style(s.FontSize(13.5), s.FontWeight(theme.WeightMedium), s.TextColor(p.Ink), s.SingleLine(true))
		})
	})

	consumeGesture := a.bindNavItemGesture(row, navGestureSpec{
		Slot:         state.SidebarNavSlotShortcutList,
		ItemID:       shortcutLongPressNewChat,
		Host:         func() ui.Element { return row },
		Charge:       chargeSig,
		OnRightClick: func(pt ui.Point) { a.openShortcutContextMenuAt(pt, "", "") },
		OnLongPress:  func() { a.openUnifiedNavCustomizer(false) },
	})
	row.OnClick(func() {
		if consumeGesture() {
			return
		}
		a.SessionList.Shortcuts.ExitAllEditModes()
		a.LeavePluginRailPage()
		a.AgentRuntime.LeaveExtensions()
		sidebarext.SyncRailNavState(&a.AgentRuntime.SidebarNav)
		a.openLooseNewChat()
		if winW := ui.Current().Size().Peek().Width; winW > 0 && winW < kit.CompactWindowWidth {
			a.SidebarOpen = false
		}
		a.Signals.Notify(kit.DomainSidebar, kit.DomainOverlays, kit.DomainLayout)
	})
}

// openLooseNewChat 清空先前选中的项目并打开无项目自由新对话。
func (a *view) openLooseNewChat() {
	if a.Prefs.SelectedProjectID != "" && a.host.Projects != nil {
		projects.SelectWorkspaceProject(a.App, a.host.Projects, "")
		return
	}
	if a.Prefs.SelectedProjectID != "" {
		a.Prefs.SelectedProjectID = ""
		a.SavePreferences()
	}
	if a.host.OpenSession != nil {
		a.host.OpenSession("")
	}
}

// settingsFooterRow 渲染固定置底在侧栏左下角的「设置」主行与右侧轻量工具按钮（更新、换肤工坊悬停快切与通知中心）。
func (a *view) settingsFooterRow(p theme.Palette, keyPrefix string) {
	m := locales.In(ui.Current().Locale())
	reduced := p.Reduced || a.ReduceMotion()
	ui.Row().Key(keyPrefix+"sidebar-footer-row").Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(4)).Children(func() {
		isActive := func() bool {
			_ = a.Signals.Watch(kit.DomainOverlays)
			_ = a.Signals.Watch(kit.DomainSettings)
			return a.Settings.SettingsOpen
		}
		row := ui.ButtonBase().Key(keyPrefix+"btn-settings").Group().Style(
			s.Grow(1), s.MinWidth(0), s.Height(32), s.Padding(0, 10), s.Radius(p.RBtn), s.Cursor(s.CursorPointer),
			s.Background(func() s.Color {
				if isActive() {
					return p.CardHover
				}
				return s.Transparent
			}),
			s.TextColor(func() s.Color {
				if isActive() {
					return p.Ink
				}
				return p.InkMuted
			}),
			s.Hover(s.Background(p.CardHover), s.TextColor(p.Ink)),
			s.Pressed(s.Background(p.Elevated), s.TextColor(p.Ink)),
			theme.HoverAttr(p.Animating),
		).Label(m.SettingsTitle())
		theme.AttachTooltip(row, m.RailSettingsTooltip(kit.ShortcutLabel(",")), theme.TooltipRight)
		theme.ApplyPressMotion(row, reduced)
		row.Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Box().Style(
					s.NoShrink(true),
					s.TextColor(func() s.Color {
						if isActive() {
							return p.Ink
						}
						return p.Icon
					}),
					s.GroupHover(s.TextColor(p.Ink)), s.GroupPressed(s.TextColor(p.Ink)),
				).Children(func() { kit.AnimatedIconGroup(keyPrefix+"btn-settings-cog", icons.Settings, 15.5, s.Color{}, reduced) })
				ui.Text(m.SettingsTitle()).Style(s.FontSize(13.5), s.FontWeight(theme.WeightRegular), s.SingleLine(true))
			})
		})
		row.OnClick(func() {
			a.CloseTransientPopovers()
			a.Overlays.CmdKOpen = false
			a.SkinStudio.DialogOpen = false
			a.Settings.SettingsOpen = true
			a.Signals.Notify(kit.DomainOverlays, kit.DomainSettings, kit.DomainSidebar)
		})

		ui.Show(func() bool {
			_ = a.Signals.Watch(kit.DomainOverlays)
			_ = a.Signals.Watch(kit.DomainSidebar)
			return a.host.HasUpdateIndicator != nil && a.host.HasUpdateIndicator()
		}, func() { a.buildFooterUpdateButton(p, keyPrefix) })
		a.buildFooterNotifyButton(p, keyPrefix)
		a.buildFooterSkinButton(p, keyPrefix)
	})
}

func (a *view) buildFooterUpdateButton(p theme.Palette, keyPrefix string) {
	m := locales.In(ui.Current().Locale())
	reduced := p.Reduced || a.ReduceMotion()
	col, tip := p.Accent, m.SettingsAboutStatusAvailable(a.Host.Upd.Version)
	ratioPct := func() int {
		if a.host.UpdateProgressRatio == nil {
			return 0
		}
		return int(math.Round(float64(a.host.UpdateProgressRatio() * 100)))
	}
	switch a.Host.Upd.Status {
	case state.UpdateDownloading:
		tip = m.SettingsAboutStatusDownloading(a.Host.Upd.Version, ratioPct())
	case state.UpdatePaused:
		col = p.Warning
		tip = fmt.Sprintf("更新 v%s 已暂停（%d%%）", a.Host.Upd.Version, ratioPct())
	case state.UpdateReady:
		col = p.Ok
		tip = m.RailUpdateReadyTooltip(a.Host.Upd.Version)
	}
	btn := ui.ButtonBase().Key(keyPrefix+"footer-update").Group().Style(
		s.Width(28), s.Height(28), s.Radius(14), s.Justify(s.Center), s.Align(s.Center), s.NoShrink(true),
		s.Cursor(s.CursorPointer), s.Background(col.Alpha(0.14)), s.BorderWidth(1), s.BorderColor(col.Alpha(0.42)),
		s.Hover(s.Background(col.Alpha(0.24))), theme.HoverAttr(p.Animating),
	).Label(m.RailUpdateLabel())
	theme.AttachTooltip(btn, tip, theme.TooltipTop)
	theme.ApplyPressMotion(btn, reduced)
	btn.Children(func() { kit.AnimatedIconGroup(keyPrefix+"footer-update-icon", icons.Download, 13.5, col, reduced) })
	btn.OnClick(func() {
		a.CloseTransientPopovers()
		a.Overlays.CmdKOpen = false
		if a.host.OpenUpdateDialog != nil {
			a.host.OpenUpdateDialog()
			a.Signals.Notify(kit.DomainOverlays)
			return
		}
		a.Settings.SettingsSection = state.SecAbout
		a.Settings.SettingsOpen = true
		a.Signals.Notify(kit.DomainOverlays, kit.DomainSettings)
	})
}

func (a *view) buildFooterIconButton(p theme.Palette, key, label string, activeFn func() bool, ref *ui.Element) ui.Element {
	return ui.ButtonBase().Key(key).Group().Style(
		s.Width(30), s.Height(30), s.Radius(p.RBtn), s.Justify(s.Center), s.Align(s.Center), s.NoShrink(true),
		s.Cursor(s.CursorPointer),
		s.Background(func() s.Color {
			if activeFn() {
				return p.CardHover
			}
			return s.Transparent
		}),
		s.TextColor(func() s.Color {
			if activeFn() {
				return p.Ink
			}
			return p.Icon
		}),
		s.Hover(s.Background(p.CardHover), s.TextColor(p.Ink)),
		s.Pressed(s.Background(p.Elevated), s.TextColor(p.Ink)),
		theme.HoverAttr(p.Animating),
	).Label(label).Ref(ref)
}

func (a *view) buildFooterSkinButton(p theme.Palette, keyPrefix string) {
	m := locales.In(ui.Current().Locale())
	reduced := p.Reduced || a.ReduceMotion()
	skinBtn := a.buildFooterIconButton(p, keyPrefix+"footer-skin-studio", m.SkinStudioTitle(), func() bool {
		_ = a.Signals.Watch(kit.DomainOverlays)
		return a.SkinStudio.DialogOpen || a.SkinStudio.QuickPopoverOpen
	}, &a.SkinStudio.RailBtnHandle)
	theme.ApplyPressMotion(skinBtn, reduced)
	skinBtn.Children(func() {
		kit.AnimatedIconGroup(keyPrefix+"footer-skin-studio-anim", icons.Palette, 15.5, s.Color{}, reduced)
	})
	skinBtn.OnHover(func(in bool) {
		a.SkinStudio.RailHovered = in
		a.Signals.Notify(kit.DomainOverlays)
	})
	skinBtn.OnPress(func(down bool) {
		if down {
			a.SkinStudio.RailHovered = false
			a.Signals.Notify(kit.DomainOverlays)
		}
	})
	skinBtn.OnClick(func() {
		if a.host.OpenSkinStudio != nil {
			a.host.OpenSkinStudio()
		}
	})
}

func (a *view) buildFooterNotifyButton(p theme.Palette, keyPrefix string) {
	m := locales.In(ui.Current().Locale())
	reduced := p.Reduced || a.ReduceMotion()
	unreadFn := func() int {
		_ = a.Signals.Watch(kit.DomainOverlays)
		if a.host.UnreadNotificationCount != nil {
			return a.host.UnreadNotificationCount()
		}
		return 0
	}
	tip := m.RailNotifications()
	if a.host.UnreadNotificationCount != nil {
		if n := a.host.UnreadNotificationCount(); n > 0 {
			tip = m.RailNotificationsUnread(n)
		}
	}
	button := a.buildFooterIconButton(p, keyPrefix+"footer-notify", m.RailNotifications(), func() bool {
		_ = a.Signals.Watch(kit.DomainOverlays)
		return a.Overlays.NotifyMenuOpen
	}, &a.Overlays.NotifyBtnHandle)
	theme.AttachTooltip(button, tip, theme.TooltipTop)
	theme.ApplyPressMotion(button, reduced)
	button.Children(func() {
		kit.AnimatedIconGroup(keyPrefix+"footer-notify-icon", icons.Bell, 15.5, s.Color{}, reduced)
		ui.Show(func() bool { return unreadFn() > 0 }, func() {
			kit.StatusDot(7, p.Accent, false).Style(s.Position(s.Absolute), s.Right(4), s.Top(4))
		})
	})
	button.OnClick(func() {
		a.toggleDebouncedOverlay(&a.Overlays.NotifyMenuOpen, &a.Overlays.NotifyClosedAt, nil)
	})
}
