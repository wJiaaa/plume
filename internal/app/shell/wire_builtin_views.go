// wire_builtin_views.go 是全部 13 项内置原生视图（V06–V14/V13b、V18、V26–V27）在生产代码中的唯一静态注册位置，
// 并提供面向外部插件受控 Web 能力的薄后端适配器 deskWebExternalBackend（实现 capabilities.ExternalWebOps）。
package shell

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/app/chat/composer"
	deskweb "plume/internal/app/desktop/bridge/web"
	panelctrl "plume/internal/app/desktop/bridge/web/panelctrl"
	webtools "plume/internal/app/desktop/bridge/web/tools"
	viewsbots "plume/internal/app/pluginviews/collab/bots"
	viewssidechat "plume/internal/app/pluginviews/collab/sidechat"
	viewsspawn "plume/internal/app/pluginviews/collab/spawnsession"
	viewssubagents "plume/internal/app/pluginviews/collab/subagents"
	viewsimage "plume/internal/app/pluginviews/ops/image"
	"plume/internal/app/shell/pluginops/capabilities"
	"plume/internal/app/shell/pluginui"
	"plume/internal/app/state"
	"plume/internal/app/state/extensions/browserdata"
	"plume/internal/core/session"
	collabbots "plume/internal/plugin/builtin/collab/bots"
	collabsidechat "plume/internal/plugin/builtin/collab/sidechat"
	collabspawnsession "plume/internal/plugin/builtin/collab/spawnsession"
	collabsubagents "plume/internal/plugin/builtin/collab/subagents"
	opsimage "plume/internal/plugin/builtin/ops/image"
	"plume/internal/plugin/runtime/capext/webhost"
	"plume/internal/ui/engines/pluginsurface"
)

