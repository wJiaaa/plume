// web_popup.go 承载插件网页经 window.plume 请求的宿主原生弹窗（菜单、确认框、选模型）。
// 桥接协程解析、限幅后按表面登记并阻塞等待；网页舞台在 WebView 之后用基座浮层绘制，用户选择或关闭后回填结果。
package nativeslots

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"strconv"
	"strings"
	"sync/atomic"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/app/state/kit/modelpicker"
	"plume/internal/infra/locales"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// WebPopupKind 是网页弹窗的桥接请求类型，与 bridge.js 发出的 kind 一一对应。
type WebPopupKind string

const (
	WebPopupMenu      WebPopupKind = "popup.menu"
	WebPopupConfirm   WebPopupKind = "popup.confirm"
	WebPopupPickModel WebPopupKind = "popup.pickModel"
)

// 请求限幅：超限直接报错而不截断，让插件作者在开发期就发现问题。
const (
	maxWebPopupItems     = 64
	maxWebPopupID        = 128
	maxWebPopupLabel     = 120
	maxWebPopupTitle     = 200
	maxWebPopupMessage   = 2000
	maxWebPopupCoord     = 100000
	webPopupMenuMaxWidth = 320
)

var (
	webPopupNull  = json.RawMessage("null")
	webPopupFalse = json.RawMessage("false")
	webPopupTrue  = json.RawMessage("true")
)

// WebPopupAnchor 是锚点在网页视口内的矩形（CSS px，与舞台逻辑像素一比一）；宽高为 0 时按点处理。
type WebPopupAnchor struct {
	X      float32 `json:"x"`
	Y      float32 `json:"y"`
	Width  float32 `json:"width"`
	Height float32 `json:"height"`
}

// WebPopupItem 是菜单中的一项；Type 为 "separator" 时只表示一条分隔线。
type WebPopupItem struct {
	Type     string `json:"type"`
	ID       string `json:"id"`
	Label    string `json:"label"`
	Icon     string `json:"icon"`
	Hint     string `json:"hint"`
	Danger   bool   `json:"danger"`
	Disabled bool   `json:"disabled"`
	Checked  bool   `json:"checked"`
}

// WebPopupRequest 是网页弹窗请求，各类型只读取自己用到的字段。
type WebPopupRequest struct {
	Kind         WebPopupKind   `json:"-"`
	Anchor       WebPopupAnchor `json:"anchor"`
	Label        string         `json:"label"`
	Items        []WebPopupItem `json:"items"`
	Title        string         `json:"title"`
	Message      string         `json:"message"`
	ConfirmLabel string         `json:"confirmLabel"`
	CancelLabel  string         `json:"cancelLabel"`
	Tone         string         `json:"tone"`
	Current      string         `json:"current"`
	DefaultLabel string         `json:"defaultLabel"`
}

// ParseWebPopup 解析并校验网页弹窗请求：文案去首尾空白，坐标钳到合理范围，未知图标名在绘制时忽略。
func ParseWebPopup(kind string, raw json.RawMessage) (WebPopupRequest, error) {
	var req WebPopupRequest
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &req); err != nil {
			return req, invalidWebPopup("malformed popup options")
		}
	}
	req.Kind = WebPopupKind(strings.TrimSpace(kind))
	req.Anchor = clampWebPopupAnchor(req.Anchor)
	req.Label = strings.TrimSpace(req.Label)
	if tooLongText(req.Label, maxWebPopupLabel) {
		return req, invalidWebPopup("popup label too long")
	}
	switch req.Kind {
	case WebPopupMenu:
		return req, normalizeWebMenu(&req)
	case WebPopupConfirm:
		return req, normalizeWebConfirm(&req)
	case WebPopupPickModel:
		req.Current, req.DefaultLabel = strings.TrimSpace(req.Current), strings.TrimSpace(req.DefaultLabel)
		if len(req.Current) > 4*maxWebPopupID || tooLongText(req.DefaultLabel, maxWebPopupLabel) {
			return req, invalidWebPopup("pickModel options too long")
		}
		return req, nil
	}
	return req, pluginapi.NewError(pluginapi.CodeUnsupported, fmt.Sprintf("unsupported popup kind %q", kind))
}

