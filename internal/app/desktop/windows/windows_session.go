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
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type sessionToolbarContributor interface {
	BuildSessionToolbar(c *ui.Context, p theme.Palette, m locales.Messages, sessionID string)
}

// resolvedWindowPaletteAndFont 消费浅/深独立外观访问器（强调色、对比度与 UI 字体栈），同时兼容仅注入 ResolvedThemePalette 的单测。
func (a *view) resolvedWindowPaletteAndFont(c *ui.Context) (theme.Palette, string) {
	if a.host.ResolvedDarkTarget != nil {
		dark := a.host.ResolvedDarkTarget(c)
		var skinOv *theme.SkinOverride
		if a.host.ActiveSkinOverride != nil {
			skinOv = a.host.ActiveSkinOverride()
		}
		p := kit.AnimatedPlumePaletteWithSkinAndColors(
			c, dark,
			a.Prefs.ResolvedAccentColorFor(dark),
			a.Prefs.ContrastValueFor(dark),
			a.Prefs.CustomBaseColors(),
			skinOv,
			a.ReduceMotion(c),
		)
		fontDark := dark
		if a.host.EffectiveDarkTarget != nil {
			fontDark = a.host.EffectiveDarkTarget(c)
		}
		return p, a.Prefs.UiFontStackFor(fontDark)
	}
	if a.host.ResolvedThemePalette != nil {
		p := a.host.ResolvedThemePalette(c)
		return p, a.Prefs.UiFontStackFor(p.DarkMix >= 0.5)
	}
	dark := a.Prefs.Theme == string(mygo.ThemeDark)
	p := kit.PlumePaletteWithColors(dark, a.Prefs.ResolvedAccentColorFor(dark), a.Prefs.ContrastValueFor(dark), a.Prefs.CustomBaseColors())
	return p, a.Prefs.UiFontStackFor(dark)
}

func (a *view) buildSessionPluginToolbar(c *ui.Context, p theme.Palette, m locales.Messages, sessionID string) {
	if (a.RT == nil || a.RT.Plugins == nil) || sessionID == "" {
		return
	}
	for _, plug := range a.RT.Plugins.EnabledPlugins() {
		if tc, ok := plug.(sessionToolbarContributor); ok {
			tc.BuildSessionToolbar(c, p, m, sessionID)
		}
	}
}

// --- 独立会话窗口（在新窗口中打开）---