// bindBuiltinNativeViews 在 pluginui.Manager 上一次性静态登记全部 13 项内置插件原生视图入口（V06–V14/V13b、V18、V26–V27）。
func (a *app) bindBuiltinNativeViews(mgr *pluginui.Manager) error {
	if a == nil || mgr == nil {
		return pluginui.ErrManagerClosed
	}
	reg := func(pid string, slot pluginapi.UISlotKind, slotID string, fn pluginui.NativeViewRenderer) error {
		return mgr.RegisterNativeView(pluginui.NativeViewKey{PluginID: pid, Slot: slot, SlotID: slotID}, fn)
	}

	subOverlay := func(v pluginsurface.View) func(bool) {
		return func(open bool) { mgr.SetSurfaceOverlayOpen(v.SurfaceID, open) }
	}

	return errors.Join(
		// V06–V14 及 V13b：协作派生、侧聊与子智能体
		reg(collabspawnsession.PluginID, pluginapi.UISlotRequestCard, collabspawnsession.OfferRequestSlotID, func(v pluginsurface.View) {
			viewsspawn.BuildOffer(v, a.collab.NewSpawnSessionViewDeps(v))
		}),
		reg(collabspawnsession.PluginID, pluginapi.UISlotToolCard, collabspawnsession.SpawnToolCardSlotID, func(v pluginsurface.View) {
			viewsspawn.BuildToolCard(v, a.collab.NewSpawnSessionViewDeps(v))
		}),
		reg(collabspawnsession.PluginID, pluginapi.UISlotComposerAbove, collabspawnsession.ComposerAboveSlotID, func(v pluginsurface.View) {
			viewsspawn.BuildComposer(v, a.collab.NewSpawnSessionViewDeps(v))
		}),
		reg(collabsidechat.PluginID, pluginapi.UISlotPanel, collabsidechat.PanelSlotID, func(v pluginsurface.View) {
			deps := a.collab.NewSideChatViewDeps(v)
			deps.BuildPendingComposer = func() { composer.BuildPendingChildComposer(&a.App) }
			viewssidechat.BuildPanel(v, deps)
		}),
		reg(collabsidechat.PluginID, pluginapi.UISlotToolCard, collabsidechat.DispatchCardSlotID, func(v pluginsurface.View) {
			viewssidechat.BuildDispatch(v, a.collab.NewSideChatViewDeps(v))
		}),
		reg(collabsidechat.PluginID, pluginapi.UISlotNativeSettings, collabsidechat.SettingsSlotID, func(v pluginsurface.View) {
			viewssidechat.BuildSettings(v, a.collab.NewSideChatViewDeps(v))
		}),
		reg(collabsubagents.PluginID, pluginapi.UISlotPanel, collabsubagents.PanelSlotID, func(v pluginsurface.View) {
			viewssubagents.BuildPanel(v, a.collab.NewSubagentsViewDeps(v, subOverlay(v)))
		}),
		reg(collabsubagents.PluginID, pluginapi.UISlotToolCard, collabsubagents.ToolCardSlotID, func(v pluginsurface.View) {
			viewssubagents.BuildTask(v, a.collab.NewSubagentsViewDeps(v, subOverlay(v)))
		}),
		reg(collabsubagents.PluginID, pluginapi.UISlotAgentDelivery, collabsubagents.DeliverySlotID, func(v pluginsurface.View) {
			viewssubagents.BuildDelivery(v, a.collab.NewSubagentsViewDeps(v, subOverlay(v)))
		}),
		reg(collabsubagents.PluginID, pluginapi.UISlotNativeSettings, collabsubagents.SettingsSlotID, func(v pluginsurface.View) {
			viewssubagents.BuildSettings(v, a.collab.NewSubagentsViewDeps(v, subOverlay(v)))
		}),

		// V18：对话流生图工具卡
		reg(opsimage.PluginID, pluginapi.UISlotToolCard, "image-card", func(v pluginsurface.View) {
			viewsimage.BuildCard(v, a.actions.ImageCardDeps(v))
		}),

		// V26–V27：「拍档」主页、顶行页头与左栏；通用能力走 NativeHost，动物头像作为拍档专属依赖单独注入
		reg(collabbots.PluginID, pluginapi.UISlotPage, collabbots.RailPageID, func(v pluginsurface.View) {
			av := a.collab.AnimalAvatars()
			viewsbots.BuildPage(v, viewsbots.Deps{
				NativeHost:   a.collab.NativeHost(v),
				Avatar:       viewsbots.AvatarHost{Keys: av.Keys, Bitmap: av.Bitmap, Name: av.Name},
				HostedHeader: true,
			})
		}),
		func() error {
			a.registerRailPageHeader(collabbots.PluginID, collabbots.RailPageID, func(v pluginsurface.View) {
				av := a.collab.AnimalAvatars()
				viewsbots.BuildTopHeader(v, viewsbots.Deps{
					NativeHost:   a.collab.NativeHost(v),
					Avatar:       viewsbots.AvatarHost{Keys: av.Keys, Bitmap: av.Bitmap, Name: av.Name},
					HostedHeader: true,
				})
			})
			return nil
		}(),
		reg(collabbots.PluginID, pluginapi.UISlotPageSidebar, collabbots.SidebarSlotID, func(v pluginsurface.View) {
			av := a.collab.AnimalAvatars()
			viewsbots.BuildSidebar(v, viewsbots.Deps{
				NativeHost: a.collab.NativeHost(v),
				Avatar:     viewsbots.AvatarHost{Keys: av.Keys, Bitmap: av.Bitmap, Name: av.Name},
			})
		}),
	)
}

type deskWebExternalBackend struct {
	app *app
}

var _ capabilities.ExternalWebOps = (*deskWebExternalBackend)(nil)

func (b *deskWebExternalBackend) service() *deskweb.Service {
	if b == nil || b.app == nil {
		return nil
	}
	return b.app.ensureWebService()
}

