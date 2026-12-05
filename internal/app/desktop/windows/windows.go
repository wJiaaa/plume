// windows.go 管理多窗口会话面板状态持久化、恢复、迁移与跨窗口会话可见性判定。
package windows

import (
	"os"

	"github.com/egoist/mygo"
	"plume/internal/app/state"
)

// windows.go 实现按会话保存/恢复面板标签页，以及基于 MyGo 原生多窗口（mygo.NewWindow）的会话独立窗口与面板独立窗口。

func DefaultPopoutWindowFactory(opts mygo.WindowOptions) state.PopoutWindow {
	return mygo.NewWindow(opts)
}

// hasFocusedPopoutWindow 判定当前是否有任一独立会话窗或独立面板窗正处于前台焦点，避免用户正在看独立窗口时误发系统通知。
func (a *view) hasFocusedPopoutWindow() bool {
	for _, sw := range a.Panels.SessionWindows {
		if sw != nil && !sw.Closing && sw.Win != nil && sw.Win.IsFocused() {
			return true
		}
	}
	for _, pw := range a.Panels.PanelWindows {
		if pw != nil && !pw.Closing && pw.Win != nil && pw.Win.IsFocused() {
			return true
		}
	}
	return false
}

// --- 按会话保存与重启恢复面板状态 ---

func (a *view) panelStateForSave(open bool, width float32, tabs []*state.PanelTab, activeID int) state.SavedPanelState {
	out := state.SavedPanelState{
		Open:  open,
		Width: width,
	}
	activeIdx := 0
	for _, tab := range tabs {
		if tab == nil || tab.Kind == state.PanelStart {
			continue
		}
		var saved state.SavedPanelTab
		switch tab.Kind {
		case state.PanelFiles:
			dir := ""
			if tab.Files != nil {
				dir = tab.Files.RootPath
			}
			saved = state.SavedPanelTab{Kind: string(state.PanelFiles), Dir: dir}
		case state.PanelPreview:
			if tab.Preview == nil || tab.Preview.Path == "" {
				continue
			}
			scrollY := tab.Preview.ScrollState.Y
			if tab.Preview.Ed != nil && (tab.Preview.Mode == state.PreviewCode || (tab.Preview.Mode == state.PreviewMarkdown && tab.Preview.ShowSource)) {
				scrollY = float32(tab.Preview.Ed.ScrollY())
			}
			saved = state.SavedPanelTab{
				Kind:       string(state.PanelPreview),
				FilePath:   tab.Preview.Path,
				ScrollY:    scrollY,
				ShowSource: tab.Preview.ShowSource,
				Wrap:       state.BoolPtr(tab.Preview.Wrap),
			}
		case state.PanelGit:
			dir := ""
			if tab.Git != nil {
				dir = tab.Git.Cwd
			}
			saved = state.SavedPanelTab{Kind: string(state.PanelGit), Dir: dir}
		case state.PanelTerminal:
			saved = state.SavedPanelTab{Kind: string(state.PanelTerminal), Dir: tab.Dir, CustomTitle: tab.CustomTitle}
		case state.PanelSkinStudio:
			saved = state.SavedPanelTab{Kind: string(state.PanelSkinStudio)}
		default:
			continue
		}
		if tab.Id == activeID {
			activeIdx = len(out.Tabs)
		}
		out.Tabs = append(out.Tabs, saved)
	}
	out.ActiveIdx = activeIdx
	return out
}

func (a *view) syncCurrentSessionPanelPersistence() {
	sid := a.CurrentID
	if a.Panels.SessionPanels == nil {
		a.Panels.SessionPanels = map[string]*state.SessionPanelState{}
	}
	st := a.Panels.SessionPanels[sid]
	if st == nil {
		var savedW float32
		if a.Prefs.PanelSessions != nil {
			savedW = a.Prefs.PanelSessions[sid].Width
		}
		st = &state.SessionPanelState{Width: savedW}
		a.Panels.SessionPanels[sid] = st
	}
	st.Open = a.Panels.PanelOpen
	st.Maximized = a.Panels.PanelHeader.Maximized
	st.Tabs = a.Panels.PanelTabs
	st.ActiveTabID = a.Panels.ActivePanelTabID
	a.SessionUIEntryFor(sid).Panel = st
	saved := a.panelStateForSave(a.Panels.PanelOpen, st.Width, a.Panels.PanelTabs, a.Panels.ActivePanelTabID)
	if a.Prefs.PanelSessions == nil {
		a.Prefs.PanelSessions = map[string]state.SavedPanelState{}
	}
	if !saved.Open && len(saved.Tabs) == 0 && saved.Width <= 0 {
		delete(a.Prefs.PanelSessions, sid)
	} else {
		a.Prefs.PanelSessions[sid] = saved
	}
	a.SavePreferences()
}

