// controller.go 定义原生浏览器与交互网页预览的统一面板控制器 Controller、租约管理、
// 模块热开关、局部刷新订阅与主线程独占面板投影映射（零互斥锁）。
package panelctrl

import (
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/egoist/mygo/ui"

	deskweb "plume/internal/app/desktop/bridge/web"
	webpage "plume/internal/app/desktop/bridge/web/page"
	webprev "plume/internal/app/desktop/bridge/web/preview"
	statewf "plume/internal/app/state/workflow"
)

// Controller 统一管理原生内置浏览器与交互网页预览的面板投影状态、局部刷新通知、
// 元素检视轮询表与直接宿主操作，内部全部跨线程状态使用 atomic / sync.Map，严禁持有互斥锁。
type Controller struct {
	deps            Deps
	svc             atomic.Pointer[deskweb.Service]
	closing         atomic.Bool
	browserEnabled  atomic.Bool
	previewEnabled  atomic.Bool
	browserGen      atomic.Uint64
	previewGen      atomic.Uint64
	notifier        uiNotifier
	previewNotifier uiNotifier
	pageTheme       atomic.Pointer[deskweb.PageTheme] // 网页当前跟随的配色
	hoveredPage     atomic.Pointer[string]            // 指针所在网页的编号

	// 跨线程并发状态（均以规范 poolSID / string 为键，严禁使用 UI 指针作为键）。
	inspectCancels  sync.Map // poolSID -> *inspectPollerEntry
	inspectCaptures sync.Map // poolSID -> *deskweb.InspectCapture
	inspectActive   sync.Map // poolSID -> bool
	primarySurfaces sync.Map // poolSID -> concrete surfaceID(string)

	// 以下字段严格归属 UI 主线程单所有权，仅在主线程访问。
	panelTabSessions   map[int]string
	userDismissedPanel map[string]bool
	userPinnedTab      map[string]bool // concrete surfID -> pinned
	lastPanelTabTitle  map[string]string
}

// New 构造原生浏览器与交互预览面板控制器，并自动向 *deskweb.Service 登记原生租约。
func New(deps Deps) *Controller {
	c := &Controller{
		deps:               deps,
		panelTabSessions:   map[int]string{},
		userDismissedPanel: map[string]bool{},
		userPinnedTab:      map[string]bool{},
		lastPanelTabTitle:  map[string]string{},
	}
	c.browserEnabled.Store(true)
	c.previewEnabled.Store(true)
	c.browserGen.Store(1)
	c.previewGen.Store(1)
	if deps.Service != nil {
		c.BindService(deps.Service)
	}
	return c
}

// BindService 将 *deskweb.Service 绑定到控制器并登记当前原生浏览器与预览租约。
func (c *Controller) BindService(svc *deskweb.Service) {
	if c == nil || c.closing.Load() {
		return
	}
	c.svc.Store(svc)
	if svc == nil {
		return
	}
	if c.browserEnabled.Load() {
		svc.RegisterLease(c.BrowserLease())
	}
	if c.previewEnabled.Load() {
		svc.RegisterLease(c.PreviewLease())
	}
}

// Service 返回当前已绑定的 *deskweb.Service。
func (c *Controller) Service() *deskweb.Service {
	if c == nil {
		return nil
	}
	return c.svc.Load()
}

// BrowserLease 返回当前原生浏览器模块有效租约。
func (c *Controller) BrowserLease() webpage.Lease {
	gen := uint64(1)
	if c != nil {
		gen = max(uint64(1), c.browserGen.Load())
	}
	return webpage.Lease{PluginID: webpage.BrowserPluginID, InstanceGen: gen}
}

// PreviewLease 返回当前原生交互网页预览模块有效租约。
func (c *Controller) PreviewLease() webpage.Lease {
	gen := uint64(1)
	if c != nil {
		gen = max(uint64(1), c.previewGen.Load())
	}
	return webpage.Lease{PluginID: webprev.PreviewPluginID, InstanceGen: gen}
}

