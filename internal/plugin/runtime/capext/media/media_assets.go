// media_assets.go 实现 media.rw v2.11 通用媒体资产元数据与血缘网关处理器（upsert_asset、query_assets、lineage、delete_asset），
// 强制执行跨会话作用域白名单、父级引用授权、来源防伪造、extra JSON 对象 16 KiB 上限与共享域删除护栏。
package media

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/plugin/runtime/capimpl"
)

// HandleUpsertAsset 处理 media.rw upsert_asset 能力动作：校验引用与全部父级引用的跨会话授权、
// 约束 extra 为合法 JSON 对象（≤ 16 KiB）并以调用方 pluginID 作为权威来源后委托 MediaAssetOps 落库。
func HandleUpsertAsset(
	ctx context.Context,
	ops MediaOps,
	callerSessionID string,
	pluginID string,
	payload json.RawMessage,
) (json.RawMessage, error) {
	assetOps, ok := ops.(MediaAssetOps)
	if !ok {
		return nil, pluginapi.NewError(pluginapi.CodeUnsupported, "media asset capability is not configured")
	}
	var req pluginapi.MediaAssetUpsertRequest
	if err := capimpl.DecodePayload(payload, &req); err != nil {
		return nil, err
	}
	req.MediaRef = strings.TrimSpace(req.MediaRef)
	req.Kind = strings.TrimSpace(req.Kind)
	req.Title = strings.TrimSpace(req.Title)
	req.Prompt = strings.TrimSpace(req.Prompt)
	req.Model = strings.TrimSpace(req.Model)
	req.AspectRatio = strings.TrimSpace(req.AspectRatio)
	req.SessionID = strings.TrimSpace(req.SessionID)
	req.CallID = strings.TrimSpace(req.CallID)
	// 调用方 pluginID 非空时强制覆盖 source，防止外置插件伪造内置或宿主来源标识。
	if pid := strings.TrimSpace(pluginID); pid != "" {
		req.Source = pid
	} else {
		req.Source = strings.TrimSpace(req.Source)
	}
	for i := range req.Parents {
		req.Parents[i].MediaRef = strings.TrimSpace(req.Parents[i].MediaRef)
		req.Parents[i].Relation = strings.TrimSpace(req.Parents[i].Relation)
	}
	if err := req.Validate(); err != nil {
		return nil, err
	}

	targetSID, fileName, err := ValidateAuthorizedMediaRef(callerSessionID, req.MediaRef)
	if err != nil {
		return nil, err
	}
	req.MediaRef = formatCanonicalMediaRef(targetSID, fileName)

	if len(req.Parents) > 0 {
		cleanParents := make([]pluginapi.MediaAssetParent, 0, len(req.Parents))
		for _, parent := range req.Parents {
			pSID, pFile, pErr := ValidateAuthorizedMediaRef(callerSessionID, parent.MediaRef)
			if pErr != nil {
				return nil, pErr
			}
			// 规范化后若指向同一受管对象，跳过自环边。
			if pFile == fileName {
				continue
			}
			cleanParents = append(cleanParents, pluginapi.MediaAssetParent{
				MediaRef: formatCanonicalMediaRef(pSID, pFile),
				Relation: parent.Relation,
			})
		}
		req.Parents = cleanParents
	}

	if trimmedExtra := bytes.TrimSpace(req.Extra); len(trimmedExtra) > 0 {
		var buf bytes.Buffer
		if err := json.Compact(&buf, trimmedExtra); err != nil || buf.Len() > pluginapi.MaxMediaAssetExtraBytes {
			return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "extra must be a valid JSON object <= 16 KiB")
		}
		req.Extra = json.RawMessage(buf.Bytes())
	} else {
		req.Extra = nil
	}

	if err := assetOps.UpsertAsset(ctx, callerSessionID, req); err != nil {
		return nil, capimpl.MapErr(ctx, err)
	}
	return json.RawMessage(`{"ok":true}`), nil
}

// HandleQueryAssets 处理 media.rw query_assets 能力动作：强制校验 scopes 仅允许受控共享域或当前会话
// （留空默认查询 _imagegen 与 _screencap），并规范化分页边界后返回脱敏资产列表。
func HandleQueryAssets(
	ctx context.Context,
	ops MediaOps,
	callerSessionID string,
	payload json.RawMessage,
) (json.RawMessage, error) {
	assetOps, ok := ops.(MediaAssetOps)
	if !ok {
		return nil, pluginapi.NewError(pluginapi.CodeUnsupported, "media asset capability is not configured")
	}
	var req pluginapi.MediaAssetQueryRequest
	if err := capimpl.DecodePayload(payload, &req); err != nil {
		return nil, err
	}
	req.Kind = strings.TrimSpace(req.Kind)
	req.Source = strings.TrimSpace(req.Source)
	req.SessionID = strings.TrimSpace(req.SessionID)
	req.Query = strings.TrimSpace(req.Query)
	if err := req.Validate(); err != nil {
		return nil, err
	}

	scopes, err := AuthorizeMediaAssetScopes(callerSessionID, req.Scopes)
	if err != nil {
		return nil, err
	}
	limit, offset, err := capimpl.ClampPage(req.Limit, req.Offset, pluginapi.DefaultViewListLimit, pluginapi.MaxViewListLimit)
	if err != nil {
		return nil, err
	}
	req.Scopes = scopes
	req.Offset = offset
	req.Limit = limit

	resp, err := assetOps.QueryAssets(ctx, callerSessionID, req)
	if err != nil {
		return nil, capimpl.MapErr(ctx, err)
	}
	if resp.Items == nil {
		resp.Items = []pluginapi.MediaAssetItem{}
	}
	resp.Offset = offset
	resp.Limit = limit
	resp.HasMore = offset+len(resp.Items) < resp.Total
	return capimpl.MarshalJSON(resp)
}

