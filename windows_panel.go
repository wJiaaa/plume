// windows_panel.go 负责独立工具面板弹出窗口的脱离、停靠回主窗、关闭与批量刷新。
package main

import (
	"fmt"
	"runtime"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/locales"
)

// --- 面板独立窗口（弹出 / 收回主窗口）---

func (a *app) popoutPanelTab(c *ui.Context, tabID int) {
	idx := -1
	for i, tab := range a.panelTabs {
		if tab.id == tabID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return
	}
	tab := a.panelTabs[idx]
	if tab.kind == panelStart {
		return
	}
	a.closePanelAddMenu()
	a.panelTabs = append(a.panelTabs[:idx], a.panelTabs[idx+1:]...)
	if len(a.panelTabs) == 0 {
		a.activePanelTabID = 0
		a.panelOpen = false
		a.panelHeader.maximized = false
	} else if a.activePanelTabID == tabID {
		a.activePanelTabID = a.panelTabs[min(idx, len(a.panelTabs)-1)].id
	}
	a.syncCurrentSessionPanelPersistence()

	a.nextPanelWinID++
	pw := &panelPopoutWindow{
		id:             a.nextPanelWinID,
		ownerSessionID: a.currentID,
		tab:            tab,
	}

	opts := mygo.WindowOptions{
		Title:          tab.label() + " — Plume",
		Width:          720,
		Height:         560,
		MinWidth:       360,
		MinHeight:      300,
		TitleBarStyle:  mygo.TitleBarHidden,
		TitleBarHeight: 32,
		Content:        ui.View(func(vc *ui.Context) { a.buildPanelWindowView(vc, pw) }),
	}
	if runtime.GOOS == "darwin" {
		opts.TitleBarStyle = mygo.TitleBarHiddenInset
		opts.TitleBarHeight = 40
		opts.TrafficLightPosition = &mygo.Point{X: 14, Y: 12}
	} else if runtime.GOOS == "windows" {
		opts.HideWindowButtons = true
	}
	if a.mainWindowBounds != nil {
		if mb := a.mainWindowBounds(); mb.Width > 0 && mb.Height > 0 {
			opts.X = mb.X + 72
			opts.Y = mb.Y + 72
		}
	}

	factory := a.newPopoutWindow
	if factory == nil {
		factory = defaultPopoutWindowFactory
	}
	win := factory(opts)
	if runtime.GOOS == "windows" {
		if mw, ok := win.(interface{ SetAutoHideMenuBar(bool) }); ok {
			mw.SetAutoHideMenuBar(true)
		}
	}
	// PDF 预览在独立面板窗中使用该窗体自身 WebView 工厂，先销毁原主窗句柄避免跨窗残留。
	if pw.tab.preview != nil {
		if pw.tab.preview.pdfWebView != nil {
			if !pw.tab.preview.pdfWebView.IsDestroyed() {
				pw.tab.preview.pdfWebView.Destroy()
			}
			pw.tab.preview.pdfWebView = nil
		}
		if wv, ok := win.(interface {
			NewWebView(mygo.WebViewOptions) (*mygo.WebView, error)
		}); ok {
			pw.tab.preview.newWebView = wv.NewWebView
		}
	}
	pw.win = win
	a.panelWindows = append(a.panelWindows, pw)
	win.OnClose(func(e *mygo.CloseEvent) {
		if pw.closing || pw.docking {
			return
		}
		if a.panelTabNeedsCloseConfirm(pw.tab) {
			e.PreventDefault()
			a.update(func() {
				a.terminalCloseConfirm = &terminalCloseConfirmState{
					title:  pw.tab.label(),
					popout: pw,
				}
				if a.focusMainWindow != nil {
					a.focusMainWindow()
				}
			})
		}
	})
	win.OnClosed(func() {
		a.update(func() {
			a.drainPopoutToasts(&pw.pendingToasts)
			a.removePanelWindow(pw)
			if !pw.docking {
				a.cleanupPanelTab(pw.tab)
			}
		})
	})
	if c != nil {
		c.Invalidate()
	}
}

func (a *app) removePanelWindow(target *panelPopoutWindow) {
	next := a.panelWindows[:0]
	for _, pw := range a.panelWindows {
		if pw != target {
			next = append(next, pw)
		}
	}
	a.panelWindows = next
}

