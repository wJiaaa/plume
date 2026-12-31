// desktop_menu.go 构建 macOS/桌面端原生顶部应用程序菜单栏与快捷键映射。
package bridge

import (
	"runtime"

	"github.com/egoist/mygo"

	"plume/internal/app/state"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/infra/locales"
)

// toggleMainCmdK 统一菜单栏与托盘触发主窗命令面板的开关与打开前状态复位。
func toggleMainCmdK(mainWin *state.WindowScope, v *view, closeSettings, showMain func()) {
	if mainWin == nil {
		if showMain != nil {
			showMain()
		}
		return
	}
	if mainWin.CmdK.IsOpen() {
		mainWin.CmdK.Close()
		if showMain != nil {
			showMain()
		}
		return
	}
	if v != nil && v.mainModalState().BlocksNav(true, false) {
		if showMain != nil {
			showMain()
		}
		return
	}
	if closeSettings != nil {
		closeSettings()
	}
	mainWin.CloseTransientPopovers()
	mainWin.CmdK.OpenFresh()
	if mainWin.CmdK.InputHandle.Valid() {
		mainWin.CmdK.InputHandle.Focus()
	}
	if showMain != nil {
		showMain()
	}
}

// triggerNewChatAction 统一处理原生菜单与托盘的「新对话」入口，确保清空项目绑定与空白页临时模型。
func (v *view) triggerNewChatAction() bool {
	if v.mainModalState().BlocksNav(true, true) {
		return false
	}
	host := v.host
	mainWin := v.app.MainWindow()
	v.app.CloseSettings()
	mainWin.CmdK.Close()
	mainWin.CloseTransientPopovers()
	v.app.AgentRuntime.LeaveExtensions()
	v.app.LeavePluginRailPage()
	v.app.SyncStageNav()
	v.app.SidebarSignals().BumpShortcuts()
	if host.OpenLooseNewChat != nil {
		host.OpenLooseNewChat()
	} else if host.OpenSession != nil {
		host.OpenSession("")
	}
	return true
}

func buildApplicationMenu(window *mygo.Window, a *state.App, h *Host, showMain func()) *mygo.Menu {
	return BuildApplicationMenuFor(locales.In(mygo.App.Locale()), window, a, h, showMain)
}

func BuildApplicationMenuFor(m locales.Messages, window *mygo.Window, a *state.App, h *Host, showMain func()) *mygo.Menu {
	host := h.orEmpty()
	v := newView(a, host)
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
							if v.mainModalState().BlocksNav(true, true) {
								showMain()
								return
							}
							a.OpenSettings("")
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
							v.triggerNewChatAction()
							showMain()
						})
					},
				},
				{
					Label:       m.MenuCommandPalette(),
					Accelerator: "CmdOrCtrl+K",
					Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
						window.Update(func() {
							toggleMainCmdK(a.MainWindow(), v, a.CloseSettings, showMain)
						})
					},
				},
				mygo.Separator(),
				{Role: mygo.RoleClose},
			},
		},
		buildEditMenu(m, window, a, v, showMain),
		&mygo.MenuItem{
			Label: m.MenuView(),
			Submenu: []*mygo.MenuItem{
				{
					Label:       m.MenuToggleSidebar(),
					Accelerator: "CmdOrCtrl+B",
					Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
						window.Update(func() {
							if v.mainModalState().BlocksNav(false, false) {
								showMain()
								return
							}
							v.toggleSidebarClean()
							showMain()
						})
					},
				},
				{
					Label:       m.MenuToggleTerminal(),
					Accelerator: "Ctrl+`",
					Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
						window.Update(func() {
							if v.mainModalState().BlocksNav(false, false) {
								showMain()
								return
							}
							a.MainWindow().CloseTransientPopovers()
							a.AgentRuntime.LeaveExtensions()
							a.LeavePluginRailPage()
							if host.TogglePanelKindShortcut != nil {
								host.TogglePanelKindShortcut(statewf.PanelTerminal)
							}
							a.PanelSignals().BumpFrame()
							a.SyncStageNav()
							a.SidebarSignals().BumpShortcuts()
							showMain()
						})
					},
				},
				{
					Label:       m.MenuProjectFiles(),
					Accelerator: "CmdOrCtrl+P",
					Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
						window.Update(func() {
							if v.mainModalState().BlocksNav(false, false) {
								showMain()
								return
							}
							a.MainWindow().CloseTransientPopovers()
							a.AgentRuntime.LeaveExtensions()
							a.LeavePluginRailPage()
							if host.TogglePanelKindShortcut != nil {
								host.TogglePanelKindShortcut(statewf.PanelFiles)
							}
							a.PanelSignals().BumpFrame()
							a.SyncStageNav()
							a.SidebarSignals().BumpShortcuts()
							showMain()
						})
					},
				},
				{
					Label:       m.MenuGitPanel(),
					Accelerator: "CmdOrCtrl+Shift+R",
					Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
						window.Update(func() {
							if v.mainModalState().BlocksNav(false, false) {
								showMain()
								return
							}
							a.MainWindow().CloseTransientPopovers()
							a.AgentRuntime.LeaveExtensions()
							a.LeavePluginRailPage()
							if host.TogglePanelKindShortcut != nil {
								host.TogglePanelKindShortcut(statewf.PanelGit)
							}
							a.PanelSignals().BumpFrame()
							a.SyncStageNav()
							a.SidebarSignals().BumpShortcuts()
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

func buildEditMenu(m locales.Messages, window *mygo.Window, a *state.App, v *view, showMain func()) *mygo.MenuItem {
	return &mygo.MenuItem{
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
			mygo.Separator(),
			{
				Label: m.MenuFindInChat(),
				Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
					window.Update(func() {
						if v.mainModalState().HasBackdrop() {
							showMain()
							return
						}
						a.AgentRuntime.LeaveExtensions()
						a.LeavePluginRailPage()
						a.SyncStageNav()
						a.SidebarSignals().BumpShortcuts()
						a.OpenPaneFind(a.ActivePane())
						showMain()
					})
				},
			},
		},
	}
}
