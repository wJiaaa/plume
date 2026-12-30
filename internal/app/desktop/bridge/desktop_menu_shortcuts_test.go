package bridge

import (
	"context"
	"os"
	"os/exec"
	"slices"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/apptest"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/prefs"
	"plume/internal/infra/locales"
	"plume/internal/plugin/runtime"
)

func TestMain(m *testing.M) {
	if os.Getenv("PLUME_TEST_DESKTOP_BRIDGE") == "1" {
		os.Exit(apptest.Run(m))
	}
	os.Exit(m.Run())
}

func TestDesktopBridgeLocaleAndFocus(t *testing.T) {
	// App.Run 会接管整个进程的语言订阅，隔离运行以免干扰同包 ui.Tester 的切语测试。
	if !mygo.App.IsReady() {
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^"+t.Name()+"$", "-test.timeout=30s")
		cmd.Env = append(os.Environ(), "PLUME_TEST_DESKTOP_BRIDGE=1", "MYGO_LOCALE=en")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("无头桌面桥接测试失败 %v\n%s", err, out)
		}
		return
	}
	t.Run("插件跟随显示语言", testDesktopPluginLocale)
	t.Run("通知读取即时聚焦状态", testDesktopNotificationFocus)
}

func setupTestDesktopBridge(t *testing.T, h *Host, rt *pluginruntime.Runtime) (*state.App, *mygo.Window) {
	t.Helper()
	h.SaveCurrentSessionPanelState = func() {}
	h.CloseAllSessionTerminals = func() {}
	h.StartAutoUpdateLoop = func(stop <-chan struct{}) { <-stop }
	a := &state.App{Prefs: prefs.NewStore(prefs.DefaultPreferences())}
	window := mygo.NewWindow(mygo.WindowOptions{Hidden: true})
	mygo.RunOnMain(func() {
		b := SetupDesktopBridge(window, a, h, rt, &DeepLinkBuffer{})
		if b.tray != nil {
			t.Cleanup(b.tray.Destroy)
		}
	})
	t.Cleanup(window.Destroy)
	return a, window
}

func testDesktopPluginLocale(t *testing.T) {
	rt := pluginruntime.New(t.TempDir(), nil)
	t.Cleanup(func() {
		mygo.App.SetLanguages()
		mygo.App.SetLocale("en")
		if err := rt.Close(context.Background()); err != nil {
			t.Error(err)
		}
	})
	// 模拟系统偏好英文、当前仅有中文译文，用户选中的法语也须回退到中文。
	mygo.App.SetLanguages("zh-Hans")
	mygo.App.SetLocale("fr")
	rt.SetLocale("en")
	var titles []string
	a, window := setupTestDesktopBridge(t, &Host{
		RefreshPopoutTitles: func(locale string) { titles = append(titles, locale) },
	}, rt)
	check := func(chosen, shown string, wantTitles ...string) {
		t.Helper()
		if got := CurrentChosenLocale(a); got != chosen {
			t.Errorf("设置选择态 = %q，期望 %q", got, chosen)
		}
		if got := mygo.App.Locale(); got != shown {
			t.Fatalf("显示语言 = %q，期望 %q", got, shown)
		}
		if got := rt.Host().CurrentLocale(); got != shown {
			t.Errorf("选择 %q 后插件语言 = %q，显示语言 = %q", chosen, got, shown)
		}
		mygo.RunOnMain(func() {
			if !slices.Equal(titles, wantTitles) {
				t.Errorf("弹窗标题刷新 = %v，期望 %v", titles, wantTitles)
			}
		})
	}
	check("fr", "zh-Hans")
	ChangeLocale(a, "de")
	check("de", "zh-Hans")
	ChangeLocale(a, "")
	check("", "zh-Hans")
	mygo.App.SetLanguages("zh-Hans", "en")
	check("", "en", "en")
	ChangeLocale(a, "zh-CN")
	check("zh-CN", "zh-Hans", "en", "zh-Hans")
	ChangeLocale(a, "zh-Hans")
	check("zh-Hans", "zh-Hans", "en", "zh-Hans")
	window.Destroy()
	mygo.App.SetLocale("en")
	mygo.RunOnMain(func() {
		if rt.Host().CurrentLocale() != "zh-Hans" || len(titles) != 2 {
			t.Errorf("主窗关闭后仍在转发语言或刷新标题，插件语言 = %q，标题 = %v", rt.Host().CurrentLocale(), titles)
		}
	})
}

