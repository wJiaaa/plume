// views_device.go 定义 media_gallery 标准 ui.rpc 强类型 DTO、
// media.rw 元数据列表 DTO 及分页与安全边界校验函数（零具体业务/PluginID 绑定）。
package pluginapi

import (
	"fmt"
	"net/url"
	"strings"

	"github.com/wJiaaa/plume/pkg/internal/manifestcheck"
)

// MediaGalleryRPCList 等常量定义媒体画廊标准 ui.rpc 方法名及分页与文本安全边界。
const (
	MediaGalleryRPCList   = "media_gallery.list"
	MediaGalleryRPCDetail = "media_gallery.detail"
	MediaGalleryRPCAction = "media_gallery.action"
	DefaultViewListLimit  = 50
	MaxViewListLimit      = 200
	MaxViewPathBytes      = 512
	MaxViewURLLen         = 2048
	MaxAttachMediaRefs    = 16
	MaxViewActions        = 32
	MaxViewMetaEntries    = 32
	MaxViewTextBytes      = 64 * 1024
	MaxViewShortTextRunes = 256
	MaxViewTitleRunes     = 512
)

// MediaGalleryAction 描述媒体画廊条目或详情页可触发的受控动作按钮。
type MediaGalleryAction struct {
	ID       string `json:"id"`
	Label    string `json:"label"`
	Icon     string `json:"icon,omitempty"`
	Tone     string `json:"tone,omitempty"`
	Disabled bool   `json:"disabled,omitempty"`
}

// MediaGalleryLineageEdge 描述媒体画廊谱系图中的有向父子衍生关系边。
type MediaGalleryLineageEdge struct {
	ParentID string `json:"parentId"`
	ChildID  string `json:"childId"`
	Relation string `json:"relation,omitempty"`
}

// MediaGalleryItem 描述媒体画廊中的单条媒体资产、生成元信息与谱系摘要。
type MediaGalleryItem struct {
	ID            string               `json:"id"`
	MediaRef      string               `json:"mediaRef"`
	ThumbRef      string               `json:"thumbRef,omitempty"`
	MIME          string               `json:"mime,omitempty"`
	Width         int                  `json:"width,omitempty"`
	Height        int                  `json:"height,omitempty"`
	Title         string               `json:"title,omitempty"`
	Prompt        string               `json:"prompt,omitempty"`
	Model         string               `json:"model,omitempty"`
	AspectRatio   string               `json:"aspectRatio,omitempty"`
	SessionID     string               `json:"sessionId,omitempty"`
	SessionTitle  string               `json:"sessionTitle,omitempty"`
	CreatedAtUnix int64                `json:"createdAtUnix,omitempty"`
	BatchIndex    int                  `json:"batchIndex,omitempty"`
	Kind          string               `json:"kind,omitempty"`
	FamilySize    int                  `json:"familySize,omitempty"`
	ParentIDs     []string             `json:"parentIds,omitempty"`
	ChildIDs      []string             `json:"childIds,omitempty"`
	Actions       []MediaGalleryAction `json:"actions,omitempty"`
}

// MediaGalleryListRequest 描述 media_gallery.list 分页检索请求载荷。
type MediaGalleryListRequest struct {
	SessionID string `json:"sessionId,omitempty"`
	Kind      string `json:"kind,omitempty"`
	Query     string `json:"query,omitempty"`
	Cursor    string `json:"cursor,omitempty"`
	Offset    int    `json:"offset,omitempty"`
	Limit     int    `json:"limit,omitempty"`
	Refresh   bool   `json:"refresh,omitempty"`
}

// MediaGalleryListResponse 描述 media_gallery.list 分页检索响应载荷。
type MediaGalleryListResponse struct {
	Items        []MediaGalleryItem `json:"items"`
	Total        int                `json:"total"`
	Offset       int                `json:"offset"`
	Limit        int                `json:"limit"`
	HasMore      bool               `json:"hasMore"`
	NextCursor   string             `json:"nextCursor,omitempty"`
	EmptyLibrary bool               `json:"emptyLibrary,omitempty"`
}

// MediaGalleryDetailRequest 描述 media_gallery.detail 单条详情与谱系查询请求载荷。
type MediaGalleryDetailRequest struct {
	ItemID string `json:"itemId"`
}

