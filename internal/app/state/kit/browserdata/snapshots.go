// snapshots.go 收口内置浏览器跨层共享的纯值标签快照、发轮上下文摘要、安全提示值模型，
// 以及 Omnibox 2bA 单轨输入解析与单行文本清洗唯一真源（零 GUI 依赖、零互斥锁）。
package browserdata

import (
	"errors"
	"strings"
	"unicode/utf8"
)

// TabInfo 描述内置浏览器单个标签页的跨层共享只读元信息与视图状态快照。
type TabInfo struct {
	ID             string            `json:"id"`
	SessionID      string            `json:"sessionId"`
	SurfaceID      string            `json:"surfaceId,omitempty"`
	WindowKey      string            `json:"windowKey,omitempty"`
	URL            string            `json:"url"`
	Title          string            `json:"title"`
	LocalPath      string            `json:"localPath,omitempty"`
	ActiveForUser  bool              `json:"activeForUser"`
	ActiveForBot   bool              `json:"activeForAgent"`
	ActiveAgents   []AgentLease      `json:"activeAgents,omitempty"`
	Loaded         bool              `json:"loaded"`
	Sleeping       bool              `json:"sleeping,omitempty"`
	Loading        bool              `json:"loading"`
	Audible        bool              `json:"audible,omitempty"`
	AudioMuted     bool              `json:"audioMuted,omitempty"`
	Creating       bool              `json:"creating,omitempty"`
	IsCrashed      bool              `json:"-"`
	CanGoBack      bool              `json:"-"`
	CanGoForward   bool              `json:"-"`
	Viewport       ViewportSpec      `json:"viewport"`
	LastPopupLogin *PopupLoginResult `json:"lastPopupLogin,omitempty"`
}

// BrowserPanelTabSnap 描述内置浏览器单个网页标签的只读摘要，供每轮 <workspace_panel_state> 动态上下文采样。
type BrowserPanelTabSnap struct {
	TabID         string
	Title         string
	URL           string
	LocalPath     string
	Active        bool
	Loading       bool
	ViewportLabel string
	AgentCount    int
}

// CertErrorPrompt 描述待用户确认的服务器 TLS 证书校验失败信息。
type CertErrorPrompt struct {
	URL         string
	Host        string
	Error       string
	Fingerprint string
}

// AuthPrompt 描述待用户填写凭据的 HTTP Basic/Digest 认证质询信息。
type AuthPrompt struct {
	Host       string
	Port       int
	Realm      string
	Scheme     string
	IsProxy    bool
	FailedOnce bool
}

// PermissionPrompt 描述待用户授权的网页设备或系统能力请求（摄像头、麦克风、定位、通知）。
type PermissionPrompt struct {
	Origin      string
	Permissions []string
}

// BrowserPanelState 汇总内置浏览器面板跨层共享的核心状态快照，
// 由 panelctrl.BrowserPanelSnapshot 与 panel/browser.PanelSnapshot 共同匿名嵌入，消除壳层逐字段手抄。
type BrowserPanelState struct {
	SessionID           string
	ActiveTabID         string
	AgentLock           AgentLockState
	ActiveTabLock       AgentLockState
	ActiveAgentCount    int
	InspectActive       bool
	Inspect             *InspectCapture
	Crashed             bool
	LoadErr             string
	LoadErrURL          string
	AwaitsUserLoad      bool // 恢复回来的本地标签还没加载，LoadErr 里是给用户看的说明，不是出错
	RedirectLoopBlocked bool
	HasLiveWebView      bool
	CertErr             *CertErrorPrompt
	AuthPrompt          *AuthPrompt
	PermPrompt          *PermissionPrompt
}

var errEmptyOmniboxInput = errors.New("browser: empty url or path")

// ResolveOmniboxInput 按 2bA 单轨浏览器配置将地址栏或斜杠命令输入解析为本地 .html、完整 http/https 网址或搜索 URL。
// 当输入为空或带有显式协议且传入 validateScheme 时，委托调用方校验协议白名单以保留宿主错误类型。
func ResolveOmniboxInput(settings BrowserSettings, raw string, validateScheme func(string) error) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		if validateScheme != nil {
			if err := validateScheme(trimmed); err != nil {
				return "", err
			}
		}
		return "", errEmptyOmniboxInput
	}
	if LooksLikeLocalPath(trimmed) {
		return trimmed, nil
	}
	if strings.Contains(trimmed, "://") || HasExplicitURLScheme(trimmed) {
		if validateScheme != nil {
			if err := validateScheme(trimmed); err != nil {
				return "", err
			}
		}
		return trimmed, nil
	}
	if !strings.ContainsAny(trimmed, " \t\r\n") {
		if res, ok := ParseBareURLHost(trimmed); ok {
			return res.DefaultScheme + trimmed, nil
		}
	}
	return settings.SearchURL(trimmed), nil
}

// LooksLikeLocalPath 判断输入是否呈本地文件路径、file:// URL 或无协议 .html/.htm 形态。
func LooksLikeLocalPath(s string) bool {
	low := strings.ToLower(s)
	if strings.HasPrefix(low, "file://") ||
		strings.HasPrefix(s, "~/") || strings.HasPrefix(s, "./") ||
		strings.HasPrefix(s, "../") || strings.HasPrefix(s, "/") {
		return true
	}
	if len(s) >= 3 && ((s[0] >= 'a' && s[0] <= 'z') || (s[0] >= 'A' && s[0] <= 'Z')) &&
		s[1] == ':' && (s[2] == '\\' || s[2] == '/') {
		return true
	}
	return !strings.Contains(s, "://") && (strings.HasSuffix(low, ".html") || strings.HasSuffix(low, ".htm"))
}

// HasExplicitURLScheme 判断输入是否携带 RFC 3986 风格显式协议前缀（排除 host:port 形式）。
func HasExplicitURLScheme(s string) bool {
	idx := strings.IndexByte(s, ':')
	if idx <= 0 {
		return false
	}
	for i := 0; i < idx; i++ {
		ch := s[i]
		isLetter := (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z')
		isRest := isLetter || (ch >= '0' && ch <= '9') || ch == '+' || ch == '-' || ch == '.'
		if (i == 0 && !isLetter) || (i > 0 && !isRest) {
			return false
		}
	}
	rest := s[idx+1:]
	return !(len(rest) > 0 && rest[0] >= '0' && rest[0] <= '9')
}

// SanitizeSingleLine 清洗控制字符与连续空白为单空格，并按 Unicode 字符数上限截断。
func SanitizeSingleLine(s string, maxRunes int) string {
	var b strings.Builder
	prevSpace := true
	for _, r := range s {
		if r < 0x20 || r == 0x7f || r == ' ' || r == '\t' {
			if !prevSpace {
				b.WriteByte(' ')
				prevSpace = true
			}
			continue
		}
		b.WriteRune(r)
		prevSpace = false
	}
	out := strings.TrimSpace(b.String())
	if maxRunes <= 0 || utf8.RuneCountInString(out) <= maxRunes {
		return out
	}
	return string([]rune(out)[:maxRunes])
}