func testDesktopNotificationFocus(t *testing.T) {
	checks := 0
	h := &Host{HasFocusedPopoutWindow: func() bool {
		checks++
		return true
	}}
	a, window := setupTestDesktopBridge(t, h, nil)
	mygo.RunOnMain(func() {
		ChangeLocale(a, "zh-Hans")
		if mygo.App.Locale() != "zh-Hans" {
			t.Error("未启用插件时也应能切换界面语言")
		}
		window.Focus()
		win := &fakeFocusWin{nativeFocused: true}
		offFocus, offBlur := bindMainWindowFocusBridge(a, h, win)
		defer offFocus()
		defer offBlur()
		win.onBlurFn()
		a.Host.NotifyDesktop("test", "", "")
		if checks != 1 {
			t.Errorf("失焦当帧应继续检查弹出窗，实际检查 %d 次", checks)
		}
		window.Blur()
		win.nativeFocused = false
		win.onFocusFn()
		a.Host.NotifyDesktop("test", "", "")
		if checks != 1 {
			t.Errorf("获焦当帧应立即跳过通知，实际累计检查 %d 次", checks)
		}
	})
}

func findMenuItemByLabel(items []*mygo.MenuItem, label string) *mygo.MenuItem {
	for _, it := range items {
		if it == nil {
			continue
		}
		if it.Label == label {
			return it
		}
		if sub := findMenuItemByLabel(it.Submenu, label); sub != nil {
			return sub
		}
	}
	return nil
}

func TestApplicationMenuGitShortcutIsRAndCmdBIgnoredInStandalonePages(t *testing.T) {
	m := locales.In("zh-Hans")
	a := &state.App{
		SidebarOpen: true,
	}
	menu := BuildApplicationMenuFor(m, nil, a, nil, func() {})
	if menu == nil {
		t.Fatal("BuildApplicationMenuFor 不应返回 nil")
	}
	gitItem := findMenuItemByLabel(menu.Items(), m.MenuGitPanel())
	if gitItem == nil {
		t.Fatalf("应用菜单应包含「%s」项", m.MenuGitPanel())
	}
	if gitItem.Accelerator != "CmdOrCtrl+Shift+R" {
		t.Fatalf("Git 面板菜单快捷键应为 CmdOrCtrl+Shift+R，实际=%q", gitItem.Accelerator)
	}

	sidebarItem := findMenuItemByLabel(menu.Items(), m.MenuToggleSidebar())
	if sidebarItem == nil || sidebarItem.Accelerator != "CmdOrCtrl+B" {
		t.Fatalf("侧栏切换菜单项异常：%+v", sidebarItem)
	}
}

type fakeFocusWin struct {
	nativeFocused bool
	onFocusFn     func()
	onBlurFn      func()
	updates       int
}

func (w *fakeFocusWin) IsFocused() bool { return w.nativeFocused }
func (w *fakeFocusWin) OnFocus(fn func()) func() {
	w.onFocusFn = fn
	return func() { w.onFocusFn = nil }
}
func (w *fakeFocusWin) OnBlur(fn func()) func() { w.onBlurFn = fn; return func() { w.onBlurFn = nil } }
func (w *fakeFocusWin) Update(fn func()) {
	w.updates++
	if fn != nil {
		fn()
	}
}

