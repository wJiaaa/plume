// windows_session.go 负责独立会话弹出窗口的打开、关闭、消息发送与完整视图渲染。
package windows

import (
	"runtime"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/desktop/bridge"
	"plume/internal/app/desktop/overlays"
	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
)

// --- 独立会话窗口（在新窗口中打开）---

func (a *view) openSessionWindow(sessionID string) {
	if sessionID == "" {
		return
	}
	a.CloseTransientPopovers()
	if a.SessionWindows == nil {
		a.SessionWindows = map[string]*state.SessionPopoutWindow{}
	}
	if existing := a.SessionWindows[sessionID]; existing != nil && existing.Win != nil {
		existing.Win.Focus()
		return
	}
	a.Bus.ShowSession(sessionID)
	if sessionID == a.CurrentID {
		a.Bus.SaveCurrentDraft()
	}
	sw := &state.SessionPopoutWindow{
		SessionID: sessionID,
		Viewport:  state.TranscriptViewport{QnavHovered: -1},
	}
	cp := sw.EnsurePane()
	cp.Composer.PendingFocus = true
	if d, ok := a.Drafts[sessionID]; ok {
		cp.Composer.Input = d.Text
		cp.Composer.Attachments = append([]state.PendingAttachment(nil), d.Attachments...)
		cp.Composer.Quotes = append([]state.DraftQuote(nil), d.Quotes...)
	} else if e := a.SessionUIStore[sessionID]; e != nil {
		cp.Composer.Input = e.Draft.Text
		cp.Composer.Attachments = append([]state.PendingAttachment(nil), e.Draft.Attachments...)
		cp.Composer.Quotes = append([]state.DraftQuote(nil), e.Draft.Quotes...)
	}

	opts := mygo.WindowOptions{
		Title:          a.Bus.SessionTitleByID(sessionID) + " — Plume",
		Width:          780,
		Height:         640,
		MinWidth:       460,
		MinHeight:      420,
		TitleBarStyle:  mygo.TitleBarHidden,
		TitleBarHeight: 32,
		Content:        ui.View(func(c *ui.Context) { a.buildSessionWindowView(c, sw) }),
	}
	if runtime.GOOS == "darwin" {
		opts.TitleBarStyle = mygo.TitleBarHiddenInset
		opts.TitleBarHeight = 44
		opts.TrafficLightPosition = &mygo.Point{X: 16, Y: 14}
	} else if runtime.GOOS == "windows" {
		opts.HideWindowButtons = true
	}
	if a.MainWindowBounds != nil {
		if mb := a.MainWindowBounds(); mb.Width > 0 && mb.Height > 0 {
			opts.X = mb.X + 52
			opts.Y = mb.Y + 52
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
	sw.Win = win
	a.SessionWindows[sessionID] = sw
	win.OnClosed(func() {
		a.Update(func() {
			if sw.InputDirty {
				a.syncSessionWindowDraft(sw)
			}
			a.cleanupSessionWindowOverlays(sw)
			a.drainPopoutToasts(&sw.PendingToasts)
			if cur := a.SessionWindows[sessionID]; cur == sw {
				delete(a.SessionWindows, sessionID)
			}
		})
	})
}

func (a *view) buildSessionWindowView(c *ui.Context, sw *state.SessionPopoutWindow) {
	prevPopout := a.RenderPopout
	a.RenderPopout = sw
	defer func() { a.RenderPopout = prevPopout }()

	p := a.Bus.ResolvedThemePalette(c)
	anim.ApplyPlumeThemeContextWithFont(c, p, a.Prefs.UiFontStack())
	c.Root().Background(p.Shell)

	cp := sw.EnsurePane()
	if winW, _ := c.Size(); winW > 0 {
		cp.StageW = winW
	}

	headerH := float32(32)
	leftPad := float32(12)
	rightPad := float32(12)
	if runtime.GOOS == "darwin" {
		headerH = 44
		bar := c.TitleBar()
		leftPad = max(bar.Left+10, float32(78))
	} else if runtime.GOOS == "windows" {
		rightPad = 0
	}

	m := locales.In(c.Locale())
	root := ui.Column(c.Key("sw-root-" + sw.SessionID)).Fill().Background(p.Shell)
	root.ObserveInput(func(ev ui.InputEvent) {
		if a.Bus.ObserveSelectionQuotePopoutInput != nil {
			a.Bus.ObserveSelectionQuotePopoutInput(sw, ev)
		}
	})
	root.Children(func() {
		ui.Row(c.Key("sw-header-"+sw.SessionID)).Height(headerH).Shrink(0).FillWidth().
			Padding(0, rightPad, 0, leftPad).Gap(6).AlignItems(ui.Center).
			BorderWidth(0, 0, 1, 0).BorderColor(p.LineSoft).DragWindow().Children(func() {
			if a.Bus.BuildChatTitleControlFor != nil {
				a.Bus.BuildChatTitleControlFor(c, p, sw.SessionID, cp)
			} else {
				title := ""
				if a.Bus.SessionTitleByID != nil {
					title = a.Bus.SessionTitleByID(sw.SessionID)
				}
				ui.Icon(c, icons.Folder).Size(15, 15).TextColor(p.InkFaint).Shrink(0)
				ui.Text(c, title).FontSize(a.Prefs.FontSizeValue()).FontWeight(400).TextColor(p.Ink).SingleLine().Shrink(1).MinWidth(0)
			}
			ui.Spacer(c).MinWidth(4)
			overlays.BuildEnvironmentToggleForPane(a.App, c, p, cp)

			pinTip := m.WindowPin()
			pinIcon := icons.Pin
			if sw.AlwaysOnTop {
				pinTip = m.WindowUnpin()
				pinIcon = icons.PinOff
			}
			a.popoutHeaderButton(c, "sw-pin-"+sw.SessionID, pinTip, pinIcon, sw.AlwaysOnTop, p, func() {
				sw.AlwaysOnTop = !sw.AlwaysOnTop
				if sw.Win != nil {
					sw.Win.SetAlwaysOnTop(sw.AlwaysOnTop)
				}
			})

			a.popoutHeaderButton(c, "sw-dock-"+sw.SessionID, m.WindowOpenInMain(), icons.ArrowUpRight, false, p, func() {
				if bridge.HasBlockingNavModal(a.App, true, true) {
					if a.FocusMainWindow != nil {
						a.FocusMainWindow()
					}
					return
				}
				sid := sw.SessionID
				a.SettingsOpen = false
				a.CmdKOpen = false
				a.CloseTransientPopovers()
				a.closeSessionWindow(sid)
				a.Bus.OpenSession(sid)
				if a.FocusMainWindow != nil {
					a.FocusMainWindow()
				}
			})
			if runtime.GOOS == "windows" {
				onMin, onMax, onClose := bridge.BindPopoutWindowCaptionActions(sw.Win)
				bridge.BuildWindowsCaptionButtonsFor(a.App, c, p, headerH, "sw-"+sw.SessionID, false, onMin, onMax, onClose)
			}
		})

		ui.Row(c.Key("sw-body-" + sw.SessionID)).Grow(1).MinHeight(0).FillWidth().Children(func() {
			if a.Bus.BuildChatPaneFor != nil {
				a.Bus.BuildChatPaneFor(c, p, cp)
			} else if a.Bus.BuildComposerFor != nil {
				ui.Column(c).Grow(1).MinWidth(0).FillHeight().Children(func() {
					ui.Spacer(c)
					a.Bus.BuildComposerFor(c, p, cp)
				})
			}
		})
	})
	overlays.BuildSessionWindowOverlays(a.App, c, p, cp)
	if len(sw.PendingToasts) > 0 {
		for _, t := range sw.PendingToasts {
			c.AddToast(t)
		}
		sw.PendingToasts = sw.PendingToasts[:0]
	}
	overlays.BuildToastViewportAt(a.App, c, p, headerH+8)
}
