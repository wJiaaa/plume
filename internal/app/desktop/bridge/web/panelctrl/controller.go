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
	"plume/internal/app/state"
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
	notifier        UINotifier
	previewNotifier UINotifier

	// 跨线程并发状态（均以规范 poolSID / string 为键，严禁使用 UI 指针作为键）。
	inspectCancels  sync.Map // poolSID -> *inspectPollerEntry
	inspectCaptures sync.Map // poolSID -> *deskweb.InspectCapture
	inspectActive   sync.Map // poolSID -> bool
	primarySurfaces sync.Map // poolSID -> concrete surfaceID(string)

	// 以下字段严格归属 UI 主线程单所有权，仅在主线程访问。
	panelTabSessions   map[int]string
	userDismissedPanel map[string]bool
	userPinnedTab      map[string]bool
	lastPanelTabTitle  map[string]string
}

// New 构造原生浏览器与交互预览面板控制器，并自动向 *deskweb.Service 登记原生租约。
func New(deps Deps) *Controller {
	if deps.BrowserPanelKind == "" {
		deps.BrowserPanelKind = DefaultBrowserPanelKind
	}
	if deps.PreviewPanelKind == "" {
		deps.PreviewPanelKind = DefaultPreviewPanelKind
	}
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
func (c *Controller) BrowserLease() deskweb.Lease {
	gen := uint64(1)
	if c != nil {
		gen = max(uint64(1), c.browserGen.Load())
	}
	return deskweb.Lease{PluginID: deskweb.BrowserPluginID, InstanceGen: gen}
}

// PreviewLease 返回当前原生交互网页预览模块有效租约。
func (c *Controller) PreviewLease() deskweb.Lease {
	gen := uint64(1)
	if c != nil {
		gen = max(uint64(1), c.previewGen.Load())
	}
	return deskweb.Lease{PluginID: deskweb.PreviewPluginID, InstanceGen: gen}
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
		c.CancelAllInspectPollers()
		if svc != nil {
			svc.RevokeLease(c.BrowserLease())
		}
		c.NotifyLocal()
		return
	}
	nextGen := c.browserGen.Add(1)
	if svc != nil {
		svc.RegisterLease(deskweb.Lease{PluginID: deskweb.BrowserPluginID, InstanceGen: nextGen})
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
		svc.RegisterLease(deskweb.Lease{PluginID: deskweb.PreviewPluginID, InstanceGen: nextGen})
	}
	c.NotifyPreview()
}

// BrowserPanelKind 返回当前生效的浏览器面板类型标识。
func (c *Controller) BrowserPanelKind() state.PanelTabKind {
	if c == nil || c.deps.BrowserPanelKind == "" {
		return DefaultBrowserPanelKind
	}
	return c.deps.BrowserPanelKind
}

// PreviewPanelKind 返回当前生效的交互网页预览面板类型标识。
func (c *Controller) PreviewPanelKind() state.PanelTabKind {
	if c == nil || c.deps.PreviewPanelKind == "" {
		return DefaultPreviewPanelKind
	}
	return c.deps.PreviewPanelKind
}

// BrowserSurfaceID 返回指定面板标签 ID 对应的多实例浏览器表面标识（<kind>:<tabID>）。
func (c *Controller) BrowserSurfaceID(tabID int) string {
	base := string(c.BrowserPanelKind())
	if tabID > 0 {
		return fmt.Sprintf("%s:%d", base, tabID)
	}
	return base
}

// WatchLocal 订阅浏览器局部高频状态刷新（同帧 CAS 合并）。
func (c *Controller) WatchLocal(ctx *ui.Context, fn func()) func() {
	if c == nil {
		return func() {}
	}
	return c.notifier.Watch(ctx, fn)
}

// NotifyLocal 触发浏览器局部视图与顶栏内联标签同帧合并刷新。
func (c *Controller) NotifyLocal() {
	if c != nil {
		c.notifier.Notify()
	}
}

// WatchPreview 订阅交互网页预览局部刷新。
func (c *Controller) WatchPreview(ctx *ui.Context, fn func()) func() {
	if c == nil {
		return func() {}
	}
	return c.previewNotifier.Watch(ctx, fn)
}

// NotifyPreview 触发交互网页预览面板与卡片局部刷新。
func (c *Controller) NotifyPreview() {
	if c != nil {
		c.previewNotifier.Notify()
	}
}

// BindPanelTabSession 记录外层浏览器面板标签与工作区会话池的映射（须在 UI 主线程调用）。
func (c *Controller) BindPanelTabSession(panelTabID int, poolSID string) {
	if c == nil || panelTabID <= 0 {
		return
	}
	c.panelTabSessions[panelTabID] = strings.TrimSpace(poolSID)
}

// IsUserPinnedTab 返回用户在指定会话或表面多 Agent 期间是否手动切过标签（须在 UI 主线程调用）。
func (c *Controller) IsUserPinnedTab(key string) bool {
	return c != nil && c.userPinnedTab[strings.TrimSpace(key)]
}

// SetUserPinnedTab 标记或清除用户的手动锁定标签意图（须在 UI 主线程调用）。
func (c *Controller) SetUserPinnedTab(key string, pinned bool) {
	if c == nil {
		return
	}
	k := strings.TrimSpace(key)
	if pinned {
		c.userPinnedTab[k] = true
		return
	}
	delete(c.userPinnedTab, k)
}

// ClearUserDismissed 清除指定会话池本轮用户主动关闭面板的抑制标记（须在 UI 主线程调用）。
func (c *Controller) ClearUserDismissed(poolSID string) {
	if c != nil {
		delete(c.userDismissedPanel, strings.TrimSpace(poolSID))
	}
}

// MarkUserDismissed 记录指定会话池本轮用户主动收起或关闭面板的抑制态（须在 UI 主线程调用）。
func (c *Controller) MarkUserDismissed(poolSID string) {
	if c != nil {
		c.userDismissedPanel[strings.TrimSpace(poolSID)] = true
	}
}

// ShouldNotifyPanelTitleChanged 判断活跃标签标题是否发生真实变化，防高频重定向刷爆 TabMetaRev（须在 UI 主线程调用）。
func (c *Controller) ShouldNotifyPanelTitleChanged(scopeKey, title string) bool {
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
