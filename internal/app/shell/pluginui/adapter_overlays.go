// adapter_overlays.go 承担 ExternalUIAdapter 的浮层/模态守卫查询、面板关闭确认浮层挂载、
// 独立页保活池同步、TSX 页头与实时工具卡原位更新、原生设置骨架与欢迎语缓存桥接。
package pluginui

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"

	"plume/internal/app/shell/pluginui/htmlhost"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/engines/pluginsurface"
	"plume/internal/ui/tokens/theme"
)

// HasSettingsChildOverlay 报告指定插件（空串匹配全部插件）的设置页原生/HTML/TSX 视图当前是否存在活跃子弹层（含下拉/右键菜单，供 Esc 与外侧点击守卫）。
func (a *ExternalUIAdapter) HasSettingsChildOverlay(pluginID string) bool {
	if a == nil || a.cfg.Manager == nil {
		return false
	}
	pid := strings.TrimSpace(pluginID)
	return a.cfg.Manager.HasSlotKindOverlay(pluginapi.UISlotNativeSettings, pid) ||
		a.cfg.Manager.HasSlotKindOverlay(pluginapi.UISlotSettings, pid)
}

// HasSettingsModalOpen 报告指定插件（空串匹配全部插件）的设置槽位当前是否存在阻塞型二级模态弹窗（不含非模态浮层），并订阅适配器模态修订号。
func (a *ExternalUIAdapter) HasSettingsModalOpen(pluginID string) bool {
	if a == nil {
		return false
	}
	if a.modalRev != nil {
		_ = a.modalRev.Get()
	}
	if a.cfg.Manager == nil {
		return false
	}
	pid := strings.TrimSpace(pluginID)
	return a.cfg.Manager.HasSlotKindModal(pluginapi.UISlotNativeSettings, pid) ||
		a.cfg.Manager.HasSlotKindModal(pluginapi.UISlotSettings, pid)
}

// HasNativeModalOpen 报告主窗口当前是否存在声明式/TSX 原生模态窗、主窗面板关闭确认框或主窗非设置槽位 TSX 阻塞模态，并订阅适配器模态修订号。
func (a *ExternalUIAdapter) HasNativeModalOpen() bool {
	if a == nil {
		return false
	}
	if a.modalRev != nil {
		_ = a.modalRev.Get()
	}
	if a.nativeSlots != nil && a.nativeSlots.HasModalOpen() {
		return true
	}
	if a.closePromptForWindow("") != nil {
		return true
	}
	return a.cfg.Manager != nil && a.cfg.Manager.HasMainWindowNonSettingsModal()
}

func (a *ExternalUIAdapter) currentOverlayWindowID() string {
	if a != nil && a.cfg.WindowIDFn != nil {
		return htmlhost.NormalizeModalWindowID(a.cfg.WindowIDFn())
	}
	return ""
}

// BuildPanelTabOverlay 在当前窗口上下文挂载归属本窗口的外部插件面板关闭确认对话框。
func (a *ExternalUIAdapter) BuildPanelTabOverlay() {
	if a == nil {
		return
	}
	a.BuildPanelTabOverlayForWindow(a.currentOverlayWindowID())
}

// BuildPanelTabOverlayForWindow 仅当挂起的面板关闭确认框归属 windowID 对应窗口时挂载原生确认对话框，防止主窗与弹出窗互串。
func (a *ExternalUIAdapter) BuildPanelTabOverlayForWindow(windowID string) {
	if a == nil {
		return
	}
	wantWinID := htmlhost.NormalizeModalWindowID(windowID)
	ver := ui.NewSignal(a.promptNotif.Version())
	ui.OnCleanup(a.promptNotif.Watch(ui.Current(), func() { ver.Set(a.promptNotif.Version()) }))
	ui.DynamicOn(func() *panelClosePrompt {
		_ = ver.Get()
		return a.closePromptForWindow(wantWinID)
	}, func(prompt *panelClosePrompt) {
		if prompt != nil {
			a.renderPanelCloseOverlayModal(prompt)
		}
	})
}

// bumpModalRev 递增模态修订号信号；在活跃 UI 构建/回调期内通过 ctx.Post 切出构建作用域，避免触发 MyGo OwnedWrites。
func (a *ExternalUIAdapter) bumpModalRev() {
	if a == nil || a.modalRev == nil {
		return
	}
	if c := theme.TryCurrentUI(); c != nil {
		c.Post(func() {
			if a.modalRev != nil {
				a.modalRev.Set(a.modalRev.Peek() + 1)
			}
		})
		return
	}
	a.modalRev.Set(a.modalRev.Peek() + 1)
}

