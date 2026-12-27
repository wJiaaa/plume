// browser_ops.go 实现 webhost.WebHost 浏览器侧（CapBrowser）全部 7 项能力操作：
// BrowserOpen、BrowserAct、BrowserTabs、BrowserViewport、BrowserScreenshot、BrowserSettings 与 BrowserLinkRoute。
package web

import (
	"cmp"
	"context"
	"errors"
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	deskweb "plume/internal/app/desktop/bridge/web"
	"plume/internal/app/state/extensions/browserdata"
	webbrowser "plume/internal/plugin/builtin/web/browser"
	"plume/internal/plugin/runtime/capext/webhost"
)

func (h *Host) resolveBrowserSession(ctx context.Context, mgr *deskweb.BrowserManager, tabID string) string {
	return mgr.ResolveSessionForTab(h.activeSessionID(webhost.WebSessionIDFromContext(ctx)), tabID)
}

// BrowserOpen 打开或复用受控浏览器标签页并按需等待页面落稳与校验跨源跳转。
func (h *Host) BrowserOpen(
	ctx context.Context,
	lease webhost.WebLease,
	req pluginapi.WebBrowserOpenRequest,
) (pluginapi.WebBrowserOpenResponse, error) {
	svc := h.EnsureService()
	if svc == nil {
		return pluginapi.WebBrowserOpenResponse{}, webhost.ErrWebHostClosed
	}
	sid := h.activeSessionID(cmp.Or(req.SessionID, webhost.WebSessionIDFromContext(ctx)))
	mgr := svc.BrowserManager()
	poolSID, actor := mgr.ResolveActor(sid, req.AgentID, req.AgentLabel)
	target, err := deskweb.ResolveTarget(req.URL, deskweb.PolicyOptions{
		CWD:     h.ResolveSessionCWD(poolSID),
		DataDir: h.dataDir(),
	})
	if err != nil {
		return pluginapi.WebBrowserOpenResponse{}, MapWebHostErr(err)
	}
	if target.Kind == deskweb.TargetLocalHTML {
		mgr.ApproveFile(poolSID, target.LocalPath)
	} else {
		mgr.ApproveOrigin(poolSID, target.URL)
	}
	panelSurfID := h.resolveBrowserSurface(lease.PluginID, poolSID, req.SurfaceID)
	if req.FromAgent {
		h.StopBrowserInspectForAgent(mgr, poolSID)
		mgr.MarkTurnUsingBrowser(poolSID)
	}
	prep, err := mgr.PrepareOpenTabForActor(ToDeskWebLease(lease), poolSID, panelSurfID, actor, target, req.NewTab, req.FromAgent)
	if err != nil {
		return pluginapi.WebBrowserOpenResponse{}, MapWebHostErr(err)
	}
	keepThinking := false
	if req.FromAgent {
		releaseGate, gErr := mgr.AcquireTabOp(ctx, poolSID, prep.Info.ID, actor, "打开页面", 1, 1, true)
		if gErr != nil {
			return pluginapi.WebBrowserOpenResponse{}, MapWebHostErr(gErr)
		}
		defer releaseGate()
		defer func() {
			if keepThinking {
				mgr.SetTabAgentThinking(poolSID, prep.Info.ID, actor)
			} else {
				mgr.ReleaseTabAgentLock(poolSID, prep.Info.ID, actor.ID, "open_done")
			}
		}()
		if h.deps.RT != nil {
			h.deps.RT.PostUI(func() { h.RevealBrowserPanelPolite(poolSID) })
		}
	}
	info, handle, err := mgr.CompleteOpenTab(ctx, prep)
	if err != nil {
		return pluginapi.WebBrowserOpenResponse{}, MapWebHostErr(err)
	}
	if req.Viewport != nil {
		info, err = mgr.UpdateViewportForActor(ctx, poolSID, actor, info.ID, toDeskViewport(*req.Viewport), req.FromAgent)
		if err != nil {
			return pluginapi.WebBrowserOpenResponse{}, MapWebHostErr(err)
		}
	}
	snap, err := mgr.WaitStable(ctx, handle, WebWaitStableLimit)
	if !req.FromAgent {
		return toAPIBrowserOpenResp(info, handle, snap), nil
	}
	if err != nil && !errors.Is(err, context.DeadlineExceeded) {
		return pluginapi.WebBrowserOpenResponse{}, MapWebHostErr(err)
	}
	landedURL := cmp.Or(strings.TrimSpace(snap.URL), strings.TrimSpace(handle.URL()), info.URL)
	if target.Kind == deskweb.TargetHTTP && landedURL != "" {
		allowed, reason := deskweb.CheckAgentNavigation(target.URL, landedURL, func(origin string) bool {
			return mgr.IsOriginApproved(poolSID, origin)
		})
		if !allowed {
			tab := ToAPIBrowserTab(info, handle)
			tab.URL = landedURL
			tab.Title = cmp.Or(strings.TrimSpace(snap.Title), tab.Title)
			return pluginapi.WebBrowserOpenResponse{Tab: tab, Denied: true, DenyReason: reason}, nil
		}
	}
	out := toAPIBrowserOpenResp(info, handle, snap)
	if out.Tab.LastPopupLogin != nil {
		mgr.ClearPopupLoginResult(poolSID, info.ID)
	}
	keepThinking = out.Wall == nil
	return out, nil
}

