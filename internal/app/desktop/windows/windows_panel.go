// windows_panel.go 负责独立工具面板弹出窗口的身份模型、脱离、回停靠、关闭、Toast 路由与视图渲染。
package windows

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/desktop/bridge"
	"plume/internal/app/desktop/overlays"
	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	stateoverlay "plume/internal/app/state/interaction/overlay"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// PanelPopoutWindow 表示从主窗口面板区弹出的独立面板窗口，仅持有窗口标识、纯身份标签引用与原生 OS 窗口句柄。
type PanelPopoutWindow struct {
	ID            int
	WindowID      string
	TabRef        statewf.PanelTabRef
	Win           state.PopoutWindow
	Scope         *state.WindowScope
	AlwaysOnTop   bool
	Docking       bool
	Closing       bool
	PendingToasts []ui.Toast
}

func (pw *PanelPopoutWindow) windowID() string {
	if pw == nil {
		return ""
	}
	if pw.WindowID != "" {
		return pw.WindowID
	}
	return state.PanelWindowID(pw.ID)
}

// EnsureScope 惰性关联并返回本独立面板窗口专属的 WindowScope（当 a 非空时登记到 App 窗口表并绑定 Win 句柄）。
func (pw *PanelPopoutWindow) EnsureScope(a *state.App) *state.WindowScope {
	if pw == nil {
		return nil
	}
	winID := pw.windowID()
	if pw.WindowID == "" {
		pw.WindowID = winID
	}
	if a != nil {
		pw.Scope = a.EnsureWindow(winID, true)
	} else if pw.Scope == nil {
		pw.Scope = &state.WindowScope{
			WindowID: winID,
			Popout:   true,
		}
	}
	if pw.Win != nil {
		pw.Scope.Win = pw.Win
	}
	return pw.Scope
}

func (a *view) disposePanelScope(pw *PanelPopoutWindow) {
	if a == nil || pw == nil {
		return
	}
	winID := pw.windowID()
	if pw.Scope != nil {
		a.app.DisposeWindowIf(winID, pw.Scope)
		return
	}
	a.app.DisposeWindow(winID)
}

