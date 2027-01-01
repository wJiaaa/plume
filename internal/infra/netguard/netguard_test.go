// netguard_test.go 覆盖全部保留/非公网网段、IPv4-mapped IPv6、非空 Zone、.local/.internal/localhost、
// userinfo/控制字符拦截、AllowLoopback、重定向上限与跨源凭据剥离及禁环境代理行为。
package netguard

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestValidateIP_AllReservedRangesZonesAndLoopback(t *testing.T) {
	alwaysBlocked := []string{
		// IPv4 保留与非公网网段
		"0.0.0.0",
		"0.1.2.3",
		"10.0.0.1",
		"10.255.255.254",
		"100.64.0.1",
		"100.100.100.200",
		"100.127.255.254",
		"169.254.0.1",
		"169.254.169.254",
		"172.16.0.1",
		"172.31.255.254",
		"192.0.0.1",
		"192.0.2.1",
		"192.168.0.1",
		"192.168.1.100",
		"198.18.0.1",
		"198.19.255.254",
		"198.51.100.1",
		"203.0.113.1",
		"224.0.0.1",
		"239.255.255.250",
		"240.0.0.1",
		"255.255.255.255",
		// IPv6 保留与非公网网段
		"::",
		"100::1",
		"2001::1",
		"2001:0:4136:e378:8000:63bf:3fff:fdd2",
		"2001:db8::1",
		"2001:10::1",
		"2001:20::1",
		"2002:7f00:1::1",
		"::7f00:1",
		"64:ff9b::10.0.0.1",
		"64:ff9b:1::1",
		"fc00::1",
		"fd00:ec2::254",
		"fe80::1",
		"fec0::1",
		"ff02::1",
		// IPv4-mapped IPv6 非公网地址
		"::ffff:0.1.2.3",
		"::ffff:10.0.0.1",
		"::ffff:100.64.0.1",
		"::ffff:169.254.169.254",
		"::ffff:172.16.0.1",
		"::ffff:192.168.1.1",
		"::ffff:198.18.0.1",
		"::ffff:224.0.0.1",
		"::ffff:240.0.0.1",
		// 非空 Zone 必须无条件拒绝（含回环与公网解包）
		"fe80::1%eth0",
		"::1%lo0",
		"::ffff:8.8.8.8%en0",
	}
	for _, raw := range alwaysBlocked {
		addr := netip.MustParseAddr(raw)
		if err := ValidateIP(addr, false); err == nil {
			t.Fatalf("ValidateIP(%s, false) expected error, got nil", raw)
		}
		if err := ValidateIP(addr, true); err == nil {
			t.Fatalf("ValidateIP(%s, true) expected error, got nil", raw)
		}
	}

	if err := ValidateIP(netip.Addr{}, false); err == nil {
		t.Fatal("ValidateIP(invalid) expected error")
	}

	loopbacks := []string{"127.0.0.1", "127.0.0.2", "127.255.255.254", "::1", "::ffff:127.0.0.1"}
	for _, raw := range loopbacks {
		addr := netip.MustParseAddr(raw)
		if err := ValidateIP(addr, false); err == nil {
			t.Fatalf("ValidateIP(%s, false) expected loopback block", raw)
		}
		if err := ValidateIP(addr, true); err != nil {
			t.Fatalf("ValidateIP(%s, true) expected allow, got %v", raw, err)
		}
	}

	publicIPs := []string{"1.1.1.1", "8.8.8.8", "93.184.216.34", "104.20.23.46", "2001:4860:4860::8888", "2606:4700:4700::1111", "::ffff:8.8.8.8"}
	for _, raw := range publicIPs {
		addr := netip.MustParseAddr(raw)
		if err := ValidateIP(addr, false); err != nil {
			t.Fatalf("ValidateIP(%s, false) unexpected error: %v", raw, err)
		}
	}
}

