// panel_files_host.go 管理 Host 私有标签表、预览下拉树表、跨窗确认弹窗目标映射及视图通知辅助。
package files

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/display"
)

func (h *Host) ensureTabs() {
	if h.tabs == nil {
		h.tabs = map[int]*TabState{}
	}
}

func (h *Host) tab(tabID int) *TabState {
	if h == nil || tabID <= 0 || h.tabs == nil {
		return nil
	}
	return h.tabs[tabID]
}

func (h *Host) ensureTab(ref statewf.PanelTabRef) (*TabState, bool) {
	h.ensureTabs()
	if st := h.tabs[ref.ID]; st != nil {
		st.ID = ref.ID
		return st, false
	}
	st := &TabState{
		ID:      ref.ID,
		Owner:   ref.Owner.Normalized(),
		Visible: true,
	}
	h.tabs[ref.ID] = st
	return st, true
}

func (h *Host) ensurePreviewTree(treeKey string) *TabState {
	key := strings.TrimSpace(treeKey)
	if h == nil || key == "" {
		return nil
	}
	if h.previewTrees == nil {
		h.previewTrees = map[string]*TabState{}
	}
	if st := h.previewTrees[key]; st != nil {
		return st
	}
	st := &TabState{isPreviewTree: true}
	h.previewTrees[key] = st
	return st
}

func (h *Host) previewTree(treeKey string) *TabState {
	key := strings.TrimSpace(treeKey)
	if h == nil || key == "" || h.previewTrees == nil {
		return nil
	}
	return h.previewTrees[key]
}

func (h *Host) resetPreviewTree(treeKey string) {
	st := h.previewTree(treeKey)
	if st == nil {
		return
	}
	st.TreeGen++
	st.StopSearch()
	st.Query = ""
	st.PrevQuery = ""
	st.SearchScope = ""
	st.SearchHits = nil
	st.ContentGroups = nil
	st.SearchTruncated = false
	st.Searching = false
	if st.SearchScroll != nil {
		st.SearchScroll.ScrollTo(0, 0)
	}
}

func (h *Host) disposePreviewTree(treeKey string) {
	key := strings.TrimSpace(treeKey)
	if h == nil || key == "" || h.previewTrees == nil {
		return
	}
	if st := h.previewTrees[key]; st != nil {
		st.TreeGen++
		ResetFilesDragState(st)
		st.StopWatchers()
		st.CancelOps()
		delete(h.previewTrees, key)
	}
}

func windowScopeID(win *state.WindowScope) string {
	if win == nil || strings.TrimSpace(win.WindowID) == "" {
		return state.MainWindowID
	}
	return win.WindowID
}

func (h *Host) registerConfirmTarget(st *TabState) int {
	if h == nil || st == nil {
		return 0
	}
	if st.ID > 0 && h.tabs != nil && h.tabs[st.ID] == st {
		return st.ID
	}
	if h.adHocConfirmTabs == nil {
		h.adHocConfirmTabs = map[int]*TabState{}
	}
	h.nextAdHocTabID--
	id := h.nextAdHocTabID
	h.adHocConfirmTabs[id] = st
	return id
}

func (h *Host) releaseConfirmTarget(id int) *TabState {
	if h == nil || id == 0 {
		return nil
	}
	if id > 0 {
		return h.tab(id)
	}
	if h.adHocConfirmTabs == nil {
		return nil
	}
	st := h.adHocConfirmTabs[id]
	delete(h.adHocConfirmTabs, id)
	return st
}

func (h *Host) setConfirmDeleteTab(winID string, st *TabState) {
	if h == nil {
		return
	}
	h.clearConfirmDeleteTab(winID)
	if h.confirmDeleteTabs == nil {
		h.confirmDeleteTabs = map[string]int{}
	}
	if id := h.registerConfirmTarget(st); id != 0 {
		h.confirmDeleteTabs[winID] = id
	}
}

func (h *Host) takeConfirmDeleteTab(winID string) *TabState {
	if h == nil || h.confirmDeleteTabs == nil {
		return nil
	}
	id := h.confirmDeleteTabs[winID]
	delete(h.confirmDeleteTabs, winID)
	return h.releaseConfirmTarget(id)
}