func (a *app) closePanelWindow(pw *panelPopoutWindow, cleanup bool) {
	if pw == nil || pw.closing {
		return
	}
	a.drainPopoutToasts(&pw.pendingToasts)
	pw.closing = true
	if !cleanup {
		pw.docking = true
	}
	a.removePanelWindow(pw)
	if pw.win != nil {
		pw.win.Close()
	}
	if cleanup {
		a.cleanupPanelTab(pw.tab)
	}
}

func (a *app) dockPanelWindow(pw *panelPopoutWindow) {
	if pw == nil || pw.tab == nil || pw.docking {
		return
	}
	if a.hasBlockingNavModal(true, true) {
		if a.focusMainWindow != nil {
			a.focusMainWindow()
		}
		return
	}
	a.settingsOpen = false
	a.cmdKOpen = false
	a.closeTransientPopovers()
	pw.docking = true
	ownerID := pw.ownerSessionID
	tab := pw.tab
	if tab.preview != nil {
		// 收回主窗口前释放跨窗 WebView 句柄并恢复主窗口工厂。
		if tab.preview.pdfWebView != nil {
			if !tab.preview.pdfWebView.IsDestroyed() {
				tab.preview.pdfWebView.Destroy()
			}
			tab.preview.pdfWebView = nil
		}
		tab.preview.newWebView = nil
	}
	a.closePanelWindow(pw, false)

	// 无归属草稿面板在主窗已切至正式会话时放回草稿会话槽位，避免强并进其它会话的面板列表。
	if ownerID == "" && a.currentID != "" {
		// 面板即将进入隐藏草稿槽位，先暂停其中的音视频播放防止后台持续解码发声。
		if tab.preview != nil {
			if tab.preview.videoPlayer != nil {
				tab.preview.videoPlayer.Pause()
			}
			if tab.preview.audioPlayer != nil {
				tab.preview.audioPlayer.Pause()
			}
		}
		if a.sessionPanels == nil {
			a.sessionPanels = map[string]*sessionPanelState{}
		}
		st := a.sessionPanels[""]
		if st == nil {
			st = &sessionPanelState{width: a.prefs.PanelWidth}
			a.sessionPanels[""] = st
		}
		st.open = true
		if tab.kind == panelFiles || tab.kind == panelGit || tab.kind == panelSkinStudio {
			kept := st.tabs[:0]
			for _, existing := range st.tabs {
				if existing != nil && existing.kind == tab.kind && existing.id != tab.id {
					a.cleanupPanelTab(existing)
					continue
				}
				kept = append(kept, existing)
			}
			st.tabs = kept
		}
		replacedStart := false
		for i, existing := range st.tabs {
			if existing != nil && existing.kind == panelStart {
				st.tabs[i] = tab
				replacedStart = true
				break
			}
		}
		if !replacedStart {
			st.tabs = append(st.tabs, tab)
		}
		st.activeTabID = tab.id
		a.sessionUIEntryFor("").panel = st
		if a.prefs.PanelSessions == nil {
			a.prefs.PanelSessions = map[string]savedPanelState{}
		}
		a.prefs.PanelSessions[""] = a.panelStateForSave(st.open, st.width, st.tabs, st.activeTabID)
		a.savePreferences()
		if a.update != nil {
			a.update(func() {})
		}
		if a.focusMainWindow != nil {
			a.focusMainWindow()
		}
		return
	}

	if ownerID != "" && ownerID != a.currentID {
		if _, ok := a.findSession(ownerID); ok {
			a.openSession(ownerID)
		}
	}
	a.panelOpen = true
	// 收回单实例面板（文件树/Git/换肤工坊）前，若主窗口已重新打开过同类标签则先清理旧标签，避免重复实例与双监听器。
	if tab.kind == panelFiles || tab.kind == panelGit || tab.kind == panelSkinStudio {
		kept := a.panelTabs[:0]
		for _, existing := range a.panelTabs {
			if existing != nil && existing.kind == tab.kind && existing.id != tab.id {
				a.cleanupPanelTab(existing)
				continue
			}
			kept = append(kept, existing)
		}
		a.panelTabs = kept
	}
	a.insertPanelTab(tab)
	a.activePanelTabID = tab.id
	a.syncCurrentSessionPanelPersistence()
	if a.update != nil {
		a.update(func() {})
	}
	if a.focusMainWindow != nil {
		a.focusMainWindow()
	}
}

