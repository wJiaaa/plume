// fakeip.go 精准区分真实私网/回环/元数据 SSRF 与本机活跃 TUN 代理（Clash/Mihomo/Surge/Sing-box 等）的
// RFC 2544 Fake-IP 映射（198.18.0.0/15），做到「字面 IP 与内网域名 100% 拦截、公网域名经 TUN 合法放行」，
// 并提供公共的非标准数字 IPv4 混淆主机名判定入口 IsNonStandardNumericIPv4。
package netguard

import (
	"net"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// FakeIPPrefix 是桌面端 TUN 透明代理（Clash/Mihomo/Surge/Sing-box 等）事实标准的 Fake-IP 映射池（RFC 2544）。
var FakeIPPrefix = netip.MustParsePrefix("198.18.0.0/15")

const tunDetectCacheTTL = 5 * time.Second

var (
	tunCacheMu    sync.Mutex
	tunCacheVal   bool
	tunCacheAt    time.Time
	tunDetectHook atomic.Pointer[func() bool]
)

// SetTUNFakeIPDetectorForTest 替换本机 TUN Fake-IP 探测函数并返回恢复闭包，仅供单元测试使用。
func SetTUNFakeIPDetectorForTest(fn func() bool) func() {
	var prev *func() bool
	if fn == nil {
		prev = tunDetectHook.Swap(nil)
	} else {
		f := fn
		prev = tunDetectHook.Swap(&f)
	}
	return func() {
		tunDetectHook.Store(prev)
	}
}

// HasActiveTUNFakeIP 检测本机当前是否存在已启用且携带 198.18.0.0/15 地址的非回环网络接口（如 utun/Wintun/tun）。
// 结果按 5 秒 TTL 缓存，避免每次出站拨号都扫描网卡列表。
func HasActiveTUNFakeIP() bool {
	if hook := tunDetectHook.Load(); hook != nil && *hook != nil {
		return (*hook)()
	}
	now := time.Now()
	tunCacheMu.Lock()
	if !tunCacheAt.IsZero() && now.Sub(tunCacheAt) < tunDetectCacheTTL {
		v := tunCacheVal
		tunCacheMu.Unlock()
		return v
	}
	tunCacheMu.Unlock()

	detected := detectTUNFakeIPInterface()

	tunCacheMu.Lock()
	tunCacheVal = detected
	tunCacheAt = now
	tunCacheMu.Unlock()
	return detected
}

func detectTUNFakeIPInterface() bool {
	ifaces, err := net.Interfaces()
	if err != nil {
		return false
	}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, aerr := iface.Addrs()
		if aerr != nil {
			continue
		}
		for _, a := range addrs {
			if ipAddr, ok := extractNetIP(a); ok && FakeIPPrefix.Contains(ipAddr.Unmap()) {
				return true
			}
		}
	}
	return false
}

func extractNetIP(a net.Addr) (netip.Addr, bool) {
	switch v := a.(type) {
	case *net.IPNet:
		return netip.AddrFromSlice(v.IP)
	case *net.IPAddr:
		return netip.AddrFromSlice(v.IP)
	default:
		return netip.Addr{}, false
	}
}

// IsFakeIPAddr 判断归一化后的地址是否落在 198.18.0.0/15 Fake-IP 网段。
func IsFakeIPAddr(addr netip.Addr) bool {
	if !addr.IsValid() {
		return false
	}
	return FakeIPPrefix.Contains(addr.Unmap().WithZone(""))
}

// IsPublicDomainForFakeIP 判断 host 是否为合法的公网 FQDN 域名：
// 严格拒绝字面 IP、非标准数字 IP（127.1 / 0x7f000001 / 2130706433）、单标签主机名以及本机/内网/云元数据后缀。
func IsPublicDomainForFakeIP(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	if strings.HasPrefix(h, "[") && strings.HasSuffix(h, "]") {
		h = h[1 : len(h)-1]
	}
	h = strings.TrimSuffix(h, ".")
	if h == "" || strings.HasSuffix(h, ".") || !strings.Contains(h, ".") {
		return false
	}
	if _, err := netip.ParseAddr(h); err == nil {
		return false
	}
	if IsNonStandardNumericIPv4(h) {
		return false
	}
	switch h {
	case "localhost", "localhost.localdomain", "ip6-localhost", "ip6-loopback",
		"metadata.google.internal", "metadata.goog", "metadata.azure.internal", "instance-data":
		return false
	}
	for _, suffix := range []string{
		".localhost",
		".localhost.localdomain",
		".local",
		".internal",
		".lan",
		".home.arpa",
		".localdomain",
	} {
		if strings.HasSuffix(h, suffix) {
			return false
		}
	}
	return true
}

// IsAllowedTUNFakeIP 判断 DNS 解析得到的 addr 是否属于合法的本机 TUN Fake-IP 映射。
// 必须同时满足：本机检测到活跃 TUN 198.18.0.0/15 接口、目标为合法公网域名、且解析地址落在 198.18.0.0/15。
// 字面 IP 直连（例如 http://198.18.4.210）永远返回 false。
func IsAllowedTUNFakeIP(host string, addr netip.Addr) bool {
	if !IsFakeIPAddr(addr) {
		return false
	}
	if !IsPublicDomainForFakeIP(host) {
		return false
	}
	return HasActiveTUNFakeIP()
}

// IsNonStandardNumericIPv4 判断已归一化的裸主机名（不含前后空白、方括号或尾点）是否属于
// inet_aton 风格的 1~4 段非标准数字/八进制/十六进制 IPv4 混淆写法
// （如 127.1、127.0.1、0x7f000001、0x7f.0.0.1、2130706433、0177.0.0.1），
// 防止被操作系统解析器还原为本机或内网 IP 绕过 SSRF 校验。
//
// 可被 netip.ParseAddr 解析的标准点分十进制 IPv4 或 IPv6 字面量返回 false；
// 常规公网域名（含数字子域如 123.example.com）返回 false。
func IsNonStandardNumericIPv4(host string) bool {
	if _, err := netip.ParseAddr(host); err == nil {
		return false
	}
	parts := strings.Split(host, ".")
	if len(parts) < 1 || len(parts) > 4 {
		return false
	}
	for _, p := range parts {
		if !isNumericPart(p) {
			return false
		}
	}
	return true
}

func isNumericPart(part string) bool {
	if part == "" {
		return false
	}
	if strings.HasPrefix(part, "0x") || strings.HasPrefix(part, "0X") {
		hexPart := part[2:]
		if hexPart == "" {
			return false
		}
		for i := 0; i < len(hexPart); i++ {
			c := hexPart[i]
			if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
				return false
			}
		}
		return true
	}
	for i := 0; i < len(part); i++ {
		if part[i] < '0' || part[i] > '9' {
			return false
		}
	}
	return true
}
