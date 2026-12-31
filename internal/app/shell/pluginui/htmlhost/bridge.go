// bridge.go 嵌入隔离插件 HTML 运行时垫片 bridge.js 与基础样式表 primitives.css，提供脚本字面量防逃逸转义、
// 首次 HTML 的主题变量与 Bridge 头部安全注入、运行期主题/事件派发脚本构造、
// 路径与标识安全校验，以及 POST /__plume_bridge 与 POST /__plume_gesture 限体解码与错误映射。
package htmlhost

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo"
	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/app/state/kit"
)

//go:embed bridge.js
var pluginBridgeJS string

//go:embed gesture_preload.js
var gesturePreloadJS string

//go:embed primitives.css
var pluginUIPrimitivesCSS string

// scriptLiteralReplacer 将内联脚本中的危险闭合/注释与 JS 行终止符转为在 JS 与 JSON 中均等价的 Unicode 转义。
var scriptLiteralReplacer = strings.NewReplacer(
	"<!--", `\u003c!\u002d\u002d`,
	"-->", `--\u003e`,
	"</", `\u003c/`,
	"\u2028", `\u2028`,
	"\u2029", `\u2029`,
)

// styleContentReplacer 防止外部 CSS 内容提前闭合 <style> 标签或触发 HTML 注释状态逃逸。
var styleContentReplacer = strings.NewReplacer(
	"</", `\3c /`,
	"<!--", `\3c !--`,
)

// EscapeScriptLiteral 对准备嵌入 <script> 或 Eval 的字面量做完整逃逸转义，
// 阻断 </script>、<!--、--> 闭合注入与 U+2028/U+2029 行分隔符截断，且保持 JSON/JS 语义无损。
func EscapeScriptLiteral(s string) string {
	return scriptLiteralReplacer.Replace(s)
}

// InjectBridgeAndThemeHTML 将实时 :root 主题变量、官方 Satin 基础样式表与 window.plume 沙箱垫片注入 HTML 文档头部。
// 扫描标签采用纯 ASCII 大小写无关匹配，避免 Unicode 变长折叠（如 'İ'）引起字节切片漂移。
func InjectBridgeAndThemeHTML(rawHTML, pluginID, surfaceID, themeCSS string) string {
	bootRaw, err := json.Marshal(struct {
		PluginID  string `json:"pluginId"`
		SurfaceID string `json:"surfaceId"`
	}{PluginID: pluginID, SurfaceID: surfaceID})
	if err != nil {
		bootRaw = []byte(`{"pluginId":"","surfaceId":""}`)
	}
	styleTag := `<style id="plume-theme-vars">` + styleContentReplacer.Replace(themeCSS) + `</style>` +
		`<style id="plume-ui-primitives">` + styleContentReplacer.Replace(pluginUIPrimitivesCSS) + `</style>`
	scriptTag := `<script>window.__PLUME_PLUGIN_BOOT__=` + EscapeScriptLiteral(string(bootRaw)) + ";\n" + pluginBridgeJS + "\n</script>"
	inject := styleTag + scriptTag
	if pos, ok := kit.FindTagEndFoldASCII(rawHTML, "<head"); ok {
		return rawHTML[:pos] + inject + rawHTML[pos:]
	}
	if pos, ok := kit.FindTagEndFoldASCII(rawHTML, "<html"); ok {
		return rawHTML[:pos] + "<head>" + inject + "</head>" + rawHTML[pos:]
	}
	return "<!doctype html><html><head>" + inject + "</head><body>" + rawHTML + "</body></html>"
}

// BuildThemeUpdateJS 生成供宿主经 WebView.Eval 实时刷新 :root 主题 CSS 变量的脚本。
func BuildThemeUpdateJS(themeCSS string) string {
	encoded, err := json.Marshal(themeCSS)
	if err != nil {
		encoded = []byte(`""`)
	}
	literal := EscapeScriptLiteral(string(encoded))
	return `(function(c){` +
		`if(typeof window.__plumeDispatch==="function"){window.__plumeDispatch({topic:"theme",payload:{css:c}});return;}` +
		`var s=document.getElementById("plume-theme-vars");` +
		`if(!s){s=document.createElement("style");s.id="plume-theme-vars";(document.head||document.documentElement).appendChild(s);}` +
		`s.textContent=c;` +
		`})(` + literal + `);`
}

