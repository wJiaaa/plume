// windows.go 管理多窗口会话面板状态持久化、恢复、迁移与跨窗口会话可见性判定。
package main

import (
	"os"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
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
	maximized   bool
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
	a.sessionPanels[sid] = &sessionPanelState{
		open:        a.panelOpen,
		maximized:   a.panelHeader.maximized,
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
		maximized:   a.panelHeader.maximized,
		width:       a.prefs.PanelWidth,
		tabs:        a.panelTabs,
		activeTabID: a.activePanelTabID,
	}
	a.syncCurrentSessionPanelPersistence()
}

func (a *app) restoreSessionPanelState(sessionID string) {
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
