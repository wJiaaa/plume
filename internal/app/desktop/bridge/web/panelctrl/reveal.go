// reveal.go 负责浏览器面板的礼貌非侵入式揭示、新开/移窗/关闭清理与静音、
// 标题防抖通知以及表面归属解析。
package panelctrl

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	deskweb "plume/internal/app/desktop/bridge/web"
	"plume/internal/app/state"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
)

// CleanupPanelTab 在关闭浏览器面板标签或独立弹出窗时取消对应检视轮询并按剩余窗口数静音或卸载标签（须在 UI 主线程调用）。
func (c *Controller) CleanupPanelTab(tabID int, kind statewf.PanelTabKind) {
	if c == nil || kind != statewf.PanelBrowser {
		return
	}
	baseKind := string(statewf.PanelBrowser)
	surfID := c.BrowserSurfaceID(tabID)
	c.cancelInspectPollersBySurface(baseKind, surfID)
	poolSID := c.resolvePoolSID(c.resolveSessionForPanelTab(tabID))
	if alt := findOtherVisibleBrowserSurface(c.activeSessionID(), c.deps.PanelCtrl, c, poolSID, tabID); alt != "" {
		c.rememberPrimarySurface(poolSID, alt)
	} else {
		c.forgetPrimarySurface(poolSID, surfID)
	}
	delete(c.userPinnedTab, surfID)
	c.cleanupBrowserPanelTab(tabID)
}

// NotifyBrowserPageMeta 刷新浏览器局部视图，并仅在标题真实变化且命中可见主面板/同会话副窗时通知 TabMetaRev。
func (c *Controller) NotifyBrowserPageMeta(sessionID, tabID string) {
	if c == nil {
		return
	}
	c.NotifyLocal()
	c.runUI(func() {
		if !c.BrowserEnabled() {
			return
		}
		if c.shouldNotifyBrowserPanelMeta(sessionID, tabID) {
			if c.deps.NotifyPanelMeta != nil {
				c.deps.NotifyPanelMeta()
			}
		}
	})
}

// OpenBrowserPanel 打开或聚焦当前会话最相关（优先当前激活或最近活跃）的内置浏览器面板并清除抑制标记（须在 UI 主线程调用）。
func (c *Controller) OpenBrowserPanel(sessionID string) {
	c.OpenBrowserPanelForSurface(sessionID, "")
}

// OpenBrowserPanelForSurface 打开或聚焦指定浏览器表面对应的面板标签或独立副窗（须在 UI 主线程调用）。
func (c *Controller) OpenBrowserPanelForSurface(sessionID, surfaceID string) {
	if c == nil || !c.BrowserEnabled() {
		return
	}
	poolSID := c.resolvePoolSID(sessionID)
	c.clearUserDismissed(poolSID)
	if tabID := parsePanelTabIDFromSurface(surfaceID); tabID > 0 && c.deps.FocusBrowserTab != nil {
		if c.deps.FocusBrowserTab(tabID) {
			c.rememberPrimarySurface(poolSID, c.BrowserSurfaceID(tabID))
			return
		}
	}
	if tabID := c.findLiveBrowserTabIDForSession(poolSID); tabID > 0 && c.deps.FocusBrowserTab != nil {
		if c.deps.FocusBrowserTab(tabID) {
			c.rememberPrimarySurface(poolSID, c.BrowserSurfaceID(tabID))
			return
		}
	}
	_, _ = c.openNewBrowserPanel(poolSID)
}

func (c *Controller) openNewBrowserPanel(sessionID string) (statewf.PanelTabRef, bool) {
	if c == nil || !c.BrowserEnabled() || c.deps.OpenBrowserTab == nil {
		return statewf.PanelTabRef{}, false
	}
	poolSID := c.resolvePoolSID(sessionID)
	c.clearUserDismissed(poolSID)
	scope := statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: poolSID}
	ref, ok := c.deps.OpenBrowserTab(scope, false)
	if ok && ref.Valid() {
		surf := c.BrowserSurfaceID(ref.ID)
		c.rememberPrimarySurface(poolSID, surf)
		// 因为面板首帧渲染早于 postUI 的 SyncSurfaceMount，所以开板当下即登记初始 MountSeq 并收编冷启动无主标签，避免首帧闪回起始页。
		if svc := c.Service(); svc != nil {
			svc.EnsureSurfaceMountSeq(c.BrowserLease(), surf, true)
			c.bindPanelSurfaceWindowKey(poolSID, surf, ref.ID, false)
		}
		return ref, true
	}
	return statewf.PanelTabRef{}, false
}

