// web_adapter.go 在 pluginops/capabilities 中实现面向外部插件的极薄 webhost.WebHost 适配器。
// 该适配器仅依赖 DesktopDeps 注入的纯 Go 窄端口 ExternalWebOps（零垂直业务域导入），
// 统一补齐会话解析、CWD 解析、只读会话拦截（A018）、媒体库 PNG 落盘、剪贴板写入与安全截图文件保存。
package capabilities

import (
	"bytes"
	"cmp"
	"context"
	"image/png"
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/app/shell/turnhost/sessionops"
	"plume/internal/plugin/runtime/capext/webhost"
)

// ExternalWebContext 描述单次受控外部 Web 能力调用经宿主解析后的会话、工作目录与只读上下文。
type ExternalWebContext struct {
	SessionID string
	CWD       string
	DataDir   string
	ReadOnly  bool
}

// ExternalBrowserScreenshot 描述外部浏览器截屏动作返回的原始 PNG 字节与脱敏页面元数据。
type ExternalBrowserScreenshot struct {
	TabID  string
	URL    string
	Title  string
	Width  int
	Height int
	PNG    []byte
}

// ExternalWebOps 是桌面 WebView 服务向 pluginops/capabilities 暴露的最小纯 Go 端口，
// 避免 capabilities 直接导入 internal/app/desktop/**，保持零垂直业务域耦合。
type ExternalWebOps interface {
	PreviewCreate(
		ctx context.Context,
		lease webhost.WebLease,
		wctx ExternalWebContext,
		req pluginapi.WebPreviewCreateRequest,
	) (resp pluginapi.WebPreviewCreateResponse, posterPNG []byte, err error)
	PreviewGet(ctx context.Context, lease webhost.WebLease, wctx ExternalWebContext, req pluginapi.WebPreviewGetRequest) (pluginapi.PreviewArtifactView, error)
	PreviewList(ctx context.Context, lease webhost.WebLease, wctx ExternalWebContext, req pluginapi.WebPreviewListRequest) (pluginapi.WebPreviewListResponse, error)
	PreviewSetTweaks(ctx context.Context, lease webhost.WebLease, wctx ExternalWebContext, req pluginapi.WebPreviewSetTweaksRequest) (pluginapi.PreviewArtifactView, error)
	PreviewCapturePNG(ctx context.Context, lease webhost.WebLease, wctx ExternalWebContext, req pluginapi.WebPreviewCaptureRequest) (sessionID string, pngBytes []byte, err error)
	PreviewDrainDirty(ctx context.Context, lease webhost.WebLease, wctx ExternalWebContext, req pluginapi.WebPreviewDrainDirtyRequest) (pluginapi.WebPreviewDrainDirtyResponse, error)
	PreviewControl(ctx context.Context, lease webhost.WebLease, wctx ExternalWebContext, req pluginapi.WebPreviewControlRequest) (pluginapi.PreviewArtifactView, error)
	PreviewDeleteSession(ctx context.Context, lease webhost.WebLease, wctx ExternalWebContext, req pluginapi.WebPreviewDeleteSessionRequest) error

	BrowserOpen(ctx context.Context, lease webhost.WebLease, wctx ExternalWebContext, req pluginapi.WebBrowserOpenRequest) (pluginapi.WebBrowserOpenResponse, error)
	BrowserAct(ctx context.Context, lease webhost.WebLease, wctx ExternalWebContext, req pluginapi.WebBrowserActRequest) (pluginapi.WebBrowserActResponse, error)
	BrowserTabs(ctx context.Context, lease webhost.WebLease, wctx ExternalWebContext, req pluginapi.WebBrowserTabsRequest) (pluginapi.WebBrowserTabsResponse, error)
	BrowserViewport(ctx context.Context, lease webhost.WebLease, wctx ExternalWebContext, req pluginapi.WebBrowserViewportRequest) (pluginapi.BrowserTabView, error)
	BrowserScreenshotPNG(ctx context.Context, lease webhost.WebLease, wctx ExternalWebContext, req pluginapi.WebBrowserScreenshotRequest) (ExternalBrowserScreenshot, error)
	SaveBrowserScreenshot(wctx ExternalWebContext, savePath string, pngBytes []byte) (string, error)

	ResolveSessionForTab(preferredSID, tabID string) string
	RevokeLease(lease webhost.WebLease)
	IsLeaseRevoked(lease webhost.WebLease) bool
}

