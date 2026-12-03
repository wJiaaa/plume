// desktop.go 负责桌面端深链接解析、界面语言切换、关窗隐藏托盘与原生系统集成初始化。
package app

import (
	"context"
	"net/url"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"

	"plume/internal/locales"
	"plume/internal/pluginruntime"
)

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
	hideAfterFS      bool
	stopUpdate       chan struct{}
	stopOnce         sync.Once
	offLocaleChanged func()
	offFocus         func()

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

func setupDesktopBridge(window *mygo.Window, a *app, pluginRT *pluginruntime.Runtime) *desktopBridge {
	b := &desktopBridge{window: window, app: a, stopUpdate: make(chan struct{})}

	showMain := func() {
		window.Show()
		window.Focus()
	}

	a.mainWindowBounds = func() mygo.Rectangle { return window.Bounds() }
	a.focusMainWindow = showMain
	a.minimizeMainWindow = window.Minimize
	a.toggleMaximizeMainWindow = window.ToggleMaximize
	a.closeMainWindow = window.Close
	a.newWebView = window.NewWebView
	prewarmDesktopAppProbes(func() {
		select {
		case <-b.stopUpdate:
			return
		default:
		}
		window.Update(func() { a.notifyPopoutWindows() })
	})
	a.openAtLogin = mygo.App.OpenAtLogin
	a.isWindowFocused = window.IsFocused
	a.setOpenAtLogin = mygo.App.SetOpenAtLogin
	a.chosenLocale = mygo.App.ChosenLocale
	a.setLocale = mygo.App.SetLocale

	openDeepLink := func(raw string) {
		if sid, ok := parseDeepLinkSessionID(raw); ok {
			window.Update(func() {
				if _, exists := a.findSession(sid); !exists {
					return
				}
				if a.hasBlockingNavModal(true, true) {
					showMain()
					return
				}
				a.settingsOpen = false
				a.cmdKOpen = false
				a.closeTransientPopovers()
				a.openSession(sid)
				showMain()
			})
		}
	}

	// 1. 窗口文件拖放 -> 按落点分发给终端、文件树或输入框附件。
	window.OnFileDrop(func(e *mygo.FileDropEvent) {
		if len(e.Paths) == 0 {
			return
		}
		paths := append([]string(nil), e.Paths...)
		x, y := float32(e.X), float32(e.Y)
		window.Update(func() { a.dispatchFileDrop(paths, x, y) })
	})
	// 1b. 主窗口重新获焦时失效外部命令缓存，并在命令设置页打开时触发一次磁盘刷新。
	b.offFocus = window.OnFocus(func() {
		window.Update(func() { a.onMainWindowFocused() })
	})

	// 2. 系统通知钩子：遵循用户通知开关，且所有 Plume 窗口均不在前台时发送桌面通知，点击拉起窗口并跳转会话。
	a.notifyDesktop = func(sessionID, title, body string) {
		if !a.prefs.notificationsEnabled() || window.IsFocused() || a.hasFocusedPopoutWindow() || !mygo.NotificationsSupported() {
			return
		}
		n := mygo.NewNotification(mygo.NotificationOptions{
			ID:    "plume-session-" + sessionID,
			Title: title,
			Body:  body,
			Group: "plume-sessions",
		})
		n.OnClick(func() {
			window.Update(func() {
				if a.hasBlockingNavModal(true, true) {
					showMain()
					return
				}
				a.settingsOpen = false
				a.cmdKOpen = false
				a.closeTransientPopovers()
				a.openSession(sessionID)
				showMain()
			})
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

	// 4. 原生菜单栏：Windows 不挂应用菜单以防按 Alt 误弹原生菜单栏，由窗口根视图统一接管快捷键。
	if runtime.GOOS != "windows" {
		mygo.App.SetMenu(buildApplicationMenu(window, a, showMain))
	} else {
		window.SetAutoHideMenuBar(true)
	}

	// 5. 系统托盘（左键显隐 + 右键完整菜单）与关窗隐藏到托盘（macOS 与 Windows 统一保留后台任务与终端）。
	b.setupTray(showMain)
	if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
		mygo.App.OnBeforeQuit(func(_ *mygo.QuitEvent) { b.quitting = true })
		mygo.App.OnQuitCanceled(func() { b.quitting = false })
		window.OnLeaveFullScreen(func() {
			if b.hideAfterFS {
				b.hideAfterFS = false
				window.Hide()
			}
		})
		window.OnClose(func(e *mygo.CloseEvent) {
			if b.quitting {
				return
			}
			e.PreventDefault()
			// macOS 全屏下直接 Hide 会留下黑屏空间，先退出全屏再隐藏。
			if runtime.GOOS == "darwin" && window.IsFullScreen() {
				b.hideAfterFS = true
				window.SetFullScreen(false)
				return
			}
			window.Hide()
		})
		if runtime.GOOS == "darwin" {
			mygo.App.OnActivate(func(hasVisibleWindows bool) {
				if !hasVisibleWindows {
					showMain()
				}
			})
		}
	}

	// 6. 语言变化时重建自定义标签的原生菜单栏与系统托盘菜单。
	b.offLocaleChanged = mygo.App.OnLocaleChanged(func(locale string) {
		m := locales.In(locale)
		if runtime.GOOS != "windows" {
			mygo.App.SetMenu(buildApplicationMenuFor(m, window, a, showMain))
		}
		if b.tray != nil {
			b.tray.SetMenu(b.buildTrayMenuFor(m, showMain))
		}
		a.notifyPopoutWindows()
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
		a.saveCurrentSessionPanelState()
		if b.offLocaleChanged != nil {
			b.offLocaleChanged()
		}
		if b.offFocus != nil {
			b.offFocus()
		}
		b.stopOnce.Do(func() { close(b.stopUpdate) })
		a.setKeepAwake(false)
		a.closeAllSessionTerminals()
		if pluginRT != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			_ = pluginRT.Close(ctx)
		}
	})
	go a.startAutoUpdateLoop(b.stopUpdate)
	return b
}
