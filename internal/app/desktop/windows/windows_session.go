// windows_session.go 负责独立会话弹出窗口的打开、关闭、消息发送与完整视图渲染。
package windows

import (
	"math"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/desktop/bridge"
	"plume/internal/app/desktop/overlays"
	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/kit/pane"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *view) resolvedWindowThemeTarget(watchPrefs bool) theme.Target {
	read := func() theme.Target {
		dark := a.app.Prefs.Theme() == string(mygo.ThemeDark)
		if a.host.ResolvedDarkTarget != nil {
			dark = a.host.ResolvedDarkTarget()
		}
		var skinOv *theme.SkinOverride
		if a.host.ActiveSkinOverride != nil {
			skinOv = a.host.ActiveSkinOverride()
		}
		fontDark := dark
		if a.host.EffectiveDarkTarget != nil {
			fontDark = a.host.EffectiveDarkTarget()
		}
		reduced := a.app.ReduceMotion()
		if watchPrefs {
			reduced = a.app.WatchReduceMotion()
		}
		return theme.Target{
			Dark:     dark,
			Accent:   a.app.Prefs.ResolvedAccentColorFor(dark),
			Contrast: a.app.Prefs.ContrastValueFor(dark),
			Base:     a.app.Prefs.CustomBaseColors(),
			Skin:     skinOv,
			Reduced:  reduced,
			UIFont:   a.app.Prefs.UiFontStackFor(fontDark),
		}
	}
	if !watchPrefs {
		return ui.Untrack(read)
	}
	return read()
}

// resolvedWindowPaletteAndFont 消费浅/深独立外观访问器（强调色、对比度与 UI 字体栈），同时兼容仅注入 ResolvedThemePalette 的单测。
func (a *view) resolvedWindowPaletteAndFont() (theme.Palette, string) {
	if a.host.ResolvedDarkTarget != nil {
		t := a.resolvedWindowThemeTarget(false)
		var out theme.Palette
		if t.Skin != nil {
			acc := t.Skin.Accent
			if !acc.IsSet() || acc.A == 0 {
				acc = t.Accent
			}
			out = theme.ApplySkin(theme.Compute(t.Skin.Dark, acc, t.Contrast), *t.Skin)
		} else {
			out = theme.ComputeWithColors(t.Dark, t.Accent, t.Contrast, t.Base)
		}
		out.Reduced = t.Reduced
		return out, t.UIFont
	}
	if a.host.ResolvedThemePalette != nil {
		out := a.host.ResolvedThemePalette()
		return out, ui.Untrack(func() string { return a.app.Prefs.UiFontStackFor(out.DarkMix >= 0.5) })
	}
	t := a.resolvedWindowThemeTarget(false)
	out := theme.ComputeWithColors(t.Dark, t.Accent, t.Contrast, t.Base)
	out.Reduced = t.Reduced
	return out, t.UIFont
}

// windowPaletteReader 为独立弹出窗口构造响应式主题读取器，供 BindPopoutWindowAppearance 一次性同步原生 ui.Theme 与字体栈。
func (a *view) windowPaletteReader() ui.Reader[theme.Palette] {
	watchAppearance := func() {
		_ = a.app.Appearance.SkinRev()
		_ = a.app.Appearance.ContrastPreviewRev()
		_ = a.app.Prefs.Theme()
		_ = a.app.Prefs.AppearanceColorsSnap()
		_ = a.app.Prefs.AppearanceModeSnap()
	}
	if a.host.ResolvedDarkTarget == nil && a.host.ResolvedThemePalette != nil {
		return ui.NewMemo(func() theme.Palette {
			watchAppearance()
			return a.host.ResolvedThemePalette()
		})
	}
	return theme.NewResolver(func() theme.Target {
		watchAppearance()
		return a.resolvedWindowThemeTarget(true)
	})
}

func (a *view) buildSessionPluginToolbar(sessionID string) {
	if a.host.BuildSessionToolbar == nil || sessionID == "" {
		return
	}
	a.host.BuildSessionToolbar(sessionID)
}

