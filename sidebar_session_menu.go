// sidebar_session_menu.go 渲染项目排序菜单与会话右键/更多操作菜单。
package main

import (
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/locales"
)

// buildProjectSortMenu 画「项目」标题右侧的列表排序与展开/收起菜单（对齐旧版 ListMenu.tsx）。
func (a *app) buildProjectSortMenu(c *ui.Context, p palette) {
	if !a.sessionList.projectSortMenuOpen {
		return
	}
	m := locales.In(c.Locale())
	curMode := a.prefs.projectSortMode()
	allCollapsed := len(a.projects) > 0
	for _, proj := range a.projects {
		if !a.isSectionCollapsed(projectKeyPrefix + proj.ID) {
			allCollapsed = false
			break
		}
	}
	a.buildPopover(c, p, popoverSpec{
		key:          "project-sort-menu",
		anchorHandle: a.sessionList.projectSortBtnHandle,
		placement:    popoverBottom,
		align:        popoverAlignEnd,
		width:        popoverWidthCompact,
		role:         ui.RoleMenu,
		label:        m.ProjectSortMenuLabel(),
		onClose:      func() { a.sessionList.projectSortMenuOpen = false },
		body: func(_ ui.Element) {
			popoverMenuSectionLabel(c, "psort-label", m.ProjectSortBy(), 4, p)
			sortOpts := []struct {
				mode  string
				label string
				icon  *ui.SVG
			}{
				{"manual", m.ProjectSortManual(), iconGripVertical},
				{"updated", m.ProjectSortUpdated(), iconClock},
				{"created", m.ProjectSortCreated(), iconCalendarPlus},
			}
			for _, opt := range sortOpts {
				mode := opt.mode
				popoverMenuItem(c, p, popoverMenuItemSpec{
					key:      "psort-" + mode,
					icon:     opt.icon,
					iconSize: 14,
					title:    opt.label,
					selected: curMode == mode,
					onClick: func() {
						a.sessionList.projectSortMenuOpen = false
						a.setGlobalProjectSortMode(mode)
					},
				})
			}
			if len(a.projects) > 0 {
				popoverMenuSeparator(c, p)
				foldKey := "psort-collapse-all"
				foldIcon := iconChevronsDownUp
				foldTitle := m.ProjectCollapseAll()
				nextCollapsed := true
				if allCollapsed {
					foldKey = "psort-expand-all"
					foldIcon = iconChevronsUpDown
					foldTitle = m.ProjectExpandAll()
					nextCollapsed = false
				}
				popoverMenuItem(c, p, popoverMenuItemSpec{
					key:      foldKey,
					icon:     foldIcon,
					iconSize: 14,
					title:    foldTitle,
					onClick: func() {
						a.sessionList.projectSortMenuOpen = false
						a.setAllProjectsCollapsed(nextCollapsed)
					},
				})
			}
		},
	})
}

