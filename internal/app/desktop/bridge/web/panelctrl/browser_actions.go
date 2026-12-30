// browser_actions.go 实现原生浏览器面板的直接宿主控制动作（Omnibox 打开、前后退/重载/停止、
// 静音切换、视口更新、DevTools 开关、崩溃恢复、安全提示交互与表面可见态休眠上报），零 UI RPC。
package panelctrl

import (
	"context"
	"errors"
	"log"
	"strings"
	"time"

	deskweb "plume/internal/app/desktop/bridge/web"
	webpage "plume/internal/app/desktop/bridge/web/page"
	"plume/internal/app/state/kit/browserdata"
)

const verificationTabOpenTimeout = 12 * time.Second

// OpenURL 按 2bA 单轨设置解析地址栏输入并直接经 BrowserManager 打开或切换页面（用户发起）。
func (c *Controller) OpenURL(ctx context.Context, sessionID, surfaceID, rawInput, cwd string, newTab bool) (deskweb.TabInfo, error) {
	svc := c.Service()
	if svc == nil || svc.BrowserManager() == nil {
		return deskweb.TabInfo{}, webpage.ErrDriverUnavailable
	}
	if !c.BrowserEnabled() {
		return deskweb.TabInfo{}, errors.New("browser: native browser module disabled")
	}
	resolvedURL, err := browserdata.ResolveOmniboxInput(svc.BrowserSettings().Get(), rawInput, func(u string) error {
		_, _, sErr := webpage.ValidateOpenURLScheme(u)
		return sErr
	})
	if err != nil {
		return deskweb.TabInfo{}, err
	}
	poolSID := c.resolvePoolSID(sessionID)
	effCWD := strings.TrimSpace(cwd)
	if effCWD == "" && c.deps.ResolveSessionCWD != nil {
		effCWD = c.deps.ResolveSessionCWD(poolSID)
	}
	target, err := webpage.ResolveTarget(resolvedURL, webpage.PolicyOptions{CWD: effCWD, DataDir: c.dataDir()})
	if err != nil {
		return deskweb.TabInfo{}, err
	}
	mgr := svc.BrowserManager()
	if target.Kind == webpage.TargetLocalHTML {
		mgr.ApproveFile(poolSID, target.LocalPath)
	} else if _, canonicalOrigin, host, ok := webpage.NormalizeOrigin(target.URL); ok && !browserdata.IsCloudMetadataHost(host) {
		mgr.ApproveOrigin(poolSID, canonicalOrigin)
	}
	surf := c.resolveSurfaceID(poolSID, surfaceID)
	info, _, err := mgr.OpenTabWithLease(ctx, c.BrowserLease(), poolSID, surf, target, newTab, false)
	if err != nil {
		return deskweb.TabInfo{}, err
	}
	c.NotifyLocal()
	return info, nil
}

// NavigateAction 执行用户触发的页面导航控制（back / forward / reload / stop），休眠标签自动唤醒后导航。
func (c *Controller) NavigateAction(ctx context.Context, sessionID, tabID, action string) error {
	svc := c.Service()
	if svc == nil || svc.BrowserManager() == nil {
		return webpage.ErrDriverUnavailable
	}
	poolSID := c.resolvePoolSID(sessionID)
	mgr := svc.BrowserManager()
	act := strings.ToLower(strings.TrimSpace(action))
	if _, handle, _, ok := mgr.TryResolveHandle(poolSID, tabID); ok && handle != nil {
		if dispatchNonBlockingNav(handle, act) {
			c.NotifyLocal()
			return nil
		}
	}
	if act == "stop" {
		return nil
	}
	if err := mgr.BindDormantTabLease(poolSID, tabID, c.BrowserLease(), c.resolveSurfaceID(poolSID, "")); err != nil {
		return err
	}
	_, _, err := mgr.UserNavigate(ctx, poolSID, tabID, act)
	if err == nil {
		c.NotifyLocal()
	}
	return err
}

func dispatchNonBlockingNav(handle deskweb.BrowserPageHandle, act string) bool {
	switch act {
	case "back":
		if p, ok := handle.(interface{ GoBackNonBlocking() }); ok && p != nil {
			p.GoBackNonBlocking()
			return true
		}
	case "forward":
		if p, ok := handle.(interface{ GoForwardNonBlocking() }); ok && p != nil {
			p.GoForwardNonBlocking()
			return true
		}
	case "reload":
		if p, ok := handle.(interface{ ReloadNonBlocking() }); ok && p != nil {
			p.ReloadNonBlocking()
			return true
		}
	case "stop":
		if p, ok := handle.(interface{ StopLoadingNonBlocking() }); ok && p != nil {
			p.StopLoadingNonBlocking()
			return true
		}
	}
	return false
}

func (c *Controller) toggleMute(sessionID, tabID string) bool {
	svc := c.Service()
	if svc == nil || svc.BrowserManager() == nil {
		return false
	}
	muted := svc.BrowserManager().ToggleTabAudioMute(c.resolvePoolSID(sessionID), tabID)
	c.NotifyLocal()
	return muted
}

// UpdateViewport 更新指定标签页的视口预设与缩放倍率（用户发起）。
func (c *Controller) UpdateViewport(ctx context.Context, sessionID, tabID string, vp deskweb.ViewportSpec) (deskweb.TabInfo, error) {
	svc := c.Service()
	if svc == nil || svc.BrowserManager() == nil {
		return deskweb.TabInfo{}, webpage.ErrDriverUnavailable
	}
	poolSID := c.resolvePoolSID(sessionID)
	info, err := svc.BrowserManager().UpdateViewport(ctx, poolSID, tabID, vp, false)
	if err == nil {
		c.NotifyLocal()
	}
	return info, err
}

