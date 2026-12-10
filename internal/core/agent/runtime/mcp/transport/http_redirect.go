// http_redirect.go 为 Streamable HTTP 与 Legacy SSE 传输提供统一的跨站重定向拦截与规范化同源判断。
package transport

import (
	"fmt"
	"net/http"
	"net/url"

	"plume/internal/infra/netguard"
)

const maxHTTPRedirects = 10

// sameOrigin 委托给 infra/netguard.SameOriginStrict，保证 Streamable HTTP 重定向与 Legacy SSE
// endpoint 校验与 MCP OAuth 共享同一严格同源边界（拒空 scheme/host、仅剥离单 FQDN 尾点）。
func sameOrigin(a, b *url.URL) bool {
	return netguard.SameOriginStrict(a, b)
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
