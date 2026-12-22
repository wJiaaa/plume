// media_list.go 实现 media.rw list 与 list_meta 能力动作的受控分页查询、缩略图归一化与图片头宽高回退探测。
package media

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	// 注册标准库常用光栅图像格式解码器，供 MediaOps 回退路径推导小体积图片宽高。
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"path"
	"slices"
	"strings"

	"plume/internal/plugin/runtime/capimpl"
)

type mediaListRequest struct {
	SessionID string `json:"sessionId,omitempty"`
	Offset    int    `json:"offset,omitempty"`
	Limit     int    `json:"limit,omitempty"`
}

// ListMetaResponse 描述 media.rw list_meta 返回的已授权媒体分页元数据快照。
type ListMetaResponse struct {
	SessionID string          `json:"sessionId"`
	Items     []MediaMetaItem `json:"items"`
	Total     int             `json:"total"`
	Offset    int             `json:"offset"`
	Limit     int             `json:"limit"`
	HasMore   bool            `json:"hasMore"`
}

// HandleList 处理 media.rw list 能力动作，校验会话授权后返回排序去重的分页媒体引用列表。
func HandleList(ctx context.Context, ops MediaOps, callerSessionID string, payload json.RawMessage) (json.RawMessage, error) {
	targetSID, offset, limit, err := decodeAuthorizedMediaListReq(callerSessionID, payload)
	if err != nil {
		return nil, err
	}
	rawItems, err := ops.List(ctx, targetSID)
	if err != nil {
		return nil, capimpl.MapErr(ctx, err)
	}
	all := sanitizeAuthorizedMediaRefs(targetSID, rawItems)
	total := len(all)
	page := capimpl.SlicePage(all, offset, limit)
	return capimpl.MarshalJSON(map[string]any{
		"sessionId": targetSID,
		"items":     page,
		"mediaRefs": page,
		"total":     total,
		"offset":    offset,
		"limit":     limit,
		"hasMore":   offset+len(page) < total,
	})
}

// HandleListMeta 处理 media.rw list_meta 能力动作，优先走 MediaMetaOps 快路径，否则按页回退探测图片头元数据。
func HandleListMeta(ctx context.Context, ops MediaOps, callerSessionID string, payload json.RawMessage) (json.RawMessage, error) {
	targetSID, offset, limit, err := decodeAuthorizedMediaListReq(callerSessionID, payload)
	if err != nil {
		return nil, err
	}

	if metaOps, ok := ops.(MediaMetaOps); ok {
		rawItems, err := metaOps.ListMeta(ctx, targetSID)
		if err != nil {
			return nil, capimpl.MapErr(ctx, err)
		}
		all := normalizeMediaMetaItems(targetSID, rawItems)
		slices.SortStableFunc(all, compareMediaMetaOrder)
		page := capimpl.SlicePage(all, offset, limit)
		return capimpl.MarshalJSON(ListMetaResponse{
			SessionID: targetSID,
			Items:     page,
			Total:     len(all),
			Offset:    offset,
			Limit:     limit,
			HasMore:   offset+len(page) < len(all),
		})
	}

	rawRefs, err := ops.List(ctx, targetSID)
	if err != nil {
		return nil, capimpl.MapErr(ctx, err)
	}
	sortedRefs := sanitizeAuthorizedMediaRefs(targetSID, rawRefs)
	total := len(sortedRefs)
	// 因为回退路径下所有条目的 UpdatedAtUnix 均为 0，确定性顺序完全等价于 MediaRef 字典序，
	// 所以先切片出当前页再按需读取图片头，避免对未展示的大量媒体做无意义读盘。
	pageRefs := capimpl.SlicePage(sortedRefs, offset, limit)
	items := make([]MediaMetaItem, 0, len(pageRefs))
	for _, ref := range pageRefs {
		if ctx != nil && ctx.Err() != nil {
			return nil, capimpl.MapErr(ctx, ctx.Err())
		}
		items = append(items, buildFallbackMediaMetaItem(ctx, ops, targetSID, ref))
	}
	return capimpl.MarshalJSON(ListMetaResponse{
		SessionID: targetSID,
		Items:     items,
		Total:     total,
		Offset:    offset,
		Limit:     limit,
		HasMore:   offset+len(items) < total,
	})
}

func decodeAuthorizedMediaListReq(callerSessionID string, payload json.RawMessage) (targetSID string, offset, limit int, err error) {
	var in mediaListRequest
	if err = capimpl.DecodePayload(payload, &in); err != nil {
		return "", 0, 0, err
	}
	targetSID, err = AuthorizeMediaSession(callerSessionID, in.SessionID)
	if err != nil {
		return "", 0, 0, err
	}
	limit, offset, err = capimpl.ClampPage(in.Limit, in.Offset, DefaultMediaListLimit, MaxMediaListLimit)
	if err != nil {
		return "", 0, 0, err
	}
	return targetSID, offset, limit, nil
}

func normalizeMediaMetaItems(targetSID string, raw []MediaMetaItem) []MediaMetaItem {
	out := make([]MediaMetaItem, 0, len(raw))
	for _, it := range raw {
		it.MediaRef = strings.TrimSpace(it.MediaRef)
		if it.MediaRef == "" {
			continue
		}
		if _, _, err := ValidateAuthorizedMediaRef(targetSID, it.MediaRef); err != nil {
			continue
		}
		it.SessionID = strings.TrimSpace(it.SessionID)
		if it.SessionID == "" {
			it.SessionID = targetSID
		}
		it.MIME = strings.TrimSpace(it.MIME)
		if it.MIME == "" {
			it.MIME = mediaMIMEFromRef(it.MediaRef)
		}
		it.ThumbRef = strings.TrimSpace(it.ThumbRef)
		if it.ThumbRef != "" {
			if _, _, err := ValidateAuthorizedMediaRef(targetSID, it.ThumbRef); err != nil {
				it.ThumbRef = ""
			}
		}
		if it.ThumbRef == "" && isImageMIME(it.MIME) {
			it.ThumbRef = it.MediaRef
		}
		if it.Size < 0 {
			it.Size = 0
		}
		if it.Width < 0 {
			it.Width = 0
		}
		if it.Height < 0 {
			it.Height = 0
		}
		if it.UpdatedAtUnix < 0 {
			it.UpdatedAtUnix = 0
		}
		out = append(out, it)
	}
	return out
}

