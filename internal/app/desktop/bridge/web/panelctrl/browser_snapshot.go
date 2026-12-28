// browser_snapshot.go 提供内置浏览器主线程快照采样（含 RedirectLoopState(bool, string) 正确投影）、
// 顶栏单行一体化 PanelTabMeta（含休眠态与缓存 Favicon 投影）以及标签标题/徽章/Tooltip 格式化。
package panelctrl

import (
	"cmp"
	"fmt"
	"net"
	"net/url"
	"path"
	"strings"
	"unicode"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	deskweb "plume/internal/app/desktop/bridge/web"
	"plume/internal/app/state/extensions/browserdata"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
)

// BrowserTabFavicon 返回指定标签页当前实时或休眠前缓存的站点图标位图。
func (c *Controller) BrowserTabFavicon(poolSID, tabID string) *ui.Bitmap {
	svc := c.Service()
	if svc == nil || svc.BrowserManager() == nil || strings.TrimSpace(tabID) == "" {
		return nil
	}
	return browserTabFavicon(svc.BrowserManager(), c.resolvePoolSID(poolSID), strings.TrimSpace(tabID))
}

func browserTabFavicon(mgr *deskweb.BrowserManager, poolSID, tabID string) *ui.Bitmap {
	if mgr == nil || tabID == "" {
		return nil
	}
	if _, handle, _, ok := mgr.TryResolveHandle(poolSID, tabID); ok && handle != nil {
		if fp, ok := handle.(interface{ Favicon() *ui.Bitmap }); ok && fp != nil {
			if bmp := fp.Favicon(); bmp != nil {
				return bmp
			}
		}
	}
	return mgr.CachedTabFavicon(poolSID, tabID)
}

// TabErrorState 返回指定标签页的加载错误详情与自动重定向死循环熔断态。
// 必须使用真实签名 RedirectLoopState() (bool, string)，避免接口断言失败导致熔断横幅永不显示。
func (c *Controller) TabErrorState(poolSID, tabID string) (loadErr, loadErrURL string, loopBlocked bool, loopURL string) {
	svc := c.Service()
	if svc == nil || svc.BrowserManager() == nil || strings.TrimSpace(tabID) == "" {
		return "", "", false, ""
	}
	return browserTabErrorState(svc.BrowserManager(), c.resolvePoolSID(poolSID), strings.TrimSpace(tabID))
}

func browserTabErrorState(mgr *deskweb.BrowserManager, poolSID, tabID string) (string, string, bool, string) {
	if mgr == nil || tabID == "" {
		return "", "", false, ""
	}
	_, handle, _, ok := mgr.TryResolveHandle(poolSID, tabID)
	if !ok || handle == nil {
		return "", "", false, ""
	}
	var loadErr, loadErrURL string
	var loopBlocked bool
	var loopURL string
	if lp, ok := handle.(interface{ LoadErrorState() (string, string) }); ok && lp != nil {
		loadErr, loadErrURL = lp.LoadErrorState()
	}
	if rp, ok := handle.(interface{ RedirectLoopState() (bool, string) }); ok && rp != nil {
		loopBlocked, loopURL = rp.RedirectLoopState()
	}
	return loadErr, loadErrURL, loopBlocked, loopURL
}

