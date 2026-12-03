// windows_session.go 负责独立会话弹出窗口的打开、关闭、消息发送与完整视图渲染。
package main

import (
	"fmt"
	"math"
	"runtime"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/locales"
	"plume/internal/markdown"
)

func (a *app) buildRichPreviewMessage(c *ui.Context, keyPrefix string, m *chatMessage, freshMount bool, p palette) {
	text := strings.TrimSpace(m.text)
	if m.mine {
		if text == "" {
			return
		}
		row := ui.Row(c.Key(fmt.Sprintf("%sm-%d", keyPrefix, m.id))).FillWidth().Justify(ui.End)
		applyUserBubbleArrive(c, row, m, freshMount, a.reduceMotion(c))
		row.Children(func() {
			ui.Box(c).MaxWidth(540).Padding(9, 13).Radius(p.rCard).Background(p.bubbleUserBg).Border(1, p.lineSoft).Children(func() {
				var opts markdown.Options
				opts.Theme = a.bubbleMarkdownTheme(p)
				markdown.View(c.Key(fmt.Sprintf("%smd-%d", keyPrefix, m.id)), text, &opts)
			})
		})
		return
	}
	msg := locales.In(c.Locale())
	ui.Column(c.Key(fmt.Sprintf("%sm-%d", keyPrefix, m.id))).FillWidth().Gap(6).Children(func() {
		if len(m.toolCalls) > 0 {
			ui.Row(c).AlignItems(ui.Center).Gap(6).Padding(4, 8).Radius(p.rSM).Background(p.card).Border(1, p.lineSoft).Children(func() {
				ui.Icon(c, iconWrench).Size(12.5, 12.5).TextColor(p.inkFaint)
				ui.Text(c, msg.WindowToolCallsSummary(len(m.toolCalls))).FontSize(12).TextColor(p.inkMuted).SingleLine()
			})
		}
		if text != "" {
			var opts markdown.Options
			opts.Theme = a.replyMarkdownTheme(p)
			markdown.View(c.Key(fmt.Sprintf("%smd-%d", keyPrefix, m.id)), text, &opts)
		}
		if !m.done {
			ui.Text(c, msg.WindowGenerating()).FontSize(12).TextColor(p.accent)
		}
	})
}

// --- 独立会话窗口（在新窗口中打开）---

