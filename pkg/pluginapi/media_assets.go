// media_assets.go 定义 media.rw 通用媒体资产元数据与血缘强类型 DTO、media.rw/list_meta DTO、
// files.export/reveal 动作常量以及跨视图契约复用的分页与安全边界校验原语。
package pluginapi

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"strings"

	"github.com/wJiaaa/plume/pkg/internal/manifestcheck"
	"github.com/wJiaaa/plume/pkg/internal/strictjson"
)

// DefaultViewListLimit 等常量定义通用媒体资产与视图契约复用的动作名、分页、引用与文本体积安全上限。
const (
	// MediaAssetActionUpsert 等常量定义 media.rw v2.11 通用媒体资产与血缘动作名称。
	MediaAssetActionUpsert  = "upsert_asset"
	MediaAssetActionQuery   = "query_assets"
	MediaAssetActionLineage = "lineage"
	MediaAssetActionDelete  = "delete_asset"

	// FilesExportActionReveal 定义 files.export 在系统文件管理器中定位已授权媒体对象的动作名。
	FilesExportActionReveal = "reveal"

	DefaultViewListLimit      = 50
	MaxViewListLimit          = 200
	MaxViewPathBytes          = 512
	MaxViewURLLen             = 2048
	MaxAttachMediaRefs        = 16
	MaxViewActions            = 32
	MaxViewMetaEntries        = 32
	MaxViewTextBytes          = 64 * 1024
	MaxViewShortTextRunes     = 256
	MaxViewTitleRunes         = 512
	MaxMediaAssetExtraBytes   = 16 * 1024
	MaxMediaAssetParents      = 16
	MaxMediaAssetScopes       = 16
	MaxMediaAssetLineageRefs  = 64
	MaxMediaAssetLineageNodes = MaxViewListLimit
	MaxMediaAssetLineageEdges = MaxViewListLimit * 2
)

// MediaMetaItem 描述 media.rw/list_meta 返回的单条媒体对象元数据摘要。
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

// MediaListMetaRequest 描述分页查询会话媒体元数据的请求载荷（media.rw/list_meta）。
type MediaListMetaRequest struct {
	SessionID string `json:"sessionId,omitempty"`
	Offset    int    `json:"offset,omitempty"`
	Limit     int    `json:"limit,omitempty"`
}

// MediaListMetaResponse 描述分页查询会话媒体元数据的响应载荷（media.rw/list_meta）。
type MediaListMetaResponse struct {
	SessionID string          `json:"sessionId,omitempty"`
	Items     []MediaMetaItem `json:"items"`
	Total     int             `json:"total"`
	Offset    int             `json:"offset"`
	Limit     int             `json:"limit"`
	HasMore   bool            `json:"hasMore"`
}

// MediaAssetParent 描述媒体资产衍生关系中的单个父级媒体引用与衍生关系类型。
type MediaAssetParent struct {
	MediaRef string `json:"mediaRef"`
	Relation string `json:"relation,omitempty"`
}

// MediaAssetUpsertRequest 描述 media.rw/upsert_asset 写入或补全通用媒体资产元数据与父级血缘边的请求载荷。
type MediaAssetUpsertRequest struct {
	MediaRef    string             `json:"mediaRef"`
	Kind        string             `json:"kind,omitempty"`
	Source      string             `json:"source,omitempty"`
	Title       string             `json:"title,omitempty"`
	Prompt      string             `json:"prompt,omitempty"`
	Model       string             `json:"model,omitempty"`
	AspectRatio string             `json:"aspectRatio,omitempty"`
	SessionID   string             `json:"sessionId,omitempty"`
	CallID      string             `json:"callId,omitempty"`
	BatchIndex  int                `json:"batchIndex,omitempty"`
	Width       int                `json:"width,omitempty"`
	Height      int                `json:"height,omitempty"`
	Extra       json.RawMessage    `json:"extra,omitempty"`
	Parents     []MediaAssetParent `json:"parents,omitempty"`
}