func toDeskWebLease(lease webhost.WebLease) deskweb.Lease {
	norm := lease.Normalized()
	return deskweb.Lease{PluginID: norm.PluginID, InstanceGen: norm.InstanceGen}
}

func mapDeskWebErr(err error) error {
	if err == nil {
		return nil
	}
	var schemeErr *deskweb.SchemeBlockedError
	switch {
	case errors.Is(err, deskweb.ErrLeaseRevoked):
		return webhost.ErrLeaseRevoked
	case errors.Is(err, deskweb.ErrDriverUnavailable), errors.Is(err, errors.ErrUnsupported):
		return webhost.ErrWebUnsupported
	case errors.Is(err, deskweb.ErrTabNotFound), errors.Is(err, deskweb.ErrSnapshotNotFound), errors.Is(err, os.ErrNotExist):
		return webhost.ErrWebNotFound
	case errors.Is(err, deskweb.ErrCaptureBusy), errors.Is(err, deskweb.ErrPreviewBusy):
		return webhost.ErrWebBusy
	case errors.As(err, &schemeErr), errors.Is(err, deskweb.ErrSensitivePath),
		errors.Is(err, deskweb.ErrPathTraversal), errors.Is(err, deskweb.ErrSendUntrusted),
		errors.Is(err, deskweb.ErrSendReadOnly), errors.Is(err, os.ErrPermission):
		return webhost.ErrWebPermissionDenied
	case errors.Is(err, deskweb.ErrEmptyTarget), errors.Is(err, deskweb.ErrInvalidLocalHTML),
		errors.Is(err, deskweb.ErrInvalidSnapshotID), errors.Is(err, deskweb.ErrInvalidSource),
		errors.Is(err, deskweb.ErrLocalHTMLRejected), errors.Is(err, deskweb.ErrStateTooLarge),
		errors.Is(err, deskweb.ErrInvalidStateJSON), errors.Is(err, deskweb.ErrTweakLimitExceeded),
		errors.Is(err, deskweb.ErrSendTooLong), errors.Is(err, deskweb.ErrPublishUnchecked),
		errors.Is(err, deskweb.ErrSnapshotTooTall), errors.Is(err, deskweb.ErrSnapshotTooLarge),
		errors.Is(err, webtools.ErrScreenshotWorkspaceRequired):
		return webhost.ErrWebInvalidArgument
	default:
		return err
	}
}

func toAPIPreviewArtifact(snap deskweb.PreviewSnapshot, inPanel, readOnly bool) pluginapi.PreviewArtifactView {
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
		SourceKind: string(snap.SourceKind), Height: snap.Height,
		Checked: snap.Checked, CheckedOK: snap.CheckedOK,
		LastCheckErrors: append([]string(nil), snap.LastCheckErrors...),
		Published:       snap.Published, InPanel: inPanel, ReadOnly: readOnly,
		State: snap.State, Tweak: tweak, StateVersion: snap.StateVersion,
		DirtyForModel: snap.DirtyForModel, UpdatedAtUnix: snap.UpdatedAt.Unix(),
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

func (b *deskWebExternalBackend) PreviewCreate(
	ctx context.Context,
	lease webhost.WebLease,
	wctx capabilities.ExternalWebContext,
	req pluginapi.WebPreviewCreateRequest,
) (pluginapi.WebPreviewCreateResponse, []byte, error) {
	svc := b.service()
	if svc == nil {
		return pluginapi.WebPreviewCreateResponse{}, nil, webhost.ErrWebHostClosed
	}
	snap, chk, err := svc.PreviewHost().CreateOrUpdate(ctx, toDeskWebLease(lease), deskweb.PreviewCreateRequest{
		ID: req.SnapshotID, SessionID: wctx.SessionID, Title: req.Title,
		HTML: req.HTML, Files: req.Files, Path: req.Path,
		Height: req.Height, Check: req.Check, State: req.State, CWD: wctx.CWD,
	})
	if err != nil {
		return pluginapi.WebPreviewCreateResponse{}, nil, mapDeskWebErr(err)
	}
	resp := pluginapi.WebPreviewCreateResponse{
		Artifact: toAPIPreviewArtifact(snap, svc.PreviewHost().IsMovedToPanel(snap.ID), wctx.ReadOnly),
		OK:       true,
	}
	var posterPNG []byte
	if chk != nil {
		resp.OK = chk.OK()
		resp.Exceptions = append([]string(nil), chk.Exceptions...)
		resp.ConsoleErrors = append([]string(nil), chk.ConsoleErrors...)
		posterPNG = chk.ScreenshotPNG
	}
	if len(posterPNG) == 0 {
		posterPNG = svc.PreviewHost().PosterPNG(snap.ID)
	}
	return resp, posterPNG, nil
}

func (b *deskWebExternalBackend) PreviewGet(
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
	return toAPIPreviewArtifact(snap, svc.PreviewHost().IsMovedToPanel(snap.ID), wctx.ReadOnly), nil
}

func (b *deskWebExternalBackend) PreviewList(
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
		items = append(items, toAPIPreviewArtifact(snap, svc.PreviewHost().IsMovedToPanel(snap.ID), wctx.ReadOnly))
	}
	return pluginapi.WebPreviewListResponse{Items: items, Limit: limit}, nil
}