// BrowserEnabled 报告原生内置浏览器模块当前是否处于启用态。
func (c *Controller) BrowserEnabled() bool { return c != nil && c.browserEnabled.Load() }

// PreviewEnabled 报告原生交互网页预览模块当前是否处于启用态。
func (c *Controller) PreviewEnabled() bool { return c != nil && c.previewEnabled.Load() }

// SetBrowserEnabled 热切换内置浏览器模块启停态：停用时撤销租约并停止检视，重启用时递增租约代际。
func (c *Controller) SetBrowserEnabled(enabled bool) {
	if c == nil || c.browserEnabled.Swap(enabled) == enabled {
		return
	}
	svc := c.Service()
	if !enabled {
		c.cancelAllInspectPollers()
		if svc != nil {
			svc.RevokeLease(c.BrowserLease())
		}
		c.NotifyLocal()
		return
	}
	nextGen := c.browserGen.Add(1)
	if svc != nil {
		svc.RegisterLease(webpage.Lease{PluginID: webpage.BrowserPluginID, InstanceGen: nextGen})
	}
	c.NotifyLocal()
}

// SetPreviewEnabled 热切换交互网页预览模块启停态：停用时撤销预览租约，重启用时递增代际。
func (c *Controller) SetPreviewEnabled(enabled bool) {
	if c == nil || c.previewEnabled.Swap(enabled) == enabled {
		return
	}
	svc := c.Service()
	if !enabled {
		if svc != nil {
			svc.RevokeLease(c.PreviewLease())
		}
		c.NotifyPreview()
		return
	}
	nextGen := c.previewGen.Add(1)
	if svc != nil {
		svc.RegisterLease(webpage.Lease{PluginID: webprev.PreviewPluginID, InstanceGen: nextGen})
	}
	c.NotifyPreview()
}

// BrowserSurfaceID 返回指定面板标签 ID 对应的多实例浏览器表面标识（browser:<tabID>）。
func (c *Controller) BrowserSurfaceID(tabID int) string {
	return panelSurfaceID(statewf.PanelBrowser, tabID)
}

// PreviewSurfaceID 返回指定面板标签 ID 对应的多实例交互网页预览表面标识（web-preview:<tabID>）。
func (c *Controller) PreviewSurfaceID(tabID int) string {
	return panelSurfaceID(statewf.PanelWebPreview, tabID)
}

func panelSurfaceID(kind statewf.PanelTabKind, tabID int) string {
	base := string(kind)
	if tabID > 0 {
		return fmt.Sprintf("%s:%d", base, tabID)
	}
	return base
}

// ParseBrowserTabID 从具体浏览器表面 ID（browser:<tabID>）解析面板标签 ID，不匹配时返回 0。
func ParseBrowserTabID(surfaceID string) int {
	if !isConcreteSurface(string(statewf.PanelBrowser), surfaceID) {
		return 0
	}
	return parsePanelTabIDFromSurface(surfaceID)
}

// ResolvePrimarySurfaceID 线程安全地返回指定会话池关联的具体浏览器表面 ID（无记录时回退 "browser"）。
func (c *Controller) ResolvePrimarySurfaceID(poolSID string) string {
	if c == nil {
		return string(statewf.PanelBrowser)
	}
	// 仅在调用方给出显式 SID 时查询线程安全的 BrowserManager，避免后台协程回落读取主线程 activeSessionID。
	return c.resolveSurfaceID(c.canonicalPoolKey(poolSID), "")
}

func (c *Controller) canonicalPoolKey(raw string) string {
	sid := strings.TrimSpace(raw)
	if sid == "" {
		return ""
	}
	if svc := c.Service(); svc != nil && svc.BrowserManager() != nil {
		poolSID, _ := svc.BrowserManager().ResolveActor(sid, "", "")
		return strings.TrimSpace(poolSID)
	}
	return sid
}

