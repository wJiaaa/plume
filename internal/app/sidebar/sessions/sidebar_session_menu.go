// sidebar_session_menu.go 渲染项目排序菜单与会话右键/更多操作菜单。
package sessions

import (
	"plume/internal/app/state"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// buildProjectSortMenu 画「项目」标题右侧的列表排序与展开/收起菜单（对齐旧版 ListMenu.tsx）。
func (a *view) buildProjectSortMenu(c *ui.Context, p theme.Palette) {
	if !a.SessionList.ProjectSortMenuOpen {
		return
	}
	m := locales.In(c.Locale())
	curMode := a.Prefs.ResolvedProjectSortMode()
	allCollapsed := len(a.Projects) > 0
	for _, proj := range a.Projects {
		if !a.isSectionCollapsed(state.ProjectKeyPrefix + proj.ID) {
			allCollapsed = false
			break
		}
	}
	kit.Popover(c, p, kit.PopoverSpec{
		Key:          "project-sort-menu",
		AnchorHandle: a.SessionList.ProjectSortBtnHandle,
		Placement:    kit.PopoverBottom,
		Align:        kit.PopoverAlignEnd,
		Width:        kit.PopoverWidthCompact,
		Role:         ui.RoleMenu,
		Label:        m.ProjectSortMenuLabel(),
		OnClose:      func() { a.SessionList.ProjectSortMenuOpen = false },
		Body: func(_ ui.Element) {
			kit.PopoverMenuSectionLabel(c, "psort-label", m.ProjectSortBy(), 4, p)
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
				kit.PopoverMenuItem(c, p, kit.PopoverMenuItemSpec{
					Key:      "psort-" + mode,
					Icon:     opt.icon,
					IconSize: 14,
					Title:    opt.label,
					Selected: curMode == mode,
					OnClick: func() {
						a.SessionList.ProjectSortMenuOpen = false
						a.Bus.SetGlobalProjectSortMode(mode)
					},
				})
			}
			if len(a.Projects) > 0 {
				kit.PopoverMenuSeparator(c, p)
				foldKey := "psort-collapse-all"
				foldIcon := icons.ChevronsDownUp
				foldTitle := m.ProjectCollapseAll()
				nextCollapsed := true
				if allCollapsed {
					foldKey = "psort-expand-all"
					foldIcon = icons.ChevronsUpDown
					foldTitle = m.ProjectExpandAll()
					nextCollapsed = false
				}
				kit.PopoverMenuItem(c, p, kit.PopoverMenuItemSpec{
					Key:      foldKey,
					Icon:     foldIcon,
					IconSize: 14,
					Title:    foldTitle,
					OnClick: func() {
						a.SessionList.ProjectSortMenuOpen = false
						a.Bus.SetAllProjectsCollapsed(nextCollapsed)
					},
				})
			}
		},
	})
}

