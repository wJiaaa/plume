// url_guard.go 实现 OAuth 端点 URL 安全校验（强制 HTTPS、防 SSRF 与私网/元数据拦截）、
// 规范化同源判断与跨站重定向阻止包装器。
package oauth

import (
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
)

const maxOAuthRedirects = 10

var (
	// blockedIPPrefixes 覆盖标准库 IsPrivate/IsLoopback 之外的全部 SSRF 高危网段：
	// 0.0.0.0/8、CGNAT/阿里云元数据 100.64.0.0/10、保留/基准/文档段、NAT64 64:ff9b::/96 与 IPv4 兼容段。
	blockedIPPrefixes = []netip.Prefix{
		netip.MustParsePrefix("0.0.0.0/8"),
		netip.MustParsePrefix("100.64.0.0/10"),
		netip.MustParsePrefix("192.0.0.0/24"),
		netip.MustParsePrefix("192.0.2.0/24"),
		netip.MustParsePrefix("198.18.0.0/15"),
		netip.MustParsePrefix("198.51.100.0/24"),
		netip.MustParsePrefix("203.0.113.0/24"),
		netip.MustParsePrefix("240.0.0.0/4"),
		netip.MustParsePrefix("64:ff9b::/96"),
		netip.MustParsePrefix("64:ff9b:1::/48"),
		netip.MustParsePrefix("100::/64"),
		netip.MustParsePrefix("2001:db8::/32"),
		netip.MustParsePrefix("2001:10::/28"),
		netip.MustParsePrefix("2001:20::/28"),
		netip.MustParsePrefix("2002::/16"),
		netip.MustParsePrefix("::/96"),
	}

	blockedMetadataHosts = map[string]bool{
		"metadata.google.internal": true,
		"metadata.goog":            true,
		"metadata.azure.internal":  true,
		"instance-data":            true,
	}
)

// SameOrigin 按 scheme、主机名（大小写不敏感）与规范化默认端口判断两个 URL 是否同源。
func SameOrigin(a, b *url.URL) bool {
	if a == nil || b == nil {
		return false
	}
	sa := strings.ToLower(strings.TrimSpace(a.Scheme))
	sb := strings.ToLower(strings.TrimSpace(b.Scheme))
	if sa == "" || sa != sb {
		return false
	}
	ha := strings.ToLower(strings.TrimSuffix(a.Hostname(), "."))
	hb := strings.ToLower(strings.TrimSuffix(b.Hostname(), "."))
	if ha == "" || ha != hb {
		return false
	}
	return normalizedPort(sa, a.Port()) == normalizedPort(sb, b.Port())
}

func normalizedPort(scheme, port string) string {
	if port != "" {
		return port
	}
	switch scheme {
	case "http":
		return "80"
	case "https":
		return "443"
	default:
		return ""
	}
}

func sameOriginWithServer(reqURL *url.URL, serverURL string) bool {
	if reqURL == nil {
		return false
	}
	parsed, err := url.Parse(strings.TrimSpace(serverURL))
	if err != nil {
		return false
	}
	return SameOrigin(reqURL, parsed)
}

func isLoopbackDebugHost(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	return h == "127.0.0.1" || h == "::1" || h == "localhost"
}

func isLoopbackDebugURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return false
	}
	return isLoopbackDebugHost(u.Hostname())
}

func isDisallowedLocalAlias(trimmed string) bool {
	return trimmed == "localhost.localdomain" ||
		strings.HasSuffix(trimmed, ".localhost.localdomain") ||
		trimmed == "ip6-localhost" ||
		trimmed == "ip6-loopback"
}