func TestIsBlockedSSRFPrefix_ContractAndLoopbackOrdering(t *testing.T) {
	blocked := []string{
		"0.0.0.0",
		"0.1.2.3",
		"100.64.0.1",
		"100.100.100.200",
		"192.0.0.1",
		"192.0.2.1",
		"198.18.0.1",
		"198.19.255.254",
		"198.51.100.1",
		"203.0.113.1",
		"240.0.0.1",
		"255.255.255.255",
		"64:ff9b::1",
		"64:ff9b::127.0.0.1",
		"64:ff9b:1::1",
		"100::1",
		"2001::1",
		"2001:0:4136:e378:8000:63bf:3fff:fdd2",
		"2001:db8::1",
		"2001:10::1",
		"2001:20::1",
		"2002:7f00:1::1",
		"::7f00:1",
		"fec0::1",
		// IPv4-mapped IPv6 与带 Zone 自动归一化
		"::ffff:100.64.0.1",
		"::ffff:198.18.0.1",
		"::ffff:198.18.0.1%utun0",
	}
	for _, raw := range blocked {
		addr := netip.MustParseAddr(raw)
		if !IsBlockedSSRFPrefix(addr) {
			t.Errorf("IsBlockedSSRFPrefix(%s) = false, want true", raw)
		}
	}

	// 无效地址返回 false；合法公网与非禁段回环 IPv4（由 IsLoopback 单独拦截）返回 false。
	if IsBlockedSSRFPrefix(netip.Addr{}) {
		t.Error("IsBlockedSSRFPrefix(invalid) = true, want false")
	}
	notPrefixBlocked := []string{
		"1.1.1.1",
		"8.8.8.8",
		"93.184.216.34",
		"100.128.0.1",
		"127.0.0.1",
		"2001:4860:4860::8888",
		"2606:4700:4700::1111",
		"::ffff:8.8.8.8",
	}
	for _, raw := range notPrefixBlocked {
		addr := netip.MustParseAddr(raw)
		if IsBlockedSSRFPrefix(addr) {
			t.Errorf("IsBlockedSSRFPrefix(%s) = true, want false", raw)
		}
	}

	// 关键契约：::/96 数值上包含 ::1，但 ValidateIP 先判 IsLoopback，因此 allowLoopback=true 必须放行 ::1。
	ipv6Loopback := netip.MustParseAddr("::1")
	if !IsBlockedSSRFPrefix(ipv6Loopback) {
		t.Fatal("expected ::/96 to numerically match ::1 in IsBlockedSSRFPrefix")
	}
	if err := ValidateIP(ipv6Loopback, true); err != nil {
		t.Fatalf("ValidateIP(::1, allowLoopback=true) must still allow loopback before prefix check: %v", err)
	}
	if err := ValidateIP(ipv6Loopback, false); err == nil {
		t.Fatal("ValidateIP(::1, allowLoopback=false) must block loopback")
	}
}

func TestValidateURL_HostsSchemesUserinfoAndControlChars(t *testing.T) {
	blockedPublic := []string{
		"",
		"   ",
		"ftp://example.com/file",
		"file:///etc/passwd",
		"http://example.com/path",
		"https://user:pass@example.com/path",
		"https://user@example.com/path",
		"https://example.com/a\nb",
		"https://example.com/a\r\nb",
		"https://example.com/\x00",
		"https://localhost/api",
		"https://localhost./api",
		"https://sub.localhost/api",
		"https://printer.local/api",
		"https://printer.local./api",
		"https://metadata.google.internal/computeMetadata/v1/",
		"https://service.internal./api",
		"https://127.0.0.1/api",
		"https://[::1]/api",
		"https://[::ffff:127.0.0.1]/api",
		"https://[fe80::1%25eth0]/api",
		"https://[::1%25lo0]/api",
		"https://100.100.100.200/latest/meta-data/",
		"https://169.254.169.254/latest/meta-data/",
		"https://[fec0::1]/api",
	}
	for _, raw := range blockedPublic {
		if _, err := ValidateURL(raw, false, false); err == nil {
			t.Fatalf("ValidateURL(%q, false, false) expected error", raw)
		}
	}

	// .local / .internal / 带 Zone 地址即使开启 AllowHTTP 与 AllowLoopback 也必须拒绝。
	for _, raw := range []string{
		"http://printer.local/api",
		"http://metadata.google.internal/api",
		"http://[::1%25lo0]/api",
		"http://user:pass@127.0.0.1/api",
		"http://127.0.0.1/bad\nline",
	} {
		if _, err := ValidateURL(raw, true, true); err == nil {
			t.Fatalf("ValidateURL(%q, true, true) expected error", raw)
		}
	}

	// 开启 AllowHTTP / AllowLoopback 的合法组合。
	if _, err := ValidateURL("https://example.com/ok", false, false); err != nil {
		t.Fatalf("public https should pass: %v", err)
	}
	if _, err := ValidateURL("http://example.com/ok", true, false); err != nil {
		t.Fatalf("public http with allowHTTP=true should pass: %v", err)
	}
	for _, raw := range []string{
		"https://localhost:8443/ok",
		"https://sub.localhost/ok",
		"https://127.0.0.1:8443/ok",
		"https://[::1]:8443/ok",
	} {
		if _, err := ValidateURL(raw, false, true); err != nil {
			t.Fatalf("loopback https with allowLoopback=true (%q) should pass: %v", raw, err)
		}
	}
	if _, err := ValidateURL("http://127.0.0.1:8080/ok", true, true); err != nil {
		t.Fatalf("loopback http with allowHTTP+allowLoopback should pass: %v", err)
	}
}