// BrowserAct 在受控浏览器标签页上执行单步读取、用户导航或 Agent 批量交互动作。
func (h *Host) BrowserAct(
	ctx context.Context,
	lease webhost.WebLease,
	req pluginapi.WebBrowserActRequest,
) (pluginapi.WebBrowserActResponse, error) {
	svc := h.EnsureService()
	if svc == nil {
		return pluginapi.WebBrowserActResponse{}, webhost.ErrWebHostClosed
	}
	mgr := svc.BrowserManager()
	sid := h.resolveBrowserSession(ctx, mgr, req.TabID)
	poolSID, actor := mgr.ResolveActor(sid, req.AgentID, req.AgentLabel)
	panelSurfID := h.PanelSurfaceID(cmp.Or(lease.PluginID, webbrowser.PluginID), webbrowser.PanelSlotID)
	targetInfo, ok := mgr.ResolveTargetTabForActor(poolSID, actor, req.TabID, !req.UserInitiated)
	if !ok {
		return pluginapi.WebBrowserActResponse{}, MapWebHostErr(deskweb.ErrTabNotFound)
	}
	if req.UserInitiated {
		if err := mgr.BindDormantTabLease(poolSID, targetInfo.ID, ToDeskWebLease(lease), panelSurfID); err != nil {
			return pluginapi.WebBrowserActResponse{}, MapWebHostErr(err)
		}
		info, handle, err := mgr.UserNavigate(ctx, poolSID, targetInfo.ID, req.Action)
		if err != nil {
			return pluginapi.WebBrowserActResponse{}, MapWebHostErr(err)
		}
		return pluginapi.WebBrowserActResponse{
			TabID:          info.ID,
			URL:            cmp.Or(handle.URL(), info.URL),
			Title:          cmp.Or(handle.Title(), info.Title),
			Action:         req.Action,
			OK:             true,
			CompletedSteps: 1,
			TotalSteps:     1,
		}, nil
	}
	// 休眠标签在唤醒并创建 WebView 之前先按持久化目标做页面审批预检，避免未获批页面因 Agent 操作提前发出网络请求。
	if !targetInfo.Loaded {
		if siteKey, approved := mgr.CheckPageApproved(poolSID, targetInfo.URL, targetInfo.LocalPath); !approved {
			msg, respURL := formatUnapprovedBrowserPageMessage(siteKey, targetInfo.URL, targetInfo.LocalPath)
			return pluginapi.WebBrowserActResponse{
				TabID:   targetInfo.ID,
				URL:     respURL,
				Title:   targetInfo.Title,
				Action:  req.Action,
				Denied:  true,
				Message: msg,
			}, nil
		}
	}
	if err := mgr.BindDormantTabLease(poolSID, targetInfo.ID, ToDeskWebLease(lease), panelSurfID); err != nil {
		return pluginapi.WebBrowserActResponse{}, MapWebHostErr(err)
	}
	isSingleRead := len(req.Steps) == 0 && req.Action == "read"
	info, handle, err := mgr.ResolveHandleForActor(ctx, poolSID, actor, targetInfo.ID, !isSingleRead)
	if err != nil {
		return pluginapi.WebBrowserActResponse{}, MapWebHostErr(err)
	}
	curURL := cmp.Or(strings.TrimSpace(handle.URL()), info.URL)
	if siteKey, ok := mgr.CheckPageApproved(poolSID, curURL, info.LocalPath); !ok {
		msg, respURL := formatUnapprovedBrowserPageMessage(siteKey, curURL, info.LocalPath)
		return pluginapi.WebBrowserActResponse{
			TabID:   info.ID,
			URL:     respURL,
			Title:   cmp.Or(handle.Title(), info.Title),
			Action:  req.Action,
			Denied:  true,
			Message: msg,
		}, nil
	}
	if isSingleRead {
		releaseGate, gErr := mgr.AcquireTabOp(ctx, poolSID, info.ID, actor, "读取页面", 1, 1, false)
		if gErr != nil {
			return pluginapi.WebBrowserActResponse{}, MapWebHostErr(gErr)
		}
		defer releaseGate()
		snap, rErr := handle.ReadSnapshot(ctx, deskweb.PageReadRequest{
			Selector: req.Selector,
			Offset:   req.Offset,
			MaxChars: req.MaxChars,
		})
		if rErr != nil {
			return pluginapi.WebBrowserActResponse{}, MapWebHostErr(rErr)
		}
		page := toAPIBrowserOpenResp(info, handle, snap)
		if page.Tab.LastPopupLogin != nil {
			mgr.ClearPopupLoginResult(poolSID, info.ID)
		}
		return pluginapi.WebBrowserActResponse{
			TabID:   info.ID,
			URL:     page.Tab.URL,
			Title:   page.Tab.Title,
			Action:  "read",
			OK:      true,
			Dialogs: page.Dialogs,
			Page:    &page,
		}, nil
	}
	steps := []pluginapi.WebBrowserActRequest{req}
	if len(req.Steps) > 0 {
		steps = req.Steps
	}
	h.StopBrowserInspectForAgent(mgr, poolSID)
	mgr.MarkTurnUsingBrowser(poolSID)
	firstLbl := browserdata.DescribeActLabel(toDeskActRequest(steps[0]))
	releaseGate, err := mgr.AcquireTabOp(ctx, poolSID, info.ID, actor, firstLbl, 1, len(steps), true)
	if err != nil {
		return pluginapi.WebBrowserActResponse{}, MapWebHostErr(err)
	}
	defer releaseGate()
	keepThinking := false
	defer func() {
		if keepThinking {
			mgr.SetTabAgentThinking(poolSID, info.ID, actor)
		} else {
			mgr.ReleaseTabAgentLock(poolSID, info.ID, actor.ID, "act_done")
		}
	}()
	if h.deps.RT != nil {
		h.deps.RT.PostUI(func() { h.RevealBrowserPanelPolite(poolSID) })
	}
	resp, completedAll, stepErr := RunBrowserActSteps(ctx, mgr, poolSID, actor, info, handle, steps)
	if stepErr != nil {
		return pluginapi.WebBrowserActResponse{}, MapWebHostErr(stepErr)
	}
	if !completedAll {
		return resp, nil
	}
	if req.Read {
		snap, rErr := handle.ReadSnapshot(ctx, deskweb.PageReadRequest{
			Selector: req.Selector,
			Offset:   req.Offset,
			MaxChars: req.MaxChars,
		})
		if rErr == nil {
			page := toAPIBrowserOpenResp(info, handle, snap)
			if page.Tab.LastPopupLogin != nil {
				mgr.ClearPopupLoginResult(poolSID, info.ID)
			}
			resp.Page = &page
			keepThinking = page.Wall == nil
			return resp, nil
		}
	}
	keepThinking = true
	return resp, nil
}