func (a *ExternalUIAdapter) notifyClosePromptChanged() {
	if a == nil {
		return
	}
	a.promptNotif.Notify()
	a.bumpModalRev()
	if a.cfg.Manager != nil {
		a.cfg.Manager.Invalidate()
	}
}

// HasRailPageOverlay 报告指定独立页（含配套左侧栏槽位）当前是否存在活跃内部浮层（如详情层/搜索框/确认弹窗）。
func (a *ExternalUIAdapter) HasRailPageOverlay(pageID string) bool {
	pageID = strings.TrimSpace(pageID)
	if a == nil || a.cfg.Manager == nil || pageID == "" || !strings.HasPrefix(pageID, externalSlotPrefix) {
		return false
	}
	if a.cfg.Manager.HasSurfaceOverlay(pageID) {
		return true
	}
	if snap := a.catalogSnapshot(); snap != nil {
		if sb, ok := snap.pageSidebarByPageID[pageID]; ok {
			if a.cfg.Manager.HasSurfaceOverlay(externalSlotKey(sb.PluginID, sb.Slot.ID)) {
				return true
			}
		}
		if hdr, ok := snap.pageHeaderByPageID[pageID]; ok {
			if a.cfg.Manager.HasSurfaceOverlay(externalSlotKey(hdr.PluginID, hdr.Slot.ID)) {
				return true
			}
		}
	}
	if pid := htmlhost.PluginIDFromExternalSurface(pageID); pid != "" {
		return a.cfg.Manager.HasSlotKindOverlay(pluginapi.UISlotPage, pid) ||
			a.cfg.Manager.HasSlotKindOverlay(pluginapi.UISlotPageSidebar, pid) ||
			a.cfg.Manager.HasSlotKindOverlay(pluginapi.UISlotPageHeader, pid)
	}
	return false
}

func (a *ExternalUIAdapter) hasPanelEscapeOverlay(tabID int, kind string) bool {
	if a == nil || !strings.HasPrefix(kind, externalSlotPrefix) {
		return false
	}
	if a.hasClosePromptMatching(func(cur *panelClosePrompt) bool {
		return cur.tabID == tabID && cur.kind == kind
	}) {
		return true
	}
	if a.cfg.Manager == nil {
		return false
	}
	tabSurfaceID := fmt.Sprintf("%s:%d", kind, tabID)
	if a.cfg.Manager.HasSurfaceOverlay(tabSurfaceID) || a.cfg.Manager.HasFocusedTerminal(tabSurfaceID) {
		return true
	}
	e, ok := a.findSlot(pluginapi.UISlotPanel, kind)
	if !ok || !e.Slot.MultiInstance {
		return a.cfg.Manager.HasSurfaceOverlay(kind) || a.cfg.Manager.HasFocusedTerminal(kind)
	}
	return false
}

func (a *ExternalUIAdapter) setClosePrompt(prompt *panelClosePrompt) {
	if prompt == nil {
		return
	}
	winID := htmlhost.NormalizeModalWindowID(prompt.windowID)
	a.updateClosePrompts(func(next map[string]*panelClosePrompt) bool {
		next[winID] = prompt
		return true
	})
}

func (a *ExternalUIAdapter) deleteClosePrompt(target *panelClosePrompt) bool {
	if target == nil {
		return false
	}
	winID := htmlhost.NormalizeModalWindowID(target.windowID)
	return a.updateClosePrompts(func(next map[string]*panelClosePrompt) bool {
		if next[winID] != target {
			return false
		}
		delete(next, winID)
		return true
	})
}

func (a *ExternalUIAdapter) hasSurfaceOverlay(surfaceID string) bool {
	return a != nil && a.cfg.Manager != nil && a.cfg.Manager.HasSurfaceOverlay(surfaceID)
}

// RailPageConsumesEscape 报告指定插件独立页当前是否应优先消费 Escape（含活跃子弹层或聚焦中的托管原生终端）。
func (a *ExternalUIAdapter) RailPageConsumesEscape(pageID string) bool {
	if a.HasRailPageOverlay(pageID) {
		return true
	}
	pageID = strings.TrimSpace(pageID)
	if a == nil || a.cfg.Manager == nil || pageID == "" || !strings.HasPrefix(pageID, externalSlotPrefix) {
		return false
	}
	if a.cfg.Manager.HasFocusedTerminal(pageID) {
		return true
	}
	if pid := htmlhost.PluginIDFromExternalSurface(pageID); pid != "" {
		return a.cfg.Manager.HasFocusedTerminalForPlugin(pid)
	}
	return false
}

