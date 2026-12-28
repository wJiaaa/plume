// lifecycle.go 承载浏览器草稿会话无损过继（AdoptDraft）、Popout 跨窗 MountSeq 同步交接、
// 工作区会话共享池解析、发轮上下文采样、回合/删除联动与幂等关闭。
package panelctrl

import (
	"cmp"
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/egoist/mygo"

	deskweb "plume/internal/app/desktop/bridge/web"
	"plume/internal/app/state"
	"plume/internal/app/state/extensions/browserdata"
	"plume/internal/core/session"
)

// AdoptDraft 在欢迎页草稿会话转正为正式会话时，先交接面板归属再迁移浏览器标签池、
// 页面工厂、本地 HTML 令牌、检视状态与控制器映射；即使主窗已切走其他会话也完整移交（须在 UI 主线程调用）。
func (c *Controller) AdoptDraft(newSID string) {
	if c == nil {
		return
	}
	if c.deps.PanelCtrl != nil {
		c.deps.PanelCtrl.AdoptDraft(newSID)
	}
	if v, ok := c.primarySurfaces.LoadAndDelete(""); ok && strings.TrimSpace(newSID) != "" {
		c.primarySurfaces.Store(strings.TrimSpace(newSID), v)
	}
	MigrateDraftBrowserSession(c.deps.NotifyPanelMeta, c, c.Service(), "", newSID)
}

// SnapshotBrowserPanelContext 直接返回指定会话池的只读浏览器标签快照，供发轮上下文注入；
// 浏览器模块停用或服务未就绪时返回 nil。
func (c *Controller) SnapshotBrowserPanelContext(sessionID string) []BrowserTabContextSnap {
	if c == nil || !c.BrowserEnabled() {
		return nil
	}
	return SnapshotBrowserTabsForContext(c.Service(), sessionID)
}

// SyncSurfaceMount 同步原生浏览器或交互网页预览面板表面的 MountSeq 与弹出窗 WebView 工厂（须在 UI 主线程调用）。
func (c *Controller) SyncSurfaceMount(
	surfaceID string,
	tabID int,
	minSeq uint64,
	windowID string,
	popout bool,
	newWV func(mygo.WebViewOptions) *mygo.WebView,
	isBrowser bool,
) uint64 {
	svc := c.Service()
	if c == nil || svc == nil {
		return 0
	}
	winID := strings.TrimSpace(windowID)
	resolvedWV := newWV
	if tabID > 0 && c.deps.PanelCtrl != nil {
		isPop, pWin, _, pWV := c.deps.PanelCtrl.ResolveWebViewTarget(tabID, nil)
		winID = cmp.Or(winID, pWin)
		if (isPop || pWV != nil) && resolvedWV == nil {
			resolvedWV = pWV
		}
		if isPop {
			popout = true
		}
	}
	if winID == "" {
		if popout {
			winID = cmp.Or(strings.TrimSpace(surfaceID), fmt.Sprintf("panel-tab-%d", tabID))
		} else {
			winID = state.MainWindowID
		}
	}
	lease := c.PreviewLease()
	if isBrowser {
		lease = c.BrowserLease()
	}
	seq, _ := svc.SyncSurfaceMountSeq(lease, surfaceID, true, max(uint64(1), minSeq), winID, popout, resolvedWV)
	if isBrowser {
		sid := c.resolveSessionForPanelTab(tabID)
		c.bindPanelSurfaceWindowKey(sid, surfaceID, tabID, popout)
	}
	return seq
}

func (c *Controller) bindPanelSurfaceWindowKey(sessionID, surfaceID string, tabID int, popout bool) {
	svc := c.Service()
	if c == nil || svc == nil || svc.BrowserManager() == nil {
		return
	}
	baseKind := string(c.BrowserPanelKind())
	surf := strings.TrimSpace(surfaceID)
	if !isConcreteSurface(baseKind, surf) {
		return
	}
	poolSID := c.resolvePoolSID(sessionID)
	windowKey := ""
	if c.deps.PanelCtrl != nil && tabID > 0 {
		if ref, ok := c.deps.PanelCtrl.TabByID(tabID); ok {
			windowKey = strings.TrimSpace(ref.Key)
			if poolSID == "" && strings.TrimSpace(ref.Owner.SessionID) != "" {
				poolSID = c.resolvePoolSID(ref.Owner.SessionID)
			}
		}
	}
	adopt := isPrimaryBrowserPanelTab(c.deps.PanelCtrl, tabID, baseKind)
	svc.BrowserManager().BindSurfaceWindowKey(poolSID, surf, windowKey, adopt, popout)
	c.rememberPrimarySurface(poolSID, surf)
}

