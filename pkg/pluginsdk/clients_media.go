// clients_media.go 扩展 MediaClient 媒体列表、元数据与通用媒体资产/血缘能力，
// 补充 FilesExportClient.Reveal 文件定位原语，以及草稿/发送附带媒体引用的 HostAction 构造辅助。
package pluginsdk

import (
	"context"
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"
)

// List 列举当前会话或受控媒体目录中可见的 media:// 引用列表（media.rw/list）。
func (c *MediaClient) List(ctx context.Context) ([]string, error) {
	if c == nil || c.host == nil {
		return nil, pluginapi.NewError(pluginapi.CodeProcessExited, "host transport is not initialized")
	}
	var resp struct {
		Items     []string `json:"items"`
		MediaRefs []string `json:"mediaRefs"`
	}
	if err := c.host.callCapabilityJSON(ctx, pluginapi.CapMediaRW, "list", c.callID, c.sessionID, nil, &resp); err != nil {
		return nil, err
	}
	if resp.Items != nil {
		return resp.Items, nil
	}
	if resp.MediaRefs != nil {
		return resp.MediaRefs, nil
	}
	return []string{}, nil
}

// ListMeta 分页查询外置媒体对象的尺寸、MIME 与更新时间等元数据摘要（media.rw/list_meta）。
func (c *MediaClient) ListMeta(ctx context.Context, req pluginapi.MediaListMetaRequest) (pluginapi.MediaListMetaResponse, error) {
	if c == nil || c.host == nil {
		return pluginapi.MediaListMetaResponse{}, pluginapi.NewError(pluginapi.CodeProcessExited, "host transport is not initialized")
	}
	if err := req.Validate(); err != nil {
		return pluginapi.MediaListMetaResponse{}, err
	}
	var out pluginapi.MediaListMetaResponse
	if err := c.host.callCapabilityJSON(ctx, pluginapi.CapMediaRW, "list_meta", c.callID, c.sessionID, req, &out); err != nil {
		return pluginapi.MediaListMetaResponse{}, err
	}
	if out.Items == nil {
		out.Items = []pluginapi.MediaMetaItem{}
	}
	if err := out.Validate(); err != nil {
		return pluginapi.MediaListMetaResponse{}, pluginapi.NewError(pluginapi.CodeInvalidResult, err.Error())
	}
	return out, nil
}

// UpsertAsset 写入或补全受控媒体资产元数据及其父级血缘边（media.rw/upsert_asset）。
func (c *MediaClient) UpsertAsset(ctx context.Context, req pluginapi.MediaAssetUpsertRequest) error {
	if c == nil || c.host == nil {
		return pluginapi.NewError(pluginapi.CodeProcessExited, "host transport is not initialized")
	}
	if err := req.Validate(); err != nil {
		return err
	}
	return c.host.callCapabilityJSON(ctx, pluginapi.CapMediaRW, pluginapi.MediaAssetActionUpsert, c.callID, c.sessionID, req, nil)
}

// QueryAssets 按受控作用域与检索条件分页查询通用媒体资产（media.rw/query_assets）。
func (c *MediaClient) QueryAssets(
	ctx context.Context,
	req pluginapi.MediaAssetQueryRequest,
) (pluginapi.MediaAssetQueryResponse, error) {
	if c == nil || c.host == nil {
		return pluginapi.MediaAssetQueryResponse{}, pluginapi.NewError(pluginapi.CodeProcessExited, "host transport is not initialized")
	}
	if err := req.Validate(); err != nil {
		return pluginapi.MediaAssetQueryResponse{}, err
	}
	var out pluginapi.MediaAssetQueryResponse
	if err := c.host.callCapabilityJSON(ctx, pluginapi.CapMediaRW, pluginapi.MediaAssetActionQuery, c.callID, c.sessionID, req, &out); err != nil {
		return pluginapi.MediaAssetQueryResponse{}, err
	}
	if out.Items == nil {
		out.Items = []pluginapi.MediaAssetItem{}
	}
	if err := out.Validate(); err != nil {
		return pluginapi.MediaAssetQueryResponse{}, pluginapi.NewError(pluginapi.CodeInvalidResult, err.Error())
	}
	return out, nil
}

// Lineage 查询指定媒体资产所属连通衍生家族成员与有向血缘边（media.rw/lineage）。
func (c *MediaClient) Lineage(
	ctx context.Context,
	req pluginapi.MediaAssetLineageRequest,
) (pluginapi.MediaAssetLineageResponse, error) {
	if c == nil || c.host == nil {
		return pluginapi.MediaAssetLineageResponse{}, pluginapi.NewError(pluginapi.CodeProcessExited, "host transport is not initialized")
	}
	if err := req.Validate(); err != nil {
		return pluginapi.MediaAssetLineageResponse{}, err
	}
	var out pluginapi.MediaAssetLineageResponse
	if err := c.host.callCapabilityJSON(ctx, pluginapi.CapMediaRW, pluginapi.MediaAssetActionLineage, c.callID, c.sessionID, req, &out); err != nil {
		return pluginapi.MediaAssetLineageResponse{}, err
	}
	if out.Items == nil {
		out.Items = []pluginapi.MediaAssetItem{}
	}
	if out.Edges == nil {
		out.Edges = []pluginapi.MediaLineageEdge{}
	}
	if err := out.Validate(); err != nil {
		return pluginapi.MediaAssetLineageResponse{}, pluginapi.NewError(pluginapi.CodeInvalidResult, err.Error())
	}
	return out, nil
}

