// windows.go 管理多窗口会话面板状态持久化、恢复、迁移与跨窗口会话可见性判定。
package app

import (
	"os"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// windows.go 实现按会话保存/恢复面板标签页，以及基于 MyGo 原生多窗口（mygo.NewWindow）的会话独立窗口与面板独立窗口。

// popoutWindow 抽象独立窗口句柄，生产环境由 *mygo.Window 实现，测试中可注入轻量替身。
type popoutWindow interface {
	Focus()
	IsFocused() bool
	Close()
	SetAlwaysOnTop(bool)
	Update(fn func())
	Bounds() mygo.Rectangle
	OnClose(fn func(e *mygo.CloseEvent)) func()
	OnClosed(fn func()) func()
}

type popoutWindowFactory func(opts mygo.WindowOptions) popoutWindow

func defaultPopoutWindowFactory(opts mygo.WindowOptions) popoutWindow {
	return mygo.NewWindow(opts)
}

// hasFocusedPopoutWindow 判定当前是否有任一独立会话窗或独立面板窗正处于前台焦点，避免用户正在看独立窗口时误发系统通知。
func (a *app) hasFocusedPopoutWindow() bool {
	for _, sw := range a.sessionWindows {
		if sw != nil && !sw.closing && sw.win != nil && sw.win.IsFocused() {
			return true
		}
	}
	for _, pw := range a.panelWindows {
		if pw != nil && !pw.closing && pw.win != nil && pw.win.IsFocused() {
			return true
		}
	}
	return false
}

// sessionPanelState 在内存中保留每个会话的常驻面板（终端/文件树/预览/Git），切会话不重建。
type sessionPanelState struct {
	open        bool
	maximized   bool
	width       float32
	tabs        []*panelTab
	activeTabID int
}

// sessionPopoutWindow 表示通过「在新窗口中打开」弹出的独立会话窗口。
type sessionPopoutWindow struct {
	sessionID            string
	win                  popoutWindow
	alwaysOnTop          bool
	listState            ui.ListState
	scrollState          ui.ScrollState
	input                string
	inputHandle          ui.Handle
	composerHandle       ui.Handle
	pendingFocus         bool
	pendingDraft         string
	pendingDraftSet      bool
	pendingDraftFromMain bool
	inputDirty           bool
	expanding            bool
	argHint              sessionWindowArgHintCache
	closing              bool
	pendingToasts        []ui.Toast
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
	pendingToasts  []ui.Toast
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
			scrollY := tab.preview.scrollState.Y
			if tab.preview.ed != nil && (tab.preview.mode == previewCode || (tab.preview.mode == previewMarkdown && tab.preview.showSource)) {
				scrollY = float32(tab.preview.ed.ScrollY())
			}
			saved = savedPanelTab{
				Kind:       string(panelPreview),
				FilePath:   tab.preview.path,
				ScrollY:    scrollY,
				ShowSource: tab.preview.showSource,
				Wrap:       boolPtr(tab.preview.wrap),
			}
		case panelGit:
			dir := ""
			if tab.git != nil {
				dir = tab.git.cwd
			}
			saved = savedPanelTab{Kind: string(panelGit), Dir: dir}
		case panelTerminal:
			saved = savedPanelTab{Kind: string(panelTerminal), Dir: tab.dir, CustomTitle: tab.customTitle}
		case panelSkinStudio:
			saved = savedPanelTab{Kind: string(panelSkinStudio)}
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
	st := &sessionPanelState{
		open:        a.panelOpen,
		maximized:   a.panelHeader.maximized,
		width:       a.prefs.PanelWidth,
		tabs:        a.panelTabs,
		activeTabID: a.activePanelTabID,
	}
	a.sessionPanels[sid] = st
	a.sessionUIEntryFor(sid).panel = st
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
	a.syncCurrentSessionPanelPersistence()
}

func (a *app) restoreSessionPanelState(sessionID string) {
	// 离开旧会话前暂停其面板内正在播放的音视频，防止隐藏会话持续解码发声。
	for _, tab := range a.panelTabs {
		if tab != nil && tab.preview != nil {
			if tab.preview.videoPlayer != nil {
				tab.preview.videoPlayer.Pause()
			}
			if tab.preview.audioPlayer != nil {
				tab.preview.audioPlayer.Pause()
			}
		}
	}
	a.closePanelAddMenu()
	a.resetPanelHeaderTransient()
	if a.sessionPanels != nil {
		if live, ok := a.sessionPanels[sessionID]; ok && live != nil {
			a.panelOpen = live.open
			a.panelHeader.maximized = live.maximized && live.open
			a.panelTabs = live.tabs
			a.activePanelTabID = live.activeTabID
			if live.width >= panelMinWidth {
				a.prefs.PanelWidth = normalizePanelWidth(live.width)
			}
			return
		}
	}

	a.panelOpen = false
	a.panelHeader.maximized = false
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
			wrapVal := true
			if st.Wrap != nil {
				wrapVal = *st.Wrap
			}
			pst := &previewPanelState{
				path:           st.FilePath,
				relPath:        a.previewRelPath(st.FilePath),
				mode:           previewLoading,
				showSource:     st.ShowSource,
				wrap:           wrapVal,
				pendingScrollY: st.ScrollY,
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
			tab = &panelTab{id: a.nextPanelTabID, kind: panelTerminal, number: a.nextTerminalNum, dir: st.Dir, customTitle: st.CustomTitle}
			a.startTerminal(tab)
		case panelSkinStudio:
			a.nextPanelTabID++
			tab = &panelTab{id: a.nextPanelTabID, kind: panelSkinStudio}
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
	st := &sessionPanelState{
		open:        a.panelOpen,
		width:       a.prefs.PanelWidth,
		tabs:        a.panelTabs,
		activeTabID: a.activePanelTabID,
	}
	a.sessionPanels[sessionID] = st
	a.sessionUIEntryFor(sessionID).panel = st
}

func (a *app) migrateDraftPanelState(newSessionID string) {
	if newSessionID == "" {
		return
	}
	if a.sessionPanels != nil {
		if st, ok := a.sessionPanels[""]; ok {
			a.sessionPanels[newSessionID] = st
			a.sessionUIEntryFor(newSessionID).panel = st
			delete(a.sessionPanels, "")
		}
	}
	if a.sessionUIStore != nil {
		if e, ok := a.sessionUIStore[""]; ok {
			e.panel = nil
		}
	}
	for _, pw := range a.panelWindows {
		if pw != nil && pw.ownerSessionID == "" {
			pw.ownerSessionID = newSessionID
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
	if a.sessionUIStore != nil {
		if e := a.sessionUIStore[sessionID]; e != nil {
			e.panel = nil
		}
	}
	if a.currentID == sessionID {
		a.panelTabs = nil
		a.activePanelTabID = 0
		a.panelOpen = false
		a.panelHeader.maximized = false
	}
	if a.prefs.PanelSessions != nil {
		if _, exists := a.prefs.PanelSessions[sessionID]; exists {
			delete(a.prefs.PanelSessions, sessionID)
			a.savePreferences()
		}
	}
	// 先拍快照再关闭，避免 closePanelWindow 原地删除 a.panelWindows 元素导致跳过相邻窗口。
	var owned []*panelPopoutWindow
	for _, pw := range a.panelWindows {
		if pw.ownerSessionID == sessionID {
			owned = append(owned, pw)
		}
	}
	for _, pw := range owned {
		a.closePanelWindow(pw, true)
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