func (a *app) openSessionWindow(sessionID string) {
	if sessionID == "" {
		return
	}
	a.closeTransientPopovers()
	if a.sessionWindows == nil {
		a.sessionWindows = map[string]*sessionPopoutWindow{}
	}
	if existing := a.sessionWindows[sessionID]; existing != nil && existing.win != nil {
		existing.win.Focus()
		return
	}

	a.showSession(sessionID)
	if sessionID == a.currentID {
		a.saveCurrentDraft()
	}
	sw := &sessionPopoutWindow{
		sessionID:    sessionID,
		pendingFocus: true,
	}
	if d, ok := a.drafts[sessionID]; ok {
		sw.input = d.text
	} else if e := a.sessionUIStore[sessionID]; e != nil {
		sw.input = e.draft.text
	}

	opts := mygo.WindowOptions{
		Title:          a.sessionTitleByID(sessionID) + " — Plume",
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
	if a.mainWindowBounds != nil {
		if mb := a.mainWindowBounds(); mb.Width > 0 && mb.Height > 0 {
			opts.X = mb.X + 52
			opts.Y = mb.Y + 52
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
	sw.win = win
	a.sessionWindows[sessionID] = sw
	win.OnClosed(func() {
		a.update(func() {
			if sw.inputDirty {
				a.syncSessionWindowDraft(sw)
			}
			if cur := a.sessionWindows[sessionID]; cur == sw {
				delete(a.sessionWindows, sessionID)
			}
		})
	})
}

func (a *app) syncSessionWindowDraft(sw *sessionPopoutWindow) {
	if sw == nil || sw.sessionID == "" {
		return
	}
	sw.inputDirty = false
	if a.drafts == nil {
		a.drafts = map[string]sessionDraft{}
	}
	cur := a.drafts[sw.sessionID]
	if a.currentID == sw.sessionID {
		atts := make([]pendingAttachment, len(a.attachments))
		copy(atts, a.attachments)
		qs := make([]draftQuote, len(a.quotes))
		copy(qs, a.quotes)
		cur.attachments = atts
		cur.quotes = qs
	}
	cur.text = sw.input
	if cur.text == "" && len(cur.attachments) == 0 && len(cur.quotes) == 0 {
		delete(a.drafts, sw.sessionID)
		if entry := a.sessionUIStore[sw.sessionID]; entry != nil {
			entry.draft = sessionDraft{}
		}
	} else {
		a.drafts[sw.sessionID] = cur
		a.sessionUIEntryFor(sw.sessionID).draft = cur
	}
	if a.currentID == sw.sessionID && a.input != sw.input {
		a.input = sw.input
		a.pendingDraft = sw.input
		a.pendingDraftSet = true
		if a.update != nil {
			a.update(func() {})
		}
	}
}

func (a *app) closeSessionWindow(sessionID string) {
	sw := a.sessionWindows[sessionID]
	if sw == nil || sw.closing {
		return
	}
	if sw.inputDirty {
		a.syncSessionWindowDraft(sw)
	}
	sw.closing = true
	delete(a.sessionWindows, sessionID)
	if sw.win != nil {
		sw.win.Close()
	}
}

func (a *app) buildSessionWindowView(c *ui.Context, sw *sessionPopoutWindow) {
	p := a.resolvedThemePalette(c)
	applyPlumeThemeContextWithFont(c, p, a.prefs.uiFontStack())
	c.Root().Background(p.shell)

	title := a.sessionTitleByID(sw.sessionID)
	view := a.views[sw.sessionID]
	running := view != nil && view.cancel != nil
	_, hasModel := a.activeModel()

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
	ui.Column(c.Key("sw-root-" + sw.sessionID)).Fill().Background(p.shell).Children(func() {
		ui.Row(c.Key("sw-header-"+sw.sessionID)).Height(headerH).Shrink(0).FillWidth().
			Padding(0, rightPad, 0, leftPad).Gap(8).AlignItems(ui.Center).
			BorderWidth(0, 0, 1, 0).BorderColor(p.lineSoft).DragWindow().Children(func() {
			ui.Icon(c, iconFolder).Size(14, 14).TextColor(p.inkFaint).Shrink(0)
			ui.Text(c, title).FontSize(13.5).FontWeight(500).TextColor(p.ink).SingleLine().Grow(1).MinWidth(0)

			pinTip := m.WindowPin()
			pinIcon := iconPin
			if sw.alwaysOnTop {
				pinTip = m.WindowUnpin()
				pinIcon = iconPinOff
			}
			a.popoutHeaderButton(c, "sw-pin-"+sw.sessionID, pinTip, pinIcon, sw.alwaysOnTop, p, func() {
				sw.alwaysOnTop = !sw.alwaysOnTop
				if sw.win != nil {
					sw.win.SetAlwaysOnTop(sw.alwaysOnTop)
				}
			})

			a.popoutHeaderButton(c, "sw-dock-"+sw.sessionID, m.WindowOpenInMain(), iconArrowUpRight, false, p, func() {
				sid := sw.sessionID
				a.closeSessionWindow(sid)
				a.openSession(sid)
				if a.focusMainWindow != nil {
					a.focusMainWindow()
				}
			})
			if runtime.GOOS == "windows" {
				onMin, onMax, onClose := bindPopoutWindowCaptionActions(sw.win)
				a.buildWindowsCaptionButtonsFor(c, p, headerH, "sw-"+sw.sessionID, false, onMin, onMax, onClose)
			}
		})

		if view == nil || view.loading {
			ui.Box(c.Key("sw-loading-"+sw.sessionID)).Grow(1).MinHeight(0).FillWidth().Padding(16, 20).Children(func() {
				ui.Text(c, m.WindowLoadingSession()).FontSize(13).TextColor(p.inkFaint)
			})
		} else if len(view.messages) == 0 {
			ui.Box(c.Key("sw-empty-"+sw.sessionID)).Grow(1).MinHeight(0).FillWidth().Padding(16, 20).Children(func() {
				ui.Text(c, m.WindowNoMessages()).FontSize(13).TextColor(p.inkFaint)
			})
		} else {
			msgs := view.messages
			sw.listState.Key = func(i int) any {
				if i >= 0 && i < len(msgs) {
					return msgs[i].id
				}
				return i
			}
			sw.listState.FollowEnd = true
			listHost := ui.Box(c.Key("sw-list-host-" + sw.sessionID)).Grow(1).MinHeight(0).FillWidth()
			freshMount := isFreshMount(c, listHost)
			listHost.Children(func() {
				ui.List(c.Key("sw-list-"+sw.sessionID), &sw.listState, len(msgs), func(i int) {
					a.buildRichPreviewMessage(c, "sw-"+sw.sessionID+"-", msgs[i], freshMount, p)
				}).Fill().Padding(16, 20).Gap(12).TrackScroll(&sw.scrollState)
			})
		}

		ui.Box(c).FillWidth().Padding(8, 16, 14, 16).Children(func() {
			card := ui.Column(c.Key("sw-composer-"+sw.sessionID)).FillWidth().Radius(p.rCard).
				Background(p.float).Border(1, p.lineFloat).Bind(&sw.composerHandle)
			card.Children(func() {
				prevInput := sw.input
				input := ui.TextAreaBase(c.Key("sw-input-"+sw.sessionID), &sw.input).
					Label(m.WindowInputLabel()).Placeholder(m.WindowInputPlaceholder()).
					PlaceholderColor(p.inkFaint).
					FontSize(a.prefs.fontSizeValue()).LineHeight(1.45).TextColor(p.ink).CaretColor(p.ink).
					Padding(10, 12, 8, 12).Lines(2, 6).Bind(&sw.inputHandle).
					ContextMenu(func(menu *ui.Menu) { menu.EditItems() })
				if sw.input != prevInput {
					sw.inputDirty = true
					a.syncSessionWindowDraft(sw)
				}
				if sw.pendingDraftSet {
					input.ReplaceText(0, math.MaxInt, sw.pendingDraft)
					sw.pendingDraft = ""
					sw.pendingDraftSet = false
				}
				if sw.pendingFocus {
					sw.inputHandle.Focus(c)
					sw.pendingFocus = false
				}
				sendNow := func(raw string) {
					text := strings.TrimSpace(raw)
					if !hasModel || a.agent == nil || text == "" {
						return
					}
					sw.input = ""
					sw.inputDirty = true
					a.syncSessionWindowDraft(sw)
					a.sendToSession(sw.sessionID, text)
				}
				input.OnTextKey(func(key ui.TextKey) bool {
					if key.Key == ui.KeyEnter && (key.Mods == 0 || key.Mods == ui.Cmd) {
						text := strings.TrimSpace(key.Text())
						if !hasModel || a.agent == nil || text == "" {
							return true
						}
						key.SetText("")
						sendNow(text)
						return true
					}
					return false
				})
				ui.Row(c).FillWidth().Padding(0, 10, 8, 12).AlignItems(ui.Center).Children(func() {
					ui.Text(c, m.WindowCharCount(utf8.RuneCountInString(sw.input))).FontSize(11).TextColor(p.inkFaint).SingleLine()
					ui.Spacer(c)
					btn := ui.ButtonBase(c.Key("sw-send-"+sw.sessionID)).Size(28, 28).Radius(p.rBtn).Center().Cursor(ui.CursorPointer)
					if running {
						stopLabel := m.CommonStop()
						btn.Background(p.elevated).Label(stopLabel).Tooltip(stopLabel).OnClick(func() {
							if v := a.views[sw.sessionID]; v != nil && v.cancel != nil {
								v.pendingSendNow = nil
								v.pendingResend = nil
								v.cancel()
								if a.update != nil {
									a.update(func() {})
								}
							}
						})
						btn.Children(func() { ui.Icon(c, iconStop).Size(16, 16).TextColor(p.ink) })
					} else {
						can := hasModel && a.agent != nil && strings.TrimSpace(sw.input) != ""
						bg := p.ink
						if !can {
							bg = p.ink.Alpha(0.4)
						}
						sendLabel := m.CommonSend()
						btn.Background(bg).Disabled(!can).Label(sendLabel).Tooltip(sendLabel).OnClick(func() {
							txt := sw.input
							sw.pendingDraft = ""
							sw.pendingDraftSet = true
							sendNow(txt)
						})
						btn.Children(func() { ui.Icon(c, iconSend).Size(14, 14).TextColor(p.shell) })
					}
				})
			})
		})
	})
}

func (a *app) sendToSession(sessionID, text string) {
	model, ok := a.modelForSession(sessionID)
	if !ok || a.agent == nil || sessionID == "" {
		return
	}
	view := a.views[sessionID]
	if view == nil || view.loading || view.truncating {
		return
	}
	if view.cancel != nil {
		a.enqueueToView(view, text, nil)
		return
	}
	a.startTurn(view, text, nil, false, model)
}

// --- 会话可见性与侧栏高亮 ---

func (a *app) isSessionVisible(sessionID string) bool {
	if sessionID == "" {
		return false
	}
	if a.currentID == sessionID {
		return true
	}
	if a.sessionWindows != nil && a.sessionWindows[sessionID] != nil {
		return true
	}
	return false
}

func (a *app) isSessionHighlightedInSidebar(sessionID string) bool {
	return a.isSessionVisible(sessionID)
}

func (a *app) onSessionArchivedOrDeleted(sessionID string, deleted bool, wasArchived bool) {
	if sessionID == "" {
		return
	}
	if sw := a.sessionWindows[sessionID]; sw != nil && (deleted || !wasArchived) {
		a.closeSessionWindow(sessionID)
	}
	if deleted {
		a.cleanupSessionPanels(sessionID)
	}
}