// OpenNewBrowserPopoutWindow 直接新建一个独立浏览器实例并立即弹出为独立 OS 窗口（须在 UI 主线程调用）。
func (c *Controller) OpenNewBrowserPopoutWindow(sessionID string) {
	if c == nil || !c.BrowserEnabled() || c.deps.OpenBrowserTab == nil || c.deps.PopoutPanelTab == nil {
		return
	}
	poolSID := c.resolvePoolSID(sessionID)
	c.clearUserDismissed(poolSID)
	scope := statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: poolSID}
	ref, ok := c.deps.OpenBrowserTab(scope, true)
	if !ok || !ref.Valid() {
		return
	}
	c.deps.PopoutPanelTab(ref.ID)
	c.rememberPrimarySurface(poolSID, c.BrowserSurfaceID(ref.ID))
}

func (c *Controller) moveBrowserTabToNewWindow(sourcePanelTabID int, poolSID, tabID string) {
	if c == nil || !c.BrowserEnabled() || c.deps.PopoutPanelTab == nil {
		return
	}
	svc := c.Service()
	ctrl := c.deps.PanelCtrl
	sid := c.resolvePoolSID(poolSID)
	baseKind := string(statewf.PanelBrowser)
	if ctrl != nil && sourcePanelTabID > 0 && !ctrl.HasPopoutTab(sourcePanelTabID) && svc != nil && svc.BrowserManager() != nil {
		srcSurf := c.BrowserSurfaceID(sourcePanelTabID)
		if len(c.listTabsForPanelTab(svc.BrowserManager(), sid, sourcePanelTabID, baseKind, srcSurf)) <= 1 {
			c.deps.PopoutPanelTab(sourcePanelTabID)
			return
		}
	}
	if c.deps.OpenBrowserTab == nil || svc == nil || svc.BrowserManager() == nil || strings.TrimSpace(tabID) == "" {
		return
	}
	scope := statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: sid}
	newRef, ok := c.deps.OpenBrowserTab(scope, true)
	if !ok || !newRef.Valid() {
		return
	}
	newSurf := c.BrowserSurfaceID(newRef.ID)
	if _, err := svc.BrowserManager().MoveTabToSurface(sid, tabID, c.BrowserLease(), newSurf, newRef.Key); err != nil {
		if ctrl != nil {
			ctrl.Close(newRef.ID, true)
		}
		return
	}
	c.deps.PopoutPanelTab(newRef.ID)
	c.rememberPrimarySurface(sid, newSurf)
	c.NotifyLocal()
	if c.deps.NotifyPanelMeta != nil {
		c.deps.NotifyPanelMeta()
	}
}