// WebAdapter 将 Desktop 与窄端口 ExternalWebOps 适配为 capext 所需的 webhost.WebHost。
type WebAdapter struct {
	desktop *Desktop
	ops     ExternalWebOps
}

var _ webhost.WebHost = (*WebAdapter)(nil)

// WebHost 返回面向外部插件的受控 webhost.WebHost 适配器；未注入 ExternalWeb 时返回 nil。
func (d *Desktop) WebHost() webhost.WebHost {
	if d == nil || d.deps.ExternalWeb == nil {
		return nil
	}
	return &WebAdapter{desktop: d, ops: d.deps.ExternalWeb}
}

func (a *WebAdapter) activeSessionID(ctx context.Context, explicit string) string {
	if sid := strings.TrimSpace(explicit); sid != "" {
		return sid
	}
	if sid := webhost.WebSessionIDFromContext(ctx); sid != "" {
		return sid
	}
	if a.desktop != nil && a.desktop.rt != nil {
		if sid := strings.TrimSpace(a.desktop.rt.CurrentSessionID()); sid != "" {
			return sid
		}
	}
	var active string
	if a.desktop != nil {
		_ = a.desktop.runUI(ctx, func() {
			active = strings.TrimSpace(a.desktop.app.ActiveSessionID())
		})
	}
	return active
}

func (a *WebAdapter) resolveCWD(ctx context.Context, sid string) string {
	if a.desktop == nil {
		return ""
	}
	var cwd string
	if err := a.desktop.runUI(ctx, func() {
		if sid != "" {
			cwd = strings.TrimSpace(a.desktop.app.SessionCWD(sid))
		}
		if cwd == "" {
			cwd = strings.TrimSpace(a.desktop.app.CurrentSessionCWD())
		}
	}); err == nil && cwd != "" {
		return cwd
	}
	if a.desktop.store != nil && sid != "" {
		if sum, err := a.desktop.store.Get(ctx, sid); err == nil {
			return strings.TrimSpace(sum.CWD)
		}
	}
	return ""
}

func (a *WebAdapter) isReadOnly(ctx context.Context, sid string) bool {
	if a.desktop == nil || strings.TrimSpace(sid) == "" {
		return false
	}
	if a.desktop.deps.IsSessionReadOnly != nil {
		return a.desktop.deps.IsSessionReadOnly(sid)
	}
	var ro bool
	_ = a.desktop.runUI(ctx, func() {
		if sum, ok := a.desktop.app.FindSession(sid); ok && sum.Archived {
			ro = true
		}
	})
	return ro
}

func (a *WebAdapter) webContext(ctx context.Context, explicitSID string) ExternalWebContext {
	sid := a.activeSessionID(ctx, explicitSID)
	dataDir := ""
	if a.desktop != nil && a.desktop.Backend != nil {
		dataDir = a.desktop.dataDir
	}
	return ExternalWebContext{
		SessionID: sid,
		CWD:       a.resolveCWD(ctx, sid),
		DataDir:   dataDir,
		ReadOnly:  a.isReadOnly(ctx, sid),
	}
}

