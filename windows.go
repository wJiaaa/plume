package main

import (
	"fmt"
	"math"
	"os"
	"runtime"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/locales"
	"plume/internal/markdown"
)

// windows.go 实现按会话保存/恢复面板标签页，以及基于 MyGo 原生多窗口（mygo.NewWindow）的会话独立窗口与面板独立窗口。

// popoutWindow 抽象独立窗口句柄，生产环境由 *mygo.Window 实现，测试中可注入轻量替身。
type popoutWindow interface {
	Focus()
	Close()
	SetAlwaysOnTop(bool)
	Update(fn func())
	Bounds() mygo.Rectangle
	OnClosed(fn func()) func()
}

type popoutWindowFactory func(opts mygo.WindowOptions) popoutWindow

func defaultPopoutWindowFactory(opts mygo.WindowOptions) popoutWindow {
	return mygo.NewWindow(opts)
}

// sessionPanelState 在内存中保留每个会话的常驻面板（终端/文件树/预览/Git），切会话不重建。
type sessionPanelState struct {
	open        bool
	width       float32
	tabs        []*panelTab
	activeTabID int
}

// sessionPopoutWindow 表示通过「在新窗口中打开」弹出的独立会话窗口。
type sessionPopoutWindow struct {
	sessionID       string
	win             popoutWindow
	alwaysOnTop     bool
	listState       ui.ListState
	scrollState     ui.ScrollState
	input           string
	inputHandle     ui.Handle
	composerHandle  ui.Handle
	pendingFocus    bool
	pendingDraft    string
	pendingDraftSet bool
	closing         bool
}

// panelPopoutWindow 表示从主窗口面板区弹出的独立面板窗口（如终端、文件预览、Git）。
type panelPopoutWindow struct {
	id             int
	ownerSessionID string
	tab            *panelTab
	win            popoutWindow
	alwaysOnTop    bool
	docking        bool
	closing        bool
}

// --- 按会话保存与重启恢复面板状态 ---

func (a *app) panelStateForSave(open bool, width float32, tabs []*panelTab, activeID int) savedPanelState {
	out := savedPanelState{
		Open:  open,
		Width: width,
	}
	activeIdx := 0
	for _, tab := range tabs {
		if tab == nil || tab.kind == panelStart {
			continue
		}
		var saved savedPanelTab
		switch tab.kind {
		case panelFiles:
			dir := ""
			if tab.files != nil {
				dir = tab.files.rootPath
			}
			saved = savedPanelTab{Kind: string(panelFiles), Dir: dir}
		case panelPreview:
			if tab.preview == nil || tab.preview.path == "" {
				continue
			}
			saved = savedPanelTab{Kind: string(panelPreview), FilePath: tab.preview.path}
		case panelGit:
			dir := ""
			if tab.git != nil {
				dir = tab.git.cwd
			}
			saved = savedPanelTab{Kind: string(panelGit), Dir: dir}
		case panelTerminal:
			saved = savedPanelTab{Kind: string(panelTerminal), Dir: tab.dir}
		default:
			continue
		}
		if tab.id == activeID {
			activeIdx = len(out.Tabs)
		}
		out.Tabs = append(out.Tabs, saved)
	}
	out.ActiveIdx = activeIdx
	return out
}

func (a *app) syncCurrentSessionPanelPersistence() {
	sid := a.currentID
	if a.sessionPanels == nil {
		a.sessionPanels = map[string]*sessionPanelState{}
	}
	a.sessionPanels[sid] = &sessionPanelState{
		open:        a.panelOpen,
		width:       a.prefs.PanelWidth,
		tabs:        a.panelTabs,
		activeTabID: a.activePanelTabID,
	}
	saved := a.panelStateForSave(a.panelOpen, a.prefs.PanelWidth, a.panelTabs, a.activePanelTabID)
	if a.prefs.PanelSessions == nil {
		a.prefs.PanelSessions = map[string]savedPanelState{}
	}
	if !saved.Open && len(saved.Tabs) == 0 {
		delete(a.prefs.PanelSessions, sid)
	} else {
		a.prefs.PanelSessions[sid] = saved
	}
	a.savePreferences()
}

func (a *app) saveCurrentSessionPanelState() {
	if a.sessionPanels == nil {
		a.sessionPanels = map[string]*sessionPanelState{}
	}
	a.sessionPanels[a.currentID] = &sessionPanelState{
		open:        a.panelOpen,
		width:       a.prefs.PanelWidth,
		tabs:        a.panelTabs,
		activeTabID: a.activePanelTabID,
	}
	a.syncCurrentSessionPanelPersistence()
}

