// media_auth.go 定义会话媒体存储端口、跨会话授权校验、输入框附加/剪贴板校验处理器及草稿本地路径解析。
package media

import (
	"cmp"
	"context"
	"encoding/json"
	"path"
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/plugin/runtime/capimpl"
)

const (
	// MediaNamespaceImageGen 是模型生图结果归属的受控共享只读媒体命名空间。
	MediaNamespaceImageGen = "_imagegen"
	// MediaNamespaceScreenCap 是屏幕采集结果归属的受控共享只读媒体命名空间。
	MediaNamespaceScreenCap = "_screencap"

	// DefaultMediaListLimit 是 media.rw list/list_meta 未指定 limit 时的默认单页条目数。
	DefaultMediaListLimit = 100
	// MaxMediaListLimit 是 media.rw list/list_meta 单页允许的最大条目数（与 pluginapi.MaxViewListLimit 对齐）。
	MaxMediaListLimit = 200
	// DefaultAttachMediaMaxCount 是单次向活跃会话输入框附加媒体引用的默认数量上限。
	DefaultAttachMediaMaxCount = 16

	mediaRefPrefix          = "media://"
	maxMediaRefLen          = 512
	mediaMetaProbeBytes     = 64 * 1024
	mediaMetaDecodeMaxBytes = 4 * 1024 * 1024
)

// MediaOps 抽象会话媒体目录的安全读写接口。
type MediaOps interface {
	Save(ctx context.Context, sessionID, mime string, data []byte) (mediaRef string, err error)
	Read(ctx context.Context, sessionID, mediaRef string) (mime string, data []byte, err error)
	List(ctx context.Context, sessionID string) ([]string, error)
}

// RangeReader 是 MediaOps 的可选扩展接口，支持按字节区间分段读取大体积媒体并探测头部宽高。
type RangeReader interface {
	ReadRange(ctx context.Context, sessionID, mediaRef string, offset, maxBytes int) (mimeType string, chunk []byte, totalSize int, err error)
}

// ObjectResolver 是 MediaOps 的可选扩展接口，供插件结果边界校验 media:// 引用的归属并提取宿主受管对象 ID。
type ObjectResolver interface {
	ResolveAuthorizedObject(ctx context.Context, callerSessionID, mediaRef string) (objectID string, err error)
}

// MediaMetaItem 描述已授权会话媒体对象的缩略图与只读元数据（与 media.rw list_meta 线协议字段对齐）。
type MediaMetaItem struct {
	MediaRef      string `json:"mediaRef"`
	ThumbRef      string `json:"thumbRef,omitempty"`
	SessionID     string `json:"sessionId,omitempty"`
	MIME          string `json:"mime,omitempty"`
	Size          int64  `json:"size,omitempty"`
	Width         int    `json:"width,omitempty"`
	Height        int    `json:"height,omitempty"`
	UpdatedAtUnix int64  `json:"updatedAtUnix,omitempty"`
}

// MediaMetaOps 是 MediaOps 的可选扩展接口，供宿主直接提供含缩略图、体积、宽高与修改时间的媒体元数据列表。
type MediaMetaOps interface {
	ListMeta(ctx context.Context, sessionID string) ([]MediaMetaItem, error)
}

// MediaAssetOps 是 MediaOps 的可选扩展接口，供宿主承载 media.rw 通用媒体资产元数据与衍生血缘原语。
type MediaAssetOps interface {
	UpsertAsset(ctx context.Context, callerSessionID string, req pluginapi.MediaAssetUpsertRequest) error
	QueryAssets(ctx context.Context, callerSessionID string, req pluginapi.MediaAssetQueryRequest) (pluginapi.MediaAssetQueryResponse, error)
	Lineage(ctx context.Context, callerSessionID, mediaRef string) (pluginapi.MediaAssetLineageResponse, error)
	DeleteSharedAsset(ctx context.Context, callerSessionID, mediaRef string) error
}

// IsSharedMediaNamespace 报告 sessionID 是否属于宿主允许跨会话只读访问的受控共享命名空间。
func IsSharedMediaNamespace(sessionID string) bool {
	switch strings.TrimSpace(sessionID) {
	case MediaNamespaceImageGen, MediaNamespaceScreenCap:
		return true
	default:
		return false
	}
}

// ResolveAuthorizedMediaObject 校验 media:// 引用在 callerSessionID 下的跨会话授权与归属，
// 校验通过时返回规范化后的宿主受管对象 ID（单段文件名）；未配置媒体存储或越权/不存在时严格返回错误。
func ResolveAuthorizedMediaObject(ctx context.Context, ops MediaOps, callerSessionID, mediaRef string) (string, error) {
	targetSID, fileName, err := ValidateAuthorizedMediaRef(callerSessionID, mediaRef)
	if err != nil {
		return "", err
	}
	if ops == nil {
		return "", pluginapi.NewError(pluginapi.CodeUnsupported, "media store unavailable")
	}
	canonical := formatCanonicalMediaRef(targetSID, fileName)
	if resolver, ok := ops.(ObjectResolver); ok {
		return resolver.ResolveAuthorizedObject(ctx, callerSessionID, canonical)
	}
	if _, _, readErr := ops.Read(ctx, callerSessionID, canonical); readErr != nil {
		return "", readErr
	}
	return fileName, nil
}