// RevealBrowserPanelPolite 执行 Agent 非侵入式礼貌揭示（须在 UI 主线程调用）。
func (c *Controller) RevealBrowserPanelPolite(sessionID string) {
	if c == nil || !c.BrowserEnabled() {
		return
	}
	ctrl := c.deps.PanelCtrl
	svc := c.Service()
	if ctrl == nil || svc == nil || svc.BrowserManager() == nil {
		return
	}
	poolSID, _ := svc.BrowserManager().ResolveActor(strings.TrimSpace(sessionID), "", "")
	curActive := c.activeSessionID()
	if poolSID != "" && curActive != "" && poolSID != curActive {
		return
	}
	for _, id := range ctrl.VisibleTabIDsByKind(statewf.PanelBrowser) {
		if !ctrl.HasPopoutTab(id) {
			continue
		}
		if ref, ok := ctrl.TabByID(id); ok {
			owner := strings.TrimSpace(ref.Owner.SessionID)
			if owner == "" || poolSID == "" || owner == poolSID {
				if c.deps.NotifyPanelMeta != nil {
					c.deps.NotifyPanelMeta()
				}
				return
			}
		}
	}
	if c.userDismissedPanel[poolSID] {
		return
	}
	if ctrl.IsPanelOpen() {
		if cur, ok := ctrl.ActiveTab(); ok {
			if cur.Kind == string(statewf.PanelBrowser) {
				return
			}
			if cur.Kind != string(statewf.PanelStart) {
				if len(ctrl.MainTabIDsByKind(statewf.PanelBrowser)) == 0 && c.deps.OpenBackgroundTab != nil {
					scope := statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: poolSID}
					c.deps.OpenBackgroundTab(statewf.PanelBrowser, locales.In("").BrowserPanelTitle(), icons.Compass, scope)
				}
				return
			}
		}
	}
	c.OpenBrowserPanel(poolSID)
}

func (c *Controller) rememberPrimarySurface(poolSID, surfaceID string) {
	if c == nil {
		return
	}
	if surf := strings.TrimSpace(surfaceID); surf != "" {
		c.primarySurfaces.Store(strings.TrimSpace(poolSID), surf)
	}
}

func (c *Controller) forgetPrimarySurface(poolSID, surfaceID string) {
	if c == nil {
		return
	}
	if surf := strings.TrimSpace(surfaceID); surf != "" {
		c.primarySurfaces.CompareAndDelete(strings.TrimSpace(poolSID), surf)
	}
}

func (c *Controller) resolveSurfaceID(poolSID, explicit string) string {
	base := string(statewf.PanelBrowser)
	want := strings.TrimSpace(explicit)
	if isConcreteSurface(base, want) {
		return want
	}
	if v, ok := c.primarySurfaces.Load(strings.TrimSpace(poolSID)); ok {
		if cand, _ := v.(string); isConcreteSurface(base, cand) {
			return cand
		}
	}
	return base
}

func (c *Controller) resolveSessionForPanelTab(tabID int) string {
	if c.deps.PanelCtrl != nil && tabID > 0 {
		if ref, ok := c.deps.PanelCtrl.TabByID(tabID); ok {
			if sid := strings.TrimSpace(ref.Owner.SessionID); sid != "" {
				return sid
			}
		}
	}
	if c != nil && tabID > 0 {
		if sid := strings.TrimSpace(c.panelTabSessions[tabID]); sid != "" {
			return sid
		}
	}
	return c.activeSessionID()
}

func (c *Controller) listTabsForPanelTab(
	mgr *deskweb.BrowserManager,
	poolSID string,
	panelTabID int,
	baseKind, surfID string,
) []deskweb.TabInfo {
	if mgr == nil {
		return nil
	}
	if surfID == "" {
		return mgr.ListTabs(poolSID)
	}
	tabs := mgr.ListTabsForSurface(poolSID, surfID)
	if len(tabs) > 0 {
		return tabs
	}
	if !isPrimaryBrowserPanelTab(c.deps.PanelCtrl, panelTabID, baseKind) {
		return nil
	}
	all := mgr.ListTabs(poolSID)
	var unassigned []deskweb.TabInfo
	for _, t := range all {
		if t.SurfaceID == "" || t.SurfaceID == baseKind {
			unassigned = append(unassigned, t)
		}
	}
	return unassigned
}

