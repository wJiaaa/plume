// panel_actions.go 实现原生内置浏览器面板直连宿主的导航、休眠标签唤醒、单轨收藏星标切换、
// 视口缩放、元素检视、审批处理、接管停止、外部打开与崩溃恢复（零 RPC、主线程零锁）。
package browser

import (
	"strings"

	"plume/internal/app/state/kit/browserdata"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/infra/locales"
)

func (st *browserPanelState) syncMount(visible, focused bool) {
	if st.disposed || st.host.SyncMount == nil {
		return
	}
	reloadNeeded, err := st.host.SyncMount(MountInfo{
		TabID:     st.tab.ID,
		SessionID: st.sessionID(),
		WebTabID:  st.activeWebTabID(),
		WindowID:  st.tab.Owner.WindowID,
		Popout:    statewf.IsPopoutWindow(st.tab.Owner.WindowID),
		Visible:   visible,
		Focused:   focused,
		Width:     st.peekWidth(),
		Height:    st.peekHeight(),
		MountSeq:  st.tab.MountSeq,
	})
	if err != nil {
		st.lastErr = err.Error()
		st.bumpPanel()
		return
	}
	if reloadNeeded {
		st.refreshFromHost()
	}
}

func (st *browserPanelState) navigate(op, webTabID string) {
	if st.disposed || st.isLocked() {
		return
	}
	if op == "reload" {
		if active := st.resolveActiveTab(); active != nil && active.Loading {
			op = "stop"
		}
	}
	targetID := panelFirstNonEmpty(webTabID, st.activeWebTabID())
	st.lastErr = ""
	if st.host.Navigate == nil {
		st.refreshFromHost()
		return
	}
	st.host.Navigate(st.tab.ID, st.sessionID(), targetID, op, st.finishPageAction)
}

func (st *browserPanelState) finishPageAction(err error) {
	if st.disposed {
		return
	}
	if err != nil {
		st.lastErr = err.Error()
		st.bumpPanel()
		return
	}
	st.refreshFromHost()
}

func (st *browserPanelState) switchTab(tab WebTab) {
	if st.disposed || st.isLocked() {
		return
	}
	st.setUserPinned(true)
	st.pendingNewTab = false
	st.setAddrDirty(false)
	st.awaitingNavSync = false
	st.lastSyncedTabID = tab.ID
	st.lastSyncedURL = tab.URL
	st.localSnap.ActiveTabID = tab.ID
	st.tab.ActiveWebID = tab.ID
	if st.addrDraftSig.Peek() != tab.URL {
		st.addrDraftSig.Set(tab.URL)
	}
	st.lastErr = ""
	if st.host.SwitchTab != nil {
		if err := st.host.SwitchTab(st.tab.ID, st.sessionID(), tab.ID); err != nil {
			st.lastErr = err.Error()
			st.bumpPanel()
			return
		}
	}
	st.refreshFromHost()
}

func (st *browserPanelState) closeTab(webTabID string) {
	if st.disposed || st.isLocked() {
		return
	}
	delete(st.wakingTabs, webTabID)
	if st.viewportMenuOpen || st.moreMenuOpen {
		st.viewportMenuOpen = false
		st.moreMenuOpen = false
		st.bumpOverlay()
	}
	st.lastErr = ""
	if st.host.CloseTab != nil {
		if err := st.host.CloseTab(st.tab.ID, st.sessionID(), webTabID); err != nil {
			st.lastErr = err.Error()
			st.bumpPanel()
			return
		}
	}
	st.refreshFromHost()
}

func (st *browserPanelState) navigateFromOmnibox(raw string, newTab bool) {
	if st.disposed || st.isLocked() {
		return
	}
	input := strings.TrimSpace(raw)
	if input == "" {
		return
	}
	if !newTab {
		if active := st.resolveActiveTab(); active != nil {
			st.lastSyncedTabID = active.ID
			st.lastSyncedURL = active.URL
		}
	}
	st.setAddrDirty(false)
	st.awaitingNavSync = true
	st.blurAddrInput()
	st.lastErr = ""
	if st.host.OpenFromOmnibox == nil {
		st.refreshFromHost()
		return
	}
	st.host.OpenFromOmnibox(st.tab.ID, st.sessionID(), st.cwd, input, newTab, st.finishPageAction)
}

// toggleFavorite 直接切换 browser.json 单轨 StartPage.Apps 收藏项（彻底消除旧书签 KV 双轨）。
func (st *browserPanelState) toggleFavorite() {
	if st.disposed || st.isLocked() || st.startPage == nil {
		return
	}
	active := st.resolveActiveTab()
	if active == nil || strings.TrimSpace(active.URL) == "" {
		return
	}
	st.lastErr = ""
	if _, err := st.startPage.toggleFavorite(active.Title, active.URL); err != nil {
		st.lastErr = err.Error()
		st.bumpPanel()
		return
	}
	st.startPage.bumpLocal()
}

func (st *browserPanelState) applyViewport(vp browserdata.ViewportSpec) {
	if st.disposed || st.isLocked() {
		return
	}
	active := st.resolveActiveTab()
	if active == nil {
		return
	}
	norm := browserdata.NormalizeViewport(vp)
	for i := range st.localSnap.Tabs {
		if st.localSnap.Tabs[i].ID == active.ID {
			st.localSnap.Tabs[i].Viewport = norm
			break
		}
	}
	st.bumpPanel()
	if st.host.SetViewport == nil {
		st.refreshFromHost()
		return
	}
	st.host.SetViewport(st.tab.ID, st.sessionID(), active.ID, norm, st.finishPageAction)
}

