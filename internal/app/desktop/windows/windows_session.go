// windows_session.go 负责独立会话弹出窗口的打开、关闭、消息发送与完整视图渲染。
package windows

import (
	"fmt"
	"math"
	"runtime"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/desktop/bridge"
	"plume/internal/app/desktop/overlays"
	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/infra/locales"
	"plume/internal/ui/engines/markdown"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *view) buildRichPreviewMessage(c *ui.Context, keyPrefix string, m *state.ChatMessage, freshMount bool, p theme.Palette) {
	text := strings.TrimSpace(m.Text)
	if m.Mine {
		if text == "" {
			return
		}
		row := ui.Row(c.Key(fmt.Sprintf("%sm-%d", keyPrefix, m.Id))).FillWidth().Justify(ui.End)
		if m != nil {
			anim.ApplyUserBubbleArrive(c, row, m.Id, m.SentAt, freshMount, a.ReduceMotion(c))
		}
		row.Children(func() {
			ui.Box(c).MaxWidth(540).Padding(9, 13).Radius(p.RCard).Background(p.BubbleUserBg).Border(1, p.LineSoft).Children(func() {
				var opts markdown.Options
				opts.Theme = a.Bus.BubbleMarkdownTheme(p)
				markdown.View(c.Key(fmt.Sprintf("%smd-%d", keyPrefix, m.Id)), text, &opts)
			})
		})
		return
	}
	msg := locales.In(c.Locale())
	ui.Column(c.Key(fmt.Sprintf("%sm-%d", keyPrefix, m.Id))).FillWidth().Gap(6).Children(func() {
		if len(m.ToolCalls) > 0 {
			ui.Row(c).AlignItems(ui.Center).Gap(6).Padding(4, 8).Radius(p.RSM).Background(p.Card).Border(1, p.LineSoft).Children(func() {
				ui.Icon(c, icons.Wrench).Size(12.5, 12.5).TextColor(p.InkFaint)
				ui.Text(c, msg.WindowToolCallsSummary(len(m.ToolCalls))).FontSize(12).TextColor(p.InkMuted).SingleLine()
			})
		}
		if text != "" {
			var opts markdown.Options
			opts.Theme = a.Bus.ReplyMarkdownTheme(p)
			markdown.View(c.Key(fmt.Sprintf("%smd-%d", keyPrefix, m.Id)), text, &opts)
		}
		if !m.Done {
			ui.Text(c, msg.WindowGenerating()).FontSize(12).TextColor(p.Accent)
		}
	})
}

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
		SessionID:    sessionID,
		PendingFocus: true,
	}
	if d, ok := a.Drafts[sessionID]; ok {
		sw.Input = d.Text
	} else if e := a.SessionUIStore[sessionID]; e != nil {
		sw.Input = e.Draft.Text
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
			a.drainPopoutToasts(&sw.PendingToasts)
			if cur := a.SessionWindows[sessionID]; cur == sw {
				delete(a.SessionWindows, sessionID)
			}
		})
	})
}