// WatchLocal 订阅浏览器局部高频状态刷新（同帧 CAS 合并）。
func (c *Controller) WatchLocal(ctx *ui.Context, fn func()) func() {
	if c == nil {
		return func() {}
	}
	return c.notifier.watch(ctx, fn)
}

// NotifyLocal 触发浏览器局部视图与顶栏内联标签同帧合并刷新。
func (c *Controller) NotifyLocal() {
	if c != nil {
		c.notifier.notify()
	}
}

// WatchPreview 订阅交互网页预览局部刷新。
func (c *Controller) WatchPreview(ctx *ui.Context, fn func()) func() {
	if c == nil {
		return func() {}
	}
	return c.previewNotifier.watch(ctx, fn)
}

// NotifyPreview 触发交互网页预览面板与卡片局部刷新。
func (c *Controller) NotifyPreview() {
	if c != nil {
		c.previewNotifier.notify()
	}
}

// BindPanelTabSession 记录外层浏览器面板标签与工作区会话池的映射，并同步主表面索引（须在 UI 主线程调用）。
func (c *Controller) BindPanelTabSession(panelTabID int, poolSID string) {
	if c == nil || panelTabID <= 0 {
		return
	}
	sid := strings.TrimSpace(poolSID)
	c.panelTabSessions[panelTabID] = sid
	c.rememberPrimarySurface(c.canonicalPoolKey(sid), c.BrowserSurfaceID(panelTabID))
}

// IsUserPinnedTab 返回用户在指定浏览器表面 surfID 上多 Agent 期间是否手动切过标签（须在 UI 主线程调用）。
func (c *Controller) IsUserPinnedTab(surfID string) bool {
	k := strings.TrimSpace(surfID)
	return c != nil && k != "" && c.userPinnedTab[k]
}

// SetUserPinnedTab 按单一键 surfID 标记或清除用户的手动锁定标签意图（须在 UI 主线程调用）。
func (c *Controller) SetUserPinnedTab(surfID string, pinned bool) {
	if c == nil {
		return
	}
	k := strings.TrimSpace(surfID)
	if k == "" {
		return
	}
	if pinned {
		c.userPinnedTab[k] = true
		return
	}
	delete(c.userPinnedTab, k)
}

func (c *Controller) clearUserDismissed(poolSID string) {
	if c != nil {
		delete(c.userDismissedPanel, strings.TrimSpace(poolSID))
	}
}

func (c *Controller) markUserDismissed(poolSID string) {
	if c != nil {
		c.userDismissedPanel[strings.TrimSpace(poolSID)] = true
	}
}

func (c *Controller) shouldNotifyPanelTitleChanged(scopeKey, title string) bool {
	if c == nil {
		return true
	}
	key := strings.TrimSpace(scopeKey)
	trimmed := strings.TrimSpace(title)
	if prev, seen := c.lastPanelTabTitle[key]; seen && prev == trimmed {
		return false
	}
	c.lastPanelTabTitle[key] = trimmed
	return true
}

func (c *Controller) resolvePoolSID(sessionID string) string {
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		sid = c.activeSessionID()
	}
	if svc := c.Service(); svc != nil && svc.BrowserManager() != nil && sid != "" {
		poolSID, _ := svc.BrowserManager().ResolveActor(sid, "", "")
		return poolSID
	}
	return sid
}

func (c *Controller) activeSessionID() string {
	if c != nil && c.deps.ActiveSessionID != nil {
		return strings.TrimSpace(c.deps.ActiveSessionID())
	}
	return ""
}

func (c *Controller) dataDir() string {
	if svc := c.Service(); svc != nil && svc.BrowserSettings() != nil {
		if p := svc.BrowserSettings().Path(); p != "" {
			// plugins-data/plume.browser/browser.json 向上三级即 dataDir。
			return filepath.Dir(filepath.Dir(filepath.Dir(p)))
		}
	}
	return ""
}

func (c *Controller) runUI(fn func()) {
	if fn == nil {
		return
	}
	if c != nil && c.deps.PostUI != nil {
		c.deps.PostUI(fn)
		return
	}
	fn()
}