// DeleteAsset 从受控共享画廊作用域摘除指定媒体资产引用与元数据（media.rw/delete_asset）。
func (c *MediaClient) DeleteAsset(ctx context.Context, req pluginapi.MediaAssetDeleteRequest) error {
	if c == nil || c.host == nil {
		return pluginapi.NewError(pluginapi.CodeProcessExited, "host transport is not initialized")
	}
	if err := req.Validate(); err != nil {
		return err
	}
	return c.host.callCapabilityJSON(ctx, pluginapi.CapMediaRW, pluginapi.MediaAssetActionDelete, c.callID, c.sessionID, req, nil)
}

// Reveal 经宿主单次手势校验后在系统文件管理器（Finder/Explorer）中定位指定已授权 media:// 媒体对象（files.export/reveal）。
func (c *FilesExportClient) Reveal(ctx context.Context, mediaRef, gestureToken string) error {
	if c == nil || c.host == nil {
		return pluginapi.NewError(pluginapi.CodeProcessExited, "host transport is not initialized")
	}
	ref := strings.TrimSpace(mediaRef)
	if !pluginapi.IsSafeMediaRef(ref) {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, "files.export reveal requires a safe media:// mediaRef")
	}
	tok := strings.TrimSpace(gestureToken)
	if tok == "" {
		return pluginapi.NewError(pluginapi.CodePermissionDenied, "files.export reveal requires gestureToken")
	}
	req := struct {
		MediaRef     string `json:"mediaRef"`
		GestureToken string `json:"gestureToken"`
	}{
		MediaRef:     ref,
		GestureToken: tok,
	}
	return c.host.callCapabilityJSON(ctx, pluginapi.CapFilesExport, pluginapi.FilesExportActionReveal, "", "", req, nil)
}

// AttachMediaDraftOptions 描述构造附带 media:// 附件的 draftInSession 宿主动作所需参数。
type AttachMediaDraftOptions struct {
	SessionID    string
	Text         string
	MediaRefs    []string
	Append       bool
	FocusWindow  bool
	OpenSession  bool
	GestureToken string
}

// NewAttachMediaDraftAction 构造向目标会话输入框填入文本并附带 media:// 附件的 draftInSession 宿主动作。
// 调用方在通过 Host.HostAction 发送前，应确保传入或补齐当前用户交互上下文签发的有效 GestureToken。
func NewAttachMediaDraftAction(opts AttachMediaDraftOptions) uischema.HostAction {
	payload := make(map[string]any, 5)
	if opts.Text != "" {
		payload["text"] = opts.Text
	}
	if refs := cleanMediaRefs(opts.MediaRefs); len(refs) > 0 {
		payload["attachMediaRefs"] = refs
	}
	if opts.Append {
		payload["append"] = true
	}
	if opts.FocusWindow {
		payload["focusWindow"] = true
	}
	if opts.OpenSession {
		payload["openSession"] = true
	}
	if len(payload) == 0 {
		payload = nil
	}
	return uischema.HostAction{
		Kind:         uischema.HostActionDraftInSession,
		Target:       strings.TrimSpace(opts.SessionID),
		Payload:      payload,
		GestureToken: strings.TrimSpace(opts.GestureToken),
	}
}

// SendMediaOptions 描述构造附带 media:// 附件的 send 宿主动作所需参数。
type SendMediaOptions struct {
	SessionID    string
	Text         string
	MediaRefs    []string
	FocusWindow  bool
	OpenSession  bool
	GestureToken string
}

// NewSendMediaAction 构造向目标会话投递文本与 media:// 附件的 send 宿主动作。
// 若目标会话空闲且无未发草稿，宿主直接发送；若会话忙碌或已有草稿，宿主安全降级为追加写入草稿框。
// 调用方在通过 Host.HostAction / Host.HostActionWithResult 发送前，应确保填入有效的 GestureToken。
func NewSendMediaAction(opts SendMediaOptions) uischema.HostAction {
	payload := make(map[string]any, 4)
	if opts.Text != "" {
		payload["text"] = opts.Text
	}
	if refs := cleanMediaRefs(opts.MediaRefs); len(refs) > 0 {
		payload["attachMediaRefs"] = refs
	}
	if opts.FocusWindow {
		payload["focusWindow"] = true
	}
	if opts.OpenSession {
		payload["openSession"] = true
	}
	if len(payload) == 0 {
		payload = nil
	}
	return uischema.HostAction{
		Kind:         uischema.HostActionSend,
		Target:       strings.TrimSpace(opts.SessionID),
		Payload:      payload,
		GestureToken: strings.TrimSpace(opts.GestureToken),
	}
}

func cleanMediaRefs(raw []string) []string {
	if len(raw) == 0 {
		return nil
	}
	refs := make([]string, 0, len(raw))
	for _, ref := range raw {
		if clean := strings.TrimSpace(ref); clean != "" {
			refs = append(refs, clean)
		}
	}
	return refs
}