// SampleBrowserSnapshot 在主线程实时采样指定面板表面的完整浏览器快照，零 RPC 延迟。
func (c *Controller) SampleBrowserSnapshot(sessionID, surfaceID string) BrowserPanelSnapshot {
	svc := c.Service()
	if svc == nil || svc.BrowserManager() == nil {
		return BrowserPanelSnapshot{}
	}
	mgr := svc.BrowserManager()
	poolSID := c.resolvePoolSID(sessionID)
	surf := strings.TrimSpace(surfaceID)
	baseKind := string(c.BrowserPanelKind())

	var rawTabs []deskweb.TabInfo
	if isConcreteSurface(baseKind, surf) {
		rawTabs = mgr.ListTabsForSurface(poolSID, surf)
	} else {
		rawTabs = mgr.ListTabs(poolSID)
	}

	pinKey := cmp.Or(surf, poolSID)
	aggLock := mgr.AgentLock(poolSID)
	activeAgents := mgr.ActiveAgentSessions(poolSID)
	if !aggLock.Locked && len(activeAgents) == 0 {
		c.SetUserPinnedTab(pinKey, false)
	}

	activeID := pickActiveBrowserTabID(rawTabs, aggLock, len(activeAgents), c.IsUserPinnedTab(pinKey))
	tabs := make([]BrowserTabSnapshot, 0, len(rawTabs))
	var activeTab *BrowserTabSnapshot
	for _, info := range rawTabs {
		tv := buildBrowserTabSnapshot(mgr, poolSID, info)
		tabs = append(tabs, tv)
		if info.ID == activeID {
			cp := tv
			activeTab = &cp
		}
	}

	snap := BrowserPanelSnapshot{
		SessionID:        poolSID,
		SurfaceID:        surf,
		Tabs:             tabs,
		ActiveTabID:      activeID,
		ActiveTab:        activeTab,
		AgentLock:        aggLock,
		ActiveAgentCount: len(activeAgents),
		InspectActive:    c.IsInspectActive(poolSID),
		InspectCapture:   c.InspectCapture(poolSID),
	}
	if activeTab != nil {
		snap.ActiveTabLock = activeTab.Lock
		snap.Crashed = activeTab.Crashed
		snap.LoadErr = activeTab.LoadErr
		snap.LoadErrURL = activeTab.LoadErrURL
		snap.RedirectLoopBlocked = activeTab.RedirectLoopBlocked
		snap.RedirectLoopURL = activeTab.RedirectLoopURL
		snap.HasLiveWebView = activeTab.HasLiveWebView
		snap.CertErr = activeTab.CertErr
		snap.AuthPrompt = activeTab.AuthPrompt
		snap.PermPrompt = activeTab.PermPrompt
	} else if aggLock.Locked && aggLock.TabID == "" {
		snap.ActiveTabLock = aggLock
	}
	return snap
}

func pickActiveBrowserTabID(rawTabs []deskweb.TabInfo, aggLock deskweb.AgentLockState, activeAgentCount int, userPinned bool) string {
	if aggLock.Locked && aggLock.TabID != "" && !userPinned && activeAgentCount <= 1 {
		for _, t := range rawTabs {
			if t.ID == aggLock.TabID {
				return t.ID
			}
		}
	}
	for _, t := range rawTabs {
		if t.ActiveForUser {
			return t.ID
		}
	}
	if len(rawTabs) > 0 {
		return rawTabs[0].ID
	}
	return ""
}

func buildBrowserTabSnapshot(mgr *deskweb.BrowserManager, poolSID string, info deskweb.TabInfo) BrowserTabSnapshot {
	tv := BrowserTabSnapshot{
		ID:             info.ID,
		SessionID:      info.SessionID,
		SurfaceID:      info.SurfaceID,
		WindowKey:      info.WindowKey,
		URL:            info.URL,
		Title:          info.Title,
		LocalPath:      info.LocalPath,
		ActiveForUser:  info.ActiveForUser,
		ActiveForAgent: info.ActiveForBot,
		ActiveAgents:   info.ActiveAgents,
		Loaded:         info.Loaded,
		Sleeping:       info.Sleeping,
		Loading:        info.Loading,
		Audible:        info.Audible,
		AudioMuted:     info.AudioMuted,
		Creating:       info.Creating,
		Viewport:       info.Viewport,
		LastPopupLogin: info.LastPopupLogin,
		Favicon:        browserTabFavicon(mgr, poolSID, info.ID),
		Lock:           mgr.TabLockState(poolSID, info.ID),
	}
	_, handle, _, ok := mgr.TryResolveHandle(poolSID, info.ID)
	if !ok || handle == nil {
		return tv
	}
	if u := strings.TrimSpace(handle.URL()); u != "" {
		tv.URL = u
	}
	if title := strings.TrimSpace(handle.Title()); title != "" {
		tv.Title = title
	}
	tv.Loading = handle.IsLoading()
	tv.CanGoBack = handle.CanGoBack()
	tv.CanGoForward = handle.CanGoForward()
	populateHandleRuntimeState(&tv, handle)
	return tv
}

