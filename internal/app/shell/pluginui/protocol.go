// protocol.go 注册并实现 plume-plugin-ui:// 隔离内存协议处理器：
// 强制执行 mygo.CallerPage 归属核验、严格 CSP 与防嗅探头、编码安全的 surfaceId 路径解析、
// /__plume_bridge、/__plume_gesture、/__plume_satin.css 路由、16 MiB 非软链 /__plume_file（文档与 media://）只读流以及 staged uiAssets 静态输出。
package pluginui

import (
	"context"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"unicode/utf8"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/protocol"
	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"
)

const (
	// PluginUIStrictCSP 是隔离插件 HTML 视图所有响应强制携带的严格 Content-Security-Policy。
	PluginUIStrictCSP = "default-src 'self'; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; connect-src 'self'; img-src 'self' data: blob:; font-src 'self' data:; object-src 'none'; frame-ancestors 'none'; base-uri 'none'"

	bridgeEndpointPath              = "__plume_bridge"
	gestureEndpointPath             = "__plume_gesture"
	fileEndpointPath                = "__plume_file"
	satinCSSEndpoint                = "__plume_satin.css"
	maxRevokedInstanceGensPerPlugin = 256
)

type panelMountIdentity struct {
	pluginID    string
	instanceGen string
	mountSeq    uint64
}

type bridgeReceiverBox struct{ r BridgeReceiver }

var (
	protoOnce    sync.Once
	activeBridge atomic.Pointer[bridgeReceiverBox]
	callerPageFn = mygo.CallerPage // 允许同包无头测试注入受控页面身份
)

// RegisterProtocol 在主窗口创建前经 sync.Once 注册 plume-plugin-ui 自定义内存协议。
func RegisterProtocol() {
	protoOnce.Do(func() {
		if protocol.IsHandled(PluginUIScheme) {
			return
		}
		_ = protocol.Handle(PluginUIScheme, PluginUIHTTPHandler()) // 进程级协议重复注册属幂等无害场景
	})
}

// SetBridgeReceiver 原子绑定或清空当前处理 plume-plugin-ui:// 请求的宿主实现。
func SetBridgeReceiver(r BridgeReceiver) {
	if r == nil {
		activeBridge.Store(nil)
		return
	}
	activeBridge.Store(&bridgeReceiverBox{r: r})
}

// ClearBridgeReceiver 仅在当前全局桥接接收者就是 target 时原子清空绑定，防止旧实例 Close 误清已接管的新实例。
func ClearBridgeReceiver(target BridgeReceiver) bool {
	if target == nil {
		return false
	}
	for {
		cur := activeBridge.Load()
		if cur == nil || cur.r != target {
			return false
		}
		if activeBridge.CompareAndSwap(cur, nil) {
			return true
		}
	}
}

func currentBridgeReceiver() BridgeReceiver {
	if box := activeBridge.Load(); box != nil {
		return box.r
	}
	return nil
}

