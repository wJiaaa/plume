// avatar.go 提供带源白名单、非实例源私网 SSRF 阻断、禁重定向与 512 KiB 限流的头像安全抓取能力。
package forge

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

	"plume/internal/infra/netguard"
)

var (
	// ErrAvatarOriginBlocked 表示头像 URL 不在已知头像服务或配置实例源白名单内。
	ErrAvatarOriginBlocked = errors.New("forge: avatar origin blocked")
	// ErrAvatarPrivateIPBlocked 表示非配置实例源的头像主机解析至私网/回环/链路本地地址，已阻断 SSRF。
	ErrAvatarPrivateIPBlocked = errors.New("forge: avatar private network blocked")
)

var allowedKnownAvatarHosts = []string{
	"avatars.githubusercontent.com",
	".githubusercontent.com",
	"github.com",
	"gravatar.com",
	".gravatar.com",
	"gitlab.com",
	"assets.gitlab-static.net",
	"portrait.gitee.com",
	"foruda.gitee.com",
	"gitee.com",
	"gitea.com",
	"codeberg.org",
}

// AvatarFetchOptions 配置头像安全下载器（支持测试注入 Transport 与 DNS 解析器）。
type AvatarFetchOptions struct {
	InstanceBaseURL string
	Transport       http.RoundTripper
	LookupIP        func(ctx context.Context, host string) ([]netip.Addr, error)
}

var blockedExtraPrefixes = []netip.Prefix{
	netip.MustParsePrefix("100.64.0.0/10"),  // CGNAT
	netip.MustParsePrefix("198.18.0.0/15"),  // 基准测试专用段
	netip.MustParsePrefix("240.0.0.0/4"),    // 保留地址与受限广播
	netip.MustParsePrefix("64:ff9b::/96"),   // IPv6 NAT64 well-known
	netip.MustParsePrefix("64:ff9b:1::/48"), // IPv6 NAT64 local-use
	netip.MustParsePrefix("2002::/16"),      // IPv6 6to4
	netip.MustParsePrefix("2001::/32"),      // IPv6 Teredo
}

// ValidateAvatarURL 校验头像地址是否命中配置实例同源或已知公共头像宿主；返回是否属于配置实例同源。
// 严格拒绝内嵌凭据（u.User != nil）与非常规端口（https 仅 443，http 仅同源实例且限 80 或实例显式端口）。
func ValidateAvatarURL(rawURL, instanceBaseURL string) (sameAsInstance bool, parsed *url.URL, err error) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Host == "" || u.User != nil {
		return false, nil, ErrAvatarOriginBlocked
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "https" && scheme != "http" {
		return false, nil, ErrAvatarOriginBlocked
	}
	port := u.Port()
	if inst, ierr := url.Parse(strings.TrimSpace(instanceBaseURL)); ierr == nil && inst.Host != "" {
		if strings.EqualFold(u.Scheme, inst.Scheme) && strings.EqualFold(u.Hostname(), inst.Hostname()) {
			instPort := inst.Port()
			if instPort != "" {
				if port == instPort {
					return true, u, nil
				}
				return false, nil, ErrAvatarOriginBlocked
			}
			if isStandardPortForScheme(scheme, port) {
				return true, u, nil
			}
			return false, nil, ErrAvatarOriginBlocked
		}
	}
	// 非配置实例源只允许 https:// 且仅限默认/443 端口的已知公共头像服务。
	if scheme != "https" || !isStandardPortForScheme(scheme, port) {
		return false, nil, ErrAvatarOriginBlocked
	}
	host := strings.ToLower(u.Hostname())
	for _, pat := range allowedKnownAvatarHosts {
		if strings.HasPrefix(pat, ".") {
			if strings.HasSuffix(host, pat) && len(host) > len(pat) {
				return false, u, nil
			}
		} else if host == pat {
			return false, u, nil
		}
	}
	return false, nil, ErrAvatarOriginBlocked
}

func isStandardPortForScheme(scheme, port string) bool {
	if port == "" {
		return true
	}
	if scheme == "https" {
		return port == "443"
	}
	if scheme == "http" {
		return port == "80"
	}
	return false
}