func (a *view) popoutPanelTab(tabID int) {
	if a == nil || tabID <= 0 || a.host.DetachPanelTab == nil {
		return
	}
	id := a.host.nextPanelWinID + 1
	winID := state.PanelWindowID(id)
	ref, ok := a.host.DetachPanelTab(tabID, winID)
	if !ok || !ref.Valid() {
		return
	}
	a.host.nextPanelWinID = id
	if ref.Owner.WindowID == "" {
		ref = ref.WithWindow(winID)
	}
	if a.app != nil && a.app.Host.ClosePanelAddMenu != nil {
		a.app.Host.ClosePanelAddMenu()
	}

	pw := &PanelPopoutWindow{
		ID:       id,
		WindowID: winID,
		TabRef:   ref,
	}
	pwScope := pw.EnsureScope(a.app)

	tabLabel := ""
	if a.host.PanelTabLabel != nil {
		tabLabel = a.host.PanelTabLabel(ref, locales.In(locales.ActiveLocale()))
	}
	opts := mygo.WindowOptions{
		Title:     tabLabel + " — Plume",
		Width:     720,
		Height:    560,
		MinWidth:  360,
		MinHeight: 300,
		Content:   ui.View(func() { a.buildPanelWindowView(pw) }),
	}
	a.applyPopoutPlatformWindowOptions(&opts)
	if a.app.Host.MainWindowBounds != nil {
		if mb := a.app.Host.MainWindowBounds(); mb.Width > 0 && mb.Height > 0 {
			step := (len(a.host.panelWindows) % 6) * 32
			opts.X = mb.X + 72 + step
			opts.Y = mb.Y + 72 + step
		}
	}

	factory := a.app.Host.NewPopoutWindow
	if factory == nil {
		factory = DefaultPopoutWindowFactory
	}
	win := factory(opts)
	if win == nil {
		// 因为窗口工厂可能返回 nil，所以先清理临时 WindowScope，并优先将已脱离标签回停靠（失败则释放）以避免标签孤立。
		a.disposePanelScope(pw)
		recovered := false
		if a.host.DockPanelTab != nil {
			_, recovered = a.host.DockPanelTab(ref.ID, statewf.PanelOwnerKey{
				WindowID:  state.MainWindowID,
				SessionID: ref.Owner.SessionID,
			})
		}
		if !recovered && a.host.ClosePanelTab != nil {
			a.host.ClosePanelTab(ref.ID, true)
		}
		a.app.BumpPanelGeom()
		a.app.SyncStageNav()
		a.app.PanelSignals().BumpFrame()
		return
	}
	if a.effectivePopoutOS() == "windows" {
		if mw, ok := win.(interface{ SetAutoHideMenuBar(bool) }); ok {
			mw.SetAutoHideMenuBar(true)
		}
	}
	if a.host.BindPopoutWebViewFactory != nil {
		if wv, ok := win.(interface {
			NewWebView(mygo.WebViewOptions) (*mygo.WebView, error)
		}); ok {
			a.host.BindPopoutWebViewFactory(ref.ID, wv.NewWebView)
		}
	}
	pw.Win = win
	pwScope.Win = win
	a.host.panelWindows = append(a.host.panelWindows, pw)

	rt := a.app.RT
	host := a.host.orEmpty()
	win.OnClose(func(e *mygo.CloseEvent) {
		if pw.Closing || pw.Docking {
			return
		}
		if host.PanelTabNeedsCloseConfirm != nil && host.PanelTabNeedsCloseConfirm(pw.TabRef.ID) {
			e.PreventDefault()
			rt.PostUI(func() {
				// 因为异步投递期间窗口可能已关闭或回停靠，所以再次守卫避免写入过期确认框。
				if pw.Closing || pw.Docking {
					return
				}
				closeTitle := ""
				if host.PanelTabLabel != nil {
					closeTitle = host.PanelTabLabel(pw.TabRef, locales.In(locales.ActiveLocale()))
				}
				mainWin := a.app.MainWindow()
				mainWin.Confirms.SetTerminalClose(&stateoverlay.TerminalCloseConfirmState{
					TabID: pw.TabRef.ID,
					Title: closeTitle,
				})
				a.app.PanelSignals().BumpPanelModal()
				if a.app.Host.FocusMainWindow != nil {
					a.app.Host.FocusMainWindow()
				}
			})
			return
		}
		if (strings.HasPrefix(pw.TabRef.Kind, "ext:") || pw.TabRef.Kind == string(statewf.PanelSideChat)) && host.ClosePanelTab != nil {
			// 因为契约插件面板或原生侧边聊天可能声明关闭前确认守卫（如删除非空侧聊子会话），
			// 所以原生关窗须先阻止系统直接销毁，统一经 ClosePanelTab(tabID, false) 走关闭守卫链路。
			e.PreventDefault()
			rt.PostUI(func() {
				if pw.Closing || pw.Docking {
					return
				}
				host.ClosePanelTab(pw.TabRef.ID, false)
			})
		}
	})
	a.attachPanelPopoutFocus(pw, win)
	win.OnClosed(func() {
		a.app.SetPopoutWindowFocused(pw, false)
		rt.PostUI(func() {
			alreadyClosing := pw.Closing
			pw.Closing = true
			a.cleanupPanelWindowOverlays(pw)
			a.app.DrainPopoutToasts(pw, &pw.PendingToasts)
			a.removePanelWindow(pw)
			a.disposePanelScope(pw)
			// 因为 closePanelWindow(pw, true) 会先置 Closing=true 并完成解绑与释放，所以仅在原生关窗路径补调一次。
			if !alreadyClosing && !pw.Docking {
				if host.BindPopoutWebViewFactory != nil {
					host.BindPopoutWebViewFactory(pw.TabRef.ID, nil)
				}
				if host.ClosePanelTab != nil {
					host.ClosePanelTab(pw.TabRef.ID, true)
				}
			}
			pSig := a.app.PanelSignals()
			pSig.BumpFrame()
			pSig.BumpPanelModal()
		})
	})
	a.app.BumpPanelGeom()
	a.app.SyncStageNav()
	a.app.PanelSignals().BumpFrame()
}

