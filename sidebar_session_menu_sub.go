// sidebar_session_menu_sub.go 渲染会话菜单的「项目」原地切换页与「打开方式」悬停子菜单。
package main

import (
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/locales"
	"plume/internal/session"
)

// buildSessionMenuProjectsPage 在同一菜单卡片内渲染「返回 / 项目列表 / 从 X 中移除」页面（对齐旧版 SessionMenu mode="projects"）。
func (a *app) buildSessionMenuProjectsPage(c *ui.Context, menu *sessionMenuState, summary session.Summary, p palette) {
	m := locales.In(c.Locale())
	isRunning := a.isRunning(summary.ID)
	curProj, _ := a.findProject(summary.ProjectID)

	popoverMenuItem(c, p, popoverMenuItemSpec{
		key:      "smenu-proj-back",
		icon:     iconFolderInput,
		iconSize: 13,
		title:    m.CommonBack(),
		onClick: func() {
			menu.mode = ""
		},
	})
	popoverMenuSeparator(c, p)

	for _, proj := range a.projects {
		prj := proj
		isCurrent := summary.ProjectID == prj.ID
		trailing := ""
		if isCurrent {
			trailing = m.SessionMenuCurrentProject()
		}
		popoverMenuItem(c, p, popoverMenuItemSpec{
			key:          "smenu-proj-" + prj.ID,
			icon:         iconFolder,
			iconSize:     13,
			title:        prj.Name,
			trailingText: trailing,
			disabled:     isRunning || isCurrent,
			onClick: func() {
				a.closeSessionMenu()
				a.moveSessionToProject(summary.ID, prj.ID)
			},
		})
	}

	if summary.ProjectID != "" {
		removeName := m.SessionMenuProject()
		if curProj != nil && curProj.Name != "" {
			removeName = curProj.Name
		}
		popoverMenuSeparator(c, p)
		popoverMenuItem(c, p, popoverMenuItemSpec{
			key:      "smenu-proj-remove",
			icon:     iconFolderInput,
			iconSize: 13,
			title:    m.SessionMenuRemoveFrom(removeName),
			disabled: isRunning,
			onClick: func() {
				a.closeSessionMenu()
				a.moveSessionToProject(summary.ID, "")
			},
		})
	}
}

// buildSessionOpenInSubmenu 渲染「打开方式 ›」右侧悬停子菜单，并维护 160ms 离开宽限计时。
func (a *app) buildSessionOpenInSubmenu(c *ui.Context, menu *sessionMenuState, summary session.Summary, openInRowHovered, parentCardHovered bool, p palette) {
	if a.sessionList.menu != menu || menu.mode != "" || !menu.openInSubmenu {
		return
	}
	m := locales.In(c.Locale())
	var submenuHovered bool
	a.buildPopover(c, p, popoverSpec{
		key:          "session-openin-submenu-" + summary.ID,
		anchorHandle: menu.openInAnchorHandle,
		placement:    popoverRight,
		align:        popoverAlignStart,
		width:        sessionMenuWidth,
		maxHeight:    popoverMaxHeight,
		role:         ui.RoleMenu,
		label:        m.SessionMenuOpenIn(),
		onClose: func() {
			menu.openInSubmenu = false
			menu.openInLeaveAt = time.Time{}
			menu.openInPointerInside = false
		},
		onCard: func(card ui.Element) {
			submenuHovered = card.Hovered()
		},
		body: func(_ ui.Element) {
			popoverMenuItem(c, p, popoverMenuItemSpec{
				key:      "smenu-open-window",
				icon:     iconExternalLink,
				iconSize: 13,
				title:    m.SessionMenuNewWindow(),
				onClick: func() {
					a.closeSessionMenu()
					a.openSessionWindow(summary.ID)
				},
			})
		},
	})

	if a.sessionList.menu != menu || !menu.openInSubmenu {
		return
	}
	if openInRowHovered || submenuHovered {
		menu.openInPointerInside = true
		menu.openInLeaveAt = time.Time{}
	} else if menu.openInPointerInside || parentCardHovered {
		if menu.openInLeaveAt.IsZero() {
			menu.openInLeaveAt = c.Now()
			c.After(sessionSubmenuLeaveDelay)
		} else if elapsed := c.Now().Sub(menu.openInLeaveAt); elapsed < sessionSubmenuLeaveDelay {
			c.After(sessionSubmenuLeaveDelay - elapsed)
		}
	}
}