func populateHandleRuntimeState(tv *BrowserTabSnapshot, handle deskweb.BrowserPageHandle) {
	if cp, ok := handle.(interface{ IsCrashed() bool }); ok && cp != nil {
		tv.Crashed = cp.IsCrashed()
	}
	if lp, ok := handle.(interface{ LoadErrorState() (string, string) }); ok && lp != nil {
		tv.LoadErr, tv.LoadErrURL = lp.LoadErrorState()
	}
	if rp, ok := handle.(interface{ RedirectLoopState() (bool, string) }); ok && rp != nil {
		tv.RedirectLoopBlocked, tv.RedirectLoopURL = rp.RedirectLoopState()
	}
	if wp, ok := handle.(interface{ WebView() *mygo.WebView }); ok && wp != nil {
		if wv := wp.WebView(); wv != nil && !wv.IsDestroyed() {
			tv.HasLiveWebView = true
		}
	}
	if sp, ok := handle.(deskweb.SecurityPromptPage); ok && sp != nil {
		tv.CertErr = sp.PendingCertError()
		tv.AuthPrompt = sp.PendingAuthPrompt()
		tv.PermPrompt = sp.PendingPermissionPrompt()
	}
}

// BrowserPanelTabMeta 生成内置浏览器顶栏单行一体化 PanelTabMeta（含休眠态、缓存 Favicon 与休眠 Tooltip 投影）。
func (c *Controller) BrowserPanelTabMeta(panelTabID int, m locales.Messages) stateplugins.PanelTabMeta {
	if c == nil {
		return stateplugins.PanelTabMeta{Title: m.BrowserPanelTitle()}
	}
	rawSID := c.resolveSessionForPanelTab(panelTabID)
	poolSID := c.resolvePoolSID(rawSID)
	baseKind := string(c.BrowserPanelKind())
	surfID := ""
	if panelTabID > 0 {
		surfID = fmt.Sprintf("%s:%d", baseKind, panelTabID)
	}
	pinKey := cmp.Or(surfID, poolSID)
	meta := stateplugins.PanelTabMeta{
		Title: m.BrowserPanelTitle(),
		Watch: c.notifier.Watch,
		OnNewInlineTab: func() {
			if c.deps.OnNewBlankTab != nil {
				c.deps.OnNewBlankTab(poolSID, surfID)
			}
		},
	}
	if c.deps.OpenBrowserTab != nil && c.deps.PopoutPanelTab != nil {
		meta.OnNewWindow = func() { c.OpenNewBrowserPopoutWindow(poolSID) }
	}
	svc := c.Service()
	if svc == nil || svc.BrowserManager() == nil {
		return meta
	}
	mgr := svc.BrowserManager()
	tabs := c.listTabsForPanelTab(mgr, poolSID, panelTabID, baseKind, surfID)
	if len(tabs) == 0 {
		return meta
	}
	activeID := tabs[0].ID
	for _, t := range tabs {
		if t.ActiveForUser {
			activeID = t.ID
			break
		}
	}
	isPopout := c.deps.PanelCtrl != nil && panelTabID > 0 && c.deps.PanelCtrl.HasPopoutTab(panelTabID)
	canMoveOut := c.deps.PopoutPanelTab != nil && (!isPopout || len(tabs) > 1)
	inline := make([]stateplugins.PanelInlineTab, 0, len(tabs))
	for _, tab := range tabs {
		title := formatInlineTabLabel(tab, m.BrowserPanelTitle())
		if tab.ID == activeID {
			meta.Title = title
		}
		inline = append(inline, c.buildInlineBrowserTab(mgr, panelTabID, poolSID, baseKind, surfID, pinKey, tab, title, activeID, canMoveOut))
	}
	meta.InlineTabs = inline
	return meta
}

