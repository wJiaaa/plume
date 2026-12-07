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
			drawLongPressChargeOverlay(painter, r, prog, p.Accent)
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
		OnLongPress:  func() { a.enterShortcutsEditMode(true) },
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

func buildNavEditDoneButton(key, label string, height, radius, bgAlpha float32, p theme.Palette, reduced bool, onClick func()) {
	doneBtn := ui.ButtonBase().Key(key).Style(
		s.Height(height), s.Padding(0, 9), s.Radius(radius), s.Justify(s.Center), s.Align(s.Center),
		s.NoShrink(true), s.Cursor(s.CursorPointer),
		s.Background(p.Ink.Alpha(bgAlpha)), s.TextColor(p.InkMuted),
		s.Hover(s.Background(p.CardHover), s.TextColor(p.Ink)),
		s.Pressed(s.Background(p.Elevated), s.TextColor(p.Ink)), theme.HoverAttr(p.Animating),
	).Label(label)
	theme.ApplyPressMotion(doneBtn, reduced)
	doneBtn.Children(func() { ui.Text("完成").Style(s.FontSize(12), s.FontWeight(theme.WeightMedium), s.SingleLine(true)) })
	doneBtn.OnClick(onClick)
}

// buildTopNavEditControls 在顶部横向胶囊栏末尾原地平滑滑出/收回专属虚线「+」与「完成」按钮，绝不牵动下方快捷列表。
func (a *view) buildTopNavEditControls(p theme.Palette, keyPrefix string, activeEditFn func() bool, editP ui.Reader[float32], reduced bool) {
	st := &a.SessionList.Shortcuts
	alphaFn := func() float32 {
		ep := editP.Get()
		if !activeEditFn() {
			return clamp01((ep - 0.35) / 0.65)
		}
		return ep
	}
	ui.Show(func() bool { return alphaFn() > 0.01 }, func() {
		wrap := ui.Row().Key(keyPrefix+"topnav-edit-ctrl").Style(
			s.Height(topNavItemHeight), s.Gap(topNavEditGap), s.Align(s.Center), s.NoShrink(true), s.Overflow(s.Clip),
			s.Width(func() s.Length { return s.Px(78 * editP.Get()) }),
			ui.LiveOpacity(alphaFn),
			ui.LivePose(func() s.Transform {
				ep := editP.Get()
				if ep >= 0.995 {
					return s.Transform{}
				}
				return s.Transform{X: -6 * (1 - ep), Scale: 0.92 + 0.08*ep}
			}),
		).IgnoreInput(func() bool { return !activeEditFn() })

		wrap.Children(func() {
			radius := topNavItemHeight / 2
			idleStroke, hotStroke := p.Ink.Alpha(theme.Lerp(0.22, 0.30, p.DarkMix)), p.Ink.Alpha(theme.Lerp(0.36, 0.46, p.DarkMix))
			openState := func() bool { _ = a.Signals.Watch(kit.DomainOverlays); return activeEditFn() && st.TopNavPickerOpen }
			addBtn := ui.ButtonBase().Key(keyPrefix+"btn-topnav-add").Group().Style(
				s.Width(topNavItemHeight), s.Height(topNavItemHeight), s.Radius(radius),
				s.Justify(s.Center), s.Align(s.Center), s.NoShrink(true), s.Cursor(s.CursorPointer),
				s.Background(func() s.Color {
					if openState() {
						return p.CardHover
					}
					return s.Transparent
				}),
				s.TextColor(func() s.Color {
					if openState() {
						return p.Ink
					}
					return p.InkMuted
				}),
				s.Hover(s.Background(p.Ink.Alpha(theme.Lerp(0.05, 0.08, p.DarkMix))), s.TextColor(p.Ink)),
				s.Pressed(s.Background(p.Elevated), s.TextColor(p.Ink)), theme.HoverAttr(p.Animating),
			).Label("自定义顶部导航")
			theme.AttachTooltip(addBtn, "添加或管理顶部导航", theme.TooltipBottom)
			theme.ApplyPressMotion(addBtn, reduced)
			addBtn.Draw(func(painter *ui.Painter, r ui.Rect) {
				if r.W > 2 && r.H > 2 {
					col := idleStroke
					if st.TopNavPickerOpen {
						col = hotStroke
					}
					painter.StrokePath(dashedRoundedRectPath(r, radius), 1, col)
				}
			})
			addBtn.Children(func() { kit.AnimatedIconGroup(keyPrefix+"btn-topnav-plus", icons.Plus, 14, s.Color{}, reduced) })
			addBtn.OnClick(a.toggleTopNavPicker)

			buildNavEditDoneButton(keyPrefix+"btn-topnav-done", "完成顶部导航自定义", 26, 13, theme.Lerp(0.06, 0.10, p.DarkMix), p, reduced, a.exitTopNavEditMode)
		})
	})
}

// buildShortcutEditHeaderSlot 渲染固定位于全部快捷项正上方的圆角虚线「+ 添加功能」槽与「完成」收起钮。
func (a *view) buildShortcutEditHeaderSlot(p theme.Palette, keyPrefix string, activeEditFn func() bool, reduced bool) {
	st := &a.SessionList.Shortcuts
	idleStroke, hotStroke := p.Ink.Alpha(theme.Lerp(0.18, 0.24, p.DarkMix)), p.Ink.Alpha(theme.Lerp(0.32, 0.42, p.DarkMix))
	openState := func() bool { _ = a.Signals.Watch(kit.DomainOverlays); return activeEditFn() && st.PickerOpen }

	ui.Row().Key(keyPrefix+"shortcuts-edit-bar").Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() {
		btn := ui.ButtonBase().Key(keyPrefix+"btn-customize-shortcuts").Group().Style(
			s.Grow(1), s.MinWidth(0), s.Height(28), s.Padding(0, 10), s.Radius(p.RBtn),
			s.Justify(s.Center), s.Align(s.Center), s.Cursor(s.CursorPointer),
			s.Background(func() s.Color {
				if openState() {
					return p.CardHover
				}
				return s.Transparent
			}),
			s.TextColor(func() s.Color {
				if openState() {
					return p.Ink
				}
				return p.InkMuted
			}),
			s.Hover(s.Background(p.Ink.Alpha(theme.Lerp(0.04, 0.07, p.DarkMix))), s.TextColor(p.Ink)),
			s.Pressed(s.Background(p.Elevated), s.TextColor(p.Ink)), theme.HoverAttr(p.Animating),
		).Label("自定义侧栏功能")
		theme.ApplyPressMotion(btn, reduced)
		btn.Draw(func(painter *ui.Painter, r ui.Rect) {
			if r.W > 2 && r.H > 2 {
				col := idleStroke
				if st.PickerOpen {
					col = hotStroke
				}
				painter.StrokePath(dashedRoundedRectPath(r, p.RBtn), 1, col)
			}
		})
		btn.Children(func() {
			ui.Row().Style(s.Gap(5), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
				kit.AnimatedIconGroup(keyPrefix+"btn-customize-plus", icons.Plus, 13.5, s.Color{}, reduced)
				ui.Text("添加功能").Style(s.FontSize(12), s.FontWeight(theme.WeightMedium), s.SingleLine(true))
			})
		})
		btn.OnClick(a.toggleShortcutsPicker)

		buildNavEditDoneButton(keyPrefix+"btn-customize-done", "完成自定义", 28, p.RBtn, theme.Lerp(0.05, 0.08, p.DarkMix), p, reduced, a.exitShortcutsEditMode)
	})
}