// BrowserTabs 列出、新建、切换、关闭或清空会话池内的受控浏览器标签页。
func (h *Host) BrowserTabs(
	ctx context.Context,
	lease webhost.WebLease,
	req pluginapi.WebBrowserTabsRequest,
) (pluginapi.WebBrowserTabsResponse, error) {
	svc := h.EnsureService()
	if svc == nil {
		return pluginapi.WebBrowserTabsResponse{}, webhost.ErrWebHostClosed
	}
	mgr := svc.BrowserManager()
	sid := h.activeSessionID(cmp.Or(req.SessionID, webhost.WebSessionIDFromContext(ctx)))
	poolSID, actor := mgr.ResolveActor(sid, req.AgentID, req.AgentLabel)
	baseKind := h.PanelSurfaceID(cmp.Or(lease.PluginID, webbrowser.PluginID), webbrowser.PanelSlotID)
	reqSurf := strings.TrimSpace(req.SurfaceID)
	filterSurf := ""
	if strings.HasPrefix(reqSurf, baseKind+":") {
		filterSurf = reqSurf
	}
	var closedID string
	switch req.Op {
	case "new":
		home := svc.BrowserSettings().Get().SearchURL("")
		if !pluginapi.IsSafeHTTPURL(home) {
			home = "https://www.bing.com"
		}
		target, err := deskweb.ResolveTarget(home, deskweb.PolicyOptions{DataDir: h.dataDir()})
		if err != nil {
			return pluginapi.WebBrowserTabsResponse{}, MapWebHostErr(err)
		}
		mgr.ApproveOrigin(poolSID, target.URL)
		panelSurfID := h.resolveBrowserSurface(lease.PluginID, poolSID, req.SurfaceID)
		if _, _, err := mgr.OpenTabWithLease(ctx, ToDeskWebLease(lease), poolSID, panelSurfID, target, true, req.FromAgent); err != nil {
			return pluginapi.WebBrowserTabsResponse{}, MapWebHostErr(err)
		}
	case "switch":
		if _, err := mgr.SwitchTabForActor(poolSID, actor, req.TabID, req.FromAgent); err != nil {
			return pluginapi.WebBrowserTabsResponse{}, MapWebHostErr(err)
		}
	case "close":
		if err := mgr.CloseTab(poolSID, req.TabID); err != nil {
			return pluginapi.WebBrowserTabsResponse{}, MapWebHostErr(err)
		}
		closedID = req.TabID
		h.CancelInspectPoller(poolSID)
	case "clear_session":
		h.CancelInspectPoller(sid)
		mgr.OnSessionDeleted(sid)
	}
	var rawTabs []deskweb.TabInfo
	if filterSurf != "" {
		rawTabs = mgr.ListTabsForSurface(poolSID, filterSurf)
	} else {
		rawTabs = mgr.ListTabs(poolSID)
	}
	tabs := make([]pluginapi.BrowserTabView, 0, len(rawTabs))
	var active *pluginapi.BrowserTabView
	for _, info := range rawTabs {
		tv := ToAPIBrowserTab(info, mgr.HandleByID(poolSID, info.ID))
		tabs = append(tabs, tv)
		if (req.FromAgent && tv.ActiveForAgent) || (!req.FromAgent && tv.ActiveForUser) {
			cp := tv
			active = &cp
		}
	}
	if active == nil && len(tabs) > 0 {
		cp := tabs[0]
		active = &cp
	}
	return pluginapi.WebBrowserTabsResponse{
		Tabs:      tabs,
		ActiveTab: active,
		ClosedID:  closedID,
		MaxTabs:   deskweb.MaxTabsPerSession,
		AgentLock: ToAPIAgentLock(mgr.AgentLock(poolSID)),
	}, nil
}

