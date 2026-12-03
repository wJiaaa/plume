// desktop_menu.go 构建 macOS/桌面端原生顶部应用程序菜单栏与快捷键映射。
package main

import (
	_ "embed"
	"runtime"

	"github.com/egoist/mygo"

	"plume/internal/locales"
)

func buildApplicationMenu(window *mygo.Window, a *app, showMain func()) *mygo.Menu {
	return buildApplicationMenuFor(locales.In(mygo.App.Locale()), window, a, showMain)
}

func buildApplicationMenuFor(m locales.Messages, window *mygo.Window, a *app, showMain func()) *mygo.Menu {
	var top []*mygo.MenuItem
	if runtime.GOOS == "darwin" {
		top = append(top, &mygo.MenuItem{
			Label: "Plume",
			Submenu: []*mygo.MenuItem{
				{Label: m.MenuAboutApp(), Role: mygo.RoleAbout},
				mygo.Separator(),
				{
					Label:       m.MenuSettings(),
					Accelerator: "CmdOrCtrl+,",
					Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
						window.Update(func() {
							if a.hasBlockingNavModal(true, true) {
								showMain()
								return
							}
							a.cmdKOpen = false
							a.closeTransientPopovers()
							a.settingsOpen = true
							showMain()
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
			Label: m.MenuFile(),
			Submenu: []*mygo.MenuItem{
				{
					Label:       m.MenuNewChat(),
					Accelerator: "CmdOrCtrl+N",
					Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
						window.Update(func() {
							if a.hasBlockingNavModal(true, true) {
								showMain()
								return
							}
							a.settingsOpen = false
							a.cmdKOpen = false
							a.closeTransientPopovers()
							a.openSession("")
							showMain()
						})
					},
				},
				{
					Label:       m.MenuCommandPalette(),
					Accelerator: "CmdOrCtrl+K",
					Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
						window.Update(func() {
							if a.cmdKOpen {
								a.cmdKOpen = false
								showMain()
								return
							}
							if a.hasBlockingNavModal(true, false) {
								showMain()
								return
							}
							a.settingsOpen = false
							a.closeTransientPopovers()
							a.cmdKOpen = true
							a.cmdKQuery = ""
							a.cmdKActive = 0
							showMain()
						})
					},
				},
				mygo.Separator(),
				{Role: mygo.RoleClose},
			},
		},
		&mygo.MenuItem{
			Label: m.MenuEdit(),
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
			Label: m.MenuView(),
			Submenu: []*mygo.MenuItem{
				{
					Label:       m.MenuToggleSidebar(),
					Accelerator: "CmdOrCtrl+B",
					Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
						window.Update(func() {
							if a.hasBlockingNavModal(false, false) {
								showMain()
								return
							}
							a.toggleSidebarClean()
							showMain()
						})
					},
				},
				{
					Label:       m.MenuToggleTerminal(),
					Accelerator: "Ctrl+`",
					Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
						window.Update(func() {
							if a.hasBlockingNavModal(false, false) {
								showMain()
								return
							}
							a.closeTransientPopovers()
							a.togglePanelKindShortcut(nil, panelTerminal)
							showMain()
						})
					},
				},
				{
					Label:       m.MenuProjectFiles(),
					Accelerator: "CmdOrCtrl+P",
					Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
						window.Update(func() {
							if a.hasBlockingNavModal(false, false) {
								showMain()
								return
							}
							a.closeTransientPopovers()
							a.togglePanelKindShortcut(nil, panelFiles)
							showMain()
						})
					},
				},
				{
					Label:       m.MenuGitPanel(),
					Accelerator: "CmdOrCtrl+Shift+G",
					Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
						window.Update(func() {
							if a.hasBlockingNavModal(false, false) {
								showMain()
								return
							}
							a.closeTransientPopovers()
							a.togglePanelKindShortcut(nil, panelGit)
							showMain()
						})
					},
				},
				mygo.Separator(),
				{Role: mygo.RoleToggleFullScreen},
			},
		},
		&mygo.MenuItem{
			Label: m.MenuWindow(),
			Submenu: []*mygo.MenuItem{
				{Role: mygo.RoleMinimize},
				{Role: mygo.RoleZoom},
			},
		},
	)
	return mygo.NewMenu(top)
}
