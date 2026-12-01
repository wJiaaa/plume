// 原生系统应用菜单栏（File / Edit / View / Window / Help）构建。
package main

import (
	_ "embed"
	"runtime"

	"github.com/egoist/mygo"
)

func buildApplicationMenu(window *mygo.Window, a *app, showMain func()) *mygo.Menu {
	var top []*mygo.MenuItem
	if runtime.GOOS == "darwin" {
		top = append(top, &mygo.MenuItem{
			Label: "Plume",
			Submenu: []*mygo.MenuItem{
				{Label: "关于 Plume", Role: mygo.RoleAbout},
				mygo.Separator(),
				{
					Label:       "设置…",
					Accelerator: "CmdOrCtrl+,",
					Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
						showMain()
						window.Update(func() {
							a.closeTransientPopovers()
							a.settingsOpen = true
						})
					},
				},
				mygo.Separator(),
				{Role: mygo.RoleHide},
				{Role: mygo.RoleHideOthers},
				{Role: mygo.RoleUnhide},
				mygo.Separator(),
				{Role: mygo.RoleQuit},
			},
		})
	}
	top = append(top,
		&mygo.MenuItem{
			Label: "文件",
			Submenu: []*mygo.MenuItem{
				{
					Label:       "新对话",
					Accelerator: "CmdOrCtrl+N",
					Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
						showMain()
						window.Update(func() { a.openSession("") })
					},
				},
				{
					Label:       "命令面板",
					Accelerator: "CmdOrCtrl+K",
					Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
						showMain()
						window.Update(func() {
							a.closeTransientPopovers()
							a.cmdKOpen = true
							a.cmdKQuery = ""
							a.cmdKActive = 0
						})
					},
				},
				mygo.Separator(),
				{Role: mygo.RoleClose},
			},
		},
		&mygo.MenuItem{
			Label: "编辑",
			Submenu: []*mygo.MenuItem{
				{Role: mygo.RoleUndo},
				{Role: mygo.RoleRedo},
				mygo.Separator(),
				{Role: mygo.RoleCut},
				{Role: mygo.RoleCopy},
				{Role: mygo.RolePaste},
				{Role: mygo.RoleDelete},
				{Role: mygo.RoleSelectAll},
			},
		},
		&mygo.MenuItem{
			Label: "视图",
			Submenu: []*mygo.MenuItem{
				{
					Label:       "切换侧边栏",
					Accelerator: "CmdOrCtrl+B",
					Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
						showMain()
						window.Update(func() { a.sidebarOpen = !a.sidebarOpen })
					},
				},
				{
					Label:       "切换终端面板",
					Accelerator: "Ctrl+`",
					Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
						showMain()
						window.Update(func() { a.togglePanelKindShortcut(nil, panelTerminal) })
					},
				},
				{
					Label:       "项目文件",
					Accelerator: "CmdOrCtrl+P",
					Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
						showMain()
						window.Update(func() { a.togglePanelKindShortcut(nil, panelFiles) })
					},
				},
				{
					Label:       "Git 面板",
					Accelerator: "CmdOrCtrl+Shift+G",
					Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
						showMain()
						window.Update(func() { a.togglePanelKindShortcut(nil, panelGit) })
					},
				},
				mygo.Separator(),
				{Role: mygo.RoleToggleFullScreen},
			},
		},
		&mygo.MenuItem{
			Label: "窗口",
			Submenu: []*mygo.MenuItem{
				{Role: mygo.RoleMinimize},
				{Role: mygo.RoleZoom},
			},
		},
	)
	return mygo.NewMenu(top)
}
