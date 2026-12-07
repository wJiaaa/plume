// Package netguard 提供全仓统一的 L0 抗 SSRF 与 DNS Rebinding HTTP 客户端及 URL/IP 校验器。
// 仅依赖 Go 标准库，零业务与 GUI 依赖，默认禁用环境代理并强制 TLS 1.2+。
//
// netguard.go 定义 Options、NewClient、ValidateURL、ValidateIP 与安全拨号/重定向策略。
package netguard

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"
)

const (
	defaultMaxRedirects          = 5
	defaultDialTimeout           = 15 * time.Second
	defaultKeepAlive             = 30 * time.Second
	defaultTLSHandshakeTimeout   = 15 * time.Second
	defaultResponseHeaderTimeout = 30 * time.Second
	defaultIdleConnTimeout       = 30 * time.Second
)

// tunnelFakeIPPrefix 为 RFC 2544 基准测试网段，常见于本机 TUN 代理（Clash/Mihomo/Surge）Fake-IP 虚拟地址池。
var tunnelFakeIPPrefix = netip.MustParsePrefix("198.18.0.0/15")

// blockedPrefixes 覆盖全部保留、私有、CGNAT（含云元数据）、链路本地、组播、文档与 NAT64 非公网网段。
var blockedPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("10.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("169.254.0.0/16"),
	netip.MustParsePrefix("172.16.0.0/12"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("192.168.0.0/16"),
	tunnelFakeIPPrefix,
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("224.0.0.0/4"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("::/128"),
	netip.MustParsePrefix("100::/64"),
	netip.MustParsePrefix("2001:db8::/32"),
	netip.MustParsePrefix("64:ff9b::/96"),
	netip.MustParsePrefix("64:ff9b:1::/48"),
	netip.MustParsePrefix("fc00::/7"),
	netip.MustParsePrefix("fe80::/10"),
	netip.MustParsePrefix("fec0::/10"),
	netip.MustParsePrefix("ff00::/8"),
}

// Options 配置统一抗 SSRF / DNS Rebinding HTTP 客户端的超时、重定向、协议、回环、TUN Fake-IP 与主机白名单策略。
type Options struct {
	Timeout       time.Duration
	MaxRedirects  int
	AllowHTTP     bool
	AllowLoopback bool
	// AllowTunnelFakeIP 仅允许已通过域名校验的主机经系统 DNS 解析为 198.18.0.0/15（本机 TUN 代理 Fake-IP）时拨号；
	// 绝不放行 URL 字面 IP 或任何回环/私网/链路本地/云元数据网段，仅限强 TLS + 哈希校验的官方固定制品下载开启。
	AllowTunnelFakeIP bool
	HostValidator     func(host string) error
}

// NewClient 构造禁用环境代理、强制 TLS 1.2+、解析后逐 IP 复检直连（抗 DNS Rebinding）
// 并在重定向每跳执行 URL/主机复检与跨源凭据剥离的安全 HTTP 客户端。
func NewClient(opts Options) *http.Client {
	maxRedirects := opts.MaxRedirects
	if maxRedirects <= 0 {
		maxRedirects = defaultMaxRedirects
	}
	dialTimeout := defaultDialTimeout
	if opts.Timeout > 0 && opts.Timeout < dialTimeout {
		dialTimeout = opts.Timeout
	}
	respHeaderTimeout := defaultResponseHeaderTimeout
	if opts.Timeout > respHeaderTimeout {
		respHeaderTimeout = opts.Timeout
	}
	dialer := &net.Dialer{
		Timeout:   dialTimeout,
		KeepAlive: defaultKeepAlive,
	}
	tr := &http.Transport{
		Proxy:                 nil, // 显式禁用环境代理，避免 HTTP_PROXY/HTTPS_PROXY 绕过抗 SSRF 拨号器
		ForceAttemptHTTP2:     true,
		TLSHandshakeTimeout:   defaultTLSHandshakeTimeout,
		ResponseHeaderTimeout: respHeaderTimeout,
		IdleConnTimeout:       defaultIdleConnTimeout,
		TLSClientConfig:       &tls.Config{MinVersion: tls.VersionTLS12},
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			return safeDialContext(ctx, dialer, network, addr, opts)
		},
	}
	return &http.Client{
		Transport: tr,
		Timeout:   opts.Timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= maxRedirects {
				return fmt.Errorf("netguard: too many redirects (max %d)", maxRedirects)
			}
			if _, err := ValidateURL(req.URL.String(), opts.AllowHTTP, opts.AllowLoopback); err != nil {
				return err
			}
			if opts.HostValidator != nil {
				if err := opts.HostValidator(req.URL.Hostname()); err != nil {
					return err
				}
			}
			if len(via) > 0 && (!sameOrigin(via[0].URL, req.URL) || !sameOrigin(via[len(via)-1].URL, req.URL)) {
				req.Header.Del("Authorization")
				req.Header.Del("Proxy-Authorization")
				req.Header.Del("Cookie")
			}
			return nil
		},
	}
}

