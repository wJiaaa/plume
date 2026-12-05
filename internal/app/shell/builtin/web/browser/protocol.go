// protocol.go 注册 plume-local 自定义 WebView 协议，在 mygo.NewWindow 之前安全挂载，
// 仅按受控令牌现读盘提供已校验的本机单 .html 文件，严禁目录遍历或暴露工作区其他文件。
package browser

import (
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/egoist/mygo"

	domain "plume/internal/plugin/builtin/web/browser"
)

var (
	localRegMu   sync.RWMutex
	localByToken = map[string]string{}
	tokenByPath  = map[string]string{}
	protoOnce    sync.Once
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

// RegisterLocalHTML 为已通过安全校验的本机单 .html 规范路径分配受控 plume-local URL。
func RegisterLocalHTML(canonicalPath string) string {
	clean := filepath.Clean(strings.TrimSpace(canonicalPath))
	if clean == "" {
		return ""
	}
	localRegMu.Lock()
	defer localRegMu.Unlock()
	if tok, ok := tokenByPath[clean]; ok {
		return domain.LocalScheme + "://" + tok + "/index.html"
	}
	var b [8]byte
	_, _ = rand.Read(b[:])
	tok := hex.EncodeToString(b[:])
	localByToken[tok] = clean
	tokenByPath[clean] = tok
	return domain.LocalScheme + "://" + tok + "/index.html"
}

// LocalHTMLHandler 返回供生产协议与无头 HTTP 测试共用的本机单 .html 处理器（每次请求现读盘）。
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
		filePath, ok := localByToken[tok]
		localRegMu.RUnlock()
		if !ok || filePath == "" {
			http.NotFound(w, r)
			return
		}
		ext := strings.ToLower(filepath.Ext(filePath))
		if ext != ".html" && ext != ".htm" {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		info, err := os.Stat(filePath)
		if err != nil || info.IsDir() || !info.Mode().IsRegular() {
			http.NotFound(w, r)
			return
		}
		// 每次加载或刷新直接现读盘，保证用户编辑本地 HTML 后刷新立见最新内容。
		body, err := os.ReadFile(filePath)
		if err != nil {
			http.Error(w, "read failed", http.StatusInternalServerError)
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
