// protocol.go 注册 plume-local 自定义 WebView 协议，在 mygo.NewWindow 之前安全挂载：
// 令牌强绑定 (page *mygo.Page, sessionID, tabID)，强制校验 CallerPage，支持按页/会话/全量吊销，
// 每次读盘前用 os.Lstat + EvalSymlinks + 敏感路径与边界复核 + f.Stat 同文件校验彻底堵死软链 TOCTOU。
package browser

import (
	"crypto/rand"
	"encoding/hex"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/egoist/mygo"

	domain "plume/internal/plugin/builtin/web/browser"
)

const maxLocalHTMLBytes = 16 * 1024 * 1024

type localTokenEntry struct {
	token      string
	filePath   string
	sessionID  string
	tabID      string
	boundPage  *mygo.Page
	policyOpts domain.PolicyOptions
}

var (
	localRegMu      sync.RWMutex
	localByToken    = map[string]*localTokenEntry{}
	tokensByTab     = map[string]map[string]struct{}{} // sessionID + "\x00" + tabID -> set[token]
	tokensBySession = map[string]map[string]struct{}{} // sessionID -> set[token]
	protoOnce       sync.Once
	// callerPageFn 默认使用 mygo.CallerPage，允许同包无头回归测试注入受控页面身份。
	callerPageFn = mygo.CallerPage
)

// RegisterProtocol 在主窗口创建前向 MyGo 注册 plume-local 自定义协议处理器。
func RegisterProtocol() {
	protoOnce.Do(func() {
		if mygo.Protocol.IsHandled(domain.LocalScheme) {
			return
		}
		_ = mygo.Protocol.Handle(domain.LocalScheme, LocalHTMLHandler())
	})
}

func tabTokenKey(sessionID, tabID string) string {
	return strings.TrimSpace(sessionID) + "\x00" + strings.TrimSpace(tabID)
}

// RegisterLocalHTMLForPage 为已校验本机单 .html 规范路径签发强绑定 (page, sessionID, tabID) 的受控令牌与 URL。
// 若 page 为 nil 则拒绝注册（防止出现未绑定页面的无主令牌）。
func RegisterLocalHTMLForPage(
	canonicalPath, sessionID, tabID string,
	page *mygo.Page,
	opts domain.PolicyOptions,
) (token string, localURL string) {
	clean := filepath.Clean(strings.TrimSpace(canonicalPath))
	if clean == "" || page == nil {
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
	sid := strings.TrimSpace(sessionID)
	tid := strings.TrimSpace(tabID)
	optsCopy := opts
	if len(opts.ExtraRoots) > 0 {
		optsCopy.ExtraRoots = append([]string(nil), opts.ExtraRoots...)
	}
	entry := &localTokenEntry{
		token:      tok,
		filePath:   clean,
		sessionID:  sid,
		tabID:      tid,
		boundPage:  page,
		policyOpts: optsCopy,
	}

	localRegMu.Lock()
	localByToken[tok] = entry
	if sid != "" {
		if tokensBySession[sid] == nil {
			tokensBySession[sid] = map[string]struct{}{}
		}
		tokensBySession[sid][tok] = struct{}{}
	}
	if sid != "" || tid != "" {
		tk := tabTokenKey(sid, tid)
		if tokensByTab[tk] == nil {
			tokensByTab[tk] = map[string]struct{}{}
		}
		tokensByTab[tk][tok] = struct{}{}
	}
	localRegMu.Unlock()

	return tok, domain.LocalScheme + "://" + tok + "/index.html"
}

// RevokeLocalHTMLToken 立即吊销单个 plume-local 令牌。
func RevokeLocalHTMLToken(token string) {
	tok := strings.TrimSpace(token)
	if tok == "" {
		return
	}
	localRegMu.Lock()
	revokeTokenLocked(tok)
	localRegMu.Unlock()
}

// RevokeLocalHTMLByTab 立即吊销指定会话标签页绑定的全部 plume-local 令牌。
func RevokeLocalHTMLByTab(sessionID, tabID string) {
	tk := tabTokenKey(sessionID, tabID)
	localRegMu.Lock()
	toks := tokensByTab[tk]
	for tok := range toks {
		revokeTokenLocked(tok)
	}
	delete(tokensByTab, tk)
	localRegMu.Unlock()
}

// RevokeLocalHTMLBySession 立即吊销指定会话绑定的全部 plume-local 令牌。
func RevokeLocalHTMLBySession(sessionID string) {
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return
	}
	localRegMu.Lock()
	toks := tokensBySession[sid]
	for tok := range toks {
		revokeTokenLocked(tok)
	}
	delete(tokensBySession, sid)
	localRegMu.Unlock()
}