// PrimaryOpenTarget 解析已启用插件的首选直达交互入口，按独立页 > 原生模态窗 > 右侧面板顺序返回。
func (a *ExternalUIAdapter) PrimaryOpenTarget(pluginID string) (pluginapi.UISlotKind, string, bool) {
	pid := strings.TrimSpace(pluginID)
	if a == nil || pid == "" {
		return "", "", false
	}
	if pages := a.slotsByKind(pluginapi.UISlotPage, pid); len(pages) > 0 {
		return pluginapi.UISlotPage, externalSlotKey(pages[0].PluginID, pages[0].Slot.ID), true
	}
	if modals := a.slotsByKind(pluginapi.UISlotModal, pid); len(modals) > 0 {
		return pluginapi.UISlotModal, modals[0].Slot.ID, true
	}
	if panels := a.slotsByKind(pluginapi.UISlotPanel, pid); len(panels) > 0 {
		return pluginapi.UISlotPanel, externalSlotKey(panels[0].PluginID, panels[0].Slot.ID), true
	}
	return "", "", false
}

// HasHTMLSettingsSlot 报告目标插件的设置页槽位是否由外置隔离 HTML WebView 承载（TSX 与声明式设置页返回 false）。
func (a *ExternalUIAdapter) HasHTMLSettingsSlot(pluginID string) bool {
	pid := strings.TrimSpace(pluginID)
	if a == nil || pid == "" {
		return false
	}
	for _, e := range a.slotsByKind(pluginapi.UISlotSettings, pid) {
		if e.Slot.Presentation == "" || e.Slot.Presentation == pluginapi.PresentationHTML {
			return true
		}
	}
	return false
}

// IsTSXRailPage 报告目标独立主舞台页是否由外置 presentation="tsx" 视图承载（可纳入有限保活池）。
func (a *ExternalUIAdapter) IsTSXRailPage(pageID string) bool {
	if a == nil {
		return false
	}
	e, ok := a.findSlot(pluginapi.UISlotPage, strings.TrimSpace(pageID))
	return ok && e.Slot.Presentation == pluginapi.PresentationTSX
}

// SyncActiveTSXRailPage 同步主窗口当前活跃的外部 TSX 独立页（空串或非 TSX 页表示切离）：
// 切离页转入隐藏保活并启动空闲回收计时，目标页恢复可见态并刷新 LRU 序；同时清理目录中已移除的过期保活槽位。
func (a *ExternalUIAdapter) SyncActiveTSXRailPage(pageID string) {
	if a == nil || a.tsxKeepAlive == nil {
		return
	}
	a.tsxKeepAlive.Prune(a.IsTSXRailPage)
	pid := strings.TrimSpace(pageID)
	if pid == "" || !a.IsTSXRailPage(pid) {
		a.tsxKeepAlive.SyncActive("", "", nil)
		return
	}
	entry, ok := a.findSlot(pluginapi.UISlotPage, pid)
	if !ok {
		a.tsxKeepAlive.SyncActive("", "", nil)
		return
	}
	surfs := []string{pid}
	if sb, hasSB := a.findPageSidebarSlot(pid); hasSB && sb.Slot.Presentation == pluginapi.PresentationTSX {
		surfs = append(surfs, externalSlotKey(sb.PluginID, sb.Slot.ID))
	}
	if hdr, hasHdr := a.findPageHeaderSlot(pid); hasHdr && hdr.Slot.Presentation == pluginapi.PresentationTSX {
		surfs = append(surfs, externalSlotKey(hdr.PluginID, hdr.Slot.ID))
	}
	a.tsxKeepAlive.SyncActive(pid, entry.PluginID, surfs)
}

// KeptTSXRailPages 返回当前主舞台保活池中按插入顺序稳定的外部 TSX 独立页 ID 列表（供 ui.For 零重建复用）。
func (a *ExternalUIAdapter) KeptTSXRailPages() []string {
	if a == nil || a.tsxKeepAlive == nil {
		return nil
	}
	return a.tsxKeepAlive.KeptPages()
}

// KeptTSXRailPageSidebars 返回当前保活池中声明了自定义侧栏槽位的外部 TSX 独立页 ID 列表，
// 保证常驻侧栏与主舞台对同一页面的保活与淘汰严格同生共死。
func (a *ExternalUIAdapter) KeptTSXRailPageSidebars() []string {
	kept := a.KeptTSXRailPages()
	if len(kept) == 0 {
		return nil
	}
	out := make([]string, 0, len(kept))
	for _, id := range kept {
		if a.HasRailPageSidebar(id) {
			out = append(out, id)
		}
	}
	return out
}