func TestNewClient_ProxyDisabledAndLoopbackEnforcement(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()

	blockedClient := NewClient(Options{
		Timeout:       3 * time.Second,
		AllowHTTP:     true,
		AllowLoopback: false,
	})
	tr, ok := blockedClient.Transport.(*http.Transport)
	if !ok || tr.Proxy != nil {
		t.Fatal("NewClient must use *http.Transport with Proxy == nil")
	}
	if _, err := blockedClient.Get(srv.URL); err == nil {
		t.Fatal("client with AllowLoopback=false must refuse dialing loopback server")
	}

	allowedClient := NewClient(Options{
		Timeout:       3 * time.Second,
		AllowHTTP:     true,
		AllowLoopback: true,
	})
	resp, err := allowedClient.Get(srv.URL)
	if err != nil {
		t.Fatalf("client with AllowLoopback=true failed: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("unexpected status %d", resp.StatusCode)
	}
}

func TestNewClient_RedirectStripsCrossOriginCredentialsAndValidatesHost(t *testing.T) {
	var targetAuth, targetProxyAuth, targetCookie string
	targetSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		targetAuth = r.Header.Get("Authorization")
		targetProxyAuth = r.Header.Get("Proxy-Authorization")
		targetCookie = r.Header.Get("Cookie")
		_, _ = w.Write([]byte("reached"))
	}))
	defer targetSrv.Close()

	var sameAuth, sameProxyAuth, sameCookie string
	var originSrv *httptest.Server
	originSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/cross":
			http.Redirect(w, r, targetSrv.URL+"/dest", http.StatusFound)
		case "/same":
			http.Redirect(w, r, originSrv.URL+"/same-dest", http.StatusFound)
		case "/same-dest":
			sameAuth = r.Header.Get("Authorization")
			sameProxyAuth = r.Header.Get("Proxy-Authorization")
			sameCookie = r.Header.Get("Cookie")
			_, _ = w.Write([]byte("same"))
		case "/loop":
			http.Redirect(w, r, originSrv.URL+"/loop", http.StatusFound)
		}
	}))
	defer originSrv.Close()

	client := NewClient(Options{
		Timeout:       5 * time.Second,
		MaxRedirects:  3,
		AllowHTTP:     true,
		AllowLoopback: true,
	})

	// 1. 跨源重定向（不同端口）自动剥离 Authorization、Proxy-Authorization 与 Cookie。
	reqCross, err := http.NewRequest(http.MethodGet, originSrv.URL+"/cross", nil)
	if err != nil {
		t.Fatal(err)
	}
	reqCross.Header.Set("Authorization", "Bearer secret-token")
	reqCross.Header.Set("Proxy-Authorization", "Basic c2VjcmV0")
	reqCross.Header.Set("Cookie", "sid=topsecret")
	resp, err := client.Do(reqCross)
	if err != nil {
		t.Fatalf("cross-origin redirect failed: %v", err)
	}
	_ = resp.Body.Close()
	if targetAuth != "" || targetProxyAuth != "" || targetCookie != "" {
		t.Fatalf("cross-origin redirect leaked headers: auth=%q proxyAuth=%q cookie=%q", targetAuth, targetProxyAuth, targetCookie)
	}

	// 2. 同源重定向保留认证头。
	reqSame, err := http.NewRequest(http.MethodGet, originSrv.URL+"/same", nil)
	if err != nil {
		t.Fatal(err)
	}
	reqSame.Header.Set("Authorization", "Bearer keep-me")
	reqSame.Header.Set("Proxy-Authorization", "Basic a2VlcA==")
	reqSame.Header.Set("Cookie", "sid=keep")
	respSame, err := client.Do(reqSame)
	if err != nil {
		t.Fatalf("same-origin redirect failed: %v", err)
	}
	_ = respSame.Body.Close()
	if sameAuth != "Bearer keep-me" || sameProxyAuth != "Basic a2VlcA==" || sameCookie != "sid=keep" {
		t.Fatalf("same-origin redirect dropped headers: auth=%q proxyAuth=%q cookie=%q", sameAuth, sameProxyAuth, sameCookie)
	}

	// 3. 重定向次数超限拦截。
	if _, err := client.Get(originSrv.URL + "/loop"); err == nil || !strings.Contains(err.Error(), "too many redirects") {
		t.Fatalf("expected too many redirects error, got %v", err)
	}

	// 4. HostValidator 在拨号与重定向每跳均生效。
	deniedErr := errors.New("host not allowlisted")
	originParsed, err := url.Parse(originSrv.URL)
	if err != nil {
		t.Fatal(err)
	}
	originHost := originParsed.Hostname()
	validatorClient := NewClient(Options{
		Timeout:       3 * time.Second,
		AllowHTTP:     true,
		AllowLoopback: true,
		HostValidator: func(host string) error {
			if host == originHost {
				return deniedErr
			}
			return nil
		},
	})
	if _, err := validatorClient.Get(originSrv.URL + "/same-dest"); !errors.Is(err, deniedErr) {
		t.Fatalf("expected HostValidator error on dial, got %v", err)
	}

	calls := 0
	redirectValidatorClient := NewClient(Options{
		Timeout:       3 * time.Second,
		AllowHTTP:     true,
		AllowLoopback: true,
		HostValidator: func(_ string) error {
			calls++
			if calls > 1 {
				return deniedErr
			}
			return nil
		},
	})
	if _, err := redirectValidatorClient.Get(originSrv.URL + "/cross"); !errors.Is(err, deniedErr) {
		t.Fatalf("expected HostValidator error on redirect hop, got %v", err)
	}
}