// BrowserViewport 更新指定标签页的视口预设、尺寸与缩放比例。
func (h *Host) BrowserViewport(
	ctx context.Context,
	lease webhost.WebLease,
	req pluginapi.WebBrowserViewportRequest,
) (pluginapi.BrowserTabView, error) {
	svc := h.EnsureService()
	if svc == nil {
		return pluginapi.BrowserTabView{}, webhost.ErrWebHostClosed
	}
	mgr := svc.BrowserManager()
	sid := h.resolveBrowserSession(ctx, mgr, req.TabID)
	poolSID, actor := mgr.ResolveActor(sid, req.AgentID, req.AgentLabel)
	targetID := req.TabID
	if targetInfo, ok := mgr.ResolveTargetTabForActor(poolSID, actor, req.TabID, req.FromAgent); ok {
		targetID = targetInfo.ID
	}
	panelSurfID := h.PanelSurfaceID(cmp.Or(lease.PluginID, webbrowser.PluginID), webbrowser.PanelSlotID)
	if err := mgr.BindDormantTabLease(poolSID, targetID, ToDeskWebLease(lease), panelSurfID); err != nil {
		return pluginapi.BrowserTabView{}, MapWebHostErr(err)
	}
	info, err := mgr.UpdateViewportForActor(ctx, poolSID, actor, targetID, toDeskViewport(req.Viewport), req.FromAgent)
	if err != nil {
		return pluginapi.BrowserTabView{}, MapWebHostErr(err)
	}
	return ToAPIBrowserTab(info, mgr.HandleByID(poolSID, info.ID)), nil
}