func (a *view) buildSessionWindowView(c *ui.Context, sw *state.SessionPopoutWindow) {
	p := a.Bus.ResolvedThemePalette(c)
	anim.ApplyPlumeThemeContextWithFont(c, p, a.Prefs.UiFontStack())
	c.Root().Background(p.Shell)

	title := a.Bus.SessionTitleByID(sw.SessionID)
	view := a.Views[sw.SessionID]
	running := view != nil && view.Cancel != nil
	ready := view != nil && !view.Disposed && !view.Loading && !view.Truncating
	_, hasModel := a.ActiveModel()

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
	ui.Column(c.Key("sw-root-" + sw.SessionID)).Fill().Background(p.Shell).Children(func() {
		ui.Row(c.Key("sw-header-"+sw.SessionID)).Height(headerH).Shrink(0).FillWidth().
			Padding(0, rightPad, 0, leftPad).Gap(8).AlignItems(ui.Center).
			BorderWidth(0, 0, 1, 0).BorderColor(p.LineSoft).DragWindow().Children(func() {
			ui.Icon(c, icons.Folder).Size(14, 14).TextColor(p.InkFaint).Shrink(0)
			ui.Text(c, title).FontSize(13.5).FontWeight(500).TextColor(p.Ink).SingleLine().Grow(1).MinWidth(0)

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

		if view == nil || view.Loading {
			ui.Box(c.Key("sw-loading-"+sw.SessionID)).Grow(1).MinHeight(0).FillWidth().Padding(16, 20).Children(func() {
				ui.Text(c, m.WindowLoadingSession()).FontSize(13).TextColor(p.InkFaint)
			})
		} else if len(view.Messages) == 0 {
			ui.Box(c.Key("sw-empty-"+sw.SessionID)).Grow(1).MinHeight(0).FillWidth().Padding(16, 20).Children(func() {
				ui.Text(c, m.WindowNoMessages()).FontSize(13).TextColor(p.InkFaint)
			})
		} else {
			msgs := view.Messages
			sw.ListState.Key = func(i int) any {
				if i >= 0 && i < len(msgs) {
					return msgs[i].Id
				}
				return i
			}
			sw.ListState.FollowEnd = true
			listHost := ui.Box(c.Key("sw-list-host-" + sw.SessionID)).Grow(1).MinHeight(0).FillWidth()
			freshMount := anim.IsFreshMount(c, listHost)
			listHost.Children(func() {
				ui.List(c.Key("sw-list-"+sw.SessionID), &sw.ListState, len(msgs), func(i int) {
					a.buildRichPreviewMessage(c, "sw-"+sw.SessionID+"-", msgs[i], freshMount, p)
				}).Fill().Padding(16, 20).Gap(12).TrackScroll(&sw.ScrollState)
			})
		}

		ui.Box(c).FillWidth().Padding(8, 16, 14, 16).Children(func() {
			card := ui.Column(c.Key("sw-composer-"+sw.SessionID)).FillWidth().Radius(p.RCard).
				Background(p.Float).Border(1, p.LineFloat).Bind(&sw.ComposerHandle)
			card.Children(func() {
				prevInput := sw.Input
				input := ui.TextAreaBase(c.Key("sw-input-"+sw.SessionID), &sw.Input).
					Label(m.WindowInputLabel()).Placeholder(m.WindowInputPlaceholder()).
					PlaceholderColor(p.InkFaint).
					FontSize(a.Prefs.FontSizeValue()).LineHeight(1.45).TextColor(p.Ink).CaretColor(p.Ink).
					Padding(10, 12, 8, 12).Lines(2, 6).Bind(&sw.InputHandle).
					ContextMenu(func(menu *ui.Menu) { menu.EditItems() })
				userTyped := sw.Input != prevInput
				if sw.PendingDraftSet {
					appliedDraft := sw.PendingDraft
					fromMain := sw.PendingDraftFromMain
					sw.PendingDraft = ""
					sw.PendingDraftSet = false
					sw.PendingDraftFromMain = false
					if fromMain && userTyped {
						sw.InputDirty = true
						a.syncSessionWindowDraft(sw)
					} else {
						input.ReplaceText(0, math.MaxInt, appliedDraft)
						sw.Input = appliedDraft
					}
				} else if userTyped {
					sw.InputDirty = true
					a.syncSessionWindowDraft(sw)
				}
				if sw.PendingFocus {
					sw.InputHandle.Focus(c)
					sw.PendingFocus = false
				}
				sendNow := func(raw string) {
					text := strings.TrimSpace(raw)
					if !hasModel || a.Agent == nil || !ready || text == "" {
						return
					}
					sw.Input = ""
					sw.InputDirty = true
					a.syncSessionWindowDraft(sw)
					a.sendToSession(sw.SessionID, text)
				}
				input.OnTextKey(func(key ui.TextKey) bool {
					if key.Key == ui.KeyEnter && (key.Mods == 0 || key.Mods == ui.Cmd) {
						text := strings.TrimSpace(key.Text())
						if !hasModel || a.Agent == nil || !ready || text == "" {
							return true
						}
						key.SetText("")
						sendNow(text)
						return true
					}
					return false
				})
				ui.Row(c).FillWidth().Padding(0, 10, 8, 12).AlignItems(ui.Center).Children(func() {
					ui.Text(c, m.WindowCharCount(utf8.RuneCountInString(sw.Input))).FontSize(11).TextColor(p.InkFaint).SingleLine()
					ui.Spacer(c)
					btn := ui.ButtonBase(c.Key("sw-send-"+sw.SessionID)).Size(28, 28).Radius(p.RBtn).Center().Cursor(ui.CursorPointer)
					if running {
						stopLabel := m.CommonStop()
						btn.Background(p.Elevated).Label(stopLabel).Tooltip(stopLabel).OnClick(func() {
							if v := a.Views[sw.SessionID]; v != nil && v.Cancel != nil {
								v.PendingSendNow = nil
								v.PendingResend = nil
								v.Cancel()
								if a.Update != nil {
									a.Update(func() {})
								}
							}
						})
						btn.Children(func() { ui.Icon(c, icons.Stop).Size(16, 16).TextColor(p.Ink) })
					} else {
						can := hasModel && a.Agent != nil && ready && strings.TrimSpace(sw.Input) != ""
						bg := p.Ink
						if !can {
							bg = p.Ink.Alpha(0.4)
						}
						sendLabel := m.CommonSend()
						btn.Background(bg).Disabled(!can).Label(sendLabel).Tooltip(sendLabel).OnClick(func() {
							txt := sw.Input
							sw.PendingDraft = ""
							sw.PendingDraftSet = true
							sendNow(txt)
						})
						btn.Children(func() { ui.Icon(c, icons.Send).Size(14, 14).TextColor(p.Shell) })
					}
				})
			})
		})
	})
	if len(sw.PendingToasts) > 0 {
		for _, t := range sw.PendingToasts {
			c.AddToast(t)
		}
		sw.PendingToasts = sw.PendingToasts[:0]
	}
	overlays.BuildToastViewportAt(a.App, c, p, headerH+8)
}
