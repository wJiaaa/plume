// types.go 定义 MCP OAuth 2.0 常量、令牌/客户端/发现状态模型、结构化错误类型及通用 URL/Scope 辅助函数。
package oauth

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"
)

const (
	// CallbackPath 为本机环回授权回调路径。
	CallbackPath = "/callback"
	// DefaultLoginTimeout 为等待浏览器授权回调的默认超时（5 分钟）。
	DefaultLoginTimeout = 5 * time.Minute
	// RefreshAhead 为距离令牌过期前主动刷新的提前窗口（60 秒）。
	RefreshAhead = 60 * time.Second
	// ChallengeTimeout 为前置 401/403 探查挑战请求的超时。
	ChallengeTimeout = 15 * time.Second
	// VaultNamespace 为写入 Plume Vault 派生子密钥的隔离命名空间（与旧版 plume.mcp 兼容）。
	VaultNamespace = "plume.mcp"
)

// ServerTarget 描述参与 OAuth 鉴权的单台远程 MCP 服务标识与地址信息。
type ServerTarget struct {
	ID        string
	Name      string
	URL       string
	Transport string // "http" | "sse"
	Headers   map[string]string
}

// Tokens 表示标准 OAuth 2.0 令牌响应。
type Tokens struct {
	AccessToken  string `json:"access_token"`
	TokenType    string `json:"token_type,omitempty"`
	RefreshToken string `json:"refresh_token,omitempty"`
	ExpiresIn    int64  `json:"expires_in,omitempty"`
	Scope        string `json:"scope,omitempty"`
}

// ClientInfo 保存预配置或经 DCR 动态注册得到的 OAuth 客户端凭据。
type ClientInfo struct {
	ClientID     string   `json:"client_id"`
	ClientSecret string   `json:"client_secret,omitempty"`
	RedirectURIs []string `json:"redirect_uris,omitempty"`
	Issuer       string   `json:"issuer,omitempty"`
}

// ProtectedResourceMetadata 对应 RFC 9728 受保护资源元数据。
type ProtectedResourceMetadata struct {
	Resource             string   `json:"resource,omitempty"`
	AuthorizationServers []string `json:"authorization_servers,omitempty"`
	ScopesSupported      []string `json:"scopes_supported,omitempty"`
}

// AuthServerMetadata 对应 RFC 8414 / OIDC 授权服务器元数据。
type AuthServerMetadata struct {
	Issuer                        string   `json:"issuer,omitempty"`
	AuthorizationEndpoint         string   `json:"authorization_endpoint,omitempty"`
	TokenEndpoint                 string   `json:"token_endpoint,omitempty"`
	RegistrationEndpoint          string   `json:"registration_endpoint,omitempty"`
	ScopesSupported               []string `json:"scopes_supported,omitempty"`
	CodeChallengeMethodsSupported []string `json:"code_challenge_methods_supported,omitempty"`
}

// DiscoveryState 缓存单台远程 MCP 服务的 OAuth 发现结果。
type DiscoveryState struct {
	ResourceMetadataURL    string                     `json:"resourceMetadataUrl,omitempty"`
	AuthorizationServerURL string                     `json:"authorizationServerUrl,omitempty"`
	ResourceMetadata       *ProtectedResourceMetadata `json:"resourceMetadata,omitempty"`
	AuthServerMetadata     *AuthServerMetadata        `json:"authorizationServerMetadata,omitempty"`
}

// Record 为单台远程 MCP 服务落盘加密保存的完整 OAuth 状态。
type Record struct {
	ServerURL   string          `json:"serverUrl"`
	Client      *ClientInfo     `json:"client,omitempty"`
	Tokens      *Tokens         `json:"tokens,omitempty"`
	Discovery   *DiscoveryState `json:"discovery,omitempty"`
	StepUpScope string          `json:"stepUpScope,omitempty"`
	ExpiresAtMs int64           `json:"expiresAt,omitempty"`
}

// LoginReason 标识服务端需要用户发起 OAuth 登录的具体原因。
type LoginReason string

// ReasonNever 等常量说明触发 MCP OAuth 重新登录授权的具体原因。
const (
	ReasonNever   LoginReason = "never"
	ReasonExpired LoginReason = "expired"
	ReasonScope   LoginReason = "scope"
	ReasonIssuer  LoginReason = "issuer"
)

// NeedsLoginError 表示后台连接或刷新遇到必须由用户介入浏览器授权的边界，绝不静默打开浏览器。
type NeedsLoginError struct {
	Server string
	Reason LoginReason
}

// Error 返回可供模型与日志展示的需要登录说明。
func (e *NeedsLoginError) Error() string {
	return fmt.Sprintf("MCP server %q needs you to sign in (%s).", e.Server, e.Reason)
}