func (a *app) buildPanelWindowView(c *ui.Context, pw *panelPopoutWindow) {
	p := a.resolvedThemePalette(c)
	applyPlumeThemeContextWithFont(c, p, a.prefs.uiFontStack())
	c.Root().Background(p.shell).ObserveInput(func(ev ui.InputEvent) {
		a.shiftHeld = ev.Mods&ui.Shift != 0
	})

	headerH := float32(32)
	leftPad := float32(12)
	rightPad := float32(10)
	if runtime.GOOS == "darwin" {
		headerH = 40
		bar := c.TitleBar()
		leftPad = max(bar.Left+10, float32(76))
	} else if runtime.GOOS == "windows" {
		rightPad = 0
	}

	m := locales.In(c.Locale())
	ui.Column(c.Key(fmt.Sprintf("pw-root-%d", pw.id))).Fill().Background(p.shell).Children(func() {
		ui.Row(c.Key(fmt.Sprintf("pw-hdr-%d", pw.id))).Height(headerH).Shrink(0).FillWidth().
			Padding(0, rightPad, 0, leftPad).Gap(8).AlignItems(ui.Center).
			BorderWidth(0, 0, 1, 0).BorderColor(p.lineSoft).DragWindow().Children(func() {
			ui.Icon(c, pw.tab.icon()).Size(14, 14).TextColor(p.inkMuted).Shrink(0)
			ui.Text(c, pw.tab.labelFor(m)).FontSize(13.5).FontWeight(600).TextColor(p.ink).SingleLine().Grow(1).MinWidth(0)

			pinTip := m.WindowPin()
			pinIcon := iconPin
			if pw.alwaysOnTop {
				pinTip = m.WindowUnpin()
				pinIcon = iconPinOff
			}
			a.popoutHeaderButton(c, fmt.Sprintf("pw-pin-%d", pw.id), pinTip, pinIcon, pw.alwaysOnTop, p, func() {
				pw.alwaysOnTop = !pw.alwaysOnTop
				if pw.win != nil {
					pw.win.SetAlwaysOnTop(pw.alwaysOnTop)
				}
			})

			a.popoutHeaderButton(c, fmt.Sprintf("pw-dock-%d", pw.id), m.WindowDockToMain(), iconCornerDownLeft, false, p, func() {
				a.dockPanelWindow(pw)
			})
			if runtime.GOOS == "windows" {
				onMin, onMax, onClose := bindPopoutWindowCaptionActions(pw.win)
				a.buildWindowsCaptionButtonsFor(c, p, headerH, fmt.Sprintf("pw-%d", pw.id), panelTabHasGitDialog(pw.tab), onMin, onMax, onClose)
			}
		})

		ui.Column(c.Key(fmt.Sprintf("pw-body-%d", pw.id))).Grow(1).MinHeight(0).FillWidth().Children(func() {
			a.buildSinglePanelTabContent(c, pw.tab, p, 0)
		})
	})
	if len(pw.pendingToasts) > 0 {
		for _, t := range pw.pendingToasts {
			c.AddToast(t)
		}
		pw.pendingToasts = pw.pendingToasts[:0]
	}
	a.buildToastViewportAt(c, p, headerH+8)
}

func (a *app) popoutHeaderButton(c *ui.Context, key, tip string, icon *ui.SVG, active bool, p palette, onClick func()) {
	iconButton(c, p, iconButtonSpec{
		key:      key,
		icon:     icon,
		label:    tip,
		tooltip:  tip,
		size:     26,
		iconSize: 13.5,
		radius:   p.rSM,
		tone:     iconToneActiveAccent,
		active:   active,
		onClick:  onClick,
	})
}

func (a *app) notifyPopoutWindows() {
	for _, sw := range a.sessionWindows {
		if sw != nil && sw.win != nil {
			sw.win.Update(func() {})
		}
	}
	for _, pw := range a.panelWindows {
		if pw != nil && pw.win != nil {
			pw.win.Update(func() {})
		}
	}
}

func (a *app) closeAllPopoutWindows() {
	for sid := range a.sessionWindows {
		a.closeSessionWindow(sid)
	}
	for len(a.panelWindows) > 0 {
		a.closePanelWindow(a.panelWindows[0], true)
	}
}
