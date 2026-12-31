// preview_validate.go 实现交互网页预览的安全/配额校验、bridge.js 注入，
// 以及 PreviewHost 的静帧缓存、旋钮参数合并与错误上报辅助方法。
package preview

import (
	"bytes"
	"cmp"
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"maps"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo"

	"plume/internal/app/desktop/bridge/web/preview/pagekit"
	"plume/internal/app/state/kit"
)

//go:embed bridge.js
var previewBridgeJS string

// ValidateSnapshotID 强校验快照 ID 仅由小写字母、数字和连字符构成（^[a-z0-9-]+$，长度 1..64）。
func ValidateSnapshotID(id string) error {
	if len(id) == 0 || len(id) > MaxSnapshotIDLen {
		return ErrInvalidSnapshotID
	}
	for i := 0; i < len(id); i++ {
		ch := id[i]
		if !((ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') || ch == '-') {
			return ErrInvalidSnapshotID
		}
	}
	return nil
}

// ValidateStateJSON 校验并压缩规范化 plume.state JSON，强制 <= 16 KiB。
func ValidateStateJSON(raw json.RawMessage) (json.RawMessage, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return json.RawMessage(`{}`), nil
	}
	if !json.Valid(trimmed) {
		return nil, ErrInvalidStateJSON
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, trimmed); err != nil {
		return nil, ErrInvalidStateJSON
	}
	if compact.Len() > MaxStateBytes {
		return nil, fmt.Errorf("%w: got %d bytes (max %d)", ErrStateTooLarge, compact.Len(), MaxStateBytes)
	}
	return json.RawMessage(compact.Bytes()), nil
}

// ValidateTweakSchema 严格校验 plume.tweak 配额：<=12 组 x <=12 控件 x <=12 下拉项。
func ValidateTweakSchema(schema TweakSchema) (TweakSchema, error) {
	if len(schema.Groups) > MaxTweakGroups {
		return TweakSchema{}, fmt.Errorf("%w: %d groups", ErrTweakLimitExceeded, len(schema.Groups))
	}
	seenKeys := map[string]struct{}{}
	out := TweakSchema{Groups: make([]TweakGroup, 0, len(schema.Groups))}
	for gi, grp := range schema.Groups {
		if len(grp.Controls) > MaxTweakControls {
			return TweakSchema{}, fmt.Errorf("%w: group %d controls=%d", ErrTweakLimitExceeded, gi, len(grp.Controls))
		}
		ng := TweakGroup{
			ID:       strings.TrimSpace(grp.ID),
			Title:    strings.TrimSpace(grp.Title),
			Controls: make([]TweakControl, 0, len(grp.Controls)),
		}
		if ng.ID == "" {
			ng.ID = fmt.Sprintf("grp-%d", gi+1)
		}
		if ng.Title == "" {
			ng.Title = ng.ID
		}
		for ci, ctrl := range grp.Controls {
			key := strings.TrimSpace(ctrl.Key)
			if key == "" {
				return TweakSchema{}, fmt.Errorf("%w: empty key %s[%d]", ErrTweakLimitExceeded, ng.ID, ci)
			}
			if _, dup := seenKeys[key]; dup {
				return TweakSchema{}, fmt.Errorf("%w: duplicate key %q", ErrTweakLimitExceeded, key)
			}
			seenKeys[key] = struct{}{}
			typ := TweakControlType(strings.ToLower(strings.TrimSpace(string(ctrl.Type))))
			switch typ {
			case TweakSlider, TweakNumber, TweakToggle, TweakSelect, TweakColor, TweakText:
			default:
				return TweakSchema{}, fmt.Errorf("%w: unsupported type %q", ErrTweakLimitExceeded, ctrl.Type)
			}
			if typ == TweakSelect && (len(ctrl.Options) == 0 || len(ctrl.Options) > MaxTweakOptions) {
				return TweakSchema{}, fmt.Errorf("%w: select %q options=%d", ErrTweakLimitExceeded, key, len(ctrl.Options))
			}
			nc := ctrl
			nc.Key = key
			nc.Label = strings.TrimSpace(ctrl.Label)
			if nc.Label == "" {
				nc.Label = key
			}
			nc.Type = typ
			if typ == TweakSlider && nc.Max <= nc.Min {
				nc.Min = 0
				nc.Max = 100
			}
			if (typ == TweakSlider || typ == TweakNumber) && nc.Step <= 0 {
				nc.Step = 1
			}
			ng.Controls = append(ng.Controls, nc)
		}
		out.Groups = append(out.Groups, ng)
	}
	return out, nil
}

