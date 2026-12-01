package main

import (
	_ "embed"
	"net/url"
	"runtime"
	"sort"
	"strings"
	"sync"

	"github.com/egoist/mygo"

	"plume/internal/locales"
	"plume/internal/session"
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

// desktopBridge 集中管理主窗口的 MyGo 原生桌面能力：菜单栏、托盘、深链、文件拖放、系统通知、防休眠、多窗口协调与自动更新停止。
type desktopBridge struct {
	window           *mygo.Window
	app              *app
	tray             *mygo.Tray
	quitting         bool
	stopUpdate       chan struct{}
	stopOnce         sync.Once
	offLocaleChanged func()

	awakeMu      sync.Mutex
	awakeRelease func()
}

// currentChosenLocale 返回用户手动选定的界面语言标签，跟随系统时返回 ""。
func (a *app) currentChosenLocale() string {
	if a.chosenLocale == nil {
		return ""
	}
	return a.chosenLocale()
}

// changeLocale 切换界面语言；传 "" 表示跟随系统语言。
func (a *app) changeLocale(tag string) {
	if a.setLocale == nil {
		return
	}
	a.setLocale(tag)
}

// recentSessionsForTray 返回最多 limit 条未归档会话（按最近更新倒序），供系统托盘「最近会话」子菜单使用。
func recentSessionsForTray(sessions []session.Summary, limit int) []session.Summary {
	if limit <= 0 {
		limit = 8
	}
	out := make([]session.Summary, 0, min(len(sessions), limit))
	for _, s := range sessions {
		if s.Archived {
			continue
		}
		out = append(out, s)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].UpdatedAt > out[j].UpdatedAt })
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

func (b *desktopBridge) buildTrayMenu(showMain func()) *mygo.Menu {
	return b.buildTrayMenuFor(locales.In(mygo.App.Locale()), showMain)
}

func (b *desktopBridge) buildTrayMenuFor(m locales.Messages, showMain func()) *mygo.Menu {
	recent := recentSessionsForTray(b.app.sessions, 8)
	var recentItems []*mygo.MenuItem
	if len(recent) == 0 {
		recentItems = []*mygo.MenuItem{{
			Label:    m.TrayNoSessions(),
			Disabled: true,
		}}
	} else {
		for _, s := range recent {
			sid := s.ID
			title := strings.TrimSpace(s.Title)
			if title == "" {
				title = m.TrayNewSessionFallback()
			}
			if r := []rune(title); len(r) > 32 {
				title = string(r[:32]) + "…"
			}
			recentItems = append(recentItems, &mygo.MenuItem{
				Label: title,
				Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
					showMain()
					b.window.Update(func() { b.app.openSession(sid) })
				},
			})
		}
	}

	return mygo.NewMenu([]*mygo.MenuItem{
		{
			Label: m.TrayToggleWindow(),
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				if b.window.IsVisible() && b.window.IsFocused() {
					b.window.Hide()
					return
				}
				showMain()
			},
		},
		mygo.Separator(),
		{
			Label:       m.MenuNewChat(),
			Accelerator: "CmdOrCtrl+N",
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				showMain()
				b.window.Update(func() { b.app.openSession("") })
			},
		},
		{
			Label:   m.TrayRecentSessions(),
			Type:    mygo.MenuItemSubmenu,
			Submenu: recentItems,
		},
		{
			Label:       m.MenuCommandPalette(),
			Accelerator: "CmdOrCtrl+K",
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				showMain()
				b.window.Update(func() {
					b.app.closeTransientPopovers()
					b.app.cmdKOpen = true
					b.app.cmdKQuery = ""
					b.app.cmdKActive = 0
				})
			},
		},
		{
			Label:       m.MenuSettings(),
			Accelerator: "CmdOrCtrl+,",
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				showMain()
				b.window.Update(func() {
					b.app.closeTransientPopovers()
					b.app.settingsOpen = true
				})
			},
		},
		{
			Label: m.TrayCheckUpdates(),
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				showMain()
				b.window.Update(func() { b.app.openAboutAndCheckUpdates() })
			},
		},
		mygo.Separator(),
		{
			Label:   m.TrayLaunchAtLogin(),
			Type:    mygo.MenuItemCheckbox,
			Checked: b.app.isOpenAtLogin(),
			Click: func(item *mygo.MenuItem, _ *mygo.Window) {
				next := item.Checked
				b.window.Update(func() { b.app.toggleOpenAtLogin(next) })
			},
		},
		mygo.Separator(),
		{
			Label: m.TrayQuitApp(),
			Role:  mygo.RoleQuit,
		},
	})
}