func (a *view) removePanelWindow(target *PanelPopoutWindow) {
	a.app.SetPopoutWindowFocused(target, false)
	next := a.host.panelWindows[:0]
	for _, pw := range a.host.panelWindows {
		if pw != target {
			next = append(next, pw)
		}
	}
	a.host.panelWindows = next
}

func (a *view) closePanelWindow(pw *PanelPopoutWindow, disposeTab bool) {
	if a == nil || pw == nil || pw.Closing {
		return
	}
	wasDocking := pw.Docking
	pw.Closing = true
	a.app.SetPopoutWindowFocused(pw, false)
	a.cleanupPanelWindowOverlays(pw)
	a.app.DrainPopoutToasts(pw, &pw.PendingToasts)
	if !disposeTab {
		pw.Docking = true
	}
	a.removePanelWindow(pw)
	a.disposePanelScope(pw)
	// 因为原生子 WebView 须在宿主 OS 窗口关闭前解绑，所以非回停靠路径在此先传 nil 解绑一次。
	if !wasDocking && a.host.BindPopoutWebViewFactory != nil {
		a.host.BindPopoutWebViewFactory(pw.TabRef.ID, nil)
	}
	if pw.Win != nil {
		pw.Win.Close()
	}
	if disposeTab && a.host.ClosePanelTab != nil {
		a.host.ClosePanelTab(pw.TabRef.ID, true)
	}
	pSig := a.app.PanelSignals()
	pSig.BumpFrame()
	pSig.BumpPanelModal()
}

func (a *view) dockPanelWindow(pw *PanelPopoutWindow) {
	if a == nil || pw == nil || !pw.TabRef.Valid() || pw.Docking || pw.Closing {
		return
	}
	if bridge.ResolveMainModalState(a.app, a.host.Bridge).BlocksNav(true, true) {
		if a.app.Host.FocusMainWindow != nil {
			a.app.Host.FocusMainWindow()
		}
		return
	}
	a.app.CloseSettings()
	mainWin := a.app.MainWindow()
	mainWin.CmdK.Close()
	mainWin.CloseTransientPopovers()

	pw.Docking = true
	ref := pw.TabRef
	if a.host.BindPopoutWebViewFactory != nil {
		a.host.BindPopoutWebViewFactory(ref.ID, nil)
	}
	a.closePanelWindow(pw, false)

	ownerSID := ref.Owner.SessionID
	if ownerSID != "" && ownerSID != a.app.CurrentID {
		if _, ok := a.app.FindSession(ownerSID); ok && a.host.SessionActions != nil {
			a.host.SessionActions.OpenSession(ownerSID)
		}
	}
	if a.host.DockPanelTab != nil {
		a.host.DockPanelTab(ref.ID, statewf.PanelOwnerKey{
			WindowID:  state.MainWindowID,
			SessionID: ownerSID,
		})
	}
	a.app.BumpPanelGeom()
	a.app.SyncStageNav()
	a.app.PanelSignals().BumpFrame()
	a.notifyAndFocusMainWindow()
}

func (a *view) notifyAndFocusMainWindow() {
	if dispatch := a.app.RT.DispatchFn(); dispatch != nil {
		dispatch(func() {})
	}
	if a.app.Host.FocusMainWindow != nil {
		a.app.Host.FocusMainWindow()
	}
}

