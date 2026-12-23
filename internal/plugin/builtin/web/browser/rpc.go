// rpc.go 实现确定性外链接管（link.open）、开始页槽位唤起（slot.invoke）
// 与 web_surface.state / sync_mount / navigate 强类型 ui.rpc 处理器；web_surface.action 拆分在 rpc_actions.go。
package browser

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/pluginsdk"
)

const (
	rpcMethodLinkOpen   = "link.open"
	rpcMethodSlotInvoke = "slot.invoke"
)

type linkOpenRPCArgs struct {
	URL           string `json:"url"`
	SessionID     string `json:"sessionId,omitempty"`
	ForceExternal bool   `json:"forceExternal,omitempty"`
	GestureToken  string `json:"gestureToken,omitempty"`
}

type linkOpenRPCResult struct {
	Handled bool   `json:"handled"`
	Error   string `json:"error,omitempty"`
	TabID   string `json:"tabId,omitempty"`
}

func (p *browserPlugin) handleUIRPC(
	ctx context.Context,
	req pluginapi.UIRPCRequest,
	host *pluginsdk.Host,
) (pluginapi.UIRPCResponse, error) {
	if err := p.waitReady(ctx); err != nil {
		return pluginapi.UIRPCResponse{}, err
	}
	targetHost := p.resolveHost(host)

	switch strings.TrimSpace(req.Method) {
	case rpcMethodLinkOpen:
		return p.handleLinkOpenRPC(ctx, req, targetHost)
	case rpcMethodSlotInvoke:
		return p.handleSlotInvokeRPC(ctx, req, targetHost)
	case rpcMethodBrowserSettings:
		return p.handleBrowserSettingsRPC(ctx, req, targetHost)
	case rpcMethodBrowserBookmarks:
		return p.handleBrowserBookmarksRPC(ctx, req, targetHost)
	}

	surfaceID := firstNonEmpty(req.SurfaceID, PanelSlotID)
	sessionID := strings.TrimSpace(req.SessionID)
	if resp, handled, err := pluginsdk.DispatchWebSurfaceRPC(ctx, req, targetHost, p.webSurfaceHandlers(surfaceID, sessionID)); handled {
		return resp, err
	}
	return pluginapi.UIRPCResponse{}, pluginapi.NewError(pluginapi.CodeNotFound, "unknown ui rpc method")
}