func TestValidateDialIP_AllowTunnelFakeIPScopedToHostnameOnly(t *testing.T) {
	strictOpts := Options{AllowLoopback: false, AllowTunnelFakeIP: false}
	fakeIPOpts := Options{AllowLoopback: false, AllowTunnelFakeIP: true}

	// 1. 未检测到活跃 TUN Fake-IP 网卡时，即便 AllowTunnelFakeIP=true 也必须拒绝 198.18.0.0/15。
	restoreOff := SetTUNFakeIPDetectorForTest(func() bool { return false })
	if err := validateDialIP("wjiaaa.github.io", netip.MustParseAddr("198.18.0.153"), fakeIPOpts, true); err == nil {
		restoreOff()
		t.Fatal("AllowTunnelFakeIP=true must still reject 198.18.0.153 when no active TUN Fake-IP interface exists")
	}
	restoreOff()

	// 2. 检测到活跃 TUN Fake-IP 网卡时，仅放行合法公网 FQDN 域名经 DNS 解析出的 198.18.0.0/15。
	restoreOn := SetTUNFakeIPDetectorForTest(func() bool { return true })
	defer restoreOn()

	for _, fakeIP := range []string{"198.18.0.1", "198.18.1.104", "198.19.255.254", "::ffff:198.18.1.104"} {
		addr := netip.MustParseAddr(fakeIP)
		if err := validateDialIP("wjiaaa.github.io", addr, strictOpts, true); err == nil {
			t.Fatalf("AllowTunnelFakeIP=false must reject %s", fakeIP)
		}
		if err := validateDialIP(fakeIP, addr, fakeIPOpts, false); err == nil {
			t.Fatalf("literal IP %s must still be rejected even with AllowTunnelFakeIP=true", fakeIP)
		}
		if err := validateDialIP("wjiaaa.github.io", addr, fakeIPOpts, true); err != nil {
			t.Fatalf("hostname-resolved TUN Fake-IP %s should be allowed when AllowTunnelFakeIP=true and TUN active: %v", fakeIP, err)
		}
		for _, nonPublicHost := range []string{"router.local", "metadata.google.internal", "localhost", "singlehost"} {
			if err := validateDialIP(nonPublicHost, addr, fakeIPOpts, true); err == nil {
				t.Fatalf("non-public host %q must never be allowed for Fake-IP %s", nonPublicHost, fakeIP)
			}
		}
	}

	// 即使开启 AllowTunnelFakeIP 且存在活跃 TUN，非 Fake-IP 保留/私网/回环/云元数据与带 Zone 地址仍必须无条件拦截。
	for _, blocked := range []string{
		"127.0.0.1", "10.0.0.1", "172.16.0.1", "192.168.1.1",
		"169.254.169.254", "100.100.100.200", "::1", "fc00::1", "fe80::1",
		"::ffff:198.18.1.104%utun0",
	} {
		if err := validateDialIP("wjiaaa.github.io", netip.MustParseAddr(blocked), fakeIPOpts, true); err == nil {
			t.Fatalf("AllowTunnelFakeIP=true must still block %s", blocked)
		}
	}

	// URL 字面写 198.18.x.x 仍由 ValidateURL / safeDialContext 在拨号前阻断。
	c := NewClient(Options{Timeout: time.Second, AllowTunnelFakeIP: true})
	if _, err := c.Get("https://198.18.1.104/node.tar.gz"); err == nil || !strings.Contains(err.Error(), "SSRF") {
		t.Fatalf("expected literal Fake-IP URL to be blocked by SSRF check, got %v", err)
	}
}