// BrowserScreenshot 截取目标标签页 PNG 并存入插件媒体库，可选原子落盘至工作区安全路径。
func (h *Host) BrowserScreenshot(
	ctx context.Context,
	lease webhost.WebLease,
	req pluginapi.WebBrowserScreenshotRequest,
) (pluginapi.WebBrowserScreenshotResponse, error) {
	svc := h.EnsureService()
	if svc == nil {
		return pluginapi.WebBrowserScreenshotResponse{}, webhost.ErrWebHostClosed
	}
	mgr := svc.BrowserManager()
	sid := h.resolveBrowserSession(ctx, mgr, req.TabID)
	poolSID, actor := mgr.ResolveActor(sid, req.AgentID, req.AgentLabel)
	targetInfo, ok := mgr.ResolveTargetTabForActor(poolSID, actor, req.TabID, true)
	if !ok {
		return pluginapi.WebBrowserScreenshotResponse{}, MapWebHostErr(deskweb.ErrTabNotFound)
	}
	panelSurfID := h.PanelSurfaceID(cmp.Or(lease.PluginID, webbrowser.PluginID), webbrowser.PanelSlotID)
	if err := mgr.BindDormantTabLease(poolSID, targetInfo.ID, ToDeskWebLease(lease), panelSurfID); err != nil {
		return pluginapi.WebBrowserScreenshotResponse{}, MapWebHostErr(err)
	}
	info, handle, err := mgr.ResolveHandleForActor(ctx, poolSID, actor, targetInfo.ID, false)
	if err != nil {
		return pluginapi.WebBrowserScreenshotResponse{}, MapWebHostErr(err)
	}
	releaseGate, err := mgr.AcquireTabOp(ctx, poolSID, info.ID, actor, "截图", 1, 1, false)
	if err != nil {
		return pluginapi.WebBrowserScreenshotResponse{}, MapWebHostErr(err)
	}
	defer releaseGate()
	shot, err := handle.Screenshot(ctx)
	if err != nil {
		return pluginapi.WebBrowserScreenshotResponse{}, MapWebHostErr(err)
	}
	ref, w, ht, err := h.savePNGMedia(ctx, poolSID, shot.PNG)
	if err != nil {
		return pluginapi.WebBrowserScreenshotResponse{}, err
	}
	var savedPath string
	if sp := strings.TrimSpace(req.SavePath); sp != "" {
		if h.IsSessionReadOnly(sid) {
			return pluginapi.WebBrowserScreenshotResponse{}, webhost.ErrWebPermissionDenied
		}
		savedPath, err = SaveBrowserScreenshotToFile(h.ResolveSessionCWD(poolSID), sp, shot.PNG)
		if err != nil {
			return pluginapi.WebBrowserScreenshotResponse{}, MapWebHostErr(err)
		}
	}
	if shot.Width > 0 {
		w = shot.Width
	}
	if shot.Height > 0 {
		ht = shot.Height
	}
	return pluginapi.WebBrowserScreenshotResponse{
		TabID:     info.ID,
		URL:       cmp.Or(shot.URL, info.URL),
		Title:     cmp.Or(shot.Title, info.Title),
		MediaRef:  ref,
		SavedPath: savedPath,
		MIME:      "image/png",
		Width:     w,
		Height:    ht,
		Bytes:     int64(len(shot.PNG)),
	}, nil
}