// BuildEventDispatchJS 生成供宿主经 WebView.Eval 向隔离页面推送订阅事件（settings/store/session 等）的脚本。
func BuildEventDispatchJS(topic string, payload any) (string, error) {
	trimmed := strings.TrimSpace(topic)
	if trimmed == "" {
		return "", fmt.Errorf("event topic must not be empty")
	}
	encoded, err := json.Marshal(struct {
		Topic   string `json:"topic"`
		Payload any    `json:"payload,omitempty"`
	}{Topic: trimmed, Payload: payload})
	if err != nil {
		return "", fmt.Errorf("marshal dispatch event %q: %w", trimmed, err)
	}
	return `(function(e){if(typeof window.__plumeDispatch==="function"){window.__plumeDispatch(e);}})(` + EscapeScriptLiteral(string(encoded)) + `);`, nil
}

// gesturePreloadScript 返回要在插件脚本之前注入的脚本：它记录真实的点击和按键，并拿着 key 向宿主换令牌。
func gesturePreloadScript(surfaceID, key string) string {
	return strings.NewReplacer(
		"__PLUME_GESTURE_KEY__", key,
		"__PLUME_GESTURE_URL__", "/"+url.PathEscape(surfaceID)+"/"+gestureEndpointPath,
	).Replace(gesturePreloadJS)
}

func serveGestureIssue(w http.ResponseWriter, r *http.Request, recv BridgeReceiver, pluginID, surfaceID string, caller *mygo.Page) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if r.Body == nil {
		writeBridgeError(w, http.StatusBadRequest, pluginapi.NewError(pluginapi.CodeInvalidArgument, "missing gesture request body"))
		return
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, MaxGestureRequestBytes+1))
	if err != nil {
		writeBridgeError(w, http.StatusBadRequest, pluginapi.NewError(pluginapi.CodeInvalidArgument, "failed to read gesture request body"))
		return
	}
	if len(raw) > MaxGestureRequestBytes {
		writeBridgeError(w, http.StatusRequestEntityTooLarge, pluginapi.NewError(pluginapi.CodeInvalidArgument, "gesture request exceeds 4 KiB limit"))
		return
	}
	var req struct {
		EventType string `json:"eventType"`
		Key       string `json:"key"`
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var trailing any
	if err := dec.Decode(&req); err != nil || dec.Decode(&trailing) != io.EOF {
		writeBridgeError(w, http.StatusBadRequest, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid gesture request payload"))
		return
	}
	token, err := recv.IssueGestureToken(pluginID, surfaceID, caller, req.Key, req.EventType)
	if err != nil {
		status, apiErr := mapBridgeError(err)
		writeBridgeError(w, status, apiErr)
		return
	}
	writeBridgeJSON(w, http.StatusOK, map[string]any{
		"ok":   true,
		"data": map[string]any{"gestureToken": token, "expiresInMs": int64(gestureTokenTTL / time.Millisecond)},
	})
}

func serveBridgeCall(w http.ResponseWriter, r *http.Request, recv BridgeReceiver, pluginID, surfaceID string, caller *mygo.Page) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if r.Body == nil {
		writeBridgeError(w, http.StatusBadRequest, pluginapi.NewError(pluginapi.CodeInvalidArgument, "missing bridge request body"))
		return
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, MaxBridgeRequestBytes+1))
	if err != nil {
		writeBridgeError(w, http.StatusBadRequest, pluginapi.NewError(pluginapi.CodeInvalidArgument, "failed to read bridge request body"))
		return
	}
	if len(raw) > MaxBridgeRequestBytes {
		writeBridgeError(w, http.StatusRequestEntityTooLarge, pluginapi.NewError(pluginapi.CodeInvalidArgument, "bridge request exceeds 256 KiB limit"))
		return
	}
	req, ok := decodeStrictBridgeRequest(raw)
	if !ok {
		writeBridgeError(w, http.StatusBadRequest, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid bridge request payload"))
		return
	}
	data, err := recv.HandleBridgeCall(r.Context(), pluginID, surfaceID, caller, req)
	if err != nil {
		status, apiErr := mapBridgeError(err)
		writeBridgeError(w, status, apiErr)
		return
	}
	payload := bytes.TrimSpace(data)
	if len(payload) == 0 || !json.Valid(payload) {
		payload = []byte("null")
	}
	writeBridgeJSON(w, http.StatusOK, struct {
		OK   bool            `json:"ok"`
		Data json.RawMessage `json:"data"`
	}{OK: true, Data: json.RawMessage(payload)})
}