func TestValidateHostAndURL_MetadataAliasesObfuscatedIPAndMultiTrailingDots(t *testing.T) {
	alwaysBlockedHosts := []string{
		"metadata.goog",
		"metadata.goog.",
		"METADATA.GOOG",
		"instance-data",
		"metadata.google.internal",
		"metadata.azure.internal",
		"localhost.localdomain",
		"sub.localhost.localdomain",
		"ip6-localhost",
		"ip6-loopback",
		"127.1",
		"127.1.",
		"127.0.1",
		"0x7f000001",
		"0X7F000001",
		"0x7f.0.0.1",
		"2130706433",
		"0177.0.0.1",
		"example.com..",
		"example.com...",
		"localhost..",
		".",
		"..",
		"[::1",
	}
	for _, host := range alwaysBlockedHosts {
		if err := ValidateHost(host, false); err == nil {
			t.Errorf("ValidateHost(%q, false) expected error, got nil", host)
		}
		if err := ValidateHost(host, true); err == nil {
			t.Errorf("ValidateHost(%q, true) expected error, got nil", host)
		}
	}

	alwaysBlockedURLs := []string{
		"https://metadata.goog/computeMetadata/v1/",
		"https://instance-data/latest/meta-data/",
		"https://localhost.localdomain/api",
		"https://sub.localhost.localdomain/api",
		"https://ip6-localhost/api",
		"https://ip6-loopback/api",
		"https://127.1/api",
		"https://0x7f000001/api",
		"https://2130706433/api",
		"https://0177.0.0.1/api",
		"https://example.com../api",
		"https://localhost../api",
	}
	for _, raw := range alwaysBlockedURLs {
		if _, err := ValidateURL(raw, false, false); err == nil {
			t.Errorf("ValidateURL(%q, false, false) expected error, got nil", raw)
		}
		if _, err := ValidateURL(raw, true, true); err == nil {
			t.Errorf("ValidateURL(%q, true, true) expected error, got nil", raw)
		}
	}

	// 单尾点公网域名保持放行，且 IsBlockedMetadataOrLocalHost 精确识别云元数据与本机别名。
	if _, err := ValidateURL("https://example.com./ok", false, false); err != nil {
		t.Fatalf("single trailing dot public URL should pass: %v", err)
	}
	for _, h := range []string{
		"metadata.goog", "METADATA.GOOG.", "instance-data",
		"metadata.google.internal", "metadata.azure.internal",
		"localhost.localdomain", "a.localhost.localdomain",
		"ip6-localhost", "ip6-loopback",
	} {
		if !IsBlockedMetadataOrLocalHost(h) {
			t.Errorf("IsBlockedMetadataOrLocalHost(%q) = false, want true", h)
		}
	}
	for _, h := range []string{"example.com", "localhost", "127.0.0.1"} {
		if IsBlockedMetadataOrLocalHost(h) {
			t.Errorf("IsBlockedMetadataOrLocalHost(%q) = true, want false", h)
		}
	}
}

func TestIsLoopbackHost(t *testing.T) {
	allowed := []string{
		"localhost",
		"LOCALHOST",
		"localhost.",
		"sub.localhost",
		"127.0.0.1",
		"127.255.255.254",
		"::1",
		"[::1]",
		"::ffff:127.0.0.1",
		"[::ffff:127.0.0.1]",
		"  localhost.  ",
	}
	for _, h := range allowed {
		if !IsLoopbackHost(h) {
			t.Errorf("IsLoopbackHost(%q) = false, want true", h)
		}
	}
	denied := []string{
		"",
		"   ",
		"localhost..",
		"localhost\n",
		"[::1",
		"::1%lo0",
		"localhost.localdomain",
		"ip6-localhost",
		"ip6-loopback",
		"metadata.goog",
		"example.com",
		"10.0.0.1",
		"8.8.8.8",
		"2001::1",
	}
	for _, h := range denied {
		if IsLoopbackHost(h) {
			t.Errorf("IsLoopbackHost(%q) = true, want false", h)
		}
	}
}
