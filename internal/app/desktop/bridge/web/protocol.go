// protocol.go 定义无头页面驱动抽象 PageDriver/PageHandle、plume-local 令牌登记/吊销
// 以及 plume-preview / plume-local 自定义协议与桥接路由守卫。
package web

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/protocol"

	webpage "plume/internal/app/desktop/bridge/web/page"
	webprev "plume/internal/app/desktop/bridge/web/preview"
	websearchrunner "plume/internal/app/desktop/bridge/web/search"
	"plume/internal/app/state/kit/browserdata"
)

const maxBridgeRequestBytes = 32 * 1024

type callerPageCtxKey struct{}

var (
	protocolsOnce       sync.Once
	protocolsRegistered atomic.Bool
	activeService       atomic.Pointer[Service]
)

// RegisterProtocols 在 mygo.NewWindow 前幂等注册 plume-preview 与 plume-local 自定义协议。
func RegisterProtocols() {
	protocolsOnce.Do(func() {
		if !protocol.IsHandled(webprev.PreviewScheme) {
			_ = protocol.Handle(webprev.PreviewScheme, PreviewHTTPHandler()) // 进程级协议重复注册属幂等无害场景
		}
		if !protocol.IsHandled(webpage.LocalScheme) {
			_ = protocol.Handle(webpage.LocalScheme, LocalHTMLHandler()) // 进程级协议重复注册属幂等无害场景
		}
		protocolsRegistered.Store(true)
	})
}

// ProtocolsRegistered 报告自定义协议是否已完成注册。
func ProtocolsRegistered() bool {
	return protocolsRegistered.Load()
}

// BindActiveService 绑定或清空当前处理 plume-preview 与 plume-local 协议请求的活跃桌面宿主服务。
func BindActiveService(svc *Service) {
	activeService.Store(svc)
}

// ActiveService 返回当前已绑定的桌面 WebView 宿主服务。
func ActiveService() *Service {
	return activeService.Load()
}

// WithCallerPage 在测试上下文中注入确定性的请求来源 *mygo.Page，避免并发测试竞争全局钩子。
func WithCallerPage(ctx context.Context, pg *mygo.Page) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, callerPageCtxKey{}, pg)
}

func callerPageFromRequest(r *http.Request) *mygo.Page {
	if r == nil {
		return nil
	}
	if injected, ok := r.Context().Value(callerPageCtxKey{}).(*mygo.Page); ok {
		return injected
	}
	return mygo.CallerPage(r.Context())
}

// LocalHTMLURL 返回指定受控令牌在 plume-local 自定义协议下的入口地址。
func LocalHTMLURL(token string) string {
	return webpage.LocalScheme + "://" + strings.TrimSpace(token) + "/index.html"
}

// PreviewHTTPHandler 返回供 plume-preview 自定义协议与无头 HTTP 测试共用的处理器。
func PreviewHTTPHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		svc := ActiveService()
		if svc == nil || svc.closed.Load() {
			http.Error(w, "preview host inactive", http.StatusServiceUnavailable)
			return
		}
		snapID := strings.TrimSpace(r.URL.Host)
		if webprev.ValidateSnapshotID(snapID) != nil {
			http.NotFound(w, r)
			return
		}
		origin := webprev.PreviewScheme + "://" + snapID
		w.Header().Set("Content-Security-Policy", webprev.BuildStrictCSP(origin))
		w.Header().Set("Cache-Control", "no-store, max-age=0")
		w.Header().Set("X-Content-Type-Options", "nosniff")

		caller := callerPageFromRequest(r)
		if !svc.AuthorizePreviewCaller(snapID, caller, false) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		reqPath := strings.TrimPrefix(r.URL.Path, "/")
		if reqPath == "__plume_bridge" {
			handlePreviewBridgePost(w, r, svc, snapID, caller)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		snap, ok := svc.previewStore.Get(snapID)
		if !ok {
			http.NotFound(w, r)
			return
		}
		if reqPath == "" || reqPath == "index.html" || reqPath == "index.htm" {
			htmlBody, err := svc.previewStore.ResolveEntryHTML(snap)
			if err != nil {
				http.Error(w, err.Error(), http.StatusNotFound)
				return
			}
			full := svc.previewHost.PageHTML(snap, htmlBody, caller)
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusOK)
			if r.Method == http.MethodGet {
				_, _ = io.WriteString(w, full)
			}
			return
		}
		if snap.SourceKind != webprev.SourceFiles {
			http.NotFound(w, r)
			return
		}
		clean := filepath.ToSlash(filepath.Clean(reqPath))
		if strings.HasPrefix(clean, "../") || strings.HasPrefix(clean, "/") {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		content, exists := snap.Files[clean]
		if !exists {
			http.NotFound(w, r)
			return
		}
		ct := mime.TypeByExtension(filepath.Ext(clean))
		if ct == "" {
			ct = "text/plain; charset=utf-8"
		}
		w.Header().Set("Content-Type", ct)
		w.WriteHeader(http.StatusOK)
		if r.Method == http.MethodGet {
			_, _ = io.WriteString(w, content)
		}
	})
}

