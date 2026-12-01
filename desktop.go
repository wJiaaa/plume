package main

import (
	_ "embed"
	"net/url"
	"runtime"
	"strings"
	"sync"

	"github.com/egoist/mygo"
)

//go:embed resources/tray-template.png
var trayTemplatePNG []byte

//go:embed resources/tray.png
var trayColorPNG []byte

// parseDeepLinkSessionID 解析 plume://open-session?id=<sessionID> 深链地址。
func parseDeepLinkSessionID(raw string) (string, bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return "", false
	}
	if !strings.EqualFold(u.Scheme, "plume") {
		return "", false
	}
	host := strings.ToLower(u.Host)
	path := strings.Trim(strings.ToLower(u.Path), "/")
	if host != "open-session" && path != "open-session" {
		return "", false
	}
	id := strings.TrimSpace(u.Query().Get("id"))
	if id == "" {
		return "", false
	}
	return id, true
}

// desktopBridge 集中管理主窗口的 MyGo 原生桌面能力：菜单栏、托盘、深链、文件拖放、系统通知与防休眠。
type desktopBridge struct {
	window   *mygo.Window
	app      *app
	tray     *mygo.Tray
	quitting bool

	awakeMu      sync.Mutex
	awakeRelease func()
}

func setupDesktopBridge(window *mygo.Window, a *app) *desktopBridge {
	b := &desktopBridge{window: window, app: a}

	showMain := func() {
		window.Show()
		window.Focus()
	}

	openDeepLink := func(raw string) {
		if sid, ok := parseDeepLinkSessionID(raw); ok {
			showMain()
			window.Update(func() { a.openSession(sid) })
		}
	}

	// 1. 窗口文件拖放 -> 直接添加为输入框附件。
	window.OnFileDrop(func(e *mygo.FileDropEvent) {
		if len(e.Paths) == 0 {
			return
		}
		paths := append([]string(nil), e.Paths...)
		window.Update(func() { a.attachFilePaths(paths) })
	})

	// 2. 系统通知钩子：窗口不在前台时发送桌面通知，点击拉起窗口并跳转会话。
	a.notifyDesktop = func(sessionID, title, body string) {
		if window.IsFocused() || !mygo.NotificationsSupported() {
			return
		}
		n := mygo.NewNotification(mygo.NotificationOptions{
			ID:    "plume-session-" + sessionID,
			Title: title,
			Body:  body,
			Group: "plume-sessions",
		})
		n.OnClick(func() {
			showMain()
			window.Update(func() { a.openSession(sessionID) })
		})
		go func() { _ = n.Show() }()
	}

	// 3. 防休眠钩子：有会话在跑时持有 KeepAwake，全部结束后释放。
	a.setKeepAwake = func(active bool) {
		b.awakeMu.Lock()
		defer b.awakeMu.Unlock()
		if active {
			if b.awakeRelease == nil {
				b.awakeRelease = mygo.Power.KeepAwake("Plume 正在生成回复", false)
			}
			return
		}
		if b.awakeRelease != nil {
			b.awakeRelease()
			b.awakeRelease = nil
		}
	}

	// 4. 应用原生菜单栏。
	mygo.App.SetMenu(buildApplicationMenu(window, a, showMain))

	// 5. 菜单栏 / 系统托盘图标。
	trayIcon := trayColorPNG
	isTemplate := false
	if runtime.GOOS == "darwin" {
		trayIcon = trayTemplatePNG
		isTemplate = true
	}
	trayMenu := mygo.NewMenu([]*mygo.MenuItem{
		{
			Label: "显示 / 隐藏 Plume",
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				if window.IsVisible() && window.IsFocused() {
					window.Hide()
					return
				}
				showMain()
			},
		},
		mygo.Separator(),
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
		{
			Label: "退出 Plume",
			Role:  mygo.RoleQuit,
		},
	})
	if tray, err := mygo.NewTray(mygo.TrayOptions{
		ID:             "plume-tray",
		Icon:           trayIcon,
		IconIsTemplate: isTemplate,
		ToolTip:        "Plume",
		Menu:           trayMenu,
	}); err == nil {
		b.tray = tray
		// macOS 下点红叉隐藏窗口保留后台运行与终端，点 Dock 或托盘恢复；真正退出时放行关闭。
		if runtime.GOOS == "darwin" {
			mygo.App.OnBeforeQuit(func(_ *mygo.QuitEvent) { b.quitting = true })
			mygo.App.OnQuitCanceled(func() { b.quitting = false })
			window.OnClose(func(e *mygo.CloseEvent) {
				if !b.quitting {
					e.PreventDefault()
					window.Hide()
				}
			})
			mygo.App.OnActivate(func(hasVisibleWindows bool) {
				if !hasVisibleWindows {
					showMain()
				}
			})
		}
	}

	// 6. 深链与二次启动唤醒。
	mygo.App.OnOpenURL(openDeepLink)
	mygo.App.OnSecondInstance(func(args []string, _ string) {
		showMain()
		for _, arg := range args {
			if strings.HasPrefix(strings.ToLower(arg), "plume://") {
				openDeepLink(arg)
				break
			}
		}
	})

	window.OnClosed(func() {
		a.setKeepAwake(false)
		a.closeAllTerminals()
	})
	return b
}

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
						window.Update(func() {
							a.panelOpen = !a.panelOpen
							if a.panelOpen && a.activePanelTab() == nil {
								a.newTerminalTab()
							}
						})
					},
				},
				{
					Label:       "项目文件",
					Accelerator: "CmdOrCtrl+P",
					Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
						showMain()
						window.Update(func() {
							a.panelOpen = true
							if existing := a.findPanelTabByKind(panelFiles); existing != nil {
								a.activePanelTabID = existing.id
								return
							}
							cwd := a.currentSessionCWD()
							var extra []string
							if proj := a.currentProject(); proj != nil {
								extra = proj.ExtraFolders()
							}
							a.nextPanelTabID++
							st := &filesPanelState{}
							tab := &panelTab{id: a.nextPanelTabID, kind: panelFiles, files: st}
							a.panelTabs = append(a.panelTabs, tab)
							a.activePanelTabID = tab.id
							a.rebindFilesPanel(st, cwd, extra, true)
						})
					},
				},
				{
					Label:       "Git 面板",
					Accelerator: "CmdOrCtrl+Shift+G",
					Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
						showMain()
						window.Update(func() {
							a.panelOpen = true
							if existing := a.findPanelTabByKind(panelGit); existing != nil {
								a.activePanelTabID = existing.id
								a.refreshGitPanel(existing.git)
								return
							}
							a.nextPanelTabID++
							st := &gitPanelState{cwd: a.currentSessionCWD()}
							tab := &panelTab{id: a.nextPanelTabID, kind: panelGit, git: st}
							a.panelTabs = append(a.panelTabs, tab)
							a.activePanelTabID = tab.id
							a.refreshGitPanel(st)
						})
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
