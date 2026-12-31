// url_guard.go 实现 OAuth 端点 URL 安全校验（强制 HTTPS、防 SSRF 与私网/元数据拦截）、
// 规范化同源判断与跨站重定向阻止包装器。
package oauth

import (
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"strings"

	"plume/internal/infra/netguard"
	"plume/internal/infra/redact"
)

const maxOAuthRedirects = 10

func sameOriginWithServer(reqURL *url.URL, serverURL string) bool {
	if reqURL == nil {
		return false
	}
	parsed, err := url.Parse(strings.TrimSpace(serverURL))
	if err != nil {
		return false
	}
	return netguard.SameOriginStrict(reqURL, parsed)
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

// ValidateEndpointURL 校验 OAuth 端点 URL 安全性：
// 1. 仅允许 http/https 且拒绝 user:pass@ 内嵌凭据；
// 2. 除允许本地调试时的 127.0.0.1 / [::1] / localhost 外，强制 https；
// 3. 拒绝私网、回环（非本地调试模式）、链路本地、云元数据 IP/域名及非标准数字 IP 混淆形式。
func ValidateEndpointURL(raw string, allowLoopback bool) (*url.URL, error) {
	trimmed := strings.TrimSpace(raw)
	u, err := url.Parse(trimmed)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return nil, &LoginError{Code: LoginErrBadURL, Detail: redact.Text(raw)}
	}
	if u.User != nil {
		return nil, &LoginError{Code: LoginErrBadURL, Detail: "credentials in oauth endpoint URL are not allowed"}
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return nil, &LoginError{Code: LoginErrBadURL, Detail: fmt.Sprintf("unsupported scheme %q", redact.Text(u.Scheme))}
	}

	rawHost := strings.ToLower(strings.TrimSpace(u.Hostname()))
	host := strings.TrimSuffix(rawHost, ".")
	if host == "" || strings.HasSuffix(host, ".") {
		return nil, &LoginError{Code: LoginErrBadURL, Detail: redact.Text(raw)}
	}

	loopbackDebug := isLoopbackDebugHost(rawHost)
	if scheme == "http" && (!allowLoopback || !loopbackDebug) {
		return nil, &LoginError{Code: LoginErrBadURL, Detail: "oauth endpoint must use https"}
	}

	if netguard.IsBlockedMetadataOrLocalHost(host) {
		return nil, &LoginError{Code: LoginErrBadURL, Detail: "metadata or local alias host is not allowed"}
	}
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		if !allowLoopback || rawHost != "localhost" {
			return nil, &LoginError{Code: LoginErrBadURL, Detail: "loopback host is not allowed for remote oauth endpoint"}
		}
		return u, nil
	}

	if netguard.IsNonStandardNumericIPv4(host) {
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
		if netguard.ValidateIP(unmapped, false) != nil {
			return nil, &LoginError{Code: LoginErrBadURL, Detail: "private or link-local address is not allowed"}
		}
	}

	return u, nil
}

func checkSameOriginRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= maxOAuthRedirects {
		return fmt.Errorf("mcp oauth: stopped after %d redirects", maxOAuthRedirects)
	}
	if len(via) == 0 {
		return nil
	}
	if !netguard.SameOriginStrict(req.URL, via[0].URL) {
		return fmt.Errorf("mcp oauth: cross-origin redirect to %s blocked", redact.Text(req.URL.Redacted()))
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