// OnTurnStarted 在会话新一轮开始时释放残留 Agent 锁并清除本轮用户主动收起抑制态。
func (c *Controller) OnTurnStarted(sessionID string) {
	svc := c.Service()
	if c == nil || svc == nil || svc.BrowserManager() == nil {
		return
	}
	poolSID, actor := svc.BrowserManager().ResolveActor(sessionID, "", "")
	svc.BrowserManager().ReleaseAgentLockForActor(sessionID, actor.ID, "turn_started")
	c.runUI(func() { c.ClearUserDismissed(poolSID) })
}

// OnTurnFinished 在会话轮次结束时通知内置浏览器管理器收敛本轮代理状态。
func (c *Controller) OnTurnFinished(sessionID string) {
	if svc := c.Service(); svc != nil && svc.BrowserManager() != nil {
		svc.BrowserManager().OnTurnFinished(sessionID)
	}
}

// OnSessionDeleted 在主线程清理被删除会话关联的检视轮询、浏览器句柄、本地 HTML 令牌及控制器映射。
func (c *Controller) OnSessionDeleted(sessionID string) {
	if c == nil {
		return
	}
	rawSID := strings.TrimSpace(sessionID)
	poolSID := c.resolvePoolSID(rawSID)
	c.CancelInspectPoller(rawSID)
	c.inspectCaptures.Delete(poolSID)
	if rawSID != poolSID {
		c.inspectCaptures.Delete(rawSID)
	}
	if svc := c.Service(); svc != nil {
		svc.OnSessionDeleted(rawSID)
	}
	delete(c.userDismissedPanel, rawSID)
	delete(c.userPinnedTab, rawSID)
	delete(c.lastPanelTabTitle, rawSID)
	if poolSID != rawSID {
		delete(c.userDismissedPanel, poolSID)
		delete(c.userPinnedTab, poolSID)
		delete(c.lastPanelTabTitle, poolSID)
	}
	c.NotifyLocal()
	c.NotifyPreview()
}

// PruneTabsAsync 在启动载入会话列表后异步清除已删会话残留的持久化休眠浏览器标签池。
func (c *Controller) PruneTabsAsync(sessions []session.Summary) {
	svc := c.Service()
	if c == nil || svc == nil || svc.BrowserManager() == nil {
		return
	}
	alive := make(map[string]bool, len(sessions))
	for _, s := range sessions {
		alive[s.ID] = true
	}
	mgr := svc.BrowserManager()
	run := func() { mgr.PruneSessions(alive) }
	if c.deps.Spawn != nil {
		c.deps.Spawn(run)
		return
	}
	go run()
}

// Close 幂等停止全部检视轮询、清理局部通知订阅，防止控制器关闭后继续派发异步回调。
func (c *Controller) Close() {
	if c == nil || !c.closing.CompareAndSwap(false, true) {
		return
	}
	c.CancelAllInspectPollers()
	c.notifier.Clear()
	c.previewNotifier.Clear()
}

// ResolveBrowserWorkspacePool 将子智能体会话自动归入顶层父会话的共享浏览器工作区池，
// 并保留其独立 AgentID、标题与确定性色槽。
func ResolveBrowserWorkspacePool(store *session.Store, sessionID string) (string, browserdata.AgentActor) {
	sid := strings.TrimSpace(sessionID)
	if sid == "" || store == nil {
		return sid, browserdata.AgentActor{ID: sid, ColorIndex: browserdata.AgentColorIndex(sid)}
	}
	curID := sid
	label := ""
	visited := 0
	for visited < 6 {
		sum, err := store.Get(context.Background(), curID)
		if err != nil {
			break
		}
		if visited == 0 {
			label = strings.TrimSpace(sum.Title)
		}
		parent := strings.TrimSpace(sum.ParentID())
		if parent == "" || parent == curID {
			break
		}
		curID = parent
		visited++
	}
	if curID != sid {
		return curID, browserdata.AgentActor{
			ID:         sid,
			Label:      label,
			ColorIndex: browserdata.AgentColorIndex(sid),
		}
	}
	return sid, browserdata.AgentActor{ID: sid, ColorIndex: browserdata.AgentColorIndex(sid)}
}