func setupDesktopBridge(window *mygo.Window, a *app) *desktopBridge {
	b := &desktopBridge{window: window, app: a, stopUpdate: make(chan struct{})}

	showMain := func() {
		window.Show()
		window.Focus()
	}

	a.mainWindowBounds = func() mygo.Rectangle { return window.Bounds() }
	a.focusMainWindow = showMain
	a.openAtLogin = mygo.App.OpenAtLogin
	a.setOpenAtLogin = mygo.App.SetOpenAtLogin
	a.chosenLocale = mygo.App.ChosenLocale
	a.setLocale = mygo.App.SetLocale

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
				b.awakeRelease = mygo.Power.KeepAwake(locales.PowerKeepAwakeReason(), false)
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

	// 5. 菜单栏 / 系统托盘图标（含动态「最近会话」子菜单、「检查更新…」与「开机时启动」）。
	trayIcon := trayColorPNG
	isTemplate := false
	if runtime.GOOS == "darwin" {
		trayIcon = trayTemplatePNG
		isTemplate = true
	}
	if tray, err := mygo.NewTray(mygo.TrayOptions{
		ID:             "plume-tray",
		Icon:           trayIcon,
		IconIsTemplate: isTemplate,
		ToolTip:        "Plume",
		Menu:           b.buildTrayMenu(showMain),
	}); err == nil {
		b.tray = tray
		a.refreshTray = func() {
			if b.tray != nil {
				b.tray.SetMenu(b.buildTrayMenu(showMain))
			}
		}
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

	// 6. 语言变化时重建自定义标签的原生菜单栏与系统托盘菜单（带 Role 的菜单项由 MyGo 自动同步）。
	b.offLocaleChanged = mygo.App.OnLocaleChanged(func(locale string) {
		m := locales.In(locale)
		mygo.App.SetMenu(buildApplicationMenuFor(m, window, a, showMain))
		if b.tray != nil {
			b.tray.SetMenu(b.buildTrayMenuFor(m, showMain))
		}
	})

	// 7. 深链与二次启动唤醒。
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
		if b.offLocaleChanged != nil {
			b.offLocaleChanged()
		}
		b.stopOnce.Do(func() { close(b.stopUpdate) })
		a.setKeepAwake(false)
		a.closeAllSessionTerminals()
	})
	go a.startAutoUpdateLoop(b.stopUpdate)
	return b
}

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
			Label: m.MenuFile(),
			Submenu: []*mygo.MenuItem{
				{
					Label:       m.MenuNewChat(),
					Accelerator: "CmdOrCtrl+N",
					Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
						showMain()
						window.Update(func() { a.openSession("") })
					},
				},
				{
					Label:       m.MenuCommandPalette(),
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
						showMain()
						window.Update(func() { a.sidebarOpen = !a.sidebarOpen })
					},
				},
				{
					Label:       m.MenuToggleTerminal(),
					Accelerator: "Ctrl+`",
					Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
						showMain()
						window.Update(func() { a.togglePanelKindShortcut(nil, panelTerminal) })
					},
				},
				{
					Label:       m.MenuProjectFiles(),
					Accelerator: "CmdOrCtrl+P",
					Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
						showMain()
						window.Update(func() { a.togglePanelKindShortcut(nil, panelFiles) })
					},
				},
				{
					Label:       m.MenuGitPanel(),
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
			Label: m.MenuWindow(),
			Submenu: []*mygo.MenuItem{
				{Role: mygo.RoleMinimize},
				{Role: mygo.RoleZoom},
			},
		},
	)
	return mygo.NewMenu(top)
}