func (a *view) pushToastToFocusedPanelWindow(t ui.Toast) bool {
	if a == nil || a.host == nil {
		return false
	}
	for _, pw := range a.host.panelWindows {
		if pw != nil && !pw.Closing && pw.Win != nil && pw.Win.IsFocused() {
			a.app.EnqueuePopoutToast(pw, &pw.PendingToasts, pw.Win, t)
			return true
		}
	}
	return false
}

func (a *view) buildPanelWindowView(pw *PanelPopoutWindow) {
	if a == nil || pw == nil {
		return
	}
	c := ui.Current()
	winScope := pw.EnsureScope(a.app)
	winScope.BindContext(c)
	layout.BindWindowScrollClaim(c)
	a.app.BindWindowMotion(c)
	paneID := panelPopoutPaneID(pw)
	overlays.BindPanelPopoutPaneID(paneID)

	palReader := a.windowPaletteReader()
	a.app.BindPopoutWindowAppearance(palReader)
	c.Root().Style(s.Background(func() s.Color { return palReader.Get().Shell })).ObserveInput(func(ev ui.InputEvent) {
		winScope.ObserveRootInput(ev, c.Now())
	})
	winSize := c.Size()
	ui.Watch(func() float32 { return winSize.Get().Width }, func(winW, _ float32) {
		if winW > 0 {
			winScope.LastWinW = winW
		}
	})
	firstLocale := true
	ui.Watch(c.Locale, func(loc, _ string) {
		if firstLocale {
			firstLocale = false
			return
		}
		a.refreshPanelPopoutTitle(pw, locales.In(loc))
	})
	firstTabMeta := true
	ui.Watch(a.app.PanelSignals().WatchTabMeta, func(_, _ uint64) {
		if firstTabMeta {
			firstTabMeta = false
			return
		}
		a.refreshPanelPopoutTitle(pw, locales.In(locales.ActiveLocale()))
	})
	a.dispatchPanelWindowShortcuts(pw)
	a.app.MountPendingToastConsumer(c, pw, &pw.PendingToasts, func() bool { return !pw.Closing })

	barReader := c.TitleBar()
	headerHFn := func() float32 {
		h, _ := a.popoutHeaderChrome(barReader.Get())
		return h
	}
	reducedFn := theme.ReducedOf(palReader)
	navStartXAnim := anim.NewNavStartXAnimated(func() float32 {
		_, ch := a.popoutHeaderChrome(barReader.Get())
		return ch.NavStartX
	}, reducedFn)
	headerPadFn := func() s.Edges {
		_, ch := a.popoutHeaderChrome(barReader.Get())
		rightPad := ch.RightInset + 10
		if ch.CustomButtons {
			rightPad = ch.RightInset + 8
		}
		return s.Pad(0, rightPad, 0, navStartXAnim.Get())
	}
	maxSig := a.bindPopoutMaximizeWatcher(pw.Win, winScope)
	pinnedSig := ui.NewSignal(pw.AlwaysOnTop)
	ui.Column().Key(fmt.Sprintf("pw-root-%d", pw.ID)).Style(
		s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Palette.Background),
	).Children(func() {
		ui.Row().Key(fmt.Sprintf("pw-hdr-%d", pw.ID)).Style(
			s.Height(headerHFn), s.NoShrink(true), s.Width(s.Fill),
			s.Padding(headerPadFn), s.Gap(6), s.Align(s.Center),
			s.BorderWidth(0, 0, 0.5, 0),
			s.BorderColor(s.Palette.BorderStrong.Alpha(0.65)),
		).DragWindow().Children(func() {
			a.buildPopoutHeaderTitleOrInlineTabs(pw, palReader)

			a.popoutPinButton(fmt.Sprintf("pw-pin-%d", pw.ID), pinnedSig, palReader, func() {
				pw.AlwaysOnTop = !pw.AlwaysOnTop
				pinnedSig.Set(pw.AlwaysOnTop)
				if pw.Win != nil {
					pw.Win.SetAlwaysOnTop(pw.AlwaysOnTop)
				}
			})

			a.popoutHeaderButton(fmt.Sprintf("pw-dock-%d", pw.ID), locales.WindowDockToMain, icons.CornerDownLeft, palReader, func() {
				a.dockPanelWindow(pw)
			})
		})

		ui.Column().Key(fmt.Sprintf("pw-body-%d", pw.ID)).Style(
			s.Grow(1), s.MinHeight(0), s.Width(s.Fill),
		).Children(func() {
			if a.host.BuildSinglePanelTabContent != nil {
				a.host.BuildSinglePanelTabContent(winScope, pw.TabRef, 0)
			}
		})
		a.mountPopoutCaptionButtons(fmt.Sprintf("pw-%d", pw.ID), pw.Win, headerHFn, func() bool {
			// 无短路订阅面板独立窗的灯箱/确认模态与 Git 子弹窗，确保压暗状态实时响应两类模态源。
			popModal := a.app.WatchPopoutModalOpen(winScope.WindowID)
			pSig := a.app.PanelSignals()
			_, _, _ = pSig.WatchFrame(), pSig.WatchGit(), pSig.WatchPanelModal()
			gitModal := a.host.PanelTabHasGitDialog != nil && a.host.PanelTabHasGitDialog(pw.TabRef.ID)
			return popModal || gitModal
		}, maxSig)
	})
	a.buildPanelWindowExtras(pw)
	overlays.BuildPanelWindowConfirmDialogs(a.app, a.host.Overlays, winScope)
	overlays.BuildPanelWindowLightbox(a.app, a.host.Overlays, winScope, paneID)
	ui.DynamicOn(headerHFn, func(h float32) {
		overlays.BuildToastViewportAt(a.app, h+8)
	})
}