func decodeStrictBridgeRequest(raw []byte) (BridgeRequest, bool) {
	var req BridgeRequest
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		return BridgeRequest{}, false
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF || strings.TrimSpace(req.Kind) == "" {
		return BridgeRequest{}, false
	}
	return req, true
}

func writeBridgeError(w http.ResponseWriter, status int, apiErr *pluginapi.Error) {
	if apiErr == nil {
		apiErr = pluginapi.NewError(pluginapi.CodeHandlerError, http.StatusText(status))
	}
	writeBridgeJSON(w, status, struct {
		OK    bool             `json:"ok"`
		Error *pluginapi.Error `json:"error"`
	}{OK: false, Error: apiErr})
}

func writeBridgeJSON(w http.ResponseWriter, status int, body any) {
	raw, err := json.Marshal(body)
	if err != nil {
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(raw)
}

func mapBridgeError(err error) (int, *pluginapi.Error) {
	var apiErr *pluginapi.Error
	if errors.As(err, &apiErr) && apiErr != nil {
		return mapPluginAPIErrorStatus(apiErr.Code), apiErr
	}
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return http.StatusGatewayTimeout, pluginapi.NewError(pluginapi.CodeDeadlineExceeded, "bridge call timed out")
	case errors.Is(err, context.Canceled):
		return http.StatusRequestTimeout, pluginapi.NewError(pluginapi.CodeCancelled, "bridge call cancelled")
	case errors.Is(err, os.ErrPermission):
		return http.StatusForbidden, pluginapi.NewError(pluginapi.CodePermissionDenied, err.Error())
	case errors.Is(err, os.ErrNotExist):
		return http.StatusNotFound, pluginapi.NewError(pluginapi.CodeNotFound, err.Error())
	default:
		return http.StatusInternalServerError, pluginapi.NewError(pluginapi.CodeHandlerError, err.Error())
	}
}

func mapPluginAPIErrorStatus(code pluginapi.Code) int {
	switch code {
	case pluginapi.CodePermissionDenied, pluginapi.CodeUntrusted:
		return http.StatusForbidden
	case pluginapi.CodeNotFound:
		return http.StatusNotFound
	case pluginapi.CodeInvalidArgument, pluginapi.CodeInvalidManifest, pluginapi.CodeProtocolError:
		return http.StatusBadRequest
	case pluginapi.CodeUnsupported:
		return http.StatusNotImplemented
	case pluginapi.CodeQuotaExceeded:
		return http.StatusTooManyRequests
	case pluginapi.CodeDeadlineExceeded:
		return http.StatusGatewayTimeout
	case pluginapi.CodeCancelled:
		return http.StatusRequestTimeout
	case pluginapi.CodeBusy, pluginapi.CodeCircuitOpen, pluginapi.CodeDependencyMissing,
		pluginapi.CodeIsolationUnavailable, pluginapi.CodeProcessExited:
		return http.StatusServiceUnavailable
	default:
		return http.StatusInternalServerError
	}
}

func isValidPluginID(s string) bool {
	return (pluginapi.Identity{ID: s, Version: "1.0.0", API: pluginapi.V2_15Range}).Validate() == nil
}

// IsValidSurfaceID 校验隔离视图 SurfaceID 是否满足协议字符集与防穿越约束。
func IsValidSurfaceID(s string) bool {
	if len(s) == 0 || len(s) > 128 || s == "." || s == ".." || strings.Contains(s, "..") {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '.' || c == '_' || c == ':' || c == '-') {
			return false
		}
	}
	return true
}

func isCleanAbsolutePath(p string) bool {
	return p != "" && utf8.ValidString(p) && !hasControlChar(p) && filepath.IsAbs(p)
}