// buildSessionMenu 画对齐旧 Plume SessionMenu.tsx + Popover.tsx 的 190px 动作菜单。
func (a *view) buildSessionMenu(c *ui.Context, p theme.Palette) {
	menu := a.SessionList.Menu
	if menu == nil {
		return
	}
	summary, ok := a.FindSession(menu.SessionID)
	if !ok {
		a.CloseSessionMenu()
		return
	}
	m := locales.In(c.Locale())
	popoutPaneID := ""
	if a.RenderPopout != nil {
		popoutPaneID = a.RenderPopout.EnsurePane().ID
	}

	if menu.Mode != "" {
		menu.OpenInSubmenu = false
		menu.OpenInLeaveAt = time.Time{}
		menu.OpenInPointerInside = false
		menu.OpenInRowWasHovered = false
	} else if menu.OpenInSubmenu && !menu.OpenInLeaveAt.IsZero() && c.Now().Sub(menu.OpenInLeaveAt) >= sessionSubmenuLeaveDelay {
		menu.OpenInSubmenu = false
		menu.OpenInLeaveAt = time.Time{}
		menu.OpenInPointerInside = false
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
		OnClose:   func() { a.CloseSessionMenu() },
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
		} else if a.Panes.IsSplit() {
			if cp := a.Panes.PaneForSession(menu.SessionID); cp != nil {
				anchorHandle = cp.TitleMenuHandle
				colHandle = cp.PaneHandle
			}
		}
		spec.AnchorHandle = anchorHandle
		spec.ColumnHandle = colHandle
		spec.Placement = kit.PopoverBottom
		spec.HandleEscape = true
		spec.OnCard = func(card ui.Element) {
			if card.OverlayShortcut(0, ui.KeyEscape) {
				a.CloseSessionMenu()
				anchorHandle.Focus(c)
			}
		}
	default:
		spec.AnchorHandle = a.SessionMenuAnchorHandle
	}

	var parentCardHovered bool
	prevOnCard := spec.OnCard
	spec.OnCard = func(card ui.Element) {
		parentCardHovered = card.Hovered()
		if prevOnCard != nil {
			prevOnCard(card)
		}
	}

	var openInRowHovered bool
	rowRadius := kit.PopoverRowRadius(p)
	isRunning := a.hasRunningSessionOrSubsessions(summary.ID)
	var mainPluginItems, openInPluginItems []stateplugins.SidebarMenuItem
	if a.AgentRuntime.Plugins != nil {
		req := SidebarSessionReq(a.App, summary, menu.BelowAnchor)
		for _, item := range a.AgentRuntime.Plugins.SidebarMenuItems(req, m) {
			if item.Placement == stateplugins.SidebarMenuOpenIn {
				openInPluginItems = append(openInPluginItems, item)
			} else {
				mainPluginItems = append(mainPluginItems, item)
			}
		}
	}
	spec.Body = func(_ ui.Element) {
		if menu.Mode == "projects" {
			a.buildSessionMenuProjectsPage(c, menu, summary, p)
			return
		}
		if !summary.Archived {
			pinIcon, pinLabel := icons.Pin, m.SessionMenuPin()
			if summary.Pinned {
				pinIcon, pinLabel = icons.PinOff, m.SessionMenuUnpin()
			}
			a.sessionMenuItem(c, "smenu-pin", pinIcon, pinLabel, false, rowRadius, p, func() {
				a.CloseSessionMenu()
				a.setSessionPinned(summary.ID, !summary.Pinned)
			})
		}
		a.sessionMenuItem(c, "smenu-rename", icons.Pencil, m.SessionMenuRename(), false, rowRadius, p, func() {
			a.openSessionRenameFor(c, summary, popoutPaneID)
		})
		archiveIcon, archiveLabel := icons.Archive, m.SessionMenuArchive()
		if summary.Archived {
			archiveIcon, archiveLabel = icons.ArchiveRestore, m.SettingsArchivedRestore()
		}
		a.sessionMenuItem(c, "smenu-archive", archiveIcon, archiveLabel, false, rowRadius, p, func() {
			a.CloseSessionMenu()
			if a.Bus.SetSessionArchived != nil {
				a.Bus.SetSessionArchived(summary.ID, !summary.Archived)
			} else {
				a.setSessionArchived(summary.ID, !summary.Archived)
			}
		})
		if !summary.Archived {
			readIcon, readLabel := icons.Mail, m.SessionMenuMarkUnread()
			if summary.Unread {
				readIcon, readLabel = icons.MailOpen, m.SessionMenuMarkRead()
			}
			a.sessionMenuItem(c, "smenu-unread", readIcon, readLabel, false, rowRadius, p, func() {
				a.CloseSessionMenu()
				a.setSessionUnreadWithToast(summary.ID, !summary.Unread, true)
			})
		}

		kit.PopoverMenuSeparator(c, p)
		kit.PopoverMenuItem(c, p, kit.PopoverMenuItemSpec{
			Key:      "smenu-project",
			Icon:     icons.Folder,
			IconSize: 13,
			Title:    m.SessionMenuProject(),
			Disabled: isRunning,
			OnClick: func() {
				menu.Mode = "projects"
				menu.OpenInSubmenu = false
			},
		})
		openInBtn := kit.PopoverMenuItem(c, p, kit.PopoverMenuItemSpec{
			Key:           "smenu-open-in",
			Icon:          icons.ExternalLink,
			IconSize:      13,
			Title:         m.SessionMenuOpenIn(),
			Active:        menu.OpenInSubmenu,
			TrailingIcon:  icons.Chevron,
			TrailingSize:  13,
			TrailingColor: p.InkFaint,
			Anchor:        &menu.OpenInAnchorHandle,
			OnClick: func() {
				menu.OpenInSubmenu = true
				menu.OpenInLeaveAt = time.Time{}
				menu.OpenInPointerInside = openInRowHovered
			},
		})
		openInRowHovered = openInBtn.Hovered()
		if openInRowHovered {
			if !menu.OpenInRowWasHovered {
				menu.OpenInSubmenu = true
			}
			if menu.OpenInSubmenu {
				menu.OpenInLeaveAt = time.Time{}
				menu.OpenInPointerInside = true
			}
		}
		menu.OpenInRowWasHovered = openInRowHovered
		if len(mainPluginItems) > 0 {
			kit.PopoverMenuSeparator(c, p)
			a.renderSidebarPluginMenuItems(c, p, "smenu-main-plugin", mainPluginItems)
		}

		kit.PopoverMenuSeparator(c, p)
		if cwd := a.SessionCWD(summary.ID); cwd != "" {
			dir := cwd
			a.sessionMenuItem(c, "smenu-reveal-cwd", icons.CornerUpRight, m.SettingsRevealInFinder(), false, rowRadius, p, func() {
				a.CloseSessionMenu()
				mygo.Shell.ShowItemInFolder(dir)
			})
			a.sessionMenuItem(c, "smenu-copy-cwd", icons.Copy, m.SessionMenuCopyCWD(), false, rowRadius, p, func() {
				c.WriteClipboard(dir)
				a.CloseSessionMenu()
				a.PushToast(ui.Toast{Title: m.SessionMenuCopiedCWDToast(), Type: "success"})
			})
		}
		a.sessionMenuItem(c, "smenu-export-db", icons.FileDown, m.SessionMenuExportSQLite(), false, rowRadius, p, func() {
			a.CloseSessionMenu()
			a.Bus.ExportSessionSQLite(summary.ID)
		})
		a.sessionMenuItem(c, "smenu-export-md", icons.FileDown, m.SessionMenuExportMarkdown(), false, rowRadius, p, func() {
			a.CloseSessionMenu()
			a.Bus.ExportSessionMarkdown(summary.ID)
		})
		a.sessionMenuItem(c, "smenu-view-trace", icons.History, m.SessionMenuViewTrace(), false, rowRadius, p, func() {
			a.CloseSessionMenu()
			if a.Bus.OpenTracePanel != nil {
				a.Bus.OpenTracePanel(c, summary.ID)
				if popoutPaneID != "" {
					if a.Update != nil {
						a.Update(func() {})
					}
					if a.FocusMainWindow != nil {
						a.FocusMainWindow()
					}
				}
			}
		})
		a.sessionMenuItem(c, "smenu-copy-id", icons.Copy, m.SessionMenuCopyID(), false, rowRadius, p, func() {
			c.WriteClipboard(summary.ID)
			a.CloseSessionMenu()
			a.PushToast(ui.Toast{Title: m.SessionMenuCopiedIDToast(), Type: "success"})
		})

		kit.PopoverMenuSeparator(c, p)
		a.sessionMenuItem(c, "smenu-delete", icons.Trash2, m.CommonDelete(), true, rowRadius, p, func() {
			a.openSessionDeleteConfirmFor(summary, popoutPaneID)
		})
	}
	kit.Popover(c, p, spec)

	a.buildSessionOpenInSubmenu(c, menu, summary, openInPluginItems, openInRowHovered, parentCardHovered, p)
}

func (a *view) sessionMenuItem(c *ui.Context, key string, icon *ui.SVG, label string, danger bool, _ float32, p theme.Palette, onClick func()) {
	kit.PopoverMenuItem(c, p, kit.PopoverMenuItemSpec{
		Key:      key,
		Icon:     icon,
		IconSize: 13,
		Title:    label,
		Danger:   danger,
		OnClick:  onClick,
	})
}