// callerContext 给出插件这次请求可以操作的会话。会话编号是插件写的，所以只认三种：所在的工具调用、插件自己的会话、
// 没有工具调用时界面上正显示或正在运行的会话；其余一律当作找不到，不透露它是否存在。
func (a *WebAdapter) callerContext(ctx context.Context, lease webhost.WebLease, explicitSID string) (ExternalWebContext, error) {
	sid := a.activeSessionID(ctx, explicitSID)
	bound := webhost.ApprovalCallFromContext(ctx).SessionID
	switch {
	case sid == "" || sid == bound || a.ownsSession(ctx, lease.PluginID, sid):
	case bound == "" && a.sessionInUse(ctx, sid):
	default:
		return ExternalWebContext{}, webhost.ErrWebNotFound
	}
	return a.webContext(ctx, sid), nil
}

func (a *WebAdapter) ownsSession(ctx context.Context, pluginID, sid string) bool {
	if a.desktop == nil || a.desktop.Backend == nil || a.desktop.store == nil || strings.TrimSpace(pluginID) == "" {
		return false
	}
	sum, err := a.desktop.store.Get(ctx, sid)
	return err == nil && strings.EqualFold(strings.TrimSpace(sum.Owner), strings.TrimSpace(pluginID))
}

func (a *WebAdapter) sessionInUse(ctx context.Context, sid string) bool {
	if a.desktop == nil {
		return false
	}
	inUse := false
	err := a.desktop.runUI(ctx, func() {
		st := CollectSessionStatusSnaps(a.desktop.app)[sid]
		inUse = st.Active || st.Running
	})
	return err == nil && inUse
}

func (a *WebAdapter) browserContext(ctx context.Context, lease webhost.WebLease, explicitSID, tabID string) (ExternalWebContext, error) {
	preferred := a.activeSessionID(ctx, explicitSID)
	sid := preferred
	if a.ops != nil && strings.TrimSpace(tabID) != "" {
		if resolved := strings.TrimSpace(a.ops.ResolveSessionForTab(preferred, tabID)); resolved != "" {
			sid = resolved
		}
	}
	return a.callerContext(ctx, lease, sid)
}

func (a *WebAdapter) savePNGMedia(ctx context.Context, sessionID string, raw []byte) (string, int, int, error) {
	if len(raw) == 0 {
		return "", 0, 0, nil
	}
	var w, ht int
	if cfg, err := png.DecodeConfig(bytes.NewReader(raw)); err == nil {
		w, ht = cfg.Width, cfg.Height
	}
	if a.desktop == nil || a.desktop.Backend == nil {
		return "", w, ht, webhost.ErrWebHostClosed
	}
	sid := cmp.Or(strings.TrimSpace(sessionID), sessionops.ScreenCaptureMediaSessionID)
	store := sessionops.PluginMediaStore{DataDir: a.desktop.dataDir, Store: a.desktop.store}
	ref, err := store.Save(ctx, sid, "image/png", raw)
	if err != nil {
		return "", w, ht, err
	}
	return ref, w, ht, nil
}

// PreviewCreate 创建或更新交互网页预览快照，并将离屏预检首帧海报存入插件媒体库。
func (a *WebAdapter) PreviewCreate(
	ctx context.Context,
	lease webhost.WebLease,
	req pluginapi.WebPreviewCreateRequest,
) (pluginapi.WebPreviewCreateResponse, error) {
	if a == nil || a.ops == nil {
		return pluginapi.WebPreviewCreateResponse{}, webhost.ErrWebHostClosed
	}
	wctx, err := a.callerContext(ctx, lease, req.SessionID)
	if err != nil {
		return pluginapi.WebPreviewCreateResponse{}, err
	}
	resp, posterPNG, err := a.ops.PreviewCreate(ctx, lease, wctx, req)
	if err != nil {
		return pluginapi.WebPreviewCreateResponse{}, err
	}
	if len(posterPNG) > 0 {
		sid := cmp.Or(strings.TrimSpace(resp.Artifact.SessionID), wctx.SessionID)
		if ref, w, _, sErr := a.savePNGMedia(ctx, sid, posterPNG); sErr == nil && ref != "" {
			resp.ScreenshotRef = ref
			resp.Artifact.PosterMediaRef = ref
			if resp.Width == 0 {
				resp.Width = w
			}
		}
	}
	return resp, nil
}