// AuthorizeMediaSession 校验调用方会话对目标媒体会话命名空间的访问权限。
// requestedSessionID 留空时回落至 callerSessionID；同会话或受控共享命名空间放行；
// 非法段/路径穿越返回 CodeInvalidArgument，未授权跨会话访问严格返回 CodePermissionDenied。
func AuthorizeMediaSession(callerSessionID, requestedSessionID string) (string, error) {
	caller := strings.TrimSpace(callerSessionID)
	requested := strings.TrimSpace(requestedSessionID)

	if caller != "" && !capimpl.IsSafeID(caller) {
		return "", pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid caller media sessionId")
	}
	if requested == "" {
		if caller == "" {
			return "", pluginapi.NewError(pluginapi.CodeInvalidArgument, "media sessionId is required")
		}
		return caller, nil
	}
	if !capimpl.IsSafeID(requested) {
		return "", pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid requested media sessionId")
	}
	if IsSharedMediaNamespace(requested) || (caller != "" && requested == caller) {
		return requested, nil
	}
	// 因为目标会话既非调用方自身也不属于受控共享命名空间，所以在此严格阻断跨会话媒体越权访问。
	return "", pluginapi.NewError(pluginapi.CodePermissionDenied, "cross-session media access is forbidden")
}

// ValidateAuthorizedMediaRef 校验 media:// 引用的格式安全性与跨会话授权边界。
// 两段引用 media://<sid>/<file> 必须通过 AuthorizeMediaSession 放行；单段引用 media://<file> 归属 callerSessionID。
func ValidateAuthorizedMediaRef(callerSessionID, mediaRef string) (targetSessionID, fileName string, err error) {
	ref := strings.TrimSpace(mediaRef)
	if !strings.HasPrefix(ref, mediaRefPrefix) || len(ref) > maxMediaRefLen {
		return "", "", pluginapi.NewError(pluginapi.CodeInvalidArgument, "mediaRef must be a valid media:// URI")
	}
	rest := strings.TrimPrefix(ref, mediaRefPrefix)
	if rest == "" || !pluginapi.IsSafeRelativePath(rest) {
		return "", "", pluginapi.NewError(pluginapi.CodeInvalidArgument, "mediaRef contains unsafe path segments")
	}

	first, second, hasSlash := strings.Cut(rest, "/")
	if hasSlash {
		if strings.Contains(second, "/") || !capimpl.IsSafeID(first) || !isSafeMediaFileName(second) {
			return "", "", pluginapi.NewError(pluginapi.CodeInvalidArgument, "mediaRef must use safe media://<sessionId>/<file> format")
		}
		targetSID, authErr := AuthorizeMediaSession(callerSessionID, first)
		if authErr != nil {
			return "", "", authErr
		}
		return targetSID, second, nil
	}

	if !isSafeMediaFileName(first) {
		return "", "", pluginapi.NewError(pluginapi.CodeInvalidArgument, "mediaRef contains unsafe file name")
	}
	targetSID, authErr := AuthorizeMediaSession(callerSessionID, "")
	if authErr != nil {
		return "", "", authErr
	}
	return targetSID, first, nil
}

// ValidateAttachMediaRefs 在宿主将授权 media:// 引用附加到活跃会话输入框前执行统一校验。
// 默认数量上限为 16（maxCount==0 时生效），按规范化两段引用去重并保持首次出现顺序，任一未授权、非法或超限即拒绝。
func ValidateAttachMediaRefs(callerSessionID string, refs []string, maxCount int) ([]string, error) {
	if maxCount < 0 {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "attach media maxCount must be non-negative")
	}
	if maxCount == 0 {
		maxCount = DefaultAttachMediaMaxCount
	}
	if len(refs) == 0 {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "at least one mediaRef is required")
	}
	// 因为输入切片可能包含大量重复项导致无意义循环，所以设置合理的原始条目数护栏。
	maxInput := max(maxCount*8, 128)
	if len(refs) > maxInput {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "too many mediaRefs in attach request")
	}

	out := make([]string, 0, min(len(refs), maxCount))
	seen := make(map[string]struct{}, min(len(refs), maxCount))
	for _, raw := range refs {
		targetSID, fileName, err := ValidateAuthorizedMediaRef(callerSessionID, raw)
		if err != nil {
			return nil, err
		}
		canonical := formatCanonicalMediaRef(targetSID, fileName)
		if _, dup := seen[canonical]; dup {
			continue
		}
		if len(out) >= maxCount {
			return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "attached mediaRefs exceed maximum count")
		}
		seen[canonical] = struct{}{}
		out = append(out, canonical)
	}
	return out, nil
}