type previewBridgeMessage struct {
	Type    string               `json:"type"`
	State   json.RawMessage      `json:"state,omitempty"`
	Schema  *webprev.TweakSchema `json:"schema,omitempty"`
	Text    string               `json:"text,omitempty"`
	Message string               `json:"message,omitempty"`
	Height  int                  `json:"height,omitempty"`
	Inside  bool                 `json:"inside,omitempty"`
}

func handlePreviewBridgePost(w http.ResponseWriter, r *http.Request, svc *Service, snapID string, caller *mygo.Page) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxBridgeRequestBytes+1))
	if err != nil || len(raw) > maxBridgeRequestBytes {
		http.Error(w, "payload too large", http.StatusRequestEntityTooLarge)
		return
	}
	var msg previewBridgeMessage
	if err := json.Unmarshal(raw, &msg); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	switch msg.Type {
	case "state":
		if err := svc.handleBridgeState(snapID, msg.State); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
	case "tweak":
		if msg.Schema == nil {
			http.Error(w, "missing tweak schema", http.StatusBadRequest)
			return
		}
		if err := svc.handleBridgeTweak(snapID, *msg.Schema); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
	case "send":
		if !svc.AuthorizePreviewCaller(snapID, caller, true) {
			http.Error(w, webprev.ErrSendUntrusted.Error(), http.StatusForbidden)
			return
		}
		if err := svc.handleBridgeSend(r.Context(), snapID, msg.Text); err != nil {
			status := http.StatusForbidden
			if errors.Is(err, webprev.ErrSendTooLong) {
				status = http.StatusBadRequest
			}
			http.Error(w, err.Error(), status)
			return
		}
	case "error":
		svc.handleBridgeError(snapID, msg.Message)
	case "size":
		svc.previewHost.RecordPageHeight(snapID, caller, msg.Height)
	case "hover":
		svc.previewHost.ReportPageHover(snapID, caller, msg.Inside)
	default:
		http.Error(w, "unknown bridge event", http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, `{"ok":true}`)
}

// LocalHTMLHandler 返回供 plume-local 自定义协议与无头 HTTP 测试共用的本机单 .html 处理器。
func LocalHTMLHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		svc := ActiveService()
		if svc == nil || svc.closed.Load() {
			http.Error(w, "local html host inactive", http.StatusServiceUnavailable)
			return
		}
		tok := strings.TrimSpace(r.URL.Host)
		reqPath := strings.TrimPrefix(r.URL.Path, "/")
		if tok == "" || (reqPath != "" && reqPath != "index.html") {
			http.NotFound(w, r)
			return
		}
		caller := callerPageFromRequest(r)
		entry, ok := svc.authorizeLocalHTMLCaller(tok, caller)
		if !ok || entry == nil || entry.filePath == "" {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		body, status := readVerifiedLocalHTML(entry.filePath, entry.policyOpts)
		if status != http.StatusOK {
			http.Error(w, http.StatusText(status), status)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store, max-age=0")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.WriteHeader(http.StatusOK)
		if r.Method == http.MethodGet {
			_, _ = w.Write(body)
		}
	})
}

func readVerifiedLocalHTML(filePath string, opts webpage.PolicyOptions) ([]byte, int) {
	clean := filepath.Clean(strings.TrimSpace(filePath))
	if clean == "" {
		return nil, http.StatusForbidden
	}
	linfo, err := os.Lstat(clean)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, http.StatusNotFound
		}
		return nil, http.StatusForbidden
	}
	if linfo.Mode()&os.ModeSymlink != 0 || linfo.IsDir() || !linfo.Mode().IsRegular() {
		return nil, http.StatusForbidden
	}
	realPath, err := filepath.EvalSymlinks(clean)
	if err != nil || filepath.Clean(realPath) != clean {
		return nil, http.StatusForbidden
	}
	realPath = filepath.Clean(realPath)
	if err := webpage.ValidateLocalHTMLReopen(realPath, opts); err != nil {
		return nil, http.StatusForbidden
	}
	f, err := os.Open(realPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, http.StatusNotFound
		}
		return nil, http.StatusForbidden
	}
	defer func() { _ = f.Close() }()
	finfo, err := f.Stat()
	if err != nil || finfo.Mode()&os.ModeSymlink != 0 || finfo.IsDir() || !finfo.Mode().IsRegular() || !os.SameFile(linfo, finfo) {
		return nil, http.StatusForbidden
	}
	body, err := io.ReadAll(io.LimitReader(f, webpage.MaxLocalHTMLBytes+1))
	if err != nil {
		return nil, http.StatusInternalServerError
	}
	if len(body) > webpage.MaxLocalHTMLBytes {
		return nil, http.StatusRequestEntityTooLarge
	}
	return body, http.StatusOK
}