// PreviewGet 按快照 ID 读取交互网页脱敏制品视图。
func (a *WebAdapter) PreviewGet(
	ctx context.Context,
	lease webhost.WebLease,
	req pluginapi.WebPreviewGetRequest,
) (pluginapi.PreviewArtifactView, error) {
	if a == nil || a.ops == nil {
		return pluginapi.PreviewArtifactView{}, webhost.ErrWebHostClosed
	}
	wctx, err := a.callerContext(ctx, lease, "")
	if err != nil {
		return pluginapi.PreviewArtifactView{}, err
	}
	return a.ops.PreviewGet(ctx, lease, wctx, req)
}

// PreviewList 分页列举会话内的交互网页快照列表。
func (a *WebAdapter) PreviewList(
	ctx context.Context,
	lease webhost.WebLease,
	req pluginapi.WebPreviewListRequest,
) (pluginapi.WebPreviewListResponse, error) {
	if a == nil || a.ops == nil {
		return pluginapi.WebPreviewListResponse{}, webhost.ErrWebHostClosed
	}
	wctx, err := a.callerContext(ctx, lease, req.SessionID)
	if err != nil {
		return pluginapi.WebPreviewListResponse{}, err
	}
	return a.ops.PreviewList(ctx, lease, wctx, req)
}

// PreviewSetTweaks 更新交互网页调参、状态并按需向会话发送消息（只读会话严格阻断写操作）。
func (a *WebAdapter) PreviewSetTweaks(
	ctx context.Context,
	lease webhost.WebLease,
	req pluginapi.WebPreviewSetTweaksRequest,
) (pluginapi.PreviewArtifactView, error) {
	if a == nil || a.ops == nil {
		return pluginapi.PreviewArtifactView{}, webhost.ErrWebHostClosed
	}
	wctx, err := a.callerContext(ctx, lease, "")
	if err != nil {
		return pluginapi.PreviewArtifactView{}, err
	}
	art, err := a.ops.PreviewSetTweaks(ctx, lease, wctx, req)
	if err != nil {
		return pluginapi.PreviewArtifactView{}, err
	}
	if sendText := strings.TrimSpace(req.SendText); sendText != "" && a.desktop != nil {
		sid := cmp.Or(strings.TrimSpace(art.SessionID), wctx.SessionID)
		if a.isReadOnly(ctx, sid) {
			return pluginapi.PreviewArtifactView{}, webhost.ErrWebPermissionDenied
		}
		if _, err := a.desktop.SendSession(ctx, sid, sendText); err != nil {
			return pluginapi.PreviewArtifactView{}, err
		}
	}
	return art, nil
}

// PreviewCapture 截取交互网页海报或整页 PNG 存入插件媒体库，整页模式同步写入剪贴板。
func (a *WebAdapter) PreviewCapture(
	ctx context.Context,
	lease webhost.WebLease,
	req pluginapi.WebPreviewCaptureRequest,
) (pluginapi.WebPreviewCaptureResponse, error) {
	if a == nil || a.ops == nil {
		return pluginapi.WebPreviewCaptureResponse{}, webhost.ErrWebHostClosed
	}
	wctx, err := a.callerContext(ctx, lease, "")
	if err != nil {
		return pluginapi.WebPreviewCaptureResponse{}, err
	}
	sid, pngBytes, err := a.ops.PreviewCapturePNG(ctx, lease, wctx, req)
	if err != nil {
		return pluginapi.WebPreviewCaptureResponse{}, err
	}
	ref, w, ht, err := a.savePNGMedia(ctx, cmp.Or(sid, wctx.SessionID), pngBytes)
	if err != nil {
		return pluginapi.WebPreviewCaptureResponse{}, err
	}
	if req.FullPage && a.desktop != nil && a.desktop.deps.WriteClipboardPNG != nil {
		if err := a.desktop.deps.WriteClipboardPNG(pngBytes); err != nil {
			return pluginapi.WebPreviewCaptureResponse{}, err
		}
	}
	return pluginapi.WebPreviewCaptureResponse{
		SnapshotID: req.SnapshotID,
		MediaRef:   ref,
		MIME:       "image/png",
		Width:      w,
		Height:     ht,
		Bytes:      int64(len(pngBytes)),
	}, nil
}

