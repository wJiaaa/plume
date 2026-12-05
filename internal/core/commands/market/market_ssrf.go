// market_ssrf.go 实现市场远端请求的 URL 信任域隔离、语义 IP/网段判定与 DNS 解析后抗重绑定安全拨号器。
package market

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"
)

func normalizeHost(host string) string {
	h := strings.ToLower(strings.TrimSpace(host))
	return strings.TrimSuffix(h, ".")
}

func isLoopbackHost(host string) bool {
	h := normalizeHost(host)
	if h == "" {
		return false
	}
	if h == "localhost" || strings.HasSuffix(h, ".localhost") {
		return true
	}
	if addr, err := netip.ParseAddr(h); err == nil {
		return addr.Unmap().IsLoopback()
	}
	return false
}

func isDisallowedRemoteIP(addr netip.Addr, allowLoopback bool) bool {
	if !addr.IsValid() {
		return true
	}
	ip := addr.Unmap()
	if ip.IsLoopback() {
		return !allowLoopback
	}
	if ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() || ip.IsMulticast() || !ip.IsGlobalUnicast() {
		return true
	}
	return false
}

func isDisallowedRemoteHost(host string, allowLoopback bool) bool {
	h := normalizeHost(host)
	if h == "" {
		return true
	}
	if h == "localhost" || strings.HasSuffix(h, ".localhost") {
		return !allowLoopback
	}
	if addr, err := netip.ParseAddr(h); err == nil {
		return isDisallowedRemoteIP(addr, allowLoopback)
	}
	return false
}

// AllowedURL 校验市场请求地址仅允许 https:// 或本机回环（localhost / 127.0.0.0/8 / ::1）的 http://。
func AllowedURL(raw string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme == "" || u.Host == "" {
		return nil, fmt.Errorf("market: invalid url %q", raw)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme == "https" {
		return u, nil
	}
	if scheme == "http" && isLoopbackHost(u.Hostname()) {
		return u, nil
	}
	return nil, fmt.Errorf("market: disallowed scheme/host %s://%s", u.Scheme, u.Host)
}

// AllowedURLForBase 按目录来源实施信任域隔离：公网 HTTPS 目录禁止解析、直连或重定向到回环与私有/保留内网地址（防 SSRF）。
func AllowedURLForBase(raw string, allowLoopback bool) (*url.URL, error) {
	u, err := AllowedURL(raw)
	if err != nil {
		return nil, err
	}
	if !allowLoopback && strings.ToLower(u.Scheme) == "http" {
		return nil, fmt.Errorf("market: public catalog cannot target http url %s", u.Host)
	}
	if isDisallowedRemoteHost(u.Hostname(), allowLoopback) {
		return nil, fmt.Errorf("market: disallowed remote host %s", u.Host)
	}
	return u, nil
}

// newSafeHTTPClient 构造带重定向策略与 DNS 解析后 IP 复核的抗 SSRF / DNS Rebinding HTTP 客户端。
func newSafeHTTPClient(allowLoopback bool) *http.Client {
	baseTr, ok := http.DefaultTransport.(*http.Transport)
	var tr *http.Transport
	if ok && baseTr != nil {
		tr = baseTr.Clone()
	} else {
		tr = &http.Transport{}
	}
	dialer := &net.Dialer{
		Timeout:   15 * time.Second,
		KeepAlive: 30 * time.Second,
	}
	tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, fmt.Errorf("market: invalid dial address %q: %w", addr, err)
		}
		if isDisallowedRemoteHost(host, allowLoopback) {
			return nil, fmt.Errorf("market: blocked dial to disallowed host %s", host)
		}
		if ip, err := netip.ParseAddr(normalizeHost(host)); err == nil {
			if isDisallowedRemoteIP(ip, allowLoopback) {
				return nil, fmt.Errorf("market: blocked dial to disallowed ip %s", ip)
			}
			return dialer.DialContext(ctx, network, net.JoinHostPort(ip.Unmap().String(), port))
		}
		ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		if err != nil {
			return nil, err
		}
		if len(ips) == 0 {
			return nil, fmt.Errorf("market: host %s resolved no ip", host)
		}
		var allowed []netip.Addr
		for _, ip := range ips {
			if isDisallowedRemoteIP(ip, allowLoopback) {
				return nil, fmt.Errorf("market: host %s resolved to disallowed ip %s", host, ip)
			}
			allowed = append(allowed, ip.Unmap())
		}
		var lastErr error
		for _, ip := range allowed {
			conn, dialErr := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
			if dialErr == nil {
				return conn, nil
			}
			lastErr = dialErr
		}
		return nil, lastErr
	}
	return &http.Client{
		Transport: tr,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("market: too many redirects")
			}
			_, err := AllowedURLForBase(req.URL.String(), allowLoopback)
			return err
		},
	}
}