// ValidateSend 校验 plume.send(text)：非空、<=2000 Unicode 字符、真实手势、非只读会话。
func ValidateSend(text string, trustedGesture bool, sessionReadOnly bool) (string, error) {
	if sessionReadOnly {
		return "", ErrSendReadOnly
	}
	if !trustedGesture {
		return "", ErrSendUntrusted
	}
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return "", fmt.Errorf("preview: plume.send text is empty")
	}
	if n := utf8.RuneCountInString(trimmed); n > MaxSendChars {
		return "", fmt.Errorf("%w: got %d chars", ErrSendTooLong, n)
	}
	return trimmed, nil
}

// SanitizeVirtualFiles 清洗 files 虚拟文件映射，拒绝绝对路径与目录穿越，要求包含 HTML 入口。
func SanitizeVirtualFiles(files map[string]string) (map[string]string, error) {
	if len(files) == 0 {
		return nil, ErrInvalidSource
	}
	out := make(map[string]string, len(files))
	hasEntry := false
	for rawName, body := range files {
		norm := strings.TrimPrefix(strings.ReplaceAll(strings.TrimSpace(rawName), "\\", "/"), "./")
		if norm == "" || strings.HasPrefix(norm, "/") || strings.Contains(norm, "..") {
			return nil, fmt.Errorf("preview: invalid virtual file path %q", rawName)
		}
		cleaned := filepath.ToSlash(filepath.Clean(norm))
		if cleaned == "." || strings.HasPrefix(cleaned, "../") || strings.HasPrefix(cleaned, "/") {
			return nil, fmt.Errorf("preview: invalid virtual file path %q", rawName)
		}
		out[cleaned] = body
		lower := strings.ToLower(cleaned)
		if lower == "index.html" || lower == "index.htm" ||
			strings.HasSuffix(lower, ".html") || strings.HasSuffix(lower, ".htm") {
			hasEntry = true
		}
	}
	if !hasEntry {
		return nil, fmt.Errorf("preview: virtual files must include index.html or an .html entry")
	}
	return out, nil
}

// BuildStrictCSP 生成交互网页预览的严格 Content-Security-Policy，过滤非法 origin 防头注入。
func BuildStrictCSP(origin string) string {
	orig := sanitizeCSPOrigin(origin)
	return strings.Join([]string{
		"default-src " + orig + " 'self'",
		"script-src " + orig + " 'self' 'unsafe-inline'",
		"style-src " + orig + " 'self' 'unsafe-inline'",
		"img-src " + orig + " 'self' data: blob:",
		"font-src " + orig + " 'self' data:",
		"connect-src " + orig + " 'self'",
		"media-src " + orig + " 'self' data: blob:",
		"object-src 'none'",
		"frame-src 'none'",
		"base-uri 'none'",
		"form-action " + orig + " 'self'",
	}, "; ")
}

func sanitizeCSPOrigin(origin string) string {
	orig := strings.TrimSpace(origin)
	prefix := PreviewScheme + "://"
	if !strings.HasPrefix(orig, prefix) || ValidateSnapshotID(orig[len(prefix):]) != nil {
		return "'self'"
	}
	return orig
}

// InjectBridgeScript 将基础样式、初始 plume.state 与 window.plume 沙箱垫片安全注入 HTML 头部；样式排在最前，网页自己的样式优先。
func InjectBridgeScript(rawHTML string, initialState json.RawMessage, styleTag string) string {
	trimmed := strings.TrimSpace(string(initialState))
	stateLiteral := "{}"
	if trimmed != "" && json.Valid([]byte(trimmed)) {
		stateLiteral = strings.NewReplacer("</", `<\/`, "<!--", `<\!--`, "\u2028", `\u2028`, "\u2029", `\u2029`).Replace(trimmed)
	}
	inject := styleTag + "<script>window.__PLUME_INITIAL_STATE__=" + stateLiteral + ";\n" + previewBridgeJS + "\n</script>"
	if pos, ok := kit.FindTagEndFoldASCII(rawHTML, "<head"); ok {
		return rawHTML[:pos] + inject + rawHTML[pos:]
	}
	if pos, ok := kit.FindTagEndFoldASCII(rawHTML, "<html"); ok {
		return rawHTML[:pos] + "<head>" + inject + "</head>" + rawHTML[pos:]
	}
	return "<!doctype html><html><head>" + inject + "</head><body>" + rawHTML + "</body></html>"
}

// StorePoster 缓存交互卡片的静帧 PNG 字节副本。
func (h *PreviewHost) StorePoster(snapID string, pngBytes []byte) {
	if len(pngBytes) == 0 {
		return
	}
	copied := append([]byte(nil), pngBytes...)
	h.mutate(func(next *previewHostState) bool {
		if next.disposed {
			return false
		}
		rt := next.ensureCard(snapID)
		rt.posterPNG = copied
		next.cards[snapID] = rt
		return true
	})
}