// RegisterLocalHTML 为已校验本机单 .html 签发强绑定五元组与 *mygo.Page 的 plume-local 令牌。
func (s *Service) RegisterLocalHTML(binding webpage.PageBinding, canonicalPath string, page *mygo.Page, opts webpage.PolicyOptions) (string, string) {
	norm := binding.Normalize()
	clean := filepath.Clean(strings.TrimSpace(canonicalPath))
	if s == nil || s.closed.Load() || !norm.Valid() || clean == "" || page == nil {
		return "", ""
	}
	if !s.IsLeaseActive(norm.Lease) || s.CurrentSurfaceMountSeq(norm.Lease, norm.SurfaceID) != norm.MountSeq {
		return "", ""
	}
	if realPath, err := filepath.EvalSymlinks(clean); err == nil {
		clean = filepath.Clean(realPath)
	}
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", ""
	}
	tok := hex.EncodeToString(b[:])
	optsCopy := opts
	if len(opts.ExtraRoots) > 0 {
		optsCopy.ExtraRoots = append([]string(nil), opts.ExtraRoots...)
	}
	s.mutate(func(next *serviceState) bool {
		next.localTokens[tok] = &localTokenEntry{
			token: tok, filePath: clean, binding: norm, boundPage: page, policyOpts: optsCopy,
		}
		return true
	})
	return tok, LocalHTMLURL(tok)
}

// RevokeLocalHTMLToken 吊销单个 plume-local 令牌。
func (s *Service) RevokeLocalHTMLToken(token string) {
	tok := strings.TrimSpace(token)
	if s == nil || tok == "" {
		return
	}
	s.mutate(func(next *serviceState) bool {
		if _, ok := next.localTokens[tok]; !ok {
			return false
		}
		delete(next.localTokens, tok)
		return true
	})
}

// RevokeLocalHTMLByTab 吊销指定会话与标签页绑定的全部 plume-local 令牌。
func (s *Service) RevokeLocalHTMLByTab(sessionID, tabID string) {
	sid := strings.TrimSpace(sessionID)
	tid := strings.TrimSpace(tabID)
	s.revokeLocalTokensMatching(func(e *localTokenEntry) bool {
		return sid != "" && tid != "" && e.binding.SessionID == sid && e.binding.ResourceID == tid
	})
}

// RevokeLocalHTMLBySession 吊销指定会话绑定的全部 plume-local 令牌。
func (s *Service) RevokeLocalHTMLBySession(sessionID string) {
	sid := strings.TrimSpace(sessionID)
	s.revokeLocalTokensMatching(func(e *localTokenEntry) bool {
		return sid != "" && e.binding.SessionID == sid
	})
}

// MigrateLocalHTMLTokens 在草稿会话转正过继时原子迁移 plume-local 令牌的会话归属，保持已打开本地页免刷新存活。
func (s *Service) MigrateLocalHTMLTokens(fromSID, toSID string) {
	from := strings.TrimSpace(fromSID)
	to := strings.TrimSpace(toSID)
	if s == nil || to == "" || from == to {
		return
	}
	s.mutate(func(next *serviceState) bool {
		changed := false
		for tok, entry := range next.localTokens {
			if entry == nil {
				continue
			}
			cur := strings.TrimSpace(entry.binding.SessionID)
			if cur == from || (from == "" && (cur == "" || cur == "_default")) || (from == "_default" && cur == "") {
				cp := *entry
				cp.binding.SessionID = to
				next.localTokens[tok] = &cp
				changed = true
			}
		}
		return changed
	})
}