// RevokeAllLocalHTML 立即吊销进程内全部已签发的 plume-local 令牌（插件 Deactivate 时调用）。
func RevokeAllLocalHTML() {
	localRegMu.Lock()
	clear(localByToken)
	clear(tokensByTab)
	clear(tokensBySession)
	localRegMu.Unlock()
}

func revokeTokenLocked(tok string) {
	entry, ok := localByToken[tok]
	if !ok {
		return
	}
	delete(localByToken, tok)
	if entry.sessionID != "" {
		if s := tokensBySession[entry.sessionID]; s != nil {
			delete(s, tok)
			if len(s) == 0 {
				delete(tokensBySession, entry.sessionID)
			}
		}
	}
	if entry.sessionID != "" || entry.tabID != "" {
		tk := tabTokenKey(entry.sessionID, entry.tabID)
		if s := tokensByTab[tk]; s != nil {
			delete(s, tok)
			if len(s) == 0 {
				delete(tokensByTab, tk)
			}
		}
	}
}

// LocalHTMLHandler 返回供生产协议与无头 HTTP 测试共用的本机单 .html 处理器（每次请求现读盘并防软链 TOCTOU）。
func LocalHTMLHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		tok := strings.TrimSpace(r.URL.Host)
		reqPath := strings.TrimPrefix(r.URL.Path, "/")
		if tok == "" || (reqPath != "" && reqPath != "index.html") {
			http.NotFound(w, r)
			return
		}
		localRegMu.RLock()
		entry, ok := localByToken[tok]
		localRegMu.RUnlock()
		if !ok || entry == nil || entry.filePath == "" {
			http.NotFound(w, r)
			return
		}

		// 强校验请求来源 Page 必须严格等于令牌绑定的 Page，阻断任意跨页/无主读取。
		caller := callerPageFn(r.Context())
		if entry.boundPage == nil || caller == nil || caller != entry.boundPage {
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

func readVerifiedLocalHTML(filePath string, opts domain.PolicyOptions) ([]byte, int) {
	// 1. os.Lstat 拒绝符号链接、目录与非常规文件。
	linfo, err := os.Lstat(filePath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, http.StatusNotFound
		}
		return nil, http.StatusForbidden
	}
	if linfo.Mode()&os.ModeSymlink != 0 || linfo.IsDir() || !linfo.Mode().IsRegular() {
		return nil, http.StatusForbidden
	}

	// 2. 重新执行 EvalSymlinks，阻断父目录链在注册后被替换为符号链接指向敏感路径的 TOCTOU 攻击。
	realPath, err := filepath.EvalSymlinks(filePath)
	if err != nil {
		return nil, http.StatusForbidden
	}
	realPath = filepath.Clean(realPath)
	if realPath != filepath.Clean(filePath) {
		return nil, http.StatusForbidden
	}

	// 3. 重新执行 .html/.htm 后缀、敏感目录与工作区边界校验。
	if err := domain.ValidateLocalHTMLReopen(realPath, opts); err != nil {
		return nil, http.StatusForbidden
	}

	// 4. 打开句柄后复核 f.Stat() 为常规非软链文件且与 Lstat 指向同一文件，彻底堵死打开窗口 TOCTOU。
	f, err := os.Open(realPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, http.StatusNotFound
		}
		return nil, http.StatusForbidden
	}
	defer func() { _ = f.Close() }()

	finfo, err := f.Stat()
	if err != nil || finfo.Mode()&os.ModeSymlink != 0 || finfo.IsDir() || !finfo.Mode().IsRegular() || !os.SameFile(linfo, finfo) {
		return nil, http.StatusForbidden
	}

	body, err := io.ReadAll(io.LimitReader(f, maxLocalHTMLBytes+1))
	if err != nil {
		return nil, http.StatusInternalServerError
	}
	if len(body) > maxLocalHTMLBytes {
		return nil, http.StatusRequestEntityTooLarge
	}
	return body, http.StatusOK
}