// PosterPNG 返回指定快照已缓存的静帧 PNG 字节副本。
func (h *PreviewHost) PosterPNG(snapID string) []byte {
	rt, ok := h.loadState().cards[snapID]
	if !ok || len(rt.posterPNG) == 0 {
		return nil
	}
	return append([]byte(nil), rt.posterPNG...)
}

// MergeTweakDefaults 将新注册的旋钮定义默认值合入卡片当前调参表。
func (h *PreviewHost) MergeTweakDefaults(snapID string, snap PreviewSnapshot) {
	if snap.Tweak == nil {
		return
	}
	h.mutate(func(next *previewHostState) bool {
		rt := next.ensureCard(snapID)
		vals := maps.Clone(rt.tweakValues)
		if vals == nil {
			vals = map[string]any{}
		}
		for _, g := range snap.Tweak.Groups {
			for _, ctrl := range g.Controls {
				if _, exists := vals[ctrl.Key]; !exists {
					vals[ctrl.Key] = ctrl.Value
				}
			}
		}
		rt.tweakValues = vals
		next.cards[snapID] = rt
		return true
	})
}

// UpdateTweakValue 更新单个旋钮值并实时推送给活 WebView，同时标记脏状态。
func (h *PreviewHost) UpdateTweakValue(snapID, key string, val any) map[string]any {
	var cp map[string]any
	h.mutate(func(next *previewHostState) bool {
		rt := next.ensureCard(snapID)
		vals := maps.Clone(rt.tweakValues)
		if vals == nil {
			vals = map[string]any{}
		}
		vals[key] = val
		rt.tweakValues = vals
		rt.tweakDirty = true
		next.cards[snapID] = rt
		cp = maps.Clone(vals)
		return true
	})
	h.ApplyTweaksToLiveWebView(snapID, cp)
	return cp
}

// ApplyTweaksToLiveWebView 将当前旋钮值实时下发给活跃预览页。
func (h *PreviewHost) ApplyTweaksToLiveWebView(snapID string, values map[string]any) {
	wv := h.LiveHandle(snapID)
	if wv == nil {
		return
	}
	raw, err := json.Marshal(values)
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_, _ = wv.EvalContext(ctx, "window.__plumeApplyTweaks && window.__plumeApplyTweaks("+string(raw)+")")
}

// SetLastError 记录预览页通过 /__plume_bridge 上报的最近一条运行期异常。
func (h *PreviewHost) SetLastError(snapID, msg string) {
	h.mutate(func(next *previewHostState) bool {
		rt := next.ensureCard(snapID)
		rt.lastErr = msg
		next.cards[snapID] = rt
		return true
	})
}

// LastError 返回指定预览页最近一条运行期异常文本。
func (h *PreviewHost) LastError(snapID string) string {
	return h.loadState().cards[snapID].lastErr
}

func (h *PreviewHost) theme() pagekit.Theme {
	if h != nil && h.opts.PageTheme != nil {
		return h.opts.PageTheme()
	}
	return pagekit.DefaultTheme()
}

// PageHTML 返回交给 caller 这一页的完整文档；对话正文里的网页跟随应用深浅色，并收进一屏以内。
func (h *PreviewHost) PageHTML(snap PreviewSnapshot, html string, caller *mygo.Page) string {
	inline := h.isInlinePage(caller) || h.isCheckPage(caller)
	head := h.theme().StyleTag(snapshotLook(snap, html, inline))
	if inline {
		head += "<script>window.__PLUME_FIT__=" + strconv.Itoa(h.fitHeight(snap.ID)) + "</script>"
	}
	return InjectBridgeScript(html, snap.State, head)
}

func snapshotLook(snap PreviewSnapshot, html string, inline bool) pagekit.Look {
	sources := []string{html}
	for _, body := range snap.Files {
		sources = append(sources, body)
	}
	return pagekit.LookOf(sources, snap.SourceKind == SourceLocalPath, inline)
}