// RebindLocalHTMLSurface 在无主标签被首个具体浏览器面板认领时，原子同步既有 plume-local 令牌的表面与 MountSeq。
func (s *Service) RebindLocalHTMLSurface(sessionID, tabID, surfaceID string, mountSeq uint64) {
	sid, tid, surf := strings.TrimSpace(sessionID), strings.TrimSpace(tabID), strings.TrimSpace(surfaceID)
	if s == nil || sid == "" || tid == "" || surf == "" {
		return
	}
	s.mutate(func(next *serviceState) bool {
		changed := false
		for tok, entry := range next.localTokens {
			if entry == nil || entry.binding.SessionID != sid || entry.binding.ResourceID != tid {
				continue
			}
			cp := *entry
			cp.binding.SurfaceID = surf
			if mountSeq > 0 {
				cp.binding.MountSeq = mountSeq
			}
			next.localTokens[tok] = &cp
			changed = true
		}
		return changed
	})
}

// RevokeAllLocalHTML 吊销当前服务下全部 plume-local 令牌。
func (s *Service) RevokeAllLocalHTML() {
	s.revokeLocalTokensMatching(func(*localTokenEntry) bool { return true })
}

func (s *Service) revokeLocalTokensMatching(match func(*localTokenEntry) bool) {
	if s == nil {
		return
	}
	s.mutate(func(next *serviceState) bool {
		changed := false
		for tok, entry := range next.localTokens {
			if match(entry) {
				delete(next.localTokens, tok)
				changed = true
			}
		}
		return changed
	})
}

func (s *Service) authorizeLocalHTMLCaller(token string, caller *mygo.Page) (*localTokenEntry, bool) {
	if s == nil || s.closed.Load() || caller == nil || strings.TrimSpace(token) == "" {
		return nil, false
	}
	entry := s.loadState().localTokens[token]
	if entry == nil || entry.boundPage == nil || entry.boundPage != caller {
		return nil, false
	}
	b := entry.binding
	if !b.Valid() || !s.IsLeaseActive(b.Lease) {
		return nil, false
	}
	if curSeq := s.CurrentSurfaceMountSeq(b.Lease, b.SurfaceID); curSeq == 0 || curSeq != b.MountSeq {
		return nil, false
	}
	if s.browserMgr != nil && !s.browserMgr.matchesTabOwnership(b.SessionID, b.ResourceID, b.Lease) {
		return nil, false
	}
	return entry, true
}

// AuthorizePreviewCaller 按五元组强校验 plume-preview:// 或 /__plume_bridge 请求来源。
func (s *Service) AuthorizePreviewCaller(snapshotID string, caller *mygo.Page, forSend bool) bool {
	if s == nil || s.closed.Load() || s.previewHost == nil {
		return false
	}
	return s.previewHost.AuthorizeCallerPage(snapshotID, caller, forSend)
}

func (s *Service) handleBridgeState(snapshotID string, raw json.RawMessage) error {
	_, err := s.previewStore.UpdateState(snapshotID, raw, true)
	return err
}

func (s *Service) handleBridgeTweak(snapshotID string, schema webprev.TweakSchema) error {
	snap, err := s.previewStore.UpdateTweak(snapshotID, schema)
	if err != nil {
		return err
	}
	s.previewHost.MergeTweakDefaults(snapshotID, snap)
	return nil
}

func (s *Service) handleBridgeSend(ctx context.Context, snapshotID, text string) error {
	snap, ok := s.previewStore.Get(snapshotID)
	if !ok {
		return webprev.ErrSnapshotNotFound
	}
	trusted := s.previewHost.ConsumeRecentUserGesture(snapshotID, s.now())
	readOnly := s.opts.IsSessionReadOnly == nil || s.opts.IsSessionReadOnly(snap.SessionID)
	cleanText, err := webprev.ValidateSend(text, trusted, readOnly)
	if err != nil {
		return err
	}
	if s.opts.SendSessionMessage == nil {
		return webprev.ErrSendReadOnly
	}
	return s.opts.SendSessionMessage(ctx, snap.SessionID, cleanText)
}

func (s *Service) handleBridgeError(snapshotID, msg string) {
	s.previewHost.SetLastError(snapshotID, strings.TrimSpace(msg))
}

func (s *Service) policyOptionsFor(sessionID string, extraRoots []string) webpage.PolicyOptions {
	opts := webpage.PolicyOptions{DataDir: s.opts.DataDir}
	if s.opts.ResolveSessionCWD != nil {
		opts.CWD = s.opts.ResolveSessionCWD(sessionID)
	}
	if len(extraRoots) > 0 {
		opts.ExtraRoots = append([]string(nil), extraRoots...)
	}
	return opts
}