func (a *view) saveCurrentSessionPanelState() {
	a.syncCurrentSessionPanelPersistence()
}

func (a *view) restoreSessionPanelState(sessionID string) {
	// 离开旧会话前暂停其面板内正在播放的音视频，防止隐藏会话持续解码发声。
	for _, tab := range a.Panels.PanelTabs {
		if tab != nil && tab.Preview != nil {
			tab.Preview.ImgView.Dragging = false
			tab.Preview.ImgView.Gliding = false
			if tab.Preview.VideoPlayer != nil {
				tab.Preview.VideoPlayer.Pause()
			}
			if tab.Preview.AudioPlayer != nil {
				tab.Preview.AudioPlayer.Pause()
			}
		}
	}
	a.ClosePanelAddMenu()
	if a.host.ResetPanelHeaderTransient != nil {
		a.host.ResetPanelHeaderTransient()
	}
	if a.Panels.SessionPanels != nil {
		if live, ok := a.Panels.SessionPanels[sessionID]; ok && live != nil {
			a.Panels.PanelOpen = live.Open
			a.Panels.PanelHeader.Maximized = live.Maximized && live.Open
			a.Panels.PanelTabs = live.Tabs
			a.Panels.ActivePanelTabID = live.ActiveTabID
			return
		}
	}

	a.Panels.PanelOpen = false
	a.Panels.PanelHeader.Maximized = false
	a.Panels.PanelTabs = nil
	a.Panels.ActivePanelTabID = 0

	saved, ok := a.Prefs.PanelSessions[sessionID]
	if !ok {
		return
	}

	var restored []*state.PanelTab
	var activeID int
	cwd := a.CurrentSessionCWD()
	var extra []string
	if proj := a.CurrentProject(); proj != nil {
		extra = proj.ExtraFolders()
	}

	for idx, st := range saved.Tabs {
		var tab *state.PanelTab
		switch state.PanelTabKind(st.Kind) {
		case state.PanelFiles:
			dir := st.Dir
			if dir == "" {
				dir = cwd
			}
			a.Panels.NextPanelTabID++
			fst := &state.FilesPanelState{}
			tab = &state.PanelTab{Id: a.Panels.NextPanelTabID, Kind: state.PanelFiles, Files: fst}
			if dir != "" && a.host.RebindFilesPanel != nil {
				a.host.RebindFilesPanel(fst, dir, extra, true)
			}
		case state.PanelPreview:
			if st.FilePath == "" {
				continue
			}
			if _, err := os.Stat(st.FilePath); err != nil {
				continue
			}
			a.Panels.NextPanelTabID++
			wrapVal := true
			if st.Wrap != nil {
				wrapVal = *st.Wrap
			}
			rel := st.FilePath
			if a.host.PreviewRelPath != nil {
				rel = a.host.PreviewRelPath(st.FilePath)
			}
			pst := &state.PreviewPanelState{
				Path:           st.FilePath,
				RelPath:        rel,
				Mode:           state.PreviewLoading,
				ShowSource:     st.ShowSource,
				Wrap:           wrapVal,
				PendingScrollY: st.ScrollY,
			}
			tab = &state.PanelTab{Id: a.Panels.NextPanelTabID, Kind: state.PanelPreview, Preview: pst}
			if a.host.LoadFilePreview != nil {
				a.host.LoadFilePreview(pst)
			}
		case state.PanelGit:
			dir := st.Dir
			if dir == "" {
				dir = cwd
			}
			a.Panels.NextPanelTabID++
			gst := &state.GitPanelState{Cwd: dir}
			tab = &state.PanelTab{Id: a.Panels.NextPanelTabID, Kind: state.PanelGit, Git: gst}
			if dir != "" && a.host.RefreshGitPanel != nil {
				a.host.RefreshGitPanel(gst)
			}
		case state.PanelTerminal:
			a.Panels.NextPanelTabID++
			a.Panels.NextTerminalNum++
			tab = &state.PanelTab{Id: a.Panels.NextPanelTabID, Kind: state.PanelTerminal, Number: a.Panels.NextTerminalNum, Dir: st.Dir, CustomTitle: st.CustomTitle}
			if a.host.StartTerminal != nil {
				a.host.StartTerminal(tab)
			}
		case state.PanelSkinStudio:
			a.Panels.NextPanelTabID++
			tab = &state.PanelTab{Id: a.Panels.NextPanelTabID, Kind: state.PanelSkinStudio}
		}
		if tab != nil {
			restored = append(restored, tab)
			if idx == saved.ActiveIdx {
				activeID = tab.Id
			}
		}
	}
	if len(restored) > 0 && activeID == 0 {
		activeID = restored[0].Id
	}
	a.Panels.PanelTabs = restored
	a.Panels.ActivePanelTabID = activeID
	a.Panels.PanelOpen = saved.Open && len(restored) > 0
	if a.Panels.SessionPanels == nil {
		a.Panels.SessionPanels = map[string]*state.SessionPanelState{}
	}
	st := &state.SessionPanelState{
		Open:        a.Panels.PanelOpen,
		Width:       saved.Width,
		Tabs:        a.Panels.PanelTabs,
		ActiveTabID: a.Panels.ActivePanelTabID,
	}
	a.Panels.SessionPanels[sessionID] = st
	a.SessionUIEntryFor(sessionID).Panel = st
}