// IsAuthRequired 标记该错误属于鉴权/登录阻断，传输层不得将其误判为普通网络断连触发盲目重连。
func (e *NeedsLoginError) IsAuthRequired() bool { return true }

// LoginErrorCode 对齐旧版前端展示所需的 OAuth 登录失败错误码。
type LoginErrorCode string

// LoginErrTimeout 等常量标识 MCP OAuth 浏览器登录流程的结构化失败错误码。
const (
	LoginErrTimeout    LoginErrorCode = "timeout"
	LoginErrDenied     LoginErrorCode = "denied"
	LoginErrNoCode     LoginErrorCode = "noCode"
	LoginErrBadURL     LoginErrorCode = "badUrl"
	LoginErrNoMetadata LoginErrorCode = "noMetadata"
	LoginErrReplaced   LoginErrorCode = "replaced"
)

// LoginError 表示交互式 OAuth 登录过程中的结构化失败原因。
type LoginError struct {
	Code   LoginErrorCode
	Detail string
}

// Error 返回带错误码与细节的错误字符串。
func (e *LoginError) Error() string {
	if strings.TrimSpace(e.Detail) != "" {
		return fmt.Sprintf("mcp oauth %s: %s", e.Code, e.Detail)
	}
	return fmt.Sprintf("mcp oauth %s", e.Code)
}

// TokenEndpointError 表示 OAuth 令牌端点返回非 2xx HTTP 状态码（Detail 已脱敏）。
type TokenEndpointError struct {
	StatusCode int
	OAuthError string
	Detail     string
}

// Error 返回包含状态码与已脱敏上游说明的错误消息。
func (e *TokenEndpointError) Error() string {
	if e == nil {
		return ""
	}
	if strings.TrimSpace(e.Detail) != "" {
		return fmt.Sprintf("mcp oauth token exchange failed (%d): %s", e.StatusCode, e.Detail)
	}
	return fmt.Sprintf("mcp oauth token exchange failed (%d)", e.StatusCode)
}

// UsesOAuth 判断指定配置是否应按 OAuth 处理（远程 HTTP/SSE 且请求头未显式指定 Authorization）。
func UsesOAuth(transport string, headers map[string]string) bool {
	if transport != "http" && transport != "sse" {
		return false
	}
	for k := range headers {
		if strings.EqualFold(strings.TrimSpace(k), "authorization") {
			return false
		}
	}
	return true
}

// WWWAuthenticateParams 表示从 HTTP 401/403 WWW-Authenticate 响应头提取的 OAuth 挑战参数。
type WWWAuthenticateParams struct {
	ResourceMetadataURL string
	Scope               string
	Error               string
	ErrorDescription    string
}

var wwwAuthParamRe = regexp.MustCompile(`([A-Za-z0-9_-]+)=(?:"([^"]*)"|([^\s,]+))`)

// ParseWWWAuthenticate 解析 WWW-Authenticate 头中的 key="val" / key=val 键值对。
func ParseWWWAuthenticate(header string) WWWAuthenticateParams {
	var out WWWAuthenticateParams
	if strings.TrimSpace(header) == "" {
		return out
	}
	matches := wwwAuthParamRe.FindAllStringSubmatch(header, -1)
	for _, m := range matches {
		if len(m) < 4 {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(m[1]))
		val := m[2]
		if val == "" {
			val = m[3]
		}
		switch key {
		case "resource_metadata":
			out.ResourceMetadataURL = strings.TrimSpace(val)
		case "scope":
			out.Scope = strings.TrimSpace(val)
		case "error":
			out.Error = strings.TrimSpace(val)
		case "error_description":
			out.ErrorDescription = strings.TrimSpace(val)
		}
	}
	return out
}

// MergeScopes 合并多个空白分隔的 OAuth scope 字符串并去重保序。
func MergeScopes(lists ...string) string {
	seen := make(map[string]bool)
	var out []string
	for _, list := range lists {
		for _, tok := range strings.Fields(list) {
			if !seen[tok] {
				seen[tok] = true
				out = append(out, tok)
			}
		}
	}
	return strings.Join(out, " ")
}

// SameURL 比较两个 URL 规范化后是否相等。
func SameURL(a, b string) bool {
	ua, ea := url.Parse(strings.TrimSpace(a))
	ub, eb := url.Parse(strings.TrimSpace(b))
	if ea != nil || eb != nil {
		return strings.TrimSpace(a) == strings.TrimSpace(b)
	}
	return strings.TrimRight(ua.String(), "/") == strings.TrimRight(ub.String(), "/")
}

func withTokens(rec Record, tokens *Tokens, now time.Time) Record {
	next := rec
	next.Tokens = tokens
	next.ExpiresAtMs = 0
	if tokens != nil && tokens.ExpiresIn > 0 {
		next.ExpiresAtMs = now.Add(time.Duration(tokens.ExpiresIn) * time.Second).UnixMilli()
	}
	return next
}