func (a *app) restoreSessionPanelState(sessionID string) {
	a.closePanelAddMenu()
	if a.sessionPanels != nil {
		if live, ok := a.sessionPanels[sessionID]; ok && live != nil {
			a.panelOpen = live.open
			a.panelTabs = live.tabs
			a.activePanelTabID = live.activeTabID
			if live.width >= panelMinWidth {
				a.prefs.PanelWidth = normalizePanelWidth(live.width)
			}
			return
		}
	}

	a.panelOpen = false
	a.panelTabs = nil
	a.activePanelTabID = 0

	saved, ok := a.prefs.PanelSessions[sessionID]
	if !ok {
		return
	}
	if saved.Width >= panelMinWidth {
		a.prefs.PanelWidth = normalizePanelWidth(saved.Width)
	}

	var restored []*panelTab
	var activeID int
	cwd := a.currentSessionCWD()
	var extra []string
	if proj := a.currentProject(); proj != nil {
		extra = proj.ExtraFolders()
	}

	for idx, st := range saved.Tabs {
		var tab *panelTab
		switch panelTabKind(st.Kind) {
		case panelFiles:
			dir := st.Dir
			if dir == "" {
				dir = cwd
			}
			a.nextPanelTabID++
			fst := &filesPanelState{}
			tab = &panelTab{id: a.nextPanelTabID, kind: panelFiles, files: fst}
			if dir != "" {
				a.rebindFilesPanel(fst, dir, extra, true)
			}
		case panelPreview:
			if st.FilePath == "" {
				continue
			}
			if _, err := os.Stat(st.FilePath); err != nil {
				continue
			}
			a.nextPanelTabID++
			pst := &previewPanelState{
				path:    st.FilePath,
				relPath: shortenHomePath(st.FilePath),
				mode:    previewLoading,
				wrap:    true,
			}
			tab = &panelTab{id: a.nextPanelTabID, kind: panelPreview, preview: pst}
			a.loadFilePreview(pst)
		case panelGit:
			dir := st.Dir
			if dir == "" {
				dir = cwd
			}
			a.nextPanelTabID++
			gst := &gitPanelState{cwd: dir}
			tab = &panelTab{id: a.nextPanelTabID, kind: panelGit, git: gst}
			if dir != "" {
				a.refreshGitPanel(gst)
			}
		case panelTerminal:
			a.nextPanelTabID++
			a.nextTerminalNum++
			tab = &panelTab{id: a.nextPanelTabID, kind: panelTerminal, number: a.nextTerminalNum, dir: st.Dir}
			a.startTerminal(tab)
		}
		if tab != nil {
			restored = append(restored, tab)
			if idx == saved.ActiveIdx {
				activeID = tab.id
			}
		}
	}
	if len(restored) > 0 && activeID == 0 {
		activeID = restored[0].id
	}
	a.panelTabs = restored
	a.activePanelTabID = activeID
	a.panelOpen = saved.Open && len(restored) > 0
	if a.sessionPanels == nil {
		a.sessionPanels = map[string]*sessionPanelState{}
	}
	a.sessionPanels[sessionID] = &sessionPanelState{
		open:        a.panelOpen,
		width:       a.prefs.PanelWidth,
		tabs:        a.panelTabs,
		activeTabID: a.activePanelTabID,
	}
}

func (a *app) migrateDraftPanelState(newSessionID string) {
	if newSessionID == "" {
		return
	}
	if a.sessionPanels != nil {
		if st, ok := a.sessionPanels[""]; ok {
			a.sessionPanels[newSessionID] = st
			delete(a.sessionPanels, "")
		}
	}
	if a.prefs.PanelSessions != nil {
		if st, ok := a.prefs.PanelSessions[""]; ok {
			a.prefs.PanelSessions[newSessionID] = st
			delete(a.prefs.PanelSessions, "")
			a.savePreferences()
		}
	}
}

func (a *app) cleanupSessionPanels(sessionID string) {
	if a.sessionPanels != nil {
		if st, ok := a.sessionPanels[sessionID]; ok && st != nil {
			for _, tab := range st.tabs {
				a.cleanupPanelTab(tab)
			}
			delete(a.sessionPanels, sessionID)
		}
	}
	if a.currentID == sessionID {
		a.panelTabs = nil
		a.activePanelTabID = 0
		a.panelOpen = false
	}
	if a.prefs.PanelSessions != nil {
		if _, exists := a.prefs.PanelSessions[sessionID]; exists {
			delete(a.prefs.PanelSessions, sessionID)
			a.savePreferences()
		}
	}
	for _, pw := range a.panelWindows {
		if pw.ownerSessionID == sessionID {
			a.closePanelWindow(pw, true)
		}
	}
}

