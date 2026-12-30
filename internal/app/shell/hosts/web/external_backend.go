// external_backend.go 提供面向外部插件受控 Web 能力的薄后端适配器 externalBackend
// （实现 capabilities.ExternalWebOps），保留 RevokeLease/IsLeaseRevoked 只读不隐式创建服务语义。
package webbridge

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	deskweb "plume/internal/app/desktop/bridge/web"
	webpage "plume/internal/app/desktop/bridge/web/page"
	panelctrl "plume/internal/app/desktop/bridge/web/panelctrl"
	webprev "plume/internal/app/desktop/bridge/web/preview"
	webtools "plume/internal/app/desktop/bridge/web/tools"
	"plume/internal/app/shell/pluginops/capabilities"
	"plume/internal/app/state/kit/browserdata"
	"plume/internal/plugin/runtime/capext/webhost"
)

type externalBackend struct {
	bridge *Bridge
}

var _ capabilities.ExternalWebOps = (*externalBackend)(nil)

func (b *externalBackend) service() *deskweb.Service {
	if b == nil || b.bridge == nil {
		return nil
	}
	return b.bridge.EnsureService()
}

func toDeskWebLease(lease webhost.WebLease) webpage.Lease {
	norm := lease.Normalized()
	return webpage.Lease{PluginID: norm.PluginID, InstanceGen: norm.InstanceGen}
}

func mapDeskWebErr(err error) error {
	if err == nil {
		return nil
	}
	var schemeErr *webpage.SchemeBlockedError
	switch {
	case errors.Is(err, webpage.ErrLeaseRevoked):
		return webhost.ErrLeaseRevoked
	case errors.Is(err, webpage.ErrDriverUnavailable), errors.Is(err, errors.ErrUnsupported):
		return webhost.ErrWebUnsupported
	case errors.Is(err, deskweb.ErrTabNotFound), errors.Is(err, webprev.ErrSnapshotNotFound), errors.Is(err, os.ErrNotExist):
		return webhost.ErrWebNotFound
	case errors.Is(err, webpage.ErrCaptureBusy), errors.Is(err, webprev.ErrPreviewBusy):
		return webhost.ErrWebBusy
	case errors.As(err, &schemeErr), errors.Is(err, webpage.ErrSensitivePath),
		errors.Is(err, webpage.ErrPathTraversal), errors.Is(err, webprev.ErrSendUntrusted),
		errors.Is(err, webprev.ErrSendReadOnly), errors.Is(err, os.ErrPermission):
		return webhost.ErrWebPermissionDenied
	case errors.Is(err, webpage.ErrEmptyTarget), errors.Is(err, webpage.ErrInvalidLocalHTML),
		errors.Is(err, webprev.ErrInvalidSnapshotID), errors.Is(err, webprev.ErrInvalidSource),
		errors.Is(err, webpage.ErrLocalHTMLRejected), errors.Is(err, webprev.ErrStateTooLarge),
		errors.Is(err, webprev.ErrInvalidStateJSON), errors.Is(err, webprev.ErrTweakLimitExceeded),
		errors.Is(err, webprev.ErrSendTooLong), errors.Is(err, webprev.ErrPublishUnchecked),
		errors.Is(err, webprev.ErrSnapshotTooTall), errors.Is(err, webprev.ErrSnapshotTooLarge),
		errors.Is(err, webtools.ErrScreenshotWorkspaceRequired):
		return webhost.ErrWebInvalidArgument
	default:
		return err
	}
}

