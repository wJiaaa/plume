// panel_reveal.go 负责浏览器与预览面板展开、Agent 非侵入式礼貌揭示、
// 面板标签关闭静音与卸载、可见性判定以及外层标题去重通知。
package web

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"

	deskweb "plume/internal/app/desktop/bridge/web"
	"plume/internal/app/state"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/infra/locales"
	webbrowser "plume/internal/plugin/builtin/web/browser"
	webpreview "plume/internal/plugin/builtin/web/preview"
	"plume/internal/ui/tokens/icons"
)

// CleanupPanelTab 在关闭浏览器面板标签或弹出窗时取消对应检视轮询并清理该窗口独占的浏览器标签（须在 UI 主线程调用）。
func (h *Host) CleanupPanelTab(tabID int, kind string) {
	if h == nil {
		return
	}
	browserKind := h.PanelSurfaceID(webbrowser.PluginID, webbrowser.PanelSlotID)
	if kind != browserKind {
		return
	}
	surfID := h.BrowserPanelSurfaceID(tabID)
	h.CancelInspectPollersBySurface(kind, surfID)
	poolSID := resolveBrowserSessionForPanelTab(h.deps.App, h.deps.PanelCtrl, h.browserCtrl, tabID)
	if svc := h.Service(); svc != nil && svc.BrowserManager() != nil && poolSID != "" {
		poolSID, _ = svc.BrowserManager().ResolveActor(poolSID, "", "")
	}
	h.forgetPrimarySurface(poolSID, surfID)
	CleanupBrowserPanelTab(h.uiActiveSessionID(), h.deps.PanelCtrl, h.browserCtrl, h.Service(), kind, tabID)
}

// NotifyBrowserPageMeta 刷新浏览器局部视图，并仅在标题真实变化且命中可见主面板/同会话副窗时通知 DomainPanel。
func (h *Host) NotifyBrowserPageMeta(sessionID, tabID string) {
	if h == nil {
		return
	}
	h.browserCtrl.NotifyLocal()
	payload := map[string]any{"sessionId": sessionID, "tabId": tabID, "refresh": true}
	h.DispatchWebHostNativeEvent(webbrowser.PluginID, sessionID, webbrowser.PanelSlotID, "web_surface.updated", payload)
	if h.deps.RT != nil {
		h.deps.RT.PostUI(func() {
			panelKind := h.PanelSurfaceID(webbrowser.PluginID, webbrowser.PanelSlotID)
			if h.isPluginEnabled(webbrowser.PluginID) && ShouldNotifyBrowserPanelMeta(
				h.uiActiveSessionID(),
				h.deps.PanelCtrl,
				h.browserCtrl,
				h.Service(),
				panelKind,
				sessionID,
				tabID,
			) {
				h.notifyPanel()
			}
		})
	}
}

// OpenBrowserPanel 打开或聚焦当前会话最相关（优先当前激活或最近活跃）的内置浏览器面板/弹出窗并清除抑制标记（须在 UI 主线程调用）。
func (h *Host) OpenBrowserPanel(sessionID string) {
	h.OpenBrowserPanelForSurface(sessionID, "")
}

// OpenBrowserPanelForSurface 打开或聚焦指定浏览器表面 surfaceID 对应的面板标签或独立副窗；
// 若未指明具体表面，则优先保留当前已激活或最近活跃的同会话浏览器窗口，避免多窗并存时跳回首个标签页（须在 UI 主线程调用）。
func (h *Host) OpenBrowserPanelForSurface(sessionID, surfaceID string) {
	if h == nil || !h.isPluginEnabled(webbrowser.PluginID) {
		return
	}
	poolSID := strings.TrimSpace(sessionID)
	if svc := h.Service(); svc != nil && svc.BrowserManager() != nil {
		poolSID, _ = svc.BrowserManager().ResolveActor(poolSID, "", "")
		h.browserCtrl.ClearUserDismissed(poolSID)
	}
	if tabID := parsePanelTabIDFromSurface(surfaceID); tabID > 0 && h.deps.FocusBrowserTab != nil {
		if h.deps.FocusBrowserTab(tabID) {
			h.rememberPrimarySurface(poolSID, h.BrowserPanelSurfaceID(tabID))
			return
		}
	}
	if tabID := h.findLiveBrowserTabIDForSession(poolSID); tabID > 0 && h.deps.FocusBrowserTab != nil {
		if h.deps.FocusBrowserTab(tabID) {
			h.rememberPrimarySurface(poolSID, h.BrowserPanelSurfaceID(tabID))
			return
		}
	}
	if _, ok := h.OpenNewBrowserPanel(poolSID); ok {
		return
	}
	if h.deps.OpenPluginSlot != nil {
		h.deps.OpenPluginSlot(webbrowser.PluginID, webbrowser.PanelSlotID)
	}
}