func (a *view) openSessionWindow(sessionID string) {
	if sessionID == "" {
		return
	}
	a.CloseTransientPopovers()
	if a.Panels.SessionWindows == nil {
		a.Panels.SessionWindows = map[string]*state.SessionPopoutWindow{}
	}
	if existing := a.Panels.SessionWindows[sessionID]; existing != nil && existing.Win != nil {
		existing.Win.Focus()
		return
	}
	a.host.ShowSession(sessionID)
	if sessionID == a.CurrentID {
		a.host.SaveCurrentDraft()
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
	} else if e := a.Composer.SessionUIStore[sessionID]; e != nil {
		cp.Composer.Input = e.Draft.Text
		cp.Composer.Attachments = append([]state.PendingAttachment(nil), e.Draft.Attachments...)
		cp.Composer.Quotes = append([]state.DraftQuote(nil), e.Draft.Quotes...)
	}

	opts := mygo.WindowOptions{
		Title:          a.host.SessionTitleByID(sessionID) + " — Plume",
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
	if a.Host.MainWindowBounds != nil {
		if mb := a.Host.MainWindowBounds(); mb.Width > 0 && mb.Height > 0 {
			opts.X = mb.X + 52
			opts.Y = mb.Y + 52
		}
	}

	factory := a.Host.NewPopoutWindow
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
	a.Panels.SessionWindows[sessionID] = sw
	attachPopoutFocusRefresh(a.App, sw, win)
	rt := a.RT
	win.OnClosed(func() {
		a.SetPopoutWindowFocused(sw, false)
		rt.PostUI(func() {
			if sw.InputDirty {
				a.syncSessionWindowDraft(sw)
			}
			a.cleanupSessionWindowOverlays(sw)
			a.drainPopoutToasts(&sw.PendingToasts)
			if cur := a.Panels.SessionWindows[sessionID]; cur == sw {
				delete(a.Panels.SessionWindows, sessionID)
			}
		})
	})
}

func (a *view) buildSessionWindowView(c *ui.Context, sw *state.SessionPopoutWindow) {
	state.BindWindowPopout(c, sw)

	p, uiFont := a.resolvedWindowPaletteAndFont(c)
	anim.ApplyPlumeThemeContextWithFont(c, p, uiFont)
	c.Root().Background(p.Shell).ObserveInput(func(ev ui.InputEvent) {
		a.Overlays.ShiftHeld = ev.Mods&ui.Shift != 0
		if a.host.ObserveSelectionQuotePopoutInput != nil {
			a.host.ObserveSelectionQuotePopoutInput(sw, ev)
		}
	})

	cp := sw.EnsurePane()
	if winW, _ := c.Size(); winW > 0 {
		cp.StageW = winW
		sw.EnvCard.SyncStageWidth(winW)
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
	root.Children(func() {
		if a.host.BuildBackdropLayer != nil {
			ui.Box(c.Key("sw-backdrop-host-outer-" + sw.SessionID)).Absolute().Fill().ZIndex(-1).IgnoreInput(true).Children(func() {
				a.host.BuildBackdropLayer(c, p, "outer")
			})
		}
		ui.Row(c.Key("sw-header-"+sw.SessionID)).Height(headerH).Shrink(0).FillWidth().
			Padding(0, rightPad, 0, leftPad).Gap(6).AlignItems(ui.Center).
			BorderWidth(0, 0, 1, 0).BorderColor(p.LineSoft).DragWindow().Children(func() {
			if a.host.BuildChatTitleControlFor != nil {
				a.host.BuildChatTitleControlFor(c, p, sw.SessionID, cp)
			} else {
				title := ""
				if a.host.SessionTitleByID != nil {
					title = a.host.SessionTitleByID(sw.SessionID)
				}
				ui.Icon(c, icons.Folder).Size(15, 15).TextColor(p.InkFaint).Shrink(0)
				ui.Text(c, title).FontSize(a.Prefs.FontSizeValue()).FontWeight(400).TextColor(p.Ink).SingleLine().Shrink(1).MinWidth(0)
			}
			ui.Spacer(c).MinWidth(4)
			ui.Row(c.Key("sw-session-toolbar-" + sw.SessionID)).Shrink(0).AlignItems(ui.Center).Gap(4).Children(func() {
				a.buildSessionPluginToolbar(c, p, m, sw.SessionID)
				overlays.BuildEnvironmentToggleForPane(a.App, a.host.Overlays, c, p, cp)
			})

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
				if bridge.HasBlockingNavModal(a.App, a.host.Bridge, true, true) {
					if a.Host.FocusMainWindow != nil {
						a.Host.FocusMainWindow()
					}
					return
				}
				sid := sw.SessionID
				a.Settings.SettingsOpen = false
				a.Overlays.CmdKOpen = false
				a.CloseTransientPopovers()
				a.closeSessionWindow(sid)
				a.host.OpenSession(sid)
				if a.Host.FocusMainWindow != nil {
					a.Host.FocusMainWindow()
				}
			})
			if runtime.GOOS == "windows" {
				onMin, onMax, onClose := bridge.BindPopoutWindowCaptionActions(sw.Win)
				bridge.BuildWindowsCaptionButtonsFor(a.App, c, p, headerH, "sw-"+sw.SessionID, false, onMin, onMax, onClose)
			}
		})

		ui.Row(c.Key("sw-body-" + sw.SessionID)).Grow(1).MinHeight(0).FillWidth().Children(func() {
			if a.host.BuildChatPaneFor != nil {
				a.host.BuildChatPaneFor(c, p, cp)
			} else if a.host.BuildComposerFor != nil {
				ui.Column(c).Grow(1).MinWidth(0).FillHeight().Children(func() {
					if a.host.BuildBackdropLayer != nil {
						scope := "new_chat"
						if sv := a.ViewForPane(cp); sv != nil && len(sv.Messages) > 0 {
							scope = "in_chat"
						}
						ui.Box(c.Key("sw-backdrop-host-" + scope + "-" + sw.SessionID)).Absolute().Fill().ZIndex(-1).IgnoreInput(true).Children(func() {
							a.host.BuildBackdropLayer(c, p, scope)
						})
					}
					ui.Spacer(c)
					a.host.BuildComposerFor(c, p, cp)
				})
			}
		})
	})
	overlays.BuildSessionWindowOverlays(a.App, a.host.Overlays, c, p, cp)
	if len(sw.PendingToasts) > 0 {
		for _, t := range sw.PendingToasts {
			c.AddToast(t)
		}
		sw.PendingToasts = sw.PendingToasts[:0]
	}
	overlays.BuildToastViewportAt(a.App, c, p, headerH+8)
}