func (st *browserPanelState) toggleInspect(explicit *bool) {
	if st.disposed || st.isLocked() {
		return
	}
	if st.viewportMenuOpen || st.moreMenuOpen {
		st.viewportMenuOpen = false
		st.moreMenuOpen = false
		st.bumpOverlay()
	}
	next := !st.localSnap.InspectActive
	if explicit != nil {
		next = *explicit
	}
	st.localSnap.InspectActive = next
	if !next {
		st.localSnap.Inspect = nil
	}
	st.bumpInspect()
	if st.host.ToggleInspect != nil {
		if err := st.host.ToggleInspect(st.tab.ID, st.sessionID(), st.activeWebTabID(), next); err != nil {
			st.lastErr = err.Error()
			st.bumpPanel()
			return
		}
	}
	st.refreshFromHost()
}

func (st *browserPanelState) sendInspectToAgent() {
	if st.disposed || st.localSnap.Inspect == nil {
		return
	}
	tabID := panelFirstNonEmpty(st.localSnap.Inspect.TabID, st.activeWebTabID())
	if st.host.SendInspect != nil {
		if err := st.host.SendInspect(st.tab.ID, st.sessionID(), tabID, true); err != nil {
			st.lastErr = err.Error()
			st.bumpPanel()
			return
		}
	}
	st.localSnap.Inspect = nil
	st.localSnap.InspectActive = false
	st.bumpInspect()
	st.refreshFromHost()
}

func (st *browserPanelState) dismissInspect() {
	if st.disposed {
		return
	}
	st.localSnap.Inspect = nil
	st.localSnap.InspectActive = false
	st.bumpInspect()
	if st.host.DismissInspect != nil {
		if err := st.host.DismissInspect(st.tab.ID, st.sessionID(), st.activeWebTabID()); err != nil {
			st.lastErr = err.Error()
			st.bumpPanel()
			return
		}
	}
	st.refreshFromHost()
}

func (st *browserPanelState) resolveApproval(apr Approval, approved, always bool) {
	if st.disposed {
		return
	}
	if st.host.ResolveApproval != nil {
		if err := st.host.ResolveApproval(st.sessionID(), apr.ID, approved, always && apr.AllowAlways); err != nil {
			st.lastErr = err.Error()
			st.bumpPanel()
			return
		}
	}
	st.refreshFromHost()
}

func (st *browserPanelState) stopTakeover() {
	if st.disposed {
		return
	}
	st.localSnap.AgentLock = browserdata.AgentLockState{Locked: false}
	st.localSnap.ActiveTabLock = browserdata.AgentLockState{Locked: false}
	st.bumpPanel()
	if st.host.StopTakeover != nil {
		if err := st.host.StopTakeover(st.sessionID()); err != nil {
			st.lastErr = err.Error()
			st.bumpPanel()
			return
		}
	}
	st.refreshFromHost()
}

func (st *browserPanelState) openDevTools() {
	if st.disposed || st.isLocked() {
		return
	}
	if st.host.OpenDevTools != nil {
		if err := st.host.OpenDevTools(st.tab.ID, st.sessionID(), st.activeWebTabID()); err != nil {
			st.lastErr = err.Error()
			st.bumpPanel()
		}
	}
}

func (st *browserPanelState) openExternal() {
	if st.disposed || st.isLocked() {
		return
	}
	active := st.resolveActiveTab()
	if active == nil || strings.TrimSpace(active.URL) == "" {
		return
	}
	if !isSafeHTTPURL(active.URL) {
		st.lastErr = locales.BrowserSchemeBlocked()
		st.bumpPanel()
		return
	}
	if st.host.OpenExternal != nil {
		if err := st.host.OpenExternal(active.URL); err != nil {
			st.lastErr = err.Error()
			st.bumpPanel()
		}
	}
}

func (st *browserPanelState) recoverCrash() {
	if st.disposed {
		return
	}
	st.localSnap.Crashed = false
	st.bumpPanel()
	if st.host.RecoverCrash != nil {
		if err := st.host.RecoverCrash(st.tab.ID, st.sessionID(), st.activeWebTabID()); err != nil {
			st.lastErr = err.Error()
			st.bumpPanel()
			return
		}
	}
	st.refreshFromHost()
}

// ensureDormantActiveTabWakeup 对休眠（Sleeping）或未加载的当前可见标签去重派发异步唤醒。
func (st *browserPanelState) ensureDormantActiveTabWakeup() {
	if st.disposed || !st.peekShown() || st.localSnap.Crashed {
		return
	}
	if st.host.WebViewAvailable != nil && !st.host.WebViewAvailable() {
		return
	}
	active := st.resolveActiveTab()
	if active == nil || (!active.Sleeping && (active.Loaded || active.Loading || active.Creating)) {
		return
	}
	st.wakeDormantTab(active.ID)
}

func (st *browserPanelState) wakeDormantTab(webTabID string) {
	if webTabID == "" || st.wakingTabs[webTabID] {
		return
	}
	st.wakingTabs[webTabID] = true
	done := func(err error) {
		if st.disposed {
			return
		}
		if err != nil {
			delete(st.wakingTabs, webTabID)
			st.lastErr = err.Error()
			st.bumpPanel()
			return
		}
		st.pullHostSnapshot()
		st.bumpLocal()
	}
	if st.host.WakeTab != nil {
		st.host.WakeTab(st.tab.ID, st.sessionID(), webTabID, done)
		return
	}
	if st.host.Navigate != nil {
		st.host.Navigate(st.tab.ID, st.sessionID(), webTabID, "reload", done)
		return
	}
	done(nil)
}
