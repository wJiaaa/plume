// fetch_ssrf.go 实现 web_fetch 的抗 SSRF 安全传输与防 DNS Rebinding 拨号器：
// 复用 infra/netguard 共享主机/IP 校验，保留 web_fetch 的 "Refused:" 错误前缀与活跃 TUN Fake-IP 放行策略。
package websearch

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

// newSafeTransport 克隆默认 Transport，禁用环境代理（防代理绕过 SSRF）并注入防 DNS Rebinding 的安全 DialContext。
func newSafeTransport() *http.Transport {
	var tr *http.Transport
	if def, ok := http.DefaultTransport.(*http.Transport); ok && def != nil {
		tr = def.Clone()
	} else {
		tr = &http.Transport{
			ForceAttemptHTTP2:     true,
			MaxIdleConns:          100,
			IdleConnTimeout:       90 * time.Second,
			TLSHandshakeTimeout:   10 * time.Second,
			ExpectContinueTimeout: 1 * time.Second,
		}
	}
	return withSafeDial(tr)
}

var errUnsafeTransport = errors.New("Refused: 自定义的 HTTP 客户端没法换上安全拨号，不能用来抓网页")

// withSafeDial 就地关掉 tr 的代理并换成安全拨号，返回 tr 本身。
func withSafeDial(tr *http.Transport) *http.Transport {
	tr.Proxy = nil
	// HTTPS 会优先用 DialTLSContext，留着就等于没换；已弃用的 Dial 和 DialTLS 同理。
	tr.Dial, tr.DialTLS, tr.DialTLSContext = nil, nil, nil
	tr.DialContext = newSafeDialContext(nil, nil)
	return tr
}

// newSafeDialContext 返回解析并逐一校验全部 IP 后直拨字面 IP 的 DialContext，彻底阻断 DNS Rebinding。
func newSafeDialContext(lookup ipLookupFunc, dial rawDialFunc) func(ctx context.Context, network, address string) (net.Conn, error) {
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
			return nil, fmt.Errorf("Refused: 非法连接地址 (%s)", redact.Text(address))
		}
		if netguard.ValidateHost(host, false) != nil {
			return nil, fmt.Errorf("Refused: 不允许访问本机或私网地址 (%s)", redact.Text(host))
		}

		trimmed := strings.TrimSuffix(strings.Trim(strings.TrimSpace(host), "[]"), ".")
		var allowed []netip.Addr
		if literal, perr := netip.ParseAddr(trimmed); perr == nil {
			norm := literal.Unmap().WithZone("")
			if netguard.ValidateIP(norm, false) != nil {
				return nil, fmt.Errorf("Refused: 不允许访问本机或私网地址 (%s)", redact.Text(host))
			}
			allowed = []netip.Addr{norm}
		} else {
			ips, lerr := lookup(ctx, "ip", trimmed)
			if lerr != nil {
				return nil, lerr
			}
			if len(ips) == 0 {
				return nil, fmt.Errorf("Refused: 无法解析目标主机 (%s)", redact.Text(host))
			}
			allowed = make([]netip.Addr, 0, len(ips))
			for _, ip := range ips {
				addr, ok := netip.AddrFromSlice(ip)
				if !ok {
					return nil, fmt.Errorf("Refused: 目标主机解析出非法地址 (%s)", redact.Text(host))
				}
				norm := addr.Unmap().WithZone("")
				if netguard.ValidateIP(norm, false) != nil && !netguard.IsAllowedTUNFakeIP(trimmed, norm) {
					return nil, fmt.Errorf("Refused: 不允许访问本机或私网地址 (%s)", redact.Text(host))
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
			lastErr = errors.New("dial failed")
		}
		return nil, lastErr
	}
}
