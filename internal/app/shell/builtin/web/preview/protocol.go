// protocol.go 注册 plume-preview 自定义 WebView 协议（供 shellbuiltin.RegisterProtocols 在 mygo.NewWindow 前调用）：
// 附严格 CSP（零磁盘/零 Node）提供快照 HTML/虚拟文件，并通过受限 /__plume_bridge 端点校验 state/tweak/send。
package preview

import (
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"path/filepath"
	"strings"
	"sync"

	"github.com/egoist/mygo"

	domain "plume/internal/plugin/builtin/web/preview"
)

const maxBridgeRequestBytes = 32 * 1024

// BridgeReceiver 由当前激活的 preview.Plugin 注册，用于处理来自 Untrusted 沙箱页面的桥接调用。
type BridgeReceiver interface {
	ResolveSnapshot(id string) (domain.Snapshot, bool)
	ResolveEntryHTML(snap domain.Snapshot) (string, error)
	OnBridgeState(snapshotID string, raw json.RawMessage) error
	OnBridgeTweak(snapshotID string, schema domain.TweakSchema) error
	OnBridgeSend(snapshotID, text string, trusted bool) error
	OnBridgeError(snapshotID, msg string)
}

var (
	protoOnce    sync.Once
	receiverMu   sync.RWMutex
	activeBridge BridgeReceiver
)

// SetBridgeReceiver 绑定或清空当前处理 plume-preview:// 请求的插件实例。
func SetBridgeReceiver(r BridgeReceiver) {
	receiverMu.Lock()
	activeBridge = r
	receiverMu.Unlock()
}

func currentBridgeReceiver() BridgeReceiver {
	receiverMu.RLock()
	defer receiverMu.RUnlock()
	return activeBridge
}

// RegisterProtocol 在主窗口创建前向 MyGo 注册 plume-preview 自定义协议。
func RegisterProtocol() {
	protoOnce.Do(func() {
		if mygo.Protocol.IsHandled(domain.PreviewScheme) {
			return
		}
		_ = mygo.Protocol.Handle(domain.PreviewScheme, PreviewHTTPHandler())
	})
}

// SnapshotURL 返回指定快照在 plume-preview 自定义协议下的入口地址。
func SnapshotURL(snapshotID string) string {
	return domain.PreviewScheme + "://" + strings.TrimSpace(snapshotID) + "/index.html"
}

// PreviewHTTPHandler 返回供自定义协议与无头 HTTP 测试共用的处理器。
func PreviewHTTPHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		recv := currentBridgeReceiver()
		if recv == nil {
			http.Error(w, "preview plugin inactive", http.StatusServiceUnavailable)
			return
		}
		snapID := strings.TrimSpace(r.URL.Host)
		if snapID == "" {
			http.NotFound(w, r)
			return
		}
		origin := domain.PreviewScheme + "://" + snapID
		w.Header().Set("Content-Security-Policy", domain.BuildStrictCSP(origin))
		w.Header().Set("Cache-Control", "no-store, max-age=0")
		w.Header().Set("X-Content-Type-Options", "nosniff")

		reqPath := strings.TrimPrefix(r.URL.Path, "/")
		if reqPath == "__plume_bridge" {
			handleBridgePost(w, r, recv, snapID)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		snap, ok := recv.ResolveSnapshot(snapID)
		if !ok {
			http.NotFound(w, r)
			return
		}
		if reqPath == "" || reqPath == "index.html" || reqPath == "index.htm" {
			htmlBody, err := recv.ResolveEntryHTML(snap)
			if err != nil {
				http.Error(w, err.Error(), http.StatusNotFound)
				return
			}
			full := InjectBridgeScript(htmlBody, snap.State)
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusOK)
			if r.Method == http.MethodGet {
				_, _ = io.WriteString(w, full)
			}
			return
		}

		// 仅 SourceFiles 允许访问同快照内声明的虚拟文件；本地单 .html 绝不开放所在工作目录！
		if snap.SourceKind != domain.SourceFiles {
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

type bridgeMessage struct {
	Type    string              `json:"type"`
	State   json.RawMessage     `json:"state,omitempty"`
	Schema  *domain.TweakSchema `json:"schema,omitempty"`
	Text    string              `json:"text,omitempty"`
	Trusted bool                `json:"trusted,omitempty"`
	Message string              `json:"message,omitempty"`
}

func handleBridgePost(w http.ResponseWriter, r *http.Request, recv BridgeReceiver, snapID string) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxBridgeRequestBytes+1))
	if err != nil || len(raw) > maxBridgeRequestBytes {
		http.Error(w, "payload too large", http.StatusRequestEntityTooLarge)
		return
	}
	var msg bridgeMessage
	if err := json.Unmarshal(raw, &msg); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	switch msg.Type {
	case "state":
		if err := recv.OnBridgeState(snapID, msg.State); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
	case "tweak":
		if msg.Schema == nil {
			http.Error(w, "missing tweak schema", http.StatusBadRequest)
			return
		}
		if err := recv.OnBridgeTweak(snapID, *msg.Schema); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
	case "send":
		if err := recv.OnBridgeSend(snapID, msg.Text, msg.Trusted); err != nil {
			http.Error(w, err.Error(), http.StatusForbidden)
			return
		}
	case "error":
		recv.OnBridgeError(snapID, msg.Message)
	default:
		http.Error(w, "unknown bridge event", http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, `{"ok":true}`)
}
