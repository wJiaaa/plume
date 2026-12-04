// http_redirect.go 为 Streamable HTTP 与 Legacy SSE 传输提供统一的跨站重定向拦截与规范化同源判断。
package transport

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

const maxHTTPRedirects = 10

func sameOrigin(a, b *url.URL) bool {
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

func checkSameOriginRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= maxHTTPRedirects {
		return fmt.Errorf("mcp transport: stopped after %d redirects", maxHTTPRedirects)
	}
	if len(via) == 0 {
		return nil
	}
	if !sameOrigin(req.URL, via[0].URL) {
		return fmt.Errorf("mcp transport: cross-origin redirect to %s blocked", req.URL.Redacted())
	}
	return nil
}

// wrapSameOriginClient 浅拷贝传入的 *http.Client 并挂载跨站重定向拦截器，避免修改调用方原实例。
func wrapSameOriginClient(base *http.Client) *http.Client {
	var cp http.Client
	if base != nil {
		cp = *base
	}
	origCheck := cp.CheckRedirect
	cp.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if err := checkSameOriginRedirect(req, via); err != nil {
			return err
		}
		if origCheck != nil {
			return origCheck(req, via)
		}
		return nil
	}
	return &cp
}