// SurfaceURL 构造指定插件视图实例在 plume-plugin-ui:// 下的规范入口地址。
func SurfaceURL(pluginID, surfaceID, entry string) string {
	normalized := strings.ReplaceAll(strings.TrimSpace(entry), `\`, "/")
	cleanEntry := strings.TrimPrefix(path.Clean("/"+normalized), "/")
	if cleanEntry == "" || cleanEntry == "." {
		cleanEntry = "ui/index.html"
	}
	return PluginUIScheme + "://" + strings.TrimSpace(pluginID) + "/" + strings.TrimSpace(surfaceID) + "/" + cleanEntry
}

// PluginUIHTTPHandler 返回供自定义协议注册与无头安全回归测试共用的 HTTP 处理器。
func PluginUIHTTPHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", PluginUIStrictCSP)
		w.Header().Set("Cache-Control", "no-store, max-age=0")
		w.Header().Set("X-Content-Type-Options", "nosniff")

		recv := currentBridgeReceiver()
		if recv == nil {
			http.Error(w, "plugin ui host inactive", http.StatusServiceUnavailable)
			return
		}
		pluginID, surfaceID, relPath, ok := parsePluginUIRequest(r)
		if !ok {
			http.NotFound(w, r)
			return
		}
		caller := callerPageFn(r.Context())
		if !recv.AuthorizeCallerPage(pluginID, surfaceID, caller) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		switch relPath {
		case bridgeEndpointPath:
			serveBridgeCall(w, r, recv, pluginID, surfaceID, caller)
		case gestureEndpointPath:
			serveGestureIssue(w, r, recv, pluginID, surfaceID, caller)
		case fileEndpointPath:
			serveDocumentFile(w, r, recv, pluginID, surfaceID)
		case satinCSSEndpoint:
			serveSatinCSS(w, r)
		default:
			serveStagedAsset(w, r, recv, pluginID, surfaceID, relPath)
		}
	})
}

func parsePluginUIRequest(r *http.Request) (pluginID, surfaceID, relPath string, ok bool) {
	if r == nil || r.URL == nil {
		return "", "", "", false
	}
	pluginID = r.URL.Host
	if !isValidPluginID(pluginID) || hasUnsafeRawPath(r.URL.RawPath) || hasUnsafeRawPath(r.URL.Path) || hasControlOrBackslash(r.URL.Path) || !strings.HasPrefix(r.URL.Path, "/") {
		return "", "", "", false
	}
	rawSurface, rest, hasSlash := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
	if !hasSlash || rest == "" {
		return "", "", "", false
	}
	decodedSurface, err := url.PathUnescape(rawSurface)
	if err != nil || !isValidSurfaceID(decodedSurface) {
		return "", "", "", false
	}
	return pluginID, decodedSurface, rest, true
}

func serveSatinCSS(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	// 与首帧内联 <style id="plume-ui-primitives"> 复用同一份嵌入式 Satin 样式表，保证单一事实源。
	w.Header().Set("Content-Type", "text/css; charset=utf-8")
	w.Header().Set("Content-Length", strconv.Itoa(len(pluginUIPrimitivesCSS)))
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodGet {
		_, _ = io.WriteString(w, pluginUIPrimitivesCSS)
	}
}

func serveDocumentFile(w http.ResponseWriter, r *http.Request, recv BridgeReceiver, pluginID, surfaceID string) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	qPath := strings.TrimSpace(r.URL.Query().Get("path"))
	if !utf8.ValidString(qPath) || hasControlChar(qPath) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if strings.HasPrefix(qPath, "media://") {
		serveMediaFile(w, r, recv, pluginID, surfaceID, qPath)
		return
	}
	absPath, allowed := recv.ResolveDocumentFile(pluginID, surfaceID, qPath)
	if !allowed || !isCleanAbsolutePath(absPath) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	serveReadOnlyFile(w, r, absPath, safeDocumentMIME(absPath))
}

func serveMediaFile(w http.ResponseWriter, r *http.Request, recv BridgeReceiver, pluginID, surfaceID, mediaRef string) {
	if !isSafeMediaRef(mediaRef) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	absPath, mimeType, err := recv.ResolveMediaFile(pluginID, surfaceID, mediaRef)
	if err != nil {
		http.Error(w, http.StatusText(fsErrStatus(err)), fsErrStatus(err))
		return
	}
	if !isCleanAbsolutePath(absPath) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	serveReadOnlyFile(w, r, absPath, safeMediaMIME(absPath, mimeType))
}

func serveReadOnlyFile(w http.ResponseWriter, r *http.Request, absPath, contentType string) {
	f, info, status := openRegularNoSymlink(absPath, MaxFileStreamBytes)
	if f == nil {
		http.Error(w, http.StatusText(status), status)
		return
	}
	defer func() { _ = f.Close() }() // 只读文件句柄关闭失败无可恢复动作
	writeFileStream(w, r, contentType, info.Size(), f)
}

func serveStagedAsset(w http.ResponseWriter, r *http.Request, recv BridgeReceiver, pluginID, surfaceID, relPath string) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !pluginapi.IsSafeRelativePath(relPath) {
		http.NotFound(w, r)
		return
	}
	rc, size, status := recv.OpenUIAsset(pluginID, surfaceID, relPath)
	if rc == nil || status != http.StatusOK {
		if rc != nil {
			_ = rc.Close() // 异常状态码下主动释放只读资产流，避免句柄泄漏
		}
		if status == 0 || status == http.StatusNotFound {
			http.NotFound(w, r)
			return
		}
		http.Error(w, http.StatusText(status), status)
		return
	}
	defer func() { _ = rc.Close() }() // 只读资产流关闭失败无可恢复动作
	if size < 0 || size > pluginapi.MaxUIAssetsTotalBytes {
		http.Error(w, http.StatusText(http.StatusRequestEntityTooLarge), http.StatusRequestEntityTooLarge)
		return
	}

	if ext := strings.ToLower(path.Ext(relPath)); ext == ".html" || ext == ".htm" {
		rawHTML, err := io.ReadAll(io.LimitReader(rc, pluginapi.MaxUIAssetsTotalBytes+1))
		if err != nil {
			http.Error(w, "failed to read html asset", http.StatusInternalServerError)
			return
		}
		if int64(len(rawHTML)) > pluginapi.MaxUIAssetsTotalBytes {
			http.Error(w, http.StatusText(http.StatusRequestEntityTooLarge), http.StatusRequestEntityTooLarge)
			return
		}
		injected := InjectBridgeAndThemeHTML(string(rawHTML), pluginID, surfaceID, recv.ResolveThemeCSS(pluginID, surfaceID))
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Length", strconv.Itoa(len(injected)))
		w.WriteHeader(http.StatusOK)
		if r.Method == http.MethodGet {
			_, _ = io.WriteString(w, injected)
		}
		return
	}
	writeFileStream(w, r, assetMIME(strings.ToLower(path.Ext(relPath))), size, rc)
}

func writeFileStream(w http.ResponseWriter, r *http.Request, contentType string, size int64, src io.Reader) {
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodGet {
		_, _ = io.Copy(w, io.LimitReader(src, size))
	}
}

// openRegularNoSymlink 仅以只读方式打开非符号链接常规文件，并用 os.SameFile 防止 Lstat→Open 间 TOCTOU 替换。
func openRegularNoSymlink(absPath string, maxBytes int64) (*os.File, os.FileInfo, int) {
	linfo, err := os.Lstat(absPath)
	if err != nil {
		return nil, nil, fsErrStatus(err)
	}
	if linfo.Mode()&os.ModeSymlink != 0 || !linfo.Mode().IsRegular() {
		return nil, nil, http.StatusForbidden
	}
	f, err := os.Open(absPath)
	if err != nil {
		return nil, nil, fsErrStatus(err)
	}
	finfo, err := f.Stat()
	if err != nil || !finfo.Mode().IsRegular() || !os.SameFile(linfo, finfo) {
		_ = f.Close()
		return nil, nil, http.StatusForbidden
	}
	if finfo.Size() > maxBytes {
		_ = f.Close()
		return nil, nil, http.StatusRequestEntityTooLarge
	}
	return f, finfo, http.StatusOK
}

func fsErrStatus(err error) int {
	if errors.Is(err, os.ErrNotExist) {
		return http.StatusNotFound
	}
	return http.StatusForbidden
}

func assetMIME(ext string) string {
	switch ext {
	case ".js", ".mjs":
		return "text/javascript; charset=utf-8"
	case ".css":
		return "text/css; charset=utf-8"
	case ".json":
		return "application/json; charset=utf-8"
	case ".svg":
		return "image/svg+xml"
	case ".wasm":
		return "application/wasm"
	}
	if ct := mime.TypeByExtension(ext); ct != "" {
		return ct
	}
	return "application/octet-stream"
}

// safeDocumentMIME 返回 /__plume_file 只读流的安全 MIME，将含脚本执行能力的类型强制降级为纯文本。
func safeDocumentMIME(filePath string) string {
	switch ext := strings.ToLower(filepath.Ext(filePath)); ext {
	case ".pdf":
		return "application/pdf"
	case ".txt", ".md", ".markdown", ".csv", ".tsv", ".log", ".yaml", ".yml", ".toml", ".ini",
		".html", ".htm", ".xhtml", ".svg", ".js", ".mjs", ".cjs":
		return "text/plain; charset=utf-8"
	case ".json":
		return "application/json; charset=utf-8"
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	default:
		return downgradeExecutableMIME(mime.TypeByExtension(ext))
	}
}

func safeMediaMIME(filePath, declared string) string {
	if trimmed := strings.TrimSpace(declared); trimmed != "" {
		return downgradeExecutableMIME(trimmed)
	}
	return safeDocumentMIME(filePath)
}

func downgradeExecutableMIME(ct string) string {
	if ct == "" {
		return "application/octet-stream"
	}
	mediaType, _, err := mime.ParseMediaType(ct)
	if err != nil {
		return "application/octet-stream"
	}
	switch strings.ToLower(mediaType) {
	case "text/html", "application/xhtml+xml", "image/svg+xml",
		"text/javascript", "application/javascript", "application/x-javascript",
		"text/ecmascript", "application/ecmascript":
		return "text/plain; charset=utf-8"
	}
	return ct
}

// isSafeMediaRef 严格校验 media://<sid>/<file> 引用格式，阻断路径穿越、隐藏文件、控制字符与多段路径。
func isSafeMediaRef(ref string) bool {
	if !strings.HasPrefix(ref, "media://") || !utf8.ValidString(ref) || hasControlOrBackslash(ref) {
		return false
	}
	sid, file, ok := strings.Cut(strings.TrimPrefix(ref, "media://"), "/")
	if !ok || sid == "" || file == "" || len(sid) > 128 || len(file) > 256 ||
		strings.ContainsAny(sid, ":") || strings.ContainsAny(file, "/:") ||
		sid == "." || sid == ".." || strings.Contains(sid, "..") ||
		file == "." || file == ".." || strings.HasPrefix(file, ".") || strings.Contains(file, "..") {
		return false
	}
	return true
}

func markInstanceGenRevokedLocked(st *managerState, pluginID, instGen string) {
	pid := strings.TrimSpace(pluginID)
	tag := strings.TrimSpace(instGen)
	if st == nil || pid == "" || tag == "" {
		return
	}
	if st.revokedInstanceGens == nil {
		st.revokedInstanceGens = map[string]map[string]uint64{}
	}
	gens := st.revokedInstanceGens[pid]
	if gens == nil {
		gens = map[string]uint64{}
		st.revokedInstanceGens[pid] = gens
	}
	if _, exists := gens[tag]; exists {
		return
	}
	if len(gens) >= maxRevokedInstanceGensPerPlugin {
		type revItem struct {
			tag string
			seq uint64
		}
		items := make([]revItem, 0, len(gens))
		for k, seq := range gens {
			items = append(items, revItem{tag: k, seq: seq})
		}
		slices.SortFunc(items, func(a, b revItem) int {
			if a.seq < b.seq {
				return -1
			}
			if a.seq > b.seq {
				return 1
			}
			return strings.Compare(a.tag, b.tag)
		})
		for _, old := range items[:len(items)/2] {
			delete(gens, old.tag)
		}
	}
	st.revokedGenSeq++
	gens[tag] = st.revokedGenSeq
}

func isInstanceGenRevokedLocked(st *managerState, pluginID, instGen string) bool {
	if st == nil {
		return false
	}
	tag := strings.TrimSpace(instGen)
	if tag == "" {
		return false
	}
	gens := st.revokedInstanceGens[strings.TrimSpace(pluginID)]
	if len(gens) == 0 {
		return false
	}
	_, revoked := gens[tag]
	return revoked
}

func recordLastPanelMountLocked(st *managerState, surfaceID, pluginID, instGen string, mountSeq uint64) {
	sid := strings.TrimSpace(surfaceID)
	pid := strings.TrimSpace(pluginID)
	gen := strings.TrimSpace(instGen)
	if st == nil || sid == "" || pid == "" || gen == "" || mountSeq == 0 {
		return
	}
	if st.lastPanelMounts == nil {
		st.lastPanelMounts = map[string]panelMountIdentity{}
	}
	st.lastPanelMounts[sid] = panelMountIdentity{pluginID: pid, instanceGen: gen, mountSeq: mountSeq}
}

func clearPluginLastPanelMountsLocked(st *managerState, pluginID, stoppedTag string, maxMountSeq uint64) {
	if st == nil || len(st.lastPanelMounts) == 0 {
		return
	}
	pid := strings.TrimSpace(pluginID)
	for sid, rec := range st.lastPanelMounts {
		if rec.pluginID != pid {
			continue
		}
		if stoppedTag != "" && rec.instanceGen != stoppedTag {
			continue
		}
		if rec.mountSeq > maxMountSeq {
			continue
		}
		delete(st.lastPanelMounts, sid)
	}
}

func (m *Manager) takeLastPanelMount(surfaceID string) (panelMountIdentity, bool) {
	sid := strings.TrimSpace(surfaceID)
	if m == nil || m.st == nil || sid == "" {
		return panelMountIdentity{}, false
	}
	m.mu.Lock()
	rec, ok := m.st.lastPanelMounts[sid]
	if ok {
		delete(m.st.lastPanelMounts, sid)
	}
	m.mu.Unlock()
	return rec, ok
}

func (m *Manager) clearLastPanelMount(surfaceID string) {
	sid := strings.TrimSpace(surfaceID)
	if m == nil || m.st == nil || sid == "" {
		return
	}
	m.mu.Lock()
	delete(m.st.lastPanelMounts, sid)
	m.mu.Unlock()
}

func (m *Manager) commitPendingHTMLMount(surfaceID string, inst *surfaceInstance, mountSeq uint64, cleanGen string) {
	if m == nil || m.st == nil || inst == nil {
		return
	}
	var stale *surfaceInstance
	teardownReason := "instance_stopped"
	m.mu.Lock()
	if !m.st.closed && m.st.instances[surfaceID] == inst && inst.mountSeq == mountSeq {
		switch {
		case cleanGen == "":
			inst.mountErr = pluginapi.NewError(pluginapi.CodeProcessExited, "empty plugin instance generation")
			stale = detachSurfaceLocked(m.st, surfaceID)
			clearSurfaceGesturesLocked(m.st, surfaceID)
			clearSurfaceOverlaysLocked(m.st, surfaceID)
			teardownReason = "mount_failed"
		case isInstanceGenRevokedLocked(m.st, inst.desc.PluginID, cleanGen):
			// 该 HTML 挂载在途期间其宿主实例已停止，严禁将已停代际提交为活跃视图，立即摘除并通知重绘。
			inst.mountErr = context.Canceled
			stale = detachSurfaceLocked(m.st, surfaceID)
			clearSurfaceGesturesLocked(m.st, surfaceID)
			clearSurfaceOverlaysLocked(m.st, surfaceID)
		default:
			inst.instanceGeneration = cleanGen
			if inst.desc.Slot == uischema.SlotPanel {
				recordLastPanelMountLocked(m.st, surfaceID, inst.desc.PluginID, cleanGen, mountSeq)
			}
		}
	} else {
		inst.mountErr = context.Canceled
	}
	m.mu.Unlock()
	if stale != nil {
		m.teardownInstance(stale, teardownReason)
		m.invalidate()
	}
}

func (a *ExternalUIAdapter) beginCloseCheck(key closeCheckKey, windowID string) (uint64, bool) {
	if a.pendingCloseCheck == nil {
		a.pendingCloseCheck = make(map[closeCheckKey]pendingCloseCheckEntry)
	}
	if _, exists := a.pendingCloseCheck[key]; exists {
		return 0, false
	}
	a.closeCheckSeq++
	tok := a.closeCheckSeq
	a.pendingCloseCheck[key] = pendingCloseCheckEntry{tok: tok, windowID: normalizeModalWindowID(windowID)}
	return tok, true
}

func (a *ExternalUIAdapter) finishCloseCheck(key closeCheckKey, tok uint64) bool {
	if cur, exists := a.pendingCloseCheck[key]; !exists || cur.tok != tok {
		return false
	}
	delete(a.pendingCloseCheck, key)
	return true
}

func (a *ExternalUIAdapter) clearCloseCheck(key closeCheckKey) {
	delete(a.pendingCloseCheck, key)
}

func (a *ExternalUIAdapter) clearStaleCloseStateForWindow(tabID int, kind, targetWinID string) {
	key := closeCheckKey{tabID: tabID, kind: kind}
	if cur, exists := a.pendingCloseCheck[key]; exists && cur.windowID != targetWinID {
		delete(a.pendingCloseCheck, key)
	}
	if a.deleteClosePromptsMatching(func(cur *panelClosePrompt) bool {
		return cur.tabID == tabID && cur.kind == kind && normalizeModalWindowID(cur.windowID) != targetWinID
	}) {
		a.notifyClosePromptChanged()
	}
}

func (a *ExternalUIAdapter) updateClosePrompts(mutate func(next map[string]*panelClosePrompt) bool) bool {
	if a == nil {
		return false
	}
	for {
		oldPtr := a.closePrompts.Load()
		next := make(map[string]*panelClosePrompt)
		if oldPtr != nil {
			for k, v := range *oldPtr {
				next[k] = v
			}
		}
		if !mutate(next) {
			return false
		}
		var nextPtr *map[string]*panelClosePrompt
		if len(next) > 0 {
			nextPtr = &next
		}
		if a.closePrompts.CompareAndSwap(oldPtr, nextPtr) {
			return true
		}
	}
}

func isBeforeCloseUnsupportedError(err error) bool {
	var pe *pluginapi.Error
	if !errors.As(err, &pe) || pe == nil {
		return false
	}
	if pe.Code == pluginapi.CodeUnsupported {
		return !strings.Contains(strings.ToLower(pe.Message), "runtime unavailable")
	}
	if pe.Code == pluginapi.CodeNotFound {
		msg := strings.ToLower(strings.TrimSpace(pe.Message))
		return strings.Contains(msg, "method") || strings.Contains(msg, "beforeclose")
	}
	return false
}

func (a *ExternalUIAdapter) hasClosePromptMatching(pred func(*panelClosePrompt) bool) bool {
	if a == nil || pred == nil {
		return false
	}
	cur := a.closePrompts.Load()
	if cur == nil {
		return false
	}
	for _, p := range *cur {
		if p != nil && pred(p) {
			return true
		}
	}
	return false
}
