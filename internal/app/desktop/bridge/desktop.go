// desktop.go 负责桌面端深链接解析、界面语言切换、关窗隐藏托盘与原生系统集成初始化。
package bridge

import (
	"context"
	"net/url"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"

	"plume/internal/infra/locales"
	"plume/internal/plugin/runtime"
)

// parseDeepLinkSessionID 解析 plume://open-session?id=<sessionID> 深链地址。
func ParseDeepLinkSessionID(raw string) (string, bool) {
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

// DesktopBridge 集中管理主窗口的 MyGo 原生桌面能力：菜单栏、托盘、深链、文件拖放、系统通知、防休眠、多窗口协调与自动更新停止。
type DesktopBridge struct {
	window           *mygo.Window
	App              *state.App
	tray             *mygo.Tray
	quitting         bool
	hideAfterFS      bool
	stopUpdate       chan struct{}
	stopOnce         sync.Once
	offLocaleChanged func()
	offFocus         func()
	offBlur          func()

	awakeMu      sync.Mutex
	awakeRelease func()
}

type windowFocusTarget interface {
	IsFocused() bool
	OnFocus(func()) func()
	OnBlur(func()) func()
	Update(func())
	Invalidate()
}

// bindMainWindowFocusBridge 同步维护主窗口聚焦状态，并在获焦/失焦瞬间立即触发主窗与弹出窗重绘，
// 确保 ops/ssh、web/preview 等后台状态消费者在失焦当帧立刻感知。
func bindMainWindowFocusBridge(a *state.App, win windowFocusTarget) (offFocus, offBlur func()) {
	var focusState atomic.Int32 // 0: 跟随原生 IsFocused, 1: 已获焦, -1: 已失焦
	a.IsWindowFocused = func() bool {
		switch focusState.Load() {
		case 1:
			return true
		case -1:
			return false
		default:
			return win.IsFocused()
		}
	}
	offFocus = win.OnFocus(func() {
		focusState.Store(1)
		win.Update(func() {
			if a.Bus.OnMainWindowFocused != nil {
				a.Bus.OnMainWindowFocused()
			}
			if a.Bus.NotifyPopoutWindows != nil {
				a.Bus.NotifyPopoutWindows()
			}
		})
		win.Invalidate()
	})
	offBlur = win.OnBlur(func() {
		focusState.Store(-1)
		win.Update(func() {
			a.ShiftHeld = false
			if a.Bus.NotifyPopoutWindows != nil {
				a.Bus.NotifyPopoutWindows()
			}
		})
		win.Invalidate()
	})
	return offFocus, offBlur
}

// currentChosenLocale 返回用户手动选定的界面语言标签，跟随系统时返回 ""。
func (a *view) currentChosenLocale() string {
	if a.ChosenLocale == nil {
		return ""
	}
	return a.ChosenLocale()
}

// changeLocale 切换界面语言；传 "" 表示跟随系统语言。
func (a *view) changeLocale(tag string) {
	if a.SetLocale == nil {
		return
	}
	a.SetLocale(tag)
}

func SetupDesktopBridge(window *mygo.Window, a *state.App, pluginRT *pluginruntime.Runtime) *DesktopBridge {
	b := &DesktopBridge{window: window, App: a, stopUpdate: make(chan struct{})}
	v := &view{App: a}

	showMain := func() {
		window.Show()
		window.Focus()
	}

	a.MainWindowBounds = func() mygo.Rectangle { return window.Bounds() }
	a.FocusMainWindow = showMain
	a.MinimizeMainWindow = window.Minimize
	a.ToggleMaximizeMainWindow = window.ToggleMaximize
	a.CloseMainWindow = window.Close
	a.NewWebView = window.NewWebView
	kit.PrewarmDesktopAppProbes(func() {
		select {
		case <-b.stopUpdate:
			return
		default:
		}
		window.Update(func() { a.Bus.NotifyPopoutWindows() })
	})
	a.OpenAtLogin = mygo.App.OpenAtLogin
	a.SetOpenAtLogin = mygo.App.SetOpenAtLogin
	a.ChosenLocale = mygo.App.ChosenLocale
	a.SetLocale = mygo.App.SetLocale

	openDeepLink := func(raw string) {
		if sid, ok := ParseDeepLinkSessionID(raw); ok {
			window.Update(func() {
				if _, exists := a.FindSession(sid); !exists {
					return
				}
				if v.hasBlockingNavModal(true, true) {
					showMain()
					return
				}
				a.SettingsOpen = false
				a.CmdKOpen = false
				a.CloseTransientPopovers()
				a.Bus.OpenSession(sid)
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
		window.Update(func() { v.dispatchFileDrop(paths, x, y) })
	})
	// 1b. 订阅主窗口获焦/失焦事件：获焦时刷新外部命令与预览缓存，失焦时立即同步聚焦态并触发重绘。
	b.offFocus, b.offBlur = bindMainWindowFocusBridge(a, window)

	// 2. 系统通知钩子：遵循用户通知开关，且所有 Plume 窗口均不在前台时发送桌面通知，点击拉起窗口并跳转会话。
	a.NotifyDesktop = func(sessionID, title, body string) {
		if !a.Prefs.NotificationsEnabled() || window.IsFocused() || a.Bus.HasFocusedPopoutWindow() || !mygo.NotificationsSupported() {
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
				if v.hasBlockingNavModal(true, true) {
					showMain()
					return
				}
				a.SettingsOpen = false
				a.CmdKOpen = false
				a.CloseTransientPopovers()
				a.Bus.OpenSession(sessionID)
				showMain()
			})
		})
		go func() { _ = n.Show() }()
	}

	// 3. 防休眠钩子：有会话在跑时持有 KeepAwake，全部结束后释放。
	a.SetKeepAwake = func(active bool) {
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
			mygo.App.SetMenu(BuildApplicationMenuFor(m, window, a, showMain))
		}
		if b.tray != nil {
			b.tray.SetMenu(b.BuildTrayMenuFor(m, showMain))
		}
		a.Bus.NotifyPopoutWindows()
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
		a.Bus.SaveCurrentSessionPanelState()
		if b.offLocaleChanged != nil {
			b.offLocaleChanged()
		}
		if b.offFocus != nil {
			b.offFocus()
		}
		if b.offBlur != nil {
			b.offBlur()
		}
		b.stopOnce.Do(func() { close(b.stopUpdate) })
		a.SetKeepAwake(false)
		a.Bus.CloseAllSessionTerminals()
		if pluginRT != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			_ = pluginRT.Close(ctx)
		}
	})
	go a.Bus.StartAutoUpdateLoop(b.stopUpdate)
	return b
}