// OpenNewBrowserPanel 在当前会话主窗口右侧面板显式新建一个独立浏览器面板实例（须在 UI 主线程调用）。
func (h *Host) OpenNewBrowserPanel(sessionID string) (statewf.PanelTabRef, bool) {
	if h == nil || !h.isPluginEnabled(webbrowser.PluginID) {
		return statewf.PanelTabRef{}, false
	}
	sid := cmp.Or(strings.TrimSpace(sessionID), h.uiActiveSessionID())
	poolSID := sid
	if svc := h.Service(); svc != nil && svc.BrowserManager() != nil {
		poolSID, _ = svc.BrowserManager().ResolveActor(sid, "", "")
		h.browserCtrl.ClearUserDismissed(poolSID)
	}
	if h.deps.OpenBrowserTab != nil {
		scope := statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: poolSID}
		if ref, ok := h.deps.OpenBrowserTab(scope, false); ok && ref.Valid() {
			h.rememberPrimarySurface(poolSID, h.BrowserPanelSurfaceID(ref.ID))
			return ref, true
		}
	}
	if h.deps.OpenPluginSlot != nil {
		h.deps.OpenPluginSlot(webbrowser.PluginID, webbrowser.PanelSlotID)
	}
	return statewf.PanelTabRef{}, false
}

// OpenNewBrowserPopoutWindow 直接新建一个独立浏览器实例并立即弹出为独立 OS 窗口并排展示（须在 UI 主线程调用）。
func (h *Host) OpenNewBrowserPopoutWindow(sessionID string) {
	if h == nil || !h.isPluginEnabled(webbrowser.PluginID) || h.deps.OpenBrowserTab == nil || h.deps.PopoutPanelTab == nil {
		return
	}
	sid := cmp.Or(strings.TrimSpace(sessionID), h.uiActiveSessionID())
	poolSID := sid
	if svc := h.Service(); svc != nil && svc.BrowserManager() != nil {
		poolSID, _ = svc.BrowserManager().ResolveActor(sid, "", "")
		h.browserCtrl.ClearUserDismissed(poolSID)
	}
	scope := statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: poolSID}
	ref, ok := h.deps.OpenBrowserTab(scope, true)
	if !ok || !ref.Valid() {
		return
	}
	h.deps.PopoutPanelTab(ref.ID)
	h.rememberPrimarySurface(poolSID, h.BrowserPanelSurfaceID(ref.ID))
}