// FetchAvatarBytes 按安全白名单、防私网 SSRF、禁重定向与 ≤512 KiB 限流下载头像字节；失败时调用方应回退首字头像。
func FetchAvatarBytes(ctx context.Context, rawURL string, opts AvatarFetchOptions) ([]byte, error) {
	sameInstance, u, err := ValidateAvatarURL(rawURL, opts.InstanceBaseURL)
	if err != nil {
		return nil, err
	}

	lookup := opts.LookupIP
	if lookup == nil {
		lookup = defaultLookupIP
	}

	// 非配置实例源：请求前先检查字面 IP 与 DNS 解析结果，并在底层 DialContext 再次锁死已校验 IP 防 DNS Rebinding。
	if !sameInstance {
		host := u.Hostname()
		if ip, parseErr := netip.ParseAddr(host); parseErr == nil {
			if isBlockedPrivateAddr(ip) {
				return nil, ErrAvatarPrivateIPBlocked
			}
		} else {
			addrs, lerr := lookup(ctx, host)
			if lerr != nil || len(addrs) == 0 {
				return nil, ErrAvatarPrivateIPBlocked
			}
			for _, addr := range addrs {
				if isBlockedPrivateAddr(addr) && !netguard.IsAllowedTUNFakeIP(host, addr) {
					return nil, ErrAvatarPrivateIPBlocked
				}
			}
		}
	}

	rt := opts.Transport
	if rt == nil {
		rt = newAvatarTransport(sameInstance, lookup)
	}

	reqCtx, cancel := ensureTimeout(ctx, 12*time.Second)
	defer cancel()
	client := &http.Client{
		Transport: rt,
		Timeout:   12 * time.Second,
		Jar:       nil,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Plume-PullRequests/1.0")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		return nil, fmt.Errorf("%w (HTTP %d)", ErrRedirectBlocked, resp.StatusCode)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("avatar HTTP %d", resp.StatusCode)
	}
	return readAllLimited(resp.Body, MaxAvatarBytes)
}

func newAvatarTransport(sameInstance bool, lookup func(ctx context.Context, host string) ([]netip.Addr, error)) *http.Transport {
	dialer := &net.Dialer{Timeout: 8 * time.Second}
	var proxyFn func(*http.Request) (*url.URL, error)
	if sameInstance {
		proxyFn = http.ProxyFromEnvironment
	}
	// 非同源头像禁用代理直连（Proxy: nil），防止借助系统代理绕过底层 DialContext 的私网/特殊段 IP 阻断。
	return &http.Transport{
		Proxy: proxyFn,
		DialContext: func(dctx context.Context, network, address string) (net.Conn, error) {
			if sameInstance {
				return dialer.DialContext(dctx, network, address)
			}
			host, port, serr := net.SplitHostPort(address)
			if serr != nil {
				return nil, ErrAvatarPrivateIPBlocked
			}
			addrs, lerr := lookup(dctx, host)
			if lerr != nil || len(addrs) == 0 {
				return nil, ErrAvatarPrivateIPBlocked
			}
			for _, addr := range addrs {
				if isBlockedPrivateAddr(addr) && !netguard.IsAllowedTUNFakeIP(host, addr) {
					return nil, ErrAvatarPrivateIPBlocked
				}
			}
			return dialer.DialContext(dctx, network, net.JoinHostPort(addrs[0].String(), port))
		},
		TLSHandshakeTimeout: 8 * time.Second,
	}
}

func defaultLookupIP(ctx context.Context, host string) ([]netip.Addr, error) {
	if ip, err := netip.ParseAddr(host); err == nil {
		return []netip.Addr{ip}, nil
	}
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return nil, err
	}
	return ips, nil
}

func isBlockedPrivateAddr(addr netip.Addr) bool {
	if !addr.IsValid() {
		return true
	}
	a := addr.Unmap()
	if a.IsLoopback() || a.IsPrivate() || a.IsLinkLocalUnicast() || a.IsLinkLocalMulticast() || a.IsMulticast() || a.IsUnspecified() {
		return true
	}
	for _, pfx := range blockedExtraPrefixes {
		if pfx.Contains(a) {
			return true
		}
	}
	if a.Is4() && a.As4()[0] == 0 {
		return true
	}
	return false
}