func hasUnsafeRawPath(rawPath string) bool {
	if rawPath == "" {
		return false
	}
	if hasControlOrBackslash(rawPath) {
		return true
	}
	lower := strings.ToLower(rawPath)
	return strings.Contains(lower, "%2f") || strings.Contains(lower, "%5c") || strings.Contains(lower, "%00")
}

func hasControlOrBackslash(s string) bool {
	return !utf8.ValidString(s) || strings.ContainsRune(s, '\\') || hasControlChar(s)
}

func hasControlChar(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}

const lruFlushHandshakeTimeout = 120 * time.Millisecond

func (m *Manager) handleSurfaceLifecycleSignal(kind, surfaceID, target string) (json.RawMessage, error) {
	if strings.TrimSpace(kind) == "surface.flush_ack" {
		m.ackSurfaceFlush(target)
	} else {
		m.MarkSurfaceReady(surfaceID)
	}
	return MarshalRaw(map[string]any{"ok": true})
}

func (m *Manager) ackSurfaceFlush(token string) {
	tok := strings.TrimSpace(token)
	if m == nil || m.st == nil || tok == "" {
		return
	}
	m.mu.Lock()
	ch := m.st.flushWaiters[tok]
	delete(m.st.flushWaiters, tok)
	m.mu.Unlock()
	if ch != nil {
		close(ch)
	}
}

// evictAfterFlushAsync 在受控后台协程中等待已就绪的被驱逐页面完成 beforeUnmount 落盘握手后再回收，
// 避免阻塞 UI 主线程渲染帧与 WebView RunLoop；仅回收仍留在 flushingPages 中的原实例，防止与 Close 或重挂载冲突。
func (m *Manager) evictAfterFlushAsync(list []*SurfaceInstance) {
	if m == nil || len(list) == 0 {
		return
	}
	go func() {
		m.flushBeforeEvict(list)
		if m.st == nil {
			return
		}
		var evicted []*SurfaceInstance
		m.mu.Lock()
		if !m.st.closed {
			for _, inst := range list {
				if inst == nil || inst.page == nil {
					continue
				}
				if m.st.flushingPages[inst.page] == inst {
					delete(m.st.flushingPages, inst.page)
					delete(m.st.boundPages, inst.page)
					evicted = append(evicted, inst)
				}
			}
		}
		m.mu.Unlock()
		m.teardownAll(evicted, "lru_evicted")
	}()
}

func (m *Manager) flushBeforeEvict(list []*SurfaceInstance) {
	var lifeDone <-chan struct{}
	if m.lifeCtx != nil {
		lifeDone = m.lifeCtx.Done()
	}
	for _, inst := range list {
		if m.lifeCtx != nil && m.lifeCtx.Err() != nil {
			return
		}
		if !m.flushSingleEvictedSurface(inst, lifeDone) {
			return
		}
	}
}

func (m *Manager) flushSingleEvictedSurface(inst *SurfaceInstance, lifeDone <-chan struct{}) bool {
	if inst == nil || inst.handle == nil || inst.handle.IsDestroyed() {
		return true
	}
	tok, err := generateHostGestureToken()
	if err != nil {
		return true
	}
	js, err := BuildEventDispatchJS("beforeUnmount", map[string]any{
		"surfaceId": inst.desc.SurfaceID, "reason": "lru_evicted", "token": tok,
	})
	if err != nil {
		return true
	}
	ch := make(chan struct{})
	m.mu.Lock()
	if m.st == nil || m.st.closed {
		m.mu.Unlock()
		return false
	}
	if m.st.flushWaiters == nil {
		m.st.flushWaiters = make(map[string]chan struct{})
	}
	m.st.flushWaiters[tok] = ch
	m.mu.Unlock()
	if inst.handle.Eval(js) != nil {
		m.ackSurfaceFlush(tok)
		return true
	}
	timer := time.NewTimer(lruFlushHandshakeTimeout)
	defer timer.Stop()
	select {
	case <-ch:
		return true
	case <-lifeDone:
		m.deleteFlushWaiter(tok)
		return false
	case <-timer.C:
		m.deleteFlushWaiter(tok)
		return true
	}
}