// MoveBrowserTabToNewWindow 将指定浏览器网页标签拆出并弹出为新的独立浏览器 OS 窗口（须在 UI 主线程调用）。
// 若来源是主窗停靠面板且仅含这一张网页标签，则直接弹出原面板零拷贝移窗；否则新建独立表面迁移该单页后弹出。
func (h *Host) MoveBrowserTabToNewWindow(sourcePanelTabID int, poolSID, tabID string) {
	if h == nil || !h.isPluginEnabled(webbrowser.PluginID) || h.deps.PopoutPanelTab == nil {
		return
	}
	svc := h.Service()
	ctrl := h.deps.PanelCtrl
	sid := cmp.Or(strings.TrimSpace(poolSID), h.uiActiveSessionID())
	if svc != nil && svc.BrowserManager() != nil && sid != "" {
		sid, _ = svc.BrowserManager().ResolveActor(sid, "", "")
	}
	baseKind := h.PanelSurfaceID(webbrowser.PluginID, webbrowser.PanelSlotID)
	if ctrl != nil && sourcePanelTabID > 0 && !ctrl.HasPopoutTab(sourcePanelTabID) && svc != nil && svc.BrowserManager() != nil {
		srcSurf := h.BrowserPanelSurfaceID(sourcePanelTabID)
		if len(listBrowserTabsForPanelTab(ctrl, svc.BrowserManager(), sid, sourcePanelTabID, baseKind, srcSurf)) <= 1 {
			h.deps.PopoutPanelTab(sourcePanelTabID)
			return
		}
	}
	if h.deps.OpenBrowserTab == nil || svc == nil || svc.BrowserManager() == nil || strings.TrimSpace(tabID) == "" {
		return
	}
	scope := statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: sid}
	newRef, ok := h.deps.OpenBrowserTab(scope, true)
	if !ok || !newRef.Valid() {
		return
	}
	newSurf := h.BrowserPanelSurfaceID(newRef.ID)
	if _, err := svc.BrowserManager().MoveTabToSurface(sid, tabID, h.WebLease(webbrowser.PluginID), newSurf, newRef.Key); err != nil {
		if ctrl != nil {
			ctrl.Close(newRef.ID, true)
		}
		return
	}
	h.deps.PopoutPanelTab(newRef.ID)
	h.rememberPrimarySurface(sid, newSurf)
	h.browserCtrl.NotifyLocal()
	h.notifyPanel()
}

func (h *Host) findLiveBrowserTabIDForSession(poolSID string) int {
	if h == nil || h.deps.PanelCtrl == nil {
		return 0
	}
	ctrl := h.deps.PanelCtrl
	kind := state.PanelTabKind(h.PanelSurfaceID(webbrowser.PluginID, webbrowser.PanelSlotID))
	curActive := h.uiActiveSessionID()
	mainIDs := ctrl.MainTabIDsByKind(kind)
	if ctrl.IsPanelOpen() {
		if act, ok := ctrl.ActiveTab(); ok && act.Kind == string(kind) &&
			browserPanelTabMatchesPool(ctrl, h.browserCtrl, curActive, poolSID, act.ID) {
			return act.ID
		}
	}
	if v, ok := h.primarySurfaces.Load(poolSID); ok {
		if candSurf, _ := v.(string); candSurf != "" {
			if candID := parsePanelTabIDFromSurface(candSurf); candID > 0 &&
				browserPanelTabMatchesPool(ctrl, h.browserCtrl, curActive, poolSID, candID) {
				if slices.Contains(mainIDs, candID) || ctrl.HasPopoutTab(candID) {
					return candID
				}
			}
		}
	}
	for i := len(mainIDs) - 1; i >= 0; i-- {
		if browserPanelTabMatchesPool(ctrl, h.browserCtrl, curActive, poolSID, mainIDs[i]) {
			return mainIDs[i]
		}
	}
	for _, id := range ctrl.VisibleTabIDsByKind(kind) {
		if ctrl.HasPopoutTab(id) && browserPanelTabMatchesPool(ctrl, h.browserCtrl, curActive, poolSID, id) {
			return id
		}
	}
	return 0
}

// RevealBrowserPanelPolite 执行 Agent 非侵入式礼貌揭示（须在 UI 主线程调用）。
func (h *Host) RevealBrowserPanelPolite(sessionID string) {
	if h == nil || !h.isPluginEnabled(webbrowser.PluginID) {
		return
	}
	RevealBrowserPanelForAgent(
		h.uiActiveSessionID(),
		h.notifyPanel,
		h.deps.PanelCtrl,
		h.browserCtrl,
		h.Service(),
		h.PanelSurfaceID(webbrowser.PluginID, webbrowser.PanelSlotID),
		sessionID,
		h.deps.OpenBackgroundTab,
		h.OpenBrowserPanel,
	)
}