func (c *Controller) findLiveBrowserTabIDForSession(poolSID string) int {
	ctrl := c.deps.PanelCtrl
	if c == nil || ctrl == nil {
		return 0
	}
	curActive := c.activeSessionID()
	mainIDs := ctrl.MainTabIDsByKind(statewf.PanelBrowser)
	if ctrl.IsPanelOpen() {
		if act, ok := ctrl.ActiveTab(); ok && act.Kind == string(statewf.PanelBrowser) &&
			browserPanelTabMatchesPool(ctrl, c, curActive, poolSID, act.ID) {
			return act.ID
		}
	}
	if v, ok := c.primarySurfaces.Load(poolSID); ok {
		if candSurf, _ := v.(string); candSurf != "" {
			if candID := parsePanelTabIDFromSurface(candSurf); candID > 0 &&
				browserPanelTabMatchesPool(ctrl, c, curActive, poolSID, candID) &&
				(slices.Contains(mainIDs, candID) || ctrl.HasPopoutTab(candID)) {
				return candID
			}
		}
	}
	for i := len(mainIDs) - 1; i >= 0; i-- {
		if browserPanelTabMatchesPool(ctrl, c, curActive, poolSID, mainIDs[i]) {
			return mainIDs[i]
		}
	}
	for _, id := range ctrl.VisibleTabIDsByKind(statewf.PanelBrowser) {
		if ctrl.HasPopoutTab(id) && browserPanelTabMatchesPool(ctrl, c, curActive, poolSID, id) {
			return id
		}
	}
	return 0
}

func isPrimaryBrowserPanelTab(ctrl PanelController, panelTabID int, baseKind string) bool {
	if ctrl == nil || panelTabID <= 0 {
		return true
	}
	if ref, ok := ctrl.TabByID(panelTabID); ok && ref.Key == baseKind {
		return true
	}
	mainIDs := ctrl.MainTabIDsByKind(statewf.PanelTabKind(baseKind))
	if len(mainIDs) > 0 {
		return mainIDs[0] == panelTabID
	}
	visIDs := ctrl.VisibleTabIDsByKind(statewf.PanelTabKind(baseKind))
	return len(visIDs) == 0 || visIDs[0] == panelTabID
}

func (c *Controller) cleanupBrowserPanelTab(tabID int) {
	ctrl := c.deps.PanelCtrl
	svc := c.Service()
	activeSID := c.activeSessionID()
	sid := strings.TrimSpace(c.panelTabSessions[tabID])
	delete(c.panelTabSessions, tabID)
	if sid == "" && ctrl != nil && tabID > 0 {
		if ref, ok := ctrl.TabByID(tabID); ok {
			sid = strings.TrimSpace(ref.Owner.SessionID)
		}
	}
	if sid == "" {
		sid = activeSID
	}
	if svc != nil && svc.BrowserManager() != nil && sid != "" {
		mgr := svc.BrowserManager()
		poolSID, _ := mgr.ResolveActor(sid, "", "")
		surfID := ""
		if tabID > 0 {
			surfID = fmt.Sprintf("%s:%d", statewf.PanelBrowser, tabID)
		}
		otherLive := hasOtherLiveBrowserPanel(activeSID, ctrl, c, poolSID, tabID)
		if surfID != "" {
			mgr.SetSurfaceVisible(poolSID, surfID, false)
		}
		if !otherLive {
			c.markUserDismissed(poolSID)
		}
		if otherLive && surfID != "" {
			mgr.CloseSurfaceTabs(poolSID, surfID)
		} else if surfID != "" {
			mgr.SilenceSessionMedia(poolSID)
			mgr.UnloadSessionHandles(poolSID)
			mgr.ReleaseSurfaceOwnership(poolSID, surfID)
		}
	}
	c.NotifyLocal()
}

func findOtherVisibleBrowserSurface(
	activeSID string,
	ctrl PanelController,
	bctrl *Controller,
	poolSID string,
	excludeTabID int,
) string {
	if ctrl == nil || bctrl == nil {
		return ""
	}
	curActive := strings.TrimSpace(activeSID)
	for _, id := range ctrl.VisibleTabIDsByKind(statewf.PanelBrowser) {
		if id != excludeTabID && browserPanelTabMatchesPool(ctrl, bctrl, curActive, poolSID, id) {
			return bctrl.BrowserSurfaceID(id)
		}
	}
	return ""
}