func (a *app) closeAllSessionTerminals() {
	seen := map[*panelTab]bool{}
	for _, tab := range a.panelTabs {
		if tab != nil && !seen[tab] {
			seen[tab] = true
			a.cleanupPanelTab(tab)
		}
	}
	for _, st := range a.sessionPanels {
		if st == nil {
			continue
		}
		for _, tab := range st.tabs {
			if tab != nil && !seen[tab] {
				seen[tab] = true
				a.cleanupPanelTab(tab)
			}
		}
	}
	a.closeAllPopoutWindows()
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
	sw := &sessionPopoutWindow{
		sessionID:    sessionID,
		pendingFocus: true,
	}
	if d, ok := a.drafts[sessionID]; ok {
		sw.input = d.text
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
	sw.win = win
	a.sessionWindows[sessionID] = sw
	win.OnClosed(func() {
		a.update(func() {
			if cur := a.sessionWindows[sessionID]; cur == sw {
				delete(a.sessionWindows, sessionID)
			}
		})
	})
}

func (a *app) closeSessionWindow(sessionID string) {
	sw := a.sessionWindows[sessionID]
	if sw == nil || sw.closing {
		return
	}
	sw.closing = true
	delete(a.sessionWindows, sessionID)
	if sw.win != nil {
		sw.win.Close()
	}
}

func (a *app) buildSessionWindowView(c *ui.Context, sw *sessionPopoutWindow) {
	applyPlumeScrollbarWidth(c)
	accent := accentPresets[a.prefs.Accent].color
	p := plumePalette(c.Theme().Dark, accent, a.prefs.contrastValue())
	c.Root().Background(p.shell)

	title := a.sessionTitleByID(sw.sessionID)
	view := a.views[sw.sessionID]
	running := view != nil && view.cancel != nil
	_, hasModel := a.activeModel()

	headerH := float32(32)
	leftPad := float32(12)
	if runtime.GOOS == "darwin" {
		headerH = 44
		bar := c.TitleBar()
		leftPad = max(bar.Left+10, float32(78))
	}

	m := locales.In(c.Locale())
	ui.Column(c.Key("sw-root-" + sw.sessionID)).Fill().Background(p.shell).Children(func() {
		ui.Row(c.Key("sw-header-"+sw.sessionID)).Height(headerH).Shrink(0).FillWidth().
			Padding(0, 12, 0, leftPad).Gap(8).AlignItems(ui.Center).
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
				input := ui.TextAreaBase(c.Key("sw-input-"+sw.sessionID), &sw.input).
					Label(m.WindowInputLabel()).Placeholder(m.WindowInputPlaceholder()).
					PlaceholderColor(p.inkFaint).
					FontSize(a.prefs.fontSizeValue()).LineHeight(1.45).TextColor(p.ink).CaretColor(p.ink).
					Padding(10, 12, 8, 12).Lines(2, 6).Bind(&sw.inputHandle)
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
								v.cancel()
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
	model, ok := a.activeModel()
	if !ok || a.agent == nil || sessionID == "" {
		return
	}
	view := a.views[sessionID]
	if view == nil || view.loading {
		return
	}
	if view.cancel != nil {
		a.enqueueToView(view, text, nil)
		return
	}
	a.startTurn(view, text, nil, false, model)
}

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
	pw.win = win
	a.panelWindows = append(a.panelWindows, pw)
	win.OnClosed(func() {
		a.update(func() {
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
	pw.docking = true
	ownerID := pw.ownerSessionID
	tab := pw.tab
	a.closePanelWindow(pw, false)

	if ownerID != "" && ownerID != a.currentID {
		if _, ok := a.findSession(ownerID); ok {
			a.openSession(ownerID)
		}
	}
	a.panelOpen = true
	a.insertPanelTab(tab)
	a.activePanelTabID = tab.id
	a.syncCurrentSessionPanelPersistence()
	if a.focusMainWindow != nil {
		a.focusMainWindow()
	}
}

func (a *app) buildPanelWindowView(c *ui.Context, pw *panelPopoutWindow) {
	applyPlumeScrollbarWidth(c)
	accent := accentPresets[a.prefs.Accent].color
	p := plumePalette(c.Theme().Dark, accent, a.prefs.contrastValue())
	c.Root().Background(p.shell)

	headerH := float32(32)
	leftPad := float32(12)
	if runtime.GOOS == "darwin" {
		headerH = 40
		bar := c.TitleBar()
		leftPad = max(bar.Left+10, float32(76))
	}

	m := locales.In(c.Locale())
	ui.Column(c.Key(fmt.Sprintf("pw-root-%d", pw.id))).Fill().Background(p.shell).Children(func() {
		ui.Row(c.Key(fmt.Sprintf("pw-hdr-%d", pw.id))).Height(headerH).Shrink(0).FillWidth().
			Padding(0, 10, 0, leftPad).Gap(8).AlignItems(ui.Center).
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
		})

		ui.Column(c.Key(fmt.Sprintf("pw-body-%d", pw.id))).Grow(1).MinHeight(0).FillWidth().Children(func() {
			a.buildSinglePanelTabContent(c, pw.tab, p, 0)
		})
	})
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
