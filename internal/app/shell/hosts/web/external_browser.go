// external_browser.go 把外部插件的浏览器请求接到内置工具的同一套流程（webtools.Toolkit 的 *ForPlugin 入口）：
// 站点审批、动作风险判断、脚本审批和标签操作锁都在那里完成，这里只做参数与结果的转换。
package webbridge

import (
	"cmp"
	"context"
	"encoding/json"
	"strings"
	"unicode/utf8"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	deskweb "plume/internal/app/desktop/bridge/web"
	webtools "plume/internal/app/desktop/bridge/web/tools"
	"plume/internal/app/shell/pluginops/capabilities"
	"plume/internal/app/state/kit/browserdata"
	"plume/internal/core/agent"
	"plume/internal/plugin/runtime/capext/webhost"
)

// pluginCall 汇总一次插件请求的可信上下文。
func (b *externalBackend) pluginCall(ctx context.Context, lease webhost.WebLease, wctx capabilities.ExternalWebContext, surfaceID string) webtools.PluginCall {
	approval := webhost.ApprovalCallFromContext(ctx)
	call := webtools.PluginCall{
		SessionID: wctx.SessionID, CWD: wctx.CWD, DataDir: wctx.DataDir, ReadOnly: wctx.ReadOnly,
		Lease: toDeskWebLease(lease), SurfaceID: strings.TrimSpace(surfaceID),
		ToolCtx: approval.ToolCtx, GrantNamespace: approval.GrantNamespace, OnceOnly: approval.OnceOnly,
	}
	if call.ToolCtx == nil {
		call.Permission = b.sessionPermission(ctx, wctx.SessionID)
	}
	return call
}

// sessionPermission 读会话此刻的权限档位；读不到时按“每步都问”处理，宁可拒绝也不放过。
func (b *externalBackend) sessionPermission(ctx context.Context, sessionID string) agent.PermissionMode {
	mode := agent.PermissionAsk
	if b.bridge.deps.Turns == nil {
		return mode
	}
	got := mode
	if b.bridge.deps.App.RT.CallUI(ctx, func() { got, _, _ = b.bridge.deps.Turns.EffectivePermissionForSession(sessionID) }) {
		mode = got
	}
	return mode
}

func (b *externalBackend) BrowserOpen(
	ctx context.Context,
	lease webhost.WebLease,
	wctx capabilities.ExternalWebContext,
	req pluginapi.WebBrowserOpenRequest,
) (pluginapi.WebBrowserOpenResponse, error) {
	if b.service() == nil {
		return pluginapi.WebBrowserOpenResponse{}, webhost.ErrWebHostClosed
	}
	open := webtools.PluginOpen{
		URL: req.URL, NewTab: req.NewTab, ForUser: !req.FromAgent, AgentID: req.AgentID, AgentLabel: req.AgentLabel,
	}
	if req.Viewport != nil {
		vp := toDeskViewport(*req.Viewport)
		open.Viewport = &vp
	}
	res, err := b.bridge.tools.OpenForPlugin(ctx, b.pluginCall(ctx, lease, wctx, req.SurfaceID), open)
	if err != nil {
		return pluginapi.WebBrowserOpenResponse{}, mapDeskWebErr(err)
	}
	return *toAPIBrowserPage(res), nil
}

func (b *externalBackend) BrowserAct(
	ctx context.Context,
	lease webhost.WebLease,
	wctx capabilities.ExternalWebContext,
	req pluginapi.WebBrowserActRequest,
) (pluginapi.WebBrowserActResponse, error) {
	if b.service() == nil {
		return pluginapi.WebBrowserActResponse{}, webhost.ErrWebHostClosed
	}
	act := webtools.PluginAct{
		TabID: req.TabID, AgentID: req.AgentID, AgentLabel: req.AgentLabel, UserInitiated: req.UserInitiated,
		Step: toDeskActStep(req), Read: req.Read, Offset: req.Offset, MaxChars: req.MaxChars,
	}
	for _, step := range req.Steps {
		act.Steps = append(act.Steps, toDeskActStep(step))
	}
	res, err := b.bridge.tools.ActForPlugin(ctx, b.pluginCall(ctx, lease, wctx, ""), act)
	if err != nil {
		return pluginapi.WebBrowserActResponse{}, mapDeskWebErr(err)
	}
	out := res.Outcome
	resp := pluginapi.WebBrowserActResponse{
		TabID: res.Tab.ID, URL: res.Tab.URL, Title: res.Tab.Title, Action: lastActionName(req, res.CompletedSteps),
		OK: out.OK, Message: out.Message, TargetText: out.TargetText,
		Occluded: out.Occluded, OccludedBy: out.OccludedBy, OccludedSelector: out.OccludedSelector,
		CompletedSteps: res.CompletedSteps, TotalSteps: res.TotalSteps,
		Dialogs: toAPIDialogs(res.Dialogs), Denied: res.Denied,
	}
	if out.Value != nil {
		if raw, mErr := json.Marshal(out.Value); mErr == nil {
			resp.Value = raw
		}
	}
	if res.Page != nil {
		resp.Page = toAPIBrowserPage(res)
	}
	return resp, nil
}