// MediaAssetItem 描述 media.rw 通用媒体资产检索与血缘响应中的单条脱敏资产记录。
type MediaAssetItem struct {
	ObjectID      string          `json:"objectId"`
	MediaRef      string          `json:"mediaRef"`
	ThumbRef      string          `json:"thumbRef,omitempty"`
	Scope         string          `json:"scope,omitempty"`
	Kind          string          `json:"kind,omitempty"`
	Source        string          `json:"source,omitempty"`
	MIME          string          `json:"mime,omitempty"`
	Title         string          `json:"title,omitempty"`
	Prompt        string          `json:"prompt,omitempty"`
	Model         string          `json:"model,omitempty"`
	AspectRatio   string          `json:"aspectRatio,omitempty"`
	SessionID     string          `json:"sessionId,omitempty"`
	SessionTitle  string          `json:"sessionTitle,omitempty"`
	CallID        string          `json:"callId,omitempty"`
	Width         int             `json:"width,omitempty"`
	Height        int             `json:"height,omitempty"`
	Size          int64           `json:"size,omitempty"`
	BatchIndex    int             `json:"batchIndex,omitempty"`
	FamilySize    int             `json:"familySize,omitempty"`
	Extra         json.RawMessage `json:"extra,omitempty"`
	CreatedAtUnix int64           `json:"createdAtUnix,omitempty"`
	UpdatedAtUnix int64           `json:"updatedAtUnix,omitempty"`
	ParentIDs     []string        `json:"parentIds,omitempty"`
	ChildIDs      []string        `json:"childIds,omitempty"`
}

// MediaAssetQueryRequest 描述 media.rw/query_assets 分页检索受控作用域媒体资产的请求载荷。
type MediaAssetQueryRequest struct {
	Scopes    []string `json:"scopes,omitempty"`
	Kind      string   `json:"kind,omitempty"`
	Source    string   `json:"source,omitempty"`
	SessionID string   `json:"sessionId,omitempty"`
	Query     string   `json:"query,omitempty"`
	Offset    int      `json:"offset,omitempty"`
	Limit     int      `json:"limit,omitempty"`
}

// MediaAssetQueryResponse 描述 media.rw/query_assets 分页检索通用媒体资产的响应载荷。
type MediaAssetQueryResponse struct {
	Items   []MediaAssetItem `json:"items"`
	Total   int              `json:"total"`
	Offset  int              `json:"offset"`
	Limit   int              `json:"limit"`
	HasMore bool             `json:"hasMore"`
}

// MediaLineageEdge 描述通用媒体资产衍生图中的单条有向父子关系边。
type MediaLineageEdge struct {
	ParentID      string `json:"parentId"`
	ChildID       string `json:"childId"`
	Relation      string `json:"relation,omitempty"`
	CreatedAtUnix int64  `json:"createdAtUnix,omitempty"`
}

// MediaAssetLineageRequest 描述 media.rw/lineage 查询指定媒体资产连通衍生谱系的请求载荷。
type MediaAssetLineageRequest struct {
	MediaRef string `json:"mediaRef"`
}

// MediaAssetLineageResponse 描述 media.rw/lineage 返回的根资产、连通家族成员列表与有向血缘边集合。
type MediaAssetLineageResponse struct {
	Root  MediaAssetItem     `json:"root"`
	Items []MediaAssetItem   `json:"items"`
	Edges []MediaLineageEdge `json:"edges"`
}

// MediaAssetDeleteRequest 描述 media.rw/delete_asset 从受控共享作用域摘除指定媒体资产的请求载荷。
type MediaAssetDeleteRequest struct {
	MediaRef string `json:"mediaRef"`
}

// IsSafeMediaRef 校验 media:// 引用是否安全（拒绝路径穿越、反斜杠、冒号与控制字符）。
func IsSafeMediaRef(ref string) bool {
	return strings.HasPrefix(ref, "media://") && manifestcheck.IsSafeRelativePath(ref[8:])
}