// KeptTSXRailPageHeaders 返回当前保活池中声明了 TSX page_header 槽位的外部独立页 ID 列表，
// 保证顶行页头与主舞台对同一页面的保活、隐藏与淘汰严格同步。
func (a *ExternalUIAdapter) KeptTSXRailPageHeaders() []string {
	kept := a.KeptTSXRailPages()
	if len(kept) == 0 {
		return nil
	}
	out := make([]string, 0, len(kept))
	for _, id := range kept {
		if a.HasTSXRailPageHeader(id) {
			out = append(out, id)
		}
	}
	return out
}

// SetTSXPageKeepAliveLimits 调整外部 TSX 独立页保活上限与离页空闲淘汰时长（主要供单测确定性验证使用）。
func (a *ExternalUIAdapter) SetTSXPageKeepAliveLimits(maxPages int, idleTTL time.Duration) {
	if a != nil && a.tsxKeepAlive != nil {
		a.tsxKeepAlive.SetLimits(maxPages, idleTTL)
	}
}

func (a *ExternalUIAdapter) cleanupTSXPlugin(pluginID, reason string) {
	if a == nil {
		return
	}
	if ctrl := a.tsxHost.Load(); ctrl != nil {
		ctrl.UnmountPlugin(pluginID, reason)
		return
	}
	if a.tsxKeepAlive != nil {
		a.tsxKeepAlive.DropPlugin(pluginID)
	}
}

func (a *ExternalUIAdapter) cleanupTSXPluginBefore(pluginID string, maxMountSeq uint64, reason string) bool {
	if a == nil {
		return true
	}
	ctrl := a.tsxHost.Load()
	if ctrl == nil {
		if a.tsxKeepAlive != nil {
			a.tsxKeepAlive.DropPlugin(pluginID)
		}
		return true
	}
	return ctrl.UnmountPluginBefore(pluginID, maxMountSeq, reason)
}

func (a *ExternalUIAdapter) declarativeNativeSettingsSlots(pluginID string) []ExternalSlotEntry {
	if a == nil {
		return nil
	}
	return a.slotsByKind(pluginapi.UISlotNativeSettings, pluginID)
}

func (a *ExternalUIAdapter) renderNativeSettingsSkeleton(pluginID string, nativeSlots []ExternalSlotEntry) {
	if a == nil || a.cfg.Surfaces == nil || a.cfg.Manager == nil || len(nativeSlots) == 0 {
		return
	}
	mgr := a.cfg.Manager
	ver := ui.NewSignal(mgr.UIVersion())
	lastResetVer := mgr.NativeMountResetVersion()
	ui.OnCleanup(mgr.WatchUI(ui.Current(), func() {
		// 因为授权切换或插件重启会经 ClearStoppedInstanceMounts 清理旧代际挂载记录，
		// 所以在配置区保持展开时监听 NativeMountResetVersion 变化，并按实时目录幂等补发 MountUI。
		if nextResetVer := mgr.NativeMountResetVersion(); nextResetVer != lastResetVer {
			lastResetVer = nextResetVer
			a.ensureNativeSettingsMounted(a.declarativeNativeSettingsSlots(pluginID))
		}
		ver.Set(mgr.UIVersion())
	}))
	ui.Show(func() bool {
		_ = a.cfg.Surfaces.Rev()
		_ = ver.Get()
		var docs []pluginsurface.Surface
		if pluginID != "" {
			docs = a.cfg.Surfaces.NativeSettingsFor(pluginID)
		} else {
			docs = a.cfg.Surfaces.SurfacesForSlot(uischema.SlotNativeSettings)
		}
		if len(docs) > 0 {
			return false
		}
		for _, e := range a.declarativeNativeSettingsSlots(pluginID) {
			if mgr.IsNativeSlotLoading(externalSlotKey(e.PluginID, e.Slot.ID), e.Generation) {
				return true
			}
		}
		return false
	}, func() {
		feedback.SkeletonCard("ext-native-settings-loading-"+pluginID, 2)
	})
}

func (a *ExternalUIAdapter) cachedWelcomeLine(locale string) (string, bool) {
	if a == nil || a.cfg.Manager == nil {
		return "", false
	}
	slots := a.slotsByKind(pluginapi.UISlotWelcomeLine, "")
	if len(slots) == 0 {
		return "", false
	}
	allCached := true
	for _, e := range slots {
		doc, ok := a.cfg.Manager.CachedWelcomeLine(e.PluginID, e.Slot.ID, e.Generation, locale)
		if !ok {
			allCached = false
			continue
		}
		if doc.Disabled {
			continue
		}
		if text := firstNonEmptyStr(doc.Title, doc.Subtitle, firstNodeSummaryText(doc.Nodes)); text != "" {
			return text, true
		}
	}
	if allCached {
		return "", true
	}
	return "", false
}

