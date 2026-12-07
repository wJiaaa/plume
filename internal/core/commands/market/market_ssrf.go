// market_ssrf.go 复用 L0 netguard 统一抗 SSRF / DNS Rebinding 拨号器，
// 为市场目录与安装包下载提供信任域 URL 校验薄封装。
package market

import (
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"strings"

	"plume/internal/infra/netguard"
)

func isLoopbackHost(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	h = strings.TrimPrefix(h, "[")
	h = strings.TrimSuffix(h, "]")
	h = strings.TrimRight(h, ".")
	if h == "" {
		return false
	}
	if h == "localhost" || strings.HasSuffix(h, ".localhost") {
		return true
	}
	if addr, err := netip.ParseAddr(h); err == nil && addr.Zone() == "" {
		return addr.Unmap().IsLoopback()
	}
	return false
}

// AllowedURL 校验市场请求地址仅允许 https:// 或本机回环（localhost / 127.0.0.0/8 / ::1）的 http://。
func AllowedURL(raw string) (*url.URL, error) {
	return AllowedURLForBase(raw, true)
}

// AllowedURLForBase 按目录来源实施信任域隔离：公网 HTTPS 目录禁止解析、直连或重定向到回环与私有/保留内网地址（防 SSRF）。
func AllowedURLForBase(raw string, allowLoopback bool) (*url.URL, error) {
	u, err := netguard.ValidateURL(raw, allowLoopback, allowLoopback)
	if err != nil {
		return nil, fmt.Errorf("market: %w", err)
	}
	if strings.EqualFold(u.Scheme, "http") && !isLoopbackHost(u.Hostname()) {
		return nil, fmt.Errorf("market: disallowed non-loopback http host %s", u.Host)
	}
	return u, nil
}

func safeHTTPClientOptions(allowLoopback bool) netguard.Options {
	return netguard.Options{
		AllowHTTP:         allowLoopback,
		AllowLoopback:     allowLoopback,
		AllowTunnelFakeIP: true, // 允许本机活跃 TUN 透明代理为公网域名分配的 198.18.0.0/15 Fake-IP，字面 IP 与私网/回环仍严格拦截
	}
}

// newSafeHTTPClient 构造复用 netguard 的抗 SSRF / DNS Rebinding 安全 HTTP 客户端。
func newSafeHTTPClient(allowLoopback bool) *http.Client {
	client := netguard.NewClient(safeHTTPClientOptions(allowLoopback))
	if allowLoopback {
		baseCheck := client.CheckRedirect
		client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
			if err := baseCheck(req, via); err != nil {
				return err
			}
			_, err := AllowedURLForBase(req.URL.String(), true)
			return err
		}
	}
	return client
}
