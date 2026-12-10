package netguard

import (
	"net/netip"
	"testing"
)

func TestIsPublicDomainForFakeIP(t *testing.T) {
	allowed := []string{
		"arxiv.org",
		"news.google.com",
		"www.bing.com.",
		"API.Open-Meteo.com",
	}
	for _, h := range allowed {
		if !IsPublicDomainForFakeIP(h) {
			t.Errorf("expected public domain %q to be allowed", h)
		}
	}

	blocked := []string{
		"",
		"localhost",
		"sub.localhost",
		"myhost",
		"printer.local",
		"service.internal",
		"router.lan",
		"nas.home.arpa",
		"metadata.google.internal",
		"metadata.goog",
		"198.18.4.210",
		"127.0.0.1",
		"127.1",
		"0x7f000001",
		"2130706433",
		"0177.0.0.1",
		"[::1]",
		"example.com..",
	}
	for _, h := range blocked {
		if IsPublicDomainForFakeIP(h) {
			t.Errorf("expected host %q to be rejected for Fake-IP", h)
		}
	}
}

func TestIsAllowedTUNFakeIP(t *testing.T) {
	fakeIP := netip.MustParseAddr("198.18.4.210")
	loopback := netip.MustParseAddr("127.0.0.1")
	privIP := netip.MustParseAddr("10.0.0.5")
	metaIP := netip.MustParseAddr("169.254.169.254")
	mappedFake := netip.MustParseAddr("::ffff:198.18.4.210")

	// 未检测到活跃 TUN 接口时：即使公网域名解析出 198.18.x.x 也必须拒绝。
	restoreOff := SetTUNFakeIPDetectorForTest(func() bool { return false })
	if IsAllowedTUNFakeIP("arxiv.org", fakeIP) {
		restoreOff()
		t.Fatal("must reject 198.18.0.0/15 when no active TUN Fake-IP interface exists")
	}
	restoreOff()

	// 检测到活跃 TUN 接口时：仅放行合法公网域名解析出的 198.18.0.0/15；字面 IP 与真实私网/回环/元数据仍全部拒绝。
	restoreOn := SetTUNFakeIPDetectorForTest(func() bool { return true })
	defer restoreOn()

	if !IsAllowedTUNFakeIP("arxiv.org", fakeIP) {
		t.Fatal("expected public domain arxiv.org -> 198.18.4.210 to be allowed with active TUN")
	}
	if !IsAllowedTUNFakeIP("news.google.com", mappedFake) {
		t.Fatal("expected IPv4-mapped Fake-IP for public domain to be allowed with active TUN")
	}
	if IsAllowedTUNFakeIP("198.18.4.210", fakeIP) {
		t.Fatal("literal 198.18.4.210 must NEVER be allowed")
	}
	if IsAllowedTUNFakeIP("router.local", fakeIP) {
		t.Fatal(".local host must NEVER be allowed")
	}
	if IsAllowedTUNFakeIP("metadata.google.internal", fakeIP) {
		t.Fatal("metadata host must NEVER be allowed")
	}
	for _, bad := range []netip.Addr{loopback, privIP, metaIP} {
		if IsAllowedTUNFakeIP("arxiv.org", bad) {
			t.Fatalf("real private/loopback/metadata IP %s must NEVER be allowed", bad)
		}
	}
}

func TestIsNonStandardNumericIPv4(t *testing.T) {
	obfuscated := []string{
		"127.1",
		"127.0.1",
		"0x7f000001",
		"0X7F000001",
		"0x7f.0.0.1",
		"2130706433",
		"0177.0.0.1",
		"0177.0000.0000.0001",
		"0",
		"999.999.999.999",
	}
	for _, host := range obfuscated {
		if !IsNonStandardNumericIPv4(host) {
			t.Errorf("IsNonStandardNumericIPv4(%q) = false, want true", host)
		}
	}

	notObfuscated := []string{
		"",
		"127.0.0.1",
		"1.1.1.1",
		"93.184.216.34",
		"::1",
		"example.com",
		"123.example.com",
		"0x",
		"0xgg",
		"1.2.3.4.5",
		"1.2..4",
		"127.1.",
		"a.b.c.d",
	}
	for _, host := range notObfuscated {
		if IsNonStandardNumericIPv4(host) {
			t.Errorf("IsNonStandardNumericIPv4(%q) = true, want false", host)
		}
	}
}