func (c *Controller) buildInlineBrowserTab(
	mgr *deskweb.BrowserManager,
	panelTabID int,
	poolSID, baseKind, surfID, pinKey string,
	t deskweb.TabInfo,
	title, activeID string,
	canMoveOut bool,
) stateplugins.PanelInlineTab {
	icon := icons.Globe
	if t.LocalPath != "" {
		icon = icons.FileCode
	}
	var agColors []int
	var agQueued []bool
	for _, ag := range t.ActiveAgents {
		agColors = append(agColors, ag.ColorIndex)
		agQueued = append(agQueued, ag.Phase == browserdata.LockPhaseQueued)
	}
	tid := t.ID
	var moveOutFn func()
	if canMoveOut {
		moveOutFn = func() { c.MoveBrowserTabToNewWindow(panelTabID, poolSID, tid) }
	}
	return stateplugins.PanelInlineTab{
		ID:                tid,
		Title:             title,
		Tooltip:           formatBrowserTabTooltip(t),
		Icon:              icon,
		Favicon:           browserTabFavicon(mgr, poolSID, tid),
		Active:            tid == activeID,
		Sleeping:          t.Sleeping && tid != activeID,
		Closable:          len(t.ActiveAgents) == 0,
		Audible:           t.Audible,
		AudioMuted:        t.AudioMuted,
		AgentColors:       agColors,
		AgentQueued:       agQueued,
		AgentCount:        len(t.ActiveAgents),
		OnSelect:          func() { c.selectInlineTab(mgr, poolSID, pinKey, tid) },
		OnClose:           func() { c.closeInlineTab(mgr, panelTabID, poolSID, baseKind, surfID, tid) },
		OnToggleMute:      func() { c.ToggleMute(poolSID, tid) },
		OnMoveToNewWindow: moveOutFn,
	}
}

func (c *Controller) selectInlineTab(mgr *deskweb.BrowserManager, poolSID, pinKey, tabID string) {
	c.SetUserPinnedTab(pinKey, true)
	// UI 交互切页忽略标签并发关闭的瞬时错误，并立即触发局部刷新。
	_, _ = mgr.SwitchTab(poolSID, tabID, false)
	c.NotifyLocal()
}

func (c *Controller) closeInlineTab(mgr *deskweb.BrowserManager, panelTabID int, poolSID, baseKind, surfID, tabID string) {
	for _, t := range mgr.ListTabs(poolSID) {
		if t.ID == tabID && len(t.ActiveAgents) > 0 {
			return
		}
	}
	c.CancelInspectPoller(poolSID)
	// 忽略已关闭标签的幂等错误，后续按面板剩余标签数决定是否关闭外层标签页。
	_ = mgr.CloseTab(poolSID, tabID)
	remaining := c.listTabsForPanelTab(mgr, poolSID, panelTabID, baseKind, surfID)
	if len(remaining) > 0 {
		c.NotifyLocal()
		return
	}
	if c.deps.PanelCtrl != nil && panelTabID > 0 && !c.deps.PanelCtrl.HasPopoutTab(panelTabID) {
		if _, ok := c.deps.PanelCtrl.TabByID(panelTabID); ok {
			c.deps.PanelCtrl.Close(panelTabID, true)
			return
		}
	}
	c.NotifyLocal()
}

func isBareHTTPURL(raw string) bool {
	low := strings.ToLower(strings.TrimSpace(raw))
	return strings.HasPrefix(low, "http://") || strings.HasPrefix(low, "https://")
}