func hasOtherLiveBrowserPanel(
	activeSID string,
	ctrl PanelController,
	bctrl *Controller,
	poolSID string,
	excludeTabID int,
) bool {
	if ctrl == nil {
		return false
	}
	curActive := strings.TrimSpace(activeSID)
	for _, id := range ctrl.MainTabIDsByKind(statewf.PanelBrowser) {
		if id != excludeTabID && browserPanelTabMatchesPool(ctrl, bctrl, curActive, poolSID, id) {
			return true
		}
	}
	for _, id := range ctrl.VisibleTabIDsByKind(statewf.PanelBrowser) {
		if id != excludeTabID && ctrl.HasPopoutTab(id) && browserPanelTabMatchesPool(ctrl, bctrl, curActive, poolSID, id) {
			return true
		}
	}
	return false
}

func browserPanelTabMatchesPool(
	ctrl PanelController,
	bctrl *Controller,
	curActive, poolSID string,
	tabID int,
) bool {
	owner := ""
	if bctrl != nil {
		owner = strings.TrimSpace(bctrl.panelTabSessions[tabID])
	}
	if owner == "" {
		if ref, ok := ctrl.TabByID(tabID); ok {
			owner = strings.TrimSpace(ref.Owner.SessionID)
		}
	}
	if owner == "" {
		owner = curActive
	}
	return owner == "" || owner == poolSID
}

func (c *Controller) shouldNotifyBrowserPanelMeta(sessionID, tabID string) bool {
	ctrl := c.deps.PanelCtrl
	if ctrl == nil {
		return false
	}
	poolSID, titleScopeKey, activeTitle, ok := resolveActiveTabTitleForMeta(c.Service(), sessionID, tabID)
	if !ok {
		return false
	}
	if !isBrowserPanelVisibleForMeta(ctrl, c.activeSessionID(), strings.TrimSpace(sessionID), poolSID) {
		return false
	}
	if strings.TrimSpace(tabID) != "" && !c.shouldNotifyPanelTitleChanged(cmp.Or(titleScopeKey, poolSID), activeTitle) {
		return false
	}
	return true
}

func resolveActiveTabTitleForMeta(svc *deskweb.Service, sessionID, tabID string) (poolSID, scopeKey, title string, ok bool) {
	sid := strings.TrimSpace(sessionID)
	tid := strings.TrimSpace(tabID)
	if svc == nil || svc.BrowserManager() == nil {
		return "", "", "", tid == ""
	}
	if sid == "" {
		return "", "", "", tid == ""
	}
	mgr := svc.BrowserManager()
	poolSID, _ = mgr.ResolveActor(sid, "", "")
	scopeKey = poolSID
	if tid == "" {
		for _, t := range mgr.ListTabs(poolSID) {
			if t.ActiveForUser {
				return poolSID, scopeKey, strings.TrimSpace(t.Title), true
			}
		}
		return poolSID, scopeKey, "", true
	}
	info, exists := mgr.TabInfoByID(poolSID, tid)
	if !exists {
		return "", "", "", false
	}
	tabs := mgr.ListTabs(poolSID)
	if info.SurfaceID != "" {
		tabs = mgr.ListTabsForSurface(poolSID, info.SurfaceID)
		scopeKey = info.SurfaceID
	}
	if !slices.ContainsFunc(tabs, func(t deskweb.TabInfo) bool { return t.ID == tid && t.ActiveForUser }) {
		return "", "", "", false
	}
	return poolSID, scopeKey, strings.TrimSpace(info.Title), true
}

func isBrowserPanelVisibleForMeta(
	ctrl PanelController,
	activeSID, rawSID, poolSID string,
) bool {
	for _, id := range ctrl.VisibleTabIDsByKind(statewf.PanelBrowser) {
		if ref, ok := ctrl.TabByID(id); ok && ctrl.HasPopoutTab(id) {
			ownerSID := strings.TrimSpace(ref.Owner.SessionID)
			if ownerSID == "" || rawSID == "" || ownerSID == rawSID || ownerSID == poolSID {
				return true
			}
		}
	}
	if !ctrl.IsPanelOpen() {
		return false
	}
	if curActive := strings.TrimSpace(activeSID); poolSID != "" && curActive != "" && poolSID != curActive {
		return false
	}
	act, ok := ctrl.ActiveTab()
	return !ok || act.Kind == string(statewf.PanelStart) || len(ctrl.MainTabIDsByKind(statewf.PanelBrowser)) > 0
}