// RouteOpenURL 按严格协议白名单分流外链与本地单 .html，绝不将 file:///smb:///UNC/javascript: 交给系统 OpenExternal。
func (s *Service) RouteOpenURL(ctx context.Context, lease webpage.Lease, rawURL, sessionID string, forceExternal bool) error {
	_, isLocalCandidate, err := webpage.ValidateOpenURLScheme(rawURL)
	if err != nil {
		return err
	}
	sid := strings.TrimSpace(sessionID)
	if sid == "" && s.opts.ActiveSessionID != nil {
		sid = strings.TrimSpace(s.opts.ActiveSessionID())
	}
	if isLocalCandidate {
		if forceExternal {
			return &webpage.SchemeBlockedError{Scheme: "file", RawURL: rawURL}
		}
	} else if !webpage.ShouldRouteExternalLinkInApp(rawURL, s.browserSettings.Get(), forceExternal) {
		if s.opts.OpenExternalURL != nil {
			return s.opts.OpenExternalURL(rawURL, sid, forceExternal)
		}
		return mygo.Shell.OpenExternal(rawURL)
	}
	target, rErr := webpage.ResolveTarget(rawURL, s.policyOptionsFor(sid, nil))
	if rErr != nil {
		return rErr
	}
	_, _, oErr := s.browserMgr.OpenTabWithLease(ctx, lease, sid, "", target, true, false)
	return oErr
}

func (s *Service) searchRunnerDeps() websearchrunner.Deps {
	return websearchrunner.Deps{
		LifeCtx:  s.lifeCtx,
		IsClosed: func() bool { return s.closed.Load() },
		GetSettings: func() browserdata.BrowserSettings {
			if s.browserSettings == nil {
				return browserdata.DefaultBrowserSettings()
			}
			return s.browserSettings.Get()
		},
		ResolveWebViewFactory: func() webpage.WebViewFactory {
			if s.ownedDriver != nil {
				if f := s.ownedDriver.resolveFactory(""); f != nil {
					return f
				}
			}
			return s.opts.DefaultNewWebView
		},
		BrowserSession: func() *mygo.Session {
			if s.driver == nil {
				return nil
			}
			return s.driver.BrowserSession()
		},
		EnsureProtocols:       RegisterProtocols,
		UserAgentSuffix:       browserUserAgentSuffix,
		PreloadScript:         SearchPreloadScript,
		PostUI:                s.opts.PostUI,
		ActiveSessionID:       s.opts.ActiveSessionID,
		OnOpenVerificationTab: s.opts.OnOpenVerificationTab,
	}
}

func (s *Service) initChromeCleanupIndex() {
	if s == nil || s.browserSettings == nil || s.browserSyncer == nil {
		return
	}
	settingsPath := s.browserSettings.Path()
	if settingsPath == "" {
		return
	}
	if err := s.browserSyncer.LoadCleanupIndex(filepath.Join(filepath.Dir(settingsPath), "chrome-cleanup.json")); err != nil {
		log.Printf("browser chrome cleanup index load error: %v", err)
		errCopy := err
		s.cleanupIndexErr.Store(&errCopy)
	}
}

// CleanupIndexError 返回启动加载 Chrome 清理索引时捕获的脱敏错误（无错为 nil）。
func (s *Service) CleanupIndexError() error {
	if s == nil {
		return nil
	}
	if ptr := s.cleanupIndexErr.Load(); ptr != nil {
		return *ptr
	}
	return nil
}

// ConsumeCleanupIndexError 原子读取并清除一次启动期清理索引异常，供宿主展示单次告警提示。
func (s *Service) ConsumeCleanupIndexError() error {
	if s == nil {
		return nil
	}
	if ptr := s.cleanupIndexErr.Swap(nil); ptr != nil {
		return *ptr
	}
	return nil
}

// ReconcileChromeSyncOnStartup 按持久化设置与清理索引状态准备启动自恢复或残留项清理动作。
func (s *Service) ReconcileChromeSyncOnStartup() func(context.Context) error {
	if s == nil || s.closed.Load() || s.browserSettings == nil || s.browserSyncer == nil {
		return nil
	}
	if s.browserSettings.LoadErr() != nil {
		return nil
	}
	cur := s.browserSettings.Get()
	st := s.browserSyncer.Status()
	switch {
	// 上次暂停的也在启动时重试一次：授权可能已经补上；仍不行会再次暂停，不会反复打扰。
	case cur.ChromeCookieSync && cur.ChromeSyncConfirmed && (!st.Paused || s.browserSyncer.CleanupIndexReady()):
		if s.browserSyncer.IsPolling() && s.browserSyncer.DesiredRunning() {
			return nil
		}
		return s.browserSyncer.RequestConfiguration(true, cur.ChromeProfile)
	case !cur.ChromeCookieSync && st.SyncedCount > 0:
		return s.browserSyncer.RequestConfiguration(false, cur.ChromeProfile)
	default:
		return nil
	}
}