func (m *Manager) deleteFlushWaiter(tok string) {
	m.mu.Lock()
	if m.st != nil {
		delete(m.st.flushWaiters, tok)
	}
	m.mu.Unlock()
}

// NewActivePluginGestureVerifier 返回绑定活跃实例代际解析器的一次性手势核验函数，
// 供 screenhost.SaveAsFile 等宿主原生交互服务复用单源手势登记表，统一支持 TSX、HTML WebView、原生视图与声明式/静态槽位令牌。
func (m *Manager) NewActivePluginGestureVerifier(
	generationOf func(pluginID string) (string, bool),
) func(pluginID, gestureToken string) bool {
	return func(pluginID, gestureToken string) bool {
		if m == nil || generationOf == nil {
			return false
		}
		pid := strings.TrimSpace(pluginID)
		if pid == "" {
			return false
		}
		gen, ok := generationOf(pid)
		if !ok || strings.TrimSpace(gen) == "" {
			return false
		}
		return m.consumePluginGesture(pid, gen, gestureToken)
	}
}

func (m *Manager) consumePluginGesture(pluginID, instanceGeneration, token string) bool {
	pluginID = strings.TrimSpace(pluginID)
	instanceGeneration = strings.TrimSpace(instanceGeneration)
	token = strings.TrimSpace(token)
	if m == nil || m.st == nil || pluginID == "" || instanceGeneration == "" || !isHostGestureTokenHex(token) {
		return false
	}
	// 严禁持 m.mu 调用外部 TSX 控制器回调，因此对 TSX 表面令牌在锁外预拍活跃身份快照。
	tsxPID, tsxSeq, tsxActive := m.peekTSXGestureIdentity(token)
	now := m.now()
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.st.closed {
		return false
	}
	pruneExpiredGesturesLocked(m.st, now)
	rec, ok := m.st.gestures[token]
	if !ok {
		return false
	}
	if !now.Before(rec.expiresAt) {
		delete(m.st.gestures, token)
		return false
	}
	if !m.matchesPluginGestureLocked(rec, pluginID, instanceGeneration, tsxPID, tsxSeq, tsxActive) {
		return false
	}
	delete(m.st.gestures, token)
	return true
}

func (m *Manager) peekTSXGestureIdentity(token string) (tsxPID string, tsxSeq uint64, tsxActive bool) {
	m.mu.RLock()
	peekRec, peekOK := m.st.gestures[token]
	m.mu.RUnlock()
	if peekOK && peekRec.tsxSurface && peekRec.mountSeq > 0 {
		tsxPID, _, tsxSeq, _, tsxActive = m.activeTSXSurfaceIdentity(peekRec.surfaceID)
	}
	return tsxPID, tsxSeq, tsxActive
}

func (m *Manager) matchesPluginGestureLocked(
	rec gestureRecord, pluginID, instanceGeneration, tsxPID string, tsxSeq uint64, tsxActive bool,
) bool {
	if rec.pluginID != pluginID {
		return false
	}
	switch {
	case rec.staticSlot:
		return rec.instanceGeneration == "" || rec.instanceGeneration == instanceGeneration
	case rec.eventType != "":
		inst := m.st.instances[rec.surfaceID]
		if inst == nil || inst.desc.PluginID != pluginID {
			return false
		}
		if rec.mountSeq != 0 && inst.mountSeq != rec.mountSeq {
			return false
		}
		if rec.instanceGeneration != "" && rec.instanceGeneration != instanceGeneration {
			return false
		}
		return inst.instanceGeneration == "" || inst.instanceGeneration == instanceGeneration
	default:
		if rec.instanceGeneration == "" || rec.instanceGeneration != instanceGeneration {
			return false
		}
		return rec.mountSeq == 0 || (rec.tsxSurface && tsxActive && tsxPID == pluginID && tsxSeq == rec.mountSeq)
	}
}