// StartBrowserNewBlankTab 打开目标浏览器窗口并定向派发新建空白起始页事件（须在 UI 主线程调用）。
func (h *Host) StartBrowserNewBlankTab(poolSID, surfaceID string) {
	if h == nil {
		return
	}
	targetSurf := strings.TrimSpace(surfaceID)
	if targetSurf == "" {
		h.OpenBrowserPanel(poolSID)
		targetSurf = h.resolveBrowserSurface(webbrowser.PluginID, poolSID, "")
	}
	h.DispatchWebHostNativeEventToSurface(webbrowser.PluginID, poolSID, targetSurf, webbrowser.PanelSlotID, "web_surface.updated", map[string]any{
		"sessionId":        poolSID,
		"startNewBlankTab": true,
	})
}

// OpenBrowserOmnibox 响应开始页或外部搜索/网址导航：当前停在「开始」页时原地新建独立浏览器实例，
// 否则复用当前会话已有浏览器表面并在挂载提交后发起 omnibox 导航（须在 UI 主线程调用）。
func (h *Host) OpenBrowserOmnibox(sessionID, cwd, raw string) {
	if h == nil || h.pluginUIMgrRef() == nil || !h.isPluginEnabled(webbrowser.PluginID) {
		return
	}
	sid := cmp.Or(strings.TrimSpace(sessionID), h.uiActiveSessionID())
	onStartTab := false
	if h.deps.PanelCtrl != nil {
		if act, ok := h.deps.PanelCtrl.ActiveTab(); ok && act.Kind == string(state.PanelStart) {
			onStartTab = true
		}
	}
	var targetSurf string
	if onStartTab {
		if ref, ok := h.OpenNewBrowserPanel(sid); ok && ref.Valid() {
			targetSurf = h.BrowserPanelSurfaceID(ref.ID)
		}
	}
	if targetSurf == "" {
		h.OpenBrowserPanel(sid)
		targetSurf = h.resolveBrowserSurface(webbrowser.PluginID, sid, "")
	}
	params := map[string]string{"newTab": "true"}
	if cleanCWD := strings.TrimSpace(cwd); cleanCWD != "" {
		params["cwd"] = cleanCWD
	}
	h.DispatchWebSurfaceActionAsync(
		webbrowser.PluginID,
		targetSurf,
		sid,
		pluginapi.WebSurfaceActionRequest{
			ActionID: "omnibox",
			Text:     raw,
			Params:   params,
		},
	)
}

// OpenPreviewArtifact 展开交互预览面板并在挂载提交后定位指定快照（须在 UI 主线程调用）。
func (h *Host) OpenPreviewArtifact(sessionID, snapID string) {
	if h == nil || h.pluginUIMgrRef() == nil || !h.isPluginEnabled(webpreview.PluginID) {
		return
	}
	sid := cmp.Or(strings.TrimSpace(sessionID), h.uiActiveSessionID())
	if h.deps.OpenPluginSlot != nil {
		h.deps.OpenPluginSlot(webpreview.PluginID, webpreview.PanelSlotID)
	}
	h.DispatchWebSurfaceActionAsync(
		webpreview.PluginID,
		h.PanelSurfaceID(webpreview.PluginID, webpreview.PanelSlotID),
		sid,
		pluginapi.WebSurfaceActionRequest{
			ActionID:   "open_snapshot",
			ResourceID: strings.TrimSpace(snapID),
		},
	)
}