// IsSafeViewFilePath 校验视图相对文件路径（≤ 512 字节且禁止越界、绝对路径与控制字符）。
func IsSafeViewFilePath(p string) bool {
	if len(p) == 0 || p[0] == '/' || p[len(p)-1] == '/' || strings.ContainsAny(p, `\:`) ||
		!validViewChars(p, MaxViewPathBytes, false) {
		return false
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return false
		}
	}
	return true
}

// IsSafeHTTPURL 校验外部链接仅允许无凭证 http:// 或 https:// 且无控制字符与空白。
func IsSafeHTTPURL(raw string) bool {
	if len(raw) == 0 || !validViewChars(raw, MaxViewURLLen, false) || strings.ContainsRune(raw, ' ') {
		return false
	}
	rest, ok := strings.CutPrefix(raw, "https://")
	if !ok {
		if rest, ok = strings.CutPrefix(raw, "http://"); !ok {
			return false
		}
	}
	if i := strings.IndexAny(rest, "/?#"); i >= 0 {
		rest = rest[:i]
	}
	if rest == "" || strings.ContainsAny(rest, `@\`) {
		return false
	}
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != "" && u.User == nil
}

// ValidateViewPage 校验分页参数范围（offset >= 0，limit ∈ [0, MaxViewListLimit]）。
func ValidateViewPage(offset, limit int) error {
	if offset < 0 || limit < 0 || limit > MaxViewListLimit {
		return NewError(CodeInvalidArgument, fmt.Sprintf("offset must be >= 0 and limit in 0..%d", MaxViewListLimit))
	}
	return nil
}

func validViewChars(s string, maxBytes int, allowCRLF bool) bool {
	return manifestcheck.ValidViewChars(s, maxBytes, allowCRLF)
}

func isOptID(s string) bool            { return s == "" || manifestcheck.IsValidOpaqueRef(s) }
func isOptMedia(s string) bool         { return s == "" || IsSafeMediaRef(s) }
func isOptText(s string, max int) bool { return s == "" || validViewChars(s, max, true) }

func isSafeMediaScope(s string) bool {
	return manifestcheck.IsValidOpaqueRef(s) && s != "." && s != ".." && !strings.ContainsAny(s, `/\`)
}

func isOptJSONObject(raw json.RawMessage, maxBytes int) bool {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return true
	}
	if len(trimmed) > MaxPayloadBytes {
		return false
	}
	var buf bytes.Buffer
	if err := json.Compact(&buf, trimmed); err != nil || buf.Len() > maxBytes {
		return false
	}
	node, err := strictjson.Parse(buf.Bytes(), MaxJSONDepth)
	return err == nil && node.Kind == strictjson.KindObject
}

type viewValidatable interface{ Validate() error }
type viewCheck struct{ err error }

func (v *viewCheck) ok(cond bool, msg string) {
	if v.err == nil && !cond {
		v.err = NewError(CodeInvalidArgument, msg)
	}
}

func (v *viewCheck) sub(cond bool, item viewValidatable) {
	if v.err == nil && cond {
		v.err = item.Validate()
	}
}

func viewOK(ok bool, msg string) error {
	if !ok {
		return NewError(CodeInvalidArgument, msg)
	}
	return nil
}

func viewID(id string) error {
	return viewOK(manifestcheck.IsValidOpaqueRef(id), "invalid identifier")
}

func (v *viewCheck) page(offset, limit int, cursor string) {
	if v.err == nil {
		v.err = ValidateViewPage(offset, limit)
	}
	v.ok(
		len(cursor) <= MaxViewShortTextRunes && (cursor == "" || manifestcheck.IsValidDisplayText(cursor, 1, MaxViewShortTextRunes)),
		"invalid cursor",
	)
}

func (v *viewCheck) lines(maxRunes int, vals ...string) {
	for _, s := range vals {
		v.ok(s == "" || manifestcheck.IsValidDisplayText(s, 1, maxRunes), "invalid text field")
	}
}

func checkViewSlice[T viewValidatable](v *viewCheck, items []T, max int) {
	v.ok(len(items) <= max, "items exceeds max length")
	for _, item := range items {
		if v.err == nil {
			v.err = item.Validate()
		}
	}
}

func validateListReq(offset, limit int, cursor, sessionID string, fields ...string) error {
	var v viewCheck
	v.page(offset, limit, cursor)
	v.ok(isOptID(sessionID), "invalid sessionId")
	v.lines(MaxViewShortTextRunes, fields...)
	return v.err
}

func validateListResp[T viewValidatable](
	offset, limit, total, unread int,
	cursor, sessionID, emptyHint string,
	filters []string,
	items []T,
) error {
	var v viewCheck
	v.ok(isOptID(sessionID) && total >= 0 && unread >= 0 && len(filters) <= 32, "invalid list metadata")
	v.page(offset, limit, cursor)
	v.lines(MaxViewShortTextRunes, emptyHint)
	for _, f := range filters {
		v.ok(manifestcheck.IsValidDisplayText(f, 1, 64), "invalid filters entry")
	}
	checkViewSlice(&v, items, MaxViewListLimit)
	return v.err
}

// Validate 校验 media.rw/list_meta 单条媒体元数据的引用路径与数值边界。
func (m MediaMetaItem) Validate() error {
	var v viewCheck
	v.ok(IsSafeMediaRef(m.MediaRef) && isOptMedia(m.ThumbRef) && isOptID(m.SessionID), "invalid media meta ref")
	v.ok(m.Size >= 0 && m.UpdatedAtUnix >= 0 && m.Width >= 0 && m.Height >= 0, "invalid media meta stats")
	v.lines(128, m.MIME)
	return v.err
}

// Validate 校验 media.rw/list_meta 请求的会话过滤与分页边界。
func (r MediaListMetaRequest) Validate() error {
	return validateListReq(r.Offset, r.Limit, "", r.SessionID)
}

// Validate 校验 media.rw/list_meta 响应的分页字段与元数据条目边界。
func (r MediaListMetaResponse) Validate() error {
	return validateListResp(r.Offset, r.Limit, r.Total, 0, "", r.SessionID, "", nil, r.Items)
}

// Validate 校验单条父级媒体血缘引用的安全路径与关系类型边界。
func (p MediaAssetParent) Validate() error {
	var v viewCheck
	v.ok(IsSafeMediaRef(p.MediaRef), "invalid parent mediaRef")
	v.lines(64, p.Relation)
	return v.err
}

// Validate 校验 media.rw/upsert_asset 请求的媒体引用、扩展 JSON 对象（≤ 16 KiB）与父级列表（≤ 16）边界。
func (r MediaAssetUpsertRequest) Validate() error {
	var v viewCheck
	v.ok(IsSafeMediaRef(r.MediaRef), "invalid mediaRef")
	v.ok(isOptID(r.SessionID) && isOptID(r.CallID), "invalid sessionId or callId")
	v.lines(MaxViewShortTextRunes, r.Kind, r.Source, r.Model, r.AspectRatio)
	v.lines(MaxViewTitleRunes, r.Title)
	v.ok(isOptText(r.Prompt, MaxViewTextBytes), "invalid prompt")
	v.ok(r.BatchIndex >= 0 && r.Width >= 0 && r.Height >= 0, "invalid asset dimensions or batchIndex")
	v.ok(isOptJSONObject(r.Extra, MaxMediaAssetExtraBytes), "extra must be a JSON object <= 16 KiB")
	checkViewSlice(&v, r.Parents, MaxMediaAssetParents)
	for _, p := range r.Parents {
		v.ok(p.MediaRef != r.MediaRef, "parent mediaRef must not equal asset mediaRef")
	}
	return v.err
}

// Validate 校验通用媒体资产条目的标识、引用、尺寸、扩展 JSON 对象与血缘邻接边界。
func (it MediaAssetItem) Validate() error {
	var v viewCheck
	v.ok(manifestcheck.IsValidOpaqueRef(it.ObjectID), "invalid objectId")
	v.ok(IsSafeMediaRef(it.MediaRef) && isOptMedia(it.ThumbRef), "invalid mediaRef")
	v.ok(it.Scope == "" || isSafeMediaScope(it.Scope), "invalid scope")
	v.ok(isOptID(it.SessionID) && isOptID(it.CallID), "invalid sessionId or callId")
	v.lines(MaxViewShortTextRunes, it.Kind, it.Source, it.MIME, it.Model, it.AspectRatio, it.SessionTitle)
	v.lines(MaxViewTitleRunes, it.Title)
	v.ok(isOptText(it.Prompt, MaxViewTextBytes), "invalid prompt")
	v.ok(it.Width >= 0 && it.Height >= 0 && it.BatchIndex >= 0 && it.FamilySize >= 0, "invalid asset stats")
	v.ok(
		manifestcheck.IsSafeNonNegInt64(it.Size, MaxSafeInt) &&
			manifestcheck.IsSafeNonNegInt64(it.CreatedAtUnix, MaxSafeInt) &&
			manifestcheck.IsSafeNonNegInt64(it.UpdatedAtUnix, MaxSafeInt),
		"invalid asset timestamps or size",
	)
	v.ok(isOptJSONObject(it.Extra, MaxMediaAssetExtraBytes), "extra must be a JSON object <= 16 KiB")
	v.ok(
		len(it.ParentIDs) <= MaxMediaAssetLineageRefs && len(it.ChildIDs) <= MaxMediaAssetLineageRefs,
		"lineage refs exceed max length",
	)
	for _, id := range it.ParentIDs {
		v.ok(manifestcheck.IsValidOpaqueRef(id) && id != it.ObjectID, "invalid parentId")
	}
	for _, id := range it.ChildIDs {
		v.ok(manifestcheck.IsValidOpaqueRef(id) && id != it.ObjectID, "invalid childId")
	}
	return v.err
}

// Validate 校验 media.rw/query_assets 请求的作用域白名单格式、筛选词与分页边界。
func (r MediaAssetQueryRequest) Validate() error {
	var v viewCheck
	v.page(r.Offset, r.Limit, "")
	v.ok(len(r.Scopes) <= MaxMediaAssetScopes, "scopes exceeds max length")
	for _, scope := range r.Scopes {
		v.ok(isSafeMediaScope(scope), "invalid scope")
	}
	v.ok(isOptID(r.SessionID), "invalid sessionId")
	v.lines(MaxViewShortTextRunes, r.Kind, r.Source, r.Query)
	return v.err
}

// Validate 校验 media.rw/query_assets 响应的分页元数据与全部媒体资产条目边界。
func (r MediaAssetQueryResponse) Validate() error {
	return validateListResp(r.Offset, r.Limit, r.Total, 0, "", "", "", nil, r.Items)
}

// Validate 校验通用媒体血缘有向边的节点标识、防自环约束、关系类型与时间戳边界。
func (e MediaLineageEdge) Validate() error {
	var v viewCheck
	v.ok(
		e.ParentID != e.ChildID &&
			manifestcheck.IsValidOpaqueRef(e.ParentID) &&
			manifestcheck.IsValidOpaqueRef(e.ChildID),
		"invalid lineage edge",
	)
	v.lines(64, e.Relation)
	v.ok(manifestcheck.IsSafeNonNegInt64(e.CreatedAtUnix, MaxSafeInt), "invalid edge createdAtUnix")
	return v.err
}

// Validate 校验 media.rw/lineage 请求的必填安全 media:// 引用。
func (r MediaAssetLineageRequest) Validate() error {
	return viewOK(IsSafeMediaRef(r.MediaRef), "invalid mediaRef")
}

// Validate 校验 media.rw/lineage 响应的根资产、家族成员列表与有向血缘边边界。
func (r MediaAssetLineageResponse) Validate() error {
	var v viewCheck
	v.err = r.Root.Validate()
	checkViewSlice(&v, r.Items, MaxMediaAssetLineageNodes)
	checkViewSlice(&v, r.Edges, MaxMediaAssetLineageEdges)
	return v.err
}

// Validate 校验 media.rw/delete_asset 请求的必填安全 media:// 引用。
func (r MediaAssetDeleteRequest) Validate() error {
	return viewOK(IsSafeMediaRef(r.MediaRef), "invalid mediaRef")
}

// CapAudioIO 授权插件复用宿主原生音频流播放与麦克风采集原语（audio.io）。
const CapAudioIO Capability = "audio.io"

// MaxAudioIOChunkBytes 等常量定义通用音频流播放与采集配额及 PCM 采样率边界。
const (
	MaxAudioIOChunkBytes     = 180 * 1024
	MaxAudioStreamsPerPlugin = 8
	MaxAudioStreamsGlobal    = 16
	MinAudioSampleRate       = 8000
	MaxAudioSampleRate       = 96000
)

// AudioIOEventKind 表示宿主经 audio.io_event 推送至插件的通用音频流事件类型。
type AudioIOEventKind string

// AudioIOEventEnded 等常量定义通用音频播放终态、播放听觉进度与麦克风采集增量事件类型。
const (
	AudioIOEventProgress     AudioIOEventKind = "progress"
	AudioIOEventEnded        AudioIOEventKind = "ended"
	AudioIOEventError        AudioIOEventKind = "error"
	AudioIOEventCaptureChunk AudioIOEventKind = "capture_chunk"
	AudioIOEventCaptureEnded AudioIOEventKind = "capture_ended"
	AudioIOEventCaptureError AudioIOEventKind = "capture_error"
)

// AudioPlayOpenRequest 描述 audio.io/play_open 打开流式 PCM16 播放通道的参数。
type AudioPlayOpenRequest struct {
	StreamID       string  `json:"streamId"`
	SampleRate     int     `json:"sampleRate"`
	Channels       int     `json:"channels,omitempty"`
	Speed          float64 `json:"speed,omitempty"`
	Volume         float64 `json:"volume,omitempty"`
	PreservesPitch bool    `json:"preservesPitch,omitempty"`
}

// AudioPlayWriteRequest 描述 audio.io/play_write 喂入一段 Base64 编码 16-bit 小端 PCM 采样的参数。
type AudioPlayWriteRequest struct {
	StreamID    string `json:"streamId"`
	PCM16Base64 string `json:"pcm16Base64"`
}

// AudioStreamIDRequest 供 play_eof/play_pause/play_resume/play_stop/capture_stop 复用的单流标识请求。
type AudioStreamIDRequest struct {
	StreamID string `json:"streamId"`
}

// AudioCaptureStartRequest 描述 audio.io/capture_start 启动麦克风实时 PCM16 采集的参数。
type AudioCaptureStartRequest struct {
	StreamID   string `json:"streamId"`
	SampleRate int    `json:"sampleRate,omitempty"`
	Channels   int    `json:"channels,omitempty"`
	FrameMs    int    `json:"frameMs,omitempty"`
	HighPass   bool   `json:"highPass,omitempty"`
}

// AudioIOEvent 描述宿主经 audio.io_event 推送给插件的播放听觉进度、结束/错误或麦克风采集分块与电平事件。
type AudioIOEvent struct {
	StreamID    string           `json:"streamId"`
	Kind        AudioIOEventKind `json:"kind"`
	PositionMs  int64            `json:"positionMs,omitempty"`
	PCM16Base64 string           `json:"pcm16Base64,omitempty"`
	SampleRate  int              `json:"sampleRate,omitempty"`
	Channels    int              `json:"channels,omitempty"`
	Level       float64          `json:"level,omitempty"`
	Peak        float64          `json:"peak,omitempty"`
	Error       string           `json:"error,omitempty"`
}

// IsValidAudioStreamID 校验通用音频流 ID 格式（不透明短标识，长度 <= 64）。
func IsValidAudioStreamID(id string) bool {
	return len(id) > 0 && len(id) <= 64 && manifestcheck.IsValidOpaqueRef(id)
}

// Validate 校验 audio.io/play_open 参数的流 ID、采样率、声道数及倍速/音量合法范围。
func (r AudioPlayOpenRequest) Validate() error {
	if !IsValidAudioStreamID(r.StreamID) {
		return NewError(CodeInvalidArgument, "invalid audio streamId")
	}
	if r.SampleRate < MinAudioSampleRate || r.SampleRate > MaxAudioSampleRate {
		return NewError(CodeInvalidArgument, "audio sampleRate out of range [8000..96000]")
	}
	if r.Channels != 0 && r.Channels != 1 && r.Channels != 2 {
		return NewError(CodeInvalidArgument, "audio channels must be 1 or 2")
	}
	if r.Speed != 0 && (math.IsNaN(r.Speed) || math.IsInf(r.Speed, 0) || r.Speed < 0.5 || r.Speed > 4.0) {
		return NewError(CodeInvalidArgument, "audio speed out of range [0.5..4.0]")
	}
	if r.Volume != 0 && (math.IsNaN(r.Volume) || math.IsInf(r.Volume, 0) || r.Volume < 0 || r.Volume > 2.0) {
		return NewError(CodeInvalidArgument, "audio volume out of range [0..2.0]")
	}
	return nil
}

// Validate 校验 audio.io/capture_start 参数的流 ID、采样率、声道数与帧长范围。
func (r AudioCaptureStartRequest) Validate() error {
	if !IsValidAudioStreamID(r.StreamID) {
		return NewError(CodeInvalidArgument, "invalid audio streamId")
	}
	if r.SampleRate != 0 && (r.SampleRate < MinAudioSampleRate || r.SampleRate > MaxAudioSampleRate) {
		return NewError(CodeInvalidArgument, "capture sampleRate out of range [8000..96000]")
	}
	if r.Channels != 0 && r.Channels != 1 && r.Channels != 2 {
		return NewError(CodeInvalidArgument, "capture channels must be 1 or 2")
	}
	if r.FrameMs != 0 && (r.FrameMs < 10 || r.FrameMs > 200) {
		return NewError(CodeInvalidArgument, "capture frameMs out of range [10..200]")
	}
	return nil
}

// DecodeAudioIOEvent 严格解码宿主发往插件的 audio.io_event 通知载荷。
func DecodeAudioIOEvent(raw json.RawMessage) (AudioIOEvent, error) {
	if len(raw) == 0 || len(raw) > MaxFrameBytes {
		return AudioIOEvent{}, NewError(CodeInvalidArgument, "invalid audio.io_event payload size")
	}
	var ev AudioIOEvent
	if err := json.Unmarshal(raw, &ev); err != nil {
		return AudioIOEvent{}, NewError(CodeInvalidArgument, "invalid audio.io_event json")
	}
	if !IsValidAudioStreamID(ev.StreamID) {
		return AudioIOEvent{}, NewError(CodeInvalidArgument, "invalid audio.io_event streamId")
	}
	switch ev.Kind {
	case AudioIOEventProgress, AudioIOEventEnded, AudioIOEventError, AudioIOEventCaptureChunk, AudioIOEventCaptureEnded, AudioIOEventCaptureError:
	default:
		return AudioIOEvent{}, NewError(CodeInvalidArgument, "unsupported audio.io_event kind")
	}
	if ev.PositionMs < 0 {
		return AudioIOEvent{}, NewError(CodeInvalidArgument, "negative audio.io_event positionMs")
	}
	if ev.PCM16Base64 != "" {
		buf, err := base64.StdEncoding.DecodeString(ev.PCM16Base64)
		if err != nil || len(buf) > MaxAudioIOChunkBytes {
			return AudioIOEvent{}, NewError(CodeInvalidArgument, "invalid audio.io_event pcm16Base64")
		}
	}
	if math.IsNaN(ev.Level) || math.IsInf(ev.Level, 0) || math.IsNaN(ev.Peak) || math.IsInf(ev.Peak, 0) {
		return AudioIOEvent{}, NewError(CodeInvalidArgument, "non-finite audio level")
	}
	return ev, nil
}