func normalizeWebMenu(req *WebPopupRequest) error {
	if len(req.Items) > maxWebPopupItems {
		return invalidWebPopup("menu has too many items")
	}
	items, actionable := make([]WebPopupItem, 0, len(req.Items)), 0
	for _, it := range req.Items {
		if strings.TrimSpace(it.Type) == "separator" {
			items = append(items, WebPopupItem{Type: "separator"})
			continue
		}
		it.Type = ""
		it.ID, it.Label = strings.TrimSpace(it.ID), strings.TrimSpace(it.Label)
		it.Icon, it.Hint = strings.TrimSpace(it.Icon), strings.TrimSpace(it.Hint)
		if it.ID == "" || it.Label == "" {
			return invalidWebPopup("menu item requires id and label")
		}
		if len(it.ID) > maxWebPopupID || tooLongText(it.Label, maxWebPopupLabel) || tooLongText(it.Hint, maxWebPopupLabel) {
			return invalidWebPopup("menu item id, label or hint too long")
		}
		items = append(items, it)
		actionable++
	}
	if actionable == 0 {
		return invalidWebPopup("menu requires at least one item")
	}
	req.Items = items
	return nil
}

func normalizeWebConfirm(req *WebPopupRequest) error {
	req.Title, req.Message = strings.TrimSpace(req.Title), strings.TrimSpace(req.Message)
	req.ConfirmLabel, req.CancelLabel = strings.TrimSpace(req.ConfirmLabel), strings.TrimSpace(req.CancelLabel)
	req.Tone = strings.TrimSpace(req.Tone)
	if req.Title == "" {
		// 只给正文时提为标题，避免对话框出现空标题行。
		req.Title, req.Message = req.Message, ""
	}
	switch {
	case req.Title == "":
		return invalidWebPopup("confirm requires title or message")
	case tooLongText(req.Title, maxWebPopupTitle) || tooLongText(req.Message, maxWebPopupMessage):
		return invalidWebPopup("confirm title or message too long")
	case tooLongText(req.ConfirmLabel, maxWebPopupLabel) || tooLongText(req.CancelLabel, maxWebPopupLabel):
		return invalidWebPopup("confirm button label too long")
	case req.Tone != "" && req.Tone != "primary" && req.Tone != "danger":
		return invalidWebPopup(fmt.Sprintf("unsupported confirm tone %q", req.Tone))
	}
	return nil
}

func clampWebPopupAnchor(a WebPopupAnchor) WebPopupAnchor {
	clamp := func(v, lo float32) float32 { return min(max(v, lo), maxWebPopupCoord) }
	return WebPopupAnchor{
		X: clamp(a.X, -maxWebPopupCoord), Y: clamp(a.Y, -maxWebPopupCoord),
		Width: clamp(a.Width, 0), Height: clamp(a.Height, 0),
	}
}

func tooLongText(v string, maxRunes int) bool { return utf8.RuneCountInString(v) > maxRunes }

func invalidWebPopup(msg string) error {
	return pluginapi.NewError(pluginapi.CodeInvalidArgument, msg)
}

// emptyWebPopupResult 是用户关闭弹窗、未作选择时回传网页的结果：确认框为 false，其余为 null。
func emptyWebPopupResult(kind WebPopupKind) json.RawMessage {
	if kind == WebPopupConfirm {
		return webPopupFalse
	}
	return webPopupNull
}

// WebPopups 按表面维护至多一个挂起的网页弹窗。桥接协程登记后阻塞等待、UI 线程绘制并回填结果，两侧跨线程，
// 所以挂起表用写时复制快照 + CAS 原子替换（与 pluginui.uiNotifier 同一做法），不持锁，也不在替换过程中调用回调。
type WebPopups struct {
	seq     atomic.Uint64
	pending atomic.Pointer[map[string]*webPopup]
	notify  func()
}

type webPopup struct {
	id   uint64
	req  WebPopupRequest
	done chan json.RawMessage
}

// NewWebPopups 构造网页弹窗宿主；notify 在弹窗登记或收尾后调用，用来递增舞台订阅的 UI 版本。
func NewWebPopups(notify func()) *WebPopups {
	return &WebPopups{notify: notify}
}

// Await 登记 surfaceID 的弹窗并阻塞到用户选择、关闭或 ctx 结束，返回可直接回传网页的 JSON 结果。
// 同表面的新请求会以空结果收尾旧弹窗；与挂起弹窗同类、同锚点的请求视为再次点击触发按钮，只关闭不重开。
func (h *WebPopups) Await(ctx context.Context, surfaceID string, req WebPopupRequest) json.RawMessage {
	if h == nil {
		return emptyWebPopupResult(req.Kind)
	}
	p := &webPopup{id: h.seq.Add(1), req: req, done: make(chan json.RawMessage, 1)}
	toggled := false
	old := h.swap(surfaceID, func(cur *webPopup) (*webPopup, bool) {
		toggled = cur != nil && req.Kind != WebPopupConfirm && cur.req.Kind == req.Kind && cur.req.Anchor == req.Anchor
		if toggled {
			return nil, true
		}
		return p, true
	})
	if old != nil {
		old.done <- emptyWebPopupResult(old.req.Kind)
	}
	h.changed()
	if toggled {
		return emptyWebPopupResult(req.Kind)
	}
	select {
	case res := <-p.done:
		return res
	case <-ctx.Done():
		h.finish(surfaceID, p.id, emptyWebPopupResult(req.Kind))
		return emptyWebPopupResult(req.Kind)
	}
}

