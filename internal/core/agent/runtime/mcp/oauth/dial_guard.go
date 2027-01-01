// dial_guard.go 实现 OAuth 出站 HTTP 请求的防域名 SSRF 与防 DNS Rebinding 安全拨号器，
// 强制禁用代理并先解析校验目标全量 IP，再直拨已验证字面 IP（保留原主机名作为 TLS SNI）。
package oauth

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"plume/internal/infra/netguard"
	"plume/internal/infra/redact"
)

type ipLookupFunc func(ctx context.Context, network, host string) ([]net.IP, error)
type rawDialFunc func(ctx context.Context, network, address string) (net.Conn, error)

type safeRoundTripper struct {
	tr            *http.Transport
	rawDial       rawDialFunc
	allowLoopback bool
}

// RoundTrip 实现 http.RoundTripper，经受 SSRF 拨号守卫保护的底层传输发起 OAuth HTTP 请求。
func (s *safeRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	return s.tr.RoundTrip(req)
}

// CloseIdleConnections 透传释放底层连接池空闲连接。
func (s *safeRoundTripper) CloseIdleConnections() {
	s.tr.CloseIdleConnections()
}

func cloneDefaultHTTPTransport() *http.Transport {
	if def, ok := http.DefaultTransport.(*http.Transport); ok && def != nil {
		return def.Clone()
	}
	return &http.Transport{
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          100,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	}
}

// wrapSafeTransport 在默认 Transport 或 *http.Transport 上克隆并强制 Proxy: nil 与安全 DialContext；
// 若调用方或测试传入自定义非 *http.Transport RoundTripper，则尊重并原样保留。
func wrapSafeTransport(orig http.RoundTripper, allowLoopback bool) http.RoundTripper {
	if srt, ok := orig.(*safeRoundTripper); ok && srt != nil {
		if srt.allowLoopback == allowLoopback {
			return srt
		}
		cloned := srt.tr.Clone()
		cloned.Proxy = nil
		// HTTPS 会优先使用 DialTLSContext（以及已弃用 Dial/DialTLS），必须一并清空以封堵绕过 DialContext 的 SSRF 旁路。
		cloned.Dial, cloned.DialTLS, cloned.DialTLSContext = nil, nil, nil
		cloned.DialContext = oauthSafeDialContext(allowLoopback, srt.rawDial)
		return &safeRoundTripper{
			tr:            cloned,
			rawDial:       srt.rawDial,
			allowLoopback: allowLoopback,
		}
	}

	var baseTr *http.Transport
	var rawDial rawDialFunc
	switch t := orig.(type) {
	case nil:
		baseTr = cloneDefaultHTTPTransport()
	case *http.Transport:
		if t == nil {
			baseTr = cloneDefaultHTTPTransport()
		} else {
			baseTr = t.Clone()
			// 若调用方传入自定义 DialContext（且非标准库默认 Transport），仅作为已校验字面 IP 的底层拨号器复用。
			if t != http.DefaultTransport && t.DialContext != nil {
				rawDial = t.DialContext
			}
		}
	default:
		// 尊重测试传入的自定义 RoundTripper（如内存 mock / roundTripFunc）。
		return orig
	}

	baseTr.Proxy = nil
	// HTTPS 会优先使用 DialTLSContext（以及已弃用 Dial/DialTLS），必须一并清空以封堵绕过 DialContext 的 SSRF 旁路。
	baseTr.Dial, baseTr.DialTLS, baseTr.DialTLSContext = nil, nil, nil
	baseTr.DialContext = oauthSafeDialContext(allowLoopback, rawDial)
	return &safeRoundTripper{
		tr:            baseTr,
		rawDial:       rawDial,
		allowLoopback: allowLoopback,
	}
}

func oauthSafeDialContext(allowLoopback bool, rawDial rawDialFunc) func(ctx context.Context, network, address string) (net.Conn, error) {
	if !allowLoopback && rawDial == nil {
		// 非回环调试场景且无自定义底层拨号器时，直接复用 netguard 安全拨号实现。
		return netguard.NewClient(netguard.Options{
			AllowHTTP:         false,
			AllowLoopback:     false,
			AllowTunnelFakeIP: true,
		}).Transport.(*http.Transport).DialContext
	}
	return newSafeDialContext(allowLoopback, nil, rawDial)
}