// MigrateDraftBrowserSession 在欢迎页草稿会话转正为正式会话时，零销毁过继全部浏览器标签、
// 原生 WebView 句柄、窗口工厂、本地 HTML 令牌、检视状态与面板映射（须在 UI 主线程调用）。
func MigrateDraftBrowserSession(
	notifyPanel func(),
	bctrl *Controller,
	svc *deskweb.Service,
	fromSID, toSID string,
) {
	if svc == nil || svc.BrowserManager() == nil {
		return
	}
	toTrim := strings.TrimSpace(toSID)
	if toTrim == "" {
		return
	}
	fromTrim := strings.TrimSpace(fromSID)
	mgr := svc.BrowserManager()
	fromPool, _ := mgr.ResolveActor(fromTrim, "", "")
	toPool, _ := mgr.ResolveActor(toTrim, "", "")
	if fromPool == toPool {
		return
	}
	mgr.MigrateSession(fromTrim, toPool)
	if drv, ok := svc.PageDriver().(interface{ MigrateSessionFactory(fromSID, toSID string) }); ok && drv != nil {
		drv.MigrateSessionFactory(fromTrim, toPool)
		if fromPool != fromTrim {
			drv.MigrateSessionFactory(fromPool, toPool)
		}
	}
	svc.MigrateLocalHTMLTokens(fromTrim, toPool)
	if fromPool != fromTrim {
		svc.MigrateLocalHTMLTokens(fromPool, toPool)
	}
	if bctrl != nil {
		migrateStringBoolMap(bctrl.userPinnedTab, fromTrim, fromPool, toPool)
		migrateStringBoolMap(bctrl.userDismissedPanel, fromTrim, fromPool, toPool)
		migrateStringStringMap(bctrl.lastPanelTabTitle, fromTrim, fromPool, toPool)
		for _, k := range []string{fromPool, fromTrim} {
			if k == toPool {
				continue
			}
			if capVal, ok := bctrl.inspectCaptures.LoadAndDelete(k); ok {
				bctrl.inspectCaptures.LoadOrStore(toPool, capVal)
			}
		}
		for tabID, owner := range bctrl.panelTabSessions {
			trimmed := strings.TrimSpace(owner)
			if trimmed == fromPool || trimmed == fromTrim || (fromTrim == "" && trimmed == "") {
				bctrl.panelTabSessions[tabID] = toPool
			}
		}
		bctrl.NotifyLocal()
	}
	if notifyPanel != nil {
		notifyPanel()
	}
}

func migrateStringBoolMap(m map[string]bool, fromTrim, fromPool, toPool string) {
	for _, k := range []string{fromPool, fromTrim} {
		if k == toPool {
			continue
		}
		if v, ok := m[k]; ok {
			if _, exists := m[toPool]; !exists {
				m[toPool] = v
			}
			delete(m, k)
		}
	}
}

func migrateStringStringMap(m map[string]string, fromTrim, fromPool, toPool string) {
	for _, k := range []string{fromPool, fromTrim} {
		if k == toPool {
			continue
		}
		if v, ok := m[k]; ok {
			if _, exists := m[toPool]; !exists {
				m[toPool] = v
			}
			delete(m, k)
		}
	}
}

// SnapshotBrowserTabsForContext 返回指定会话池下全部内置浏览器标签的只读摘要，供发轮上下文注入。
func SnapshotBrowserTabsForContext(svc *deskweb.Service, sessionID string) []BrowserTabContextSnap {
	if svc == nil || svc.BrowserManager() == nil {
		return nil
	}
	raw := svc.BrowserManager().SnapshotSessionTabs(sessionID)
	if len(raw) == 0 {
		return nil
	}
	out := make([]BrowserTabContextSnap, 0, len(raw))
	for _, t := range raw {
		out = append(out, BrowserTabContextSnap{
			TabID:         t.TabID,
			Title:         t.Title,
			URL:           t.URL,
			LocalPath:     t.LocalPath,
			Active:        t.Active,
			Loading:       t.Loading,
			ViewportLabel: t.ViewportLabel,
			AgentCount:    t.AgentCount,
		})
	}
	return out
}

func parsePanelTabIDFromSurface(surfaceID string) int {
	trimmed := strings.TrimSpace(surfaceID)
	idx := strings.LastIndexByte(trimmed, ':')
	if idx < 0 || idx >= len(trimmed)-1 {
		return 0
	}
	id, err := strconv.Atoi(strings.TrimSpace(trimmed[idx+1:]))
	if err != nil || id <= 0 {
		return 0
	}
	return id
}

func isConcreteSurface(baseKind, surfaceID string) bool {
	surf := strings.TrimSpace(surfaceID)
	if surf == "" {
		return false
	}
	if base := strings.TrimSpace(baseKind); base != "" && strings.HasPrefix(surf, base+":") {
		return parsePanelTabIDFromSurface(surf) > 0
	}
	return parsePanelTabIDFromSurface(surf) > 0
}