func (p *browserPlugin) handleLinkOpenRPC(
	ctx context.Context,
	req pluginapi.UIRPCRequest,
	host *pluginsdk.Host,
) (pluginapi.UIRPCResponse, error) {
	var args linkOpenRPCArgs
	if len(bytes.TrimSpace(req.Args)) > 0 {
		if err := json.Unmarshal(req.Args, &args); err != nil {
			return pluginapi.UIRPCResponse{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid link.open args")
		}
	}
	rawURL := strings.TrimSpace(args.URL)
	if rawURL == "" {
		return pluginapi.UIRPCResponse{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "link.open requires non-empty url")
	}
	sid := firstNonEmpty(args.SessionID, req.SessionID)

	routeResp, err := host.WebBrowser().WithSession(sid).LinkRoute(ctx, pluginapi.WebBrowserLinkRouteRequest{
		URL:           rawURL,
		ForceExternal: args.ForceExternal,
	})
	if err != nil {
		return pluginapi.UIRPCResponse{}, err
	}

	var out linkOpenRPCResult
	switch routeResp.Route {
	case "blocked":
		out = linkOpenRPCResult{
			Handled: true,
			Error:   firstNonEmpty(routeResp.Reason, "blocked unsafe URL scheme"),
		}
	case "external":
		out = linkOpenRPCResult{Handled: false}
	default:
		if routeResp.Handled || routeResp.Route == "in_app" {
			tabID := ""
			tabSurf := ""
			if routeResp.Tab != nil {
				tabID = routeResp.Tab.ID
				tabSurf = routeResp.Tab.SurfaceID
			}
			out = linkOpenRPCResult{Handled: true, TabID: tabID}
			p.afterTabsMutated(ctx, host, sid, tabSurf, tabID, true)
			if tok := strings.TrimSpace(args.GestureToken); tok != "" {
				_ = p.openBrowserPanelWithGesture(ctx, host, tok)
			}
		} else {
			out = linkOpenRPCResult{Handled: false}
		}
	}

	encoded, err := json.Marshal(out)
	if err != nil {
		return pluginapi.UIRPCResponse{}, pluginapi.NewError(pluginapi.CodeInvalidResult, "failed to encode link.open result")
	}
	return pluginapi.UIRPCResponse{Result: encoded}, nil
}

func (p *browserPlugin) handleSlotInvokeRPC(
	ctx context.Context,
	req pluginapi.UIRPCRequest,
	host *pluginsdk.Host,
) (pluginapi.UIRPCResponse, error) {
	var args struct {
		SessionID    string `json:"sessionId,omitempty"`
		TabID        string `json:"tabId,omitempty"`
		GestureToken string `json:"gestureToken,omitempty"`
	}
	if len(bytes.TrimSpace(req.Args)) > 0 {
		_ = json.Unmarshal(req.Args, &args)
	}
	sid := firstNonEmpty(args.SessionID, req.SessionID)
	targetSurf := ""
	if tabID := strings.TrimSpace(args.TabID); tabID != "" && host != nil {
		if resp, err := host.WebBrowser().WithSession(sid).Tabs(ctx, pluginapi.WebBrowserTabsRequest{
			SessionID: sid,
			Op:        "switch",
			TabID:     tabID,
			FromAgent: false,
		}); err == nil && resp.ActiveTab != nil {
			targetSurf = strings.TrimSpace(resp.ActiveTab.SurfaceID)
		}
	}
	if tok := strings.TrimSpace(args.GestureToken); tok != "" {
		_ = p.openBrowserPanelWithGesture(ctx, host, tok)
	}
	_ = p.publishSurfaceEvent(ctx, host, targetSurf, eventSurfaceUpdated, map[string]any{
		"sessionId":   sid,
		"activeTabId": strings.TrimSpace(args.TabID),
		"revealPanel": true,
		"refresh":     true,
	})
	return pluginapi.UIRPCResponse{Result: json.RawMessage(`{"ok":true}`)}, nil
}

func (p *browserPlugin) webSurfaceHandlers(surfaceID, sessionID string) pluginsdk.WebSurfaceRPCHandlers {
	return pluginsdk.WebSurfaceRPCHandlers{
		State: func(ctx context.Context, req pluginapi.WebSurfaceStateRequest, host *pluginsdk.Host) (pluginapi.WebSurfaceStateResponse, error) {
			return p.rpcState(ctx, surfaceID, sessionID, req, host)
		},
		SyncMount: func(ctx context.Context, req pluginapi.WebSurfaceSyncMountRequest, host *pluginsdk.Host) (pluginapi.WebSurfaceSyncMountResponse, error) {
			return p.rpcSyncMount(ctx, surfaceID, req)
		},
		Navigate: func(ctx context.Context, req pluginapi.WebSurfaceNavigateRequest, host *pluginsdk.Host) (pluginapi.WebSurfaceActionResponse, error) {
			return p.rpcNavigate(ctx, surfaceID, sessionID, req, host)
		},
		Action: func(ctx context.Context, req pluginapi.WebSurfaceActionRequest, host *pluginsdk.Host) (pluginapi.WebSurfaceActionResponse, error) {
			return p.rpcAction(ctx, surfaceID, sessionID, req, host)
		},
	}
}

func (p *browserPlugin) rpcState(
	ctx context.Context,
	surfaceID, sessionID string,
	req pluginapi.WebSurfaceStateRequest,
	host *pluginsdk.Host,
) (pluginapi.WebSurfaceStateResponse, error) {
	if err := p.checkMountSeq(surfaceID, req.MountSeq); err != nil {
		return pluginapi.WebSurfaceStateResponse{}, err
	}

	tabsResp, err := host.WebBrowser().WithSession(sessionID).Tabs(ctx, pluginapi.WebBrowserTabsRequest{
		SessionID: sessionID,
		SurfaceID: surfaceID,
		Op:        "list",
	})
	if err != nil {
		return pluginapi.WebSurfaceStateResponse{}, err
	}

	p.mu.Lock()
	st := p.getOrCreateSessionLocked(sessionID)
	approvals := append([]pluginapi.WebSurfaceApprovalView(nil), st.pendingApprovals...)
	inspectActive := st.inspectActive
	var inspectCopy *pluginapi.BrowserInspectCaptureView
	if st.inspectCapture != nil {
		cp := *st.inspectCapture
		inspectCopy = &cp
	}
	wallCopy := cloneWallInfo(st.lastWall)
	curMount := p.mountedPanels[surfaceID]
	cachedActive := firstNonEmpty(curMount.activeTabID, st.activeTabID)
	activeID := pickActiveBrowserTabID(req.ResourceID, tabsResp, cachedActive)
	// 因为宿主为每个 state 请求各起协程并发派发，切页前发出的旧请求可能晚于切页后的新请求到达，
	// 所以偏好标签已被最新快照取代时只照常返回快照（宿主按请求世代丢弃旧响应），不回写缓存活跃页与面板标题。
	superseded := statePreferenceSuperseded(req.ResourceID, tabsResp)
	if !superseded {
		if activeID != "" {
			st.activeTabID = activeID
		}
		if curMount.isPanel || curMount.mountSeq > 0 {
			curMount.activeTabID = activeID
			p.mountedPanels[surfaceID] = curMount
		}
	}
	curMountSeq := curMount.mountSeq
	p.mu.Unlock()

	var notice string
	for _, t := range tabsResp.Tabs {
		if t.ID == activeID && t.IsCrashed {
			notice = "renderer_crashed"
			break
		}
	}
	if !superseded {
		p.syncPanelTitle(ctx, host, surfaceID, resolveActiveTabTitle(tabsResp.Tabs, activeID))
	}

	if approvals == nil {
		approvals = []pluginapi.WebSurfaceApprovalView{}
	}
	return pluginapi.WebSurfaceStateResponse{
		Mode:          "browser",
		MountSeq:      curMountSeq,
		ActiveID:      activeID,
		Artifacts:     []pluginapi.PreviewArtifactView{},
		Tabs:          tabsResp.Tabs,
		Approvals:     approvals,
		AgentLock:     tabsResp.AgentLock,
		Inspect:       inspectCopy,
		Wall:          wallCopy,
		InspectActive: inspectActive,
		Notice:        notice,
	}, nil
}

func (p *browserPlugin) rpcSyncMount(
	_ context.Context,
	surfaceID string,
	req pluginapi.WebSurfaceSyncMountRequest,
) (pluginapi.WebSurfaceSyncMountResponse, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	cur, existed := p.mountedPanels[surfaceID]
	if req.MountSeq > 0 && cur.mountSeq > 0 && req.MountSeq < cur.mountSeq {
		return pluginapi.WebSurfaceSyncMountResponse{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "stale mountSeq")
	}

	nextSeq := req.MountSeq
	if nextSeq == 0 {
		nextSeq = cur.mountSeq
	}
	windowChanged := existed && (cur.popout != req.Popout ||
		(req.WindowID != "" && cur.windowID != "" && cur.windowID != req.WindowID))

	p.mountedPanels[surfaceID] = surfaceMountState{
		mountSeq:    nextSeq,
		windowID:    firstNonEmpty(req.WindowID, cur.windowID),
		popout:      req.Popout,
		isPanel:     req.IsPanel || cur.isPanel,
		resourceID:  firstNonEmpty(req.ResourceID, cur.resourceID),
		activeTabID: cur.activeTabID,
		visible:     req.Visible,
		focused:     req.Focused,
	}
	return pluginapi.WebSurfaceSyncMountResponse{
		OK:           true,
		MountSeq:     nextSeq,
		ResourceID:   req.ResourceID,
		ReloadNeeded: windowChanged,
	}, nil
}

func (p *browserPlugin) rpcNavigate(
	ctx context.Context,
	surfaceID, sessionID string,
	req pluginapi.WebSurfaceNavigateRequest,
	host *pluginsdk.Host,
) (pluginapi.WebSurfaceActionResponse, error) {
	if err := p.checkMountSeq(surfaceID, req.MountSeq); err != nil {
		return pluginapi.WebSurfaceActionResponse{}, err
	}

	cli := host.WebBrowser().WithSession(sessionID)
	switch req.Op {
	case "goto":
		openResp, err := cli.Open(ctx, pluginapi.WebBrowserOpenRequest{
			SessionID: sessionID,
			SurfaceID: surfaceID,
			URL:       req.URL,
			NewTab:    req.NewTab,
			FromAgent: false,
		})
		if err != nil {
			return pluginapi.WebSurfaceActionResponse{}, err
		}
		if openResp.Denied {
			return pluginapi.WebSurfaceActionResponse{
				OK:      false,
				Message: firstNonEmpty(openResp.DenyReason, "navigation blocked"),
				Refresh: true,
			}, nil
		}
		p.afterTabsMutated(ctx, host, sessionID, firstNonEmpty(openResp.Tab.SurfaceID, surfaceID), openResp.Tab.ID, false)
		return pluginapi.WebSurfaceActionResponse{OK: true, Refresh: true, ActiveID: openResp.Tab.ID}, nil

	case "search":
		searchURL, err := buildSearchURL(ctx, cli, req.Query)
		if err != nil {
			return pluginapi.WebSurfaceActionResponse{}, err
		}
		openResp, err := cli.Open(ctx, pluginapi.WebBrowserOpenRequest{
			SessionID: sessionID,
			SurfaceID: surfaceID,
			URL:       searchURL,
			NewTab:    req.NewTab,
			FromAgent: false,
		})
		if err != nil {
			return pluginapi.WebSurfaceActionResponse{}, err
		}
		if openResp.Denied {
			return pluginapi.WebSurfaceActionResponse{
				OK:      false,
				Message: firstNonEmpty(openResp.DenyReason, "navigation blocked"),
				Refresh: true,
			}, nil
		}
		p.afterTabsMutated(ctx, host, sessionID, firstNonEmpty(openResp.Tab.SurfaceID, surfaceID), openResp.Tab.ID, false)
		return pluginapi.WebSurfaceActionResponse{OK: true, Refresh: true, ActiveID: openResp.Tab.ID}, nil

	case "back", "forward", "reload":
		actResp, err := cli.Act(ctx, pluginapi.WebBrowserActRequest{
			TabID:         strings.TrimSpace(req.ResourceID),
			Action:        req.Op,
			UserInitiated: true,
		})
		if err != nil {
			return pluginapi.WebSurfaceActionResponse{}, err
		}
		p.afterTabsMutated(ctx, host, sessionID, surfaceID, actResp.TabID, false)
		return pluginapi.WebSurfaceActionResponse{OK: actResp.OK, Message: actResp.Message, Refresh: true, ActiveID: actResp.TabID}, nil

	case "stop":
		_ = p.publishSurfaceEvent(ctx, host, surfaceID, eventSurfaceStopLoading, map[string]any{
			"sessionId": sessionID,
			"tabId":     strings.TrimSpace(req.ResourceID),
			"refresh":   true,
		})
		return pluginapi.WebSurfaceActionResponse{OK: true, Refresh: true, ActiveID: strings.TrimSpace(req.ResourceID)}, nil

	case "new_tab":
		tabsResp, err := cli.Tabs(ctx, pluginapi.WebBrowserTabsRequest{
			SessionID: sessionID,
			SurfaceID: surfaceID,
			Op:        "new",
			FromAgent: false,
		})
		if err != nil {
			return pluginapi.WebSurfaceActionResponse{}, err
		}
		activeID := ""
		if tabsResp.ActiveTab != nil {
			activeID = tabsResp.ActiveTab.ID
		}
		p.afterTabsMutated(ctx, host, sessionID, surfaceID, activeID, false)
		return pluginapi.WebSurfaceActionResponse{OK: true, Refresh: true, ActiveID: activeID}, nil

	case "switch_tab":
		tabID := strings.TrimSpace(req.ResourceID)
		if tabID == "" {
			return pluginapi.WebSurfaceActionResponse{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "switch_tab requires resourceId")
		}
		tabsResp, err := cli.Tabs(ctx, pluginapi.WebBrowserTabsRequest{
			SessionID: sessionID,
			SurfaceID: surfaceID,
			Op:        "switch",
			TabID:     tabID,
			FromAgent: false,
		})
		if err != nil {
			return pluginapi.WebSurfaceActionResponse{}, err
		}
		p.recordSurfaceTabsAndPublish(ctx, host, sessionID, surfaceID, tabsResp.Tabs, tabID, false)
		return pluginapi.WebSurfaceActionResponse{OK: true, Refresh: true, ActiveID: tabID}, nil

	case "close_tab":
		tabID := strings.TrimSpace(req.ResourceID)
		if tabID == "" {
			return pluginapi.WebSurfaceActionResponse{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "close_tab requires resourceId")
		}
		tabsResp, err := cli.Tabs(ctx, pluginapi.WebBrowserTabsRequest{
			SessionID: sessionID,
			SurfaceID: surfaceID,
			Op:        "close",
			TabID:     tabID,
			FromAgent: false,
		})
		if err != nil {
			return pluginapi.WebSurfaceActionResponse{}, err
		}
		activeID := ""
		if tabsResp.ActiveTab != nil {
			activeID = tabsResp.ActiveTab.ID
		}
		p.afterTabsMutated(ctx, host, sessionID, surfaceID, activeID, false)
		return pluginapi.WebSurfaceActionResponse{OK: true, Refresh: true, ActiveID: activeID}, nil

	default:
		return pluginapi.WebSurfaceActionResponse{}, pluginapi.NewError(pluginapi.CodeUnsupported, "unsupported navigate op")
	}
}

// statePreferenceSuperseded 判断 state 请求携带的偏好标签是否已被请求发出后的切页取代。
// 面板只展示用户活跃页或 Agent 锁定跟随页，偏好标签仍在却两者都不是，说明活跃页已在请求途中切走。
func statePreferenceSuperseded(preferred string, tabsResp pluginapi.WebBrowserTabsResponse) bool {
	id := strings.TrimSpace(preferred)
	if id == "" || tabsResp.ActiveTab == nil || id == tabsResp.ActiveTab.ID {
		return false
	}
	if lock := tabsResp.AgentLock; lock != nil && lock.Locked && lock.TabID == id {
		return false
	}
	return slices.ContainsFunc(tabsResp.Tabs, func(t pluginapi.BrowserTabView) bool { return t.ID == id })
}

func pickActiveBrowserTabID(preferred string, tabsResp pluginapi.WebBrowserTabsResponse, cached string) string {
	hasTab := func(id string) bool {
		if id == "" {
			return false
		}
		for _, t := range tabsResp.Tabs {
			if t.ID == id {
				return true
			}
		}
		return false
	}
	if id := strings.TrimSpace(preferred); hasTab(id) {
		return id
	}
	if tabsResp.ActiveTab != nil && hasTab(tabsResp.ActiveTab.ID) {
		return tabsResp.ActiveTab.ID
	}
	for _, t := range tabsResp.Tabs {
		if t.ActiveForUser {
			return t.ID
		}
	}
	if id := strings.TrimSpace(cached); hasTab(id) {
		return id
	}
	if len(tabsResp.Tabs) > 0 {
		return tabsResp.Tabs[0].ID
	}
	return ""
}