// Dismiss 以空结果收尾 surfaceID 上挂起的弹窗（舞台卸载或被遮挡时调用）。
func (h *WebPopups) Dismiss(surfaceID string) {
	if id, req := h.active(surfaceID); id != 0 {
		h.finish(surfaceID, id, emptyWebPopupResult(req.Kind))
	}
}

func (h *WebPopups) active(surfaceID string) (uint64, WebPopupRequest) {
	if h == nil {
		return 0, WebPopupRequest{}
	}
	if snap := h.pending.Load(); snap != nil {
		if p := (*snap)[surfaceID]; p != nil {
			return p.id, p.req
		}
	}
	return 0, WebPopupRequest{}
}

// finish 以 res 收尾仍挂起的 id 弹窗；重复或过期的收尾（如选中后紧随的关闭回调）直接忽略。
func (h *WebPopups) finish(surfaceID string, id uint64, res json.RawMessage) {
	if h == nil {
		return
	}
	removed := h.swap(surfaceID, func(cur *webPopup) (*webPopup, bool) {
		return nil, cur != nil && cur.id == id
	})
	if removed == nil {
		return
	}
	removed.done <- res
	h.changed()
}

// swap 原子替换 surfaceID 的挂起弹窗：next 依据当前值给出新值（nil 表示移除）与是否替换；替换成功时返回被换下的旧弹窗。
// 一个弹窗只会被一次成功的替换换下，由拿到它的调用方投递结果，所以每个弹窗恰好收尾一次，缓冲为 1 的 done 不会阻塞。
func (h *WebPopups) swap(surfaceID string, next func(cur *webPopup) (*webPopup, bool)) *webPopup {
	for {
		snap := h.pending.Load()
		var cur *webPopup
		if snap != nil {
			cur = (*snap)[surfaceID]
		}
		val, ok := next(cur)
		if !ok {
			return nil
		}
		nextMap := make(map[string]*webPopup, 1)
		if snap != nil {
			maps.Copy(nextMap, *snap)
		}
		if val == nil {
			delete(nextMap, surfaceID)
		} else {
			nextMap[surfaceID] = val
		}
		if h.pending.CompareAndSwap(snap, &nextMap) {
			return cur
		}
	}
}

func (h *WebPopups) changed() {
	if h.notify != nil {
		h.notify()
	}
}

// Render 在网页舞台内紧随 WebView 之后绘制该表面挂起的弹窗。MyGo 会把其后绘制的浮层盖在网页之上，
// 锚点盒按网页视口坐标绝对定位在舞台内，因此无需换算窗口坐标；舞台卸载时以空结果收尾，避免网页一侧永久等待。
// rev 是弹窗登记与收尾时都会递增的 UI 版本读取器；models 为 nil 时桥接层已拒绝选模型请求。
func (h *WebPopups) Render(surfaceID string, rev func() uint64, models func() []modelpicker.Option) {
	if h == nil || rev == nil {
		return
	}
	ui.OnCleanup(func() { h.Dismiss(surfaceID) })
	ui.DynamicOn(func() uint64 {
		_ = rev()
		id, _ := h.active(surfaceID)
		return id
	}, func(id uint64) {
		cur, req := h.active(surfaceID)
		if id == 0 || cur != id {
			return
		}
		done := func(res json.RawMessage) { h.finish(surfaceID, id, res) }
		// 基座浮层会先回调关闭、再回调选中，所以关闭时的空结果推迟到本轮事件之后，让选中结果先落定。
		c := ui.Current()
		dismissLater := func() { c.Post(func() { done(emptyWebPopupResult(req.Kind)) }) }
		key := "plugin-web-popup-" + surfaceID + "-" + strconv.FormatUint(id, 10)
		switch req.Kind {
		case WebPopupConfirm:
			renderWebConfirm(key, req, done)
		case WebPopupMenu:
			renderWebMenu(key, webPopupAnchorBox(key, req.Anchor), req, done, dismissLater)
		case WebPopupPickModel:
			renderWebModelPicker(key, webPopupAnchorBox(key, req.Anchor), req, models, done, dismissLater)
		}
	})
}

