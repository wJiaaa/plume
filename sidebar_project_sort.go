// 侧栏「项目」分组排序菜单（按最近活跃 / 手动排序与全部折叠/展开）。
package main

import (
	"github.com/egoist/mygo/ui"
)

// buildProjectSortMenu 画「项目」标题右侧的列表排序与展开/收起菜单。
func (a *app) buildProjectSortMenu(c *ui.Context, p palette) {
	if !a.sessionList.projectSortMenuOpen {
		return
	}
	curMode := a.prefs.projectSortMode()
	a.buildPopover(c, p, popoverSpec{
		key:          "project-sort-menu",
		anchorHandle: a.sessionList.projectSortBtnHandle,
		placement:    popoverBottom,
		align:        popoverAlignEnd,
		width:        popoverWidthCompact,
		role:         ui.RoleMenu,
		label:        "项目列表设置",
		onClose:      func() { a.sessionList.projectSortMenuOpen = false },
		body: func(_ ui.Element) {
			sortOpts := []struct {
				mode  string
				label string
			}{
				{"updated", "按最近更新"},
				{"created", "按最近创建"},
				{"manual", "按手动顺序"},
			}
			for _, opt := range sortOpts {
				m := opt.mode
				popoverMenuItem(c, p, popoverMenuItemSpec{
					key:      "psort-" + m,
					icon:     iconListOrdered,
					title:    opt.label,
					selected: curMode == m,
					onClick: func() {
						a.sessionList.projectSortMenuOpen = false
						a.setGlobalProjectSortMode(m)
					},
				})
			}
			popoverMenuSeparator(c, p)
			popoverMenuItem(c, p, popoverMenuItemSpec{
				key:   "psort-expand-all",
				icon:  iconFolderOpen,
				title: "展开全部项目",
				onClick: func() {
					a.sessionList.projectSortMenuOpen = false
					a.setAllProjectsCollapsed(false)
				},
			})
			popoverMenuItem(c, p, popoverMenuItemSpec{
				key:   "psort-collapse-all",
				icon:  iconFolder,
				title: "收起全部项目",
				onClick: func() {
					a.sessionList.projectSortMenuOpen = false
					a.setAllProjectsCollapsed(true)
				},
			})
		},
	})
}