func (b *deskWebExternalBackend) PreviewSetTweaks(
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
	if _, ok := svc.PreviewStore().Get(snapID); !ok {
		return pluginapi.PreviewArtifactView{}, webhost.ErrWebNotFound
	}
	if req.Reset {
		svc.PreviewHost().ResetTweaks(snapID, req.Values)
	} else {
		for k, v := range req.Values {
			svc.PreviewHost().UpdateTweakValue(snapID, k, v)
		}
	}
	raw, _ := json.Marshal(req.Values)
	snap, err := svc.PreviewStore().UpdateState(snapID, raw, !req.Reset)
	if err != nil {
		return pluginapi.PreviewArtifactView{}, mapDeskWebErr(err)
	}
	return toAPIPreviewArtifact(snap, svc.PreviewHost().IsMovedToPanel(snap.ID), wctx.ReadOnly), nil
}

func (b *deskWebExternalBackend) PreviewCapturePNG(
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

func (b *deskWebExternalBackend) PreviewDrainDirty(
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

func (b *deskWebExternalBackend) PreviewControl(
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
	switch strings.ToLower(strings.TrimSpace(req.Op)) {
	case "move_to_panel":
		if _, err := svc.PreviewHost().MoveToPanel(ctx, toDeskWebLease(lease), wctx.SessionID, req.SurfaceID, snapID); err != nil {
			return pluginapi.PreviewArtifactView{}, mapDeskWebErr(err)
		}
	case "return_to_chat":
		svc.PreviewHost().ReturnFromPanel(snapID)
	case "deactivate_chat":
		svc.PreviewHost().DeactivateChatToPoster(snapID, false)
	case "close":
		svc.PreviewHost().DisposeSnapshots(snapID)
	case "reload":
		svc.PreviewHost().DisposeSnapshots(snapID)
	default:
		return pluginapi.PreviewArtifactView{}, webhost.ErrWebInvalidArgument
	}
	return toAPIPreviewArtifact(snap, svc.PreviewHost().IsMovedToPanel(snap.ID), wctx.ReadOnly), nil
}

func (b *deskWebExternalBackend) PreviewDeleteSession(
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

func (b *deskWebExternalBackend) BrowserOpen(
	ctx context.Context,
	lease webhost.WebLease,
	wctx capabilities.ExternalWebContext,
	req pluginapi.WebBrowserOpenRequest,
) (pluginapi.WebBrowserOpenResponse, error) {
	svc := b.service()
	if svc == nil {
		return pluginapi.WebBrowserOpenResponse{}, webhost.ErrWebHostClosed
	}
	target, err := deskweb.ResolveTarget(req.URL, deskweb.PolicyOptions{CWD: wctx.CWD, DataDir: wctx.DataDir})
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

func (b *deskWebExternalBackend) BrowserAct(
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

func (b *deskWebExternalBackend) BrowserTabs(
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
		target, err := deskweb.ResolveTarget(home, deskweb.PolicyOptions{DataDir: wctx.DataDir})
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

func (b *deskWebExternalBackend) BrowserViewport(
	ctx context.Context,
	_ webhost.WebLease,
	wctx capabilities.ExternalWebContext,
	req pluginapi.WebBrowserViewportRequest,
) (pluginapi.BrowserTabView, error) {
	if b.app == nil || b.app.webPanelCtrl == nil {
		return pluginapi.BrowserTabView{}, webhost.ErrWebHostClosed
	}
	vp := deskweb.ViewportSpec{
		Preset: deskweb.ViewportPreset(req.Viewport.Preset),
		Width:  req.Viewport.Width,
		Height: req.Viewport.Height,
		Zoom:   req.Viewport.Zoom,
	}
	info, err := b.app.webPanelCtrl.UpdateViewport(ctx, wctx.SessionID, req.TabID, vp)
	if err != nil {
		return pluginapi.BrowserTabView{}, mapDeskWebErr(err)
	}
	return toAPIBrowserTab(info), nil
}

func (b *deskWebExternalBackend) BrowserScreenshotPNG(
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

func (b *deskWebExternalBackend) SaveBrowserScreenshot(wctx capabilities.ExternalWebContext, savePath string, pngBytes []byte) (string, error) {
	if b == nil || b.app == nil || b.app.closing.Load() {
		return "", webhost.ErrWebHostClosed
	}
	saved, err := webtools.SaveBrowserScreenshotToFile(wctx.CWD, "", cmp.Or(wctx.DataDir, b.app.DataDir), savePath, pngBytes)
	return saved, mapDeskWebErr(err)
}

func (b *deskWebExternalBackend) ResolveSessionForTab(preferredSID, tabID string) string {
	svc := b.service()
	if svc == nil || svc.BrowserManager() == nil {
		return preferredSID
	}
	poolSID, _ := panelctrl.ResolveBrowserWorkspacePool(b.app.RT.Data.Store, preferredSID)
	return svc.BrowserManager().ResolveSessionForTab(poolSID, tabID)
}

func (b *deskWebExternalBackend) RevokeLease(lease webhost.WebLease) {
	if svc := b.app.webSvc.Load(); svc != nil {
		svc.RevokeLease(toDeskWebLease(lease))
	}
}

func (b *deskWebExternalBackend) IsLeaseRevoked(lease webhost.WebLease) bool {
	if b == nil || b.app == nil || b.app.closing.Load() {
		return true
	}
	if svc := b.app.webSvc.Load(); svc != nil {
		return svc.IsLeaseRevoked(toDeskWebLease(lease))
	}
	return false
}

// openHiddenStandaloneSession 在不破坏 IsHiddenSubsession 主舞台隔离的前提下，
// 将指向 plume.bots 独立会话的跨会话来信跳转路由至拍档独立页并聚焦对应拍档。
func (a *app) openHiddenStandaloneSession(sessionID string) bool {
	if a == nil {
		return false
	}
	sid := strings.TrimSpace(sessionID)
	sum, ok := a.FindSession(sid)
	if !ok || sum.SessionKind() != session.SessionKindStandalone || strings.TrimSpace(sum.Owner) != collabbots.PluginID {
		return false
	}
	pageID := "ext:" + collabbots.PluginID + ":" + collabbots.RailPageID
	if a.extUI == nil || !a.extUI.HasRailPage(pageID) {
		return false
	}
	viewsbots.FocusSession(state.MainWindowID, sid)
	a.actions.OpenRailPage(pageID)
	return true
}