func indexPageBoundSlots(cache *slotCatalogCache, kind pluginapi.UISlotKind, list []ExternalSlotEntry) {
	if kind == pluginapi.UISlotPageHeader {
		for _, e := range list {
			if e.Slot.PageID != "" && e.Slot.Presentation == pluginapi.PresentationTSX {
				pageKey := externalSlotKey(e.PluginID, e.Slot.PageID)
				if _, exists := cache.pageHeaderByPageID[pageKey]; !exists {
					cache.pageHeaderByPageID[pageKey] = e
				}
			}
		}
		return
	}
	for _, e := range list {
		if e.Slot.PageID != "" {
			pageKey := externalSlotKey(e.PluginID, e.Slot.PageID)
			if _, exists := cache.pageSidebarByPageID[pageKey]; !exists {
				cache.pageSidebarByPageID[pageKey] = e
			}
		}
	}
}

func pageIDForTSXSlot(e ExternalSlotEntry, sid string) string {
	switch e.Slot.Kind {
	case pluginapi.UISlotPage:
		return strings.TrimSpace(sid)
	case pluginapi.UISlotPageHeader, pluginapi.UISlotPageSidebar:
		if pid := strings.TrimSpace(e.Slot.PageID); pid != "" {
			return externalSlotKey(e.PluginID, pid)
		}
	}
	return ""
}

func (a *ExternalUIAdapter) findPageHeaderSlot(pageID string) (ExternalSlotEntry, bool) {
	if a == nil || !strings.HasPrefix(pageID, externalSlotPrefix) {
		return ExternalSlotEntry{}, false
	}
	snap := a.catalogSnapshot()
	if snap == nil {
		return ExternalSlotEntry{}, false
	}
	e, ok := snap.pageHeaderByPageID[pageID]
	return e, ok
}

// HasTSXRailPageHeader 报告目标外部插件独立页是否声明了 TSX page_header 顶行页头槽位。
func (a *ExternalUIAdapter) HasTSXRailPageHeader(pageID string) bool {
	e, ok := a.findPageHeaderSlot(strings.TrimSpace(pageID))
	return ok && e.Slot.Presentation == pluginapi.PresentationTSX
}

// BuildTSXRailPageHeader 在主窗口 40px 顶行内挂载目标外部独立页的 TSX page_header 槽位。
func (a *ExternalUIAdapter) BuildTSXRailPageHeader(pageID string) bool {
	if a == nil {
		return false
	}
	e, ok := a.findPageHeaderSlot(strings.TrimSpace(pageID))
	if !ok || e.Slot.Presentation != pluginapi.PresentationTSX {
		return false
	}
	sid := externalSlotKey(e.PluginID, e.Slot.ID)
	sessionID := ""
	if a.cfg.Manager != nil {
		sessionID = a.cfg.Manager.CurrentSessionID()
	}
	return a.mountTSXSlot(e, sid, uischema.SlotPageHeader, sessionID, a.resolveWindowID("", false), false, nil, true)
}

// IsLiveToolCard 报告目标工具调用卡片是否由支持原位事件推送的外部 TSX UISlotToolCard 承接。
func (a *ExternalUIAdapter) IsLiveToolCard(req stateplugins.ToolCardReq) bool {
	e, ok := a.matchToolCard(req.ToolName)
	return ok && e.Slot.Presentation == pluginapi.PresentationTSX && pluginapi.SupportsUISlotPresentation(e.Slot.Kind, pluginapi.PresentationTSX)
}

// SyncToolCard 将最新 ToolCardReq 上下文原位推送至已挂载或冷挂载在途的外部 TSX UISlotToolCard 表面（零重建）。
func (a *ExternalUIAdapter) SyncToolCard(req stateplugins.ToolCardReq) bool {
	e, ok := a.matchToolCard(req.ToolName)
	if !ok || e.Slot.Presentation != pluginapi.PresentationTSX {
		return false
	}
	sid := fmt.Sprintf("%s:%s", externalSlotKey(e.PluginID, e.Slot.ID), firstNonEmptyStr(req.CallID, req.SessionID, "card"))
	initCtx := buildToolCardContext(req)
	if a.cfg.Manager != nil {
		handled, _ := a.cfg.Manager.DispatchTSXToolCardUpdate(sid, initCtx)
		if handled {
			return true
		}
	}
	if ctrl := a.tsxHost.Load(); ctrl != nil {
		handled, _ := ctrl.UpdateToolCardContext(sid, initCtx)
		return handled
	}
	return false
}