func toAPIPreviewArtifact(svc *deskweb.Service, snap webprev.PreviewSnapshot, readOnly bool) pluginapi.PreviewArtifactView {
	var tweak *pluginapi.PreviewTweakSchema
	if snap.Tweak != nil {
		if raw, err := json.Marshal(snap.Tweak); err == nil {
			var dst pluginapi.PreviewTweakSchema
			if json.Unmarshal(raw, &dst) == nil {
				tweak = &dst
			}
		}
	}
	return pluginapi.PreviewArtifactView{
		SnapshotID: snap.ID, SessionID: snap.SessionID, Title: snap.Title,
		SourceKind: string(snap.SourceKind), Height: cmp.Or(svc.PreviewHost().PageHeight(snap.ID), snap.Height),
		Checked: snap.Checked, CheckedOK: snap.CheckedOK,
		LastCheckErrors: append([]string(nil), snap.LastCheckErrors...),
		Published:       snap.Published, InPanel: svc.PreviewHost().IsMovedToPanel(snap.ID), ReadOnly: readOnly,
		State: snap.State, Tweak: tweak, StateVersion: snap.StateVersion,
		DirtyForModel: snap.DirtyForModel, TweakDirty: svc.PreviewHost().TweakDirty(snap.ID),
		UpdatedAtUnix: snap.UpdatedAt.Unix(),
	}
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

func (b *externalBackend) PreviewCreate(
	ctx context.Context,
	lease webhost.WebLease,
	wctx capabilities.ExternalWebContext,
	req pluginapi.WebPreviewCreateRequest,
) (pluginapi.WebPreviewCreateResponse, []byte, error) {
	svc := b.service()
	if svc == nil {
		return pluginapi.WebPreviewCreateResponse{}, nil, webhost.ErrWebHostClosed
	}
	snap, chk, err := svc.PreviewHost().CreateOrUpdate(ctx, toDeskWebLease(lease), webprev.PreviewCreateRequest{
		ID: req.SnapshotID, SessionID: wctx.SessionID, Title: req.Title,
		HTML: req.HTML, Files: req.Files, Path: req.Path,
		Height: req.Height, Check: req.Check, State: req.State, CWD: wctx.CWD,
	})
	if err != nil {
		return pluginapi.WebPreviewCreateResponse{}, nil, mapDeskWebErr(err)
	}
	resp := pluginapi.WebPreviewCreateResponse{
		Artifact: toAPIPreviewArtifact(svc, snap, wctx.ReadOnly),
		OK:       true,
	}
	var posterPNG []byte
	if chk != nil {
		resp.OK = chk.OK()
		resp.Exceptions = slices.Concat(chk.Exceptions, chk.LayoutIssues)
		resp.ConsoleErrors = append([]string(nil), chk.ConsoleErrors...)
		posterPNG = chk.ScreenshotPNG
	}
	if len(posterPNG) == 0 {
		posterPNG = svc.PreviewHost().PosterPNG(snap.ID)
	}
	return resp, posterPNG, nil
}

func (b *externalBackend) PreviewGet(
	_ context.Context,
	_ webhost.WebLease,
	wctx capabilities.ExternalWebContext,
	req pluginapi.WebPreviewGetRequest,
) (pluginapi.PreviewArtifactView, error) {
	svc := b.service()
	if svc == nil {
		return pluginapi.PreviewArtifactView{}, webhost.ErrWebHostClosed
	}
	snap, ok := svc.PreviewStore().Get(strings.TrimSpace(req.SnapshotID))
	if !ok {
		return pluginapi.PreviewArtifactView{}, webhost.ErrWebNotFound
	}
	return toAPIPreviewArtifact(svc, snap, wctx.ReadOnly), nil
}

func (b *externalBackend) PreviewList(
	_ context.Context,
	_ webhost.WebLease,
	wctx capabilities.ExternalWebContext,
	req pluginapi.WebPreviewListRequest,
) (pluginapi.WebPreviewListResponse, error) {
	svc := b.service()
	if svc == nil {
		return pluginapi.WebPreviewListResponse{}, webhost.ErrWebHostClosed
	}
	snaps := svc.PreviewStore().ListForSession(wctx.SessionID)
	limit := req.Limit
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	if len(snaps) > limit {
		snaps = snaps[:limit]
	}
	items := make([]pluginapi.PreviewArtifactView, 0, len(snaps))
	for _, snap := range snaps {
		items = append(items, toAPIPreviewArtifact(svc, snap, wctx.ReadOnly))
	}
	return pluginapi.WebPreviewListResponse{Items: items, Limit: limit}, nil
}

func (b *externalBackend) isReadOnlyForSnapshot(wctx capabilities.ExternalWebContext, snapSessionID string) bool {
	if wctx.ReadOnly || b == nil || b.bridge == nil {
		return true
	}
	// 以宿主 IsSessionReadOnly 作为单一权威，防止空会话或调用方传入的陈旧 ReadOnly=false 绕过 fail-closed。
	return b.bridge.IsSessionReadOnly(cmp.Or(strings.TrimSpace(snapSessionID), strings.TrimSpace(wctx.SessionID)))
}

func (b *externalBackend) notifyPreview() {
	if b != nil && b.bridge != nil && b.bridge.panelCtrl != nil {
		b.bridge.panelCtrl.NotifyPreview()
	}
}

func (b *externalBackend) PreviewSetTweaks(
	_ context.Context,
	_ webhost.WebLease,
	wctx capabilities.ExternalWebContext,
	req pluginapi.WebPreviewSetTweaksRequest,
) (pluginapi.PreviewArtifactView, error) {
	svc := b.service()
	if svc == nil {
		return pluginapi.PreviewArtifactView{}, webhost.ErrWebHostClosed
	}
	snapID := strings.TrimSpace(req.SnapshotID)
	snap, ok := svc.PreviewStore().Get(snapID)
	if !ok {
		return pluginapi.PreviewArtifactView{}, webhost.ErrWebNotFound
	}
	if b.isReadOnlyForSnapshot(wctx, snap.SessionID) {
		return pluginapi.PreviewArtifactView{}, webhost.ErrWebPermissionDenied
	}
	if req.Schema != nil {
		rawSchema, err := json.Marshal(req.Schema)
		if err != nil {
			return pluginapi.PreviewArtifactView{}, webhost.ErrWebInvalidArgument
		}
		var schema webprev.TweakSchema
		if err := json.Unmarshal(rawSchema, &schema); err != nil {
			return pluginapi.PreviewArtifactView{}, webhost.ErrWebInvalidArgument
		}
		updated, err := svc.PreviewStore().UpdateTweak(snapID, schema)
		if err != nil {
			return pluginapi.PreviewArtifactView{}, mapDeskWebErr(err)
		}
		svc.PreviewHost().MergeTweakDefaults(snapID, updated)
	}
	if req.Reset {
		svc.PreviewHost().ResetTweaks(snapID, req.Values)
	} else {
		for k, v := range req.Values {
			svc.PreviewHost().UpdateTweakValue(snapID, k, v)
		}
	}
	if len(bytes.TrimSpace(req.State)) > 0 {
		if _, err := svc.PreviewStore().UpdateState(snapID, req.State, req.MarkDirty); err != nil {
			return pluginapi.PreviewArtifactView{}, mapDeskWebErr(err)
		}
	}
	b.notifyPreview()
	if latest, exists := svc.PreviewStore().Get(snapID); exists {
		snap = latest
	}
	return toAPIPreviewArtifact(svc, snap, false), nil
}

func (b *externalBackend) PreviewCapturePNG(
	ctx context.Context,
	lease webhost.WebLease,
	wctx capabilities.ExternalWebContext,
	req pluginapi.WebPreviewCaptureRequest,
) (string, []byte, error) {
	svc := b.service()
	if svc == nil {
		return "", nil, webhost.ErrWebHostClosed
	}
	snapID := strings.TrimSpace(req.SnapshotID)
	snap, ok := svc.PreviewStore().Get(snapID)
	if !ok {
		return "", nil, webhost.ErrWebNotFound
	}
	pngBytes, err := svc.PreviewHost().CaptureFullPagePNG(ctx, toDeskWebLease(lease), snapID)
	if err != nil {
		return "", nil, mapDeskWebErr(err)
	}
	return cmp.Or(snap.SessionID, wctx.SessionID), pngBytes, nil
}

func (b *externalBackend) PreviewDrainDirty(
	_ context.Context,
	_ webhost.WebLease,
	wctx capabilities.ExternalWebContext,
	_ pluginapi.WebPreviewDrainDirtyRequest,
) (pluginapi.WebPreviewDrainDirtyResponse, error) {
	svc := b.service()
	if svc == nil {
		return pluginapi.WebPreviewDrainDirtyResponse{}, webhost.ErrWebHostClosed
	}
	changes := svc.PreviewStore().DrainDirtyStates(wctx.SessionID)
	out := make([]pluginapi.PreviewStateChangeView, 0, len(changes))
	for _, ch := range changes {
		out = append(out, pluginapi.PreviewStateChangeView{
			SnapshotID: ch.SnapshotID,
			Title:      ch.Title,
			State:      ch.State,
			Version:    ch.Version,
		})
	}
	return pluginapi.WebPreviewDrainDirtyResponse{SessionID: wctx.SessionID, Changes: out}, nil
}

func (b *externalBackend) PreviewControl(
	ctx context.Context,
	lease webhost.WebLease,
	wctx capabilities.ExternalWebContext,
	req pluginapi.WebPreviewControlRequest,
) (pluginapi.PreviewArtifactView, error) {
	svc := b.service()
	if svc == nil {
		return pluginapi.PreviewArtifactView{}, webhost.ErrWebHostClosed
	}
	snapID := strings.TrimSpace(req.SnapshotID)
	snap, ok := svc.PreviewStore().Get(snapID)
	if !ok {
		return pluginapi.PreviewArtifactView{}, webhost.ErrWebNotFound
	}
	deskLease := toDeskWebLease(lease)
	if req.MountSeq > 0 {
		surf := strings.TrimSpace(req.SurfaceID)
		if surf == "" {
			return pluginapi.PreviewArtifactView{}, webhost.ErrWebInvalidArgument
		}
		if curSeq := svc.CurrentSurfaceMountSeq(deskLease, surf); curSeq == 0 || curSeq != req.MountSeq {
			return pluginapi.PreviewArtifactView{}, webhost.ErrWebPermissionDenied
		}
	}
	ro := b.isReadOnlyForSnapshot(wctx, snap.SessionID)
	sid := cmp.Or(strings.TrimSpace(snap.SessionID), wctx.SessionID)
	switch strings.ToLower(strings.TrimSpace(req.Op)) {
	case "activate":
		if _, err := svc.PreviewHost().ActivateInChat(ctx, deskLease, sid, req.SurfaceID, snapID); err != nil {
			return pluginapi.PreviewArtifactView{}, mapDeskWebErr(err)
		}
	case "deactivate":
		svc.PreviewHost().DeactivateChatToPoster(snapID, false)
	case "move_to_panel":
		if _, err := svc.PreviewHost().MoveToPanel(ctx, deskLease, sid, req.SurfaceID, snapID); err != nil {
			return pluginapi.PreviewArtifactView{}, mapDeskWebErr(err)
		}
	case "return_from_panel":
		svc.PreviewHost().ReturnFromPanel(snapID)
	case "reload":
		if err := reloadExternalPreview(ctx, svc, deskLease, sid, req.SurfaceID, snapID); err != nil {
			return pluginapi.PreviewArtifactView{}, mapDeskWebErr(err)
		}
	case "resize":
		if req.Height > 0 {
			if ro {
				return pluginapi.PreviewArtifactView{}, webhost.ErrWebPermissionDenied
			}
			snap.Height = req.Height
			if _, err := svc.PreviewStore().Upsert(snap); err != nil {
				return pluginapi.PreviewArtifactView{}, mapDeskWebErr(err)
			}
		}
	case "toggle_tweaks":
		// PreviewHost 当前无持久化调参栏显隐态，此处仅触发 UI 刷新并回传最新快照。
	case "close":
		if ro {
			return pluginapi.PreviewArtifactView{}, webhost.ErrWebPermissionDenied
		}
		svc.PreviewHost().DisposeSnapshots(snapID)
	default:
		return pluginapi.PreviewArtifactView{}, webhost.ErrWebInvalidArgument
	}
	b.notifyPreview()
	if latest, exists := svc.PreviewStore().Get(snapID); exists {
		snap = latest
	}
	return toAPIPreviewArtifact(svc, snap, ro), nil
}

func reloadExternalPreview(
	ctx context.Context,
	svc *deskweb.Service,
	lease webpage.Lease,
	sid, surfaceID, snapID string,
) error {
	if live := svc.PreviewHost().LiveHandle(snapID); live != nil && !live.IsDestroyed() {
		return live.LoadURL(webprev.SnapshotURL(snapID))
	}
	if svc.PreviewHost().IsMovedToPanel(snapID) {
		_, err := svc.PreviewHost().MoveToPanel(ctx, lease, sid, surfaceID, snapID)
		return err
	}
	_, err := svc.PreviewHost().ActivateInChat(ctx, lease, sid, surfaceID, snapID)
	return err
}

func (b *externalBackend) PreviewDeleteSession(
	_ context.Context,
	_ webhost.WebLease,
	wctx capabilities.ExternalWebContext,
	_ pluginapi.WebPreviewDeleteSessionRequest,
) error {
	svc := b.service()
	if svc == nil {
		return webhost.ErrWebHostClosed
	}
	svc.OnSessionDeleted(wctx.SessionID)
	return nil
}

func (b *externalBackend) BrowserOpen(
	ctx context.Context,
	lease webhost.WebLease,
	wctx capabilities.ExternalWebContext,
	req pluginapi.WebBrowserOpenRequest,
) (pluginapi.WebBrowserOpenResponse, error) {
	svc := b.service()
	if svc == nil {
		return pluginapi.WebBrowserOpenResponse{}, webhost.ErrWebHostClosed
	}
	target, err := webpage.ResolveTarget(req.URL, webpage.PolicyOptions{CWD: wctx.CWD, DataDir: wctx.DataDir})
	if err != nil {
		return pluginapi.WebBrowserOpenResponse{}, mapDeskWebErr(err)
	}
	mgr := svc.BrowserManager()
	poolSID, actor := mgr.ResolveActor(wctx.SessionID, req.AgentID, req.AgentLabel)
	mgr.ApproveOrigin(poolSID, target.URL)
	info, _, err := mgr.OpenTabForActor(ctx, toDeskWebLease(lease), poolSID, req.SurfaceID, actor, target, req.NewTab, req.FromAgent)
	if err != nil {
		return pluginapi.WebBrowserOpenResponse{}, mapDeskWebErr(err)
	}
	return pluginapi.WebBrowserOpenResponse{Tab: toAPIBrowserTab(info)}, nil
}

func (b *externalBackend) BrowserAct(
	ctx context.Context,
	_ webhost.WebLease,
	wctx capabilities.ExternalWebContext,
	req pluginapi.WebBrowserActRequest,
) (pluginapi.WebBrowserActResponse, error) {
	svc := b.service()
	if svc == nil {
		return pluginapi.WebBrowserActResponse{}, webhost.ErrWebHostClosed
	}
	mgr := svc.BrowserManager()
	poolSID, actor := mgr.ResolveActor(wctx.SessionID, req.AgentID, req.AgentLabel)
	fromAgent := !req.UserInitiated
	info, handle, err := mgr.ResolveHandleForActor(ctx, poolSID, actor, req.TabID, fromAgent)
	if err != nil {
		return pluginapi.WebBrowserActResponse{}, mapDeskWebErr(err)
	}
	actReq := browserdata.ActRequest{
		Action:     req.Action,
		Selector:   req.Selector,
		Ref:        req.Ref,
		Text:       req.Text,
		Key:        req.Key,
		Script:     req.Script,
		X:          req.X,
		Y:          req.Y,
		ToX:        req.ToX,
		ToY:        req.ToY,
		ToRef:      req.ToRef,
		ToSelector: req.ToSelector,
		DX:         req.DX,
		DY:         req.DY,
		WaitMs:     req.WaitMs,
		TimeoutMs:  req.TimeoutMs,
		State:      req.State,
		Label:      req.Label,
	}
	out, err := handle.Act(ctx, actReq)
	if err != nil {
		return pluginapi.WebBrowserActResponse{}, mapDeskWebErr(err)
	}
	var valRaw json.RawMessage
	if out.Value != nil {
		if raw, mErr := json.Marshal(out.Value); mErr == nil {
			valRaw = raw
		}
	}
	return pluginapi.WebBrowserActResponse{
		TabID:            info.ID,
		Action:           req.Action,
		OK:               out.OK,
		Message:          out.Message,
		Value:            valRaw,
		TargetText:       out.TargetText,
		Occluded:         out.Occluded,
		OccludedBy:       out.OccludedBy,
		OccludedSelector: out.OccludedSelector,
		URL:              cmp.Or(handle.URL(), info.URL),
		Title:            cmp.Or(handle.Title(), info.Title),
	}, nil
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
		target, err := webpage.ResolveTarget(home, webpage.PolicyOptions{DataDir: wctx.DataDir})
		if err != nil {
			return pluginapi.WebBrowserTabsResponse{}, mapDeskWebErr(err)
		}
		mgr.ApproveOrigin(poolSID, target.URL)
		if _, _, err := mgr.OpenTabWithLease(ctx, toDeskWebLease(lease), poolSID, req.SurfaceID, target, true, req.FromAgent); err != nil {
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
	vp := deskweb.ViewportSpec{
		Preset: deskweb.ViewportPreset(req.Viewport.Preset),
		Width:  req.Viewport.Width,
		Height: req.Viewport.Height,
		Zoom:   req.Viewport.Zoom,
	}
	info, err := b.bridge.panelCtrl.UpdateViewport(ctx, wctx.SessionID, req.TabID, vp)
	if err != nil {
		return pluginapi.BrowserTabView{}, mapDeskWebErr(err)
	}
	return toAPIBrowserTab(info), nil
}

func (b *externalBackend) BrowserScreenshotPNG(
	ctx context.Context,
	_ webhost.WebLease,
	wctx capabilities.ExternalWebContext,
	req pluginapi.WebBrowserScreenshotRequest,
) (capabilities.ExternalBrowserScreenshot, error) {
	svc := b.service()
	if svc == nil {
		return capabilities.ExternalBrowserScreenshot{}, webhost.ErrWebHostClosed
	}
	mgr := svc.BrowserManager()
	poolSID, actor := mgr.ResolveActor(wctx.SessionID, req.AgentID, req.AgentLabel)
	info, handle, err := mgr.ResolveHandleForActor(ctx, poolSID, actor, req.TabID, true)
	if err != nil {
		return capabilities.ExternalBrowserScreenshot{}, mapDeskWebErr(err)
	}
	shot, err := handle.Screenshot(ctx)
	if err != nil {
		return capabilities.ExternalBrowserScreenshot{}, mapDeskWebErr(err)
	}
	return capabilities.ExternalBrowserScreenshot{
		TabID:  info.ID,
		URL:    cmp.Or(shot.URL, handle.URL(), info.URL),
		Title:  cmp.Or(shot.Title, handle.Title(), info.Title),
		Width:  cmp.Or(shot.Width, info.Viewport.Width),
		Height: cmp.Or(shot.Height, info.Viewport.Height),
		PNG:    shot.PNG,
	}, nil
}

func (b *externalBackend) SaveBrowserScreenshot(wctx capabilities.ExternalWebContext, savePath string, pngBytes []byte) (string, error) {
	if b == nil || b.bridge == nil || b.bridge.isClosing() {
		return "", webhost.ErrWebHostClosed
	}
	saved, err := webtools.SaveBrowserScreenshotToFile(wctx.CWD, "", cmp.Or(wctx.DataDir, b.bridge.deps.App.DataDir), savePath, pngBytes)
	return saved, mapDeskWebErr(err)
}

func (b *externalBackend) ResolveSessionForTab(preferredSID, tabID string) string {
	svc := b.service()
	if svc == nil || svc.BrowserManager() == nil {
		return preferredSID
	}
	poolSID, _ := panelctrl.ResolveBrowserWorkspacePool(b.bridge.deps.App.RT.Data.Store, preferredSID)
	return svc.BrowserManager().ResolveSessionForTab(poolSID, tabID)
}

// RevokeLease 仅撤销已存在服务中的租约，绝不隐式创建新 WebService。
func (b *externalBackend) RevokeLease(lease webhost.WebLease) {
	if b == nil || b.bridge == nil {
		return
	}
	if svc := b.bridge.svc.Load(); svc != nil {
		svc.RevokeLease(toDeskWebLease(lease))
	}
}

// IsLeaseRevoked 仅只读查询已存在服务中的租约撤销态，关闭期间返回 true 且绝不隐式创建服务。
func (b *externalBackend) IsLeaseRevoked(lease webhost.WebLease) bool {
	if b == nil || b.bridge == nil || b.bridge.isClosing() {
		return true
	}
	if svc := b.bridge.svc.Load(); svc != nil {
		return svc.IsLeaseRevoked(toDeskWebLease(lease))
	}
	return false
}