// HandleLineage 处理 media.rw lineage 能力动作：校验起点 mediaRef 跨会话授权后返回连通衍生家族与有向边。
func HandleLineage(
	ctx context.Context,
	ops MediaOps,
	callerSessionID string,
	payload json.RawMessage,
) (json.RawMessage, error) {
	assetOps, ok := ops.(MediaAssetOps)
	if !ok {
		return nil, pluginapi.NewError(pluginapi.CodeUnsupported, "media asset capability is not configured")
	}
	var req pluginapi.MediaAssetLineageRequest
	if err := capimpl.DecodePayload(payload, &req); err != nil {
		return nil, err
	}
	req.MediaRef = strings.TrimSpace(req.MediaRef)
	if err := req.Validate(); err != nil {
		return nil, err
	}

	targetSID, fileName, err := ValidateAuthorizedMediaRef(callerSessionID, req.MediaRef)
	if err != nil {
		return nil, err
	}
	canonical := formatCanonicalMediaRef(targetSID, fileName)

	resp, err := assetOps.Lineage(ctx, callerSessionID, canonical)
	if err != nil {
		return nil, capimpl.MapErr(ctx, err)
	}
	if resp.Items == nil {
		resp.Items = []pluginapi.MediaAssetItem{}
	}
	if resp.Edges == nil {
		resp.Edges = []pluginapi.MediaLineageEdge{}
	}
	if len(resp.Items) > pluginapi.MaxMediaAssetLineageNodes {
		resp.Items = resp.Items[:pluginapi.MaxMediaAssetLineageNodes]
	}
	if len(resp.Edges) > pluginapi.MaxMediaAssetLineageEdges {
		resp.Edges = resp.Edges[:pluginapi.MaxMediaAssetLineageEdges]
	}
	return capimpl.MarshalJSON(resp)
}

// HandleDeleteAsset 处理 media.rw delete_asset 能力动作：仅放行受控共享命名空间（_imagegen / _screencap），
// 严格拒绝直接删除会话私有附件引用。
func HandleDeleteAsset(
	ctx context.Context,
	ops MediaOps,
	callerSessionID string,
	payload json.RawMessage,
) (json.RawMessage, error) {
	assetOps, ok := ops.(MediaAssetOps)
	if !ok {
		return nil, pluginapi.NewError(pluginapi.CodeUnsupported, "media asset capability is not configured")
	}
	var req pluginapi.MediaAssetDeleteRequest
	if err := capimpl.DecodePayload(payload, &req); err != nil {
		return nil, err
	}
	req.MediaRef = strings.TrimSpace(req.MediaRef)
	if err := req.Validate(); err != nil {
		return nil, err
	}

	targetSID, fileName, err := ValidateAuthorizedMediaRef(callerSessionID, req.MediaRef)
	if err != nil {
		return nil, err
	}
	if !IsSharedMediaNamespace(targetSID) {
		return nil, pluginapi.NewError(pluginapi.CodePermissionDenied, "delete_asset only permits shared media namespaces")
	}
	canonical := formatCanonicalMediaRef(targetSID, fileName)
	if err := assetOps.DeleteSharedAsset(ctx, callerSessionID, canonical); err != nil {
		return nil, capimpl.MapErr(ctx, err)
	}
	return json.RawMessage(`{"ok":true}`), nil
}

// AuthorizeMediaAssetScopes 校验媒体资产检索作用域白名单：留空时默认返回全部受控共享域（_imagegen + _screencap）；
// 显式指定时逐项经 AuthorizeMediaSession 鉴权并保序去重，阻断跨会话越权检索。
func AuthorizeMediaAssetScopes(callerSessionID string, requested []string) ([]string, error) {
	if len(requested) == 0 {
		return []string{MediaNamespaceImageGen, MediaNamespaceScreenCap}, nil
	}
	out := make([]string, 0, len(requested))
	seen := make(map[string]struct{}, len(requested))
	for _, raw := range requested {
		scope, err := AuthorizeMediaSession(callerSessionID, raw)
		if err != nil {
			return nil, err
		}
		if _, dup := seen[scope]; dup {
			continue
		}
		seen[scope] = struct{}{}
		out = append(out, scope)
	}
	return out, nil
}