func (h *Host) clearConfirmDeleteTab(winID string) {
	if h == nil || h.confirmDeleteTabs == nil {
		return
	}
	if id, ok := h.confirmDeleteTabs[winID]; ok {
		delete(h.confirmDeleteTabs, winID)
		if id < 0 && h.adHocConfirmTabs != nil {
			delete(h.adHocConfirmTabs, id)
		}
	}
}

func (h *Host) setConfirmConflictTab(winID string, st *TabState, names []string) {
	if h == nil {
		return
	}
	h.clearConfirmConflictTab(winID)
	if h.confirmConflictTabs == nil {
		h.confirmConflictTabs = map[string]int{}
	}
	if id := h.registerConfirmTarget(st); id != 0 {
		h.confirmConflictTabs[winID] = id
	}
	if len(names) > 0 {
		if h.confirmConflictNames == nil {
			h.confirmConflictNames = map[string][]string{}
		}
		h.confirmConflictNames[winID] = append([]string(nil), names...)
	}
}

func (h *Host) peekConfirmConflictNames(winID string) []string {
	if h == nil || h.confirmConflictNames == nil {
		return nil
	}
	return h.confirmConflictNames[winID]
}

func (h *Host) takeConfirmConflictTab(winID string) *TabState {
	if h == nil || h.confirmConflictTabs == nil {
		return nil
	}
	id := h.confirmConflictTabs[winID]
	delete(h.confirmConflictTabs, winID)
	if h.confirmConflictNames != nil {
		delete(h.confirmConflictNames, winID)
	}
	return h.releaseConfirmTarget(id)
}

func (h *Host) clearConfirmConflictTab(winID string) {
	if h == nil {
		return
	}
	if h.confirmConflictNames != nil {
		delete(h.confirmConflictNames, winID)
	}
	if h.confirmConflictTabs == nil {
		return
	}
	if id, ok := h.confirmConflictTabs[winID]; ok {
		delete(h.confirmConflictTabs, winID)
		if id < 0 && h.adHocConfirmTabs != nil {
			delete(h.adHocConfirmTabs, id)
		}
	}
}

func isElementFocused(el ui.Element) bool {
	if !el.Valid() {
		return false
	}
	return ui.Untrack(el.Focused)
}

func isElementFocusWithin(el ui.Element) bool {
	if !el.Valid() {
		return false
	}
	return ui.Untrack(el.FocusWithin)
}

func tabTooltipForState(st *TabState, m locales.Messages) string {
	if st != nil && strings.TrimSpace(st.RootPath) != "" {
		return display.ShortPath(st.RootPath, 0)
	}
	return m.MenuProjectFiles()
}

func (a *view) ownerSessionID(st *TabState) string {
	if st != nil {
		if sid := strings.TrimSpace(st.Owner.SessionID); sid != "" {
			return sid
		}
	}
	return a.app.PanelSessionID()
}

func (a *view) openFilePreviewAtLine(filePath string, line int) {
	if a.host.OpenFilePreviewAtLine != nil && line > 0 {
		a.host.OpenFilePreviewAtLine(filePath, line)
		return
	}
	if a.host.OpenFilePreview != nil {
		a.host.OpenFilePreview(filePath)
	}
}

func (a *view) closePanelAddMenu() {
	if a != nil && a.app != nil && a.app.Host.ClosePanelAddMenu != nil {
		a.app.Host.ClosePanelAddMenu()
	}
}

func (a *view) notifyPopoutWindows() {
	a.app.NotifyPopoutWindows()
}

func (a *view) notifyPersist(tabID int) {
	if a.host.OnPersistNeeded != nil && tabID > 0 {
		a.host.OnPersistNeeded(tabID)
	}
}

func (a *view) notifyPanel() {
	if a != nil && a.app != nil {
		a.app.PanelSignals().BumpFiles()
	}
}

func (a *view) notifyPanelModal() {
	if a != nil && a.app != nil {
		a.app.PanelSignals().BumpPanelModal()
	}
}

func (a *view) notifyForState(st *TabState) {
	if st != nil && st.isPreviewTree {
		a.notifyPanelModal()
		return
	}
	a.notifyPanel()
}

func (a *view) notifyTabMetaAndFrame() {
	if a != nil && a.app != nil {
		ps := a.app.PanelSignals()
		ps.BumpTabMeta()
		ps.BumpFrame()
	}
}