// DispatchHTMLPublishEvent 在向隔离 HTML WebView 派发 ui.publish 前核对实例代际与 MountSeq，
// 并在同一把锁内锁定目标句柄后直接派发，消除校验与二次查找之间的跨挂载 TOCTOU。
func (m *Manager) DispatchHTMLPublishEvent(pluginID, instanceGeneration string, body pluginapi.UIPublishBody) bool {
	pid := strings.TrimSpace(pluginID)
	sid := strings.TrimSpace(body.SurfaceID)
	topic := strings.TrimSpace(body.Event)
	instGen := strings.TrimSpace(instanceGeneration)
	if m == nil || m.st == nil || pid == "" || sid == "" || topic == "" || body.MountSeq == 0 {
		return false
	}
	requireGen := m.cfg.Runtime != nil
	if requireGen && instGen == "" {
		return false
	}
	target := m.resolveHTMLPublishTarget(pid, sid, instGen, body.MountSeq, requireGen)
	if target == nil || target.IsDestroyed() {
		return false
	}
	var payload any
	if raw := bytes.TrimSpace(body.Payload); len(raw) > 0 {
		if err := json.Unmarshal(raw, &payload); err != nil {
			return false
		}
	}
	js, err := BuildEventDispatchJS(topic, payload)
	if err != nil {
		m.reportError(pid, err)
		return false
	}
	if evalErr := target.Eval(js); evalErr != nil {
		m.reportError(pid, evalErr)
		return false
	}
	return true
}

func (m *Manager) resolveHTMLPublishTarget(pid, sid, instGen string, mountSeq uint64, requireGen bool) WebViewHandle {
	m.mu.RLock()
	defer m.mu.RUnlock()
	inst := m.st.instances[sid]
	if m.st.closed || inst == nil || inst.desc.PluginID != pid || inst.handle == nil || inst.mountSeq != mountSeq {
		return nil
	}
	if (requireGen || inst.instanceGeneration != "") && (inst.instanceGeneration == "" || inst.instanceGeneration != instGen) {
		return nil
	}
	return inst.handle
}

// ResolveTSXRequest 强校验活跃 TSX request_card 归属、实例代际与绑定 requestId 后，将审批/提问裁决路由至 ResolveRequestFn。
func (m *Manager) ResolveTSXRequest(
	ctx context.Context,
	pluginID, instanceGen, surfaceID string,
	mountSeq uint64,
	boundReqID, reqID, decision string,
	payload json.RawMessage,
) (json.RawMessage, error) {
	pid := strings.TrimSpace(pluginID)
	sid := strings.TrimSpace(surfaceID)
	rid := strings.TrimSpace(reqID)
	dec := strings.TrimSpace(decision)
	activePID, activeGen, activeSeq, slotKind, ok := m.activeTSXSurfaceIdentity(sid)
	if !ok || activePID != pid || slotKind != pluginapi.UISlotRequestCard || (mountSeq > 0 && activeSeq != mountSeq) {
		return nil, pluginapi.NewError(pluginapi.CodePermissionDenied, "unauthorized tsx request decision surface")
	}
	if rid == "" || (strings.TrimSpace(boundReqID) != "" && strings.TrimSpace(boundReqID) != rid) {
		return nil, pluginapi.NewError(pluginapi.CodePermissionDenied, "requestId does not match bound surface request")
	}
	if dec != "answer" && dec != "decline" && dec != "allowAuto" {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "unsupported request decision")
	}
	if gen := FirstNonEmptyStr(activeGen, instanceGen); gen != "" {
		if curGen := strings.TrimSpace(m.activePluginGeneration(pid)); curGen != "" && curGen != gen {
			return nil, pluginapi.NewError(pluginapi.CodePermissionDenied, "stale plugin instance generation cannot resolve request")
		}
	}
	if val := bytes.TrimSpace(payload); len(val) > 0 && !json.Valid(val) {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "request decision value must be valid JSON")
	}
	if m.cfg.ResolveRequestFn == nil {
		return nil, pluginapi.NewError(pluginapi.CodeUnsupported, "human request resolver unavailable")
	}
	res, err := m.cfg.ResolveRequestFn(ctx, pid, sid, rid, dec, payload)
	if err != nil {
		m.reportError(pid, err)
		return nil, err
	}
	if len(bytes.TrimSpace(res)) == 0 {
		return json.RawMessage(`{"ok":true}`), nil
	}
	return res, nil
}