// newSafeDialContext 解析目标主机全部 IP 并逐一校验后直拨字面 IP，彻底阻断域名 SSRF 与 DNS Rebinding。
// http.Transport 对 HTTPS 会基于原请求 Hostname 执行 TLS 握手与 SNI，不在拨号层二次解析。
func newSafeDialContext(allowLoopback bool, lookup ipLookupFunc, dial rawDialFunc) func(ctx context.Context, network, address string) (net.Conn, error) {
	if lookup == nil {
		lookup = net.DefaultResolver.LookupIP
	}
	if dial == nil {
		d := &net.Dialer{
			Timeout:   30 * time.Second,
			KeepAlive: 30 * time.Second,
		}
		dial = d.DialContext
	}
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, fmt.Errorf("mcp oauth: refused invalid dial address (%s)", redact.Text(address))
		}
		rawHost := strings.ToLower(strings.TrimSpace(host))
		if strings.HasPrefix(rawHost, "[") && strings.HasSuffix(rawHost, "]") {
			rawHost = rawHost[1 : len(rawHost)-1]
		}
		trimmed := strings.TrimSuffix(rawHost, ".")
		if trimmed == "" || strings.HasSuffix(trimmed, ".") {
			return nil, fmt.Errorf("mcp oauth: refused invalid host (%s)", redact.Text(host))
		}
		// 仅允许显式本机调试主机名（127.0.0.1 / ::1 / localhost）放行回环，
		// 严格禁止外部域名（如 127.0.0.1.nip.io）或非规范写法解析到回环地址。
		allowHostLoopback := allowLoopback && isLoopbackDebugHost(rawHost)
		if err := netguard.ValidateHost(host, allowHostLoopback); err != nil {
			return nil, fmt.Errorf("mcp oauth: refused blocked host (%s): %w", redact.Text(host), err)
		}

		var allowed []netip.Addr
		if literal, perr := netip.ParseAddr(trimmed); perr == nil {
			norm := literal.Unmap().WithZone("")
			if cerr := checkDialAddr(norm, allowHostLoopback, host, false); cerr != nil {
				return nil, cerr
			}
			allowed = []netip.Addr{norm}
		} else {
			ips, lerr := lookup(ctx, "ip", trimmed)
			if lerr != nil {
				return nil, lerr
			}
			if len(ips) == 0 {
				return nil, fmt.Errorf("mcp oauth: failed to resolve host (%s)", redact.Text(host))
			}
			allowed = make([]netip.Addr, 0, len(ips))
			for _, ip := range ips {
				addr, ok := netip.AddrFromSlice(ip)
				if !ok {
					return nil, fmt.Errorf("mcp oauth: resolved invalid address for host (%s)", redact.Text(host))
				}
				norm := addr.Unmap().WithZone("")
				if cerr := checkDialAddr(norm, allowHostLoopback, host, true); cerr != nil {
					return nil, cerr
				}
				allowed = append(allowed, norm)
			}
		}

		var lastErr error
		for _, ip := range allowed {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			conn, derr := dial(ctx, network, net.JoinHostPort(ip.String(), port))
			if derr == nil {
				return conn, nil
			}
			lastErr = derr
		}
		if lastErr == nil {
			lastErr = errors.New("mcp oauth: dial failed")
		}
		return nil, lastErr
	}
}

func checkDialAddr(norm netip.Addr, allowHostLoopback bool, origHost string, fromDNS bool) error {
	if !norm.IsValid() {
		return fmt.Errorf("mcp oauth: refused invalid IP for host (%s)", redact.Text(origHost))
	}
	if norm.IsLoopback() {
		if allowHostLoopback {
			return nil
		}
		return fmt.Errorf("mcp oauth: refused loopback IP for host (%s)", redact.Text(origHost))
	}
	if netguard.ValidateIP(norm, false) != nil && !(fromDNS && netguard.IsAllowedTUNFakeIP(origHost, norm)) {
		return fmt.Errorf("mcp oauth: refused private or reserved IP for host (%s)", redact.Text(origHost))
	}
	return nil
}