// buildSessionMenu 画对齐旧 Plume SessionMenu.tsx + Popover.tsx 的 190px 动作菜单。
func (a *app) buildSessionMenu(c *ui.Context, p palette) {
	menu := a.sessionList.menu
	if menu == nil {
		return
	}
	summary, ok := a.findSession(menu.sessionID)
	if !ok {
		a.closeSessionMenu()
		return
	}
	m := locales.In(c.Locale())

	if menu.mode != "" {
		menu.openInSubmenu = false
		menu.openInLeaveAt = time.Time{}
		menu.openInPointerInside = false
		menu.openInRowWasHovered = false
	} else if menu.openInSubmenu && !menu.openInLeaveAt.IsZero() && c.Now().Sub(menu.openInLeaveAt) >= sessionSubmenuLeaveDelay {
		menu.openInSubmenu = false
		menu.openInLeaveAt = time.Time{}
		menu.openInPointerInside = false
	}

	menuLabel := m.SessionMenuLabel()
	if menu.mode == "projects" {
		menuLabel = m.SessionMoveTargetLabel()
	}
	spec := popoverSpec{
		key:       "session-menu-" + summary.ID,
		placement: popoverRight,
		align:     popoverAlignStart,
		width:     sessionMenuWidth,
		role:      ui.RoleMenu,
		label:     menuLabel,
		onClose:   func() { a.closeSessionMenu() },
	}
	switch {
	case menu.fromPoint:
		spec.fromPoint = true
		spec.point = menu.point
		spec.placement = popoverBottom
	case menu.belowAnchor:
		spec.anchorHandle = a.chatTitleMenuHandle
		spec.columnHandle = a.chatPaneHandle
		spec.placement = popoverBottom
		spec.handleEscape = true
		spec.onCard = func(card ui.Element) {
			if card.OverlayShortcut(0, ui.KeyEscape) {
				a.closeSessionMenu()
				a.chatTitleMenuHandle.Focus(c)
			}
		}
	default:
		spec.anchorHandle = a.sessionMenuAnchorHandle
	}

	var parentCardHovered bool
	prevOnCard := spec.onCard
	spec.onCard = func(card ui.Element) {
		parentCardHovered = card.Hovered()
		if prevOnCard != nil {
			prevOnCard(card)
		}
	}

	var openInRowHovered bool
	rowRadius := popoverRowRadius(p)
	isRunning := a.isRunning(summary.ID)
	spec.body = func(_ ui.Element) {
		if menu.mode == "projects" {
			a.buildSessionMenuProjectsPage(c, menu, summary, p)
			return
		}
		if !summary.Archived {
			pinIcon, pinLabel := iconPin, m.SessionMenuPin()
			if summary.Pinned {
				pinIcon, pinLabel = iconPinOff, m.SessionMenuUnpin()
			}
			a.sessionMenuItem(c, "smenu-pin", pinIcon, pinLabel, false, rowRadius, p, func() {
				a.closeSessionMenu()
				a.setSessionPinned(summary.ID, !summary.Pinned)
			})
		}
		a.sessionMenuItem(c, "smenu-rename", iconPencil, m.SessionMenuRename(), false, rowRadius, p, func() {
			a.openSessionRename(c, summary)
		})
		archiveIcon, archiveLabel := iconArchive, m.SessionMenuArchive()
		if summary.Archived {
			archiveIcon, archiveLabel = iconArchiveRestore, m.SettingsArchivedRestore()
		}
		a.sessionMenuItem(c, "smenu-archive", archiveIcon, archiveLabel, false, rowRadius, p, func() {
			a.closeSessionMenu()
			a.setSessionArchived(summary.ID, !summary.Archived)
		})
		if !summary.Archived {
			readIcon, readLabel := iconMail, m.SessionMenuMarkUnread()
			if summary.Unread {
				readIcon, readLabel = iconMailOpen, m.SessionMenuMarkRead()
			}
			a.sessionMenuItem(c, "smenu-unread", readIcon, readLabel, false, rowRadius, p, func() {
				a.closeSessionMenu()
				a.setSessionUnreadWithToast(summary.ID, !summary.Unread, true)
			})
		}

		popoverMenuSeparator(c, p)
		popoverMenuItem(c, p, popoverMenuItemSpec{
			key:      "smenu-project",
			icon:     iconFolder,
			iconSize: 13,
			title:    m.SessionMenuProject(),
			disabled: isRunning,
			onClick: func() {
				menu.mode = "projects"
				menu.openInSubmenu = false
			},
		})
		openInBtn := popoverMenuItem(c, p, popoverMenuItemSpec{
			key:           "smenu-open-in",
			icon:          iconExternalLink,
			iconSize:      13,
			title:         m.SessionMenuOpenIn(),
			active:        menu.openInSubmenu,
			trailingIcon:  iconChevron,
			trailingSize:  13,
			trailingColor: p.inkFaint,
			anchor:        &menu.openInAnchorHandle,
			onClick: func() {
				menu.openInSubmenu = true
				menu.openInLeaveAt = time.Time{}
				menu.openInPointerInside = openInRowHovered
			},
		})
		openInRowHovered = openInBtn.Hovered()
		if openInRowHovered {
			if !menu.openInRowWasHovered {
				menu.openInSubmenu = true
			}
			if menu.openInSubmenu {
				menu.openInLeaveAt = time.Time{}
				menu.openInPointerInside = true
			}
		}
		menu.openInRowWasHovered = openInRowHovered

		popoverMenuSeparator(c, p)
		if cwd := a.sessionCWD(summary.ID); cwd != "" {
			dir := cwd
			a.sessionMenuItem(c, "smenu-reveal-cwd", iconCornerUpRight, m.SettingsRevealInFinder(), false, rowRadius, p, func() {
				a.closeSessionMenu()
				mygo.Shell.ShowItemInFolder(dir)
			})
			a.sessionMenuItem(c, "smenu-copy-cwd", iconCopy, m.SessionMenuCopyCWD(), false, rowRadius, p, func() {
				c.WriteClipboard(dir)
				a.closeSessionMenu()
				a.pushToast(ui.Toast{Title: m.SessionMenuCopiedCWDToast(), Type: "success"})
			})
		}
		a.sessionMenuItem(c, "smenu-export-db", iconFileDown, m.SessionMenuExportSQLite(), false, rowRadius, p, func() {
			a.closeSessionMenu()
			a.exportSessionSQLite(summary.ID)
		})
		a.sessionMenuItem(c, "smenu-export-md", iconFileDown, m.SessionMenuExportMarkdown(), false, rowRadius, p, func() {
			a.closeSessionMenu()
			a.exportSessionMarkdown(summary.ID)
		})
		a.sessionMenuItem(c, "smenu-copy-id", iconCopy, m.SessionMenuCopyID(), false, rowRadius, p, func() {
			c.WriteClipboard(summary.ID)
			a.closeSessionMenu()
			a.pushToast(ui.Toast{Title: m.SessionMenuCopiedIDToast(), Type: "success"})
		})

		popoverMenuSeparator(c, p)
		a.sessionMenuItem(c, "smenu-delete", iconTrash2, m.CommonDelete(), true, rowRadius, p, func() {
			a.openSessionDeleteConfirm(summary)
		})
	}
	a.buildPopover(c, p, spec)

	a.buildSessionOpenInSubmenu(c, menu, summary, openInRowHovered, parentCardHovered, p)
}

func (a *app) sessionMenuItem(c *ui.Context, key string, icon *ui.SVG, label string, danger bool, _ float32, p palette, onClick func()) {
	popoverMenuItem(c, p, popoverMenuItemSpec{
		key:      key,
		icon:     icon,
		iconSize: 13,
		title:    label,
		danger:   danger,
		onClick:  onClick,
	})
}