func cleanBrowserHost(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return trimmed
	}
	if u.Scheme == "file" {
		if base := path.Base(u.Path); base != "" && base != "." && base != "/" {
			return base
		}
	}
	host := strings.TrimSpace(u.Host)
	if host == "" {
		return trimmed
	}
	if len(host) > 4 && strings.EqualFold(host[:4], "www.") {
		host = host[4:]
	}
	return host
}

func formatBrowserTabDisplayTitle(t deskweb.TabInfo) string {
	if lbl := strings.TrimSpace(t.Title); lbl != "" && !isBareHTTPURL(lbl) {
		return lbl
	}
	if host := cleanBrowserHost(t.URL); host != "" {
		return host
	}
	if lbl := strings.TrimSpace(t.Title); lbl != "" {
		return cleanBrowserHost(lbl)
	}
	return ""
}

func formatInlineTabLabel(t deskweb.TabInfo, fallback string) string {
	return cmp.Or(formatBrowserTabDisplayTitle(t), fallback)
}

// FormatBrowserTabBadge 从网址推导单字符站点徽章与确定性色槽索引（0..5）。
func FormatBrowserTabBadge(rawURL string) (string, int) {
	hostPort := cleanBrowserHost(rawURL)
	if hostPort == "" {
		return "", 0
	}
	host := hostPort
	if h, _, err := net.SplitHostPort(hostPort); err == nil && h != "" {
		host = h
	}
	lowHost := strings.ToLower(strings.Trim(host, "[]"))
	colorIdx := int(kit.FnvMixString(14695981039346656037, strings.ToLower(hostPort)) % 6)
	if lowHost == "localhost" || lowHost == "127.0.0.1" || lowHost == "::1" || lowHost == "0.0.0.0" {
		return "L", colorIdx
	}
	if net.ParseIP(lowHost) != nil {
		return "H", colorIdx
	}
	parts := strings.Split(lowHost, ".")
	brand := parts[0]
	if len(parts) >= 2 {
		cand := parts[len(parts)-2]
		if len(parts) >= 3 && (cand == "co" || cand == "com" || cand == "org" || cand == "net" || cand == "gov" || cand == "edu") {
			cand = parts[len(parts)-3]
		}
		if cand != "" {
			brand = cand
		}
	}
	for _, r := range brand {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return string(unicode.ToUpper(r)), colorIdx
		}
	}
	return "", 0
}

func formatBrowserTabTooltip(t deskweb.TabInfo) string {
	title := formatBrowserTabDisplayTitle(t)
	host := cleanBrowserHost(t.URL)
	var parts []string
	if title != "" {
		if t.Sleeping && !t.ActiveForUser {
			parts = append(parts, locales.BrowserTabSleeping()+" · "+title)
		} else {
			parts = append(parts, title)
		}
	} else if t.Sleeping && !t.ActiveForUser {
		parts = append(parts, locales.BrowserTabSleeping())
	}
	if host != "" && host != title {
		parts = append(parts, host)
	}
	if len(t.ActiveAgents) > 0 {
		var agParts []string
		for _, ag := range t.ActiveAgents {
			name := cmp.Or(strings.TrimSpace(ag.AgentLabel), "Agent")
			if ag.ActionLabel != "" {
				agParts = append(agParts, name+" · "+ag.ActionLabel)
			} else {
				agParts = append(agParts, name+" · "+browserAgentPhaseText(ag.Phase))
			}
		}
		parts = append(parts, strings.Join(agParts, " / "))
	}
	return strings.Join(parts, "\n")
}

func browserAgentPhaseText(phase string) string {
	switch phase {
	case browserdata.LockPhaseActing:
		return locales.BrowserAgentPhaseActing()
	case browserdata.LockPhaseThinking:
		return locales.BrowserAgentPhaseThinking()
	case browserdata.LockPhaseQueued:
		return locales.BrowserAgentPhaseQueued()
	default:
		return locales.BrowserAgentPhaseActing()
	}
}
