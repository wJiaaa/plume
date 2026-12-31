package websearch

import (
	"context"
	"errors"
	"net"
	"strings"
	"sync/atomic"
	"testing"

	"plume/internal/infra/netguard"
)

// TestWebsearchSSRFSharedGuardContractAndLocalPolicies 验证 E16 迁移至 infra/netguard 后：
// 1. 非标准数字 IPv4 混淆与高危禁段（含 100.64/10、198.18/15、64:ff9b::/96、2002::/16、::/96、fec0::/10）在入口全部拦截；
// 2. 公网域名与公网 IP 正常放行；
// 3. websearch 独立的回环无条件拦截、错误脱敏与活跃 TUN Fake-IP 按域名放行策略完全保持不变。
func TestWebsearchSSRFSharedGuardContractAndLocalPolicies(t *testing.T) {
	blockedURLs := []string{
		"http://127.1/",
		"http://0x7f000001/",
		"http://2130706433/",
		"http://0177.0.0.1/",
		"http://100.64.0.1/",
		"http://198.18.0.1/",
		"http://[64:ff9b::1]/",
		"http://[2001:10::1]/",
		"http://[2001:20::1]/",
		"http://[2002:7f00:1::1]/",
		"http://[::7f00:1]/",
		"http://[fec0::1]/",
		"http://[::1]/",
		"http://127.0.0.1/",
		"http://metadata.google.internal/",
		"http://metadata.goog/",
		"http://instance-data/",
		"http://metadata.azure.internal/",
		"http://localhost.localdomain/",
		"http://sub.localhost.localdomain/",
		"http://ip6-localhost/",
		"http://ip6-loopback/",
		"http://router.local/",
		"http://service.internal/",
		"http://example.com../",
	}
	for _, raw := range blockedURLs {
		if _, err := ValidateFetchURL(raw, true); err == nil {
			t.Errorf("ValidateFetchURL(%q, true) expected SSRF block, got nil", raw)
		} else if !strings.Contains(err.Error(), "Refused:") {
			t.Errorf("ValidateFetchURL(%q, true) expected Refused prefix, got %v", raw, err)
		}
	}

	allowedURLs := []string{
		"https://example.com/",
		"https://docs.golang.org/pkg/net/",
		"https://123.example.com/v1",
		"https://1.1.1.1/",
		"https://93.184.216.34/",
		"https://[2606:4700:4700::1111]/",
	}
	for _, raw := range allowedURLs {
		if _, err := ValidateFetchURL(raw, true); err != nil {
			t.Errorf("ValidateFetchURL(%q, true) unexpected error: %v", raw, err)
		}
	}

	// 验证拨号器：回环与高危保留段解析结果全部拒绝且零拨号；错误消息脱敏；仅公网域名在活跃 TUN 下放行 198.18.0.1。
	var dialCount atomic.Int32
	fakeDial := func(_ context.Context, _ string, _ string) (net.Conn, error) {
		dialCount.Add(1)
		c1, c2 := net.Pipe()
		_ = c2.Close()
		return c1, nil
	}
	lookup := func(_ context.Context, _, host string) ([]net.IP, error) {
		switch host {
		case "cgnat.example":
			return []net.IP{net.ParseIP("100.64.0.1")}, nil
		case "nat64.example":
			return []net.IP{net.ParseIP("64:ff9b::1")}, nil
		case "loopv6.example":
			return []net.IP{net.ParseIP("::1")}, nil
		case "sixtofour.example":
			return []net.IP{net.ParseIP("2002:7f00:1::1")}, nil
		case "sitelocal.example":
			return []net.IP{net.ParseIP("fec0::1")}, nil
		case "fakeip.example":
			return []net.IP{net.ParseIP("198.18.0.1")}, nil
		default:
			return nil, errors.New("unexpected host")
		}
	}
	safeDial := newSafeDialContext(lookup, fakeDial)

	restoreOn := netguard.SetTUNFakeIPDetectorForTest(func() bool { return true })
	defer restoreOn()

	for _, target := range []string{
		"cgnat.example:443",
		"nat64.example:443",
		"loopv6.example:443",
		"sixtofour.example:443",
		"sitelocal.example:443",
		"198.18.0.1:443",
		"[::1]:443",
		"0x7f000001:443",
		"2130706433:443",
		"0177.0.0.1:443",
		"127.1:443",
		"metadata.goog:443",
		"instance-data:443",
		"localhost.localdomain:443",
		"ip6-localhost:443",
		"example.com..:443",
	} {
		if c, err := safeDial(context.Background(), "tcp", target); err == nil {
			_ = c.Close()
			t.Errorf("safeDial(%q) expected refusal, got nil", target)
		} else if !strings.Contains(err.Error(), "Refused:") {
			t.Errorf("safeDial(%q) expected Refused prefix, got %v", target, err)
		}
	}
	if dialCount.Load() != 0 {
		t.Fatalf("blocked targets must never invoke underlying dialer, got %d calls", dialCount.Load())
	}

	// 公网域名在活跃 TUN 下解析为 198.18.0.1 放行。
	conn, err := safeDial(context.Background(), "tcp", "fakeip.example:443")
	if err != nil {
		t.Fatalf("expected public domain fakeip.example via active TUN to pass, got %v", err)
	}
	_ = conn.Close()
	if dialCount.Load() != 1 {
		t.Fatalf("expected 1 successful dial for active TUN Fake-IP, got %d", dialCount.Load())
	}
}