// ValidateClipboardMediaRef 在宿主将媒体复制到系统剪贴板前校验其跨会话授权与图片扩展名白名单。
func ValidateClipboardMediaRef(callerSessionID, mediaRef string) (string, error) {
	targetSID, fileName, err := ValidateAuthorizedMediaRef(callerSessionID, mediaRef)
	if err != nil {
		return "", err
	}
	if !isAllowedClipboardImageExt(path.Ext(fileName)) {
		return "", pluginapi.NewError(pluginapi.CodeInvalidArgument, "clipboard mediaRef must reference a supported image file")
	}
	return formatCanonicalMediaRef(targetSID, fileName), nil
}

// ResolveAuthorizedAttachMediaPaths 对草稿附加的 media:// 引用批量执行跨会话授权校验并解析为本地路径列表。
func ResolveAuthorizedAttachMediaPaths(sessionID string, rawRefs []string, resolve func(string) (string, string, error)) []string {
	refs := make([]string, 0, len(rawRefs))
	for _, item := range rawRefs {
		if t := strings.TrimSpace(item); t != "" {
			refs = append(refs, t)
		}
	}
	validated, err := ValidateAttachMediaRefs(strings.TrimSpace(sessionID), refs, 0)
	if len(refs) == 0 || err != nil || resolve == nil {
		return nil
	}
	paths := make([]string, 0, len(validated))
	for _, ref := range validated {
		if absPath, _, resolveErr := resolve(ref); resolveErr == nil && absPath != "" {
			paths = append(paths, absPath)
		}
	}
	return paths
}

// HandleValidateAttach 处理 media.rw validate_attach 能力动作，校验输入框附件引用并返回去重后的规范化列表。
func HandleValidateAttach(callerSessionID string, payload json.RawMessage) (json.RawMessage, error) {
	var in struct {
		MediaRefs []string `json:"mediaRefs,omitempty"`
		Refs      []string `json:"refs,omitempty"`
		MediaRef  string   `json:"mediaRef,omitempty"`
		MaxCount  int      `json:"maxCount,omitempty"`
	}
	if err := capimpl.DecodePayload(payload, &in); err != nil {
		return nil, err
	}
	if in.MaxCount < 0 {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "attach media maxCount must be non-negative")
	}
	refs := in.MediaRefs
	if len(refs) == 0 {
		refs = in.Refs
	}
	if len(refs) == 0 && strings.TrimSpace(in.MediaRef) != "" {
		refs = []string{in.MediaRef}
	}
	// 因为插件不得通过请求参数突破宿主输入框附加数量硬上限，所以仅允许收紧至 DefaultAttachMediaMaxCount 以内。
	limit := DefaultAttachMediaMaxCount
	if in.MaxCount > 0 && in.MaxCount < limit {
		limit = in.MaxCount
	}
	validated, err := ValidateAttachMediaRefs(callerSessionID, refs, limit)
	if err != nil {
		return nil, err
	}
	return capimpl.MarshalJSON(map[string]any{
		"valid":     true,
		"sessionId": callerSessionID,
		"mediaRefs": validated,
		"count":     len(validated),
	})
}

// HandleValidateClipboard 处理 media.rw validate_clipboard 能力动作，校验剪贴板图片引用的授权与格式白名单。
func HandleValidateClipboard(callerSessionID string, payload json.RawMessage) (json.RawMessage, error) {
	var in struct {
		MediaRef string `json:"mediaRef,omitempty"`
		URI      string `json:"uri,omitempty"`
	}
	if err := capimpl.DecodePayload(payload, &in); err != nil {
		return nil, err
	}
	validated, err := ValidateClipboardMediaRef(callerSessionID, cmp.Or(strings.TrimSpace(in.MediaRef), strings.TrimSpace(in.URI)))
	if err != nil {
		return nil, err
	}
	return capimpl.MarshalJSON(map[string]any{
		"valid":     true,
		"sessionId": callerSessionID,
		"mediaRef":  validated,
		"uri":       validated,
	})
}

func formatCanonicalMediaRef(targetSessionID, fileName string) string {
	return mediaRefPrefix + targetSessionID + "/" + fileName
}

func isSafeMediaFileName(name string) bool {
	return capimpl.IsSafeID(name) && !strings.HasPrefix(name, ".")
}

func isAllowedClipboardImageExt(ext string) bool {
	switch strings.ToLower(ext) {
	case ".png", ".jpg", ".jpeg", ".webp", ".gif", ".bmp", ".tif", ".tiff":
		return true
	default:
		return false
	}
}