// CleanupBrowserPanelTab 在关闭浏览器面板标签或关闭独立弹出窗时静音并卸载该会话池全部 WebView 句柄，
// 同时记录本轮用户主动关闭抑制态，避免运行中的 Agent 立即强弹。
func CleanupBrowserPanelTab(
	activeSID string,
	ctrl PanelController,
	bctrl *BrowserPanelController,
	svc *deskweb.Service,
	panelKind string,
	tabID int,
) {
	if bctrl == nil {
		return
	}
	sid := strings.TrimSpace(bctrl.panelTabSessions[tabID])
	delete(bctrl.panelTabSessions, tabID)
	if sid == "" && ctrl != nil && tabID > 0 {
		if ref, ok := ctrl.TabByID(tabID); ok {
			sid = strings.TrimSpace(ref.Owner.SessionID)
		}
	}
	if sid == "" {
		sid = strings.TrimSpace(activeSID)
	}
	if svc != nil && svc.BrowserManager() != nil && sid != "" {
		mgr := svc.BrowserManager()
		poolSID, _ := mgr.ResolveActor(sid, "", "")
		surfID := ""
		if tabID > 0 && panelKind != "" {
			surfID = fmt.Sprintf("%s:%d", panelKind, tabID)
		}
		otherLive := hasOtherLiveBrowserPanel(activeSID, ctrl, bctrl, panelKind, poolSID, tabID)
		if surfID != "" {
			mgr.SetSurfaceVisible(poolSID, surfID, false)
		}
		if !otherLive {
			bctrl.MarkUserDismissed(poolSID)
		}
		if otherLive && surfID != "" {
			// 多窗口并存时仅关闭被关窗口自身归属的标签，绝不干扰其他仍在运行的浏览器窗口。
			mgr.CloseSurfaceTabs(poolSID, surfID)
		} else if surfID != "" {
			// 单窗关闭时仅静音并卸载该窗句柄（保留休眠标签供下次打开恢复），并释放已销毁面板的旧归属避免重开后无法认领。
			mgr.SilenceSessionMedia(poolSID)
			mgr.UnloadSessionHandles(poolSID)
			mgr.ReleaseSurfaceOwnership(poolSID, surfID)
		}
	}
	bctrl.NotifyLocal()
}

// HasOtherVisibleBrowserSurface 检查同会话池除 excludeTabID 外是否仍存在可见的浏览器面板或独立弹出窗。
func HasOtherVisibleBrowserSurface(
	activeSID string,
	ctrl PanelController,
	bctrl *BrowserPanelController,
	panelKind, poolSID string,
	excludeTabID int,
) bool {
	if ctrl == nil {
		return false
	}
	kind := state.PanelTabKind(panelKind)
	curActive := strings.TrimSpace(activeSID)
	for _, id := range ctrl.VisibleTabIDsByKind(kind) {
		if id == excludeTabID {
			continue
		}
		if browserPanelTabMatchesPool(ctrl, bctrl, curActive, poolSID, id) {
			return true
		}
	}
	return false
}

func hasOtherLiveBrowserPanel(
	activeSID string,
	ctrl PanelController,
	bctrl *BrowserPanelController,
	panelKind, poolSID string,
	excludeTabID int,
) bool {
	if ctrl == nil {
		return false
	}
	kind := state.PanelTabKind(panelKind)
	curActive := strings.TrimSpace(activeSID)
	for _, id := range ctrl.MainTabIDsByKind(kind) {
		if id != excludeTabID && browserPanelTabMatchesPool(ctrl, bctrl, curActive, poolSID, id) {
			return true
		}
	}
	for _, id := range ctrl.VisibleTabIDsByKind(kind) {
		if id != excludeTabID && ctrl.HasPopoutTab(id) && browserPanelTabMatchesPool(ctrl, bctrl, curActive, poolSID, id) {
			return true
		}
	}
	return false
}

func browserPanelTabMatchesPool(
	ctrl PanelController,
	bctrl *BrowserPanelController,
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

// RevealBrowserPanelForAgent 执行非侵入式礼貌揭示（须在 UI 主线程调用）：
// 1. 独立弹出窗存在时仅刷新标题，绝不抢夺主窗焦点；
// 2. 用户本轮主动收起或关闭后不再强弹打断；
// 3. 右侧面板已展开且用户正在使用其他真实标签时，仅后台挂出浏览器标签而不抢焦。
func RevealBrowserPanelForAgent(
	activeSID string,
	notifyPanel func(),
	ctrl PanelController,
	bctrl *BrowserPanelController,
	svc *deskweb.Service,
	panelKind, sessionID string,
	openBackground func(kind state.PanelTabKind, title string, icon *ui.SVG, scope statewf.PanelOwnerKey),
	openForeground func(poolSID string),
) {
	if ctrl == nil || svc == nil || svc.BrowserManager() == nil {
		return
	}
	mgr := svc.BrowserManager()
	poolSID, _ := mgr.ResolveActor(strings.TrimSpace(sessionID), "", "")
	curActive := strings.TrimSpace(activeSID)
	if poolSID != "" && curActive != "" && poolSID != curActive {
		return
	}
	kind := state.PanelTabKind(panelKind)
	for _, id := range ctrl.VisibleTabIDsByKind(kind) {
		if !ctrl.HasPopoutTab(id) {
			continue
		}
		if ref, ok := ctrl.TabByID(id); ok {
			owner := strings.TrimSpace(ref.Owner.SessionID)
			if owner == "" || poolSID == "" || owner == poolSID {
				if notifyPanel != nil {
					notifyPanel()
				}
				return
			}
		}
	}
	if bctrl != nil && bctrl.userDismissedPanel[poolSID] {
		return
	}
	if ctrl.IsPanelOpen() {
		if cur, ok := ctrl.ActiveTab(); ok {
			if cur.Kind == panelKind {
				return
			}
			if cur.Kind != string(state.PanelStart) {
				if len(ctrl.MainTabIDsByKind(kind)) == 0 && openBackground != nil {
					scope := statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: poolSID}
					openBackground(kind, locales.In("").BrowserPanelTitle(), icons.Compass, scope)
				}
				return
			}
		}
	}
	if openForeground != nil {
		openForeground(poolSID)
	}
}