// ToggleDevTools 打开或关闭指定标签页的原生 WebView 开发者工具。
func (c *Controller) ToggleDevTools(sessionID, tabID string) bool {
	svc := c.Service()
	if svc == nil || svc.BrowserManager() == nil {
		return false
	}
	handle, _ := svc.BrowserManager().ResolveControlHandle(c.resolvePoolSID(sessionID), tabID)
	if dt, ok := handle.(interface{ ToggleDevTools() }); ok && dt != nil {
		c.runUI(func() { dt.ToggleDevTools() })
		return true
	}
	return false
}

// RecoverCrash 恢复指定标签页已崩溃的渲染进程。
func (c *Controller) RecoverCrash(sessionID, tabID string) bool {
	svc := c.Service()
	if svc == nil || svc.BrowserManager() == nil {
		return false
	}
	handle, _ := svc.BrowserManager().ResolveControlHandle(c.resolvePoolSID(sessionID), tabID)
	if cp, ok := handle.(interface{ RecoverCrash() }); ok && cp != nil {
		c.runUI(func() { cp.RecoverCrash() })
		c.NotifyLocal()
		return true
	}
	return false
}

// CaptureBrowserTabScreenshot 在后台异步抓取指定浏览器标签页的 PNG 截图（用户发起，不受 Agent 锁阻断）。
func (c *Controller) CaptureBrowserTabScreenshot(ctx context.Context, sessionID, tabID string) (deskweb.ScreenshotResult, error) {
	svc := c.Service()
	if svc == nil || svc.BrowserManager() == nil {
		return deskweb.ScreenshotResult{}, webpage.ErrDriverUnavailable
	}
	poolSID := c.canonicalPoolKey(sessionID)
	handle, _ := svc.BrowserManager().ResolveControlHandle(poolSID, strings.TrimSpace(tabID))
	if handle == nil {
		return deskweb.ScreenshotResult{}, deskweb.ErrTabNotFound
	}
	return handle.Screenshot(ctx)
}

// SecurityPromptPage 返回指定标签页的安全提示控制接口（证书信任、HTTP 认证与设备权限）。
func (c *Controller) SecurityPromptPage(sessionID, tabID string) deskweb.SecurityPromptPage {
	svc := c.Service()
	if svc == nil || svc.BrowserManager() == nil || strings.TrimSpace(tabID) == "" {
		return nil
	}
	_, handle, _, ok := svc.BrowserManager().TryResolveHandle(c.resolvePoolSID(sessionID), strings.TrimSpace(tabID))
	if !ok || handle == nil {
		return nil
	}
	sp, _ := handle.(deskweb.SecurityPromptPage)
	return sp
}

// SetSurfaceVisible 上报浏览器面板表面可见态变化，驱动 5 槽后台休眠、媒体静音/恢复与用户收起抑制。
func (c *Controller) SetSurfaceVisible(sessionID, surfaceID string, panelTabID int, shown bool) {
	svc := c.Service()
	if c == nil || svc == nil || svc.BrowserManager() == nil {
		return
	}
	poolSID := c.resolvePoolSID(sessionID)
	surfID := strings.TrimSpace(surfaceID)
	mgr := svc.BrowserManager()
	if surfID != "" {
		mgr.SetSurfaceVisible(poolSID, surfID, shown)
	}
	if shown {
		if surfID != "" {
			c.rememberPrimarySurface(poolSID, surfID)
			mgr.RestoreSurfaceMediaMute(poolSID, surfID)
		} else {
			mgr.RestoreSessionMediaMute(poolSID)
		}
		return
	}
	if c.deps.PanelCtrl != nil && !c.deps.PanelCtrl.IsPanelOpen() && len(mgr.ActiveAgentSessions(poolSID)) > 0 {
		c.markUserDismissed(poolSID)
	}
	if surfID != "" {
		mgr.SilenceSurfaceMedia(poolSID, surfID)
	}
	if alt := findOtherVisibleBrowserSurface(c.activeSessionID(), c.deps.PanelCtrl, c, poolSID, panelTabID); alt != "" {
		c.rememberPrimarySurface(poolSID, alt)
		return
	}
	mgr.SilenceSessionMedia(poolSID)
}

// OpenVerificationTab 在主线程揭示目标浏览器面板并确定权威租约与表面后，于后台协程打开人机验证页。
func (c *Controller) OpenVerificationTab(sessionID string, target webpage.ResolvedTarget) {
	if c == nil || c.closing.Load() || !c.BrowserEnabled() || target.Kind != webpage.TargetHTTP {
		return
	}
	svc := c.Service()
	if svc == nil || svc.BrowserManager() == nil {
		return
	}
	poolSID := c.resolvePoolSID(sessionID)
	c.RevealBrowserPanelPolite(poolSID)
	surf := ""
	if tabID := c.findLiveBrowserTabIDForSession(poolSID); tabID > 0 {
		surf = c.BrowserSurfaceID(tabID)
	}
	surf = c.resolveSurfaceID(poolSID, surf)
	lease := c.BrowserLease()
	svc.RegisterLease(lease)
	mgr := svc.BrowserManager()
	baseCtx := context.Background()
	if c.deps.LifeCtx != nil {
		if lc := c.deps.LifeCtx(); lc != nil {
			baseCtx = lc
		}
	}
	run := func() {
		ctx, cancel := context.WithTimeout(baseCtx, verificationTabOpenTimeout)
		defer cancel()
		if _, _, err := mgr.OpenTabWithLease(ctx, lease, poolSID, surf, target, true, false); err != nil {
			log.Printf("browser: verification tab failed: %T", err)
			return
		}
		c.NotifyLocal()
	}
	if c.deps.Spawn != nil {
		c.deps.Spawn(run)
		return
	}
	go run()
}
