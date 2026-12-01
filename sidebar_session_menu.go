// 会话右键与标题区上下文菜单（置顶、移到项目、独立窗口、导出、归档与删除）。
package main

import (
	"time"

	"github.com/egoist/mygo/ui"
)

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
		label:     "会话选项",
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
			pinIcon, pinLabel := iconPin, "置顶"
			if summary.Pinned {
				pinIcon, pinLabel = iconPinOff, "取消置顶"
			}
			a.sessionMenuItem(c, "smenu-pin", pinIcon, pinLabel, false, rowRadius, p, func() {
				a.closeSessionMenu()
				a.setSessionPinned(summary.ID, !summary.Pinned)
			})
		}
		a.sessionMenuItem(c, "smenu-rename", iconPencil, "重命名", false, rowRadius, p, func() {
			a.openSessionRename(c, summary)
		})
		archiveIcon, archiveLabel := iconArchive, "归档"
		if summary.Archived {
			archiveIcon, archiveLabel = iconArchiveRestore, "取消归档"
		}
		a.sessionMenuItem(c, "smenu-archive", archiveIcon, archiveLabel, false, rowRadius, p, func() {
			a.closeSessionMenu()
			a.setSessionArchived(summary.ID, !summary.Archived)
		})
		if !summary.Archived {
			readIcon, readLabel := iconMail, "标记为未读"
			if summary.Unread {
				readIcon, readLabel = iconMailOpen, "标记为已读"
			}
			a.sessionMenuItem(c, "smenu-unread", readIcon, readLabel, false, rowRadius, p, func() {
				a.closeSessionMenu()
				a.setSessionUnread(summary.ID, !summary.Unread)
			})
			if hasMoveSubmenu {
				moveBtn := popoverMenuItem(c, p, popoverMenuItemSpec{
					key:           "smenu-move-toggle",
					icon:          iconFolderInput,
					title:         "移到项目",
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
		a.sessionMenuItem(c, "smenu-open-window", iconExternalLink, "在新窗口中打开", false, rowRadius, p, func() {
			a.closeSessionMenu()
			a.openSessionWindow(summary.ID)
		})

		popoverMenuSeparator(c, p)
		a.sessionMenuItem(c, "smenu-export-md", iconFileText, "导出为 Markdown", false, rowRadius, p, func() {
			a.closeSessionMenu()
			a.exportSessionMarkdown(summary.ID)
		})
		a.sessionMenuItem(c, "smenu-export-db", iconDownload, "导出为 SQLite", false, rowRadius, p, func() {
			a.closeSessionMenu()
			a.exportSessionSQLite(summary.ID)
		})
		a.sessionMenuItem(c, "smenu-copy-id", iconCopy, "复制会话 ID", false, rowRadius, p, func() {
			c.WriteClipboard(summary.ID)
			a.closeSessionMenu()
			a.pushToast(ui.Toast{Title: "已复制会话 ID", Type: "success"})
		})

		popoverMenuSeparator(c, p)
		a.sessionMenuItem(c, "smenu-delete", iconTrash2, "删除", true, rowRadius, p, func() {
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
		label:        "选择目标项目",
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
				title:        "无项目",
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