// ShouldNotifyBrowserPanelMeta 在 UI 主线程判定某网页元数据变更是否影响可见外层面板或独立弹出窗标题，
// 并按当前激活标签标题去重防抖，避免高频 SPA/404 跳转刷爆 DomainPanel。
func ShouldNotifyBrowserPanelMeta(
	activeSID string,
	ctrl PanelController,
	bctrl *BrowserPanelController,
	svc *deskweb.Service,
	panelKind, sessionID, tabID string,
) bool {
	if ctrl == nil {
		return false
	}
	sid := strings.TrimSpace(sessionID)
	tid := strings.TrimSpace(tabID)
	var poolSID string
	var activeTitle string
	var titleScopeKey string
	if svc != nil && svc.BrowserManager() != nil {
		if sid != "" {
			poolSID, _ = svc.BrowserManager().ResolveActor(sid, "", "")
			titleScopeKey = poolSID
			if tid != "" {
				info, ok := svc.BrowserManager().TabInfoByID(poolSID, tid)
				if !ok {
					return false
				}
				var tabs []deskweb.TabInfo
				if info.SurfaceID != "" {
					tabs = svc.BrowserManager().ListTabsForSurface(poolSID, info.SurfaceID)
					titleScopeKey = info.SurfaceID
				} else {
					tabs = svc.BrowserManager().ListTabs(poolSID)
				}
				isActive := slices.ContainsFunc(tabs, func(t deskweb.TabInfo) bool {
					return t.ID == tid && t.ActiveForUser
				})
				if !isActive {
					return false
				}
				activeTitle = strings.TrimSpace(info.Title)
			} else {
				for _, t := range svc.BrowserManager().ListTabs(poolSID) {
					if t.ActiveForUser {
						activeTitle = strings.TrimSpace(t.Title)
						break
					}
				}
			}
		} else if tid != "" {
			return false
		}
	} else if tid != "" {
		return false
	}
	kind := state.PanelTabKind(panelKind)
	visible := false
	for _, id := range ctrl.VisibleTabIDsByKind(kind) {
		if ref, ok := ctrl.TabByID(id); ok && ctrl.HasPopoutTab(id) {
			ownerSID := strings.TrimSpace(ref.Owner.SessionID)
			if ownerSID == "" || sid == "" || ownerSID == sid || ownerSID == poolSID {
				visible = true
				break
			}
		}
	}
	if !visible {
		if !ctrl.IsPanelOpen() {
			return false
		}
		if curActive := strings.TrimSpace(activeSID); poolSID != "" && curActive != "" && poolSID != curActive {
			return false
		}
		act, ok := ctrl.ActiveTab()
		if ok && act.Kind != string(state.PanelStart) && len(ctrl.MainTabIDsByKind(kind)) == 0 {
			return false
		}
	}
	if tid != "" && bctrl != nil && !bctrl.ShouldNotifyPanelTitleChanged(cmp.Or(titleScopeKey, poolSID), activeTitle) {
		return false
	}
	return true
}
