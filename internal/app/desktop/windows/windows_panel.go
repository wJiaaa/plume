// windows_panel.go 负责独立工具面板弹出窗口的脱离、停靠回主窗、关闭与批量刷新。
package windows

import (
	"fmt"
	"runtime"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/desktop/bridge"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"

	"plume/internal/app/desktop/overlays"
	"plume/internal/app/state"
)

// --- 面板独立窗口（弹出 / 收回主窗口）---
func (a *view) popoutPanelTab(c *ui.Context, tabID int) {
	idx := -1
	for i, tab := range a.PanelTabs {
		if tab.Id == tabID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return
	}
	tab := a.PanelTabs[idx]
	if tab.Kind == state.PanelStart {
		return
	}
	a.ClosePanelAddMenu()
	a.PanelTabs = append(a.PanelTabs[:idx], a.PanelTabs[idx+1:]...)
	if len(a.PanelTabs) == 0 {
		a.ActivePanelTabID = 0
		a.PanelOpen = false
		a.PanelHeader.Maximized = false
	} else if a.ActivePanelTabID == tabID {
		a.ActivePanelTabID = a.PanelTabs[min(idx, len(a.PanelTabs)-1)].Id
	}
	a.syncCurrentSessionPanelPersistence()

	a.NextPanelWinID++
	pw := &state.PanelPopoutWindow{
		Id:             a.NextPanelWinID,
		OwnerSessionID: a.CurrentID,
		Tab:            tab,
	}

	opts := mygo.WindowOptions{
		Title:          a.Bus.PanelTabLabel(tab) + " — Plume",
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
	if a.MainWindowBounds != nil {
		if mb := a.MainWindowBounds(); mb.Width > 0 && mb.Height > 0 {
			opts.X = mb.X + 72
			opts.Y = mb.Y + 72
		}
	}

	factory := a.NewPopoutWindow
	if factory == nil {
		factory = DefaultPopoutWindowFactory
	}
	win := factory(opts)
	if runtime.GOOS == "windows" {
		if mw, ok := win.(interface{ SetAutoHideMenuBar(bool) }); ok {
			mw.SetAutoHideMenuBar(true)
		}
	}
	// PDF 预览在独立面板窗中使用该窗体自身 WebView 工厂，先销毁原主窗句柄避免跨窗残留；同时关闭预览下拉树并重置交互瞬态。
	if pw.Tab.Preview != nil {
		resetPreviewPopoutState(pw.Tab.Preview)
		if wv, ok := win.(interface {
			NewWebView(mygo.WebViewOptions) (*mygo.WebView, error)
		}); ok {
			pw.Tab.Preview.NewWebView = wv.NewWebView
		}
	}
	pw.Win = win
	a.PanelWindows = append(a.PanelWindows, pw)
	win.OnClose(func(e *mygo.CloseEvent) {
		if pw.Closing || pw.Docking {
			return
		}
		if a.Bus.PanelTabNeedsCloseConfirm(pw.Tab) {
			e.PreventDefault()
			a.Update(func() {
				a.TerminalCloseConfirm = &state.TerminalCloseConfirmState{
					Title:  a.Bus.PanelTabLabel(pw.Tab),
					Popout: pw,
				}
				if a.FocusMainWindow != nil {
					a.FocusMainWindow()
				}
			})
		}
	})
	if fw, ok := win.(interface{ OnFocus(func()) func() }); ok {
		fw.OnFocus(func() {
			if a.Update == nil {
				return
			}
			a.Update(func() {
				if !pw.Closing && !pw.Docking && pw.Tab != nil && pw.Tab.Kind == state.PanelPreview && pw.Tab.Preview != nil && a.Bus.RefreshPreviewIfChanged != nil {
					a.Bus.RefreshPreviewIfChanged(pw.Tab.Preview)
				}
			})
		})
	}
	win.OnClosed(func() {
		a.Update(func() {
			a.drainPopoutToasts(&pw.PendingToasts)
			a.removePanelWindow(pw)
			if !pw.Docking {
				a.Bus.CleanupPanelTab(pw.Tab)
			}
		})
	})
	if c != nil {
		c.Invalidate()
	}
}

func (a *view) removePanelWindow(target *state.PanelPopoutWindow) {
	next := a.PanelWindows[:0]
	for _, pw := range a.PanelWindows {
		if pw != target {
			next = append(next, pw)
		}
	}
	a.PanelWindows = next
}

func (a *view) closePanelWindow(pw *state.PanelPopoutWindow, cleanup bool) {
	if pw == nil || pw.Closing {
		return
	}
	a.drainPopoutToasts(&pw.PendingToasts)
	pw.Closing = true
	if !cleanup {
		pw.Docking = true
	}
	a.removePanelWindow(pw)
	if pw.Win != nil {
		pw.Win.Close()
	}
	if cleanup {
		a.Bus.CleanupPanelTab(pw.Tab)
	}
}

func (a *view) dockPanelWindow(pw *state.PanelPopoutWindow) {
	if pw == nil || pw.Tab == nil || pw.Docking {
		return
	}
	if bridge.HasBlockingNavModal(a.App, true, true) {
		if a.FocusMainWindow != nil {
			a.FocusMainWindow()
		}
		return
	}
	a.SettingsOpen = false
	a.CmdKOpen = false
	a.CloseTransientPopovers()
	pw.Docking = true
	ownerID := pw.OwnerSessionID
	tab := pw.Tab
	if tab.Preview != nil {
		resetPreviewPopoutState(tab.Preview)
	}
	a.closePanelWindow(pw, false)

	// 无归属草稿面板在主窗已切至正式会话时放回草稿会话槽位，避免强并进其它会话的面板列表。
	if ownerID == "" && a.CurrentID != "" {
		// 面板即将进入隐藏草稿槽位，先暂停其中的音视频播放防止后台持续解码发声。
		if tab.Preview != nil {
			if tab.Preview.VideoPlayer != nil {
				tab.Preview.VideoPlayer.Pause()
			}
			if tab.Preview.AudioPlayer != nil {
				tab.Preview.AudioPlayer.Pause()
			}
		}
		if a.SessionPanels == nil {
			a.SessionPanels = map[string]*state.SessionPanelState{}
		}
		st := a.SessionPanels[""]
		if st == nil {
			st = &state.SessionPanelState{Width: a.Prefs.PanelSessions[""].Width}
			a.SessionPanels[""] = st
		}
		st.Open = true
		if isSingletonPanelKind(tab.Kind) {
			kept := st.Tabs[:0]
			for _, existing := range st.Tabs {
				if existing != nil && existing.Kind == tab.Kind && existing.Id != tab.Id {
					a.Bus.CleanupPanelTab(existing)
					continue
				}
				kept = append(kept, existing)
			}
			st.Tabs = kept
		}
		replacedStart := false
		for i, existing := range st.Tabs {
			if existing != nil && existing.Kind == state.PanelStart {
				st.Tabs[i] = tab
				replacedStart = true
				break
			}
		}
		if !replacedStart {
			st.Tabs = append(st.Tabs, tab)
		}
		st.ActiveTabID = tab.Id
		a.SessionUIEntryFor("").Panel = st
		if a.Prefs.PanelSessions == nil {
			a.Prefs.PanelSessions = map[string]state.SavedPanelState{}
		}
		a.Prefs.PanelSessions[""] = a.panelStateForSave(st.Open, st.Width, st.Tabs, st.ActiveTabID)
		a.SavePreferences()
		if a.Update != nil {
			a.Update(func() {})
		}
		if a.FocusMainWindow != nil {
			a.FocusMainWindow()
		}
		return
	}

	if ownerID != "" && ownerID != a.CurrentID {
		if _, ok := a.FindSession(ownerID); ok {
			a.Bus.OpenSession(ownerID)
		}
	}
	a.PanelOpen = true
	// 收回单实例面板（文件树/Git/换肤工坊/计划/审核）前，若主窗口已重新打开过同类标签则先清理旧标签，避免重复实例与双监听器。
	if isSingletonPanelKind(tab.Kind) {
		kept := a.PanelTabs[:0]
		for _, existing := range a.PanelTabs {
			if existing != nil && existing.Kind == tab.Kind && existing.Id != tab.Id {
				a.Bus.CleanupPanelTab(existing)
				continue
			}
			kept = append(kept, existing)
		}
		a.PanelTabs = kept
	}
	a.InsertPanelTab(tab)
	a.ActivePanelTabID = tab.Id
	a.syncCurrentSessionPanelPersistence()
	if a.Update != nil {
		a.Update(func() {})
	}
	if a.FocusMainWindow != nil {
		a.FocusMainWindow()
	}
}

func isSingletonPanelKind(kind state.PanelTabKind) bool {
	return kind == state.PanelFiles || kind == state.PanelGit || kind == state.PanelSkinStudio ||
		kind == state.PanelPlan || kind == state.PanelReview
}

func (a *view) buildPanelWindowView(c *ui.Context, pw *state.PanelPopoutWindow) {
	p, uiFont := a.resolvedWindowPaletteAndFont(c)
	anim.ApplyPlumeThemeContextWithFont(c, p, uiFont)
	c.Root().Background(p.Shell).ObserveInput(func(ev ui.InputEvent) {
		a.ShiftHeld = ev.Mods&ui.Shift != 0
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
	ui.Column(c.Key(fmt.Sprintf("pw-root-%d", pw.Id))).Fill().Background(p.Shell).Children(func() {
		ui.Row(c.Key(fmt.Sprintf("pw-hdr-%d", pw.Id))).Height(headerH).Shrink(0).FillWidth().
			Padding(0, rightPad, 0, leftPad).Gap(8).AlignItems(ui.Center).
			BorderWidth(0, 0, 1, 0).BorderColor(p.LineSoft).DragWindow().Children(func() {
			ui.Icon(c, a.Bus.PanelTabIcon(pw.Tab)).Size(14, 14).TextColor(p.InkMuted).Shrink(0)
			ui.Text(c, a.Bus.PanelTabLabelFor(pw.Tab, m)).FontSize(13.5).FontWeight(600).TextColor(p.Ink).SingleLine().Grow(1).MinWidth(0)

			pinTip := m.WindowPin()
			pinIcon := icons.Pin
			if pw.AlwaysOnTop {
				pinTip = m.WindowUnpin()
				pinIcon = icons.PinOff
			}
			a.popoutHeaderButton(c, fmt.Sprintf("pw-pin-%d", pw.Id), pinTip, pinIcon, pw.AlwaysOnTop, p, func() {
				pw.AlwaysOnTop = !pw.AlwaysOnTop
				if pw.Win != nil {
					pw.Win.SetAlwaysOnTop(pw.AlwaysOnTop)
				}
			})

			a.popoutHeaderButton(c, fmt.Sprintf("pw-dock-%d", pw.Id), m.WindowDockToMain(), icons.CornerDownLeft, false, p, func() {
				a.dockPanelWindow(pw)
			})
			if runtime.GOOS == "windows" {
				onMin, onMax, onClose := bridge.BindPopoutWindowCaptionActions(pw.Win)
				bridge.BuildWindowsCaptionButtonsFor(a.App, c, p, headerH, fmt.Sprintf("pw-%d", pw.Id), a.Bus.PanelTabHasGitDialog(pw.Tab), onMin, onMax, onClose)
			}
		})

		ui.Column(c.Key(fmt.Sprintf("pw-body-%d", pw.Id))).Grow(1).MinHeight(0).FillWidth().Children(func() {
			a.Bus.BuildSinglePanelTabContent(c, pw.Tab, p, 0)
		})
	})
	if len(pw.PendingToasts) > 0 {
		for _, t := range pw.PendingToasts {
			c.AddToast(t)
		}
		pw.PendingToasts = pw.PendingToasts[:0]
	}
	overlays.BuildToastViewportAt(a.App, c, p, headerH+8)
}

func (a *view) popoutHeaderButton(c *ui.Context, key, tip string, icon *ui.SVG, active bool, p theme.Palette, onClick func()) {
	kit.IconButton(c, p, kit.IconButtonSpec{
		Key:      key,
		Icon:     icon,
		Label:    tip,
		Tooltip:  tip,
		Size:     26,
		IconSize: 13.5,
		Radius:   p.RSM,
		Tone:     kit.IconToneActiveAccent,
		Active:   active,
		OnClick:  onClick,
	})
}

func (a *view) notifyPopoutWindows() {
	for _, sw := range a.SessionWindows {
		if sw != nil && sw.Win != nil {
			sw.Win.Update(func() {})
		}
	}
	for _, pw := range a.PanelWindows {
		if pw != nil && pw.Win != nil {
			pw.Win.Update(func() {})
		}
	}
}

func (a *view) closeAllPopoutWindows() {
	for sid := range a.SessionWindows {
		a.closeSessionWindow(sid)
	}
	for len(a.PanelWindows) > 0 {
		a.closePanelWindow(a.PanelWindows[0], true)
	}
}

// resetPreviewPopoutState 在预览标签跨窗口弹出或收回时释放 WebView 句柄并重置瞬态交互状态。
func resetPreviewPopoutState(st *state.PreviewPanelState) {
	st.TreePopoverOpen = false
	if st.TreeState != nil {
		st.TreeState.TreeGen++
		st.TreeState.StopSearch()
	}
	st.ImgView.Dragging, st.ImgView.Gliding = false, false
	st.ImgView.LastViewW, st.ImgView.LastViewH = 0, 0
	if st.PdfWebView != nil && !st.PdfWebView.IsDestroyed() {
		st.PdfWebView.Destroy()
	}
	st.PdfWebView, st.NewWebView = nil, nil
}
