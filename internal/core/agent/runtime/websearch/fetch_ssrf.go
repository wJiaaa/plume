// fetch_ssrf.go 实现 web_fetch 的全链路 SSRF 防护：FQDN 尾点与非标准 IPv4 拦截、私网/元数据/保留段/NAT64 禁段校验，以及防 DNS Rebinding 与代理绕过的安全拨号器。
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

// isPrivateHost 校验目标主机名是否属于本机、私网、非标准 IPv4 或高危保留网段。
func isPrivateHost(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	if strings.HasPrefix(h, "[") && strings.HasSuffix(h, "]") {
		h = h[1 : len(h)-1]
	}
	// 先剥离 FQDN 单尾点，避免 localhost. 绕过；多尾点或空主机名一律视为非法拒绝。
	h = strings.TrimSuffix(h, ".")
	if h == "" || strings.HasSuffix(h, ".") {
		return true
	}
	if h == "localhost" || strings.HasSuffix(h, ".localhost") ||
		h == "localhost.localdomain" || strings.HasSuffix(h, ".localhost.localdomain") ||
		h == "ip6-localhost" || h == "ip6-loopback" ||
		h == "metadata.google.internal" {
		return true
	}
	if addr, err := netip.ParseAddr(h); err == nil {
		return isPrivateAddr(addr)
	}
	// 拒绝 127.1、0x7f000001、2130706433、0177.0.0.1 等非标准 IPv4 写法，防止被 OS 解析器还原为内网 IP。
	return netguard.IsNonStandardNumericIPv4(h)
}

// isPrivateAddr 归一化 IPv4-mapped IPv6 与 zone 后，逐一核验所有本机/私网/多播/元数据/NAT64/保留段。
// web_fetch 默认无条件拦截回环及 198.18.0.0/15；公网域名经 DNS 解析出的 TUN Fake-IP 由拨号器另行按 IsAllowedTUNFakeIP 放行。
func isPrivateAddr(addr netip.Addr) bool {
	addr = addr.Unmap().WithZone("")
	if !addr.IsValid() {
		return true
	}
	if addr.IsLoopback() || addr.IsPrivate() || addr.IsLinkLocalUnicast() ||
		addr.IsLinkLocalMulticast() || addr.IsInterfaceLocalMulticast() ||
		addr.IsMulticast() || addr.IsUnspecified() {
		return true
	}
	return netguard.IsBlockedSSRFPrefix(addr)
}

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
	tr.Proxy = nil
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
		if isPrivateHost(host) {
			return nil, fmt.Errorf("Refused: 不允许访问本机或私网地址 (%s)", redact.Text(host))
		}

		trimmed := strings.TrimSuffix(strings.Trim(strings.TrimSpace(host), "[]"), ".")
		var allowed []netip.Addr
		if literal, perr := netip.ParseAddr(trimmed); perr == nil {
			norm := literal.Unmap().WithZone("")
			if isPrivateAddr(norm) {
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
				if isPrivateAddr(norm) && !netguard.IsAllowedTUNFakeIP(trimmed, norm) {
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