func TestMainWindowFocusBridgeHandlesBlurImmediately(t *testing.T) {
	popoutNotified := 0
	focusCallback := 0
	a := &state.App{}
	a.MainWindow().ShiftHeld = true
	a.Host.NotifyPopoutWindows = func() { popoutNotified++ }
	h := &Host{
		OnMainWindowFocused: func() { focusCallback++ },
	}
	win := &fakeFocusWin{nativeFocused: true}
	offFocus, offBlur := bindMainWindowFocusBridge(a, h, win)
	defer offFocus()
	defer offBlur()

	if !a.Host.IsWindowFocused() {
		t.Fatal("初始聚焦窗口应返回 true")
	}

	// 即使系统原生 win.IsFocused() 延迟一帧尚未变成 false，OnBlur 当帧仍必须立刻返回 false 并经 Update 通知弹出窗与浮层域。
	win.onBlurFn()
	if a.Host.IsWindowFocused() {
		t.Fatal("OnBlur 触发后 IsWindowFocused 必须立即返回 false")
	}
	if a.MainWindow().ShiftHeld {
		t.Fatal("OnBlur 触发后应清零 ShiftHeld")
	}
	if win.updates == 0 || popoutNotified == 0 {
		t.Fatalf("OnBlur 应立即触发 Update 与弹出窗刷新：updates=%d pop=%d", win.updates, popoutNotified)
	}

	// 重新获焦后立即恢复为 true 并通知 OnMainWindowFocused。
	win.onFocusFn()
	if !a.Host.IsWindowFocused() || focusCallback != 1 {
		t.Fatalf("OnFocus 后应恢复聚焦态并调用 OnMainWindowFocused：focused=%v cb=%d", a.Host.IsWindowFocused(), focusCallback)
	}
}

func TestWindowsCaptionButtonsMyGo1InteractionAndReactivity(t *testing.T) {
	a := &state.App{Prefs: prefs.NewStore(prefs.DefaultPreferences())}
	minClicks, maxClicks, closeClicks := 0, 0, 0
	m := locales.In("zh-Hans")

	tester := ui.NewTester(func() {
		newView(a, nil).buildWindowsCaptionButtonsForLive(
			38, "testwin", nil, nil,
			func() { minClicks++ },
			func() { maxClicks++ },
			func() { closeClicks++ },
		)
	}, 260, 60)
	tester.SetLocale("zh-Hans")
	tester.Frame()

	if err := tester.Click(m.WindowMinimizeLabel()); err != nil {
		t.Fatalf("点击最小化按钮失败：%v", err)
	}
	if err := tester.Click(m.WindowMaximizeLabel()); err != nil {
		t.Fatalf("点击最大化按钮失败：%v", err)
	}
	if err := tester.Click(m.WindowCloseLabel()); err != nil {
		t.Fatalf("点击关闭按钮失败：%v", err)
	}
	if minClicks != 1 || maxClicks != 1 || closeClicks != 1 {
		t.Fatalf("窗口控制钮回调次数异常：min=%d max=%d close=%d", minClicks, maxClicks, closeClicks)
	}
	if u := tester.Untracked(); len(u) > 0 {
		t.Fatalf("检测到 Untracked 信号读取: %v", u)
	}
	if w := tester.OwnedWrites(); len(w) > 0 {
		t.Fatalf("检测到 OwnedWrites 违规写入: %v", w)
	}
	if sf := tester.StaticEffects(); len(sf) > 0 {
		t.Fatalf("检测到 StaticEffects 死监听: %v", sf)
	}
}

func TestNewChatBridgeActionUsesOpenLooseNewChatOverOpenSession(t *testing.T) {
	a := &state.App{Prefs: prefs.NewStore(prefs.DefaultPreferences())}
	a.MainWindow().CmdK.SetOpen(true)
	a.Settings.SetOpen(true)
	looseCalls := 0
	openSessionCalls := 0
	v := newView(a, &Host{
		OpenLooseNewChat: func() { looseCalls++ },
		OpenSession:      func(string) { openSessionCalls++ },
	})
	if !v.triggerNewChatAction() {
		t.Fatal("无阻塞模态时菜单/托盘新对话动作应放行")
	}
	if looseCalls != 1 || openSessionCalls != 0 {
		t.Fatalf("原生菜单/托盘新对话应优先调用 OpenLooseNewChat：loose=%d openSession=%d", looseCalls, openSessionCalls)
	}
	if a.MainWindow().CmdK.IsOpen() || a.Settings.SettingsOpen {
		t.Fatalf("触发新对话后应关闭设置与 Cmd+K：cmdk=%v settings=%v", a.MainWindow().CmdK.IsOpen(), a.Settings.SettingsOpen)
	}
}
