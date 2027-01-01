// fetch_ssrf.go 实现 web_fetch 的抗 SSRF 安全传输，完全复用 infra/netguard 拨号器，
// 仅保留 web_fetch 约定的 "Refused:" 错误前缀与脱敏语义。
package websearch

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"

	"plume/internal/infra/netguard"
	"plume/internal/infra/redact"
)

func websearchGuardOptions() netguard.Options {
	return netguard.Options{
		AllowHTTP:         true,
		AllowLoopback:     false,
		AllowTunnelFakeIP: true,
	}
}

// newSafeTransport 基于 L0 netguard 构造禁用代理、TLS 1.2+ 与抗 DNS Rebinding 拨号的安全 Transport。
func newSafeTransport() *http.Transport {
	tr := netguard.NewClient(websearchGuardOptions()).Transport.(*http.Transport)
	tr.Proxy = nil
	// HTTPS 会优先用 DialTLSContext，留着就等于没换；已弃用的 Dial 和 DialTLS 同理。
	tr.Dial, tr.DialTLS, tr.DialTLSContext = nil, nil, nil
	tr.DialContext = wrapNetguardRefusedDial(tr.DialContext)
	return tr
}

var errUnsafeTransport = errors.New("Refused: 自定义的 HTTP 客户端没法换上安全拨号，不能用来抓网页")

// withSafeDial 就地关掉 tr 的代理并换成由 netguard 驱动的安全拨号，返回 tr 本身。
func withSafeDial(tr *http.Transport) *http.Transport {
	tr.Proxy = nil
	// HTTPS 会优先用 DialTLSContext，留着就等于没换；已弃用的 Dial 和 DialTLS 同理。
	tr.Dial, tr.DialTLS, tr.DialTLSContext = nil, nil, nil
	baseDial := netguard.NewClient(websearchGuardOptions()).Transport.(*http.Transport).DialContext
	tr.DialContext = wrapNetguardRefusedDial(baseDial)
	return tr
}

func wrapNetguardRefusedDial(baseDial func(ctx context.Context, network, address string) (net.Conn, error)) func(ctx context.Context, network, address string) (net.Conn, error) {
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		conn, err := baseDial(ctx, network, address)
		if err != nil && strings.HasPrefix(err.Error(), "netguard: ") {
			return nil, fmt.Errorf("Refused: %s", redact.Text(strings.TrimPrefix(err.Error(), "netguard: ")))
		}
		return conn, err
	}
}
