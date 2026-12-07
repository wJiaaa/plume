// sidebar_session_menu.go 渲染项目排序菜单与会话右键/更多操作菜单。
package sessions

import (
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// buildProjectSortMenu 画「项目」标题右侧的列表排序与展开/收起菜单（对齐旧版 ListMenu.tsx）。
func (a *view) buildProjectSortMenu(p theme.Palette) {
	ui.Show(func() bool {
		_ = a.Signals.Watch(kit.DomainOverlays)
		_ = a.Signals.Watch(kit.DomainSidebar)
		return a.SessionList.ProjectSortMenuOpen
	}, func() {
		m := locales.In(ui.Current().Locale())
		curMode := a.Prefs.ResolvedProjectSortMode()
		allCollapsed := len(a.Projects) > 0
		for _, proj := range a.Projects {
			if !a.isSectionCollapsed(state.ProjectKeyPrefix + proj.ID) {
				allCollapsed = false
				break
			}
		}
		closeMenu := func() {
			a.SessionList.ProjectSortMenuOpen = false
			a.Signals.Notify(kit.DomainOverlays, kit.DomainSidebar)
		}
		kit.Popover(p, kit.PopoverSpec{
			Key:       "project-sort-menu",
			Anchor:    a.SessionList.ProjectSortBtnHandle,
			Placement: kit.PopoverBottom,
			Align:     kit.PopoverAlignEnd,
			Width:     kit.PopoverWidthCompact,
			Role:      ui.RoleMenu,
			Label:     m.ProjectSortMenuLabel(),
			OnClose:   closeMenu,
			Body: func(_ ui.Element) {
				kit.PopoverMenuSectionLabel("psort-label", m.ProjectSortBy(), 4, p)
				sortOpts := []struct {
					mode  string
					label string
					icon  *ui.SVG
				}{
					{"manual", m.ProjectSortManual(), icons.GripVertical},
					{"updated", m.ProjectSortUpdated(), icons.Clock},
					{"created", m.ProjectSortCreated(), icons.CalendarPlus},
				}
				for _, opt := range sortOpts {
					mode := opt.mode
					kit.PopoverMenuItem(p, kit.PopoverMenuItemSpec{
						Key:      "psort-" + mode,
						Icon:     opt.icon,
						IconSize: 14,
						Title:    opt.label,
						Selected: curMode == mode,
						OnClick: func() {
							closeMenu()
							if a.host.SetGlobalProjectSortMode != nil {
								a.host.SetGlobalProjectSortMode(mode)
							}
						},
					})
				}
				if len(a.Projects) > 0 {
					kit.PopoverMenuSeparator(p)
					foldKey, foldIcon, foldTitle, nextCollapsed := "psort-collapse-all", icons.ChevronsDownUp, m.ProjectCollapseAll(), true
					if allCollapsed {
						foldKey, foldIcon, foldTitle, nextCollapsed = "psort-expand-all", icons.ChevronsUpDown, m.ProjectExpandAll(), false
					}
					kit.PopoverMenuItem(p, kit.PopoverMenuItemSpec{
						Key:      foldKey,
						Icon:     foldIcon,
						IconSize: 14,
						Title:    foldTitle,
						OnClick: func() {
							closeMenu()
							if a.host.SetAllProjectsCollapsed != nil {
								a.host.SetAllProjectsCollapsed(nextCollapsed)
							}
						},
					})
				}
			},
		})
	})
}

type sessionMenuRenderKey struct {
	menu *state.SessionMenuState
	mode string
}

// buildSessionMenu 画对齐旧 Plume SessionMenu.tsx + Popover.tsx 的 190px 动作菜单。
func (a *view) buildSessionMenu(p theme.Palette) {
	ui.DynamicOn(func() sessionMenuRenderKey {
		_ = a.Signals.Watch(kit.DomainOverlays)
		_ = a.Signals.Watch(kit.DomainSidebar)
		menu := a.SessionList.Menu
		if menu == nil {
			return sessionMenuRenderKey{}
		}
		return sessionMenuRenderKey{menu: menu, mode: menu.Mode}
	}, func(k sessionMenuRenderKey) {
		if k.menu == nil {
			return
		}
		a.renderActiveSessionMenu(k.menu, p)
	})
}

func (a *view) renderActiveSessionMenu(menu *state.SessionMenuState, p theme.Palette) {
	summary, ok := a.FindSession(menu.SessionID)
	if !ok {
		a.CloseSessionMenu()
		return
	}
	c := ui.Current()
	m := locales.In(c.Locale())
	popoutPaneID := a.WindowPopoutPaneID()
	closeMenu := func() {
		a.CloseSessionMenu()
		a.Signals.Notify(kit.DomainOverlays, kit.DomainSidebar)
	}

	var (
		openInRowHovered bool
		submenuHovered   bool
		cancelLeave      func()
	)
	stopLeaveTimer := func() {
		if cancelLeave != nil {
			cancelLeave()
			cancelLeave = nil
		}
	}
	ui.OnCleanup(stopLeaveTimer)

	scheduleSubmenuLeave := func() {
		if !menu.OpenInSubmenu || openInRowHovered || submenuHovered {
			return
		}
		stopLeaveTimer()
		menu.OpenInLeaveAt = c.Now()
		cancelLeave = c.After(sessionSubmenuLeaveDelay, func() {
			cancelLeave = nil
			if a.SessionList.Menu != menu || openInRowHovered || submenuHovered {
				return
			}
			menu.OpenInSubmenu = false
			menu.OpenInLeaveAt = time.Time{}
			menu.OpenInPointerInside = false
			a.Signals.Notify(kit.DomainOverlays)
		})
	}

	menuLabel := m.SessionMenuLabel()
	if menu.Mode == "projects" {
		menuLabel = m.SessionMoveTargetLabel()
	}
	spec := kit.PopoverSpec{
		Key:       "session-menu-" + summary.ID,
		Placement: kit.PopoverRight,
		Align:     kit.PopoverAlignStart,
		Width:     SessionMenuWidth,
		Role:      ui.RoleMenu,
		Label:     menuLabel,
		OnClose:   closeMenu,
	}
	switch {
	case menu.FromPoint:
		spec.FromPoint = true
		spec.Point = menu.Point
		spec.Placement = kit.PopoverBottom
	case menu.BelowAnchor:
		anchorHandle := a.ChatTitleMenuHandle
		colHandle := a.ChatPaneHandle
		if cp := state.AnchorPane(a.App); cp != nil && cp.IsPopout() {
			anchorHandle = cp.TitleMenuHandle
			colHandle = cp.PaneHandle
		} else if a.Composer.Panes.IsSplit() {
			if cp := a.Composer.Panes.PaneForSession(menu.SessionID); cp != nil {
				anchorHandle = cp.TitleMenuHandle
				colHandle = cp.PaneHandle
			}
		}
		spec.Anchor = anchorHandle
		spec.Column = colHandle
		spec.Placement = kit.PopoverBottom
		spec.HandleEscape = true
		spec.OnCard = func(card ui.Element) {
			card.OverlayShortcut(0, ui.KeyEscape, func() {
				closeMenu()
				if anchorHandle != (ui.Element{}) {
					anchorHandle.Focus()
				}
			})
		}
	default:
		spec.Anchor = a.SessionMenuAnchorHandle
	}

	rowRadius := kit.PopoverRowRadius(p)
	isRunning := a.hasRunningSessionOrSubsessions(summary.ID)
	var mainPluginItems, openInPluginItems []stateplugins.SidebarMenuItem
	if a.RT != nil && a.RT.Plugins != nil {
		req := SidebarSessionReq(a.App, summary, menu.BelowAnchor)
		for _, item := range a.RT.Plugins.SidebarMenuItems(req, m) {
			if item.Placement == stateplugins.SidebarMenuOpenIn {
				openInPluginItems = append(openInPluginItems, item)
			} else {
				mainPluginItems = append(mainPluginItems, item)
			}
		}
	}

	spec.Body = func(_ ui.Element) {
		if menu.Mode == "projects" {
			a.buildSessionMenuProjectsPage(menu, summary, p)
			return
		}
		if !summary.Archived {
			pinIcon, pinLabel := icons.Pin, m.SessionMenuPin()
			if summary.Pinned {
				pinIcon, pinLabel = icons.PinOff, m.SessionMenuUnpin()
			}
			a.sessionMenuItem("smenu-pin", pinIcon, pinLabel, false, rowRadius, p, func() {
				closeMenu()
				a.setSessionPinned(summary.ID, !summary.Pinned)
			})
		}
		a.sessionMenuItem("smenu-rename", icons.Pencil, m.SessionMenuRename(), false, rowRadius, p, func() {
			a.openSessionRenameFor(summary, popoutPaneID)
		})
		archiveIcon, archiveLabel := icons.Archive, m.SessionMenuArchive()
		if summary.Archived {
			archiveIcon, archiveLabel = icons.ArchiveRestore, m.SettingsArchivedRestore()
		}
		a.sessionMenuItem("smenu-archive", archiveIcon, archiveLabel, false, rowRadius, p, func() {
			closeMenu()
			a.setSessionArchived(summary.ID, !summary.Archived)
		})
		if !summary.Archived {
			readIcon, readLabel := icons.Mail, m.SessionMenuMarkUnread()
			if summary.Unread {
				readIcon, readLabel = icons.MailOpen, m.SessionMenuMarkRead()
			}
			a.sessionMenuItem("smenu-unread", readIcon, readLabel, false, rowRadius, p, func() {
				closeMenu()
				a.setSessionUnreadWithToast(summary.ID, !summary.Unread, true)
			})
		}

		kit.PopoverMenuSeparator(p)
		kit.PopoverMenuItem(p, kit.PopoverMenuItemSpec{
			Key:      "smenu-project",
			Icon:     icons.Folder,
			IconSize: 13,
			Title:    m.SessionMenuProject(),
			Disabled: isRunning,
			OnClick: func() {
				stopLeaveTimer()
				menu.Mode = "projects"
				menu.OpenInSubmenu = false
				a.Signals.Notify(kit.DomainOverlays)
			},
		})
		openInBtn := kit.PopoverMenuItem(p, kit.PopoverMenuItemSpec{
			Key:           "smenu-open-in",
			Icon:          icons.ExternalLink,
			IconSize:      13,
			Title:         m.SessionMenuOpenIn(),
			Active:        menu.OpenInSubmenu,
			TrailingIcon:  icons.Chevron,
			TrailingSize:  13,
			TrailingColor: p.InkFaint,
			Ref:           &menu.OpenInAnchorHandle,
			OnClick: func() {
				stopLeaveTimer()
				menu.OpenInSubmenu = true
				menu.OpenInLeaveAt = time.Time{}
				menu.OpenInPointerInside = openInRowHovered
				a.Signals.Notify(kit.DomainOverlays)
			},
		})
		openInBtn.OnHover(func(in bool) {
			openInRowHovered = in
			menu.OpenInRowWasHovered = in
			if in {
				stopLeaveTimer()
				menu.OpenInPointerInside = true
				menu.OpenInLeaveAt = time.Time{}
				if !menu.OpenInSubmenu {
					menu.OpenInSubmenu = true
					a.Signals.Notify(kit.DomainOverlays)
				}
				return
			}
			scheduleSubmenuLeave()
		})
		if len(mainPluginItems) > 0 {
			kit.PopoverMenuSeparator(p)
			a.renderSidebarPluginMenuItems(p, "smenu-main-plugin", mainPluginItems)
		}

		kit.PopoverMenuSeparator(p)
		if cwd := a.SessionCWD(summary.ID); cwd != "" {
			dir := cwd
			a.sessionMenuItem("smenu-reveal-cwd", icons.CornerUpRight, m.SettingsRevealInFinder(), false, rowRadius, p, func() {
				closeMenu()
				mygo.Shell.ShowItemInFolder(dir)
			})
			a.sessionMenuItem("smenu-copy-cwd", icons.Copy, m.SessionMenuCopyCWD(), false, rowRadius, p, func() {
				c.WriteClipboard(dir)
				closeMenu()
				a.PushToast(ui.Toast{Title: m.SessionMenuCopiedCWDToast(), Type: "success"})
			})
		}
		a.sessionMenuItem("smenu-export-db", icons.FileDown, m.SessionMenuExportSQLite(), false, rowRadius, p, func() {
			closeMenu()
			if a.host.ExportSessionSQLite != nil {
				a.host.ExportSessionSQLite(summary.ID)
			}
		})
		a.sessionMenuItem("smenu-export-md", icons.FileDown, m.SessionMenuExportMarkdown(), false, rowRadius, p, func() {
			closeMenu()
			if a.host.ExportSessionMarkdown != nil {
				a.host.ExportSessionMarkdown(summary.ID)
			}
		})
		a.sessionMenuItem("smenu-view-trace", icons.History, m.SessionMenuViewTrace(), false, rowRadius, p, func() {
			closeMenu()
			if a.host.OpenTracePanel != nil {
				a.host.OpenTracePanel(summary.ID)
				if popoutPaneID != "" {
					if a.RT != nil && a.RT.HasDispatch() {
						a.RT.Dispatch(func() {})
					}
					if a.Host.FocusMainWindow != nil {
						a.Host.FocusMainWindow()
					}
				}
			}
		})
		a.sessionMenuItem("smenu-copy-id", icons.Copy, m.SessionMenuCopyID(), false, rowRadius, p, func() {
			c.WriteClipboard(summary.ID)
			closeMenu()
			a.PushToast(ui.Toast{Title: m.SessionMenuCopiedIDToast(), Type: "success"})
		})

		kit.PopoverMenuSeparator(p)
		a.sessionMenuItem("smenu-delete", icons.Trash2, m.CommonDelete(), true, rowRadius, p, func() {
			a.openSessionDeleteConfirmFor(summary, popoutPaneID)
		})
	}
	kit.Popover(p, spec)

	ui.Show(func() bool {
		_ = a.Signals.Watch(kit.DomainOverlays)
		return a.SessionList.Menu == menu && menu.Mode == "" && menu.OpenInSubmenu
	}, func() {
		a.buildSessionOpenInSubmenu(menu, summary, openInPluginItems, func(in bool) {
			submenuHovered = in
			if in {
				stopLeaveTimer()
				menu.OpenInPointerInside = true
				menu.OpenInLeaveAt = time.Time{}
				return
			}
			scheduleSubmenuLeave()
		}, p)
	})
}

func (a *view) sessionMenuItem(key string, icon *ui.SVG, label string, danger bool, _ float32, p theme.Palette, onClick func()) {
	kit.PopoverMenuItem(p, kit.PopoverMenuItemSpec{
		Key:      key,
		Icon:     icon,
		IconSize: 13,
		Title:    label,
		Danger:   danger,
		OnClick:  onClick,
	})
}