// --- 独立会话窗口（在新窗口中打开）---

func (a *view) openSessionWindow(sessionID string) {
	if sessionID == "" {
		return
	}
	a.app.MainWindow().CloseTransientPopovers()
	sessWins := a.ensureSessionWindows()
	if existing := sessWins[sessionID]; existing != nil && existing.Win != nil {
		existing.Win.Focus()
		return
	}
	if a.host.SessionActions != nil {
		a.host.SessionActions.ShowSession(sessionID)
	}
	if target := a.app.MainDraftPane(sessionID); target != nil {
		a.app.SavePaneDraft(target)
	}
	sw := &state.SessionPopoutWindow{
		SessionID: sessionID,
		Viewport:  statetranscript.TranscriptViewport{QnavHovered: -1},
	}
	cp := sw.EnsurePane()
	swScope := sw.EnsureScope(a.app)
	swScope.EnsurePane(cp)
	cp.Composer.PendingFocus = true
	a.app.RestorePaneDraft(cp)

	winTitle := ""
	if a.host.SessionActions != nil {
		winTitle = a.host.SessionActions.SessionTitleByID(sessionID)
	}
	opts := mygo.WindowOptions{
		Title:     winTitle + " — Plume",
		Width:     780,
		Height:    640,
		MinWidth:  460,
		MinHeight: 420,
		Content:   ui.View(func() { a.buildSessionWindowView(sw) }),
	}
	a.applyPopoutPlatformWindowOptions(&opts)
	if a.app.Host.MainWindowBounds != nil {
		if mb := a.app.Host.MainWindowBounds(); mb.Width > 0 && mb.Height > 0 {
			opts.X = mb.X + 52
			opts.Y = mb.Y + 52
		}
	}

	factory := a.app.Host.NewPopoutWindow
	if factory == nil {
		factory = DefaultPopoutWindowFactory
	}
	win := factory(opts)
	if win == nil {
		// 因为窗口工厂可能返回 nil，所以立即回收临时 WindowScope 并中止登记，防止空指针崩溃与作用域泄漏。
		a.app.DisposeWindowIf(state.SessionWindowID(sessionID), sw.Scope)
		return
	}
	// 先写入句柄与窗口表，再注册聚焦监听（IsFocused 会触发 settleShow 并同步挂载首帧视图）。
	sw.Win = win
	swScope.Win = win
	sessWins[sessionID] = sw
	a.app.SyncRunningStreamVisibility()
	attachPopoutFocusRefresh(a.app, sw, win)
	rt := a.app.RT
	win.OnClosed(func() {
		a.app.SetPopoutWindowFocused(sw, false)
		rt.PostUI(func() {
			alreadyClosing := sw.Closing
			if !alreadyClosing && sw.InputDirty {
				a.syncSessionWindowDraft(sw)
			}
			sw.Closing = true
			if !alreadyClosing {
				a.cleanupSessionWindowOverlays(sw)
				a.app.DrainPopoutToasts(sw, &sw.PendingToasts)
			}
			if cur := a.sessionWindows()[sessionID]; cur == sw {
				delete(a.sessionWindows(), sessionID)
			}
			a.app.SyncRunningStreamVisibility()
			a.app.DisposeWindowIf(state.SessionWindowID(sessionID), sw.Scope)
			sb := a.app.SidebarSignals()
			sb.BumpSessions()
			sb.BumpMenus()
		})
	})
}