// ApplyTheme 让已经打开的网页换上当前主题。
func (h *PreviewHost) ApplyTheme() {
	if h == nil || h.opts.Store == nil {
		return
	}
	theme := h.theme()
	ctx := h.opts.LifeCtx
	if ctx == nil {
		ctx = context.Background()
	}
	for id, rt := range h.loadState().cards {
		if rt.chat.wv == nil && rt.panel.wv == nil {
			continue
		}
		snap, ok := h.opts.Store.Get(id)
		if !ok {
			continue
		}
		html, err := h.opts.Store.ResolveEntryHTML(snap)
		if err != nil {
			continue // 源文件已经没了，开着的网页保持原样
		}
		for _, page := range []struct {
			wv     PageHandle
			inline bool
		}{{rt.chat.wv, true}, {rt.panel.wv, false}} {
			if page.wv != nil && !page.wv.IsDestroyed() {
				// 换肤失败只影响这一页的配色，下次打开会重新注入。
				_, _ = page.wv.EvalContext(ctx, theme.ApplyScript(snapshotLook(snap, html, page.inline)))
			}
		}
	}
}

// SetFitHeight 记下对话此刻一屏能看到的高度，0 表示不限制。网页已经打开时返回让它重新收放的动作，
// 执行它要等网页，调用方应放到后台；还没打开的网页加载时会从 PageHTML 里拿到这个数，返回 nil。
// 网页还在生成、没有标识时 snapID 传空，只供展示前的检查使用。
func (h *PreviewHost) SetFitHeight(snapID string, height int) func(ctx context.Context) {
	if h == nil || height < 0 {
		return nil
	}
	id := strings.TrimSpace(snapID)
	var wv PageHandle
	changed := false
	h.mutate(func(next *previewHostState) bool {
		if id == "" {
			next.lastFit = height
			return true
		}
		rt := next.ensureCard(id)
		wv, changed = rt.chat.wv, rt.fitHeight != height
		rt.fitHeight, next.lastFit = height, height
		next.cards[id] = rt
		return changed
	})
	if !changed || wv == nil {
		return nil
	}
	return func(ctx context.Context) {
		if !wv.IsDestroyed() {
			// 页面正在加载时会失败，它自己会从 PageHTML 里拿到同一个数。
			_, _ = wv.EvalContext(ctx, "window.__plumeFit&&window.__plumeFit("+strconv.Itoa(height)+")")
		}
	}
}

// fitHeight 返回这一页可用的高度；卡片还没放进对话时（如展示前检查）用最近一次的，量出来的高度才和展示时一致。
func (h *PreviewHost) fitHeight(snapID string) int {
	st := h.loadState()
	return cmp.Or(st.cards[strings.TrimSpace(snapID)].fitHeight, st.lastFit)
}

func (h *PreviewHost) isCheckPage(caller *mygo.Page) bool {
	if h == nil {
		return false
	}
	return h.loadState().boundPages[caller].isCheck
}

func (h *PreviewHost) isInlinePage(caller *mygo.Page) bool {
	if h == nil || h.opts.Registry == nil {
		return false
	}
	info, ok := h.loadState().boundPages[caller]
	if !ok || info.isCheck {
		return false
	}
	return !h.opts.Registry.IsPanelSurface(info.binding.Lease, info.binding.SurfaceID)
}

// RecordPageHeight 记录正文网页自报的内容高度并通知宿主更新卡片高度。
func (h *PreviewHost) RecordPageHeight(snapID string, caller *mygo.Page, height int) {
	fit := pagekit.InlineHeight(height)
	if fit == 0 || !h.isInlinePage(caller) {
		return
	}
	h.mutate(func(next *previewHostState) bool {
		rt := next.ensureCard(snapID)
		if rt.pageHeight == fit {
			return false
		}
		rt.pageHeight = fit
		next.cards[snapID] = rt
		return true
	})
	h.emitPage(snapID, PreviewPageEvent{Height: fit})
}

// ReportPageHover 记录正文网页上报的指针悬停状态并通知宿主更新浮层操作栏显隐。
func (h *PreviewHost) ReportPageHover(snapID string, caller *mygo.Page, inside bool) {
	if h.isInlinePage(caller) {
		h.emitPage(snapID, PreviewPageEvent{HasHover: true, Inside: inside})
	}
}

func (h *PreviewHost) emitPage(snapID string, ev PreviewPageEvent) {
	if h == nil || h.opts.Store == nil || h.opts.OnPreviewPage == nil {
		return
	}
	if snap, ok := h.opts.Store.Get(snapID); ok {
		h.opts.OnPreviewPage(snap.SessionID, snapID, ev)
	}
}

func (h *PreviewHost) notifyCard(snapID string) {
	if h == nil || h.opts.Store == nil {
		return
	}
	if snap, ok := h.opts.Store.Get(snapID); ok {
		h.opts.Store.notifyChange(snap.SessionID, snapID)
	}
}

// PageHeight 返回网页在正文中自报的内容高度，还没量到时为 0。
func (h *PreviewHost) PageHeight(snapID string) int {
	if h == nil {
		return 0
	}
	return h.loadState().cards[strings.TrimSpace(snapID)].pageHeight
}