// BrowserSettings 读取或变更浏览器设置、Chrome Cookie 同步与站点数据清理。
func (h *Host) BrowserSettings(
	ctx context.Context,
	_ webhost.WebLease,
	req pluginapi.WebBrowserSettingsRequest,
) (pluginapi.WebBrowserSettingsResponse, error) {
	svc := h.EnsureService()
	if svc == nil {
		return pluginapi.WebBrowserSettingsResponse{}, webhost.ErrWebHostClosed
	}
	if req.Op == "update" && req.Settings == nil {
		return pluginapi.WebBrowserSettingsResponse{}, webhost.ErrWebInvalidArgument
	}
	var spawn func(func())
	var lifeCtx func() context.Context
	if h.deps.RT != nil {
		spawn = h.deps.RT.Spawn
		lifeCtx = h.lifeCtx
	}
	profiles, err := ApplyBrowserSettingsMutation(ctx, svc, req, spawn, lifeCtx)
	if err != nil {
		return pluginapi.WebBrowserSettingsResponse{}, MapWebHostErr(err)
	}
	settings := svc.BrowserSettings().Get()
	settings.SearchEngine, settings.CustomSearchURL = settings.PluginSearchEngine()
	return pluginapi.WebBrowserSettingsResponse{
		Settings: toAPIBrowserSettings(settings, svc.ChromeSyncer().Status(), profiles),
	}, nil
}

// BrowserLinkRoute 按协议白名单和默认外链设置路由链接至应用内浏览器、外部浏览器或拦截。
func (h *Host) BrowserLinkRoute(
	ctx context.Context,
	lease webhost.WebLease,
	req pluginapi.WebBrowserLinkRouteRequest,
) (pluginapi.WebBrowserLinkRouteResponse, error) {
	svc := h.EnsureService()
	if svc == nil {
		return pluginapi.WebBrowserLinkRouteResponse{}, webhost.ErrWebHostClosed
	}
	scheme, isLocal, err := deskweb.ValidateOpenURLScheme(req.URL)
	if err != nil {
		return pluginapi.WebBrowserLinkRouteResponse{
			Route:   "blocked",
			Scheme:  scheme,
			Reason:  err.Error(),
			Handled: true,
		}, nil
	}
	if isLocal && req.ForceExternal {
		return pluginapi.WebBrowserLinkRouteResponse{
			Route:   "blocked",
			Scheme:  "file",
			Reason:  "local file cannot open externally",
			Handled: true,
		}, nil
	}
	if !isLocal && !deskweb.ShouldRouteExternalLinkInApp(req.URL, svc.BrowserSettings().Get(), req.ForceExternal) {
		return pluginapi.WebBrowserLinkRouteResponse{Route: "external", Scheme: scheme, Handled: false}, nil
	}
	sid := h.activeSessionID(webhost.WebSessionIDFromContext(ctx))
	target, err := deskweb.ResolveTarget(req.URL, deskweb.PolicyOptions{
		CWD:     h.ResolveSessionCWD(sid),
		DataDir: h.dataDir(),
	})
	if err != nil {
		return pluginapi.WebBrowserLinkRouteResponse{
			Route:   "blocked",
			Scheme:  scheme,
			Reason:  err.Error(),
			Handled: true,
		}, nil
	}
	if target.Kind == deskweb.TargetLocalHTML {
		svc.BrowserManager().ApproveFile(sid, target.LocalPath)
	} else {
		svc.BrowserManager().ApproveOrigin(sid, target.URL)
	}
	panelSurfID := h.resolveBrowserSurface(lease.PluginID, sid, "")
	info, handle, err := svc.BrowserManager().OpenTabWithLease(ctx, ToDeskWebLease(lease), sid, panelSurfID, target, true, false)
	if err != nil {
		return pluginapi.WebBrowserLinkRouteResponse{}, MapWebHostErr(err)
	}
	if h.deps.RT != nil {
		// 因为 link.open 常在 UI 主线程同步触发，所以面板展开必须经异步 Dispatch 投递，严禁同步 CallUI 重入死锁。
		targetSurf := cmp.Or(info.SurfaceID, panelSurfID)
		h.deps.RT.Dispatch(func() { h.OpenBrowserPanelForSurface(sid, targetSurf) })
	}
	tv := ToAPIBrowserTab(info, handle)
	return pluginapi.WebBrowserLinkRouteResponse{
		Route:   "in_app",
		Scheme:  scheme,
		Tab:     &tv,
		Handled: true,
	}, nil
}