func (a *view) buildSessionWindowView(sw *state.SessionPopoutWindow) {
	swScope := sw.EnsureScope(a.app)
	cp := sw.EnsurePane()
	ps := swScope.EnsurePane(cp)
	a.app.BindWindowPopout(sw)
	c := ui.Current()
	swScope.BindContext(c)
	layout.BindWindowScrollClaim(c)
	a.app.BindWindowMotion(c)

	palReader := a.windowPaletteReader()
	a.app.BindPopoutWindowAppearance(palReader)
	c.Root().Style(s.Background(func() s.Color { return palReader.Get().Shell })).ObserveInput(func(ev ui.InputEvent) {
		swScope.ObserveRootInput(ev, c.Now())
	})
	winSize := c.Size()
	firstWinSync := true
	ui.Watch(func() float32 { return winSize.Get().Width }, func(winW, _ float32) {
		if winW > 0 {
			swScope.LastWinW = winW
			if firstWinSync {
				// 因为首帧同步位于构建期内，直接落字段并在已有信号失配时延至 Post，避免触发 OwnedWrites。
				cp.StageW = winW
				if cp.StageWSig != nil && math.Abs(float64(cp.StageWSig.Peek()-winW)) > 0.5 {
					w := winW
					c.Post(func() { cp.SetStageW(w) })
				}
				if _, changed := swScope.EnvCard.SyncStageWidthQuiet(winW); changed {
					c.Post(swScope.EnvCard.Touch)
				}
			} else {
				cp.SetStageW(winW)
				swScope.EnvCard.SyncStageWidth(winW)
			}
		}
		firstWinSync = false
	})
	a.app.MountPendingToastConsumer(c, sw, &sw.PendingToasts, func() bool { return !sw.Closing })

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
		rightPad := ch.RightInset + 12
		if ch.CustomButtons {
			rightPad = ch.RightInset + 8
		}
		return s.Pad(0, rightPad, 0, navStartXAnim.Get())
	}
	maxSig := a.bindPopoutMaximizeWatcher(sw.Win, swScope)
	pinnedSig := ui.NewSignal(sw.AlwaysOnTop)
	ui.Column().Key("sw-root-"+sw.SessionID).Style(
		s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Palette.Background),
	).Children(func() {
		if a.host.BuildBackdropLayer != nil {
			ui.Box().Key("sw-backdrop-host-outer-"+sw.SessionID).Style(
				s.Position(s.Absolute), s.Top(0), s.Right(0), s.Bottom(0), s.Left(0), s.ZIndex(-1),
			).IgnoreInput(true).Children(func() {
				a.host.BuildBackdropLayer("outer")
			})
		}
		ui.Row().Key("sw-header-"+sw.SessionID).Style(
			s.Height(headerHFn), s.NoShrink(true), s.Width(s.Fill),
			s.Padding(headerPadFn), s.Gap(6), s.Align(s.Center),
			s.BorderWidth(0, 0, 1, 0),
			s.BorderColor(theme.ColorOf(palReader, func(cur theme.Palette) s.Color { return cur.LineSoft })),
		).DragWindow().Children(func() {
			if a.host.BuildChatTitleControlFor != nil {
				a.host.BuildChatTitleControlFor(swScope, sw.SessionID, ps)
			} else {
				ui.Icon(icons.Folder).Style(
					s.Width(15), s.Height(15),
					s.TextColor(theme.ColorOf(palReader, func(cur theme.Palette) s.Color { return cur.InkFaint })),
					s.NoShrink(true),
				)
				ui.Text(func() string {
					_ = a.app.SidebarSignals().WatchSessions()
					_ = c.Locale()
					if a.host.SessionActions != nil {
						return a.host.SessionActions.SessionTitleByID(sw.SessionID)
					}
					return ""
				}).Style(
					s.FontSize(a.app.Prefs.FontSizeValue),
					s.FontWeight(400), s.TextColor(s.Palette.Text),
					s.SingleLine(true), s.Shrink(1), s.MinWidth(0),
				)
			}
			ui.Spacer().Style(s.MinWidth(4))
			ui.Row().Key("sw-session-toolbar-"+sw.SessionID).Style(
				s.NoShrink(true), s.Align(s.Center), s.Gap(4),
			).Children(func() {
				a.buildSessionPluginToolbar(sw.SessionID)
				overlays.BuildEnvironmentToggleForPane(a.app, a.host.Overlays, cp)
			})

			a.popoutPinButton("sw-pin-"+sw.SessionID, pinnedSig, palReader, func() {
				sw.AlwaysOnTop = !sw.AlwaysOnTop
				pinnedSig.Set(sw.AlwaysOnTop)
				if sw.Win != nil {
					sw.Win.SetAlwaysOnTop(sw.AlwaysOnTop)
				}
			})

			a.popoutHeaderButton("sw-dock-"+sw.SessionID, locales.WindowOpenInMain, icons.ArrowUpRight, palReader, func() {
				if bridge.ResolveMainModalState(a.app, a.host.Bridge).BlocksNav(true, true) {
					if a.app.Host.FocusMainWindow != nil {
						a.app.Host.FocusMainWindow()
					}
					return
				}
				sid := sw.SessionID
				a.app.CloseSettings()
				mainWin := a.app.MainWindow()
				mainWin.CmdK.Close()
				mainWin.CloseTransientPopovers()
				a.closeSessionWindow(sid)
				if a.host.SessionActions != nil {
					a.host.SessionActions.OpenSession(sid)
				}
				if a.app.Host.FocusMainWindow != nil {
					a.app.Host.FocusMainWindow()
				}
			})
		})

		ui.Row().Key("sw-body-"+sw.SessionID).Style(
			s.Grow(1), s.MinHeight(0), s.Width(s.Fill),
		).Children(func() {
			if a.host.BuildChatPaneFor != nil {
				a.host.BuildChatPaneFor(swScope, ps)
			} else if a.host.BuildComposerFor != nil {
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill)).Children(func() {
					if a.host.BuildBackdropLayer != nil {
						hasMsgs := ui.NewMemo(func() bool {
							_ = a.app.WatchViewsRev()
							sv := a.app.ViewForPane(cp)
							if sig := a.app.ViewSignal(sw.SessionID, sv); sig != nil {
								_ = sig.WatchMessages()
							}
							return sv != nil && len(sv.Messages) > 0
						})
						mountBackdrop := func(scope string) {
							ui.Box().Key("sw-backdrop-host-"+scope+"-"+sw.SessionID).Style(
								s.Position(s.Absolute), s.Top(0), s.Right(0), s.Bottom(0), s.Left(0), s.ZIndex(-1),
							).IgnoreInput(true).Children(func() {
								a.host.BuildBackdropLayer(scope)
							})
						}
						ui.Show(hasMsgs.Get, func() { mountBackdrop("in_chat") }, func() { mountBackdrop("new_chat") })
					}
					ui.Spacer()
					a.host.BuildComposerFor(swScope, ps)
				})
			}
		})
		a.mountPopoutCaptionButtons("sw-"+sw.SessionID, func() state.PopoutWindow { return sw.Win }, headerHFn, func() bool {
			return a.app.WatchPopoutModalOpen(swScope.WindowID)
		}, maxSig)
	})
	overlays.BuildSessionWindowOverlays(a.app, a.host.Overlays, swScope, ps)
	a.registerPopoutFindShortcuts(swScope, cp)
	ui.DynamicOn(headerHFn, func(h float32) {
		overlays.BuildToastViewportAt(a.app, h+8)
	})
}

func (a *view) registerPopoutFindShortcuts(swScope *state.WindowScope, cp *pane.ChatPane) {
	ui.Show(func() bool {
		return !a.app.WatchPopoutModalOpen(swScope.WindowID)
	}, func() {
		ui.Shortcut(ui.Cmd, ui.KeyF, func() { _ = a.app.OpenPaneFind(cp) })
	})
	ui.Show(func() bool {
		if a.app.WatchPopoutModalOpen(swScope.WindowID) {
			return false
		}
		_ = cp.EnsureFind().WatchRev()
		return cp.EnsureFind().IsOpen()
	}, func() {
		ui.Shortcut(0, ui.KeyEscape, func() { _ = a.app.ClosePaneFind(cp) })
	})
}