// PreviewDrainDirty 原子取出指定会话待注入下一轮模型上下文的预览状态变更。
func (a *WebAdapter) PreviewDrainDirty(
	ctx context.Context,
	lease webhost.WebLease,
	req pluginapi.WebPreviewDrainDirtyRequest,
) (pluginapi.WebPreviewDrainDirtyResponse, error) {
	if a == nil || a.ops == nil {
		return pluginapi.WebPreviewDrainDirtyResponse{}, webhost.ErrWebHostClosed
	}
	wctx, err := a.callerContext(ctx, lease, req.SessionID)
	if err != nil {
		return pluginapi.WebPreviewDrainDirtyResponse{}, err
	}
	return a.ops.PreviewDrainDirty(ctx, lease, wctx, req)
}

// PreviewControl 执行交互网页激活、移入/切回面板、重载与关闭控制操作。
func (a *WebAdapter) PreviewControl(
	ctx context.Context,
	lease webhost.WebLease,
	req pluginapi.WebPreviewControlRequest,
) (pluginapi.PreviewArtifactView, error) {
	if a == nil || a.ops == nil {
		return pluginapi.PreviewArtifactView{}, webhost.ErrWebHostClosed
	}
	wctx, err := a.callerContext(ctx, lease, "")
	if err != nil {
		return pluginapi.PreviewArtifactView{}, err
	}
	return a.ops.PreviewControl(ctx, lease, wctx, req)
}

// PreviewDeleteSession 级联释放并删除指定会话下的全部交互网页预览快照。
func (a *WebAdapter) PreviewDeleteSession(
	ctx context.Context,
	lease webhost.WebLease,
	req pluginapi.WebPreviewDeleteSessionRequest,
) error {
	if a == nil || a.ops == nil {
		return webhost.ErrWebHostClosed
	}
	wctx, err := a.callerContext(ctx, lease, req.SessionID)
	if err != nil {
		return err
	}
	return a.ops.PreviewDeleteSession(ctx, lease, wctx, req)
}

// BrowserOpen 打开或复用受控浏览器标签页并返回页面脱敏快照。
func (a *WebAdapter) BrowserOpen(
	ctx context.Context,
	lease webhost.WebLease,
	req pluginapi.WebBrowserOpenRequest,
) (pluginapi.WebBrowserOpenResponse, error) {
	if a == nil || a.ops == nil {
		return pluginapi.WebBrowserOpenResponse{}, webhost.ErrWebHostClosed
	}
	wctx, err := a.callerContext(ctx, lease, req.SessionID)
	if err != nil {
		return pluginapi.WebBrowserOpenResponse{}, err
	}
	return a.ops.BrowserOpen(ctx, lease, wctx, req)
}

// BrowserAct 在指定受控浏览器标签页上执行单步或批量自动化动作。
func (a *WebAdapter) BrowserAct(
	ctx context.Context,
	lease webhost.WebLease,
	req pluginapi.WebBrowserActRequest,
) (pluginapi.WebBrowserActResponse, error) {
	if a == nil || a.ops == nil {
		return pluginapi.WebBrowserActResponse{}, webhost.ErrWebHostClosed
	}
	wctx, err := a.browserContext(ctx, lease, "", req.TabID)
	if err != nil {
		return pluginapi.WebBrowserActResponse{}, err
	}
	return a.ops.BrowserAct(ctx, lease, wctx, req)
}