func (a *view) refreshPanelPopoutTitle(pw *PanelPopoutWindow, m locales.Messages) {
	if a == nil || pw == nil || pw.Closing || pw.Win == nil {
		return
	}
	setter, ok := pw.Win.(interface{ SetTitle(string) })
	if !ok {
		return
	}
	title := ""
	if meta, hasMeta := a.popoutPluginTabMeta(pw.TabRef, m); hasMeta && strings.TrimSpace(meta.Title) != "" {
		title = strings.TrimSpace(meta.Title)
	} else if a.host.PanelTabLabel != nil {
		title = strings.TrimSpace(a.host.PanelTabLabel(pw.TabRef, m))
	}
	if title != "" {
		setter.SetTitle(title + " — Plume")
	}
}

func (a *view) refreshPopoutWindowTitles(locale string) {
	if a == nil {
		return
	}
	m := locales.In(locale)
	for _, pw := range a.host.panelWindows {
		a.refreshPanelPopoutTitle(pw, m)
	}
	if a.host.SessionActions == nil {
		return
	}
	for _, sw := range a.sessionWindows() {
		if sw == nil || sw.Closing || sw.Win == nil {
			continue
		}
		if setter, ok := sw.Win.(interface{ SetTitle(string) }); ok {
			if title := strings.TrimSpace(a.host.SessionActions.SessionTitleByID(sw.SessionID)); title != "" {
				setter.SetTitle(title + " — Plume")
			}
		}
	}
}

func (a *view) notifyPopoutWindows() {
	if a == nil {
		return
	}
	for _, sw := range a.sessionWindows() {
		if sw != nil && sw.Win != nil {
			sw.Win.Update(func() {})
		}
	}
	for _, pw := range a.host.panelWindows {
		if pw != nil && pw.Win != nil {
			pw.Win.Update(func() {})
		}
	}
}

func (a *view) closeAllPopoutWindows(disposeTabs bool) {
	if a == nil {
		return
	}
	for sid := range a.sessionWindows() {
		a.closeSessionWindow(sid)
	}
	for len(a.host.panelWindows) > 0 {
		a.closePanelWindow(a.host.panelWindows[0], disposeTabs)
	}
}