func buildFallbackMediaMetaItem(ctx context.Context, ops MediaOps, targetSID, ref string) MediaMetaItem {
	item := MediaMetaItem{
		MediaRef:  ref,
		SessionID: targetSID,
		MIME:      mediaMIMEFromRef(ref),
	}
	if _, _, err := ValidateAuthorizedMediaRef(targetSID, ref); err != nil {
		return item
	}
	probeImage := item.MIME == "" || isImageMIME(item.MIME)
	if rr, ok := ops.(RangeReader); ok {
		fillFallbackMetaFromRange(ctx, ops, rr, targetSID, ref, probeImage, &item)
	} else if probeImage {
		fillFallbackMetaFromRead(ctx, ops, targetSID, ref, &item)
	}
	if isImageMIME(item.MIME) {
		item.ThumbRef = item.MediaRef
	}
	return item
}

func fillFallbackMetaFromRange(
	ctx context.Context,
	ops MediaOps,
	rr RangeReader,
	targetSID, ref string,
	probeImage bool,
	item *MediaMetaItem,
) {
	probeBytes := 1
	if probeImage {
		probeBytes = mediaMetaProbeBytes
	}
	mt, chunk, total, err := rr.ReadRange(ctx, targetSID, ref, 0, probeBytes)
	if err != nil {
		return
	}
	if cleanMT := strings.TrimSpace(mt); cleanMT != "" {
		item.MIME = cleanMT
	}
	if total > 0 {
		item.Size = int64(total)
	}
	if total <= 0 || total > mediaMetaDecodeMaxBytes || !isImageMIME(item.MIME) {
		return
	}
	if w, h, ok := decodeImageDimensions(chunk); ok {
		item.Width, item.Height = w, h
		return
	}
	if len(chunk) >= total {
		return
	}
	// 因为部分 JPEG 的 EXIF/ICC 元数据头可能超过首批 64 KiB，所以在安全体积上限内回退全量读一次以推导宽高。
	_, full, err := ops.Read(ctx, targetSID, ref)
	if err != nil || len(full) > mediaMetaDecodeMaxBytes {
		return
	}
	if w, h, ok := decodeImageDimensions(full); ok {
		item.Width, item.Height = w, h
	}
}

func fillFallbackMetaFromRead(ctx context.Context, ops MediaOps, targetSID, ref string, item *MediaMetaItem) {
	mt, data, err := ops.Read(ctx, targetSID, ref)
	if err != nil {
		return
	}
	if cleanMT := strings.TrimSpace(mt); cleanMT != "" {
		item.MIME = cleanMT
	}
	item.Size = int64(len(data))
	if len(data) == 0 || len(data) > mediaMetaDecodeMaxBytes || !isImageMIME(item.MIME) {
		return
	}
	if w, h, ok := decodeImageDimensions(data); ok {
		item.Width, item.Height = w, h
	}
}

func decodeImageDimensions(data []byte) (int, int, bool) {
	if len(data) == 0 {
		return 0, 0, false
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 {
		return 0, 0, false
	}
	return cfg.Width, cfg.Height, true
}

func compareMediaMetaOrder(a, b MediaMetaItem) int {
	if a.UpdatedAtUnix != b.UpdatedAtUnix {
		if a.UpdatedAtUnix > b.UpdatedAtUnix {
			return -1
		}
		return 1
	}
	return strings.Compare(a.MediaRef, b.MediaRef)
}

func sanitizeAuthorizedMediaRefs(targetSID string, raw []string) []string {
	out := make([]string, 0, len(raw))
	seen := make(map[string]struct{}, len(raw))
	for _, r := range raw {
		clean := strings.TrimSpace(r)
		if clean == "" {
			continue
		}
		// 因为底层 MediaOps.List 可能来自自定义实现，所以在网关层复检跨会话授权并去重，防止未授权引用外泄。
		if _, _, err := ValidateAuthorizedMediaRef(targetSID, clean); err != nil {
			continue
		}
		if _, dup := seen[clean]; dup {
			continue
		}
		seen[clean] = struct{}{}
		out = append(out, clean)
	}
	slices.Sort(out)
	return out
}

func isImageMIME(mimeType string) bool {
	mt := strings.ToLower(strings.TrimSpace(mimeType))
	if semi := strings.IndexByte(mt, ';'); semi >= 0 {
		mt = strings.TrimSpace(mt[:semi])
	}
	return strings.HasPrefix(mt, "image/") && mt != "image/svg+xml"
}

func mediaMIMEFromRef(mediaRef string) string {
	switch strings.ToLower(path.Ext(strings.TrimSpace(mediaRef))) {
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".webp":
		return "image/webp"
	case ".gif":
		return "image/gif"
	case ".bmp":
		return "image/bmp"
	case ".tif", ".tiff":
		return "image/tiff"
	case ".pdf":
		return "application/pdf"
	case ".txt":
		return "text/plain"
	case ".mp3":
		return "audio/mpeg"
	case ".wav":
		return "audio/wav"
	default:
		return ""
	}
}