// BrowserTabs 列出、新建、切换、关闭或清空会话受控浏览器标签页。
func (a *WebAdapter) BrowserTabs(
	ctx context.Context,
	lease webhost.WebLease,
	req pluginapi.WebBrowserTabsRequest,
) (pluginapi.WebBrowserTabsResponse, error) {
	if a == nil || a.ops == nil {
		return pluginapi.WebBrowserTabsResponse{}, webhost.ErrWebHostClosed
	}
	wctx, err := a.callerContext(ctx, lease, req.SessionID)
	if err != nil {
		return pluginapi.WebBrowserTabsResponse{}, err
	}
	return a.ops.BrowserTabs(ctx, lease, wctx, req)
}

// BrowserViewport 更新指定受控浏览器标签页的视口预设、尺寸与缩放比例。
func (a *WebAdapter) BrowserViewport(
	ctx context.Context,
	lease webhost.WebLease,
	req pluginapi.WebBrowserViewportRequest,
) (pluginapi.BrowserTabView, error) {
	if a == nil || a.ops == nil {
		return pluginapi.BrowserTabView{}, webhost.ErrWebHostClosed
	}
	wctx, err := a.browserContext(ctx, lease, "", req.TabID)
	if err != nil {
		return pluginapi.BrowserTabView{}, err
	}
	return a.ops.BrowserViewport(ctx, lease, wctx, req)
}

// BrowserScreenshot 截取目标标签页 PNG 存入插件媒体库，并按需安全原子落盘至工作区路径。
func (a *WebAdapter) BrowserScreenshot(
	ctx context.Context,
	lease webhost.WebLease,
	req pluginapi.WebBrowserScreenshotRequest,
) (pluginapi.WebBrowserScreenshotResponse, error) {
	if a == nil || a.ops == nil {
		return pluginapi.WebBrowserScreenshotResponse{}, webhost.ErrWebHostClosed
	}
	wctx, err := a.browserContext(ctx, lease, "", req.TabID)
	if err != nil {
		return pluginapi.WebBrowserScreenshotResponse{}, err
	}
	capRes, err := a.ops.BrowserScreenshotPNG(ctx, lease, wctx, req)
	if err != nil {
		return pluginapi.WebBrowserScreenshotResponse{}, err
	}
	ref, w, ht, err := a.savePNGMedia(ctx, wctx.SessionID, capRes.PNG)
	if err != nil {
		return pluginapi.WebBrowserScreenshotResponse{}, err
	}
	var savedPath string
	if sp := strings.TrimSpace(req.SavePath); sp != "" {
		if wctx.ReadOnly {
			return pluginapi.WebBrowserScreenshotResponse{}, webhost.ErrWebPermissionDenied
		}
		savedPath, err = a.ops.SaveBrowserScreenshot(wctx, sp, capRes.PNG)
		if err != nil {
			return pluginapi.WebBrowserScreenshotResponse{}, err
		}
	}
	if capRes.Width > 0 {
		w = capRes.Width
	}
	if capRes.Height > 0 {
		ht = capRes.Height
	}
	return pluginapi.WebBrowserScreenshotResponse{
		TabID:     capRes.TabID,
		URL:       capRes.URL,
		Title:     capRes.Title,
		MediaRef:  ref,
		SavedPath: savedPath,
		MIME:      "image/png",
		Width:     w,
		Height:    ht,
		Bytes:     int64(len(capRes.PNG)),
	}, nil
}

// RevokeLease 撤销指定外部插件实例租约并回收其关联的页面句柄与本地令牌。
func (a *WebAdapter) RevokeLease(lease webhost.WebLease) {
	if a != nil && a.ops != nil {
		a.ops.RevokeLease(lease)
	}
}

// IsLeaseRevoked 报告指定外部插件租约是否已撤销或宿主不可用。
func (a *WebAdapter) IsLeaseRevoked(lease webhost.WebLease) bool {
	if a == nil || a.ops == nil {
		return true
	}
	return a.ops.IsLeaseRevoked(lease)
}