func (a *view) migrateDraftPanelState(newSessionID string) {
	if newSessionID == "" {
		return
	}
	if a.Panels.SessionPanels != nil {
		if st, ok := a.Panels.SessionPanels[""]; ok {
			a.Panels.SessionPanels[newSessionID] = st
			a.SessionUIEntryFor(newSessionID).Panel = st
			delete(a.Panels.SessionPanels, "")
		}
	}
	if a.Composer.SessionUIStore != nil {
		if e, ok := a.Composer.SessionUIStore[""]; ok {
			e.Panel = nil
		}
	}
	for _, pw := range a.Panels.PanelWindows {
		if pw != nil && pw.OwnerSessionID == "" {
			pw.OwnerSessionID = newSessionID
		}
	}
	if a.Prefs.PanelSessions != nil {
		if st, ok := a.Prefs.PanelSessions[""]; ok {
			a.Prefs.PanelSessions[newSessionID] = st
			delete(a.Prefs.PanelSessions, "")
			a.SavePreferences()
		}
	}
}

func (a *view) cleanupSessionPanels(sessionID string) {
	if a.Panels.SessionPanels != nil {
		if st, ok := a.Panels.SessionPanels[sessionID]; ok && st != nil {
			for _, tab := range st.Tabs {
				a.host.CleanupPanelTab(tab)
			}
			delete(a.Panels.SessionPanels, sessionID)
		}
	}
	if a.Composer.SessionUIStore != nil {
		if e := a.Composer.SessionUIStore[sessionID]; e != nil {
			e.Panel = nil
		}
	}
	if a.CurrentID == sessionID {
		a.Panels.PanelTabs = nil
		a.Panels.ActivePanelTabID = 0
		a.Panels.PanelOpen = false
		a.Panels.PanelHeader.Maximized = false
	}
	if a.Prefs.PanelSessions != nil {
		if _, exists := a.Prefs.PanelSessions[sessionID]; exists {
			delete(a.Prefs.PanelSessions, sessionID)
			a.SavePreferences()
		}
	}
	// 先拍快照再关闭，避免 closePanelWindow 原地删除 a.panelWindows 元素导致跳过相邻窗口。
	var owned []*state.PanelPopoutWindow
	for _, pw := range a.Panels.PanelWindows {
		if pw.OwnerSessionID == sessionID {
			owned = append(owned, pw)
		}
	}
	for _, pw := range owned {
		a.closePanelWindow(pw, true)
	}
}

func (a *view) closeAllSessionTerminals() {
	seen := map[*state.PanelTab]bool{}
	for _, tab := range a.Panels.PanelTabs {
		if tab != nil && !seen[tab] {
			seen[tab] = true
			a.host.CleanupPanelTab(tab)
		}
	}
	for _, st := range a.Panels.SessionPanels {
		if st == nil {
			continue
		}
		for _, tab := range st.Tabs {
			if tab != nil && !seen[tab] {
				seen[tab] = true
				a.host.CleanupPanelTab(tab)
			}
		}
	}
	a.closeAllPopoutWindows()
}
