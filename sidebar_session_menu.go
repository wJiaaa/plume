// sidebar_session_menu.go 渲染项目排序菜单与会话右键/更多操作菜单。
package main

import (
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/locales"
)

// buildProjectSortMenu 画「项目」标题右侧的列表排序与展开/收起菜单。
func (a *app) buildProjectSortMenu(c *ui.Context, p palette) {
	if !a.sessionList.projectSortMenuOpen {
		return
	}
	m := locales.In(c.Locale())
	curMode := a.prefs.projectSortMode()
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
			sortOpts := []struct {
				mode  string
				label string
			}{
				{"updated", m.ProjectSortUpdated()},
				{"created", m.ProjectSortCreated()},
				{"manual", m.ProjectSortManual()},
			}
			for _, opt := range sortOpts {
				mode := opt.mode
				popoverMenuItem(c, p, popoverMenuItemSpec{
					key:      "psort-" + mode,
					icon:     iconListOrdered,
					title:    opt.label,
					selected: curMode == mode,
					onClick: func() {
						a.sessionList.projectSortMenuOpen = false
						a.setGlobalProjectSortMode(mode)
					},
				})
			}
			popoverMenuSeparator(c, p)
			popoverMenuItem(c, p, popoverMenuItemSpec{
				key:   "psort-expand-all",
				icon:  iconFolderOpen,
				title: m.ProjectExpandAll(),
				onClick: func() {
					a.sessionList.projectSortMenuOpen = false
					a.setAllProjectsCollapsed(false)
				},
			})
			popoverMenuItem(c, p, popoverMenuItemSpec{
				key:   "psort-collapse-all",
				icon:  iconFolder,
				title: m.ProjectCollapseAll(),
				onClick: func() {
					a.sessionList.projectSortMenuOpen = false
					a.setAllProjectsCollapsed(true)
				},
			})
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

	hasMoveSubmenu := !summary.Archived && len(a.projects) > 0
	if !hasMoveSubmenu {
		a.sessionMoveSubmenu = false
		menu.moveLeaveAt = time.Time{}
		menu.movePointerInside = false
		menu.moveRowWasHovered = false
	} else if a.sessionMoveSubmenu && !menu.moveLeaveAt.IsZero() && c.Now().Sub(menu.moveLeaveAt) >= sessionSubmenuLeaveDelay {
		a.sessionMoveSubmenu = false
		menu.moveLeaveAt = time.Time{}
		menu.movePointerInside = false
	}

	spec := popoverSpec{
		key:       "session-menu-" + summary.ID,
		placement: popoverRight,
		align:     popoverAlignStart,
		width:     sessionMenuWidth,
		role:      ui.RoleMenu,
		label:     m.SessionMenuLabel(),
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

	var moveRowHovered bool
	rowRadius := popoverRowRadius(p)
	spec.body = func(_ ui.Element) {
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
				a.setSessionUnread(summary.ID, !summary.Unread)
			})
			if hasMoveSubmenu {
				moveBtn := popoverMenuItem(c, p, popoverMenuItemSpec{
					key:           "smenu-move-toggle",
					icon:          iconFolderInput,
					title:         m.SessionMenuMoveToProject(),
					active:        a.sessionMoveSubmenu,
					trailingIcon:  iconChevron,
					trailingSize:  13,
					trailingColor: p.inkFaint,
					anchor:        &menu.moveAnchorHandle,
					onClick: func() {
						a.sessionMoveSubmenu = true
						menu.moveLeaveAt = time.Time{}
						menu.movePointerInside = moveRowHovered
					},
				})
				moveRowHovered = moveBtn.Hovered()
				if moveRowHovered {
					if !menu.moveRowWasHovered {
						a.sessionMoveSubmenu = true
					}
					if a.sessionMoveSubmenu {
						menu.moveLeaveAt = time.Time{}
						menu.movePointerInside = true
					}
				}
				menu.moveRowWasHovered = moveRowHovered
			}
		}

		popoverMenuSeparator(c, p)
		a.sessionMenuItem(c, "smenu-open-window", iconExternalLink, m.SessionMenuOpenInNewWindow(), false, rowRadius, p, func() {
			a.closeSessionMenu()
			a.openSessionWindow(summary.ID)
		})
		if cwd := a.sessionCWD(summary.ID); cwd != "" {
			dir := cwd
			a.sessionMenuItem(c, "smenu-reveal-cwd", iconFolderOpen, m.SettingsRevealInFinder(), false, rowRadius, p, func() {
				a.closeSessionMenu()
				mygo.Shell.ShowItemInFolder(dir)
			})
			a.sessionMenuItem(c, "smenu-copy-cwd", iconCopy, m.SessionMenuCopyCWD(), false, rowRadius, p, func() {
				c.WriteClipboard(dir)
				a.closeSessionMenu()
				a.pushToast(ui.Toast{Title: m.SessionMenuCopiedCWDToast(), Type: "success"})
			})
		}

		popoverMenuSeparator(c, p)
		a.sessionMenuItem(c, "smenu-export-md", iconFileText, m.SessionMenuExportMarkdown(), false, rowRadius, p, func() {
			a.closeSessionMenu()
			a.exportSessionMarkdown(summary.ID)
		})
		a.sessionMenuItem(c, "smenu-export-db", iconDownload, m.SessionMenuExportSQLite(), false, rowRadius, p, func() {
			a.closeSessionMenu()
			a.exportSessionSQLite(summary.ID)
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

	if a.sessionList.menu != menu || !hasMoveSubmenu || !a.sessionMoveSubmenu {
		return
	}

	var submenuHovered bool
	a.buildPopover(c, p, popoverSpec{
		key:          "session-move-submenu-" + summary.ID,
		anchorHandle: menu.moveAnchorHandle,
		placement:    popoverRight,
		align:        popoverAlignStart,
		width:        sessionMenuWidth,
		maxHeight:    popoverMaxHeight,
		role:         ui.RoleMenu,
		label:        m.SessionMoveTargetLabel(),
		onClose: func() {
			a.sessionMoveSubmenu = false
			menu.moveLeaveAt = time.Time{}
			menu.movePointerInside = false
		},
		onCard: func(card ui.Element) {
			submenuHovered = card.Hovered()
		},
		body: func(_ ui.Element) {
			popoverMenuItem(c, p, popoverMenuItemSpec{
				key:          "smenu-move-none",
				icon:         iconMessagesSquare,
				title:        m.SessionMoveNoProject(),
				selected:     summary.ProjectID == "",
				trailingSize: 14,
				onClick: func() {
					a.closeSessionMenu()
					a.moveSessionToProject(summary.ID, "")
				},
			})
			for _, proj := range a.projects {
				prj := proj
				popoverMenuItem(c, p, popoverMenuItemSpec{
					key:          "smenu-move-" + prj.ID,
					icon:         iconFolderOpen,
					title:        prj.Name,
					selected:     summary.ProjectID == prj.ID,
					trailingSize: 14,
					onClick: func() {
						a.closeSessionMenu()
						a.moveSessionToProject(summary.ID, prj.ID)
					},
				})
			}
		},
	})

	if a.sessionList.menu != menu || !a.sessionMoveSubmenu {
		return
	}
	if moveRowHovered || submenuHovered {
		menu.movePointerInside = true
		menu.moveLeaveAt = time.Time{}
	} else if menu.movePointerInside || parentCardHovered {
		if menu.moveLeaveAt.IsZero() {
			menu.moveLeaveAt = c.Now()
			c.After(sessionSubmenuLeaveDelay)
		} else if elapsed := c.Now().Sub(menu.moveLeaveAt); elapsed < sessionSubmenuLeaveDelay {
			c.After(sessionSubmenuLeaveDelay - elapsed)
		}
	}
}

func (a *app) sessionMenuItem(c *ui.Context, key string, icon *ui.SVG, label string, danger bool, _ float32, p palette, onClick func()) {
	popoverMenuItem(c, p, popoverMenuItemSpec{
		key:     key,
		icon:    icon,
		title:   label,
		danger:  danger,
		onClick: onClick,
	})
}