// webPopupAnchorBox 在舞台内按网页视口坐标放一个不可见、不接指针的锚点盒，供浮层定位与自动翻边。
func webPopupAnchorBox(key string, a WebPopupAnchor) ui.Element {
	return ui.Box().Key(key+"-anchor").Style(
		s.Position(s.Absolute), s.Left(a.X), s.Top(a.Y), s.Width(max(a.Width, 1)), s.Height(max(a.Height, 1)),
	).PassThrough(true).AccessHidden(true)
}

func renderWebMenu(key string, anchor ui.Element, req WebPopupRequest, done func(json.RawMessage), dismiss func()) {
	items := make([]overlay.DropdownItem, 0, len(req.Items))
	separate := false
	for _, it := range req.Items {
		if it.Type == "separator" {
			separate = len(items) > 0
			continue
		}
		icon, _ := icons.Lookup(it.Icon)
		picked, _ := json.Marshal(it.ID)
		items = append(items, overlay.DropdownItem{
			Key: key + "-item-" + strconv.Itoa(len(items)), Title: it.Label, Icon: icon, TrailingText: it.Hint,
			Selected: it.Checked, Danger: it.Danger, Disabled: it.Disabled, SeparatorBefore: separate,
			OnSelect: func() { done(picked) },
		})
		separate = false
	}
	overlay.Dropdown(overlay.DropdownSpec{
		Key: key, Anchor: anchor, Placement: overlay.PlacementBottom, Align: overlay.AlignStart,
		NoGap:     req.Anchor.Width == 0 && req.Anchor.Height == 0,
		WidthMode: overlay.WidthClamp, MinWidth: overlay.PopoverWidthCompact, MaxWidth: webPopupMenuMaxWidth,
		Role: ui.RoleMenu, Label: req.Label, ClosePolicy: overlay.OutsideOnly,
		Items:   func() []overlay.DropdownItem { return items },
		OnClose: dismiss,
	})
}

func renderWebConfirm(key string, req WebPopupRequest, done func(json.RawMessage)) {
	tone := overlay.DialogTonePrimary
	if req.Tone == "danger" {
		tone = overlay.DialogToneDanger
	}
	cancelLabel := req.CancelLabel
	overlay.ConfirmDialog(overlay.ConfirmDialogSpec{
		BackdropKey: key + "-backdrop", DialogKey: key + "-dialog",
		Title: req.Title, Detail: req.Message,
		CancelKey: key + "-cancel", CancelLabel: func() string { return cmp.Or(cancelLabel, locales.CommonCancel()) },
		ConfirmKey: key + "-confirm", ConfirmLabel: cmp.Or(req.ConfirmLabel, locales.CommonConfirm()), ConfirmTone: tone,
		OnCancel:  func() { done(webPopupFalse) },
		OnConfirm: func() { done(webPopupTrue) },
	})
}

func renderWebModelPicker(
	key string, anchor ui.Element, req WebPopupRequest, models func() []modelpicker.Option,
	done func(json.RawMessage), dismiss func(),
) {
	if models == nil {
		done(webPopupNull)
		return
	}
	st := &modelpicker.State{}
	st.SetOpen(true)
	label, current, defaultLabel := req.Label, req.Current, req.DefaultLabel
	var followDefault func() string
	if defaultLabel != "" {
		followDefault = func() string { return defaultLabel }
	}
	modelpicker.BuildPopover(st, modelpicker.Spec{
		Key: key, Label: func() string { return label }, PlainRowLabel: true, AnchorOverride: &anchor,
		SelectedID: func() string { return current }, Options: models, FollowDefaultLabel: followDefault,
		Placement: overlay.PlacementBottom, Align: overlay.AlignStart, Reduced: ui.Untrack(theme.Reduced()),
		OnSelect: func(id string) { done(pickedModelResult(id, ui.Untrack(models))) },
		OnClose:  dismiss,
	})
}

// pickedModelResult 把选中的模型投影为回传网页的对象；id 为空串表示用户选了「跟随默认」。
func pickedModelResult(id string, options []modelpicker.Option) json.RawMessage {
	out := map[string]string{"id": strings.TrimSpace(id)}
	for _, o := range options {
		if o.ID == out["id"] {
			out["name"], out["provider"], out["modelId"] = o.Name, o.Provider, o.ModelID
			break
		}
	}
	raw, _ := json.Marshal(out)
	return raw
}