// MediaGalleryDetailResponse 描述 media_gallery.detail 单条详情、谱系家族成员与边集合响应载荷。
type MediaGalleryDetailResponse struct {
	Item    MediaGalleryItem          `json:"item"`
	Family  []MediaGalleryItem        `json:"family,omitempty"`
	Edges   []MediaGalleryLineageEdge `json:"edges,omitempty"`
	Actions []MediaGalleryAction      `json:"actions,omitempty"`
}

// MediaGalleryActionRequest 描述 media_gallery.action 动作执行请求载荷。
type MediaGalleryActionRequest struct {
	ItemID   string            `json:"itemId"`
	ActionID string            `json:"actionId"`
	Params   map[string]string `json:"params,omitempty"`
}

// MediaGalleryActionResponse 描述 media_gallery.action 动作执行响应载荷。
type MediaGalleryActionResponse struct {
	OK               bool     `json:"ok"`
	Message          string   `json:"message,omitempty"`
	SelectItemID     string   `json:"selectItemId,omitempty"`
	Refresh          bool     `json:"refresh,omitempty"`
	AttachMediaRefs  []string `json:"attachMediaRefs,omitempty"`
	DraftText        string   `json:"draftText,omitempty"`
	CopyMediaRef     string   `json:"copyMediaRef,omitempty"`
	AnnotateMediaRef string   `json:"annotateMediaRef,omitempty"`
	OpenSessionID    string   `json:"openSessionId,omitempty"`
}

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

// IsSafeMediaRef 校验 media:// 引用是否安全（拒绝路径穿越、反斜杠、冒号与控制字符）。
func IsSafeMediaRef(ref string) bool {
	return strings.HasPrefix(ref, "media://") && manifestcheck.IsSafeRelativePath(ref[8:])
}