// lastActionName 返回单步动作名；批量时返回停下的那一步。
func lastActionName(req pluginapi.WebBrowserActRequest, completed int) string {
	if len(req.Steps) == 0 {
		return req.Action
	}
	return req.Steps[min(completed, len(req.Steps)-1)].Action
}

func toDeskActStep(req pluginapi.WebBrowserActRequest) deskweb.ActRequest {
	return deskweb.ActRequest{
		Action: req.Action, Ref: req.Ref, Selector: req.Selector, Text: req.Text,
		X: req.X, Y: req.Y, ToX: req.ToX, ToY: req.ToY, ToRef: req.ToRef, ToSelector: req.ToSelector,
		DX: req.DX, DY: req.DY, Key: req.Key, Script: req.Script,
		WaitMs: req.WaitMs, TimeoutMs: req.TimeoutMs, State: req.State, Label: req.Label,
	}
}

func (b *externalBackend) BrowserTabs(
	ctx context.Context,
	lease webhost.WebLease,
	wctx capabilities.ExternalWebContext,
	req pluginapi.WebBrowserTabsRequest,
) (pluginapi.WebBrowserTabsResponse, error) {
	svc := b.service()
	if svc == nil {
		return pluginapi.WebBrowserTabsResponse{}, webhost.ErrWebHostClosed
	}
	mgr := svc.BrowserManager()
	poolSID, actor := mgr.ResolveActor(wctx.SessionID, req.AgentID, req.AgentLabel)
	closedID := ""
	switch strings.ToLower(strings.TrimSpace(req.Op)) {
	case "", "list":
	case "new":
		home := svc.BrowserSettings().Get().SearchURL("")
		if !pluginapi.IsSafeHTTPURL(home) {
			home = "https://www.bing.com"
		}
		if _, err := b.bridge.tools.OpenForPlugin(ctx, b.pluginCall(ctx, lease, wctx, req.SurfaceID), webtools.PluginOpen{
			URL: home, NewTab: true, ForUser: !req.FromAgent, AgentID: req.AgentID, AgentLabel: req.AgentLabel,
		}); err != nil {
			return pluginapi.WebBrowserTabsResponse{}, mapDeskWebErr(err)
		}
	case "switch":
		if _, err := mgr.SwitchTabForActor(poolSID, actor, req.TabID, req.FromAgent); err != nil {
			return pluginapi.WebBrowserTabsResponse{}, mapDeskWebErr(err)
		}
	case "close":
		if err := mgr.CloseTab(poolSID, req.TabID); err != nil {
			return pluginapi.WebBrowserTabsResponse{}, mapDeskWebErr(err)
		}
		closedID = req.TabID
	case "clear_session":
		mgr.OnSessionDeleted(wctx.SessionID)
	default:
		return pluginapi.WebBrowserTabsResponse{}, webhost.ErrWebInvalidArgument
	}
	list := mgr.ListTabs(poolSID)
	tabs := make([]pluginapi.BrowserTabView, 0, len(list))
	var activeTab *pluginapi.BrowserTabView
	for _, t := range list {
		v := toAPIBrowserTab(t)
		tabs = append(tabs, v)
		if t.ActiveForUser {
			cp := v
			activeTab = &cp
		}
	}
	return pluginapi.WebBrowserTabsResponse{Tabs: tabs, ActiveTab: activeTab, ClosedID: closedID}, nil
}

func (b *externalBackend) BrowserViewport(
	ctx context.Context,
	_ webhost.WebLease,
	wctx capabilities.ExternalWebContext,
	req pluginapi.WebBrowserViewportRequest,
) (pluginapi.BrowserTabView, error) {
	if b.bridge == nil || b.bridge.panelCtrl == nil {
		return pluginapi.BrowserTabView{}, webhost.ErrWebHostClosed
	}
	info, err := b.bridge.panelCtrl.UpdateViewport(ctx, wctx.SessionID, req.TabID, toDeskViewport(req.Viewport))
	if err != nil {
		return pluginapi.BrowserTabView{}, mapDeskWebErr(err)
	}
	return toAPIBrowserTab(info), nil
}