// ValidateURL 校验远端请求 URL 的控制字符、userinfo、协议白名单以及目标主机/IP 的 SSRF 安全边界。
func ValidateURL(raw string, allowHTTP, allowLoopback bool) (*url.URL, error) {
	if hasControlChar(raw) {
		return nil, errors.New("netguard: URL contains control characters")
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, errors.New("netguard: URL is empty")
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Scheme == "" || u.Host == "" || u.Hostname() == "" {
		return nil, fmt.Errorf("netguard: invalid URL %q", raw)
	}
	if u.User != nil {
		return nil, errors.New("netguard: URL must not contain userinfo")
	}
	switch strings.ToLower(u.Scheme) {
	case "https":
	case "http":
		if !allowHTTP {
			return nil, fmt.Errorf("netguard: disallowed URL scheme %q (https required)", u.Scheme)
		}
	default:
		return nil, fmt.Errorf("netguard: disallowed URL scheme %q", u.Scheme)
	}
	if err := validateHost(u.Hostname(), allowLoopback); err != nil {
		return nil, err
	}
	return u, nil
}

// ValidateIP 校验 IP 地址属于可公开路由单播地址；自动解包 IPv4-mapped IPv6，
// 拒绝任何携带非空 Zone 的地址，仅在 allowLoopback 为 true 时放行 127.0.0.0/8 与 ::1/128。
func ValidateIP(ip netip.Addr, allowLoopback bool) error {
	if !ip.IsValid() {
		return errors.New("netguard: invalid IP address")
	}
	if ip.Zone() != "" {
		return fmt.Errorf("netguard: blocked SSRF IP with zone %q", ip.String())
	}
	u := ip.Unmap()
	if u.IsLoopback() {
		if allowLoopback {
			return nil
		}
		return fmt.Errorf("netguard: blocked SSRF loopback IP %s", u)
	}
	if u.IsPrivate() || u.IsLinkLocalUnicast() || u.IsLinkLocalMulticast() ||
		u.IsInterfaceLocalMulticast() || u.IsMulticast() || u.IsUnspecified() || !u.IsGlobalUnicast() {
		return fmt.Errorf("netguard: blocked SSRF non-public IP %s", u)
	}
	for _, pfx := range blockedPrefixes {
		if pfx.Contains(u) {
			return fmt.Errorf("netguard: blocked SSRF reserved IP %s", u)
		}
	}
	return nil
}

func validateDialIP(ip netip.Addr, opts Options, fromHostname bool) error {
	err := ValidateIP(ip, opts.AllowLoopback)
	if err == nil {
		return nil
	}
	if fromHostname && opts.AllowTunnelFakeIP && ip.IsValid() && ip.Zone() == "" && tunnelFakeIPPrefix.Contains(ip.Unmap()) {
		return nil
	}
	return err
}

func safeDialContext(ctx context.Context, dialer *net.Dialer, network, addr string, opts Options) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, fmt.Errorf("netguard: invalid dial address %q: %w", addr, err)
	}
	if err := validateHost(host, opts.AllowLoopback); err != nil {
		return nil, err
	}
	if opts.HostValidator != nil {
		if err := opts.HostValidator(host); err != nil {
			return nil, err
		}
	}
	norm := normalizeHost(host)
	if ip, err := netip.ParseAddr(norm); err == nil {
		if err := validateDialIP(ip, opts, false); err != nil {
			return nil, err
		}
		return dialer.DialContext(ctx, network, net.JoinHostPort(ip.Unmap().String(), port))
	}
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", norm)
	if err != nil {
		return nil, err
	}
	if len(ips) == 0 {
		return nil, fmt.Errorf("netguard: host %q resolved no IP", host)
	}
	allowed := make([]netip.Addr, 0, len(ips))
	for _, ip := range ips {
		if err := validateDialIP(ip, opts, true); err != nil {
			return nil, fmt.Errorf("netguard: host %q resolved to disallowed IP: %w", host, err)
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

func validateHost(host string, allowLoopback bool) error {
	if hasControlChar(host) {
		return fmt.Errorf("netguard: host %q contains control characters", host)
	}
	h := normalizeHost(host)
	if h == "" {
		return errors.New("netguard: empty host")
	}
	if h == "localhost" || strings.HasSuffix(h, ".localhost") {
		if allowLoopback {
			return nil
		}
		return fmt.Errorf("netguard: blocked SSRF host %q", host)
	}
	if h == "local" || strings.HasSuffix(h, ".local") || h == "internal" || strings.HasSuffix(h, ".internal") {
		return fmt.Errorf("netguard: blocked SSRF host %q", host)
	}
	if addr, err := netip.ParseAddr(h); err == nil {
		return ValidateIP(addr, allowLoopback)
	}
	if strings.ContainsRune(h, '%') {
		return fmt.Errorf("netguard: blocked SSRF host %q", host)
	}
	return nil
}

func normalizeHost(host string) string {
	h := strings.ToLower(strings.TrimSpace(host))
	h = strings.TrimPrefix(h, "[")
	h = strings.TrimSuffix(h, "]")
	return strings.TrimRight(h, ".")
}

func hasControlChar(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] == 0x7f {
			return true
		}
	}
	return false
}

func sameOrigin(a, b *url.URL) bool {
	if a == nil || b == nil {
		return false
	}
	schemeA, schemeB := strings.ToLower(a.Scheme), strings.ToLower(b.Scheme)
	return schemeA == schemeB &&
		normalizeHost(a.Hostname()) == normalizeHost(b.Hostname()) &&
		effectivePort(schemeA, a.Port()) == effectivePort(schemeB, b.Port())
}

func effectivePort(scheme, port string) string {
	if port != "" {
		return port
	}
	switch scheme {
	case "https":
		return "443"
	case "http":
		return "80"
	default:
		return ""
	}
}