// IsSafeViewFilePath 校验视图相对文件路径（≤ 512 字节且禁止越界、绝对路径与控制字符）。
func IsSafeViewFilePath(p string) bool {
	if len(p) == 0 || p[0] == '/' || p[len(p)-1] == '/' || strings.ContainsAny(p, `\:`) || !validViewChars(p, MaxViewPathBytes, false) {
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
func isOptURL(s string) bool           { return s == "" || IsSafeHTTPURL(s) }
func isOptMedia(s string) bool         { return s == "" || IsSafeMediaRef(s) }
func isOptText(s string, max int) bool { return s == "" || validViewChars(s, max, true) }
func isViewTone(t string) bool {
	return t == "" || t == "neutral" || t == "info" || t == "success" || t == "warning" || t == "danger"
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
	v.ok(len(cursor) <= MaxViewShortTextRunes && (cursor == "" || manifestcheck.IsValidDisplayText(cursor, 1, MaxViewShortTextRunes)), "invalid cursor")
}
func (v *viewCheck) lines(maxRunes int, vals ...string) {
	for _, s := range vals {
		v.ok(s == "" || manifestcheck.IsValidDisplayText(s, 1, maxRunes), "invalid text field")
	}
}
func (v *viewCheck) meta(m map[string]string) {
	v.ok(len(m) <= MaxViewMetaEntries, "meta exceeds max entries")
	for k, val := range m {
		v.ok(manifestcheck.IsValidDisplayText(k, 1, 64) && (val == "" || manifestcheck.IsValidDisplayText(val, 1, MaxViewShortTextRunes)), "invalid meta")
	}
}
func (v *viewCheck) galleryActions(gal []MediaGalleryAction) {
	v.ok(len(gal) <= MaxViewActions, "actions exceeds max items")
	for _, a := range gal {
		v.ok(manifestcheck.IsValidOpaqueRef(a.ID) && manifestcheck.IsValidDisplayText(a.Label, 1, 80) && isViewTone(a.Tone), "invalid action")
		v.lines(64, a.Icon)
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
func checkReqViewID(id string) error {
	if !manifestcheck.IsValidOpaqueRef(id) {
		return NewError(CodeInvalidArgument, "invalid itemId")
	}
	return nil
}
func validateListReq(offset, limit int, cursor, sessionID string, fields ...string) error {
	var v viewCheck
	v.page(offset, limit, cursor)
	v.ok(isOptID(sessionID), "invalid sessionId")
	v.lines(MaxViewShortTextRunes, fields...)
	return v.err
}
func validateListResp[T viewValidatable](offset, limit, total, unread int, cursor, sessionID, emptyHint string, filters []string, items []T) error {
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
func validateActionReq(itemID, actionID, filePath string, line int, body string, params map[string]string) error {
	var v viewCheck
	v.ok(manifestcheck.IsValidOpaqueRef(itemID) && manifestcheck.IsValidOpaqueRef(actionID), "invalid itemId/actionId")
	v.ok((filePath == "" || IsSafeViewFilePath(filePath)) && line >= 0 && isOptText(body, MaxViewTextBytes), "invalid action args")
	v.meta(params)
	return v.err
}
func validateActionResp(msg, promptText, draftText, openURL, openSess, selectID, copyRef, annRef string, refs []string) error {
	var v viewCheck
	v.lines(MaxViewShortTextRunes, msg)
	v.ok(isOptText(promptText, MaxViewTextBytes) && isOptText(draftText, MaxViewTextBytes), "invalid response text")
	v.ok(isOptURL(openURL) && isOptID(openSess) && isOptID(selectID), "invalid response target")
	v.ok(isOptMedia(copyRef) && isOptMedia(annRef) && len(refs) <= MaxAttachMediaRefs, "invalid mediaRef")
	for _, ref := range refs {
		v.ok(IsSafeMediaRef(ref), "invalid attachMediaRefs entry")
	}
	return v.err
}

// Validate 校验媒体画廊单条媒体资产的 media:// 引用、尺寸与谱系字段边界。
func (it MediaGalleryItem) Validate() error {
	var v viewCheck
	v.ok(manifestcheck.IsValidOpaqueRef(it.ID) && IsSafeMediaRef(it.MediaRef) && isOptMedia(it.ThumbRef), "invalid mediaRef")
	v.lines(MaxViewShortTextRunes, it.MIME, it.Model, it.AspectRatio, it.SessionTitle, it.Kind)
	v.lines(MaxViewTitleRunes, it.Title)
	v.ok(isOptText(it.Prompt, MaxViewTextBytes) && isOptID(it.SessionID) && it.CreatedAtUnix >= 0, "invalid item metadata")
	v.ok(it.Width >= 0 && it.Height >= 0 && it.BatchIndex >= 0 && it.FamilySize >= 0 && len(it.ParentIDs) <= 64 && len(it.ChildIDs) <= 64, "invalid item stats")
	for _, id := range append(append([]string(nil), it.ParentIDs...), it.ChildIDs...) {
		v.ok(manifestcheck.IsValidOpaqueRef(id), "invalid lineage id")
	}
	v.galleryActions(it.Actions)
	return v.err
}

// Validate 校验 media_gallery.list 请求的分页与查询参数边界。
func (r MediaGalleryListRequest) Validate() error {
	return validateListReq(r.Offset, r.Limit, r.Cursor, r.SessionID, r.Kind, r.Query)
}

// Validate 校验 media_gallery.list 响应的分页元数据与媒体条目边界。
func (r MediaGalleryListResponse) Validate() error {
	return validateListResp(r.Offset, r.Limit, r.Total, 0, r.NextCursor, "", "", nil, r.Items)
}

// Validate 校验 media_gallery.detail 请求的条目 ID 合法性。
func (r MediaGalleryDetailRequest) Validate() error { return checkReqViewID(r.ItemID) }

// Validate 校验 media_gallery.detail 响应的条目、谱系成员、边集合与动作边界。
func (r MediaGalleryDetailResponse) Validate() error {
	var v viewCheck
	v.err = r.Item.Validate()
	checkViewSlice(&v, r.Family, MaxViewListLimit)
	v.ok(len(r.Edges) <= MaxViewListLimit*2, "edges exceeds max items")
	for _, e := range r.Edges {
		v.ok(e.ParentID != e.ChildID && manifestcheck.IsValidOpaqueRef(e.ParentID) && manifestcheck.IsValidOpaqueRef(e.ChildID), "invalid edge")
		v.lines(64, e.Relation)
	}
	v.galleryActions(r.Actions)
	return v.err
}

// Validate 校验 media_gallery.action 请求的标识与参数边界。
func (r MediaGalleryActionRequest) Validate() error {
	return validateActionReq(r.ItemID, r.ActionID, "", 0, "", r.Params)
}

// Validate 校验 media_gallery.action 响应的媒体引用、草稿文本与会话跳转边界。
func (r MediaGalleryActionResponse) Validate() error {
	return validateActionResp(r.Message, "", r.DraftText, "", r.OpenSessionID, r.SelectItemID, r.CopyMediaRef, r.AnnotateMediaRef, r.AttachMediaRefs)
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