func (b *externalBackend) BrowserScreenshotPNG(
	ctx context.Context,
	lease webhost.WebLease,
	wctx capabilities.ExternalWebContext,
	req pluginapi.WebBrowserScreenshotRequest,
) (capabilities.ExternalBrowserScreenshot, error) {
	if b.service() == nil {
		return capabilities.ExternalBrowserScreenshot{}, webhost.ErrWebHostClosed
	}
	info, shot, err := b.bridge.tools.ScreenshotForPlugin(ctx, b.pluginCall(ctx, lease, wctx, ""), req.TabID, req.AgentID, req.AgentLabel)
	if err != nil {
		return capabilities.ExternalBrowserScreenshot{}, mapDeskWebErr(err)
	}
	return capabilities.ExternalBrowserScreenshot{
		TabID:  info.ID,
		URL:    cmp.Or(shot.URL, info.URL),
		Title:  cmp.Or(shot.Title, info.Title),
		Width:  cmp.Or(shot.Width, info.Viewport.Width),
		Height: cmp.Or(shot.Height, info.Viewport.Height),
		PNG:    shot.PNG,
	}, nil
}

func toDeskViewport(vp pluginapi.BrowserViewportSpec) deskweb.ViewportSpec {
	return deskweb.ViewportSpec{Preset: deskweb.ViewportPreset(vp.Preset), Width: vp.Width, Height: vp.Height, Zoom: vp.Zoom}
}

func toAPIBrowserTab(tab deskweb.TabInfo) pluginapi.BrowserTabView {
	return pluginapi.BrowserTabView{
		ID: tab.ID, SessionID: tab.SessionID, SurfaceID: tab.SurfaceID,
		URL: tab.URL, Title: tab.Title,
		ActiveForUser: tab.ActiveForUser, ActiveForAgent: tab.ActiveForBot,
		Loaded: tab.Loaded, Loading: tab.Loading,
		Audible: tab.Audible, AudioMuted: tab.AudioMuted, Creating: tab.Creating,
		Viewport: pluginapi.BrowserViewportSpec{
			Preset: string(tab.Viewport.Preset), Width: tab.Viewport.Width,
			Height: tab.Viewport.Height, Zoom: tab.Viewport.Zoom,
		},
	}
}

// toAPIBrowserPage 把页面快照转成插件契约；页面内容由网站决定，不合契约的条目跳过，不让整个响应作废。
func toAPIBrowserPage(res webtools.BrowserResult) *pluginapi.WebBrowserOpenResponse {
	page := &pluginapi.WebBrowserOpenResponse{Tab: toAPIBrowserTab(res.Tab), Dialogs: toAPIDialogs(res.Dialogs)}
	if res.Wall.Wall != browserdata.WallNone {
		page.Wall = &pluginapi.BrowserWallInfo{
			Kind: string(res.Wall.Wall), Provider: res.Wall.Provider, Reason: res.Wall.Reason, Hint: res.Wall.Hint,
		}
	}
	snap := res.Page
	if snap == nil {
		return page
	}
	page.Text, page.TotalChars = snap.Text, snap.TotalChars
	page.Offset, page.NextOffset = snap.Offset, snap.NextOffset
	page.FallbackFullPage = snap.FallbackFullPage
	page.ViewportWidth, page.ViewportHeight = snap.ViewportWidth, snap.ViewportHeight
	if len(page.Text) > pluginapi.MaxViewTextBytes {
		page.Text = clipText(page.Text, pluginapi.MaxViewTextBytes)
		page.NextOffset = page.Offset + utf8.RuneCountInString(page.Text)
	}
	for _, el := range snap.Elements {
		view := pluginapi.BrowserElementView{
			Index: el.Index, Ref: el.Ref, Tag: el.Tag, Role: el.Role, Type: el.Type,
			Text: clipText(el.Text, 2048), Selector: el.Selector, Href: el.Href, Disabled: el.Disabled,
		}
		if view.Validate() == nil && len(page.Elements) < pluginapi.MaxWebBrowserElements {
			page.Elements = append(page.Elements, view)
		}
	}
	return page
}

func toAPIDialogs(dialogs []deskweb.DialogRecord) []pluginapi.BrowserDialogRecord {
	out := make([]pluginapi.BrowserDialogRecord, 0, len(dialogs))
	for _, d := range dialogs {
		view := pluginapi.BrowserDialogRecord{Type: d.Type, Message: clipText(d.Message, 4096)}
		if view.Validate() == nil && len(out) < pluginapi.MaxWebBrowserDialogs {
			out = append(out, view)
		}
	}
	return out
}

// clipText 按字节上限截断并保持 UTF-8 完整。
func clipText(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	for maxBytes > 0 && !utf8.RuneStart(s[maxBytes]) {
		maxBytes--
	}
	return s[:maxBytes]
}