// ValidateEndpointURL 校验 OAuth 端点 URL 安全性：
// 1. 仅允许 http/https 且拒绝 user:pass@ 内嵌凭据；
// 2. 除允许本地调试时的 127.0.0.1 / [::1] / localhost 外，强制 https；
// 3. 拒绝私网、回环（非本地调试模式）、链路本地、云元数据 IP/域名及非标准数字 IP 混淆形式。
func ValidateEndpointURL(raw string, allowLoopback bool) (*url.URL, error) {
	trimmed := strings.TrimSpace(raw)
	u, err := url.Parse(trimmed)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return nil, &LoginError{Code: LoginErrBadURL, Detail: redactText(raw)}
	}
	if u.User != nil {
		return nil, &LoginError{Code: LoginErrBadURL, Detail: "credentials in oauth endpoint URL are not allowed"}
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return nil, &LoginError{Code: LoginErrBadURL, Detail: fmt.Sprintf("unsupported scheme %q", redactText(u.Scheme))}
	}

	rawHost := strings.ToLower(strings.TrimSpace(u.Hostname()))
	host := strings.TrimSuffix(rawHost, ".")
	if host == "" || strings.HasSuffix(host, ".") {
		return nil, &LoginError{Code: LoginErrBadURL, Detail: redactText(raw)}
	}

	loopbackDebug := isLoopbackDebugHost(rawHost)
	if scheme == "http" && (!allowLoopback || !loopbackDebug) {
		return nil, &LoginError{Code: LoginErrBadURL, Detail: "oauth endpoint must use https"}
	}

	if blockedMetadataHosts[host] || isDisallowedLocalAlias(host) {
		return nil, &LoginError{Code: LoginErrBadURL, Detail: "metadata or local alias host is not allowed"}
	}
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		if !allowLoopback || rawHost != "localhost" {
			return nil, &LoginError{Code: LoginErrBadURL, Detail: "loopback host is not allowed for remote oauth endpoint"}
		}
		return u, nil
	}

	if looksLikeObfuscatedIP(host) {
		return nil, &LoginError{Code: LoginErrBadURL, Detail: "non-canonical numeric IP host is not allowed"}
	}

	if addr, perr := netip.ParseAddr(host); perr == nil {
		if addr.Zone() != "" {
			return nil, &LoginError{Code: LoginErrBadURL, Detail: "IPv6 zone identifier is not allowed"}
		}
		unmapped := addr.Unmap().WithZone("")
		if unmapped.IsLoopback() {
			// 仅放行显式 127.0.0.1 或 ::1（拒绝 ::ffff:127.0.0.1 或 127.0.0.2 等变体）。
			if allowLoopback && loopbackDebug {
				return u, nil
			}
			return nil, &LoginError{Code: LoginErrBadURL, Detail: "loopback address is not allowed"}
		}
		if isBlockedIP(unmapped) {
			return nil, &LoginError{Code: LoginErrBadURL, Detail: "private or link-local address is not allowed"}
		}
	}

	return u, nil
}

func isBlockedIP(addr netip.Addr) bool {
	addr = addr.Unmap().WithZone("")
	if !addr.IsValid() {
		return true
	}
	if addr.IsUnspecified() ||
		addr.IsPrivate() ||
		addr.IsLinkLocalUnicast() ||
		addr.IsLinkLocalMulticast() ||
		addr.IsMulticast() ||
		addr.IsInterfaceLocalMulticast() {
		return true
	}
	for _, pfx := range blockedIPPrefixes {
		if pfx.Contains(addr) {
			return true
		}
	}
	return false
}

// looksLikeObfuscatedIP 识别十进制整数 IP（如 2130706433）、十六进制（0x7f000001）或八进制点分 IP（0177.0.0.1）。
func looksLikeObfuscatedIP(host string) bool {
	if strings.HasPrefix(host, "0x") {
		if _, err := strconv.ParseUint(host[2:], 16, 64); err == nil {
			return true
		}
	}
	if _, err := strconv.ParseUint(host, 10, 64); err == nil {
		return true
	}
	parts := strings.Split(host, ".")
	if len(parts) >= 2 && len(parts) <= 4 {
		allNum := true
		hasNonCanonical := len(parts) != 4
		for _, p := range parts {
			if p == "" {
				allNum = false
				break
			}
			if strings.HasPrefix(p, "0x") {
				if _, err := strconv.ParseUint(p[2:], 16, 32); err != nil {
					allNum = false
					break
				}
				hasNonCanonical = true
				continue
			}
			if len(p) > 1 && p[0] == '0' {
				hasNonCanonical = true
			}
			if _, err := strconv.ParseUint(p, 10, 32); err != nil {
				allNum = false
				break
			}
		}
		if allNum && hasNonCanonical {
			return true
		}
	}
	return false
}

func checkSameOriginRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= maxOAuthRedirects {
		return fmt.Errorf("mcp oauth: stopped after %d redirects", maxOAuthRedirects)
	}
	if len(via) == 0 {
		return nil
	}
	if !SameOrigin(req.URL, via[0].URL) {
		return fmt.Errorf("mcp oauth: cross-origin redirect to %s blocked", redactText(req.URL.Redacted()))
	}
	return nil
}

func noCrossOriginClient(base *http.Client, allowLoopback bool) *http.Client {
	var cp http.Client
	if base != nil {
		cp = *base
	}
	cp.Transport = wrapSafeTransport(cp.Transport, allowLoopback)
	origCheck := cp.CheckRedirect
	cp.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if err := checkSameOriginRedirect(req, via); err != nil {
			return err
		}
		if _, err := ValidateEndpointURL(req.URL.String(), allowLoopback); err != nil {
			return err
		}
		if origCheck != nil {
			return origCheck(req, via)
		}
		return nil
	}
	return &cp
}

const redactPlaceholder = "[secret]"

var (
	customRedactor atomic.Pointer[func(string) string]

	oauthAuthHeaderRe = regexp.MustCompile(`(?i)\b(authorization\s*[:=]\s*(?:bearer|basic|token|digest)\s+|bearer\s+|basic\s+)([A-Za-z0-9._~+/=-]{8,})`)
	oauthKnownKeyRe   = regexp.MustCompile(`\b(?:sk-ant-[A-Za-z0-9_-]{16,}|sk-(?:proj-|svcacct-|admin-)?[A-Za-z0-9_-]{18,}|gh[pousr]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,}|glpat-[A-Za-z0-9_-]{16,}|xox[baprs]-[A-Za-z0-9-]{14,}|AKIA[0-9A-Z]{16}|ASIA[0-9A-Z]{16}|AIza[0-9A-Za-z_-]{30,})\b`)
	oauthJWTRe        = regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\b`)
	oauthURLCredRe    = regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.-]*://[^/\s:@"'` + "`" + `]+:)([^/\s@"'` + "`" + `]+)(@)`)
	oauthKVSecretRe   = regexp.MustCompile(`(?i)("?(?:[A-Z0-9_.-]*(?:api[_-]?key|access[_-]?token|refresh[_-]?token|auth[_-]?token|secret[_-]?key|client[_-]?secret|private[_-]?key|password|passwd|bearer[_-]?token|cookie|credential))"?\s*[:=]\s*["']?)([^\s"',;}{` + "`" + `]{6,})(["']?)`)
)

// SetRedactor 注入全仓统一文本脱敏函数（例如 internal/infra/redact.Text）；未注入时使用内置等价规则。
func SetRedactor(fn func(string) string) {
	if fn == nil {
		customRedactor.Store(nil)
		return
	}
	f := fn
	customRedactor.Store(&f)
}

func redactText(s string) string {
	if s == "" {
		return ""
	}
	if fn := customRedactor.Load(); fn != nil && *fn != nil {
		return (*fn)(s)
	}
	out := oauthAuthHeaderRe.ReplaceAllString(s, "${1}"+redactPlaceholder)
	out = oauthURLCredRe.ReplaceAllString(out, "${1}"+redactPlaceholder+"${3}")
	out = oauthKnownKeyRe.ReplaceAllString(out, redactPlaceholder)
	out = oauthJWTRe.ReplaceAllString(out, redactPlaceholder)
	out = oauthKVSecretRe.ReplaceAllString(out, "${1}"+redactPlaceholder+"${3}")
	return out
}
